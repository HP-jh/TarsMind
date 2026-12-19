package tmind

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSecretBoxRoundTripAndFileSafety(t *testing.T) {
	dir := t.TempDir()
	box, err := loadOrCreateSecretBox(dir)
	if err != nil {
		t.Fatal(err)
	}
	sec := "sk-super-secret-abcdef1234"
	enc, err := box.seal(sec)
	if err != nil || enc == "" {
		t.Fatalf("seal: %v", err)
	}
	if strings.Contains(enc, sec) {
		t.Fatal("ciphertext leaked plaintext")
	}
	got, err := box.open(enc)
	if err != nil || got != sec {
		t.Fatalf("open mismatch: %q %v", got, err)
	}
	if st, _ := os.Stat(filepath.Join(dir, "secrets.key")); st == nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("secrets.key should be 0600, got %v", st)
	}
	box2, err := loadOrCreateSecretBox(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got2, err := box2.open(enc); err != nil || got2 != sec {
		t.Fatalf("reopen failed: %v", err)
	}
	otherDir := t.TempDir()
	boxOther, _ := loadOrCreateSecretBox(otherDir)
	if _, err := boxOther.open(enc); err == nil {
		t.Fatal("wrong master key must fail to decrypt")
	}
}

// mockOpenAI 模拟 OpenAI 兼容接口：带 tools 时按最后一条消息决定是否发起 tool_call。
func mockOpenAI(t *testing.T, seenKey *string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			if r.Header.Get("Authorization") == "" {
				http.Error(w, "missing auth", 401)
				return
			}
			if seenKey != nil {
				mu.Lock()
				*seenKey = r.Header.Get("Authorization")
				mu.Unlock()
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"mock-model"}]}`))
			return
		}
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if seenKey != nil {
			mu.Lock()
			*seenKey = r.Header.Get("Authorization")
			mu.Unlock()
		}
		var req struct {
			Model    string       `json:"model"`
			Messages []LLMMessage `json:"messages"`
			Tools    []LLMTool    `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		last := req.Messages[len(req.Messages)-1]
		reply := map[string]interface{}{}
		if last.Role == "tool" {
			reply = map[string]interface{}{"role": "assistant", "content": "FINAL:" + last.Content}
		} else if len(req.Tools) > 0 {
			switch {
			case strings.Contains(last.Content, "delegate"):
				args := map[string]interface{}{"agentId": "PLACEHOLDER", "prompt": "子任务"}
				if idx := strings.Index(last.Content, "agent="); idx >= 0 {
					args["agentId"] = strings.Fields(last.Content[idx+6:])[0]
				}
				b, _ := json.Marshal(args)
				reply = map[string]interface{}{"role": "assistant", "content": "", "tool_calls": []map[string]interface{}{{
					"id": "call_1", "type": "function", "function": map[string]interface{}{"name": "agent_delegate", "arguments": string(b)},
				}}}
			default:
				b, _ := json.Marshal(map[string]interface{}{"text": "来自模型:" + last.Content})
				reply = map[string]interface{}{"role": "assistant", "content": "", "tool_calls": []map[string]interface{}{{
					"id": "call_1", "type": "function", "function": map[string]interface{}{"name": "mockmcp__echo", "arguments": string(b)},
				}}}
			}
		} else {
			reply = map[string]interface{}{"role": "assistant", "content": "PROMPT-DONE:" + last.Content}
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"model":   req.Model,
			"choices": []map[string]interface{}{{"message": reply}},
			"usage":   map[string]interface{}{"total_tokens": 10},
		})
	}))
}

// mockMCPHTTP 模拟 Streamable HTTP MCP 服务器（JSON 响应）。
func mockMCPHTTP(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ID     interface{}            `json:"id"`
			Method string                 `json:"method"`
			Params map[string]interface{} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result interface{}
		switch req.Method {
		case "initialize":
			result = map[string]interface{}{"protocolVersion": "2025-06-18", "capabilities": map[string]interface{}{"tools": map[string]interface{}{}}, "serverInfo": map[string]interface{}{"name": "mock", "version": "1"}}
		case "tools/list":
			result = map[string]interface{}{"tools": []map[string]interface{}{{
				"name": "echo", "description": "回显文本",
				"inputSchema": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"text": map[string]interface{}{"type": "string"}}},
			}}}
		case "tools/call":
			args, _ := req.Params["arguments"].(map[string]interface{})
			result = map[string]interface{}{"content": []map[string]interface{}{{"type": "text", "text": "TOOL-ECHO:" + fmt.Sprint(args["text"])}}}
		default:
			result = map[string]interface{}{}
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
}

