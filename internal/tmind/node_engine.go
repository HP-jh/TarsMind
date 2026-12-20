package tmind

// node_engine.go —— v0.4.0 导图节点富化执行引擎：
// 智能体回显（running → done/failed + 输出/步骤/时间轴/群通知）、URL 抓取、
// 参考上下文构建、MCP/内置工具调用，以及节点绑定的 tm.* 内置工具。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	stdhtml "html"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

// ---------- URL 抓取 ----------

var (
	reHTMLDrop = regexp.MustCompile(`(?is)<(script|style|noscript|svg|template)[^>]*>.*?</(script|style|noscript|svg|template)>`)
	reHTMLTag  = regexp.MustCompile(`(?s)<[^>]+>`)
	reSpaces   = regexp.MustCompile(`[ \t\r\f\v]+`)
)

var safeFetchClient = &http.Client{
	Timeout: 15 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("重定向次数过多")
		}
		_, err := validateFetchURL(req.URL.String())
		return err
	},
}

func validateFetchURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("抓取地址不能为空")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("URL 解析失败: " + err.Error())
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("只支持 http/https URL")
	}
	if u.Hostname() == "" {
		return nil, errors.New("URL 缺少主机名")
	}
	switch u.Hostname() {
	case "169.254.169.254", "metadata.google.internal", "metadata.azure.com":
		return nil, errors.New("拒绝抓取云元数据地址")
	}
	return u, nil
}

func htmlToText(s string) string {
	s = reHTMLDrop.ReplaceAllString(s, " ")
	// 保留段落/换行边界，块级标签替换为换行。
	for _, tag := range []string{"</p>", "</div>", "</li>", "</h1>", "</h2>", "</h3>", "</h4>", "<br>", "<br/>", "<br />", "</tr>", "</section>", "</article>"} {
		s = regexp.MustCompile(`(?i)`+regexp.QuoteMeta(tag)).ReplaceAllString(s, "\n")
	}
	s = reHTMLTag.ReplaceAllString(s, " ")
	s = stdhtml.UnescapeString(s)
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		ln = strings.TrimSpace(reSpaces.ReplaceAllString(ln, " "))
		if ln != "" {
			out = append(out, ln)
		}
	}
	return strings.Join(out, "\n")
}

// fetchURLText 抓取 URL 并返回文本（默认把 HTML 清洗为可读正文），限制体积与长度。
func fetchURLText(ctx context.Context, rawURL, mode string) (string, error) {
	u, err := validateFetchURL(rawURL)
	if err != nil {
		return "", err
	}
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(runCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "TarsMind/"+Version+" (node-fetch)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/json,text/plain;q=0.9,*/*;q=0.5")
	resp, err := safeFetchClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	const maxBody = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return "", err
	}
	truncated := false
	if len(body) > maxBody {
		body = body[:maxBody]
		truncated = true
	}
	text := string(body)
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if mode != "raw" && (strings.Contains(ct, "html") || strings.Contains(strings.ToLower(text[:minInt(len(text), 512)]), "<html")) {
		text = htmlToText(text)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		text = "（页面没有可读正文）"
	}
	if truncated {
		text += "\n…[响应超过 1MiB，已截断]"
	}
	return truncateRunes(text, 12000), nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ---------- 内置 tm.* 工具 ----------

type builtinToolDef struct {
	Name        string
	Description string
	Parameters  map[string]interface{}
}

