package com.k4wai1.wuwatappo

import android.accessibilityservice.AccessibilityService
import android.os.SystemClock
import android.view.accessibility.AccessibilityEvent

/**
 * Servicio de accesibilidad mínimo y estricto en privacidad para el modo
 * "Global (Experimental)".
 *
 * Sólo incrementa un contador genérico cuando llega un evento de interacción
 * del usuario configurado (ver accessibility_service_config.xml). No pide
 * canRetrieveWindowContent, no lee texto, vistas, contraseñas ni coordenadas:
 * el evento se descarta en cuanto se comprueba su tipo, y nunca se guarda ni
 * se registra nada de su contenido.
 *
 * La app sólo necesita saber "hubo un toque externo": el contador se acumula
 * aquí y OverlayService lo consume con [takePending] desde su propio sondeo.
 */
class TouchAccessibilityService : AccessibilityService() {

    override fun onAccessibilityEvent(event: AccessibilityEvent?) {
        if (event == null) return
        val type = event.eventType
        if (type != AccessibilityEvent.TYPE_TOUCH_INTERACTION_START &&
            type != AccessibilityEvent.TYPE_VIEW_CLICKED &&
            type != AccessibilityEvent.TYPE_VIEW_LONG_CLICKED
        ) {
            return
        }
        val now = SystemClock.uptimeMillis()
        synchronized(lock) {
            // Debounce: un gesto puede generar varios eventos (start + click).
            if (now - lastPulseMs < DEBOUNCE_MS) return
            lastPulseMs = now
            pending += 1
        }
    }

    override fun onInterrupt() {}

    override fun onServiceConnected() {
        super.onServiceConnected()
        synchronized(lock) { connected = true }
    }

    override fun onDestroy() {
        synchronized(lock) {
            connected = false
            pending = 0
        }
        super.onDestroy()
    }

    companion object {
        private const val DEBOUNCE_MS = 300L
        private val lock = Any()
        private var pending = 0
        private var connected = false
        private var lastPulseMs = 0L

        /** Devuelve y reinicia los toques pendientes; 0 si no hay servicio. */
        fun takePending(): Int = synchronized(lock) {
            val n = pending
            pending = 0
            n
        }

        /** Indica si el servicio de accesibilidad está conectado ahora mismo. */
        fun isConnected(): Boolean = synchronized(lock) { connected }
    }
}
