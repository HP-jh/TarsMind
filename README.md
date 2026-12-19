# TarsMind

**跨客户端跨环境的智能体写作与交互编排软件**（工作名 TarsMind，版本线独立，从 `0.1.0` 起步）。

TarsMind 把 TarsSecureGuard v5.7 的 3D 分层思维导图产品化为独立软件：Obsidian 风格文档 + 9 层 3D 导图 + 可拖动时间轴 + 微信小群式协作 + 职业/系统目录 + 智能体与连接器编排，零第三方 Go 依赖、无 CGO、无 WebGL 重依赖。

## 快速开始

```bash
go build -o tarsmind ./cmd/tarsmind
./tarsmind serve --addr 127.0.0.1:18890 --data ~/.tarsmind        # 本地服务 + 浏览器
./tarsmind serve --no-browser                                     # 只起服务
./tarsmind validate demo.tmind
./tarsmind info demo.tmind
./tarsmind export demo.tmind --out ./out
./tarsmind import old.mindmap.json --out new.tmind                # 兼容网关旧导图
```

首次启动自动生成高强度随机访问令牌并写入 `<data>/access-key.txt`（0600）；前端通过仅回环可访问的 `/api/client/bootstrap` 自动登录，日志只打印掩码令牌。

## 功能

- `.tmind` 单文件容器（ZIP：manifest / document.md / mindmap.json / timeline.json / runs.jsonl / word.docx / attachments），带路径穿越与压缩炸弹防护；`tarsmind validate/info/export/import` CLI。
- 文档：预览/分栏/源码三模式、contenteditable 富文本工具栏、`[[wiki-link]]` 双链、反向链接、标签、大纲、搜索、自动保存、修订历史与恢复；最小 `.docx` 导入/导出（标准库 `archive/zip`，限制已如实标注）。
- 3D 导图：9 层语义、13 节点故事模板、CSS 3D 变换（无 WebGL/Three.js）、拖动节点、层调整、缩放旋转、双击回正、写回文档、校验、人工 A/B 选择、节点运行。
- 时间轴：拖动重排、里程碑开关、时间点编辑、心跳事件、3D 滑块展示。
- 群聊：朋友小群/项目群/智能体协作群；节点绑定群；`/node <id> status=<s>`、`/update <id> 内容`、`/run <id>`、`/choice <id> 选项` 命令经权限校验后更新画布并广播；节点变更、运行、人工选择自动发系统通知；SSE 实时同步，全部变更带 `rev` 与乐观锁（冲突 409）。
- 系统 → 功能 → 端点：内置系统目录（career/persona、editor、mindmap、timeline、groups、agent-bus、connectors、gateway、mesh、security），可添加 `system` 节点、调用并审计。
- 智能体：6 个一键部署模板（规划/写作/研究/代码/审计/运维），生成系统提示词、技能、工具白名单、沙箱策略与连接器。
- 连接器：TarsSecureGuard 网关、WorkBuddy（MCP/SSE/REST 可配置形态）、LobeHub/LobeChat（OpenAI 兼容）、通用 OpenAI 兼容、MCP stdio/HTTP 预留；密钥只存掩码、不回显、不落盘明文；`configured` 与 `reachable` 严格区分，必须真实探活。
- 角色与审计：`global_admin/admin/team_lead/user/agent/verifier/guest`，敏感操作校验角色并写审计。
- 自适应 UI：桌面、平板、390px 手机；移动端底部导航/单栏、触控目标 ≥40px；PWA manifest + 离线壳。

## 后端分层与共享模块

| 层 | 共享内容 | 原生/平台相关 |
| --- | --- | --- |
| 协议与格式 | `.tmind`、`.mindmap.json`、`.docx` 最小读写、REST 契约 | — |
| 业务核心 | 导图模型/校验/布局、文档转换、时间轴、群命令解析、角色矩阵、系统目录、职业模板、智能体模板、审计 | — |
| 存储 | 项目工作区 JSON 落盘（乐观锁） | Android：Keystore + SAF/应用私有目录；HarmonyOS：Asset/KV + 应用沙箱 |
| 实时同步 | SSE 事件格式 | 安卓前台服务/通知；鸿蒙长时任务/通知 |
| UI | Web 组件（可在 WebView/ArkWeb 复用） | 安卓 Compose 壳、鸿蒙 ArkUI 壳、扫码、分享、Widget/卡片、软总线 |

详见 `docs/SHARED_MODULES.md`、`android/README.md`、`harmony/README.md`。

## 目录

`cmd/tarsmind` CLI 与本地服务 · `internal/tmind` 核心库/服务端/内嵌前端 · `android/` Kotlin Compose 原生工程源码 · `harmony/` ArkTS/ArkUI 原生工程源码 · `docs/` · `scripts/sync-to-gateway.sh`（向网关 `tarsmind_dist/` 同步的适配脚本）· `.github/workflows/` CI。

## 当前边界（如实说明）

- 本仓库 v0.1.0 为独立本地形态：可独立运行、自动登录、本地用户预览角色切换。
- 与 TarsSecureGuard 的原生嵌入（网关 `/tarsmind/` + `/api/tarsmind/*` 适配）尚未合入网关仓库：网关侧 v5.8.0 正在由并发会话收尾，嵌入对接需在其落地后按 `docs/API.md` 的嵌入约定接线（`TARS_MIND_EMBED=1`、`X-TarsMind-Role/User/Display` 信任头、`/api/client/bootstrap` 同源注入）。
- 节点“运行”在本机未接入真实模型/外部智能体时如实标记为 `simulated`，不伪造输出；连接器 `configured` 不等于已连通。
