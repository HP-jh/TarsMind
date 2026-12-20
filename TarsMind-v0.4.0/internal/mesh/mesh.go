package mesh

// mesh.go —— v5.0 去中心化组网的最小可信内核。
//
// 只做三件事，不做传输、不做调度：
//   1. 能力卡：节点身份 + agent 身份分离，Level 0-4，Ed25519 自签名；
//   2. 任务信封：签名覆盖来源/目标/等级/内容哈希/截止时间/一次性 nonce；
//   3. Hub：只做发现、验签、重放防护与准入，不解析 payload、不中心调度。
//
// 设计对齐 docs/MESH_DESIGN.md 与外部同类（OpenMolt/Hyperspace/Society Protocol）
// 的共同顺序：身份先于传输、信封先于内容、能力先于调度。

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/HP-jh/TarsMind/internal/pqsign"
)

// Level 信任/能力等级。0 最低（只读探针），4 最高（可承接执行任务）。
const (
	LevelProbe   = 0
	LevelRead    = 1
	LevelPlan    = 2
	LevelExecute = 3
	LevelAdmin   = 4

	MaxLevel = LevelAdmin
)

// RejectError 拒绝原因（稳定 code，便于审计聚合）。
type RejectError struct {
	Code   string
	Reason string
}

func (e *RejectError) Error() string { return e.Code + ": " + e.Reason }

func reject(code, reason string) error { return &RejectError{Code: code, Reason: reason} }

