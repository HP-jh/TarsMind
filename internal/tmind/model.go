// Package tmind 实现 TarsMind 的核心数据模型：.tmind 容器、9 层导图、时间轴、群组、职业与系统目录。
package tmind

import (
	"strings"
	"time"
)

const (
	AppName       = "TarsMind"
	Version       = "0.6.0"
	Positioning   = "跨客户端跨环境的智能体写作与交互编排软件"
	FormatName    = "tarsmind"
	FormatVersion = 1
	FileExt       = ".tmind"

	MaxEntries     = 2000
	MaxUnpackBytes = 64 << 20
	MaxFileBytes   = 16 << 20
	MaxDocBytes    = 2 << 20
	MaxNodes       = 128
	MaxEdges       = 256
	MaxLayers      = 9
	MaxIDLen       = 64
	MaxTextRunes   = 12000
)

// Layer 是 9 层语义中的一层，与 TarsSecureGuard v5.7 导图一致。
type Layer struct {
	Index int    `json:"index"`
	Key   string `json:"key"`
	Name  string `json:"name"`
	Hint  string `json:"hint"`
}

func DefaultLayers() []Layer {
	return []Layer{
		{0, "positioning", "项目定位", "一句话说明要解决的问题与边界"},
		{1, "prompt", "提示词与任务", "拆解目标、约束与交付物"},
		{2, "agent", "智能体与客户端", "由谁执行、在哪个端执行"},
		{3, "collab", "多智能体协作", "并行分工、消息总线与汇总"},
		{4, "review", "复核与审计", "事实核查、风险与合规"},
		{5, "choice", "人工决策", "关键 A/B 选择交给人拍板"},
		{6, "summary", "总结", "汇总结论与下一步"},
		{7, "module", "模块沉淀", "把可复用产物沉淀为模块"},
		{8, "develop", "后续开发", "后续迭代与待办"},
	}
}

type Node struct {
	ID       string   `json:"id"`
	ParentID string   `json:"parentId,omitempty"`
	Type     string   `json:"type"`
	Title    string   `json:"title"`
	Prompt   string   `json:"prompt,omitempty"`
	Layer    int      `json:"layer"`
	X        float64  `json:"x"`
	Y        float64  `json:"y"`
	Z        float64  `json:"z"`
	Status   string   `json:"status"`
	GroupID  string   `json:"groupId,omitempty"`
	SystemID string   `json:"systemId,omitempty"`
	Runtime  string   `json:"runtime,omitempty"`
	Skill    string   `json:"skill,omitempty"`
	Options  []string `json:"options,omitempty"`
	Selected string   `json:"selected,omitempty"`
	Output   string   `json:"output,omitempty"`
	ModuleID string   `json:"moduleId,omitempty"`

	// v0.4.0 富化字段：让节点可以指定智能体、工具、上下文、抓取源与配置。
	AgentID    string                 `json:"agentId,omitempty"`    // 绑定的平台智能体 ID
	ProviderID string                 `json:"providerId,omitempty"` // 可选模型提供商覆盖
	Context    string                 `json:"context,omitempty"`    // 参考上下文（自由文本）
	Sources    []string               `json:"sources,omitempty"`    // 引用来源：节点 ID / doc / URL
	URL        string                 `json:"url,omitempty"`        // fetch 节点抓取地址
	FetchMode  string                 `json:"fetchMode,omitempty"`  // text（默认）/ raw
	Tools      []string               `json:"tools,omitempty"`      // 指定该节点可用工具；空=沿用智能体白名单
	ServerID   string                 `json:"serverId,omitempty"`   // tool 节点：MCP 服务器 ID / builtin
	Tool       string                 `json:"tool,omitempty"`       // tool 节点：工具名
	Args       map[string]interface{} `json:"args,omitempty"`       // tool 节点：参数 JSON
	Config     map[string]string      `json:"config,omitempty"`     // config 节点：键值配置
	LastRunID  string                 `json:"lastRunId,omitempty"`
	LastRunAt  string                 `json:"lastRunAt,omitempty"`
}

// NodeTypeMeta 描述一种节点类型的展示与语义，供前端渲染与 API 下发。
type NodeTypeMeta struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Icon  string `json:"icon"`
	Hint  string `json:"hint"`
	Group string `json:"group"` // basic / input / execute / collab / decision / system
}

