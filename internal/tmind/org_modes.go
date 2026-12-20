package tmind

import (
	"errors"
	"strings"
)

// org_modes.go —— v0.7.0 公司协作模式：
// 同一个协作组织内核，根据“谁定战略、谁拍板、谁执行”切换为四种模式，
// 并通过规划/复盘提示词、默认审批与复盘策略、UI 角色标签、自动推进能力真实生效。

const (
	OrgModeCoCEO    = "co_ceo"    // 人机联合 CEO（默认）
	OrgModeHumanCEO = "human_ceo" // 人类 CEO 主持
	OrgModeAICEO    = "ai_ceo"    // AI CEO 自主经营
	OrgModeAdvisor  = "advisor"   // AI 幕僚 / 顾问
)

type OrgModeSpec struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Icon               string `json:"icon"`
	Tagline            string `json:"tagline"`
	Description        string `json:"description"`
	CeoRole            string `json:"ceoRole"`
	HumanRole          string `json:"humanRole"`
	StrategyOwner      string `json:"strategyOwner"`
	DecisionOwner      string `json:"decisionOwner"`
	ApprovalHint       string `json:"approvalHint"`
	DefaultAutoApprove bool   `json:"defaultAutoApprove"`
	DefaultAutoReplan  bool   `json:"defaultAutoReplan"`
	AutoRunAllowed     bool   `json:"autoRunAllowed"`
	MaxAutoCycles      int    `json:"maxAutoCycles,omitempty"`
	Color              string `json:"color"`
	PlanDirective      string `json:"-"`
	ReplanDirective    string `json:"-"`
	WorkerDirective    string `json:"-"`
}

