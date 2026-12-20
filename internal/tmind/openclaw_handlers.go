package tmind

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// openclaw_handlers.go —— 集成中心 API：OpenClaw 发现/安装/连接 + 当前助手直连登记 + 通用 MCP 配置。

var openclawConfigMu sync.Mutex

func (s *Server) openclawRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/integrations/overview", s.hAuthed(s.handleIntegrationsOverview))
	m.HandleFunc("POST /api/integrations/openclaw/analyze", s.hAuthed(s.handleOpenClawAnalyze))
	m.HandleFunc("POST /api/integrations/openclaw/install", s.hAuthed(s.handleOpenClawInstall))
	m.HandleFunc("POST /api/integrations/openclaw/configure", s.hAuthed(s.handleOpenClawConfigure))
	m.HandleFunc("POST /api/integrations/openclaw/unlink", s.hAuthed(s.handleOpenClawUnlink))
	m.HandleFunc("POST /api/integrations/assistant/connect", s.hAuthed(s.handleAssistantConnect))
	m.HandleFunc("POST /api/integrations/assistant/disconnect", s.hAuthed(s.handleAssistantDisconnect))
}

func (s *Server) localMCPURL() string {
	base := strings.TrimRight(strings.TrimSpace(s.LocalURL), "/")
	if base == "" {
		base = "http://127.0.0.1:18892"
	}
	return base + "/mcp"
}

func (s *Server) assistantInfo() map[string]interface{} {
	link := s.Platform.AssistantLinkInfo()
	mcpURL := s.localMCPURL()
	return map[string]interface{}{
		"link":          link,
		"endpoint":      mcpURL,
		"mcpToolsCount": len(builtinMCPTools()),
		"tokenHint":     "使用 TarsMind 访问密钥（数据目录 access-key.txt，或页面启动时获取的 tm_ 令牌）；不要公开分享",
		"mcpConfigTemplate": map[string]interface{}{
			"mcpServers": map[string]interface{}{
				"tarsmind": map[string]interface{}{
					"type": "http",
					"url":  mcpURL,
					"headers": map[string]interface{}{
						"Authorization": "Bearer <TARS_MIND_TOKEN>",
					},
				},
			},
		},
		"openclawEntryTemplate": map[string]interface{}{
			"url":       mcpURL,
			"transport": "streamable-http",
			"enabled":   true,
			"headers": map[string]interface{}{
				"Authorization": "Bearer <TARS_MIND_TOKEN>",
			},
		},
		"connectCurl":     "curl -sS -X POST " + strings.TrimRight(strings.TrimSpace(s.LocalURL), "/") + "/api/integrations/assistant/connect -H \"X-TarsMind-Token: <TARS_MIND_TOKEN>\" -H \"Content-Type: application/json\" -d '{\"name\":\"豆包助手（当前会话）\",\"client\":\"doubao-work\",\"via\":\"mcp+cli\"}'",
		"mcpProbeCurl":    "curl -sS -X POST " + mcpURL + " -H \"Authorization: Bearer <TARS_MIND_TOKEN>\" -H \"Content-Type: application/json\" -d '{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/list\"}'",
		"mcpToolsPreview": mcpToolNamesPreview(),
	}
}

func mcpToolNamesPreview() []string {
	defs := builtinMCPTools()
	names := make([]string, 0, len(defs))
	for _, d := range defs {
		if n, ok := d["name"].(string); ok {
			names = append(names, n)
		}
	}
	return names
}

func (s *Server) handleIntegrationsOverview(w http.ResponseWriter, r *http.Request, _ Identity) {
	// 多入口探测可能包含 Node CLI 冷启动（单个 5–10s），总预算放宽到 45s
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	an := discoverOpenClaw(ctx, openclawEnvDefaults())
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":        true,
		"openclaw":  an,
		"assistant": s.assistantInfo(),
		"version":   Version,
	})
}

func (s *Server) handleOpenClawAnalyze(w http.ResponseWriter, r *http.Request, _ Identity) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	an := discoverOpenClaw(ctx, openclawEnvDefaults())
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "openclaw": an})
}

