package tmind

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// orgMockState 控制模拟模型在复核时的失败注入；AgentA/AgentB 由测试创建后写入。
var (
	orgMockFailReviews int64
	orgMockAgentA      string
	orgMockAgentB      string
)

func mockOrgLLM(t *testing.T) *httptest.Server {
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
		allText := ""
		lastUser := ""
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
		a, b := orgMockAgentA, orgMockAgentB
		reply := map[string]interface{}{"role": "assistant", "content": ""}
		usage := map[string]interface{}{"prompt_tokens": 120, "completion_tokens": 60, "total_tokens": 180}

		// 1) 复核：返回严格 JSON 判定。
		if strings.Contains(allText, "独立复核智能体") && strings.Contains(allText, "verdict") {
			verdict := "pass"
			if atomic.LoadInt64(&orgMockFailReviews) > 0 {
				atomic.AddInt64(&orgMockFailReviews, -1)
				verdict = "fail"
			}
			body, _ := json.Marshal(map[string]interface{}{
				"verdict": verdict, "score": map[string]int{"pass": 90, "fail": 40}[verdict],
				"reasons": map[string][]string{"pass": {"交付结果完整，证据对应预期要求"}, "fail": {"缺少关键引用来源，结论不够可复核"}}[verdict],
				"missing": map[string][]string{"pass": {}, "fail": {"引用来源", "数据出处"}}[verdict],
			})
			reply["content"] = string(body)
		} else if strings.Contains(lastUser, "周期复盘") {
			// 2) CEO 复盘：追加一个新任务。
			plan := map[string]interface{}{
				"summary": "调研任务已完成；追加一轮行动清单整理，把结论转成可执行下一步。",
				"tasks": []map[string]interface{}{{
					"ref": "n1", "title": "复盘追加：整理下一轮行动清单", "description": "根据已完成结果整理下一步行动清单并写入共享文件",
					"department": "研究部", "assigneeAgentId": a, "reviewerAgentId": b, "dependsOn": []string{},
					"priority": 1, "expectedProof": []string{"行动清单"}, "maxAttempts": 2,
				}},
				"taskUpdates": []interface{}{},
			}
			body, _ := json.Marshal(plan)
			reply["content"] = string(body)
		} else if strings.Contains(lastUser, "Worker 智能体") || strings.Contains(lastUser, "【你的任务】") {
			// 3) Worker：先写共享文件，再读组织上下文，最后交付文本。
			if toolCount == 0 {
				args, _ := json.Marshal(map[string]interface{}{
					"path": "departments/shared/worker-note.md", "content": "# Worker 交付\n\n这是 Worker 通过 tm.shared_write 写入的共享产物。", "summary": "Worker 共享说明",
				})
				reply["tool_calls"] = []map[string]interface{}{{
					"id": "call_shared_write", "type": "function",
					"function": map[string]interface{}{"name": findTool("shared_write"), "arguments": string(args)},
				}}
			} else if toolCount == 1 {
				reply["tool_calls"] = []map[string]interface{}{{
					"id": "call_org_ctx", "type": "function",
					"function": map[string]interface{}{"name": findTool("org_context"), "arguments": "{}"},
				}}
			} else {
				reply["content"] = "研究完成：已核对目标并输出三条结论（含证据）。"
			}
			// Worker 工具循环如果没有提供工具名（异常），直接交付避免死循环。
			if toolCount == 0 && findTool("shared_write") == "" {
				reply = map[string]interface{}{"role": "assistant", "content": "研究完成：已输出结论与证据。"}
			}
		} else {
			// 4) CEO 规划：根据目标里的关键词返回不同复杂度的组织计划。
			deptResearch := map[string]interface{}{"name": "研究部", "mission": "收集事实与证据，形成可复核结论", "charter": "结论必须标注依据", "leadAgentId": a, "workerAgentIds": []string{a}, "tools": []string{"tm.fetch_url"}}
			deptEng := map[string]interface{}{"name": "工程部", "mission": "把研究结论落成可验证的实现", "leadAgentId": b, "workerAgentIds": []string{b}}
			obj1 := map[string]interface{}{"id": "o1", "department": "研究部", "title": "完成研究结论", "why": "先搞清楚事实", "keyResults": []map[string]string{{"title": "形成结论", "metric": "结论条数", "target": "3"}}}
			obj2 := map[string]interface{}{"id": "o2", "department": "工程部", "title": "完成工程交付", "why": "把结论变成实现", "keyResults": []map[string]string{{"title": "完成实现", "metric": "实现任务数", "target": "1"}}}
			var plan map[string]interface{}
			switch {
			case strings.Contains(allText, "人工关口"):
				plan = map[string]interface{}{
					"summary": "先由人类确认方向，再执行单步任务。", "charter": "预算与范围需人类拍板",
					"departments": []interface{}{deptResearch},
					"objectives":  []interface{}{obj1},
					"tasks":       []interface{}{map[string]interface{}{"ref": "t1", "title": "需要人工批准的研究任务", "description": "根据人类选择的方向开展研究", "department": "研究部", "objective": "o1", "assigneeAgentId": a, "reviewerAgentId": b, "dependsOn": []string{}, "priority": 1, "humanGate": true, "decisionQuestion": "是否批准开展这项研究？", "decisionOptions": []string{"批准执行", "暂缓"}, "expectedProof": []string{"研究结论"}, "maxAttempts": 2}},
				}
			case strings.Contains(allText, "复核失败"):
				plan = map[string]interface{}{
					"summary": "验证复核失败后的重试闭环。", "charter": "",
					"departments": []interface{}{deptResearch},
					"objectives":  []interface{}{obj1},
					"tasks":       []interface{}{map[string]interface{}{"ref": "t1", "title": "需要复核重试的任务", "description": "产出一份结论并接受严格复核", "department": "研究部", "objective": "o1", "assigneeAgentId": a, "reviewerAgentId": b, "dependsOn": []string{}, "priority": 1, "expectedProof": []string{"研究结论"}, "maxAttempts": 2}},
				}
			case strings.Contains(allText, "自动复盘"):
				plan = map[string]interface{}{
					"summary": "单步任务完成后由 CEO 自动复盘追加下一步。", "charter": "",
					"departments": []interface{}{deptResearch},
					"objectives":  []interface{}{obj1},
					"tasks":       []interface{}{map[string]interface{}{"ref": "t1", "title": "调研并输出结论", "description": "汇总三条结论并写入共享文件", "department": "研究部", "objective": "o1", "assigneeAgentId": a, "reviewerAgentId": b, "dependsOn": []string{}, "priority": 1, "expectedProof": []string{"研究结论"}, "maxAttempts": 2}},
				}
			default:
				plan = map[string]interface{}{
					"summary": "研究先行、工程落地：两部门分工，工程任务依赖研究结论。", "charter": "证据驱动，结论先行",
					"departments": []interface{}{deptResearch, deptEng},
					"objectives":  []interface{}{obj1, obj2},
					"tasks": []interface{}{
						map[string]interface{}{"ref": "t1", "title": "调研并输出结论", "description": "收集资料并形成三条可复核结论", "department": "研究部", "objective": "o1", "assigneeAgentId": a, "reviewerAgentId": b, "dependsOn": []string{}, "priority": 1, "expectedProof": []string{"研究结论", "引用来源"}, "maxAttempts": 2},
						map[string]interface{}{"ref": "t2", "title": "基于研究完成工程实现", "description": "根据前置研究结论完成实现说明", "department": "工程部", "objective": "o2", "assigneeAgentId": b, "reviewerAgentId": a, "dependsOn": []string{"t1"}, "priority": 2, "expectedProof": []string{"实现说明"}, "maxAttempts": 2},
					},
				}
			}
			body, _ := json.Marshal(plan)
			reply["content"] = string(body)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"model": req.Model, "choices": []map[string]interface{}{{"message": reply}}, "usage": usage,
		})
	}))
}

