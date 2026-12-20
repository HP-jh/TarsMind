# TarsMind 协作组织（v0.7.0）

目标驱动的人机协作运行时：用户给出目标与章程，CEO 智能体规划组织与任务链，周期引擎并行执行、收集证据、复核、计分、自动复盘并同步到思维导图；人类通过协作模式决定谁定战略、谁拍板、AI 自主到什么程度，并可在关键节点审批、拍板、下指令、改派或接管。v0.7.0 新增**四种协作模式**、**项目知识库融合**、**AI CEO 自动连续推进**、**本机 OpenClaw 自动发现 / 分析 / 备份后双向连接**与**当前助手直连登记**。

## 流程

1. **目标 → CEO 规划**（`POST /org/plan`）：按所选协作模式拼装模式约束，并自动检索项目知识库注入参考片段；CEO 真实模型调用，产出严格 JSON（部门/负责人/Worker/Agential OKR/带依赖任务/复核者/人工关口/预期证据）。是否自动审批/自动复盘未显式传入时按模式默认值决定；默认模式为 `co_ceo`（人机联合 CEO），计划默认停在 `awaiting_approval`，自动建协作群并同步导图。
2. **人类审批**（`/org/approve`）→ `active`；`ai_ceo` 模式默认自动批准并直接进入 `active`。
3. **运行周期**（`/org/cycle`）：
   - 周期前自动快照「协作周期 N 前备份」（含 `org`，可整栈回滚）；
   - 只执行依赖满足的 `ready/pending` 任务；普通任务按并发信号量（默认 3、最大 6）并行；
   - 人工关口无人类备注/决策时转 `needs_human` 并创建/复用待决策；
   - Worker 使用独立会话，获得 `tm.org_context`、`tm.kb_search`、`tm.shared_list/read/write`、导图/文档内置工具与部门工具白名单；提示词注入模式约束与知识库命中片段；自动写入共享报告并登记产物；
   - 复核者返回 `{verdict,score,reasons,missing}`；无复核者时自动校验并标注 `auto_pass`；失败按 `maxAttempts` 重试并注入上次未通过原因；
   - 记分卡：`V = 完成基础 10 + 通过证据奖励(上限 18) + 共享产物 5 + 复核通过 3 + 人工关口 5`；配置模型单价时计算 `costUsd` 与 `VPTD = V / costUsd`，始终计算 `valuePer1kTokens`；
   - OKR 进度由任务完成度推导；全部任务完成后阶段变为 `completed`；
   - 满足条件时（`active/completed`、无待人工决策、`autoReplan`）自动触发 CEO 复盘：追加任务、调整未完成任务、消费指令，必要时把 `completed` 拉回 `active`，写时间轴/群消息并同步导图。
4. **AI CEO 自动连续推进**（`POST /org/cycle` 带 `{autoContinue:true, maxCycles?:1-5}`，UI 按钮「⚡ 自动连续推进」）：仅 `ai_ceo` 模式允许，默认最多 3 轮、上限 5 轮；遇待决人工关口/人工决策、周期失败、`needs_human`、相位非 active、暂停、完成或无就绪任务立即停止；每轮仍各自生成周期前快照；返回同时包含 `cycle`（最后一轮）与 `cycles`（全部轮次）。
5. **人类协同**：随时下发指令；处理人工决策；编辑改派任务/改优先级/改证据；人工接管交付（必须填写交付说明，记 `human` 证据）；暂停/恢复/重置；在驾驶舱随时切换协作模式（运行中拒绝切换）。
6. **快照回滚**：`POST /api/projects/{id}/snapshots/{sid}/rollback` 恢复快照中的 `org` 并重新应用 `MapNodes/MapBranchID`；旧版快照无 `org` 时保留当前组织但清空投影节点以便重新同步。

## 四种协作模式（v0.7.0）

| 模式 | ID | 战略归属 / 拍板 | AI 角色 | 默认自动审批 | 默认自动复盘 | 可自动连续推进 |
| --- | --- | --- | --- | --- | --- | --- |
| 人机联合 CEO（默认） | `co_ceo` | AI 给 2–3 条路径，人类拍板 | 联合 CEO | 否 | 是 | 否 |
| 人类 CEO 主持 | `human_ceo` | 人类定战略，AI 只拆解执行 | 幕僚长 / COO | 否 | 否 | 否 |
| AI CEO 自主经营 | `ai_ceo` | AI 主导战略/执行/复盘 | CEO（AI 自主经营） | 是 | 是 | 是（≤3 轮默认，最大 5） |
| AI 幕僚 / 顾问 | `advisor` | 人类决策，AI 只诊断与给方案 | 幕僚长 / 顾问（AI） | 否 | 否 | 否 |

