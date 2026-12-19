package tmind

// mesh_team.go —— 移植自 TarsSecureGuard v5.8.0（MIT）的团队通知与收件箱。
//
// 团队通知（TSG-TEAM/1）复用发现器的 UDP socket；消息用 mesh 私钥签名，
// 接收端只认 Hub 里已信任的能力卡；若本机钉了 ownerFingerprint，则只接收
// 这台“老板设备”的通知。文本只存进本地收件箱，不写审计正文。

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/HP-jh/TarsMind/internal/mesh"
)

const (
	teamMessageMaxRunes = 2000
	teamInboxMax        = 200
	teamNotifyMaxPeers  = 32
	teamMessageMaxSkew  = 10 * time.Minute
)

// meshTeamMessage 团队通知；字段与 TSG-TEAM/1 线协议保持一致。
type meshTeamMessage struct {
	ID              string `json:"id"`
	FromNode        string `json:"fromNode"`
	FromAgent       string `json:"fromAgent"`
	FromNickname    string `json:"fromNickname"`
	FromRole        string `json:"fromRole"`
	FromFingerprint string `json:"fromFingerprint"`
	Text            string `json:"text"`
	SentAt          int64  `json:"sentAt"`
	Read            bool   `json:"read"`
	Sig             []byte `json:"sig"`
}

func (m *meshTeamMessage) canonical() ([]byte, error) {
	cp := *m
	cp.Sig = nil
	cp.Read = false
	return json.Marshal(&cp)
}

func signTeamMessage(priv ed25519.PrivateKey, m *meshTeamMessage) error {
	if m == nil || len(priv) != ed25519.PrivateKeySize {
		return errors.New("团队消息或私钥为空")
	}
	b, err := m.canonical()
	if err != nil {
		return err
	}
	m.Sig = ed25519.Sign(priv, b)
	return nil
}

func verifyTeamMessage(card *mesh.Card, m *meshTeamMessage) error {
	if card == nil || m == nil {
		return errors.New("缺少发送方设备身份")
	}
	if m.FromNode != card.NodeID || m.FromAgent != card.AgentID {
		return errors.New("发送方与设备身份不一致")
	}
	if m.FromFingerprint != card.Fingerprint() {
		return errors.New("发送方指纹不一致")
	}
	if len(m.Sig) != ed25519.SignatureSize {
		return errors.New("消息签名长度非法")
	}
	b, err := m.canonical()
	if err != nil {
		return err
	}
	if !ed25519.Verify(ed25519.PublicKey(card.PubKey), b, m.Sig) {
		return errors.New("消息签名不匹配")
	}
	return nil
}

func (m *MeshService) inboxPath() string { return filepath.Join(m.dir, "team-inbox.json") }

func (m *MeshService) loadInboxLocked() {
	if m.inboxSeen == nil {
		m.inboxSeen = map[string]bool{}
	}
	b, err := os.ReadFile(m.inboxPath())
	if err != nil {
		m.inboxLoaded = true
		return
	}
	var stored []meshTeamMessage
	if json.Unmarshal(b, &stored) != nil {
		m.inboxLoaded = true
		return
	}
	if len(stored) > teamInboxMax {
		stored = stored[len(stored)-teamInboxMax:]
	}
	m.inbox = stored
	for _, msg := range stored {
		m.inboxSeen[msg.ID] = true
	}
	m.inboxLoaded = true
}

func (m *MeshService) saveInboxLocked() {
	if err := writeFileAtomic(m.inboxPath(), mustJSONBytes(m.inbox), 0o600); err != nil {
		m.logfMsg("[mesh] 收件箱写入失败: %v", err)
	}
}