// Card 能力卡。NodeID 是机器身份，AgentID 是同一节点上的智能体身份；
// 两者分离后，同一台机器可以承载不同等级的 agent，各自签名、各自授权。
type Card struct {
	NodeID    string    `json:"nodeId"`
	AgentID   string    `json:"agentId"`
	Level     int       `json:"level"`
	Caps      []string  `json:"caps,omitempty"`
	Endpoint  string    `json:"endpoint,omitempty"`
	PubKey    []byte    `json:"pubKey"` // base64（encoding/json 默认）
	IssuedAt  time.Time `json:"issuedAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	Sig       []byte    `json:"sig"`
	// PQ 是可选的 ML-DSA 附加证明（v5.5.85）。旧节点不认识该字段，会原样忽略；
	// 因为 Ed25519 canonical 不包含它，旧节点对同一张卡的 Ed25519 验签仍然成立。
	PQ *pqsign.Proof `json:"pq,omitempty"`
}

// canonical 返回 Ed25519 签名覆盖的字节：除 Sig / PQ 外全部字段，键序由 encoding/json 固定。
// PQ 必须排除，否则新卡在旧节点上的 canonical 字节会变，旧节点全部拒签。
func (c *Card) canonical() ([]byte, error) {
	cp := *c
	cp.Sig = nil
	cp.PQ = nil
	return json.Marshal(&cp)
}

// Sign 用节点私钥给能力卡签名。
func (c *Card) Sign(priv ed25519.PrivateKey) error {
	if len(priv) != ed25519.PrivateKeySize {
		return fmt.Errorf("私钥长度非法")
	}
	c.PubKey = append([]byte(nil), priv.Public().(ed25519.PublicKey)...)
	b, err := c.canonical()
	if err != nil {
		return err
	}
	c.Sig = ed25519.Sign(priv, b)
	return nil
}

// SignDual 在 Ed25519 签名之外再挂一份 ML-DSA 证明（覆盖同一段 canonical 字节）。
func (c *Card) SignDual(priv ed25519.PrivateKey, alg string, seed []byte) error {
	if err := c.Sign(priv); err != nil {
		return err
	}
	b, err := c.canonical()
	if err != nil {
		return err
	}
	proof, err := pqsign.Sign(alg, seed, priv, b)
	if err != nil {
		return err
	}
	c.PQ = proof
	return nil
}

// Verify 校验自签名、公钥长度与字段合法性（不含过期判断）。
// card 带 PQ 时必须验过；不带 PQ 时按旧口径放行（兼容期）。
func (c *Card) Verify() error {
	return c.VerifyWithPolicy(false)
}

// VerifyWithPolicy 按 requirePQ 决定"没有 PQ 证明"是否放行。
func (c *Card) VerifyWithPolicy(requirePQ bool) error {
	if c == nil {
		return reject("card_nil", "能力卡为空")
	}
	if c.NodeID == "" || c.AgentID == "" {
		return reject("card_identity", "nodeId/agentId 不能为空")
	}
	if c.Level < 0 || c.Level > MaxLevel {
		return reject("card_level", "level 越界")
	}
	if len(c.PubKey) != ed25519.PublicKeySize {
		return reject("card_pubkey", "公钥长度非法")
	}
	if len(c.Sig) != ed25519.SignatureSize {
		return reject("card_sig", "签名长度非法")
	}
	b, err := c.canonical()
	if err != nil {
		return err
	}
	pub := ed25519.PublicKey(c.PubKey)
	if !ed25519.Verify(pub, b, c.Sig) {
		return reject("card_signature", "能力卡签名不匹配")
	}
	if err := pqsign.VerifyWithPolicy(c.PQ, pub, b, requirePQ); err != nil {
		return reject("card_pq", "能力卡后量子证明无效: "+err.Error())
	}
	return nil
}

// Fingerprint 返回公钥指纹（sha256 前 16 位十六进制）。
// 信任按公钥而不是 NodeID 钉扎——NodeID 是配置里可改的标签，不能当安全身份。
func (c *Card) Fingerprint() string {
	if c == nil || len(c.PubKey) == 0 {
		return ""
	}
	sum := sha256.Sum256(c.PubKey)
	return hex.EncodeToString(sum[:8])
}

// Expired 判断是否过期。now 由调用方传入，便于测试与统一时钟。
func (c *Card) Expired(now time.Time) bool {
	if c.ExpiresAt.IsZero() {
		return true
	}
	return now.After(c.ExpiresAt)
}

// Envelope 任务信封。Payload 只带哈希，Hub 不解析正文。
type Envelope struct {
	ID          string        `json:"id"`
	FromNode    string        `json:"fromNode"`
	FromAgent   string        `json:"fromAgent"`
	ToNode      string        `json:"toNode"`
	Level       int           `json:"level"` // 承接该任务所需的最低等级
	PayloadHash string        `json:"payloadHash"`
	Deadline    time.Time     `json:"deadline"`
	Nonce       string        `json:"nonce"`
	Sig         []byte        `json:"sig"`
	PQ          *pqsign.Proof `json:"pq,omitempty"`
}

func (e *Envelope) canonical() ([]byte, error) {
	cp := *e
	cp.Sig = nil
	cp.PQ = nil
	return json.Marshal(&cp)
}

// HashPayload 计算正文哈希（hex sha256）。
func HashPayload(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// SignEnvelope 用发送方 agent 的私钥签名。
func SignEnvelope(priv ed25519.PrivateKey, e *Envelope) error {
	b, err := e.canonical()
	if err != nil {
		return err
	}
	e.Sig = ed25519.Sign(priv, b)
	return nil
}

// SignEnvelopeDual 在 Ed25519 之外再挂 ML-DSA 证明。
func SignEnvelopeDual(priv ed25519.PrivateKey, alg string, seed []byte, e *Envelope) error {
	if err := SignEnvelope(priv, e); err != nil {
		return err
	}
	b, err := e.canonical()
	if err != nil {
		return err
	}
	proof, err := pqsign.Sign(alg, seed, priv, b)
	if err != nil {
		return err
	}
	e.PQ = proof
	return nil
}

// VerifyEnvelope 用发送方能力卡公钥验证签名与内容哈希（PQ 可选）。
func VerifyEnvelope(card *Card, e *Envelope, payload []byte) error {
	return VerifyEnvelopeWithPolicy(card, e, payload, false)
}

// VerifyEnvelopeWithPolicy 按 requirePQ 决定"信封没有 PQ 证明"是否放行。
func VerifyEnvelopeWithPolicy(card *Card, e *Envelope, payload []byte, requirePQ bool) error {
	if card == nil {
		return reject("sender_unknown", "发送方能力卡未登记")
	}
	if e == nil {
		return reject("env_nil", "信封为空")
	}
	if e.FromNode != card.NodeID || e.FromAgent != card.AgentID {
		return reject("sender_mismatch", "信封来源与能力卡不一致")
	}
	if e.PayloadHash != "" && payload != nil && HashPayload(payload) != e.PayloadHash {
		return reject("payload_hash", "正文哈希不匹配")
	}
	b, err := e.canonical()
	if err != nil {
		return err
	}
	if !ed25519.Verify(ed25519.PublicKey(card.PubKey), b, e.Sig) {
		return reject("env_signature", "信封签名不匹配")
	}
	if err := pqsign.VerifyWithPolicy(e.PQ, ed25519.PublicKey(card.PubKey), b, requirePQ); err != nil {
		return reject("env_pq", "信封后量子证明无效: "+err.Error())
	}
	return nil
}

// Hub 最小枢纽：能力卡登记 + 信封准入 + nonce 重放防护。
type Hub struct {
	mu      sync.Mutex
	cards   map[string]*Card
	seen    map[string]time.Time
	Now     func() time.Time
	MaxSkew time.Duration
	// RequirePQ 为 true 时，能力卡与任务信封都必须带可验证的 ML-DSA 证明。
	RequirePQ bool
}

func NewHub() *Hub {
	return &Hub{
		cards:   make(map[string]*Card),
		seen:    make(map[string]time.Time),
		Now:     time.Now,
		MaxSkew: 2 * time.Minute,
	}
}

func (h *Hub) clock() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// Register 登记/更新能力卡。同一 node+agent 的后签覆盖前签。
func (h *Hub) Register(c *Card) error {
	if err := c.VerifyWithPolicy(h.RequirePQ); err != nil {
		return err
	}
	if c.Expired(h.clock()) {
		return reject("card_expired", "能力卡已过期")
	}
	key := c.NodeID + "/" + c.AgentID
	h.mu.Lock()
	h.cards[key] = c
	h.mu.Unlock()
	return nil
}

// Card 取登记的能力卡副本。
func (h *Hub) Card(nodeID, agentID string) *Card {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.cards[nodeID+"/"+agentID]
	if c == nil {
		return nil
	}
	cp := *c
	cp.Caps = append([]string(nil), c.Caps...)
	return &cp
}

// Members 列出已登记能力卡（按 node/agent 排序）。
func (h *Hub) Members() []Card {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Card, 0, len(h.cards))
	for _, c := range h.cards {
		cp := *c
		cp.Caps = append([]string(nil), c.Caps...)
		out = append(out, cp)
	}
	return out
}

// Accept 准入一个任务信封。校验顺序：发送方卡片 → 签名/哈希 → 截止 → 等级 → 重放。
func (h *Hub) Accept(e *Envelope, payload []byte) (*Card, error) {
	if e == nil {
		return nil, reject("env_nil", "信封为空")
	}
	now := h.clock()
	if e.ID == "" || e.Nonce == "" {
		return nil, reject("env_fields", "id/nonce 不能为空")
	}
	if e.Deadline.IsZero() || now.After(e.Deadline) {
		return nil, reject("env_deadline", "信封已过截止时间")
	}
	sender := h.Card(e.FromNode, e.FromAgent)
	if sender == nil {
		return nil, reject("sender_unknown", "发送方未登记")
	}
	if sender.Expired(now) {
		return nil, reject("sender_expired", "发送方能力卡已过期")
	}
	if err := VerifyEnvelopeWithPolicy(sender, e, payload, h.RequirePQ); err != nil {
		return nil, err
	}

	target := h.Card(e.ToNode, "")
	if target == nil {
		// 目标可以是节点级登记（agentId 为空）或具体 agent；节点级不强制。
		target = h.findByNode(e.ToNode)
	}
	if target != nil && target.Level < e.Level {
		return nil, reject("level_insufficient", fmt.Sprintf("目标等级 %d 不足以承接 level=%d", target.Level, e.Level))
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if at, ok := h.seen[e.Nonce]; ok && now.Sub(at) < 24*time.Hour {
		return nil, reject("nonce_replay", "nonce 已被使用")
	}
	h.seen[e.Nonce] = now
	// 顺手清理 24h 前的 nonce，防止内存无界增长。
	for k, at := range h.seen {
		if now.Sub(at) > 24*time.Hour {
			delete(h.seen, k)
		}
	}
	return sender, nil
}

func (h *Hub) findByNode(nodeID string) *Card {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.cards {
		if c.NodeID == nodeID {
			return c
		}
	}
	return nil
}