func NodeTypeCatalog() []NodeTypeMeta {
	return []NodeTypeMeta{
		{"keypoint", "要点", "◆", "普通要点、说明或占位节点", "basic"},
		{"prompt", "提示词", "✎", "任务提示词、约束与交付要求", "input"},
		{"context", "参考上下文", "▤", "引用文档、节点输出或外部资料作为上下文", "input"},
		{"fetch", "抓取源", "↯", "抓取 URL 正文并沉淀到节点输出", "input"},
		{"agent", "智能体", "✦", "绑定平台智能体，按提示词与工具执行", "execute"},
		{"tool", "工具", "⚒", "直接调用 MCP 工具或内置工具并传参", "execute"},
		{"run", "运行任务", "▶", "显式运行任务节点（与运行中状态区分）", "execute"},
		{"config", "配置", "⚙", "模型、沙箱、轮次等键值配置", "execute"},
		{"collab", "协作", "⇄", "多智能体并行分工与汇总", "collab"},
		{"review", "复核", "✓", "事实核查、风险与合规复核", "collab"},
		{"choice", "人工决策", "⑂", "A/B 选项由人拍板", "decision"},
		{"output", "产物", "▣", "阶段或最终交付产物", "basic"},
		{"module", "模块沉淀", "◈", "把可复用内容沉淀为模块", "basic"},
		{"system", "系统", "⌂", "系统目录中的系统/网关入口", "system"},
	}
}

var validNodeTypes = func() map[string]bool {
	m := map[string]bool{}
	for _, t := range NodeTypeCatalog() {
		m[t.ID] = true
	}
	return m
}()

func NormalizeNodeType(t string) string {
	t = strings.ToLower(strings.TrimSpace(t))
	if validNodeTypes[t] {
		return t
	}
	return "keypoint"
}

type Edge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Label string `json:"label,omitempty"`
}

type Mindmap struct {
	SchemaVersion int     `json:"schemaVersion"`
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Positioning   string  `json:"positioning"`
	Version       int     `json:"version"`
	Layers        []Layer `json:"layers"`
	Nodes         []Node  `json:"nodes"`
	Edges         []Edge  `json:"edges"`
	UpdatedAt     string  `json:"updatedAt"`
}

// TimelineEvent 是可拖拽排序的时间轴/运行事件。
type TimelineEvent struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"` // milestone / run / message / heartbeat / agent-echo / fetch / tool
	Title     string `json:"title"`
	NodeID    string `json:"nodeId,omitempty"`
	At        string `json:"at,omitempty"`
	Order     int    `json:"order"`
	Milestone bool   `json:"milestone"`
	Done      bool   `json:"done"`
}

type Timeline struct {
	Version int             `json:"version"`
	Events  []TimelineEvent `json:"events"`
}

type RunRecord struct {
	ID         string                   `json:"id"`
	NodeID     string                   `json:"nodeId"`
	Status     string                   `json:"status"` // running / queued / simulated / done / failed
	StartedAt  string                   `json:"startedAt"`
	FinishedAt string                   `json:"finishedAt,omitempty"`
	Output     string                   `json:"output"`
	Runtime    string                   `json:"runtime,omitempty"`
	AgentID    string                   `json:"agentId,omitempty"`
	SessionID  string                   `json:"sessionId,omitempty"`
	Tool       string                   `json:"tool,omitempty"`
	Tools      []string                 `json:"tools,omitempty"`
	Steps      []map[string]interface{} `json:"steps,omitempty"`
	Error      string                   `json:"error,omitempty"`
}

// MapSnapshot 是导图（以及联动文档）的可回滚快照，用于手动备份、自动优化前保护与测试失败回滚。
type MapSnapshot struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Reason         string    `json:"reason,omitempty"`
	By             string    `json:"by,omitempty"`
	At             string    `json:"at"`
	Auto           bool      `json:"auto,omitempty"`
	NodeCount      int       `json:"nodeCount"`
	Rev            int       `json:"rev,omitempty"`
	MindmapVersion int       `json:"mindmapVersion,omitempty"`
	DocVersion     int       `json:"docVersion,omitempty"`
	Mindmap        Mindmap   `json:"mindmap"`
	Doc            string    `json:"doc,omitempty"`
	Org            *OrgState `json:"org,omitempty"`
}

