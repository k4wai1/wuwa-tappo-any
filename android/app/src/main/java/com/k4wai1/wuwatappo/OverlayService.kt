package com.k4wai1.wuwatappo

import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.SharedPreferences
import android.content.res.Configuration
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Matrix
import android.graphics.Paint
import android.graphics.PixelFormat
import android.graphics.Typeface
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.SystemClock
import android.util.DisplayMetrics
import android.view.GestureDetector
import android.view.Gravity
import android.view.LayoutInflater
import android.view.MotionEvent
import android.view.ScaleGestureDetector
import android.view.View
import android.view.ViewConfiguration
import android.view.ViewGroup
import android.view.WindowManager
import android.widget.Button
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.TextView
import android.widget.Toast
import com.k4wai1.wuwatappo.mobile.CompositeFrame
import com.k4wai1.wuwatappo.mobile.Mobile
import java.util.LinkedHashMap
import java.util.concurrent.Executors
import kotlin.math.abs
import kotlin.math.max
import kotlin.math.roundToInt

class OverlayService : Service() {
    private lateinit var windowManager: WindowManager
    private lateinit var prefs: SharedPreferences
    private lateinit var settingsPrefs: SharedPreferences
    private lateinit var scaleDetector: ScaleGestureDetector
    private lateinit var gestureDetector: GestureDetector

    private var petView: PetView? = null
    private var petParams: WindowManager.LayoutParams? = null
    private var menuView: LinearLayout? = null
    private var menuParams: WindowManager.LayoutParams? = null
    private var pinchView: View? = null
    private var pinchParams: WindowManager.LayoutParams? = null
    private var bubbleView: TextView? = null
    private var bubbleParams: WindowManager.LayoutParams? = null

