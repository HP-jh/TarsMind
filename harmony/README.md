# TarsMind HarmonyOS 原生客户端（ArkTS / ArkUI，Stage 模型）

独立打包的 HarmonyOS 原生工程源码（DevEco Studio，API 12+），不是网页壳替代品：
- 生命周期：`entry` 模块 `EntryAbility`（`module.json5` 中声明）；`Index.ets` 使用 ArkUI `Web` 组件（ArkWeb）加载并复用 TarsMind Web UI，同一套导图/编辑/群聊组件。
- 原生能力：`@ohos.net.http` 调 TarsMind REST、SSE 用 `@ohos.net.http` 的流式或 `webview` 事件；`@ohos.security.asset`（Asset）保存令牌与网关地址；`@ohos.file.picker` DocumentViewPicker 选 `.tmind`；`@ohos.multimedia.camera` + ScanKit（`@kit.ScanKit`）扫码配对网关二维码；`Want` 分享；`@ohos.app.ability.wantAgent`；分布式设备组网与 `ohos-core-go` / 网关 mesh 协议互操作（设备发现后通过 `/health` 与网关配对码接入）。
- 后台：`BackgroundTasksKit` 长时任务（按场景申请 `dataTransfer`/`taskKeeping`）与 `@ohos.notificationManager` 通知。
- 仓颉（Cangjie）：仅在后续需要高性能 SSE 编解码或分布式软总线桥接时以独立模块拼接；当前全部用 ArkTS/ArkUI。

## 构建

```bash
# DevEco Studio 打开 harmony/ 目录，或使用 hvigorw
hvigorw assembleHap --mode module -p product=default
```
本仓库只含源码；云主机未安装 DevEco 工具链，未在本机编译。
