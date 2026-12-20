# TarsMind

**独立部署的跨客户端智能体写作与交互编排软件**（工作名 TarsMind，版本线独立，从 `0.1.0` 起步）。

TarsMind 把 TarsSecureGuard v5.7 的 3D 分层思维导图产品化为独立软件：Obsidian 风格文档 + 9 层 3D 导图 + 可拖动时间轴 + 微信小群式协作 + 职业/系统目录 + 智能体与连接器编排 + 多设备组网（Mesh），零第三方 Go 依赖、无 CGO、无 WebGL 重依赖。它是独立项目，不与 TSG 网关同进程嵌入；与网关的交互走用户提供的密钥和 HTTP API。

## 快速开始

```bash
go build -o tarsmind ./cmd/tarsmind          # 需要 Go 1.27+（mesh 的 ML-DSA 双签用标准库 crypto/mldsa）
./tarsmind serve --addr 127.0.0.1:18892 --data ~/.tarsmind        # 本地服务 + 浏览器
./tarsmind serve --no-browser                                     # 只起服务
./tarsmind serve --mesh-port 18893                                # 同机有 TSG 占用 UDP 18891 时改用别的发现端口
./tarsmind serve --mesh-port -1                                   # 关闭自动发现（HTTP 管理接口仍可用）
./tarsmind validate demo.tmind
./tarsmind info demo.tmind
./tarsmind export demo.tmind --out ./out
./tarsmind import old.mindmap.json --out new.tmind                # 兼容网关旧导图
./tarsmind tools                                                  # Shell 直调：列出 TarsMind MCP Server 工具
./tarsmind nodes --project <id>                                   # 列出导图节点
./tarsmind node-run --project <id> --node n4                      # 运行节点并回显结果
./tarsmind tool tarsmind_node_create --project <id> --json '{"type":"context","title":"参考资料","parentId":"n1","sources":["doc"]}'
./tarsmind agent-chat <agentId> "帮我总结项目状态"
./tarsmind map-test --project <id>                                # 导图测试：结构/绑定/布局评分
./tarsmind snapshots --project <id>                               # 列出可回滚快照
./tarsmind rollback --project <id> --snapshot <snapId>            # 回滚导图与文档节点行（回滚前自动备份）
./tarsmind optimize --project <id> --agent <agentId>              # 智能体自动优化导图（自动测试，失败自动回滚）
./tarsmind org-plan --project <id> --goal "..." --ceo <agentId> --agents <a1,a2> --auto-replan
./tarsmind org-approve --project <id>                              # 人类审批 CEO 规划并开工
./tarsmind org-cycle --project <id>                                # 运行一轮协作周期（执行→产物→复核→计分→CEO复盘）
./tarsmind org-get --project <id>                                  # 查看协作组织状态
```

默认 HTTP 端口改为 `127.0.0.1:18892`，避开 TSG 网关的 `18889` 管理端口 / `18890` 本地模型端口。首次启动自动生成高强度随机访问令牌并写入 `<data>/access-key.txt`（0600）；前端通过仅回环可访问的 `/api/client/bootstrap` 自动登录，日志只打印掩码令牌。

## 功能

