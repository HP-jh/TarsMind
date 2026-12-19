# TarsMind 智能体交互平台（v0.3.0）

v0.3.0 把原先只有模板/探活的“智能体与连接器”升级为**真实可执行的智能体交互内核**：接入真实模型、连接 MCP 工具、智能体带工具循环对话与相互委托、链路编排，以及用用户密钥与 TSG 网关交互。全部只用 Go 标准库，零第三方依赖、无 CGO。前端入口：`http://127.0.0.1:18892/agent.html`（首页顶栏「智能体工作台 →」）。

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
| 测试 | `internal/tmind/platform_test.go` | 密钥加解密/错密钥、模型探活与真实请求头、MCP 发现+调用、智能体工具循环、委托、链路、MCP Server 协议、网关密钥探活、stdio MCP 子进程 |

## 关键设计

- **模型调用是真实的**：`POST /api/models/{id}/chat` 与智能体对话都会向 `baseUrl + /chat/completions` 发 HTTP 请求（Anthropic 为 `baseUrl + /messages`）；失败返回上游状态与截断后的响应，不伪造成功。
- **智能体 → 工具**：模型返回 `tool_calls` 后，引擎按绑定表执行 MCP 工具，把结果作为 `role=tool` 消息回填，再请求模型，直到模型给出最终文本或无工具调用。每次工具成败写入步骤轨迹与审计。
- **智能体 → 智能体**：开启 `canDelegate` 的智能体获得 `agent_delegate(agentId, prompt)` 工具，可调用另一个已配置智能体并拿到其最终回复；最多两层，禁止自调用，子调用拥有独立临时会话。
- **TarsMind → 外部 MCP**：在 UI/API 注册 MCP 服务器（HTTP 或 stdio），点击发现后工具写入服务器记录；智能体只看到白名单允许的工具，工具名对模型做安全字符归一（如 `mockmcp__echo`）。
- **外部 → TarsMind**：`POST /mcp` 实现 MCP JSON-RPC（需 TarsMind 令牌）：`initialize`、`ping`、`tools/list`、`tools/call`；内置工具 `tarsmind_overview`、`tarsmind_projects_list`、`tarsmind_agents_list`、`tarsmind_agent_chat`、`tarsmind_chain_run`。
- **链路**：按顺序执行并保存最近 50 次运行记录；某步失败则保留前面步骤输出并标记 `ok=false` 与错误。
- **TSG 网关**：`/api/gateway/binding` 保存网关地址与密钥（密文落盘，仅回显末 4 位）；`/api/gateway/binding/probe` 向 `gatewayUrl + /health` 发请求，带 `Authorization: Bearer <key>` 与 `X-TSG-Key`，返回可达/错误并写审计。与 TSG 之间没有同进程共享或身份头信任。
- **权限与审计**：写操作要求 `CanWrite`（非 guest/verifier）；所有模型/MCP/智能体/链路/网关配置与调用写 `Store.Audit`，审计内容不含明文密钥。

## 当前边界（如实说明）

- Anthropic 适配仅为基础文本 Messages，不支持工具调用；需要工具循环请使用 OpenAI 兼容端点（DeepSeek、通义、Moonshot、Ollama、vLLM、LobeHub 等均兼容）。
- stdio MCP 每次发现/调用拉起一次子进程，未提供 `env`、`cwd` 配置与常驻会话；需要环境变量的 MCP 建议改用 HTTP 传输或从启动 TarsMind 的环境继承。
- 链路是线性步骤，无条件分支、并行、循环与人工审批节点；智能体委托上限 2 层。
- 派工单（Mesh）仍只负责可靠送达与回执/验收闭环，尚未自动触发智能体执行。
- 工作台 UI 面向本机单用户；多设备访问仍依赖 Mesh 的团队访问密钥与后续网关侧代理。
