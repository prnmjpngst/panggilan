package com.prnmjpngst.pemanggilan

import android.content.Context
import android.media.MediaPlayer
import kotlinx.coroutines.delay
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlin.coroutines.resume

object AudioPlayer {
    suspend fun playClip(context: Context, name: String) {
        suspendCancellableCoroutine<Unit> { cont ->
            val mp = MediaPlayer()
            try {
                val afd = context.assets.openFd("audio/$name")
                mp.setDataSource(afd.fileDescriptor, afd.startOffset, afd.length)
                afd.close()
                mp.setOnCompletionListener {
                    mp.release()
                    if (cont.isActive) cont.resume(Unit)
                }
                mp.setOnErrorListener { _, _, _ ->
                    mp.release()
                    if (cont.isActive) cont.resumeWithException(RuntimeException("MediaPlayer error"))
                    true
                }
                mp.prepare()
                mp.start()
            } catch (e: Exception) {
                mp.release()
                if (cont.isActive) cont.resumeWithException(e)
            }
            cont.invokeOnCancellation {
                try { mp.release() } catch (_: Exception) {}
            }
        }
    }

    suspend fun playSequence(context: Context, items: List<Any>) {
        for (item in items) {
            when (item) {
                is String -> playClip(context, item)
                is Int -> delay(item.toLong())
                is Long -> delay(item)
            }
        }
    }

    fun stop() {}
}