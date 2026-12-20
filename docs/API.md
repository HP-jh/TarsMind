# TarsMind HTTP API（REST + SSE）

认证：`X-TarsMind-Token: <token>` 或 `Authorization: Bearer`，或 Cookie `tmind_token`（前端 bootstrap 后写入）。独立模式本地管理员为 `global_admin`，可用 `X-TarsMind-View-Role` 预览低权限角色。历史兼容的 `TARS_MIND_EMBED=1` 会信任 `X-TarsMind-Role / X-TarsMind-User / X-TarsMind-Display`，新部署不要开启，TarsMind 与 TSG 网关之间应通过用户提供的密钥走跨进程 HTTP API。

| 方法 | 路径 | 角色 | 说明 |
| --- | --- | --- | --- |
| GET | `/api/health` `/api/info` | 公开 | 版本、定位、模式、健康状态 |
| GET | `/api/client/bootstrap` | 仅回环同源 | 返回 token、模式、身份、网关地址（供本机前端自动登录） |
| GET | `/api/identity/me` | 已认证 | 身份、角色、团队、能力、模块、clientMode |
| GET | `/api/catalog` | 已认证 | 系统目录（系统→功能→调用方→角色→运行端→状态） |
| GET/POST | `/api/personas` · `/api/personas/import` | 读 / admin | 职业列表；导入网关职业（对齐字段） |
| GET | `/api/agent-templates` | 已认证 | 智能体模板 |
| GET | `/api/audit` | admin | 审计日志 |
| GET | `/api/node-types` | 已认证 | 14 种节点类型目录（id/label/icon/hint/group） |
| GET | `/api/gateway/discover` | 已认证 | 探测 `TARS_MIND_GATEWAY`（默认 http://127.0.0.1:18889）的 `/health`，不读取/转发密钥 |
| GET/POST | `/api/mcp/tools` · `/api/mcp/call` | 已认证 | 受限 MCP 工具清单与调用（node.patch / timeline.reorder / group.post / tool.call / project.get） |
| GET/POST | `/api/projects` | 读 / agent+ | 项目列表、新建 `{name,positioning,template:story\|blank}` |
| POST | `/api/projects/import-tmind` | agent+ | `{dataBase64,name}` 导入 .tmind |
| GET/DELETE | `/api/projects/{id}` | 读 / admin | 快照 / 删除（审计） |
| GET | `/api/projects/{id}/export.tmind` | 已认证 | 导出 .tmind |
| POST | `/api/projects/{id}/doc` | agent+ | `{baseRev,doc}` 乐观锁更新；过期 `409 {conflict:true,rev}` |
| PUT | `/api/projects/{id}/mindmap` | agent+ | `{baseRev,mindmap}` 整体保存并校验 |
| POST | `/api/projects/{id}/nodes` | agent+ | 新建节点 `{type,title,parentId?,layer?,x?,y?,prompt?,agentId?,tools?,context?,sources?,url?,serverId?,tool?,args?,config?}`，自动分配 ID 并写回文档/修订 |
| POST | `/api/projects/{id}/nodes/{nid}/patch` | agent+ | 更新 title/status/type/layer/x/y/z/prompt/output/selected/groupId/agentId/providerId/runtime/skill/context/sources/url/fetchMode/tools/serverId/tool/args/config/systemId；自动系统通知绑定群 |
| POST | `/api/projects/{id}/nodes/{nid}/run` | 非 guest/verifier | 按类型真实执行并回显 `{ok,run,simulated,echoed,error}`：agent/run/prompt 调绑定智能体（节点 tools 覆盖白名单），fetch 抓 URL，context 构建上下文，tool 调 MCP/内置工具；未绑定智能体的普通节点回退 `simulated` |
| POST | `/api/projects/{id}/timeline/reorder` | agent+ | `{baseRev,ids[]}` 拖动重排 |
| PATCH | `/api/projects/{id}/timeline/{eid}` | agent+ | milestone/done/at/title |
| POST | `/api/projects/{id}/heartbeat` | agent+ | 写入心跳事件（kind/title/nodeId） |
| POST | `/api/projects/{id}/revisions/{rev}/restore` | agent+ | 恢复文档修订 |
| POST | `/api/projects/{id}/validate` | 已认证 | 结构校验 |
| POST | `/api/projects/{id}/docx/export` · `/docx/import` | 读 / agent+ | 最小 .docx 导出（二进制）/ 导入（请求体为 docx 字节） |
| POST | `/api/projects/{id}/persona` | agent+ | `{personaId}` 应用职业预设 |
| POST | `/api/projects/{id}/import-mindmap` | agent+ | 兼容导入旧 `.mindmap.json` |
| GET/POST | `/api/projects/{id}/groups` | 读 / agent+ | 群列表 / 建群 `{name,kind:friends\|project\|agents,members[]}` |
| GET/POST | `/api/projects/{id}/groups/{gid}/messages` | 读 / guest+ | 消息历史 / 发消息（识别群命令） |
| GET/POST | `/api/projects/{id}/agents` · DELETE `/agents/{aid}` | 读 / agent+ | 已部署智能体 / 一键部署 `{templateId}` / 移除 |
| GET/POST | `/api/projects/{id}/connectors` · POST `/connectors/{cid}/probe` · DELETE | 读 / agent+ | 连接器（密钥仅掩码）/ 真实探活 / 删除 |
| GET | `/api/projects/{id}/events` | 已认证（Cookie） | SSE：doc/mindmap/timeline/node/run/group/message/agent/connector/snapshot/org，带 rev |
| GET/POST | `/api/projects/{id}/snapshots` | 读 / agent+ | v0.5.0：快照元数据列表（最新在前）/ 创建手动快照 `{name,reason}`；返回 `{ok,snapshot,snapshots}` |
| GET | `/api/projects/{id}/snapshots/{sid}` | 已认证 | 读取完整快照（含导图与文档） |
| POST | `/api/projects/{id}/snapshots/{sid}/rollback` | agent+ | 回滚到快照 `{restoreDoc?:true,reason?}`；回滚前自动生成「回滚前自动备份」，返回 `{ok,rolledBackTo,backupSnapshot,rev,mindmapVersion,docVersion,org}`；v0.6.0 快照含 `org` 时一并恢复协作组织并同步导图投影 |
| POST | `/api/projects/{id}/map/test` | 已认证 | v0.5.0：导图测试，返回 `{ok,report:{score,errors,warnings,issues[],...}}` |
| POST | `/api/projects/{id}/map/apply` | agent+ | v0.5.0：批量原子更新 `{baseRev?,ops[],summary?,snapshotName?}`；自动快照、校验失败不落地、同步文档节点行，返回 `{ok,result}` |
| POST | `/api/projects/{id}/map/optimize` | agent+ | v0.5.0：智能体自动优化闭环 `{agentId?,instruction?,autoRollback?}`（最多 240s），返回 `{ok,result,error}`；关闭自动回滚传 `autoRollback:false` |