- `GET /api/org/modes` 返回全部模式说明与默认值。
- `POST /api/projects/{id}/org/mode` body `{mode, applyDefaults?}`：运行中拒绝；`applyDefaults` 默认 true，按新模式重设 `autoApprove/autoReplan`；写时间轴/群消息/审计并同步导图；不清空部门、任务、产物与历史。
- 模式会真实改变规划提示词、复盘提示词、Worker 提示词与可用操作（例如 `advisor` 要求不设计对外执行动作、所有方向取舍 `humanGate=true`）。
- `POST /org/plan` 的 `mode` 为空时沿用当前组织模式，否则默认 `co_ceo`；未知模式返回 400；`autoApprove`/`autoReplan` 为 `*bool`，省略走模式默认，显式 false 可覆盖。

## 项目知识库融合（v0.7.0）

- **内置来源（按需实时构建）**：`builtin:doc`（`ws.Doc` 全文）、`builtin:mindmap`（节点标题/提示词/上下文/输出）、`builtin:shared`（`<data>/shared/<pid>` 下文本产物）；由 `autoDoc/autoMindmap/autoShared` 控制是否纳入，默认全开。
- **用户来源（持久化分块）**：`note`（直接粘贴笔记）、`file`（本机文本/代码/Markdown 文件）、`folder`（本机目录，支持 Obsidian Vault 等 Markdown 目录与 `~` 展开）。上限：64 来源、单文件 512KiB、目录 150 文件、单来源 220k 字符、笔记 100k 字符、分块 700 runes（重叠 90）、单来源 180 块、总量 1000 块、检索 topK≤20。
- 白名单常见文本/代码/Markdown；自动跳过隐藏目录、`.git`/`node_modules`/`vendor`/`dist`/`build`/`.obsidian` 等目录与密钥/证书/二进制文件；索引文件含 0600 权限。
- **检索**：纯标准库实现，中文二元组 + 英文词项、标题加权、覆盖率加成与片段定位；引用标签 `[KB:来源名#序号]`。
- **融合注入**：`kbContextFor` 在 CEO 规划（最多 6 命中 / 3000 runes）、Worker（4 / 2200）、CEO 复盘（5 / 2400）前自动检索并注入，附引用提示；`KB.Enabled=false` 时停止自动注入，但仍可手动搜索与调用 Worker 工具 `tm.kb_search`。
- 修改本地文件/目录后可在 UI 点「重建索引」重新读取；失败时保留旧索引并记录来源错误。
- REST：`GET /api/projects/{id}/kb`、`PUT /kb/settings`、`POST /kb/sources`、`DELETE /kb/sources/{sid}`、`POST /kb/reindex`、`POST /kb/search`。
- MCP：`tarsmind_kb_get`、`tarsmind_kb_search`、`tarsmind_kb_add`、`tarsmind_kb_reindex`；CLI：`kb`、`kb-search`、`kb-add`、`kb-reindex`。

## OpenClaw 本机集成与当前助手直连（v0.7.0）

- **自动发现**：枚举 PATH 中全部候选入口（POSIX `openclaw`；Windows 兼查 `openclaw.exe/.cmd/.bat`）并读取 `--version`，逐个探测是否支持 `openclaw mcp --help`（单次探测超时 20s，兼容 Windows 上 Node CLI 冷启动耗时）；多份安装并存时自动优先选择支持 MCP 的入口（如新版 npm 全局 shim），并在 `mcpBridgeSupported` 与 warnings 中说明。同时读取 Node/npm；配置文件路径支持 `OPENCLAW_CONFIG` / `OPENCLAW_HOME` / `~/.openclaw/openclaw.json` / `%APPDATA%\openclaw\openclaw.json` / `XDG_CONFIG_HOME`。
- **配置解析**：内置 JSON5 兼容解析（注释、尾逗号、单引号字符串、无引号键）与 1.5s 网关探活；输出安装状态、配置摘要、端口/bind/mode、鉴权方式与是否已配置、OpenAI 兼容 chat 端点开关、默认模型、提供商、已启用渠道、Agent、MCP servers、Skills/Plugins 数量、TarsMind 是否已连接、Node/npm 与 warnings；**绝不返回 token / password / headers / env 值**。
- **双向连接（写回前自动备份 `openclaw.json.bak-YYYYMMDD-HHMMSS`，解析失败中止不覆盖）**：仅当选中的 OpenClaw 入口支持 `openclaw mcp` 子命令时才注册对话桥，否则跳过并在 notes 说明（不影响 OpenClaw → TarsMind 的 MCP 写回）。
  - OpenClaw → TarsMind：写入 `mcp.servers.tarsmind = {url:<TarsMind LocalURL>/mcp, transport:"streamable-http", enabled:true, headers:{Authorization:"Bearer <TarsMind 访问令牌>"}}`，保留其他配置与额外字段，丢弃旧 stdio 冲突字段；
  - TarsMind → OpenClaw：若发现可执行文件并能从配置提取网关凭据（或 `authMode=none`），在平台 MCP 主机注册「OpenClaw 对话桥」`openclaw mcp serve --url ws://127.0.0.1:<port> --token-file|--password-file <path>`，令牌保存为 `<data>/openclaw-gateway.token|.password`（0600），不写入 `platform.json` 明文；SecretRef / trusted-proxy 等无法提取的形态跳过并说明原因。
  - **解除连接**：先备份再删除 `mcp.servers.tarsmind` 并移除「OpenClaw 对话桥」。
