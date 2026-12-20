package tmind

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Roles 与 TarsSecureGuard 同源。
var Roles = []string{"global_admin", "admin", "team_lead", "user", "agent", "verifier", "guest"}

func RoleRank(r string) int {
	switch r {
	case "global_admin":
		return 70
	case "admin":
		return 60
	case "team_lead":
		return 50
	case "user":
		return 40
	case "agent":
		return 30
	case "verifier":
		return 20
	case "guest":
		return 10
	}
	return 0
}
func CanWrite(role string) bool { return RoleRank(role) >= RoleRank("agent") }
func CanRun(role string) bool   { return RoleRank(role) >= RoleRank("agent") && role != "verifier" }
func CanAdmin(role string) bool { return RoleRank(role) >= RoleRank("admin") }

// ErrConflict 表示乐观锁版本冲突（HTTP 409）。
type ErrConflict struct{ Want, Got int }

func (e *ErrConflict) Error() string {
	return fmt.Sprintf("版本冲突：提交基线 rev=%d，当前已更新到 rev=%d，请刷新后合并", e.Want, e.Got)
}

// ErrForbidden 权限不足（HTTP 403）。
type ErrForbidden struct{ Role, Action string }

func (e *ErrForbidden) Error() string { return "角色 " + e.Role + " 无权执行 " + e.Action }

// Identity 是当前请求者身份。
type Identity struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	DisplayName string   `json:"displayName"`
	Role        string   `json:"role"`
	Teams       []string `json:"teams"`
	Tenant      string   `json:"tenant"`
	Mode        string   `json:"clientMode"`
	Guest       bool     `json:"guest"`
}

type MessageInput struct {
	From     string `json:"from"`
	FromName string `json:"fromName"`
	Role     string `json:"role"`
	Text     string `json:"text"`
	Kind     string `json:"kind"`
}

type Workspace struct {
	ID              string               `json:"id"`
	Name            string               `json:"name"`
	Positioning     string               `json:"positioning"`
	Rev             int                  `json:"rev"`
	Doc             string               `json:"doc"`
	DocVersion      int                  `json:"docVersion"`
	Mindmap         Mindmap              `json:"mindmap"`
	MindmapVersion  int                  `json:"mindmapVersion"`
	Timeline        Timeline             `json:"timeline"`
	TimelineVersion int                  `json:"timelineVersion"`
	Runs            []RunRecord          `json:"runs"`
	Groups          []Group              `json:"groups"`
	Messages        map[string][]Message `json:"messages"`
	Revisions       []Revision           `json:"revisions"`
	Agents          []Agent              `json:"agents"`
	Connectors      []Connector          `json:"connectors"`
	PersonaID       string               `json:"personaId"`
	SystemNodes     []string             `json:"systemNodes,omitempty"`
	MapSnapshots    []MapSnapshot        `json:"mapSnapshots,omitempty"`
	Org             *OrgState            `json:"org,omitempty"`
	KB              *KnowledgeBase       `json:"kb,omitempty"`
	CreatedAt       string               `json:"createdAt"`
	UpdatedAt       string               `json:"updatedAt"`
}

func (w *Workspace) Snapshot() map[string]interface{} {
	mmv := w.Mindmap
	mmv.Version = w.MindmapVersion
	tl := w.Timeline
	tl.Version = w.TimelineVersion
	metas := make([]MapSnapshotMeta, 0, len(w.MapSnapshots))
	for i := len(w.MapSnapshots) - 1; i >= 0; i-- {
		metas = append(metas, w.MapSnapshots[i].Meta())
	}
	return map[string]interface{}{
		"id": w.ID, "name": w.Name, "positioning": w.Positioning, "rev": w.Rev,
		"doc": w.Doc, "docVersion": w.DocVersion,
		"mindmap": mmv, "mindmapVersion": w.MindmapVersion,
		"timeline": tl, "timelineVersion": w.TimelineVersion,
		"runs": nonNilRuns(w.Runs), "groups": nonNilGroups(w.Groups), "messages": w.Messages,
		"revisions": recentRevisions(w.Revisions, 60), "agents": nonNilAgents(w.Agents),
		"connectors": w.Connectors, "personaId": w.PersonaID, "updatedAt": w.UpdatedAt,
		"mapSnapshots": metas, "org": w.Org, "kb": kbSnapshotLite(w),
	}
}

func nonNilRuns(v []RunRecord) []RunRecord {
	if v == nil {
		return []RunRecord{}
	}
	return v
}
func nonNilGroups(v []Group) []Group {
	if v == nil {
		return []Group{}
	}
	return v
}
func nonNilAgents(v []Agent) []Agent {
	if v == nil {
		return []Agent{}
	}
	return v
}
func recentRevisions(v []Revision, n int) []Revision {
	if len(v) > n {
		return v[len(v)-n:]
	}
	if v == nil {
		return []Revision{}
	}
	return v
}

// Event 是广播给 SSE 订阅者的变更事件。
type Event struct {
	Type string      `json:"type"`
	Rev  int         `json:"rev"`
	At   string      `json:"at"`
	Data interface{} `json:"data,omitempty"`
}

type subscriber struct{ ch chan Event }

type Store struct {
	mu        sync.Mutex
	dir       string
	projects  map[string]*Workspace
	audit     []AuditEntry
	subs      map[string]map[*subscriber]bool
	agentName func(id string) string // 由 Server 注入，用于把智能体 id 展示为名称
}

func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, projects: map[string]*Workspace{}, subs: map[string]map[*subscriber]bool{}}
	s.load()
	return s, nil
}

func (s *Store) load() {
	raw, err := os.ReadFile(filepath.Join(s.dir, "audit.json"))
	if err == nil {
		_ = json.Unmarshal(raw, &s.audit)
	}
	entries, _ := os.ReadDir(filepath.Join(s.dir, "projects"))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.dir, "projects", e.Name(), "workspace.json"))
		if err != nil {
			continue
		}
		var w Workspace
		if json.Unmarshal(b, &w) == nil && w.ID != "" {
			if w.Messages == nil {
				w.Messages = map[string][]Message{}
			}
			s.projects[w.ID] = &w
		}
	}
}

func randID(prefix string, n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	}
	return prefix + "-" + strings.ToLower(base64.RawURLEncoding.EncodeToString(b))
}

func (s *Store) persistLocked(w *Workspace) {
	dir := filepath.Join(s.dir, "projects", w.ID)
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	b, err := json.MarshalIndent(w, "", " ")
	if err == nil {
		_ = os.WriteFile(filepath.Join(dir, "workspace.json"), b, 0o600)
	}
}

