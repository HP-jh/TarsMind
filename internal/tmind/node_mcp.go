package tmind

// node_mcp.go —— TarsMind 自身 MCP Server 的节点/上下文/抓取工具实现。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

func prettyJSON(v interface{}) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Sprintf(`{"ok":false,"error":%q}`, err.Error())
	}
	return string(b)
}

func copyArgsWithout(args map[string]interface{}, keys ...string) map[string]interface{} {
	skip := map[string]bool{}
	for _, k := range keys {
		skip[k] = true
	}
	out := map[string]interface{}{}
	for k, v := range args {
		if !skip[k] {
			out[k] = v
		}
	}
	return out
}

// mcpNodeTool 处理 TarsMind MCP Server 中与导图节点/上下文/抓取相关的工具调用。
func (s *Server) mcpNodeTool(ctx context.Context, ident Identity, name string, args map[string]interface{}) (string, bool) {
	pid := argString(args, "projectId")
	fail := func(err error) (string, bool) {
		return prettyJSON(map[string]interface{}{"ok": false, "error": err.Error()}), true
	}
	switch name {
	case "tarsmind_node_types":
		return prettyJSON(map[string]interface{}{"ok": true, "types": NodeTypeCatalog()}), false
	case "tarsmind_tools_catalog":
		st := s.Platform.Snapshot()
		builtin := []map[string]interface{}{}
		for _, bt := range builtinToolDefs() {
			builtin = append(builtin, map[string]interface{}{"name": bt.Name, "description": bt.Description, "inputSchema": bt.Parameters})
		}
		servers := []map[string]interface{}{}
		for _, srv := range st.Servers {
			tools := []map[string]interface{}{}
			for _, t := range srv.Tools {
				tools = append(tools, map[string]interface{}{"name": t.Name, "rule": srv.ID + "." + t.Name, "altRule": srv.Name + "." + t.Name, "description": t.Description})
			}
			servers = append(servers, map[string]interface{}{"id": srv.ID, "name": srv.Name, "transport": srv.Transport, "status": srv.Status, "tools": tools})
		}
		agents := []map[string]interface{}{}
		for _, a := range st.Agents {
			agents = append(agents, map[string]interface{}{"id": a.ID, "name": a.Name, "role": a.Role, "allowedTools": a.AllowedTools, "canDelegate": a.CanDelegate})
		}
		return prettyJSON(map[string]interface{}{"ok": true, "builtin": builtin, "mcpServers": servers, "agents": agents}), false
	}
	if name == "tarsmind_fetch_url" {
		out, err := s.execBuiltinTool(ctx, ident, "", "tm.fetch_url", args)
		if err != nil {
			return fail(err)
		}
		return out, false
	}
	if pid == "" {
		return fail(errors.New("projectId 必填"))
	}
	switch name {
	case "tarsmind_nodes_list":
		ws, ok := s.Store.SnapshotWorkspace(pid)
		if !ok {
			return fail(errors.New("项目不存在: " + pid))
		}
		type row struct {
			ID      string   `json:"id"`
			Parent  string   `json:"parentId,omitempty"`
			Title   string   `json:"title"`
			Type    string   `json:"type"`
			Status  string   `json:"status"`
			Layer   int      `json:"layer"`
			AgentID string   `json:"agentId,omitempty"`
			Tools   []string `json:"tools,omitempty"`
			Context bool     `json:"hasContext,omitempty"`
			URL     string   `json:"url,omitempty"`
			Tool    string   `json:"tool,omitempty"`
			Prompt  string   `json:"prompt,omitempty"`
			Output  string   `json:"output,omitempty"`
		}
		rows := make([]row, 0, len(ws.Mindmap.Nodes))
		for _, n := range ws.Mindmap.Nodes {
			tool := n.Tool
			if tool == "" && n.ServerID != "" {
				tool = n.ServerID
			}
			rows = append(rows, row{n.ID, n.ParentID, n.Title, n.Type, n.Status, n.Layer, n.AgentID, n.Tools, strings.TrimSpace(n.Context) != "", n.URL, tool, snippetText(n.Prompt, 160), snippetText(n.Output, 240)})
		}
		return prettyJSON(map[string]interface{}{"ok": true, "projectId": pid, "count": len(rows), "nodes": rows}), false
	case "tarsmind_node_get":
		nid := argString(args, "nodeId")
		ws, ok := s.Store.SnapshotWorkspace(pid)
		if !ok {
			return fail(errors.New("项目不存在: " + pid))
		}
		n := findNodeByID(ws, nid)
		if n == nil {
			return fail(errors.New("节点不存在: " + nid))
		}
		return prettyJSON(map[string]interface{}{"ok": true, "node": n}), false
	case "tarsmind_node_create":
		var in Node
		raw, _ := json.Marshal(copyArgsWithout(args, "projectId"))
		_ = json.Unmarshal(raw, &in)
		n, err := s.Store.AddNode(pid, ident, in)
		if err != nil {
			return fail(err)
		}
		return prettyJSON(map[string]interface{}{"ok": true, "node": n}), false
	case "tarsmind_node_patch":
		nid := argString(args, "nodeId")
		if nid == "" {
			return fail(errors.New("nodeId 必填"))
		}
		var patchObj interface{}
		if p, ok := args["patch"]; ok {
			patchObj = p
		} else {
			patchObj = copyArgsWithout(args, "projectId", "nodeId")
		}
		raw, _ := json.Marshal(patchObj)
		var patch NodePatch
		if err := json.Unmarshal(raw, &patch); err != nil {
			return fail(errors.New("patch 解析失败: " + err.Error()))
		}
		n, err := s.Store.PatchNode(pid, nid, ident, patch)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return fail(errors.New("节点不存在: " + nid))
			}
			return fail(err)
		}
		return prettyJSON(map[string]interface{}{"ok": true, "node": n}), false
	case "tarsmind_node_run":
		nid := argString(args, "nodeId")
		if nid == "" {
			return fail(errors.New("nodeId 必填"))
		}
		runCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
		defer cancel()
		rec, simulated, err := s.runNodeReal(runCtx, ident, pid, nid)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return fail(errors.New("节点不存在: " + nid))
			}
			return fail(err)
		}
		ok := rec.Status != "failed"
		return prettyJSON(map[string]interface{}{"ok": ok, "run": rec, "simulated": simulated, "echoed": !simulated && ok, "error": rec.Error}), !ok
	case "tarsmind_context":
		out, err := s.execBuiltinTool(ctx, ident, pid, "tm.context", args)
		if err != nil {
			return fail(err)
		}
		return out, false
	case "tarsmind_map_test":
		rep, err := s.TestProjectMap(pid)
		if err != nil {
			return fail(err)
		}
		return prettyJSON(rep), !rep.OK
	case "tarsmind_map_snapshots":
		metas, err := s.Store.ListMapSnapshots(pid)
		if err != nil {
			return fail(err)
		}
		return prettyJSON(map[string]interface{}{"ok": true, "count": len(metas), "snapshots": metas}), false
	case "tarsmind_map_snapshot":
		snap, metas, err := s.Store.CreateMapSnapshot(pid, ident, argString(args, "name"), argString(args, "reason"), false)
		if err != nil {
			return fail(err)
		}
		return prettyJSON(map[string]interface{}{"ok": true, "snapshot": snap.Meta(), "snapshots": metas}), false
	case "tarsmind_map_rollback":
		snapID := argString(args, "snapshotId")
		if snapID == "" {
			return fail(errors.New("snapshotId 必填"))
		}
		restoreDoc := argBoolDefault(args, "restoreDoc", true)
		backup, restored, wsSnap, err := s.Store.RollbackMapSnapshot(pid, snapID, ident, restoreDoc)
		if err != nil {
			return fail(err)
		}
		nodeCount := 0
		if cur, ok := s.Store.SnapshotWorkspace(pid); ok {
			nodeCount = len(cur.Mindmap.Nodes)
		}
		return prettyJSON(map[string]interface{}{
			"ok": true, "rolledBackTo": restored.Meta(), "backupSnapshot": backup.Meta(),
			"rev": wsSnap["rev"], "mindmapVersion": wsSnap["mindmapVersion"], "docVersion": wsSnap["docVersion"], "nodeCount": nodeCount,
		}), false
	case "tarsmind_map_apply":
		rawOps, ok := args["ops"]
		if !ok || rawOps == nil {
			return fail(errors.New("ops 必填，且必须是非空数组"))
		}
		raw, err := json.Marshal(rawOps)
		if err != nil {
			return fail(errors.New("ops 无法序列化: " + err.Error()))
		}
		var ops []MapOp
		if err := json.Unmarshal(raw, &ops); err != nil {
			return fail(errors.New("ops 格式错误: " + err.Error()))
		}
		res, err := s.Store.ApplyMapOps(pid, ident, 0, ops, argString(args, "summary"), argString(args, "snapshotName"))
		if err != nil {
			return fail(err)
		}
		return prettyJSON(res), false
	case "tarsmind_map_optimize":
		optCtx, cancel := context.WithTimeout(ctx, 240*time.Second)
		defer cancel()
		req := MapOptimizeRequest{AgentID: argString(args, "agentId"), Instruction: argString(args, "instruction")}
		if v, ok := args["autoRollback"].(bool); ok {
			req.AutoRollback = &v
		}
		res, err := s.RunMapOptimize(optCtx, ident, pid, req)
		if err != nil {
			return fail(err)
		}
		return prettyJSON(res), !res.OK
	case "tarsmind_org_get":
		org, err := s.Store.GetOrg(pid)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return prettyJSON(map[string]interface{}{"ok": true, "org": nil, "note": "该项目还没有协作组织"}), false
			}
			return fail(err)
		}
		return prettyJSON(map[string]interface{}{"ok": true, "org": org}), false
	case "tarsmind_org_plan":
		var req OrgPlanRequest
		if err := decodeArgs(args, &req); err != nil {
			return fail(err)
		}
		planCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		org, err := s.RunOrgPlan(planCtx, ident, pid, req)
		if err != nil {
			return fail(err)
		}
		return prettyJSON(map[string]interface{}{"ok": true, "org": org}), false
	case "tarsmind_org_approve":
		org, err := s.ApproveOrg(ident, pid)
		if err != nil {
			return fail(err)
		}
		return prettyJSON(map[string]interface{}{"ok": true, "org": org}), false
	case "tarsmind_org_pause":
		org, err := s.PauseOrg(ident, pid)
		if err != nil {
			return fail(err)
		}
		return prettyJSON(map[string]interface{}{"ok": true, "org": org}), false
	case "tarsmind_org_resume":
		org, err := s.ResumeOrg(ident, pid)
		if err != nil {
			return fail(err)
		}
		return prettyJSON(map[string]interface{}{"ok": true, "org": org}), false
	case "tarsmind_org_cycle":
		var req OrgCycleRequest
		if err := decodeArgs(args, &req); err != nil {
			return fail(err)
		}
		cycleCtx, cancel := context.WithTimeout(ctx, 20*time.Minute)
		defer cancel()
		org, cycles, err := s.RunOrgCycles(cycleCtx, ident, pid, req)
		if err != nil {
			return fail(err)
		}
		var last *OrgCycle
		if len(cycles) > 0 {
			last = cycles[len(cycles)-1]
		}
		return prettyJSON(map[string]interface{}{"ok": true, "org": org, "cycle": last, "cycles": cycles}), false
	case "tarsmind_org_mode":
		mode := argString(args, "mode")
		if mode == "" {
			return fail(errors.New("mode 必填（co_ceo / human_ceo / ai_ceo / advisor）"))
		}
		var apply *bool
		if v, ok := args["applyDefaults"].(bool); ok {
			apply = &v
		}
		org, err := s.SetOrgMode(ident, pid, mode, apply)
		if err != nil {
			return fail(err)
		}
		return prettyJSON(map[string]interface{}{"ok": true, "org": org, "mode": orgModeSpec(orgModeOf(org))}), false
	case "tarsmind_kb_get":
		ws, ok := s.Store.SnapshotWorkspace(pid)
		if !ok {
			return fail(errors.New("项目不存在: " + pid))
		}
		return prettyJSON(map[string]interface{}{"ok": true, "kb": s.kbView(ws, pid)}), false
	case "tarsmind_kb_search":
		q := argString(args, "query")
		if q == "" {
			return fail(errors.New("query 必填"))
		}
		ws, ok := s.Store.SnapshotWorkspace(pid)
		if !ok {
			return fail(errors.New("项目不存在: " + pid))
		}
		res := s.kbSearch(ws, pid, q, argInt(args, "topK", 6))
		if len(res.Hits) > 20 {
			res.Hits = res.Hits[:20]
		}
		for i := range res.Hits {
			res.Hits[i].Text = snippetText(res.Hits[i].Text, 900)
		}
		return prettyJSON(map[string]interface{}{"ok": true, "query": res.Query, "enabled": res.Enabled, "stats": res.Stats, "hits": res.Hits, "tips": "可在结论中使用 [KB:来源名#序号] 标注引用"}), false
	case "tarsmind_kb_add":
		kind := argString(args, "kind")
		if kind == "" {
			kind = KBKindNote
		}
		src, err := s.kbAddSource(pid, ident, KBAddRequest{Kind: kind, Name: argString(args, "name"), Path: argString(args, "path"), Content: argString(args, "content")})
		if err != nil {
			return fail(err)
		}
		ws, _ := s.Store.SnapshotWorkspace(pid)
		return prettyJSON(map[string]interface{}{"ok": true, "source": map[string]interface{}{"id": src.ID, "kind": src.Kind, "name": src.Name, "path": src.Path, "docCount": src.DocCount, "chunkCount": len(src.Chunks), "bytes": src.Bytes}, "kb": s.kbView(ws, pid)}), false
	case "tarsmind_kb_reindex":
		view, err := s.kbReindex(pid, ident)
		if err != nil {
			return fail(err)
		}
		return prettyJSON(map[string]interface{}{"ok": true, "kb": view}), false
	case "tarsmind_org_replan":
		var req OrgReplanRequest
		if err := decodeArgs(args, &req); err != nil {
			return fail(err)
		}
		replanCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		org, summary, err := s.RunOrgReplan(replanCtx, ident, pid, req)
		if err != nil {
			return fail(err)
		}
		return prettyJSON(map[string]interface{}{"ok": true, "org": org, "summary": summary}), false
	case "tarsmind_org_directive":
		var req OrgDirectiveRequest
		if err := decodeArgs(args, &req); err != nil {
			return fail(err)
		}
		org, dir, err := s.AddOrgDirective(ident, pid, req.Text)
		if err != nil {
			return fail(err)
		}
		return prettyJSON(map[string]interface{}{"ok": true, "org": org, "directive": dir}), false
	case "tarsmind_org_decide":
		did := argString(args, "decisionId")
		if did == "" {
			did = argString(args, "taskId")
		}
		if did == "" {
			return fail(errors.New("decisionId 或 taskId 必填"))
		}
		var req OrgDecisionRequest
		if err := decodeArgs(args, &req); err != nil {
			return fail(err)
		}
		org, dec, err := s.ResolveOrgDecision(ident, pid, did, req)
		if err != nil {
			return fail(err)
		}
		return prettyJSON(map[string]interface{}{"ok": true, "org": org, "decision": dec}), false
	case "tarsmind_org_task_update":
		tid := argString(args, "taskId")
		if tid == "" {
			return fail(errors.New("taskId 必填"))
		}
		rawPatch, ok := args["patch"]
		if !ok || rawPatch == nil {
			return fail(errors.New("patch 必填"))
		}
		var patch OrgTaskPatch
		if err := decodeArgs(rawPatch, &patch); err != nil {
			return fail(errors.New("patch 格式错误: " + err.Error()))
		}
		org, task, err := s.PatchOrgTask(ident, pid, tid, patch)
		if err != nil {
			return fail(err)
		}
		return prettyJSON(map[string]interface{}{"ok": true, "org": org, "task": task}), false
	case "tarsmind_tools_catalog":
		return "", false
	default:
		return fail(errors.New("未知工具: " + name))
	}
}

func decodeArgs(v interface{}, out interface{}) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}