- **安装**：仅支持 `npm install -g openclaw@latest`（需 admin + `confirm:true`，不自动执行 `curl | bash` 远程脚本）。
- **接口**：`GET /api/integrations/overview`、`POST /api/integrations/openclaw/analyze|install|configure|unlink`、`POST /api/integrations/assistant/connect|disconnect`；集成中心与目标向导均展示状态并支持操作。
- **当前助手直连**：`POST /api/integrations/assistant/connect` 登记当前助手（如豆包）连接状态；集成中心提供真实 `/mcp` 端点、MCP 配置模板、OpenClaw `mcp.servers` 片段与登记 curl（模板只使用占位符 `<TARS_MIND_TOKEN>`，不泄漏真实令牌）。登记用于集成展示与审计，不替代 MCP 鉴权。

## 智能体工具（14 个内置）

`tm.context`、`tm.list_nodes`、`tm.doc.read`、`tm.fetch_url`、`tm.map_test`、`tm.map_snapshots`、`tm.map_snapshot`、`tm.map_rollback`、`tm.map_apply`、`tm.org_context`、`tm.shared_list`、`tm.shared_read`、`tm.shared_write`、`tm.kb_search`（v0.7.0，Worker 默认白名单已包含）。

## MCP 与 CLI

MCP Server（`POST /mcp`）共 **35 个工具**：v0.6.0 的 30 个 + `tarsmind_org_mode`、`tarsmind_kb_get`、`tarsmind_kb_search`、`tarsmind_kb_add`、`tarsmind_kb_reindex`；`tarsmind_org_plan` 支持 `mode`，`tarsmind_org_cycle` 支持 `autoContinue/maxCycles`。

CLI 新增：`org-mode --project ID --mode ...`、`kb --project ID`、`kb-search --project ID --query TEXT [--top-k N]`、`kb-add --project ID --kind note|file|folder [--name TEXT] [--path PATH] [--content TEXT]`、`kb-reindex --project ID`；`org-plan` 支持 `--mode`，`org-cycle` 支持 `--auto-continue --max-cycles N`。

## 边界

- 规划、执行、复核、复盘都需要真实模型调用；未配置智能体/模型会报错，不伪造执行。
- 自动复盘产生的 Token 计入组织累计 `tokensIn/tokensOut`，不计入单轮记分卡。
- 部门上限 8、Objective 12、任务 24、共享产物 256KiB、周期 40、指令 100、导图投影节点上限 128。
- 知识库为轻量本地检索（非向量库/embedding），适合项目文档、访谈笔记与中小型 Markdown 目录；目录来源需手动重建索引才会刷新，检索质量取决于关键词/二元组重叠。
- OpenClaw 的 CLI 参数（`mcp serve --url ... --token-file ...`）与配置 schema 依据公开文档实现；不同 OpenClaw 版本如参数有差异，需要按其实际 `openclaw mcp --help` 调整。未安装 Node/npm 时只能展示安装提示。
- 当前助手连接登记是状态与审计记录，不会替代 MCP Bearer 令牌鉴权；真实 MCP 调用仍需携带访问令牌。
- html 产物下载强制 `text/plain`，防止内联执行。
- 前端入口 `/org.html`；CSP 禁止内联脚本，所有动态 DOM 用 `textContent` 构建。