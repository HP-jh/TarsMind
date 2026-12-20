package tmind

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
)

// org_store.go —— 协作组织的持久化、共享文件系统、导图投影与时间轴/群消息。
// 组织运行状态保存在项目 workspace.json 的 org 字段；共享产物保存在
// <data>/shared/<projectId>/<path>，与导图、文档一样可随项目隔离。

func (s *Store) sharedRoot(pid string) string {
	return filepath.Join(filepath.Dir(s.dir), "shared", pid)
}

func safeSharedPath(root, rel string) (string, string, error) {
	rel = strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/")
	if rel == "" {
		return "", "", errors.New("共享文件路径不能为空")
	}
	if len(rel) > 200 {
		return "", "", errors.New("共享文件路径过长（最多 200 字符）")
	}
	if strings.ContainsRune(rel, 0) || strings.Contains(rel, ":") || strings.HasPrefix(rel, "/") {
		return "", "", errors.New("共享文件路径非法（只允许项目共享目录内的相对路径）")
	}
	clean := pathpkg.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
		return "", "", errors.New("共享文件路径不允许越出项目共享目录")
	}
	abs := filepath.Join(root, filepath.FromSlash(clean))
	rootWithSep := root + string(os.PathSeparator)
	if abs != root && !strings.HasPrefix(abs, rootWithSep) {
		return "", "", errors.New("共享文件路径越界")
	}
	return abs, clean, nil
}

// GetOrg 返回项目协作组织的深拷贝。
func (s *Store) GetOrg(pid string) (*OrgState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[pid]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	if w.Org == nil {
		return nil, os.ErrNotExist
	}
	out := cloneOrgState(*w.Org)
	return &out, nil
}

