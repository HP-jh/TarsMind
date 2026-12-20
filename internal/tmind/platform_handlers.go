package tmind

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// 平台层 HTTP API：模型提供商 / MCP Host / 智能体 / 链路 / 网关密钥绑定 / MCP Server 入口。

func (s *Server) platformRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/platform/overview", s.hAuthed(s.handlePlatformOverview))
	m.HandleFunc("GET /api/models", s.hAuthed(s.handleModels))
	m.HandleFunc("POST /api/models", s.hAuthed(s.handleModelSave))
	m.HandleFunc("DELETE /api/models/{id}", s.hAuthed(s.handleModelDelete))
	m.HandleFunc("POST /api/models/{id}/probe", s.hAuthed(s.handleModelProbe))
	m.HandleFunc("POST /api/models/{id}/chat", s.hAuthed(s.handleModelChat))
	m.HandleFunc("GET /api/mcp/servers", s.hAuthed(s.handleMCPServers))
	m.HandleFunc("POST /api/mcp/servers", s.hAuthed(s.handleMCPServerSave))
	m.HandleFunc("DELETE /api/mcp/servers/{id}", s.hAuthed(s.handleMCPServerDelete))
	m.HandleFunc("POST /api/mcp/servers/{id}/discover", s.hAuthed(s.handleMCPServerDiscover))
	m.HandleFunc("POST /api/mcp/servers/{id}/invoke", s.hAuthed(s.handleMCPServerInvoke))
	m.HandleFunc("GET /api/agents", s.hAuthed(s.handlePlatformAgents))
	m.HandleFunc("POST /api/agents", s.hAuthed(s.handlePlatformAgentSave))
	m.HandleFunc("DELETE /api/agents/{id}", s.hAuthed(s.handlePlatformAgentDelete))
	m.HandleFunc("POST /api/agents/{id}/chat", s.hAuthed(s.handlePlatformAgentChat))
	m.HandleFunc("GET /api/agents/{id}/messages", s.hAuthed(s.handlePlatformAgentMessages))
	m.HandleFunc("GET /api/chains", s.hAuthed(s.handleChains))
	m.HandleFunc("POST /api/chains", s.hAuthed(s.handleChainSave))
	m.HandleFunc("DELETE /api/chains/{id}", s.hAuthed(s.handleChainDelete))
	m.HandleFunc("POST /api/chains/{id}/run", s.hAuthed(s.handleChainRun))
	m.HandleFunc("GET /api/gateway/binding", s.hAuthed(s.handleGatewayBinding))
	m.HandleFunc("POST /api/gateway/binding", s.hAuthed(s.handleGatewayBindingSave))
	m.HandleFunc("POST /api/gateway/binding/probe", s.hAuthed(s.handleGatewayBindingProbe))
	m.HandleFunc("POST /mcp", s.handleMCPProtocol)
}

func (s *Server) handlePlatformOverview(w http.ResponseWriter, r *http.Request, ident Identity) {
	st := s.Platform.Snapshot()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true, "version": Version, "models": len(st.Models), "mcpServers": len(st.Servers),
		"agents": len(st.Agents), "chains": len(st.Chains), "gatewayStatus": st.GatewayStatus,
	})
}

// ---- 模型提供商 ----

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request, ident Identity) {
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "models": s.Platform.Snapshot().Models})
}

func (s *Server) handleModelSave(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanWrite(ident.Role) {
		writeErr(w, http.StatusForbidden, "当前角色只读")
		return
	}
	var in struct {
		ID           string  `json:"id"`
		Name         string  `json:"name"`
		Kind         string  `json:"kind"`
		BaseURL      string  `json:"baseUrl"`
		Model        string  `json:"model"`
		APIKey       string  `json:"apiKey"`
		ClearKey     bool    `json:"clearKey"`
		PriceInPerM  float64 `json:"priceInPerM"`
		PriceOutPerM float64 `json:"priceOutPerM"`
	}
	if err := decodeBody(r, &in, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.BaseURL = strings.TrimSpace(in.BaseURL)
	in.Model = strings.TrimSpace(in.Model)
	in.Kind = normalizeModelKind(in.Kind)
	if in.Kind != "openai" && in.Kind != "anthropic" {
		writeErr(w, http.StatusBadRequest, "kind 仅支持 openai / anthropic")
		return
	}
	if in.BaseURL == "" || !(strings.HasPrefix(in.BaseURL, "http://") || strings.HasPrefix(in.BaseURL, "https://")) {
		writeErr(w, http.StatusBadRequest, "baseUrl 必须是 http(s) 地址")
		return
	}
	if in.Model == "" || in.Name == "" {
		writeErr(w, http.StatusBadRequest, "name 与 model 不能为空")
		return
	}
	if in.PriceInPerM < 0 || in.PriceOutPerM < 0 {
		writeErr(w, http.StatusBadRequest, "模型单价不能为负数（单位：美元 / 百万 token，0 表示未配置）")
		return
	}
	s.Platform.mu.Lock()
	defer s.Platform.mu.Unlock()
	idx := -1
	for i := range s.Platform.state.Models {
		if s.Platform.state.Models[i].ID == in.ID && in.ID != "" {
			idx = i
		}
	}
	if in.ID == "" {
		in.ID = randID("mdl", 6)
	}
	var prev ModelProvider
	if idx >= 0 {
		prev = s.Platform.state.Models[idx]
	}
	m := ModelProvider{ID: in.ID, Name: in.Name, Kind: in.Kind, BaseURL: in.BaseURL, Model: in.Model, PriceInPerM: in.PriceInPerM, PriceOutPerM: in.PriceOutPerM, CreatedAt: prev.CreatedAt, Status: "configured"}
	if m.CreatedAt == "" {
		m.CreatedAt = nowStamp()
	}
	if in.ClearKey {
		m.KeySealed, m.KeyMasked, m.HasKey = "", "", false
	} else if in.APIKey != "" {
		sealed, err := s.Platform.box.seal(in.APIKey)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "密钥加密失败")
			return
		}
		m.KeySealed, m.KeyMasked, m.HasKey = sealed, maskKey(in.APIKey), true
	} else {
		m.KeySealed, m.KeyMasked, m.HasKey = prev.KeySealed, prev.KeyMasked, prev.HasKey
	}
	if idx >= 0 {
		s.Platform.state.Models[idx] = m
	} else {
		s.Platform.state.Models = append(s.Platform.state.Models, m)
	}
	if err := s.Platform.persistLocked(); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存失败: "+err.Error())
		return
	}
	out := m
	out.KeySealed = ""
	s.Store.Audit(ident, "model.save", m.ID, m.Name+" / "+m.Kind+" / "+m.BaseURL, true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "model": out})
}

