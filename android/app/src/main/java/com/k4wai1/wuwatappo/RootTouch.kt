package com.k4wai1.wuwatappo

import java.util.concurrent.TimeUnit

/**
 * Detección opcional de pulsos táctiles globales con root.
 * Sólo interpreta líneas EV_KEY/BTN_TOUCH con valor 1 de /dev/input/event*
 * vía `getevent -l`; descarta y nunca guarda/loguea códigos de tecla ni
 * coordenadas.
 */
class RootTouchWatcher(
    private val onPulse: () -> Unit,
    private val onExit: (() -> Unit)? = null
) {
    @Volatile
    private var running = false
    @Volatile
    private var process: Process? = null
    private var thread: Thread? = null

    fun isRunning(): Boolean = running

    fun start(): Boolean {
        if (running) return true
        if (!suAvailable()) return false
        running = true
        val t = Thread({
            var p: Process? = null
            try {
                p = ProcessBuilder("su", "-c", "getevent -l /dev/input/event*")
                    .redirectErrorStream(true)
                    .start()
                process = p
                p.inputStream.bufferedReader().useLines { lines ->
                    for (line in lines) {
                        if (!running) break
                        if (isTouchDownLine(line)) {
                            onPulse()
                        }
                    }
                }
            } catch (_: Throwable) {
            } finally {
                val wasRunning = running
                running = false
                try {
                    p?.destroy()
                } catch (_: Throwable) {
                }
                process = null
                if (wasRunning) {
                    try {
                        onExit?.invoke()
                    } catch (_: Throwable) {
                    }
                }
            }
        }, "wuwa-root-touch")
        t.isDaemon = true
        thread = t
        t.start()
        return true
    }

    fun stop() {
        running = false
        try {
            process?.destroy()
        } catch (_: Throwable) {
        }
        thread?.interrupt()
        thread = null
        process = null
    }

    companion object {
        private fun isTouchDownLine(line: String): Boolean {
            val upper = line.uppercase()
            if (!upper.contains("EV_KEY") || !upper.contains("BTN_TOUCH")) return false
            if (upper.contains("UP")) return false
            return upper.contains("DOWN") ||
                upper.contains(" 1") ||
                upper.endsWith(" 1") ||
                upper.endsWith(" 00000001")
        }

        fun suAvailable(): Boolean {
            var p: Process? = null
            return try {
                p = ProcessBuilder("su", "-c", "true").redirectErrorStream(true).start()
                val exit = waitExit(p, 3000)
                if (exit == null) {
                    try {
                        p.destroy()
                    } catch (_: Throwable) {
                    }
                    false
                } else {
                    exit == 0
                }
            } catch (_: Throwable) {
                false
            } finally {
                try {
                    p?.destroy()
                } catch (_: Throwable) {
                }
            }
        }

        private fun waitExit(p: Process, timeoutMs: Long): Int? {
            val deadline = System.currentTimeMillis() + timeoutMs
            while (System.currentTimeMillis() < deadline) {
                try {
                    return p.exitValue()
                } catch (_: IllegalThreadStateException) {
                }
                try {
                    TimeUnit.MILLISECONDS.sleep(50)
                } catch (_: InterruptedException) {
                    return null
                }
            }
            return null
        }
    }
}
