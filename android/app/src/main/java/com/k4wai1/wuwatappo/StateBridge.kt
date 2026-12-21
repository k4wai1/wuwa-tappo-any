package com.k4wai1.wuwatappo

import android.os.Handler
import android.os.Looper
import com.k4wai1.wuwatappo.mobile.Mobile
import com.k4wai1.wuwatappo.mobile.StateListener
import java.util.concurrent.CopyOnWriteArrayList

/**
 * Puente entre el push de estado de Go (StateListener) y la UI de Android.
 *
 * Go invoca desde su goroutine emisora; aquí sólo se hace handler.post (no
 * bloqueante) y se reparte en el hilo principal. Así el overlay y MainActivity
 * reciben el mismo evento al mismo tiempo, sin sondeos ni desfase.
 */
object StateBridge : StateListener {
    data class ChestState(
        val leftReady: Boolean,
        val leftWaitMs: Long,
        val leftMissing: Long,
        val rightReady: Boolean,
        val rightWaitMs: Long,
        val rightMissing: Long
    )

    private val handler = Handler(Looper.getMainLooper())
    private val counterListeners = CopyOnWriteArrayList<(Long) -> Unit>()
    private val chestListeners = CopyOnWriteArrayList<(ChestState) -> Unit>()
    private val loadoutListeners = CopyOnWriteArrayList<(Long) -> Unit>()

    fun install() {
        try {
            Mobile.setStateListener(this)
        } catch (_: Throwable) {
        }
    }

    fun addCounterListener(l: (Long) -> Unit) = counterListeners.add(l)

    fun removeCounterListener(l: (Long) -> Unit) = counterListeners.remove(l)

    fun addChestListener(l: (ChestState) -> Unit) = chestListeners.add(l)

    fun removeChestListener(l: (ChestState) -> Unit) = chestListeners.remove(l)

    fun addLoadoutListener(l: (Long) -> Unit) = loadoutListeners.add(l)

    fun removeLoadoutListener(l: (Long) -> Unit) = loadoutListeners.remove(l)

    override fun onCounterChanged(total: Long) {
        handler.post {
            for (l in counterListeners) l(total)
        }
    }

    override fun onChestChanged(
        leftReady: Boolean,
        leftWaitMs: Long,
        leftMissing: Long,
        rightReady: Boolean,
        rightWaitMs: Long,
        rightMissing: Long
    ) {
        val state = ChestState(leftReady, leftWaitMs, leftMissing, rightReady, rightWaitMs, rightMissing)
        handler.post {
            for (l in chestListeners) l(state)
        }
    }

    override fun onLoadoutChanged(version: Long) {
        handler.post {
            for (l in loadoutListeners) l(version)
        }
    }
}
