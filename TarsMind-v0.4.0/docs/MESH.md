# TarsMind Mesh（多设备组网）

从 TarsSecureGuard v5.8.0 移植（MIT，见 `THIRD_PARTY_NOTICES.md`），不依赖 TSG 进程、不读写 TSG 状态目录。线协议保持兼容，便于同一局域网里的 TSG 设备发现 TarsMind 节点。

## 默认值与端口

- TarsMind HTTP：`127.0.0.1:18892`（v0.2.0 起由 18890 改为 18892，避开 TSG 的 18889 管理端口 / 18890 本地模型端口）。
- Mesh 自动发现：UDP `18891`（`TSG-DISCOVER/1` 广播，10 秒一次，35 秒 TTL，包上限 16 KiB）。
- 同机同时跑 TSG 和 TarsMind 时 UDP 18891 会冲突：给 TarsMind 加 `--mesh-port 18893` 换端口，或 `--mesh-port -1` 关闭自动发现（HTTP 管理接口仍可用）。
- 数据目录：`<data>/mesh/`
  - `config.json`：节点配置（不保存私钥与访问密钥明文）
  - `mesh-key.bin`：Ed25519 私钥（TSG keyfile v2 容器，0600）
  - `mesh-key-pq.bin`：ML-DSA-65 种子（TSG keyfile v2 容器，0600）
  - `team-inbox.json`：团队通知收件箱（最多 200 条）
  - `team-tasks.json`：派工单账本（最多 200 条）

## 安全模型

- 能力卡：`mesh.Card`，Ed25519 自签 + 可选 ML-DSA-65 附加证明（`VerifyWithPolicy(requirePQ)`）；默认 `requirePQ=false`，可与旧节点互通；打开后只收双签卡。
- 身份分离：`NodeID`（设备）+ `AgentID`（智能体），默认 `tm-<hostname>-<6位随机>` / `tarsmind`，随机后缀避免同机多实例互相覆盖；可在 `mesh/config.json` 修改后重启，或用 `POST /api/mesh/profile` 改昵称/角色。
- 团队访问密钥：24 字节随机 base64url，只返回一次；配置只存 SHA-256 十六进制与末 6 位提示；信任新设备（`POST /api/mesh/trust`）先校验访问密钥，再验卡签名、过期与上限（128 台）。
- 老板指纹：把某设备设为 `owner` 时自动把其能力卡指纹钉到 `ownerFingerprint`；团队通知与派工单只接受该设备（未钉住时不做此限制，首次 `trust` 声称 `owner` 的设备会触发钉扎）。
- 团队通知：仅 `owner/admin` 可发；Ed25519 签名覆盖消息全部字段（除 `sig` 与 `read`）；接收端只认 Hub 内已信任设备，消息内容不写审计正文（只记 id/来源/字数）。
- 派工单：`dispatch`（主→从）、`receipt`（从→主）、`verdict`（主→从）均使用发送方自己的身份签名；接收端校验发送方是已信任设备、与本机账本内工单的派发/执行关系一致、时间戳在 ±10 分钟内、重复包幂等；状态：`assigned → running/waiting → done/rejected`。
- 防重放：任务信封（`POST /api/mesh/task`）由 `mesh.Hub` 校验 nonce；发现包/工单/通知均校验时间窗口。
- 所有 `/api/mesh/*` HTTP 接口都需要 TarsMind 访问令牌（`X-TarsMind-Token` 或 `Authorization: Bearer`）。

## HTTP API

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/mesh/status` | 组网状态、发现器地址/错误、本机身份摘要、成员数、sidecar 探测 |
| GET | `/api/mesh/card` | 本机能力卡（直接返回 mesh.Card JSON，可交给对端 trust） |
| POST | `/api/mesh/join` | body 为 mesh.Card JSON；验签并登记到 Hub |
| POST | `/api/mesh/task` | `{envelope, payloadBase64}` 任务信封验签/防重放准入 |
| GET | `/api/mesh/members` | Hub 已登记成员 |
| GET | `/api/mesh/discover` | 附近设备列表（含未信任）、本机信息、发现器状态 |
| POST | `/api/mesh/discover/scan` | 立即广播一次；发现器未启动返回 503 |
| POST | `/api/mesh/trust` | `{card, accessKey}`；先校验访问密钥，再验卡、去重、登记、更新发现器信任列表 |
| GET/POST | `/api/mesh/profile` | 读/改 `{nickname, role: owner\|admin\|member}`；role=owner 时自动钉扎本机指纹 |
| POST | `/api/mesh/access-key` | `{}` 首次生成/查看是否已设置（不回明文）；`{rotate:true}` 轮换并返回一次明文 |
| POST | `/api/mesh/notify/send` | `{text, recipients?}` 发送团队通知（UDP 广播给已连接/指定的已信任设备） |
| GET | `/api/mesh/inbox` | `{messages, unread, count}` 本机收件箱 |
| POST | `/api/mesh/inbox/read` | `{ids: []}`；空数组 = 全部标已读 |
| GET | `/api/mesh/tasks` | 本机工单（自己派的 + 派给自己的）与状态计数 |
| POST | `/api/mesh/tasks/dispatch` | `{title, detail, to?}` 派工（owner/admin）；`to` 为目标设备指纹，空=所有已连接设备 |
| POST | `/api/mesh/tasks/receipt` | `{id, state: running\|waiting, text}` 执行方回执 |
| POST | `/api/mesh/tasks/verdict` | `{id, accept, note}` 派工方验收/退回 |
| POST | `/api/mesh/schedule` | mesh.WireRequest；优先用可用的 `tsg-meshd` sidecar，否则本地 Go DRF 调度 |

## 与 TSG 的互通边界

- 线协议相同（`TSG-DISCOVER/1`、`TSG-TEAM/1`、`TSG-TASK/1`、`mesh.Card`、keyfile v2），同一局域网且都监听 UDP 18891 时可以互相发现→用访问密钥 `trust`→收发通知/派工。
- 但 TarsMind 是独立项目：不提供同进程嵌入，不信任网关注入的身份头；与 TSG 网关的其他交互应通过用户提供的密钥经 HTTP API 完成（例如连接器探活/调用）。
- 派工单不会自动执行智能体任务：当前版本只负责可靠送达与状态闭环；自动执行需要后续接入 TarsMind 的智能体桥（可参考 TSG `internal/agentbridge`）。