type MapSnapshotMeta struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Reason         string `json:"reason,omitempty"`
	By             string `json:"by,omitempty"`
	At             string `json:"at"`
	Auto           bool   `json:"auto,omitempty"`
	NodeCount      int    `json:"nodeCount"`
	Rev            int    `json:"rev,omitempty"`
	MindmapVersion int    `json:"mindmapVersion,omitempty"`
	HasOrg         bool   `json:"hasOrg,omitempty"`
}

func (s MapSnapshot) Meta() MapSnapshotMeta {
	return MapSnapshotMeta{ID: s.ID, Name: s.Name, Reason: s.Reason, By: s.By, At: s.At, Auto: s.Auto, NodeCount: s.NodeCount, Rev: s.Rev, MindmapVersion: s.MindmapVersion, HasOrg: s.Org != nil}
}

// MapTestIssue 是导图测试报告中的一条问题。
type MapTestIssue struct {
	Severity string `json:"severity"` // error / warning / info
	Code     string `json:"code"`
	NodeID   string `json:"nodeId,omitempty"`
	Message  string `json:"message"`
}

type MapTestReport struct {
	OK       bool           `json:"ok"`
	Score    int            `json:"score"`
	Nodes    int            `json:"nodes"`
	Edges    int            `json:"edges"`
	Errors   int            `json:"errors"`
	Warnings int            `json:"warnings"`
	Infos    int            `json:"infos"`
	Issues   []MapTestIssue `json:"issues"`
	TestedAt string         `json:"testedAt"`
	Summary  string         `json:"summary,omitempty"`
}

// MapOp 是智能体/自动优化对导图的一次原子操作；一批 ops 要么全部生效，要么全部不生效。
type MapOp struct {
	Op          string  `json:"op"` // add_node / update_node / delete_node / move_node / connect_nodes / disconnect_nodes / update_meta
	ID          string  `json:"id,omitempty"`
	Ref         string  `json:"ref,omitempty"` // 本批次内的别名，后续 op 可通过 ref 引用
	From        string  `json:"from,omitempty"`
	To          string  `json:"to,omitempty"`
	Label       *string `json:"label,omitempty"`
	Name        *string `json:"name,omitempty"`
	Positioning *string `json:"positioning,omitempty"`

	ParentID *string  `json:"parentId,omitempty"`
	Type     *string  `json:"type,omitempty"`
	Title    *string  `json:"title,omitempty"`
	Prompt   *string  `json:"prompt,omitempty"`
	Status   *string  `json:"status,omitempty"`
	Layer    *int     `json:"layer,omitempty"`
	X        *float64 `json:"x,omitempty"`
	Y        *float64 `json:"y,omitempty"`
	Z        *float64 `json:"z,omitempty"`

	AgentID    *string                 `json:"agentId,omitempty"`
	ProviderID *string                 `json:"providerId,omitempty"`
	Runtime    *string                 `json:"runtime,omitempty"`
	Skill      *string                 `json:"skill,omitempty"`
	Context    *string                 `json:"context,omitempty"`
	URL        *string                 `json:"url,omitempty"`
	FetchMode  *string                 `json:"fetchMode,omitempty"`
	ServerID   *string                 `json:"serverId,omitempty"`
	Tool       *string                 `json:"tool,omitempty"`
	SystemID   *string                 `json:"systemId,omitempty"`
	Output     *string                 `json:"output,omitempty"`
	GroupID    *string                 `json:"groupId,omitempty"`
	Selected   *string                 `json:"selected,omitempty"`
	Tools      *[]string               `json:"tools,omitempty"`
	Sources    *[]string               `json:"sources,omitempty"`
	Options    *[]string               `json:"options,omitempty"`
	Args       *map[string]interface{} `json:"args,omitempty"`
	Config     *map[string]string      `json:"config,omitempty"`
}

