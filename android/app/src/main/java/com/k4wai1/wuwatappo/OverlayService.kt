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
import android.widget.LinearLayout
import android.widget.TextView
import android.widget.Toast
import com.k4wai1.wuwatappo.mobile.CompositeFrame
import com.k4wai1.wuwatappo.mobile.Mobile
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

    private var compositeBitmap: Bitmap? = null
    private var compositeRevision = -1L
    private var compositeKey = ""

    private var pinchStartScale = 0.5
    private var pinchLatestScale = 0.5

    private var touchMode = MODE_PET
    private var rootWatcher: RootTouchWatcher? = null
    private var rootActive = false
    private var rootStarting = false
    private var minimized = false
    @Volatile
    private var destroyed = false

    private val handler = Handler(Looper.getMainLooper())
    private val io = Executors.newSingleThreadExecutor()
    private val tickRunnable = Runnable { renderPet() }
    private val menuRefreshRunnable = object : Runnable {
        override fun run() {
            val view = menuView ?: return
            val status = view.findViewById<TextView>(R.id.menuStatus)
            updateMenuStatus(status)
            handler.postDelayed(this, 1000L)
        }
    }

    private val settingsListener = SharedPreferences.OnSharedPreferenceChangeListener { _, key ->
        when (key) {
            KEY_TOUCH_MODE -> applyTouchMode()
            KEY_REFRESH_SEQ -> if (!minimized) renderPet()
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
            if (!rootActive) {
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

    override fun onCreate() {
        super.onCreate()
        windowManager = getSystemService(Context.WINDOW_SERVICE) as WindowManager
        prefs = getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        settingsPrefs = getSharedPreferences(SETTINGS_NAME, Context.MODE_PRIVATE)
        touchSlop = ViewConfiguration.get(this).scaledTouchSlop
        scaleDetector = ScaleGestureDetector(this, scaleListener)
        gestureDetector = GestureDetector(this, gestureListener)
        touchMode = normalizeTouchMode(settingsPrefs.getString(KEY_TOUCH_MODE, MODE_PET))
        settingsPrefs.registerOnSharedPreferenceChangeListener(settingsListener)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (petView == null && bubbleView == null) {
            if (minimized) addBubble() else addPetView()
        }
        applyTouchMode()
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
        stopRootWatcher()
        removePetView()
        removeBubble()
        compositeBitmap?.recycle()
        compositeBitmap = null
        compositeRevision = -1L
        compositeKey = ""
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
        MODE_ROOT -> MODE_ROOT
        else -> MODE_PET
    }

    private fun applyTouchMode() {
        touchMode = normalizeTouchMode(settingsPrefs.getString(KEY_TOUCH_MODE, MODE_PET))
        updatePetWindowFlags()
        if (touchMode == MODE_ROOT) {
            startRootWatcher()
        } else {
            stopRootWatcher()
        }
    }

    private fun startRootWatcher() {
        if (destroyed || rootWatcher != null || rootStarting) return
        rootStarting = true
        io.execute {
            val available = try {
                RootTouchWatcher.suAvailable()
            } catch (_: Throwable) {
                false
            }
            handler.post {
                rootStarting = false
                if (destroyed || touchMode != MODE_ROOT) return@post
                if (!available) {
                    degradeRoot()
                    return@post
                }
                var watcher: RootTouchWatcher? = null
                val created = RootTouchWatcher(
                    onPulse = { onRootPulse() },
                    onExit = {
                        handler.post {
                            if (watcher != null && rootWatcher === watcher) {
                                rootWatcher = null
                                rootActive = false
                                if (touchMode == MODE_ROOT) degradeRoot()
                            }
                        }
                    }
                )
                watcher = created
                rootWatcher = created
                rootActive = true
                io.execute {
                    val started = try {
                        created.start()
                    } catch (_: Throwable) {
                        false
                    }
                    if (!started) {
                        handler.post {
                            if (rootWatcher === created) {
                                try {
                                    created.stop()
                                } catch (_: Throwable) {
                                }
                                rootWatcher = null
                                rootActive = false
                                if (touchMode == MODE_ROOT) degradeRoot()
                            }
                        }
                    }
                }
            }
        }
    }

    private fun stopRootWatcher() {
        val watcher = rootWatcher
        rootWatcher = null
        rootActive = false
        if (watcher != null) {
            try {
                watcher.stop()
            } catch (_: Throwable) {
            }
        }
    }

    private fun degradeRoot() {
        stopRootWatcher()
        touchMode = MODE_PET
        settingsPrefs.edit().putString(KEY_TOUCH_MODE, MODE_PET).apply()
        updatePetWindowFlags()
        handler.post {
            Toast.makeText(applicationContext, getString(R.string.root_unavailable), Toast.LENGTH_LONG)
                .show()
        }
    }

    private fun onRootPulse() {
        if (destroyed) return
        triggerTap()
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
        if (minimized) return
        val view = petView ?: return
        val params = petParams ?: return
        val frame = try {
            Mobile.renderCompositeIfNew(compositeRevision)
        } catch (_: Throwable) {
            return
        }
        val oldBmp = compositeBitmap
        val png = frame.getPng()
        if (png != null && png.isNotEmpty()) {
            val rev = frame.getRevision()
            val key = frame.getFrameKey().orEmpty()
            if (compositeBitmap == null || rev != compositeRevision || key != compositeKey) {
                val decoded = try {
                    BitmapFactory.decodeByteArray(png, 0, png.size)
                } catch (_: Throwable) {
                    null
                }
                if (decoded != null) {
                    compositeBitmap = decoded
                    compositeRevision = rev
                    compositeKey = key
                }
            }
        }
        val bmp = compositeBitmap ?: return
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
        val font = Fonts.find(filesDir, cacheDir)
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
        if (oldBmp != null && oldBmp !== bmp) {
            try {
                oldBmp.recycle()
            } catch (_: Throwable) {
            }
        }
        scheduleNext(frame)
    }

    private fun scheduleNext(frame: CompositeFrame?) {
        handler.removeCallbacks(tickRunnable)
        if (minimized) return
        val delay = when {
            frame == null -> FRAME_MS
            frame.getActive() || frame.getAnimating() -> FRAME_MS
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
        val statusView = view.findViewById<TextView>(R.id.menuStatus)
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

        updateMenuStatus(statusView)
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
        view.findViewById<Button>(R.id.menuSync).setOnClickListener {
            syncNow(statusView)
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
        handler.removeCallbacks(menuRefreshRunnable)
        handler.postDelayed(menuRefreshRunnable, 1000L)
    }

    private fun hideMenu() {
        handler.removeCallbacks(menuRefreshRunnable)
        val view = menuView ?: return
        menuView = null
        menuParams = null
        try {
            windowManager.removeView(view)
        } catch (_: Throwable) {
        }
    }

    private fun updateMenuStatus(tv: TextView) {
        io.execute {
            val text = try {
                val st = Mobile.syncStatus()
                val sync = when {
                    !st.getLive() -> "live inactivo"
                    st.getLastError().orEmpty().isNotEmpty() -> "error"
                    st.getPending() > 0 -> "pendiente (${st.getPending()})"
                    else -> "ok"
                }
                val res = if (st.getResolutionMode() == "half") {
                    getString(R.string.resolution_half)
                } else {
                    getString(R.string.resolution_native)
                }
                val cooldown = formatRemaining(st.getCooldownRemainingMs())
                "Contador: ${st.getLocalTotal()} · servidor: ${st.getServerTotal()}\n" +
                    "sync: $sync · cooldown: $cooldown\n" +
                    "Escala: ${formatScale(st.getScaleFactor())} · $res"
            } catch (_: Throwable) {
                "Estado no disponible"
            }
            handler.post {
                if (menuView != null) {
                    tv.text = text
                }
            }
        }
    }

    private fun syncNow(tv: TextView) {
        tv.text = getString(R.string.menu_syncing)
        io.execute {
            try {
                Mobile.syncActiveAssets()
            } catch (_: Throwable) {
            }
            handler.post {
                if (menuView != null) {
                    updateMenuStatus(tv)
                }
                if (!minimized) renderPet()
            }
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

        init {
            setWillNotDraw(false)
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
            val ts = (14f * sf * dm.scaledDensity).coerceAtLeast(9f)
            textPaint.textSize = ts
            textPaint.typeface = typeface
            textPaint.color = Color.rgb(240, 244, 250)
            badgeText = if (total < 0L) "0" else total.toString()
            val tw = textPaint.measureText(badgeText)
            badgePad = ts * 0.55f
            badgeDotD = ts * 0.55f
            badgeGap = ts * 0.35f
            badgeW = (badgePad + badgeDotD + badgeGap + tw + badgePad).roundToInt()
            badgeH = (ts * 1.7f).roundToInt().coerceAtLeast(12)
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
            val badgeLeft = (viewW - badgeW) / 2f
            bgPaint.color = Color.argb(200, 18, 22, 30)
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
            val fm = textPaint.fontMetrics
            val baseline = cy - (fm.ascent + fm.descent) / 2f
            canvas.drawText(badgeText, badgeLeft + badgePad + badgeDotD + badgeGap, baseline, textPaint)

            val petX = (viewW - dispW) / 2f
            val petY = badgeH.toFloat()
            matrix.reset()
            matrix.postScale(dispW.toFloat() / bmpW, dispH.toFloat() / bmpH)
            matrix.postTranslate(-dispW / 2f, -dispH / 2f)
            matrix.postScale(scaleX, scaleY)
            matrix.postRotate(Math.toDegrees(rotation.toDouble()).toFloat())
            matrix.postTranslate(petX + dispW / 2f + offX, petY + dispH / 2f + offY)
            canvas.drawBitmap(b, matrix, bmpPaint)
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
        private const val MODE_ROOT = "root"
    }
}