// Audit 记录敏感操作；同时持久化到 audit.json（最多保留 500 条）。
func (s *Store) Audit(actor Identity, action, target, detail string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.audit = append(s.audit, AuditEntry{ID: randID("a", 5), At: Now(), Actor: actor.Name, Role: actor.Role, Action: action, Target: target, Detail: detail, OK: ok})
	if len(s.audit) > 500 {
		s.audit = s.audit[len(s.audit)-500:]
	}
	if b, err := json.MarshalIndent(s.audit, "", " "); err == nil {
		_ = os.WriteFile(filepath.Join(s.dir, "audit.json"), b, 0o600)
	}
}

func (s *Store) AuditLog(limit int) []AuditEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.audit) > limit {
		return append([]AuditEntry(nil), s.audit[len(s.audit)-limit:]...)
	}
	return append([]AuditEntry{}, s.audit...)
}

func (s *Store) subscribe(pid string) *subscriber {
	sub := &subscriber{ch: make(chan Event, 32)}
	s.mu.Lock()
	if s.subs[pid] == nil {
		s.subs[pid] = map[*subscriber]bool{}
	}
	s.subs[pid][sub] = true
	s.mu.Unlock()
	return sub
}

func (s *Store) unsubscribe(pid string, sub *subscriber) {
	s.mu.Lock()
	delete(s.subs[pid], sub)
	s.mu.Unlock()
}

func (s *Store) broadcastLocked(pid string, ev Event) {
	for sub := range s.subs[pid] {
		select {
		case sub.ch <- ev:
		default:
		}
	}
}

func (s *Store) emit(w *Workspace, typ string, data interface{}) {
	s.broadcastLocked(w.ID, Event{Type: typ, Rev: w.Rev, At: Now(), Data: data})
}

func (s *Store) ListProjects() []map[string]interface{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []map[string]interface{}{}
	for _, w := range s.projects {
		out = append(out, map[string]interface{}{"id": w.ID, "name": w.Name, "rev": w.Rev, "nodes": len(w.Mindmap.Nodes), "updatedAt": w.UpdatedAt, "personaId": w.PersonaID})
	}
	sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]["updatedAt"]) > fmt.Sprint(out[j]["updatedAt"]) })
	return out
}

func (s *Store) CreateProject(name, positioning, template string) (*Workspace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name = strings.TrimSpace(name)
	if name == "" {
		name = "未命名项目"
	}
	if len([]rune(name)) > 120 {
		return nil, errors.New("项目名称过长")
	}
	id := randID("p", 6)
	var mm Mindmap
	if template == "story" {
		mm = NewStoryMindmap(id, name, positioning)
	} else {
		mm = NewMindmap(id, name, positioning)
		mm.Nodes = []Node{{ID: "n1", Type: "keypoint", Title: name, Layer: 0, Prompt: positioning, Status: "pending"}}
	}
	seed := []TimelineEvent{
		{ID: "t1", Kind: "milestone", Title: "项目创建", NodeID: "n1", At: Now(), Milestone: true, Done: true},
		{ID: "t2", Kind: "run", Title: "首次协作运行", NodeID: "n2", At: "", Milestone: false},
	}
	if len(mm.Nodes) < 2 {
		seed[1].NodeID = "n1"
	}
	tl := Timeline{Version: 1, Events: seed}
	for i := range tl.Events {
		tl.Events[i].Order = i
	}
	w := &Workspace{
		ID: id, Name: name, Positioning: positioning, Rev: 1,
		Doc:        "# " + name + "\n\n" + positioning + "\n\n- 在导图中规划节点，在群里用 `/node <id> status=done` 同步进度\n",
		DocVersion: 1, Mindmap: mm, MindmapVersion: 1, Timeline: tl, TimelineVersion: 1,
		Messages: map[string][]Message{}, PersonaID: "general", CreatedAt: Now(), UpdatedAt: Now(),
	}
	s.addRevisionLocked(w, "create", "创建项目", "system", true)
	s.projects[id] = w
	s.persistLocked(w)
	return w, nil
}

func (s *Store) Get(id string) *Workspace {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.projects[id]
}

func (s *Store) DeleteProject(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.projects[id]; !ok {
		return false
	}
	delete(s.projects, id)
	_ = os.RemoveAll(filepath.Join(s.dir, "projects", id))
	return true
}

func (s *Store) ExportContainer(id string) (*Container, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	c := &Container{
		Manifest: Manifest{Format: FormatName, FormatVersion: FormatVersion, AppVersion: Version, ID: w.ID, Name: w.Name,
			Positioning: w.Positioning, CreatedAt: w.CreatedAt, DocVersion: w.DocVersion, MindmapVersion: w.MindmapVersion},
		Doc: w.Doc, DocVersion: w.DocVersion, Mindmap: w.Mindmap,
		Timeline: w.Timeline, TimelineVersion: w.TimelineVersion, Runs: w.Runs, Attachments: map[string][]byte{},
	}
	return c, nil
}