func orgTestSetup(t *testing.T) (*Server, *httptest.Server, string, string, string, *httptest.Server) {
	t.Helper()
	srv, ts := newTestServer(t)
	llm := mockOrgLLM(t)
	_, a := createOptimizeAgent(t, ts, "组织测试智能体A", llm.URL)
	_, b := createOptimizeAgent(t, ts, "组织测试智能体B", llm.URL)
	orgMockAgentA, orgMockAgentB = a, b
	atomic.StoreInt64(&orgMockFailReviews, 0)
	code, out := do(t, ts, "POST", "/api/projects", tok, `{"name":"协作组织测试","template":"story","positioning":"人与 AI 协作组织"}`, nil)
	if code != 201 {
		t.Fatalf("create project: %d %v", code, out)
	}
	pid := out["id"].(string)
	t.Cleanup(func() { llm.Close() })
	return srv, ts, pid, a, b, llm
}

func mustOrg(t *testing.T, out map[string]interface{}, what string) map[string]interface{} {
	t.Helper()
	org, ok := out["org"].(map[string]interface{})
	if !ok || org == nil {
		t.Fatalf("%s: response missing org: %v", what, out)
	}
	return org
}

func orgTasksByTitle(org map[string]interface{}) map[string]map[string]interface{} {
	res := map[string]map[string]interface{}{}
	arr, _ := org["tasks"].([]interface{})
	for _, x := range arr {
		if m, ok := x.(map[string]interface{}); ok {
			res[m["title"].(string)] = m
		}
	}
	return res
}

