package tmind

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// v0.5.0 自动优化闭环：
// 优化前测试 → 自动快照 → 智能体（工具循环：测试/应用 ops/自检/必要时回滚）→ 优化后测试 →
// 测试不通过且开启自动回滚时回滚到优化前快照 → 记录时间轴并回显结果。

type MapOptimizeRequest struct {
	AgentID      string `json:"agentId"`
	Instruction  string `json:"instruction"`
	AutoRollback *bool  `json:"autoRollback,omitempty"`
}

type MapOptimizeResult struct {
	OK               bool                     `json:"ok"`
	Changed          bool                     `json:"changed"`
	RolledBack       bool                     `json:"rolledBack"`
	AutoRollback     bool                     `json:"autoRollback"`
	AgentID          string                   `json:"agentId,omitempty"`
	AgentName        string                   `json:"agentName,omitempty"`
	SessionID        string                   `json:"sessionId,omitempty"`
	PreSnapshotID    string                   `json:"preSnapshotId,omitempty"`
	BackupSnapshotID string                   `json:"backupSnapshotId,omitempty"`
	Before           *MapTestReport           `json:"before,omitempty"`
	After            *MapTestReport           `json:"after,omitempty"`
	Final            *MapTestReport           `json:"final,omitempty"`
	Reply            string                   `json:"reply,omitempty"`
	Steps            []map[string]interface{} `json:"steps,omitempty"`
	Summary          string                   `json:"summary"`
	Error            string                   `json:"error,omitempty"`
	Rev              int                      `json:"rev"`
	MindmapVersion   int                      `json:"mindmapVersion"`
	DocVersion       int                      `json:"docVersion"`
	NodeCount        int                      `json:"nodeCount"`
	DurationMs       int64                    `json:"durationMs"`
}

func ensureAgentTools(a PlatformAgent, required []string) PlatformAgent {
	for _, r := range required {
		if !builtinToolAllowed(a, r) {
			a.AllowedTools = append(a.AllowedTools, r)
		}
	}
	return a
}

func pickOptimizerAgent(ps PlatformState, requested string) (PlatformAgent, error) {
	if strings.TrimSpace(requested) != "" {
		a, ok := platformAgentByID(ps, requested)
		if !ok {
			return PlatformAgent{}, errors.New("智能体不存在: " + requested)
		}
		return a, nil
	}
	if len(ps.Agents) == 0 {
		return PlatformAgent{}, errors.New("平台尚未创建智能体：请先在智能体工作台配置模型 API Key 并创建智能体")
	}
	for _, a := range ps.Agents {
		if strings.TrimSpace(a.ProviderID) != "" && platformHasProvider(ps, a.ProviderID) {
			return a, nil
		}
	}
	return ps.Agents[0], nil
}

func sameMindmap(a, b Mindmap) bool {
	a.Version, b.Version = 0, 0
	a.UpdatedAt, b.UpdatedAt = "", ""
	ab, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	return string(ab) == string(bb)
}

