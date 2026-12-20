package tmind

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

func (s *Server) handlePersonaImport(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanAdmin(ident.Role) {
		writeErr(w, http.StatusForbidden, "admin role required")
		return
	}
	var in struct {
		Personas []Persona `json:"personas"`
		Source   string    `json:"source"`
	}
	if err := decodeBody(r, &in, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(in.Personas) == 0 {
		writeErr(w, http.StatusBadRequest, "personas is empty (expect gateway persona list)")
		return
	}
	added, updated := 0, 0
	for _, p := range in.Personas {
		if p.ID == "" || p.Name == "" {
			continue
		}
		found := false
		for i := range s.Personas {
			if s.Personas[i].ID == p.ID {
				s.Personas[i] = p
				updated++
				found = true
			}
		}
		if !found {
			s.Personas = append(s.Personas, p)
			added++
		}
	}
	s.Store.Audit(ident, "persona.import", in.Source, fmt.Sprintf("added=%d updated=%d", added, updated), true)
	writeJSON(w, 200, map[string]interface{}{"ok": true, "added": added, "updated": updated, "total": len(s.Personas), "note": "与网关内置字段对齐：ID/Name/Description/DefaultModules/DefaultConnectors/DefaultMCPTools/PreferredProviders/MemoryPrompt；网关新增字段需在 Persona 结构中扩展"})
}

func (s *Server) handleAgentTemplates(w http.ResponseWriter, r *http.Request, _ Identity) {
	writeJSON(w, 200, map[string]interface{}{"ok": true, "templates": AgentTemplates()})
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanAdmin(ident.Role) {
		writeErr(w, http.StatusForbidden, "admin role required")
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "entries": s.Store.AuditLog(200)})
}

// handleGatewayDiscover 探测本机 TarsSecureGuard 网关（只读公开接口，不读取或转发密钥）。
func (s *Server) handleGatewayDiscover(w http.ResponseWriter, r *http.Request, _ Identity) {
	base := strings.TrimRight(s.Gateway, "/")
	out := map[string]interface{}{"ok": true, "gateway": base, "reachable": false}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(base + "/health")
	if err != nil {
		out["note"] = "网关未响应（可稍后重试或检查地址）"
		writeJSON(w, 200, out)
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	out["status"] = resp.StatusCode
	if resp.StatusCode == 200 {
		var h map[string]interface{}
		if json.Unmarshal(body, &h) == nil {
			out["reachable"] = true
			if v, ok := h["version"]; ok {
				out["version"] = v
			}
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleProjects(w http.ResponseWriter, r *http.Request, ident Identity) {
	if r.Method == http.MethodPost {
		var in struct {
			Name        string `json:"name"`
			Positioning string `json:"positioning"`
			Template    string `json:"template"`
		}
		if err := decodeBody(r, &in, 1<<20); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		ws, err := s.Store.CreateProject(in.Name, in.Positioning, in.Template)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]interface{}{"ok": true, "id": ws.ID, "snapshot": ws.Snapshot()})
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "projects": s.Store.ListProjects()})
}

func (s *Server) handleProjectGet(w http.ResponseWriter, r *http.Request, _ Identity) {
	ws := s.Store.Get(r.PathValue("id"))
	if ws == nil {
		writeErr(w, http.StatusNotFound, "project not found")
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "snapshot": ws.Snapshot()})
}

func (s *Server) handleProjectDelete(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanAdmin(ident.Role) {
		writeErr(w, http.StatusForbidden, "admin role required")
		return
	}
	id := r.PathValue("id")
	ok := s.Store.DeleteProject(id)
	s.Store.Audit(ident, "project.delete", id, "删除项目", ok)
	if !ok {
		writeErr(w, http.StatusNotFound, "project not found")
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true})
}

