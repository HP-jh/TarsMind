package tmind

// mesh_handlers.go —— 移植自 TarsSecureGuard v5.8.0（MIT）的组网 HTTP 面。
//
//	GET  /api/mesh/status          组网状态 + 本机身份摘要
//	GET  /api/mesh/card            本节点能力卡（Ed25519 + ML-DSA 双签）
//	POST /api/mesh/join            登记对端能力卡
//	POST /api/mesh/task            准入一个任务信封（验签/防重放/等级校验）
//	GET  /api/mesh/members         已登记成员
//	GET  /api/mesh/discover        附近设备 + 本机身份
//	POST /api/mesh/discover/scan   立即广播一次
//	POST /api/mesh/trust           验签后按公钥指纹信任并登记
//	GET/POST /api/mesh/profile     昵称 / 角色
//	POST /api/mesh/access-key      生成或轮换团队访问密钥（明文只返回一次）
//	POST /api/mesh/schedule        资源调度（本地 DRF，Rust sidecar 可选）

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/HP-jh/TarsMind/internal/mesh"
)

type meshPeerView struct {
	Card         mesh.Card `json:"card"`
	Fingerprint  string    `json:"fingerprint"`
	Addr         string    `json:"addr"`
	LastSeen     int64     `json:"lastSeen"`
	Trusted      bool      `json:"trusted"`
	Connected    bool      `json:"connected"`
	Nickname     string    `json:"nickname,omitempty"`
	Role         string    `json:"role,omitempty"`
	ProfileValid bool      `json:"profileValid"`
}

func meshRoleLabel(role string) string {
	switch mesh.NormalizeRole(role) {
	case mesh.RoleOwner:
		return "老板"
	case mesh.RoleAdmin:
		return "管理员"
	default:
		return "员工"
	}
}

func (s *Server) meshRequire(w http.ResponseWriter) bool {
	if !s.Mesh.cfgSnapshot().Enabled {
		writeErr(w, http.StatusNotFound, "mesh 未启用（可在数据目录 mesh/config.json 设置 enabled=true）")
		return false
	}
	return true
}

func (s *Server) handleMeshStatus(w http.ResponseWriter, r *http.Request, _ Identity) {
	cfg := s.Mesh.cfgSnapshot()
	running, addr := s.Mesh.discoverySnapshot()
	disc := map[string]interface{}{"running": running, "addr": addr}
	if msg := s.Mesh.discoveryError(); msg != "" {
		disc["error"] = msg
	}
	card, err := s.Mesh.ownMeshCard()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	sidecarPath := mesh.LocateRustSidecar()
	path := sidecarPath
	available := false
	if path != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if _, err := (mesh.RustSidecar{Path: path}).Version(ctx); err == nil {
			available = true
		}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":            true,
		"enabled":       cfg.Enabled,
		"autoDiscover":  cfg.AutoDiscover,
		"requirePQ":     cfg.RequirePQ,
		"discoveryPort": cfg.DiscoveryPort,
		"discovery":     disc,
		"local": map[string]interface{}{
			"nodeId": card.NodeID, "agentId": card.AgentID, "level": card.Level,
			"endpoint": card.Endpoint, "fingerprint": card.Fingerprint(),
			"nickname": cfg.Nickname, "role": mesh.NormalizeRole(cfg.Role),
			"ownerFingerprint": cfg.OwnerFingerprint,
			"accessKeySet":     cfg.AccessKeyHint != "", "accessKeyHint": cfg.AccessKeyHint,
		},
		"members":  len(s.Mesh.hubRef().Members()),
		"sidecar":  map[string]interface{}{"available": available, "path": path},
		"protocol": map[string]string{"discover": mesh.DiscoveryMagic, "team": mesh.TeamMessageMagic, "task": mesh.TaskMagic},
	})
}