func (s *Server) handleModelDelete(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanWrite(ident.Role) {
		writeErr(w, http.StatusForbidden, "当前角色只读")
		return
	}
	id := r.PathValue("id")
	s.Platform.mu.Lock()
	found := false
	for i := range s.Platform.state.Models {
		if s.Platform.state.Models[i].ID == id {
			s.Platform.state.Models = append(s.Platform.state.Models[:i], s.Platform.state.Models[i+1:]...)
			found = true
			break
		}
	}
	if found {
		_ = s.Platform.persistLocked()
	}
	s.Platform.mu.Unlock()
	if !found {
		writeErr(w, http.StatusNotFound, "模型提供商不存在")
		return
	}
	s.Store.Audit(ident, "model.delete", id, "", true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})
}

func (s *Server) handleModelProbe(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanWrite(ident.Role) {
		writeErr(w, http.StatusForbidden, "当前角色只读")
		return
	}
	id := r.PathValue("id")
	p, ok := s.Platform.getModel(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "模型提供商不存在")
		return
	}
	key, err := s.Platform.decryptModelKey(p)
	status, errText := "reachable", ""
	if err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		_, err = probeProvider(ctx, p, key)
	}
	if err != nil {
		status, errText = "unreachable", err.Error()
	}
	s.Platform.mu.Lock()
	for i := range s.Platform.state.Models {
		if s.Platform.state.Models[i].ID == id {
			s.Platform.state.Models[i].Status = status
			s.Platform.state.Models[i].LastProbe = nowStamp()
			s.Platform.state.Models[i].LastError = errText
		}
	}
	_ = s.Platform.persistLocked()
	s.Platform.mu.Unlock()
	s.Store.Audit(ident, "model.probe", id, status+" "+snippetText(errText, 120), status == "reachable")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": false, "status": status, "error": errText})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "status": status})
}

func (s *Server) handleModelChat(w http.ResponseWriter, r *http.Request, ident Identity) {
	id := r.PathValue("id")
	p, ok := s.Platform.getModel(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "模型提供商不存在")
		return
	}
	var in struct {
		Messages []LLMMessage `json:"messages"`
		Prompt   string       `json:"prompt"`
		Model    string       `json:"model"`
		System   string       `json:"system"`
	}
	if err := decodeBody(r, &in, 2<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	msgs := in.Messages
	if in.System != "" {
		msgs = append([]LLMMessage{{Role: "system", Content: in.System}}, msgs...)
	}
	if in.Prompt != "" {
		msgs = append(msgs, LLMMessage{Role: "user", Content: in.Prompt})
	}
	if len(msgs) == 0 {
		writeErr(w, http.StatusBadRequest, "messages 或 prompt 不能为空")
		return
	}
	key, err := s.Platform.decryptModelKey(p)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	reply, err := callModel(ctx, p, key, in.Model, msgs, nil)
	if err != nil {
		s.Store.Audit(ident, "model.chat", id, "error: "+snippetText(err.Error(), 120), false)
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	s.Store.Audit(ident, "model.chat", id, "model="+reply.RawModel, true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "reply": reply})
}

// ---- MCP Host ----

func (s *Server) handleMCPServers(w http.ResponseWriter, r *http.Request, ident Identity) {
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "servers": s.Platform.Snapshot().Servers})
}