var orgModeSpecs = []OrgModeSpec{
	{
		ID: OrgModeCoCEO, Name: "人机联合 CEO", Icon: "🤝", Color: "blue",
		Tagline:     "你与 AI 联合定战略，人类拍板",
		Description: "AI CEO 提出 2–3 条战略路径、推荐理由与关键押注；人类在计划审批、人工关口与指令通道中共同决策。默认人工审批、关键选择必须过人类关口，周期后自动复盘。",
		CeoRole:     "联合 CEO（AI）", HumanRole: "联合 CEO（人类）· 最终拍板", StrategyOwner: "人类 + AI 共创", DecisionOwner: "人类拍板 / 人工关口",
		ApprovalHint: "默认停在待审批，计划审批后开工", DefaultAutoApprove: false, DefaultAutoReplan: true,
		PlanDirective:   "当前协作模式是【人机联合 CEO】。你必须先给人类提供战略选择，而不是只给一份黑盒计划：在 planSummary 中给出 2–3 条战略路径、推荐方案与理由，在 charter/任务中明确关键押注；凡方向、预算、对外发布、重大取舍的任务一律 humanGate=true，把决定权交给人类。计划默认停在待人类审批。",
		ReplanDirective: "当前是人机联合 CEO 模式：复盘时说明需要人类拍板的取舍，新增任务若改变既定方向或涉及对外承诺，请设 humanGate=true；不要绕开人类推翻既定战略。",
		WorkerDirective: "当前组织采用人机联合 CEO 模式：人类审批与人工关口决策具有最高优先级，执行时严格遵守人类决策与章程边界。",
	},
	{
		ID: OrgModeHumanCEO, Name: "人类 CEO 主持", Icon: "👑", Color: "amber",
		Tagline:     "你来掌舵，AI 幕僚团队拆解并执行",
		Description: "人类是最终 CEO，AI CEO 角色转为幕僚长 / COO：按你给出的目标、章程与指令做拆解、执行和取证，不自行改变战略方向。默认人工审批、不自动复盘，方向与预算等关键选择必须由你拍板。",
		CeoRole:     "幕僚长 / COO（AI）", HumanRole: "CEO（人类）· 最终决策者", StrategyOwner: "人类", DecisionOwner: "人类",
		ApprovalHint: "默认人工审批；不自动复盘，方向变化需人类确认", DefaultAutoApprove: false, DefaultAutoReplan: false,
		PlanDirective:   "当前协作模式是【人类 CEO 主持】。人类才是最终 CEO，你的角色是幕僚长 / COO：不得自行改变战略方向或替人类做重大取舍，只把人类给出的目标、章程与补充要求拆成可执行任务链并安排执行与取证。planSummary 说明“执行方案、依赖与风险”，不要替人类宣布战略结论；凡方向、预算、人事、对外发布、产品取舍等关键事项一律 humanGate=true，并给出 2–3 个备选与建议。",
		ReplanDirective: "当前是人类 CEO 主持模式：你只做执行复盘与建议，不自行改变战略方向；新增任务如涉及方向变化、预算或对外动作必须 humanGate=true。不要让 AI 自称战略决策者。",
		WorkerDirective: "当前组织采用人类 CEO 主持模式：人类目标与指令是最高优先级，AI 只负责拆解与执行，不要自行扩展成新的战略方向。",
	},
	{
		ID: OrgModeAICEO, Name: "AI CEO 自主经营", Icon: "🚀", Color: "purple",
		Tagline:     "AI 主导战略、执行与复盘，你看证据和关口",
		Description: "AI CEO 自主制定战略、组队、推进周期并复盘；默认跳过计划审批、开启自动复盘，可一键自动连续推进最多 3 轮（遇人工关口 / 失败 / 暂停即停）。人类保留暂停、指令、改派、接管与关键风险关口。",
		CeoRole:     "CEO（AI 自主经营）", HumanRole: "董事长 / 观察者（人类）", StrategyOwner: "AI", DecisionOwner: "AI（不可逆/超预算事项留人类关口）",
		ApprovalHint: "默认自动批准计划并开启自动复盘，可直接开工", DefaultAutoApprove: true, DefaultAutoReplan: true, AutoRunAllowed: true, MaxAutoCycles: 3,
		PlanDirective:   "当前协作模式是【AI CEO 自主经营】。你拥有战略与经营自主权：直接制定完整战略、组织与任务计划并准备立即执行，不要写“等待人类决定战略”。减少不必要的人工关口，只在真正不可逆、需要外部承诺、预算超限或高风险的事项上设 humanGate=true；在 planSummary 中给出战略判断、路线、节奏与风险控制。",
		ReplanDirective: "当前是 AI CEO 自主经营模式：自主决定追加或调整任务，保持 OKR 与战略对齐；只有不可逆/外部承诺/预算超限/高风险事项才设 humanGate=true，其余任务直接推进。",
		WorkerDirective: "当前组织采用 AI CEO 自主经营模式：在章程与人类指令边界内自主完成目标，遇到不可逆或超出授权的决定写入结果并标记风险，不要编造已完成。",
	},
	{
		ID: OrgModeAdvisor, Name: "AI 幕僚 / 顾问", Icon: "🧭", Color: "teal",
		Tagline:     "AI 只出诊断、方案对比和建议，不替你拍板",
		Description: "AI 只做现状诊断、知识库研判、方案对比与决策备忘录：给出选项、证据、风险与推荐，但不代替人类决策，也不主动设计对外执行动作。默认人工审批、不自动复盘，所有方向性决策设人类关口。",
		CeoRole:     "幕僚长 / 顾问（AI）", HumanRole: "决策者（人类）", StrategyOwner: "AI 提供建议，人类决定", DecisionOwner: "人类",
		ApprovalHint: "默认人工审批；交付以分析/决策备忘为主，不自动复盘", DefaultAutoApprove: false, DefaultAutoReplan: false,
		PlanDirective:   "当前协作模式是【AI 幕僚 / 顾问】。你不代替人类决策，也不主动设计对外发布、采购、人事任免、资金划拨等执行动作；计划应围绕知识检索、现状诊断、2–3 个方案对比、风险清单与推荐建议来组织，任务产出以决策备忘 / 分析报告 / 证据清单为主。planSummary 给出核心判断与建议方案，所有方向性取舍一律 humanGate=true，让人类做最终决定。",
		ReplanDirective: "当前是 AI 幕僚 / 顾问模式：复盘只补充分析、验证与方案对比建议，不设计对外执行动作；让人类做最终决策，方向性事项设 humanGate=true。",
		WorkerDirective: "当前组织采用 AI 幕僚 / 顾问模式：只做分析、论证、方案对比与决策备忘，不要执行对外发布、采购、人事或资金动作；明确标注假设与信息缺口。",
	},
}

