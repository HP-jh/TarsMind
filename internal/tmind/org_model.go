package tmind

import (
	"encoding/json"
	"strings"
	"time"
)

// v0.6.0 人机协作组织（Mission / Org）：
// 参考 Matrix 的目标驱动多智能体组织设计——CEO 智能体把一个目标拆成动态部门、
// Agential OKR 与任务链；部门是上下文隔离边界，共享文件系统承载跨部门交接；
// 每个任务都要提交可验证证据并由复核者（或自动校验）判定；人类在计划审批、
// 人工关口与指令通道中与 AI 共同治理，而不是替智能体写死计划。

const (
	OrgPhaseAwaiting  = "awaiting_approval"
	OrgPhaseActive    = "active"
	OrgPhasePaused    = "paused"
	OrgPhaseCompleted = "completed"

	OrgTaskPending    = "pending"
	OrgTaskReady      = "ready"
	OrgTaskRunning    = "running"
	OrgTaskNeedsHuman = "needs_human"
	OrgTaskDone       = "done"
	OrgTaskFailed     = "failed"
	OrgTaskBlocked    = "blocked"
	OrgTaskSkipped    = "skipped"

	OrgMaxDepartments = 8
	OrgMaxObjectives  = 12
	OrgMaxTasks       = 24
	OrgMaxArtifactLen = 256 << 10
	OrgMaxCycles      = 40
	OrgMaxDirectives  = 100
)

type OrgState struct {
	Version        int               `json:"version"`
	Mode           string            `json:"mode,omitempty"` // v0.7.0 协作模式：co_ceo / human_ceo / ai_ceo / advisor
	ModeChangedAt  string            `json:"modeChangedAt,omitempty"`
	Goal           string            `json:"goal"`
	Charter        string            `json:"charter,omitempty"`
	Phase          string            `json:"phase"`
	CeoAgentID     string            `json:"ceoAgentId"`
	AgentPool      []string          `json:"agentPool"`
	AutoReplan     bool              `json:"autoReplan"`
	AutoApprove    bool              `json:"autoApprove"`
	Running        bool              `json:"running,omitempty"`
	ActiveCycleID  string            `json:"activeCycleId,omitempty"`
	CycleCount     int               `json:"cycleCount"`
	PlanSummary    string            `json:"planSummary,omitempty"`
	LastReplanNote string            `json:"lastReplanNote,omitempty"`
	PlanNotes      []string          `json:"planNotes,omitempty"`
	SyncError      string            `json:"syncError,omitempty"`
	GroupID        string            `json:"groupId,omitempty"`
	MapBranchID    string            `json:"mapBranchId,omitempty"`
	MapNodes       map[string]string `json:"mapNodes,omitempty"`
	TokensIn       int               `json:"tokensIn"`
	TokensOut      int               `json:"tokensOut"`
	CostUSD        float64           `json:"costUsd"`
	Departments    []OrgDepartment   `json:"departments"`
	Objectives     []OrgObjective    `json:"objectives"`
	Tasks          []OrgTask         `json:"tasks"`
	Decisions      []OrgDecision     `json:"decisions"`
	Directives     []OrgDirective    `json:"directives"`
	Artifacts      []OrgArtifact     `json:"artifacts"`
	Cycles         []OrgCycle        `json:"cycles"`
	Scorecards     []OrgScorecard    `json:"scorecards"`
	CreatedAt      string            `json:"createdAt"`
	UpdatedAt      string            `json:"updatedAt"`
}

type OrgDepartment struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Mission         string   `json:"mission"`
	Charter         string   `json:"charter,omitempty"`
	LeadAgentID     string   `json:"leadAgentId"`
	WorkerAgentIDs  []string `json:"workerAgentIds,omitempty"`
	Tools           []string `json:"tools,omitempty"`
	SharedDir       string   `json:"sharedDir"`
	Status          string   `json:"status"` // active / paused / done
	ContextIsolated bool     `json:"contextIsolated"`
	CreatedAt       string   `json:"createdAt"`
}

type OrgKeyResult struct {
	ID      string  `json:"id"`
	Title   string  `json:"title"`
	Metric  string  `json:"metric,omitempty"`
	Target  string  `json:"target,omitempty"`
	Current float64 `json:"current,omitempty"`
	Numeric bool    `json:"numeric,omitempty"`
	Status  string  `json:"status"` // pending / on_track / done
}