type MapOpsResult struct {
	OK             bool              `json:"ok"`
	Applied        int               `json:"applied"`
	Summary        string            `json:"summary"`
	Changes        []string          `json:"changes"`
	SnapshotID     string            `json:"snapshotId,omitempty"`
	SnapshotName   string            `json:"snapshotName,omitempty"`
	NodeIDs        map[string]string `json:"nodeIds,omitempty"`
	RemovedIDs     []string          `json:"removedIds,omitempty"`
	Rev            int               `json:"rev"`
	MindmapVersion int               `json:"mindmapVersion"`
	DocVersion     int               `json:"docVersion"`
}

type Manifest struct {
	Format         string   `json:"format"`
	FormatVersion  int      `json:"formatVersion"`
	AppVersion     string   `json:"appVersion"`
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Positioning    string   `json:"positioning"`
	CreatedAt      string   `json:"createdAt"`
	UpdatedAt      string   `json:"updatedAt"`
	DocVersion     int      `json:"docVersion"`
	MindmapVersion int      `json:"mindmapVersion"`
	Files          []string `json:"files"`
	License        string   `json:"license,omitempty"`
}

// Container 对应一个 .tmind 文件的内容。
type Container struct {
	Manifest        Manifest
	Doc             string
	DocVersion      int `json:"-"`
	Mindmap         Mindmap
	Timeline        Timeline
	TimelineVersion int `json:"-"`
	Runs            []RunRecord
	Docx            []byte
	Attachments     map[string][]byte
}

func Now() string { return time.Now().UTC().Format(time.RFC3339) }

func NewMindmap(id, name, positioning string) Mindmap {
	mm := Mindmap{
		SchemaVersion: 1, ID: id, Name: name, Positioning: positioning, Version: 1,
		Layers: DefaultLayers(), Nodes: []Node{}, Edges: []Edge{}, UpdatedAt: Now(),
	}
	return mm
}