## 群命令格式（写入文档，权限校验后生效）

- `/node <id> status=<pending|running|waiting|done|blocked|failed>`：agent+；修改 `system` 节点需 admin；`verifier` 仅可设为 `blocked/done`。
- `/update <id> <内容>`：agent+，写入节点输出。
- `/run <id> [说明]`：非 guest/verifier；写入运行记录与时间轴 run 事件。
- `/choice <id> <选项>`：从节点 `options` 中选定，记录人工决策。

## Mesh 多设备组网接口

所有 `/api/mesh/*` 都需要 TarsMind 访问令牌。完整字段与示例见 `docs/MESH.md`。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/mesh/status` | 发现器状态、本机身份摘要、成员数、sidecar 探测 |
| GET | `/api/mesh/card` | 本机能力卡（Ed25519 + ML-DSA-65 双签） |
| POST | `/api/mesh/join` | 登记对端能力卡 |
| POST | `/api/mesh/task` | 任务信封准入（验签/防重放/等级校验） |
| GET | `/api/mesh/members` | 已登记成员 |
| GET | `/api/mesh/discover` | 附近设备（含未信任）+ 本机信息 |
| POST | `/api/mesh/discover/scan` | 立即广播一次（发现器未启动返回 503） |
| POST | `/api/mesh/trust` | `{card, accessKey}` 先验访问密钥，再验签信任 |
| GET/POST | `/api/mesh/profile` | 昵称 / 角色（owner/admin/member）；owner 自动钉老板指纹 |
| POST | `/api/mesh/access-key` | 首次生成或 `{rotate:true}` 轮换访问密钥（明文只返回一次） |
| POST | `/api/mesh/notify/send` | 团队通知（老板/管理员） |
| GET | `/api/mesh/inbox` · POST `/api/mesh/inbox/read` | 收件箱 / 标已读 |
| GET | `/api/mesh/tasks` | 派工单与状态计数 |
| POST | `/api/mesh/tasks/dispatch` · `/receipt` · `/verdict` | 派工 / 回执 / 验收 |
| POST | `/api/mesh/schedule` | DRF 资源调度（可选 Rust `tsg-meshd` sidecar） |

## 与 TSG 网关的跨进程约定

- TarsMind 是独立服务，默认 `127.0.0.1:18892`；TSG 网关默认 `18889`（管理）/ `18890`（本地模型）。
- 网关如需接入 TarsMind，应把它作为独立进程/反向代理目标访问，或让 TarsMind 在连接器里填入用户在网关侧创建的密钥后调用网关 API；不得共享进程内存、配置文件或直接信任身份头。
- `/api/gateway/discover` 只做只读 `/health` 探测；密钥不写入日志、不在列表回显。


## 协作组织 API（v0.6.0）

所有接口均需认证；写操作需非 guest/verifier 角色。长任务（plan/replan/cycle）服务端使用独立超时（plan/replan 5 分钟、cycle 20 分钟、实际 HTTP 客户端建议 21 分钟），并通过 `orgMu` 防重入。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/projects/{id}/org` | 读取协作组织状态（无组织返回 `{ok:true,org:null}`）；包含 departments/objectives/tasks/decisions/directives/artifacts/scorecards/cycles/agentPool/phase/running/syncError 等 |
| POST | `/api/projects/{id}/org/plan` | 用户给出目标，CEO 智能体真实规划 `{goal,ceoAgentId,agentIds[],instruction?,charter?,mode?,autoApprove?,autoReplan?}`；`autoApprove/autoReplan` 省略时按协作模式默认；默认停在 `awaiting_approval`；自动建协作群并同步导图；重新规划会清理旧组织与旧导图投影分支（旧快照保留）并复用旧指挥部群 |
| POST | `/api/projects/{id}/org/approve` | 人类审批计划 → `active` |
| POST | `/api/projects/{id}/org/pause` · `/org/resume` | 暂停 / 恢复（`paused` 时拒绝运行周期） |
| POST | `/api/projects/{id}/org/cycle` | `{parallel?:2-6, autoContinue?, maxCycles?}` 运行周期（`autoContinue` 仅 `ai_ceo`，最多 5 轮）；周期前自动快照 → 并行执行 ready 任务 → 自动归档报告+登记产物 → 复核/自动校验 → 失败重试/人工关口停下 → 记分卡 → OKR 推导 → 自动 CEO 复盘（`autoReplan`）→ 同步导图；返回 `{ok,org,cycle,cycles}` |
| POST | `/api/projects/{id}/org/replan` | `{instruction?}` CEO 复盘（active/completed 可调用）：追加任务或调整未完成任务；消费未消费指令并写时间轴/群消息/同步导图 |
| POST | `/api/projects/{id}/org/directives` | `{text}` 人类指令（最高优先级，注入下一轮 Worker 上下文并在复盘时消费标记） |
| POST | `/api/projects/{id}/org/decisions/{did}` | `{choice,note?}` 处理人工关口决策（`did` 可为 decisionId 或 taskId；重复决策报错） |
| POST | `/api/projects/{id}/org/tasks/{tid}` | 局部更新任务 `{title?,description?,assigneeAgentId?,reviewerAgentId?,priority?,maxAttempts?,humanGate?,decisionQuestion?,decisionNote?,expectedProof?,status?}`；改派/重排/阻塞/重试（重试清空 attempts/error） |
| POST | `/api/projects/{id}/org/tasks/{tid}/takeover` | `{note}` 人工接管并交付（`note` 必须非空；记 human 证据、`reviewStatus=human`、任务直接 done） |
| POST | `/api/projects/{id}/org/reset` | 重置组织并清理导图投影分支（Running 时拒绝；不删除历史快照与共享目录文件） |
| GET | `/api/projects/{id}/org/artifacts/{aid}` | 下载共享产物；返回文件字节与 Content-Type，`Content-Disposition: inline; filename*=UTF-8''…`；html 产物强制 `text/plain` 防内联执行 |

