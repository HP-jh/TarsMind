package com.hpjh.tarsmind

import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.os.Build
import android.os.Bundle
import android.webkit.JavascriptInterface
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.viewinterop.AndroidView
import androidx.security.crypto.EncryptedSharedPreferences
import androidx.security.crypto.MasterKey
import java.net.HttpURLConnection
import java.net.URL
import kotlin.concurrent.thread

/** Android Keystore 加密存储：令牌与网关地址不落明文。 */
object SecureStore {
    private fun prefs(ctx: Context) = EncryptedSharedPreferences.create(
        ctx, "tarsmind_secure",
        MasterKey.Builder(ctx).setKeyScheme(MasterKey.KeyScheme.AES256_GCM).build(),
        EncryptedSharedPreferences.PrefKeyEncryptionScheme.AES256_SIV,
        EncryptedSharedPreferences.PrefValueEncryptionScheme.AES256_GCM
    )
    fun get(ctx: Context, k: String): String = prefs(ctx).getString(k, "") ?: ""
    fun put(ctx: Context, k: String, v: String) { prefs(ctx).edit().putString(k, v).apply() }
    fun clear(ctx: Context, k: String) { prefs(ctx).edit().remove(k).apply() }
}

/** 原生桥：暴露给 WebView 的系统能力（令牌、网关发现、分享、扫码入口）。 */
class TarsMindBridge(private val ctx: Context, private val onShare: (String) -> Unit, private val onScan: () -> Unit) {
    @JavascriptInterface fun getToken(): String = SecureStore.get(ctx, "token")
    @JavascriptInterface fun saveToken(t: String) = SecureStore.put(ctx, "token", t)
    @JavascriptInterface fun clearToken() = SecureStore.clear(ctx, "token")
    @JavascriptInterface fun gatewayUrl(): String = SecureStore.get(ctx, "gateway").ifEmpty { "http://127.0.0.1:18889" }
    @JavascriptInterface fun share(text: String) = onShare(text)
    @JavascriptInterface fun scanQr() = onScan()
    @JavascriptInterface fun isOnline(): Boolean {
        val cm = ctx.getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager
        return cm.getNetworkCapabilities(cm.activeNetwork)?.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET) == true
    }
    /** 探测网关 /health；返回版本 JSON 或 "unreachable"。 */
    @JavascriptInterface fun discoverGateway(): String {
        return try {
            val c = URL(gatewayUrl() + "/health").openConnection() as HttpURLConnection
            c.connectTimeout = 1500; c.readTimeout = 1500
            c.inputStream.bufferedReader().use { it.readText() }
        } catch (e: Exception) { "unreachable" }
    }
}

class MainActivity : ComponentActivity() {
    private var webView: WebView? = null
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContent { TarsMindApp(this) }
    }
    fun loadProject(url: String) { webView?.loadUrl(url) }
}

@Composable
fun TarsMindApp(activity: MainActivity) {
    var tab by remember { mutableStateOf("app") }
    var lastShared by remember { mutableStateOf("") }
    MaterialTheme {
        Scaffold(bottomBar = {
            NavigationBar {
                listOf("app" to "项目", "service" to "后台", "settings" to "设置").forEach { (id, label) ->
                    NavigationBarItem(selected = tab == id, onClick = { tab = id }, icon = {}, label = { Text(label) })
                }
            }
        }) { pad ->
            Column(Modifier.fillMaxSize().padding(pad)) {
                when (tab) {
                    "app" -> AndroidView(factory = { ctx ->
                        WebView(ctx).apply {
                            settings.javaScriptEnabled = true
                            settings.domStorageEnabled = true
                            webViewClient = WebViewClient()
                            addJavascriptInterface(TarsMindBridge(ctx, { txt -> lastShared = txt }, {}), "TarsMindNative")
                            loadUrl("http://127.0.0.1:18892/")
                            activity.webView = this
                        }
                    }, update = { it.loadUrl("javascript:void(0)") })
                    "service" -> Column(Modifier.padding(16.dp)) {
                        Text("后台保活：前台服务 + 常驻通知，保持 SSE 实时同步与运行回执")
                        Button(onClick = { activity.startForegroundService(Intent(activity, TarsMindService::class.java)) }) { Text("启动 TarsMind 前台服务") }
                        Button(onClick = { activity.stopService(Intent(activity, TarsMindService::class.java)) }) { Text("停止服务") }
                    }
                    else -> Column(Modifier.padding(16.dp)) {
                        Text("网关地址：" + SecureStore.get(activity, "gateway").ifEmpty { "http://127.0.0.1:18889" })
                        Text("最近分享：$lastShared")
                        Button(onClick = { SecureStore.clear(activity, "token") }) { Text("清除已保存令牌（Keystore 加密存储）") }
                    }
                }
            }
        }
    }
}