func buildOptimizePrompt(ws *Workspace, report *MapTestReport, instruction string) string {
	var sb strings.Builder
	sb.WriteString("你是 TarsMind 的「导图优化智能体」。请基于当前思维导图完成一次可回滚、可测试的结构化优化。\n\n")
	sb.WriteString("## 当前导图概况\n")
	sb.WriteString(fmt.Sprintf("项目：%s｜节点 %d 个｜连线 %d 条｜文档 %d 字\n", ws.Name, len(ws.Mindmap.Nodes), len(ws.Mindmap.Edges), len([]rune(ws.Doc))))
	if report != nil {
		sb.WriteString("优化前测试：" + report.Summary + "\n")
		limit := len(report.Issues)
		if limit > 24 {
			limit = 24
		}
		for _, it := range report.Issues[:limit] {
			nid := ""
			if it.NodeID != "" {
				nid = "[" + it.NodeID + "] "
			}
			sb.WriteString(fmt.Sprintf("- %s%s：%s\n", nid, it.Severity, it.Message))
		}
		if len(report.Issues) > limit {
			sb.WriteString(fmt.Sprintf("- …其余 %d 条问题请调用 tm.map_test 查看\n", len(report.Issues)-limit))
		}
	}
	sb.WriteString("\n## 节点清单\n")
	maxNodes := len(ws.Mindmap.Nodes)
	if maxNodes > 60 {
		maxNodes = 60
	}
	for _, n := range ws.Mindmap.Nodes[:maxNodes] {
		line := fmt.Sprintf("- %s [%s/%s] %s（parent=%s, layer=%d）", n.ID, n.Type, n.Status, n.Title, n.ParentID, n.Layer)
		if n.AgentID != "" {
			line += " agent=" + n.AgentID
		}
		if n.ServerID != "" || n.Tool != "" {
			line += fmt.Sprintf(" tool=%s.%s", n.ServerID, n.Tool)
		}
		if len(n.Sources) > 0 {
			line += " sources=" + strings.Join(n.Sources, ",")
		}
		if n.URL != "" {
			line += " url=" + n.URL
		}
		sb.WriteString(line + "\n")
	}
	if len(ws.Mindmap.Nodes) > maxNodes {
		sb.WriteString(fmt.Sprintf("- …其余 %d 个节点请调用 tm.list_nodes\n", len(ws.Mindmap.Nodes)-maxNodes))
	}
	sb.WriteString("\n## 可用工具\n")
	sb.WriteString("- tm.context(projectId?)：查看项目上下文与节点详情\n")
	sb.WriteString("- tm.list_nodes：列出当前节点\n")
	sb.WriteString("- tm.map_test：运行导图测试，返回 error/warning/info 与评分\n")
	sb.WriteString("- tm.map_snapshot / tm.map_snapshots：手动创建/查看快照\n")
	sb.WriteString("- tm.map_apply(ops, summary)：批量、原子地更新导图；自动保存变更前快照并同步文档节点行\n")
	sb.WriteString("- tm.map_rollback(snapshotId)：回滚到指定快照（回滚前自动备份当前状态）\n")
	sb.WriteString("\n## tm.map_apply 的 ops 写法（字段未传=保持原值；传空字符串可清空）\n")
	sb.WriteString("- 新增：{\"op\":\"add_node\",\"id\":\"可选\",\"ref\":\"可选别名\",\"parentId\":\"n1\",\"type\":\"context\",\"title\":\"...\",\"prompt\":\"...\",\"context\":\"...\",\"sources\":[\"doc\",\"n2\"],\"layer\":2,\"x\":0,\"y\":300}\n")
	sb.WriteString("- 更新：{\"op\":\"update_node\",\"id\":\"n15\",\"url\":\"https://example.com\",\"prompt\":\"...\",\"agentId\":\"...\",\"tools\":[\"tm.context\"],\"config\":{\"k\":\"v\"},\"sources\":[\"doc\"]}\n")
	sb.WriteString("- 移动：{\"op\":\"move_node\",\"id\":\"n7\",\"parentId\":\"n3\",\"layer\":3,\"x\":260,\"y\":420}\n")
	sb.WriteString("- 删除：{\"op\":\"delete_node\",\"id\":\"nX\"}（连同子树删除；不能删除根节点或 system 节点）\n")
	sb.WriteString("- 连线：{\"op\":\"connect_nodes\",\"from\":\"n3\",\"to\":\"n9\",\"label\":\"依赖\"}；断开：{\"op\":\"disconnect_nodes\",\"from\":\"n3\",\"to\":\"n9\"}\n")
	sb.WriteString("- 可用字段：parentId,type,title,prompt,status,layer,x,y,z,agentId,providerId,runtime,skill,context,url,fetchMode,serverId,tool,systemId,output,groupId,selected,tools,sources,options,args,config；type 可选 keypoint/prompt/context/fetch/agent/tool/run/config/collab/review/choice/output/module/system。\n")
	sb.WriteString("\n## 硬性规则\n")
	sb.WriteString("1. 只能通过 tm.map_apply 等工具修改导图，不要假设自己直接改了文件；tm.map_apply 会自动创建快照，失败时导图不会被修改。\n")
	sb.WriteString("2. 优先修复测试报告里的 error，再处理 warning；不要为了拿高分删掉项目核心节点，禁止删除根节点、n1 和 system 节点。\n")
	sb.WriteString("3. 结合项目定位补全节点的提示词、参考上下文（context/sources）、工具绑定（tools）和合理坐标，避免节点重叠与多层同坐标。\n")
	sb.WriteString("4. 改完后调用 tm.map_test 自检；若仍有 error 且无法在下一轮修好，调用 tm.map_rollback 回滚到优化前快照（优化前快照 ID 可通过 tm.map_snapshots 查看，名称为「自动优化前备份」）。\n")
	sb.WriteString("5. 最后用简洁中文总结：改了什么、测试结果如何、是否回滚。不要调用不存在的工具。\n")
	ins := strings.TrimSpace(instruction)
	if ins == "" {
		ins = "优化导图结构、节点类型与提示词，补全上下文/引用来源与工具绑定，修复测试报告中的错误和警告，并改善布局（避免重叠、层级合理）。"
	}
	sb.WriteString("\n## 本次用户要求\n" + ins + "\n")
	return sb.String()
}