// ImportContainer 从 .tmind / .mindmap.json 导入为新项目。
func (s *Store) ImportContainer(c *Container) (*Workspace, error) {
	if c == nil || len(c.Mindmap.Nodes) == 0 {
		return nil, errors.New("导入内容为空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := randID("p", 6)
	w := &Workspace{ID: id, Name: c.Mindmap.Name, Positioning: c.Mindmap.Positioning, Rev: 1,
		Doc: c.Doc, DocVersion: maxInt(1, c.DocVersion), Mindmap: c.Mindmap, MindmapVersion: maxInt(1, c.Mindmap.Version),
		Timeline: c.Timeline, TimelineVersion: maxInt(1, c.Timeline.Version), Runs: c.Runs,
		Messages: map[string][]Message{}, PersonaID: "general", CreatedAt: Now(), UpdatedAt: Now()}
	if w.Name == "" {
		w.Name = "导入项目"
	}
	w.Mindmap.ID = id
	w.Mindmap.Version = w.MindmapVersion
	s.projects[id] = w
	s.persistLocked(w)
	return w, nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (s *Store) addRevisionLocked(w *Workspace, kind, summary, by string, withDoc bool) {
	rev := Revision{Rev: w.Rev, At: Now(), Kind: kind, Summary: summary, By: by,
		DocVersion: w.DocVersion, MindmapVersion: w.MindmapVersion, TimelineVersion: w.TimelineVersion}
	if withDoc {
		rev.Doc = w.Doc
	}
	w.Revisions = append(w.Revisions, rev)
	if len(w.Revisions) > 300 {
		w.Revisions = w.Revisions[len(w.Revisions)-300:]
	}
	w.UpdatedAt = Now()
}

func (s *Store) checkRevLocked(w *Workspace, baseRev int) error {
	if baseRev > 0 && baseRev != w.Rev {
		return &ErrConflict{Want: baseRev, Got: w.Rev}
	}
	return nil
}

// UpdateDoc 更新文档正文（乐观锁：baseRev 必须等于当前 Rev）。
func (s *Store) UpdateDoc(id string, ident Identity, baseRev int, doc string) (*Workspace, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "编辑文档"}
	}
	if len(doc) > MaxDocBytes {
		return nil, errors.New("文档正文超过大小上限")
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
	w.Doc = doc
	w.DocVersion++
	w.Rev++
	s.addRevisionLocked(w, "doc", fmt.Sprintf("编辑文档（%d 字符）", len([]rune(doc))), ident.Name, true)
	s.persistLocked(w)
	s.emit(w, "doc", map[string]interface{}{"rev": w.Rev, "docVersion": w.DocVersion})
	return w, nil
}

// UpdateMindmap 整体保存导图（乐观锁），并校验结构。
func (s *Store) UpdateMindmap(id string, ident Identity, baseRev int, mm Mindmap) (*Workspace, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "编辑导图"}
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
	mm.ID = w.ID
	if len(mm.Layers) == 0 {
		mm.Layers = DefaultLayers()
	}
	c := &Container{Mindmap: mm}
	if err := Validate(c); err != nil {
		return nil, err
	}
	w.Mindmap = mm
	w.MindmapVersion++
	w.Rev++
	if mm.Positioning != "" {
		w.Positioning = mm.Positioning
	}
	s.addRevisionLocked(w, "mindmap", fmt.Sprintf("保存导图（%d 节点）", len(mm.Nodes)), ident.Name, false)
	s.persistLocked(w)
	s.emit(w, "mindmap", map[string]interface{}{"rev": w.Rev, "mindmapVersion": w.MindmapVersion})
	return w, nil
}

type NodePatch struct {
	Status     *string                 `json:"status,omitempty"`
	Type       *string                 `json:"type,omitempty"`
	Title      *string                 `json:"title,omitempty"`
	Prompt     *string                 `json:"prompt,omitempty"`
	Selected   *string                 `json:"selected,omitempty"`
	GroupID    *string                 `json:"groupId,omitempty"`
	Layer      *int                    `json:"layer,omitempty"`
	X          *float64                `json:"x,omitempty"`
	Y          *float64                `json:"y,omitempty"`
	Z          *float64                `json:"z,omitempty"`
	Output     *string                 `json:"output,omitempty"`
	AgentID    *string                 `json:"agentId,omitempty"`
	ProviderID *string                 `json:"providerId,omitempty"`
	Runtime    *string                 `json:"runtime,omitempty"`
	Skill      *string                 `json:"skill,omitempty"`
	Context    *string                 `json:"context,omitempty"`
	Sources    *[]string               `json:"sources,omitempty"`
	URL        *string                 `json:"url,omitempty"`
	FetchMode  *string                 `json:"fetchMode,omitempty"`
	Tools      *[]string               `json:"tools,omitempty"`
	ServerID   *string                 `json:"serverId,omitempty"`
	Tool       *string                 `json:"tool,omitempty"`
	SystemID   *string                 `json:"systemId,omitempty"`
	Options    *[]string               `json:"options,omitempty"`
	Args       *map[string]interface{} `json:"args,omitempty"`
	Config     *map[string]string      `json:"config,omitempty"`
	Notifier   *Identity               `json:"-"`
	Quiet      bool                    `json:"-"`
}

func copyStringSlice(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

var validStatus = map[string]bool{"pending": true, "running": true, "waiting": true, "done": true, "blocked": true, "failed": true}

// PatchNode 更新单个节点；自动把变更作为系统通知发到绑定了该节点的群。
func (s *Store) PatchNode(id, nodeID string, ident Identity, p NodePatch) (*Node, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "编辑节点"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	idx := -1
	for i := range w.Mindmap.Nodes {
		if w.Mindmap.Nodes[i].ID == nodeID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, os.ErrNotExist
	}
	n := &w.Mindmap.Nodes[idx]
	var changes []string
	if p.Status != nil && *p.Status != n.Status {
		if !validStatus[*p.Status] {
			return nil, errors.New("非法状态: " + *p.Status)
		}
		changes = append(changes, fmt.Sprintf("状态 %s → %s", n.Status, *p.Status))
		n.Status = *p.Status
	}
	if p.Title != nil && *p.Title != "" && *p.Title != n.Title {
		changes = append(changes, "标题改为「"+*p.Title+"」")
		n.Title = *p.Title
	}
	if p.Prompt != nil {
		n.Prompt = *p.Prompt
		changes = append(changes, "提示词已更新")
	}
	if p.Selected != nil {
		if n.Selected == *p.Selected && *p.Selected != "" {
			return n, nil
		}
		n.Selected = *p.Selected
		changes = append(changes, "人工选择 → "+*p.Selected)
	}
	if p.GroupID != nil {
		if *p.GroupID != "" {
			if s.findGroupLocked(w, *p.GroupID) == nil {
				return nil, errors.New("目标群不存在: " + *p.GroupID)
			}
			s.bindNodeLocked(w, *p.GroupID, nodeID)
		}
		n.GroupID = *p.GroupID
		changes = append(changes, "绑定群 → "+*p.GroupID)
	}
	if p.Layer != nil && *p.Layer != n.Layer {
		if *p.Layer < 0 || *p.Layer >= MaxLayers {
			return nil, errors.New("层号越界")
		}
		changes = append(changes, fmt.Sprintf("层 %d → %d", n.Layer, *p.Layer))
		n.Layer = *p.Layer
	}
	posChanged := false
	if p.X != nil {
		if n.X != *p.X {
			posChanged = true
		}
		n.X = *p.X
	}
	if p.Y != nil {
		if n.Y != *p.Y {
			posChanged = true
		}
		n.Y = *p.Y
	}
	if p.Z != nil {
		if n.Z != *p.Z {
			posChanged = true
		}
		n.Z = *p.Z
	}
	if p.Output != nil {
		n.Output = *p.Output
		changes = append(changes, "输出已更新")
	}
	if p.Type != nil {
		nt := NormalizeNodeType(*p.Type)
		if nt != n.Type {
			if nt == "system" && n.SystemID == "" {
				return nil, errors.New("system 节点需要先在系统目录添加或补充 systemId")
			}
			changes = append(changes, fmt.Sprintf("类型 %s → %s", n.Type, nt))
			n.Type = nt
		}
	}
	// 通用字符串字段：仅在值变化时记录变更。
	setStr := func(p *string, dst *string, label string) {
		if p == nil || *p == *dst {
			return
		}
		*dst = *p
		changes = append(changes, label+"已更新")
	}
	setStr(p.AgentID, &n.AgentID, "绑定智能体")
	setStr(p.ProviderID, &n.ProviderID, "模型提供商")
	setStr(p.Runtime, &n.Runtime, "运行环境")
	setStr(p.Skill, &n.Skill, "技能")
	setStr(p.Context, &n.Context, "参考上下文")
	setStr(p.URL, &n.URL, "抓取地址")
	setStr(p.FetchMode, &n.FetchMode, "抓取模式")
	setStr(p.ServerID, &n.ServerID, "MCP 服务器")
	setStr(p.Tool, &n.Tool, "工具")
	setStr(p.SystemID, &n.SystemID, "systemId")
	if p.Sources != nil {
		n.Sources = copyStringSlice(*p.Sources)
		changes = append(changes, fmt.Sprintf("引用来源（%d）", len(n.Sources)))
	}
	if p.Tools != nil {
		n.Tools = copyStringSlice(*p.Tools)
		changes = append(changes, fmt.Sprintf("工具白名单（%d）", len(n.Tools)))
	}
	if p.Options != nil {
		n.Options = copyStringSlice(*p.Options)
		changes = append(changes, "选项已更新")
	}
	if p.Args != nil {
		n.Args = *p.Args
		changes = append(changes, "工具参数已更新")
	}
	if p.Config != nil {
		cfg := map[string]string{}
		for k, v := range *p.Config {
			cfg[k] = v
		}
		n.Config = cfg
		changes = append(changes, "配置已更新")
	}
	if posChanged {
		changes = append(changes, "位置已调整")
	}
	if len(changes) == 0 {
		return n, nil
	}
	w.Mindmap.Version++
	w.MindmapVersion++
	w.Rev++
	switch n.Type {
	case "choice":
		s.addRevisionLocked(w, "choice", nodeID+" "+strings.Join(changes, "；"), ident.Name, false)
	default:
		s.addRevisionLocked(w, "node", nodeID+" "+strings.Join(changes, "；"), ident.Name, false)
	}
	s.systemNotifyLocked(w, nodeID, "节点更新："+n.Title+" — "+strings.Join(changes, "；"), "node-update")
	s.persistLocked(w)
	nCopy := *n
	s.emit(w, "node", map[string]interface{}{"rev": w.Rev, "node": nCopy})
	return &nCopy, nil
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if max <= 0 || len(r) <= max {
		return s
	}
	return string(r[:max]) + "…[已截断]"
}

// AddNode 在导图中新建一个富化节点（自动选择 ID、挂到父节点下并写回修订）。
func (s *Store) AddNode(id string, ident Identity, in Node) (*Node, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "新增节点"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	if len(w.Mindmap.Nodes) >= MaxNodes {
		return nil, fmt.Errorf("节点数已达上限 %d", MaxNodes)
	}
	in.Type = NormalizeNodeType(in.Type)
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		for _, meta := range NodeTypeCatalog() {
			if meta.ID == in.Type {
				in.Title = "新" + meta.Label
				break
			}
		}
	}
	if len([]rune(in.Title)) > 200 {
		return nil, errors.New("节点标题过长")
	}
	if in.Status == "" {
		in.Status = "pending"
	}
	if !validStatus[in.Status] {
		return nil, errors.New("非法状态: " + in.Status)
	}
	if in.Layer < 0 || in.Layer >= MaxLayers {
		return nil, errors.New("层号越界")
	}
	if in.Type == "system" && in.SystemID == "" {
		return nil, errors.New("system 节点需要 systemId")
	}
	var parent *Node
	if in.ParentID != "" {
		for i := range w.Mindmap.Nodes {
			if w.Mindmap.Nodes[i].ID == in.ParentID {
				parent = &w.Mindmap.Nodes[i]
				break
			}
		}
		if parent == nil {
			return nil, errors.New("父节点不存在: " + in.ParentID)
		}
	}
	if in.ID == "" {
		for i := 1; ; i++ {
			cand := fmt.Sprintf("n%d", i)
			exists := false
			for _, n := range w.Mindmap.Nodes {
				if n.ID == cand {
					exists = true
					break
				}
			}
			if !exists {
				in.ID = cand
				break
			}
		}
	} else {
		in.ID = strings.TrimSpace(in.ID)
		if len(in.ID) > MaxIDLen {
			return nil, errors.New("节点 ID 过长")
		}
		for _, n := range w.Mindmap.Nodes {
			if n.ID == in.ID {
				return nil, errors.New("节点 ID 已存在: " + in.ID)
			}
		}
	}
	if in.X == 0 && in.Y == 0 && parent != nil {
		in.X = parent.X + 240
		in.Y = parent.Y + 110
	}
	w.Mindmap.Nodes = append(w.Mindmap.Nodes, in)
	if in.ParentID != "" {
		w.Mindmap.Edges = append(w.Mindmap.Edges, Edge{From: in.ParentID, To: in.ID, Label: "新增"})
	}
	w.Mindmap.Version++
	w.MindmapVersion++
	w.Rev++
	s.addRevisionLocked(w, "node", fmt.Sprintf("新增%s节点 %s「%s」", in.Type, in.ID, in.Title), ident.Name, false)
	s.systemNotifyLocked(w, in.ID, "新增节点："+in.Title+"（"+in.Type+"）", "node-add")
	s.persistLocked(w)
	nCopy := in
	s.emit(w, "node", map[string]interface{}{"rev": w.Rev, "node": nCopy})
	return &nCopy, nil
}

// BeginNodeRun 将节点置为 running 并写入运行记录（智能体回显的第一步）。
func (s *Store) BeginNodeRun(id, nodeID string, ident Identity, rec RunRecord) (*RunRecord, *Node, error) {
	if !CanRun(ident.Role) {
		return nil, nil, &ErrForbidden{ident.Role, "运行节点"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return nil, nil, errors.New("项目不存在")
	}
	var n *Node
	for i := range w.Mindmap.Nodes {
		if w.Mindmap.Nodes[i].ID == nodeID {
			n = &w.Mindmap.Nodes[i]
			break
		}
	}
	if n == nil {
		return nil, nil, os.ErrNotExist
	}
	if n.Status == "running" {
		return nil, nil, errors.New("节点正在运行中，请等待当前任务回显")
	}
	if rec.ID == "" {
		rec.ID = randID("r", 5)
	}
	rec.NodeID = nodeID
	rec.Status = "running"
	rec.StartedAt = Now()
	rec.Runtime = n.Runtime
	n.Status = "running"
	n.LastRunID = rec.ID
	n.LastRunAt = rec.StartedAt
	w.Runs = append(w.Runs, rec)
	if len(w.Runs) > 300 {
		w.Runs = w.Runs[len(w.Runs)-300:]
	}
	w.Mindmap.Version++
	w.MindmapVersion++
	w.Rev++
	s.addRevisionLocked(w, "run", "开始运行 "+nodeID+"「"+n.Title+"」", ident.Name, false)
	s.systemNotifyLocked(w, nodeID, "开始运行："+n.Title+"（"+n.Type+"）", "node-run-start")
	s.persistLocked(w)
	recCopy := rec
	nCopy := *n
	s.emit(w, "run", map[string]interface{}{"rev": w.Rev, "run": recCopy, "status": "running"})
	s.emit(w, "node", map[string]interface{}{"rev": w.Rev, "node": nCopy})
	return &recCopy, &nCopy, nil
}

// FinishNodeRun 写入运行终态、智能体输出/步骤回显、时间轴事件与群通知。
func (s *Store) FinishNodeRun(id, nodeID, runID, status, output string, steps []map[string]interface{}, errMsg string) (*RunRecord, *Node, error) {
	if status != "done" && status != "failed" {
		status = "failed"
	}
	output = truncateRunes(output, MaxTextRunes)
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return nil, nil, errors.New("项目不存在")
	}
	var n *Node
	for i := range w.Mindmap.Nodes {
		if w.Mindmap.Nodes[i].ID == nodeID {
			n = &w.Mindmap.Nodes[i]
			break
		}
	}
	if n == nil {
		return nil, nil, os.ErrNotExist
	}
	now := Now()
	var rec *RunRecord
	for i := range w.Runs {
		if w.Runs[i].ID == runID {
			rec = &w.Runs[i]
			break
		}
	}
	if rec == nil {
		w.Runs = append(w.Runs, RunRecord{ID: runID, NodeID: nodeID, StartedAt: now})
		rec = &w.Runs[len(w.Runs)-1]
	}
	rec.Status = status
	rec.FinishedAt = now
	rec.Output = output
	rec.Steps = steps
	rec.Error = errMsg
	rec.Runtime = n.Runtime
	n.Status = status
	n.Output = output
	n.LastRunID = runID
	n.LastRunAt = now
	kind := "agent-echo"
	title := "智能体回显：" + n.Title
	switch n.Type {
	case "fetch":
		kind, title = "fetch", "抓取完成："+n.Title
	case "tool":
		kind, title = "tool", "工具调用："+n.Title
	case "context":
		kind, title = "context", "上下文构建："+n.Title
	}
	ev := TimelineEvent{ID: randID("t", 5), Kind: kind, Title: title + "（" + status + "）", NodeID: nodeID, At: now, Order: len(w.Timeline.Events)}
	w.Timeline.Events = append(w.Timeline.Events, ev)
	w.TimelineVersion++
	w.Timeline.Version = w.TimelineVersion
	w.Mindmap.Version++
	w.MindmapVersion++
	w.Rev++
	s.addRevisionLocked(w, "run", "运行结束 "+nodeID+"（"+status+"）", "agent", false)
	notify := title + " → " + status
	if output != "" {
		notify += "：" + snippetText(output, 120)
	}
	if errMsg != "" {
		notify += "（" + snippetText(errMsg, 80) + "）"
	}
	s.systemNotifyLocked(w, nodeID, notify, "node-run-done")
	s.persistLocked(w)
	recCopy := *rec
	nCopy := *n
	s.emit(w, "run", map[string]interface{}{"rev": w.Rev, "run": recCopy})
	s.emit(w, "node", map[string]interface{}{"rev": w.Rev, "node": nCopy})
	s.emit(w, "timeline", map[string]interface{}{"rev": w.Rev, "timelineVersion": w.TimelineVersion})
	return &recCopy, &nCopy, nil
}

func (s *Store) findGroupLocked(w *Workspace, gid string) *Group {
	for i := range w.Groups {
		if w.Groups[i].ID == gid {
			return &w.Groups[i]
		}
	}
	return nil
}

func (s *Store) bindNodeLocked(w *Workspace, gid, nodeID string) {
	g := s.findGroupLocked(w, gid)
	if g == nil {
		return
	}
	for _, n := range g.BoundNodes {
		if n == nodeID {
			return
		}
	}
	g.BoundNodes = append(g.BoundNodes, nodeID)
}

// AddGroup 创建群（朋友小群 / 项目群 / 智能体协作群）。
func (s *Store) AddGroup(id string, ident Identity, name, kind string, members []Member) (*Group, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "创建群"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "新群聊"
	}
	if kind == "" {
		kind = "project"
	}
	g := Group{ID: randID("g", 5), Name: name, Kind: kind, ProjectID: id, CreatedAt: Now(), BoundNodes: []string{}}
	hasSelf := false
	for _, m := range members {
		if m.ID == ident.ID {
			hasSelf = true
		}
		if m.Role == "" {
			m.Role = "user"
		}
		g.Members = append(g.Members, m)
	}
	if !hasSelf {
		g.Members = append([]Member{{ID: ident.ID, Name: ident.DisplayName, Kind: "user", Role: ident.Role, Online: true}}, g.Members...)
	}
	w.Groups = append(w.Groups, g)
	w.Messages[g.ID] = append(w.Messages[g.ID], Message{ID: randID("m", 6), GroupID: g.ID, From: "system", FromName: "系统", Role: "system", Kind: "system", Text: ident.DisplayName + " 创建了群「" + name + "」", At: Now()})
	w.Rev++
	s.persistLocked(w)
	s.emit(w, "group", g)
	return &g, nil
}

