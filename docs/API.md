# TarsMind HTTP API（REST + SSE）

认证：`X-TarsMind-Token: <token>` 或 `Authorization: Bearer`，或 Cookie `tmind_token`（前端 bootstrap 后写入）。独立模式本地管理员为 `global_admin`，可用 `X-TarsMind-View-Role` 预览低权限角色；嵌入模式（`TARS_MIND_EMBED=1`）信任网关注入的 `X-TarsMind-Role / X-TarsMind-User / X-TarsMind-Display`。

| 方法 | 路径 | 角色 | 说明 |
| --- | --- | --- | --- |
| GET | `/api/health` `/api/info` | 公开 | 版本、定位、模式、健康状态 |
| GET | `/api/client/bootstrap` | 仅回环同源 | 返回 token、模式、身份、网关地址（供本机前端自动登录） |
| GET | `/api/identity/me` | 已认证 | 身份、角色、团队、能力、模块、clientMode |
| GET | `/api/catalog` | 已认证 | 系统目录（系统→功能→调用方→角色→运行端→状态） |
| GET/POST | `/api/personas` · `/api/personas/import` | 读 / admin | 职业列表；导入网关职业（对齐字段） |
| GET | `/api/agent-templates` | 已认证 | 智能体模板 |
| GET | `/api/audit` | admin | 审计日志 |
| GET | `/api/gateway/discover` | 已认证 | 探测 `TARS_MIND_GATEWAY`（默认 http://127.0.0.1:18889）的 `/health`，不读取/转发密钥 |
| GET/POST | `/api/mcp/tools` · `/api/mcp/call` | 已认证 | 受限 MCP 工具清单与调用（node.patch / timeline.reorder / group.post / tool.call / project.get） |
| GET/POST | `/api/projects` | 读 / agent+ | 项目列表、新建 `{name,positioning,template:story\|blank}` |
| POST | `/api/projects/import-tmind` | agent+ | `{dataBase64,name}` 导入 .tmind |
| GET/DELETE | `/api/projects/{id}` | 读 / admin | 快照 / 删除（审计） |
| GET | `/api/projects/{id}/export.tmind` | 已认证 | 导出 .tmind |
| POST | `/api/projects/{id}/doc` | agent+ | `{baseRev,doc}` 乐观锁更新；过期 `409 {conflict:true,rev}` |
| PUT | `/api/projects/{id}/mindmap` | agent+ | `{baseRev,mindmap}` 整体保存并校验 |
| POST | `/api/projects/{id}/nodes/{nid}/patch` | agent+ | 更新 title/status/layer/x/y/z/prompt/output/selected/groupId；自动系统通知绑定群 |
| POST | `/api/projects/{id}/nodes/{nid}/run` | 非 guest/verifier | 派发运行记录（本机未接真实模型时状态 `simulated`） |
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
| GET | `/api/projects/{id}/events` | 已认证（Cookie） | SSE：doc/mindmap/timeline/node/run/group/message/agent/connector，带 rev |

## 群命令格式（写入文档，权限校验后生效）

- `/node <id> status=<pending|running|waiting|done|blocked|failed>`：agent+；修改 `system` 节点需 admin；`verifier` 仅可设为 `blocked/done`。
- `/update <id> <内容>`：agent+，写入节点输出。
- `/run <id> [说明]`：非 guest/verifier；写入运行记录与时间轴 run 事件。
- `/choice <id> <选项>`：从节点 `options` 中选定，记录人工决策。

## 网关嵌入约定（预留，待网关侧接入）

- 网关提供 `/tarsmind/` 静态入口（`tarsmind_dist/` + `//go:embed`）与 `/api/tarsmind/*` 反向代理；注入 `TARS_MIND_EMBED=1` 与身份头。
- 嵌入模式下 TarsMind 以网关身份为准，`/api/client/bootstrap` 由网关同源引导接口交付。