// NewStoryMindmap 生成富化后的 18 节点故事模板：覆盖上下文、抓取、智能体、
// 工具、配置、运行任务、协作、复核、人工决策、产物与模块沉淀等类型。
func NewStoryMindmap(id, name, positioning string) Mindmap {
	mm := NewMindmap(id, name, positioning)
	if positioning == "" {
		mm.Positioning = "用 9 层导图完成一次从定位到模块沉淀的协作"
	}
	root := Node{ID: "n1", Type: "keypoint", Title: "项目定位", Layer: 0, X: 0, Y: -20, Z: 0, Status: "pending", Prompt: mm.Positioning}
	mm.Nodes = append(mm.Nodes, root)
	mm.Edges = append(mm.Edges, Edge{From: "", To: "n1", Label: "根"})
	add := func(n Node, from, label string) {
		if n.Status == "" {
			n.Status = "pending"
		}
		mm.Edges = append(mm.Edges, Edge{From: from, To: n.ID, Label: label})
		mm.Nodes = append(mm.Nodes, n)
	}
	add(Node{ID: "n2", ParentID: "n1", Type: "keypoint", Title: "目标拆解", Layer: 1, X: -280, Y: 80, Prompt: "拆解目标、约束与交付物"}, "n1", "拆解")
	add(Node{ID: "n3", ParentID: "n1", Type: "prompt", Title: "提示词与约束", Layer: 1, X: 260, Y: 80, Prompt: "写清任务目标、输入、输出格式与禁止项"}, "n1", "提示词")
	add(Node{ID: "n14", ParentID: "n1", Type: "context", Title: "参考上下文", Layer: 1, X: -20, Y: 80, Prompt: "汇集项目文档、关键节点输出与外部资料", Sources: []string{"doc"}}, "n1", "上下文")
	add(Node{ID: "n15", ParentID: "n14", Type: "fetch", Title: "资料抓取", Layer: 1, X: -380, Y: 180, Prompt: "抓取外部网页正文并作为参考上下文", FetchMode: "text"}, "n14", "抓取")
	add(Node{ID: "n4", ParentID: "n3", Type: "agent", Title: "规划智能体", Layer: 2, Runtime: "local", Skill: "planner", X: 0, Y: 180, Prompt: "把目标拆成可执行步骤并标出依赖", Tools: []string{"tm.context", "tm.list_nodes"}}, "n3", "执行")
	add(Node{ID: "n5", ParentID: "n3", Type: "agent", Title: "写作智能体", Layer: 2, Runtime: "gateway", Skill: "writer", X: 300, Y: 180, Prompt: "按大纲撰写、扩写与润色", Tools: []string{"tm.context", "tm.doc.read"}}, "n3", "执行")
	add(Node{ID: "n18", ParentID: "n3", Type: "config", Title: "模型与运行配置", Layer: 2, X: 540, Y: 80, Config: map[string]string{"model": "在节点检查器绑定平台智能体", "maxRounds": "6", "sandbox": "local-sandbox"}}, "n3", "配置")
	add(Node{ID: "n16", ParentID: "n5", Type: "tool", Title: "工具：文档读取", Layer: 2, ServerID: "builtin", Tool: "tm.doc.read", Args: map[string]interface{}{"limit": 2000}, X: 60, Y: 290}, "n5", "工具")
	add(Node{ID: "n17", ParentID: "n5", Type: "tool", Title: "工具：上下文构建", Layer: 2, ServerID: "builtin", Tool: "tm.context", X: 560, Y: 290}, "n5", "工具")
	add(Node{ID: "n6", ParentID: "n4", Type: "collab", Title: "并行协作分工", Layer: 3, X: -380, Y: 290, Prompt: "拆分并行子任务与消息总线"}, "n4", "并行")
	add(Node{ID: "n7", ParentID: "n5", Type: "collab", Title: "交叉汇总", Layer: 3, X: 340, Y: 390, Prompt: "汇总多智能体输出并去重"}, "n5", "汇总")
	add(Node{ID: "n19", ParentID: "n7", Type: "run", Title: "汇总智能体任务", Layer: 3, X: 570, Y: 390, Runtime: "local", Prompt: "基于各智能体回显生成交叉汇总结论", Tools: []string{"tm.context", "tm.list_nodes"}}, "n7", "运行")
	add(Node{ID: "n8", ParentID: "n7", Type: "review", Title: "复核与审计", Layer: 4, X: 120, Y: 390, Prompt: "核查事实、权限与风险，标注未确认项"}, "n7", "复核")
	add(Node{ID: "n9", ParentID: "n8", Type: "choice", Title: "人工 A/B 选择", Layer: 5, Options: []string{"A 保守方案", "B 激进方案"}, X: -100, Y: 490}, "n8", "决策")
	add(Node{ID: "n10", ParentID: "n9", Type: "output", Title: "总结", Layer: 6, X: -340, Y: 590, Prompt: "汇总结论与下一步"}, "n9", "通过")
	add(Node{ID: "n11", ParentID: "n9", Type: "module", Title: "模块沉淀", Layer: 7, X: -40, Y: 590, Prompt: "沉淀可复用产物"}, "n9", "通过")
	add(Node{ID: "n12", ParentID: "n9", Type: "keypoint", Title: "后续开发", Layer: 8, X: 260, Y: 590, Prompt: "后续迭代与待办"}, "n9", "通过")
	add(Node{ID: "n13", ParentID: "n1", Type: "system", Title: "TarsSecureGuard 网关", Layer: 2, SystemID: "gateway", X: 560, Y: -20}, "n1", "系统")
	return mm
}

