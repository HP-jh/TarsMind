package tmind

// mesh_service.go —— 从 TarsSecureGuard v5.8.0（MIT）移植的多设备组网服务。
//
// 能力来源：internal/mesh、pkg/pqsign、internal/keyfile 以及根包的 mesh_*.go。
// 与 TSG 保持相同的局域网线协议（UDP 18891，TSG-DISCOVER/1 / TSG-TEAM/1 /
// TSG-TASK/1）和 Ed25519 + ML-DSA-65 双签能力卡，便于后续与 TSG 设备互通；
// 但状态目录独立放在 TarsMind 数据目录下，不读写网关的配置或数据库。

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/HP-jh/TarsMind/internal/keyfile"
	"github.com/HP-jh/TarsMind/internal/mesh"
	"github.com/HP-jh/TarsMind/internal/pqsign"
)

const (
	meshMaxTrusted  = 128
	meshDefaultPort = mesh.DiscoveryPort
)

// meshConfig 持久化在 <data>/mesh/config.json；不保存任何私钥明文。
type meshConfig struct {
	Enabled             bool     `json:"enabled"`
	AutoDiscover        bool     `json:"autoDiscover"`
	RequirePQ           bool     `json:"requirePQ"`
	DiscoveryPort       int      `json:"discoveryPort"`
	NodeID              string   `json:"nodeId"`
	AgentID             string   `json:"agentId"`
	Level               int      `json:"level"`
	Endpoint            string   `json:"endpoint"`
	Nickname            string   `json:"nickname"`
	Role                string   `json:"role"`
	AccessKeyHash       string   `json:"accessKeyHash,omitempty"`
	AccessKeyHint       string   `json:"accessKeyHint,omitempty"`
	TrustedFingerprints []string `json:"trustedFingerprints,omitempty"`
	OwnerFingerprint    string   `json:"ownerFingerprint,omitempty"`
}

// MeshService 管理本机的 mesh 身份、能力卡、发现器、信任列表与本地账本。
type MeshService struct {
	dir string

	mu  sync.RWMutex
	cfg meshConfig
	hub *mesh.Hub

	keyMu  sync.Mutex
	key    ed25519.PrivateKey
	pqSeed []byte

	discMu  sync.Mutex
	disc    *mesh.Discoverer
	discErr string
	discCtx context.CancelFunc

	inboxMu     sync.Mutex
	inbox       []meshTeamMessage
	inboxSeen   map[string]bool
	inboxLoaded bool

	taskMu     sync.Mutex
	tasks      []meshTaskRecord
	taskSeen   map[string]bool
	taskLoaded bool

	auditFn func(ident Identity, action, target, detail string, ok bool)
	logf    func(format string, args ...interface{})
}