- `.tmind` 单文件容器（ZIP：manifest / document.md / mindmap.json / timeline.json / runs.jsonl / word.docx / attachments），带路径穿越与压缩炸弹防护；`tarsmind validate/info/export/import` CLI。
- 文档（Obsidian 风格）：编辑/阅读/分栏/源码四模式、居中阅读栏宽、Markdown 快捷输入（`# ` / `- ` / `1. ` / `> ` / `[ ] `）、`Ctrl+S` 保存、`Ctrl+B/I/K`、列表回车续行、Tab 缩进、纯文本粘贴、任务清单、外链/删除线/高亮、`[[wiki-link]]` 双链（编辑时 Ctrl+点击跳转）、反向链接、标签、可跳转大纲与搜索、自动保存不抢焦点、修订历史与恢复；最小 `.docx` 导入/导出（标准库 `archive/zip`，限制已如实标注）。
- 3D 导图（v0.5.0 自主优化）：9 层语义、19 节点故事模板、**14 种节点类型**（要点/提示词/参考上下文/抓取源/智能体/工具/运行任务/配置/协作/复核/人工决策/产物/模块沉淀/系统）、类型图标与配色、中文状态（运行中/已完成/失败…）、类型与状态过滤、关系标签（含跨节点引用虚线）、新建节点、拖动缩放旋转、写回文档与校验。
- **导图测试、智能体自主优化与快照回滚（v0.5.0）**：导图工具栏新增「测试 / 自动优化 / 快照」抽屉。测试报告覆盖结构校验、父子环、层级与坐标重叠、智能体/模型提供商绑定、工具白名单、抓取 URL、引用来源，给出评分与 error/warning/info 清单并可点击定位节点；智能体拥有 `tm.map_test / tm.map_snapshot / tm.map_snapshots / tm.map_rollback / tm.map_apply` 工具，可通过批量原子 ops 增删改节点/连线/坐标/绑定并自动同步文档节点行；自动优化闭环为「优化前测试 → 自动快照 → 智能体改图与自检 → 优化后测试 → 测试不通过自动回滚 → 时间轴与群消息记录」；任何回滚前都会自动备份当前状态，回滚本身也可撤销。
- **节点执行与智能体回显**：节点检查器可绑定平台智能体、覆盖工具白名单（内置 `tm.context`/`tm.list_nodes`/`tm.doc.read`/`tm.fetch_url` 或外部 `serverID.tool`）、填写参考上下文与引用来源（节点 ID/`doc`/URL）；运行后 `running → done/failed` 实时回显输出/步骤到节点卡片、时间轴（`agent-echo`/`fetch`/`tool`/`context` 事件）与绑定群。fetch 节点真实抓取 URL 正文，context 节点构建上下文，tool 节点真实调用 MCP/内置工具；未绑定智能体的 agent/run 节点明确报错，不伪造执行。
- 时间轴：拖动重排、里程碑开关、时间点编辑、心跳事件、3D 滑块展示。
- 群聊：朋友小群/项目群/智能体协作群；节点绑定群；`/node <id> status=<s>`、`/update <id> 内容`、`/run <id>`、`/choice <id> 选项` 命令经权限校验后更新画布并广播；节点变更、运行、人工选择自动发系统通知；SSE 实时同步，全部变更带 `rev` 与乐观锁（冲突 409）。
- 系统 → 功能 → 端点：内置系统目录（career/persona、editor、mindmap、timeline、groups、agent-bus、connectors、gateway、mesh、security），可添加 `system` 节点、调用并审计。
- 智能体：6 个一键部署模板（规划/写作/研究/代码/审计/运维），生成系统提示词、技能、工具白名单、沙箱策略与连接器。
- 连接器：TarsSecureGuard 网关、WorkBuddy（MCP/SSE/REST 可配置形态）、LobeHub/LobeChat（OpenAI 兼容）、通用 OpenAI 兼容、MCP stdio/HTTP 预留；密钥只存掩码、不回显、不落盘明文；`configured` 与 `reachable` 严格区分，必须真实探活。
- **多设备组网（Mesh）**：从 TSG v5.8.0（MIT）移植，UDP 18891 自动发现（`TSG-DISCOVER/1` 兼容）、Ed25519 + ML-DSA-65 双签能力卡、团队访问密钥信任、老板指纹钉扎、局域网团队通知与收件箱、派工单派发/回执/验收闭环、本地 DRF 调度（可选 Rust `tsg-meshd` sidecar）。详见 `docs/MESH.md`。
- **目标驱动的人机协作组织（v0.6.0，参考 Matrix 设计融合）**：用户只给目标，CEO 智能体输出计划（动态部门/负责人/Worker/Agential OKR/带依赖任务链/复核者/人工关口/预期证据）→ 人类审批 → 周期内并行执行就绪任务（Worker 隔离上下文 + 部门工具白名单 + `tm.org_context/tm.shared_list/tm.shared_read/tm.shared_write` 共享文件系统）→ 自动归档报告 → 独立复核（无复核者则自动校验，不伪造通过）→ 失败按次数重试并注入失败原因 → 人类关口自动停下等待决策 → 每轮周期前自动快照（含组织与导图）→ 周期后记分卡（价值点 V / Token / 每千 Token 价值 / 配置单价后算 VPTD）→ CEO 自动复盘追加任务（Agential OKR 闭环）并同步到导图投影分支（`collab → 部门 → OKR → 任务`）。人类可在驾驶舱 `/org.html` 审批、暂停/恢复、随时下指令、拍板人工决策、编辑改派任务、人工接管交付（必须写交付说明，记人类证据）、重置与回滚。新增 10 个 MCP 工具（共 30 个）、4 个内置工具（共 13 个）与 10 个 `org*` CLI 子命令；REST API 见 `docs/API.md`。
- **智能体交互平台（v0.5.0 起，真实执行）**：模型提供商接入（OpenAI 兼容带工具调用 / Anthropic 基础文本；API Key 以本机 AES-256-GCM 主密钥加密落盘、仅回显末 4 位；可选配置 `priceInPerM/priceOutPerM` 输入输出单价用于 VPTD 记分）、MCP Host（Streamable HTTP 与 stdio，发现/调用外部 MCP 工具）、TarsMind 自身 MCP Server（`POST /mcp`，共 30 个工具：v0.4.0 的节点/上下文/抓取/工具目录 + v0.5.0 的 `tarsmind_map_test/map_snapshots/map_snapshot/map_rollback/map_apply/map_optimize` + v0.6.0 的 `tarsmind_org_get/org_plan/org_approve/org_cycle/org_replan/org_directive/org_decide/org_task_update/org_pause/org_resume`，并配套 `tarsmind tools/tool/nodes/node-run/agent-chat/map-test/snapshots/rollback/optimize/org-*` Shell 直调）、带工具循环与多轮会话记忆的智能体对话、`agent_delegate` 智能体间委托（最多 2 层）、`prompt / agent / mcp` 链路编排、TSG 网关密钥绑定与探活。入口 `/agent.html`（首页顶栏「智能体工作台 →」）与 `/org.html`（「协作组织」），详见 `docs/AGENT_PLATFORM.md`。
- 角色与审计：`global_admin/admin/team_lead/user/agent/verifier/guest`，敏感操作校验角色并写审计。
- 自适应 UI：桌面、平板、390px 手机；移动端底部导航/单栏、触控目标 ≥40px；PWA manifest + 离线壳。

