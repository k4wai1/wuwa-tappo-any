package com.k4wai1.wuwatappo

import android.animation.ValueAnimator
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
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
import android.graphics.Path
import android.graphics.PixelFormat
import android.graphics.RectF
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
import android.view.Choreographer
import android.view.animation.DecelerateInterpolator
import android.view.animation.LinearInterpolator
import android.view.animation.OvershootInterpolator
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
import kotlin.math.cos
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt
import kotlin.math.sin

private const val CHEST_POPUP_ANIM_MS = 2200L
// Tiempos de acción de las capas del pet (replican internal/pet).
private const val BODY_ACTION_MS = 220L
private const val BLINK_MS = 250L
private const val BLINK_INTERVAL_MS = 5000L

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
    private var pinchSavedW = 0
    private var pinchSavedH = 0
    private var pinchSavedX = 0
    private var pinchSavedY = 0

    private var chestView: View? = null
    private var chestPopupView: ChestDropView? = null
    private var pendingMoveView: View? = null
    private var pendingMoveParams: WindowManager.LayoutParams? = null
    private var moveScheduled = false
    private var loadoutVersion = -1L
    private var loadedLayers: Map<String, Bitmap>? = null
    private var chestPopupAnimator: ValueAnimator? = null
    private var chestPopupHide: Runnable? = null
    private var chestCountdown: Runnable? = null
    private var emoteFanView: FrameLayout? = null
    private var emoteFanParams: WindowManager.LayoutParams? = null
    private var emoteBubbleView: EmoteBubbleView? = null
    private var emoteBubbleParams: WindowManager.LayoutParams? = null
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
                reloadLoadout()
                renderPet()
                refreshChestHint()
            }
        }
    }

    // Listeners del push de Go: contador, cofres y loadout se aplican al
    // instante en el hilo principal (el mismo evento que ve MainActivity).
    private val counterListener: (Long) -> Unit = { total ->
        petView?.setTotal(total)
    }
    private val chestListener: (StateBridge.ChestState) -> Unit = { st ->
        val anyReady = st.leftReady || st.rightReady
        setChestHint(anyReady)
        petView?.setChestCountdown(
            min(st.leftWaitMs, st.rightWaitMs).takeIf { !anyReady } ?: 0L,
            min(st.leftMissing, st.rightMissing).takeIf { !anyReady } ?: 0L
        )
    }
    private val loadoutListener: (Long) -> Unit = { _ ->
        reloadLoadout()
        if (!minimized) renderPet()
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
        StateBridge.install()
        StateBridge.addCounterListener(counterListener)
        StateBridge.addChestListener(chestListener)
        StateBridge.addLoadoutListener(loadoutListener)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        // Foreground: sin esto el sistema marca el proceso como cached cuando
        // el juego pasa a primer plano y puede matarlo (el pet desaparecía).
        startForeground(NOTIF_ID, buildNotification())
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

    // buildNotification crea el canal (una vez) y la notificación mínima que
    // exige un foreground service; abrirla vuelve a la actividad principal.
    private fun buildNotification(): Notification {
        val nm = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O &&
            nm.getNotificationChannel(NOTIF_CHANNEL) == null
        ) {
            nm.createNotificationChannel(
                NotificationChannel(
                    NOTIF_CHANNEL,
                    getString(R.string.app_name),
                    NotificationManager.IMPORTANCE_LOW
                )
            )
        }
        val open = PendingIntent.getActivity(
            this,
            0,
            Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        )
        val builder = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            Notification.Builder(this, NOTIF_CHANNEL)
        } else {
            @Suppress("DEPRECATION")
            Notification.Builder(this)
        }
        return builder
            .setContentTitle(getString(R.string.app_name))
            .setContentText(getString(R.string.status_overlay_started))
            .setSmallIcon(android.R.drawable.ic_menu_compass)
            .setContentIntent(open)
            .setOngoing(true)
            .build()
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        hideMenu()
        hideEmoteFan()
        hideEmoteBubble()
        hideChestPopup()
        cancelPinch()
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
        StateBridge.removeCounterListener(counterListener)
        StateBridge.removeChestListener(chestListener)
        StateBridge.removeLoadoutListener(loadoutListener)
        handler.removeCallbacksAndMessages(null)
        hideMenu()
        hideEmoteFan()
        hideEmoteBubble()
        hideChestPopup()
        cancelPinch()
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
        // La ventana se ajusta al contenido (pet + badge + margen): nunca se
        // redimensiona por frame ni durante el pinch, así no se reasignan
        // buffers. El margen transparente deja sitio a squash/brillo/badge.
        params.width = WindowManager.LayoutParams.WRAP_CONTENT
        params.height = WindowManager.LayoutParams.WRAP_CONTENT
        positioned = prefs.contains(KEY_X) && prefs.contains(KEY_Y)
        if (positioned) {
            params.x = prefs.getInt(KEY_X, 0)
            params.y = prefs.getInt(KEY_Y, 0)
        }
        view.setPadding(dp(PET_PAD_DP), dp(PET_PAD_DP), dp(PET_PAD_DP), dp(PET_PAD_DP))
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
        petView?.triggerTap()
        io.execute {
            try {
                Mobile.onTaps(1)
            } catch (_: Throwable) {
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
                        val nx = (startX + dx.roundToInt()).coerceIn(0, max(0, screenW - view.width))
                        val ny = (startY + dy.roundToInt()).coerceIn(0, max(0, screenH - view.height))
                        if (nx != params.x || ny != params.y) {
                            params.x = nx
                            params.y = ny
                            // Sólo cambia la posición: width/height se mantienen
                            // para no reasignar buffers, y se aplica 1 vez por
                            // VSync en lugar de por cada MotionEvent.
                            queuePositionUpdate(view, params)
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

    // queuePositionUpdate agrupa los cambios de posición del arrastre a uno
    // por VSync con Choreographer: varios MotionEvent en el mismo frame no
    // provocan varias llamadas a updateViewLayout.
    private fun queuePositionUpdate(view: View, params: WindowManager.LayoutParams) {
        pendingMoveView = view
        pendingMoveParams = params
        if (moveScheduled) return
        moveScheduled = true
        Choreographer.getInstance().postFrameCallback { _ ->
            moveScheduled = false
            val v = pendingMoveView ?: return@postFrameCallback
            val p = pendingMoveParams ?: return@postFrameCallback
            pendingMoveView = null
            pendingMoveParams = null
            try {
                windowManager.updateViewLayout(v, p)
            } catch (_: Throwable) {
            }
        }
    }

    // reloadLoadout precarga en hilo de E/S todos los frames del loadout actual
    // (body1..3 × head1..2) y hace el swap atómico al terminar: durante la
    // animación no se cruzan bytes por JNI ni se decodifica nada.
    private fun reloadLoadout() {
        val version = try {
            Mobile.loadoutVersion()
        } catch (_: Throwable) {
            return
        }
        if (version == loadoutVersion && loadedLayers != null) return
        io.execute {
            val keys = try {
                parseLoadoutKeys(Mobile.loadoutFrameKeys())
            } catch (_: Throwable) {
                emptyList()
            }
            val layers = HashMap<String, Bitmap>()
            for (key in keys) {
                val png = try {
                    Mobile.frameBitmapPNG(key)
                } catch (_: Throwable) {
                    null
                }
                if (png == null || png.isEmpty()) continue
                val bmp = try {
                    BitmapFactory.decodeByteArray(png, 0, png.size)
                } catch (_: Throwable) {
                    null
                }
                // La clave completa es "mode|parts|bodyN-headM": se indexa por
                // el sufijo de acción que usa currentBitmap().
                if (bmp != null) layers[key.substringAfterLast('|')] = bmp
            }
            handler.post {
                if (destroyed || layers.isEmpty()) return@post
                loadedLayers = layers
                loadoutVersion = version
                petView?.setLayers(layers)
            }
        }
    }

    private fun parseLoadoutKeys(raw: String): List<String> {
        val obj = org.json.JSONObject(raw)
        val arr = obj.optJSONArray("keys") ?: return emptyList()
        val out = ArrayList<String>(arr.length())
        for (i in 0 until arr.length()) {
            val k = arr.optString(i, "")
            if (k.isNotEmpty()) out.add(k)
        }
        return out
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
        // La ventana es WRAP_CONTENT: el tamaño lo fija el layout de la vista,
        // y sólo se mueve si hace falta (nunca se redimensiona por frame).
        // Antes del primer layout, width/height son 0: se usa la medida del
        // contenido sin tocar el layout real.
        var w = view.width
        var h = view.height
        if (w <= 0 || h <= 0) {
            view.measure(
                View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED),
                View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED)
            )
            w = view.measuredWidth
            h = view.measuredHeight
        }
        w = w.coerceAtLeast(1)
        h = h.coerceAtLeast(1)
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
        if (oldX != params.x || oldY != params.y) {
            queuePositionUpdate(view, params)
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

    // startPinchResize abre una vista previa puramente visual del redimensionado:
    // durante el gesto la ventana del pet pasa a MATCH_PARENT (una sola vez) y
    // el pet se escala/dibuja alrededor de su centro, así los dedos nunca pelean
    // contra el tamaño de la ventana. Al soltar se aplica una única vez.
    private fun startPinchResize() {
        if (pinchView != null) return
        hideMenu()
        pinchStartScale = currentScale()
        pinchLatestScale = pinchStartScale
        val pet = petView
        val petP = petParams
        val size = screenSize()
        pinchSavedW = petP?.width ?: 0
        pinchSavedH = petP?.height ?: 0
        pinchSavedX = petP?.x ?: 0
        pinchSavedY = petP?.y ?: 0
        if (pet != null && petP != null) {
            // Un único cambio de layout al empezar: ventana fija a pantalla
            // completa; durante el gesto no se vuelve a llamar.
            petP.width = ViewGroup.LayoutParams.MATCH_PARENT
            petP.height = ViewGroup.LayoutParams.MATCH_PARENT
            petP.x = 0
            petP.y = 0
            try {
                windowManager.updateViewLayout(pet, petP)
            } catch (_: Throwable) {
            }
            pet.beginPinch(pinchSavedX, pinchSavedY, size.first)
        }
        val hint = TextView(this).apply {
            text = getString(R.string.pinch_hint)
            setTextColor(resources.getColor(R.color.brown_dark))
            textSize = 14f
            setBackgroundResource(R.drawable.card_bg)
            setPadding(dp(12), dp(8), dp(12), dp(8))
        }
        Fonts.apply(hint, Fonts.find(filesDir, cacheDir))
        val root = FrameLayout(this)
        root.addView(
            hint,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
                Gravity.BOTTOM or Gravity.CENTER_HORIZONTAL
            ).apply { bottomMargin = dp(48) }
        )
        val detector = ScaleGestureDetector(this, object : ScaleGestureDetector.SimpleOnScaleGestureListener() {
            override fun onScaleBegin(d: ScaleGestureDetector): Boolean = true

            override fun onScale(d: ScaleGestureDetector): Boolean {
                val sf = (pinchStartScale * d.scaleFactor).coerceIn(0.25, 2.0)
                pinchLatestScale = sf
                // Sólo transformación visual: cero layout, cero JNI.
                pet?.setPinchK((sf / pinchStartScale).toFloat())
                return true
            }
        })
        root.setOnTouchListener { _, event ->
            detector.onTouchEvent(event)
            if (event.actionMasked == MotionEvent.ACTION_UP ||
                event.actionMasked == MotionEvent.ACTION_CANCEL
            ) {
                endPinch(event.actionMasked == MotionEvent.ACTION_UP, pet)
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
            restorePetWindow()
            return
        }
        pinchView = root
        pinchParams = params
    }

    // restorePetWindow devuelve la ventana del pet a su tamaño/posición de
    // reposo con un único updateViewLayout (fin o cancelación del pinch).
    private fun restorePetWindow() {
        val pet = petView ?: return
        val petP = petParams ?: return
        pet.endPinch()
        if (pinchSavedW > 0 && pinchSavedH > 0) {
            petP.width = pinchSavedW
            petP.height = pinchSavedH
            petP.x = pinchSavedX
            petP.y = pinchSavedY
        }
        try {
            windowManager.updateViewLayout(pet, petP)
        } catch (_: Throwable) {
        }
    }

    // cancelPinch cierra la vista previa sin aplicar cambios (rotación, cierre
    // del servicio o minimizar): sólo se quita la capa temporal.
    private fun cancelPinch() {
        val view = pinchView ?: return
        pinchView = null
        pinchParams = null
        try {
            windowManager.removeView(view)
        } catch (_: Throwable) {
        }
        restorePetWindow()
    }

    // endPinch restaura la ventana y, si se confirma, aplica la escala una sola
    // vez (Go recompone y guarda). Si se cancela no cambia nada.
    private fun endPinch(persist: Boolean, pet: PetView?) {
        val view = pinchView ?: return
        pinchView = null
        pinchParams = null
        try {
            windowManager.removeView(view)
        } catch (_: Throwable) {
        }
        restorePetWindow()
        if (!persist) return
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

    private fun minimizeToBubble() {
        if (minimized) return
        hideMenu()
        hideEmoteFan()
        hideEmoteBubble()
        cancelPinch()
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
        view.findViewById<Button>(R.id.menuEmotes).setOnClickListener {
            hideMenu()
            showEmoteFan()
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
        hideEmoteFan()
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
        left.setOnClickListener {
            pulseChestButton(left)
            handler.postDelayed({
                if (chestView === view) confirmChestOpen("left", getString(R.string.chest_left))
            }, CHEST_PRESS_DELAY_MS)
        }
        right.setOnClickListener {
            pulseChestButton(right)
            handler.postDelayed({
                if (chestView === view) confirmChestOpen("right", getString(R.string.chest_right))
            }, CHEST_PRESS_DELAY_MS)
        }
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
                val parsed = result.getOrNull()?.let { runCatching { parseChests(it) }.getOrNull() }
                if (parsed != null) {
                    applyChestPanel(view, parsed, 0L)
                    startChestCountdown(view, parsed)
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

    // applyChestPanel pinta el estado y la cuenta atrás viva (restante local
    // menos el tiempo transcurrido desde la lectura). Sin SVG: sólo texto y
    // botones; Abrir se deshabilita si no está listo o el tiempo llegó a 0.
    private fun applyChestPanel(view: View, parsed: ChestsView, elapsedMs: Long) {
        val status = view.findViewById<TextView>(R.id.chestPanelStatus)
        val left = view.findViewById<Button>(R.id.chestLeft)
        val right = view.findViewById<Button>(R.id.chestRight)
        var leftReady = false
        var rightReady = false
        var wait = ""
        var missing = ""
        for (row in parsed.chests) {
            val remaining = (row.remainingMs - elapsedMs).coerceAtLeast(0L)
            val ready = row.ready
            if (ready) {
                if (row.place == "right") rightReady = true else leftReady = true
            } else {
                if (wait.isEmpty() && remaining > 0L) wait = formatRemaining(remaining)
                if (missing.isEmpty()) missing = row.missingClicks.toString()
            }
            val button = if (row.place == "right") right else left
            button.isEnabled = ready
        }
        status.text = when {
            leftReady || rightReady -> getString(R.string.chest_panel_choose)
            wait.isNotEmpty() -> getString(R.string.chest_panel_wait, getString(R.string.chest_wait, wait))
            missing.isNotEmpty() -> getString(R.string.chest_panel_wait, getString(R.string.chest_missing, missing.toIntOrNull() ?: 0))
            else -> getString(R.string.collection_empty)
        }
    }

    private fun startChestCountdown(view: View, parsed: ChestsView) {
        stopChestCountdown()
        val startedAt = SystemClock.elapsedRealtime()
        val run = object : Runnable {
            override fun run() {
                if (chestView !== view) return
                applyChestPanel(view, parsed, SystemClock.elapsedRealtime() - startedAt)
                handler.postDelayed(this, CHEST_COUNTDOWN_MS)
            }
        }
        chestCountdown = run
        handler.postDelayed(run, CHEST_COUNTDOWN_MS)
    }

    private fun stopChestCountdown() {
        chestCountdown?.let { handler.removeCallbacks(it) }
        chestCountdown = null
    }

    private fun pulseChestButton(button: Button) {
        button.animate().cancel()
        button.scaleX = 0.9f
        button.scaleY = 0.9f
        button.animate()
            .scaleX(1f)
            .scaleY(1f)
            .setDuration(CHEST_PRESS_MS)
            .setInterpolator(OvershootInterpolator(2.5f))
            .start()
    }

    private fun confirmChestOpen(place: String, name: String) {
        hideChestPanel()
        val view = LayoutInflater.from(this)
            .inflate(R.layout.overlay_chest_confirm, null) as LinearLayout
        Fonts.apply(view, Fonts.find(filesDir, cacheDir))
        val message = view.findViewById<TextView>(R.id.chestConfirmText)
        message.text = getString(R.string.chest_panel_confirm, name)
        view.findViewById<Button>(R.id.chestConfirmOpen).setOnClickListener { open ->
            val button = open as Button
            pulseChestButton(button)
            handler.postDelayed({
                if (chestView === view) {
                    hideChestPanel()
                    openChest(place)
                }
            }, CHEST_PRESS_DELAY_MS)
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
        stopChestCountdown()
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
    // showChestPopup anima la tarjeta de drop ~2.2 s y la deja visible ~1 s
    // reutilizando el Bitmap ya compuesto por Go.
    private fun showChestPopup(reward: RewardRow) {
        hideChestPopup()
        val level = try {
            Mobile.chestLevel(reward.rarityType).toInt()
        } catch (_: Throwable) {
            1
        }
        val label = chestRewardLabel(reward.assetType, reward.isDuplicate)
        val artSize = dp(CHEST_POPUP_DP)
        val totalH = artSize + dp(28)
        val view = ChestDropView(this, label, level, appFont)
        val params = WindowManager.LayoutParams(
            artSize,
            totalH,
            overlayWindowType(),
            WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or
                WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE or
                WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN,
            PixelFormat.TRANSLUCENT
        )
        params.gravity = Gravity.TOP or Gravity.START
        val pet = petParams
        val screen = screenSize()
        params.x = ((pet?.x ?: 0) + (pet?.width ?: 0) / 2 - artSize / 2)
            .coerceIn(0, (screen.first - artSize).coerceAtLeast(0))
        params.y = ((pet?.y ?: 0) - totalH - dp(8))
            .coerceIn(0, (screen.second - totalH).coerceAtLeast(0))
        try {
            windowManager.addView(view, params)
        } catch (_: Throwable) {
            return
        }
        chestPopupView = view
        chestPopupAnimator = view.start()
        io.execute {
            val png = try {
                Mobile.chestRewardPopupPng(level, reward.assetId, reward.assetType, artSize)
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
                    view.setBitmap(bmp)
                }
            }
        }
        val hide = Runnable { hideChestPopup() }
        chestPopupHide = hide
        handler.postDelayed(hide, CHEST_POPUP_ANIM_MS + CHEST_POPUP_HOLD_MS)
    }

    private fun hideChestPopup() {
        chestPopupHide?.let { handler.removeCallbacks(it) }
        chestPopupHide = null
        chestPopupAnimator?.cancel()
        chestPopupAnimator = null
        val view = chestPopupView ?: return
        chestPopupView = null
        view.stop()
        try {
            windowManager.removeView(view)
        } catch (_: Throwable) {
        }
    }

    private fun chestRewardLabel(assetType: String, isDuplicate: Boolean): String {
        val key = try {
            Mobile.chestRewardLabelKey(assetType, isDuplicate)
        } catch (_: Throwable) {
            "new"
        }
        return when (key) {
            "new_character" -> getString(R.string.chest_reward_new_character)
            "new_accessory" -> getString(R.string.chest_reward_new_accessory)
            "new_emote" -> getString(R.string.chest_reward_new_emote)
            "duplicate" -> getString(R.string.chest_reward_duplicate)
            else -> getString(R.string.chest_reward_new)
        }
    }

    // showEmoteFan abre hasta 5 emotes equipados en arco alrededor del pet con
    // apertura escalonada (~45 ms/slot, 0.52 s) y easing con rebote.
    private fun showEmoteFan() {
        hideEmoteFan()
        val raw = try {
            Mobile.equippedEmotes()
        } catch (_: Throwable) {
            null
        }
        val ids = raw?.let { runCatching { parseEmoteIDs(it) }.getOrNull() }.orEmpty().take(5)
        if (ids.isEmpty()) {
            Toast.makeText(applicationContext, getString(R.string.emotes_empty), Toast.LENGTH_SHORT).show()
            return
        }
        val root = FrameLayout(this)
        root.isClickable = true
        root.setOnClickListener { hideEmoteFan() }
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

        val pet = petParams
        val screen = screenSize()
        val petW = pet?.width ?: dp(96)
        val petH = pet?.height ?: dp(96)
        val cx = (pet?.x ?: 0) + petW / 2f
        val cy = (pet?.y ?: 0) + petH / 2f
        val radius = max(petW, petH) * 0.55f + dp(12)
        val slot = dp(EMOTE_SLOT_DP)
        val count = ids.size
        for (i in 0 until count) {
            val idx = i
            val degrees = if (count == 1) -90.0 else -150.0 + 120.0 * i / (count - 1)
            val rad = Math.toRadians(degrees)
            val finalCx = (cx + radius * cos(rad)).roundToInt().coerceIn(
                slot / 2,
                max(slot / 2, screen.first - slot / 2)
            )
            val finalCy = (cy + radius * sin(rad)).roundToInt().coerceIn(
                slot / 2,
                max(slot / 2, screen.second - slot / 2)
            )
            val slotView = ImageView(this)
            slotView.scaleType = ImageView.ScaleType.FIT_CENTER
            slotView.setBackgroundResource(R.drawable.emote_slot_bg)
            slotView.setPadding(dp(4), dp(4), dp(4), dp(4))
            val lp = FrameLayout.LayoutParams(slot, slot)
            lp.leftMargin = finalCx - slot / 2
            lp.topMargin = finalCy - slot / 2
            root.addView(slotView, lp)
            slotView.alpha = 0f
            slotView.scaleX = 0.3f
            slotView.scaleY = 0.3f
            slotView.translationX = cx - finalCx
            slotView.translationY = cy - finalCy
            slotView.setOnClickListener {
                hideEmoteFan()
                showEmoteBubble(ids[idx])
            }
            slotView.animate()
                .alpha(1f)
                .scaleX(1f)
                .scaleY(1f)
                .translationX(0f)
                .translationY(0f)
                .setStartDelay((idx * EMOTE_STAGGER_MS).toLong())
                .setDuration(EMOTE_OPEN_MS.toLong())
                .setInterpolator(OvershootInterpolator(1.6f))
                .start()
            io.execute {
                val png = try {
                    Mobile.thumbnail("emote", ids[idx], dp(EMOTE_THUMB_DP))
                } catch (_: Throwable) {
                    null
                }
                val bmp = png?.takeIf { it.isNotEmpty() }?.let { rawPng ->
                    try {
                        BitmapFactory.decodeByteArray(rawPng, 0, rawPng.size)
                    } catch (_: Throwable) {
                        null
                    }
                }
                handler.post {
                    if (emoteFanView === root && bmp != null) {
                        slotView.setImageBitmap(bmp)
                    }
                }
            }
        }
        try {
            windowManager.addView(root, params)
        } catch (_: Throwable) {
            return
        }
        emoteFanView = root
        emoteFanParams = params
    }

    private fun hideEmoteFan() {
        val view = emoteFanView ?: return
        emoteFanView = null
        emoteFanParams = null
        try {
            windowManager.removeView(view)
        } catch (_: Throwable) {
        }
    }

    // showEmoteBubble muestra una burbuja local (bubble.png del BYO-EXE o
    // óvalo de respaldo) con el emote encima; flota y se desvanece en 1 s.
    private fun showEmoteBubble(assetID: Long) {
        hideEmoteBubble()
        val size = dp(EMOTE_BUBBLE_DP)
        val view = EmoteBubbleView(this)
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
        val jitterX = ((Math.random() - 0.5) * dp(12)).toInt()
        params.x = ((pet?.x ?: 0) + (pet?.width ?: 0) / 2 - size / 2 + jitterX)
            .coerceIn(0, (screen.first - size).coerceAtLeast(0))
        params.y = ((pet?.y ?: 0) - size + dp(8))
            .coerceIn(0, (screen.second - size).coerceAtLeast(0))
        try {
            windowManager.addView(view, params)
        } catch (_: Throwable) {
            return
        }
        emoteBubbleView = view
        emoteBubbleParams = params
        view.alpha = 1f
        io.execute {
            val emotePng = try {
                Mobile.thumbnail("emote", assetID, dp(64))
            } catch (_: Throwable) {
                null
            }
            val bubblePng = try {
                Mobile.bubblePng()
            } catch (_: Throwable) {
                null
            }
            val emoteBmp = emotePng?.takeIf { it.isNotEmpty() }?.let { rawPng ->
                try {
                    BitmapFactory.decodeByteArray(rawPng, 0, rawPng.size)
                } catch (_: Throwable) {
                    null
                }
            }
            val bubbleBmp = bubblePng?.takeIf { it.isNotEmpty() }?.let { rawPng ->
                try {
                    BitmapFactory.decodeByteArray(rawPng, 0, rawPng.size)
                } catch (_: Throwable) {
                    null
                }
            }
            handler.post {
                if (emoteBubbleView === view) {
                    view.setImages(bubbleBmp, emoteBmp)
                }
            }
        }
        view.animate()
            .translationY(-dp(28).toFloat())
            .alpha(0f)
            .setDuration(EMOTE_BUBBLE_MS)
            .setInterpolator(DecelerateInterpolator())
            .withEndAction {
                if (emoteBubbleView === view) hideEmoteBubble()
            }
            .start()
    }

    private fun hideEmoteBubble() {
        val view = emoteBubbleView ?: return
        emoteBubbleView = null
        emoteBubbleParams = null
        view.animate().cancel()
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
        private var offX = 0f
        private var offY = 0f
        private var total = 0L
        private var status = "synced"
        private var sf = 0.5f
        private var typeface: Typeface? = null
        private var bitmapAlpha = 1f
        private var fadeAnimator: ValueAnimator? = null
        private var hasBitmap = false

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
        private var chestHintText = ""

        // Animación en tiempo real en Kotlin (VSync): capas body/head, muelle del
        // toque y contador. Los Bitmap vienen de una caché por loadout; aquí no
        // se llama a Go.
        private var layers: Map<String, Bitmap>? = null
        private var bodyAction = 1
        private var headAction = 1
        private var bodyUntil = 0L
        private var headUntil = 0L
        private var nextBlinkAt = 0L
        private var scaleXk = 1f
        private var scaleYk = 1f
        private var vScaleX = 0f
        private var vScaleY = 0f
        private var offXk = 0f
        private var offYk = 0f
        private var vOffX = 0f
        private var vOffY = 0f
        private var rotK = 0f
        private var vRot = 0f
        private var lastStepAt = 0L
        private var frameScheduled = false
        private var tapping = false

        private val frameCallback = Choreographer.FrameCallback { frameTimeNanos ->
            frameScheduled = false
            stepAnimation(frameTimeNanos / 1_000_000L)
            invalidate()
            // Si no hay animación en curso, no se mantiene VSync encendido:
            // se despierta justo para el próximo parpadeo.
            if (animating()) scheduleFrame() else scheduleBlink()
        }
        private val blinkRunnable = Runnable { scheduleFrame() }

        private fun scheduleBlink() {
            removeCallbacks(blinkRunnable)
            if (!isAttachedToWindow || pinching) return
            val delay = (nextBlinkAt - SystemClock.uptimeMillis()).coerceAtLeast(16L)
            postDelayed(blinkRunnable, delay)
        }

        override fun onDetachedFromWindow() {
            super.onDetachedFromWindow()
            Choreographer.getInstance().removeFrameCallback(frameCallback)
            removeCallbacks(blinkRunnable)
            frameScheduled = false
        }

        private fun animating(): Boolean =
            tapping || bodyAction != 1 || headAction != 1 ||
                abs(scaleXk - 1f) > 0.001f || abs(scaleYk - 1f) > 0.001f ||
                abs(offXk) > 0.05f || abs(offYk) > 0.05f || abs(rotK) > 0.001f ||
                abs(vScaleX) > 0.01f || abs(vScaleY) > 0.01f ||
                abs(vOffX) > 0.01f || abs(vOffY) > 0.01f || abs(vRot) > 0.01f

        private fun scheduleFrame() {
            if (frameScheduled) return
            frameScheduled = true
            Choreographer.getInstance().postFrameCallback(frameCallback)
        }

        fun setLayers(l: Map<String, Bitmap>) {
            layers = l
            invalidate()
        }

        // Pinch: la ventana pasa a MATCH_PARENT una sola vez y el pet se
        // dibuja escalado alrededor de su centro original. Ni width/height ni
        // la posición se tocan por evento: sólo un updateViewLayout al entrar
        // y otro al salir.
        private var pinchK = 1f
        private var pinchDX = 0f
        private var pinchDY = 0f
        private var pinching = false

        fun beginPinch(windowX: Int, windowY: Int, screenW: Int) {
            val innerOld = width - paddingLeft - paddingRight
            val innerNew = screenW - paddingLeft - paddingRight
            pinchDX = windowX + (innerOld - innerNew) / 2f
            pinchDY = windowY.toFloat()
            pinchK = 1f
            pinching = true
            invalidate()
        }

        fun setPinchK(k: Float) {
            if (pinchK == k) return
            pinchK = k
            invalidate()
        }

        fun endPinch() {
            if (!pinching) return
            pinching = false
            pinchK = 1f
            pinchDX = 0f
            pinchDY = 0f
            invalidate()
            scheduleBlink()
        }

        fun setTotal(value: Long) {
            if (total == value) return
            total = value
            val oldW = badgeW
            val oldH = badgeH
            computeBadge()
            // Sólo si el badge cambia de tamaño hace falta re-medir la ventana.
            if (badgeW != oldW || badgeH != oldH) requestLayout()
            invalidate()
        }

        // setChestCountdown pinta el aviso de cofre bajo el badge sin llamar a
        // Go: 0/0 oculta el texto cuando un cofre ya está listo (punto dorado).
        fun setChestCountdown(waitMs: Long, missing: Long) {
            val text = when {
                waitMs > 0L -> formatRemaining(waitMs)
                missing > 0L -> missing.toString()
                else -> ""
            }
            if (chestHintText == text) return
            chestHintText = text
            invalidate()
        }

        fun triggerTap() {
            val nowMs = SystemClock.uptimeMillis()
            bodyAction = if (bodyAction == 2) 3 else 2
            bodyUntil = nowMs + BODY_ACTION_MS
            vScaleX -= 0.8f
            vScaleY -= 1.6f
            vOffX += 6f
            vOffY -= 9f
            vRot += 2.4f
            tapping = true
            scheduleFrame()
        }

        // stepAnimation replica el muelle de internal/pet con el dt real del
        // frame (mismas constantes) para que la animación sea idéntica.
        private fun stepAnimation(nowMs: Long) {
            val dtMs = if (lastStepAt == 0L) 0L else (nowMs - lastStepAt).coerceIn(0L, 250L)
            lastStepAt = nowMs
            if (dtMs == 0L) return
            val dt = dtMs / 1000f

            if (bodyUntil > 0L && nowMs >= bodyUntil) {
                bodyUntil = 0L
                bodyAction = 1
                tapping = false
            }
            if (headUntil > 0L && nowMs >= headUntil) {
                headUntil = 0L
                headAction = 1
            }
            if (nowMs >= nextBlinkAt) {
                nextBlinkAt = nowMs + BLINK_INTERVAL_MS
                headAction = 2
                headUntil = nowMs + BLINK_MS
            }

            val targetX = if (bodyUntil > nowMs) 0.86f else 1f
            val targetY = if (bodyUntil > nowMs) 0.72f else 1f
            var steps = (dtMs / 2).coerceAtLeast(1)
            val h = dt / steps
            while (steps-- > 0) {
                vScaleX += (900f * (targetX - scaleXk) - 48f * vScaleX) * h
                vScaleY += (900f * (targetY - scaleYk) - 48f * vScaleY) * h
                scaleXk += vScaleX * h
                scaleYk += vScaleY * h
                vOffX += (220f * (0f - offXk) - 16f * vOffX) * h
                vOffY += (220f * (0f - offYk) - 16f * vOffY) * h
                offXk += vOffX * h
                offYk += vOffY * h
                vRot += (260f * (0f - rotK) - 18f * vRot) * h
                rotK += vRot * h
            }
        }

        init {
            setWillNotDraw(false)
            nextBlinkAt = SystemClock.uptimeMillis() + BLINK_INTERVAL_MS
            scheduleFrame()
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
            val changed = bitmap !== b
            val sizeChanged = dispW != dw || dispH != dh || total != totalValue
            bitmap = b
            bmpW = b.width
            bmpH = b.height
            dispW = dw
            dispH = dh
            offX = ox
            offY = oy
            total = totalValue
            status = statusValue
            sf = scaleFactor
            typeface = tf
            // Sólo si cambia el tamaño del pet o el texto del badge hace falta
            // volver a medir (WRAP_CONTENT); animar no cambia el tamaño.
            if (sizeChanged) requestLayout()
            if (changed) {
                fadeAnimator?.cancel()
                // Fade sólo en la primera carga: entre parpadeos o pulsaciones
                // el bitmap cambia a menudo y un fade por frame haría parpadear.
                if (!hasBitmap) {
                    bitmapAlpha = 0f
                    fadeAnimator = ValueAnimator.ofFloat(0f, 1f).apply {
                        duration = 150L
                        addUpdateListener {
                            bitmapAlpha = it.animatedValue as Float
                            invalidate()
                        }
                        start()
                    }
                } else {
                    bitmapAlpha = 1f
                }
                hasBitmap = true
            }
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
            val w = max(dispW, badgeW).coerceAtLeast(1) + paddingLeft + paddingRight
            val h = (badgeH + dispH).coerceAtLeast(1) + paddingTop + paddingBottom
            // Durante el pinch la ventana es MATCH_PARENT: respeta el tamaño
            // exacto del spec en vez de imponer el del contenido.
            setMeasuredDimension(
                resolveSize(w, widthMeasureSpec),
                resolveSize(h, heightMeasureSpec)
            )
        }

        override fun onDraw(canvas: Canvas) {
            val b = currentBitmap() ?: return
            if (bmpW <= 0 || bmpH <= 0 || dispW <= 0 || dispH <= 0) return
            val viewW = (width - paddingLeft - paddingRight).toFloat()
            // Todo el contenido (badge + pet) se dibuja dentro del área útil.
            canvas.save()
            canvas.translate(paddingLeft.toFloat(), paddingTop.toFloat())
            if (pinching) {
                // El contenido entero (badge incluido) se traslada a su sitio
                // original; la ventana ya es MATCH_PARENT.
                canvas.translate(pinchDX, pinchDY)
            }
            if (badgeVisible) {
                drawBadge(canvas, viewW)
            }
            val petX = (viewW - dispW) / 2f
            val petY = if (badgeVisible) badgeH.toFloat() else 0f
            val cx = petX + dispW / 2f
            val cy = petY + dispH / 2f
            matrix.reset()
            matrix.postScale(dispW.toFloat() / bmpW, dispH.toFloat() / bmpH)
            matrix.postTranslate(-dispW / 2f, -dispH / 2f)
            matrix.postScale(scaleXk, scaleYk)
            matrix.postRotate(Math.toDegrees(rotK.toDouble()).toFloat())
            matrix.postTranslate(cx + offX + offXk, cy + offY + offYk)
            if (pinching) {
                // Escala visual alrededor del centro del pet, sin tocar layout.
                matrix.postScale(pinchK, pinchK, cx, cy)
            }
            bmpPaint.alpha = (bitmapAlpha.coerceIn(0f, 1f) * 255f).roundToInt()
            canvas.drawBitmap(b, matrix, bmpPaint)
            canvas.restore()
        }

        // currentBitmap elige la capa del loadout según la acción actual
        // (body1..3 / head1..2); sin caché de loadout usa el bitmap recibido.
        private fun currentBitmap(): Bitmap? {
            val l = layers
            if (l != null) {
                val key = "body$bodyAction-head$headAction"
                l[key]?.let { return it }
                l["body1-head1"]?.let { return it }
            }
            return bitmap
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
            if (chestHintText.isNotEmpty()) {
                val badgeTextSize = textPaint.textSize
                textPaint.textSize = badgeH * 0.42f
                textPaint.alpha = 230
                val fm = textPaint.fontMetrics
                canvas.drawText(
                    chestHintText,
                    viewW / 2f,
                    badgeH + (fm.descent - fm.ascent),
                    textPaint
                )
                textPaint.alpha = 255
                // Restaura el tamaño del badge: drawBadge corre cada frame y
                // no siempre va precedido de un onMeasure.
                textPaint.textSize = badgeTextSize
            }
        }
    }

    // ChestDropView dibuja la secuencia de drop sobre el Bitmap ya compuesto
    // por Go: entrada con rebote, base, pop del premio, rayos girando,
    // estrellas y etiqueta de novedad. Sin recomponer píxeles por frame.
    private class ChestDropView(
        context: Context,
        private val labelText: String,
        private val level: Int,
        tf: Typeface?
    ) : View(context) {
        private var bitmap: Bitmap? = null
        private var progress = 0f
        private var animator: ValueAnimator? = null
        private val density = resources.displayMetrics.density
        private val bmpPaint = Paint(Paint.FILTER_BITMAP_FLAG or Paint.ANTI_ALIAS_FLAG)
        private val rayPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.STROKE
            strokeWidth = 2.5f * density
            strokeCap = Paint.Cap.ROUND
        }
        private val starPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.FILL
        }
        private val labelBgPaint = Paint(Paint.ANTI_ALIAS_FLAG)
        private val textPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            textAlign = Paint.Align.CENTER
            color = Color.rgb(255, 248, 230)
            typeface = tf?.let { Typeface.create(it, Typeface.BOLD) } ?: Typeface.DEFAULT_BOLD
        }
        private val matrix = Matrix()
        private val starPath = Path()

        init {
            setWillNotDraw(false)
        }

        fun setBitmap(b: Bitmap) {
            bitmap = b
            invalidate()
        }

        fun start(): ValueAnimator {
            animator?.cancel()
            progress = 0f
            val a = ValueAnimator.ofFloat(0f, 1f).apply {
                duration = CHEST_POPUP_ANIM_MS
                interpolator = LinearInterpolator()
                addUpdateListener {
                    progress = it.animatedValue as Float
                    invalidate()
                }
                start()
            }
            animator = a
            return a
        }

        fun stop() {
            animator?.cancel()
            animator = null
        }

        private fun seg(p: Float, a: Float, b: Float): Float =
            ((p - a) / (b - a)).coerceIn(0f, 1f)

        private fun easeOutBack(t: Float): Float {
            val c1 = 1.70158f
            val c3 = c1 + 1f
            val x = t - 1f
            return 1f + c3 * x * x * x + c1 * x * x
        }

        override fun onDraw(canvas: Canvas) {
            val w = width.toFloat()
            val h = height.toFloat()
            if (w <= 0f || h <= 0f) return
            val labelH = 28f * density
            val artH = (h - labelH).coerceAtLeast(1f)
            val cx = w / 2f
            val cy = artH / 2f
            val p = progress

            // Rayos detrás del grupo, aparecen y giran suavemente.
            val rp = seg(p, 0.40f, 0.72f)
            if (rp > 0f) {
                val rayColor = when (level) {
                    4 -> Color.rgb(255, 200, 64)
                    3 -> Color.rgb(205, 140, 255)
                    2 -> Color.rgb(120, 190, 255)
                    else -> Color.rgb(130, 220, 140)
                }
                rayPaint.color = Color.argb((rp * 190f).roundToInt(), Color.red(rayColor), Color.green(rayColor), Color.blue(rayColor))
                val inner = artH * 0.20f
                val outer = artH * 0.46f * (0.6f + 0.4f * easeOutBack(rp))
                canvas.save()
                canvas.rotate(rp * 150f, cx, cy)
                for (i in 0 until 12) {
                    val a = Math.toRadians((i * 30).toDouble())
                    val dx = cos(a).toFloat()
                    val dy = sin(a).toFloat()
                    canvas.drawLine(cx + dx * inner, cy + dy * inner, cx + dx * outer, cy + dy * outer, rayPaint)
                }
                canvas.restore()
            }

            // Grupo (base + premio): entra desde arriba con rebote, la base
            // asienta con squash y el premio hace un pop.
            val b = bitmap
            if (b != null && b.width > 0 && b.height > 0) {
                val enter = easeOutBack(seg(p, 0f, 0.34f))
                val base = easeOutBack(seg(p, 0.15f, 0.40f))
                val prize = seg(p, 0.30f, 0.55f)
                val pop = 1f + 0.10f * sin((prize * Math.PI).toFloat())
                val scale = (0.78f + 0.22f * enter) * pop
                val squash = 0.55f + 0.45f * base
                val dy = (1f - enter) * -artH * 0.5f + (1f - squash) * artH * 0.12f
                val fit = min(w * 0.86f / b.width, artH * 0.86f / b.height)
                matrix.reset()
                matrix.postTranslate(-b.width / 2f, -b.height / 2f)
                matrix.postScale(fit * scale, fit * scale * squash)
                matrix.postTranslate(cx, cy + dy)
                bmpPaint.alpha = (enter.coerceIn(0f, 1f) * 255f).roundToInt()
                canvas.drawBitmap(b, matrix, bmpPaint)
            }

            // Estallido de estrellas alrededor del centro.
            val sp = seg(p, 0.52f, 0.84f)
            if (sp > 0f && sp < 1f) {
                val ease = easeOutBack(sp)
                val dist = artH * 0.42f * ease
                val size = 5f * density * (1f - sp * 0.45f)
                starPaint.color = Color.argb(((1f - sp) * 235f).roundToInt(), 255, 220, 120)
                for (i in 0 until 10) {
                    val a = Math.toRadians((i * 36 - 90).toDouble())
                    val sx = cx + cos(a).toFloat() * dist
                    val sy = cy + sin(a).toFloat() * dist
                    drawStar(canvas, sx, sy, size)
                }
            }

            // Etiqueta inferior con translate + fade.
            val lp = seg(p, 0.70f, 0.90f)
            if (lp > 0f) {
                val alpha = lp.coerceIn(0f, 1f)
                val offY = (1f - alpha) * labelH * 0.4f
                val top = artH + offY
                labelBgPaint.color = Color.argb((alpha * 215f).roundToInt(), 38, 30, 22)
                val radius = labelH * 0.42f
                canvas.drawRoundRect(
                    w * 0.06f,
                    top + labelH * 0.10f,
                    w * 0.94f,
                    top + labelH * 0.90f,
                    radius,
                    radius,
                    labelBgPaint
                )
                var ts = labelH * 0.50f
                textPaint.textSize = ts
                val maxW = w * 0.82f
                val tw = textPaint.measureText(labelText)
                if (tw > maxW && tw > 0f) {
                    ts *= maxW / tw
                    textPaint.textSize = ts
                }
                textPaint.alpha = (alpha * 255f).roundToInt()
                val fm = textPaint.fontMetrics
                val baseline = top + labelH / 2f - (fm.ascent + fm.descent) / 2f
                canvas.drawText(labelText, cx, baseline, textPaint)
            }
        }

        private fun drawStar(canvas: Canvas, cx: Float, cy: Float, r: Float) {
            starPath.reset()
            for (i in 0 until 8) {
                val rad = if (i % 2 == 0) r else r * 0.38f
                val a = Math.toRadians((i * 45).toDouble())
                val x = cx + cos(a).toFloat() * rad
                val y = cy + sin(a).toFloat() * rad
                if (i == 0) starPath.moveTo(x, y) else starPath.lineTo(x, y)
            }
            starPath.close()
            canvas.drawPath(starPath, starPaint)
        }
    }

    // EmoteBubbleView pinta bubble.png del BYO-EXE (o un óvalo si falta) y el
    // emote encima; la ventana se anima con traslación + fade en 1 s.
    private class EmoteBubbleView(context: Context) : View(context) {
        private var bubbleBitmap: Bitmap? = null
        private var emoteBitmap: Bitmap? = null
        private val density = resources.displayMetrics.density
        private val bmpPaint = Paint(Paint.FILTER_BITMAP_FLAG or Paint.ANTI_ALIAS_FLAG)
        private val fillPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.FILL
            color = Color.argb(235, 255, 248, 230)
        }
        private val strokePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.STROKE
            strokeWidth = 1.5f * density
            color = Color.rgb(214, 170, 110)
        }
        private val dst = RectF()

        init {
            setWillNotDraw(false)
        }

        fun setImages(bubble: Bitmap?, emote: Bitmap?) {
            bubbleBitmap = bubble
            emoteBitmap = emote
            invalidate()
        }

        override fun onDraw(canvas: Canvas) {
            val w = width.toFloat()
            val h = height.toFloat()
            if (w <= 0f || h <= 0f) return
            val bubble = bubbleBitmap
            if (bubble != null && bubble.width > 0 && bubble.height > 0) {
                dst.set(w * 0.04f, h * 0.28f, w * 0.96f, h * 0.90f)
                val fit = min(dst.width() / bubble.width, dst.height() / bubble.height)
                val bw = bubble.width * fit
                val bh = bubble.height * fit
                val left = dst.left + (dst.width() - bw) / 2f
                val top = dst.top + (dst.height() - bh) / 2f
                dst.set(left, top, left + bw, top + bh)
                canvas.drawBitmap(bubble, null, dst, bmpPaint)
            } else {
                dst.set(w * 0.06f, h * 0.30f, w * 0.94f, h * 0.88f)
                val radius = dst.height() / 2f
                canvas.drawRoundRect(dst, radius, radius, fillPaint)
                canvas.drawRoundRect(dst, radius, radius, strokePaint)
            }
            val emote = emoteBitmap
            if (emote != null && emote.width > 0 && emote.height > 0) {
                val side = w * 0.54f
                dst.set(
                    (w - side) / 2f,
                    h * 0.40f - side / 2f,
                    (w + side) / 2f,
                    h * 0.40f + side / 2f
                )
                canvas.drawBitmap(emote, null, dst, bmpPaint)
            }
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
        private const val CHEST_COUNTDOWN_MS = 1000L
        private const val PET_PAD_DP = 24
        private const val NOTIF_ID = 1
        private const val NOTIF_CHANNEL = "overlay"
        private const val CHEST_PRESS_MS = 480L
        private const val CHEST_PRESS_DELAY_MS = 180L
        private const val CHEST_POPUP_DP = 180
        private const val CHEST_POPUP_HOLD_MS = 1000L
        private const val EMOTE_SLOT_DP = 40
        private const val EMOTE_THUMB_DP = 64
        private const val EMOTE_OPEN_MS = 340
        private const val EMOTE_STAGGER_MS = 45
        private const val EMOTE_BUBBLE_DP = 92
        private const val EMOTE_BUBBLE_MS = 1000L
        private const val MAX_BITMAPS = 8
    }
}
