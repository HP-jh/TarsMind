package tmind

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
)

// v0.5.0 导图自主优化内核：
//   - MapSnapshot 快照 / 回滚（回滚前自动备份、文档联动可选）
//   - MapOp 批量原子更新（快照 → 校验 → 文档同步 → 提交；任何一步失败不落地）
//   - TestWorkspaceMap 导图测试（结构 + 语义 + 智能体/工具绑定 + 布局）

const MaxMapSnapshots = 30

func cloneMindmap(mm Mindmap) Mindmap {
	b, _ := json.Marshal(mm)
	var out Mindmap
	_ = json.Unmarshal(b, &out)
	return out
}

func cloneTimeline(tl Timeline) Timeline {
	b, _ := json.Marshal(tl)
	var out Timeline
	_ = json.Unmarshal(b, &out)
	return out
}

func snapshotMetasLocked(w *Workspace) []MapSnapshotMeta {
	out := make([]MapSnapshotMeta, 0, len(w.MapSnapshots))
	for i := len(w.MapSnapshots) - 1; i >= 0; i-- {
		out = append(out, w.MapSnapshots[i].Meta())
	}
	return out
}

func (s *Store) createMapSnapshotLocked(w *Workspace, name, reason, by string, auto bool) MapSnapshot {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "手动快照"
	}
	if len([]rune(name)) > 80 {
		name = string([]rune(name)[:80])
	}
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) > 240 {
		reason = string([]rune(reason)[:240])
	}
	mm := cloneMindmap(w.Mindmap)
	mm.Version = w.MindmapVersion
	snap := MapSnapshot{
		ID: randID("snap", 6), Name: name, Reason: reason, By: strings.TrimSpace(by), At: Now(), Auto: auto,
		NodeCount: len(w.Mindmap.Nodes), Rev: w.Rev, MindmapVersion: w.MindmapVersion, DocVersion: w.DocVersion,
		Mindmap: mm, Doc: w.Doc,
	}
	if w.Org != nil {
		o := cloneOrgState(*w.Org)
		snap.Org = &o
	}
	w.MapSnapshots = append(w.MapSnapshots, snap)
	if len(w.MapSnapshots) > MaxMapSnapshots {
		w.MapSnapshots = w.MapSnapshots[len(w.MapSnapshots)-MaxMapSnapshots:]
	}
	return snap
}

func (s *Store) broadcastSystemLocked(w *Workspace, text, action string) {
	for _, g := range w.Groups {
		w.Messages[g.ID] = append(w.Messages[g.ID], Message{ID: randID("m", 6), GroupID: g.ID, From: "system", FromName: "系统", Role: "system", Kind: "system", Text: text, At: Now(), Action: action})
		s.emit(w, "message", Message{GroupID: g.ID, Kind: "system", Text: text, Action: action})
	}
}

// CreateMapSnapshot 创建手动或自动导图快照。快照不改变项目 rev，避免打断正在编辑的文档。
func (s *Store) CreateMapSnapshot(id string, ident Identity, name, reason string, auto bool) (MapSnapshot, []MapSnapshotMeta, error) {
	if !CanWrite(ident.Role) {
		return MapSnapshot{}, nil, &ErrForbidden{ident.Role, "创建快照"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return MapSnapshot{}, nil, errors.New("项目不存在")
	}
	by := ident.DisplayName
	if by == "" {
		by = ident.ID
	}
	snap := s.createMapSnapshotLocked(w, name, reason, by, auto)
	s.persistLocked(w)
	s.emit(w, "snapshot", snap.Meta())
	return snap, snapshotMetasLocked(w), nil
}

func (s *Store) ListMapSnapshots(id string) ([]MapSnapshotMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	return snapshotMetasLocked(w), nil
}

func (s *Store) GetMapSnapshot(id, snapID string) (MapSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return MapSnapshot{}, errors.New("项目不存在")
	}
	for _, snap := range w.MapSnapshots {
		if snap.ID == snapID {
			return snap, nil
		}
	}
	return MapSnapshot{}, os.ErrNotExist
}

