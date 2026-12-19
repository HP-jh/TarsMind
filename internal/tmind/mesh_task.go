package tmind

// mesh_task.go —— 移植自 TarsSecureGuard v5.8.0（MIT）的派工单闭环。
//
//	GET  /api/mesh/tasks             我的派工单（自己派的 + 派给自己的）
//	POST /api/mesh/tasks/dispatch    派一张工单（老板/管理员）
//	POST /api/mesh/tasks/receipt     接单/回执（被派工的一方）
//	POST /api/mesh/tasks/verdict     验收/退回（派工的一方）
//
// 传输复用发现器 UDP socket（TSG-TASK/1），消息用 mesh 私钥签名，接收端只认
// Hub 内已信任设备；如本机钉了 ownerFingerprint，只接受老板设备派来的工单。

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/HP-jh/TarsMind/internal/mesh"
)

const (
	taskTitleMaxRunes  = 60
	taskDetailMaxRunes = 1000
	taskTextMaxRunes   = 500
	taskStoreMax       = 200
	taskMaxSkew        = 10 * time.Minute
	taskMaxRecipients  = 32
)

const (
	taskAssigned = "assigned"
	taskRunning  = "running"
	taskWaiting  = "waiting"
	taskDone     = "done"
	taskRejected = "rejected"
)

// meshTask 工单本体，字段与 TSG-TASK/1 线协议一致。
type meshTask struct {
	ID       string `json:"id"`
	MsgID    string `json:"msgId"`
	Seq      int    `json:"seq"`
	Kind     string `json:"kind"` // dispatch | receipt | verdict
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	State    string `json:"state"`
	FromNode string `json:"fromNode"`
	FromNick string `json:"fromNickname"`
	FromRole string `json:"fromRole"`
	FromFP   string `json:"fromFingerprint"`
	ToNode   string `json:"toNode"`
	ToNick   string `json:"toNickname"`
	ToFP     string `json:"toFingerprint"`
	Text     string `json:"text"`
	SentAt   int64  `json:"sentAt"`
	Sig      []byte `json:"sig"`
}

type meshTaskRecord struct {
	meshTask
	Direction string `json:"direction"` // out | in
	UpdatedAt int64  `json:"updatedAt"`
}

func (t *meshTask) canonical() ([]byte, error) {
	cp := *t
	cp.Sig = nil
	return json.Marshal(&cp)
}

func signMeshTask(priv ed25519.PrivateKey, t *meshTask) error {
	if t == nil || len(priv) != ed25519.PrivateKeySize {
		return errors.New("工单或私钥为空")
	}
	b, err := t.canonical()
	if err != nil {
		return err
	}
	t.Sig = ed25519.Sign(priv, b)
	return nil
}

func verifyMeshTask(card *mesh.Card, t *meshTask) error {
	if card == nil || t == nil {
		return errors.New("缺少发送方设备身份")
	}
	if t.FromNode != card.NodeID || t.FromFP != card.Fingerprint() {
		return errors.New("发送方与设备身份不一致")
	}
	if len(t.Sig) != ed25519.SignatureSize {
		return errors.New("工单签名长度非法")
	}
	b, err := t.canonical()
	if err != nil {
		return err
	}
	if !ed25519.Verify(ed25519.PublicKey(card.PubKey), b, t.Sig) {
		return errors.New("工单签名不匹配")
	}
	return nil
}

func meshTaskStateValid(state string) bool {
	switch state {
	case taskAssigned, taskRunning, taskWaiting, taskDone, taskRejected:
		return true
	}
	return false
}

func (m *MeshService) taskPath() string { return filepath.Join(m.dir, "team-tasks.json") }

func (m *MeshService) loadTaskLocked() {
	if m.taskSeen == nil {
		m.taskSeen = map[string]bool{}
	}
	b, err := os.ReadFile(m.taskPath())
	if err != nil {
		m.taskLoaded = true
		return
	}
	var stored []meshTaskRecord
	if json.Unmarshal(b, &stored) != nil {
		m.taskLoaded = true
		return
	}
	if len(stored) > taskStoreMax {
		stored = stored[len(stored)-taskStoreMax:]
	}
	m.tasks = stored
	for _, r := range stored {
		m.taskSeen[r.ID+"|"+r.Kind] = true
	}
	m.taskLoaded = true
}

func (m *MeshService) saveTaskLocked() {
	if err := writeFileAtomic(m.taskPath(), mustJSONBytes(m.tasks), 0o600); err != nil {
		m.logfMsg("[mesh] 写工单账本失败: %v", err)
	}
}