func builtinToolDefs() []builtinToolDef {
	obj := func(props map[string]interface{}, req ...string) map[string]interface{} {
		p := map[string]interface{}{"type": "object", "properties": props}
		if len(req) > 0 {
			p["required"] = req
		}
		return p
	}
	str := func(desc string) map[string]interface{} {
		return map[string]interface{}{"type": "string", "description": desc}
	}
	return []builtinToolDef{
		{"tm.context", "构建当前项目/节点可用的参考上下文：项目文档、节点提示词与输出、引用来源（节点/文档/URL）。", obj(map[string]interface{}{
			"nodeId": str("可选：聚焦某个节点 ID"), "limit": map[string]interface{}{"type": "number", "description": "最大字符数，默认 8000"},
		})},
		{"tm.list_nodes", "列出当前导图的所有节点（ID/类型/状态/标题/智能体/工具），用于了解编排全貌。", obj(map[string]interface{}{})},
		{"tm.doc.read", "读取当前项目文档（Markdown）内容。", obj(map[string]interface{}{
			"limit": map[string]interface{}{"type": "number", "description": "最大字符数，默认 4000"},
		})},
		{"tm.fetch_url", "抓取一个 http/https URL 的正文（HTML 自动清洗为纯文本）。", obj(map[string]interface{}{
			"url": str("要抓取的 URL"), "raw": map[string]interface{}{"type": "boolean", "description": "true 时返回原始响应文本"},
		}, "url")},
		{"tm.map_test", "测试当前思维导图：检查结构、父子环、智能体/工具绑定、抓取 URL、引用来源、布局重叠等，返回评分与问题列表（error/warning/info）。", obj(map[string]interface{}{})},
		{"tm.map_snapshots", "列出当前项目的导图快照（最新在前），用于回滚前查看可用快照 ID。", obj(map[string]interface{}{})},
		{"tm.map_snapshot", "手动创建当前导图（含文档节点行）的快照，之后可回滚到此状态。", obj(map[string]interface{}{
			"name": str("快照名称"), "reason": str("创建原因"),
		})},
		{"tm.map_rollback", "回滚导图到指定快照；回滚前会自动备份当前状态，可指定是否同时恢复文档。", obj(map[string]interface{}{
			"snapshotId": str("目标快照 ID（可用 tm.map_snapshots 查看）"),
			"restoreDoc": map[string]interface{}{"type": "boolean", "description": "是否同时恢复文档节点行，默认 true"},
		}, "snapshotId")},
		{"tm.kb_search", "检索项目知识库（项目文档 / 思维导图 / 共享产物 / 已添加的笔记、本地文件与目录），返回带来源与 [KB:来源名#序号] 引用标签的命中片段。", obj(map[string]interface{}{
			"query": str("检索问题或关键词"), "topK": map[string]interface{}{"type": "number", "description": "最多返回条数，默认 6，最大 20"},
		}, "query")},
		{"tm.org_context", "读取当前项目协作组织（Agential OKR）的上下文：目标、部门、OKR 进度、任务、依赖交接、人工决策与指令、共享产物清单。可传 taskId 聚焦某个任务。", obj(map[string]interface{}{
			"taskId": str("可选：聚焦某个任务 ID（不传时优先使用当前 Worker 任务）"),
		})},
		{"tm.shared_list", "列出协作组织共享文件系统中的产物（可被跨部门 Worker 读取/交接）。", obj(map[string]interface{}{
			"prefix": str("可选：按路径前缀过滤"), "limit": map[string]interface{}{"type": "number", "description": "最多返回条数，默认 50"},
		})},
		{"tm.shared_read", "读取协作组织共享文件系统中的文件内容（路径相对于共享根目录）。", obj(map[string]interface{}{
			"path": str("共享文件相对路径，例如 departments/d-xxx/tasks/t-xxx.md"), "limit": map[string]interface{}{"type": "number", "description": "最大字符数，默认 6000"},
		}, "path")},
		{"tm.shared_write", "把文本写入协作组织共享文件系统并登记为可验证产物；会自动关联当前任务/部门。", obj(map[string]interface{}{
			"path": str("共享文件相对路径（建议从 departments/<部门id>/tasks/ 开始）"), "content": str("完整文件内容"), "summary": str("可选：产物摘要"),
			"taskId": str("可选：关联任务 ID（Worker 执行时自动带入当前任务）"),
		}, "path", "content")},
		{"tm.map_apply", "批量、原子地更新导图。ops 数组中每条 op 是一个编辑动作：add_node（可带 ref 别名、parentId、type、title、prompt、context、sources、tools、x、y 等）、update_node/move_node（id + 要修改的字段）、delete_node（id，连同子树删除）、connect_nodes/disconnect_nodes（from、to、label）、update_meta（name/positioning）。未传字段保持原值。提交前自动创建变更前快照并完整校验，任何一步失败都不会修改导图；成功后自动同步文档节点行、写时间轴和群通知。", obj(map[string]interface{}{
			"ops":          map[string]interface{}{"type": "array", "description": "导图操作数组，例如 [{\"op\":\"add_node\",\"parentId\":\"n1\",\"type\":\"context\",\"title\":\"参考上下文\",\"sources\":[\"doc\",\"n2\"]},{\"op\":\"update_node\",\"id\":\"n15\",\"url\":\"https://example.com\"}]", "items": map[string]interface{}{"type": "object"}},
			"summary":      str("本次变更的简短说明"),
			"snapshotName": str("可选：变更前快照的名称"),
		}, "ops")},
	}
}