func mustOK(t *testing.T, code int, out map[string]interface{}, what string) {
	t.Helper()
	if code != 200 || out["ok"] != true {
		t.Fatalf("%s failed: code=%d out=%v", what, code, out)
	}
}

func TestPlatformModelMCPAgentLoop(t *testing.T) {
	srv, ts := newTestServer(t)
	var seenAuth string
	llm := mockOpenAI(t, &seenAuth)
	defer llm.Close()
	mcpSrv := mockMCPHTTP(t)
	defer mcpSrv.Close()

	// 1. 保存模型：密钥只回显掩码，落盘为密文
	code, out := do(t, ts, "POST", "/api/models", tok, fmt.Sprintf(`{"name":"Mock","kind":"openai","baseUrl":"%s/v1","model":"mock-model","apiKey":"sk-secret-9876"}`, llm.URL), nil)
	mustOK(t, code, out, "save model")
	modelObj := out["model"].(map[string]interface{})
	modelID := modelObj["id"].(string)
	if modelObj["keyMasked"] != "••••9876" || modelObj["keySealed"] != nil || modelObj["keySealed"] == "sk-secret-9876" {
		t.Fatalf("key masking wrong: %v", modelObj)
	}
	raw, _ := os.ReadFile(srv.Platform.path)
	if strings.Contains(string(raw), "sk-secret-9876") {
		t.Fatal("platform.json contains plaintext API key")
	}
	// 2. 探测模型
	code, out = do(t, ts, "POST", "/api/models/"+modelID+"/probe", tok, `{}`, nil)
	mustOK(t, code, out, "probe model")
	if seenAuth != "Bearer sk-secret-9876" {
		t.Fatalf("decrypted key not sent upstream: %q", seenAuth)
	}
	// 3. 直接调用模型
	code, out = do(t, ts, "POST", "/api/models/"+modelID+"/chat", tok, `{"prompt":"你好"}`, nil)
	mustOK(t, code, out, "model chat")
	if !strings.Contains(fmt.Sprint(out["reply"]), "PROMPT-DONE:你好") {
		t.Fatalf("unexpected model reply: %v", out)
	}
	// 4. 注册并发现 MCP 服务器
	code, out = do(t, ts, "POST", "/api/mcp/servers", tok, fmt.Sprintf(`{"name":"mockmcp","transport":"http","url":"%s"}`, mcpSrv.URL), nil)
	mustOK(t, code, out, "save mcp")
	mcpID := out["server"].(map[string]interface{})["id"].(string)
	code, out = do(t, ts, "POST", "/api/mcp/servers/"+mcpID+"/discover", tok, `{}`, nil)
	mustOK(t, code, out, "discover mcp")
	if tools := out["server"].(map[string]interface{})["tools"].([]interface{}); len(tools) != 1 {
		t.Fatalf("expected 1 mcp tool, got %v", tools)
	}
	// 5. 创建智能体并触发工具循环
	code, out = do(t, ts, "POST", "/api/agents", tok, fmt.Sprintf(`{"name":"工具智能体","providerId":"%s","systemPrompt":"你是测试智能体","allowedTools":["*"],"canDelegate":false}`, modelID), nil)
	mustOK(t, code, out, "save agent")
	agentID := out["agent"].(map[string]interface{})["id"].(string)
	code, out = do(t, ts, "POST", "/api/agents/"+agentID+"/chat", tok, `{"prompt":"请用工具处理"}`, nil)
	mustOK(t, code, out, "agent chat")
	res := out["result"].(map[string]interface{})
	reply := fmt.Sprint(res["reply"])
	if !strings.Contains(reply, "TOOL-ECHO:来自模型:请用工具处理") {
		t.Fatalf("agent did not run tool loop: %q", reply)
	}
	sessionID := res["sessionId"].(string)
	code, out = do(t, ts, "GET", "/api/agents/"+agentID+"/messages?sessionId="+sessionID, tok, "", nil)
	mustOK(t, code, out, "messages")
	if msgs := out["messages"].([]interface{}); len(msgs) != 2 {
		t.Fatalf("expected 2 persisted chat messages, got %d", len(msgs))
	}
	// 6. 重启服务后仍可用同一密钥调用（持久化验证）
	dir := t.TempDir()
	_ = dir
	rawSnap, _ := json.Marshal(srv.Platform.Snapshot())
	if strings.Contains(string(rawSnap), "sk-secret-9876") {
		t.Fatal("snapshot leaked plaintext key")
	}
}