## 协作模式、知识库与集成 API（v0.7.0）

协作组织 `POST /org/plan` 支持 `mode`（`co_ceo|human_ceo|ai_ceo|advisor`）与可选 `autoApprove/autoReplan`（省略按模式默认）；`POST /org/cycle` 支持 `autoContinue/maxCycles`（仅 `ai_ceo`，`maxCycles` 1–5 默认 3，响应含 `cycle` 与 `cycles`）。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/org/modes` | 列出 4 种协作模式说明、默认自动审批/复盘、是否可自动连续推进 |
| POST | `/api/projects/{id}/org/mode` | `{mode, applyDefaults?}` 切换协作模式；运行中返回错误；写审计/时间轴/群消息并同步导图 |
| GET | `/api/projects/{id}/kb` | 知识库视图：`enabled/autoDoc/autoMindmap/autoShared/stats/sources`（来源不含全文，只含元数据与错误） |
| PUT | `/api/projects/{id}/kb/settings` | `{enabled?,autoDoc?,autoMindmap?,autoShared?}` 更新融合开关与内置来源开关 |
| POST | `/api/projects/{id}/kb/sources` | `{kind:"note"|"file"|"folder", name?, path?, content?}` 添加来源并即时切片（note 用 content，file/folder 用本机 path） |
| DELETE | `/api/projects/{id}/kb/sources/{sid}` | 删除用户来源（内置来源 `builtin:*` 返回 400） |
| POST | `/api/projects/{id}/kb/reindex` | 重新读取全部用户文件/目录并重建索引；失败保留旧索引并标记来源错误 |
| POST | `/api/projects/{id}/kb/search` | `{query, topK?}` 手动检索，返回带 `chunkId`（`来源ID#序号`）与 `[KB:来源#序号]` 引用的命中 |
| GET | `/api/integrations/overview` | 聚合当前助手连接信息（`endpoint`、模板、工具预览、登记状态）与本机 OpenClaw 发现/分析结果 |
| POST | `/api/integrations/openclaw/analyze` | 重新发现本机 OpenClaw 并分析配置；不返回 token/password/headers/env 值 |
| POST | `/api/integrations/openclaw/install` | `{method:"npm", confirm:true}` 执行 `npm install -g openclaw@latest`（需 admin，不执行 curl|bash） |
| POST | `/api/integrations/openclaw/configure` | `{confirm:true, linkTarsMind?, registerBridge?}` 先备份再写 `mcp.servers.tarsmind`，可选注册「OpenClaw 对话桥」（需 admin，凭据存 0600 文件） |
| POST | `/api/integrations/openclaw/unlink` | `{confirm:true}` 先备份再删除 `mcp.servers.tarsmind` 并移除对话桥（需 admin） |
| POST | `/api/integrations/assistant/connect` | `{name?, client?, via?, note?}` 登记当前助手连接状态（写权限）并返回最新助手信息 |
| POST | `/api/integrations/assistant/disconnect` | 解除当前助手连接登记（需 admin） |