// RollbackMapSnapshot 回滚到指定快照；回滚前自动备份当前状态，返回（回滚前备份、目标快照、回滚后的项目快照）。
func (s *Store) RollbackMapSnapshot(id, snapID string, ident Identity, restoreDoc bool) (MapSnapshot, MapSnapshot, map[string]interface{}, error) {
	if !CanWrite(ident.Role) {
		return MapSnapshot{}, MapSnapshot{}, nil, &ErrForbidden{ident.Role, "回滚导图"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return MapSnapshot{}, MapSnapshot{}, nil, errors.New("项目不存在")
	}
	idx := -1
	for i := range w.MapSnapshots {
		if w.MapSnapshots[i].ID == snapID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return MapSnapshot{}, MapSnapshot{}, nil, fmt.Errorf("%w: 快照不存在: %s", os.ErrNotExist, snapID)
	}
	target := w.MapSnapshots[idx]
	mm := cloneMindmap(target.Mindmap)
	mm.ID = w.ID
	mm.Version = w.MindmapVersion + 1
	if strings.TrimSpace(mm.Name) == "" {
		mm.Name = w.Name
	}
	newDoc := w.Doc
	docChanged := false
	if restoreDoc && target.Doc != w.Doc {
		newDoc = target.Doc
		docChanged = true
	}
	ids := map[string]bool{}
	for _, n := range mm.Nodes {
		ids[n.ID] = true
	}
	tl := cloneTimeline(w.Timeline)
	for i := range tl.Events {
		if tl.Events[i].NodeID != "" && !ids[tl.Events[i].NodeID] {
			tl.Events[i].NodeID = ""
		}
	}
	restoredOrg := false
	if target.Org != nil {
		o := cloneOrgState(*target.Org)
		// 目标快照里的组织状态与这张导图一一对应。
		w.Org = &o
		restoredOrg = true
	} else if w.Org != nil {
		// 旧版快照不含协作组织：保留当前组织，但清空导图映射，下一次同步会重新投影。
		o := cloneOrgState(*w.Org)
		o.MapNodes = map[string]string{}
		o.MapBranchID = ""
		w.Org = &o
	}
	if err := Validate(&Container{Mindmap: mm, Doc: newDoc, Timeline: tl}); err != nil {
		return MapSnapshot{}, MapSnapshot{}, nil, errors.New("快照校验失败，未回滚：" + err.Error())
	}
	by := ident.DisplayName
	if by == "" {
		by = ident.ID
	}
	// 先备份当前状态，保证“回滚”本身也可撤销。
	backup := s.createMapSnapshotLocked(w, "回滚前自动备份", "回滚到「"+target.Name+"」前自动保存当前状态", by, true)
	w.Mindmap = mm
	w.Mindmap.UpdatedAt = Now()
	w.MindmapVersion++
	if docChanged {
		w.Doc = newDoc
		w.DocVersion++
	}
	tl.Events = append(tl.Events, TimelineEvent{ID: randID("t", 6), Kind: "rollback", Title: "回滚到快照：" + target.Name, At: Now(), Order: len(tl.Events)})
	w.Timeline = tl
	w.TimelineVersion++
	w.Rev++
	for gi := range w.Groups {
		kept := make([]string, 0, len(w.Groups[gi].BoundNodes))
		for _, bn := range w.Groups[gi].BoundNodes {
			if ids[bn] {
				kept = append(kept, bn)
			}
		}
		w.Groups[gi].BoundNodes = kept
	}
	s.addRevisionLocked(w, "rollback", "回滚导图到快照「"+target.Name+"」", by, true)
	s.broadcastSystemLocked(w, "已回滚导图到快照「"+target.Name+"」，当前 "+fmt.Sprintf("%d", len(mm.Nodes))+" 个节点。", "rollback")
	s.persistLocked(w)
	s.emit(w, "mindmap", w.Mindmap)
	if docChanged {
		s.emit(w, "doc", map[string]interface{}{"doc": w.Doc, "docVersion": w.DocVersion, "rev": w.Rev})
	}
	s.emit(w, "timeline", w.Timeline)
	s.emit(w, "snapshot", backup.Meta())
	if restoredOrg || w.Org != nil {
		s.emit(w, "org", w.Org)
	}
	wsSnap := w.Snapshot()
	return backup, target, wsSnap, nil
}

// syncDocWithMindmap 让文档里的 `- [[id]] 标题（状态）` 节点行与导图保持一致，实现“改图即同步文档”。
func syncDocWithMindmap(doc string, mm Mindmap, removed []string) (string, bool) {
	orig := doc
	for _, id := range removed {
		if id == "" {
			continue
		}
		re := regexp.MustCompile(`(?m)^- \[\[` + regexp.QuoteMeta(id) + `\]\][^\n]*\n?`)
		doc = re.ReplaceAllString(doc, "")
	}
	var missing []string
	for _, n := range mm.Nodes {
		line := "- [[" + n.ID + "]] " + n.Title + "（" + n.Status + "）"
		re := regexp.MustCompile(`(?m)^- \[\[` + regexp.QuoteMeta(n.ID) + `\]\][^\n]*$`)
		if re.MatchString(doc) {
			doc = re.ReplaceAllStringFunc(doc, func(string) string { return line })
		} else {
			missing = append(missing, line)
		}
	}
	if len(missing) > 0 {
		hdrRe := regexp.MustCompile(`(?m)^## 导图节点\s*$`)
		block := strings.Join(missing, "\n")
		if hdrRe.MatchString(doc) {
			splitRe := regexp.MustCompile(`(?m)^(## 导图节点\s*\n)`)
			doc = splitRe.ReplaceAllStringFunc(doc, func(m string) string { return m + "\n" + block + "\n" })
		} else {
			doc = strings.TrimRight(doc, "\n") + "\n\n## 导图节点\n\n" + block + "\n"
		}
	}
	return doc, doc != orig
}

func nextNodeID(mm Mindmap) string {
	maxN := 0
	used := map[string]bool{}
	for _, n := range mm.Nodes {
		used[n.ID] = true
		if strings.HasPrefix(n.ID, "n") {
			num := 0
			ok := true
			for _, r := range n.ID[1:] {
				if r < '0' || r > '9' {
					ok = false
					break
				}
				num = num*10 + int(r-'0')
			}
			if ok && num > maxN {
				maxN = num
			}
		}
	}
	for i := maxN + 1; ; i++ {
		id := fmt.Sprintf("n%d", i)
		if !used[id] {
			return id
		}
	}
}

func findNodeIndex(mm *Mindmap, id string) int {
	for i := range mm.Nodes {
		if mm.Nodes[i].ID == id {
			return i
		}
	}
	return -1
}

func hasParentCycle(mm *Mindmap) bool {
	idx := map[string]int{}
	for i, n := range mm.Nodes {
		idx[n.ID] = i
	}
	for i := range mm.Nodes {
		seen := map[string]bool{}
		cur := mm.Nodes[i].ID
		for cur != "" {
			if seen[cur] {
				return true
			}
			seen[cur] = true
			j, ok := idx[cur]
			if !ok {
				break
			}
			cur = mm.Nodes[j].ParentID
		}
	}
	return false
}

func resolveNodeRef(refs map[string]string, id string) string {
	id = strings.TrimSpace(id)
	if v, ok := refs[id]; ok {
		return v
	}
	return id
}

func opFieldSummary(op MapOp) string {
	var fields []string
	add := func(cond bool, name string) {
		if cond {
			fields = append(fields, name)
		}
	}
	add(op.ParentID != nil, "父节点")
	add(op.Type != nil, "类型")
	add(op.Title != nil, "标题")
	add(op.Prompt != nil, "提示词")
	add(op.Status != nil, "状态")
	add(op.Layer != nil, "层级")
	add(op.X != nil || op.Y != nil || op.Z != nil, "坐标")
	add(op.AgentID != nil, "智能体")
	add(op.ProviderID != nil, "模型提供商")
	add(op.Runtime != nil, "运行环境")
	add(op.Skill != nil, "技能")
	add(op.Context != nil, "上下文")
	add(op.URL != nil, "URL")
	add(op.FetchMode != nil, "抓取模式")
	add(op.ServerID != nil, "MCP 服务器")
	add(op.Tool != nil, "工具")
	add(op.SystemID != nil, "系统标识")
	add(op.Output != nil, "输出")
	add(op.GroupID != nil, "群组")
	add(op.Selected != nil, "选择项")
	add(op.Tools != nil, "工具白名单")
	add(op.Sources != nil, "引用来源")
	add(op.Options != nil, "选项")
	add(op.Args != nil, "参数")
	add(op.Config != nil, "配置")
	if len(fields) == 0 {
		return "无字段变化"
	}
	return strings.Join(fields, "、")
}

// applyNodeOp 把 MapOp 中的指针字段应用到节点；nil 表示保持原值，指向空值表示清空。
func applyNodeOp(n *Node, op MapOp, refs map[string]string) error {
	if op.Type != nil {
		t := strings.TrimSpace(*op.Type)
		if t != "" {
			n.Type = NormalizeNodeType(t)
		}
	}
	if op.ParentID != nil {
		p := resolveNodeRef(refs, *op.ParentID)
		if p == n.ID {
			return errors.New("父节点不能是自身")
		}
		n.ParentID = p
	}
	if op.Title != nil {
		n.Title = strings.TrimSpace(*op.Title)
	}
	if op.Prompt != nil {
		n.Prompt = *op.Prompt
	}
	if op.Status != nil {
		n.Status = strings.TrimSpace(*op.Status)
	}
	if op.Layer != nil {
		n.Layer = *op.Layer
	}
	if op.X != nil {
		n.X = *op.X
	}
	if op.Y != nil {
		n.Y = *op.Y
	}
	if op.Z != nil {
		n.Z = *op.Z
	}
	if op.AgentID != nil {
		n.AgentID = strings.TrimSpace(*op.AgentID)
	}
	if op.ProviderID != nil {
		n.ProviderID = strings.TrimSpace(*op.ProviderID)
	}
	if op.Runtime != nil {
		n.Runtime = strings.TrimSpace(*op.Runtime)
	}
	if op.Skill != nil {
		n.Skill = strings.TrimSpace(*op.Skill)
	}
	if op.Context != nil {
		n.Context = *op.Context
	}
	if op.URL != nil {
		n.URL = strings.TrimSpace(*op.URL)
	}
	if op.FetchMode != nil {
		n.FetchMode = strings.TrimSpace(*op.FetchMode)
	}
	if op.ServerID != nil {
		n.ServerID = strings.TrimSpace(*op.ServerID)
	}
	if op.Tool != nil {
		n.Tool = strings.TrimSpace(*op.Tool)
	}
	if op.SystemID != nil {
		n.SystemID = strings.TrimSpace(*op.SystemID)
	}
	if op.Output != nil {
		n.Output = *op.Output
	}
	if op.GroupID != nil {
		n.GroupID = strings.TrimSpace(*op.GroupID)
	}
	if op.Selected != nil {
		n.Selected = strings.TrimSpace(*op.Selected)
	}
	if op.Tools != nil {
		n.Tools = append([]string{}, (*op.Tools)...)
	}
	if op.Sources != nil {
		n.Sources = append([]string{}, (*op.Sources)...)
	}
	if op.Options != nil {
		n.Options = append([]string{}, (*op.Options)...)
	}
	if op.Args != nil {
		n.Args = *op.Args
	}
	if op.Config != nil {
		n.Config = *op.Config
	}
	return nil
}

// ApplyMapOps 批量原子更新导图：自动创建变更前快照、提交前完整校验、同步文档节点行并记录时间轴/群通知。
// 任何一条 op 失败或校验失败都不会修改项目（避免“改一半”的坏导图）。
func (s *Store) ApplyMapOps(id string, ident Identity, baseRev int, ops []MapOp, summary, snapshotName string) (*MapOpsResult, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "更新导图"}
	}
	if len(ops) == 0 {
		return nil, errors.New("ops 不能为空")
	}
	if len(ops) > 64 {
		return nil, errors.New("单次最多应用 64 条 ops")
	}
	summary = strings.TrimSpace(summary)
	if summary == "" {
		summary = "批量更新导图"
	}
	if len([]rune(summary)) > 160 {
		summary = string([]rune(summary)[:160])
	}
	by := ident.DisplayName
	if by == "" {
		by = ident.ID
	}
	fail := func(format string, args ...interface{}) (*MapOpsResult, error) {
		return nil, fmt.Errorf(format, args...)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	if err := s.checkRevLocked(w, baseRev); err != nil {
		return nil, err
	}
	mm := cloneMindmap(w.Mindmap)
	tl := cloneTimeline(w.Timeline)
	refs := map[string]string{}
	nodeIDs := map[string]string{}
	removedSet := map[string]bool{}
	var removedIDs []string
	var changes []string
	timelineChanged := false
	changed := false

	for i, op := range ops {
		kind := strings.ToLower(strings.TrimSpace(op.Op))
		switch kind {
		case "add_node":
			n := Node{Type: "keypoint", Status: "pending"}
			if err := applyNodeOp(&n, op, refs); err != nil {
				return fail("第 %d 条 op（add_node）失败: %v", i+1, err)
			}
			newID := strings.TrimSpace(op.ID)
			if newID != "" {
				if findNodeIndex(&mm, newID) >= 0 {
					return fail("第 %d 条 op（add_node）失败: 节点 id 已存在: %s", i+1, newID)
				}
				if len(newID) > MaxIDLen || strings.ContainsAny(newID, " \t\n/\\[]()") {
					return fail("第 %d 条 op（add_node）失败: 非法节点 id: %s", i+1, newID)
				}
			} else {
				newID = nextNodeID(mm)
			}
			n.ID = newID
			if strings.TrimSpace(n.Title) == "" {
				n.Title = "新节点"
			}
			if strings.TrimSpace(n.Status) == "" {
				n.Status = "pending"
			}
			var parent *Node
			if n.ParentID != "" {
				pi := findNodeIndex(&mm, n.ParentID)
				if pi < 0 {
					return fail("第 %d 条 op（add_node）失败: 父节点不存在: %s", i+1, n.ParentID)
				}
				parent = &mm.Nodes[pi]
			}
			if op.Layer == nil {
				if parent != nil {
					n.Layer = parent.Layer + 1
				}
			}
			if op.X == nil {
				if parent != nil {
					n.X = parent.X + 250
				}
			}
			if op.Y == nil {
				if parent != nil {
					n.Y = parent.Y + 110
				}
			}
			if op.Z == nil && parent != nil {
				n.Z = parent.Z
			}
			if n.Layer < 0 || n.Layer >= MaxLayers {
				return fail("第 %d 条 op（add_node）失败: 层号越界 %d（允许 0..%d）", i+1, n.Layer, MaxLayers-1)
			}
			mm.Nodes = append(mm.Nodes, n)
			if parent != nil {
				label := "自动"
				if op.Label != nil {
					label = *op.Label
				}
				mm.Edges = append(mm.Edges, Edge{From: parent.ID, To: n.ID, Label: label})
			}
			if op.Ref != "" {
				refs[op.Ref] = newID
				nodeIDs[op.Ref] = newID
			}
			if op.ID != "" {
				refs[op.ID] = newID
				nodeIDs[op.ID] = newID
			}
			changes = append(changes, fmt.Sprintf("新增节点 %s「%s」", newID, n.Title))
			changed = true

		case "update_node", "move_node":
			oid := resolveNodeRef(refs, op.ID)
			if oid == "" {
				return fail("第 %d 条 op（%s）失败: 缺少节点 id", i+1, kind)
			}
			ni := findNodeIndex(&mm, oid)
			if ni < 0 {
				return fail("第 %d 条 op（%s）失败: 节点不存在: %s", i+1, kind, oid)
			}
			before, _ := json.Marshal(mm.Nodes[ni])
			oldParent := mm.Nodes[ni].ParentID
			if err := applyNodeOp(&mm.Nodes[ni], op, refs); err != nil {
				return fail("第 %d 条 op（%s）失败: %v", i+1, kind, err)
			}
			if op.ParentID == nil && kind == "move_node" && op.Layer == nil && op.X == nil && op.Y == nil && op.Title == nil {
				// move_node 允许只带坐标或父节点。
			}
			if mm.Nodes[ni].ParentID != "" && findNodeIndex(&mm, mm.Nodes[ni].ParentID) < 0 {
				return fail("第 %d 条 op（%s）失败: 父节点不存在: %s", i+1, kind, mm.Nodes[ni].ParentID)
			}
			if mm.Nodes[ni].Layer < 0 || mm.Nodes[ni].Layer >= MaxLayers {
				return fail("第 %d 条 op（%s）失败: 层号越界 %d", i+1, kind, mm.Nodes[ni].Layer)
			}
			// 同步父子连线。
			newParent := mm.Nodes[ni].ParentID
			if newParent != oldParent {
				found := false
				for ei := range mm.Edges {
					if mm.Edges[ei].To == oid && mm.Edges[ei].From == oldParent {
						if newParent == "" {
							mm.Edges = append(mm.Edges[:ei], mm.Edges[ei+1:]...)
						} else {
							mm.Edges[ei].From = newParent
						}
						found = true
						break
					}
				}
				if !found && newParent != "" {
					mm.Edges = append(mm.Edges, Edge{From: newParent, To: oid, Label: "调整"})
				}
			}
			if hasParentCycle(&mm) {
				return fail("第 %d 条 op（%s）失败: 父子关系形成环", i+1, kind)
			}
			after, _ := json.Marshal(mm.Nodes[ni])
			if string(before) != string(after) {
				changes = append(changes, fmt.Sprintf("更新节点 %s（%s）", oid, opFieldSummary(op)))
				changed = true
			}

		case "delete_node":
			oid := resolveNodeRef(refs, op.ID)
			if oid == "" {
				return fail("第 %d 条 op（delete_node）失败: 缺少节点 id", i+1)
			}
			ni := findNodeIndex(&mm, oid)
			if ni < 0 {
				return fail("第 %d 条 op（delete_node）失败: 节点不存在: %s", i+1, oid)
			}
			if mm.Nodes[ni].ParentID == "" {
				return fail("第 %d 条 op（delete_node）失败: 不能删除根节点 %s", i+1, oid)
			}
			if mm.Nodes[ni].Type == "system" {
				return fail("第 %d 条 op（delete_node）失败: 系统节点受保护，不能删除 %s", i+1, oid)
			}
			del := map[string]bool{oid: true}
			for grew := true; grew; {
				grew = false
				for _, n := range mm.Nodes {
					if n.ParentID != "" && del[n.ParentID] && !del[n.ID] {
						del[n.ID] = true
						grew = true
					}
				}
			}
			kept := make([]Node, 0, len(mm.Nodes)-len(del))
			for _, n := range mm.Nodes {
				if del[n.ID] {
					if !removedSet[n.ID] {
						removedSet[n.ID] = true
						removedIDs = append(removedIDs, n.ID)
					}
					continue
				}
				kept = append(kept, n)
			}
			mm.Nodes = kept
			keptEdges := make([]Edge, 0, len(mm.Edges))
			for _, e := range mm.Edges {
				if del[e.From] || del[e.To] {
					continue
				}
				keptEdges = append(keptEdges, e)
			}
			mm.Edges = keptEdges
			for ei := range tl.Events {
				if tl.Events[ei].NodeID != "" && del[tl.Events[ei].NodeID] {
					tl.Events[ei].NodeID = ""
					timelineChanged = true
				}
			}
			changes = append(changes, fmt.Sprintf("删除节点 %s 及 %d 个子节点", oid, len(del)-1))
			changed = true

		case "connect_nodes":
			from := resolveNodeRef(refs, op.From)
			to := resolveNodeRef(refs, op.To)
			if from == "" || to == "" {
				return fail("第 %d 条 op（connect_nodes）失败: 需要 from 与 to", i+1)
			}
			if from == to {
				return fail("第 %d 条 op（connect_nodes）失败: 不能自连（%s）", i+1, from)
			}
			if findNodeIndex(&mm, from) < 0 || findNodeIndex(&mm, to) < 0 {
				return fail("第 %d 条 op（connect_nodes）失败: 连线端点不存在 %s → %s", i+1, from, to)
			}
			label := "关联"
			if op.Label != nil {
				label = *op.Label
			}
			found := false
			for ei := range mm.Edges {
				if mm.Edges[ei].From == from && mm.Edges[ei].To == to {
					found = true
					if op.Label != nil && mm.Edges[ei].Label != label {
						mm.Edges[ei].Label = label
						changes = append(changes, fmt.Sprintf("更新连线 %s → %s「%s」", from, to, label))
						changed = true
					}
				}
			}
			if !found {
				mm.Edges = append(mm.Edges, Edge{From: from, To: to, Label: label})
				changes = append(changes, fmt.Sprintf("连线 %s → %s「%s」", from, to, label))
				changed = true
			}

		case "disconnect_nodes":
			from := resolveNodeRef(refs, op.From)
			to := resolveNodeRef(refs, op.To)
			if from == "" || to == "" {
				return fail("第 %d 条 op（disconnect_nodes）失败: 需要 from 与 to", i+1)
			}
			if ti := findNodeIndex(&mm, to); ti >= 0 && mm.Nodes[ti].ParentID == from {
				return fail("第 %d 条 op（disconnect_nodes）失败: %s → %s 是父子关系，请用 update_node 修改 parentId", i+1, from, to)
			}
			found := false
			for ei := 0; ei < len(mm.Edges); ei++ {
				if mm.Edges[ei].From == from && mm.Edges[ei].To == to {
					mm.Edges = append(mm.Edges[:ei], mm.Edges[ei+1:]...)
					found = true
					break
				}
			}
			if !found {
				return fail("第 %d 条 op（disconnect_nodes）失败: 连线不存在 %s → %s", i+1, from, to)
			}
			changes = append(changes, fmt.Sprintf("断开连线 %s → %s", from, to))
			changed = true

		case "update_meta":
			if op.Name != nil && strings.TrimSpace(*op.Name) != "" {
				v := strings.TrimSpace(*op.Name)
				if v != mm.Name {
					mm.Name = v
					changes = append(changes, "更新导图名称")
					changed = true
				}
			}
			if op.Positioning != nil && *op.Positioning != mm.Positioning {
				mm.Positioning = *op.Positioning
				changes = append(changes, "更新项目定位")
				changed = true
			}

		default:
			return fail("第 %d 条 op 不支持: %q（可用: add_node/update_node/move_node/delete_node/connect_nodes/disconnect_nodes/update_meta）", i+1, op.Op)
		}
	}

	res := &MapOpsResult{OK: true, Applied: len(ops), Summary: summary, Changes: changes, NodeIDs: nodeIDs, RemovedIDs: removedIDs,
		Rev: w.Rev, MindmapVersion: w.MindmapVersion, DocVersion: w.DocVersion}
	if !changed {
		res.Summary = summary + "（无实际变化）"
		return res, nil
	}
	if hasParentCycle(&mm) {
		return fail("应用失败，未修改导图：父子关系形成环")
	}
	newDoc, docChanged := syncDocWithMindmap(w.Doc, mm, removedIDs)
	if err := Validate(&Container{Mindmap: mm, Doc: newDoc, Timeline: tl}); err != nil {
		return fail("应用失败，未修改导图：%v", err)
	}

	// 校验全部通过后才创建快照并提交，保证快照一定是“变更前”的合法状态。
	snapName := strings.TrimSpace(snapshotName)
	if snapName == "" {
		snapName = "自动快照：" + summary
	}
	snap := s.createMapSnapshotLocked(w, snapName, "自动优化/批量更新导图前自动备份（"+summary+"）", by, true)
	w.Mindmap = mm
	w.Mindmap.UpdatedAt = Now()
	w.MindmapVersion++
	if docChanged {
		w.Doc = newDoc
		w.DocVersion++
	}
	if timelineChanged {
		w.TimelineVersion++
	}
	w.Timeline = tl
	w.Rev++
	for gi := range w.Groups {
		kept := make([]string, 0, len(w.Groups[gi].BoundNodes))
		for _, bn := range w.Groups[gi].BoundNodes {
			if !removedSet[bn] {
				kept = append(kept, bn)
			}
		}
		w.Groups[gi].BoundNodes = kept
	}
	s.addRevisionLocked(w, "optimize", summary, by, true)
	w.Timeline.Events = append(w.Timeline.Events, TimelineEvent{
		ID: randID("t", 6), Kind: "optimize", Title: "自动更新导图：" + summary + fmt.Sprintf("（%d 项变更）", len(changes)),
		At: Now(), Order: len(w.Timeline.Events),
	})
	w.TimelineVersion++
	s.broadcastSystemLocked(w, "导图已自动更新："+summary+"（"+fmt.Sprintf("%d", len(changes))+" 项变更），变更前快照 "+snap.ID+" 可用于回滚。", "optimize")
	s.persistLocked(w)
	s.emit(w, "mindmap", w.Mindmap)
	if docChanged {
		s.emit(w, "doc", map[string]interface{}{"doc": w.Doc, "docVersion": w.DocVersion, "rev": w.Rev})
	}
	s.emit(w, "timeline", w.Timeline)
	s.emit(w, "snapshot", snap.Meta())
	res.SnapshotID = snap.ID
	res.SnapshotName = snap.Name
	res.Rev = w.Rev
	res.MindmapVersion = w.MindmapVersion
	res.DocVersion = w.DocVersion
	return res, nil
}

