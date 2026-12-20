# TarsMind 智能体交互平台（v0.7.0）

v0.3.0 把原先只有模板/探活的“智能体与连接器”升级为**真实可执行的智能体交互内核**：接入真实模型、连接 MCP 工具、智能体带工具循环对话与相互委托、链路编排，以及用用户密钥与 TSG 网关交互。v0.4.0 补齐节点级真实执行与回显；v0.5.0 让智能体可以基于思维导图自主优化、批量原子改图、测试与回滚；v0.6.0 参考 Matrix 的目标驱动协作设计，把项目提升为**人与 AI 协作组织**；v0.7.0 增加**四种公司协作模式**（人类 CEO 主持 / 人机联合 CEO / AI CEO 自主经营 / AI 幕僚顾问）、**项目知识库融合**、AI CEO 自动连续推进、**本机 OpenClaw 自动发现/分析/备份后双向连接**与**当前助手直连登记**。全部只用 Go 标准库，零第三方依赖、无 CGO。前端入口：`http://127.0.0.1:18892/agent.html`（智能体工作台）与 `/org.html`（协作组织：模式 / 知识库 / 集成中心）。

## 模块

| 模块 | 实现文件 | 说明 |
| --- | --- | --- |
| 密钥保险箱 | `internal/tmind/secrets.go` | 首次启动生成 `<data>/secrets.key`（32 字节，0600）；模型 API Key、网关密钥以 AES-256-GCM 加密落盘，API 只返回 `keyMasked`（末 4 位） |
| 平台状态 | `internal/tmind/platform.go` | `<data>/platform.json`（0600）持久化模型提供商 / MCP 服务器 / 智能体 / 链路 / 对话 / 链路运行 / 网关绑定 |
| 模型调用 | `internal/tmind/providers.go` | OpenAI 兼容 `/chat/completions`（支持工具调用与多轮 tool 消息）；Anthropic `/messages` 基础文本；探活走 `GET {baseUrl}/models` |
| MCP Host | `internal/tmind/mcp.go` | JSON-RPC 2.0；Streamable HTTP（`Accept: application/json, text/event-stream`、`Mcp-Session-Id`、SSE/JSON 响应）与 stdio（逐行 JSON 子进程）；`initialize → notifications/initialized → tools/list / tools/call` |
| 执行引擎 | `internal/tmind/agent_engine.go` | 智能体对话最多 6 轮工具循环；工具白名单（`*`、服务器 ID/名称、工具名、`server.tool`）；`agent_delegate` 委托（最多 2 层，禁止委托自身）；链路顺序执行 `prompt / agent / mcp`，模板变量 `{{input}}`、`{{步骤id}}`、`{{steps.步骤id.output}}` |
| 接口层 | `internal/tmind/platform_handlers.go` | 平台 REST API、`POST /mcp`（TarsMind 自身作为 MCP Server） |
| 工作台 UI | `internal/tmind/web/agent.*` | 智能体对话、模型接入、MCP 工具、链路编排、网关密钥五个页签，无第三方前端依赖 |
| 节点执行引擎 | `internal/tmind/node_engine.go` | v0.4.0：节点智能体回显（`running→done/failed` + 输出/步骤写回节点/时间轴/群通知）、节点 `tools` 覆盖白名单、`tm.context/tm.list_nodes/tm.doc.read/tm.fetch_url` 内置工具、URL 抓取（HTML 清洗/1MiB/15s/拒绝云元数据地址）、参考上下文构建（doc/节点/URL） |
| 导图优化内核 | `internal/tmind/map_engine.go` | v0.5.0：`MapSnapshot` 快照/回滚（回滚前自动备份、文档联动可选）、`ApplyMapOps` 批量原子更新（add/update/move/delete/connect/disconnect/update_meta；校验失败不落地；自动快照、文档节点行同步、时间轴/群通知）、`TestWorkspaceMap` 导图测试与评分 |
| 自动优化闭环 | `internal/tmind/map_optimize.go` | v0.5.0：`RunMapOptimize`：优化前测试 → 自动快照 → 智能体工具循环（最多 10 轮，强制补全导图工具链）→ 优化后测试 → 仍有 error 时回滚到优化前快照 → 记录时间轴与返回结果 |
| 导图 HTTP 接口 | `internal/tmind/map_handlers.go` | v0.5.0：快照列表/创建/详情/回滚、`/map/test`、`/map/apply`、`/map/optimize` |
| 节点 MCP 工具 | `internal/tmind/node_mcp.go` | v0.4.0 节点/上下文/抓取/工具目录工具；v0.5.0 导图测试、快照、回滚、批量应用、自动优化工具；v0.7.0 `tm.kb_search` 与 35 个 MCP 工具 |
| 协作模式 / 知识库 / 集成（v0.7.0） | `org_modes.go`、`kb_model.go`、`kb_engine.go`、`kb_handlers.go`、`openclaw.go`、`openclaw_handlers.go`、`integrations_platform.go` | 四种协作模式与自动连续推进、知识库内外来源检索与提示词注入、OpenClaw 发现/脱敏/备份连接/对话桥、当前助手连接登记；详见 `docs/ORG.md` 与 `docs/API.md` |
| Shell 直调 | `cmd/tarsmind/main.go` | `tools / tool / nodes / node-run / agent-chat`，v0.5.0 新增 `map-test / snapshots / rollback / optimize`，通过 `/mcp` + Bearer 令牌直调（默认读取数据目录 `access-key.txt`） |
| 协作组织内核 | `internal/tmind/org_model.go`、`org_store.go`、`org_engine.go` | v0.6.0：OrgState 数据模型/常量（部门≤8、Objective≤12、任务≤24、产物≤256KiB、周期≤40、指令≤100）；RunOrgPlan/Approve/Pause/Resume/RunOrgCycle/executeOrgTask/reviewOrgTask/autoReplan/RunOrgReplan/AddOrgDirective/ResolveOrgDecision/PatchOrgTask/TakeoverOrgTask；共享文件系统 `<data>/shared/<projectId>/<rel>`；导图投影 `SyncOrgMindmap`（collab→部门→OKR→任务，≤128 节点）；周期前自动快照含 Org |
| 协作组织接口 | `internal/tmind/org_handlers.go` | v0.6.0：`/api/projects/{id}/org*` REST（plan/approve/pause/resume/cycle/replan/directives/decisions/tasks/takeover/reset/artifacts），`orgMu` 防重入与独立长超时 |
| 协作组织前端 | `internal/tmind/web/org.html`、`org.css`、`org.js` | v0.6.0：目标向导、组织架构、OKR、任务链与证据、人类协同、共享产物、VPTD 记分卡、周期历史；SSE 实时刷新 + 轮询兜底 |
| 测试 | `internal/tmind/platform_test.go`、`node_engine_test.go`、`map_engine_test.go`、`org_engine_test.go` | 密钥加解密/错密钥、模型探活与真实请求头、MCP 发现+调用、智能体工具循环、委托、链路、MCP Server 协议、网关密钥探活、stdio MCP 子进程；节点抓取/上下文/内置工具/MCP 节点工具/智能体回显与工具覆盖；快照/原子 ops/回滚/测试报告/自动优化成功与失败自动回滚；组织规划/审批/周期/证据链/共享产物/记分卡/人工关口/复核失败重试/自动复盘/指令/暂停/改派/人工接管/组织快照回滚/30 个 MCP 工具与 13 个内置工具 |