func (m *MeshService) taskTrimLocked() {
	if len(m.tasks) <= taskStoreMax {
		return
	}
	sort.SliceStable(m.tasks, func(i, j int) bool { return m.tasks[i].UpdatedAt < m.tasks[j].UpdatedAt })
	m.tasks = m.tasks[len(m.tasks)-taskStoreMax:]
}

func (m *MeshService) taskFindLocked(id string) *meshTaskRecord {
	for i := range m.tasks {
		if m.tasks[i].ID == id {
			return &m.tasks[i]
		}
	}
	return nil
}

func (m *MeshService) taskNextSeqLocked() int {
	best := 0
	for _, r := range m.tasks {
		if r.Direction == "out" && r.Seq > best {
			best = r.Seq
		}
	}
	return best%99 + 1
}

func (m *MeshService) taskList() ([]meshTaskRecord, map[string]int) {
	m.taskMu.Lock()
	defer m.taskMu.Unlock()
	if !m.taskLoaded {
		m.loadTaskLocked()
	}
	out := append([]meshTaskRecord(nil), m.tasks...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	counts := map[string]int{taskAssigned: 0, taskRunning: 0, taskWaiting: 0, taskDone: 0, taskRejected: 0}
	for _, r := range out {
		counts[r.State]++
	}
	return out, counts
}

func (m *MeshService) taskAppendDispatch(t meshTask) int {
	m.taskMu.Lock()
	defer m.taskMu.Unlock()
	if !m.taskLoaded {
		m.loadTaskLocked()
	}
	if m.taskFindLocked(t.ID) != nil {
		return 0
	}
	t.Seq = m.taskNextSeqLocked()
	m.tasks = append(m.tasks, meshTaskRecord{meshTask: t, Direction: "out", UpdatedAt: time.Now().Unix()})
	m.taskSeen[t.ID+"|"+t.Kind] = true
	m.taskTrimLocked()
	m.saveTaskLocked()
	return t.Seq
}

func (m *MeshService) taskUpsertDispatch(from meshTask, direction string) bool {
	m.taskMu.Lock()
	defer m.taskMu.Unlock()
	if !m.taskLoaded {
		m.loadTaskLocked()
	}
	if m.taskFindLocked(from.ID) != nil {
		return false
	}
	from.State = taskAssigned
	m.tasks = append(m.tasks, meshTaskRecord{meshTask: from, Direction: direction, UpdatedAt: time.Now().Unix()})
	m.taskSeen[from.ID+"|"+from.Kind] = true
	m.taskTrimLocked()
	m.saveTaskLocked()
	return true
}

func (m *MeshService) taskApplyReply(id, kind, state, text string) bool {
	m.taskMu.Lock()
	defer m.taskMu.Unlock()
	if !m.taskLoaded {
		m.loadTaskLocked()
	}
	r := m.taskFindLocked(id)
	if r == nil {
		return false
	}
	if meshTaskStateValid(state) {
		r.State = state
	}
	if text != "" {
		r.Text = text
	}
	if kind != "" {
		r.Kind = kind
	}
	r.UpdatedAt = time.Now().Unix()
	m.saveTaskLocked()
	return true
}

func (m *MeshService) taskGet(id string) (meshTaskRecord, bool) {
	m.taskMu.Lock()
	defer m.taskMu.Unlock()
	if !m.taskLoaded {
		m.loadTaskLocked()
	}
	r := m.taskFindLocked(id)
	if r == nil {
		return meshTaskRecord{}, false
	}
	return *r, true
}

func (m *MeshService) taskSeenOrMark(id, kind string) bool {
	m.taskMu.Lock()
	defer m.taskMu.Unlock()
	if !m.taskLoaded {
		m.loadTaskLocked()
	}
	key := id + "|" + kind
	if m.taskSeen[key] {
		return true
	}
	m.taskSeen[key] = true
	return false
}

func newMeshTaskID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (m *MeshService) peerByFingerprint(fp string) *mesh.Peer {
	for _, p := range m.discoveryPeers() {
		if p.Fingerprint == fp {
			cp := p
			return &cp
		}
	}
	return nil
}

func (m *MeshService) taskCardByNode(nodeID string) *mesh.Card {
	for _, c := range m.hubRef().Members() {
		if c.NodeID == nodeID {
			cp := c
			return &cp
		}
	}
	return nil
}

// taskAcceptMessage 是接收端唯一准入入口，UDP 回调与测试共用。
func (m *MeshService) taskAcceptMessage(t meshTask) error {
	cfg := m.cfgSnapshot()
	if !cfg.Enabled {
		return errors.New("mesh 未启用")
	}
	if t.ID == "" || t.MsgID == "" {
		return errors.New("工单缺少 id")
	}
	if !meshTaskStateValid(t.State) {
		return errors.New("工单状态非法")
	}
	now := time.Now().Unix()
	diff := now - t.SentAt
	if diff < 0 {
		diff = -diff
	}
	if diff > int64(taskMaxSkew/time.Second) {
		return errors.New("工单时间超出允许范围")
	}
	card := m.taskCardByNode(t.FromNode)
	if card == nil {
		return errors.New("发送方不是已信任设备")
	}
	if err := verifyMeshTask(card, &t); err != nil {
		return err
	}
	own := m.ownFingerprint()
	if own == "" {
		return errors.New("本机设备身份不可用")
	}
	switch t.Kind {
	case "dispatch":
		if t.ToFP != own {
			return errors.New("这张工单不是派给本机的")
		}
		if owner := m.ownerFingerprint(); owner != "" && owner != t.FromFP {
			return errors.New("这张工单不是来自本机钉住的老板设备")
		}
		if m.taskSeenOrMark(t.ID, t.Kind) {
			return nil
		}
		m.taskUpsertDispatch(t, "in")
		m.audit(meshDaemonIdentity(), "mesh.task_recv", "id="+t.ID+" from="+t.FromNode, true)
		return nil
	case "receipt":
		// 回执由执行设备（从设备）签发给派工设备（主设备）。
		// 校验：来的设备必须是本机派出的这张工单的目标设备，且本机是派工方。
		if t.State != taskRunning && t.State != taskWaiting {
			return errors.New("回执状态只能是执行中或待验收")
		}
		rec, ok := m.taskGet(t.ID)
		if !ok || rec.Direction != "out" || rec.FromFP != own || rec.ToFP != t.FromFP {
			return errors.New("这张回执与任何已派出的工单都不匹配")
		}
		if m.taskSeenOrMark(t.MsgID, t.Kind) {
			return nil
		}
		if !m.taskApplyReply(t.ID, "receipt", t.State, t.Text) {
			return errors.New("没有对应的派工单")
		}
		m.audit(meshDaemonIdentity(), "mesh.task_receipt_recv", "id="+t.ID+" state="+t.State, true)
		return nil
	case "verdict":
		// 验收结果由派工方（主设备）签发给执行设备（从设备）。
		if t.State != taskDone && t.State != taskRejected {
			return errors.New("验收状态只能是已完成或已退回")
		}
		rec, ok := m.taskGet(t.ID)
		if !ok || rec.Direction != "in" || rec.ToFP != own || rec.FromFP != t.FromFP {
			return errors.New("这张验收结果与任何派给本机的工单都不匹配")
		}
		if m.taskSeenOrMark(t.MsgID, t.Kind) {
			return nil
		}
		if !m.taskApplyReply(t.ID, "verdict", t.State, t.Text) {
			return errors.New("没有对应的派工单")
		}
		m.audit(meshDaemonIdentity(), "mesh.task_verdict_recv", "id="+t.ID+" state="+t.State, true)
		return nil
	}
	return errors.New("未知的工单类型: " + t.Kind)
}

func (m *MeshService) taskUDPHandler(payload []byte, _ net.Addr) {
	var t meshTask
	if err := json.Unmarshal(payload, &t); err != nil {
		m.logfMsg("[mesh] 收到非法派工单: %v", err)
		return
	}
	if err := m.taskAcceptMessage(t); err != nil {
		m.logfMsg("[mesh] 拒收派工单: %v", err)
	}
}

// ---------- HTTP 处理器 ----------

func (s *Server) handleMeshTasks(w http.ResponseWriter, r *http.Request, _ Identity) {
	cfg := s.Mesh.cfgSnapshot()
	if !cfg.Enabled {
		writeErr(w, http.StatusNotFound, "mesh 未启用")
		return
	}
	tasks, counts := s.Mesh.taskList()
	role := mesh.NormalizeRole(cfg.Role)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true, "tasks": tasks, "counts": counts,
		"canDispatch": role == mesh.RoleOwner || role == mesh.RoleAdmin,
		"labels": map[string]string{
			taskAssigned: "已派工", taskRunning: "执行中", taskWaiting: "待验收",
			taskDone: "已完成", taskRejected: "已退回",
		},
	})
}

