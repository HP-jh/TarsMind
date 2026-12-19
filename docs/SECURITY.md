# 安全模型

## 角色矩阵（与 TarsSecureGuard 同源）

`global_admin(70) > admin(60) > team_lead(50) > user(40) > agent(30) > verifier(20) > guest(10)`

| 操作 | 最低角色 / 约束 |
| --- | --- |
| 读取快照、目录、职业、系统目录 | 已认证（含 guest） |
| 编辑文档/导图/节点/时间轴、建群、部署智能体、配置连接器 | agent+ |
| 发群消息 | guest+；群命令按上表细分 |
| 运行节点 `/run` | agent+ 且非 verifier |
| 修改 system 节点状态 | admin+；verifier 仅可 `blocked/done` |
| 删除项目、读取审计、轮换/导入安全配置 | admin+，并写审计 |
| `/api/client/bootstrap` | 仅回环地址 + 同源 Origin 校验，返回 token 不写日志 |

所有权限校验在服务端 handler 层执行，不依赖前端隐藏按钮；失败返回 403/401，写操作审计落盘 `store/audit.json`（最多 500 条）。

## 密钥处理

- 访问令牌：32 字节随机（`tm_` + base64url），文件权限 0600；日志只打印掩码（`MaskKey`）。
- 连接器 API Key：内存中仅用于当次配置，持久层只存 `keyMasked`（首 4 + 6 个 * + 末 4），任何接口响应、列表、日志均不回显明文；测试覆盖响应字节不含明文。
- 嵌入模式：只接受网关注入的 `X-TarsMind-Role` 头；独立模式忽略该头，仅本地管理员可用 `X-TarsMind-View-Role` 降权预览。

## 传输与浏览器安全

响应头：`X-Content-Type-Options: nosniff`、`X-Frame-Options: SAMEORIGIN`、`Referrer-Policy: no-referrer`、CSP `default-src 'self'; script-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; connect-src 'self'`。前端无内联脚本、无 `eval`，动态 DOM 用 `textContent` 构建。

## 输入与资源限制

请求体上限 1–30 MiB（按接口）；文档 ≤ 2 MiB；节点 ≤ 128；连线 ≤ 256；.tmind 条目 ≤ 2000、单条 ≤ 16 MiB、总解压 ≤ 64 MiB、压缩比 > 100:1 且 > 512 KiB 拒绝；docx 请求体 ≤ 16 MiB。SSE 订阅每项目每连接缓冲 32 条，超出丢弃不阻塞写路径。

## 已知边界

- 单机本地模式默认绑定 `127.0.0.1`，不要直接暴露公网；如需远程访问应置于反向代理或网关联入后统一鉴权。
- 前端附件为 512 KiB 内联 data URL 演示实现；完整附件上传/预览与 .tmind 附件条目导入待后续版本。