func (s *Server) handleOpenClawInstall(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanAdmin(ident.Role) {
		writeErr(w, http.StatusForbidden, "只有管理员可以安装本机工具")
		return
	}
	var in struct {
		Method  string `json:"method"`
		Confirm bool   `json:"confirm"`
	}
	if err := decodeBody(r, &in, 8<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	method := strings.ToLower(strings.TrimSpace(in.Method))
	if method == "" {
		method = "npm"
	}
	if method != "npm" {
		writeErr(w, http.StatusBadRequest, "安装方式仅支持 npm（不自动执行 curl|bash 等远程脚本）；官方脚本安装请按文档手动执行")
		return
	}
	if !in.Confirm {
		writeErr(w, http.StatusBadRequest, "需要 confirm=true 明确确认后再执行 npm install -g openclaw@latest")
		return
	}
	look := exec.LookPath
	npmNames := []string{"npm"}
	if isWindows() {
		npmNames = []string{"npm.cmd", "npm"}
	}
	npmPath := ""
	for _, n := range npmNames {
		if p, err := look(n); err == nil && strings.TrimSpace(p) != "" {
			npmPath = p
			break
		}
	}
	if npmPath == "" {
		writeErr(w, http.StatusBadRequest, "未检测到 npm：请先安装 Node.js 22+（含 npm），再回来一键安装 OpenClaw")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	out, err := runExternalCommand(ctx, npmPath, "install", "-g", "openclaw@latest")
	if err != nil {
		s.Store.Audit(ident, "openclaw.install", "npm", "失败: "+orgSnippet(err.Error(), 160), false)
		writeErr(w, http.StatusInternalServerError, "npm 安装 OpenClaw 失败: "+orgSnippet(err.Error(), 500))
		return
	}
	s.Store.Audit(ident, "openclaw.install", "npm", "成功", true)
	an := discoverOpenClaw(ctx, openclawEnvDefaults())
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "method": "npm", "output": orgSnippet(out, 4000), "openclaw": an})
}