type OrgObjective struct {
	ID           string         `json:"id"`
	DepartmentID string         `json:"departmentId"`
	Title        string         `json:"title"`
	Why          string         `json:"why,omitempty"`
	Progress     int            `json:"progress"` // 0..100，由任务完成度推导
	Status       string         `json:"status"`   // pending / active / done
	KeyResults   []OrgKeyResult `json:"keyResults"`
}

type OrgProof struct {
	Kind   string `json:"kind"` // output / artifact / review / check / human
	Label  string `json:"label"`
	Path   string `json:"path,omitempty"`
	Passed bool   `json:"passed"`
	Note   string `json:"note,omitempty"`
	At     string `json:"at"`
}

type OrgTask struct {
	ID               string                   `json:"id"`
	ObjectiveID      string                   `json:"objectiveId"`
	DepartmentID     string                   `json:"departmentId"`
	Title            string                   `json:"title"`
	Description      string                   `json:"description"`
	AssigneeAgentID  string                   `json:"assigneeAgentId"`
	ReviewerAgentID  string                   `json:"reviewerAgentId,omitempty"`
	Status           string                   `json:"status"`
	DependsOn        []string                 `json:"dependsOn,omitempty"`
	Priority         int                      `json:"priority"`
	HumanGate        bool                     `json:"humanGate"`
	DecisionQuestion string                   `json:"decisionQuestion,omitempty"`
	DecisionOptions  []string                 `json:"decisionOptions,omitempty"`
	DecisionID       string                   `json:"decisionId,omitempty"`
	DecisionNote     string                   `json:"decisionNote,omitempty"`
	ExpectedProof    []string                 `json:"expectedProof,omitempty"`
	Result           string                   `json:"result,omitempty"`
	Proofs           []OrgProof               `json:"proofs,omitempty"`
	ArtifactIDs      []string                 `json:"artifactIds,omitempty"`
	ReviewStatus     string                   `json:"reviewStatus,omitempty"` // passed / failed / auto_pass / error
	ReviewScore      int                      `json:"reviewScore,omitempty"`
	ReviewNote       string                   `json:"reviewNote,omitempty"`
	Attempts         int                      `json:"attempts"`
	MaxAttempts      int                      `json:"maxAttempts"`
	Error            string                   `json:"error,omitempty"`
	Steps            []map[string]interface{} `json:"steps,omitempty"`
	TokensIn         int                      `json:"tokensIn,omitempty"`
	TokensOut        int                      `json:"tokensOut,omitempty"`
	CostUSD          float64                  `json:"costUsd,omitempty"`
	DurationMs       int64                    `json:"durationMs,omitempty"`
	LastCycleID      string                   `json:"lastCycleId,omitempty"`
	CreatedBy        string                   `json:"createdBy,omitempty"`
	CreatedAt        string                   `json:"createdAt"`
	StartedAt        string                   `json:"startedAt,omitempty"`
	FinishedAt       string                   `json:"finishedAt,omitempty"`
}

type OrgDecision struct {
	ID             string   `json:"id"`
	TaskID         string   `json:"taskId"`
	Question       string   `json:"question"`
	Options        []string `json:"options"`
	Recommendation string   `json:"recommendation,omitempty"`
	Status         string   `json:"status"` // pending / resolved
	Choice         string   `json:"choice,omitempty"`
	Note           string   `json:"note,omitempty"`
	DecidedBy      string   `json:"decidedBy,omitempty"`
	DecidedAt      string   `json:"decidedAt,omitempty"`
	CreatedAt      string   `json:"createdAt"`
}

type OrgDirective struct {
	ID            string `json:"id"`
	Text          string `json:"text"`
	By            string `json:"by,omitempty"`
	At            string `json:"at"`
	Consumed      bool   `json:"consumed,omitempty"`
	ConsumedCycle int    `json:"consumedCycle,omitempty"`
}

