package com.prnmjpngst.pemanggilan.service

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.Service
import android.os.Build
import android.content.Context
import android.content.Intent
import android.content.SharedPreferences
import android.os.IBinder
import androidx.core.app.NotificationCompat
import com.prnmjpngst.pemanggilan.AppConfig
import com.prnmjpngst.pemanggilan.AudioPlayer
import com.prnmjpngst.pemanggilan.Vehicle
import com.prnmjpngst.pemanggilan.buildClips
import com.prnmjpngst.pemanggilan.configFlow
import com.prnmjpngst.pemanggilan.createApi
import com.prnmjpngst.pemanggilan.isGagal
import com.prnmjpngst.pemanggilan.isLulus
import com.prnmjpngst.pemanggilan.saveConfig
import com.prnmjpngst.pemanggilan.toVehicle
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import java.util.UUID

class AnnouncerService : Service() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private var loopJob: Job? = null

    override fun onCreate() {
        super.onCreate()
        createChannel()
        startForeground(1, buildNotification("Pemanggilan aktif"))
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (loopJob == null) {
            loopJob = scope.launch { runLoop() }
        }
        return START_STICKY
    }

    override fun onDestroy() {
        scope.cancel()
        super.onDestroy()
    }

    override fun onBind(intent: Intent?): IBinder? = null

    private suspend fun runLoop() {
        while (scope.isActive) {
            try {
                val cfg = applicationContext.configFlow().first()
                val api = createApi(cfg.baseUrl, cfg.apiKey)
                val prefs = applicationContext.getSharedPreferences("device", Context.MODE_PRIVATE)
                var deviceId = prefs.getString("device_id", null)
                if (deviceId == null) {
                    deviceId = UUID.randomUUID().toString()
                    prefs.edit().putString("device_id", deviceId).apply()
                }
                val deviceName = prefs.getString("device_name", Build.MODEL) ?: Build.MODEL
                try { api.registerDevice(mapOf("id" to deviceId, "name" to deviceName)) } catch (_: Exception) {}
                val paused = try { api.meta().body()?.paused == true } catch (_: Exception) { false }
                val resp = api.vehicles()
                if (resp.isSuccessful) {
                    val items = resp.body()?.items ?: emptyList()
                    val vehicles = items.map { it.toVehicle() }
                    if (!paused) {
                    // Handle web-requested plays (targeted)
                    val processedPrefs = applicationContext.getSharedPreferences("processed_plays", Context.MODE_PRIVATE)
                    val processedPlays = (processedPrefs.getStringSet("ids", null) ?: emptySet<String>()).toMutableSet()
                    for (v in vehicles) {
                        val playId = v.playRequestId ?: "${v.id}:${v.playRequestedAt}"
                        if ((v.playTargetDevice == null || v.playTargetDevice == deviceId) &&
                            v.playRequestedAt != null && (v.playedAt == null || v.playRequestedAt > v.playedAt) &&
                            !processedPlays.contains(playId)) {
                            val plate = v.field(cfg, "plate")
                            val gagal = isGagal(v, cfg)
                            val clips = buildClips(plate, gagal)
                            var success = true
                            repeat(cfg.repeatCount.coerceAtLeast(1)) { i ->
                                if (!AudioPlayer.playSequence(applicationContext, clips)) success = false
                                if (i < cfg.repeatCount - 1) delay(cfg.repeatDelaySec * 1000L)
                            }
                            // Mark as processed regardless of success to avoid infinite retries
                            processedPlays.add(playId)
                            processedPrefs.edit().putStringSet("ids", processedPlays).apply()
                            try { api.played(v.id, mapOf("success" to success, "error" to (if (success) "" else "playback failed"))) } catch (_: Exception) {}
                        }
                    }
                    // Handle web test commands (targeted)
                    val processedCmdsPrefs = applicationContext.getSharedPreferences("processed_commands", Context.MODE_PRIVATE)
                    val processedCmds = (processedCmdsPrefs.getStringSet("ids", null) ?: emptySet<String>()).toMutableSet()
                    try {
                        val cmds = api.commands("1").body()?.commands ?: emptyList()
                        for (c in cmds) {
                            if (c.targetDevice != null && c.targetDevice != deviceId) continue
                            if (c.doneAt != null || processedCmds.contains(c.id)) continue
                            val plate = c.plate ?: ""
                            val gagal = c.gagal
                            val success = if (c.type == "mulai-uji") {
                                AudioPlayer.playClip(applicationContext, "mulai-uji.mp3")
                            } else {
                                val clips = buildClips(plate, gagal)
                                AudioPlayer.playSequence(applicationContext, clips)
                            }
                            processedCmds.add(c.id)
                            processedCmdsPrefs.edit().putStringSet("ids", processedCmds).apply()
                            try { api.commandDone(c.id, mapOf("success" to success, "error" to (if (success) "" else "playback failed"))) } catch (_: Exception) {}
                        }
                    } catch (_: Exception) {}
                    // auto play gagal: only if enabled

                    if (cfg.autoPlayGagal) {
                        val pendingGagal = vehicles.filter { isGagal(it, cfg) && it.status != "done" }
                        for (v in pendingGagal) {
                            // simple throttle: play if never called or last called > repeatDelay
                            val shouldPlay = v.lastCalledAt == null ||
                                (System.currentTimeMillis() - (parseTime(v.lastCalledAt) ?: 0L)) > cfg.repeatDelaySec * 1000L
                            if (shouldPlay) {
                                playVehicle(cfg, v, api)
                            }
                        }
                    }
                    if (cfg.autoPlayLulus) {
                        val pendingLulus = vehicles.filter { isLulus(it, cfg) && it.status != "done" && it.calledCount == 0 }
                        for (v in pendingLulus) {
                            playVehicle(cfg, v, api)
                        }
                    }
                    } // end if (!paused)
                }
            } catch (e: Exception) {
                // ignore, retry next cycle
            }
            val cfg = applicationContext.configFlow().first()
            delay(cfg.pollIntervalSec * 1000L)
        }
    }

    private suspend fun playVehicle(cfg: AppConfig, v: Vehicle, api: com.prnmjpngst.pemanggilan.PemanggilanApi) {
        val plate = v.field(cfg, "plate")
        val gagal = isGagal(v, cfg)
        val clips = buildClips(plate, gagal)
        repeat(cfg.repeatCount.coerceAtLeast(1)) { i ->
            AudioPlayer.playSequence(applicationContext, clips)
            if (i < cfg.repeatCount - 1) delay(cfg.repeatDelaySec * 1000L)
        }
        try { api.call(v.id) } catch (_: Exception) {}
    }

    private fun parseTime(s: String?): Long? {
        if (s == null) return null
        return try { java.time.Instant.parse(s).toEpochMilli() } catch (_: Exception) { null }
    }

    private fun createChannel() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val ch = NotificationChannel("pemanggilan", "Pemanggilan", NotificationManager.IMPORTANCE_LOW)
            (getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager).createNotificationChannel(ch)
        }
    }

    private fun buildNotification(text: String): Notification =
        NotificationCompat.Builder(this, "pemanggilan")
            .setContentTitle("Pemanggilan")
            .setContentText(text)
            .setSmallIcon(android.R.drawable.ic_media_play)
            .setOngoing(true)
            .build()
}