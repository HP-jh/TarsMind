# 共享模块与原生能力边界

## 跨端共享（协议/逻辑层）

| 模块 | 位置 | 复用方式 |
| --- | --- | --- |
| `.tmind` 格式、校验、打包解包 | `internal/tmind/format.go` | Go 库；Android/iOS 等非 Go 端按 `docs/FORMAT.md` 实现同构解析器（ZIP+JSON），CI 以同一组夹具校验 |
| 数据模型、9 层语义、系统目录、职业、智能体模板、角色矩阵 | `model.go` / `store.go` | 服务端唯一实现，移动端通过 REST 获取，不重复实现规则 |
| REST/SSE 契约 | `docs/API.md` | Android/Kotlin Retrofit 或 OkHttp、HarmonyOS `@ohos.net.http` + SSE 解析；本仓库原生客户端内置最小 `TarsMindApi` 客户端 |
| 导图渲染/编辑内核、编辑器、群聊组件 | `internal/tmind/web/*` | 同一套 Web UI 在桌面浏览器、Android WebView、HarmonyOS ArkWeb 复用；不另写第二套渲染逻辑 |
| 群命令解析、权限校验、乐观锁 | `store.go` | 只在服务端执行，所有客户端（Web/安卓/鸿蒙/网关设备）走同一 API |

## 各端必须原生的部分

| 能力 | Android（Kotlin + Jetpack Compose） | HarmonyOS（ArkTS/ArkUI） |
| --- | --- | --- |
| 壳与导航 | Compose 顶部栏/底部导航 + AndroidView(WebView) | ArkUI `Navigation` + `Web` 组件（ArkWeb） |
| 安全存储 | Android Keystore + EncryptedSharedPreferences 保存 token/网关地址 | `@ohos.security.asset`（Asset）或 Preferences 加密保存 |
| 后台与保活 | 前台服务 `TarsMindService`（`startForeground` + 常驻通知） | `ConnectionManager`/长时任务或 BackgroundTasksKit 按场景申请 |
| 通知 | NotificationChannel + 未读/运行完成提醒 | `@ohos.notificationManager` 通知请求 |
| 文件 | SAF（`ACTION_OPEN_DOCUMENT` / `ACTION_CREATE_DOCUMENT`）选 `.tmind`/`.docx` | `@ohos.file.picker` DocumentViewPicker 读写文件 |
| 扫码配对 | CameraX + ML Kit 扫码（或 ZXing）读取网关配对二维码 | `@ohos.multimedia.camera` + ScanKit（`@kit.ScanKit`） |
| 分享 | `Intent.ACTION_SEND`（分享文档/节点摘要） | Want + `@ohos.app.ability.common` 分享 |
| 网络发现 | NsdManager（mDNS）或局域网扫描 `127.0.0.1:18889` / 网段探测 `/health` | `@ohos.net.connection` 监听网络 + 探测 `/health`；分布式设备组网对接 `ohos-core-go` 与网关 mesh 协议 |
| 桌面入口 | 应用图标 + AppWidget/Shortcut 打开最近项目 | 元服务卡片/快捷方式（FormExtensionAbility，可选） |

## 构建入口

- 服务端/Web：`go build ./cmd/tarsmind`；CI `.github/workflows/build.yml` 跑 `go test ./...` 与 Linux/Windows/macOS/Android(arm64) 交叉编译。
- Android：`android/` 用 Android Studio / Gradle（AGP 8.x，Kotlin 2.x，Compose BOM）打开，`./gradlew assembleDebug`；本仓库只含源码工程，无二进制产物。
- HarmonyOS：`harmony/` 用 DevEco Studio（API 12+，Stage 模型）打开，`hvigorw assembleHap`；同样只含源码工程。
- 本云主机未安装 Android SDK / DevEco 工具链，故原生工程未在本机编译，仅通过代码评审与接口对照验证；Web 端已用 Chromium 实测。
