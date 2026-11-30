package com.prnmjpngst.pemanggilan

import android.content.Context
import android.media.MediaPlayer
import kotlinx.coroutines.delay
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlin.coroutines.resume

object AudioPlayer {
    suspend fun playClip(context: Context, name: String): Boolean {
        return suspendCancellableCoroutine { cont ->
            val mp = MediaPlayer()
            var done = false
            fun finish(ok: Boolean) {
                if (done) return
                done = true
                try { mp.release() } catch (_: Exception) {}
                if (cont.isActive) cont.resume(ok)
            }
            try {
                val afd = context.assets.openFd("audio/$name")
                mp.setDataSource(afd.fileDescriptor, afd.startOffset, afd.length)
                afd.close()
                mp.setOnCompletionListener { finish(true) }
                mp.setOnErrorListener { _, _, _ -> finish(false); true }
                mp.prepare()
                mp.start()
            } catch (e: Exception) {
                finish(false)
            }
            cont.invokeOnCancellation {
                try { mp.release() } catch (_: Exception) {}
            }
        }
    }

    suspend fun playSequence(context: Context, items: List<Any>): Boolean {
        var ok = true
        for (item in items) {
            when (item) {
                is String -> if (!playClip(context, item)) ok = false
                is Int -> delay(item.toLong())
                is Long -> delay(item)
            }
        }
        return ok
    }

    fun stop() {}
}