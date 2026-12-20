package tmind

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJSON5ToJSONAndOpenClawDiscovery(t *testing.T) {
	// 1) JSON5 兼容：注释、尾逗号、无引号键、单引号、URL 中的 // 不能被当注释
	src := `{
  // 网关配置
  gateway: {
    port: 18789,
    bind: 'loopback',
    auth: { mode: 'token', token: 'super-secret-token-xyz', },
    http: { endpoints: { chatCompletions: { enabled: true, }, }, },
  },
  channels: { telegram: { enabled: true, token: 'tg-secret' }, disabled: { enabled: false } },
  agents: { defaults: { model: { primary: 'anthropic/claude-sonnet' } }, list: [{ id: 'main' }, { id: 'coder' }] },
  mcp: { servers: {
    other: { url: 'https://example.com/mcp', headers: { Authorization: 'Bearer other-secret' }, enabled: true },
    tarsmind: { url: 'http://127.0.0.1:18892/mcp', transport: 'streamable-http', enabled: true },
  } },
  /* 块注释 */
}`
	js, err := json5ToJSON([]byte(src))
	if err != nil {
		t.Fatalf("json5ToJSON: %v", err)
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal(js, &cfg); err != nil {
		t.Fatalf("normalized JSON invalid: %v\n%s", err, js)
	}
	if asString(cfg["channels"].(map[string]interface{})["telegram"].(map[string]interface{})["token"]) != "tg-secret" {
		t.Fatalf("single quoted / nested value lost: %v", cfg)
	}

	// 2) 发现与分析：假网关 + 假配置
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer super-secret-token-xyz" {
			w.WriteHeader(200)
			_, _ = w.Write([]byte("ok"))
			return
		}
		w.WriteHeader(401)
	}))
	defer gw.Close()
	gwURL := strings.TrimPrefix(gw.URL, "http://")
	idx := strings.LastIndex(gwURL, ":")
	gwPort := gwURL[idx+1:]
	cfgWithPort := strings.Replace(src, "port: 18789", "port: "+gwPort, 1)
	cfgPath := filepath.Join(t.TempDir(), "openclaw.json")
	if err := os.WriteFile(cfgPath, []byte(cfgWithPort), 0o600); err != nil {
		t.Fatal(err)
	}
	look := func(name string) (string, error) { return "", fmt.Errorf("not found: %s", name) }
	an := discoverOpenClaw(context.Background(), openclawEnv{HomeDir: t.TempDir(), ConfigPath: cfgPath, LookPath: look, HTTPClient: gw.Client(), SkipCmd: true})
	if !an.ConfigFound || !an.ConfigValid || an.ConfigError != "" {
		t.Fatalf("config analysis failed: %+v", an)
	}
	if !an.GatewayReachable || an.GatewayProbe != "HTTP 200" {
		t.Fatalf("gateway probe failed: %+v", an)
	}
	if an.Port != atoi(t, gwPort) || an.AuthMode != "token" || !an.AuthConfigured || !an.ChatCompletionsOn {
		t.Fatalf("gateway summary wrong: %+v", an)
	}
	if an.ModelPrimary != "anthropic/claude-sonnet" {
		t.Fatalf("model primary wrong: %q", an.ModelPrimary)
	}
	if len(an.AgentIDs) != 2 || an.AgentIDs[0] != "main" || an.AgentIDs[1] != "coder" {
		t.Fatalf("agents wrong: %v", an.AgentIDs)
	}
	if len(an.ChannelNames) != 1 || an.ChannelNames[0] != "telegram" {
		t.Fatalf("channels should only list enabled: %v", an.ChannelNames)
	}
	if len(an.MCPServers) != 2 || !an.TarsMindLinked || an.TarsMindEntry == nil || an.TarsMindEntry.Name != "tarsmind" {
		t.Fatalf("mcp analysis wrong: %+v entry=%+v", an.MCPServers, an.TarsMindEntry)
	}
	// 绝不能把 token / headers / 渠道 secret 泄漏到分析 JSON
	raw, _ := json.Marshal(an)
	for _, secret := range []string{"super-secret-token-xyz", "tg-secret", "other-secret"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("analysis leaked secret %q: %s", secret, raw)
		}
	}
}

