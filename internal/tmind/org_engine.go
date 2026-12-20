package tmind

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// org_engine.go —— 人机协作组织引擎：
//   - RunOrgPlan：目标 → CEO 智能体动态组织/OKR/任务计划（计划先交给人审批）
//   - ApproveOrg / PauseOrg / ResumeOrg：人机共治阶段控制
//   - RunOrgCycle：一轮并行执行（上下文隔离 Worker + 独立复核/自动校验 + 证据链 + 人类关口 + VPTD 记分卡）
//   - RunOrgReplan：CEO 复盘（按人类指令与上轮证据自动追加/调整任务）
//   - 人类指令、人工决策、任务改派/接管

// orgTaskCtxKey 把当前 Worker 的任务 ID 带入内置工具上下文（tm.shared_write 自动归属任务/部门）。
type orgTaskCtxKey struct{}

// ---------- 用量与成本 ----------

func orgUsageNumbers(u map[string]interface{}) (int, int) {
	if u == nil {
		return 0, 0
	}
	get := func(keys ...string) int {
		for _, k := range keys {
			if v, ok := u[k]; ok {
				switch x := v.(type) {
				case float64:
					return int(x)
				case int:
					return x
				case json.Number:
					if i, err := x.Int64(); err == nil {
						return int(i)
					}
				}
			}
		}
		return 0
	}
	in := get("prompt_tokens", "input_tokens")
	out := get("completion_tokens", "output_tokens")
	if in == 0 && out == 0 {
		total := get("total_tokens")
		if total > 0 {
			in = total
		}
	}
	return in, out
}

func orgCostUSD(p ModelProvider, in, out int) float64 {
	if p.PriceInPerM <= 0 && p.PriceOutPerM <= 0 {
		return 0
	}
	return (float64(in)*p.PriceInPerM + float64(out)*p.PriceOutPerM) / 1e6
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// round6 保留 6 位小数，用于美元成本等小额累计（避免小样本被两位小数抹成 0）。
func round6(v float64) float64 { return math.Round(v*1e6) / 1e6 }

// ---------- 组织内部查询/推导 ----------

func orgDeptByName(o *OrgState, name string) *OrgDepartment {
	if o == nil {
		return nil
	}
	name = strings.TrimSpace(name)
	for i := range o.Departments {
		if strings.EqualFold(o.Departments[i].Name, name) || o.Departments[i].ID == name {
			return &o.Departments[i]
		}
	}
	return nil
}

func orgObjectiveByTitle(o *OrgState, deptID, title string) *OrgObjective {
	if o == nil {
		return nil
	}
	title = strings.TrimSpace(title)
	for i := range o.Objectives {
		if o.Objectives[i].DepartmentID == deptID && (strings.EqualFold(o.Objectives[i].Title, title) || o.Objectives[i].ID == title) {
			return &o.Objectives[i]
		}
	}
	return nil
}

func orgDependsSatisfied(o *OrgState, t *OrgTask) bool {
	for _, dep := range t.DependsOn {
		d := orgFindTask(o, dep)
		if d == nil {
			continue
		}
		if d.Status != OrgTaskDone && d.Status != OrgTaskSkipped {
			return false
		}
	}
	return true
}

func orgTaskValuePoints(t OrgTask) int {
	if t.Status != OrgTaskDone {
		return 0
	}
	pts := 10
	passed := 0
	hasArtifact := false
	for _, p := range t.Proofs {
		if p.Passed {
			pts += 2
			if pts > 10+8 {
				pts = 18
			}
		}
		if p.Kind == "artifact" && p.Passed {
			hasArtifact = true
		}
	}
	_ = passed
	if hasArtifact || len(t.ArtifactIDs) > 0 {
		pts += 5
	}
	if t.ReviewStatus == "passed" || t.ReviewStatus == "auto_pass" {
		pts += 3
	}
	if t.HumanGate {
		pts += 5
	}
	return pts
}

// refreshOrgDerived 根据任务实际状态重新推导 OKR 进度、就绪状态、部门状态与组织阶段。
func refreshOrgDerived(o *OrgState) {
	if o == nil {
		return
	}
	// 任务依赖满足 → ready；依赖不再满足 → pending（不动正在运行/人工/已结束的状态）。
	for i := range o.Tasks {
		t := &o.Tasks[i]
		if t.Status == OrgTaskPending || t.Status == OrgTaskReady {
			if orgDependsSatisfied(o, t) {
				t.Status = OrgTaskReady
			} else {
				t.Status = OrgTaskPending
			}
		}
	}
	// OKR 进度 = 下属任务完成度。
	for i := range o.Objectives {
		ob := &o.Objectives[i]
		total, done, active := 0, 0, false
		for _, t := range o.Tasks {
			if t.ObjectiveID != ob.ID {
				continue
			}
			total++
			if t.Status == OrgTaskDone || t.Status == OrgTaskSkipped {
				done++
			}
			if t.Status == OrgTaskRunning || t.Status == OrgTaskNeedsHuman {
				active = true
			}
		}
		if total == 0 {
			ob.Progress = 0
			if ob.Status == "" {
				ob.Status = "pending"
			}
		} else {
			ob.Progress = int(math.Round(float64(done) * 100 / float64(total)))
			if done >= total {
				ob.Status = "done"
			} else if done > 0 || active || o.Phase == OrgPhaseActive {
				ob.Status = "active"
			} else {
				ob.Status = "pending"
			}
		}
		for k := range ob.KeyResults {
			kr := &ob.KeyResults[k]
			if kr.Numeric {
				if target, err := strconv.ParseFloat(strings.TrimSpace(kr.Target), 64); err == nil {
					kr.Current = round2(target * float64(ob.Progress) / 100)
				}
			}
			if ob.Progress >= 100 {
				kr.Status = "done"
			} else if ob.Progress > 0 {
				kr.Status = "on_track"
			} else {
				kr.Status = "pending"
			}
		}
	}
	for i := range o.Departments {
		d := &o.Departments[i]
		total, done := 0, 0
		for _, t := range o.Tasks {
			if t.DepartmentID != d.ID {
				continue
			}
			total++
			if t.Status == OrgTaskDone || t.Status == OrgTaskSkipped {
				done++
			}
		}
		if total > 0 && done == total {
			d.Status = "done"
		} else if o.Phase == OrgPhasePaused {
			d.Status = "paused"
		} else if o.Phase == OrgPhaseAwaiting {
			d.Status = "pending"
		} else {
			d.Status = "active"
		}
	}
	// 组织阶段：所有任务收尾且没有进行中/待人工/失败时标记完成。
	if (o.Phase == OrgPhaseActive || o.Phase == OrgPhasePaused) && len(o.Tasks) > 0 {
		allClosed := true
		for _, t := range o.Tasks {
			if t.Status != OrgTaskDone && t.Status != OrgTaskSkipped {
				allClosed = false
				break
			}
		}
		if allClosed {
			o.Phase = OrgPhaseCompleted
		}
	}
}

// ---------- 计划：CEO 智能体把目标拆成组织、OKR 与任务 ----------

type rawOrgPlan struct {
	Summary     string       `json:"summary"`
	Charter     string       `json:"charter"`
	Departments []rawOrgDept `json:"departments"`
	Objectives  []rawOrgObj  `json:"objectives"`
	Tasks       []rawOrgTask `json:"tasks"`
}

type rawOrgDept struct {
	Name           string   `json:"name"`
	Mission        string   `json:"mission"`
	Charter        string   `json:"charter"`
	LeadAgentID    string   `json:"leadAgentId"`
	WorkerAgentIDs []string `json:"workerAgentIds"`
	Tools          []string `json:"tools"`
}

type rawOrgKR struct {
	Title  string `json:"title"`
	Metric string `json:"metric"`
	Target string `json:"target"`
}

type rawOrgObj struct {
	ID         string     `json:"id"`
	Department string     `json:"department"`
	Title      string     `json:"title"`
	Why        string     `json:"why"`
	KeyResults []rawOrgKR `json:"keyResults"`
}

type rawOrgTask struct {
	Ref              string   `json:"ref"`
	ID               string   `json:"id"`
	Title            string   `json:"title"`
	Description      string   `json:"description"`
	Department       string   `json:"department"`
	Objective        string   `json:"objective"`
	AssigneeAgentID  string   `json:"assigneeAgentId"`
	ReviewerAgentID  string   `json:"reviewerAgentId"`
	DependsOn        []string `json:"dependsOn"`
	Priority         int      `json:"priority"`
	HumanGate        bool     `json:"humanGate"`
	DecisionQuestion string   `json:"decisionQuestion"`
	DecisionOptions  []string `json:"decisionOptions"`
	ExpectedProof    []string `json:"expectedProof"`
	MaxAttempts      int      `json:"maxAttempts"`
}

func orgAgentRosterPrompt(ps PlatformState, poolIDs []string) string {
	var b strings.Builder
	for _, id := range poolIDs {
		for _, a := range ps.Agents {
			if a.ID != id {
				continue
			}
			modelName := a.Model
			for _, m := range ps.Models {
				if m.ID == a.ProviderID {
					if modelName == "" {
						modelName = m.Model
					}
					modelName += " @ " + m.Name
				}
			}
			fmt.Fprintf(&b, "- id=%s | 名称=%s | 角色=%s | 模型=%s | 工具=%s | 系统提示=%s\n", a.ID, a.Name, a.Role, modelName,
				strings.Join(a.AllowedTools, ","), orgSnippet(a.SystemPrompt, 160))
		}
	}
	return b.String()
}

func buildOrgPlanPrompt(goal, charter, instruction string, roster string, ws *Workspace, modeDirective, kbCtx string) string {
	var b strings.Builder
	b.WriteString("你是 TarsMind 协作组织的 CEO / 幕僚长智能体。用户只给出一个目标，你要按当前协作模式动态组建多部门 AI 组织，并用 Agential OKR 把目标拆成可追踪、可验证、可并行执行的任务链。不要替用户写死所有细节，但第一版计划必须足够完整，能立刻开工。\n\n")
	b.WriteString("【目标】\n" + strings.TrimSpace(goal) + "\n\n")
	if strings.TrimSpace(charter) != "" {
		b.WriteString("【章程/边界/预算】\n" + strings.TrimSpace(charter) + "\n\n")
	}
	if strings.TrimSpace(instruction) != "" {
		b.WriteString("【用户补充要求】\n" + strings.TrimSpace(instruction) + "\n\n")
	}
	if strings.TrimSpace(modeDirective) != "" {
		b.WriteString("【协作模式约束（必须遵守）】\n" + strings.TrimSpace(modeDirective) + "\n\n")
	}
	if strings.TrimSpace(kbCtx) != "" {
		b.WriteString(kbCtx + "\n\n")
	}
	b.WriteString("【可用智能体名册（只能使用这些 id）】\n" + roster + "\n")
	b.WriteString("【项目背景】\n")
	fmt.Fprintf(&b, "项目：%s — %s\n文档摘要：%s\n现有导图节点数：%d\n\n", ws.Name, orgSnippet(ws.Positioning, 200), orgSnippet(ws.Doc, 600), len(ws.Mindmap.Nodes))
	b.WriteString(`【组织设计要求】
1. 从 2–4 个真正必要的部门起步（如研究/产品/工程/内容/增长/审校），由复杂度决定；总部门数最多 8，OKR 最多 12，任务最多 24。
2. 每个部门是一个上下文隔离边界：写明使命 mission、工作章程 charter、负责人 leadAgentId、成员 workerAgentIds。负责人和成员都必须来自名册；每个部门至少 1 个任务。
3. 每个部门 1–2 个 Objective，每个 Objective 带 2–3 个可验证 Key Result（metric 是衡量口径，target 是数字或明确阈值）。
4. 任务必须可执行、有明确交付物；为每个任务指定 assigneeAgentId、reviewerAgentId（优先选不同的人复核；只有 1 个智能体时可相同）、dependsOn（引用其他任务的 ref）、expectedProof（证据清单，如“Markdown 报告”“对比表”“可运行代码与测试输出”）。
5. 涉及方向/预算/对外发布等关键选择，把 humanGate 设为 true，并写 decisionQuestion 与 2–3 个 decisionOptions，把决定权留给人。
6. 任务描述写清输入、做法与验收标准；worker 可以通过共享文件系统（tm.shared_write / tm.shared_read）交接产物，也可以用 tm.kb_search 检索项目知识库；若上面提供了【项目知识库参考】，请把相关来源与引用写进任务描述或预期证据。
7. 只输出一个 JSON 对象，不要 Markdown 代码围栏，不要额外解释。

【JSON 结构】
{
  "summary": "计划摘要（2–3 句）",
  "charter": "组织章程（可选）",
  "departments": [
    {"name":"研究部","mission":"...","charter":"...","leadAgentId":"agt-xxx","workerAgentIds":["agt-xxx"],"tools":["tm.context","tm.fetch_url","tm.kb_search"]}
  ],
  "objectives": [
    {"id":"o1","department":"研究部","title":"...","why":"...","keyResults":[{"title":"...","metric":"...","target":"3"}]}
  ],
  "tasks": [
    {"ref":"t1","title":"...","description":"...","department":"研究部","objective":"o1","assigneeAgentId":"agt-xxx","reviewerAgentId":"agt-yyy","dependsOn":[],"priority":2,"humanGate":false,"expectedProof":["研究报告"],"maxAttempts":2}
  ]
}`)
	return b.String()
}

// orgCleanPlanID 校验 CEO 给出的短 ID（字母/数字/-/_），非法则返回空由调用方生成随机 ID。
func orgCleanPlanID(raw, prefix string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 24 {
		return ""
	}
	for _, r := range raw {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return ""
		}
	}
	return raw
}