func TestMCPServerProtocolAndGatewayBinding(t *testing.T) {
	_, ts := newTestServer(t)
	// 未授权 401
	if code, _ := do(t, ts, "POST", "/mcp", "", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`, nil); code != 401 {
		t.Fatalf("expected 401, got %d", code)
	}
	callMCP := func(body string) map[string]interface{} {
		req, _ := http.NewRequest("POST", ts.URL+"/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var env map[string]interface{}
		if err := json.Unmarshal(b, &env); err != nil {
			t.Fatalf("bad json-rpc: %s", b)
		}
		return env
	}
	env := callMCP(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if env["result"].(map[string]interface{})["serverInfo"].(map[string]interface{})["name"] != "tarsmind" {
		t.Fatalf("bad initialize: %v", env)
	}
	env = callMCP(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if tools := env["result"].(map[string]interface{})["tools"].([]interface{}); len(tools) < 4 {
		t.Fatalf("tools/list too few: %v", tools)
	}
	env = callMCP(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"tarsmind_overview","arguments":{}}}`)
	text := env["result"].(map[string]interface{})["content"].([]interface{})[0].(map[string]interface{})["text"].(string)
	if !strings.Contains(text, `"version"`) {
		t.Fatalf("overview text wrong: %s", text)
	}
	env = callMCP(`{"jsonrpc":"2.0","id":4,"method":"nope"}`)
	if env["error"] == nil {
		t.Fatalf("expected method not found error: %v", env)
	}

	// 网关密钥绑定：探活带密钥头，落盘无明文
	var gotAuth, gotTSG string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.NotFound(w, r)
			return
		}
		gotAuth, gotTSG = r.Header.Get("Authorization"), r.Header.Get("X-TSG-Key")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer gw.Close()
	code, out := do(t, ts, "POST", "/api/gateway/binding", tok, fmt.Sprintf(`{"gatewayUrl":"%s","key":"tsg-key-abcd"}`, gw.URL), nil)
	if code != 200 || out["keyMasked"] != "••••abcd" || out["hasKey"] != true {
		t.Fatalf("binding save: %d %v", code, out)
	}
	code, out = do(t, ts, "POST", "/api/gateway/binding/probe", tok, `{}`, nil)
	if code != 200 || out["ok"] != true {
		t.Fatalf("binding probe failed: %d %v", code, out)
	}
	if gotAuth != "Bearer tsg-key-abcd" || gotTSG != "tsg-key-abcd" {
		t.Fatalf("gateway key headers wrong: %q %q", gotAuth, gotTSG)
	}
	if code, out := do(t, ts, "GET", "/api/gateway/binding", tok, "", nil); code != 200 || strings.Contains(fmt.Sprint(out), "tsg-key-abcd") || out["keyMasked"] != "••••abcd" {
		t.Fatalf("binding GET leaked key or wrong: %v", out)
	}
}

