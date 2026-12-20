# 架构

```
cmd/tarsmind (CLI: serve/validate/info/export/import/version)
internal/tmind
  model.go           数据模型 + 9 层语义 + 13 节点故事模板 + 系统目录 + 5 职业 + 6 智能体模板
  format.go          .tmind ZIP 打包/解包/校验/概要 + .mindmap.json 兼容导入
  docx.go            最小 .docx 导出/导入（archive/zip + encoding/xml）
  store.go           项目工作区、乐观锁 rev、修订、群命令、运行记录、时间轴重排、智能体、连接器、审计、SSE 广播
  server.go          HTTP 路由、鉴权、安全头、身份解析、静态内嵌前端
  server_handlers.go REST 处理器 + 受限 MCP 工具 + 系统调用
  org_model.go / org_store.go / org_engine.go / org_handlers.go  协作组织：目标驱动规划、周期执行、复核、共享文件系统、记分卡、自动复盘、导图投影与快照（v0.6.0）
  org_modes.go       四种协作模式（co_ceo / human_ceo / ai_ceo / advisor）：提示词约束、默认审批/复盘策略、模式切换与自动连续推进（v0.7.0）
  kb_model.go / kb_engine.go / kb_handlers.go  项目知识库融合：内置 doc/mindmap/shared 实时来源、note/file/folder 持久化分块、纯标准库中英文检索与提示词注入（v0.7.0）
  openclaw.go / openclaw_handlers.go  OpenClaw 本机发现、JSON5 配置解析与脱敏分析、备份后写回/解除、对话桥 MCP 注册（v0.7.0）
  integrations_platform.go  平台助手连接登记与集成概览（v0.7.0）
  web/org.html + org.css + org.js  协作组织驾驶舱（目标向导 / 模式选择 / 组织架构 / OKR / 任务链 / 人类协同 / 产物 / 记分卡 / 周期 / 知识库融合 / 集成中心）
  web/theme.js + editor.css + editor.js  v0.7.1 统一编辑器外壳：默认浅色/可切深色主题、Vault 顶栏、文件树侧栏、平铺标签条、命令面板、状态栏；覆盖 /、/org.html、/agent.html
  mesh_service.go    Mesh 身份/密钥/能力卡/发现器/配置（MeshService）
  mesh_handlers.go   /api/mesh/* 状态、能力卡、信任、身份、访问密钥、调度
  mesh_team.go       团队通知签名/收件箱（TSG-TEAM/1）
  mesh_task.go       派工单派发/回执/验收账本（TSG-TASK/1）
  web/              index.html + app.css + app.js + agent.html + agent.css + agent.js + org.* + theme.js + editor.css + editor.js + manifest + sw.js（go:embed，三页共用编辑器外壳）
internal/mesh       从 TSG 移植的组网内核（能力卡、Hub、UDP 发现器、调度）
internal/pqsign     从 TSG 移植的 ML-DSA-65 签名封装（Go 1.27 crypto/mldsa）
internal/keyfile    从 TSG 移植的密钥文件容器 v2
android/            Kotlin + Jetpack Compose 原生壳（WebView 复用 Web UI + 原生能力）
harmony/            ArkTS/ArkUI 原生壳（ArkWeb 复用 Web UI + 原生能力）
```

并发与一致性：每个项目 `Workspace` 有单调递增 `Rev`；文档/导图/时间轴更新携带 `baseRev`，不一致返回 409（冲突检测=乐观锁）；每次成功变更追加 `Revision` 并通过 SSE 广播事件；节点补丁与群命令在同一互斥区内更新画布、时间轴与群系统通知，保证群聊↔画布双向一致。Mesh 侧用独立 `<data>/mesh/` 目录、`MeshService` 互斥区与账本；发现器只在 `serve` 启动时绑定 UDP，不随 `NewServer` 隐式占用端口。

运行模式：独立本地 `standalone`（默认，`127.0.0.1:18892`）。与 TSG 网关保持两个独立进程，通过用户提供的密钥与 HTTP API 交互；历史 `gateway-embedded`（`TARS_MIND_EMBED=1`）代码仅为兼容保留，不再作为目标架构。网关发现：`GET /api/gateway/discover` 探测 `TARS_MIND_GATEWAY`（默认 `http://127.0.0.1:18889`）只读 `/health`。

v0.7.0 数据流：知识库 `KB` 随项目工作区 JSON 持久化（快照只保存摘要 `kbSnapshotLite`，来源全文与分块不进入快照/`.tmind`）；检索在锁外读取工作区快照后即时构建内置来源并合并用户分块；CEO 规划/复盘与 Worker 提示词统一经 `kbContextFor` 注入带 `[KB:来源#序号]` 的片段。协作模式保存在 `OrgState.Mode/ModeChangedAt`，模式默认只影响“省略时”的审批/复盘开关，显式请求优先。OpenClaw 集成与平台状态解耦：`discoverOpenClaw` 只读分析且脱敏；写回配置先备份再原子替换；对话桥把网关令牌写入 `<data>` 下 0600 文件，平台 JSON 只记录命令与参数路径。当前助手直连登记保存在 `PlatformState.AssistantLink`，只做状态与审计，不替代 `/mcp` 的 Bearer 鉴权。