// handleImportTMind 导入 .tmind（base64）为新项目。
func (s *Server) handleImportTMind(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanWrite(ident.Role) {
		writeErr(w, http.StatusForbidden, "role cannot edit")
		return
	}
	var in struct {
		DataBase64 string `json:"dataBase64"`
		Name       string `json:"name"`
	}
	if err := decodeBody(r, &in, 30<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	raw, err := base64.StdEncoding.DecodeString(in.DataBase64)
	if err != nil || len(raw) == 0 {
		writeErr(w, http.StatusBadRequest, "invalid base64 payload")
		return
	}
	c, err := Unpack(raw)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	ws, err := s.Store.ImportContainer(c)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.Store.Audit(ident, "project.import", ws.ID, in.Name, true)
	writeJSON(w, http.StatusCreated, map[string]interface{}{"ok": true, "id": ws.ID, "snapshot": ws.Snapshot()})
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request, ident Identity) {
	id := r.PathValue("id")
	c, err := s.Store.ExportContainer(id)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	data, err := Pack(c)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.Store.Audit(ident, "project.export", id, fmt.Sprintf("bytes=%d", len(data)), true)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+id+FileExt+`"`)
	w.WriteHeader(200)
	_, _ = w.Write(data)
}

func (s *Server) handleDoc(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in struct {
		BaseRev int    `json:"baseRev"`
		Doc     string `json:"doc"`
	}
	if err := decodeBody(r, &in, MaxDocBytes+4096); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ws, err := s.Store.UpdateDoc(r.PathValue("id"), ident, in.BaseRev, in.Doc)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "rev": ws.Rev, "docVersion": ws.DocVersion})
}

func (s *Server) handleMindmap(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in struct {
		BaseRev int     `json:"baseRev"`
		Mindmap Mindmap `json:"mindmap"`
	}
	if err := decodeBody(r, &in, 4<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ws, err := s.Store.UpdateMindmap(r.PathValue("id"), ident, in.BaseRev, in.Mindmap)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "rev": ws.Rev, "mindmapVersion": ws.MindmapVersion})
}

func (s *Server) handleNodeTypes(w http.ResponseWriter, r *http.Request, _ Identity) {
	writeJSON(w, 200, map[string]interface{}{"ok": true, "types": NodeTypeCatalog()})
}

func (s *Server) handleNodeAdd(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in Node
	if err := decodeBody(r, &in, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	n, err := s.Store.AddNode(r.PathValue("id"), ident, in)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	ws := s.Store.Get(r.PathValue("id"))
	writeJSON(w, 200, map[string]interface{}{"ok": true, "node": n, "rev": ws.Rev, "mindmapVersion": ws.MindmapVersion})
}

func (s *Server) handleNodePatch(w http.ResponseWriter, r *http.Request, ident Identity) {
	var p NodePatch
	if err := decodeBody(r, &p, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	n, err := s.Store.PatchNode(r.PathValue("id"), r.PathValue("nid"), ident, p)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	ws := s.Store.Get(r.PathValue("id"))
	writeJSON(w, 200, map[string]interface{}{"ok": true, "node": n, "rev": ws.Rev, "mindmapVersion": ws.MindmapVersion})
}

func (s *Server) handleNodeRun(w http.ResponseWriter, r *http.Request, ident Identity) {
	ctx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
	defer cancel()
	rec, simulated, err := s.runNodeReal(ctx, ident, r.PathValue("id"), r.PathValue("nid"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, http.StatusNotFound, "节点不存在")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ok := rec.Status != "failed"
	errText := rec.Error
	writeJSON(w, 200, map[string]interface{}{
		"ok": ok, "run": rec, "simulated": simulated, "echoed": !simulated && ok,
		"error": errText,
		"note":  "运行结果已回显到节点、时间轴与绑定群",
	})
}

func (s *Server) handleTimelineReorder(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in struct {
		BaseRev int      `json:"baseRev"`
		IDs     []string `json:"ids"`
	}
	if err := decodeBody(r, &in, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ws, err := s.Store.ReorderTimeline(r.PathValue("id"), ident, in.BaseRev, in.IDs)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "rev": ws.Rev, "timelineVersion": ws.TimelineVersion, "events": ws.Timeline.Events})
}

func (s *Server) handleTimelinePatch(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in struct {
		Milestone *bool   `json:"milestone"`
		Done      *bool   `json:"done"`
		At        *string `json:"at"`
		Title     *string `json:"title"`
	}
	if err := decodeBody(r, &in, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ev, err := s.Store.PatchTimelineEvent(r.PathValue("id"), r.PathValue("eid"), ident, in.Milestone, in.Done, in.At, in.Title)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "event": ev})
}

func (s *Server) handleHeartbeat(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in struct {
		Kind   string `json:"kind"`
		Title  string `json:"title"`
		NodeID string `json:"nodeId"`
	}
	if err := decodeBody(r, &in, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ev, err := s.Store.AddHeartbeat(r.PathValue("id"), ident.DisplayName, in.Kind, in.Title, in.NodeID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "event": ev})
}

func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request, ident Identity) {
	rev, err := parseRev(r.PathValue("rev"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid revision")
		return
	}
	ws, err := s.Store.RestoreRevision(r.PathValue("id"), rev, ident)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "rev": ws.Rev, "docVersion": ws.DocVersion})
}