func orgParseMode(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", OrgModeCoCEO, "co-ceo", "collab", "co":
		return OrgModeCoCEO, true
	case OrgModeHumanCEO, "human", "human-ceo", "ceo_human":
		return OrgModeHumanCEO, true
	case OrgModeAICEO, "ai", "ai-ceo", "autonomous":
		return OrgModeAICEO, true
	case OrgModeAdvisor, "advise", "consultant", "staff", "advisory":
		return OrgModeAdvisor, true
	}
	return OrgModeCoCEO, false
}

func orgNormalizeMode(m string) string {
	if norm, ok := orgParseMode(m); ok {
		return norm
	}
	return OrgModeCoCEO
}

func orgModeSpec(mode string) OrgModeSpec {
	mode = orgNormalizeMode(mode)
	for _, sp := range orgModeSpecs {
		if sp.ID == mode {
			return sp
		}
	}
	return orgModeSpecs[0]
}

func orgModeOf(o *OrgState) string {
	if o == nil {
		return OrgModeCoCEO
	}
	return orgNormalizeMode(o.Mode)
}

func orgModeOfWS(ws *Workspace) string {
	if ws == nil || ws.Org == nil {
		return OrgModeCoCEO
	}
	return orgModeOf(ws.Org)
}

func orgModePublicList() []OrgModeSpec {
	out := make([]OrgModeSpec, len(orgModeSpecs))
	copy(out, orgModeSpecs)
	return out
}

// orgModePlanDefaults 返回模式对应的默认审批/复盘开关。
func orgModePlanDefaults(mode string) (autoApprove, autoReplan bool) {
	sp := orgModeSpec(mode)
	return sp.DefaultAutoApprove, sp.DefaultAutoReplan
}

// SetOrgMode 切换已有组织的协作模式（不重置组织，只影响后续规划/复盘/角色与默认策略）。
func (s *Server) SetOrgMode(ident Identity, pid, mode string, applyDefaults *bool) (*OrgState, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "切换协作模式"}
	}
	norm, ok := orgParseMode(mode)
	if !ok {
		return nil, errors.New("未知协作模式: " + mode + "（可选 co_ceo / human_ceo / ai_ceo / advisor）")
	}
	sp := orgModeSpec(norm)
	doDefaults := true
	if applyDefaults != nil {
		doDefaults = *applyDefaults
	}
	prev := ""
	org, err := s.Store.UpdateOrg(pid, func(o *OrgState) error {
		if o.Running {
			return errors.New("协作组织正在运行周期，请等待本轮结束后再切换模式")
		}
		prev = orgModeOf(o)
		o.Mode = sp.ID
		o.ModeChangedAt = Now()
		if doDefaults {
			o.AutoApprove = sp.DefaultAutoApprove
			o.AutoReplan = sp.DefaultAutoReplan
		}
		refreshOrgDerived(o)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if prev != sp.ID {
		s.Store.AddOrgTimeline(pid, "org-mode", "协作模式切换："+orgModeSpec(prev).Name+" → "+sp.Name)
		s.Store.OrgSay(pid, "协作模式已切换为「"+sp.Name+"」："+sp.Tagline+"。后续规划/复盘与默认策略按新模式生效。", "org-mode")
		s.Store.Audit(ident, "org.mode", pid, prev+" -> "+sp.ID, true)
		_ = s.Store.SyncOrgMindmap(pid, ident, "协作模式切换为「"+sp.Name+"」")
	}
	if latest, gerr := s.Store.GetOrg(pid); gerr == nil {
		return latest, nil
	}
	return org, nil
}