func (m *MeshService) inboxAppend(msg meshTeamMessage) bool {
	m.inboxMu.Lock()
	defer m.inboxMu.Unlock()
	if !m.inboxLoaded {
		m.loadInboxLocked()
	}
	if m.inboxSeen[msg.ID] {
		return false
	}
	m.inboxSeen[msg.ID] = true
	m.inbox = append(m.inbox, msg)
	if len(m.inbox) > teamInboxMax {
		drop := len(m.inbox) - teamInboxMax
		for _, old := range m.inbox[:drop] {
			delete(m.inboxSeen, old.ID)
		}
		m.inbox = m.inbox[drop:]
	}
	m.saveInboxLocked()
	return true
}

func (m *MeshService) inboxList() ([]meshTeamMessage, int) {
	m.inboxMu.Lock()
	defer m.inboxMu.Unlock()
	if !m.inboxLoaded {
		m.loadInboxLocked()
	}
	out := make([]meshTeamMessage, len(m.inbox))
	copy(out, m.inbox)
	unread := 0
	for _, msg := range out {
		if !msg.Read {
			unread++
		}
	}
	return out, unread
}

func (m *MeshService) inboxMarkRead(ids []string) int {
	m.inboxMu.Lock()
	defer m.inboxMu.Unlock()
	if !m.inboxLoaded {
		m.loadInboxLocked()
	}
	all := len(ids) == 0
	for i := range m.inbox {
		if all || teamIDIn(m.inbox[i].ID, ids) {
			m.inbox[i].Read = true
		}
	}
	m.saveInboxLocked()
	unread := 0
	for _, msg := range m.inbox {
		if !msg.Read {
			unread++
		}
	}
	return unread
}

func teamIDIn(id string, ids []string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func (m *MeshService) cardByFingerprint(fp string) *mesh.Card {
	for _, c := range m.hubRef().Members() {
		if c.Fingerprint() == fp {
			cp := c
			return &cp
		}
	}
	return nil
}

func (m *MeshService) ownerFingerprint() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg.OwnerFingerprint
}

// teamAcceptMessage 是接收端唯一准入入口：HTTP 不暴露，UDP 回调与测试共用。
func (m *MeshService) teamAcceptMessage(msg meshTeamMessage) error {
	cfg := m.cfgSnapshot()
	if !cfg.Enabled {
		return errors.New("mesh 未启用")
	}
	if msg.ID == "" || strings.TrimSpace(msg.Text) == "" || len([]rune(msg.Text)) > teamMessageMaxRunes {
		return errors.New("消息内容或 id 非法")
	}
	now := time.Now()
	at := time.Unix(msg.SentAt, 0)
	if msg.SentAt <= 0 || at.Before(now.Add(-teamMessageMaxSkew)) || at.After(now.Add(teamMessageMaxSkew)) {
		return errors.New("消息时间超出允许范围")
	}
	card := m.cardByFingerprint(msg.FromFingerprint)
	if card == nil {
		return errors.New("发送方不是已信任设备")
	}
	if err := verifyTeamMessage(card, &msg); err != nil {
		return fmt.Errorf("消息校验失败: %w", err)
	}
	role := mesh.NormalizeRole(msg.FromRole)
	if role != mesh.RoleOwner && role != mesh.RoleAdmin {
		return errors.New("只有老板或管理员能发团队通知")
	}
	if owner := m.ownerFingerprint(); owner != "" && owner != msg.FromFingerprint {
		return errors.New("这条通知不是来自本机钉住的老板设备")
	}
	msg.Read = false
	if !m.inboxAppend(msg) {
		return nil // 重复包按成功处理，避免发送方因重试看到假失败
	}
	m.audit(meshDaemonIdentity(), "mesh.team_notify_recv", "id="+msg.ID+" from="+msg.FromNode+" len="+strconv.Itoa(len([]rune(msg.Text))), true)
	return nil
}

// teamUDPHandler 把发现器收到的 TSG-TEAM/1 原始 JSON 交给准入层。
func (m *MeshService) teamUDPHandler(payload []byte, _ net.Addr) {
	var msg meshTeamMessage
	if err := json.Unmarshal(payload, &msg); err != nil {
		m.logfMsg("[mesh] 收到非法团队消息: %v", err)
		return
	}
	if err := m.teamAcceptMessage(msg); err != nil {
		m.logfMsg("[mesh] 拒收团队消息: %v", err)
	}
}