func (s *Server) handleMeshTaskDispatch(w http.ResponseWriter, r *http.Request, ident Identity) {
	cfg := s.Mesh.cfgSnapshot()
	if !cfg.Enabled {
		writeErr(w, http.StatusNotFound, "mesh 未启用")
		return
	}
	role := mesh.NormalizeRole(cfg.Role)
	nickname := cfg.Nickname
	if role != mesh.RoleOwner && role != mesh.RoleAdmin {
		writeErr(w, http.StatusForbidden, "只有老板或管理员能派工")
		return
	}
	var req struct {
		Title  string `json:"title"`
		Detail string `json:"detail"`
		To     string `json:"to"` // 目标设备指纹；空 = 所有已连接设备
	}
	if err := decodeBody(r, &req, 64<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	title := strings.TrimSpace(req.Title)
	detail := strings.TrimSpace(req.Detail)
	if title == "" || len([]rune(title)) > taskTitleMaxRunes {
		writeErr(w, http.StatusBadRequest, "工单标题需为 1-60 个字符")
		return
	}
	if len([]rune(detail)) > taskDetailMaxRunes {
		writeErr(w, http.StatusBadRequest, "工单说明最多 1000 个字符")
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
	peers := s.Mesh.discoveryPeers()
	targets := make([]mesh.Peer, 0, len(peers))
	for _, p := range peers {
		if !p.Trusted || p.Fingerprint == card.Fingerprint() {
			continue
		}
		if req.To != "" && p.Fingerprint != req.To {
			continue
		}
		if len(targets) >= taskMaxRecipients {
			break
		}
		targets = append(targets, p)
	}
	if len(targets) == 0 {
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": false, "delivered": 0, "message": "没有已连接的设备；先让对方信任并连接"})
		return
	}
	delivered, failed := 0, 0
	seq := 0
	ids := []string{}
	errs := []string{}
	for _, p := range targets {
		t := meshTask{
			ID: newMeshTaskID(), MsgID: newMeshTaskID(), Kind: "dispatch",
			Title: title, Detail: detail, State: taskAssigned,
			FromNode: card.NodeID, FromNick: nickname, FromRole: role, FromFP: card.Fingerprint(),
			ToNode: p.Card.NodeID, ToNick: p.Nickname, ToFP: p.Fingerprint,
			SentAt: time.Now().Unix(),
		}
		if err := signMeshTask(priv, &t); err != nil {
			failed++
			continue
		}
		body, _ := json.Marshal(&t)
		if err := s.Mesh.discoverySendTask(p.Addr, body); err != nil {
			failed++
			if len(errs) < 4 {
				errs = append(errs, p.Fingerprint+": "+err.Error())
			}
			continue
		}
		got := s.Mesh.taskAppendDispatch(t)
		if got == 0 {
			failed++
			errs = append(errs, p.Fingerprint+": 本机工单账本写入失败")
			continue
		}
		delivered++
		ids = append(ids, t.ID)
		if seq == 0 {
			seq = got
		}
	}
	if delivered == 0 {
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": false, "delivered": 0, "failed": failed, "errors": errs, "message": "没有送达任何设备"})
		return
	}
	s.Store.Audit(ident, "mesh.task_dispatch", "mesh", "ids="+strings.Join(ids, ",")+" delivered="+strconv.Itoa(delivered)+" failed="+strconv.Itoa(failed), true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "id": ids[0], "seq": seq, "delivered": delivered, "failed": failed, "errors": errs})
}

func (s *Server) handleMeshTaskReceipt(w http.ResponseWriter, r *http.Request, ident Identity) {
	cfg := s.Mesh.cfgSnapshot()
	if !cfg.Enabled {
		writeErr(w, http.StatusNotFound, "mesh 未启用")
		return
	}
	var req struct {
		ID    string `json:"id"`
		State string `json:"state"` // running | waiting
		Text  string `json:"text"`
	}
	if err := decodeBody(r, &req, 64<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	state := strings.TrimSpace(req.State)
	if state != taskRunning && state != taskWaiting {
		writeErr(w, http.StatusBadRequest, "回执状态只能是执行中或待验收")
		return
	}
	text := strings.TrimSpace(req.Text)
	if len([]rune(text)) > taskTextMaxRunes {
		writeErr(w, http.StatusBadRequest, "回执最多 500 个字符")
		return
	}
	tasks, _ := s.Mesh.taskList()
	var rec *meshTaskRecord
	for i := range tasks {
		if tasks[i].ID == req.ID {
			rec = &tasks[i]
			break
		}
	}
	if rec == nil || rec.Direction != "in" {
		writeErr(w, http.StatusNotFound, "没有这张派给自己的工单")
		return
	}
	ownFP := s.Mesh.ownFingerprint()
	if ownFP == "" || rec.ToFP != ownFP {
		writeErr(w, http.StatusForbidden, "这张工单不是派给本机的")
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
	nickname := cfg.Nickname
	if nickname == "" {
		nickname = card.NodeID
	}
	t := meshTask{
		ID: rec.ID, MsgID: newMeshTaskID(), Kind: "receipt",
		Title: rec.Title, Detail: rec.Detail, State: state, Text: text,
		FromNode: card.NodeID, FromNick: nickname, FromRole: mesh.NormalizeRole(cfg.Role), FromFP: card.Fingerprint(),
		ToNode: rec.FromNode, ToNick: rec.FromNick, ToFP: rec.FromFP,
		SentAt: time.Now().Unix(),
	}
	if err := signMeshTask(priv, &t); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	body, _ := json.Marshal(&t)
	peer := s.Mesh.peerByFingerprint(rec.FromFP)
	if peer == nil {
		writeErr(w, http.StatusConflict, "派工设备当前不在线，回执等它上线后再发")
		return
	}
	if err := s.Mesh.discoverySendTask(peer.Addr, body); err != nil {
		writeErr(w, http.StatusBadGateway, "回执没发出去: "+err.Error())
		return
	}
	s.Mesh.taskApplyReply(rec.ID, "receipt", state, text)
	s.Store.Audit(ident, "mesh.task_receipt", "mesh", "id="+rec.ID+" state="+state, true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "id": rec.ID, "state": state})
}

func (s *Server) handleMeshTaskVerdict(w http.ResponseWriter, r *http.Request, ident Identity) {
	cfg := s.Mesh.cfgSnapshot()
	if !cfg.Enabled {
		writeErr(w, http.StatusNotFound, "mesh 未启用")
		return
	}
	var req struct {
		ID     string `json:"id"`
		Accept bool   `json:"accept"`
		Note   string `json:"note"`
	}
	if err := decodeBody(r, &req, 64<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	note := strings.TrimSpace(req.Note)
	if len([]rune(note)) > taskTextMaxRunes {
		writeErr(w, http.StatusBadRequest, "验收意见最多 500 个字符")
		return
	}
	tasks, _ := s.Mesh.taskList()
	var rec *meshTaskRecord
	for i := range tasks {
		if tasks[i].ID == req.ID {
			rec = &tasks[i]
			break
		}
	}
	if rec == nil || rec.Direction != "out" {
		writeErr(w, http.StatusNotFound, "没有这张自己派出的工单")
		return
	}
	if rec.State != taskWaiting && rec.State != taskRunning && rec.State != taskRejected {
		writeErr(w, http.StatusConflict, "这张工单当前不在可验收状态")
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
	nickname := cfg.Nickname
	if nickname == "" {
		nickname = card.NodeID
	}
	state := taskRejected
	if req.Accept {
		state = taskDone
	}
	t := meshTask{
		ID: rec.ID, MsgID: newMeshTaskID(), Kind: "verdict",
		Title: rec.Title, Detail: rec.Detail, State: state, Text: note,
		FromNode: card.NodeID, FromNick: nickname, FromRole: mesh.NormalizeRole(cfg.Role), FromFP: card.Fingerprint(),
		ToNode: rec.ToNode, ToNick: rec.ToNick, ToFP: rec.ToFP,
		SentAt: time.Now().Unix(),
	}
	if err := signMeshTask(priv, &t); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	body, _ := json.Marshal(&t)
	peer := s.Mesh.peerByFingerprint(rec.ToFP)
	if peer == nil {
		writeErr(w, http.StatusConflict, "执行设备当前不在线，验收结果先记在本机，等它上线后再同步")
		return
	}
	if err := s.Mesh.discoverySendTask(peer.Addr, body); err != nil {
		writeErr(w, http.StatusBadGateway, "验收结果没发出去: "+err.Error())
		return
	}
	s.Mesh.taskApplyReply(rec.ID, "verdict", state, note)
	action := "mesh.task_verdict"
	if req.Accept {
		action = "mesh.task_accept"
	}
	s.Store.Audit(ident, action, "mesh", "id="+rec.ID+" state="+state, true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "id": rec.ID, "state": state})
}