type OrgArtifact struct {
	ID           string `json:"id"`
	TaskID       string `json:"taskId,omitempty"`
	DepartmentID string `json:"departmentId,omitempty"`
	Name         string `json:"name"`
	Path         string `json:"path"`
	Kind         string `json:"kind,omitempty"`
	Size         int    `json:"size"`
	SHA256       string `json:"sha256,omitempty"`
	Summary      string `json:"summary,omitempty"`
	CreatedBy    string `json:"createdBy,omitempty"`
	At           string `json:"at"`
}

type OrgCycle struct {
	ID          string   `json:"id"`
	Number      int      `json:"number"`
	Mode        string   `json:"mode,omitempty"` // normal / replan
	Status      string   `json:"status"`         // running / completed / failed
	StartedAt   string   `json:"startedAt"`
	FinishedAt  string   `json:"finishedAt,omitempty"`
	TaskIDs     []string `json:"taskIds,omitempty"`
	Done        int      `json:"done"`
	Failed      int      `json:"failed"`
	NeedsHuman  int      `json:"needsHuman"`
	Retry       int      `json:"retry,omitempty"`
	ValuePoints int      `json:"valuePoints"`
	TokensIn    int      `json:"tokensIn,omitempty"`
	TokensOut   int      `json:"tokensOut,omitempty"`
	CostUSD     float64  `json:"costUsd,omitempty"`
	Note        string   `json:"note,omitempty"`
	ReplanNote  string   `json:"replanNote,omitempty"`
	Error       string   `json:"error,omitempty"`
}

type OrgScorecard struct {
	Cycle            int     `json:"cycle"`
	CycleID          string  `json:"cycleId,omitempty"`
	ValuePoints      int     `json:"valuePoints"`
	DeliveredTasks   int     `json:"deliveredTasks"`
	ProofCount       int     `json:"proofCount"`
	HumanDecisions   int     `json:"humanDecisions"`
	TokensIn         int     `json:"tokensIn"`
	TokensOut        int     `json:"tokensOut"`
	CostUSD          float64 `json:"costUsd,omitempty"`
	VPTD             float64 `json:"vptd,omitempty"` // 每 1 美元交付的价值点（仅配置模型单价时计算）
	ValuePer1KTokens float64 `json:"valuePer1kTokens,omitempty"`
	Note             string  `json:"note,omitempty"`
	At               string  `json:"at"`
}

// OrgPlanRequest 是 POST /api/projects/{id}/org/plan 的请求体。
type OrgPlanRequest struct {
	Goal        string   `json:"goal"`
	Mode        string   `json:"mode,omitempty"` // 协作模式；不传时沿用现有组织模式或默认 co_ceo
	CeoAgentID  string   `json:"ceoAgentId"`
	AgentIDs    []string `json:"agentIds"`
	Instruction string   `json:"instruction"`
	AutoApprove *bool    `json:"autoApprove,omitempty"` // 不传时按协作模式默认值
	AutoReplan  *bool    `json:"autoReplan,omitempty"`
	Charter     string   `json:"charter"`
}

type OrgCycleRequest struct {
	Parallel     int    `json:"parallel"`
	Instruction  string `json:"instruction"`
	AutoContinue bool   `json:"autoContinue,omitempty"` // AI CEO 自动连续推进（最多 MaxCycles 轮）
	MaxCycles    int    `json:"maxCycles,omitempty"`
}

type OrgModeRequest struct {
	Mode          string `json:"mode"`
	ApplyDefaults *bool  `json:"applyDefaults,omitempty"`
}

type OrgReplanRequest struct {
	Instruction string `json:"instruction"`
}

type OrgDirectiveRequest struct {
	Text string `json:"text"`
}

type OrgDecisionRequest struct {
	Choice string `json:"choice"`
	Note   string `json:"note"`
}

// OrgTaskPatch 是人类对单个协作任务的直接调整（改派、改状态、加说明等）。
type OrgTaskPatch struct {
	Title            *string   `json:"title,omitempty"`
	Description      *string   `json:"description,omitempty"`
	AssigneeAgentID  *string   `json:"assigneeAgentId,omitempty"`
	ReviewerAgentID  *string   `json:"reviewerAgentId,omitempty"`
	Priority         *int      `json:"priority,omitempty"`
	HumanGate        *bool     `json:"humanGate,omitempty"`
	DecisionQuestion *string   `json:"decisionQuestion,omitempty"`
	DecisionNote     *string   `json:"decisionNote,omitempty"`
	ExpectedProof    *[]string `json:"expectedProof,omitempty"`
	Status           *string   `json:"status,omitempty"`
	ReviewNote       *string   `json:"reviewNote,omitempty"`
	MaxAttempts      *int      `json:"maxAttempts,omitempty"`
}