// AppendOptimizeTimeline 记录一次自动优化流程的结果（成功/回滚）。
func (s *Store) AppendOptimizeTimeline(id, title string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return
	}
	w.Timeline.Events = append(w.Timeline.Events, TimelineEvent{ID: randID("t", 6), Kind: "optimize", Title: title, At: Now(), Order: len(w.Timeline.Events)})
	w.TimelineVersion++
	w.UpdatedAt = Now()
	s.persistLocked(w)
	s.emit(w, "timeline", w.Timeline)
}

// ---------- 导图测试 ----------

func builtinToolNameSet() map[string]bool {
	out := map[string]bool{}
	for _, d := range builtinToolDefs() {
		out[d.Name] = true
	}
	return out
}

func platformHasProvider(ps PlatformState, id string) bool {
	for _, m := range ps.Models {
		if m.ID == id {
			return true
		}
	}
	return false
}

func platformAgentByID(ps PlatformState, id string) (PlatformAgent, bool) {
	for _, a := range ps.Agents {
		if a.ID == id {
			return a, true
		}
	}
	return PlatformAgent{}, false
}

// TestWorkspaceMap 对导图做结构与语义测试，返回可读报告（评分、错误、警告、提示）。
func TestWorkspaceMap(ws *Workspace, ps PlatformState) *MapTestReport {
	rep := &MapTestReport{TestedAt: Now(), Issues: []MapTestIssue{}}
	if ws == nil {
		rep.Errors = 1
		rep.Issues = append(rep.Issues, MapTestIssue{Severity: "error", Code: "project-missing", Message: "项目不存在"})
		rep.Score = 0
		rep.Summary = "测试失败：项目不存在"
		return rep
	}
	mm := ws.Mindmap
	rep.Nodes = len(mm.Nodes)
	rep.Edges = len(mm.Edges)
	add := func(severity, code, nodeID, msg string) {
		rep.Issues = append(rep.Issues, MapTestIssue{Severity: severity, Code: code, NodeID: nodeID, Message: msg})
	}
	if err := Validate(&Container{Mindmap: mm, Doc: ws.Doc, Timeline: ws.Timeline}); err != nil {
		for _, p := range strings.Split(strings.TrimPrefix(err.Error(), "校验失败："), "；") {
			if strings.TrimSpace(p) != "" {
				add("error", "structure", "", p)
			}
		}
	}
	byID := map[string]*Node{}
	for i := range mm.Nodes {
		byID[mm.Nodes[i].ID] = &mm.Nodes[i]
	}
	builtinNames := builtinToolNameSet()
	rootCount := 0
	titleIDs := map[string]string{}
	for i := range mm.Nodes {
		n := &mm.Nodes[i]
		if n.ParentID == "" {
			rootCount++
		}
		// 父子环检测。
		seen := map[string]bool{}
		cur := n.ID
		for cur != "" {
			if seen[cur] {
				add("error", "parent-cycle", n.ID, "节点 "+n.ID+" 的父子关系形成环")
				break
			}
			seen[cur] = true
			p, ok := byID[cur]
			if !ok {
				break
			}
			cur = p.ParentID
		}
		if p, ok := byID[n.ParentID]; ok && n.ParentID != "" {
			if n.Layer <= p.Layer {
				add("warning", "layer-order", n.ID, fmt.Sprintf("节点 %s 的层级 %d 未大于父节点 %s 的层级 %d", n.ID, n.Layer, p.ID, p.Layer))
			}
		}
		if strings.TrimSpace(n.Title) != "" {
			if first, dup := titleIDs[n.Title]; dup {
				add("warning", "duplicate-title", n.ID, fmt.Sprintf("节点 %s 与 %s 标题重复：「%s」", n.ID, first, n.Title))
			} else {
				titleIDs[n.Title] = n.ID
			}
		}
		// 引用来源检查。
		for _, src := range n.Sources {
			src = strings.TrimSpace(src)
			if src == "" {
				add("warning", "source-empty", n.ID, "节点 "+n.ID+" 存在空的引用来源")
				continue
			}
			if src == "doc" {
				continue
			}
			if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
				if u, err := url.ParseRequestURI(src); err != nil || u.Host == "" {
					add("error", "source-bad-url", n.ID, fmt.Sprintf("节点 %s 的来源 URL 无法解析：%s", n.ID, src))
				}
				continue
			}
			if byID[src] == nil {
				add("warning", "source-missing-node", n.ID, fmt.Sprintf("节点 %s 引用的节点不存在：%s", n.ID, src))
			}
		}
		// 工具白名单规则检查。
		for _, rule := range n.Tools {
			rule = strings.TrimSpace(rule)
			if rule == "" || rule == "*" || rule == "builtin" || rule == "tm.*" {
				continue
			}
			if strings.HasPrefix(rule, "tm.") {
				if !builtinNames[rule] {
					add("error", "tool-rule-unknown-builtin", n.ID, fmt.Sprintf("节点 %s 指定了未知内置工具：%s", n.ID, rule))
				}
				continue
			}
			parts := strings.SplitN(rule, ".", 2)
			if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
				add("warning", "tool-rule-format", n.ID, fmt.Sprintf("节点 %s 的工具规则格式应为 serverID.tool 或 tm.*：%s", n.ID, rule))
				continue
			}
			var srv *MCPServer
			for si := range ps.Servers {
				if ps.Servers[si].ID == parts[0] || ps.Servers[si].Name == parts[0] {
					srv = &ps.Servers[si]
					break
				}
			}
			if srv == nil {
				add("warning", "tool-rule-server-missing", n.ID, fmt.Sprintf("节点 %s 的工具规则指向未配置的 MCP 服务器：%s", n.ID, parts[0]))
				continue
			}
			if len(srv.Tools) > 0 {
				found := false
				for _, t := range srv.Tools {
					if t.Name == parts[1] {
						found = true
						break
					}
				}
				if !found {
					add("warning", "tool-rule-not-exposed", n.ID, fmt.Sprintf("节点 %s 使用的工具未在服务器 %s 的工具目录中：%s", n.ID, srv.Name, parts[1]))
				}
			}
		}
		switch n.Type {
		case "fetch":
			if strings.TrimSpace(n.URL) == "" {
				add("warning", "fetch-url-empty", n.ID, "抓取节点 "+n.ID+" 尚未填写 URL")
			} else if u, err := url.ParseRequestURI(n.URL); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
				add("error", "fetch-url-invalid", n.ID, fmt.Sprintf("抓取节点 %s 的 URL 仅支持 http/https 且必须合法：%s", n.ID, n.URL))
			}
		case "tool":
			tool := strings.TrimSpace(n.Tool)
			if tool == "" {
				add("error", "tool-missing", n.ID, "工具节点 "+n.ID+" 未指定要调用的工具")
			} else if n.ServerID == "builtin" || strings.HasPrefix(tool, "tm.") {
				if !builtinNames[tool] {
					add("error", "tool-unknown-builtin", n.ID, fmt.Sprintf("工具节点 %s 调用了未知内置工具：%s", n.ID, tool))
				}
			} else {
				var srv *MCPServer
				for si := range ps.Servers {
					if ps.Servers[si].ID == n.ServerID || ps.Servers[si].Name == n.ServerID {
						srv = &ps.Servers[si]
						break
					}
				}
				if strings.TrimSpace(n.ServerID) == "" {
					add("error", "tool-server-missing", n.ID, "工具节点 "+n.ID+" 未指定 MCP 服务器（内置工具请填 serverId=builtin）")
				} else if srv == nil {
					add("error", "tool-server-not-found", n.ID, fmt.Sprintf("工具节点 %s 的 MCP 服务器不存在：%s", n.ID, n.ServerID))
				} else if len(srv.Tools) == 0 {
					add("warning", "tool-server-no-catalog", n.ID, fmt.Sprintf("MCP 服务器 %s 尚未发现工具目录，无法确认工具 %s 可用", srv.Name, tool))
				} else {
					found := false
					for _, t := range srv.Tools {
						if t.Name == tool {
							found = true
							break
						}
					}
					if !found {
						add("error", "tool-not-found", n.ID, fmt.Sprintf("MCP 服务器 %s 上不存在工具：%s", srv.Name, tool))
					}
				}
			}
		case "agent", "run":
			var matched PlatformAgent
			if strings.TrimSpace(n.AgentID) != "" {
				a, ok := platformAgentByID(ps, n.AgentID)
				if !ok {
					add("error", "agent-not-found", n.ID, fmt.Sprintf("节点 %s 绑定的智能体不存在：%s", n.ID, n.AgentID))
				} else {
					matched = a
				}
			} else if len(ps.Agents) > 0 {
				var ms []PlatformAgent
				if strings.TrimSpace(n.Skill) != "" {
					for _, a := range ps.Agents {
						if a.ID == n.Skill || a.Role == n.Skill {
							ms = append(ms, a)
						}
					}
				}
				if len(ms) == 0 && strings.TrimSpace(n.Title) != "" {
					for _, a := range ps.Agents {
						if a.Name == n.Title {
							ms = append(ms, a)
						}
					}
				}
				if len(ms) == 1 {
					matched = ms[0]
				} else if len(ms) > 1 {
					add("warning", "agent-ambiguous", n.ID, fmt.Sprintf("节点 %s 匹配到多个智能体，请显式设置 agentId", n.ID))
				} else {
					add("warning", "agent-unbound", n.ID, fmt.Sprintf("%s 节点 %s 未绑定平台智能体，运行时会失败", map[bool]string{true: "run", false: "agent"}[n.Type == "run"], n.ID))
				}
			} else {
				add("warning", "agent-unbound", n.ID, fmt.Sprintf("%s 节点 %s 未绑定平台智能体（平台尚未创建智能体）", map[bool]string{true: "run", false: "agent"}[n.Type == "run"], n.ID))
			}
			if matched.ID != "" {
				if strings.TrimSpace(matched.ProviderID) == "" {
					add("error", "agent-provider-missing", n.ID, fmt.Sprintf("节点 %s 绑定的智能体「%s」未配置模型提供商", n.ID, matched.Name))
				} else if !platformHasProvider(ps, matched.ProviderID) {
					add("error", "agent-provider-missing", n.ID, fmt.Sprintf("节点 %s 绑定的智能体「%s」引用的模型提供商不存在：%s", n.ID, matched.Name, matched.ProviderID))
				}
			}
			if strings.TrimSpace(n.Prompt) == "" && strings.TrimSpace(n.Context) == "" {
				add("warning", "prompt-empty", n.ID, fmt.Sprintf("%s 节点 %s 既没有提示词也没有参考上下文", map[bool]string{true: "run", false: "agent"}[n.Type == "run"], n.ID))
			}
			if n.Status == "done" && strings.TrimSpace(n.Output) == "" {
				add("warning", "done-empty-output", n.ID, "节点 "+n.ID+" 状态为 done 但没有输出内容")
			}
		case "prompt", "collab":
			if strings.TrimSpace(n.Prompt) == "" {
				add("warning", "prompt-empty", n.ID, "节点 "+n.ID+" 的提示词为空")
			}
		case "context":
			if strings.TrimSpace(n.Context) == "" && len(n.Sources) == 0 {
				add("warning", "context-empty", n.ID, "上下文节点 "+n.ID+" 既没有参考文本也没有引用来源")
			}
		case "config":
			if len(n.Config) == 0 {
				add("warning", "config-empty", n.ID, "配置节点 "+n.ID+" 还没有任何 key=value 配置项")
			}
		case "choice":
			if len(n.Options) < 2 {
				add("warning", "choice-options", n.ID, "选择节点 "+n.ID+" 至少需要 2 个选项")
			}
			if n.Selected != "" {
				found := false
				for _, o := range n.Options {
					if o == n.Selected {
						found = true
						break
					}
				}
				if !found {
					add("warning", "choice-selected-invalid", n.ID, fmt.Sprintf("选择节点 %s 的当前选择「%s」不在选项中", n.ID, n.Selected))
				}
			}
		case "system":
			if n.SystemID == "" {
				add("error", "system-id-missing", n.ID, "系统节点 "+n.ID+" 缺少 systemId")
			}
		}
	}
	if len(mm.Nodes) > 0 {
		if rootCount == 0 {
			add("error", "root-missing", "", "导图缺少根节点（没有 parentId 的节点）")
		} else if rootCount > 1 {
			add("warning", "multiple-roots", "", fmt.Sprintf("导图存在 %d 个根节点，建议保持单一根节点", rootCount))
		}
	}
	// 连线去重与自连。
	edgeSeen := map[string]bool{}
	for _, e := range mm.Edges {
		if e.From == e.To {
			add("error", "edge-self", e.To, fmt.Sprintf("节点 %s 出现自连", e.To))
		}
		if e.From == "" {
			add("warning", "edge-root", e.To, fmt.Sprintf("连线 %s 缺少起点", e.To))
		}
		k := e.From + "→" + e.To
		if edgeSeen[k] {
			add("warning", "edge-duplicate", e.To, fmt.Sprintf("存在重复连线：%s → %s", e.From, e.To))
		}
		edgeSeen[k] = true
	}
	// 布局重叠检查（仅比较坐标接近的节点，避免误报）。
	for i := 0; i < len(mm.Nodes); i++ {
		for j := i + 1; j < len(mm.Nodes); j++ {
			a, b := mm.Nodes[i], mm.Nodes[j]
			dx, dy := a.X-b.X, a.Y-b.Y
			if dx < 0 {
				dx = -dx
			}
			if dy < 0 {
				dy = -dy
			}
			if dx < 140 && dy < 45 {
				add("warning", "layout-overlap", b.ID, fmt.Sprintf("节点 %s 与 %s 位置可能重叠（dx=%.0f, dy=%.0f）", b.ID, a.ID, dx, dy))
			}
		}
	}
	// 排序：error → warning → info；同级保持发现顺序。
	rank := map[string]int{"error": 0, "warning": 1, "info": 2}
	sort.SliceStable(rep.Issues, func(i, j int) bool { return rank[rep.Issues[i].Severity] < rank[rep.Issues[j].Severity] })
	for _, it := range rep.Issues {
		switch it.Severity {
		case "error":
			rep.Errors++
		case "warning":
			rep.Warnings++
		default:
			rep.Infos++
		}
	}
	score := 100 - rep.Errors*20 - rep.Warnings*5 - rep.Infos
	if score < 0 {
		score = 0
	}
	rep.Score = score
	rep.OK = rep.Errors == 0
	verdict := "通过"
	if !rep.OK {
		verdict = "未通过"
	}
	rep.Summary = fmt.Sprintf("%s：%d 个节点，%d 个错误、%d 个警告、%d 条提示，评分 %d", verdict, rep.Nodes, rep.Errors, rep.Warnings, rep.Infos, rep.Score)
	return rep
}

// TestProjectMap 对项目当前导图运行测试（带锁读取快照）。
func (s *Server) TestProjectMap(id string) (*MapTestReport, error) {
	ws, ok := s.Store.SnapshotWorkspace(id)
	if !ok {
		return nil, errors.New("项目不存在")
	}
	ps := s.Platform.Snapshot()
	return TestWorkspaceMap(ws, ps), nil
}
