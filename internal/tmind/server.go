package tmind

import (
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

//go:embed web
var webFS embed.FS

// Server 是 TarsMind 本地单二进制 HTTP 服务（REST + SSE + 内嵌前端）。
type Server struct {
	Store    *Store
	Mesh     *MeshService
	Platform *Platform
	Token    string
	Mode     string // standalone / gateway-embedded
	Gateway  string // 已连接或探测中的网关地址
	Version  string
	Personas []Persona
	DataDir  string // 数据目录（用于写入 OpenClaw 桥接令牌等本机凭据文件）
	LocalURL string // 本机监听地址（如 http://127.0.0.1:18892），供 OpenClaw / 助手 MCP 配置使用
	mux      *http.ServeMux
	orgMu    sync.Mutex // 协作组织规划/周期/复盘运行锁
}

// NewServer 初始化服务；数据目录不存在时自动创建并生成高强度随机访问令牌（0600）。
func NewServer(dataDir, token, gatewayURL string) (*Server, error) {
	st, err := NewStore(filepath.Join(dataDir, "store"))
	if err != nil {
		return nil, err
	}
	if token == "" {
		token = os.Getenv("TARS_MIND_TOKEN")
	}
	if token == "" {
		token = loadOrCreateToken(dataDir)
	}
	if token == "" {
		return nil, errors.New("无法创建访问令牌")
	}
	mode := "standalone"
	if os.Getenv("TARS_MIND_EMBED") == "1" {
		mode = "gateway-embedded"
	}
	if gatewayURL == "" {
		gatewayURL = os.Getenv("TARS_MIND_GATEWAY")
	}
	if gatewayURL == "" {
		gatewayURL = "http://127.0.0.1:18889"
	}
	meshSvc, err := NewMeshService(dataDir, func(ident Identity, action, target, detail string, ok bool) {
		st.Audit(ident, action, target, detail, ok)
	})
	if err != nil {
		return nil, err
	}
	plat, err := NewPlatform(dataDir)
	if err != nil {
		return nil, err
	}
	st.agentName = func(id string) string {
		if a, ok := plat.getAgent(id); ok {
			return a.Name
		}
		return ""
	}
	s := &Server{Store: st, Mesh: meshSvc, Platform: plat, Token: token, Mode: mode, Gateway: gatewayURL, Version: Version, Personas: BuiltinPersonas(), DataDir: dataDir, LocalURL: "http://127.0.0.1:18892"}
	s.routes()
	return s, nil
}

func loadOrCreateToken(dataDir string) string {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return ""
	}
	p := filepath.Join(dataDir, "access-key.txt")
	if b, err := os.ReadFile(p); err == nil {
		t := strings.TrimSpace(string(b))
		if len(t) >= 24 {
			return t
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	tok := "tm_" + base64.RawURLEncoding.EncodeToString(buf)
	if err := os.WriteFile(p, []byte(tok+"\n"), 0o600); err != nil {
		return ""
	}
	return tok
}

func (s *Server) Handler() http.Handler { return s.withSecurity(s.mux) }

func (s *Server) routes() {
	m := http.NewServeMux()
	s.mux = m
	m.HandleFunc("GET /api/health", s.hPublic(s.handleHealth))
	m.HandleFunc("GET /api/info", s.hPublic(s.handleHealth))
	m.HandleFunc("GET /api/client/bootstrap", s.hPublic(s.handleBootstrap))
	m.HandleFunc("GET /api/identity/me", s.hAuthed(s.handleIdentityMe))
	m.HandleFunc("GET /api/catalog", s.hAuthed(s.handleCatalog))
	m.HandleFunc("GET /api/personas", s.hAuthed(s.handlePersonas))
	m.HandleFunc("POST /api/personas/import", s.hAuthed(s.handlePersonaImport))
	m.HandleFunc("GET /api/agent-templates", s.hAuthed(s.handleAgentTemplates))
	m.HandleFunc("GET /api/audit", s.hAuthed(s.handleAudit))
	m.HandleFunc("GET /api/node-types", s.hAuthed(s.handleNodeTypes))
	m.HandleFunc("GET /api/gateway/discover", s.hAuthed(s.handleGatewayDiscover))
	m.HandleFunc("GET /api/mcp/tools", s.hAuthed(s.handleMCPTools))
	m.HandleFunc("POST /api/mcp/call", s.hAuthed(s.handleMCPCall))

	// 多设备组网（移植自 TarsSecureGuard v5.8.0，MIT）
	m.HandleFunc("GET /api/mesh/status", s.hAuthed(s.handleMeshStatus))
	m.HandleFunc("POST /api/mesh/schedule", s.hAuthed(s.handleMeshSchedule))
	m.HandleFunc("GET /api/mesh/card", s.hAuthed(s.handleMeshCard))
	m.HandleFunc("POST /api/mesh/join", s.hAuthed(s.handleMeshJoin))
	m.HandleFunc("POST /api/mesh/task", s.hAuthed(s.handleMeshTask))
	m.HandleFunc("GET /api/mesh/members", s.hAuthed(s.handleMeshMembers))
	m.HandleFunc("GET /api/mesh/discover", s.hAuthed(s.handleMeshDiscover))
	m.HandleFunc("POST /api/mesh/discover/scan", s.hAuthed(s.handleMeshDiscoverScan))
	m.HandleFunc("POST /api/mesh/trust", s.hAuthed(s.handleMeshTrust))
	m.HandleFunc("GET /api/mesh/profile", s.hAuthed(s.handleMeshProfile))
	m.HandleFunc("POST /api/mesh/profile", s.hAuthed(s.handleMeshProfile))
	m.HandleFunc("POST /api/mesh/access-key", s.hAuthed(s.handleMeshAccessKey))
	m.HandleFunc("POST /api/mesh/notify/send", s.hAuthed(s.handleMeshNotifySend))
	m.HandleFunc("GET /api/mesh/inbox", s.hAuthed(s.handleMeshInbox))
	m.HandleFunc("POST /api/mesh/inbox/read", s.hAuthed(s.handleMeshInboxRead))
	m.HandleFunc("GET /api/mesh/tasks", s.hAuthed(s.handleMeshTasks))
	m.HandleFunc("POST /api/mesh/tasks/dispatch", s.hAuthed(s.handleMeshTaskDispatch))
	m.HandleFunc("POST /api/mesh/tasks/receipt", s.hAuthed(s.handleMeshTaskReceipt))
	m.HandleFunc("POST /api/mesh/tasks/verdict", s.hAuthed(s.handleMeshTaskVerdict))

	m.HandleFunc("GET /api/projects", s.hAuthed(s.handleProjects))
	m.HandleFunc("POST /api/projects", s.hAuthed(s.handleProjects))
	m.HandleFunc("POST /api/projects/import-tmind", s.hAuthed(s.handleImportTMind))
	m.HandleFunc("GET /api/projects/{id}", s.hAuthed(s.handleProjectGet))
	m.HandleFunc("DELETE /api/projects/{id}", s.hAuthed(s.handleProjectDelete))
	m.HandleFunc("GET /api/projects/{id}/export.tmind", s.hAuthed(s.handleExport))
	m.HandleFunc("POST /api/projects/{id}/doc", s.hAuthed(s.handleDoc))
	m.HandleFunc("PUT /api/projects/{id}/mindmap", s.hAuthed(s.handleMindmap))
	m.HandleFunc("POST /api/projects/{id}/nodes", s.hAuthed(s.handleNodeAdd))
	m.HandleFunc("POST /api/projects/{id}/nodes/{nid}/patch", s.hAuthed(s.handleNodePatch))
	m.HandleFunc("POST /api/projects/{id}/nodes/{nid}/run", s.hAuthed(s.handleNodeRun))
	m.HandleFunc("GET /api/projects/{id}/snapshots", s.hAuthed(s.handleMapSnapshots))
	m.HandleFunc("POST /api/projects/{id}/snapshots", s.hAuthed(s.handleMapSnapshotCreate))
	m.HandleFunc("GET /api/projects/{id}/snapshots/{sid}", s.hAuthed(s.handleMapSnapshotGet))
	m.HandleFunc("POST /api/projects/{id}/snapshots/{sid}/rollback", s.hAuthed(s.handleMapRollback))
	m.HandleFunc("POST /api/projects/{id}/map/test", s.hAuthed(s.handleMapTest))
	m.HandleFunc("POST /api/projects/{id}/map/apply", s.hAuthed(s.handleMapApply))
	m.HandleFunc("POST /api/projects/{id}/map/optimize", s.hAuthed(s.handleMapOptimize))
	m.HandleFunc("POST /api/projects/{id}/timeline/reorder", s.hAuthed(s.handleTimelineReorder))
	m.HandleFunc("PATCH /api/projects/{id}/timeline/{eid}", s.hAuthed(s.handleTimelinePatch))
	m.HandleFunc("POST /api/projects/{id}/heartbeat", s.hAuthed(s.handleHeartbeat))
	m.HandleFunc("POST /api/projects/{id}/revisions/{rev}/restore", s.hAuthed(s.handleRestore))
	m.HandleFunc("POST /api/projects/{id}/validate", s.hAuthed(s.handleValidate))
	m.HandleFunc("POST /api/projects/{id}/docx/export", s.hAuthed(s.handleDocxExport))
	m.HandleFunc("POST /api/projects/{id}/docx/import", s.hAuthed(s.handleDocxImport))
	m.HandleFunc("POST /api/projects/{id}/persona", s.hAuthed(s.handleSelectPersona))
	m.HandleFunc("POST /api/projects/{id}/import-mindmap", s.hAuthed(s.handleImportOldMindmap))
	m.HandleFunc("GET /api/projects/{id}/groups", s.hAuthed(s.handleGroups))
	m.HandleFunc("POST /api/projects/{id}/groups", s.hAuthed(s.handleGroups))
	m.HandleFunc("POST /api/projects/{id}/groups/{gid}/messages", s.hAuthed(s.handleMessages))
	m.HandleFunc("GET /api/projects/{id}/groups/{gid}/messages", s.hAuthed(s.handleMessagesList))
	m.HandleFunc("GET /api/projects/{id}/agents", s.hAuthed(s.handleAgents))
	m.HandleFunc("POST /api/projects/{id}/agents", s.hAuthed(s.handleAgents))
	m.HandleFunc("DELETE /api/projects/{id}/agents/{aid}", s.hAuthed(s.handleAgentDelete))
	m.HandleFunc("GET /api/projects/{id}/connectors", s.hAuthed(s.handleConnectors))
	m.HandleFunc("POST /api/projects/{id}/connectors", s.hAuthed(s.handleConnectors))
	m.HandleFunc("POST /api/projects/{id}/connectors/{cid}/probe", s.hAuthed(s.handleConnectorProbe))
	m.HandleFunc("DELETE /api/projects/{id}/connectors/{cid}", s.hAuthed(s.handleConnectorDelete))
	m.HandleFunc("GET /api/projects/{id}/events", s.hAuthed(s.handleSSE))
	s.orgRoutes(m)
	s.kbRoutes(m)
	s.openclawRoutes(m)
	s.platformRoutes(m)

	sub, _ := fs.Sub(webFS, "web")
	fileServer := http.FileServer(http.FS(sub))
	m.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == "/" {
			p = "/index.html"
		}
		if _, err := fs.Stat(sub, strings.TrimPrefix(p, "/")); err != nil {
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(p, ".js") {
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		}
		if strings.HasSuffix(p, ".css") {
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		}
		if strings.HasSuffix(p, ".webmanifest") {
			w.Header().Set("Content-Type", "application/manifest+json")
		}
		fileServer.ServeHTTP(w, r)
	})
}

func (s *Server) withSecurity(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'")
		next.ServeHTTP(w, r)
	})
}