// systemNotifyLocked 向绑定了该节点的所有群推送系统通知。
func (s *Store) systemNotifyLocked(w *Workspace, nodeID, text, action string) {
	for _, g := range w.Groups {
		for _, bn := range g.BoundNodes {
			if bn == nodeID {
				w.Messages[g.ID] = append(w.Messages[g.ID], Message{ID: randID("m", 6), GroupID: g.ID, From: "system", FromName: "系统", Role: "system", Kind: "system", Text: text, At: Now(), Action: action})
				s.emit(w, "message", Message{GroupID: g.ID, Kind: "system", Text: text, Action: action})
				break
			}
		}
	}
}

// PostMessage 发送群消息；识别群命令并驱动画布节点（/node /update /run）。
func (s *Store) PostMessage(id, gid string, ident Identity, text string) (*Message, error) {
	if RoleRank(ident.Role) < RoleRank("guest") {
		return nil, &ErrForbidden{ident.Role, "发消息"}
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("消息不能为空")
	}
	if len([]rune(text)) > 4000 {
		return nil, errors.New("消息过长")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	if s.findGroupLocked(w, gid) == nil {
		return nil, os.ErrNotExist
	}
	msg := Message{ID: randID("m", 6), GroupID: gid, From: ident.ID, FromName: ident.DisplayName, Role: ident.Role, Kind: "chat", Text: text, At: Now()}
	var action string
	var cmdErr error
	if strings.HasPrefix(text, "/") {
		msg.Kind = "command"
		action, cmdErr = s.applyGroupCommandLocked(w, gid, ident, text)
		ok := cmdErr == nil
		msg.ResultOK = &ok
		msg.Action = action
	} else {
		// 引用节点：@node:<id> 记录为绑定线索。
		for _, n := range w.Mindmap.Nodes {
			if strings.Contains(text, "@node:"+n.ID) {
				msg.Action = "ref:" + n.ID
			}
		}
	}
	w.Messages[gid] = append(w.Messages[gid], msg)
	if len(w.Messages[gid]) > 500 {
		w.Messages[gid] = w.Messages[gid][len(w.Messages[gid])-500:]
	}
	if msg.Kind == "chat" {
		w.Rev++
	}
	if cmdErr != nil {
		w.Messages[gid] = append(w.Messages[gid], Message{ID: randID("m", 6), GroupID: gid, From: "system", FromName: "系统", Role: "system", Kind: "system", Text: "命令失败：" + cmdErr.Error(), At: Now(), Action: action})
	}
	s.persistLocked(w)
	s.emit(w, "message", msg)
	if cmdErr == nil && action != "" {
		s.emit(w, "mindmap", map[string]interface{}{"rev": w.Rev, "mindmapVersion": w.MindmapVersion})
		s.emit(w, "timeline", map[string]interface{}{"rev": w.Rev, "timelineVersion": w.TimelineVersion})
	}
	return &msg, cmdErr
}

// applyGroupCommandLocked 处理结构化群命令，返回动作名。
// 文档格式：/node <id> status=<pending|running|waiting|done|blocked|failed>
//
//	/update <id> <内容>      （更新节点输出/正文）
//	/run <id> [输出说明]     （派发运行并记录时间轴）
func (s *Store) applyGroupCommandLocked(w *Workspace, gid string, ident Identity, text string) (string, error) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return "", errors.New("空命令")
	}
	cmd := strings.ToLower(fields[0])
	findNode := func(nid string) *Node {
		for i := range w.Mindmap.Nodes {
			if w.Mindmap.Nodes[i].ID == nid {
				return &w.Mindmap.Nodes[i]
			}
		}
		return nil
	}
	switch cmd {
	case "/node":
		if len(fields) < 3 || !strings.HasPrefix(fields[2], "status=") {
			return "node-status", errors.New("用法：/node <id> status=<状态>")
		}
		n := findNode(fields[1])
		if n == nil {
			return "node-status", errors.New("节点不存在: " + fields[1])
		}
		st := strings.TrimPrefix(fields[2], "status=")
		if !validStatus[st] {
			return "node-status", errors.New("非法状态: " + st)
		}
		// 非 admin 的 user 不能改系统节点；verifier 只能把节点标记为 blocked。
		if n.Type == "system" && !CanAdmin(ident.Role) {
			return "node-status", &ErrForbidden{ident.Role, "修改系统节点状态"}
		}
		if ident.Role == "verifier" && st != "blocked" && st != "done" {
			return "node-status", &ErrForbidden{ident.Role, "将节点设为 " + st}
		}
		if n.Status == st {
			return "node-status", nil
		}
		old := n.Status
		n.Status = st
		w.Mindmap.Version++
		w.MindmapVersion++
		w.Rev++
		_ = old
		s.bindNodeLocked(w, gid, n.ID)
		s.addRevisionLocked(w, "command", "/node "+n.ID+" status="+st+"（via 群 "+gid+"）", ident.Name, false)
		s.systemNotifyLocked(w, n.ID, "/node 命令已生效："+n.Title+" 状态 → "+st, "node-status")
		return "node-status", nil
	case "/update":
		if len(fields) < 3 {
			return "node-update", errors.New("用法：/update <id> <内容>")
		}
		n := findNode(fields[1])
		if n == nil {
			return "node-update", errors.New("节点不存在: " + fields[1])
		}
		if !CanWrite(ident.Role) {
			return "node-update", &ErrForbidden{ident.Role, "更新节点内容"}
		}
		rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), fields[0]+" "+fields[1]))
		if len([]rune(rest)) > MaxTextRunes {
			return "node-update", errors.New("内容过长")
		}
		n.Output = rest
		if strings.HasPrefix(rest, "status=") {
			if st := strings.TrimPrefix(fields[2], "status="); validStatus[st] {
				n.Status = st
			}
		}
		w.Mindmap.Version++
		w.MindmapVersion++
		w.Rev++
		s.bindNodeLocked(w, gid, n.ID)
		s.addRevisionLocked(w, "command", "/update "+n.ID+"（via 群 "+gid+"）", ident.Name, false)
		s.systemNotifyLocked(w, n.ID, "/update 命令已生效："+n.Title+" 内容已更新", "node-update")
		return "node-update", nil
	case "/run":
		if len(fields) < 2 {
			return "node-run", errors.New("用法：/run <id> [说明]")
		}
		n := findNode(fields[1])
		if n == nil {
			return "node-run", errors.New("节点不存在: " + fields[1])
		}
		if !CanRun(ident.Role) {
			return "node-run", &ErrForbidden{ident.Role, "运行节点"}
		}
		rec := s.runNodeLocked(w, gid, n, ident, strings.Join(fields[2:], " "))
		return "node-run", func() error {
			if rec.Status == "failed" {
				return errors.New(rec.Output)
			}
			return nil
		}()
	case "/choice":
		if len(fields) < 3 {
			return "node-choice", errors.New("用法：/choice <id> <选项>")
		}
		n := findNode(fields[1])
		if n == nil {
			return "node-choice", errors.New("节点不存在: " + fields[1])
		}
		choice := strings.Join(fields[2:], " ")
		valid := len(n.Options) == 0
		for _, op := range n.Options {
			if op == choice || strings.HasPrefix(op, choice) {
				valid = true
				choice = op
			}
		}
		if !valid {
			return "node-choice", errors.New("选项不在候选列表内")
		}
		n.Selected = choice
		n.Status = "done"
		w.Mindmap.Version++
		w.MindmapVersion++
		w.Rev++
		s.bindNodeLocked(w, gid, n.ID)
		s.addRevisionLocked(w, "choice", "/choice "+n.ID+" → "+choice+"（via 群 "+gid+"）", ident.Name, false)
		s.systemNotifyLocked(w, n.ID, "人工选择已记录："+n.Title+" → "+choice, "node-choice")
		return "node-choice", nil
	}
	return "unknown", errors.New("未知命令，可用：/node /update /run /choice")
}