func (s *Server) handleMeshSchedule(w http.ResponseWriter, r *http.Request, _ Identity) {
	var req mesh.WireRequest
	if err := decodeBody(r, &req, 2<<20); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	now := time.Now()
	if req.NowMS > 0 {
		now = time.UnixMilli(req.NowMS)
	}
	engine := "go"
	response := map[string]interface{}{"ok": true, "engine": engine}
	if path := mesh.LocateRustSidecar(); path != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if result, err := (mesh.RustSidecar{Path: path}).Schedule(ctx, req); err == nil {
			response["engine"] = "rust"
			response["assignments"] = result.Assignments
			response["rejects"] = result.Rejects
			writeJSON(w, http.StatusOK, response)
			return
		} else {
			response["fallbackReason"] = err.Error()
		}
	}
	jobs := make([]mesh.Job, 0, len(req.Jobs))
	for _, j := range req.Jobs {
		jobs = append(jobs, j.ToJob())
	}
	assignments, rejects := mesh.Schedule(jobs, req.Offers, now)
	response["assignments"] = assignments
	response["rejects"] = rejects
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleMeshCard(w http.ResponseWriter, r *http.Request, _ Identity) {
	if !s.meshRequire(w) {
		return
	}
	card, err := s.Mesh.ownMeshCard()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, card)
}

func (s *Server) handleMeshJoin(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !s.meshRequire(w) {
		return
	}
	var card mesh.Card
	if err := decodeBody(r, &card, 64<<10); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid card: "+err.Error())
		return
	}
	if err := s.Mesh.hubRef().Register(&card); err != nil {
		s.Store.Audit(ident, "mesh.join_reject", "mesh", err.Error(), false)
		writeErr(w, http.StatusForbidden, err.Error())
		return
	}
	s.Store.Audit(ident, "mesh.join", "mesh", "node="+card.NodeID+" agent="+card.AgentID, true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "node": card.NodeID, "agent": card.AgentID})
}

func (s *Server) handleMeshTask(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !s.meshRequire(w) {
		return
	}
	var req struct {
		Envelope      mesh.Envelope `json:"envelope"`
		PayloadBase64 string        `json:"payloadBase64"`
	}
	if err := decodeBody(r, &req, 256<<10); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	var payload []byte
	if req.PayloadBase64 != "" {
		b, err := base64.StdEncoding.DecodeString(req.PayloadBase64)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "payloadBase64 非法")
			return
		}
		payload = b
	}
	if _, err := s.Mesh.hubRef().Accept(&req.Envelope, payload); err != nil {
		s.Store.Audit(ident, "mesh.task_reject", "mesh", err.Error(), false)
		writeErr(w, http.StatusForbidden, err.Error())
		return
	}
	s.Store.Audit(ident, "mesh.task_accept", "mesh", "id="+req.Envelope.ID+" from="+req.Envelope.FromNode+"/"+req.Envelope.FromAgent, true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "id": req.Envelope.ID, "accepted": true})
}

func (s *Server) handleMeshMembers(w http.ResponseWriter, r *http.Request, _ Identity) {
	if !s.meshRequire(w) {
		return
	}
	members := s.Mesh.hubRef().Members()
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "members": members, "count": len(members)})
}