## 关键设计

- **模型调用是真实的**：`POST /api/models/{id}/chat` 与智能体对话都会向 `baseUrl + /chat/completions` 发 HTTP 请求（Anthropic 为 `baseUrl + /messages`）；失败返回上游状态与截断后的响应，不伪造成功。
- **智能体 → 工具**：模型返回 `tool_calls` 后，引擎按绑定表执行 MCP 工具，把结果作为 `role=tool` 消息回填，再请求模型，直到模型给出最终文本或无工具调用。每次工具成败写入步骤轨迹与审计。
- **智能体 → 智能体**：开启 `canDelegate` 的智能体获得 `agent_delegate(agentId, prompt)` 工具，可调用另一个已配置智能体并拿到其最终回复；最多两层，禁止自调用，子调用拥有独立临时会话。
- **TarsMind → 外部 MCP**：在 UI/API 注册 MCP 服务器（HTTP 或 stdio），点击发现后工具写入服务器记录；智能体只看到白名单允许的工具，工具名对模型做安全字符归一（如 `mockmcp__echo`）。
- **外部 → TarsMind**：`POST /mcp` 实现 MCP JSON-RPC（需 TarsMind 令牌）：`initialize`、`ping`、`tools/list`、`tools/call`；共 30 个工具：`tarsmind_overview`、`tarsmind_projects_list`、`tarsmind_agents_list`、`tarsmind_agent_chat`、`tarsmind_chain_run`；v0.4.0 的 `tarsmind_node_types`、`tarsmind_nodes_list`、`tarsmind_node_get`、`tarsmind_node_create`、`tarsmind_node_patch`、`tarsmind_node_run`、`tarsmind_context`、`tarsmind_fetch_url`、`tarsmind_tools_catalog`；v0.5.0 的 `tarsmind_map_test`、`tarsmind_map_snapshots`、`tarsmind_map_snapshot`、`tarsmind_map_rollback`、`tarsmind_map_apply`、`tarsmind_map_optimize`；以及 v0.6.0 的 `tarsmind_org_get`、`tarsmind_org_plan`、`tarsmind_org_approve`、`tarsmind_org_cycle`、`tarsmind_org_replan`、`tarsmind_org_directive`、`tarsmind_org_decide`、`tarsmind_org_task_update`、`tarsmind_org_pause`、`tarsmind_org_resume`。
- **智能体回显（v0.4.0）**：agent/run/prompt 节点绑定平台智能体后，运行先置 `running` 并写运行记录，再调用模型（节点 `tools` 非空时覆盖智能体工具白名单）与工具循环；完成后把 `done/failed`、输出、步骤轨迹写回节点，追加 `agent-echo` 时间轴事件并向绑定群发系统通知。节点提示词自动拼接参考上下文（doc、引用节点输出、URL 抓取）。未绑定智能体时明确报错，不伪造输出。
- **Shell 直调**：`tarsmind tool <name> --project ID [--node ID] [--arg k=v ...] [--json JSON]`，或快捷命令 `tarsmind tools / nodes / node-run / agent-chat / map-test / snapshots / rollback / optimize`；通过本机 `/mcp` 的 `tools/call` 执行，令牌来自 `--token` 或 `<data>/access-key.txt`。`rollback` 支持 `--snapshot <id> [--no-doc]`；`optimize` 支持 `[--agent ID] [--instruction TEXT] [--no-auto-rollback]`。
- **导图测试（v0.5.0）**：`TestWorkspaceMap` 先跑容器结构 `Validate`，再检查父子环、根节点数量、层级递增、标题重复、节点/坐标重叠、引用来源（doc/节点/URL）、工具规则与工具节点可用性、agent/run 节点的智能体与模型提供商绑定、prompt/context/config/choice/system 字段。报告 `{ok,score,nodes,edges,errors,warnings,infos,issues[],testedAt}`；`ok` 等价于 0 个 error（warning 保留在评分中）。
- **节点/智能体内置导图工具（v0.5.0）**：`tm.map_test`、`tm.map_snapshots`、`tm.map_snapshot`、`tm.map_rollback`、`tm.map_apply` 与原有 `tm.context/tm.list_nodes/tm.doc.read/tm.fetch_url` 共 9 个；v0.6.0 新增 `tm.org_context`、`tm.shared_list`、`tm.shared_read`、`tm.shared_write`，共 13 个。`tm.map_apply(ops, summary, snapshotName)` 支持 `add_node/update_node/move_node/delete_node/connect_nodes/disconnect_nodes/update_meta`；可在同一批用 `ref` 别名引用刚新增的节点；禁止删除根节点与 system 节点，删除会连同子树清理并解除时间轴引用；整批提交前用副本校验，任何错误都不修改原导图。
- **快照与回滚（v0.5.0）**：每个项目最多保留 30 个 `MapSnapshot`（导图 + 文档 + 版本号，最新在前）。手动快照不改变项目 `rev`；`ApplyMapOps` 在变更前自动创建快照；`RollbackMapSnapshot` 回滚前自动保存「回滚前自动备份」，恢复后递增 `rev/mindmapVersion`（恢复文档时同时递增 `docVersion`）、过滤群绑定节点、清理失效时间轴引用并追加 `rollback` 事件与群通知。回滚默认联动恢复文档，可用 `restoreDoc=false/--no-doc` 只回滚导图。
- **智能体自动优化导图（v0.5.0）**：`POST /api/projects/{id}/map/optimize`（MCP `tarsmind_map_optimize` / CLI `optimize` / 导图工具栏「自动优化」）流程：① 选智能体（未指定时选第一个已配置模型提供商者；无智能体/提供商明确报错）→ ② 优化前测试并创建「自动优化前备份」快照 → ③ 组装含测试报告、节点清单、ops 写法与硬规则的提示词，强制补全导图工具链后运行智能体（最多 10 轮工具循环，会话独立）→ ④ 优化后测试；若无 error 则成功结束；若仍有 error 且自动回滚开启则回滚到优化前快照（回滚前自动备份失败状态）；⑤ 记录时间轴并返回 `{ok,changed,rolledBack,before,after,final,reply,steps,preSnapshotId,backupSnapshotId,...}`。`changed` 表示过程中智能体是否改过图，`rolledBack` 表示最终是否已回滚；UI 抽屉展示前后评分、执行步骤、总结与回滚状态。
- **目标驱动协作组织（v0.6.0）**：详见 `docs/ORG.md` 与 README；核心机制：CEO 真实规划 → 人类审批 → 周期并行执行（Worker 独立 session `org:<pid>:<cycle>:<task>:a<attempt>`、注入组织上下文+部门工具+共享文件工具）→ 自动归档共享报告并登记产物 → 复核者 JSON 结论（无复核者自动校验并标 `auto_pass`）→ 失败重试注入上次原因 → 人工关口无决策则停下建决策 → 周期前快照「协作周期 N 前备份」→ 记分卡（价值点/Token/每千 Token/配置单价后 VPTD）→ OKR 由任务完成度推导 → `autoReplan` 自动 CEO 复盘追加任务 → 同步导图。人类可指令、拍板、编辑改派、人工接管（必填交付说明，记 human 证据）。无真实模型或未配置单价时如实报错或缺省，不伪造。
- **链路**：按顺序执行并保存最近 50 次运行记录；某步失败则保留前面步骤输出并标记 `ok=false` 与错误。
- **TSG 网关**：`/api/gateway/binding` 保存网关地址与密钥（密文落盘，仅回显末 4 位）；`/api/gateway/binding/probe` 向 `gatewayUrl + /health` 发请求，带 `Authorization: Bearer <key>` 与 `X-TSG-Key`，返回可达/错误并写审计。与 TSG 之间没有同进程共享或身份头信任。
- **权限与审计**：写操作要求 `CanWrite`（非 guest/verifier）；所有模型/MCP/智能体/链路/网关配置与调用写 `Store.Audit`，审计内容不含明文密钥。