// NewMeshService 初始化 mesh 配置（首次生成默认配置与身份密钥文件）。
// 不在此处绑定 UDP 端口；需要发现能力时由调用方调用 Start。
func NewMeshService(dataDir string, auditFn func(Identity, string, string, string, bool)) (*MeshService, error) {
	dir := filepath.Join(dataDir, "mesh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	m := &MeshService{dir: dir, hub: mesh.NewHub(), auditFn: auditFn, logf: log.Printf}
	cfg, err := m.loadConfig()
	if err != nil {
		return nil, err
	}
	m.cfg = cfg
	m.hub.RequirePQ = cfg.RequirePQ
	// 启动即校验/生成身份密钥，坏文件拒绝静默覆盖。
	if _, err := m.loadKey(); err != nil {
		return nil, err
	}
	if _, err := m.loadPQSeed(); err != nil {
		return nil, err
	}
	if card, err := m.ownMeshCard(); err == nil {
		_ = m.hub.Register(card)
	}
	return m, nil
}

func defaultMeshNodeID() string {
	host, _ := os.Hostname()
	host = strings.ToLower(strings.TrimSpace(host))
	var b strings.Builder
	for _, r := range host {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
	}
	clean := strings.Trim(b.String(), "-")
	if len(clean) > 20 {
		clean = clean[:20]
	}
	if clean == "" {
		clean = "local"
	}
	// 同一台机器可能跑多个 TarsMind 实例（比如测试或双开），
	// 默认节点 ID 必须带随机后缀，否则 Hub 会把同 NodeID/AgentID 的对端卡覆盖掉。
	suffix := make([]byte, 3)
	_, _ = rand.Read(suffix)
	return "tm-" + clean + "-" + hex.EncodeToString(suffix)
}

func meshDefaultConfig() meshConfig {
	return meshConfig{
		Enabled:       true,
		AutoDiscover:  true,
		RequirePQ:     false,
		DiscoveryPort: meshDefaultPort,
		NodeID:        defaultMeshNodeID(),
		AgentID:       "tarsmind",
		Level:         mesh.LevelExecute,
		Endpoint:      "http://127.0.0.1:18892",
		Role:          mesh.RoleMember,
	}
}

func (m *MeshService) configPath() string { return filepath.Join(m.dir, "config.json") }

func (m *MeshService) loadConfig() (meshConfig, error) {
	cfg := meshDefaultConfig()
	b, err := os.ReadFile(m.configPath())
	if err != nil {
		if !os.IsNotExist(err) {
			return cfg, err
		}
		if err := writeFileAtomic(m.configPath(), mustJSONBytes(cfg), 0o600); err != nil {
			return cfg, err
		}
		return cfg, nil
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return cfg, fmt.Errorf("mesh 配置损坏: %w", err)
	}
	if cfg.NodeID == "" {
		cfg.NodeID = defaultMeshNodeID()
	}
	if cfg.AgentID == "" {
		cfg.AgentID = "tarsmind"
	}
	if cfg.Level < 0 || cfg.Level > mesh.MaxLevel {
		cfg.Level = mesh.LevelExecute
	}
	if cfg.DiscoveryPort <= 0 || cfg.DiscoveryPort > 65535 {
		cfg.DiscoveryPort = meshDefaultPort
	}
	if cfg.Role == "" {
		cfg.Role = mesh.RoleMember
	}
	cfg.Role = mesh.NormalizeRole(cfg.Role)
	return cfg, nil
}

func (m *MeshService) saveConfigLocked() {
	if err := writeFileAtomic(m.configPath(), mustJSONBytes(m.cfg), 0o600); err != nil && m.logf != nil {
		m.logf("[mesh] 保存配置失败: %v", err)
	}
}

func (m *MeshService) cfgSnapshot() meshConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := m.cfg
	c.TrustedFingerprints = append([]string(nil), m.cfg.TrustedFingerprints...)
	return c
}

func (m *MeshService) setConfig(fn func(*meshConfig)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	fn(&m.cfg)
	m.saveConfigLocked()
	return nil
}

func (m *MeshService) logfMsg(format string, args ...interface{}) {
	if m.logf != nil {
		m.logf(format, args...)
	}
}

func (m *MeshService) audit(ident Identity, action, detail string, ok bool) {
	if m.auditFn != nil {
		m.auditFn(ident, action, "mesh", detail, ok)
	}
}

func meshDaemonIdentity() Identity {
	return Identity{ID: "mesh-daemon", Name: "mesh", DisplayName: "Mesh 后台", Role: "agent", Teams: []string{"mesh"}, Tenant: "local", Mode: "mesh"}
}

func mustJSONBytes(v interface{}) []byte {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return []byte("{}")
	}
	return b
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ---------- 密钥与身份 ----------