func (s *Server) handleMCPServerSave(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanWrite(ident.Role) {
		writeErr(w, http.StatusForbidden, "当前角色只读")
		return
	}
	var in MCPServer
	if err := decodeBody(r, &in, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Transport = strings.ToLower(strings.TrimSpace(in.Transport))
	if in.Name == "" {
		writeErr(w, http.StatusBadRequest, "name 不能为空")
		return
	}
	if in.Transport == "" {
		in.Transport = "http"
	}
	if in.Transport != "http" && in.Transport != "stdio" {
		writeErr(w, http.StatusBadRequest, "transport 仅支持 http / stdio")
		return
	}
	if in.Transport == "http" && !strings.HasPrefix(in.URL, "http://") && !strings.HasPrefix(in.URL, "https://") {
		writeErr(w, http.StatusBadRequest, "HTTP MCP 需要合法的 http(s) url")
		return
	}
	if in.Transport == "stdio" && strings.TrimSpace(in.Command) == "" {
		writeErr(w, http.StatusBadRequest, "stdio MCP 需要 command")
		return
	}
	s.Platform.mu.Lock()
	defer s.Platform.mu.Unlock()
	idx := -1
	if in.ID != "" {
		for i := range s.Platform.state.Servers {
			if s.Platform.state.Servers[i].ID == in.ID {
				idx = i
			}
		}
	}
	if in.ID == "" {
		in.ID = randID("mcp", 6)
	}
	in.Tools = nil
	in.Status = "configured"
	in.LastError = ""
	in.LastProbe = ""
	if in.CreatedAt == "" {
		in.CreatedAt = nowStamp()
	}
	if idx >= 0 {
		in.CreatedAt = s.Platform.state.Servers[idx].CreatedAt
		s.Platform.state.Servers[idx] = in
	} else {
		s.Platform.state.Servers = append(s.Platform.state.Servers, in)
	}
	if err := s.Platform.persistLocked(); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存失败: "+err.Error())
		return
	}
	s.Store.Audit(ident, "mcp.save", in.ID, in.Name+" / "+in.Transport, true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "server": in})
}

func (s *Server) handleMCPServerDelete(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanWrite(ident.Role) {
		writeErr(w, http.StatusForbidden, "当前角色只读")
		return
	}
	id := r.PathValue("id")
	s.Platform.mu.Lock()
	found := false
	for i := range s.Platform.state.Servers {
		if s.Platform.state.Servers[i].ID == id {
			s.Platform.state.Servers = append(s.Platform.state.Servers[:i], s.Platform.state.Servers[i+1:]...)
			found = true
			break
		}
	}
	if found {
		_ = s.Platform.persistLocked()
	}
	s.Platform.mu.Unlock()
	if !found {
		writeErr(w, http.StatusNotFound, "MCP 服务器不存在")
		return
	}
	s.Store.Audit(ident, "mcp.delete", id, "", true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})
}

func (s *Server) handleMCPServerDiscover(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanWrite(ident.Role) {
		writeErr(w, http.StatusForbidden, "当前角色只读")
		return
	}
	id := r.PathValue("id")
	srv, ok := s.Platform.getServer(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "MCP 服务器不存在")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	_ = discoverMCPServer(ctx, &srv)
	s.Platform.mu.Lock()
	for i := range s.Platform.state.Servers {
		if s.Platform.state.Servers[i].ID == id {
			s.Platform.state.Servers[i].Tools = srv.Tools
			s.Platform.state.Servers[i].Status = srv.Status
			s.Platform.state.Servers[i].LastProbe = srv.LastProbe
			s.Platform.state.Servers[i].LastError = srv.LastError
		}
	}
	_ = s.Platform.persistLocked()
	s.Platform.mu.Unlock()
	s.Store.Audit(ident, "mcp.discover", id, fmt.Sprintf("status=%s tools=%d", srv.Status, len(srv.Tools)), srv.Status == "connected")
	if srv.Status != "connected" {
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": false, "server": srv, "error": srv.LastError})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "server": srv})
}

func (s *Server) handleMCPServerInvoke(w http.ResponseWriter, r *http.Request, ident Identity) {
	id := r.PathValue("id")
	srv, ok := s.Platform.getServer(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "MCP 服务器不存在")
		return
	}
	var in struct {
		Tool      string                 `json:"tool"`
		Arguments map[string]interface{} `json:"arguments"`
	}
	if err := decodeBody(r, &in, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.Tool == "" {
		writeErr(w, http.StatusBadRequest, "tool 不能为空")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	out, err := callMCPTool(ctx, srv, in.Tool, in.Arguments)
	s.Store.Audit(ident, "mcp.invoke", id+"/"+in.Tool, fmt.Sprintf("ok=%v", err == nil), err == nil)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": false, "output": out, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "output": out})
}

// ---- 平台智能体 ----

func (s *Server) handlePlatformAgents(w http.ResponseWriter, r *http.Request, ident Identity) {
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "agents": s.Platform.Snapshot().Agents})
}

func (s *Server) handlePlatformAgentSave(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanWrite(ident.Role) {
		writeErr(w, http.StatusForbidden, "当前角色只读")
		return
	}
	var in PlatformAgent
	if err := decodeBody(r, &in, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || in.ProviderID == "" {
		writeErr(w, http.StatusBadRequest, "name 与 providerId 不能为空")
		return
	}
	if _, ok := s.Platform.getModel(in.ProviderID); !ok {
		writeErr(w, http.StatusBadRequest, "providerId 对应的模型提供商不存在")
		return
	}
	if strings.TrimSpace(in.SystemPrompt) == "" {
		in.SystemPrompt = "你是 TarsMind 中的智能体，请用简洁、可执行的方式回答。"
	}
	s.Platform.mu.Lock()
	defer s.Platform.mu.Unlock()
	idx := -1
	if in.ID != "" {
		for i := range s.Platform.state.Agents {
			if s.Platform.state.Agents[i].ID == in.ID {
				idx = i
			}
		}
	}
	if in.ID == "" {
		in.ID = randID("agt", 6)
	}
	if in.CreatedAt == "" {
		in.CreatedAt = nowStamp()
	}
	if idx >= 0 {
		in.CreatedAt = s.Platform.state.Agents[idx].CreatedAt
		s.Platform.state.Agents[idx] = in
	} else {
		s.Platform.state.Agents = append(s.Platform.state.Agents, in)
	}
	if err := s.Platform.persistLocked(); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存失败: "+err.Error())
		return
	}
	s.Store.Audit(ident, "agent.save", in.ID, in.Name, true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "agent": in})
}

