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
  web/              index.html + app.css + app.js + manifest + sw.js（go:embed）
android/            Kotlin + Jetpack Compose 原生壳（WebView 复用 Web UI + 原生能力）
harmony/            ArkTS/ArkUI 原生壳（ArkWeb 复用 Web UI + 原生能力）
```

并发与一致性：每个项目 `Workspace` 有单调递增 `Rev`；文档/导图/时间轴更新携带 `baseRev`，不一致返回 409（冲突检测=乐观锁）；每次成功变更追加 `Revision` 并通过 SSE 广播事件；节点补丁与群命令在同一互斥区内更新画布、时间轴与群系统通知，保证群聊↔画布双向一致。

运行模式：`standalone`（独立本地）与 `gateway-embedded`（网关嵌入，`TARS_MIND_EMBED=1`）。网关发现：`GET /api/gateway/discover` 探测 `TARS_MIND_GATEWAY`（默认 `http://127.0.0.1:18889`）只读 `/health`。