func parseRev(s string) (int, error) {
	n := 0
	if s == "" {
		return 0, errors.New("empty")
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, errors.New("bad revision")
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}

func (s *Server) handleValidate(w http.ResponseWriter, r *http.Request, _ Identity) {
	probs := s.Store.ValidateProject(r.PathValue("id"))
	writeJSON(w, 200, map[string]interface{}{"ok": len(probs) == 0, "errors": probs})
}

func (s *Server) handleDocxExport(w http.ResponseWriter, r *http.Request, ident Identity) {
	ws := s.Store.Get(r.PathValue("id"))
	if ws == nil {
		writeErr(w, http.StatusNotFound, "project not found")
		return
	}
	data, err := ExportDocx(ExportMarkdownDoc(&Container{Doc: ws.Doc, Mindmap: ws.Mindmap}))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.Store.Audit(ident, "docx.export", ws.ID, fmt.Sprintf("bytes=%d", len(data)), true)
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
	w.Header().Set("X-TarsMind-Docx-Limitation", "minimal: paragraphs/headings only; no comments/revisions/images/fields")
	w.WriteHeader(200)
	_, _ = w.Write(data)
}

func (s *Server) handleDocxImport(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanWrite(ident.Role) {
		writeErr(w, http.StatusForbidden, "role cannot edit")
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, MaxFileBytes+1))
	if err != nil || len(data) == 0 || len(data) > MaxFileBytes {
		writeErr(w, http.StatusBadRequest, "invalid docx body")
		return
	}
	md, err := ImportDocx(data)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ws := s.Store.Get(r.PathValue("id"))
	if ws == nil {
		writeErr(w, http.StatusNotFound, "project not found")
		return
	}
	_, err = s.Store.UpdateDoc(ws.ID, ident, 0, ws.Doc+"\n\n"+md)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "markdown": md, "limitation": DocxLimitation})
}

func (s *Server) handleSelectPersona(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanWrite(ident.Role) {
		writeErr(w, http.StatusForbidden, "role cannot edit")
		return
	}
	var in struct {
		PersonaID string `json:"personaId"`
	}
	if err := decodeBody(r, &in, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var chosen *Persona
	for i := range s.Personas {
		if s.Personas[i].ID == in.PersonaID {
			chosen = &s.Personas[i]
		}
	}
	if chosen == nil {
		writeErr(w, http.StatusBadRequest, "persona not found")
		return
	}
	ws := s.Store.Get(r.PathValue("id"))
	if ws == nil {
		writeErr(w, http.StatusNotFound, "project not found")
		return
	}
	s.Store.mu.Lock()
	ws.PersonaID = chosen.ID
	ws.Rev++
	s.Store.addRevisionLocked(ws, "persona", "切换职业："+chosen.Name, ident.DisplayName, false)
	s.Store.persistLocked(ws)
	s.Store.mu.Unlock()
	writeJSON(w, 200, map[string]interface{}{"ok": true, "persona": chosen, "applied": map[string]interface{}{
		"modules": chosen.DefaultModules, "connectors": chosen.DefaultConnectors, "mcpTools": chosen.DefaultMCPTools,
		"modelPrefs": chosen.PreferredProviders, "memoryPrompt": chosen.MemoryPrompt,
	}})
}

// handleImportOldMindmap 兼容导入网关旧版 .mindmap.json。
func (s *Server) handleImportOldMindmap(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in struct {
		Data json.RawMessage `json:"data"`
	}
	if err := decodeBody(r, &in, 4<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	mm, err := ImportMindmapJSON(in.Data)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ws := s.Store.Get(r.PathValue("id"))
	if ws == nil {
		writeErr(w, http.StatusNotFound, "project not found")
		return
	}
	if _, err := s.Store.UpdateMindmap(ws.ID, ident, 0, mm); err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "nodes": len(mm.Nodes)})
}

