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
	case "tarsmind_tools_catalog":
		return "", false
	default:
		return fail(errors.New("未知工具: " + name))
	}
}