func orgSanitizePlan(raw *rawOrgPlan, goal, charter, ceoID string, poolIDs []string, agentMap map[string]PlatformAgent) (*OrgState, error) {
	if raw == nil {
		return nil, errors.New("计划为空")
	}
	o := newEmptyOrgState()
	o.Goal = strings.TrimSpace(goal)
	o.Charter = strings.TrimSpace(charter)
	if o.Charter == "" {
		o.Charter = strings.TrimSpace(raw.Charter)
	}
	o.CeoAgentID = ceoID
	o.AgentPool = append([]string{}, poolIDs...)
	o.PlanSummary = orgSnippet(raw.Summary, 600)
	notes := []string{}
	inPool := map[string]bool{}
	for _, id := range poolIDs {
		inPool[id] = true
	}
	pickAgent := func(id string, fallback string) string {
		id = strings.TrimSpace(id)
		if id != "" && inPool[id] {
			return id
		}
		if fallback != "" && inPool[fallback] {
			return fallback
		}
		if len(poolIDs) > 0 {
			return poolIDs[0]
		}
		return ceoID
	}
	// 部门
	for _, rd := range raw.Departments {
		if len(o.Departments) >= OrgMaxDepartments {
			notes = append(notes, "部门数量超过上限，多余部门已忽略")
			break
		}
		name := strings.TrimSpace(rd.Name)
		if name == "" {
			name = fmt.Sprintf("部门 %d", len(o.Departments)+1)
		}
		// 重名部门合并处理：跳过后面重复项。
		if orgDeptByName(&o, name) != nil {
			continue
		}
		lead := pickAgent(rd.LeadAgentID, ceoID)
		workers := []string{}
		seen := map[string]bool{lead: true}
		for _, w := range rd.WorkerAgentIDs {
			w = strings.TrimSpace(w)
			if w != "" && inPool[w] && !seen[w] {
				seen[w] = true
				workers = append(workers, w)
			}
		}
		tools := []string{}
		tseen := map[string]bool{}
		for _, tl := range rd.Tools {
			tl = strings.TrimSpace(tl)
			if tl != "" && !tseen[tl] && len(tools) < 10 {
				tseen[tl] = true
				tools = append(tools, tl)
			}
		}
		d := OrgDepartment{
			ID: randID("d", 3), Name: orgSnippet(name, 40), Mission: orgSnippet(rd.Mission, 500), Charter: orgSnippet(rd.Charter, 800),
			LeadAgentID: lead, WorkerAgentIDs: workers, Tools: tools, SharedDir: "", Status: "pending", ContextIsolated: true, CreatedAt: Now(),
		}
		d.SharedDir = "departments/" + d.ID + "/"
		o.Departments = append(o.Departments, d)
	}
	if len(o.Departments) == 0 {
		d := OrgDepartment{ID: randID("d", 3), Name: "综合部", Mission: "围绕目标推进全部工作并交付可验证成果", LeadAgentID: ceoID, ContextIsolated: true, Status: "pending", CreatedAt: Now()}
		d.SharedDir = "departments/" + d.ID + "/"
		o.Departments = append(o.Departments, d)
		notes = append(notes, "CEO 未给出部门，已回退为单一综合部")
	}
	// Objectives
	for _, ro := range raw.Objectives {
		if len(o.Objectives) >= OrgMaxObjectives {
			notes = append(notes, "OKR 数量超过上限，多余 Objective 已忽略")
			break
		}
		title := strings.TrimSpace(ro.Title)
		if title == "" {
			continue
		}
		dept := orgDeptByName(&o, ro.Department)
		if dept == nil {
			dept = &o.Departments[0]
		}
		if orgObjectiveByTitle(&o, dept.ID, title) != nil {
			continue
		}
		obID := orgCleanPlanID(ro.ID, "o")
		if obID == "" || orgFindObjective(&o, obID) != nil {
			obID = randID("o", 3)
		}
		ob := OrgObjective{ID: obID, DepartmentID: dept.ID, Title: orgSnippet(title, 100), Why: orgSnippet(ro.Why, 400), Status: "pending", KeyResults: []OrgKeyResult{}}
		for ki, rk := range ro.KeyResults {
			if ki >= 6 {
				break
			}
			kt := strings.TrimSpace(rk.Title)
			if kt == "" {
				continue
			}
			target := orgSnippet(strings.TrimSpace(rk.Target), 40)
			_, numErr := strconv.ParseFloat(target, 64)
			kr := OrgKeyResult{ID: fmt.Sprintf("kr-%s-%d", ob.ID, ki+1), Title: orgSnippet(kt, 100), Metric: orgSnippet(rk.Metric, 80), Target: target, Numeric: target != "" && numErr == nil, Status: "pending"}
			ob.KeyResults = append(ob.KeyResults, kr)
		}
		if len(ob.KeyResults) == 0 {
			ob.KeyResults = []OrgKeyResult{{ID: fmt.Sprintf("kr-%s-1", ob.ID), Title: "完成目标并提交可验证证据", Metric: "任务完成度", Target: "100%", Status: "pending"}}
		}
		o.Objectives = append(o.Objectives, ob)
	}
	if len(o.Objectives) == 0 {
		dept := &o.Departments[0]
		o.Objectives = append(o.Objectives, OrgObjective{ID: randID("o", 3), DepartmentID: dept.ID, Title: "推进目标并形成可验证交付", Why: o.Goal, Status: "pending",
			KeyResults: []OrgKeyResult{{ID: "kr-base", Title: "完成任务链并交付证据", Metric: "任务完成度", Target: "100%", Status: "pending"}}})
		notes = append(notes, "CEO 未给出 OKR，已生成基础 Objective")
	}
	// Tasks — 先创建再解析依赖。
	titleCount := map[string]int{}
	nextTitle := func(t string) string {
		titleCount[t]++
		if titleCount[t] == 1 {
			return t
		}
		return fmt.Sprintf("%s（%d）", t, titleCount[t])
	}
	for _, rt := range raw.Tasks {
		if len(o.Tasks) >= OrgMaxTasks {
			notes = append(notes, "任务数量超过上限，多余任务已忽略")
			break
		}
		title := strings.TrimSpace(rt.Title)
		if title == "" {
			continue
		}
		title = nextTitle(orgSnippet(title, 90))
		dept := orgDeptByName(&o, rt.Department)
		if dept == nil {
			dept = &o.Departments[0]
		}
		ob := orgObjectiveByTitle(&o, dept.ID, rt.Objective)
		if ob == nil {
			ob = orgObjectiveByTitle(&o, dept.ID, "")
		}
		if ob == nil {
			ob = &OrgObjective{ID: randID("o", 3), DepartmentID: dept.ID, Title: "推进：" + orgSnippet(title, 40), Why: "由任务自动归并", Status: "pending",
				KeyResults: []OrgKeyResult{{ID: "kr-auto-" + randID("k", 2), Title: "完成：" + orgSnippet(title, 40), Metric: "任务完成度", Target: "100%", Status: "pending"}}}
			o.Objectives = append(o.Objectives, *ob)
		}
		assignee := pickAgent(rt.AssigneeAgentID, dept.LeadAgentID)
		reviewer := pickAgent(rt.ReviewerAgentID, "")
		if reviewer == assignee {
			// 优先找同部门/池内不同智能体复核。
			for _, cand := range poolIDs {
				if cand != assignee {
					reviewer = cand
					break
				}
			}
		}
		maxAttempts := rt.MaxAttempts
		if maxAttempts <= 0 {
			maxAttempts = 2
		}
		if maxAttempts > 5 {
			maxAttempts = 5
		}
		prio := rt.Priority
		if prio < 1 || prio > 3 {
			prio = 2
		}
		task := OrgTask{
			ID: randID("t", 3), ObjectiveID: ob.ID, DepartmentID: dept.ID, Title: title, Description: orgSnippet(rt.Description, 2000),
			AssigneeAgentID: assignee, ReviewerAgentID: reviewer, Status: OrgTaskPending, Priority: prio, HumanGate: rt.HumanGate,
			DecisionQuestion: orgSnippet(rt.DecisionQuestion, 300), ExpectedProof: []string{}, Attempts: 0, MaxAttempts: maxAttempts, CreatedBy: "CEO 智能体", CreatedAt: Now(),
		}
		if task.Description == "" {
			task.Description = title
		}
		for _, p := range rt.ExpectedProof {
			p = strings.TrimSpace(p)
			if p != "" && len(task.ExpectedProof) < 8 {
				task.ExpectedProof = append(task.ExpectedProof, orgSnippet(p, 80))
			}
		}
		if len(task.ExpectedProof) == 0 {
			task.ExpectedProof = []string{"任务结果说明", "共享产物"}
		}
		if task.HumanGate {
			for _, opt := range rt.DecisionOptions {
				opt = strings.TrimSpace(opt)
				if opt != "" && len(task.DecisionOptions) < 4 {
					task.DecisionOptions = append(task.DecisionOptions, orgSnippet(opt, 40))
				}
			}
			if len(task.DecisionOptions) == 0 {
				task.DecisionOptions = []string{"批准执行", "暂缓"}
			}
			if task.DecisionQuestion == "" {
				task.DecisionQuestion = "是否批准执行任务「" + task.Title + "」？"
			}
		}
		o.Tasks = append(o.Tasks, task)
		// 记录 ref 供依赖解析
		_ = rt
	}
	if len(o.Tasks) == 0 {
		return nil, errors.New("CEO 计划没有包含任何可执行任务，请补充要求后重试")
	}
	// 解析依赖：先建立 ref / id / 标题 → taskID 映射（raw.Tasks 与 o.Tasks 一一对应，忽略被跳过的）。
	lookup := map[string]string{}
	for i, rt := range raw.Tasks {
		if i >= len(o.Tasks) {
			break
		}
		tid := o.Tasks[i].ID
		for _, key := range []string{rt.Ref, rt.ID, rt.Title, o.Tasks[i].Title} {
			key = strings.TrimSpace(key)
			if key != "" {
				lookup[key] = tid
			}
		}
	}
	hasCycle := func(tasks []OrgTask, from, to string) bool {
		// 若存在 from -> to 的路径，则新增 to 依赖 from 会成环？
		adj := map[string][]string{}
		for _, t := range tasks {
			for _, d := range t.DependsOn {
				adj[t.ID] = append(adj[t.ID], d)
			}
		}
		stack := []string{to}
		seen := map[string]bool{}
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if cur == from {
				return true
			}
			if seen[cur] {
				continue
			}
			seen[cur] = true
			stack = append(stack, adj[cur]...)
		}
		return false
	}
	for i, rt := range raw.Tasks {
		if i >= len(o.Tasks) {
			break
		}
		for _, depKey := range rt.DependsOn {
			depKey = strings.TrimSpace(depKey)
			if depKey == "" {
				continue
			}
			depID, ok := lookup[depKey]
			if !ok || depID == o.Tasks[i].ID {
				notes = append(notes, fmt.Sprintf("任务「%s」的依赖 %q 无法解析，已忽略", o.Tasks[i].Title, depKey))
				continue
			}
			dup := false
			for _, ex := range o.Tasks[i].DependsOn {
				if ex == depID {
					dup = true
				}
			}
			if dup {
				continue
			}
			if hasCycle(o.Tasks, depID, o.Tasks[i].ID) {
				notes = append(notes, fmt.Sprintf("任务「%s」的依赖 %q 会形成环，已忽略", o.Tasks[i].Title, depKey))
				continue
			}
			o.Tasks[i].DependsOn = append(o.Tasks[i].DependsOn, depID)
		}
	}
	o.PlanNotes = notes
	return &o, nil
}