func decodeMeshKey(raw []byte) (ed25519.PrivateKey, error) {
	if c, err := keyfile.Decode(raw); err == nil {
		if c.Alg != keyfile.AlgEd25519 {
			return nil, fmt.Errorf("mesh 私钥容器算法为 %s，应为 ed25519", c.Alg)
		}
		switch len(c.Payload) {
		case ed25519.PrivateKeySize:
			return ed25519.PrivateKey(c.Payload), nil
		case ed25519.SeedSize:
			return ed25519.NewKeyFromSeed(c.Payload), nil
		default:
			return nil, fmt.Errorf("mesh 私钥容器载荷 %d 字节，应为 %d（完整私钥）或 %d（种子）", len(c.Payload), ed25519.PrivateKeySize, ed25519.SeedSize)
		}
	} else if !errors.Is(err, keyfile.ErrNotContainer) {
		return nil, fmt.Errorf("mesh 私钥容器损坏: %w", err)
	}
	if len(raw) == ed25519.PrivateKeySize {
		return ed25519.PrivateKey(raw), nil
	}
	return nil, fmt.Errorf("mesh 私钥格式无法识别（%d 字节，需 v2 容器或 %d 字节裸钥）", len(raw), ed25519.PrivateKeySize)
}

func (m *MeshService) loadKey() (ed25519.PrivateKey, error) {
	m.keyMu.Lock()
	defer m.keyMu.Unlock()
	if len(m.key) == ed25519.PrivateKeySize {
		return m.key, nil
	}
	path := filepath.Join(m.dir, "mesh-key.bin")
	b, rerr := os.ReadFile(path)
	if rerr == nil {
		k, derr := decodeMeshKey(b)
		if derr != nil {
			return nil, fmt.Errorf("mesh 私钥文件已存在但无法解析（%d 字节），拒绝覆盖: %w", len(b), derr)
		}
		m.key = k
		return k, nil
	}
	if !os.IsNotExist(rerr) {
		return nil, fmt.Errorf("mesh 私钥文件不可读，拒绝重建: %w", rerr)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(path, keyfile.Encode(keyfile.AlgEd25519, priv, time.Now()), 0o600); err != nil {
		return nil, err
	}
	m.key = priv
	return priv, nil
}

func (m *MeshService) loadPQSeed() ([]byte, error) {
	m.keyMu.Lock()
	defer m.keyMu.Unlock()
	if len(m.pqSeed) == 32 {
		return m.pqSeed, nil
	}
	path := filepath.Join(m.dir, "mesh-key-pq.bin")
	b, rerr := os.ReadFile(path)
	if rerr == nil {
		c, derr := keyfile.Decode(b)
		if derr != nil {
			return nil, fmt.Errorf("mesh 后量子私钥容器损坏: %w", derr)
		}
		if c.Alg != keyfile.AlgMLDSA65 {
			return nil, fmt.Errorf("mesh 后量子私钥容器算法为 %s，应为 %s", c.Alg, keyfile.AlgMLDSA65)
		}
		if len(c.Payload) != 32 {
			return nil, fmt.Errorf("mesh 后量子私钥种子长度 %d，应为 32", len(c.Payload))
		}
		m.pqSeed = c.Payload
		return m.pqSeed, nil
	}
	if !os.IsNotExist(rerr) {
		return nil, fmt.Errorf("mesh 后量子私钥文件不可读，拒绝重建: %w", rerr)
	}
	seed, _, err := pqsign.GenerateKey(pqsign.AlgMLDSA65)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(path, keyfile.Encode(keyfile.AlgMLDSA65, seed, time.Now()), 0o600); err != nil {
		return nil, err
	}
	m.pqSeed = seed
	return seed, nil
}

func (m *MeshService) ownMeshCard() (*mesh.Card, error) {
	priv, err := m.loadKey()
	if err != nil {
		return nil, err
	}
	seed, err := m.loadPQSeed()
	if err != nil {
		return nil, err
	}
	cfg := m.cfgSnapshot()
	now := time.Now()
	c := &mesh.Card{
		NodeID: cfg.NodeID, AgentID: cfg.AgentID, Level: cfg.Level, Endpoint: cfg.Endpoint,
		Caps:     []string{"editor", "mindmap", "timeline", "groups", "agents", "connectors", "mcp", "mesh"},
		IssuedAt: now, ExpiresAt: now.Add(24 * time.Hour),
	}
	if err := c.SignDual(priv, pqsign.AlgMLDSA65, seed); err != nil {
		return nil, err
	}
	return c, nil
}

func (m *MeshService) ownFingerprint() string {
	c, err := m.ownMeshCard()
	if err != nil {
		return ""
	}
	return c.Fingerprint()
}

func (m *MeshService) hubRef() *mesh.Hub { return m.hub }

// ---------- 发现器 ----------

// SetDiscoveryPort 覆盖 UDP 发现端口（0 表示不改，-1 表示关闭自动发现）。
func (m *MeshService) SetDiscoveryPort(port int) error {
	return m.setConfig(func(c *meshConfig) {
		if port < 0 {
			c.AutoDiscover = false
			return
		}
		if port > 0 && port <= 65535 {
			c.DiscoveryPort = port
		}
	})
}

func (m *MeshService) discoverySnapshot() (bool, string) {
	m.discMu.Lock()
	defer m.discMu.Unlock()
	if m.disc == nil {
		return false, ""
	}
	return true, m.disc.Addr()
}

func (m *MeshService) discoveryError() string {
	m.discMu.Lock()
	defer m.discMu.Unlock()
	return m.discErr
}

func (m *MeshService) setDiscoveryError(msg string) {
	m.discMu.Lock()
	m.discErr = msg
	m.discMu.Unlock()
}

func (m *MeshService) discoveryPeers() []mesh.Peer {
	m.discMu.Lock()
	d := m.disc
	m.discMu.Unlock()
	if d == nil {
		return nil
	}
	return d.Peers()
}

func (m *MeshService) discoverySendTeam(addr string, payload []byte) error {
	m.discMu.Lock()
	d := m.disc
	m.discMu.Unlock()
	if d == nil {
		return errors.New("自动发现尚未启动")
	}
	return d.SendTeam(addr, payload)
}

func (m *MeshService) discoverySendTask(addr string, payload []byte) error {
	m.discMu.Lock()
	d := m.disc
	m.discMu.Unlock()
	if d == nil {
		return errors.New("自动发现尚未启动")
	}
	return d.SendTask(addr, payload)
}

func (m *MeshService) discoveryScan() bool {
	m.discMu.Lock()
	d := m.disc
	m.discMu.Unlock()
	if d == nil {
		return false
	}
	d.Scan()
	return true
}

// Start 启动局域网发现后台 worker；未启用或 close 时立即返回。
func (m *MeshService) Start(parent context.Context) {
	cfg := m.cfgSnapshot()
	if !cfg.Enabled || !cfg.AutoDiscover {
		return
	}
	card, err := m.ownMeshCard()
	if err != nil {
		m.setDiscoveryError("读取本机能力卡失败: " + err.Error())
		return
	}
	profile, _, perr := m.currentProfile()
	if perr != nil {
		m.logfMsg("[mesh] 团队身份签名失败（仍会广播设备身份）: %v", perr)
	}
	onPeer := func(p mesh.Peer) {
		existing := m.hubRef().Card(p.Card.NodeID, p.Card.AgentID)
		if err := m.hubRef().Register(&p.Card); err != nil {
			m.logfMsg("[mesh] 自动登记已信任设备失败: %v", err)
			return
		}
		if existing == nil {
			m.audit(meshDaemonIdentity(), "mesh.trusted_join", "node="+p.Card.NodeID+" fp="+p.Fingerprint, true)
		}
	}
	d, err := mesh.NewDiscoverer(mesh.DiscoveryOptions{
		Port:      cfg.DiscoveryPort,
		Self:      card,
		Profile:   profile,
		RequirePQ: cfg.RequirePQ,
		Auto:      cfg.AutoDiscover,
		OnPeer:    onPeer,
		OnMessage: m.teamUDPHandler,
		OnTask:    m.taskUDPHandler,
	})
	if err != nil {
		m.setDiscoveryError(err.Error())
		m.logfMsg("[mesh] 自动发现启动失败: %v", err)
		return
	}
	d.SetTrusted(cfg.TrustedFingerprints)

	m.discMu.Lock()
	m.disc = d
	ctx, cancel := context.WithCancel(parent)
	m.discCtx = cancel
	m.discMu.Unlock()
	defer func() {
		m.discMu.Lock()
		if m.disc == d {
			m.disc = nil
		}
		m.discMu.Unlock()
	}()

	m.setDiscoveryError("")
	m.logfMsg("[mesh] 自动发现已监听 %s", d.Addr())
	d.Run(ctx)
	m.logfMsg("[mesh] 自动发现已停止")
}

// Stop 停止发现器（关闭 socket）。
func (m *MeshService) Stop() {
	m.discMu.Lock()
	cancel := m.discCtx
	m.discCtx = nil
	m.discMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// WaitDiscovery 给启动后一个很短的落点窗口，返回发现器是否已绑定及地址。
func (m *MeshService) WaitDiscovery(timeout time.Duration) (bool, string) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if running, addr := m.discoverySnapshot(); running {
			return true, addr
		}
		if m.discoveryError() != "" {
			return false, ""
		}
		time.Sleep(25 * time.Millisecond)
	}
	return m.discoverySnapshot()
}