// RunMapOptimize 执行一次“智能体自动优化导图”闭环。
func (s *Server) RunMapOptimize(ctx context.Context, ident Identity, pid string, req MapOptimizeRequest) (*MapOptimizeResult, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "自动优化导图"}
	}
	ws, ok := s.Store.SnapshotWorkspace(pid)
	if !ok {
		return nil, errors.New("项目不存在")
	}
	ps := s.Platform.Snapshot()
	agent, err := pickOptimizerAgent(ps, req.AgentID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(agent.ProviderID) == "" || !platformHasProvider(ps, agent.ProviderID) {
		return nil, fmt.Errorf("智能体「%s」未配置可用的模型提供商：请先在智能体工作台配置模型 API Key", agent.Name)
	}
	autoRollback := true
	if req.AutoRollback != nil {
		autoRollback = *req.AutoRollback
	}
	started := time.Now()
	preSnap, _, err := s.Store.CreateMapSnapshot(pid, ident, "自动优化前备份", "调用智能体「"+agent.Name+"」自动优化导图前自动保存", true)
	if err != nil {
		return nil, err
	}
	before, err := s.TestProjectMap(pid)
	if err != nil {
		return nil, err
	}
	by := ident.DisplayName
	if by == "" {
		by = ident.ID
	}
	// 自动优化流程必须拥有完整导图工具链，即使该智能体平时只允许部分工具。
	optAgent := ensureAgentTools(agent, []string{
		"tm.context", "tm.list_nodes", "tm.doc.read", "tm.fetch_url",
		"tm.map_test", "tm.map_snapshot", "tm.map_snapshots", "tm.map_apply", "tm.map_rollback",
	})
	optCtx := context.WithValue(ctx, optimizeRoundsKey, 10)
	prompt := buildOptimizePrompt(ws, before, req.Instruction)
	sessionID := "opt:" + pid + ":" + randID("o", 6)

	res := &MapOptimizeResult{
		AgentID: agent.ID, AgentName: agent.Name, AutoRollback: autoRollback,
		PreSnapshotID: preSnap.ID, Before: before, Rev: ws.Rev, MindmapVersion: ws.MindmapVersion, DocVersion: ws.DocVersion, NodeCount: len(ws.Mindmap.Nodes),
	}
	finish := func() *MapOptimizeResult {
		res.DurationMs = time.Since(started).Milliseconds()
		if cur, ok := s.Store.SnapshotWorkspace(pid); ok {
			res.Rev = cur.Rev
			res.MindmapVersion = cur.MindmapVersion
			res.DocVersion = cur.DocVersion
			res.NodeCount = len(cur.Mindmap.Nodes)
		}
		return res
	}

	agentRes, runErr := s.runAgentSpec(optCtx, ident, optAgent, sessionID, prompt, pid)
	if agentRes != nil {
		res.SessionID = agentRes.SessionID
		res.Reply = agentRes.Reply
		res.Steps = agentRes.Steps
	}
	curWS, _ := s.Store.SnapshotWorkspace(pid)
	changed := curWS != nil && !sameMindmap(ws.Mindmap, curWS.Mindmap)
	res.Changed = changed

	rollbackToPre := func(reason string) error {
		backup, _, _, e := s.Store.RollbackMapSnapshot(pid, preSnap.ID, ident, true)
		if e != nil {
			return e
		}
		res.BackupSnapshotID = backup.ID
		res.RolledBack = true
		if fin, e2 := s.TestProjectMap(pid); e2 == nil {
			res.Final = fin
		}
		s.Store.AppendOptimizeTimeline(pid, "自动优化未通过测试，已自动回滚："+reason)
		return nil
	}

	if runErr != nil {
		res.OK = false
		res.Error = "智能体执行失败：" + runErr.Error()
		if changed && autoRollback {
			if e := rollbackToPre(runErr.Error()); e == nil {
				res.Error += "；已自动回滚到优化前快照"
				res.Summary = "智能体执行异常，导图已自动回滚"
			} else {
				res.Error += "；自动回滚失败：" + e.Error()
				res.Summary = "智能体执行异常，自动回滚失败"
			}
		} else if changed {
			if after, e := s.TestProjectMap(pid); e == nil {
				res.After, res.Final = after, after
			}
			res.Summary = "智能体执行异常，导图已发生部分变更（未开启自动回滚）"
		} else {
			if after, e := s.TestProjectMap(pid); e == nil {
				res.After, res.Final = after, after
			}
			res.Summary = "智能体执行失败，导图未变更"
		}
		return finish(), nil
	}

	after, err := s.TestProjectMap(pid)
	if err != nil {
		return nil, err
	}
	res.After = after
	if !changed {
		res.OK = true
		res.Final = after
		res.Summary = "智能体已完成分析，导图未发生变更（评分 " + fmt.Sprintf("%d", after.Score) + "）"
		s.Store.AppendOptimizeTimeline(pid, "自动优化完成：智能体未修改导图（"+by+"）")
		return finish(), nil
	}
	if after.OK {
		res.OK = true
		res.Final = after
		res.Summary = fmt.Sprintf("自动优化通过测试：评分 %d → %d，节点 %d → %d", before.Score, after.Score, len(ws.Mindmap.Nodes), len(curWS.Mindmap.Nodes))
		s.Store.AppendOptimizeTimeline(pid, "智能体自动优化导图通过测试：评分 "+fmt.Sprintf("%d → %d", before.Score, after.Score))
		return finish(), nil
	}
	// 优化后测试仍有 error。
	if autoRollback {
		if e := rollbackToPre(after.Summary); e != nil {
			res.OK = false
			res.Error = "优化后测试未通过（" + after.Summary + "），自动回滚失败：" + e.Error()
			res.Final = after
			res.Summary = "优化未通过测试，自动回滚失败"
			return finish(), e
		}
		res.OK = false
		res.Error = "优化后测试未通过（" + after.Summary + "），已自动回滚到优化前快照"
		res.Summary = fmt.Sprintf("优化后仍有 %d 个错误，已自动回滚（当前评分 %d）", after.Errors, res.Final.Score)
		return finish(), nil
	}
	res.OK = false
	res.Final = after
	res.Error = "优化后测试未通过（" + after.Summary + "），且未开启自动回滚"
	res.Summary = fmt.Sprintf("优化后仍有 %d 个错误（未自动回滚）", after.Errors)
	s.Store.AppendOptimizeTimeline(pid, "自动优化后测试未通过（未开启自动回滚）")
	return finish(), nil
}