// pickOrgAgents 解析本次组织使用的 CEO 与智能体池。
func (s *Server) pickOrgAgents(ceoAgentID string, requested []string) (PlatformAgent, []string, map[string]PlatformAgent, error) {
	ps := s.Platform.Snapshot()
	if len(ps.Agents) == 0 {
		return PlatformAgent{}, nil, nil, errors.New("平台尚未配置智能体：请先到智能体工作台配置模型提供商并创建智能体")
	}
	agentMap := map[string]PlatformAgent{}
	for _, a := range ps.Agents {
		agentMap[a.ID] = a
	}
	var pool []string
	seen := map[string]bool{}
	if len(requested) > 0 {
		for _, id := range requested {
			id = strings.TrimSpace(id)
			if _, ok := agentMap[id]; ok && !seen[id] {
				seen[id] = true
				pool = append(pool, id)
			}
		}
	}
	if len(pool) == 0 {
		for _, a := range ps.Agents {
			if !seen[a.ID] {
				seen[a.ID] = true
				pool = append(pool, a.ID)
			}
		}
	}
	if len(pool) == 0 {
		return PlatformAgent{}, nil, nil, errors.New("没有可用的参与智能体")
	}
	ceoID := strings.TrimSpace(ceoAgentID)
	if ceoID == "" {
		for _, a := range ps.Agents {
			n := strings.ToLower(a.Name + " " + a.Role)
			if strings.Contains(n, "ceo") || strings.Contains(n, "首席") || strings.Contains(n, "总管") || strings.Contains(n, "协调") {
				ceoID = a.ID
				break
			}
		}
		if ceoID == "" {
			ceoID = pool[0]
		}
	}
	ceo, ok := agentMap[ceoID]
	if !ok {
		return PlatformAgent{}, nil, nil, errors.New("CEO 智能体不存在: " + ceoID)
	}
	if !seen[ceoID] {
		seen[ceoID] = true
		pool = append([]string{ceoID}, pool...)
	}
	if strings.TrimSpace(ceo.ProviderID) == "" {
		return PlatformAgent{}, nil, nil, errors.New("CEO 智能体未配置模型提供商: " + ceo.Name)
	}
	return ceo, pool, agentMap, nil
}

// RunOrgPlan 让 CEO 智能体根据目标生成组织、OKR 与任务计划；默认停在待审批阶段交给人确认。
func (s *Server) RunOrgPlan(ctx context.Context, ident Identity, pid string, req OrgPlanRequest) (*OrgState, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "规划协作组织"}
	}
	req.Goal = strings.TrimSpace(req.Goal)
	if req.Goal == "" {
		return nil, errors.New("goal 不能为空：先写清你要达成的目标")
	}
	if len([]rune(req.Goal)) > 4000 {
		return nil, errors.New("goal 过长（最多 4000 字）")
	}
	ws, ok := s.Store.SnapshotWorkspace(pid)
	if !ok {
		return nil, errors.New("项目不存在")
	}
	if curWS, ok := s.Store.SnapshotWorkspace(pid); ok && curWS.Org != nil && curWS.Org.Running {
		return nil, errors.New("协作组织正在运行周期，请等待本轮结束后再重新规划")
	}
	if !s.orgMu.TryLock() {
		return nil, errors.New("已有组织规划/周期/复盘任务在运行，请稍后再试")
	}
	defer s.orgMu.Unlock()
	ceo, pool, agentMap, err := s.pickOrgAgents(req.CeoAgentID, req.AgentIDs)
	if err != nil {
		return nil, err
	}
	modeRaw := strings.TrimSpace(req.Mode)
	if modeRaw == "" && ws.Org != nil {
		modeRaw = orgModeOf(ws.Org)
	}
	mode, modeOK := orgParseMode(modeRaw)
	if !modeOK {
		return nil, errors.New("未知协作模式: " + req.Mode + "（可选 co_ceo / human_ceo / ai_ceo / advisor）")
	}
	modeSpec := orgModeSpec(mode)
	autoApprove := modeSpec.DefaultAutoApprove
	if req.AutoApprove != nil {
		autoApprove = *req.AutoApprove
	}
	autoReplan := modeSpec.DefaultAutoReplan
	if req.AutoReplan != nil {
		autoReplan = *req.AutoReplan
	}
	p, key, model, err := s.resolveProviderAndKey(ceo.ProviderID, ceo.Model)
	if err != nil {
		return nil, err
	}
	roster := orgAgentRosterPrompt(s.Platform.Snapshot(), pool)
	kbCtx := s.kbContextFor(ws, pid, strings.Join([]string{req.Goal, req.Charter, req.Instruction}, "\n"), 6, 3000)
	prompt := buildOrgPlanPrompt(req.Goal, req.Charter, req.Instruction, roster, ws, modeSpec.PlanDirective, kbCtx)
	reply, err := callModel(ctx, p, key, model, []LLMMessage{
		{Role: "system", Content: "你是 TarsMind 协作组织的 CEO 规划智能体。只输出严格合法的 JSON 计划对象，不输出 Markdown 围栏或解释。"},
		{Role: "user", Content: prompt},
	}, nil)
	if err != nil {
		s.Store.Audit(ident, "org.plan", pid, "CEO 规划失败: "+orgSnippet(err.Error(), 120), false)
		return nil, fmt.Errorf("CEO 规划调用失败: %w", err)
	}
	jsonText := extractJSONObject(reply.Content)
	if jsonText == "" {
		return nil, errors.New("CEO 计划不是合法 JSON（未找到 JSON 对象），请调整模型或补充要求后重试")
	}
	var raw rawOrgPlan
	if err := json.Unmarshal([]byte(jsonText), &raw); err != nil {
		return nil, fmt.Errorf("CEO 计划 JSON 解析失败: %v", err)
	}
	org, err := orgSanitizePlan(&raw, req.Goal, req.Charter, ceo.ID, pool, agentMap)
	if err != nil {
		return nil, err
	}
	in, out := orgUsageNumbers(reply.Usage)
	cost := orgCostUSD(p, in, out)
	org.TokensIn = in
	org.TokensOut = out
	org.CostUSD = round6(cost)
	org.Mode = mode
	org.ModeChangedAt = Now()
	org.AutoReplan = autoReplan
	org.AutoApprove = autoApprove
	if autoApprove {
		org.Phase = OrgPhaseActive
	} else {
		org.Phase = OrgPhaseAwaiting
	}
	refreshOrgDerived(org)
	// 重新规划时先清理旧组织与旧导图投影分支（保留历史快照，可回滚），并复用旧的指挥部群。
	oldGroup := ""
	if oldWS, ok := s.Store.SnapshotWorkspace(pid); ok && oldWS.Org != nil {
		oldGroup = oldWS.Org.GroupID
		if rerr := s.Store.ResetOrg(pid, ident); rerr != nil {
			return nil, rerr
		}
	}
	saved, err := s.Store.ReplaceOrg(pid, org)
	if err != nil {
		return nil, err
	}
	// 协作组织专属群（作为指挥部，人类与 AI 在同一消息流里协同）。
	members := s.orgGroupMembers(saved)
	reused := false
	if oldGroup != "" {
		if curWS, ok := s.Store.SnapshotWorkspace(pid); ok {
			for _, g := range curWS.Groups {
				if g.ID == oldGroup {
					reused = true
					break
				}
			}
		}
	}
	if reused {
		if updated, uerr := s.Store.UpdateOrg(pid, func(o *OrgState) error { o.GroupID = oldGroup; return nil }); uerr == nil && updated != nil {
			saved = updated
		}
	} else if g, gerr := s.Store.AddGroup(pid, ident, "协作组织 · "+orgSnippet(req.Goal, 18), "agents", members); gerr == nil && g != nil {
		updated, _ := s.Store.UpdateOrg(pid, func(o *OrgState) error { o.GroupID = g.ID; return nil })
		if updated != nil {
			saved = updated
		}
	}
	s.Store.AddOrgTimeline(pid, "org-plan", "CEO 智能体完成组织规划："+orgSnippet(req.Goal, 60))
	s.Store.OrgSay(pid, fmt.Sprintf("CEO 规划完成：%d 个部门、%d 个 OKR、%d 个任务，%s。", len(saved.Departments), len(saved.Objectives), len(saved.Tasks), map[bool]string{true: "已自动批准", false: "等待人类审批"}[saved.Phase == OrgPhaseActive]), "org-plan")
	if serr := s.Store.SyncOrgMindmap(pid, ident, "协作组织规划已同步到导图"); serr != nil {
		s.Store.OrgSay(pid, "导图同步失败："+serr.Error(), "org-sync")
	}
	s.Store.Audit(ident, "org.plan", pid, fmt.Sprintf("goal=%s depts=%d objectives=%d tasks=%d phase=%s", orgSnippet(req.Goal, 60), len(saved.Departments), len(saved.Objectives), len(saved.Tasks), saved.Phase), true)
	if latest, err := s.Store.GetOrg(pid); err == nil {
		return latest, nil
	}
	return saved, nil
}

// ---------- 审批 / 暂停 / 恢复 ----------