## 后端分层与共享模块

| 层 | 共享内容 | 原生/平台相关 |
| --- | --- | --- |
| 协议与格式 | `.tmind`、`.mindmap.json`、`.docx` 最小读写、REST 契约、Mesh 线协议 | — |
| 业务核心 | 导图模型/校验/布局、文档转换、时间轴、群命令解析、角色矩阵、系统目录、职业模板、智能体模板、审计、Mesh 身份/信任/通知/派工 | — |
| 存储 | 项目工作区 JSON 落盘（乐观锁）；`<data>/mesh/` 密钥与账本 | Android：Keystore + SAF/应用私有目录；HarmonyOS：Asset/KV + 应用沙箱 |
| 实时同步 | SSE 事件格式 | 安卓前台服务/通知；鸿蒙长时任务/通知 |
| UI | Web 组件（可在 WebView/ArkWeb 复用） | 安卓 Compose 壳、鸿蒙 ArkUI 壳、扫码、分享、Widget/卡片、软总线 |

详见 `docs/SHARED_MODULES.md`、`docs/MESH.md`、`android/README.md`、`harmony/README.md`。

## 目录

`cmd/tarsmind` CLI 与本地服务 · `internal/tmind` 核心库/服务端/内嵌前端/Mesh 集成 · `internal/mesh`、`internal/pqsign`、`internal/keyfile`（从 TSG MIT 移植）· `android/` Kotlin Compose 原生工程源码 · `harmony/` ArkTS/ArkUI 原生工程源码 · `docs/` · `licenses/` 与 `THIRD_PARTY_NOTICES.md` · `.github/workflows/` CI。

## 当前边界（如实说明）

- 本仓库 v0.6.0 为独立形态：可独立运行、自动登录、本地用户预览角色切换，移植了 TSG v5.8.0 的 MIT Mesh 组网内核，并新增真实模型/MCP/智能体/链路执行、导图测试/自动优化/快照回滚、目标驱动的多智能体协作组织与网关密钥绑定；不提供与 TSG 的同进程嵌入（`scripts/` 里旧的同步脚本已移除，与网关对接走“用户提供密钥 + HTTP API”的跨进程方式）。
- 之前的 `TARS_MIND_EMBED=1` / `X-TarsMind-Role` 信任头代码仍在，仅作为历史兼容开关保留，不应在新部署中开启；网关侧如要展示 TarsMind 应以独立服务/反向代理 + 密钥鉴权方式接入。
- 派工单目前只做到可靠送达、状态闭环与审计，不自动执行智能体任务；自动执行需后续接入智能体桥。
- 节点“运行”：agent/run/prompt 节点绑定平台智能体后真实调用模型与工具并回显；fetch/context/tool 节点真实抓取/构建/调用；未绑定智能体的普通编排节点仍如实标记为 `simulated`，不伪造智能体输出；连接器 `configured` 不等于已连通。
- 外部开源参考项目（MCP SDK、A2A SDK、Wails 等）尚未引入为运行时依赖；本版本只直接移植了 TSG 的 MIT 代码，MCP/模型调用/智能体引擎均为标准库自实现，许可证与修改记录见 `THIRD_PARTY_NOTICES.md`。
- 自动优化需要平台已配置真实模型 API Key 与平台智能体（不会用模拟结果冒充）；本机未配置时会返回明确错误并引导到 `/agent.html`。优化后测试以「无 error」为通过（warning 仍保留在报告与评分里），默认开启自动回滚；最多保留 30 个导图快照，快照持久化在工作区状态中，不写入 `.tmind` 导出文件。
- 智能体交互平台边界（Anthropic 仅基础文本、stdio 无 env/cwd、链路线性、Mesh 派工单不自动执行、自动优化测试语义范围）详见 `docs/AGENT_PLATFORM.md`。
- 协作组织（v0.6.0）边界：CEO 规划/Worker 执行/复核/复盘都需要已配置的真实模型智能体（未配置时会明确报错，不伪造结果）；动态部门最多 8 个、Objective 12 个、任务 24 个、每轮周期 40 轮上限、单共享产物 256KiB、导图投影节点上限 128（超出时记录 `syncError` 不伪造成功）；VPTD 美元口径依赖模型提供商配置输入/输出单价，未配置时只统计 Token 与每千 Token 价值点；人工接管必须填写交付说明并记为 `human` 复核；周期前自动快照包含 `org`，回滚会连同组织与导图一起恢复（旧快照无组织时保留当前组织并清空导图投影以便重新投影）。循环/嵌套委托仍依赖模型能力，未引入真实支付、域名或邮件等外部商业基础设施。