// RunNode 派发一个节点的运行任务；本机无模型时记录为 simulated（明确标注，不伪造真实 AI 输出）。
func (s *Store) RunNode(id, nodeID string, ident Identity) (*RunRecord, error) {
	if !CanRun(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "运行节点"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	var n *Node
	for i := range w.Mindmap.Nodes {
		if w.Mindmap.Nodes[i].ID == nodeID {
			n = &w.Mindmap.Nodes[i]
		}
	}
	if n == nil {
		return nil, os.ErrNotExist
	}
	rec := s.runNodeLocked(w, "", n, ident, "")
	s.persistLocked(w)
	s.emit(w, "run", rec)
	return &rec, nil
}

func (s *Store) runNodeLocked(w *Workspace, gid string, n *Node, ident Identity, note string) RunRecord {
	now := Now()
	rec := RunRecord{ID: randID("r", 5), NodeID: n.ID, Status: "simulated", StartedAt: now, Runtime: n.Runtime}
	runtime := n.Runtime
	if runtime == "" {
		runtime = "local"
	}
	// 仅当项目已部署了对应智能体且连接器为 reachable 时才标记为 dispatched；否则如实标注 simulated。
	dispatched := false
	for _, a := range w.Agents {
		if (a.TemplateID == n.Skill || a.Name == n.Title) && a.Status == "deployed" {
			for _, c := range w.Connectors {
				if c.ID == a.Connector && c.Status == "reachable" {
					dispatched = true
				}
			}
		}
	}
	if runtime == "gateway" || runtime == "remote" {
		dispatched = dispatched && runtime != ""
	}
	if dispatched {
		rec.Status = "queued"
		rec.Output = "已派发给连接器智能体，等待回执（未回执前不视为完成）。" + note
	} else {
		rec.Status = "simulated"
		rec.Output = "本地模拟运行记录（未连接真实模型/外部智能体，不产生伪造内容）。" + note
	}
	n.Status = "running"
	if n.Output == "" || strings.HasPrefix(n.Output, "本地模拟") {
		n.Output = rec.Output
	}
	w.Runs = append(w.Runs, rec)
	if len(w.Runs) > 300 {
		w.Runs = w.Runs[len(w.Runs)-300:]
	}
	w.Mindmap.Version++
	w.MindmapVersion++
	w.Rev++
	if gid != "" {
		s.bindNodeLocked(w, gid, n.ID)
	}
	ev := TimelineEvent{ID: randID("t", 5), Kind: "run", Title: "运行节点：" + n.Title, NodeID: n.ID, At: now, Order: len(w.Timeline.Events)}
	w.Timeline.Events = append(w.Timeline.Events, ev)
	w.TimelineVersion++
	w.Timeline.Version = w.TimelineVersion
	s.addRevisionLocked(w, "run", "运行 "+n.ID+"（"+rec.Status+"）", ident.Name, false)
	s.systemNotifyLocked(w, n.ID, "运行记录："+n.Title+" → "+rec.Status, "node-run")
	return rec
}

// ReorderTimeline 按传入的事件 ID 顺序重排时间轴（拖动排序）。
func (s *Store) ReorderTimeline(id string, ident Identity, baseRev int, ids []string) (*Workspace, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "调整时间轴"}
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
	byID := map[string]TimelineEvent{}
	for _, ev := range w.Timeline.Events {
		byID[ev.ID] = ev
	}
	out := make([]TimelineEvent, 0, len(w.Timeline.Events))
	seen := map[string]bool{}
	for _, eid := range ids {
		if ev, ok := byID[eid]; ok && !seen[eid] {
			out = append(out, ev)
			seen[eid] = true
		}
	}
	for _, ev := range w.Timeline.Events {
		if !seen[ev.ID] {
			out = append(out, ev)
		}
	}
	for i := range out {
		out[i].Order = i
	}
	w.Timeline.Events = out
	w.TimelineVersion++
	w.Timeline.Version = w.TimelineVersion
	w.Rev++
	w.Timeline.Version = w.TimelineVersion
	s.addRevisionLocked(w, "timeline", "拖动重排时间轴", ident.Name, false)
	s.persistLocked(w)
	s.emit(w, "timeline", map[string]interface{}{"rev": w.Rev, "timelineVersion": w.TimelineVersion})
	return w, nil
}