func (s *Server) handlePlatformAgentDelete(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanWrite(ident.Role) {
		writeErr(w, http.StatusForbidden, "当前角色只读")
		return
	}
	id := r.PathValue("id")
	s.Platform.mu.Lock()
	found := false
	for i := range s.Platform.state.Agents {
		if s.Platform.state.Agents[i].ID == id {
			s.Platform.state.Agents = append(s.Platform.state.Agents[:i], s.Platform.state.Agents[i+1:]...)
			found = true
			break
		}
	}
	if found {
		_ = s.Platform.persistLocked()
	}
	s.Platform.mu.Unlock()
	if !found {
		writeErr(w, http.StatusNotFound, "智能体不存在")
		return
	}
	s.Store.Audit(ident, "agent.delete", id, "", true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})
}

func (s *Server) handlePlatformAgentChat(w http.ResponseWriter, r *http.Request, ident Identity) {
	id := r.PathValue("id")
	var in struct {
		Prompt    string `json:"prompt"`
		SessionID string `json:"sessionId"`
	}
	if err := decodeBody(r, &in, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	res, err := s.runAgent(ctx, ident, id, in.SessionID, in.Prompt)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "result": res})
}

func (s *Server) handlePlatformAgentMessages(w http.ResponseWriter, r *http.Request, ident Identity) {
	id := r.PathValue("id")
	sessionID := r.URL.Query().Get("sessionId")
	s.Platform.mu.RLock()
	defer s.Platform.mu.RUnlock()
	out := []ChatMessage{}
	for sid, msgs := range s.Platform.state.Chats {
		if sessionID != "" && sid != sessionID {
			continue
		}
		for _, m := range msgs {
			if m.AgentID == id {
				out = append(out, m)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "messages": out})
}

// ---- 链路 ----

func (s *Server) handleChains(w http.ResponseWriter, r *http.Request, ident Identity) {
	st := s.Platform.Snapshot()
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "chains": st.Chains, "runs": st.ChainRuns})
}

func (s *Server) handleChainSave(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanWrite(ident.Role) {
		writeErr(w, http.StatusForbidden, "当前角色只读")
		return
	}
	var in Chain
	if err := decodeBody(r, &in, 2<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Steps) == 0 {
		writeErr(w, http.StatusBadRequest, "name 与 steps 不能为空")
		return
	}
	seen := map[string]bool{}
	for i := range in.Steps {
		st := &in.Steps[i]
		if st.ID == "" {
			st.ID = fmt.Sprintf("step%d", i+1)
		}
		if seen[st.ID] {
			writeErr(w, http.StatusBadRequest, "步骤 id 重复: "+st.ID)
			return
		}
		seen[st.ID] = true
		switch st.Type {
		case "prompt":
			if st.Prompt == "" || st.ProviderID == "" {
				writeErr(w, http.StatusBadRequest, "prompt 步骤需要 providerId 与 prompt")
				return
			}
		case "agent":
			if _, ok := s.Platform.getAgent(st.AgentID); !ok {
				writeErr(w, http.StatusBadRequest, "agent 步骤引用了不存在的智能体: "+st.AgentID)
				return
			}
		case "mcp":
			if _, ok := s.Platform.getServer(st.ServerID); !ok {
				writeErr(w, http.StatusBadRequest, "mcp 步骤引用了不存在的服务器: "+st.ServerID)
				return
			}
			if st.Tool == "" {
				writeErr(w, http.StatusBadRequest, "mcp 步骤缺少 tool")
				return
			}
		default:
			writeErr(w, http.StatusBadRequest, "不支持的步骤类型: "+st.Type)
			return
		}
	}
	s.Platform.mu.Lock()
	defer s.Platform.mu.Unlock()
	idx := -1
	if in.ID != "" {
		for i := range s.Platform.state.Chains {
			if s.Platform.state.Chains[i].ID == in.ID {
				idx = i
			}
		}
	}
	if in.ID == "" {
		in.ID = randID("chn", 6)
	}
	if in.CreatedAt == "" {
		in.CreatedAt = nowStamp()
	}
	if idx >= 0 {
		in.CreatedAt = s.Platform.state.Chains[idx].CreatedAt
		s.Platform.state.Chains[idx] = in
	} else {
		s.Platform.state.Chains = append(s.Platform.state.Chains, in)
	}
	if err := s.Platform.persistLocked(); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存失败: "+err.Error())
		return
	}
	s.Store.Audit(ident, "chain.save", in.ID, in.Name, true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "chain": in})
}

func (s *Server) handleChainDelete(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanWrite(ident.Role) {
		writeErr(w, http.StatusForbidden, "当前角色只读")
		return
	}
	id := r.PathValue("id")
	s.Platform.mu.Lock()
	found := false
	for i := range s.Platform.state.Chains {
		if s.Platform.state.Chains[i].ID == id {
			s.Platform.state.Chains = append(s.Platform.state.Chains[:i], s.Platform.state.Chains[i+1:]...)
			found = true
			break
		}
	}
	if found {
		_ = s.Platform.persistLocked()
	}
	s.Platform.mu.Unlock()
	if !found {
		writeErr(w, http.StatusNotFound, "链路不存在")
		return
	}
	s.Store.Audit(ident, "chain.delete", id, "", true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})
}