func isLoopback(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// identityFrom 解析请求身份：独立模式为本地管理员；嵌入模式信任网关传入的角色头。
func (s *Server) identityFrom(r *http.Request) Identity {
	if s.Mode == "gateway-embedded" {
		role := r.Header.Get("X-TarsMind-Role")
		if RoleRank(role) == 0 {
			role = "guest"
		}
		name := r.Header.Get("X-TarsMind-User")
		if name == "" {
			name = "gateway-user"
		}
		dn := r.Header.Get("X-TarsMind-Display")
		if dn == "" {
			dn = name
		}
		return Identity{ID: name, Name: name, DisplayName: dn, Role: role, Teams: []string{"gateway"}, Tenant: "gateway", Mode: "gateway-embedded", Guest: role == "guest"}
	}
	mode := "standalone"
	if r.Header.Get("X-TSG-Client") != "" {
		mode = r.Header.Get("X-TSG-Client")
	}
	role := "global_admin"
	// 本地管理员可切换一个“预览角色”体验多用户权限（不能借此提权，只降不升）。
	if vr := r.Header.Get("X-TarsMind-View-Role"); vr != "" && vr != "global_admin" && RoleRank(vr) > 0 {
		role = vr
		return Identity{ID: "u-view-" + vr, Name: vr, DisplayName: "预览角色（" + vr + "）", Role: vr, Teams: []string{"local"}, Tenant: "local", Mode: mode, Guest: vr == "guest"}
	}
	return Identity{ID: "u-local-admin", Name: "admin", DisplayName: "本地管理员", Role: role, Teams: []string{"local"}, Tenant: "local", Mode: mode}
}

func (s *Server) authorized(r *http.Request) bool {
	tok := r.Header.Get("X-TarsMind-Token")
	if tok == "" {
		if a := r.Header.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
			tok = strings.TrimPrefix(a, "Bearer ")
		}
	}
	if tok == "" {
		if c, err := r.Cookie("tmind_token"); err == nil {
			tok = c.Value
		}
	}
	if tok == "" {
		return false
	}
	// 常量时间比较，避免时序侧信道。
	diff := len(tok) ^ len(s.Token)
	n := len(tok)
	if len(s.Token) > n {
		n = len(s.Token)
	}
	for i := 0; i < n; i++ {
		var a, b byte
		if i < len(tok) {
			a = tok[i]
		}
		if i < len(s.Token) {
			b = s.Token[i]
		}
		diff |= int(a ^ b)
	}
	return diff == 0
}