// PatchTimelineEvent 修改单个事件的里程碑/完成状态/时间点/标题。
func (s *Store) PatchTimelineEvent(id, evID string, ident Identity, milestone, done *bool, at, title *string) (*TimelineEvent, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "编辑时间轴"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	var ev *TimelineEvent
	for i := range w.Timeline.Events {
		if w.Timeline.Events[i].ID == evID {
			ev = &w.Timeline.Events[i]
		}
	}
	if ev == nil {
		return nil, os.ErrNotExist
	}
	if milestone != nil {
		ev.Milestone = *milestone
	}
	if done != nil {
		ev.Done = *done
	}
	if at != nil {
		if len(*at) > 40 {
			return nil, errors.New("时间点过长")
		}
		ev.At = *at
	}
	if title != nil && strings.TrimSpace(*title) != "" {
		ev.Title = *title
	}
	w.TimelineVersion++
	w.Timeline.Version = w.TimelineVersion
	w.Rev++
	s.addRevisionLocked(w, "timeline", "编辑事件 "+ev.Title, ident.Name, false)
	s.persistLocked(w)
	s.emit(w, "timeline", map[string]interface{}{"rev": w.Rev, "timelineVersion": w.TimelineVersion})
	evCopy := *ev
	return &evCopy, nil
}