func DefaultCatalog() []SystemEntry {
	return []SystemEntry{
		{ID: "career/persona", Name: "职业系统", Functions: []string{"列出职业", "选择职业", "导入网关职业", "同步差异"}, Callers: []string{"UI 按钮", "API 路由", "MCP"}, Roles: []string{"user", "team_lead"}, Runtime: "本机", Status: "ready"},
		{ID: "editor", Name: "文档编辑器", Functions: []string{"Markdown 编辑", "富文本块", "Word 导入导出", "附件", "修订历史"}, Callers: []string{"UI 按钮", "API 路由"}, Roles: []string{"user", "guest"}, Runtime: "本机", Status: "ready"},
		{ID: "mindmap", Name: "3D 分层导图", Functions: []string{"9 层布局", "新建/导入/导出", "节点补丁", "校验", "回正"}, Callers: []string{"UI 按钮", "API 路由", "Shell"}, Roles: []string{"user", "agent"}, Runtime: "本机", Status: "ready"},
		{ID: "timeline", Name: "可拖动时间轴", Functions: []string{"重排事件", "里程碑开关", "心跳写入"}, Callers: []string{"UI 按钮", "API 路由"}, Roles: []string{"user"}, Runtime: "本机", Status: "ready"},
		{ID: "groups", Name: "小群协作", Functions: []string{"建群", "成员", "绑定节点", "群命令 /node /update /run", "系统通知"}, Callers: []string{"UI 按钮", "群命令", "API 路由"}, Roles: []string{"user", "agent"}, Runtime: "本机", Status: "ready"},
		{ID: "agent-bus", Name: "智能体总线", Functions: []string{"模板部署", "任务派发", "回执汇总"}, Callers: []string{"UI 按钮", "API 路由", "MCP"}, Roles: []string{"agent", "team_lead"}, Runtime: "本机/跨设备", Status: "ready"},
		{ID: "connectors", Name: "连接器", Functions: []string{"配置", "掩码查看", "探活"}, Callers: []string{"UI 按钮", "API 路由"}, Roles: []string{"admin", "user"}, Runtime: "本机/云端", Status: "ready"},
		{ID: "gateway", Name: "TarsSecureGuard 网关", Functions: []string{"身份复用", "导图同步", "职业同步", "设备与智能体发现"}, Callers: []string{"UI 按钮", "API 路由", "网关嵌入"}, Roles: []string{"admin"}, Runtime: "跨设备", Status: "optional"},
		{ID: "mesh", Name: "设备组网", Functions: []string{"设备上线/离线心跳", "跨设备派发"}, Callers: []string{"网关"}, Roles: []string{"admin"}, Runtime: "跨设备", Status: "optional"},
		{ID: "security", Name: "权限与审计", Functions: []string{"角色校验", "审计记录", "密钥掩码", "轮换提示"}, Callers: []string{"API 路由", "群命令"}, Roles: []string{"admin", "global_admin", "verifier"}, Runtime: "本机", Status: "ready"},
	}
}

type SystemEntry struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Functions []string `json:"functions"`
	Callers   []string `json:"callers"`
	Roles     []string `json:"roles"`
	Runtime   string   `json:"runtime"`
	Status    string   `json:"status"`
}

// Persona 与 TarsSecureGuard persona.go 的字段对齐（内嵌副本，可经 /api/personas/import 同步）。
type Persona struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Description        string   `json:"description"`
	DefaultModules     []string `json:"defaultModules"`
	DefaultConnectors  []string `json:"defaultConnectors"`
	DefaultMCPTools    []string `json:"defaultMCPTools"`
	PreferredProviders []string `json:"preferredProviders"`
	MemoryPrompt       string   `json:"memoryPrompt"`
}

func BuiltinPersonas() []Persona {
	return []Persona{
		{"student", "学生", "学习规划、错题整理与知识卡片", []string{"editor", "mindmap", "groups"}, []string{"openai"}, []string{"mindmap"}, []string{"openai", "deepseek"}, "用简洁的例子解释概念，鼓励提问"},
		{"writer", "写作者", "长文写作、大纲扩写与润色", []string{"editor", "mindmap", "timeline"}, []string{"openai", "lobehub"}, []string{"mindmap", "docx"}, []string{"openai", "anthropic"}, "保留作者口吻，少用套话"},
		{"developer", "开发者", "技术方案、代码审阅与排障", []string{"editor", "mindmap", "mcp"}, []string{"tsg", "openai"}, []string{"shell", "mindmap", "mcp"}, []string{"openai", "deepseek"}, "先给可验证的最小步骤，再解释"},
		{"researcher", "研究者", "资料调研、对照阅读与引用整理", []string{"editor", "mindmap", "timeline"}, []string{"openai"}, []string{"search", "mindmap"}, []string{"openai"}, "区分事实、推断与未知"},
		{"general", "通用", "日常写作与编排的默认配置", []string{"editor", "mindmap", "groups"}, []string{"tsg"}, []string{"mindmap"}, []string{"openai"}, "先确认目标，再分步推进"},
	}
}

type AgentTemplate struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	PersonaID     string   `json:"personaId"`
	SystemPrompt  string   `json:"systemPrompt"`
	Skills        []string `json:"skills"`
	ToolWhitelist []string `json:"toolWhitelist"`
	Sandbox       string   `json:"sandbox"` // local-sandbox / gateway-bridge / remote-openai
	Connector     string   `json:"connector"`
}

