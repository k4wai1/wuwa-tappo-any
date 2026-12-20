package com.k4wai1.wuwatappo

import android.content.Context
import android.content.SharedPreferences
import com.k4wai1.wuwatappo.mobile.Mobile
import java.util.Locale

/**
 * Preferencia de idioma de la app. Sólo se soportan ES/EN (la fuente del
 * subconjunto del Paso 2 también); "sistema" usa el idioma del dispositivo y
 * cae a inglés si no es español.
 */
object LocalePrefs {
    const val PREFS_NAME = "settings"
    const val KEY_LANGUAGE = "language"
    const val SYSTEM = "system"
    const val SPANISH = "es"
    const val ENGLISH = "en"

    fun stored(prefs: SharedPreferences): String {
        val local = prefs.getString(KEY_LANGUAGE, null)
        if (local != null) return local
        // Si Go aún no expuso la preferencia, se usa la guardada en config.json.
        return try {
            Mobile.language().ifEmpty { SYSTEM }
        } catch (_: Throwable) {
            SYSTEM
        }
    }

    fun save(context: Context, value: String) {
        context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            .edit().putString(KEY_LANGUAGE, value).apply()
        try {
            Mobile.setLanguage(value)
        } catch (_: Throwable) {
        }
    }

    /** Idioma efectivo de la app ("es" o "en"). */
    fun effective(prefs: SharedPreferences): String {
        val chosen = stored(prefs)
        if (chosen == SPANISH || chosen == ENGLISH) return chosen
        return fromSystem(Locale.getDefault())
    }

    private fun fromSystem(locale: Locale): String =
        if (locale.language.equals("es", ignoreCase = true)) SPANISH else ENGLISH

    /**
     * Envuelve la base de la Activity para aplicar el idioma elegido (o el del
     * sistema). Se llama antes de super.onCreate para que todos los recursos
     * (incluidos los layouts) usen el idioma correcto.
     */
    fun wrap(base: Context): Context {
        val prefs = base.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        val chosen = stored(prefs)
        val lang = if (chosen == SPANISH || chosen == ENGLISH) chosen else fromSystem(Locale.getDefault())
        val locale = Locale(lang)
        Locale.setDefault(locale)
        val config = android.content.res.Configuration(base.resources.configuration)
        config.setLocale(locale)
        return base.createConfigurationContext(config)
    }
}