// AddHeartbeat 把设备上线/离线、任务进度、定时触发、群通知等心跳写入时间轴（kind=heartbeat）。
func (s *Store) AddHeartbeat(id, ident, kind, title, nodeID string) (*TimelineEvent, error) {
	if kind == "" {
		kind = "heartbeat"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	ev := TimelineEvent{ID: randID("t", 5), Kind: kind, Title: title, NodeID: nodeID, At: Now(), Order: len(w.Timeline.Events)}
	w.Timeline.Events = append(w.Timeline.Events, ev)
	w.TimelineVersion++
	w.Timeline.Version = w.TimelineVersion
	w.Rev++
	s.addRevisionLocked(w, "heartbeat", "心跳："+title, ident, false)
	s.persistLocked(w)
	s.emit(w, "timeline", map[string]interface{}{"rev": w.Rev, "timelineVersion": w.TimelineVersion})
	return &ev, nil
}

// RestoreRevision 恢复某个文档修订为新版本（不破坏历史）。
func (s *Store) RestoreRevision(id string, revID int, ident Identity) (*Workspace, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "恢复修订"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	for _, r := range w.Revisions {
		if r.Rev == revID && r.Doc != "" {
			w.Doc = r.Doc
			w.DocVersion++
			w.Rev++
			s.addRevisionLocked(w, "restore", fmt.Sprintf("恢复修订 #%d", revID), ident.Name, true)
			s.persistLocked(w)
			s.emit(w, "doc", map[string]interface{}{"rev": w.Rev, "docVersion": w.DocVersion})
			return w, nil
		}
	}
	return nil, errors.New("该修订不含文档快照或不存在")
}

func MaskKey(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	if len(key) <= 8 {
		return strings.Repeat("*", len(key))
	}
	return key[:4] + strings.Repeat("*", 6) + key[len(key)-4:]
}

// SaveConnector 保存连接器配置；API key 只保留掩码，明文不落盘、不回显、不入日志。
func (s *Store) SaveConnector(id string, ident Identity, in Connector, apiKey string) (*Connector, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "配置连接器"}
	}
	switch in.Kind {
	case "tsg", "workbuddy", "lobehub", "openai", "mcp-stdio", "mcp-http":
	default:
		return nil, errors.New("不支持的连接器类型: " + in.Kind)
	}
	if !strings.HasPrefix(in.BaseURL, "http://") && !strings.HasPrefix(in.BaseURL, "https://") && in.BaseURL != "" {
		return nil, errors.New("baseUrl 必须以 http:// 或 https:// 开头")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	if in.Name == "" {
		in.Name = in.Kind
	}
	in.ID = randID("c", 5)
	in.Status = "configured" // 配置了 ≠ 已连通，必须经 ProbeConnector 才会变成 reachable
	in.KeyMasked = MaskKey(apiKey)
	in.LastProbe = ""
	in.LastError = ""
	w.Connectors = append(w.Connectors, in)
	w.Rev++
	s.addRevisionLocked(w, "connector", "添加连接器 "+in.Kind+"（"+in.BaseURL+"）", ident.Name, false)
	s.persistLocked(w)
	c := in
	return &c, nil
}