func (s *Server) handleChainRun(w http.ResponseWriter, r *http.Request, ident Identity) {
	id := r.PathValue("id")
	var in struct {
		Input string `json:"input"`
	}
	if err := decodeBody(r, &in, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
	defer cancel()
	run, err := s.runChain(ctx, ident, id, in.Input)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": run.OK, "run": run})
}

// ---- TSG 网关密钥绑定 ----

func gatewayBindingView(st PlatformState) map[string]interface{} {
	return map[string]interface{}{
		"ok": true, "gatewayUrl": st.GatewayURL, "keyMasked": st.GatewayKeyMasked, "hasKey": st.GatewayKeySealed != "",
		"status": st.GatewayStatus, "lastProbe": st.GatewayLastProbe, "lastError": st.GatewayLastError,
	}
}

func (s *Server) handleGatewayBinding(w http.ResponseWriter, r *http.Request, ident Identity) {
	writeJSON(w, http.StatusOK, gatewayBindingView(s.Platform.Snapshot()))
}

func (s *Server) handleGatewayBindingSave(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanWrite(ident.Role) {
		writeErr(w, http.StatusForbidden, "当前角色只读")
		return
	}
	var in struct {
		URL      string `json:"gatewayUrl"`
		Key      string `json:"key"`
		ClearKey bool   `json:"clearKey"`
	}
	if err := decodeBody(r, &in, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	in.URL = strings.TrimRight(strings.TrimSpace(in.URL), "/")
	if in.URL != "" && !strings.HasPrefix(in.URL, "http://") && !strings.HasPrefix(in.URL, "https://") {
		writeErr(w, http.StatusBadRequest, "gatewayUrl 必须是 http(s) 地址")
		return
	}
	s.Platform.mu.Lock()
	if in.URL != "" {
		s.Platform.state.GatewayURL = in.URL
	}
	if in.ClearKey {
		s.Platform.state.GatewayKeySealed, s.Platform.state.GatewayKeyMasked = "", ""
	} else if in.Key != "" {
		sealed, err := s.Platform.box.seal(in.Key)
		if err != nil {
			s.Platform.mu.Unlock()
			writeErr(w, http.StatusInternalServerError, "密钥加密失败")
			return
		}
		s.Platform.state.GatewayKeySealed, s.Platform.state.GatewayKeyMasked = sealed, maskKey(in.Key)
	}
	s.Platform.state.GatewayStatus = "configured"
	_ = s.Platform.persistLocked()
	gwURL := s.Platform.state.GatewayURL
	s.Platform.mu.Unlock()
	s.Store.Audit(ident, "gateway.binding", gwURL, "key_updated="+fmt.Sprint(in.Key != ""), true)
	writeJSON(w, http.StatusOK, gatewayBindingView(s.Platform.Snapshot()))
}

func (s *Server) handleGatewayBindingProbe(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanWrite(ident.Role) {
		writeErr(w, http.StatusForbidden, "当前角色只读")
		return
	}
	st := s.Platform.Snapshot()
	base := strings.TrimRight(st.GatewayURL, "/")
	if base == "" {
		base = strings.TrimRight(s.Gateway, "/")
	}
	key, err := s.Platform.box.open(st.GatewayKeySealed)
	status, errText := "reachable", ""
	if err != nil {
		status, errText = "unreachable", err.Error()
	} else if base == "" {
		status, errText = "unreachable", "未配置 gatewayUrl"
	} else {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/health", nil)
		req.Header.Set("User-Agent", "TarsMind/"+Version)
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
			req.Header.Set("X-TSG-Key", key)
		}
		resp, e := (&http.Client{Timeout: 6 * time.Second}).Do(req)
		if e != nil {
			status, errText = "unreachable", e.Error()
		} else {
			resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				status, errText = "unreachable", fmt.Sprintf("HTTP %d", resp.StatusCode)
			}
		}
	}
	s.Platform.mu.Lock()
	s.Platform.state.GatewayURL = base
	s.Platform.state.GatewayStatus = status
	s.Platform.state.GatewayLastProbe = nowStamp()
	s.Platform.state.GatewayLastError = errText
	_ = s.Platform.persistLocked()
	s.Platform.mu.Unlock()
	s.Store.Audit(ident, "gateway.probe", base, status+" "+snippetText(errText, 100), status == "reachable")
	view := gatewayBindingView(s.Platform.Snapshot())
	view["ok"] = status == "reachable"
	if errText != "" {
		view["error"] = errText
	}
	writeJSON(w, http.StatusOK, view)
}

// ---- TarsMind 自身作为 MCP Server（POST /mcp，JSON-RPC 2.0） ----