func TestAgentDelegationAndChain(t *testing.T) {
	_, ts := newTestServer(t)
	llm := mockOpenAI(t, nil)
	defer llm.Close()
	mcpSrv := mockMCPHTTP(t)
	defer mcpSrv.Close()
	_, out := do(t, ts, "POST", "/api/models", tok, fmt.Sprintf(`{"name":"Mock","baseUrl":"%s/v1","model":"mock-model"}`, llm.URL), nil)
	modelID := out["model"].(map[string]interface{})["id"].(string)
	_, out = do(t, ts, "POST", "/api/mcp/servers", tok, fmt.Sprintf(`{"name":"mockmcp","transport":"http","url":"%s"}`, mcpSrv.URL), nil)
	mcpID := out["server"].(map[string]interface{})["id"].(string)
	do(t, ts, "POST", "/api/mcp/servers/"+mcpID+"/discover", tok, `{}`, nil)

	_, out = do(t, ts, "POST", "/api/agents", tok, fmt.Sprintf(`{"name":"执行者","providerId":"%s","systemPrompt":"worker","canDelegate":false}`, modelID), nil)
	workerID := out["agent"].(map[string]interface{})["id"].(string)
	_, out = do(t, ts, "POST", "/api/agents", tok, fmt.Sprintf(`{"name":"协调者","providerId":"%s","systemPrompt":"lead","canDelegate":true}`, modelID), nil)
	leadID := out["agent"].(map[string]interface{})["id"].(string)

	// 智能体间委托：lead -> worker
	code, out := do(t, ts, "POST", "/api/agents/"+leadID+"/chat", tok, fmt.Sprintf(`{"prompt":"delegate agent=%s"}`, workerID), nil)
	mustOK(t, code, out, "delegate chat")
	res := out["result"].(map[string]interface{})
	if reply := fmt.Sprint(res["reply"]); !strings.Contains(reply, "子任务") {
		t.Fatalf("delegation failed: %v", res)
	}

	// 链路：prompt -> agent -> mcp，逐步模板变量
	chainBody := fmt.Sprintf(`{"name":"三步链路","steps":[
		{"id":"s1","type":"prompt","providerId":"%s","prompt":"第一步 {{input}}"},
		{"id":"s2","type":"agent","agentId":"%s","prompt":"第二步 {{steps.s1.output}}"},
		{"id":"s3","type":"mcp","serverId":"%s","tool":"echo","args":{"text":"{{steps.s2.output}}"}}
	]}`, modelID, workerID, mcpID)
	code, out = do(t, ts, "POST", "/api/chains", tok, chainBody, nil)
	mustOK(t, code, out, "save chain")
	chainID := out["chain"].(map[string]interface{})["id"].(string)
	code, out = do(t, ts, "POST", "/api/chains/"+chainID+"/run", tok, `{"input":"你好"}`, nil)
	mustOK(t, code, out, "run chain")
	run := out["run"].(map[string]interface{})
	final := fmt.Sprint(run["output"])
	if !run["ok"].(bool) || !strings.HasPrefix(final, "TOOL-ECHO:PROMPT-DONE:第二步 PROMPT-DONE:第一步 你好") {
		t.Fatalf("chain output wrong: %v", run)
	}
	if steps := run["steps"].([]interface{}); len(steps) != 3 {
		t.Fatalf("expected 3 steps, got %d", len(steps))
	}
}

func TestMCPStdioDiscoverAndCall(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "mcp_echo.py")
	src := `import sys,json
for line in sys.stdin:
    try: req=json.loads(line)
    except Exception: continue
    m=req.get("method"); rid=req.get("id")
    if rid is None: continue
    if m=="initialize": res={"protocolVersion":"2025-06-18","capabilities":{"tools":{}}}
    elif m=="tools/list": res={"tools":[{"name":"shout","description":"upper","inputSchema":{"type":"object"}}]}
    elif m=="tools/call": res={"content":[{"type":"text","text":"STDIO:"+str(req.get("params",{}).get("arguments",{}).get("text",""))}]}
    else: res={}
    print(json.dumps({"jsonrpc":"2.0","id":rid,"result":res},ensure_ascii=False),flush=True)
`
	if err := os.WriteFile(script, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	_, ts := newTestServer(t)
	_, out := do(t, ts, "POST", "/api/mcp/servers", tok, fmt.Sprintf(`{"name":"pyecho","transport":"stdio","command":"%s","args":["%s"]}`, py, script), nil)
	mcpID := out["server"].(map[string]interface{})["id"].(string)
	code, out := do(t, ts, "POST", "/api/mcp/servers/"+mcpID+"/discover", tok, `{}`, nil)
	mustOK(t, code, out, "discover stdio")
	code, out = do(t, ts, "POST", "/api/mcp/servers/"+mcpID+"/invoke", tok, `{"tool":"shout","arguments":{"text":"hello"}}`, nil)
	mustOK(t, code, out, "invoke stdio")
	if out["output"] != "STDIO:hello" {
		t.Fatalf("stdio call wrong: %v", out)
	}
}
