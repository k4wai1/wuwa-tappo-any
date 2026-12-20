package com.k4wai1.wuwatappo

import android.graphics.Typeface
import android.view.View
import android.view.ViewGroup
import android.widget.TextView
import com.k4wai1.wuwatappo.mobile.Mobile
import java.io.File

/**
 * Fuente de la app. Prioridad: el subconjunto ligero ES/EN del Paso 2
 * (app-font.ttf vía FontPath(), decodificado con Typeface.createFromFile y
 * cacheado en memoria) y, si no existe, una .ttf/.otf local o la del sistema.
 * Nunca falla por ausencia de la fuente.
 */
object Fonts {
    @Volatile
    private var attemptedKey: String? = null
    @Volatile
    private var cached: Typeface? = null

    fun find(filesDir: File, cacheDir: File): Typeface? {
        val latin = try {
            Mobile.fontPath()
        } catch (_: Throwable) {
            ""
        }
        val key = "$latin|$filesDir|$cacheDir"
        if (attemptedKey == key) return cached
        val loaded = if (latin.isNotEmpty()) {
            try {
                Typeface.createFromFile(latin)
            } catch (_: Throwable) {
                null
            }
        } else {
            null
        } ?: load(filesDir, cacheDir)
        attemptedKey = key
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
        name.contains("app-font") -> 0
        name.contains("gensensrounded") -> 1
        name.contains("prompt") -> 2
        name.contains("nanumgothic") -> 3
        name.contains("sourcehan") -> 4
        name.contains("975maru") -> 5
        else -> 6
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