func (s *Server) ApproveOrg(ident Identity, pid string) (*OrgState, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "审批协作组织计划"}
	}
	org, err := s.Store.UpdateOrg(pid, func(o *OrgState) error {
		if o.Phase != OrgPhaseAwaiting {
			return errors.New("当前组织阶段不是待审批（" + o.Phase + "）")
		}
		o.Phase = OrgPhaseActive
		refreshOrgDerived(o)
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.Store.AddOrgTimeline(pid, "org-human", "人类已审批协作组织计划，正式开工")
	s.Store.OrgSay(pid, "人类审批通过计划，协作组织进入执行阶段。", "org-approve")
	if err := s.Store.SyncOrgMindmap(pid, ident, "组织阶段更新为执行中"); err != nil {
		// 同步失败不影响审批状态，SyncError 会保存在 org 中
	}
	s.Store.Audit(ident, "org.approve", pid, "计划已审批", true)
	_ = org
	return s.Store.GetOrg(pid)
}

func (s *Server) PauseOrg(ident Identity, pid string) (*OrgState, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "暂停协作组织"}
	}
	org, err := s.Store.UpdateOrg(pid, func(o *OrgState) error {
		if o.Phase != OrgPhaseActive {
			return errors.New("只有执行中的组织可以暂停")
		}
		if o.Running {
			return errors.New("本轮正在执行，请等本轮结束后再暂停")
		}
		o.Phase = OrgPhasePaused
		refreshOrgDerived(o)
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.Store.AddOrgTimeline(pid, "org-human", "人类暂停了协作组织")
	s.Store.Audit(ident, "org.pause", pid, "", true)
	_ = s.Store.SyncOrgMindmap(pid, ident, "组织已暂停")
	if latest, gerr := s.Store.GetOrg(pid); gerr == nil {
		return latest, nil
	}
	return org, nil
}

func (s *Server) ResumeOrg(ident Identity, pid string) (*OrgState, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "恢复协作组织"}
	}
	_, err := s.Store.UpdateOrg(pid, func(o *OrgState) error {
		if o.Phase != OrgPhasePaused {
			return errors.New("只有已暂停的组织可以恢复")
		}
		o.Phase = OrgPhaseActive
		refreshOrgDerived(o)
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.Store.AddOrgTimeline(pid, "org-human", "人类恢复了协作组织执行")
	s.Store.Audit(ident, "org.resume", pid, "", true)
	_ = s.Store.SyncOrgMindmap(pid, ident, "组织恢复执行")
	return s.Store.GetOrg(pid)
}

// ---------- 人类协同：指令 / 决策 / 任务编辑 / 接管 ----------

func (s *Server) AddOrgDirective(ident Identity, pid, text string) (*OrgState, *OrgDirective, error) {
	if !CanWrite(ident.Role) {
		return nil, nil, &ErrForbidden{ident.Role, "发送人类指令"}
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil, errors.New("指令内容不能为空")
	}
	if len([]rune(text)) > 1000 {
		text = string([]rune(text)[:1000])
	}
	by := ident.DisplayName
	if by == "" {
		by = ident.ID
	}
	var dir OrgDirective
	org, err := s.Store.UpdateOrg(pid, func(o *OrgState) error {
		dir = OrgDirective{ID: randID("dir", 4), Text: text, By: by, At: Now()}
		o.Directives = append(o.Directives, dir)
		if len(o.Directives) > OrgMaxDirectives {
			o.Directives = o.Directives[len(o.Directives)-OrgMaxDirectives:]
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	s.Store.AddOrgTimeline(pid, "org-human", "人类指令："+orgSnippet(text, 80))
	s.Store.OrgSay(pid, "人类指令："+text, "org-directive")
	s.Store.Audit(ident, "org.directive", pid, orgSnippet(text, 120), true)
	return org, &dir, nil
}

func (s *Server) ResolveOrgDecision(ident Identity, pid, decisionID string, req OrgDecisionRequest) (*OrgState, *OrgDecision, error) {
	if !CanWrite(ident.Role) {
		return nil, nil, &ErrForbidden{ident.Role, "提交人工决策"}
	}
	// 允许直接传 taskId 或 decisionId，统一解析成 decision ID。
	orgSnap, err := s.Store.GetOrg(pid)
	if err != nil {
		return nil, nil, err
	}
	if orgFindDecision(orgSnap, decisionID) == nil {
		for i := range orgSnap.Decisions {
			if orgSnap.Decisions[i].TaskID == decisionID {
				decisionID = orgSnap.Decisions[i].ID
				break
			}
		}
	}
	by := ident.DisplayName
	if by == "" {
		by = ident.ID
	}
	var done OrgDecision
	org, err := s.Store.UpdateOrg(pid, func(o *OrgState) error {
		dec := orgFindDecision(o, decisionID)
		if dec == nil {
			return errors.New("人工决策不存在: " + decisionID)
		}
		if dec.Status == "resolved" {
			return errors.New("该人工决策已处理")
		}
		choice := strings.TrimSpace(req.Choice)
		if choice == "" {
			return errors.New("请选择一个决策选项")
		}
		note := strings.TrimSpace(req.Note)
		if len([]rune(note)) > 1000 {
			note = string([]rune(note)[:1000])
		}
		dec.Status = "resolved"
		dec.Choice = orgSnippet(choice, 120)
		dec.Note = note
		dec.DecidedBy = by
		dec.DecidedAt = Now()
		done = *dec
		if t := orgFindTask(o, dec.TaskID); t != nil {
			t.DecisionNote = strings.TrimSpace(dec.Choice + "：" + note)
			t.DecisionID = dec.ID
			if t.Status == OrgTaskNeedsHuman || t.Status == OrgTaskPending || t.Status == OrgTaskReady {
				t.Status = OrgTaskPending
			}
			t.Proofs = append(t.Proofs, OrgProof{Kind: "human", Label: "人类决策：" + dec.Choice, Passed: true, Note: note, At: Now()})
		}
		refreshOrgDerived(o)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	s.Store.AddOrgTimeline(pid, "org-human", "人类对任务 "+done.TaskID+" 作出决策："+done.Choice)
	s.Store.OrgSay(pid, fmt.Sprintf("人类决策（任务 %s）：%s %s", done.TaskID, done.Choice, done.Note), "org-decision")
	s.Store.Audit(ident, "org.decision", pid, done.ID+" "+done.Choice, true)
	return org, &done, nil
}

// PatchOrgTask 人类直接修改任务（改派、改优先级、调整状态/描述/复核要求等）。
func (s *Server) PatchOrgTask(ident Identity, pid, taskID string, p OrgTaskPatch) (*OrgState, *OrgTask, error) {
	if !CanWrite(ident.Role) {
		return nil, nil, &ErrForbidden{ident.Role, "修改协作任务"}
	}
	// 校验改派的智能体在池内且存在。
	if p.AssigneeAgentID != nil || p.ReviewerAgentID != nil {
		ps := s.Platform.Snapshot()
		valid := map[string]bool{}
		for _, a := range ps.Agents {
			valid[a.ID] = true
		}
		if p.AssigneeAgentID != nil && !valid[strings.TrimSpace(*p.AssigneeAgentID)] {
			return nil, nil, errors.New("改派失败：智能体不存在")
		}
		if p.ReviewerAgentID != nil && *p.ReviewerAgentID != "" && !valid[strings.TrimSpace(*p.ReviewerAgentID)] {
			return nil, nil, errors.New("复核智能体不存在")
		}
	}
	var out OrgTask
	_, err := s.Store.UpdateOrg(pid, func(o *OrgState) error {
		t := orgFindTask(o, taskID)
		if t == nil {
			return errors.New("任务不存在: " + taskID)
		}
		if t.Status == OrgTaskRunning {
			return errors.New("任务正在执行中，暂时不能人工修改")
		}
		if p.Title != nil {
			if strings.TrimSpace(*p.Title) == "" {
				return errors.New("任务标题不能为空")
			}
			t.Title = orgSnippet(*p.Title, 90)
		}
		if p.Description != nil {
			t.Description = orgSnippet(*p.Description, 2000)
		}
		if p.AssigneeAgentID != nil {
			t.AssigneeAgentID = strings.TrimSpace(*p.AssigneeAgentID)
		}
		if p.ReviewerAgentID != nil {
			t.ReviewerAgentID = strings.TrimSpace(*p.ReviewerAgentID)
		}
		if p.Priority != nil {
			pr := *p.Priority
			if pr < 1 {
				pr = 1
			}
			if pr > 3 {
				pr = 3
			}
			t.Priority = pr
		}
		if p.HumanGate != nil {
			t.HumanGate = *p.HumanGate
			if t.HumanGate && len(t.DecisionOptions) == 0 {
				t.DecisionOptions = []string{"批准执行", "暂缓"}
				t.DecisionQuestion = "是否批准执行任务「" + t.Title + "」？"
			}
		}
		if p.DecisionQuestion != nil {
			t.DecisionQuestion = orgSnippet(*p.DecisionQuestion, 300)
		}
		if p.DecisionNote != nil {
			t.DecisionNote = orgSnippet(*p.DecisionNote, 1000)
		}
		if p.ExpectedProof != nil {
			proofs := []string{}
			for _, x := range *p.ExpectedProof {
				x = strings.TrimSpace(x)
				if x != "" && len(proofs) < 8 {
					proofs = append(proofs, orgSnippet(x, 80))
				}
			}
			t.ExpectedProof = proofs
		}
		if p.ReviewNote != nil {
			t.ReviewNote = orgSnippet(*p.ReviewNote, 600)
		}
		if p.MaxAttempts != nil {
			ma := *p.MaxAttempts
			if ma < 1 {
				ma = 1
			}
			if ma > 5 {
				ma = 5
			}
			t.MaxAttempts = ma
		}
		if p.Status != nil {
			st := strings.ToLower(strings.TrimSpace(*p.Status))
			switch st {
			case OrgTaskPending, OrgTaskReady, OrgTaskBlocked, OrgTaskSkipped, OrgTaskFailed:
				t.Status = st
				if st == OrgTaskReady || st == OrgTaskPending {
					t.Error = ""
					refreshOrgDerived(o)
				}
			default:
				return errors.New("人工仅可将任务改为 pending/ready/blocked/skipped/failed（done 请用「人工接管」并填写证据）")
			}
		}
		refreshOrgDerived(o)
		cp := *t
		out = cp
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	s.Store.AddOrgTimeline(pid, "org-human", "人类调整任务「"+out.Title+"」")
	s.Store.Audit(ident, "org.task.patch", pid, taskID, true)
	_ = s.Store.SyncOrgMindmap(pid, ident, "任务「"+out.Title+"」已由人类调整")
	latest, lerr := s.Store.GetOrg(pid)
	if lerr != nil {
		return nil, nil, lerr
	}
	return latest, &out, nil
}

// TakeoverOrgTask 人类直接接管并交付任务：必须填写交付说明，记为人工证据（不伪造智能体输出）。
func (s *Server) TakeoverOrgTask(ident Identity, pid, taskID, note string) (*OrgState, *OrgTask, error) {
	if !CanWrite(ident.Role) {
		return nil, nil, &ErrForbidden{ident.Role, "人工接管任务"}
	}
	note = strings.TrimSpace(note)
	if note == "" {
		return nil, nil, errors.New("人工接管需要填写交付说明（作为人工证据）")
	}
	by := ident.DisplayName
	if by == "" {
		by = ident.ID
	}
	var out OrgTask
	_, err := s.Store.UpdateOrg(pid, func(o *OrgState) error {
		t := orgFindTask(o, taskID)
		if t == nil {
			return errors.New("任务不存在: " + taskID)
		}
		if t.Status == OrgTaskRunning {
			return errors.New("任务正在执行中，请等待本轮结束或失败后再接管")
		}
		if t.Status == OrgTaskDone {
			return errors.New("任务已经完成")
		}
		t.Status = OrgTaskDone
		t.Result = orgSnippet(note, 4000)
		t.ReviewStatus = "human"
		t.ReviewNote = "由人类 " + by + " 直接接管交付"
		t.FinishedAt = Now()
		t.Error = ""
		t.Proofs = append(t.Proofs, OrgProof{Kind: "human", Label: "人工接管交付（" + by + "）", Passed: true, Note: orgSnippet(note, 200), At: Now()})
		// 人工接管相当于人工决策完成，补齐可能的待处理决策。
		for di := range o.Decisions {
			if o.Decisions[di].TaskID == t.ID && o.Decisions[di].Status == "pending" {
				o.Decisions[di].Status = "resolved"
				o.Decisions[di].Choice = "人工接管"
				o.Decisions[di].Note = orgSnippet(note, 300)
				o.Decisions[di].DecidedBy = by
				o.Decisions[di].DecidedAt = Now()
			}
		}
		refreshOrgDerived(o)
		cp := *t
		out = cp
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	s.Store.AddOrgTimeline(pid, "org-human", "人类接管并交付任务「"+out.Title+"」")
	s.Store.OrgSay(pid, fmt.Sprintf("人类接管并完成任务「%s」：%s", out.Title, orgSnippet(note, 160)), "org-takeover")
	s.Store.Audit(ident, "org.task.takeover", pid, taskID+" by "+by, true)
	_ = s.Store.SyncOrgMindmap(pid, ident, "任务「"+out.Title+"」已由人类接管完成")
	latest, lerr := s.Store.GetOrg(pid)
	if lerr != nil {
		return nil, nil, lerr
	}
	return latest, &out, nil
}

// ---------- 周期执行 ----------

func orgDisplayName(agentID string) string {
	return agentID
}

func augmentOrgAgent(a PlatformAgent, dept *OrgDepartment) PlatformAgent {
	have := map[string]bool{}
	for _, r := range a.AllowedTools {
		have[strings.TrimSpace(r)] = true
	}
	addRule := func(rule string) {
		rule = strings.TrimSpace(rule)
		if rule != "" && !have[rule] {
			have[rule] = true
			a.AllowedTools = append(a.AllowedTools, rule)
		}
	}
	for _, r := range []string{"tm.context", "tm.list_nodes", "tm.doc.read", "tm.shared_list", "tm.shared_read", "tm.shared_write", "tm.org_context", "tm.kb_search"} {
		addRule(r)
	}
	if dept != nil {
		for _, r := range dept.Tools {
			r = strings.TrimSpace(r)
			if r != "" && r != "tm.*" && r != "builtin" {
				addRule(r)
			}
		}
	}
	return a
}

func buildOrgWorkerPrompt(o *OrgState, t *OrgTask, ob *OrgObjective, dept *OrgDepartment, cycleNum int, kbCtx string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "你是 TarsMind 协作组织中的 Worker 智能体，所在部门「%s」。请独立完成分配给你的任务，并交付可验证成果。\n\n", dept.Name)
	b.WriteString("【组织总目标】\n" + o.Goal + "\n")
	if strings.TrimSpace(o.Charter) != "" {
		b.WriteString("【组织章程】\n" + orgSnippet(o.Charter, 1200) + "\n")
	}
	modeSpec := orgModeSpec(orgModeOf(o))
	b.WriteString("【协作模式】" + modeSpec.Name + "：" + modeSpec.WorkerDirective + "\n")
	if strings.TrimSpace(kbCtx) != "" {
		b.WriteString("\n" + kbCtx + "\n")
	}
	fmt.Fprintf(&b, "\n【部门使命】%s\n", dept.Mission)
	if strings.TrimSpace(dept.Charter) != "" {
		b.WriteString("【部门章程】\n" + orgSnippet(dept.Charter, 1000) + "\n")
	}
	b.WriteString("【上下文隔离规则】你只看到本部门任务、依赖任务的交接和共享文件系统；不要假设自己能读其他部门的内部对话。需要跨部门材料时，用 tm.shared_list / tm.shared_read 按路径读取，或用 tm.shared_write 写入交接文件。\n")
	if ob != nil {
		fmt.Fprintf(&b, "\n【所属 Objective】%s", ob.Title)
		if strings.TrimSpace(ob.Why) != "" {
			b.WriteString("（" + orgSnippet(ob.Why, 300) + "）")
		}
		b.WriteString("\n")
		for _, kr := range ob.KeyResults {
			fmt.Fprintf(&b, "- KR %s：%s（指标：%s；目标：%s）\n", kr.ID, kr.Title, kr.Metric, kr.Target)
		}
	}
	fmt.Fprintf(&b, "\n【你的任务】\n- 任务 ID：%s\n- 标题：%s\n- 优先级：%d\n- 描述：%s\n", t.ID, t.Title, t.Priority, t.Description)
	if len(t.ExpectedProof) > 0 {
		b.WriteString("- 预期证据：\n")
		for _, p := range t.ExpectedProof {
			b.WriteString("  - " + p + "\n")
		}
	}
	// 依赖任务交接
	if len(t.DependsOn) > 0 {
		b.WriteString("\n【前置依赖的交接结果】\n")
		for _, dep := range t.DependsOn {
			d := orgFindTask(o, dep)
			if d == nil {
				continue
			}
			fmt.Fprintf(&b, "### %s（%s）\n%s\n", d.Title, map[string]string{OrgTaskDone: "已完成", OrgTaskSkipped: "已跳过"}[d.Status], orgSnippet(d.Result, 1200))
			for _, aid := range d.ArtifactIDs {
				if art := orgFindArtifact(o, aid); art != nil {
					fmt.Fprintf(&b, "- 产物：%s（path=%s）\n", art.Name, art.Path)
				}
			}
		}
	}
	// 人工决策/指令
	if strings.TrimSpace(t.DecisionNote) != "" {
		b.WriteString("\n【人类已作出的决策】\n" + t.DecisionNote + "\n")
	}
	var directives []string
	for i := len(o.Directives) - 1; i >= 0 && len(directives) < 5; i-- {
		if !o.Directives[i].Consumed {
			directives = append([]string{o.Directives[i].Text}, directives...)
		}
	}
	if len(directives) > 0 {
		b.WriteString("\n【人类最新指令（必须遵守）】\n")
		for _, d := range directives {
			b.WriteString("- " + orgSnippet(d, 400) + "\n")
		}
	}
	// 共享文件系统
	b.WriteString("\n【共享文件系统】\n")
	b.WriteString("- 本部门共享目录：`" + dept.SharedDir + "`\n")
	if len(o.Artifacts) > 0 {
		b.WriteString("- 现有共享产物（可用 tm.shared_read(path) 读取）：\n")
		start := len(o.Artifacts) - 12
		if start < 0 {
			start = 0
		}
		for _, a := range o.Artifacts[start:] {
			fmt.Fprintf(&b, "  - %s（%s，%d bytes，任务 %s）：%s\n", a.Name, a.Path, a.Size, a.TaskID, orgSnippet(a.Summary, 80))
		}
	}
	if t.Attempts > 1 && strings.TrimSpace(t.ReviewNote) != "" {
		b.WriteString("\n【上一次尝试未通过的原因（本次必须修正）】\n" + t.ReviewNote + "\n")
	}
	fmt.Fprintf(&b, "\n【交付要求】\n1. 直接完成实际工作，不要只描述计划或复述任务。\n2. 用 `tm.shared_write` 把本任务的交付物写入共享文件系统（建议路径：`departments/%s/tasks/%s.md`），并在参数里带上 taskId=%q。\n3. 最终回复给出完整结果与证据说明，逐条对应「预期证据」。\n4. 不确定或需要人类拍板的事项请明确写出，不要编造事实、数据或已完成的结果。\n（第 %d 轮协作周期）\n", dept.ID, t.ID, t.ID, cycleNum)
	return orgSnippet(b.String(), 14000)
}

func (s *Server) orgAgentProvider(agentID string) (ModelProvider, bool) {
	a, ok := s.Platform.getAgent(agentID)
	if !ok || strings.TrimSpace(a.ProviderID) == "" {
		return ModelProvider{}, false
	}
	p, ok := s.Platform.getModel(a.ProviderID)
	return p, ok
}

type orgReviewOutcome struct {
	Verdict   string
	Score     int
	Reasons   []string
	Missing   []string
	Label     string
	Status    string
	TokensIn  int
	TokensOut int
	CostUSD   float64
	Err       string
	Auto      bool
}

func (s *Server) reviewOrgTask(ctx context.Context, o *OrgState, t *OrgTask, assignee PlatformAgent, reply, artifactPath, artifactSummary string) orgReviewOutcome {
	// 没有指定有效复核者 → 自动校验（只验证已产出非空结果与共享产物，不冒充深度审稿）。
	if strings.TrimSpace(t.ReviewerAgentID) == "" {
		return orgReviewOutcome{Verdict: "pass", Score: 80, Reasons: []string{"任务已返回非空结果并写入共享产物（自动校验；未配置复核智能体）"}, Label: "自动校验：输出与共享产物已生成", Status: "auto_pass", Auto: true}
	}
	rev, ok := s.Platform.getAgent(t.ReviewerAgentID)
	if !ok {
		return orgReviewOutcome{Verdict: "pass", Score: 80, Reasons: []string{"复核智能体不存在，回退自动校验：输出与共享产物已生成"}, Label: "自动校验（复核者缺失）", Status: "auto_pass", Auto: true}
	}
	p, key, model, err := s.resolveProviderAndKey(rev.ProviderID, rev.Model)
	if err != nil {
		return orgReviewOutcome{Verdict: "fail", Status: "error", Label: "复核智能体 " + rev.Name + " 配置错误", Err: err.Error()}
	}
	var b strings.Builder
	b.WriteString("你是协作组织的独立复核智能体。请只根据任务要求、预期证据与交付结果做严格复核，不要因为作者是 AI 就放宽标准，也不要编造未看到的证据。\n\n")
	fmt.Fprintf(&b, "【总目标】%s\n【复核者】%s\n", o.Goal, rev.Name)
	fmt.Fprintf(&b, "【任务】%s\n%s\n", t.Title, t.Description)
	b.WriteString("【预期证据】\n")
	for _, p := range t.ExpectedProof {
		b.WriteString("- " + p + "\n")
	}
	if strings.TrimSpace(t.DecisionNote) != "" {
		b.WriteString("【人类决策/要求】\n" + t.DecisionNote + "\n")
	}
	fmt.Fprintf(&b, "【执行者】%s\n【共享产物】path=%s（%s）\n【执行者最终输出】\n%s\n\n", assignee.Name, artifactPath, artifactSummary, orgSnippet(reply, 6000))
	b.WriteString(`请输出严格 JSON（不要 Markdown 围栏）：
{"verdict":"pass|fail","score":0-100,"reasons":["通过/不通过的具体理由"],"missing":["缺失的证据或需修正点"]}
判定标准：预期证据是否逐项有实际交付；结果是否具体、可用、不空泛；是否遵守人类决策。`)
	replyMsg, err := callModel(ctx, p, key, model, []LLMMessage{
		{Role: "system", Content: "你是 TarsMind 协作组织的独立复核智能体，只输出严格 JSON 判定。"},
		{Role: "user", Content: b.String()},
	}, nil)
	if err != nil {
		return orgReviewOutcome{Verdict: "fail", Status: "error", Label: "复核智能体 " + rev.Name + " 调用失败", Err: err.Error()}
	}
	in, out := orgUsageNumbers(replyMsg.Usage)
	res := orgReviewOutcome{Label: "复核智能体 " + rev.Name, Status: "passed", TokensIn: in, TokensOut: out, CostUSD: orgCostUSD(p, in, out)}
	js := extractJSONObject(replyMsg.Content)
	if js == "" {
		res.Verdict, res.Status, res.Err = "fail", "error", "复核输出不是合法 JSON"
		return res
	}
	var parsed struct {
		Verdict string   `json:"verdict"`
		Score   int      `json:"score"`
		Reasons []string `json:"reasons"`
		Missing []string `json:"missing"`
	}
	if err := json.Unmarshal([]byte(js), &parsed); err != nil {
		res.Verdict, res.Status, res.Err = "fail", "error", "复核 JSON 解析失败: "+err.Error()
		return res
	}
	v := strings.ToLower(strings.TrimSpace(parsed.Verdict))
	if v == "pass" || v == "passed" || v == "通过" {
		res.Verdict = "pass"
	} else if v == "fail" || v == "failed" || v == "不通过" {
		res.Verdict = "fail"
	} else {
		res.Verdict, res.Status, res.Err = "fail", "error", "复核 verdict 非法: "+parsed.Verdict
		return res
	}
	res.Score = parsed.Score
	if res.Score < 0 {
		res.Score = 0
	}
	if res.Score > 100 {
		res.Score = 100
	}
	res.Reasons = parsed.Reasons
	res.Missing = parsed.Missing
	if res.Verdict == "fail" {
		res.Status = "failed"
	}
	return res
}

func writeOrgArtifactMarkdown(o *OrgState, t *OrgTask, agentName string, cycleNum int, reply string, steps []map[string]interface{}) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", t.Title)
	fmt.Fprintf(&b, "- 任务 ID：%s\n- 部门：%s\n- 执行智能体：%s\n- 周期：第 %d 轮 · 第 %d 次尝试\n- 组织目标：%s\n\n", t.ID, t.DepartmentID, agentName, cycleNum, t.Attempts, o.Goal)
	if len(t.ExpectedProof) > 0 {
		b.WriteString("## 预期证据\n")
		for _, p := range t.ExpectedProof {
			b.WriteString("- " + p + "\n")
		}
		b.WriteString("\n")
	}
	b.WriteString("## 交付结果\n\n" + strings.TrimSpace(reply) + "\n\n")
	if len(steps) > 0 {
		b.WriteString("## 工具调用轨迹\n")
		for _, st := range steps {
			if st["type"] == "tool" {
				fmt.Fprintf(&b, "- %v：%v\n", st["name"], map[bool]string{true: "成功", false: "失败"}[st["ok"] == true])
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

// executeOrgTask 在单个 Worker 中执行一个任务：独立上下文 → 真实调用模型与工具 → 写共享产物 → 独立复核 → 写证据。
func (s *Server) executeOrgTask(ctx context.Context, ident Identity, pid, cycleID string, cycleNum int, taskID string) {
	start := time.Now()
	org, err := s.Store.GetOrg(pid)
	if err != nil {
		return
	}
	t := orgFindTask(org, taskID)
	if t == nil {
		return
	}
	dept := orgFindDept(org, t.DepartmentID)
	if dept == nil {
		dept = &OrgDepartment{ID: "unknown", Name: "未知部门", SharedDir: "departments/unknown/"}
	}
	ob := orgFindObjective(org, t.ObjectiveID)
	agent, ok := s.Platform.getAgent(t.AssigneeAgentID)
	failStart := func(msg string) {
		_, _ = s.Store.UpdateOrg(pid, func(o *OrgState) error {
			cur := orgFindTask(o, taskID)
			if cur == nil {
				return nil
			}
			cur.LastCycleID = cycleID
			cur.Error = orgSnippet(msg, 500)
			cur.FinishedAt = Now()
			cur.DurationMs = time.Since(start).Milliseconds()
			if cur.Attempts >= cur.MaxAttempts {
				cur.Status = OrgTaskFailed
			} else {
				cur.Status = OrgTaskReady
			}
			cur.Proofs = append(cur.Proofs, OrgProof{Kind: "check", Label: "执行前检查失败", Passed: false, Note: orgSnippet(msg, 200), At: Now()})
			refreshOrgDerived(o)
			return nil
		})
	}
	if !ok {
		failStart("任务分配的智能体不存在: " + t.AssigneeAgentID)
		return
	}
	if strings.TrimSpace(agent.ProviderID) == "" {
		failStart("智能体未配置模型提供商: " + agent.Name)
		return
	}
	// 置为 running，并记录本轮尝试。
	var attempt int
	org, err = s.Store.UpdateOrg(pid, func(o *OrgState) error {
		cur := orgFindTask(o, taskID)
		if cur == nil {
			return errors.New("任务不存在")
		}
		cur.Status = OrgTaskRunning
		cur.Attempts++
		attempt = cur.Attempts
		cur.StartedAt = Now()
		cur.FinishedAt = ""
		cur.Error = ""
		cur.LastCycleID = cycleID
		cur.Result = ""
		cur.Proofs = nil
		cur.ReviewStatus = ""
		cur.ReviewNote = ""
		cur.ReviewScore = 0
		cur.Steps = nil
		cur.TokensIn, cur.TokensOut, cur.CostUSD, cur.DurationMs = 0, 0, 0, 0
		return nil
	})
	if err != nil {
		return
	}
	t = orgFindTask(org, taskID)
	if t == nil || dept == nil {
		return
	}
	agentCopy := augmentOrgAgent(agent, dept)
	sessionID := fmt.Sprintf("org:%s:%s:%s:a%d", pid, cycleID, taskID, attempt)
	runCtx, cancel := context.WithCancel(context.WithValue(context.WithValue(ctx, optimizeRoundsKey, 8), orgTaskCtxKey{}, taskID))
	defer cancel()
	kbCtx := ""
	if wsNow, ok := s.Store.SnapshotWorkspace(pid); ok {
		kbCtx = s.kbContextFor(wsNow, pid, strings.Join([]string{t.Title, t.Description, dept.Name, dept.Mission}, "\n"), 4, 2200)
	}
	prompt := buildOrgWorkerPrompt(org, t, ob, dept, cycleNum, kbCtx)
	res, runErr := s.runAgentSpec(runCtx, ident, agentCopy, sessionID, prompt, pid)
	if runErr != nil {
		msg := "执行失败: " + runErr.Error()
		_, _ = s.Store.UpdateOrg(pid, func(o *OrgState) error {
			cur := orgFindTask(o, taskID)
			if cur == nil {
				return nil
			}
			cur.LastCycleID = cycleID
			cur.Error = orgSnippet(msg, 500)
			cur.ReviewStatus = "error"
			cur.ReviewNote = orgSnippet(msg, 400)
			cur.FinishedAt = Now()
			cur.DurationMs = time.Since(start).Milliseconds()
			if cur.Attempts >= cur.MaxAttempts {
				cur.Status = OrgTaskFailed
			} else {
				cur.Status = OrgTaskReady
			}
			cur.Proofs = append(cur.Proofs, OrgProof{Kind: "check", Label: "Worker 执行失败", Passed: false, Note: orgSnippet(msg, 200), At: Now()})
			refreshOrgDerived(o)
			return nil
		})
		return
	}
	reply := strings.TrimSpace(res.Reply)
	win, wout := orgUsageNumbers(res.Usage)
	agentProvider, _ := s.Platform.getModel(agent.ProviderID)
	wCost := orgCostUSD(agentProvider, win, wout)
	if reply == "" {
		reply = "（模型未返回文本内容）"
	}
	// 写共享产物（自动登记，worker 也可通过 tm.shared_write 追加其他文件）。
	artPath := fmt.Sprintf("departments/%s/tasks/%s-c%d-a%d.md", dept.ID, taskID, cycleNum, attempt)
	content := writeOrgArtifactMarkdown(org, t, agent.Name, cycleNum, reply, res.Steps)
	art, artErr := s.Store.WriteSharedArtifact(pid, ident, taskID, artPath, content, fmt.Sprintf("%s 执行报告", t.Title), "markdown")

	// 复核（独立模型调用/自动校验）。复核基于写入后的任务与最新产物元数据。
	orgAfter, _ := s.Store.GetOrg(pid)
	tForReview := orgFindTask(orgAfter, taskID)
	if tForReview == nil {
		tForReview = t
	}
	artSummary := ""
	if art != nil {
		artSummary = fmt.Sprintf("%d bytes, sha256=%s", art.Size, orgSnippet(art.SHA256, 16))
	}
	rv := orgReviewOutcome{}
	artifactOK := artErr == nil && art != nil && art.Size > 0
	if !artifactOK {
		reason := "共享产物写入失败"
		if artErr != nil {
			reason += "：" + artErr.Error()
		}
		rv = orgReviewOutcome{Verdict: "fail", Status: "error", Label: "交付证据检查", Err: reason, Reasons: []string{reason}, Auto: false}
	} else {
		rv = s.reviewOrgTask(runCtx, orgAfter, tForReview, agent, reply, artPath, artSummary)
	}
	pass := rv.Verdict == "pass" && artifactOK && strings.TrimSpace(reply) != ""
	reviewStatus := rv.Status
	if pass && reviewStatus == "" {
		reviewStatus = "passed"
	}
	// 组装证据链。
	proofs := []OrgProof{
		{Kind: "output", Label: "Worker 最终输出", Passed: strings.TrimSpace(reply) != "" && reply != "（模型未返回文本内容）", Note: orgSnippet(reply, 160), At: Now()},
		{Kind: "artifact", Label: "共享产物：" + artPath, Path: artPath, Passed: artifactOK, Note: artSummary, At: Now()},
		{Kind: "review", Label: rv.Label, Passed: pass, Note: orgSnippet(joinOrgReviewNote(rv), 300), At: Now()},
	}
	if rv.Auto {
		proofs[len(proofs)-1].Kind = "check"
	}
	reviewNote := joinOrgReviewNote(rv)
	if rv.Score > 0 {
		reviewNote = fmt.Sprintf("评分 %d/100 · %s", rv.Score, reviewNote)
	}
	totalIn, totalOut, totalCost := win+rv.TokensIn, wout+rv.TokensOut, wCost+rv.CostUSD
	finalStatus := OrgTaskDone
	if !pass {
		if attempt >= t.MaxAttempts {
			finalStatus = OrgTaskFailed
		} else {
			finalStatus = OrgTaskReady
		}
	}
	_, _ = s.Store.UpdateOrg(pid, func(o *OrgState) error {
		cur := orgFindTask(o, taskID)
		if cur == nil {
			return nil
		}
		o.TokensIn += totalIn
		o.TokensOut += totalOut
		o.CostUSD = round6(o.CostUSD + totalCost)
		// 人类已经接管并完成的任务不覆盖。
		if cur.Status == OrgTaskDone && cur.ReviewStatus == "human" {
			cur.TokensIn += totalIn
			cur.TokensOut += totalOut
			cur.CostUSD = round6(cur.CostUSD + totalCost)
			cur.Result = cur.Result + "\n\n【后台 Worker 随后返回的结果（保留人工交付为准）】\n" + reply
			return nil
		}
		cur.Result = reply
		cur.Steps = res.Steps
		cur.Proofs = proofs
		cur.ReviewStatus = reviewStatus
		cur.ReviewScore = rv.Score
		cur.ReviewNote = orgSnippet(reviewNote, 600)
		cur.TokensIn += totalIn
		cur.TokensOut += totalOut
		cur.CostUSD = round6(cur.CostUSD + totalCost)
		cur.DurationMs = time.Since(start).Milliseconds()
		cur.FinishedAt = Now()
		cur.Status = finalStatus
		cur.LastCycleID = cycleID
		if pass {
			cur.Error = ""
		} else if rv.Err != "" {
			cur.Error = orgSnippet(rv.Err, 400)
		} else {
			cur.Error = orgSnippet("复核未通过："+reviewNote, 400)
		}
		refreshOrgDerived(o)
		return nil
	})
}

func joinOrgReviewNote(rv orgReviewOutcome) string {
	var parts []string
	parts = append(parts, rv.Reasons...)
	if len(rv.Missing) > 0 {
		parts = append(parts, "缺失："+strings.Join(rv.Missing, "；"))
	}
	if rv.Err != "" {
		parts = append(parts, "错误："+rv.Err)
	}
	if len(parts) == 0 {
		if rv.Verdict == "pass" {
			return "复核通过"
		}
		return "复核未通过"
	}
	return strings.Join(parts, "；")
}

func orgCycleSafeTrim(o *OrgState) {
	if len(o.Cycles) > OrgMaxCycles {
		o.Cycles = o.Cycles[len(o.Cycles)-OrgMaxCycles:]
	}
	if len(o.Scorecards) > OrgMaxCycles {
		o.Scorecards = o.Scorecards[len(o.Scorecards)-OrgMaxCycles:]
	}
	for i := range o.Cycles {
		if o.Cycles[i].Note == "" && o.Cycles[i].Status == "completed" {
			o.Cycles[i].Note = fmt.Sprintf("完成 %d，失败 %d，待人工 %d", o.Cycles[i].Done, o.Cycles[i].Failed, o.Cycles[i].NeedsHuman)
		}
	}
}

// RunOrgCycle 运行一轮协作周期：真实并行执行就绪任务、提交证据、复核并按 VPTD 记分。
func (s *Server) RunOrgCycle(ctx context.Context, ident Identity, pid string, req OrgCycleRequest) (*OrgState, *OrgCycle, error) {
	if !CanWrite(ident.Role) {
		return nil, nil, &ErrForbidden{ident.Role, "运行协作周期"}
	}
	// 先做不持锁的快速预检，避免无组织/阶段不对时占用运行锁。
	if pre, err := s.Store.GetOrg(pid); err != nil {
		return nil, nil, err
	} else {
		switch pre.Phase {
		case OrgPhaseAwaiting:
			return nil, nil, errors.New("计划尚未审批：请先由人类审批协作组织计划")
		case OrgPhasePaused:
			return nil, nil, errors.New("协作组织已暂停：请先恢复执行")
		case OrgPhaseCompleted:
			return nil, nil, errors.New("协作组织已完成全部任务；如需继续，请让 CEO 复盘追加新任务或重新规划")
		}
		if pre.Running {
			return nil, nil, errors.New("本轮协作周期仍在运行，请稍候")
		}
	}
	if !s.orgMu.TryLock() {
		return nil, nil, errors.New("已有组织规划/周期/复盘任务在运行，请稍后再试")
	}
	defer s.orgMu.Unlock()
	parallel := req.Parallel
	if parallel <= 0 {
		parallel = 3
	}
	if parallel > 6 {
		parallel = 6
	}
	cycleID := randID("cyc", 5)
	// 周期前自动快照（包含协作组织状态），使整轮可整体回滚。
	var cycleNum int
	if cur, err := s.Store.GetOrg(pid); err == nil {
		cycleNum = cur.CycleCount + 1
	}
	if _, _, err := s.Store.CreateMapSnapshot(pid, ident, fmt.Sprintf("协作周期 %d 前备份", cycleNum), "运行协作周期前自动快照（含协作组织）", true); err != nil {
		return nil, nil, fmt.Errorf("周期前快照失败: %w", err)
	}
	var candidates []string
	var prepared *OrgState
	prepared, err := s.Store.UpdateOrg(pid, func(o *OrgState) error {
		if o.Running {
			return errors.New("本轮协作周期仍在运行，请稍候")
		}
		if o.Phase != OrgPhaseActive {
			return errors.New("只有执行中的组织可以运行周期（当前 " + o.Phase + "）")
		}
		o.CycleCount++
		cycleNum = o.CycleCount
		cy := OrgCycle{ID: cycleID, Number: cycleNum, Mode: "normal", Status: "running", StartedAt: Now(), TaskIDs: []string{}}
		o.Cycles = append(o.Cycles, cy)
		orgCycleSafeTrim(o)
		// 依据最新依赖状态刷新一次就绪。
		refreshOrgDerived(o)
		for i := range o.Tasks {
			t := &o.Tasks[i]
			if t.Status != OrgTaskReady && t.Status != OrgTaskPending {
				continue
			}
			if !orgDependsSatisfied(o, t) {
				t.Status = OrgTaskPending
				continue
			}
			if t.HumanGate {
				// 若已有已解决决策（有 DecisionNote）则直接执行；否则停下来交给人。
				if strings.TrimSpace(t.DecisionNote) == "" {
					t.Status = OrgTaskNeedsHuman
					t.LastCycleID = cycleID
					if t.DecisionID == "" || orgFindDecision(o, t.DecisionID) == nil {
						opts := append([]string{}, t.DecisionOptions...)
						if len(opts) == 0 {
							opts = []string{"批准执行", "暂缓"}
						}
						dec := OrgDecision{ID: randID("dec", 4), TaskID: t.ID, Question: t.DecisionQuestion, Options: opts, Recommendation: "请确认范围、预算与风险后再批准执行。", Status: "pending", CreatedAt: Now()}
						if dec.Question == "" {
							dec.Question = "是否批准执行任务「" + t.Title + "」？"
						}
						o.Decisions = append(o.Decisions, dec)
						t.DecisionID = dec.ID
					}
					cy.TaskIDs = append(cy.TaskIDs, t.ID)
					cy.NeedsHuman++
					continue
				}
			}
			candidates = append(candidates, t.ID)
			cy.TaskIDs = append(cy.TaskIDs, t.ID)
			t.Status = OrgTaskReady
		}
		o.Running = true
		o.ActiveCycleID = cycleID
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	_ = prepared
	finalized := false
	finalize := func(note string, fatalErr string) (*OrgState, *OrgCycle, error) {
		if finalized {
			return prepared, nil, nil
		}
		finalized = true
		var outCycle OrgCycle
		finalOrg, uerr := s.Store.UpdateOrg(pid, func(o *OrgState) error {
			o.Running = false
			o.ActiveCycleID = ""
			var cy *OrgCycle
			for i := range o.Cycles {
				if o.Cycles[i].ID == cycleID {
					cy = &o.Cycles[i]
					break
				}
			}
			if cy == nil {
				return errors.New("周期记录丢失")
			}
			cy.FinishedAt = Now()
			if fatalErr != "" {
				cy.Status = "failed"
				cy.Error = orgSnippet(fatalErr, 400)
			} else {
				cy.Status = "completed"
			}
			cy.Done, cy.Failed, cy.NeedsHuman, cy.Retry = 0, 0, 0, 0
			cy.ValuePoints, cy.TokensIn, cy.TokensOut, cy.CostUSD = 0, 0, 0, 0
			proofCount, humanDecisions := 0, 0
			doneTasks := map[string]bool{}
			for _, t := range o.Tasks {
				if t.LastCycleID != cycleID {
					continue
				}
				switch t.Status {
				case OrgTaskDone:
					cy.Done++
					doneTasks[t.ID] = true
					cy.ValuePoints += orgTaskValuePoints(t)
					for _, p := range t.Proofs {
						if p.Passed {
							proofCount++
						}
						if p.Kind == "human" {
							humanDecisions++
						}
					}
				case OrgTaskFailed:
					cy.Failed++
				case OrgTaskNeedsHuman:
					cy.NeedsHuman++
				case OrgTaskReady, OrgTaskPending:
					cy.Retry++
				}
				cy.TokensIn += t.TokensIn
				cy.TokensOut += t.TokensOut
				cy.CostUSD = round6(cy.CostUSD + t.CostUSD)
			}
			if note != "" {
				cy.Note = note
			} else if fatalErr == "" {
				parts := []string{fmt.Sprintf("完成 %d", cy.Done)}
				if cy.Failed > 0 {
					parts = append(parts, fmt.Sprintf("失败 %d", cy.Failed))
				}
				if cy.NeedsHuman > 0 {
					parts = append(parts, fmt.Sprintf("待人工决策 %d", cy.NeedsHuman))
				}
				if cy.Retry > 0 {
					parts = append(parts, fmt.Sprintf("下轮重试 %d", cy.Retry))
				}
				if len(candidates) == 0 && cy.NeedsHuman == 0 {
					parts = append(parts, "没有就绪任务")
				}
				cy.Note = strings.Join(parts, "，")
			}
			refreshOrgDerived(o)
			if o.Phase == OrgPhaseCompleted {
				cy.Note += " · 全部任务已收尾，组织完成"
			}
			sc := OrgScorecard{
				Cycle: cycleNum, CycleID: cycleID, ValuePoints: cy.ValuePoints, DeliveredTasks: cy.Done, ProofCount: proofCount, HumanDecisions: humanDecisions,
				TokensIn: cy.TokensIn, TokensOut: cy.TokensOut, CostUSD: round6(cy.CostUSD), Note: cy.Note, At: Now(),
			}
			if sc.CostUSD > 0 {
				sc.VPTD = round2(float64(sc.ValuePoints) / sc.CostUSD)
			}
			if totalTok := sc.TokensIn + sc.TokensOut; totalTok > 0 {
				sc.ValuePer1KTokens = round2(float64(sc.ValuePoints) / (float64(totalTok) / 1000))
			}
			o.Scorecards = append(o.Scorecards, sc)
			orgCycleSafeTrim(o)
			cp := *cy
			outCycle = cp
			return nil
		})
		if uerr != nil {
			return prepared, nil, uerr
		}
		// 时间轴与协作群记录（每轮一份摘要 + 关键任务事件）。
		for _, t := range finalOrg.Tasks {
			if t.LastCycleID != cycleID || t.Status == OrgTaskReady || t.Status == OrgTaskPending {
				continue
			}
			label := map[string]string{OrgTaskDone: "完成", OrgTaskFailed: "失败", OrgTaskNeedsHuman: "等待人工决策"}[t.Status]
			if label != "" {
				s.Store.AddOrgTimeline(pid, "org-task", "任务"+label+"："+t.Title)
			}
		}
		s.Store.AddOrgTimeline(pid, "org-cycle", fmt.Sprintf("协作周期 %d 结束：%s", cycleNum, outCycle.Note))
		s.Store.OrgSay(pid, fmt.Sprintf("第 %d 轮协作周期结束：%s（价值点 %d，Token %d）", cycleNum, outCycle.Note, outCycle.ValuePoints, outCycle.TokensIn+outCycle.TokensOut), "org-cycle")
		return finalOrg, &outCycle, nil
	}
	// 异常兜底：确保 Running 标志与周期状态不会卡死。
	defer func() {
		if !finalized {
			_, _, _ = finalize("周期异常中断", "周期执行异常中断")
		}
	}()
	if len(candidates) > 0 {
		sem := make(chan struct{}, parallel)
		var wg sync.WaitGroup
		for _, tid := range candidates {
			wg.Add(1)
			go func(taskID string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				s.executeOrgTask(ctx, ident, pid, cycleID, cycleNum, taskID)
			}(tid)
		}
		wg.Wait()
	}
	fatalErr := ""
	if ctx.Err() != nil {
		fatalErr = "周期上下文已取消：" + ctx.Err().Error()
	}
	finalOrg, cy, err := finalize("", fatalErr)
	if err != nil {
		return nil, nil, err
	}
	// 周期后自动由 CEO 复盘（若开启且组织仍在执行）。
	replanNote := ""
	if fatalErr == "" && finalOrg != nil && finalOrg.AutoReplan && (finalOrg.Phase == OrgPhaseActive || finalOrg.Phase == OrgPhaseCompleted) && ctx.Err() == nil {
		updated, summary, rerr := s.runOrgReplanInternal(ctx, ident, pid, req.Instruction)
		if rerr != nil {
			replanNote = "自动复盘失败：" + rerr.Error()
		} else {
			replanNote = "自动复盘：" + orgSnippet(summary, 220)
			finalOrg = updated
		}
		if replanNote != "" {
			if upd, uerr := s.Store.UpdateOrg(pid, func(o *OrgState) error {
				for i := range o.Cycles {
					if o.Cycles[i].ID == cycleID {
						o.Cycles[i].ReplanNote = replanNote
						break
					}
				}
				return nil
			}); uerr == nil && upd != nil {
				finalOrg = upd
				if c2 := findOrgCycle(upd, cycleID); c2 != nil {
					cy = c2
				}
			}
		}
	}
	s.Store.Audit(ident, "org.cycle", pid, fmt.Sprintf("cycle=%d done=%d failed=%d needsHuman=%d retry=%d value=%d", cycleNum, cy.Done, cy.Failed, cy.NeedsHuman, cy.Retry, cy.ValuePoints), true)
	return finalOrg, cy, nil
}

// orgHasAutoRunnable 判断组织是否还有可自动继续推进的就绪任务（没有待决人工关口/决策）。
func orgHasAutoRunnable(o *OrgState) bool {
	if o == nil || o.Running || o.Phase != OrgPhaseActive {
		return false
	}
	for _, d := range o.Decisions {
		if d.Status == "pending" {
			return false
		}
	}
	for i := range o.Tasks {
		t := &o.Tasks[i]
		if t.Status == OrgTaskNeedsHuman {
			return false
		}
		if t.Status != OrgTaskReady && t.Status != OrgTaskPending {
			continue
		}
		if !orgDependsSatisfied(o, t) {
			continue
		}
		if t.HumanGate && strings.TrimSpace(t.DecisionNote) == "" {
			continue
		}
		return true
	}
	return false
}

// RunOrgCycles 运行一轮周期，或在 AutoContinue 开启时由 AI CEO 自动连续推进若干轮（仅 ai_ceo 模式）。
// 遇人工关口、失败、暂停、完成或没有就绪任务立即停止；每轮仍各自生成周期前快照。
func (s *Server) RunOrgCycles(ctx context.Context, ident Identity, pid string, req OrgCycleRequest) (*OrgState, []*OrgCycle, error) {
	if !req.AutoContinue {
		org, cyc, err := s.RunOrgCycle(ctx, ident, pid, req)
		if err != nil {
			return nil, nil, err
		}
		return org, []*OrgCycle{cyc}, nil
	}
	if !CanWrite(ident.Role) {
		return nil, nil, &ErrForbidden{ident.Role, "自动推进协作周期"}
	}
	org, err := s.Store.GetOrg(pid)
	if err != nil {
		return nil, nil, err
	}
	sp := orgModeSpec(orgModeOf(org))
	if !sp.AutoRunAllowed {
		return nil, nil, errors.New("当前协作模式「" + sp.Name + "」不支持自动连续推进；只有 AI CEO 自主经营模式可一键连续推进")
	}
	max := req.MaxCycles
	if max <= 0 {
		max = sp.MaxAutoCycles
	}
	if max <= 0 {
		max = 3
	}
	if max > 5 {
		max = 5
	}
	var cycles []*OrgCycle
	var last *OrgState
	for i := 0; i < max; i++ {
		if i > 0 {
			cur, gerr := s.Store.GetOrg(pid)
			if gerr != nil || !orgHasAutoRunnable(cur) {
				break
			}
		}
		if ctx.Err() != nil {
			break
		}
		o, cyc, rerr := s.RunOrgCycle(ctx, ident, pid, OrgCycleRequest{Parallel: req.Parallel, Instruction: req.Instruction})
		if rerr != nil {
			if len(cycles) == 0 {
				return nil, nil, rerr
			}
			break
		}
		last = o
		cycles = append(cycles, cyc)
		if cyc == nil || cyc.NeedsHuman > 0 || cyc.Failed > 0 {
			break
		}
		if o == nil || o.Phase != OrgPhaseActive || o.Running {
			break
		}
	}
	if last == nil {
		return nil, nil, errors.New("没有运行任何周期")
	}
	s.Store.Audit(ident, "org.auto_cycles", pid, fmt.Sprintf("轮数=%d", len(cycles)), true)
	return last, cycles, nil
}

func findOrgCycle(o *OrgState, id string) *OrgCycle {
	if o == nil {
		return nil
	}
	for i := range o.Cycles {
		if o.Cycles[i].ID == id {
			c := o.Cycles[i]
			return &c
		}
	}
	return nil
}

// ---------- CEO 复盘（Agential OKR 闭环） ----------

func (o *OrgState) replanPromptBody(instruction, roster, modeDirective, kbCtx string) string {
	var b strings.Builder
	b.WriteString("你是 TarsMind 协作组织的 CEO / 幕僚长智能体，现在进行一次周期复盘（Agential OKR 闭环）。你要根据目标、OKR 进度、任务结果/失败原因、人工决策与最新人类指令，决定下一轮要追加哪些任务、是否重试或阻塞某些任务。不要重复已完成的工作，不要直接宣称未验证的成果。\n\n")
	b.WriteString("【总目标】\n" + o.Goal + "\n\n")
	if strings.TrimSpace(o.Charter) != "" {
		b.WriteString("【组织章程】\n" + orgSnippet(o.Charter, 1200) + "\n\n")
	}
	if strings.TrimSpace(modeDirective) != "" {
		b.WriteString("【协作模式约束（必须遵守）】\n" + modeDirective + "\n\n")
	}
	if strings.TrimSpace(kbCtx) != "" {
		b.WriteString(kbCtx + "\n\n")
	}
	b.WriteString("【当前组织】\n")
	for _, d := range o.Departments {
		fmt.Fprintf(&b, "- 部门 %s（id=%s，负责人=%s，成员=%v）：%s\n", d.Name, d.ID, d.LeadAgentID, d.WorkerAgentIDs, orgSnippet(d.Mission, 200))
	}
	b.WriteString("\n【OKR 进度】\n")
	for _, ob := range o.Objectives {
		fmt.Fprintf(&b, "- %s [%s] 进度 %d%%：%s\n", ob.ID, ob.Status, ob.Progress, ob.Title)
		for _, kr := range ob.KeyResults {
			fmt.Fprintf(&b, "  - KR %s：%s（目标 %s，当前 %v，%s）\n", kr.ID, kr.Title, kr.Target, kr.Current, kr.Status)
		}
	}
	b.WriteString("\n【任务现状】\n")
	for i, t := range o.Tasks {
		if i >= 40 {
			break
		}
		fmt.Fprintf(&b, "- %s [%s]（部门 %s，负责 %s，复核 %s，依赖 %v，轮次 %d/%d）：%s\n", t.ID, t.Status, t.DepartmentID, t.AssigneeAgentID, t.ReviewerAgentID, t.DependsOn, t.Attempts, t.MaxAttempts, t.Title)
		if t.Status == OrgTaskDone {
			fmt.Fprintf(&b, "  结果摘要：%s\n", orgSnippet(t.Result, 500))
		} else if t.Error != "" || t.ReviewNote != "" {
			fmt.Fprintf(&b, "  问题：%s %s\n", orgSnippet(t.Error, 300), orgSnippet(t.ReviewNote, 300))
		}
	}
	if len(o.Artifacts) > 0 {
		b.WriteString("\n【共享产物】\n")
		for i := len(o.Artifacts) - 1; i >= 0 && i >= len(o.Artifacts)-20; i-- {
			a := o.Artifacts[i]
			fmt.Fprintf(&b, "- %s（path=%s，任务 %s）：%s\n", a.Name, a.Path, a.TaskID, orgSnippet(a.Summary, 100))
		}
	}
	var newDirs []string
	for _, d := range o.Directives {
		if !d.Consumed {
			newDirs = append(newDirs, d.Text)
		}
	}
	if len(newDirs) > 0 {
		b.WriteString("\n【人类最新指令（最高优先级，必须逐条落实）】\n")
		for _, d := range newDirs {
			b.WriteString("- " + orgSnippet(d, 500) + "\n")
		}
	}
	if strings.TrimSpace(instruction) != "" {
		b.WriteString("\n【本次复盘附加要求】\n" + orgSnippet(instruction, 1200) + "\n")
	}
	if len(o.Scorecards) > 0 {
		sc := o.Scorecards[len(o.Scorecards)-1]
		fmt.Fprintf(&b, "\n【上轮记分卡】价值点 %d，完成 %d，Token 输入 %d / 输出 %d，USD %.4f，每千 Token 价值 %.2f\n", sc.ValuePoints, sc.DeliveredTasks, sc.TokensIn, sc.TokensOut, sc.CostUSD, sc.ValuePer1KTokens)
	}
	b.WriteString("\n【智能体名册（只能使用这些 id）】\n" + roster + "\n")
	b.WriteString(`请只输出以下 JSON（不要 Markdown 围栏）：
{
  "summary": "本轮复盘结论（2–3 句，说明进展、问题与下一步）",
  "tasks": [
    {"ref":"n1","title":"...","description":"...","department":"部门名称或id","objective":"Objective 标题或 id","assigneeAgentId":"...","reviewerAgentId":"...","dependsOn":["已有任务id或本批ref"],"priority":2,"humanGate":false,"expectedProof":["..."],"maxAttempts":2}
  ],
  "taskUpdates": [
    {"id":"已有任务id","status":"pending|blocked","note":"调整原因（可选）","assigneeAgentId":"可选"}
  ]
}
规则：tasks 是新增任务（最多 8 个，不能与已完成任务重复）；taskUpdates 只能把未完成（failed/blocked/needs_human/pending/ready）的任务改为 blocked 或 pending 重试，不能把任务直接标为 done；只能使用名册里的智能体 id。如果不需要新增任务，tasks 返回 []。`)
	return b.String()
}

func parseOrgReplan(o *OrgState, reply string, agentMap map[string]PlatformAgent, poolIDs []string) (summary string, note string, updates []string, err error) {
	js := extractJSONObject(reply)
	if js == "" {
		return "", "", nil, errors.New("CEO 复盘输出不是合法 JSON")
	}
	var raw struct {
		Summary     string       `json:"summary"`
		Tasks       []rawOrgTask `json:"tasks"`
		TaskUpdates []struct {
			ID              string `json:"id"`
			Status          string `json:"status"`
			Note            string `json:"note"`
			AssigneeAgentID string `json:"assigneeAgentId"`
		} `json:"taskUpdates"`
	}
	if err := json.Unmarshal([]byte(js), &raw); err != nil {
		return "", "", nil, fmt.Errorf("CEO 复盘 JSON 解析失败: %v", err)
	}
	summary = orgSnippet(raw.Summary, 500)
	inPool := map[string]bool{}
	for _, id := range poolIDs {
		inPool[id] = true
	}
	pick := func(id, fallback string) string {
		id = strings.TrimSpace(id)
		if id != "" && inPool[id] {
			return id
		}
		if fallback != "" && inPool[fallback] {
			return fallback
		}
		if len(poolIDs) > 0 {
			return poolIDs[0]
		}
		return o.CeoAgentID
	}
	// 先处理 taskUpdates（不改 done/running/needs_human 之外由 CEO 禁止的状态）。
	for _, u := range raw.TaskUpdates {
		t := orgFindTask(o, u.ID)
		if t == nil {
			continue
		}
		if t.Status == OrgTaskDone || t.Status == OrgTaskRunning || t.Status == OrgTaskSkipped {
			note = appendOrgNote(note, fmt.Sprintf("复盘忽略对任务 %s 的状态修改（当前 %s）", t.ID, t.Status))
			continue
		}
		st := strings.ToLower(strings.TrimSpace(u.Status))
		if st == OrgTaskBlocked || (st == OrgTaskPending && (t.Status == OrgTaskFailed || t.Status == OrgTaskBlocked)) {
			t.Status = st
			if st == OrgTaskPending {
				t.Attempts = 0
				t.Error = ""
			}
			if strings.TrimSpace(u.Note) != "" {
				t.ReviewNote = orgSnippet(u.Note, 400)
			}
			if strings.TrimSpace(u.AssigneeAgentID) != "" && inPool[strings.TrimSpace(u.AssigneeAgentID)] {
				t.AssigneeAgentID = strings.TrimSpace(u.AssigneeAgentID)
			}
			updates = append(updates, t.ID+"→"+st)
		}
	}
	// 追加新任务：限制数量，映射部门/Objective/依赖。
	existingTitles := map[string]bool{}
	for _, t := range o.Tasks {
		existingTitles[strings.ToLower(strings.TrimSpace(t.Title))] = true
	}
	added := 0
	baseIdx := len(o.Tasks)
	newTaskIDs := make([]string, len(raw.Tasks))
	lookup := map[string]string{}
	for i, rt := range raw.Tasks {
		title := strings.TrimSpace(rt.Title)
		if title == "" {
			continue
		}
		title = orgSnippet(title, 90)
		if existingTitles[strings.ToLower(title)] {
			note = appendOrgNote(note, "复盘跳过重复任务："+title)
			continue
		}
		if len(o.Tasks) >= OrgMaxTasks || added >= 8 {
			note = appendOrgNote(note, "复盘新增任务超过上限，部分忽略")
			break
		}
		dept := orgDeptByName(o, rt.Department)
		if dept == nil {
			dept = &o.Departments[0]
		}
		ob := orgObjectiveByTitle(o, dept.ID, rt.Objective)
		if ob == nil && len(o.Objectives) > 0 {
			for i := range o.Objectives {
				if o.Objectives[i].DepartmentID == dept.ID {
					ob = &o.Objectives[i]
					break
				}
			}
		}
		if ob == nil {
			if len(o.Objectives) >= OrgMaxObjectives {
				note = appendOrgNote(note, "复盘无法为任务创建新 Objective（已达上限），跳过："+title)
				continue
			}
			o.Objectives = append(o.Objectives, OrgObjective{ID: randID("o", 3), DepartmentID: dept.ID, Title: "复盘推进：" + orgSnippet(title, 40), Status: "pending",
				KeyResults: []OrgKeyResult{{ID: randID("kr", 3), Title: "完成：" + orgSnippet(title, 40), Metric: "任务完成度", Target: "100%", Status: "pending"}}})
			ob = &o.Objectives[len(o.Objectives)-1]
		}
		assignee := pick(rt.AssigneeAgentID, dept.LeadAgentID)
		reviewer := pick(rt.ReviewerAgentID, "")
		if reviewer == assignee {
			for _, cand := range poolIDs {
				if cand != assignee {
					reviewer = cand
					break
				}
			}
		}
		maxA := rt.MaxAttempts
		if maxA <= 0 {
			maxA = 2
		}
		if maxA > 5 {
			maxA = 5
		}
		prio := rt.Priority
		if prio < 1 || prio > 3 {
			prio = 2
		}
		task := OrgTask{ID: randID("t", 3), ObjectiveID: ob.ID, DepartmentID: dept.ID, Title: title, Description: func() string {
			if strings.TrimSpace(rt.Description) == "" {
				return title
			}
			return orgSnippet(rt.Description, 2000)
		}(), AssigneeAgentID: assignee, ReviewerAgentID: reviewer, Status: OrgTaskPending, Priority: prio, HumanGate: rt.HumanGate,
			DecisionQuestion: orgSnippet(rt.DecisionQuestion, 300), ExpectedProof: []string{}, MaxAttempts: maxA, CreatedBy: "CEO 复盘", CreatedAt: Now()}
		for _, p := range rt.ExpectedProof {
			p = strings.TrimSpace(p)
			if p != "" && len(task.ExpectedProof) < 8 {
				task.ExpectedProof = append(task.ExpectedProof, orgSnippet(p, 80))
			}
		}
		if len(task.ExpectedProof) == 0 {
			task.ExpectedProof = []string{"任务结果说明", "共享产物"}
		}
		if task.HumanGate {
			for _, opt := range rt.DecisionOptions {
				opt = strings.TrimSpace(opt)
				if opt != "" && len(task.DecisionOptions) < 4 {
					task.DecisionOptions = append(task.DecisionOptions, orgSnippet(opt, 40))
				}
			}
			if len(task.DecisionOptions) == 0 {
				task.DecisionOptions = []string{"批准执行", "暂缓"}
			}
			if task.DecisionQuestion == "" {
				task.DecisionQuestion = "是否批准执行任务「" + task.Title + "」？"
			}
		}
		// 先收集待解析依赖（存标题/ref），下面统一映射。
		o.Tasks = append(o.Tasks, task)
		newTaskIDs[i] = task.ID
		existingTitles[strings.ToLower(title)] = true
		added++
		_ = baseIdx
		// 记录 lookup
		for _, key := range []string{rt.Ref, rt.ID, rt.Title, title} {
			key = strings.TrimSpace(key)
			if key != "" {
				lookup[key] = task.ID
			}
		}
	}
	// 为所有任务建立 id/标题索引，用于解析复盘新增任务的依赖。
	allLookup := map[string]string{}
	for _, t := range o.Tasks {
		allLookup[t.ID] = t.ID
		allLookup[strings.TrimSpace(t.Title)] = t.ID
	}
	for k, v := range lookup {
		allLookup[k] = v
	}
	// 找到刚新增任务在原 raw.Tasks 的顺序，解析依赖。
	rawIdx := 0
	for i := range raw.Tasks {
		tid := ""
		if i < len(newTaskIDs) {
			tid = newTaskIDs[i]
		}
		if tid == "" {
			continue
		}
		rawIdx++
		t := orgFindTask(o, tid)
		if t == nil {
			continue
		}
		for _, dk := range raw.Tasks[i].DependsOn {
			dk = strings.TrimSpace(dk)
			if dk == "" {
				continue
			}
			depID := allLookup[dk]
			if depID == "" && orgFindTask(o, dk) != nil {
				depID = dk
			}
			if depID == "" || depID == tid {
				continue
			}
			dup := false
			for _, ex := range t.DependsOn {
				if ex == depID {
					dup = true
				}
			}
			if !dup {
				t.DependsOn = append(t.DependsOn, depID)
			}
		}
	}
	_ = rawIdx
	refreshOrgDerived(o)
	return summary, note, updates, nil
}

func appendOrgNote(existing, add string) string {
	if existing == "" {
		return add
	}
	if len([]rune(existing)) > 600 {
		return existing
	}
	return existing + "；" + add
}

// runOrgReplanInternal 由 RunOrgReplan 或周期后自动复盘调用；调用方必须已持有 s.orgMu。
func (s *Server) runOrgReplanInternal(ctx context.Context, ident Identity, pid, instruction string) (*OrgState, string, error) {
	org, err := s.Store.GetOrg(pid)
	if err != nil {
		return nil, "", err
	}
	if org.Running {
		return nil, "", errors.New("协作组织正在运行周期，无法复盘")
	}
	if org.Phase == OrgPhaseAwaiting {
		return nil, "", errors.New("计划尚未审批，无法复盘")
	}
	if org.Phase != OrgPhaseActive && org.Phase != OrgPhaseCompleted {
		return nil, "", errors.New("只有执行中或已完成（想继续追加任务）的组织可以复盘")
	}
	ceo, ok := s.Platform.getAgent(org.CeoAgentID)
	if !ok {
		return nil, "", errors.New("CEO 智能体不存在: " + org.CeoAgentID)
	}
	p, key, model, err := s.resolveProviderAndKey(ceo.ProviderID, ceo.Model)
	if err != nil {
		return nil, "", err
	}
	ps := s.Platform.Snapshot()
	roster := orgAgentRosterPrompt(ps, org.AgentPool)
	modeSpec := orgModeSpec(orgModeOf(org))
	kbCtx := ""
	if wsNow, ok := s.Store.SnapshotWorkspace(pid); ok {
		kbCtx = s.kbContextFor(wsNow, pid, strings.Join([]string{org.Goal, instruction}, "\n"), 5, 2400)
	}
	prompt := org.replanPromptBody(instruction, roster, modeSpec.ReplanDirective, kbCtx)
	reply, err := callModel(ctx, p, key, model, []LLMMessage{
		{Role: "system", Content: "你是 TarsMind 协作组织的 CEO 智能体，正在做周期复盘。只输出严格合法的 JSON。"},
		{Role: "user", Content: prompt},
	}, nil)
	if err != nil {
		return nil, "", fmt.Errorf("CEO 复盘调用失败: %w", err)
	}
	in, out := orgUsageNumbers(reply.Usage)
	cost := orgCostUSD(p, in, out)
	// 记录本次复盘消费的指令 ID（只消费 prompt 发出时未消费的那些）。
	consumedIdx := map[int]bool{}
	for i, d := range org.Directives {
		if !d.Consumed {
			consumedIdx[i] = true
		}
	}
	var summaryNote string
	updated, err := s.Store.UpdateOrg(pid, func(o *OrgState) error {
		if o.Running {
			return errors.New("协作组织正在运行周期，无法复盘")
		}
		summary, note, _, perr := parseOrgReplan(o, reply.Content, nil, o.AgentPool)
		if perr != nil {
			return perr
		}
		summaryNote = summary
		o.TokensIn += in
		o.TokensOut += out
		o.CostUSD = round6(o.CostUSD + cost)
		o.LastReplanNote = orgSnippet(summary, 500)
		if note != "" {
			o.PlanNotes = append(o.PlanNotes, "复盘："+note)
		}
		for i := range o.Directives {
			if !o.Directives[i].Consumed && consumedIdx[i] {
				o.Directives[i].Consumed = true
				o.Directives[i].ConsumedCycle = o.CycleCount
			}
		}
		// 复盘可能给已完成的任务追加了后续任务；若组织之前已完成，恢复为 active。
		if o.Phase == OrgPhaseCompleted {
			for _, t := range o.Tasks {
				if t.Status == OrgTaskPending || t.Status == OrgTaskReady {
					o.Phase = OrgPhaseActive
					break
				}
			}
		}
		refreshOrgDerived(o)
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	s.Store.AddOrgTimeline(pid, "org-replan", "CEO 复盘："+orgSnippet(summaryNote, 90))
	s.Store.OrgSay(pid, "CEO 复盘："+orgSnippet(summaryNote, 300), "org-replan")
	_ = s.Store.SyncOrgMindmap(pid, ident, "CEO 复盘已更新协作组织")
	s.Store.Audit(ident, "org.replan", pid, orgSnippet(summaryNote, 160), true)
	if latest, err := s.Store.GetOrg(pid); err == nil {
		return latest, summaryNote, nil
	}
	return updated, summaryNote, nil
}

// RunOrgReplan 对外入口：人类触发 CEO 复盘（或带着人类指令）。
func (s *Server) RunOrgReplan(ctx context.Context, ident Identity, pid string, req OrgReplanRequest) (*OrgState, string, error) {
	if !CanWrite(ident.Role) {
		return nil, "", &ErrForbidden{ident.Role, "触发 CEO 复盘"}
	}
	if !s.orgMu.TryLock() {
		return nil, "", errors.New("已有组织规划/周期/复盘任务在运行，请稍后再试")
	}
	defer s.orgMu.Unlock()
	return s.runOrgReplanInternal(ctx, ident, pid, req.Instruction)
}

// orgDebugSummary 用于测试/CLI 简洁展示。
func orgDebugSummary(o *OrgState) string {
	if o == nil {
		return "无协作组织"
	}
	counts := map[string]int{}
	for _, t := range o.Tasks {
		counts[t.Status]++
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, counts[k]))
	}
	return fmt.Sprintf("phase=%s depts=%d objectives=%d tasks=%d [%s] cycles=%d", o.Phase, len(o.Departments), len(o.Objectives), len(o.Tasks), strings.Join(parts, ","), len(o.Cycles))
}