func builtinMCPTools() []map[string]interface{} {
	obj := func(props map[string]interface{}, req ...string) map[string]interface{} {
		p := map[string]interface{}{"type": "object", "properties": props}
		if len(req) > 0 {
			p["required"] = req
		}
		return p
	}
	return []map[string]interface{}{
		{"name": "tarsmind_overview", "description": "查看 TarsMind 平台概览（模型/MCP/智能体/链路数量）", "inputSchema": obj(map[string]interface{}{})},
		{"name": "tarsmind_projects_list", "description": "列出 TarsMind 项目", "inputSchema": obj(map[string]interface{}{})},
		{"name": "tarsmind_agents_list", "description": "列出可调用的智能体", "inputSchema": obj(map[string]interface{}{})},
		{"name": "tarsmind_agent_chat", "description": "调用指定智能体进行对话（含工具循环）", "inputSchema": obj(map[string]interface{}{
			"agentId": map[string]interface{}{"type": "string"}, "prompt": map[string]interface{}{"type": "string"}, "sessionId": map[string]interface{}{"type": "string"},
		}, "agentId", "prompt")},
		{"name": "tarsmind_chain_run", "description": "运行一条已保存的编排链路", "inputSchema": obj(map[string]interface{}{
			"chainId": map[string]interface{}{"type": "string"}, "input": map[string]interface{}{"type": "string"},
		}, "chainId", "input")},
		{"name": "tarsmind_node_types", "description": "列出导图节点类型目录（keypoint/prompt/context/fetch/agent/tool/run/config/collab/review/choice/output/module/system）", "inputSchema": obj(map[string]interface{}{})},
		{"name": "tarsmind_nodes_list", "description": "列出项目导图节点（ID、类型、状态、智能体、工具白名单、提示词摘要）", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"},
		}, "projectId")},
		{"name": "tarsmind_node_get", "description": "读取单个节点的完整属性（含参考上下文、引用来源、工具、配置、输出）", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "nodeId": map[string]interface{}{"type": "string"},
		}, "projectId", "nodeId")},
		{"name": "tarsmind_node_create", "description": "在导图中新建节点，可指定类型、标题、父节点、层、提示词、绑定智能体、工具白名单、上下文、来源、URL、MCP 工具与参数、配置", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "type": map[string]interface{}{"type": "string"}, "title": map[string]interface{}{"type": "string"},
			"parentId": map[string]interface{}{"type": "string"}, "layer": map[string]interface{}{"type": "number"}, "prompt": map[string]interface{}{"type": "string"},
			"agentId": map[string]interface{}{"type": "string"}, "tools": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
			"context": map[string]interface{}{"type": "string"}, "sources": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
			"url": map[string]interface{}{"type": "string"}, "serverId": map[string]interface{}{"type": "string"}, "tool": map[string]interface{}{"type": "string"},
			"args": map[string]interface{}{"type": "object"}, "config": map[string]interface{}{"type": "object"}, "x": map[string]interface{}{"type": "number"}, "y": map[string]interface{}{"type": "number"},
		}, "projectId")},
		{"name": "tarsmind_node_patch", "description": "更新节点属性（status/type/title/prompt/agentId/tools/context/sources/url/serverId/tool/args/config/output 等）", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "nodeId": map[string]interface{}{"type": "string"}, "patch": map[string]interface{}{"type": "object", "description": "与 NodePatch 同字段的 JSON 对象"},
		}, "projectId", "nodeId")},
		{"name": "tarsmind_node_run", "description": "执行节点并回显结果：智能体节点真实调用模型与工具，fetch 抓取 URL，tool 调 MCP/内置工具，context 构建上下文；结果写回节点、时间轴、群通知", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "nodeId": map[string]interface{}{"type": "string"},
		}, "projectId", "nodeId")},
		{"name": "tarsmind_context", "description": "读取项目或节点的参考上下文（文档、引用节点、URL 来源）", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "nodeId": map[string]interface{}{"type": "string"}, "limit": map[string]interface{}{"type": "number"},
		}, "projectId")},
		{"name": "tarsmind_fetch_url", "description": "抓取 http/https URL 正文（HTML 清洗为文本）", "inputSchema": obj(map[string]interface{}{
			"url": map[string]interface{}{"type": "string"}, "raw": map[string]interface{}{"type": "boolean"},
		}, "url")},
		{"name": "tarsmind_tools_catalog", "description": "列出可用于智能体/节点配置的工具：内置 tm.* 工具、已配置 MCP 服务器与工具、平台智能体", "inputSchema": obj(map[string]interface{}{})},
		{"name": "tarsmind_map_test", "description": "测试导图：结构校验、父子环、层级/布局重叠、智能体与模型提供商绑定、工具白名单、抓取 URL、引用来源；返回评分与 error/warning/info 列表", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"},
		}, "projectId")},
		{"name": "tarsmind_map_snapshots", "description": "列出项目导图快照（最新在前），用于查看可回滚的优化前/手动备份", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"},
		}, "projectId")},
		{"name": "tarsmind_map_snapshot", "description": "创建手动导图快照（保存导图与文档节点行）", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "name": map[string]interface{}{"type": "string"}, "reason": map[string]interface{}{"type": "string"},
		}, "projectId")},
		{"name": "tarsmind_map_rollback", "description": "回滚导图到指定快照：回滚前自动备份当前状态；可选是否同时恢复文档", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "snapshotId": map[string]interface{}{"type": "string"}, "restoreDoc": map[string]interface{}{"type": "boolean"},
		}, "projectId", "snapshotId")},
		{"name": "tarsmind_map_apply", "description": "批量原子更新导图：ops 为 add_node/update_node/move_node/delete_node/connect_nodes/disconnect_nodes/update_meta 操作数组；自动创建变更前快照、完整校验、同步文档节点行，失败不落地", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"},
			"ops":       map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "object"}, "description": "导图操作数组"},
			"summary":   map[string]interface{}{"type": "string"}, "snapshotName": map[string]interface{}{"type": "string"},
		}, "projectId", "ops")},
		{"name": "tarsmind_map_optimize", "description": "自动优化导图闭环：优化前测试→自动快照→智能体调用导图工具修改→优化后测试→测试不通过可自动回滚；未指定 agentId 时自动选第一个已配置的智能体", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "agentId": map[string]interface{}{"type": "string"},
			"instruction": map[string]interface{}{"type": "string"}, "autoRollback": map[string]interface{}{"type": "boolean"},
		}, "projectId")},
		// ---- 协作组织（目标驱动的人机协作）----
		{"name": "tarsmind_org_get", "description": "读取项目协作组织：目标、阶段、部门、Agential OKR、任务、人工决策/指令、共享产物、VPTD 记分卡", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"},
		}, "projectId")},
		{"name": "tarsmind_org_plan", "description": "让 CEO 智能体按协作模式规划协作组织（部门/OKR/任务链）：co_ceo 人机联合 CEO / human_ceo 人类 CEO 主持 / ai_ceo AI CEO 自主经营 / advisor AI 幕僚顾问；不传 autoApprove/autoReplan 时使用模式默认值", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "goal": map[string]interface{}{"type": "string"},
			"mode":       map[string]interface{}{"type": "string", "enum": []string{"co_ceo", "human_ceo", "ai_ceo", "advisor"}},
			"ceoAgentId": map[string]interface{}{"type": "string"}, "agentIds": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
			"instruction": map[string]interface{}{"type": "string"}, "charter": map[string]interface{}{"type": "string"},
			"autoApprove": map[string]interface{}{"type": "boolean"}, "autoReplan": map[string]interface{}{"type": "boolean"},
		}, "projectId", "goal")},
		{"name": "tarsmind_org_mode", "description": "切换协作组织模式（co_ceo / human_ceo / ai_ceo / advisor），并按新模式默认值调整审批与自动复盘策略（可传 applyDefaults=false 保留原开关）", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "mode": map[string]interface{}{"type": "string", "enum": []string{"co_ceo", "human_ceo", "ai_ceo", "advisor"}},
			"applyDefaults": map[string]interface{}{"type": "boolean"},
		}, "projectId", "mode")},
		{"name": "tarsmind_org_approve", "description": "人类审批通过协作组织计划，使其进入执行阶段", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"},
		}, "projectId")},
		{"name": "tarsmind_org_cycle", "description": "运行一轮协作周期：并行执行依赖就绪任务（上下文隔离 Worker）、写共享产物、独立复核/自动校验、人类关口转待决策、VPTD 记分卡，并自动同步导图；ai_ceo 模式可传 autoContinue=true 自动连续推进（遇人工关口/失败/暂停即停）", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "parallel": map[string]interface{}{"type": "number"},
			"instruction":  map[string]interface{}{"type": "string"},
			"autoContinue": map[string]interface{}{"type": "boolean"}, "maxCycles": map[string]interface{}{"type": "number"},
		}, "projectId")},
		{"name": "tarsmind_org_replan", "description": "让 CEO 智能体复盘并追加/调整任务（可带人类指令），形成 Agential OKR 闭环", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "instruction": map[string]interface{}{"type": "string"},
		}, "projectId")},
		{"name": "tarsmind_org_directive", "description": "向协作组织注入人类指令（下次执行 Worker 与 CEO 复盘会遵守）", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "text": map[string]interface{}{"type": "string"},
		}, "projectId", "text")},
		{"name": "tarsmind_org_decide", "description": "人类对人工关口/待处理决策作出选择并附备注", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "decisionId": map[string]interface{}{"type": "string"}, "taskId": map[string]interface{}{"type": "string"},
			"choice": map[string]interface{}{"type": "string"}, "note": map[string]interface{}{"type": "string"},
		}, "projectId", "choice")},
		{"name": "tarsmind_org_task_update", "description": "人类直接调整协作任务（改派/改复核/优先级/人工关口/状态/预期证据等）", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "taskId": map[string]interface{}{"type": "string"},
			"patch": map[string]interface{}{"type": "object", "description": "与 OrgTaskPatch 同字段：title/description/assigneeAgentId/reviewerAgentId/priority/humanGate/decisionNote/expectedProof/status/maxAttempts"},
		}, "projectId", "taskId", "patch")},
		{"name": "tarsmind_org_pause", "description": "暂停协作组织（周期结束后生效）", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"},
		}, "projectId")},
		{"name": "tarsmind_org_resume", "description": "恢复已暂停的协作组织", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"},
		}, "projectId")},
		// ---- 项目知识库（v0.7.0，与协作组织融合）----
		{"name": "tarsmind_kb_get", "description": "读取项目知识库概览：内置来源（项目文档/思维导图/共享产物）+ 用户来源、文档数/分块数/融合开关", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"},
		}, "projectId")},
		{"name": "tarsmind_kb_search", "description": "检索项目知识库，返回带来源/块号/[KB:来源#序号] 引用标签的命中片段；协作组织规划、Worker 与复盘会自动融合命中内容", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "query": map[string]interface{}{"type": "string"}, "topK": map[string]interface{}{"type": "number"},
		}, "projectId", "query")},
		{"name": "tarsmind_kb_add", "description": "向项目知识库添加来源：kind=note（name/content）、file（path 本地文本文件）或 folder（path 本地目录，自动索引常见文本文件并跳过隐藏目录/密钥/二进制）", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"}, "kind": map[string]interface{}{"type": "string", "enum": []string{"note", "file", "folder"}},
			"name": map[string]interface{}{"type": "string"}, "path": map[string]interface{}{"type": "string"}, "content": map[string]interface{}{"type": "string"},
		}, "projectId", "kind")},
		{"name": "tarsmind_kb_reindex", "description": "重建项目知识库中用户来源（文件/目录/笔记）的索引，保留失败来源的旧索引并记录错误", "inputSchema": obj(map[string]interface{}{
			"projectId": map[string]interface{}{"type": "string"},
		}, "projectId")},
	}
}