func TestOrgPlanApproveCycleVerifyAndSnapshots(t *testing.T) {
	srv, ts, pid, a, b, _ := orgTestSetup(t)

	// 1. 无组织时 GET 返回 org=null
	code, out := do(t, ts, "GET", "/api/projects/"+pid+"/org", tok, "", nil)
	mustOK(t, code, out, "get empty org")
	if out["org"] != nil {
		t.Fatalf("expected null org, got %v", out["org"])
	}

	// 2. CEO 规划：默认停待审批
	body := fmt.Sprintf(`{"goal":"为 TarsMind 调研跨客户端智能体协作并给出落地方案","ceoAgentId":%q,"agentIds":[%q,%q],"autoApprove":false}`, a, a, b)
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/plan", tok, body, nil)
	mustOK(t, code, out, "org plan")
	org := mustOrg(t, out, "plan")
	if org["phase"] != OrgPhaseAwaiting {
		t.Fatalf("phase=%v, want awaiting_approval", org["phase"])
	}
	if len(org["departments"].([]interface{})) != 2 || len(org["objectives"].([]interface{})) != 2 || len(org["tasks"].([]interface{})) != 2 {
		t.Fatalf("unexpected plan shape: depts=%v objectives=%v tasks=%v", len(org["departments"].([]interface{})), len(org["objectives"].([]interface{})), len(org["tasks"].([]interface{})))
	}
	if org["tokensIn"].(float64) != 120 || org["tokensOut"].(float64) != 60 {
		t.Fatalf("plan tokens not recorded: in=%v out=%v", org["tokensIn"], org["tokensOut"])
	}
	// 导图同步：19 基线 + 根分支 + 2 部门 + 2 OKR + 2 任务 = 26
	ws := srv.Store.Get(pid)
	if ws.Org == nil || ws.Org.MapBranchID == "" || len(ws.Org.MapNodes) < 7 {
		t.Fatalf("org not synced to mindmap: branch=%v nodes=%d", ws.Org, len(ws.Org.MapNodes))
	}
	if len(ws.Mindmap.Nodes) != 19+1+2+2+2 {
		t.Fatalf("mindmap nodes=%d, want 26", len(ws.Mindmap.Nodes))
	}
	if len(ws.Groups) == 0 || org["groupId"] == "" {
		t.Fatalf("org group not created: groups=%d groupId=%v", len(ws.Groups), org["groupId"])
	}

	// 3. 未审批不能跑周期
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/cycle", tok, `{}`, nil)
	if code == 200 {
		t.Fatalf("cycle before approval should fail: %v", out)
	}

	// 4. 审批
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/approve", tok, `{}`, nil)
	mustOK(t, code, out, "approve")
	org = mustOrg(t, out, "approve")
	if org["phase"] != OrgPhaseActive {
		t.Fatalf("phase=%v, want active", org["phase"])
	}
	byTitle := orgTasksByTitle(org)
	if byTitle["调研并输出结论"]["status"] != OrgTaskReady || byTitle["基于研究完成工程实现"]["status"] != OrgTaskPending {
		t.Fatalf("dependency readiness wrong: %v / %v", byTitle["调研并输出结论"]["status"], byTitle["基于研究完成工程实现"]["status"])
	}

	// 5. 第一轮周期：只运行 t1
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/cycle", tok, `{"parallel":2}`, nil)
	mustOK(t, code, out, "cycle 1")
	org = mustOrg(t, out, "cycle 1")
	cyc := out["cycle"].(map[string]interface{})
	if cyc["done"].(float64) != 1 || cyc["failed"].(float64) != 0 || cyc["needsHuman"].(float64) != 0 {
		t.Fatalf("cycle1 counts wrong: %v", cyc)
	}
	byTitle = orgTasksByTitle(org)
	t1 := byTitle["调研并输出结论"]
	if t1["status"] != OrgTaskDone || t1["reviewStatus"] != "passed" || t1["reviewScore"].(float64) != 90 {
		t.Fatalf("t1 not done/passed: %v", t1)
	}
	if byTitle["基于研究完成工程实现"]["status"] != OrgTaskReady {
		t.Fatalf("t2 should become ready after t1 done: %v", byTitle["基于研究完成工程实现"]["status"])
	}
	proofs, _ := t1["proofs"].([]interface{})
	kinds := map[string]bool{}
	for _, p := range proofs {
		pm := p.(map[string]interface{})
		kinds[pm["kind"].(string)] = true
		if pm["kind"] == "review" && pm["passed"] != true {
			t.Fatalf("review proof should pass: %v", pm)
		}
	}
	if !kinds["output"] || !kinds["artifact"] || !kinds["review"] {
		t.Fatalf("proof chain incomplete: %v", kinds)
	}
	arts, _ := org["artifacts"].([]interface{})
	// 应有 2 个产物：Worker 通过 tm.shared_write 主动写入的文件 + 引擎自动归档的完整执行报告
	if len(arts) != 2 {
		t.Fatalf("artifacts=%d, want 2 (worker shared_write + auto report)", len(arts))
	}
	art := arts[0].(map[string]interface{})
	// 下载产物验证内容
	req, _ := http.NewRequest("GET", ts.URL+"/api/projects/"+pid+"/org/artifacts/"+art["id"].(string), nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("artifact download failed: %v %v", err, resp)
	}
	resp.Body.Close()
	if len(org["scorecards"].([]interface{})) != 1 {
		t.Fatalf("scorecard missing after cycle 1")
	}
	sc := org["scorecards"].([]interface{})[0].(map[string]interface{})
	if sc["valuePoints"].(float64) <= 0 || sc["tokensIn"].(float64) <= 0 || sc["valuePer1kTokens"].(float64) <= 0 {
		t.Fatalf("scorecard not computed: %v", sc)
	}
	if sc["deliveredTasks"].(float64) != 1 {
		t.Fatalf("scorecard deliveredTasks=%v", sc["deliveredTasks"])
	}

	// 6. 第二轮周期：t2 完成，组织自动完成
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/cycle", tok, `{"parallel":2}`, nil)
	mustOK(t, code, out, "cycle 2")
	org = mustOrg(t, out, "cycle 2")
	if org["phase"] != OrgPhaseCompleted {
		t.Fatalf("phase=%v, want completed", org["phase"])
	}
	byTitle = orgTasksByTitle(org)
	if byTitle["基于研究完成工程实现"]["status"] != OrgTaskDone {
		t.Fatalf("t2 not done")
	}
	// OKR 进度 100%
	for _, ob := range org["objectives"].([]interface{}) {
		obm := ob.(map[string]interface{})
		if obm["progress"].(float64) != 100 || obm["status"] != "done" {
			t.Fatalf("objective not done: %v", obm)
		}
	}
	if len(org["cycles"].([]interface{})) != 2 || len(org["scorecards"].([]interface{})) != 2 {
		t.Fatalf("expected 2 cycles/scorecards")
	}

	// 7. 快照回滚（含 Org）：回滚到“协作周期 1 前备份”，组织应回到审批后、任务未执行状态
	code, out = do(t, ts, "GET", "/api/projects/"+pid+"/snapshots", tok, "", nil)
	mustOK(t, code, out, "list snapshots")
	var target string
	for _, s := range out["snapshots"].([]interface{}) {
		sm := s.(map[string]interface{})
		if sm["name"] == "协作周期 1 前备份" {
			target = sm["id"].(string)
			if sm["hasOrg"] != true {
				t.Fatalf("snapshot should mark hasOrg: %v", sm)
			}
		}
	}
	if target == "" {
		t.Fatalf("cycle 1 pre-snapshot not found: %v", out["snapshots"])
	}
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/snapshots/"+target+"/rollback", tok, `{"restoreDoc":true}`, nil)
	mustOK(t, code, out, "rollback org snapshot")
	org = mustOrg(t, out, "rollback")
	if org["phase"] != OrgPhaseActive {
		t.Fatalf("org phase after rollback=%v, want active", org["phase"])
	}
	byTitle = orgTasksByTitle(org)
	if byTitle["调研并输出结论"]["status"] == OrgTaskDone {
		t.Fatalf("rollback did not restore org task state: %v", byTitle["调研并输出结论"]["status"])
	}
	if len(org["artifacts"].([]interface{})) != 0 {
		t.Fatalf("artifacts should be rolled back to empty, got %d", len(org["artifacts"].([]interface{})))
	}
	ws2 := srv.Store.Get(pid)
	if len(ws2.Mindmap.Nodes) != 26 {
		t.Fatalf("mindmap nodes after rollback=%d, want 26", len(ws2.Mindmap.Nodes))
	}
}

