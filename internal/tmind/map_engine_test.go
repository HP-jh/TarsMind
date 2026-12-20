package tmind

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testAdmin() Identity {
	return Identity{ID: "u-test", Name: "tester", DisplayName: "测试管理员", Role: "global_admin"}
}

// mockOptimizeLLM 按 mode 模拟自动优化时的模型工具调用：
//   - success：第一轮调用 map_apply（新增合法 context 节点），第二轮调用 map_test，最后总结。
//   - fail：第一轮调用 map_apply（新增带非法 ftp URL 的 fetch 节点，结构合法但语义测试报错），随后直接总结。
func mockOptimizeLLM(t *testing.T, mode string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model    string       `json:"model"`
			Messages []LLMMessage `json:"messages"`
			Tools    []LLMTool    `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		findTool := func(sub string) string {
			for _, tl := range req.Tools {
				if strings.Contains(tl.Function.Name, sub) {
					return tl.Function.Name
				}
			}
			return ""
		}
		toolCount := 0
		for _, m := range req.Messages {
			if m.Role == "tool" {
				toolCount++
			}
		}
		reply := map[string]interface{}{"role": "assistant", "content": ""}
		if toolCount == 0 {
			var ops []map[string]interface{}
			if mode == "fail" {
				ops = []map[string]interface{}{{
					"op": "add_node", "id": "badf", "parentId": "n1", "type": "fetch", "title": "坏抓取节点",
					"url": "ftp://bad.example/x", "layer": 1, "x": -660, "y": -200,
				}}
			} else {
				ops = []map[string]interface{}{{
					"op": "add_node", "id": "optx", "parentId": "n1", "type": "context", "title": "优化补充上下文",
					"context": "由自动优化智能体补充的上下文", "sources": []string{"doc", "n2"}, "layer": 1, "x": -660, "y": 240,
				}, {
					"op": "update_node", "id": "n15", "url": "https://example.com", "prompt": "抓取示例页面作为外部参考",
				}}
			}
			args, _ := json.Marshal(map[string]interface{}{"ops": ops, "summary": "自动优化：补充上下文与抓取源"})
			reply["tool_calls"] = []map[string]interface{}{{
				"id": "call_apply", "type": "function",
				"function": map[string]interface{}{"name": findTool("map_apply"), "arguments": string(args)},
			}}
		} else if mode == "success" && toolCount == 1 {
			reply["tool_calls"] = []map[string]interface{}{{
				"id": "call_test", "type": "function",
				"function": map[string]interface{}{"name": findTool("map_test"), "arguments": "{}"},
			}}
		} else if mode == "success" {
			reply["content"] = "优化完成：新增「优化补充上下文」节点并补全 n15 抓取源，自检通过。"
		} else {
			reply["content"] = "已按要求优化导图。"
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"model":   req.Model,
			"choices": []map[string]interface{}{{"message": reply}},
			"usage":   map[string]interface{}{"total_tokens": 20},
		})
	}))
}

func createOptimizeAgent(t *testing.T, ts *httptest.Server, name, llmURL string) (string, string) {
	t.Helper()
	code, out := do(t, ts, "POST", "/api/models", tok, fmt.Sprintf(`{"name":"%s模型","kind":"openai","baseUrl":"%s/v1","model":"mock-opt","apiKey":"sk-test-1234"}`, name, llmURL), nil)
	mustOK(t, code, out, "save model")
	modelID := out["model"].(map[string]interface{})["id"].(string)
	code, out = do(t, ts, "POST", "/api/agents", tok, fmt.Sprintf(`{"name":"%s","providerId":"%s","systemPrompt":"你是导图优化智能体","allowedTools":["tm.context"],"canDelegate":false}`, name, modelID), nil)
	mustOK(t, code, out, "save agent")
	agentID := out["agent"].(map[string]interface{})["id"].(string)
	return modelID, agentID
}

func TestMapSnapshotsApplyRollback(t *testing.T) {
	srv, ts := newTestServer(t)
	code, out := do(t, ts, "POST", "/api/projects", tok, `{"name":"快照回滚测试","template":"story","positioning":"测试导图优化闭环"}`, nil)
	if code != 201 {
		t.Fatalf("create project: %d %v", code, out)
	}
	pid := out["id"].(string)

	// 1. 手动快照
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/snapshots", tok, `{"name":"基线快照","reason":"应用 ops 前"}`, nil)
	mustOK(t, code, out, "create snapshot")
	baseSnap := out["snapshot"].(map[string]interface{})
	if baseSnap["id"] == "" || baseSnap["nodeCount"].(float64) != 19 {
		t.Fatalf("bad snapshot: %v", baseSnap)
	}
	baseID := baseSnap["id"].(string)
	code, out = do(t, ts, "GET", "/api/projects/"+pid+"/snapshots/"+baseID, tok, "", nil)
	mustOK(t, code, out, "get snapshot")
	if len(out["snapshot"].(map[string]interface{})["mindmap"].(map[string]interface{})["nodes"].([]interface{})) != 19 {
		t.Fatalf("full snapshot missing mindmap")
	}

	// 2. 批量原子更新：新增/更新/移动/连线
	applyBody := `{
		"baseRev": 1,
		"summary": "补充优化上下文与抓取源",
		"ops": [
			{"op":"add_node","ref":"opt","parentId":"n1","type":"context","title":"优化补充上下文","context":"来自智能体","sources":["doc","n2"],"layer":1,"x":-640,"y":300},
			{"op":"update_node","id":"opt","prompt":"综合文档与 n2 任务输出"},
			{"op":"update_node","id":"n15","url":"https://example.com","prompt":"抓取示例页面","tools":["tm.fetch_url"]},
			{"op":"move_node","id":"n7","x":880,"y":777},
			{"op":"connect_nodes","from":"opt","to":"n3","label":"引用"}
		]
	}`
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/map/apply", tok, applyBody, nil)
	mustOK(t, code, out, "map apply")
	res := out["result"].(map[string]interface{})
	if res["applied"].(float64) != 5 || res["snapshotId"] == "" {
		t.Fatalf("unexpected apply result: %v", res)
	}
	ws := srv.Store.Get(pid)
	nodeIDs := res["nodeIds"].(map[string]interface{})
	optID, _ := nodeIDs["opt"].(string)
	if optID == "" {
		t.Fatalf("apply result missing ref->id mapping: %v", res)
	}
	opt := findNodeByID(ws, optID)
	if opt == nil || opt.Type != "context" || opt.Prompt != "综合文档与 n2 任务输出" || opt.Title != "优化补充上下文" {
		t.Fatalf("added node wrong: %+v", opt)
	}
	n15 := findNodeByID(ws, "n15")
	if n15 == nil || n15.URL != "https://example.com" || len(n15.Tools) != 1 || n15.Tools[0] != "tm.fetch_url" {
		t.Fatalf("updated n15 wrong: %+v", n15)
	}
	n7 := findNodeByID(ws, "n7")
	if n7 == nil || n7.X != 880 || n7.Y != 777 {
		t.Fatalf("move node wrong: %+v", n7)
	}
	foundEdge := false
	for _, e := range ws.Mindmap.Edges {
		if e.From == optID && e.To == "n3" && e.Label == "引用" {
			foundEdge = true
		}
	}
	if !foundEdge {
		t.Fatalf("cross edge missing: %+v", ws.Mindmap.Edges)
	}
	if !strings.Contains(ws.Doc, "- [["+optID+"]] 优化补充上下文（pending）") {
		t.Fatalf("doc not synced with new node: %s", ws.Doc)
	}
	foundTimeline := false
	for _, ev := range ws.Timeline.Events {
		if ev.Kind == "optimize" && strings.Contains(ev.Title, "补充优化上下文") {
			foundTimeline = true
		}
	}
	if !foundTimeline {
		t.Fatalf("optimize timeline event missing: %+v", ws.Timeline.Events)
	}
	if len(ws.MapSnapshots) < 2 {
		t.Fatalf("auto pre-snapshot missing, count=%d", len(ws.MapSnapshots))
	}
	// 自动快照保存的是变更前状态（19 节点，无 opt）。
	autoSnap := ws.MapSnapshots[len(ws.MapSnapshots)-1]
	if autoSnap.NodeCount != 19 || findNodeByID(&Workspace{Mindmap: autoSnap.Mindmap}, optID) != nil {
		t.Fatalf("auto snapshot should be pre-change: %+v", autoSnap.Meta())
	}

	// 3. 非法 ops 原子失败：不修改 rev、标题、节点数。
	revBefore := ws.Rev
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/map/apply", tok, `{"ops":[{"op":"update_node","id":"n2","title":"不应生效"},{"op":"update_node","id":"n999","title":"不存在"}]}`, nil)
	if code != 400 {
		t.Fatalf("invalid apply should 400, got %d %v", code, out)
	}
	ws = srv.Store.Get(pid)
	if ws.Rev != revBefore || findNodeByID(ws, "n2").Title == "不应生效" {
		t.Fatalf("failed apply leaked changes: rev=%d title=%s", ws.Rev, findNodeByID(ws, "n2").Title)
	}
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/map/apply", tok, `{"ops":[{"op":"add_node","id":"badlayer","parentId":"n1","layer":99,"title":"越界"}]}`, nil)
	if code != 400 || srv.Store.Get(pid).Rev != revBefore {
		t.Fatalf("layer-invalid apply should fail atomically: %d %v", code, out)
	}

	// 4. 测试接口：模板 + 更新后应可返回结构化报告
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/map/test", tok, `{}`, nil)
	if code != 200 {
		t.Fatalf("map test failed: %d %v", code, out)
	}
	rep := out["report"].(map[string]interface{})
	if rep["nodes"].(float64) != 20 || rep["score"].(float64) <= 0 {
		t.Fatalf("unexpected test report: %v", rep)
	}

	// 5. 回滚到基线快照：恢复 19 节点、文档同步恢复、回滚前自动备份
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/snapshots/"+baseID+"/rollback", tok, `{"restoreDoc":true}`, nil)
	mustOK(t, code, out, "rollback snapshot")
	if out["backupSnapshot"].(map[string]interface{})["name"] != "回滚前自动备份" {
		t.Fatalf("rollback safety backup missing: %v", out)
	}
	ws = srv.Store.Get(pid)
	if len(ws.Mindmap.Nodes) != 19 || findNodeByID(ws, optID) != nil {
		t.Fatalf("rollback did not restore nodes: %d", len(ws.Mindmap.Nodes))
	}
	if findNodeByID(ws, "n15").URL != "" || findNodeByID(ws, "n7").X == 880 {
		t.Fatalf("rollback did not restore node fields")
	}
	if strings.Contains(ws.Doc, "[["+optID+"]]") {
		t.Fatalf("rollback should restore doc node lines too: %s", ws.Doc)
	}
	rollbackEvent := false
	for _, ev := range ws.Timeline.Events {
		if ev.Kind == "rollback" && strings.Contains(ev.Title, "基线快照") {
			rollbackEvent = true
		}
	}
	if !rollbackEvent {
		t.Fatalf("rollback timeline event missing")
	}

	// 6. 内置工具 tm.map_snapshot / tm.map_snapshots / tm.map_rollback 也可被智能体调用
	text, err := srv.execBuiltinTool(context.Background(), testAdmin(), pid, "tm.map_snapshot", map[string]interface{}{"name": "工具快照"})
	if err != nil {
		t.Fatalf("builtin map_snapshot: %v", err)
	}
	var snapRes map[string]interface{}
	_ = json.Unmarshal([]byte(text), &snapRes)
	toolSnapID := snapRes["snapshot"].(map[string]interface{})["id"].(string)
	// 改一下再回滚
	_, err = srv.Store.ApplyMapOps(pid, testAdmin(), 0, []MapOp{{Op: "update_node", ID: "n2", Title: strPtr("工具回滚前标题")}}, "工具回滚测试", "")
	if err != nil {
		t.Fatalf("apply before builtin rollback: %v", err)
	}
	text, err = srv.execBuiltinTool(context.Background(), testAdmin(), pid, "tm.map_rollback", map[string]interface{}{"snapshotId": toolSnapID})
	if err != nil {
		t.Fatalf("builtin map_rollback: %v", err)
	}
	if !strings.Contains(text, `"ok":true`) {
		t.Fatalf("badrollback tool output: %s", text)
	}
	if findNodeByID(srv.Store.Get(pid), "n2").Title == "工具回滚前标题" {
		t.Fatalf("builtin rollback did not restore title")
	}
}

func strPtr(s string) *string { return &s }

func TestMapTestReportDetectsErrors(t *testing.T) {
	srv, ts := newTestServer(t)
	code, out := do(t, ts, "POST", "/api/projects", tok, `{"name":"测试报告","template":"story","positioning":"x"}`, nil)
	if code != 201 {
		t.Fatal(out)
	}
	pid := out["id"].(string)
	rep, err := srv.TestProjectMap(pid)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK || rep.Errors != 0 || rep.Nodes != 19 {
		t.Fatalf("template report should have no errors: %+v", rep)
	}
	if rep.Warnings == 0 {
		t.Fatalf("template should surface warnings (unbound agent / empty fetch url), got none; score=%d", rep.Score)
	}
	// 加入语义非法的 tool 节点（结构合法但工具不存在）→ 测试应判 error
	_, err = srv.Store.ApplyMapOps(pid, testAdmin(), 0, []MapOp{{
		Op: "add_node", ID: "badtool", ParentID: strPtr("n1"), Type: strPtr("tool"), Title: strPtr("坏工具节点"),
		ServerID: strPtr("builtin"), Tool: strPtr("tm.not_exists"), Layer: intPtr(1), X: floatPtr(-700), Y: floatPtr(100),
	}}, "加入坏工具节点", "")
	if err != nil {
		t.Fatalf("apply bad tool node should pass structural validation: %v", err)
	}
	rep, err = srv.TestProjectMap(pid)
	if err != nil {
		t.Fatal(err)
	}
	if rep.OK || rep.Errors == 0 {
		t.Fatalf("expected semantic error for unknown builtin tool: %+v", rep)
	}
	hasCode := false
	for _, it := range rep.Issues {
		if it.Code == "tool-unknown-builtin" && it.NodeID == "badtool" {
			hasCode = true
		}
	}
	if !hasCode {
		t.Fatalf("missing tool-unknown-builtin issue: %+v", rep.Issues)
	}
}

func intPtr(i int) *int           { return &i }
func floatPtr(f float64) *float64 { return &f }

func TestAutoOptimizeSuccessAndRollback(t *testing.T) {
	srv, ts := newTestServer(t)
	code, out := do(t, ts, "POST", "/api/projects", tok, `{"name":"自动优化测试","template":"story","positioning":"验证智能体优化闭环"}`, nil)
	if code != 201 {
		t.Fatal(out)
	}
	pid := out["id"].(string)

	okLLM := mockOptimizeLLM(t, "success")
	defer okLLM.Close()
	_, okAgent := createOptimizeAgent(t, ts, "成功优化智能体", okLLM.URL)

	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/map/optimize", tok, fmt.Sprintf(`{"agentId":"%s","instruction":"补充上下文与抓取源"}`, okAgent), nil)
	if code != 200 {
		t.Fatalf("optimize success flow HTTP %d: %v", code, out)
	}
	if out["ok"] != true {
		t.Fatalf("optimize success flow not ok: %v", out)
	}
	res := out["result"].(map[string]interface{})
	if res["changed"] != true || res["rolledBack"] != false {
		t.Fatalf("unexpected flags: %v", res)
	}
	if res["preSnapshotId"] == "" || res["final"] == nil {
		t.Fatalf("missing snapshot/final report: %v", res)
	}
	if res["after"].(map[string]interface{})["ok"] != true {
		t.Fatalf("after report should pass: %v", res["after"])
	}
	if !strings.Contains(fmt.Sprint(res["reply"]), "优化完成") {
		t.Fatalf("reply missing: %v", res["reply"])
	}
	steps := res["steps"].([]interface{})
	sawApply, sawTest := false, false
	for _, raw := range steps {
		step := raw.(map[string]interface{})
		if step["type"] == "tool" {
			name := fmt.Sprint(step["name"])
			if strings.Contains(name, "map_apply") && step["ok"] == true {
				sawApply = true
			}
			if strings.Contains(name, "map_test") && step["ok"] == true {
				sawTest = true
			}
		}
	}
	if !sawApply || !sawTest {
		t.Fatalf("expected map_apply + map_test tool steps, got %v", steps)
	}
	ws := srv.Store.Get(pid)
	if len(ws.Mindmap.Nodes) != 20 {
		t.Fatalf("optimize should add 1 node, got %d", len(ws.Mindmap.Nodes))
	}
	optx := findNodeByID(ws, "optx")
	if optx == nil || optx.Type != "context" || optx.Prompt == "" && optx.Context == "" {
		t.Fatalf("optimized node missing/wrong: %+v", optx)
	}
	if !strings.Contains(ws.Doc, "[[optx]]") {
		t.Fatalf("doc not auto-updated after optimize: %s", ws.Doc)
	}
	preID := res["preSnapshotId"].(string)
	if _, err := srv.Store.GetMapSnapshot(pid, preID); err != nil {
		t.Fatalf("pre snapshot not stored: %v", err)
	}
	// 自动优化后时间轴应有 optimize 记录
	// (至少一条来自 map_apply，一条来自流程收尾)

	// 失败分支：智能体新增语义错误节点且不自检 → 自动测试发现 error → 自动回滚。
	failLLM := mockOptimizeLLM(t, "fail")
	defer failLLM.Close()
	_, failAgent := createOptimizeAgent(t, ts, "失败优化智能体", failLLM.URL)
	beforeNodes := len(ws.Mindmap.Nodes)
	beforeSnaps := len(ws.MapSnapshots)
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/map/optimize", tok, fmt.Sprintf(`{"agentId":"%s"}`, failAgent), nil)
	if code != 200 {
		t.Fatalf("optimize failure rollback flow HTTP %d: %v", code, out)
	}
	res = out["result"].(map[string]interface{})
	// changed 表示“优化过程中智能体确实改过导图”，rolledBack 表示最终已回滚，二者可同时为 true。
	if res["ok"] != false || res["rolledBack"] != true || res["changed"] != true {
		t.Fatalf("expected failed + changed + rolledBack flags: %v", res)
	}
	if res["after"].(map[string]interface{})["errors"].(float64) == 0 {
		t.Fatalf("failure branch should expose test errors before rollback: %v", res["after"])
	}
	if !strings.Contains(fmt.Sprint(res["error"]), "自动回滚") || !strings.Contains(fmt.Sprint(res["error"]), "未通过") {
		t.Fatalf("error text should explain test failure + rollback: %v", res["error"])
	}
	ws = srv.Store.Get(pid)
	if len(ws.Mindmap.Nodes) != beforeNodes || findNodeByID(ws, "badf") != nil {
		t.Fatalf("auto rollback did not remove bad node: nodes=%d", len(ws.Mindmap.Nodes))
	}
	if len(ws.MapSnapshots) <= beforeSnaps {
		t.Fatalf("expected pre-opt + rollback safety snapshots to accumulate")
	}
	if res["backupSnapshotId"] == "" {
		t.Fatalf("rollback safety snapshot id missing: %v", res)
	}
}

func TestMapOptimizeRequiresAgent(t *testing.T) {
	_, ts := newTestServer(t)
	code, out := do(t, ts, "POST", "/api/projects", tok, `{"name":"无智能体","template":"story"}`, nil)
	if code != 201 {
		t.Fatal(out)
	}
	pid := out["id"].(string)
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/map/optimize", tok, `{}`, nil)
	if code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "智能体") {
		t.Fatalf("expected clear error when no agent configured: %d %v", code, out)
	}
	// MCP 工具列表应包含 6 个新工具，且调用 map_test 返回报告 JSON
	env := callMCPJSON(t, ts, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	raw, _ := json.Marshal(env)
	for _, name := range []string{"tarsmind_map_test", "tarsmind_map_snapshots", "tarsmind_map_snapshot", "tarsmind_map_rollback", "tarsmind_map_apply", "tarsmind_map_optimize"} {
		if !strings.Contains(string(raw), name) {
			t.Fatalf("MCP tool missing: %s", name)
		}
	}
	env = callMCPJSON(t, ts, fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"tarsmind_map_test","arguments":{"projectId":"%s"}}}`, pid))
	text, _ := mcpToolText(t, env)
	if !strings.Contains(text, `"score"`) || !strings.Contains(text, `"issues"`) {
		t.Fatalf("MCP map_test output unexpected: %s", text)
	}
}