## 当前边界（如实说明）

- Anthropic 适配仅为基础文本 Messages，不支持工具调用；需要工具循环请使用 OpenAI 兼容端点（DeepSeek、通义、Moonshot、Ollama、vLLM、LobeHub 等均兼容）。
- stdio MCP 每次发现/调用拉起一次子进程，未提供 `env`、`cwd` 配置与常驻会话；需要环境变量的 MCP 建议改用 HTTP 传输或从启动 TarsMind 的环境继承。
- 链路是线性步骤，无条件分支、并行、循环与人工审批节点；智能体委托上限 2 层。
- 节点运行目前限制单节点 180s；URL 抓取限制单响应 1MiB、15s，只支持 http/https 并拒绝常见云元数据地址；`tool` 节点参数来自 JSON 对象，暂不支持工作流表达式。
- 导图测试是静态/语义规则检查，不会实际调用模型或抓取 URL；`tool` 节点的外部 MCP 工具是否可用取决于已发现目录与服务器状态。自动优化以「无 error」为通过，warning 不阻塞通过；最多 10 轮工具循环与单次 240s 上限，优化质量取决于所选模型。
- 导图快照保存在 `<data>/projects/<id>.json` 的工作区状态里，不进入 `.tmind` 导出容器；单项目最多 30 个，超出滚动淘汰最旧快照。`delete_node` 会连同子树删除，系统节点与根节点受保护。
- 派工单（Mesh）仍只负责可靠送达与回执/验收闭环，尚未自动触发智能体执行。
- 工作台 UI 面向本机单用户；多设备访问仍依赖 Mesh 的团队访问密钥与后续网关侧代理。
- v0.6.0 协作组织边界：需要已配置真实模型智能体；`autoReplan` 仅在没有待人工决策且组织 active/completed 时自动触发；自动复盘的 token 不计入单轮记分卡（记在组织累计 tokensIn/tokensOut）；VPTD（价值/美元）仅在模型提供商配置 `priceInPerM/priceOutPerM` 时计算，否则只展示 Token 与每千 Token 价值点；共享文件系统为本地目录 `<data>/shared/<projectId>/`，下载 html 产物强制 `text/plain` 防内联执行；导图投影超 128 节点时保留已有节点并记录 `syncError`；`ResetOrg` 在 Running 时拒绝，且不删除历史快照与共享目录文件；`.tmind` 导出不含组织状态（组织持久化在项目工作区 JSON 中，随快照保存）。
- v0.7.0 边界：知识库是纯标准库关键词/二元组分块检索，不是向量语义检索；目录来源需手动重建索引才会重新读取，单文件 512KiB/目录 150 文件/单来源 220k 字符/总量 1000 块；`KB.Enabled` 关闭后不再自动注入，但手动搜索与 `tm.kb_search` 仍可用。OpenClaw 集成只支持 npm 安装与受控配置写回（先备份、不执行 curl|bash），不读取也不返回密钥原文；对话桥需要能提取网关凭据或 `authMode=none`，否则跳过并说明；其 CLI 参数按公开文档实现，需以本机 OpenClaw 版本为准。当前助手连接登记仅用于展示与审计，不替代 MCP 令牌鉴权。