func TestOrgHumanGateDecision(t *testing.T) {
	_, ts, pid, a, b, _ := orgTestSetup(t)
	body := fmt.Sprintf(`{"goal":"人工关口测试：先确认方向再执行","ceoAgentId":%q,"agentIds":[%q,%q],"autoApprove":true}`, a, a, b)
	code, out := do(t, ts, "POST", "/api/projects/"+pid+"/org/plan", tok, body, nil)
	mustOK(t, code, out, "plan human gate")
	org := mustOrg(t, out, "plan")
	if org["phase"] != OrgPhaseActive {
		t.Fatalf("autoApprove plan should be active: %v", org["phase"])
	}
	// 周期 1：遇到人工关口 → needs_human + decision
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/cycle", tok, `{}`, nil)
	mustOK(t, code, out, "cycle human gate")
	org = mustOrg(t, out, "cycle human gate")
	cyc := out["cycle"].(map[string]interface{})
	if cyc["needsHuman"].(float64) != 1 || cyc["done"].(float64) != 0 {
		t.Fatalf("cycle counts wrong: %v", cyc)
	}
	decs, _ := org["decisions"].([]interface{})
	if len(decs) != 1 {
		t.Fatalf("decision not created: %v", org["decisions"])
	}
	dec := decs[0].(map[string]interface{})
	if dec["status"] != "pending" {
		t.Fatalf("decision status=%v", dec["status"])
	}
	byTitle := orgTasksByTitle(org)
	if byTitle["需要人工批准的研究任务"]["status"] != OrgTaskNeedsHuman {
		t.Fatalf("task should be needs_human")
	}
	// 再次 cycle 仍不会执行，且不重复创建决策
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/cycle", tok, `{}`, nil)
	mustOK(t, code, out, "cycle human gate again")
	org = mustOrg(t, out, "cycle human gate again")
	if len(org["decisions"].([]interface{})) != 1 {
		t.Fatalf("duplicate decision created: %d", len(org["decisions"].([]interface{})))
	}
	// 人类决策：批准执行 + 备注
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/decisions/"+dec["id"].(string), tok, `{"choice":"批准执行","note":"聚焦跨客户端协作，预算控制在一轮内"}`, nil)
	mustOK(t, code, out, "decide")
	org = mustOrg(t, out, "decide")
	byTitle = orgTasksByTitle(org)
	tk := byTitle["需要人工批准的研究任务"]
	if tk["status"] == OrgTaskNeedsHuman || tk["decisionNote"] == "" {
		t.Fatalf("task should be re-queued with human note: %v", tk)
	}
	// 周期 3：带人类决策执行并通过
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/cycle", tok, `{}`, nil)
	mustOK(t, code, out, "cycle after decision")
	org = mustOrg(t, out, "cycle after decision")
	byTitle = orgTasksByTitle(org)
	if byTitle["需要人工批准的研究任务"]["status"] != OrgTaskDone {
		t.Fatalf("task not done after decision: %v", byTitle["需要人工批准的研究任务"]["status"])
	}
	if org["phase"] != OrgPhaseCompleted {
		t.Fatalf("phase=%v want completed", org["phase"])
	}
	// 决策闭环后再次触发应报错（重复处理）
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/decisions/"+dec["id"].(string), tok, `{"choice":"批准执行"}`, nil)
	if code == 200 {
		t.Fatalf("re-resolving decision should fail")
	}
}