// ---------- 团队身份（Profile）与访问密钥 ----------

func (m *MeshService) accessKeyValid(key string) bool {
	cfg := m.cfgSnapshot()
	if cfg.AccessKeyHash == "" {
		return true
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(key)))
	got := hex.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(cfg.AccessKeyHash)) == 1
}

func (m *MeshService) currentProfile() (*mesh.Profile, *mesh.Card, error) {
	card, err := m.ownMeshCard()
	if err != nil {
		return nil, nil, err
	}
	priv, err := m.loadKey()
	if err != nil {
		return nil, nil, err
	}
	cfg := m.cfgSnapshot()
	nickname := cfg.Nickname
	if nickname == "" {
		nickname = card.NodeID
	}
	if len([]rune(nickname)) > 32 {
		nickname = string([]rune(nickname)[:32])
	}
	p := &mesh.Profile{
		NodeID: card.NodeID, AgentID: card.AgentID,
		Nickname: nickname, Role: mesh.NormalizeRole(cfg.Role),
		UpdatedAt: time.Now().Unix(),
	}
	if err := p.Sign(priv); err != nil {
		return nil, nil, err
	}
	return p, card, nil
}

func (m *MeshService) publishProfile() {
	p, _, err := m.currentProfile()
	if err != nil {
		return
	}
	m.discMu.Lock()
	d := m.disc
	m.discMu.Unlock()
	if d != nil {
		d.SetProfile(p)
	}
}

// SetIdentity 调整节点显示名/能力等级/端点（供 CLI 或 API 使用）。
func (m *MeshService) SetIdentity(nodeID, agentID, endpoint, nickname, role string, level int) {
	_ = m.setConfig(func(c *meshConfig) {
		if nodeID != "" {
			c.NodeID = nodeID
		}
		if agentID != "" {
			c.AgentID = agentID
		}
		if endpoint != "" {
			c.Endpoint = endpoint
		}
		if nickname != "" {
			c.Nickname = nickname
		}
		if role != "" {
			c.Role = mesh.NormalizeRole(role)
		}
		if level >= 0 && level <= mesh.MaxLevel {
			c.Level = level
		}
	})
	// 配置变了要重建本机卡片并重新登记
	if card, err := m.ownMeshCard(); err == nil {
		_ = m.hubRef().Register(card)
	}
	m.publishProfile()
}