## 智能体交互平台 API（v0.3.0 起，v0.5.0 / v0.6.0 / v0.7.0 扩展）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/platform/overview` | 模型/MCP/智能体/链路数量、版本、网关状态 |
| GET/POST | `/api/models` | 列出 / 新建或更新模型提供商（`name,kind,baseUrl,model,apiKey,priceInPerM?,priceOutPerM?`）；密钥仅回显 `keyMasked`；单价单位为美元/百万 token（≥0，可选，配置后协作记分卡计算 `costUsd` 与 `VPTD`） |
| DELETE | `/api/models/{id}` | 删除模型提供商 |
| POST | `/api/models/{id}/probe` | 真实 `GET {baseUrl}/models` 探活（带解密后的密钥） |
| POST | `/api/models/{id}/chat` | 直接调用模型 `{messages\|prompt, system, model}` |
| GET/POST | `/api/mcp/servers` | 列出 / 新建或更新 MCP 服务器（`transport:http,url` 或 `transport:stdio,command,args`） |
| DELETE | `/api/mcp/servers/{id}` | 删除 MCP 服务器 |
| POST | `/api/mcp/servers/{id}/discover` | MCP 握手并刷新 `tools` |
| POST | `/api/mcp/servers/{id}/invoke` | 直接调用某服务器工具 `{tool, arguments}` |
| GET/POST | `/api/agents` | 列出 / 新建或更新智能体（`name,providerId,model,systemPrompt,allowedTools,canDelegate`） |
| DELETE | `/api/agents/{id}` | 删除智能体 |
| POST | `/api/agents/{id}/chat` | 对话 `{prompt, sessionId?}` → `{result:{reply,sessionId,steps,usage}}`，含工具循环与委托 |
| GET | `/api/agents/{id}/messages?sessionId=` | 查看该智能体的会话消息 |
| GET/POST | `/api/chains` | 列出链路与最近运行记录 / 新建或更新链路 `{name,steps:[{id,type,prompt\|agent\|mcp,...}]}` |
| DELETE | `/api/chains/{id}` | 删除链路 |
| POST | `/api/chains/{id}/run` | 执行链路 `{input}` → `{ok, run}` |
| GET/POST | `/api/gateway/binding` | 查看 / 保存 TSG 网关地址与密钥（密文落盘，仅回显 `keyMasked`） |
| POST | `/api/gateway/binding/probe` | 带 `Authorization: Bearer` 与 `X-TSG-Key` 探活 `gatewayUrl/health` |
| POST | `/mcp` | TarsMind 自身 MCP Server（JSON-RPC 2.0，需令牌）：`initialize`、`ping`、`tools/list`、`tools/call`。共 35 个工具：基础/平台 5 个 + v0.4.0 的 `tarsmind_node_types`、`tarsmind_nodes_list`、`tarsmind_node_get`、`tarsmind_node_create`、`tarsmind_node_patch`、`tarsmind_node_run`、`tarsmind_context`、`tarsmind_fetch_url`、`tarsmind_tools_catalog` + v0.5.0 的 `tarsmind_map_test`、`tarsmind_map_snapshots`、`tarsmind_map_snapshot`、`tarsmind_map_rollback`、`tarsmind_map_apply`、`tarsmind_map_optimize` + v0.6.0 的 `tarsmind_org_get`、`tarsmind_org_plan`、`tarsmind_org_approve`、`tarsmind_org_cycle`、`tarsmind_org_replan`、`tarsmind_org_directive`、`tarsmind_org_decide`、`tarsmind_org_task_update`、`tarsmind_org_pause`、`tarsmind_org_resume` + v0.7.0 的 `tarsmind_org_mode`、`tarsmind_kb_get`、`tarsmind_kb_search`、`tarsmind_kb_add`、`tarsmind_kb_reindex`；Shell 使用 `tarsmind tools/tool/nodes/node-run/agent-chat/map-test/snapshots/rollback/optimize/org-*/org-mode/kb*` 直调 |

详细语义、安全设计与边界见 `docs/AGENT_PLATFORM.md`。