func argBoolDefault(args map[string]interface{}, key string, def bool) bool {
	if args == nil {
		return def
	}
	v, ok := args[key].(bool)
	if !ok {
		return def
	}
	return v
}

func mustJSONString(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("{\"error\":%q}", err.Error())
	}
	return string(b)
}

func builtinToolAllowed(a PlatformAgent, name string) bool {
	for _, rule := range a.AllowedTools {
		rule = strings.TrimSpace(rule)
		switch rule {
		case "*", "builtin", "tm.*", name, strings.TrimPrefix(name, "tm."):
			return true
		}
	}
	return false
}

func argString(args map[string]interface{}, key string) string {
	if args == nil {
		return ""
	}
	if v, ok := args[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func argInt(args map[string]interface{}, key string, def int) int {
	if args == nil {
		return def
	}
	switch v := args[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return int(i)
		}
	}
	return def
}

func argBool(args map[string]interface{}, key string) bool {
	if args == nil {
		return false
	}
	v, _ := args[key].(bool)
	return v
}

func findNodeByID(ws *Workspace, id string) *Node {
	if ws == nil {
		return nil
	}
	for i := range ws.Mindmap.Nodes {
		if ws.Mindmap.Nodes[i].ID == id {
			return &ws.Mindmap.Nodes[i]
		}
	}
	return nil
}

func nodeTypeLabel(t string) string {
	for _, meta := range NodeTypeCatalog() {
		if meta.ID == t {
			return meta.Label
		}
	}
	return t
}

// buildNodeContextText 汇总节点参考上下文：提示词/背景、引用来源（节点、doc、URL）与输出。
func buildNodeContextText(ctx context.Context, ws *Workspace, n *Node, includePrompt bool) string {
	var b strings.Builder
	if n != nil {
		fmt.Fprintf(&b, "【节点】%s（%s，L%d，状态 %s）\n", n.Title, nodeTypeLabel(n.Type), n.Layer, n.Status)
		if includePrompt && strings.TrimSpace(n.Prompt) != "" {
			b.WriteString("【任务说明】\n" + strings.TrimSpace(n.Prompt) + "\n")
		}
		if strings.TrimSpace(n.Context) != "" {
			b.WriteString("【参考上下文】\n" + strings.TrimSpace(n.Context) + "\n")
		}
		if strings.TrimSpace(n.Output) != "" {
			b.WriteString("【当前输出】\n" + truncateRunes(strings.TrimSpace(n.Output), 2000) + "\n")
		}
	}
	sources := []string{}
	if n != nil {
		sources = append(sources, n.Sources...)
	} else {
		sources = append(sources, "doc")
	}
	seen := map[string]bool{}
	for _, raw := range sources {
		src := strings.TrimSpace(raw)
		if src == "" || seen[src] {
			continue
		}
		seen[src] = true
		switch {
		case src == "doc" || src == "document":
			if ws != nil && strings.TrimSpace(ws.Doc) != "" {
				b.WriteString("【项目文档】\n" + truncateRunes(ws.Doc, 3500) + "\n")
			}
		case strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://"):
			text, err := fetchURLText(ctx, src, "text")
			if err != nil {
				fmt.Fprintf(&b, "【来源 %s】抓取失败：%v\n", src, err)
			} else {
				fmt.Fprintf(&b, "【来源 %s】\n%s\n", src, truncateRunes(text, 1800))
			}
		default:
			if ws == nil {
				continue
			}
			if ref := findNodeByID(ws, src); ref != nil {
				fmt.Fprintf(&b, "【引用节点 %s · %s（%s）】\n", ref.ID, ref.Title, ref.Status)
				if strings.TrimSpace(ref.Prompt) != "" {
					b.WriteString("任务：" + truncateRunes(strings.TrimSpace(ref.Prompt), 800) + "\n")
				}
				if strings.TrimSpace(ref.Output) != "" {
					b.WriteString("输出：" + truncateRunes(strings.TrimSpace(ref.Output), 1500) + "\n")
				} else if strings.TrimSpace(ref.Context) != "" {
					b.WriteString("上下文：" + truncateRunes(strings.TrimSpace(ref.Context), 800) + "\n")
				}
			} else {
				fmt.Fprintf(&b, "【来源 %s】未找到对应节点（支持 doc、节点 ID 或 http(s) URL）\n", src)
			}
		}
	}
	return truncateRunes(strings.TrimSpace(b.String()), 14000)
}

// composeNodePrompt 为节点绑定的智能体构造完整任务说明。
func composeNodePrompt(ctx context.Context, ws *Workspace, n *Node) string {
	var b strings.Builder
	fmt.Fprintf(&b, "你是 TarsMind 导图节点「%s」（%s）的执行智能体。请根据任务说明与参考上下文完成工作，输出可直接回显到节点的结果。\n\n", n.Title, nodeTypeLabel(n.Type))
	if strings.TrimSpace(n.Prompt) != "" {
		b.WriteString("【任务说明】\n" + strings.TrimSpace(n.Prompt) + "\n\n")
	} else {
		b.WriteString("【任务说明】\n请围绕该节点主题给出清晰、可执行的输出。\n\n")
	}
	ctxText := buildNodeContextText(ctx, ws, n, true)
	if strings.TrimSpace(ctxText) != "" {
		b.WriteString("【上下文与引用】\n" + ctxText + "\n")
	}
	if len(n.Tools) > 0 {
		b.WriteString("\n【本节点允许的工具】\n" + strings.Join(n.Tools, "、") + "\n")
	}
	return truncateRunes(strings.TrimSpace(b.String()), 16000)
}

// execBuiltinTool 执行 tm.* 内置工具（同时供节点智能体与 MCP 入口使用）。
func (s *Server) execBuiltinTool(ctx context.Context, ident Identity, projectID, name string, args map[string]interface{}) (string, error) {
	pid := argString(args, "projectId")
	if pid == "" {
		pid = projectID
	}
	switch name {
	case "tm.fetch_url":
		u := argString(args, "url")
		if u == "" {
			return "", errors.New("url 必填")
		}
		mode := "text"
		if argBool(args, "raw") {
			mode = "raw"
		}
		out, err := fetchURLText(ctx, u, mode)
		if err != nil {
			return "", err
		}
		return truncateRunes(out, 8000), nil
	}
	if pid == "" {
		return "", errors.New("该内置工具需要 projectId（或绑定到项目的节点执行）")
	}
	ws, ok := s.Store.SnapshotWorkspace(pid)
	if !ok {
		return "", errors.New("项目不存在: " + pid)
	}
	switch name {
	case "tm.context":
		limit := argInt(args, "limit", 8000)
		if limit <= 0 || limit > 14000 {
			limit = 8000
		}
		nodeID := argString(args, "nodeId")
		if nodeID != "" {
			n := findNodeByID(ws, nodeID)
			if n == nil {
				return "", errors.New("节点不存在: " + nodeID)
			}
			return truncateRunes(buildNodeContextText(ctx, ws, n, true), limit), nil
		}
		return truncateRunes(buildProjectContextText(ws), limit), nil
	case "tm.list_nodes":
		type row struct {
			ID      string   `json:"id"`
			Title   string   `json:"title"`
			Type    string   `json:"type"`
			Status  string   `json:"status"`
			Layer   int      `json:"layer"`
			AgentID string   `json:"agentId,omitempty"`
			Tools   []string `json:"tools,omitempty"`
			Prompt  string   `json:"prompt,omitempty"`
		}
		rows := make([]row, 0, len(ws.Mindmap.Nodes))
		for _, n := range ws.Mindmap.Nodes {
			rows = append(rows, row{n.ID, n.Title, n.Type, n.Status, n.Layer, n.AgentID, n.Tools, snippetText(n.Prompt, 80)})
		}
		b, _ := json.Marshal(rows)
		return string(b), nil
	case "tm.doc.read":
		limit := argInt(args, "limit", 4000)
		if limit <= 0 || limit > 12000 {
			limit = 4000
		}
		return truncateRunes(ws.Doc, limit), nil
	case "tm.map_test":
		rep, err := s.TestProjectMap(pid)
		if err != nil {
			return "", err
		}
		return mustJSONString(rep), nil
	case "tm.map_snapshots":
		metas, err := s.Store.ListMapSnapshots(pid)
		if err != nil {
			return "", err
		}
		return mustJSONString(map[string]interface{}{"ok": true, "snapshots": metas, "count": len(metas)}), nil
	case "tm.map_snapshot":
		name := argString(args, "name")
		reason := argString(args, "reason")
		snap, metas, err := s.Store.CreateMapSnapshot(pid, ident, name, reason, false)
		if err != nil {
			return "", err
		}
		return mustJSONString(map[string]interface{}{"ok": true, "snapshot": snap.Meta(), "snapshots": metas}), nil
	case "tm.map_rollback":
		snapID := argString(args, "snapshotId")
		if snapID == "" {
			return "", errors.New("snapshotId 必填")
		}
		restoreDoc := argBoolDefault(args, "restoreDoc", true)
		backup, restored, wsSnap, err := s.Store.RollbackMapSnapshot(pid, snapID, ident, restoreDoc)
		if err != nil {
			return "", err
		}
		nodeCount := 0
		if cur, ok := s.Store.SnapshotWorkspace(pid); ok {
			nodeCount = len(cur.Mindmap.Nodes)
		}
		return mustJSONString(map[string]interface{}{
			"ok": true, "rolledBackTo": restored.Meta(), "backupSnapshot": backup.Meta(),
			"rev": wsSnap["rev"], "mindmapVersion": wsSnap["mindmapVersion"], "docVersion": wsSnap["docVersion"],
			"nodeCount": nodeCount,
		}), nil
	case "tm.map_apply":
		rawOps, ok := args["ops"]
		if !ok || rawOps == nil {
			return "", errors.New("ops 必填，且必须是非空数组")
		}
		b, err := json.Marshal(rawOps)
		if err != nil {
			return "", errors.New("ops 参数无法序列化: " + err.Error())
		}
		var ops []MapOp
		if err := json.Unmarshal(b, &ops); err != nil {
			return "", errors.New("ops 参数格式错误（应为操作对象数组）: " + err.Error())
		}
		if len(ops) == 0 {
			return "", errors.New("ops 不能为空数组")
		}
		res, err := s.Store.ApplyMapOps(pid, ident, 0, ops, argString(args, "summary"), argString(args, "snapshotName"))
		if err != nil {
			return "", err
		}
		return mustJSONString(res), nil
	case "tm.kb_search":
		q := strings.TrimSpace(argString(args, "query"))
		if q == "" {
			return "", errors.New("query 必填")
		}
		topK := argInt(args, "topK", 6)
		return s.kbToolSearchJSON(ws, pid, q, topK), nil
	case "tm.org_context":
		if ws.Org == nil {
			return "", errors.New("当前项目还没有协作组织：请先在协作组织页面规划目标")
		}
		taskID := argString(args, "taskId")
		if taskID == "" {
			if v, ok := ctx.Value(orgTaskCtxKey{}).(string); ok {
				taskID = v
			}
		}
		return mustJSONString(buildOrgToolContext(ws.Org, taskID)), nil
	case "tm.shared_list":
		if ws.Org == nil {
			return mustJSONString(map[string]interface{}{"artifacts": []OrgArtifact{}}), nil
		}
		prefix := argString(args, "prefix")
		limit := argInt(args, "limit", 50)
		if limit <= 0 || limit > 200 {
			limit = 50
		}
		list := make([]OrgArtifact, 0, len(ws.Org.Artifacts))
		for i := len(ws.Org.Artifacts) - 1; i >= 0 && len(list) < limit; i-- {
			a := ws.Org.Artifacts[i]
			if prefix == "" || strings.HasPrefix(a.Path, prefix) {
				list = append(list, a)
			}
		}
		return mustJSONString(map[string]interface{}{"sharedRootHint": "<data>/shared/" + pid + "/", "count": len(list), "artifacts": list}), nil
	case "tm.shared_read":
		if ws.Org == nil {
			return "", errors.New("当前项目还没有协作组织共享文件")
		}
		rel := argString(args, "path")
		if rel == "" {
			return "", errors.New("path 必填")
		}
		limit := argInt(args, "limit", 6000)
		text, err := s.Store.ReadSharedFile(pid, rel, limit)
		if err != nil {
			return "", fmt.Errorf("读取共享文件失败: %w", err)
		}
		return text, nil
	case "tm.shared_write":
		if ws.Org == nil {
			return "", errors.New("当前项目还没有协作组织，无法写入共享文件")
		}
		rel := argString(args, "path")
		content, _ := args["content"].(string)
		if rel == "" {
			return "", errors.New("path 必填")
		}
		if len(content) > OrgMaxArtifactLen {
			return "", fmt.Errorf("content 过大（%d 字节），单文件上限 %d 字节", len(content), OrgMaxArtifactLen)
		}
		taskID := argString(args, "taskId")
		if taskID == "" {
			if v, ok := ctx.Value(orgTaskCtxKey{}).(string); ok {
				taskID = v
			}
		}
		summary := argString(args, "summary")
		art, err := s.Store.WriteSharedArtifact(pid, ident, taskID, rel, content, summary, "")
		if err != nil {
			return "", err
		}
		return mustJSONString(map[string]interface{}{"ok": true, "artifact": art}), nil
	default:
		return "", errors.New("未知内置工具: " + name)
	}
}

// buildOrgToolContext 为 tm.org_context 生成紧凑但完整的组织上下文（控制体积，避免挤占模型上下文窗口）。
func buildOrgToolContext(o *OrgState, taskID string) map[string]interface{} {
	type taskBrief struct {
		ID           string   `json:"id"`
		Title        string   `json:"title"`
		Status       string   `json:"status"`
		DepartmentID string   `json:"departmentId"`
		Assignee     string   `json:"assigneeAgentId"`
		Reviewer     string   `json:"reviewerAgentId"`
		DependsOn    []string `json:"dependsOn,omitempty"`
		Priority     int      `json:"priority"`
		HumanGate    bool     `json:"humanGate,omitempty"`
		ReviewStatus string   `json:"reviewStatus,omitempty"`
		ReviewNote   string   `json:"reviewNote,omitempty"`
		DecisionNote string   `json:"decisionNote,omitempty"`
		Error        string   `json:"error,omitempty"`
		Result       string   `json:"result,omitempty"`
		ArtifactIDs  []string `json:"artifactIds,omitempty"`
	}
	out := map[string]interface{}{
		"goal": o.Goal, "charter": o.Charter, "phase": o.Phase, "cycleCount": o.CycleCount,
		"ceoAgentId": o.CeoAgentID, "departments": o.Departments, "objectives": o.Objectives,
	}
	var directives []map[string]interface{}
	for i := len(o.Directives) - 1; i >= 0 && len(directives) < 8; i-- {
		d := o.Directives[i]
		if !d.Consumed {
			directives = append(directives, map[string]interface{}{"id": d.ID, "text": d.Text, "by": d.By, "at": d.At})
		}
	}
	out["pendingDirectives"] = directives
	// 任务列表做紧凑化，只保留关键字段。
	briefs := make([]taskBrief, 0, len(o.Tasks))
	for _, t := range o.Tasks {
		if len([]rune(t.Result)) > 600 {
			t.Result = orgSnippet(t.Result, 600)
		}
		briefs = append(briefs, taskBrief{ID: t.ID, Title: t.Title, Status: t.Status, DepartmentID: t.DepartmentID, Assignee: t.AssigneeAgentID, Reviewer: t.ReviewerAgentID, DependsOn: t.DependsOn, Priority: t.Priority, HumanGate: t.HumanGate, ReviewStatus: t.ReviewStatus, ReviewNote: orgSnippet(t.ReviewNote, 300), DecisionNote: orgSnippet(t.DecisionNote, 300), Error: orgSnippet(t.Error, 300), Result: t.Result, ArtifactIDs: t.ArtifactIDs})
	}
	out["tasks"] = briefs
	if taskID != "" {
		if t := orgFindTask(o, taskID); t != nil {
			out["currentTask"] = t
			out["currentObjective"] = orgFindObjective(o, t.ObjectiveID)
			out["currentDepartment"] = orgFindDept(o, t.DepartmentID)
			var deps []taskBrief
			for _, d := range briefs {
				for _, dep := range t.DependsOn {
					if d.ID == dep {
						deps = append(deps, d)
					}
				}
			}
			out["dependencies"] = deps
			var decs []OrgDecision
			for _, d := range o.Decisions {
				if d.TaskID == t.ID {
					decs = append(decs, d)
				}
			}
			out["decisions"] = decs
		}
	}
	arts := o.Artifacts
	if len(arts) > 30 {
		arts = arts[len(arts)-30:]
	}
	out["artifacts"] = arts
	return out
}

func buildProjectContextText(ws *Workspace) string {
	var b strings.Builder
	fmt.Fprintf(&b, "【项目】%s\n%s\n\n", ws.Name, ws.Positioning)
	if strings.TrimSpace(ws.Doc) != "" {
		b.WriteString("【项目文档】\n" + truncateRunes(ws.Doc, 3500) + "\n\n")
	}
	b.WriteString("【导图节点】\n")
	for _, n := range ws.Mindmap.Nodes {
		fmt.Fprintf(&b, "- %s「%s」[%s/%s/L%d]", n.ID, n.Title, nodeTypeLabel(n.Type), n.Status, n.Layer)
		if n.AgentID != "" {
			b.WriteString(" agent=" + n.AgentID)
		}
		if len(n.Tools) > 0 {
			b.WriteString(" tools=" + strings.Join(n.Tools, ","))
		}
		if s := snippetText(n.Output, 220); s != "" {
			b.WriteString(" 输出=" + s)
		}
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}

// SnapshotWorkspace 返回工作区的深拷贝快照，避免执行引擎在无锁状态下读取可变指针。
func (s *Store) SnapshotWorkspace(id string) (*Workspace, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return nil, false
	}
	b, err := json.Marshal(w)
	if err != nil {
		return nil, false
	}
	var out Workspace
	if json.Unmarshal(b, &out) != nil {
		return nil, false
	}
	return &out, true
}

// ---------- 节点执行 ----------

// resolveNodeAgent 定位节点要使用的平台智能体：显式 agentId 优先；否则按 skill/标题唯一匹配。
func (s *Server) resolveNodeAgent(n *Node) (PlatformAgent, bool, error) {
	if strings.TrimSpace(n.AgentID) != "" {
		a, ok := s.Platform.getAgent(n.AgentID)
		if !ok {
			return PlatformAgent{}, false, errors.New("节点绑定的智能体不存在: " + n.AgentID)
		}
		return a, true, nil
	}
	st := s.Platform.Snapshot()
	var matches []PlatformAgent
	if strings.TrimSpace(n.Skill) != "" {
		for _, a := range st.Agents {
			if a.ID == n.Skill || a.Role == n.Skill {
				matches = append(matches, a)
			}
		}
	}
	if len(matches) == 0 && strings.TrimSpace(n.Title) != "" {
		for _, a := range st.Agents {
			if a.Name == n.Title {
				matches = append(matches, a)
			}
		}
	}
	if len(matches) == 1 {
		return matches[0], true, nil
	}
	return PlatformAgent{}, false, nil
}

// runNodeReal 是节点“运行”的总入口：按类型分派到智能体/抓取/上下文/工具执行；
// 对未绑定平台的普通节点回退为原有的本地模拟记录（不伪造智能体输出）。
func (s *Server) runNodeReal(ctx context.Context, ident Identity, pid, nid string) (*RunRecord, bool, error) {
	ws, ok := s.Store.SnapshotWorkspace(pid)
	if !ok {
		return nil, false, errors.New("项目不存在")
	}
	node := findNodeByID(ws, nid)
	if node == nil {
		return nil, false, os.ErrNotExist
	}
	switch node.Type {
	case "fetch":
		rec, err := s.runFetchNode(ctx, ident, pid, node)
		return rec, false, err
	case "context":
		rec, err := s.runContextNode(ctx, ident, pid, ws, node)
		return rec, false, err
	case "tool":
		rec, err := s.runToolNode(ctx, ident, pid, node)
		return rec, false, err
	case "agent", "run":
		a, found, err := s.resolveNodeAgent(node)
		if err != nil {
			return nil, false, err
		}
		if !found {
			return nil, false, errors.New("节点未绑定平台智能体：请在节点检查器选择智能体，或先在智能体工作台创建并设置名称/角色")
		}
		rec, err := s.runAgentNode(ctx, ident, pid, ws, node, a)
		return rec, false, err
	case "prompt":
		a, found, err := s.resolveNodeAgent(node)
		if err != nil {
			return nil, false, err
		}
		if found {
			rec, err := s.runAgentNode(ctx, ident, pid, ws, node, a)
			return rec, false, err
		}
	}
	rec, err := s.Store.RunNode(pid, nid, ident)
	if err != nil {
		return nil, false, err
	}
	return rec, rec.Status == "simulated", nil
}

func (s *Server) runAgentNode(ctx context.Context, ident Identity, pid string, ws *Workspace, n *Node, a PlatformAgent) (*RunRecord, error) {
	if n.ProviderID != "" {
		a.ProviderID = n.ProviderID
	}
	// 节点上显式指定的工具白名单覆盖平台智能体默认值（空=沿用智能体配置）。
	if len(n.Tools) > 0 {
		a.AllowedTools = copyStringSlice(n.Tools)
	}
	sessionID := fmt.Sprintf("node:%s:%s", pid, n.ID)
	rec := RunRecord{ID: randID("r", 5), NodeID: n.ID, AgentID: a.ID, SessionID: sessionID, Tools: copyStringSlice(a.AllowedTools)}
	_, _, err := s.Store.BeginNodeRun(pid, n.ID, ident, rec)
	if err != nil {
		return nil, err
	}
	prompt := composeNodePrompt(ctx, ws, n)
	res, err := s.runAgentSpec(ctx, ident, a, sessionID, prompt, pid)
	if err != nil {
		done, _, _ := s.Store.FinishNodeRun(pid, n.ID, rec.ID, "failed", "", nil, err.Error())
		if done != nil {
			return done, nil
		}
		return &RunRecord{ID: rec.ID, NodeID: n.ID, Status: "failed", Output: "", Error: err.Error(), AgentID: a.ID}, nil
	}
	done, _, err := s.Store.FinishNodeRun(pid, n.ID, rec.ID, "done", res.Reply, res.Steps, "")
	if err != nil {
		return nil, err
	}
	return done, nil
}

func (s *Server) runFetchNode(ctx context.Context, ident Identity, pid string, n *Node) (*RunRecord, error) {
	if _, err := validateFetchURL(n.URL); err != nil {
		return nil, fmt.Errorf("fetch 节点配置错误: %w", err)
	}
	rec := RunRecord{ID: randID("r", 5), NodeID: n.ID, Tool: "fetch:" + n.URL}
	if _, _, err := s.Store.BeginNodeRun(pid, n.ID, ident, rec); err != nil {
		return nil, err
	}
	out, err := fetchURLText(ctx, n.URL, n.FetchMode)
	if err != nil {
		done, _, _ := s.Store.FinishNodeRun(pid, n.ID, rec.ID, "failed", "", nil, "抓取失败: "+err.Error())
		if done != nil {
			return done, nil
		}
		return &RunRecord{ID: rec.ID, NodeID: n.ID, Status: "failed", Error: err.Error()}, nil
	}
	done, _, err := s.Store.FinishNodeRun(pid, n.ID, rec.ID, "done", out, nil, "")
	if err != nil {
		return nil, err
	}
	return done, nil
}

func (s *Server) runContextNode(ctx context.Context, ident Identity, pid string, ws *Workspace, n *Node) (*RunRecord, error) {
	rec := RunRecord{ID: randID("r", 5), NodeID: n.ID, Tool: "context"}
	if _, _, err := s.Store.BeginNodeRun(pid, n.ID, ident, rec); err != nil {
		return nil, err
	}
	text := buildNodeContextText(ctx, ws, n, true)
	if strings.TrimSpace(text) == "" {
		text = "（没有可用的上下文：请填写参考上下文、引用节点，或把 doc / URL 加入引用来源）"
	}
	done, _, err := s.Store.FinishNodeRun(pid, n.ID, rec.ID, "done", text, nil, "")
	if err != nil {
		return nil, err
	}
	return done, nil
}

func (s *Server) runToolNode(ctx context.Context, ident Identity, pid string, n *Node) (*RunRecord, error) {
	tool := strings.TrimSpace(n.Tool)
	if tool == "" {
		return nil, errors.New("tool 节点缺少 tool 名称")
	}
	builtin := strings.HasPrefix(tool, "tm.") || n.ServerID == "" || n.ServerID == "builtin" || n.ServerID == "tarsmind"
	if !builtin {
		if _, ok := s.Platform.getServer(n.ServerID); !ok {
			return nil, errors.New("MCP 服务器不存在: " + n.ServerID)
		}
	}
	rec := RunRecord{ID: randID("r", 5), NodeID: n.ID, Tool: tool}
	if _, _, err := s.Store.BeginNodeRun(pid, n.ID, ident, rec); err != nil {
		return nil, err
	}
	var out string
	var err error
	if builtin {
		out, err = s.execBuiltinTool(ctx, ident, pid, tool, n.Args)
	} else {
		srv, _ := s.Platform.getServer(n.ServerID)
		out, err = callMCPTool(ctx, srv, tool, n.Args)
	}
	if err != nil {
		done, _, _ := s.Store.FinishNodeRun(pid, n.ID, rec.ID, "failed", out, nil, err.Error())
		if done != nil {
			return done, nil
		}
		return &RunRecord{ID: rec.ID, NodeID: n.ID, Status: "failed", Output: out, Error: err.Error()}, nil
	}
	done, _, err := s.Store.FinishNodeRun(pid, n.ID, rec.ID, "done", out, nil, "")
	if err != nil {
		return nil, err
	}
	return done, nil
}