func (s *Server) handleMeshDiscover(w http.ResponseWriter, r *http.Request, _ Identity) {
	cfg := s.Mesh.cfgSnapshot()
	enabled := cfg.Enabled
	resp := map[string]interface{}{
		"ok":            true,
		"enabled":       enabled,
		"autoDiscover":  cfg.AutoDiscover,
		"requirePQ":     cfg.RequirePQ,
		"discoveryPort": cfg.DiscoveryPort,
		"running":       false,
		"addr":          "",
		"local": map[string]interface{}{
			"nodeId": cfg.NodeID, "agentId": cfg.AgentID, "level": cfg.Level, "endpoint": cfg.Endpoint,
		},
		"peers": []meshPeerView{},
		"count": 0,
	}
	if !enabled {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	running, addr := s.Mesh.discoverySnapshot()
	resp["running"] = running
	resp["addr"] = addr
	if msg := s.Mesh.discoveryError(); msg != "" {
		resp["error"] = msg
	}
	if card, err := s.Mesh.ownMeshCard(); err == nil {
		resp["local"].(map[string]interface{})["fingerprint"] = card.Fingerprint()
	}
	hub := s.Mesh.hubRef()
	peers := s.Mesh.discoveryPeers()
	views := make([]meshPeerView, 0, len(peers))
	for _, p := range peers {
		views = append(views, meshPeerView{
			Card:         p.Card,
			Fingerprint:  p.Fingerprint,
			Addr:         p.Addr,
			LastSeen:     p.LastSeen.UnixMilli(),
			Trusted:      p.Trusted,
			Connected:    hub.Card(p.Card.NodeID, p.Card.AgentID) != nil,
			Nickname:     p.Nickname,
			Role:         p.Role,
			ProfileValid: p.ProfileValid,
		})
	}
	resp["peers"] = views
	resp["count"] = len(views)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleMeshDiscoverScan(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !s.meshRequire(w) {
		return
	}
	if !s.Mesh.discoveryScan() {
		writeErr(w, http.StatusServiceUnavailable, "自动发现正在启动或未启用，请稍等 1-2 秒再试")
		return
	}
	s.Store.Audit(ident, "mesh.discover_scan", "mesh", "manual scan", true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})
}

func (s *Server) handleMeshTrust(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !s.meshRequire(w) {
		return
	}
	var req struct {
		Card      mesh.Card `json:"card"`
		AccessKey string    `json:"accessKey"`
	}
	if err := decodeBody(r, &req, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid card: "+err.Error())
		return
	}
	// 团队访问密钥先于卡片验签：密钥错误只返回笼统提示，不泄露卡是否有效。
	if !s.Mesh.accessKeyValid(req.AccessKey) {
		writeErr(w, http.StatusForbidden, "访问密钥不正确，请向老板或管理员确认")
		return
	}
	cfg := s.Mesh.cfgSnapshot()
	if err := req.Card.VerifyWithPolicy(cfg.RequirePQ); err != nil {
		writeErr(w, http.StatusForbidden, "设备身份校验失败: "+err.Error())
		return
	}
	if req.Card.Expired(time.Now()) {
		writeErr(w, http.StatusForbidden, "设备身份卡已过期，请让对方重新打开代理")
		return
	}
	fp := req.Card.Fingerprint()
	if self, err := s.Mesh.ownMeshCard(); err == nil && self.Fingerprint() == fp {
		writeErr(w, http.StatusBadRequest, "不能把本机加为对端")
		return
	}

	added := false
	var capErr error
	_ = s.Mesh.setConfig(func(c *meshConfig) {
		found := false
		for _, existing := range c.TrustedFingerprints {
			if existing == fp {
				found = true
				break
			}
		}
		if !found && len(c.TrustedFingerprints) >= meshMaxTrusted {
			capErr = errTooManyPeers
			return
		}
		if !found {
			c.TrustedFingerprints = append(c.TrustedFingerprints, fp)
			added = true
		}
		// 第一次信任一位自称老板的设备时，把它的公钥指纹钉成团队老板指纹。
		if c.OwnerFingerprint == "" {
			for _, peer := range s.Mesh.discoveryPeers() {
				if peer.Fingerprint == fp && mesh.NormalizeRole(peer.Role) == mesh.RoleOwner {
					c.OwnerFingerprint = fp
					break
				}
			}
		}
	})
	if capErr != nil {
		writeErr(w, http.StatusBadRequest, "已信任设备数量达到上限")
		return
	}
	if err := s.Mesh.hubRef().Register(&req.Card); err != nil {
		writeErr(w, http.StatusForbidden, "设备登记失败: "+err.Error())
		return
	}
	s.Mesh.discMu.Lock()
	d := s.Mesh.disc
	s.Mesh.discMu.Unlock()
	if d != nil {
		d.SetTrusted(s.Mesh.cfgSnapshot().TrustedFingerprints)
	}
	if added {
		s.Store.Audit(ident, "mesh.trust", "mesh", "node="+req.Card.NodeID+" fp="+fp, true)
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "node": req.Card.NodeID, "fingerprint": fp})
}

