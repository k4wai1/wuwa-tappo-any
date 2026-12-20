package com.k4wai1.wuwatappo

import android.graphics.Typeface
import android.view.View
import android.view.ViewGroup
import android.widget.TextView
import java.io.File

/**
 * Carga una fuente .ttf/.otf desde el directorio local de datos con fallback
 * automático a la fuente del sistema. No intenta decodificar .woff2.
 */
object Fonts {
    @Volatile
    private var attemptedDir: File? = null
    @Volatile
    private var cached: Typeface? = null

    fun find(filesDir: File, cacheDir: File): Typeface? {
        if (attemptedDir == filesDir) return cached
        val loaded = load(filesDir, cacheDir)
        attemptedDir = filesDir
        cached = loaded
        return loaded
    }

    private fun load(filesDir: File, cacheDir: File): Typeface? {
        val candidates = ArrayList<File>()
        val dirs = listOf(
            File(filesDir, "fonts"),
            File(filesDir, "data/wuwa-tappo-any/assets/fonts"),
            File(filesDir, "data/wuwa-tappo-any/assets"),
            filesDir,
            File(cacheDir, "fonts")
        )
        for (dir in dirs) {
            if (!dir.isDirectory) continue
            val files = try {
                dir.listFiles() ?: continue
            } catch (_: Throwable) {
                continue
            }
            for (f in files) {
                if (!f.isFile) continue
                val name = f.name.lowercase()
                if (!name.endsWith(".ttf") && !name.endsWith(".otf")) continue
                val len = try {
                    f.length()
                } catch (_: Throwable) {
                    0L
                }
                if (len <= 0L || len > 40_000_000L) continue
                candidates.add(f)
            }
            if (candidates.isNotEmpty()) break
        }
        if (candidates.isEmpty()) return null
        candidates.sortWith(compareBy<File> { fontPriority(it.name.lowercase()) }.thenBy { it.name })
        for (f in candidates) {
            try {
                return Typeface.createFromFile(f)
            } catch (_: Throwable) {
            }
        }
        return null
    }

    private fun fontPriority(name: String): Int = when {
        name.contains("prompt") -> 0
        name.contains("gensensrounded") -> 1
        name.contains("nanumgothic") -> 2
        name.contains("sourcehan") -> 3
        name.contains("975maru") -> 4
        else -> 5
    }

    fun apply(view: View?, typeface: Typeface?) {
        if (view == null || typeface == null) return
        when (view) {
            is TextView -> view.typeface = typeface
            is ViewGroup -> {
                for (i in 0 until view.childCount) {
                    apply(view.getChildAt(i), typeface)
                }
            }
        }
    }
}