func atoi(t *testing.T, s string) int {
	t.Helper()
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
		t.Fatalf("atoi %q: %v", s, err)
	}
	return n
}

func TestOpenClawLinkUnlinkAndBridge(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "openclaw.json")
	orig := `{
  // 用户原有配置
  gateway: { port: 18789, bind: 'loopback', auth: { mode: 'token', token: 'gw-token-123456' } },
  channels: { feishu: { enabled: true } },
  mcp: { servers: {
    other: { command: 'npx', args: ['-y', 'other-mcp'], enabled: true },
    tarsmind: { command: 'old-stdio', args: ['serve'], enabled: true },
  } },
}`
	if err := os.WriteFile(cfgPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	backup, entry, err := openclawLinkTarsMind(cfgPath, "http://127.0.0.1:18892/mcp", "tm_test_token_1234567890abcdef")
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	if backup == "" || entry.URL != "http://127.0.0.1:18892/mcp" || !entry.Enabled {
		t.Fatalf("bad link result: backup=%q entry=%+v", backup, entry)
	}
	bakRaw, err := os.ReadFile(backup)
	if err != nil || string(bakRaw) != orig {
		t.Fatalf("backup not identical to original: %v", err)
	}
	rawAfter, _ := os.ReadFile(cfgPath)
	js, _ := json5ToJSON(rawAfter)
	var cfg map[string]interface{}
	if err := json.Unmarshal(js, &cfg); err != nil {
		t.Fatalf("rewritten config invalid JSON: %v\n%s", err, rawAfter)
	}
	mcp := asMap(cfg["mcp"])
	servers := asMap(mcp["servers"])
	if servers["other"] == nil {
		t.Fatalf("other mcp server lost")
	}
	tm := asMap(servers["tarsmind"])
	if asString(tm["url"]) != "http://127.0.0.1:18892/mcp" || tm["enabled"] != true {
		t.Fatalf("tarsmind entry wrong: %v", tm)
	}
	if _, hasOld := tm["command"]; hasOld {
		t.Fatalf("old stdio fields should be removed when switching to http: %v", tm)
	}
	headers := asMap(tm["headers"])
	if asString(headers["Authorization"]) != "Bearer tm_test_token_1234567890abcdef" {
		t.Fatalf("authorization header wrong: %v", headers)
	}
	if asMap(asMap(cfg["channels"])["feishu"]) == nil {
		t.Fatalf("unrelated config lost")
	}

	// 桥接服务器配置：令牌写 0600 文件，不放入 platform.json 明文
	srv := &Server{DataDir: filepath.Join(dir, "data")}
	br, ok := srv.openclawBridgeServer("/usr/local/bin/openclaw", cfgPath)
	if !ok {
		t.Fatalf("bridge not built")
	}
	if br.Transport != "stdio" || br.Name != "OpenClaw 对话桥" || br.Command != "/usr/local/bin/openclaw" {
		t.Fatalf("bridge wrong: %+v", br)
	}
	joined := strings.Join(br.Args, " ")
	if !strings.Contains(joined, "mcp serve") || !strings.Contains(joined, "ws://127.0.0.1:18789") || !strings.Contains(joined, "--token-file") {
		t.Fatalf("bridge args wrong: %v", br.Args)
	}
	tokenPath := filepath.Join(srv.DataDir, "openclaw-gateway.token")
	data, err := os.ReadFile(tokenPath)
	if err != nil || strings.TrimSpace(string(data)) != "gw-token-123456" {
		t.Fatalf("token file wrong: %v %q", err, data)
	}
	if st, _ := os.Stat(tokenPath); st != nil && st.Mode().Perm() != 0o600 {
		t.Fatalf("token file perm=%o want 0600", st.Mode().Perm())
	}

	// 解除连接：移除 tarsmind，保留 other，再次备份
	backup2, removed, err := openclawUnlinkTarsMind(cfgPath)
	if err != nil || !removed || backup2 == "" {
		t.Fatalf("unlink: backup=%q removed=%v err=%v", backup2, removed, err)
	}
	rawUn, _ := os.ReadFile(cfgPath)
	jsU, _ := json5ToJSON(rawUn)
	var cfgU map[string]interface{}
	_ = json.Unmarshal(jsU, &cfgU)
	serversU := asMap(asMap(cfgU["mcp"])["servers"])
	if serversU["tarsmind"] != nil || serversU["other"] == nil {
		t.Fatalf("unlink result wrong: %v", serversU)
	}
}