func (s *Server) handleGroups(w http.ResponseWriter, r *http.Request, ident Identity) {
	id := r.PathValue("id")
	ws := s.Store.Get(id)
	if ws == nil {
		writeErr(w, http.StatusNotFound, "project not found")
		return
	}
	if r.Method == http.MethodPost {
		var in struct {
			Name    string   `json:"name"`
			Kind    string   `json:"kind"`
			Members []Member `json:"members"`
		}
		if err := decodeBody(r, &in, 1<<20); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		g, err := s.Store.AddGroup(id, ident, in.Name, in.Kind, in.Members)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]interface{}{"ok": true, "group": g})
		return
	}
	s.Store.mu.Lock()
	groups := nonNilGroups(ws.Groups)
	s.Store.mu.Unlock()
	writeJSON(w, 200, map[string]interface{}{"ok": true, "groups": groups})
}

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in struct {
		Text string `json:"text"`
	}
	if err := decodeBody(r, &in, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	msg, err := s.Store.PostMessage(r.PathValue("id"), r.PathValue("gid"), ident, in.Text)
	if msg == nil {
		writeStoreErr(w, err)
		return
	}
	ws := s.Store.Get(r.PathValue("id"))
	writeJSON(w, 200, map[string]interface{}{"ok": err == nil, "message": msg, "rev": ws.Rev, "error": errString(err)})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (s *Server) handleMessagesList(w http.ResponseWriter, r *http.Request, _ Identity) {
	ws := s.Store.Get(r.PathValue("id"))
	if ws == nil {
		writeErr(w, http.StatusNotFound, "project not found")
		return
	}
	s.Store.mu.Lock()
	msgs := append([]Message{}, ws.Messages[r.PathValue("gid")]...)
	s.Store.mu.Unlock()
	writeJSON(w, 200, map[string]interface{}{"ok": true, "messages": msgs})
}

func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request, ident Identity) {
	id := r.PathValue("id")
	if r.Method == http.MethodPost {
		var in struct {
			TemplateID string `json:"templateId"`
		}
		if err := decodeBody(r, &in, 1<<20); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		a, err := s.Store.DeployAgent(id, ident, in.TemplateID)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]interface{}{"ok": true, "agent": a})
		return
	}
	ws := s.Store.Get(id)
	if ws == nil {
		writeErr(w, http.StatusNotFound, "project not found")
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "agents": nonNilAgents(ws.Agents)})
}

func (s *Server) handleAgentDelete(w http.ResponseWriter, r *http.Request, ident Identity) {
	if err := s.Store.RemoveAgent(r.PathValue("id"), r.PathValue("aid"), ident); err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true})
}

func (s *Server) handleConnectors(w http.ResponseWriter, r *http.Request, ident Identity) {
	id := r.PathValue("id")
	if r.Method == http.MethodPost {
		var in struct {
			Kind    string `json:"kind"`
			Name    string `json:"name"`
			BaseURL string `json:"baseUrl"`
			APIKey  string `json:"apiKey"`
		}
		if err := decodeBody(r, &in, 1<<20); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		c, err := s.Store.SaveConnector(id, ident, Connector{Kind: in.Kind, Name: in.Name, BaseURL: in.BaseURL}, in.APIKey)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]interface{}{"ok": true, "connector": c, "note": "已保存配置（status=configured 不代表已连通）；请调用 probe 探活"})
		return
	}
	ws := s.Store.Get(id)
	if ws == nil {
		writeErr(w, http.StatusNotFound, "project not found")
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "connectors": ws.Connectors})
}

