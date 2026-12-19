package com.k4wai1.wuwatappo

import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.SharedPreferences
import android.content.res.Configuration
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.PixelFormat
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.util.DisplayMetrics
import android.view.GestureDetector
import android.view.Gravity
import android.view.LayoutInflater
import android.view.MotionEvent
import android.view.ScaleGestureDetector
import android.view.View
import android.view.ViewConfiguration
import android.view.WindowManager
import android.widget.Button
import android.widget.LinearLayout
import android.widget.TextView
import com.k4wai1.wuwatappo.mobile.Mobile
import java.util.concurrent.Executors
import kotlin.math.abs
import kotlin.math.max
import kotlin.math.roundToInt

class OverlayService : Service() {
    private lateinit var windowManager: WindowManager
    private lateinit var prefs: SharedPreferences
    private lateinit var scaleDetector: ScaleGestureDetector
    private lateinit var gestureDetector: GestureDetector

    private var petView: PetView? = null
    private var petParams: WindowManager.LayoutParams? = null
    private var menuView: LinearLayout? = null
    private var menuParams: WindowManager.LayoutParams? = null
    private var currentBitmap: Bitmap? = null

    private val handler = Handler(Looper.getMainLooper())
    private val io = Executors.newSingleThreadExecutor()
    private val renderRunnable = Runnable {
        renderScheduled = false
        renderPet()
    }

    private var renderScheduled = false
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
            scaleStart = try {
                Mobile.syncStatus().getScaleFactor()
            } catch (_: Throwable) {
                0.5
            }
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
            try {
                Mobile.onTaps(1)
            } catch (_: Throwable) {
            }
            renderPet()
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
        touchSlop = ViewConfiguration.get(this).scaledTouchSlop
        scaleDetector = ScaleGestureDetector(this, scaleListener)
        gestureDetector = GestureDetector(this, gestureListener)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (petView == null) {
            addPetView()
        }
        renderPet()
        return START_NOT_STICKY
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        hideMenu()
        renderPet()
    }

    override fun onDestroy() {
        handler.removeCallbacksAndMessages(null)
        renderScheduled = false
        hideMenu()
        val view = petView
        if (view != null) {
            try {
                windowManager.removeView(view)
            } catch (_: Throwable) {
            }
        }
        petView = null
        petParams = null
        currentBitmap?.recycle()
        currentBitmap = null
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
            WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or
                WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN or
                WindowManager.LayoutParams.FLAG_LAYOUT_NO_LIMITS,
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

    private fun onPetTouch(event: MotionEvent): Boolean {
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
                            windowManager.updateViewLayout(view, params)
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
        val view = petView ?: return
        val params = petParams ?: return
        val frame = try {
            Mobile.renderPet()
        } catch (_: Throwable) {
            return
        }
        val w = frame.getWidth()
        val h = frame.getHeight()
        val pix = frame.getPix()
        if (w <= 0 || h <= 0 || pix == null || pix.size < w * h * 4) return

        val bmp = rgbaToBitmap(pix, w, h) ?: return
        val old = currentBitmap
        currentBitmap = bmp
        view.setBitmap(bmp)
        old?.recycle()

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
            windowManager.updateViewLayout(view, params)
        }

        if (frame.getActive()) {
            if (!renderScheduled) {
                renderScheduled = true
                handler.postDelayed(renderRunnable, FRAME_MS)
            }
        } else {
            handler.removeCallbacks(renderRunnable)
            renderScheduled = false
        }
    }

    private fun rgbaToBitmap(pix: ByteArray, w: Int, h: Int): Bitmap? {
        val n = w * h
        if (pix.size < n * 4) return null
        val pixels = IntArray(n)
        var pi = 0
        for (i in 0 until n) {
            val r = pix[pi].toInt() and 0xff
            val g = pix[pi + 1].toInt() and 0xff
            val b = pix[pi + 2].toInt() and 0xff
            val a = pix[pi + 3].toInt() and 0xff
            pi += 4
            val pr = (r * a + 127) / 255
            val pg = (g * a + 127) / 255
            val pb = (b * a + 127) / 255
            pixels[i] = (a shl 24) or (pr shl 16) or (pg shl 8) or pb
        }
        return Bitmap.createBitmap(pixels, w, h, Bitmap.Config.ARGB_8888)
    }

    private fun showMenu() {
        hideMenu()
        val view = LayoutInflater.from(this)
            .inflate(R.layout.overlay_menu, null) as LinearLayout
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
        windowManager.addView(view, params)
        menuView = view
        menuParams = params
    }

    private fun hideMenu() {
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
                "Contador: ${st.getLocalTotal()} · servidor: ${st.getServerTotal()}\nsync: $sync"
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
            }
        }
    }

    private fun savePosition() {
        val params = petParams ?: return
        prefs.edit().putInt(KEY_X, params.x).putInt(KEY_Y, params.y).apply()
    }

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

        init {
            setWillNotDraw(false)
        }

        fun setBitmap(b: Bitmap) {
            bitmap = b
            invalidate()
        }

        override fun onDraw(canvas: Canvas) {
            super.onDraw(canvas)
            bitmap?.let { canvas.drawBitmap(it, 0f, 0f, null) }
        }
    }

    companion object {
        private const val PREFS_NAME = "overlay"
        private const val KEY_X = "x"
        private const val KEY_Y = "y"
        private const val FRAME_MS = 33L
    }
}
