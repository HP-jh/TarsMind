# .tmind 格式规范（formatVersion 1）

`.tmind` 是基于 Go 标准库 `archive/zip` 的单文件容器。MIME 建议 `application/vnd.tarsmind+zip`。

## 条目

| 条目 | 必填 | 说明 |
| --- | --- | --- |
| `manifest.json` | 是 | format=`tarsmind`、formatVersion、appVersion、id、name、positioning、docVersion、mindmapVersion、createdAt、updatedAt、files、license |
| `document.md` | 是 | 文档正文（Markdown + `[[wiki-link]]` + 内联附件引用），≤ 2 MiB |
| `mindmap.json` | 是 | schemaVersion=1、layers(≤9)、nodes(≤128)、edges(≤256)、version |
| `timeline.json` | 是 | version、events[]（id/kind/title/nodeId/at/order/milestone/done） |
| `runs.jsonl` | 是（可为空） | 每行一个 RunRecord（id/nodeId/status/startedAt/finishedAt/output/runtime） |
| `word.docx` | 否 | 可选最小 Word 文档（ZIP），随容器携带 |
| `attachments/<name>` | 否 | 附件二进制，不压缩（Store），总解压体积 ≤ 64 MiB |

## 导图层级（9 层）

0 positioning 项目定位 · 1 prompt 提示词与任务 · 2 agent 智能体与客户端 · 3 collab 多智能体协作 · 4 review 复核与审计 · 5 choice 人工决策 · 6 summary 总结 · 7 module 模块沉淀 · 8 develop 后续开发

节点类型：`keypoint/prompt/context/fetch/agent/tool/run/config/collab/review/choice/output/module/system`（旧 `note` 等未知类型导入时在 UI 按要点展示）。`system` 节点必须带 `systemId` 且出现在系统目录中。

v0.4.0 新增可选富化字段（全部 `omitempty`，向后兼容 v0.3.x）：`agentId/providerId/context/sources[]/url/fetchMode/tools[]/serverId/tool/args{}/config{}/lastRunId/lastRunAt`；RunRecord 新增 `agentId/sessionId/tool/tools[]/steps[]/error`。

v0.5.0 工作区状态新增可选 `mapSnapshots[]`（仅服务端项目 JSON 持久化，不写入 `.tmind` 导出）：每项为 `MapSnapshot{id,name,reason,by,at,auto,nodeCount,rev,mindmapVersion,docVersion,mindmap,doc}`，单项目最多 30 个、滚动淘汰最旧。新增时间轴事件类型 `optimize` / `rollback`；节点通过 `ApplyMapOps` 可批量更新 `parentId/type/title/prompt/status/layer/x/y/z/agentId/providerId/runtime/skill/context/url/fetchMode/serverId/tool/systemId/output/groupId/selected/tools/sources/options/args/config`，`connect_nodes` 产生的非父子引用边同样存放在 `mindmap.edges`（`from/to/label`），UI 以虚线展示。

## 安全边界（`Unpack` 强制）

- 路径穿越：拒绝绝对路径、盘符、反斜杠、`..` 段、空名与 NUL。
- 压缩炸弹：条目数 ≤ 2000；单条解压 ≤ 16 MiB（元数据 ≤ 8 MiB）；总解压 ≤ 64 MiB；Deflate 条目解压 > 512 KiB 且压缩比 > 100:1 时拒绝。
- 结构校验：节点/连线/时间轴引用必须闭合；层号 0..8；parentId 必须存在。任何失败返回 `ErrZipSlip / ErrBomb / ErrBadFormat` 前缀错误，CLI 输出 `INVALID: …`。

## 兼容与 CLI

- 导入旧版网关 `.mindmap.json`（`ImportMindmapJSON`，`tarsmind import old.mindmap.json --out new.tmind`）。
- `tarsmind validate <file>` 校验；`info` 输出概要；`export --out DIR [--mindmap-only]` 解包。
- 服务端导出 `GET /api/projects/{id}/export.tmind`，导入 `POST /api/projects/import-tmind`（base64）。

## 最小 .docx（明确限制）

导出使用 `archive/zip` 生成 `[Content_Types].xml`、`_rels/.rels`、`word/document.xml`（段落、Heading1-3、ListParagraph、Quote）。导入提取 `w:p` 与 `w:t`，映射标题/列表/引用为 Markdown。
**不支持**：批注、修订、页眉页脚、图表、图片、域代码、合并单元格、样式表、宏。界面与 API 响应头 `X-TarsMind-Docx-Limitation` 如实标注。

## v0.6.0 协作组织状态

工作区项目 JSON 可选 `org` 字段（`OrgState`）：`goal/charter/planSummary/ceoAgentId/agentPool/phase(auto awaiting_approval|active|paused|completed)/autoApprove/autoReplan/running/groupID/branchRootID/departments[]/objectives[]/tasks[]/decisions[]/directives[]/artifacts[]/scorecards[]/cycles[]/cycleCount/tokensIn/tokensOut/costUsd/syncError/createdAt/updatedAt`。`MapSnapshot` 增加可选 `org`（快照元数据 `hasOrg`）。共享文件系统位于 `<data>/shared/<projectId>/<rel>`（单文件上限 256KiB），产物登记在 `org.artifacts[]`；导图投影写为 `collab → 部门(collab) → OKR(prompt) → 任务(run)`，总节点上限 128。新增时间轴事件 kind：`org-plan / org-cycle / org-task / org-human / org-sync / org-replan`；`.tmind` 导出容器不包含组织状态。