func (s *Server) handleConnectorProbe(w http.ResponseWriter, r *http.Request, ident Identity) {
	c, err := s.Store.ProbeConnector(r.PathValue("id"), r.PathValue("cid"), ident)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "connector": c, "reachable": c.Status == "reachable"})
}

func (s *Server) handleConnectorDelete(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanWrite(ident.Role) {
		writeErr(w, http.StatusForbidden, "role cannot edit")
		return
	}
	s.Store.mu.Lock()
	defer s.Store.mu.Unlock()
	ws := s.Store.Get(r.PathValue("id"))
	if ws == nil {
		writeErr(w, http.StatusNotFound, "project not found")
		return
	}
	cid := r.PathValue("cid")
	for i := range ws.Connectors {
		if ws.Connectors[i].ID == cid {
			ws.Connectors = append(ws.Connectors[:i], ws.Connectors[i+1:]...)
			ws.Rev++
			s.Store.persistLocked(ws)
			s.Store.Audit(ident, "connector.delete", cid, "remove connector", true)
			writeJSON(w, 200, map[string]interface{}{"ok": true})
			return
		}
	}
	writeErr(w, http.StatusNotFound, "connector not found")
}

// handleSSE 实时同步：所有客户端订阅同一项目的变更事件（带 rev 与事件类型）。
func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request, _ Identity) {
	id := r.PathValue("id")
	if s.Store.Get(id) == nil {
		writeErr(w, http.StatusNotFound, "project not found")
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	sub := s.Store.subscribe(id)
	defer s.Store.unsubscribe(id, sub)
	fmt.Fprintf(w, "event: hello\ndata: {\"rev\":%d}\n\n", s.Store.Get(id).Rev)
	fl.Flush()
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-sub.ch:
			b, _ := json.Marshal(ev)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, b)
			fl.Flush()
		case <-tick.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

// MCPTools 返回受限 MCP 工具清单（外部客户端可经 /api/mcp/call 驱动 TarsMind）。
func (s *Server) handleMCPTools(w http.ResponseWriter, r *http.Request, _ Identity) {
	tools := []map[string]interface{}{
		{"name": "tarsmind.project.get", "description": "读取项目快照", "input": map[string]string{"projectId": "string"}},
		{"name": "tarsmind.node.patch", "description": "更新节点状态/标题/输出", "input": map[string]string{"projectId": "string", "nodeId": "string", "status": "string?", "title": "string?"}},
		{"name": "tarsmind.timeline.reorder", "description": "按事件 ID 重排时间轴", "input": map[string]string{"projectId": "string", "ids": "string[]"}},
		{"name": "tarsmind.group.post", "description": "向群发送消息或群命令", "input": map[string]string{"projectId": "string", "groupId": "string", "text": "string"}},
		{"name": "tarsmind.tool.call", "description": "调用系统目录中的端点（受角色校验与审计约束）", "input": map[string]string{"projectId": "string", "systemId": "string", "function": "string"}},
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "tools": tools, "note": "受限工具集：所有写操作执行角色校验并写入审计日志"})
}

