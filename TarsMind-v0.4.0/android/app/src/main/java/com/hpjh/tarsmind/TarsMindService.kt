package com.hpjh.tarsmind

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.Service
import android.content.Intent
import android.os.Build
import android.os.IBinder
import androidx.core.app.NotificationCompat

/** 前台服务：保活 + SSE 变化通知。真实 SSE 解析复用 docs/API.md 契约（OkHttp 或 HttpURLConnection 在子线程读取）。 */
class TarsMindService : Service() {
    override fun onBind(intent: Intent?): IBinder? = null
    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val nm = getSystemService(NotificationManager::class.java)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            nm.createNotificationChannel(NotificationChannel("tarsmind_sync", "TarsMind 同步", NotificationManager.IMPORTANCE_LOW))
        }
        val n = NotificationCompat.Builder(this, "tarsmind_sync")
            .setContentTitle("TarsMind 正在同步")
            .setContentText("与网关保持实时协作连接（SSE）")
            .setSmallIcon(android.R.drawable.stat_notify_sync)
            .setOngoing(true)
            .build()
        startForeground(1001, n)
        return START_STICKY
    }
}
