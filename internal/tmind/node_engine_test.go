package tmind

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// mockNodeLLM 模拟一个支持工具调用的 LLM：若提供 tools，则调用其中第一个工具；
// 收到 tool 结果后返回 "ECHO[工具输出]"。
func mockNodeLLM(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Model    string       `json:"model"`
			Messages []LLMMessage `json:"messages"`
			Tools    []LLMTool    `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		last := req.Messages[len(req.Messages)-1]
		var reply map[string]interface{}
		if last.Role == "tool" {
			reply = map[string]interface{}{"role": "assistant", "content": "ECHO[" + last.Content + "]"}
		} else if len(req.Tools) > 0 {
			name := req.Tools[0].Function.Name
			for _, tl := range req.Tools {
				if strings.HasPrefix(tl.Function.Name, "tm_") {
					name = tl.Function.Name
				}
			}
			reply = map[string]interface{}{"role": "assistant", "content": "", "tool_calls": []map[string]interface{}{{
				"id": "call_tm", "type": "function", "function": map[string]interface{}{"name": name, "arguments": "{}"},
			}}}
		} else {
			reply = map[string]interface{}{"role": "assistant", "content": "PLAIN:" + last.Content}
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"model":   req.Model,
			"choices": []map[string]interface{}{{"message": reply}},
			"usage":   map[string]interface{}{"total_tokens": 10},
		})
	}))
}

func callMCPJSON(t *testing.T, ts *httptest.Server, body string) map[string]interface{} {
	t.Helper()
	req, _ := http.NewRequest("POST", ts.URL+"/mcp", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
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

func mcpToolText(t *testing.T, env map[string]interface{}) (string, bool) {
	t.Helper()
	res, ok := env["result"].(map[string]interface{})
	if !ok {
		t.Fatalf("missing result: %v", env)
	}
	isErr, _ := res["isError"].(bool)
	content := res["content"].([]interface{})
	return content[0].(map[string]interface{})["text"].(string), isErr
}

func TestNodeEnrichmentFetchContextToolAndMCP(t *testing.T) {
	srv, ts := newTestServer(t)
	code, out := do(t, ts, "POST", "/api/projects", tok, `{"name":"富化测试","template":"story","positioning":"测试定位"}`, nil)
	if code != 201 {
		t.Fatalf("create project: %d %v", code, out)
	}
	pid := out["id"].(string)
	// 模板节点类型齐全
	ws := srv.Store.Get(pid)
	typeSeen := map[string]int{}
	for _, n := range ws.Mindmap.Nodes {
		typeSeen[n.Type]++
	}
	for _, want := range []string{"keypoint", "prompt", "context", "fetch", "agent", "tool", "run", "config", "collab", "review", "choice", "output", "module", "system"} {
		if typeSeen[want] == 0 {
			t.Fatalf("template missing node type %q: %v", want, typeSeen)
		}
	}
	if len(ws.Mindmap.Nodes) != 19 {
		t.Fatalf("expected 19 template nodes, got %d", len(ws.Mindmap.Nodes))
	}
	code, out = do(t, ts, "GET", "/api/node-types", tok, "", nil)
	if code != 200 || len(out["types"].([]interface{})) != 14 {
		t.Fatalf("node types endpoint wrong: %d %v", code, out)
	}
	// 写项目文档作为上下文来源
	if code, out := do(t, ts, "POST", "/api/projects/"+pid+"/doc", tok, `{"baseRev":1,"doc":"# 项目知识库\n这里是 TarsMind 的机密参考：蓝色海豚计划。"}`, nil); code != 200 {
		t.Fatalf("save doc: %d %v", code, out)
	}
	// 本地页面作为抓取源
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>T</title><script>alert('bad')</script></head><body><h1>抓取标题</h1><p>正文内容 hello fetch</p></body></html>`))
	}))
	defer page.Close()

	// 1) 新建 fetch 节点并真实抓取
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/nodes", tok, fmt.Sprintf(`{"type":"fetch","title":"抓取测试","parentId":"n1","layer":1,"x":700,"y":100,"url":"%s","fetchMode":"text"}`, page.URL), nil)
	mustOK(t, code, out, "add fetch node")
	fetchID := out["node"].(map[string]interface{})["id"].(string)
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/nodes/"+fetchID+"/run", tok, `{}`, nil)
	mustOK(t, code, out, "run fetch node")
	runObj := out["run"].(map[string]interface{})
	if out["echoed"] != true || out["simulated"] != false {
		t.Fatalf("fetch should be real echoed run: %v", out)
	}
	output := fmt.Sprint(runObj["output"])
	if !strings.Contains(output, "正文内容 hello fetch") || strings.Contains(output, "alert('bad')") {
		t.Fatalf("fetch output wrong: %q", output)
	}
	ws = srv.Store.Get(pid)
	fn := findNodeByID(ws, fetchID)
	if fn == nil || fn.Status != "done" || !strings.Contains(fn.Output, "抓取标题") {
		t.Fatalf("fetch node not echoed back: %+v", fn)
	}
	if len(ws.Timeline.Events) == 0 || ws.Timeline.Events[len(ws.Timeline.Events)-1].Kind != "fetch" {
		t.Fatalf("fetch timeline event missing: %+v", ws.Timeline.Events)
	}

	// 2) 新增 context 节点引用 doc / n2 / URL，运行时构建上下文
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/nodes", tok, fmt.Sprintf(`{"type":"context","title":"上下文构建测试","parentId":"n1","layer":1,"x":760,"y":220,"sources":["doc","n2","%s"]}`, page.URL), nil)
	mustOK(t, code, out, "add context node")
	ctxID := out["node"].(map[string]interface{})["id"].(string)
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/nodes/"+ctxID+"/run", tok, `{}`, nil)
	mustOK(t, code, out, "run context node")
	ctxOut := fmt.Sprint(out["run"].(map[string]interface{})["output"])
	for _, want := range []string{"蓝色海豚计划", "目标拆解", "正文内容 hello fetch"} {
		if !strings.Contains(ctxOut, want) {
			t.Fatalf("context output missing %q: %s", want, ctxOut)
		}
	}

	// 3) 配置/更新节点 + 内置工具节点真实执行
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/nodes", tok, `{"type":"tool","title":"列出节点工具","parentId":"n1","layer":1,"x":900,"y":100,"serverId":"builtin","tool":"tm.list_nodes","args":{}}`, nil)
	mustOK(t, code, out, "add tool node")
	toolID := out["node"].(map[string]interface{})["id"].(string)
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/nodes/"+toolID+"/run", tok, `{}`, nil)
	mustOK(t, code, out, "run builtin tool node")
	toolOut := fmt.Sprint(out["run"].(map[string]interface{})["output"])
	if !strings.Contains(toolOut, `"id":"n1"`) || !strings.Contains(toolOut, `"type":"fetch"`) {
		t.Fatalf("tool node output wrong: %s", toolOut)
	}
	// tool 节点调用 tm.doc.read 也走参数与上下文
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/nodes", tok, `{"type":"tool","title":"读文档","parentId":"n1","layer":1,"serverId":"builtin","tool":"tm.doc.read","args":{"limit":12}}`, nil)
	mustOK(t, code, out, "add doc tool node")
	docToolID := out["node"].(map[string]interface{})["id"].(string)
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/nodes/"+docToolID+"/run", tok, `{}`, nil)
	mustOK(t, code, out, "run doc tool node")
	if got := fmt.Sprint(out["run"].(map[string]interface{})["output"]); !strings.Contains(got, "项目知识库") {
		t.Fatalf("doc tool output wrong: %q", got)
	}

	// 4) MCP Server 工具：节点类型/目录/创建/补丁/运行/上下文
	env := callMCPJSON(t, ts, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	tools := env["result"].(map[string]interface{})["tools"].([]interface{})
	if len(tools) < 14 {
		t.Fatalf("expected extended tools/list >=14, got %d", len(tools))
	}
	var toolNames []string
	for _, tl := range tools {
		toolNames = append(toolNames, tl.(map[string]interface{})["name"].(string))
	}
	joined := strings.Join(toolNames, ",")
	for _, want := range []string{"tarsmind_node_create", "tarsmind_node_patch", "tarsmind_node_run", "tarsmind_context", "tarsmind_fetch_url", "tarsmind_tools_catalog"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("tools/list missing %s: %s", want, joined)
		}
	}
	env = callMCPJSON(t, ts, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"tarsmind_node_types","arguments":{}}}`)
	text, isErr := mcpToolText(t, env)
	if isErr || !strings.Contains(text, `"fetch"`) || !strings.Contains(text, `"config"`) {
		t.Fatalf("node types tool wrong: %s", text)
	}
	env = callMCPJSON(t, ts, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"tarsmind_tools_catalog","arguments":{}}}`)
	text, isErr = mcpToolText(t, env)
	if isErr || !strings.Contains(text, "tm.fetch_url") {
		t.Fatalf("tools catalog wrong: %s", text)
	}
	env = callMCPJSON(t, ts, fmt.Sprintf(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"tarsmind_node_create","arguments":{"projectId":"%s","type":"agent","title":"MCP 新节点","parentId":"n1","layer":1,"prompt":"测试","tools":["tm.context"],"sources":["doc"]}}}`, pid))
	text, isErr = mcpToolText(t, env)
	if isErr || !strings.Contains(text, `"title": "MCP 新节点"`) {
		t.Fatalf("mcp node create wrong: %s", text)
	}
	var created struct {
		OK   bool `json:"ok"`
		Node Node `json:"node"`
	}
	_ = json.Unmarshal([]byte(text), &created)
	if created.Node.ID == "" || len(created.Node.Tools) != 1 || created.Node.Tools[0] != "tm.context" {
		t.Fatalf("mcp created node fields wrong: %+v", created.Node)
	}
	env = callMCPJSON(t, ts, fmt.Sprintf(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"tarsmind_node_patch","arguments":{"projectId":"%s","nodeId":"%s","patch":{"status":"waiting","context":"补充背景"}}}}`, pid, created.Node.ID))
	text, isErr = mcpToolText(t, env)
	if isErr || !strings.Contains(text, `"status": "waiting"`) || !strings.Contains(text, `"context": "补充背景"`) {
		t.Fatalf("mcp node patch wrong: %s", text)
	}
	env = callMCPJSON(t, ts, fmt.Sprintf(`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"tarsmind_node_run","arguments":{"projectId":"%s","nodeId":"%s"}}}`, pid, docToolID))
	text, isErr = mcpToolText(t, env)
	if isErr || !strings.Contains(text, `"echoed": true`) {
		t.Fatalf("mcp node run wrong: %s", text)
	}
	env = callMCPJSON(t, ts, fmt.Sprintf(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"tarsmind_context","arguments":{"projectId":"%s","nodeId":"%s"}}}`, pid, ctxID))
	text, isErr = mcpToolText(t, env)
	if isErr || !strings.Contains(text, "蓝色海豚计划") {
		t.Fatalf("mcp context wrong: %s", text)
	}
	env = callMCPJSON(t, ts, fmt.Sprintf(`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"tarsmind_fetch_url","arguments":{"url":"%s"}}}`, page.URL))
	text, isErr = mcpToolText(t, env)
	if isErr || !strings.Contains(text, "正文内容 hello fetch") {
		t.Fatalf("mcp fetch_url wrong: %s", text)
	}
}

func TestNodeAgentEchoToolsOverride(t *testing.T) {
	srv, ts := newTestServer(t)
	code, out := do(t, ts, "POST", "/api/projects", tok, `{"name":"回显测试","template":"story","positioning":"测试定位"}`, nil)
	if code != 201 {
		t.Fatalf("create project: %d %v", code, out)
	}
	pid := out["id"].(string)
	if code, out := do(t, ts, "POST", "/api/projects/"+pid+"/doc", tok, `{"baseRev":1,"doc":"回显文档：项目蓝鲸计划"}`, nil); code != 200 {
		t.Fatalf("save doc: %d %v", code, out)
	}
	llm := mockNodeLLM(t)
	defer llm.Close()
	code, out = do(t, ts, "POST", "/api/models", tok, fmt.Sprintf(`{"name":"NodeMock","kind":"openai","baseUrl":"%s/v1","model":"mock-model","apiKey":"sk-test-node"}`, llm.URL), nil)
	mustOK(t, code, out, "save model")
	modelID := out["model"].(map[string]interface{})["id"].(string)
	code, out = do(t, ts, "POST", "/api/agents", tok, fmt.Sprintf(`{"name":"写作智能体","providerId":"%s","systemPrompt":"你是节点执行智能体","allowedTools":["*"],"canDelegate":false}`, modelID), nil)
	mustOK(t, code, out, "save agent")
	agentID := out["agent"].(map[string]interface{})["id"].(string)

	// 未绑定智能体的 run 节点必须明确失败，不能假装执行
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/nodes/n19/run", tok, `{}`, nil)
	if code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "未绑定平台智能体") {
		t.Fatalf("unbound run node should fail clearly: %d %v", code, out)
	}

	// 绑定智能体、覆盖工具白名单为 tm.list_nodes，并补充参考上下文与 doc 来源
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/nodes/n4/patch", tok, fmt.Sprintf(`{"agentId":"%s","prompt":"列出节点并报告","tools":["tm.list_nodes"],"context":"背景：节点回显实验","sources":["doc"]}`, agentID), nil)
	mustOK(t, code, out, "patch n4")
	n4 := out["node"].(map[string]interface{})
	if n4["agentId"] != agentID || len(n4["tools"].([]interface{})) != 1 {
		t.Fatalf("patch not persisted: %v", n4)
	}
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/nodes/n4/run", tok, `{}`, nil)
	mustOK(t, code, out, "run agent node")
	if out["echoed"] != true || out["simulated"] != false {
		t.Fatalf("agent node run should be echoed: %v", out)
	}
	runObj := out["run"].(map[string]interface{})
	if runObj["agentId"] != agentID || runObj["status"] != "done" {
		t.Fatalf("run record wrong: %v", runObj)
	}
	steps, _ := runObj["steps"].([]interface{})
	toolStepOK := false
	for _, st := range steps {
		sm := st.(map[string]interface{})
		if sm["type"] == "tool" && sm["name"] == "tm_list_nodes" && sm["ok"] == true {
			toolStepOK = true
		}
	}
	if !toolStepOK {
		t.Fatalf("node tools override not used (steps=%v)", steps)
	}
	reply := fmt.Sprint(runObj["output"])
	if !strings.Contains(reply, "ECHO[") || !strings.Contains(reply, `"id":"n1"`) {
		t.Fatalf("agent echo output should include builtin tool result: %q", reply)
	}
	ws := srv.Store.Get(pid)
	n := findNodeByID(ws, "n4")
	if n == nil || n.Status != "done" || n.Output != reply || n.LastRunID == "" {
		t.Fatalf("node echo not persisted: %+v", n)
	}
	if len(ws.Timeline.Events) == 0 || ws.Timeline.Events[len(ws.Timeline.Events)-1].Kind != "agent-echo" {
		t.Fatalf("agent-echo timeline event missing: %+v", ws.Timeline.Events)
	}
	lastRun := ws.Runs[len(ws.Runs)-1]
	if lastRun.AgentID != agentID || lastRun.Status != "done" || len(lastRun.Steps) == 0 {
		t.Fatalf("run record not persisted: %+v", lastRun)
	}

	// 通过标题自动匹配智能体（不显式 agentId）：重置 n5 的 agentId 为空，标题为“写作智能体”
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/nodes/n5/patch", tok, `{"agentId":"","prompt":"自动匹配测试"}`, nil)
	mustOK(t, code, out, "clear n5 agent")
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/nodes/n5/run", tok, `{}`, nil)
	mustOK(t, code, out, "run title-matched agent node")
	runObj = out["run"].(map[string]interface{})
	if runObj["agentId"] != agentID || runObj["status"] != "done" {
		t.Fatalf("title-matched agent should run: %v", runObj)
	}
}