func TestOrgReviewFailRetry(t *testing.T) {
	_, ts, pid, a, b, _ := orgTestSetup(t)
	atomic.StoreInt64(&orgMockFailReviews, 1)
	body := fmt.Sprintf(`{"goal":"复核失败重试测试","ceoAgentId":%q,"agentIds":[%q,%q],"autoApprove":true}`, a, a, b)
	code, out := do(t, ts, "POST", "/api/projects/"+pid+"/org/plan", tok, body, nil)
	mustOK(t, code, out, "plan review fail")
	// 第一轮：复核失败 → 重试排队
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/cycle", tok, `{}`, nil)
	mustOK(t, code, out, "cycle fail review")
	org := mustOrg(t, out, "cycle fail review")
	cyc := out["cycle"].(map[string]interface{})
	if cyc["retry"].(float64) != 1 || cyc["done"].(float64) != 0 || cyc["failed"].(float64) != 0 {
		t.Fatalf("cycle counts wrong: %v", cyc)
	}
	tk := orgTasksByTitle(org)["需要复核重试的任务"]
	if tk["status"] != OrgTaskReady || tk["attempts"].(float64) != 1 || tk["reviewStatus"] != "failed" {
		t.Fatalf("task should be ready for retry: %v", tk)
	}
	if !strings.Contains(tk["reviewNote"].(string), "引用来源") {
		t.Fatalf("review note missing missing-items: %v", tk["reviewNote"])
	}
	// 第二轮：复核通过 → 完成
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/cycle", tok, `{}`, nil)
	mustOK(t, code, out, "cycle retry pass")
	org = mustOrg(t, out, "cycle retry pass")
	tk = orgTasksByTitle(org)["需要复核重试的任务"]
	if tk["status"] != OrgTaskDone || tk["attempts"].(float64) != 2 || tk["reviewStatus"] != "passed" {
		t.Fatalf("task should pass on retry: %v", tk)
	}
	// 两次 Worker 执行产生两个共享产物（不同尝试文件名）
	arts, _ := org["artifacts"].([]interface{})
	if len(arts) < 2 {
		t.Fatalf("expected artifacts from both attempts, got %d", len(arts))
	}
}