var errTooManyPeers = &mesh.RejectError{Code: "too_many", Reason: "trusted limit"}

func (s *Server) handleMeshProfile(w http.ResponseWriter, r *http.Request, ident Identity) {
	if r.Method == http.MethodGet {
		cfg := s.Mesh.cfgSnapshot()
		card, err := s.Mesh.ownMeshCard()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		nickname := cfg.Nickname
		if nickname == "" {
			nickname = card.NodeID
		}
		role := mesh.NormalizeRole(cfg.Role)
		ownerFP := cfg.OwnerFingerprint
		if ownerFP == "" && role == mesh.RoleOwner {
			ownerFP = card.Fingerprint()
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"ok": true, "nodeId": card.NodeID, "agentId": card.AgentID,
			"nickname": nickname, "role": role, "roleLabel": meshRoleLabel(role),
			"fingerprint": card.Fingerprint(), "ownerFingerprint": ownerFP,
			"accessKeySet": cfg.AccessKeyHint != "", "accessKeyHint": cfg.AccessKeyHint,
			"canNotify": role == mesh.RoleOwner || role == mesh.RoleAdmin,
			"enabled":   cfg.Enabled,
		})
		return
	}
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "只支持 GET/POST")
		return
	}
	var req struct {
		Nickname string `json:"nickname"`
		Role     string `json:"role"`
	}
	if err := decodeBody(r, &req, 64<<10); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	nickname := strings.TrimSpace(req.Nickname)
	if nickname == "" || len([]rune(nickname)) > 32 || strings.ContainsAny(nickname, "\r\n") {
		writeErr(w, http.StatusBadRequest, "昵称需为 1-32 个字符，不能换行")
		return
	}
	role := mesh.NormalizeRole(req.Role)
	card, err := s.Mesh.ownMeshCard()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.Mesh.setConfig(func(c *meshConfig) {
		c.Nickname = nickname
		c.Role = role
		if role == mesh.RoleOwner {
			c.OwnerFingerprint = card.Fingerprint()
		}
	})
	s.Mesh.publishProfile()
	s.Store.Audit(ident, "mesh.profile", "mesh", "nickname="+nickname+" role="+role, true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "nickname": nickname, "role": role, "roleLabel": meshRoleLabel(role)})
}

func (s *Server) handleMeshAccessKey(w http.ResponseWriter, r *http.Request, ident Identity) {
	cfg := s.Mesh.cfgSnapshot()
	role := mesh.NormalizeRole(cfg.Role)
	if role != mesh.RoleOwner && role != mesh.RoleAdmin {
		writeErr(w, http.StatusForbidden, "只有老板或管理员能生成团队访问密钥")
		return
	}
	var req struct {
		Rotate bool `json:"rotate"`
	}
	_ = decodeBody(r, &req, 1<<10)
	if cfg.AccessKeyHint != "" && !req.Rotate {
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "alreadySet": true, "hint": cfg.AccessKeyHint})
		return
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		writeErr(w, http.StatusInternalServerError, "生成访问密钥失败")
		return
	}
	key := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(key))
	hash := hex.EncodeToString(sum[:])
	tail := key
	if len(tail) > 6 {
		tail = tail[len(tail)-6:]
	}
	_ = s.Mesh.setConfig(func(c *meshConfig) {
		c.AccessKeyHash = hash
		c.AccessKeyHint = tail
	})
	s.Store.Audit(ident, "mesh.access_key", "mesh", "rotated="+map[bool]string{true: "true", false: "false"}[cfg.AccessKeyHint != ""], true)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true, "accessKey": key, "hint": tail,
		"message": "访问密钥只显示这一次，请现在复制给要加入的同事。",
	})
}