type OrgTakeoverRequest struct {
	Note string `json:"note"`
}

type OrgActionResponse struct {
	OK    bool      `json:"ok"`
	Org   *OrgState `json:"org,omitempty"`
	Task  *OrgTask  `json:"task,omitempty"`
	Cycle *OrgCycle `json:"cycle,omitempty"`
	Note  string    `json:"note,omitempty"`
	Error string    `json:"error,omitempty"`
}

func cloneOrgState(o OrgState) OrgState {
	b, _ := json.Marshal(o)
	var out OrgState
	_ = json.Unmarshal(b, &out)
	return out
}

func cloneOrgStatePtr(o *OrgState) *OrgState {
	if o == nil {
		return nil
	}
	c := cloneOrgState(*o)
	return &c
}

func newEmptyOrgState() OrgState {
	return OrgState{
		Version: 1, Phase: OrgPhaseAwaiting, Departments: []OrgDepartment{}, Objectives: []OrgObjective{},
		Tasks: []OrgTask{}, Decisions: []OrgDecision{}, Directives: []OrgDirective{}, Artifacts: []OrgArtifact{},
		Cycles: []OrgCycle{}, Scorecards: []OrgScorecard{}, PlanNotes: []string{}, MapNodes: map[string]string{},
		AgentPool: []string{}, CreatedAt: Now(), UpdatedAt: Now(),
	}
}

func orgFindDept(o *OrgState, id string) *OrgDepartment {
	if o == nil {
		return nil
	}
	for i := range o.Departments {
		if o.Departments[i].ID == id {
			return &o.Departments[i]
		}
	}
	return nil
}

func orgFindObjective(o *OrgState, id string) *OrgObjective {
	if o == nil {
		return nil
	}
	for i := range o.Objectives {
		if o.Objectives[i].ID == id {
			return &o.Objectives[i]
		}
	}
	return nil
}

func orgFindTask(o *OrgState, id string) *OrgTask {
	if o == nil {
		return nil
	}
	for i := range o.Tasks {
		if o.Tasks[i].ID == id {
			return &o.Tasks[i]
		}
	}
	return nil
}

func orgFindTaskByTitle(o *OrgState, title string) *OrgTask {
	if o == nil {
		return nil
	}
	for i := range o.Tasks {
		if strings.EqualFold(strings.TrimSpace(o.Tasks[i].Title), strings.TrimSpace(title)) {
			return &o.Tasks[i]
		}
	}
	return nil
}

func orgFindDecision(o *OrgState, id string) *OrgDecision {
	if o == nil {
		return nil
	}
	for i := range o.Decisions {
		if o.Decisions[i].ID == id {
			return &o.Decisions[i]
		}
	}
	return nil
}

func orgFindArtifact(o *OrgState, id string) *OrgArtifact {
	if o == nil {
		return nil
	}
	for i := range o.Artifacts {
		if o.Artifacts[i].ID == id {
			return &o.Artifacts[i]
		}
	}
	return nil
}

func orgSnippet(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func orgStripFences(s string) string {
	t := strings.TrimSpace(s)
	if strings.HasPrefix(t, "```") {
		if i := strings.Index(t, "\n"); i >= 0 {
			t = t[i+1:]
		}
		if j := strings.LastIndex(t, "```"); j >= 0 {
			t = t[:j]
		}
	}
	return strings.TrimSpace(t)
}

// extractJSONObject 从模型回复中提取最外层 JSON 对象（容忍前后说明文字与 ```json 围栏）。
func extractJSONObject(s string) string {
	t := orgStripFences(s)
	start := strings.IndexAny(t, "{")
	if start < 0 {
		return ""
	}
	depth := 0
	inStr := false
	esc := false
	for i := start; i < len(t); i++ {
		c := t[i]
		if inStr {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return t[start : i+1]
			}
		}
	}
	return ""
}

func orgNow() string { return time.Now().Format(time.RFC3339) }