func TestOrgAutoReplanDirectivePauseTakeover(t *testing.T) {
	_, ts, pid, a, b, _ := orgTestSetup(t)
	body := fmt.Sprintf(`{"goal":"自动复盘测试：闭环追加任务","ceoAgentId":%q,"agentIds":[%q,%q],"autoApprove":true,"autoReplan":true}`, a, a, b)
	code, out := do(t, ts, "POST", "/api/projects/"+pid+"/org/plan", tok, body, nil)
	mustOK(t, code, out, "plan auto replan")
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/cycle", tok, `{}`, nil)
	mustOK(t, code, out, "cycle with auto replan")
	org := mustOrg(t, out, "cycle with auto replan")
	cyc := out["cycle"].(map[string]interface{})
	replanNote, _ := cyc["replanNote"].(string)
	if replanNote == "" || !strings.Contains(replanNote, "自动复盘") {
		t.Fatalf("replanNote missing: %v", cyc["replanNote"])
	}
	if org["phase"] != OrgPhaseActive {
		t.Fatalf("org should continue active after replan adds task, phase=%v", org["phase"])
	}
	byTitle := orgTasksByTitle(org)
	nt := byTitle["复盘追加：整理下一轮行动清单"]
	if nt == nil || nt["status"] != OrgTaskReady {
		t.Fatalf("replan task missing or not ready: %v", byTitle)
	}
	if nt["createdBy"] != "CEO 复盘" {
		t.Fatalf("createdBy=%v", nt["createdBy"])
	}
	// 人类指令
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/directives", tok, `{"text":"优先整理可立刻执行的下一步，并标注负责人"}`, nil)
	mustOK(t, code, out, "directive")
	org = mustOrg(t, out, "directive")
	if len(org["directives"].([]interface{})) != 1 {
		t.Fatalf("directive not recorded")
	}
	// 暂停 / 周期被拒绝 / 恢复
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/pause", tok, `{}`, nil)
	mustOK(t, code, out, "pause")
	org = mustOrg(t, out, "pause")
	if org["phase"] != OrgPhasePaused {
		t.Fatalf("phase=%v want paused", org["phase"])
	}
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/cycle", tok, `{}`, nil)
	if code == 200 {
		t.Fatalf("cycle while paused should fail")
	}
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/resume", tok, `{}`, nil)
	mustOK(t, code, out, "resume")
	org = mustOrg(t, out, "resume")
	if org["phase"] != OrgPhaseActive {
		t.Fatalf("phase=%v want active after resume", org["phase"])
	}
	// 人类改派 + 优先级
	ntID := nt["id"].(string)
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/tasks/"+ntID, tok, fmt.Sprintf(`{"priority":3,"assigneeAgentId":%q,"decisionNote":"人类补充：先给三条行动项"}`, b), nil)
	mustOK(t, code, out, "patch task")
	taskOut := out["task"].(map[string]interface{})
	if taskOut["priority"].(float64) != 3 || taskOut["assigneeAgentId"] != b || taskOut["decisionNote"] == "" {
		t.Fatalf("task patch not applied: %v", taskOut)
	}
	// 人类接管并交付
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/org/tasks/"+ntID+"/takeover", tok, `{"note":"人类已完成行动清单：1. 对齐接口 2. 补测试 3. 写发布说明"}`, nil)
	mustOK(t, code, out, "takeover")
	org = mustOrg(t, out, "takeover")
	tk := orgTasksByTitle(org)["复盘追加：整理下一轮行动清单"]
	if tk["status"] != OrgTaskDone || tk["reviewStatus"] != "human" {
		t.Fatalf("takeover task state wrong: %v", tk)
	}
	if org["phase"] != OrgPhaseCompleted {
		t.Fatalf("org should complete after takeover, phase=%v", org["phase"])
	}
	// 人工证据写入 proof
	proofs, _ := tk["proofs"].([]interface{})
	foundHuman := false
	for _, p := range proofs {
		pm := p.(map[string]interface{})
		if pm["kind"] == "human" && pm["passed"] == true {
			foundHuman = true
		}
	}
	if !foundHuman {
		t.Fatalf("human proof missing: %v", proofs)
	}
}