// ReplaceOrg 写入一份新的组织状态（首次规划或重置后重建）。
func (s *Store) ReplaceOrg(pid string, org *OrgState) (*OrgState, error) {
	if org == nil {
		return nil, errors.New("org 不能为空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[pid]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	cp := cloneOrgState(*org)
	cp.UpdatedAt = Now()
	w.Org = &cp
	w.UpdatedAt = Now()
	s.persistLocked(w)
	s.emit(w, "org", cp)
	out := cloneOrgState(cp)
	return &out, nil
}

// UpdateOrg 在 Store 锁内原子修改组织状态；fn 返回错误时不落盘。
func (s *Store) UpdateOrg(pid string, fn func(o *OrgState) error) (*OrgState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[pid]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	if w.Org == nil {
		return nil, errors.New("项目尚未启用协作组织，请先让 CEO 智能体规划")
	}
	cp := cloneOrgState(*w.Org)
	if err := fn(&cp); err != nil {
		return nil, err
	}
	cp.UpdatedAt = Now()
	w.Org = &cp
	w.UpdatedAt = Now()
	s.persistLocked(w)
	s.emit(w, "org", cp)
	out := cloneOrgState(cp)
	return &out, nil
}

// OrgSay 向协作组织专属群（如果已创建）发送系统消息。
func (s *Store) OrgSay(pid, text, action string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[pid]
	if w == nil || w.Org == nil || w.Org.GroupID == "" {
		return
	}
	gid := w.Org.GroupID
	w.Messages[gid] = append(w.Messages[gid], Message{ID: randID("m", 6), GroupID: gid, From: "system", FromName: "系统", Role: "system", Kind: "system", Text: text, At: Now(), Action: action})
	s.emit(w, "message", Message{GroupID: gid, Kind: "system", Text: text, Action: action})
	s.persistLocked(w)
}

// AddOrgTimeline 追加一条协作组织时间轴事件（不改变文档 rev，避免打断正在编辑的文档）。
func (s *Store) AddOrgTimeline(pid, kind, title string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[pid]
	if w == nil {
		return
	}
	if kind == "" {
		kind = "org"
	}
	ev := TimelineEvent{ID: randID("t", 6), Kind: kind, Title: orgSnippet(title, 180), At: Now(), Order: len(w.Timeline.Events)}
	w.Timeline.Events = append(w.Timeline.Events, ev)
	w.TimelineVersion++
	w.Timeline.Version = w.TimelineVersion
	w.UpdatedAt = Now()
	s.persistLocked(w)
	s.emit(w, "timeline", w.Timeline)
}

// OrgGroupMembers 依据组织智能体池构造群成员（人类由 AddGroup 自动补入）。
func (s *Server) orgGroupMembers(org *OrgState) []Member {
	ps := s.Platform.Snapshot()
	byID := map[string]PlatformAgent{}
	for _, a := range ps.Agents {
		byID[a.ID] = a
	}
	var members []Member
	seen := map[string]bool{}
	add := func(id, role string) {
		if id == "" || seen[id] {
			return
		}
		a, ok := byID[id]
		if !ok {
			return
		}
		seen[id] = true
		members = append(members, Member{ID: a.ID, Name: a.Name, Kind: "agent", Role: role, Online: true})
	}
	add(org.CeoAgentID, "CEO")
	for _, d := range org.Departments {
		add(d.LeadAgentID, "Lead · "+d.Name)
		for _, wid := range d.WorkerAgentIDs {
			add(wid, "Worker · "+d.Name)
		}
	}
	for _, aid := range org.AgentPool {
		add(aid, "Worker")
	}
	return members
}

// writeSharedArtifactLocked 写入共享文件并登记/更新产物记录；调用方需持有 s.mu。
func (s *Store) writeSharedArtifactLocked(w *Workspace, ident Identity, taskID, rel, content, summary, kind string) (*OrgArtifact, error) {
	if w.Org == nil {
		return nil, errors.New("项目尚未启用协作组织")
	}
	root := s.sharedRoot(w.ID)
	abs, clean, err := safeSharedPath(root, rel)
	if err != nil {
		return nil, err
	}
	if len(content) > OrgMaxArtifactLen {
		return nil, fmt.Errorf("单个共享产物最大 %d KiB", OrgMaxArtifactLen>>10)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(abs, []byte(content), 0o600); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(content))
	sha := hex.EncodeToString(sum[:])
	name := pathpkg.Base(clean)
	if summary == "" {
		summary = name
	}
	if kind == "" {
		switch strings.ToLower(filepath.Ext(clean)) {
		case ".md", ".markdown":
			kind = "markdown"
		case ".json":
			kind = "json"
		case ".txt", ".log":
			kind = "text"
		case ".csv":
			kind = "csv"
		case ".html", ".htm":
			kind = "html"
		case ".code", ".go", ".js", ".ts", ".py", ".sh", ".yaml", ".yml":
			kind = "code"
		default:
			kind = "file"
		}
	}
	by := ident.DisplayName
	if by == "" {
		by = ident.ID
	}
	var art *OrgArtifact
	for i := range w.Org.Artifacts {
		if w.Org.Artifacts[i].Path == clean {
			art = &w.Org.Artifacts[i]
			break
		}
	}
	if art == nil {
		w.Org.Artifacts = append(w.Org.Artifacts, OrgArtifact{ID: randID("art", 5), Path: clean, At: Now()})
		art = &w.Org.Artifacts[len(w.Org.Artifacts)-1]
	}
	art.Name = name
	art.Path = clean
	art.Kind = kind
	art.Size = len(content)
	art.SHA256 = sha
	art.Summary = orgSnippet(summary, 240)
	art.CreatedBy = by
	art.At = Now()
	if taskID != "" {
		art.TaskID = taskID
	}
	if t := orgFindTask(w.Org, taskID); t != nil {
		if t.DepartmentID != "" {
			art.DepartmentID = t.DepartmentID
		}
		found := false
		for _, id := range t.ArtifactIDs {
			if id == art.ID {
				found = true
			}
		}
		if !found {
			t.ArtifactIDs = append(t.ArtifactIDs, art.ID)
		}
	}
	cp := *art
	w.UpdatedAt = Now()
	w.Org.UpdatedAt = Now()
	return &cp, nil
}

// WriteSharedArtifact 供 tm.shared_write 与协作引擎写入共享文件并登记产物。
func (s *Store) WriteSharedArtifact(pid string, ident Identity, taskID, rel, content, summary, kind string) (*OrgArtifact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[pid]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	art, err := s.writeSharedArtifactLocked(w, ident, taskID, rel, content, summary, kind)
	if err != nil {
		return nil, err
	}
	s.persistLocked(w)
	s.emit(w, "org", w.Org)
	return art, nil
}

// ReadSharedFile 读取项目共享目录中的文本片段（带路径校验与长度限制）。
func (s *Store) ReadSharedFile(pid, rel string, limit int) (string, error) {
	root := s.sharedRoot(pid)
	abs, _, err := safeSharedPath(root, rel)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		return "", err
	}
	if limit <= 0 || limit > 24000 {
		limit = 12000
	}
	text := string(b)
	text = orgSnippet(text, limit)
	return text, nil
}

// GetOrgArtifactFile 返回产物记录与文件字节（下载接口使用）。
func (s *Store) GetOrgArtifactFile(pid, aid string) (OrgArtifact, []byte, error) {
	ws, ok := s.SnapshotWorkspace(pid)
	if !ok {
		return OrgArtifact{}, nil, errors.New("项目不存在")
	}
	if ws.Org == nil {
		return OrgArtifact{}, nil, os.ErrNotExist
	}
	var art *OrgArtifact
	for i := range ws.Org.Artifacts {
		if ws.Org.Artifacts[i].ID == aid {
			a := ws.Org.Artifacts[i]
			art = &a
			break
		}
	}
	if art == nil {
		return OrgArtifact{}, nil, os.ErrNotExist
	}
	abs, _, err := safeSharedPath(s.sharedRoot(pid), art.Path)
	if err != nil {
		return OrgArtifact{}, nil, err
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		return OrgArtifact{}, nil, err
	}
	if len(b) > 4<<20 {
		return OrgArtifact{}, nil, errors.New("产物文件过大，无法通过接口下载")
	}
	return *art, b, nil
}

// ResetOrg 重置项目协作组织并清理导图里的组织投影分支（共享文件保留以便追溯）。
func (s *Store) ResetOrg(pid string, ident Identity) error {
	if !CanWrite(ident.Role) {
		return &ErrForbidden{ident.Role, "重置协作组织"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[pid]
	if w == nil {
		return errors.New("项目不存在")
	}
	if w.Org == nil {
		return os.ErrNotExist
	}
	if w.Org.Running {
		return errors.New("协作组织正在运行周期，请等待本轮结束后再重置")
	}
	branchID := w.Org.MapBranchID
	w.Org = nil
	mm := cloneMindmap(w.Mindmap)
	if branchID != "" && findNodeIndex(&mm, branchID) >= 0 {
		del := map[string]bool{branchID: true}
		for grew := true; grew; {
			grew = false
			for _, n := range mm.Nodes {
				if n.ParentID != "" && del[n.ParentID] && !del[n.ID] {
					del[n.ID] = true
					grew = true
				}
			}
		}
		kept := make([]Node, 0, len(mm.Nodes))
		for _, n := range mm.Nodes {
			if !del[n.ID] {
				kept = append(kept, n)
			}
		}
		mm.Nodes = kept
		keptEdges := make([]Edge, 0, len(mm.Edges))
		for _, e := range mm.Edges {
			if !del[e.From] && !del[e.To] {
				keptEdges = append(keptEdges, e)
			}
		}
		mm.Edges = keptEdges
		for i := range w.Timeline.Events {
			if w.Timeline.Events[i].NodeID != "" && del[w.Timeline.Events[i].NodeID] {
				w.Timeline.Events[i].NodeID = ""
			}
		}
		for gi := range w.Groups {
			keptB := make([]string, 0, len(w.Groups[gi].BoundNodes))
			for _, bn := range w.Groups[gi].BoundNodes {
				if !del[bn] {
					keptB = append(keptB, bn)
				}
			}
			w.Groups[gi].BoundNodes = keptB
		}
		mm.Version = w.MindmapVersion + 1
		mm.UpdatedAt = Now()
		w.Mindmap = mm
		w.MindmapVersion++
		w.Rev++
	}
	w.UpdatedAt = Now()
	s.persistLocked(w)
	s.emit(w, "org", nil)
	s.emit(w, "mindmap", w.Mindmap)
	return nil
}

// SyncOrgMindmap 把协作组织（部门 → OKR → 任务）投影到项目思维导图并同步文档节点行。
// 整个过程在 Store 锁内原子完成：组织状态、导图、文档、时间轴要么一起更新，要么都不变。
func (s *Store) SyncOrgMindmap(pid string, ident Identity, summary string) error {
	if !CanWrite(ident.Role) {
		return &ErrForbidden{ident.Role, "同步协作组织导图"}
	}
	summary = strings.TrimSpace(summary)
	if summary == "" {
		summary = "同步协作组织到导图"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[pid]
	if w == nil {
		return errors.New("项目不存在")
	}
	if w.Org == nil {
		return errors.New("项目尚未启用协作组织")
	}
	o := w.Org
	if o.MapNodes == nil {
		o.MapNodes = map[string]string{}
	}
	mm := cloneMindmap(w.Mindmap)
	if len(mm.Nodes) == 0 {
		mm = NewMindmap(w.ID, w.Name, w.Positioning)
	}
	// 找项目根节点；没有根时创建一个。
	rootID := ""
	for _, n := range mm.Nodes {
		if n.ParentID == "" {
			rootID = n.ID
			if n.ID == "n1" {
				break
			}
		}
	}
	if rootID == "" {
		id := nextNodeID(mm)
		mm.Nodes = append(mm.Nodes, Node{ID: id, Type: "keypoint", Title: "项目定位", Layer: 0, X: 0, Y: -20, Status: "pending"})
		rootID = id
	}
	docChangedTotal := false
	capWarn := ""
	ensureNode := func(key, id, parentID, typ, title, status, prompt, output, agentID string, layer int, x, y float64, label string) string {
		idx := -1
		if id != "" {
			idx = findNodeIndex(&mm, id)
		}
		if idx < 0 {
			// 映射里记录过但节点被删了，重新创建。
			if len(mm.Nodes) >= MaxNodes {
				capWarn = fmt.Sprintf("导图节点数已达上限 %d，协作组织部分内容未同步", MaxNodes)
				delete(o.MapNodes, key)
				return ""
			}
			id = nextNodeID(mm)
			n := Node{ID: id, ParentID: parentID, Type: typ, Title: title, Status: status, Prompt: prompt, Output: output, AgentID: agentID, Layer: layer, X: x, Y: y}
			mm.Nodes = append(mm.Nodes, n)
			if parentID != "" {
				mm.Edges = append(mm.Edges, Edge{From: parentID, To: id, Label: label})
			}
			o.MapNodes[key] = id
			return id
		}
		n := &mm.Nodes[idx]
		n.Title = title
		n.Status = status
		n.Prompt = prompt
		n.Output = output
		if agentID != "" {
			n.AgentID = agentID
		}
		n.Layer = layer
		n.X = x
		n.Y = y
		if parentID != "" && n.ParentID != parentID {
			old := n.ParentID
			found := false
			for ei := range mm.Edges {
				if mm.Edges[ei].To == id && mm.Edges[ei].From == old {
					mm.Edges[ei].From = parentID
					mm.Edges[ei].Label = label
					found = true
					break
				}
			}
			if !found {
				mm.Edges = append(mm.Edges, Edge{From: parentID, To: id, Label: label})
			}
			n.ParentID = parentID
		}
		return id
	}
	// 根分支
	branchID := o.MapBranchID
	existing := ""
	if branchID != "" && findNodeIndex(&mm, branchID) >= 0 {
		existing = branchID
	}
	branchStatus := "waiting"
	switch o.Phase {
	case OrgPhaseActive:
		branchStatus = "running"
	case OrgPhasePaused:
		branchStatus = "pending"
	case OrgPhaseCompleted:
		branchStatus = "done"
	}
	branchTitle := "协作组织 · " + orgSnippet(o.Goal, 26)
	branchPrompt := "【总目标】" + o.Goal
	if strings.TrimSpace(o.Charter) != "" {
		branchPrompt += "\n\n【章程】" + o.Charter
	}
	branchPrompt += fmt.Sprintf("\n\n部门 %d · OKR %d · 任务 %d · 阶段 %s", len(o.Departments), len(o.Objectives), len(o.Tasks), o.Phase)
	branchID = ensureNode("root", existing, rootID, "collab", branchTitle, branchStatus, branchPrompt, o.PlanSummary, o.CeoAgentID, 3, 1040, 120, "协作组织")
	o.MapBranchID = branchID
	if branchID == "" {
		o.SyncError = capWarn
		s.persistLocked(w)
		s.emit(w, "org", o)
		return errors.New(capWarn)
	}
	// 部门
	deptPos := map[string][2]float64{}
	for i := range o.Departments {
		d := &o.Departments[i]
		x := 860 + float64(i)*360
		y := 250.0
		deptPos[d.ID] = [2]float64{x, y}
		status := "running"
		if o.Phase == OrgPhasePaused {
			status = "pending"
		} else if o.Phase == OrgPhaseCompleted || d.Status == "done" {
			status = "done"
		}
		prompt := "【使命】" + d.Mission
		if strings.TrimSpace(d.Charter) != "" {
			prompt += "\n【章程】" + d.Charter
		}
		prompt += "\n【上下文边界】部门独立上下文；共享目录 " + d.SharedDir
		if len(d.Tools) > 0 {
			prompt += "\n【推荐工具】" + strings.Join(d.Tools, "、")
		}
		ensureNode("dept:"+d.ID, o.MapNodes["dept:"+d.ID], branchID, "collab", "部门 · "+d.Name, status, prompt, fmt.Sprintf("负责人 %s · 成员 %d 人", s.orgAgentName(d.LeadAgentID), len(d.WorkerAgentIDs)+1), d.LeadAgentID, 4, x, y, "部门")
	}
	// OKR
	objPos := map[string][2]float64{}
	for oi := range o.Objectives {
		ob := &o.Objectives[oi]
		dp, ok := deptPos[ob.DepartmentID]
		if !ok {
			dp = [2]float64{860 + float64(oi)*360, 250}
		}
		// 同一部门内的 OKR 横向展开，避免重叠。
		sameDeptIdx := 0
		for k := 0; k < oi; k++ {
			if o.Objectives[k].DepartmentID == ob.DepartmentID {
				sameDeptIdx++
			}
		}
		x := dp[0] + (float64(sameDeptIdx)-0.5)*240
		y := 380.0
		objPos[ob.ID] = [2]float64{x, y}
		status := "pending"
		if ob.Status == "active" || (ob.Progress > 0 && ob.Progress < 100) {
			status = "running"
		} else if ob.Status == "done" || ob.Progress >= 100 {
			status = "done"
		}
		var b strings.Builder
		if strings.TrimSpace(ob.Why) != "" {
			b.WriteString("【为什么】" + ob.Why + "\n")
		}
		for _, kr := range ob.KeyResults {
			fmt.Fprintf(&b, "- KR %s：%s（指标 %s / 目标 %s）\n", kr.ID, kr.Title, kr.Metric, kr.Target)
		}
		ensureNode("obj:"+ob.ID, o.MapNodes["obj:"+ob.ID], o.MapNodes["dept:"+ob.DepartmentID], "prompt", "OKR · "+ob.Title, status, strings.TrimSpace(b.String()), fmt.Sprintf("进度 %d%%", ob.Progress), "", 5, x, y, "OKR")
	}
	// 任务：同部门任务纵向排列，避免坐标重叠。
	deptTaskSeq := map[string]int{}
	for ti := range o.Tasks {
		t := &o.Tasks[ti]
		dp, ok := deptPos[t.DepartmentID]
		if !ok {
			dp = [2]float64{860, 250}
		}
		seq := deptTaskSeq[t.DepartmentID]
		deptTaskSeq[t.DepartmentID]++
		x := dp[0]
		y := 480.0 + float64(seq)*72
		parent := o.MapNodes["obj:"+t.ObjectiveID]
		if parent == "" {
			parent = o.MapNodes["dept:"+t.DepartmentID]
		}
		if parent == "" {
			parent = branchID
		}
		status := "pending"
		switch t.Status {
		case OrgTaskRunning:
			status = "running"
		case OrgTaskNeedsHuman:
			status = "waiting"
		case OrgTaskDone:
			status = "done"
		case OrgTaskFailed:
			status = "failed"
		case OrgTaskBlocked:
			status = "blocked"
		}
		prompt := t.Description
		if len(t.ExpectedProof) > 0 {
			prompt += "\n【预期证据】" + strings.Join(t.ExpectedProof, "、")
		}
		if len(t.DependsOn) > 0 {
			prompt += "\n【依赖】" + strings.Join(t.DependsOn, "、")
		}
		output := ""
		if strings.TrimSpace(t.Result) != "" {
			output = orgSnippet(t.Result, 260)
		}
		if strings.TrimSpace(t.ReviewNote) != "" {
			if output != "" {
				output += "\n"
			}
			output += "复核：" + orgSnippet(t.ReviewNote, 100)
		}
		label := "任务"
		if t.HumanGate {
			label = "人工关口"
		}
		ensureNode("task:"+t.ID, o.MapNodes["task:"+t.ID], parent, "run", "任务 · "+t.Title, status, prompt, output, t.AssigneeAgentID, 6, x, y, label)
	}
	if err := Validate(&Container{Mindmap: mm, Doc: w.Doc, Timeline: w.Timeline}); err != nil {
		o.SyncError = err.Error()
		s.persistLocked(w)
		s.emit(w, "org", o)
		return errors.New("协作组织导图校验失败，未同步：" + err.Error())
	}
	newDoc, docChanged := syncDocWithMindmap(w.Doc, mm, nil)
	docChangedTotal = docChanged
	mm.Version = w.MindmapVersion + 1
	mm.UpdatedAt = Now()
	w.Mindmap = mm
	w.MindmapVersion++
	if docChangedTotal {
		w.Doc = newDoc
		w.DocVersion++
	}
	w.Timeline.Events = append(w.Timeline.Events, TimelineEvent{ID: randID("t", 6), Kind: "org-sync", Title: summary, At: Now(), Order: len(w.Timeline.Events)})
	w.TimelineVersion++
	o.SyncError = capWarn
	o.UpdatedAt = Now()
	w.UpdatedAt = Now()
	w.Rev++
	by := ident.DisplayName
	if by == "" {
		by = ident.ID
	}
	s.addRevisionLocked(w, "org-sync", summary, by, docChangedTotal)
	s.persistLocked(w)
	s.emit(w, "mindmap", w.Mindmap)
	if docChangedTotal {
		s.emit(w, "doc", map[string]interface{}{"doc": w.Doc, "docVersion": w.DocVersion, "rev": w.Rev})
	}
	s.emit(w, "timeline", w.Timeline)
	s.emit(w, "org", w.Org)
	return nil
}

// orgAgentDisplayName 从平台状态里取智能体名称（供导图摘要展示）。
func (s *Store) orgAgentName(id string) string {
	if id == "" {
		return "未指定"
	}
	if s.agentName != nil {
		if n := s.agentName(id); n != "" {
			return n
		}
	}
	return id
}