func (s *Server) hPublic(fn func(http.ResponseWriter, *http.Request, Identity)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fn(w, r, s.identityFrom(r))
	}
}

func (s *Server) hAuthed(fn func(http.ResponseWriter, *http.Request, Identity)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authorized(r) {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		fn(w, r, s.identityFrom(r))
	}
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]interface{}{"ok": false, "error": msg})
}

func writeStoreErr(w http.ResponseWriter, err error) {
	var cf *ErrConflict
	var fb *ErrForbidden
	switch {
	case errors.As(err, &cf):
		writeJSON(w, http.StatusConflict, map[string]interface{}{"ok": false, "error": cf.Error(), "conflict": true, "rev": cf.Got})
	case errors.As(err, &fb):
		writeJSON(w, http.StatusForbidden, map[string]interface{}{"ok": false, "error": fb.Error()})
	case errors.Is(err, os.ErrNotExist):
		writeErr(w, http.StatusNotFound, err.Error())
	default:
		writeErr(w, http.StatusBadRequest, err.Error())
	}
}

func decodeBody(r *http.Request, v interface{}, maxBytes int64) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil {
		return err
	}
	if int64(len(body)) > maxBytes {
		return errors.New("请求体过大")
	}
	if len(body) == 0 {
		return nil
	}
	return json.Unmarshal(body, v)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request, _ Identity) {
	mode := s.Mode
	if r.Header.Get("X-TarsMind-Embed") == "1" || r.Header.Get("X-TSG-Embed") == "1" {
		mode = "gateway-embedded"
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "app": AppName, "version": s.Version, "positioning": Positioning, "mode": mode, "formats": []string{FileExt, "mindmap.json"}, "ts": Now()})
}