func TestOpenClawIntegrationAPI(t *testing.T) {
	// 隔离 HOME 与 PATH，模拟一台装有 OpenClaw 的机器
	home := t.TempDir()
	cfgDir := filepath.Join(home, ".openclaw")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "openclaw.json")
	cfgRaw := `{
  gateway: { port: 19876, bind: 'loopback', auth: { mode: 'token', token: 'gw-secret-token-abc' } },
  channels: { telegram: { enabled: true } },
  mcp: { servers: { other: { url: 'https://example.com/mcp', enabled: true } } },
}`
	if err := os.WriteFile(cfgPath, []byte(cfgRaw), 0o600); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(home, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ocBin := filepath.Join(binDir, "openclaw")
	oldScript := "#!/bin/sh\nif [ \"$1\" = \"mcp\" ]; then\n  echo 'Usage: openclaw [options] [command]'\n  echo ''\n  echo 'Options:'\n  exit 0\nfi\necho 'openclaw test 1.2.3'\n"
	if err := os.WriteFile(ocBin, []byte(oldScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("OPENCLAW_CONFIG", "")

	srv, ts := newTestServer(t)
	// 用随机空闲端口避免与真实 OpenClaw 冲突
	port := freeTCPPort(t)
	cfgRaw = strings.Replace(cfgRaw, "19876", fmt.Sprintf("%d", port), 1)
	_ = os.WriteFile(cfgPath, []byte(cfgRaw), 0o600)

	code, out := do(t, ts, "GET", "/api/integrations/overview", tok, "", nil)
	if code != 200 {
		t.Fatalf("overview HTTP %d: %v", code, out)
	}
	oc := out["openclaw"].(map[string]interface{})
	if oc["installed"] != true || oc["version"] != "openclaw test 1.2.3" || oc["configValid"] != true {
		t.Fatalf("overview discovery wrong: %v", oc)
	}
	if oc["mcpBridgeSupported"] != false {
		t.Fatalf("old binary without mcp subcommand must be reported as unsupported: %v", oc)
	}
	if strings.Contains(fmt.Sprint(out), "gw-secret-token-abc") {
		t.Fatalf("overview leaked gateway token")
	}

	// 切换为支持 `openclaw mcp` 的新版入口后，连接应自动注册对话桥
	newScript := "#!/bin/sh\nif [ \"$1\" = \"mcp\" ]; then\n  echo 'Usage: openclaw mcp [options] [command]'\n  echo 'Manage OpenClaw mcp.servers config and channel bridge'\n  exit 0\nfi\necho 'openclaw test 2026.7.1'\n"
	if err := os.WriteFile(ocBin, []byte(newScript), 0o755); err != nil {
		t.Fatal(err)
	}
	code, out = do(t, ts, "GET", "/api/integrations/overview", tok, "", nil)
	if code != 200 {
		t.Fatalf("overview HTTP %d: %v", code, out)
	}
	oc = out["openclaw"].(map[string]interface{})
	if oc["mcpBridgeSupported"] != true || oc["version"] != "openclaw test 2026.7.1" {
		t.Fatalf("new binary with mcp subcommand not detected: %v", oc)
	}

	// 需要 confirm=true
	code, _ = do(t, ts, "POST", "/api/integrations/openclaw/configure", tok, `{}`, nil)
	if code != 400 {
		t.Fatalf("configure without confirm should be 400, got %d", code)
	}
	code, out = do(t, ts, "POST", "/api/integrations/openclaw/configure", tok, `{"confirm":true}`, nil)
	if code != 200 || out["ok"] != true || out["linked"] != true {
		t.Fatalf("configure failed: %d %v", code, out)
	}
	backup, _ := out["backup"].(string)
	if backup == "" {
		t.Fatalf("configure must create backup: %v", out)
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("backup file missing: %v", err)
	}
	rawAfter, _ := os.ReadFile(cfgPath)
	js, _ := json5ToJSON(rawAfter)
	var cfg map[string]interface{}
	if err := json.Unmarshal(js, &cfg); err != nil {
		t.Fatalf("config after configure invalid: %v", err)
	}
	servers := asMap(asMap(cfg["mcp"])["servers"])
	tm := asMap(servers["tarsmind"])
	if tm == nil || asString(tm["url"]) != srv.LocalURL+"/mcp" || servers["other"] == nil {
		t.Fatalf("mcp config after configure wrong: %v", servers)
	}
	auth := asString(asMap(tm["headers"])["Authorization"])
	if auth != "Bearer "+tok {
		t.Fatalf("mcp auth header wrong: %q", auth)
	}
	// 平台中注册了 OpenClaw 对话桥，且 platform.json 不含网关 token 明文
	ps := srv.Platform.Snapshot()
	foundBridge := false
	for _, sv := range ps.Servers {
		if sv.Name == "OpenClaw 对话桥" {
			foundBridge = true
			if sv.Transport != "stdio" || sv.Command == "" || !strings.Contains(strings.Join(sv.Args, " "), "--token-file") {
				t.Fatalf("bridge server wrong: %+v", sv)
			}
		}
	}
	if !foundBridge {
		t.Fatalf("bridge server not registered: %+v", ps.Servers)
	}
	if rawPlat, err := os.ReadFile(srv.Platform.path); err == nil && strings.Contains(string(rawPlat), "gw-secret-token-abc") {
		t.Fatalf("platform.json leaked OpenClaw gateway token")
	}
	// 网关未运行也应可配置成功，且明确报告 unlinked->linked
	if out["openclaw"].(map[string]interface{})["tarsMindLinked"] != true {
		t.Fatalf("analysis should report linked: %v", out["openclaw"])
	}

	code, out = do(t, ts, "POST", "/api/integrations/openclaw/unlink", tok, `{"confirm":true}`, nil)
	if code != 200 || out["ok"] != true || out["removedConfigEntry"] != true {
		t.Fatalf("unlink failed: %d %v", code, out)
	}
	rawUn, _ := os.ReadFile(cfgPath)
	jsU, _ := json5ToJSON(rawUn)
	var cfgU map[string]interface{}
	_ = json.Unmarshal(jsU, &cfgU)
	if asMap(asMap(cfgU["mcp"])["servers"])["tarsmind"] != nil {
		t.Fatalf("tarsmind entry should be removed")
	}
	if asMap(asMap(cfgU["mcp"])["servers"])["other"] == nil {
		t.Fatalf("other mcp entry should be preserved")
	}
	for _, sv := range srv.Platform.Snapshot().Servers {
		if sv.Name == "OpenClaw 对话桥" {
			t.Fatalf("bridge server should be removed on unlink")
		}
	}
}

func TestKnowledgeBaseAPIAndTools(t *testing.T) {
	srv, ts := newTestServer(t)
	code, out := do(t, ts, "POST", "/api/projects", tok, `{"name":"知识库测试","template":"story","positioning":"测试知识库"}`, nil)
	if code != 201 {
		t.Fatalf("create project: %d %v", code, out)
	}
	pid := out["id"].(string)
	// 写项目文档
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/doc", tok, `{"baseRev":0,"doc":"# 产品约束\n\n预算上限是 5000 元。\n\n跨客户端方案必须支持鸿蒙与安卓，界面风格参考飞书和 Obsidian。"}`, nil)
	if code != 200 {
		t.Fatalf("update doc: %d %v", code, out)
	}
	// 概览：内置文档来源自动出现
	code, out = do(t, ts, "GET", "/api/projects/"+pid+"/kb", tok, "", nil)
	if code != 200 {
		t.Fatalf("kb get: %d %v", code, out)
	}
	kb := out["kb"].(map[string]interface{})
	if kb["enabled"] != true || kb["autoDoc"] != true {
		t.Fatalf("kb defaults wrong: %v", kb)
	}
	st := kb["stats"].(map[string]interface{})
	if st["docs"].(float64) < 1 || st["chunks"].(float64) < 1 {
		t.Fatalf("builtin doc not indexed: %v", st)
	}
	// 检索
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/kb/search", tok, `{"query":"鸿蒙 预算","topK":5}`, nil)
	if code != 200 {
		t.Fatalf("kb search: %d %v", code, out)
	}
	hits := out["hits"].([]interface{})
	if len(hits) == 0 {
		t.Fatalf("kb search no hits: %v", out)
	}
	first := hits[0].(map[string]interface{})
	if first["sourceId"] != "builtin:doc" || !strings.Contains(fmt.Sprint(first["snippet"]), "预算") || first["chunkId"] != "builtin:doc#1" {
		t.Fatalf("unexpected first hit: %v", first)
	}
	// 添加笔记来源
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/kb/sources", tok, `{"kind":"note","name":"项目术语表","content":"屿（yu-island）是灵动岛项目；TarsSecureGuard 是 Go 网关，强调零第三方依赖。"}`, nil)
	if code != 200 {
		t.Fatalf("kb add note: %d %v", code, out)
	}
	src := out["source"].(map[string]interface{})
	noteID := src["id"].(string)
	if noteID == "" || src["chunkCount"].(float64) < 1 {
		t.Fatalf("note source wrong: %v", src)
	}
	// 添加目录来源：跳过 .env 与二进制/非文本文件
	notesDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(notesDir, "obsidian.md"), []byte("# 客户偏好\n\n喜欢飞书式协作界面和 Obsidian 式编辑器。\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(notesDir, ".env"), []byte("SECRET=should-not-index\n"), 0o600)
	_ = os.WriteFile(filepath.Join(notesDir, "secret.key"), []byte("private-key-should-not-index"), 0o600)
	_ = os.WriteFile(filepath.Join(notesDir, "binary.txt"), []byte{0, 1, 2, 3}, 0o600)
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/kb/sources", tok, fmt.Sprintf(`{"kind":"folder","name":"Obsidian 资料库","path":%q}`, notesDir), nil)
	if code != 200 {
		t.Fatalf("kb add folder: %d %v", code, out)
	}
	src2 := out["source"].(map[string]interface{})
	folderID := src2["id"].(string)
	if src2["docCount"].(float64) != 1 || src2["chunkCount"].(float64) != 1 {
		t.Fatalf("folder should index exactly 1 text file: %v", src2)
	}
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/kb/search", tok, `{"query":"飞书 Obsidian 客户偏好"}`, nil)
	if code != 200 {
		t.Fatalf("kb search folder: %d %v", code, out)
	}
	foundFolder := false
	for _, h := range out["hits"].([]interface{}) {
		hm := h.(map[string]interface{})
		if hm["sourceId"] == folderID {
			foundFolder = true
		}
		if strings.Contains(fmt.Sprint(hm), "should-not-index") {
			t.Fatalf("secret file indexed: %v", hm)
		}
	}
	if !foundFolder {
		t.Fatalf("folder hit not found: %v", out["hits"])
	}
	// 内置工具 tm.kb_search
	ident := Identity{ID: "tester", Name: "tester", DisplayName: "测试员", Role: "admin"}
	toolOut, err := srv.execBuiltinTool(context.Background(), ident, pid, "tm.kb_search", map[string]interface{}{"query": "灵动岛", "topK": 3})
	if err != nil || !strings.Contains(toolOut, "项目术语表") || !strings.Contains(toolOut, "[KB:") {
		t.Fatalf("tm.kb_search output wrong: err=%v out=%s", err, toolOut)
	}
	// MCP 调用 tarsmind_kb_search
	mcpResp := doMCPRPC(t, ts, tok, "tools/call", map[string]interface{}{"name": "tarsmind_kb_search", "arguments": map[string]interface{}{"projectId": pid, "query": "TarsSecureGuard"}})
	if !strings.Contains(fmt.Sprint(mcpResp), "项目术语表") {
		t.Fatalf("mcp kb search failed: %v", mcpResp)
	}
	// 知识库上下文注入（enabled=true）与关闭后为空
	ws, _ := srv.Store.SnapshotWorkspace(pid)
	ctxText := srv.kbContextFor(ws, pid, "鸿蒙 安卓 飞书", 4, 2200)
	if !strings.Contains(ctxText, "项目知识库参考") || !strings.Contains(ctxText, "[KB:项目文档#") {
		t.Fatalf("kb prompt context wrong: %q", ctxText)
	}
	code, out = do(t, ts, "PUT", "/api/projects/"+pid+"/kb/settings", tok, `{"enabled":false,"autoDoc":false}`, nil)
	if code != 200 {
		t.Fatalf("kb settings: %d %v", code, out)
	}
	ws2, _ := srv.Store.SnapshotWorkspace(pid)
	if srv.kbContextFor(ws2, pid, "鸿蒙", 4, 2000) != "" {
		t.Fatalf("disabled kb should not inject context")
	}
	if kbOf(ws2).AutoDoc || kbOf(ws2).Enabled {
		t.Fatalf("kb settings not persisted: %+v", kbOf(ws2))
	}
	// 重建索引：笔记 + 目录仍可重建；删除笔记来源
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/kb/reindex", tok, `{}`, nil)
	if code != 200 {
		t.Fatalf("reindex: %d %v", code, out)
	}
	code, _ = do(t, ts, "DELETE", "/api/projects/"+pid+"/kb/sources/"+noteID, tok, "", nil)
	if code != 200 {
		t.Fatalf("delete note source failed: %d", code)
	}
	code, _ = do(t, ts, "DELETE", "/api/projects/"+pid+"/kb/sources/builtin:doc", tok, "", nil)
	if code != 400 {
		t.Fatalf("builtin source delete should be 400, got %d", code)
	}
	// 上传后统计：只剩内置 doc/mindmap/shared + folder（autoDoc=false 时 builtin doc 被剔除）
	code, out = do(t, ts, "GET", "/api/projects/"+pid+"/kb", tok, "", nil)
	if code != 200 {
		t.Fatalf("kb get after: %d", code)
	}
	srcs := out["kb"].(map[string]interface{})["sources"].([]interface{})
	for _, it := range srcs {
		m := it.(map[string]interface{})
		if m["id"] == "builtin:doc" {
			t.Fatalf("builtin doc should be excluded when autoDoc=false")
		}
		if m["id"] == noteID {
			t.Fatalf("deleted note source still present")
		}
	}
}

func doMCPRPC(t *testing.T, ts *httptest.Server, token, method string, params interface{}) map[string]interface{} {
	t.Helper()
	payload, _ := json.Marshal(map[string]interface{}{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, _ := http.NewRequest("POST", ts.URL+"/mcp", strings.NewReader(string(payload)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("mcp rpc: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var env map[string]interface{}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("mcp response invalid: %v %s", err, raw)
	}
	return env
}

func TestOrgModesKBInjectionAndAutoCycles(t *testing.T) {
	// 1) 捕获型模拟 LLM：验证规划提示词含模式约束 + 知识库片段，并把计划落成可执行组织
	var captured [][]byte
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		captured = append(captured, body)
		var req struct {
			Model    string       `json:"model"`
			Messages []LLMMessage `json:"messages"`
			Tools    []LLMTool    `json:"tools"`
		}
		_ = json.Unmarshal(body, &req)
		findTool := func(sub string) string {
			for _, tl := range req.Tools {
				if strings.Contains(tl.Function.Name, sub) {
					return tl.Function.Name
				}
			}
			return ""
		}
		allText, lastUser := "", ""
		toolCount := 0
		for _, m := range req.Messages {
			if m.Role == "user" || m.Role == "system" {
				allText += m.Content + "\n"
			}
			if m.Role == "user" {
				lastUser = m.Content
			}
			if m.Role == "tool" {
				toolCount++
			}
		}
		reply := map[string]interface{}{"role": "assistant", "content": ""}
		usage := map[string]interface{}{"prompt_tokens": 100, "completion_tokens": 50, "total_tokens": 150}
		if strings.Contains(allText, "独立复核智能体") && strings.Contains(allText, "verdict") {
			reply["content"] = `{"verdict":"pass","score":92,"reasons":["证据完整"],"missing":[]}`
		} else if strings.Contains(lastUser, "周期复盘") {
			plan := map[string]interface{}{"summary": "复盘完成，追加下一步行动。", "tasks": []map[string]interface{}{{"ref": "n1", "title": "复盘追加任务", "description": "根据已完成结果整理下一步", "department": "研究部", "assigneeAgentId": orgMockAgentA, "reviewerAgentId": orgMockAgentB, "priority": 2, "expectedProof": []string{"下一步清单"}, "maxAttempts": 2}}, "taskUpdates": []interface{}{}}
			b, _ := json.Marshal(plan)
			reply["content"] = string(b)
		} else if strings.Contains(lastUser, "Worker 智能体") || strings.Contains(lastUser, "【你的任务】") {
			if toolCount == 0 {
				args, _ := json.Marshal(map[string]interface{}{"path": "departments/shared/worker-note.md", "content": "# Worker 交付\n\n这是 Worker 交付。", "summary": "Worker 共享说明"})
				reply["tool_calls"] = []map[string]interface{}{{"id": "c1", "type": "function", "function": map[string]interface{}{"name": findTool("shared_write"), "arguments": string(args)}}}
			} else {
				reply["content"] = "研究完成：结论与证据已产出。"
			}
		} else {
			plan := map[string]interface{}{
				"summary": "战略方案与执行路径", "charter": "结论需证据",
				"departments": []map[string]interface{}{{"name": "研究部", "mission": "收集事实与证据", "leadAgentId": orgMockAgentA, "workerAgentIds": []string{orgMockAgentA}}},
				"objectives":  []map[string]interface{}{{"id": "o1", "department": "研究部", "title": "完成研究结论", "why": "先搞清事实", "keyResults": []map[string]string{{"title": "形成结论", "metric": "结论条数", "target": "2"}}}},
				"tasks":       []map[string]interface{}{{"ref": "t1", "title": "核心调研任务", "description": "结合知识库完成核心调研", "department": "研究部", "objective": "o1", "assigneeAgentId": orgMockAgentA, "reviewerAgentId": orgMockAgentB, "dependsOn": []string{}, "priority": 1, "expectedProof": []string{"研究结论"}, "maxAttempts": 2}},
			}
			b, _ := json.Marshal(plan)
			reply["content"] = string(b)
		}
		resp := map[string]interface{}{"choices": []map[string]interface{}{{"message": reply, "finish_reason": "stop"}}, "usage": usage}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer llm.Close()

	srv, ts := newTestServer(t)
	_, a := createOptimizeAgent(t, ts, "模式测试智能体A", llm.URL)
	_, b := createOptimizeAgent(t, ts, "模式测试智能体B", llm.URL)
	orgMockAgentA, orgMockAgentB = a, b
	code, out := do(t, ts, "POST", "/api/projects", tok, `{"name":"模式与知识库测试","template":"story","positioning":"测试协作模式"}`, nil)
	if code != 201 {
		t.Fatalf("create project: %d", code)
	}
	pid := out["id"].(string)
	_, _ = do(t, ts, "POST", "/api/projects/"+pid+"/doc", tok, `{"baseRev":0,"doc":"# 战略背景\n\n公司预算上限 5000 元；所有方案必须优先考虑鸿蒙与安卓跨客户端。"}`, nil)

	// 2) 人类 CEO 模式：默认人工审批、不自动复盘；提示词包含模式约束与知识库片段
	payload := fmt.Sprintf(`{"goal":"制定跨客户端协作方案","mode":"human_ceo","ceoAgentId":%q,"agentIds":[%q,%q],"charter":"预算 5000 元"}`, a, a, b)
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/plan", tok, payload, nil)
	if code != 200 {
		t.Fatalf("plan human_ceo: %d %v", code, out)
	}
	org := mustOrg(t, out, "plan")
	if org["mode"] != OrgModeHumanCEO || org["autoApprove"] != false || org["autoReplan"] != false || org["phase"] != OrgPhaseAwaiting {
		t.Fatalf("human_ceo defaults wrong: mode=%v approve=%v replan=%v phase=%v", org["mode"], org["autoApprove"], org["autoReplan"], org["phase"])
	}
	if len(captured) == 0 {
		t.Fatalf("no LLM request captured")
	}
	planReq := string(captured[0])
	for _, want := range []string{"人类 CEO 主持", "幕僚长 / COO", "项目知识库参考", "预算上限 5000 元", "[KB:项目文档#"} {
		if !strings.Contains(planReq, want) {
			t.Fatalf("plan prompt missing %q", want)
		}
	}
	// 人类 CEO 模式不允许自动连续推进
	code, _ = do(t, ts, "POST", "/api/projects/"+pid+"/org/cycle", tok, `{"autoContinue":true}`, nil)
	if code != 400 {
		t.Fatalf("autoContinue should be rejected in human_ceo, got %d", code)
	}
	// 未知模式
	code, _ = do(t, ts, "POST", "/api/projects/"+pid+"/org/plan", tok, fmt.Sprintf(`{"goal":"x","mode":"bogus","ceoAgentId":%q,"agentIds":[%q]}`, a, a), nil)
	if code != 400 {
		t.Fatalf("bogus mode should be 400, got %d", code)
	}
	// 3) 切换为 AI CEO：自动调整默认开关，不清空组织
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/mode", tok, `{"mode":"ai_ceo"}`, nil)
	if code != 200 {
		t.Fatalf("switch mode: %d %v", code, out)
	}
	org = mustOrg(t, out, "mode")
	if org["mode"] != OrgModeAICEO || org["autoApprove"] != true || org["autoReplan"] != true || org["phase"] != OrgPhaseAwaiting {
		t.Fatalf("ai_ceo switch wrong: %v", org)
	}
	// 4) 审批并自动连续推进两轮：第一轮执行主任务+自动复盘追加任务，第二轮执行追加任务并再复盘
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/approve", tok, `{}`, nil)
	if code != 200 {
		t.Fatalf("approve: %d %v", code, out)
	}
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/cycle", tok, `{"autoContinue":true,"maxCycles":2,"parallel":2}`, nil)
	if code != 200 {
		t.Fatalf("auto cycle: %d %v", code, out)
	}
	cycles, _ := out["cycles"].([]interface{})
	if len(cycles) != 2 {
		t.Fatalf("expected 2 auto cycles, got %d: %v", len(cycles), out["cycles"])
	}
	org = mustOrg(t, out, "auto cycle")
	doneCount, taskCount := 0, 0
	for _, it := range org["tasks"].([]interface{}) {
		taskCount++
		tm := it.(map[string]interface{})
		if tm["status"] == OrgTaskDone {
			doneCount++
		}
	}
	if doneCount < 2 || taskCount < 2 {
		t.Fatalf("auto cycles should complete tasks and append replan tasks: done=%d total=%d", doneCount, taskCount)
	}
	// 5) advisor 模式切换后规划提示词切到顾问口径（检查提示词构造函数即可）
	adv := orgModeSpec(OrgModeAdvisor)
	if !strings.Contains(adv.PlanDirective, "不代替人类决策") || !strings.Contains(adv.PlanDirective, "humanGate=true") {
		t.Fatalf("advisor directive wrong: %s", adv.PlanDirective)
	}
	// 6) 当前助手连接登记 API
	code, out = do(t, ts, "POST", "/api/integrations/assistant/connect", tok, `{"name":"豆包助手（测试）","client":"doubao-work","via":"mcp+cli","note":"单元测试登记"}`, nil)
	if code != 200 {
		t.Fatalf("assistant connect: %d %v", code, out)
	}
	link := srv.Platform.AssistantLinkInfo()
	if !link.Connected || link.Name != "豆包助手（测试）" || link.LastSeen == "" {
		t.Fatalf("assistant link not stored: %+v", link)
	}
	asst := out["assistant"].(map[string]interface{})
	if asst["endpoint"] != srv.LocalURL+"/mcp" || asst["mcpToolsCount"].(float64) != 35 {
		t.Fatalf("assistant info wrong: %v", asst)
	}
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}