// ProbeConnector 真实探活：只有 HTTP 2xx 才标记 reachable。
func (s *Store) ProbeConnector(id, cid string, ident Identity) (*Connector, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "探活连接器"}
	}
	s.mu.Lock()
	w := s.projects[id]
	if w == nil {
		s.mu.Unlock()
		return nil, errors.New("项目不存在")
	}
	idx := -1
	for i := range w.Connectors {
		if w.Connectors[i].ID == cid {
			idx = i
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return nil, os.ErrNotExist
	}
	c := w.Connectors[idx]
	s.mu.Unlock()
	probeURL := connectorProbeURL(c)
	client := &http.Client{Timeout: 3 * time.Second}
	status := "unreachable"
	errText := ""
	if probeURL == "" {
		errText = "该连接器类型未配置可探活端点（mcp-stdio 需由启动器握手，此处不伪造）"
	} else {
		req, _ := http.NewRequest(http.MethodGet, probeURL, nil)
		req.Header.Set("User-Agent", "TarsMind/"+Version)
		resp, err := client.Do(req)
		if err != nil {
			errText = "探活失败: " + err.Error()
		} else {
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				status = "reachable"
			} else {
				errText = fmt.Sprintf("HTTP %d", resp.StatusCode)
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if w2 := s.projects[id]; w2 != nil && idx < len(w2.Connectors) {
		w2.Connectors[idx].Status = status
		w2.Connectors[idx].LastProbe = Now()
		w2.Connectors[idx].LastError = errText
		c = w2.Connectors[idx]
		w2.Rev++
		s.persistLocked(w2)
		s.emit(w2, "connector", c)
	}
	return &c, nil
}

func connectorProbeURL(c Connector) string {
	base := strings.TrimRight(c.BaseURL, "/")
	switch c.Kind {
	case "tsg":
		return base + "/health"
	case "workbuddy":
		return base + "/health"
	case "lobehub", "openai":
		if strings.HasSuffix(base, "/v1") {
			return base + "/models"
		}
		return base + "/v1/models"
	case "mcp-http":
		return base
	}
	return ""
}

// DeployAgent 按模板一键部署智能体（生成提示词、技能、工具白名单、沙箱策略与连接器）。
func (s *Store) DeployAgent(id string, ident Identity, templateID string) (*Agent, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "部署智能体"}
	}
	allTpl := AgentTemplates()
	var tpl *AgentTemplate
	for i := range allTpl {
		if allTpl[i].ID == templateID {
			tpl = &allTpl[i]
		}
	}
	if tpl == nil {
		return nil, errors.New("智能体模板不存在: " + templateID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	a := Agent{ID: randID("ag", 5), TemplateID: tpl.ID, Name: tpl.Name, PersonaID: tpl.PersonaID, SystemPrompt: tpl.SystemPrompt,
		Skills: tpl.Skills, ToolWhitelist: tpl.ToolWhitelist, Sandbox: tpl.Sandbox, Connector: tpl.Connector, Status: "deployed", CreatedAt: Now()}
	w.Agents = append(w.Agents, a)
	w.Rev++
	s.addRevisionLocked(w, "agent", "一键部署智能体 "+a.Name+"（"+a.Sandbox+"）", ident.Name, false)
	s.persistLocked(w)
	s.emit(w, "agent", a)
	return &a, nil
}

func (s *Store) RemoveAgent(id, aid string, ident Identity) error {
	if !CanWrite(ident.Role) {
		return &ErrForbidden{ident.Role, "移除智能体"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return errors.New("项目不存在")
	}
	for i := range w.Agents {
		if w.Agents[i].ID == aid {
			w.Agents = append(w.Agents[:i], w.Agents[i+1:]...)
			w.Rev++
			s.persistLocked(w)
			return nil
		}
	}
	return os.ErrNotExist
}

func (s *Store) ValidateProject(id string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[id]
	if w == nil {
		return []string{"项目不存在"}
	}
	var probs []string
	c := &Container{Mindmap: w.Mindmap, Doc: w.Doc}
	if err := Validate(c); err != nil {
		probs = append(probs, err.Error())
	}
	for _, n := range w.Mindmap.Nodes {
		if n.Type == "system" && n.SystemID == "" {
			probs = append(probs, "system 节点缺少 systemId: "+n.ID)
		}
	}
	return probs
}