func TestOrgMCPToolsAndBuiltinTools(t *testing.T) {
	srv, ts, pid, a, b, _ := orgTestSetup(t)

	// 内置工具 14 个（v0.7.0 新增 tm.kb_search）
	defs := builtinToolDefs()
	if len(defs) != 14 {
		t.Fatalf("builtin tools=%d, want 14", len(defs))
	}
	names := map[string]bool{}
	for _, d := range defs {
		names[d.Name] = true
	}
	for _, want := range []string{"tm.org_context", "tm.shared_list", "tm.shared_read", "tm.shared_write", "tm.kb_search"} {
		if !names[want] {
			t.Fatalf("missing builtin tool %s", want)
		}
	}
	// MCP 工具 35 个（v0.7.0 新增 org_mode + 4 个 kb 工具）
	mcpTools := builtinMCPTools()
	if len(mcpTools) != 35 {
		t.Fatalf("mcp tools=%d, want 35", len(mcpTools))
	}

	// 通过 MCP 协议: tools/list 包含 org 工具
	rpc := func(method string, params interface{}) map[string]interface{} {
		payload, _ := json.Marshal(map[string]interface{}{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		req, _ := http.NewRequest("POST", ts.URL+"/mcp", strings.NewReader(string(payload)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("mcp http: %v", err)
		}
		defer resp.Body.Close()
		var env map[string]interface{}
		_ = json.NewDecoder(resp.Body).Decode(&env)
		return env
	}
	env := rpc("tools/list", map[string]interface{}{})
	res, _ := env["result"].(map[string]interface{})
	if res == nil {
		t.Fatalf("tools/list failed: %v", env)
	}
	if len(res["tools"].([]interface{})) != 35 {
		t.Fatalf("mcp tools/list count=%d", len(res["tools"].([]interface{})))
	}
	// MCP 调用 org_plan → org_get
	planArgs := map[string]interface{}{"projectId": pid, "goal": "MCP 调用组织规划", "ceoAgentId": a, "agentIds": []string{a, b}, "autoApprove": true}
	env = rpc("tools/call", map[string]interface{}{"name": "tarsmind_org_plan", "arguments": planArgs})
	result, _ := env["result"].(map[string]interface{})
	if result == nil || result["isError"] == true {
		t.Fatalf("mcp org_plan failed: %v", env)
	}
	env = rpc("tools/call", map[string]interface{}{"name": "tarsmind_org_get", "arguments": map[string]interface{}{"projectId": pid}})
	result = env["result"].(map[string]interface{})
	text := result["content"].([]interface{})[0].(map[string]interface{})["text"].(string)
	var parsed struct {
		OK  bool                   `json:"ok"`
		Org map[string]interface{} `json:"org"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil || !parsed.OK || parsed.Org == nil {
		t.Fatalf("mcp org_get bad response: %v %s", err, text)
	}
	if parsed.Org["phase"] != OrgPhaseActive {
		t.Fatalf("mcp plan org phase=%v", parsed.Org["phase"])
	}
	// tm.org_context 工具能读取到当前组织内容
	ctxOut, err := srv.execBuiltinTool(t.Context(), testAdmin(), pid, "tm.org_context", map[string]interface{}{})
	if err != nil || !strings.Contains(ctxOut, "MCP 调用组织规划") {
		t.Fatalf("tm.org_context failed: %v %s", err, ctxOut)
	}
}