func mcpTextResult(text string, isErr bool) map[string]interface{} {
	return map[string]interface{}{"content": []map[string]interface{}{{"type": "text", "text": text}}, "isError": isErr}
}

func (s *Server) handleMCPProtocol(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST JSON-RPC")
		return
	}
	if !s.authorized(r) {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req struct {
		JSONRPC string                 `json:"jsonrpc"`
		ID      interface{}            `json:"id"`
		Method  string                 `json:"method"`
		Params  map[string]interface{} `json:"params"`
	}
	if err := decodeBody(r, &req, 2<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	respond := func(result interface{}, rpcErr string) {
		out := map[string]interface{}{"jsonrpc": "2.0", "id": req.ID}
		if rpcErr != "" {
			out["error"] = map[string]interface{}{"code": -32000, "message": rpcErr}
		} else {
			out["result"] = result
		}
		writeJSON(w, http.StatusOK, out)
	}
	ident := s.identityFrom(r)
	switch req.Method {
	case "initialize":
		respond(map[string]interface{}{
			"protocolVersion": "2025-06-18",
			"capabilities":    map[string]interface{}{"tools": map[string]interface{}{"listChanged": false}},
			"serverInfo":      map[string]interface{}{"name": "tarsmind", "version": Version},
		}, "")
	case "ping":
		respond(map[string]interface{}{}, "")
	case "tools/list":
		respond(map[string]interface{}{"tools": builtinMCPTools()}, "")
	case "tools/call":
		name, _ := req.Params["name"].(string)
		args, _ := req.Params["arguments"].(map[string]interface{})
		if args == nil {
			args = map[string]interface{}{}
		}
		switch name {
		case "tarsmind_overview":
			st := s.Platform.Snapshot()
			b, _ := json.Marshal(map[string]interface{}{"version": Version, "models": len(st.Models), "mcpServers": len(st.Servers), "agents": len(st.Agents), "chains": len(st.Chains), "projects": len(s.Store.ListProjects())})
			respond(mcpTextResult(string(b), false), "")
		case "tarsmind_projects_list":
			b, _ := json.Marshal(s.Store.ListProjects())
			respond(mcpTextResult(string(b), false), "")
		case "tarsmind_agents_list":
			b, _ := json.Marshal(s.Platform.Snapshot().Agents)
			respond(mcpTextResult(string(b), false), "")
		case "tarsmind_agent_chat":
			agentID, _ := args["agentId"].(string)
			prompt, _ := args["prompt"].(string)
			sessionID, _ := args["sessionId"].(string)
			if agentID == "" || prompt == "" {
				respond(mcpTextResult("agentId 与 prompt 必填", true), "")
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
			defer cancel()
			res, err := s.runAgent(ctx, ident, agentID, sessionID, prompt)
			if err != nil {
				respond(mcpTextResult(err.Error(), true), "")
				return
			}
			b, _ := json.Marshal(res)
			respond(mcpTextResult(string(b), false), "")
		case "tarsmind_chain_run":
			chainID, _ := args["chainId"].(string)
			input, _ := args["input"].(string)
			if chainID == "" {
				respond(mcpTextResult("chainId 必填", true), "")
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
			defer cancel()
			run, err := s.runChain(ctx, ident, chainID, input)
			if err != nil {
				respond(mcpTextResult(err.Error(), true), "")
				return
			}
			b, _ := json.Marshal(run)
			respond(mcpTextResult(string(b), !run.OK), "")
		case "tarsmind_node_types", "tarsmind_nodes_list", "tarsmind_node_get", "tarsmind_node_create", "tarsmind_node_patch", "tarsmind_node_run", "tarsmind_context", "tarsmind_fetch_url", "tarsmind_tools_catalog",
			"tarsmind_map_test", "tarsmind_map_snapshots", "tarsmind_map_snapshot", "tarsmind_map_rollback", "tarsmind_map_apply", "tarsmind_map_optimize",
			"tarsmind_org_get", "tarsmind_org_plan", "tarsmind_org_mode", "tarsmind_org_approve", "tarsmind_org_cycle", "tarsmind_org_replan", "tarsmind_org_directive", "tarsmind_org_decide", "tarsmind_org_task_update", "tarsmind_org_pause", "tarsmind_org_resume",
			"tarsmind_kb_get", "tarsmind_kb_search", "tarsmind_kb_add", "tarsmind_kb_reindex":
			text, isErr := s.mcpNodeTool(r.Context(), ident, name, args)
			respond(mcpTextResult(text, isErr), "")
		default:
			respond(mcpTextResult("未知工具: "+name, true), "")
		}
	default:
		respond(nil, "method not found: "+req.Method)
	}
}

var _ = errors.New // keep errors import stable across edits