func (s *Server) handleOpenClawConfigure(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanAdmin(ident.Role) {
		writeErr(w, http.StatusForbidden, "只有管理员可以修改本机 OpenClaw 配置")
		return
	}
	var in struct {
		Confirm        bool  `json:"confirm"`
		LinkTarsMind   *bool `json:"linkTarsMind,omitempty"`
		RegisterBridge *bool `json:"registerBridge,omitempty"`
	}
	if err := decodeBody(r, &in, 8<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !in.Confirm {
		writeErr(w, http.StatusBadRequest, "需要 confirm=true 明确确认；连接前会自动备份 openclaw.json")
		return
	}
	linkTM := true
	if in.LinkTarsMind != nil {
		linkTM = *in.LinkTarsMind
	}
	bridgeOn := true
	if in.RegisterBridge != nil {
		bridgeOn = *in.RegisterBridge
	}
	openclawConfigMu.Lock()
	defer openclawConfigMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	an := discoverOpenClaw(ctx, openclawEnvDefaults())
	cancel()
	if !an.Installed && !an.ConfigFound {
		writeErr(w, http.StatusBadRequest, "未检测到本机 OpenClaw 程序或配置：请先安装 OpenClaw 并初始化（openclaw onboard）后再一键连接")
		return
	}
	if an.ConfigFound && !an.ConfigValid {
		writeErr(w, http.StatusBadRequest, "现有 OpenClaw 配置解析失败，为避免破坏原配置已中止："+an.ConfigError)
		return
	}
	configPath := an.ConfigPath
	if strings.TrimSpace(configPath) == "" {
		configPath = openclawDefaultConfigPath(mustUserHome())
	}
	result := map[string]interface{}{"ok": true, "configPath": configPath, "notes": []string{}}
	notes := []string{}
	createdConfig := !an.ConfigFound
	if linkTM {
		backup, entry, err := openclawLinkTarsMind(configPath, s.localMCPURL(), s.Token)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		result["linked"] = true
		result["entry"] = entry
		result["backup"] = backup
		if backup != "" {
			notes = append(notes, "已备份原配置："+backup)
		}
		if createdConfig {
			notes = append(notes, "已新建 openclaw.json 并写入 TarsMind MCP；如尚未初始化，请运行 openclaw onboard 生成网关配置")
		}
		notes = append(notes, "已把 TarsMind MCP 写入 OpenClaw 的 mcp.servers.tarsmind（Streamable HTTP，含本机访问密钥）")
	} else {
		result["linked"] = false
	}
	if bridgeOn {
		if !an.Installed {
			result["bridge"] = map[string]interface{}{"registered": false, "reason": "未检测到 openclaw 可执行文件"}
			notes = append(notes, "未检测到 openclaw 可执行文件，跳过注册 TarsMind → OpenClaw 对话桥")
		} else if !an.MCPBridgeSupported {
			result["bridge"] = map[string]interface{}{"registered": false, "reason": "当前 OpenClaw 入口不支持 openclaw mcp serve（请升级 npm 版 OpenClaw 或检查 PATH 中是否有新版 openclaw.cmd）"}
			notes = append(notes, "当前 OpenClaw 入口不支持 `openclaw mcp serve`，跳过注册对话桥；TarsMind → OpenClaw 方向可升级 OpenClaw 后重新连接")
		} else if br, ok := s.openclawBridgeServer(an.BinaryPath, configPath); !ok {
			result["bridge"] = map[string]interface{}{"registered": false, "reason": "无法从配置提取网关令牌/密码（可能使用 SecretRef 或 trusted-proxy），请手动配置对话桥"}
			notes = append(notes, "未能自动生成 OpenClaw 对话桥（网关凭据不是可直接读取的 token/password）；TarsMind → OpenClaw 方向请手动配置 openclaw mcp serve")
		} else {
			srv, created, uerr := s.Platform.UpsertServer(br)
			if uerr != nil {
				writeErr(w, http.StatusInternalServerError, "保存 OpenClaw 对话桥失败: "+uerr.Error())
				return
			}
			result["bridge"] = map[string]interface{}{"registered": true, "created": created, "serverId": srv.ID, "name": srv.Name, "transport": srv.Transport, "command": srv.Command}
			notes = append(notes, "已在平台 MCP 主机注册「OpenClaw 对话桥」（stdio：openclaw mcp serve；令牌保存在本机 0600 文件，不写入 platform.json）")
		}
	}
	result["notes"] = notes
	result["createdConfig"] = createdConfig
	s.Store.Audit(ident, "openclaw.configure", configPath, "连接 TarsMind MCP 与对话桥", true)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel2()
	result["openclaw"] = discoverOpenClaw(ctx2, openclawEnvDefaults())
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleOpenClawUnlink(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanAdmin(ident.Role) {
		writeErr(w, http.StatusForbidden, "只有管理员可以修改本机 OpenClaw 配置")
		return
	}
	var in struct {
		Confirm bool `json:"confirm"`
	}
	if err := decodeBody(r, &in, 8<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !in.Confirm {
		writeErr(w, http.StatusBadRequest, "需要 confirm=true 确认解除连接（同样会先备份配置）")
		return
	}
	openclawConfigMu.Lock()
	defer openclawConfigMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	an := discoverOpenClaw(ctx, openclawEnvDefaults())
	cancel()
	backup := ""
	removed := false
	if an.ConfigFound {
		b, rm, err := openclawUnlinkTarsMind(an.ConfigPath)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		backup, removed = b, rm
	}
	n, err := s.Platform.RemoveServersByName("OpenClaw 对话桥")
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.Store.Audit(ident, "openclaw.unlink", an.ConfigPath, "解除 TarsMind ↔ OpenClaw 连接", true)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel2()
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "removedConfigEntry": removed, "backup": backup, "removedBridge": n, "openclaw": discoverOpenClaw(ctx2, openclawEnvDefaults())})
}

func (s *Server) handleAssistantConnect(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in struct {
		Name   string `json:"name"`
		Client string `json:"client"`
		Via    string `json:"via"`
		Note   string `json:"note"`
	}
	if err := decodeBody(r, &in, 16<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	link, err := s.Platform.SetAssistantLink(AssistantLink{Connected: true, Name: in.Name, Client: in.Client, Via: in.Via, Note: in.Note})
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.Store.Audit(ident, "assistant.connect", link.Name, link.Client+" / "+link.Via, true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "link": link, "assistant": s.assistantInfo()})
}

func (s *Server) handleAssistantDisconnect(w http.ResponseWriter, r *http.Request, ident Identity) {
	if !CanAdmin(ident.Role) {
		writeErr(w, http.StatusForbidden, "只有管理员可以解除助手连接")
		return
	}
	if err := s.Platform.DisconnectAssistantLink(); err != nil {
		writeStoreErr(w, err)
		return
	}
	s.Store.Audit(ident, "assistant.disconnect", "assistant", "解除助手连接登记", true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "assistant": s.assistantInfo()})
}

func mustUserHome() string {
	h, _ := os.UserHomeDir()
	return h
}

func isWindows() bool { return runtime.GOOS == "windows" }