// ---------- HTTP 处理器 ----------

func (s *Server) handleMeshInbox(w http.ResponseWriter, r *http.Request, _ Identity) {
	msgs, unread := s.Mesh.inboxList()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true, "messages": msgs, "unread": unread, "count": len(msgs),
	})
}

func (s *Server) handleMeshInboxRead(w http.ResponseWriter, r *http.Request, ident Identity) {
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := decodeBody(r, &req, 64<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	unread := s.Mesh.inboxMarkRead(req.IDs)
	s.Store.Audit(ident, "mesh.inbox_read", "mesh", "unread="+strconv.Itoa(unread), true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "unread": unread})
}

func (s *Server) handleMeshNotifySend(w http.ResponseWriter, r *http.Request, ident Identity) {
	cfg := s.Mesh.cfgSnapshot()
	if !cfg.Enabled {
		writeErr(w, http.StatusNotFound, "mesh 未启用")
		return
	}
	role := mesh.NormalizeRole(cfg.Role)
	nickname := cfg.Nickname
	if role != mesh.RoleOwner && role != mesh.RoleAdmin {
		writeErr(w, http.StatusForbidden, "只有老板或管理员能发团队通知")
		return
	}
	var req struct {
		Text       string   `json:"text"`
		Recipients []string `json:"recipients"` // 空 = 所有已连接设备
	}
	if err := decodeBody(r, &req, 64<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" || len([]rune(text)) > teamMessageMaxRunes {
		writeErr(w, http.StatusBadRequest, "消息需为 1-2000 个字符")
		return
	}
	priv, err := s.Mesh.loadKey()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	card, err := s.Mesh.ownMeshCard()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if nickname == "" {
		nickname = card.NodeID
	}
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	msg := meshTeamMessage{
		ID: hex.EncodeToString(raw), FromNode: card.NodeID, FromAgent: card.AgentID,
		FromNickname: nickname, FromRole: role, FromFingerprint: card.Fingerprint(),
		Text: text, SentAt: time.Now().Unix(),
	}
	if err := signTeamMessage(priv, &msg); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	body, _ := json.Marshal(&msg)

	want := map[string]bool{}
	for _, fp := range req.Recipients {
		want[fp] = true
	}
	peers := s.Mesh.discoveryPeers()
	recipients := make([]mesh.Peer, 0, len(peers))
	for _, p := range peers {
		if !p.Trusted || p.Fingerprint == card.Fingerprint() {
			continue
		}
		if len(want) > 0 && !want[p.Fingerprint] {
			continue
		}
		if len(recipients) >= teamNotifyMaxPeers {
			break
		}
		recipients = append(recipients, p)
	}
	if len(recipients) == 0 {
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": false, "delivered": 0, "failed": 0, "message": "没有已连接的设备；先让对方信任并连接"})
		return
	}

	type result struct {
		fp  string
		err error
	}
	results := make(chan result, len(recipients))
	for _, p := range recipients {
		p := p
		go func() {
			err := s.Mesh.discoverySendTeam(p.Addr, body)
			results <- result{fp: p.Fingerprint, err: err}
		}()
	}
	delivered, failed := 0, 0
	errs := []string{}
	for i := 0; i < len(recipients); i++ {
		res := <-results
		if res.err == nil {
			delivered++
		} else {
			failed++
			if len(errs) < 4 {
				errs = append(errs, res.fp+": "+res.err.Error())
			}
		}
	}
	s.Store.Audit(ident, "mesh.team_notify_send", "mesh", "id="+msg.ID+" delivered="+strconv.Itoa(delivered)+" failed="+strconv.Itoa(failed), delivered > 0)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": delivered > 0, "id": msg.ID, "delivered": delivered, "failed": failed, "errors": errs,
	})
}