// handleBootstrap 仅回环可访问：给本机前端的同源引导接口，返回访问令牌（不写日志）。
func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !isLoopback(r.RemoteAddr) {
		writeErr(w, http.StatusForbidden, "bootstrap only allowed from loopback")
		return
	}
	if o := r.Header.Get("Origin"); o != "" {
		host := r.Host
		if !strings.HasSuffix(o, "://"+host) {
			writeErr(w, http.StatusForbidden, "cross-origin bootstrap denied")
			return
		}
	}
	mode := s.Mode
	if r.Header.Get("X-TarsMind-Embed") == "1" || r.Header.Get("X-TSG-Embed") == "1" {
		mode = "gateway-embedded"
	}
	writeJSON(w, 200, map[string]interface{}{
		"ok": true, "token": s.Token, "apiBase": "", "mode": mode, "version": s.Version,
		"positioning": Positioning, "identity": ident, "gateway": s.Gateway,
	})
}

func (s *Server) handleIdentityMe(w http.ResponseWriter, r *http.Request, ident Identity) {
	caps := []string{"edit", "mindmap", "timeline", "groups", "docx", "export", "sse"}
	if CanAdmin(ident.Role) {
		caps = append(caps, "admin", "agents", "connectors", "audit", "delete")
	}
	if CanRun(ident.Role) {
		caps = append(caps, "run")
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "identity": ident, "clientMode": ident.Mode, "capabilities": caps,
		"teams": ident.Teams, "modules": []string{"editor", "mindmap", "timeline", "groups", "agents", "connectors", "docx", "org"}, "gateway": s.Gateway})
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request, _ Identity) {
	writeJSON(w, 200, map[string]interface{}{"ok": true, "systems": DefaultCatalog()})
}

func (s *Server) handlePersonas(w http.ResponseWriter, r *http.Request, _ Identity) {
	writeJSON(w, 200, map[string]interface{}{"ok": true, "personas": s.Personas, "builtin": BuiltinPersonas()})
}
