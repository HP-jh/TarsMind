# Third-Party Notices

TarsMind 自身以 MIT 许可证发布（见根目录 `LICENSE`）。下列代码/设计来自其他 MIT 项目，已保留原版权与许可证文本，并注明修改处。

## TarsSecureGuard（TSG）

- 来源：https://github.com/HP-jh/TarsSecureGuard，提交 `c863c4d0c1447cb25e1c1acfe9f7ba4c545311fc`（v5.8.0）
- 许可证：MIT，Copyright (c) 2026 TarsSecureGuard Contributors；全文见 `licenses/TarsSecureGuard-MIT.txt`
- 移植到 TarsMind 的部分与修改：
  - `internal/mesh/`：来自 TSG `internal/mesh/`，仅把 `pkg/pqsign` 导入路径改为 `github.com/HP-jh/TarsMind/internal/pqsign`；
  - `internal/pqsign/`：来自 TSG `pkg/pqsign/`，原样移植；
  - `internal/keyfile/`：来自 TSG `internal/keyfile/`，仅修改测试中的导入路径；
  - `internal/tmind/mesh_service.go`、`mesh_team.go`、`mesh_task.go`、`mesh_handlers.go`：基于 TSG 根包 `mesh_discovery.go`、`mesh_discover_http.go`、`mesh_http.go`、`mesh_team.go`、`mesh_task.go`、`mesh_api.go`、`mesh_profile_http.go` 的业务逻辑改为 TarsMind 的 `MeshService` 结构实现，状态目录独立放在 `<data>/mesh/`；默认节点 ID 增加随机后缀避免同机多实例覆盖；修正了跨设备回执/验收消息的发送方身份与验签归属（TSG 原实现只做了单机账本测试）。
  - 未移植：TSG 的 Rust `tsg-meshd` sidecar 仅保留可选探测与调用接口，不随仓库分发；`agentbridge` 相关的 mesh 派工自动执行尚未接入。