    // Bitmaps compuestos por frameKey (idle/blink/press1..3): un tap o una
    // animación que vuelve a una clave ya vista no cruza píxeles por JNI ni
    // vuelve a decodificar PNG. La LRU acota la memoria (8 × 560×560×4 ≈ 10 MB).
    private val bitmapCache = object : LinkedHashMap<String, Bitmap>(8, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, Bitmap>?): Boolean {
            val evict = size > MAX_BITMAPS
            if (evict && eldest != null) {
                // Go ya no debe creer que Android conserva este bitmap. No se
                // recicla aquí: el frame pudo entregarse a la vista y seguir en
                // uso durante el draw; el GC lo libera al perder las referencias.
                try {
                    Mobile.forgetBitmapKnown(eldest.key)
                } catch (_: Throwable) {
                }
            }
            return evict
        }
    }
    private var compositeRevision = -1L
    private var renderPending = false

    private var pinchStartScale = 0.5
    private var pinchLatestScale = 0.5

    private var chestView: View? = null
    private var chestPopupView: View? = null
    private var touchMode = MODE_PET
    private var accessPoller: Runnable? = null
    private var chestHintRunnable: Runnable? = null
    private var chestHintReady = false
    private var badgeVisible = true
    private var appFont: Typeface? = null
    private var minimized = false
    @Volatile
    private var destroyed = false

    private val handler = Handler(Looper.getMainLooper())
    private val io = Executors.newSingleThreadExecutor()
    private val tickRunnable = Runnable { renderPet() }

    private val settingsListener = SharedPreferences.OnSharedPreferenceChangeListener { _, key ->
        when (key) {
            KEY_TOUCH_MODE -> applyTouchMode()
            KEY_REFRESH_SEQ -> if (!minimized) {
                hideMenu()
                petView?.let { applyRenderMode(it) }
                badgeVisible = try {
                    Mobile.badgeVisible()
                } catch (_: Throwable) {
                    badgeVisible
                }
                petView?.setBadgeVisible(badgeVisible)
                renderPet()
                refreshChestHint()
            }
        }
    }

    private var positioned = false
    private var moved = false
    private var multiTouch = false
    private var scaleStart = 0.5
    private var downX = 0f
    private var downY = 0f
    private var startX = 0
    private var startY = 0
    private var screenW = 0
    private var screenH = 0
    private var touchSlop = 0

    private val scaleListener = object : ScaleGestureDetector.SimpleOnScaleGestureListener() {
        override fun onScaleBegin(detector: ScaleGestureDetector): Boolean {
            hideMenu()
            scaleStart = currentScale()
            return true
        }

        override fun onScale(detector: ScaleGestureDetector): Boolean {
            val sf = (scaleStart * detector.scaleFactor).coerceIn(0.25, 2.0)
            try {
                Mobile.setScaleFactor(sf)
            } catch (_: Throwable) {
                return true
            }
            renderPet()
            return true
        }
    }

    private val gestureListener = object : GestureDetector.SimpleOnGestureListener() {
        override fun onDown(e: MotionEvent): Boolean = true

        override fun onSingleTapUp(e: MotionEvent): Boolean {
            if (moved || multiTouch) return false
            if (menuView != null) {
                hideMenu()
                return true
            }
            // En modo accesibilidad el propio servicio ya cuenta este toque:
            // no se suma dos veces.
            if (touchMode != MODE_ACCESSIBILITY) {
                triggerTap()
            }
            return true
        }

        override fun onLongPress(e: MotionEvent) {
            if (moved || multiTouch) return
            showMenu()
        }
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun attachBaseContext(newBase: Context) {
        super.attachBaseContext(LocalePrefs.wrap(newBase))
    }

    override fun onCreate() {
        super.onCreate()
        windowManager = getSystemService(Context.WINDOW_SERVICE) as WindowManager
        prefs = getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        settingsPrefs = getSharedPreferences(SETTINGS_NAME, Context.MODE_PRIVATE)
        touchSlop = ViewConfiguration.get(this).scaledTouchSlop
        badgeVisible = try {
            Mobile.badgeVisible()
        } catch (_: Throwable) {
            true
        }
        scaleDetector = ScaleGestureDetector(this, scaleListener)
        gestureDetector = GestureDetector(this, gestureListener)
        touchMode = normalizeTouchMode(settingsPrefs.getString(KEY_TOUCH_MODE, MODE_PET))
        settingsPrefs.registerOnSharedPreferenceChangeListener(settingsListener)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (petView == null && bubbleView == null) {
            try {
                Mobile.resetBitmapKnown()
            } catch (_: Throwable) {
            }
            if (minimized) addBubble() else addPetView()
        }
        applyTouchMode()
        startChestHint()
        if (!minimized) renderPet()
        return START_NOT_STICKY
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        hideMenu()
        if (pinchView != null) endPinch(false)
        if (minimized) {
            val bv = bubbleView
            bubbleView = null
            bubbleParams = null
            if (bv != null) {
                try {
                    windowManager.removeView(bv)
                } catch (_: Throwable) {
                }
            }
            addBubble()
        } else {
            renderPet()
        }
    }

    override fun onDestroy() {
        destroyed = true
        settingsPrefs.unregisterOnSharedPreferenceChangeListener(settingsListener)
        handler.removeCallbacksAndMessages(null)
        hideMenu()
        if (pinchView != null) endPinch(false)
        stopAccessibilityPoller()
        stopChestHint()
        removePetView()
        removeBubble()
        // No se reciclan: alguna pudo entregarse a la vista y el GC las libera
        // al vaciar la caché (recycle() sobre un bitmap en uso lanzaría).
        bitmapCache.clear()
        compositeRevision = -1L
        io.execute {
            try {
                Mobile.stopLive()
            } catch (_: Throwable) {
            }
        }
        io.shutdown()
        super.onDestroy()
    }

    private fun addPetView() {
        val view = PetView(this)
        applyRenderMode(view)
        val params = WindowManager.LayoutParams(
            1,
            1,
            overlayWindowType(),
            petWindowFlags(),
            PixelFormat.TRANSLUCENT
        )
        params.gravity = Gravity.TOP or Gravity.START
        positioned = prefs.contains(KEY_X) && prefs.contains(KEY_Y)
        if (positioned) {
            params.x = prefs.getInt(KEY_X, 0)
            params.y = prefs.getInt(KEY_Y, 0)
        }
        view.setOnTouchListener { _, event -> onPetTouch(event) }
        windowManager.addView(view, params)
        petView = view
        petParams = params
        view.setChestReady(chestHintReady)
        view.setBadgeVisible(badgeVisible)
    }

    private fun removePetView() {
        val view = petView
        petView = null
        petParams = null
        if (view != null) {
            try {
                windowManager.removeView(view)
            } catch (_: Throwable) {
            }
        }
    }

    // applyRenderMode activa LAYER_TYPE_HARDWARE (GPU, experimental) o software.
    // Si el dispositivo no acelera la capa, Android cae solo a software.
    private fun applyRenderMode(view: View) {
        val gpu = try {
            Mobile.gpuRenderEnabled()
        } catch (_: Throwable) {
            false
        }
        val layer = if (gpu) View.LAYER_TYPE_HARDWARE else View.LAYER_TYPE_SOFTWARE
        try {
            view.setLayerType(layer, null)
        } catch (_: Throwable) {
        }
    }

    private fun removeBubble() {
        val view = bubbleView
        bubbleView = null
        bubbleParams = null
        if (view != null) {
            try {
                windowManager.removeView(view)
            } catch (_: Throwable) {
            }
        }
    }

    private fun petWindowFlags(): Int {
        var flags = WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or
            WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN or
            WindowManager.LayoutParams.FLAG_LAYOUT_NO_LIMITS
        if (touchMode == MODE_OUTSIDE) {
            flags = flags or
                WindowManager.LayoutParams.FLAG_NOT_TOUCH_MODAL or
                WindowManager.LayoutParams.FLAG_WATCH_OUTSIDE_TOUCH
        }
        return flags
    }

    private fun updatePetWindowFlags() {
        val view = petView ?: return
        val params = petParams ?: return
        val flags = petWindowFlags()
        if (params.flags != flags) {
            params.flags = flags
            try {
                windowManager.updateViewLayout(view, params)
            } catch (_: Throwable) {
            }
        }
    }

    private fun normalizeTouchMode(mode: String?): String = when (mode) {
        MODE_OUTSIDE -> MODE_OUTSIDE
        MODE_ACCESSIBILITY -> MODE_ACCESSIBILITY
        else -> MODE_PET
    }

    private fun applyTouchMode() {
        touchMode = normalizeTouchMode(settingsPrefs.getString(KEY_TOUCH_MODE, MODE_PET))
        updatePetWindowFlags()
        if (touchMode == MODE_ACCESSIBILITY) {
            startAccessibilityPoller()
        } else {
            stopAccessibilityPoller()
        }
    }

    // startAccessibilityPoller consume el contador del AccessibilityService
    // (sin contenido: sólo "hubo un toque") y lo convierte en taps del pet.
    private fun startAccessibilityPoller() {
        if (destroyed || accessPoller != null) return
        val poll = object : Runnable {
            override fun run() {
                if (destroyed || touchMode != MODE_ACCESSIBILITY) return
                val n = try {
                    TouchAccessibilityService.takePending()
                } catch (_: Throwable) {
                    0
                }
                for (i in 0 until n.coerceAtMost(MAX_POLL_TAPS)) {
                    triggerTap()
                }
                handler.postDelayed(this, ACCESS_POLL_MS)
            }
        }
        accessPoller = poll
        handler.postDelayed(poll, ACCESS_POLL_MS)
    }

    private fun stopAccessibilityPoller() {
        accessPoller?.let { handler.removeCallbacks(it) }
        accessPoller = null
    }

    // startChestHint sondea el estado local de cofres (user/me reutilizado y
    // activity-config) para el punto dorado del badge; no abre nada.
    private fun startChestHint() {
        if (destroyed || chestHintRunnable != null) return
        val poll = object : Runnable {
            override fun run() {
                if (destroyed) return
                refreshChestHint()
                handler.postDelayed(this, CHEST_HINT_MS)
            }
        }
        chestHintRunnable = poll
        handler.post(poll)
    }

    private fun stopChestHint() {
        chestHintRunnable?.let { handler.removeCallbacks(it) }
        chestHintRunnable = null
        setChestHint(false)
    }

    private fun refreshChestHint() {
        if (destroyed) return
        io.execute {
            val view = try {
                parseChests(Mobile.listChests())
            } catch (_: Throwable) {
                null
            }
            handler.post {
                if (destroyed) return@post
                setChestHint(view != null && view.chests.any { it.ready })
            }
        }
    }

    private fun setChestHint(ready: Boolean) {
        chestHintReady = ready
        petView?.setChestReady(ready)
        updateMenuStatus()
    }

    private fun triggerTap() {
        if (destroyed) return
        io.execute {
            try {
                Mobile.onTaps(1)
            } catch (_: Throwable) {
            }
            handler.post {
                if (!minimized) renderPet()
            }
        }
    }

    private fun currentScale(): Double = try {
        Mobile.syncStatus().getScaleFactor()
    } catch (_: Throwable) {
        0.5
    }

    private fun onPetTouch(event: MotionEvent): Boolean {
        if (event.actionMasked == MotionEvent.ACTION_OUTSIDE) {
            if (touchMode == MODE_OUTSIDE && menuView == null && pinchView == null) {
                triggerTap()
            }
            return true
        }
        scaleDetector.onTouchEvent(event)
        gestureDetector.onTouchEvent(event)
        val view = petView ?: return false
        val params = petParams ?: return false
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                moved = false
                multiTouch = false
                downX = event.rawX
                downY = event.rawY
                startX = params.x
                startY = params.y
                val size = screenSize()
                screenW = size.first
                screenH = size.second
            }
            MotionEvent.ACTION_POINTER_DOWN -> {
                multiTouch = true
                hideMenu()
            }
            MotionEvent.ACTION_MOVE -> {
                if (!multiTouch && !scaleDetector.isInProgress && event.pointerCount == 1) {
                    val dx = event.rawX - downX
                    val dy = event.rawY - downY
                    if (!moved && (abs(dx) > touchSlop || abs(dy) > touchSlop)) {
                        moved = true
                        hideMenu()
                    }
                    if (moved) {
                        val nx = (startX + dx.roundToInt()).coerceIn(0, max(0, screenW - params.width))
                        val ny = (startY + dy.roundToInt()).coerceIn(0, max(0, screenH - params.height))
                        if (nx != params.x || ny != params.y) {
                            params.x = nx
                            params.y = ny
                            try {
                                windowManager.updateViewLayout(view, params)
                            } catch (_: Throwable) {
                            }
                        }
                    }
                }
            }
            MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> {
                multiTouch = false
                if (moved) {
                    savePosition()
                }
            }
        }
        return true
    }

    private fun renderPet() {
        if (minimized || destroyed) return
        if (petView == null || petParams == null) return
        if (renderPending) return
        renderPending = true
        // La composición Go (resolver capas, PNG, premultiplicado) es pesada:
        // se ejecuta fuera del hilo principal y sólo la vista se toca en UI.
        io.execute {
            val frame = try {
                Mobile.renderCompositeIfNew(compositeRevision)
            } catch (_: Throwable) {
                null
            }
            handler.post {
                renderPending = false
                if (!destroyed) applyFrame(frame)
            }
        }
    }

    private fun applyFrame(frame: CompositeFrame?) {
        if (frame == null || minimized) {
            scheduleNext(null)
            return
        }
        val view = petView ?: return
        val params = petParams ?: return
        val key = frame.getFrameKey().orEmpty()
        var bmp = bitmapCache[key]
        if (bmp == null) {
            val png = frame.getPng()
            if (png != null && png.isNotEmpty()) {
                val decoded = try {
                    BitmapFactory.decodeByteArray(png, 0, png.size)
                } catch (_: Throwable) {
                    null
                }
                if (decoded != null) {
                    bitmapCache[key] = decoded
                    bmp = decoded
                    // Android ya tiene este Bitmap: Go no debe reenviar sus píxeles.
                    try {
                        Mobile.markBitmapKnown(key)
                    } catch (_: Throwable) {
                    }
                }
            }
        }
        if (bmp == null) {
            // Sin bitmap todavía: no marcar la revisión como consumida y pedir
            // a Go que reenvíe los píxeles si creía que ya estaban aquí.
            try {
                Mobile.forgetBitmapKnown(key)
            } catch (_: Throwable) {
            }
            scheduleNext(frame)
            return
        }
        compositeRevision = frame.getRevision()
        val sf = frame.getScaleFactor().let { if (it.isFinite() && it > 0.0) it else 1.0 }
        val modeScale = if (frame.getResolutionMode() == "half") 0.5 else 1.0
        val nativeW = if (frame.getBaseWidth() > 0) {
            frame.getBaseWidth().toDouble()
        } else {
            frame.getWidth().toDouble() / modeScale
        }
        val nativeH = if (frame.getBaseHeight() > 0) {
            frame.getBaseHeight().toDouble()
        } else {
            frame.getHeight().toDouble() / modeScale
        }
        val dispW = (nativeW * sf).roundToInt().coerceAtLeast(1)
        val dispH = (nativeH * sf).roundToInt().coerceAtLeast(1)
        val offX = (frame.getOffsetX() * sf).toFloat()
        val offY = (frame.getOffsetY() * sf).toFloat()
        val font = appFont ?: Fonts.find(filesDir, cacheDir).also { appFont = it }
        view.setFrame(
            bmp,
            dispW,
            dispH,
            frame.getScaleX().toFloat(),
            frame.getScaleY().toFloat(),
            offX,
            offY,
            frame.getRotation().toFloat(),
            frame.getTotal(),
            frame.getStatus().orEmpty(),
            sf.toFloat(),
            font
        )
        view.measure(
            View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED),
            View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED)
        )
        val w = view.measuredWidth.coerceAtLeast(1)
        val h = view.measuredHeight.coerceAtLeast(1)
        val oldW = params.width
        val oldH = params.height
        val oldX = params.x
        val oldY = params.y
        val size = screenSize()
        val sw = size.first
        val sh = size.second
        if (!positioned) {
            params.x = (sw - w - 24).coerceAtLeast(0)
            params.y = (sh - h - 96).coerceAtLeast(0)
            positioned = true
        } else {
            params.x = params.x.coerceIn(0, max(0, sw - w))
            params.y = params.y.coerceIn(0, max(0, sh - h))
        }
        params.width = w
        params.height = h
        if (oldW != w || oldH != h || oldX != params.x || oldY != params.y) {
            try {
                windowManager.updateViewLayout(view, params)
            } catch (_: Throwable) {
            }
        }
        scheduleNext(frame)
    }

    private fun scheduleNext(frame: CompositeFrame?) {
        handler.removeCallbacks(tickRunnable)
        if (minimized) return
        val frameMs = try {
            Mobile.frameDelayMs()
        } catch (_: Throwable) {
            FRAME_MS
        }.coerceIn(8L, 100L)
        val delay = when {
            frame == null -> frameMs
            frame.getActive() || frame.getAnimating() -> frameMs
            else -> frame.getNextBlinkMs().coerceIn(16L, 60000L)
        }
        handler.postDelayed(tickRunnable, delay)
    }

    private fun startPinchResize() {
        if (pinchView != null) return
        hideMenu()
        val start = currentScale()
        pinchStartScale = start
        pinchLatestScale = start
        var lastPreviewAt = 0L
        val root = FrameLayout(this)
        val hint = TextView(this).apply {
            text = getString(R.string.pinch_hint)
            setTextColor(resources.getColor(R.color.brown_dark))
            textSize = 14f
            setBackgroundResource(R.drawable.card_bg)
            setPadding(dp(12), dp(8), dp(12), dp(8))
        }
        Fonts.apply(hint, Fonts.find(filesDir, cacheDir))
        val hintParams = FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
            Gravity.BOTTOM or Gravity.CENTER_HORIZONTAL
        )
        hintParams.bottomMargin = dp(48)
        root.addView(hint, hintParams)
        val detector = ScaleGestureDetector(this, object : ScaleGestureDetector.SimpleOnScaleGestureListener() {
            override fun onScaleBegin(d: ScaleGestureDetector): Boolean {
                pinchStartScale = currentScale()
                pinchLatestScale = pinchStartScale
                return true
            }

            override fun onScale(d: ScaleGestureDetector): Boolean {
                val sf = (pinchStartScale * d.scaleFactor).coerceIn(0.25, 2.0)
                pinchLatestScale = sf
                val now = SystemClock.uptimeMillis()
                if (now - lastPreviewAt >= 50L) {
                    lastPreviewAt = now
                    io.execute {
                        try {
                            Mobile.setScaleFactor(sf)
                        } catch (_: Throwable) {
                        }
                        handler.post {
                            if (!minimized) renderPet()
                        }
                    }
                }
                return true
            }
        })
        root.setOnTouchListener { _, event ->
            detector.onTouchEvent(event)
            if (event.actionMasked == MotionEvent.ACTION_UP ||
                event.actionMasked == MotionEvent.ACTION_CANCEL
            ) {
                endPinch(event.actionMasked == MotionEvent.ACTION_UP)
            }
            true
        }
        val params = WindowManager.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.MATCH_PARENT,
            overlayWindowType(),
            WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or
                WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN or
                WindowManager.LayoutParams.FLAG_LAYOUT_NO_LIMITS,
            PixelFormat.TRANSLUCENT
        )
        params.gravity = Gravity.TOP or Gravity.START
        try {
            windowManager.addView(root, params)
        } catch (_: Throwable) {
            return
        }
        pinchView = root
        pinchParams = params
    }

    private fun endPinch(persist: Boolean) {
        val view = pinchView ?: return
        pinchView = null
        pinchParams = null
        try {
            windowManager.removeView(view)
        } catch (_: Throwable) {
        }
        if (persist) {
            val finalScale = pinchLatestScale
            io.execute {
                try {
                    Mobile.setScaleFactor(finalScale)
                } catch (_: Throwable) {
                }
                handler.post {
                    if (!minimized) {
                        renderPet()
                        Toast.makeText(applicationContext, formatScale(finalScale), Toast.LENGTH_SHORT)
                            .show()
                    }
                }
            }
        }
    }

    private fun minimizeToBubble() {
        if (minimized) return
        hideMenu()
        if (pinchView != null) endPinch(false)
        savePosition()
        handler.removeCallbacks(tickRunnable)
        removePetView()
        minimized = true
        addBubble()
    }

    private fun addBubble() {
        if (bubbleView != null) return
        val tv = TextView(this).apply {
            text = getString(R.string.bubble_text)
            setTextColor(resources.getColor(R.color.brown_dark))
            textSize = 13f
            setBackgroundResource(R.drawable.bubble_bg)
            setPadding(dp(14), dp(10), dp(14), dp(10))
            setOnClickListener { restoreFromBubble() }
        }
        Fonts.apply(tv, Fonts.find(filesDir, cacheDir))
        val params = WindowManager.LayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
            overlayWindowType(),
            WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or
                WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN,
            PixelFormat.TRANSLUCENT
        )
        params.gravity = Gravity.TOP or Gravity.START
        tv.measure(
            View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED),
            View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED)
        )
        val bw = tv.measuredWidth.coerceAtLeast(1)
        val bh = tv.measuredHeight.coerceAtLeast(1)
        val size = screenSize()
        params.x = (size.first - bw - dp(8)).coerceAtLeast(0)
        params.y = ((size.second - bh) / 2).coerceAtLeast(0)
        try {
            windowManager.addView(tv, params)
        } catch (_: Throwable) {
            return
        }
        bubbleView = tv
        bubbleParams = params
    }

    private fun restoreFromBubble() {
        if (!minimized) return
        removeBubble()
        minimized = false
        addPetView()
        renderPet()
    }

    private fun showMenu() {
        hideMenu()
        val view = LayoutInflater.from(this)
            .inflate(R.layout.overlay_menu, null) as LinearLayout
        Fonts.apply(view, Fonts.find(filesDir, cacheDir))
        val params = WindowManager.LayoutParams(
            WindowManager.LayoutParams.WRAP_CONTENT,
            WindowManager.LayoutParams.WRAP_CONTENT,
            overlayWindowType(),
            WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or
                WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN,
            PixelFormat.TRANSLUCENT
        )
        params.gravity = Gravity.TOP or Gravity.START

        view.measure(
            View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED),
            View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED)
        )
        val mw = view.measuredWidth
        val mh = view.measuredHeight
        val size = screenSize()
        val sw = size.first
        val sh = size.second
        val pet = petParams
        val px = pet?.x ?: 0
        val py = pet?.y ?: 0
        val ph = pet?.height ?: 0
        params.x = px.coerceIn(0, max(0, sw - mw))
        params.y = if (py - mh - 8 >= 0) {
            py - mh - 8
        } else {
            (py + ph + 8).coerceIn(0, max(0, sh - mh))
        }

        updateMenuStatus()
        view.findViewById<Button>(R.id.menuResize).setOnClickListener {
            startPinchResize()
        }
        view.findViewById<Button>(R.id.menuMinimize).setOnClickListener {
            minimizeToBubble()
        }
        view.findViewById<Button>(R.id.menuOpen).setOnClickListener {
            hideMenu()
            startActivity(
                Intent(this, MainActivity::class.java).addFlags(
                    Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP
                )
            )
        }
        view.findViewById<Button>(R.id.menuChest).setOnClickListener {
            showChestPanel()
        }
        view.findViewById<Button>(R.id.menuClose).setOnClickListener {
            hideMenu()
            stopSelf()
        }
        try {
            windowManager.addView(view, params)
        } catch (_: Throwable) {
            return
        }
        menuView = view
        menuParams = params
        updateMenuStatus()
    }

    private fun hideMenu() {
        hideChestPanel()
        val view = menuView ?: return
        menuView = null
        menuParams = null
        try {
            windowManager.removeView(view)
        } catch (_: Throwable) {
        }
    }

    // showChestPanel abre un diálogo compacto sobre el propio overlay con el
    // estado real de los cofres (ready = cooldown 0 y clics >= requeridos).
    private fun showChestPanel() {
        hideChestPanel()
        val view = LayoutInflater.from(this)
            .inflate(R.layout.overlay_chest, null) as LinearLayout
        Fonts.apply(view, Fonts.find(filesDir, cacheDir))
        val status = view.findViewById<TextView>(R.id.chestPanelStatus)
        val left = view.findViewById<Button>(R.id.chestLeft)
        val right = view.findViewById<Button>(R.id.chestRight)
        val cancel = view.findViewById<Button>(R.id.chestCancel)
        status.text = getString(R.string.chest_panel_loading)
        left.isEnabled = false
        right.isEnabled = false
        left.setOnClickListener { confirmChestOpen("left", getString(R.string.chest_left)) }
        right.setOnClickListener { confirmChestOpen("right", getString(R.string.chest_right)) }
        cancel.setOnClickListener { hideChestPanel() }

        val params = WindowManager.LayoutParams(
            WindowManager.LayoutParams.WRAP_CONTENT,
            WindowManager.LayoutParams.WRAP_CONTENT,
            overlayWindowType(),
            WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or
                WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN,
            PixelFormat.TRANSLUCENT
        )
        params.gravity = Gravity.TOP or Gravity.START
        view.measure(
            View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED),
            View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED)
        )
        val size = screenSize()
        params.x = ((size.first - view.measuredWidth) / 2).coerceAtLeast(0)
        params.y = ((size.second - view.measuredHeight) / 2).coerceAtLeast(0)
        try {
            windowManager.addView(view, params)
        } catch (_: Throwable) {
            return
        }
        chestView = view

        io.execute {
            val result = runCatching { Mobile.listChests() }
            handler.post {
                if (chestView !== view) return@post
                val parsed = result.getOrNull()?.let { runCatching { describeChests(it) }.getOrNull() }
                if (parsed != null) {
                    status.text = parsed.first
                    left.isEnabled = parsed.second
                    right.isEnabled = parsed.third
                } else {
                    status.text = result.exceptionOrNull()?.let {
                        getString(R.string.chest_panel_error, it.message ?: it.javaClass.simpleName)
                    } ?: getString(R.string.collection_empty)
                    left.isEnabled = false
                    right.isEnabled = false
                }
            }
        }
    }

    // describeChests convierte el JSON de ListChests en mensaje + si cada cofre
    // está listo (sin abrir nada: sólo lectura local).
    private fun describeChests(raw: String): Triple<String, Boolean, Boolean> {
        val view = try {
            parseChests(raw)
        } catch (_: Throwable) {
            return Triple(getString(R.string.collection_empty), false, false)
        }
        var leftReady = false
        var rightReady = false
        var wait = ""
        var missing = ""
        for (row in view.chests) {
            if (row.ready) {
                if (row.place == "right") rightReady = true else leftReady = true
            } else {
                if (wait.isEmpty() && row.remainingMs > 0L) wait = formatRemaining(row.remainingMs)
                if (missing.isEmpty()) missing = row.missingClicks.toString()
            }
        }
        val msg = when {
            leftReady || rightReady -> getString(R.string.chest_panel_choose)
            wait.isNotEmpty() -> getString(R.string.chest_panel_wait, getString(R.string.chest_wait, wait))
            missing.isNotEmpty() -> getString(R.string.chest_panel_wait, getString(R.string.chest_missing, missing.toIntOrNull() ?: 0))
            else -> getString(R.string.collection_empty)
        }
        return Triple(msg, leftReady, rightReady)
    }

    private fun confirmChestOpen(place: String, name: String) {
        hideChestPanel()
        val view = LayoutInflater.from(this)
            .inflate(R.layout.overlay_chest_confirm, null) as LinearLayout
        Fonts.apply(view, Fonts.find(filesDir, cacheDir))
        val message = view.findViewById<TextView>(R.id.chestConfirmText)
        message.text = getString(R.string.chest_panel_confirm, name)
        view.findViewById<Button>(R.id.chestConfirmOpen).setOnClickListener {
            hideChestPanel()
            openChest(place)
        }
        view.findViewById<Button>(R.id.chestConfirmCancel).setOnClickListener {
            hideChestPanel()
        }
        val params = WindowManager.LayoutParams(
            WindowManager.LayoutParams.WRAP_CONTENT,
            WindowManager.LayoutParams.WRAP_CONTENT,
            overlayWindowType(),
            WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or
                WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN,
            PixelFormat.TRANSLUCENT
        )
        params.gravity = Gravity.TOP or Gravity.START
        view.measure(
            View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED),
            View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED)
        )
        val size = screenSize()
        params.x = ((size.first - view.measuredWidth) / 2).coerceAtLeast(0)
        params.y = ((size.second - view.measuredHeight) / 2).coerceAtLeast(0)
        try {
            windowManager.addView(view, params)
        } catch (_: Throwable) {
            return
        }
        chestView = view
    }

    private fun hideChestPanel() {
        val view = chestView ?: return
        chestView = null
        try {
            windowManager.removeView(view)
        } catch (_: Throwable) {
        }
    }

    // openChest escribe de verdad en el servidor: sólo se llega aquí desde la
    // confirmación explícita del usuario en el diálogo del overlay.
    private fun openChest(place: String) {
        io.execute {
            val result = runCatching { Mobile.openChest(place) }
            handler.post {
                val msg = result.fold(
                    onSuccess = { raw ->
                        val reward = runCatching { parseReward(raw) }.getOrNull()
                        if (reward == null) {
                            getString(R.string.chest_open_ok)
                        } else {
                            showChestPopup(reward)
                            getString(
                                R.string.chest_reward,
                                reward.assetName,
                                reward.assetType,
                                reward.clickConsume
                            )
                        }
                    },
                    onFailure = {
                        getString(R.string.chest_open_error, it.message ?: it.javaClass.simpleName)
                    }
                )
                Toast.makeText(applicationContext, msg, Toast.LENGTH_LONG).show()
                if (!minimized) renderPet()
            }
        }
    }

    // updateMenuStatus sólo marca el aviso visual del botón de cofre: el menú
    // no muestra detalles técnicos de sync/cooldown (eso vive en cmd/cli).
    // showChestPopup pinta el popup de recompensa junto a la pet durante ~3 s,
    // como la app original (entrada a 0 ms, retirada a los 3000 ms).
    private fun showChestPopup(reward: RewardRow) {
        hideChestPopup()
        val level = try {
            Mobile.chestLevel(reward.rarityType).toInt()
        } catch (_: Throwable) {
            1
        }
        val size = dp(96)
        val view = ImageView(this)
        view.scaleType = ImageView.ScaleType.FIT_CENTER
        val params = WindowManager.LayoutParams(
            size,
            size,
            overlayWindowType(),
            WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or
                WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE or
                WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN,
            PixelFormat.TRANSLUCENT
        )
        params.gravity = Gravity.TOP or Gravity.START
        val pet = petParams
        val screen = screenSize()
        params.x = ((pet?.x ?: 0) + (pet?.width ?: 0) / 2 - size / 2)
            .coerceIn(0, (screen.first - size).coerceAtLeast(0))
        params.y = ((pet?.y ?: 0) - size - dp(8))
            .coerceIn(0, (screen.second - size).coerceAtLeast(0))
        try {
            windowManager.addView(view, params)
        } catch (_: Throwable) {
            return
        }
        chestPopupView = view
        io.execute {
            val png = try {
                Mobile.chestRewardPopupPng(level, reward.assetId, reward.assetType, size.toInt())
            } catch (_: Throwable) {
                null
            }
            val bmp = png?.takeIf { it.isNotEmpty() }?.let { raw ->
                try {
                    BitmapFactory.decodeByteArray(raw, 0, raw.size)
                } catch (_: Throwable) {
                    null
                }
            }
            handler.post {
                if (chestPopupView === view && bmp != null) {
                    view.setImageBitmap(bmp)
                }
            }
        }
        handler.postDelayed({ hideChestPopup() }, CHEST_POPUP_MS)
    }

    private fun hideChestPopup() {
        val view = chestPopupView ?: return
        chestPopupView = null
        try {
            windowManager.removeView(view)
        } catch (_: Throwable) {
        }
    }

    private fun updateMenuStatus() {
        val view = menuView ?: return
        val chest = view.findViewById<Button>(R.id.menuChest) ?: return
        chest.text = if (chestHintReady) {
            getString(R.string.menu_open_chest_hint)
        } else {
            getString(R.string.menu_open_chest)
        }
    }

    private fun savePosition() {
        val params = petParams ?: return
        prefs.edit().putInt(KEY_X, params.x).putInt(KEY_Y, params.y).apply()
    }

    private fun dp(v: Int): Int = (v * resources.displayMetrics.density).roundToInt()

    @Suppress("DEPRECATION")
    private fun overlayWindowType(): Int {
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY
        } else {
            WindowManager.LayoutParams.TYPE_PHONE
        }
    }

    @Suppress("DEPRECATION")
    private fun screenSize(): Pair<Int, Int> {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            val bounds = windowManager.currentWindowMetrics.bounds
            return bounds.width() to bounds.height()
        }
        val metrics = DisplayMetrics()
        windowManager.defaultDisplay.getRealMetrics(metrics)
        return metrics.widthPixels to metrics.heightPixels
    }

    private class PetView(context: Context) : View(context) {
        private var bitmap: Bitmap? = null
        private var bmpW = 0
        private var bmpH = 0
        // dispW/dispH es la caja de reposo (base × ScaleFactor): el squash del
        // tap se aplica sólo en la Matrix, así la ventana no cambia de tamaño
        // en cada tick.
        private var dispW = 0
        private var dispH = 0
        private var scaleX = 1f
        private var scaleY = 1f
        private var offX = 0f
        private var offY = 0f
        private var rotation = 0f
        private var total = 0L
        private var status = "synced"
        private var sf = 0.5f
        private var typeface: Typeface? = null

        private val matrix = Matrix()
        private val bmpPaint = Paint(Paint.FILTER_BITMAP_FLAG or Paint.ANTI_ALIAS_FLAG)
        private val textPaint = Paint(Paint.ANTI_ALIAS_FLAG)
        private val bgPaint = Paint(Paint.ANTI_ALIAS_FLAG)
        private val dotPaint = Paint(Paint.ANTI_ALIAS_FLAG)

        private var badgeText = ""
        private var badgeW = 0
        private var badgeH = 0
        private var badgeDotD = 0f
        private var badgePad = 0f
        private var badgeGap = 0f
        private var badgeBaseline = 0f
        private var chestReady = false
        private var badgeVisible = true

        init {
            setWillNotDraw(false)
        }

        fun setChestReady(ready: Boolean) {
            if (chestReady == ready) return
            chestReady = ready
            invalidate()
        }

        fun setBadgeVisible(visible: Boolean) {
            if (badgeVisible == visible) return
            badgeVisible = visible
            requestLayout()
            invalidate()
        }

        fun setFrame(
            b: Bitmap,
            dw: Int,
            dh: Int,
            sx: Float,
            sy: Float,
            ox: Float,
            oy: Float,
            rot: Float,
            totalValue: Long,
            statusValue: String,
            scaleFactor: Float,
            tf: Typeface?
        ) {
            bitmap = b
            bmpW = b.width
            bmpH = b.height
            dispW = dw
            dispH = dh
            scaleX = sx
            scaleY = sy
            offX = ox
            offY = oy
            rotation = rot
            total = totalValue
            status = statusValue
            sf = scaleFactor
            typeface = tf
            invalidate()
        }

        private fun computeBadge() {
            val dm = resources.displayMetrics
            // Tamaño acotado: legible sin tapar al personaje cuando la escala es alta.
            val ts = (15f * sf * dm.scaledDensity).coerceIn(10f, 40f)
            textPaint.textSize = ts
            textPaint.typeface = typeface?.let {
                Typeface.create(it, Typeface.BOLD)
            } ?: Typeface.DEFAULT_BOLD
            textPaint.color = Color.rgb(255, 248, 230)
            badgeText = if (total < 0L) "0" else total.toString()
            val tw = textPaint.measureText(badgeText)
            badgePad = ts * 0.6f
            badgeDotD = ts * 0.55f
            badgeGap = ts * 0.35f
            badgeW = (badgePad + badgeDotD + badgeGap + tw + badgePad).roundToInt()
            badgeH = (ts * 1.7f).roundToInt().coerceAtLeast(12)
            val fm = textPaint.fontMetrics
            badgeBaseline = badgeH / 2f - (fm.ascent + fm.descent) / 2f
        }

        override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
            computeBadge()
            val w = max(dispW, badgeW).coerceAtLeast(1)
            val h = (badgeH + dispH).coerceAtLeast(1)
            setMeasuredDimension(w, h)
        }

        override fun onDraw(canvas: Canvas) {
            val b = bitmap ?: return
            if (bmpW <= 0 || bmpH <= 0 || dispW <= 0 || dispH <= 0) return
            val viewW = width.toFloat()
            if (badgeVisible) {
                drawBadge(canvas, viewW)
            }
            val petX = (viewW - dispW) / 2f
            val petY = if (badgeVisible) badgeH.toFloat() else 0f
            matrix.reset()
            matrix.postScale(dispW.toFloat() / bmpW, dispH.toFloat() / bmpH)
            matrix.postTranslate(-dispW / 2f, -dispH / 2f)
            matrix.postScale(scaleX, scaleY)
            matrix.postRotate(Math.toDegrees(rotation.toDouble()).toFloat())
            matrix.postTranslate(petX + dispW / 2f + offX, petY + dispH / 2f + offY)
            canvas.drawBitmap(b, matrix, bmpPaint)
        }

        private fun drawBadge(canvas: Canvas, viewW: Float) {
            val badgeLeft = (viewW - badgeW) / 2f
            bgPaint.color = Color.argb(190, 24, 28, 36)
            val radius = badgeH / 2f
            canvas.drawRoundRect(
                badgeLeft,
                0f,
                badgeLeft + badgeW,
                badgeH.toFloat(),
                radius,
                radius,
                bgPaint
            )
            dotPaint.color = when (status) {
                "pending" -> Color.rgb(245, 180, 60)
                "error" -> Color.rgb(235, 80, 80)
                else -> Color.rgb(90, 210, 130)
            }
            val cy = badgeH / 2f
            canvas.drawCircle(badgeLeft + badgePad + badgeDotD / 2f, cy, badgeDotD / 2f, dotPaint)
            if (chestReady) {
                // Punto dorado sutil en la esquina del badge: hay un cofre listo.
                dotPaint.color = Color.rgb(255, 200, 64)
                canvas.drawCircle(badgeLeft + badgeW - badgeDotD * 0.35f, badgeDotD * 0.35f, badgeDotD * 0.35f, dotPaint)
            }
            canvas.drawText(
                badgeText,
                badgeLeft + badgePad + badgeDotD + badgeGap,
                badgeBaseline,
                textPaint
            )
        }
    }

    companion object {
        const val ACTION_RELOAD_TOUCH_MODE = "com.k4wai1.wuwatappo.RELOAD_TOUCH_MODE"
        private const val PREFS_NAME = "overlay"
        private const val KEY_X = "x"
        private const val KEY_Y = "y"
        private const val FRAME_MS = 33L
        private const val SETTINGS_NAME = "settings"
        private const val KEY_TOUCH_MODE = "touch_mode"
        private const val KEY_REFRESH_SEQ = "refresh_seq"
        private const val MODE_PET = "pet"
        private const val MODE_OUTSIDE = "outside"
        private const val MODE_ACCESSIBILITY = "accessibility"
        private const val ACCESS_POLL_MS = 250L
        private const val MAX_POLL_TAPS = 10
        private const val CHEST_HINT_MS = 30000L
        private const val CHEST_POPUP_MS = 3000L
        private const val MAX_BITMAPS = 8
    }
}
