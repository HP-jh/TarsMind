# TarsMind Android 原生客户端（Kotlin + Jetpack Compose）

不是响应式网页替代品：这是独立打包的 Android 原生 App 工程源码（Gradle 构建）。
- 壳与导航：Jetpack Compose（`MainActivity.kt`），底部导航（项目 / 服务 / 设置），`AndroidView` 内嵌 WebView 复用 TarsMind Web UI（同一套编辑/导图/群聊组件）。
- 原生桥（`TarsMindBridge`）：`getToken()` 从 Android Keystore 加密存储读取；`saveToken()/clearToken()`；`pickFile()/saveFile()` 走 SAF；`scanQr()` 走 CameraX/ML Kit；`share(text)` 走 `Intent.ACTION_SEND`；`discoverGateway()` 探测本机/局域网网关 `/health`。
- 后台保活：`TarsMindService` 前台服务 + 通知渠道，保持与网关的 SSE 长连接（`TarsMindEvents`）。
- 文件：SAF `ACTION_OPEN_DOCUMENT` / `ACTION_CREATE_DOCUMENT` 读写 `.tmind`。
- 安全存储：`SecureStore` 使用 Android Keystore AES-GCM 封装 SharedPreferences 密文。
- 网络状态：`ConnectivityManager` 监听并在恢复时重连。

## 构建

```bash
cd android && ./gradlew assembleDebug     # 需要 Android SDK 34+ 与 AGP 8.x
```
本仓库只提交源码，不含 Gradle Wrapper 二进制与 APK；当前云主机未安装 Android SDK，未在本机编译。
