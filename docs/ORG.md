# TarsMind 协作组织（v0.6.0）

目标驱动的人机协作运行时：用户给出目标与章程，CEO 智能体规划组织与任务链，周期引擎并行执行、收集证据、复核、计分、自动复盘并同步到思维导图；人类只在关键节点审批、拍板、下指令、改派或接管。

## 流程

1. **目标 → CEO 规划**（`POST /org/plan`）：CEO 真实模型调用，产出租 JSON（部门/负责人/Worker/Agential OKR/带依赖任务/复核者/人工关口/预期证据）。默认停在 `awaiting_approval`，自动建协作群并同步导图；重新规划会清理旧组织与旧导图投影分支（历史快照保留）并复用旧指挥部群。
2. **人类审批**（`/org/approve`）→ `active`。
3. **运行周期**（`/org/cycle`）：
   - 周期前自动快照「协作周期 N 前备份」（含 `org`，可整栈回滚）；
   - 只执行依赖满足的 `ready/pending` 任务；普通任务按并发信号量（默认 3、最大 6）并行；
   - 人工关口无人类备注/决策时转 `needs_human` 并创建/复用待决策；
   - Worker 使用独立会话，获得 `tm.org_context`、`tm.shared_list/read/write`、导图/文档内置工具与部门工具白名单；自动写入共享报告 `departments/<deptId>/tasks/<taskId>-c<cycle>-a<attempt>.md` 并登记产物；
   - 复核者返回 `{verdict,score,reasons,missing}`；无复核者时自动校验并标注 `auto_pass`；失败按 `maxAttempts` 重试并向 Worker 注入上次未通过原因；
   - 记分卡：`V = 完成基础 10 + 通过证据奖励(上限 18) + 共享产物 5 + 复核通过 3 + 人工关口 5`；Token 取模型 usage；配置模型单价（`/api/models` 的 `priceInPerM/priceOutPerM`，或在 `/agent.html` 模型表单填写）时计算 `costUsd`（保留 6 位小数，避免小样本被抹零）与 `VPTD = V / costUsd`，始终计算 `valuePer1kTokens = V / (tokens/1000)`；智能体工具循环的 Token 按多轮调用累加（`accumulateUsage`），未配置单价不虚构美元成本；
   - OKR 进度由任务完成度推导，数值型 KR 同步当前值；全部任务完成后阶段变为 `completed`；
   - 满足条件时（`active/completed`、无待人工决策、`autoReplan`）自动触发内部 CEO 复盘：追加任务、调整未完成任务、消费指令，必要时把 `completed` 拉回 `active`，写时间轴/群消息并同步导图。
4. **人类协同**：随时下发指令（最高优先级，注入 Worker 上下文并在复盘消费）；处理人工决策（选方案 + 备注）；编辑改派任务/改优先级/改证据；人工接管交付（必须填写交付说明，记 `human` 证据与 `reviewStatus=human`）；暂停/恢复/重置。
5. **快照回滚**：`POST /api/projects/{id}/snapshots/{sid}/rollback` 恢复快照中的 `org` 并重新应用 `MapNodes/MapBranchID`；旧版快照无 `org` 时保留当前组织但清空投影节点以便重新同步。

## 智能体工具（13 个内置）

`tm.context`、`tm.list_nodes`、`tm.doc.read`、`tm.fetch_url`、`tm.map_test`、`tm.map_snapshots`、`tm.map_snapshot`、`tm.map_rollback`、`tm.map_apply`、`tm.org_context`、`tm.shared_list`、`tm.shared_read`、`tm.shared_write`。

## MCP 与 CLI

MCP Server（`POST /mcp`）新增：`tarsmind_org_get/plan/approve/cycle/replan/directive/decide/task_update/pause/resume`（共 30 个工具）。CLI 新增：`org`、`org-plan`、`org-approve`、`org-cycle`、`org-replan`、`org-directive`、`org-decide`、`org-task-update`、`org-pause`、`org-resume`。

## 边界

- 规划、执行、复核、复盘都需要真实模型调用；未配置智能体/模型会报错，不伪造执行。
- 自动复盘产生的 Token 计入组织累计 `tokensIn/tokensOut`，不计入单轮记分卡。
- 部门上限 8、Objective 12、任务 24、共享产物 256KiB、周期 40、指令 100、导图投影节点上限 128。
- html 产物下载强制 `text/plain`，防止内联执行。
- 前端入口 `/org.html`；CSP 禁止内联脚本，所有动态 DOM 用 `textContent` 构建。