func AgentTemplates() []AgentTemplate {
	return []AgentTemplate{
		{"planner", "规划智能体", "general", "把目标拆成可执行步骤，标出依赖与验收标准。", []string{"outline", "plan"}, []string{"mindmap.read", "timeline.reorder"}, "local-sandbox", "tsg"},
		{"writer", "写作智能体", "writer", "按大纲撰写与润色，保留作者口吻。", []string{"draft", "polish"}, []string{"doc.read", "doc.write"}, "local-sandbox", "openai"},
		{"researcher", "研究智能体", "researcher", "查证事实并给出处，区分事实与推断。", []string{"search", "cite"}, []string{"doc.read"}, "gateway-bridge", "tsg"},
		{"coder", "代码智能体", "developer", "给出最小可验证改动与测试命令。", []string{"code", "review"}, []string{"doc.read", "doc.write", "shell.readonly"}, "local-sandbox", "openai"},
		{"auditor", "审计智能体", "general", "复核风险、权限与合规项。", []string{"audit"}, []string{"audit.read"}, "local-sandbox", "tsg"},
		{"ops", "运维智能体", "developer", "关注心跳、任务进度与失败重试。", []string{"ops", "monitor"}, []string{"timeline.reorder", "bus.publish"}, "gateway-bridge", "tsg"},
	}
}

type Connector struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"` // tsg / workbuddy / lobehub / openai / mcp-stdio / mcp-http
	Name      string `json:"name"`
	BaseURL   string `json:"baseUrl"`
	KeyMasked string `json:"keyMasked,omitempty"`
	Status    string `json:"status"` // configured / reachable / unreachable
	LastProbe string `json:"lastProbe,omitempty"`
	LastError string `json:"lastError,omitempty"`
}

type Group struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind"` // friends / project / agents
	ProjectID  string   `json:"projectId,omitempty"`
	Members    []Member `json:"members"`
	BoundNodes []string `json:"boundNodes"`
	CreatedAt  string   `json:"createdAt"`
}

type Member struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"` // user / agent
	Role   string `json:"role"`
	Online bool   `json:"online"`
}

type Message struct {
	ID       string `json:"id"`
	GroupID  string `json:"groupId"`
	From     string `json:"from"`
	FromName string `json:"fromName"`
	Role     string `json:"role"`
	Kind     string `json:"kind"` // chat / system / command / receipt
	Text     string `json:"text"`
	At       string `json:"at"`
	Action   string `json:"action,omitempty"`
	ResultOK *bool  `json:"resultOk,omitempty"`
}

type RunTask struct {
	ID        string `json:"id"`
	From      string `json:"from"`
	To        string `json:"to"`
	NodeID    string `json:"nodeId"`
	Status    string `json:"status"` // dispatched / acked
	CreatedAt string `json:"createdAt"`
	AckAt     string `json:"ackAt,omitempty"`
	Note      string `json:"note,omitempty"`
}

type Agent struct {
	ID            string   `json:"id"`
	TemplateID    string   `json:"templateId"`
	Name          string   `json:"name"`
	PersonaID     string   `json:"personaId"`
	SystemPrompt  string   `json:"systemPrompt"`
	Skills        []string `json:"skills"`
	ToolWhitelist []string `json:"toolWhitelist"`
	Sandbox       string   `json:"sandbox"`
	Connector     string   `json:"connector"`
	Status        string   `json:"status"` // deployed / acked
	CreatedAt     string   `json:"createdAt"`
}

type Revision struct {
	Rev             int    `json:"rev"`
	At              string `json:"at"`
	Kind            string `json:"kind"`
	Summary         string `json:"summary"`
	By              string `json:"by"`
	Doc             string `json:"doc,omitempty"`
	DocVersion      int    `json:"docVersion"`
	MindmapVersion  int    `json:"mindmapVersion"`
	TimelineVersion int    `json:"timelineVersion"`
}

type AuditEntry struct {
	ID     string `json:"id"`
	At     string `json:"at"`
	Actor  string `json:"actor"`
	Role   string `json:"role"`
	Action string `json:"action"`
	Target string `json:"target"`
	Detail string `json:"detail,omitempty"`
	OK     bool   `json:"ok"`
}