func (s *Server) handleMCPCall(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in struct {
		Tool      string   `json:"tool"`
		ProjectID string   `json:"projectId"`
		NodeID    string   `json:"nodeId"`
		Status    string   `json:"status"`
		Title     string   `json:"title"`
		IDs       []string `json:"ids"`
		GroupID   string   `json:"groupId"`
		Text      string   `json:"text"`
		SystemID  string   `json:"systemId"`
		Function  string   `json:"function"`
	}
	if err := decodeBody(r, &in, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ws := s.Store.Get(in.ProjectID)
	if ws == nil {
		writeErr(w, http.StatusNotFound, "project not found")
		return
	}
	switch in.Tool {
	case "tarsmind.project.get":
		writeJSON(w, 200, map[string]interface{}{"ok": true, "snapshot": ws.Snapshot()})
	case "tarsmind.node.patch":
		if !CanWrite(ident.Role) {
			s.Store.Audit(ident, "mcp.node.patch", in.NodeID, "forbidden", false)
			writeErr(w, http.StatusForbidden, "role cannot edit")
			return
		}
		p := NodePatch{}
		if in.Status != "" {
			st := in.Status
			p.Status = &st
		}
		if in.Title != "" {
			tt := in.Title
			p.Title = &tt
		}
		n, err := s.Store.PatchNode(in.ProjectID, in.NodeID, ident, p)
		s.Store.Audit(ident, "mcp.node.patch", in.NodeID, in.Status, err == nil)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]interface{}{"ok": true, "node": n})
	case "tarsmind.timeline.reorder":
		ws2, err := s.Store.ReorderTimeline(in.ProjectID, ident, 0, in.IDs)
		s.Store.Audit(ident, "mcp.timeline.reorder", in.ProjectID, fmt.Sprintf("n=%d", len(in.IDs)), err == nil)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]interface{}{"ok": true, "rev": ws2.Rev})
	case "tarsmind.group.post":
		msg, err := s.Store.PostMessage(in.ProjectID, in.GroupID, ident, in.Text)
		s.Store.Audit(ident, "mcp.group.post", in.GroupID, msgAction(msg), err == nil)
		if msg == nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]interface{}{"ok": err == nil, "message": msg, "error": errString(err)})
	case "tarsmind.tool.call":
		writeJSON(w, 200, s.invokeSystem(ident, in.ProjectID, in.SystemID, in.Function, in.NodeID))
	default:
		writeErr(w, http.StatusBadRequest, "unknown tool: "+in.Tool)
	}
}

func msgAction(m *Message) string {
	if m == nil {
		return ""
	}
	if m.Action != "" {
		return m.Action
	}
	return "chat"
}

// invokeSystem 执行系统目录中的功能：已接入的能力执行真实动作，其余仅返回端点映射并明确标注 mapped-only。
func (s *Server) invokeSystem(ident Identity, pid, systemID, fn, nodeID string) map[string]interface{} {
	var entry *SystemEntry
	for _, e := range DefaultCatalog() {
		if e.ID == systemID {
			cp := e
			entry = &cp
		}
	}
	if entry == nil {
		return map[string]interface{}{"ok": false, "error": "unknown system: " + systemID}
	}
	res := map[string]interface{}{"ok": true, "system": entry.ID, "function": fn, "mode": "mapped-only", "callers": entry.Callers, "roles": entry.Roles, "runtime": entry.Runtime}
	switch systemID {
	case "timeline":
		if ev, err := s.Store.AddHeartbeat(pid, ident.DisplayName, "heartbeat", "系统调用："+fn, nodeID); err == nil {
			res["mode"] = "executed"
			res["event"] = ev
		}
	case "groups":
		if ws := s.Store.Get(pid); ws != nil && len(ws.Groups) > 0 {
			if msg, err := s.Store.PostMessage(pid, ws.Groups[0].ID, ident, "/help"); msg == nil && err != nil {
				res["error"] = err.Error()
			} else {
				res["mode"] = "mapped-only"
				res["note"] = "群命令请直接向 /groups/{gid}/messages 发送 /node /update /run /choice"
			}
		}
	case "gateway":
		res["endpoint"] = strings.TrimRight(s.Gateway, "/")
		res["note"] = "网关端点由调用方凭据访问；此处不转发任何密钥"
	}
	s.Store.Audit(ident, "system.invoke", systemID+":"+fn, "mode="+fmt.Sprint(res["mode"]), true)
	return res
}

// Keep imports used if handlers trimmed in future builds.
var _ = os.ErrNotExist
var _ = time.Second
