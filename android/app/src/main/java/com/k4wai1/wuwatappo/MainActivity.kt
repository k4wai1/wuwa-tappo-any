package com.k4wai1.wuwatappo

import android.app.Activity
import android.app.AlertDialog
import android.content.Context
import android.content.Intent
import android.content.SharedPreferences
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Typeface
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.provider.Settings
import android.view.LayoutInflater
import android.view.View
import android.widget.Button
import android.widget.CheckBox
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.RadioButton
import android.widget.RadioGroup
import android.widget.TextView
import android.widget.Toast
import com.k4wai1.wuwatappo.mobile.Mobile
import java.io.File
import java.util.Locale
import java.util.concurrent.Executors

class MainActivity : Activity() {
    private lateinit var settingsPrefs: SharedPreferences
    private lateinit var homeGreeting: TextView
    private lateinit var homeCounter: TextView
    private lateinit var homeAssetsState: TextView
    private lateinit var homeSetupHint: TextView
    private lateinit var homeOverlay: Button
    private lateinit var homeSetup: Button
    private lateinit var characterList: LinearLayout
    private lateinit var accessoryList: LinearLayout
    private lateinit var chestList: LinearLayout
    private lateinit var languageGroup: RadioGroup
    private lateinit var langSystem: RadioButton
    private lateinit var resolutionGroup: RadioGroup
    private lateinit var resNative: RadioButton
    private lateinit var resHalf: RadioButton
    private lateinit var fpsGroup: RadioGroup
    private lateinit var fpsAuto: RadioButton
    private lateinit var fps30: RadioButton
    private lateinit var fps60: RadioButton
    private lateinit var gpuCheck: CheckBox
    private lateinit var badgeCheck: CheckBox
    private lateinit var touchModeGroup: RadioGroup
    private lateinit var touchPet: RadioButton
    private lateinit var touchOutside: RadioButton
    private lateinit var touchAccessibility: RadioButton
    private lateinit var skipFontsCheck: CheckBox
    private lateinit var loginButton: Button
    private lateinit var logoutButton: Button
    private lateinit var pageHome: View
    private lateinit var pageCollection: View
    private lateinit var pageSettings: View
    private lateinit var tabHome: Button
    private lateinit var tabCollection: Button
    private lateinit var tabSettings: Button

    private val io = Executors.newSingleThreadExecutor()
    private val handler = Handler(Looper.getMainLooper())

    private var appFont: Typeface? = null
    private var suppressResolution = false
    private var suppressTouch = false
    private var suppressLanguage = false
    private var suppressFps = false
    private var resumed = false
    private var overlayRunning = false
    private var signedIn = false

    private data class ChestUi(
        val place: String,
        val label: TextView,
        val action: Button,
        val remainingMs: Long,
        val ready: Boolean,
        val missingClicks: Long
    )

    private val chestRows = ArrayList<ChestUi>()
    private var chestsFetchedElapsed = 0L

    private val chestTick = object : Runnable {
        override fun run() {
            renderChests()
            if (resumed && chestRows.isNotEmpty()) {
                handler.postDelayed(this, 1000L)
            }
        }
    }

    // El contador de Inicio llega por push desde Go (mismo evento que el
    // overlay): nunca hay desfase entre la burbuja y la pestaña Inicio.
    private val counterListener: (Long) -> Unit = { total ->
        homeCounter.text = total.toString()
    }

    @Volatile
    private var ready = false

    @Volatile
    private var pendingCallback: String? = null

    override fun attachBaseContext(newBase: Context) {
        super.attachBaseContext(LocalePrefs.wrap(newBase))
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)

        settingsPrefs = getSharedPreferences(SETTINGS_NAME, MODE_PRIVATE)
        homeGreeting = findViewById(R.id.homeGreeting)
        homeCounter = findViewById(R.id.homeCounter)
        homeAssetsState = findViewById(R.id.homeAssetsState)
        homeSetupHint = findViewById(R.id.homeSetupHint)
        homeOverlay = findViewById(R.id.homeOverlay)
        homeSetup = findViewById(R.id.homeSetup)
        characterList = findViewById(R.id.characterList)
        accessoryList = findViewById(R.id.accessoryList)
        chestList = findViewById(R.id.chestList)
        languageGroup = findViewById(R.id.languageGroup)
        langSystem = findViewById(R.id.langSystem)
        resolutionGroup = findViewById(R.id.resolutionGroup)
        resNative = findViewById(R.id.resNative)
        resHalf = findViewById(R.id.resHalf)
        fpsGroup = findViewById(R.id.fpsGroup)
        fpsAuto = findViewById(R.id.fpsAuto)
        fps30 = findViewById(R.id.fps30)
        fps60 = findViewById(R.id.fps60)
        gpuCheck = findViewById(R.id.gpuCheck)
        badgeCheck = findViewById(R.id.badgeCheck)
        touchModeGroup = findViewById(R.id.touchModeGroup)
        touchPet = findViewById(R.id.touchPet)
        touchOutside = findViewById(R.id.touchOutside)
        touchAccessibility = findViewById(R.id.touchAccessibility)
        skipFontsCheck = findViewById(R.id.skipFontsCheck)
        loginButton = findViewById(R.id.loginButton)
        logoutButton = findViewById(R.id.logoutButton)
        pageHome = findViewById(R.id.pageHome)
        pageCollection = findViewById(R.id.pageCollection)
        pageSettings = findViewById(R.id.pageSettings)
        tabHome = findViewById(R.id.tabHome)
        tabCollection = findViewById(R.id.tabCollection)
        tabSettings = findViewById(R.id.tabSettings)

        tabHome.setOnClickListener { showTab(TAB_HOME) }
        tabCollection.setOnClickListener { showTab(TAB_COLLECTION) }
        tabSettings.setOnClickListener { showTab(TAB_SETTINGS) }
        homeOverlay.setOnClickListener { toggleOverlay() }
        homeSetup.setOnClickListener { showTab(TAB_SETTINGS) }
        findViewById<Button>(R.id.importExe).setOnClickListener { pickExe() }
        findViewById<Button>(R.id.updateAssets).setOnClickListener { syncAssets() }
        loginButton.setOnClickListener { startLogin() }
        logoutButton.setOnClickListener { logout() }
        // Estado inicial hasta que Go responda: sin sesión conocida, se ofrece
        // iniciar sesión y se oculta cerrar sesión.
        loginButton.visibility = View.VISIBLE
        logoutButton.visibility = View.GONE

        setupSelectors()
        showTab(TAB_HOME)
        showSectionMessage(characterList, getString(R.string.collection_loading))
        showSectionMessage(accessoryList, getString(R.string.collection_loading))
        showSectionMessage(chestList, getString(R.string.collection_loading))

        val callback = intent?.data?.toString()
        if (!callback.isNullOrEmpty() && callback.startsWith(CALLBACK_SCHEME)) {
            pendingCallback = callback
        }

        io.execute {
            try {
                Mobile.`init`(filesDir.absolutePath, cacheDir.absolutePath)
                val tf = Fonts.find(filesDir, cacheDir)
                ready = true
                runOnUiThread {
                    appFont = tf
                    applyFontToView(findViewById(android.R.id.content))
                    syncSelectors()
                    refreshHome()
                    refreshGameplay()
                    pendingCallback?.let {
                        pendingCallback = null
                        completeLogin(it)
                    }
                }
            } catch (t: Throwable) {
                showError(getString(R.string.error_init, t.message ?: t.javaClass.simpleName))
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        val callback = intent.data?.toString() ?: return
        if (!callback.startsWith(CALLBACK_SCHEME)) return
        if (ready) {
            completeLogin(callback)
        } else {
            pendingCallback = callback
        }
    }

    override fun onResume() {
        super.onResume()
        resumed = true
        if (ready) {
            syncSelectors()
            refreshHome()
            refreshGameplay()
        }
        if (chestRows.isNotEmpty()) {
            handler.removeCallbacks(chestTick)
            handler.post(chestTick)
        }
        StateBridge.install()
        StateBridge.addCounterListener(counterListener)
    }

    override fun onPause() {
        resumed = false
        handler.removeCallbacks(chestTick)
        StateBridge.removeCounterListener(counterListener)
        super.onPause()
    }

    override fun onDestroy() {
        handler.removeCallbacksAndMessages(null)
        if (isFinishing) {
            io.shutdownNow()
        }
        super.onDestroy()
    }

    private fun showTab(tab: Int) {
        pageHome.visibility = if (tab == TAB_HOME) View.VISIBLE else View.GONE
        pageCollection.visibility = if (tab == TAB_COLLECTION) View.VISIBLE else View.GONE
        pageSettings.visibility = if (tab == TAB_SETTINGS) View.VISIBLE else View.GONE
        tabHome.isSelected = tab == TAB_HOME
        tabCollection.isSelected = tab == TAB_COLLECTION
        tabSettings.isSelected = tab == TAB_SETTINGS
    }

    private fun setupSelectors() {
        languageGroup.setOnCheckedChangeListener { _, checkedId ->
            if (suppressLanguage) return@setOnCheckedChangeListener
            val value = when (checkedId) {
                R.id.langSpanish -> LocalePrefs.SPANISH
                R.id.langEnglish -> LocalePrefs.ENGLISH
                else -> LocalePrefs.SYSTEM
            }
            LocalePrefs.save(this, value)
            // Aplicar el idioma equivale a recrear la Activity con el nuevo contexto.
            recreate()
        }
        resolutionGroup.setOnCheckedChangeListener { _, checkedId ->
            if (suppressResolution) return@setOnCheckedChangeListener
            setResolutionMode(if (checkedId == R.id.resHalf) "half" else "native")
        }
        fpsGroup.setOnCheckedChangeListener { _, checkedId ->
            if (suppressFps) return@setOnCheckedChangeListener
            val fps = when (checkedId) {
                R.id.fps60 -> 60
                R.id.fps30 -> 30
                else -> 0
            }
            saveRenderPrefs(fps, gpuCheck.isChecked)
        }
        gpuCheck.setOnCheckedChangeListener { _, checked ->
            if (suppressFps) return@setOnCheckedChangeListener
            val fps = when (fpsGroup.checkedRadioButtonId) {
                R.id.fps60 -> 60
                R.id.fps30 -> 30
                else -> 0
            }
            saveRenderPrefs(fps, checked)
        }
        badgeCheck.setOnCheckedChangeListener { _, checked ->
            if (suppressFps) return@setOnCheckedChangeListener
            if (!ready) return@setOnCheckedChangeListener
            io.execute {
                try {
                    Mobile.setBadgeVisible(checked)
                    bumpOverlayRefresh()
                } catch (_: Throwable) {
                    runOnUiThread { syncFpsSelection() }
                }
            }
        }
        touchModeGroup.setOnCheckedChangeListener { _, checkedId ->
            if (suppressTouch) return@setOnCheckedChangeListener
            val mode = when (checkedId) {
                R.id.touchOutside -> MODE_OUTSIDE
                R.id.touchAccessibility -> MODE_ACCESSIBILITY
                else -> MODE_PET
            }
            selectTouchMode(mode)
        }
        syncSelectors()
    }

    private fun syncSelectors() {
        val resMode = try {
            Mobile.getResolutionMode()
        } catch (_: Throwable) {
            "native"
        }
        suppressResolution = true
        if (resMode == "half") resHalf.isChecked = true else resNative.isChecked = true
        suppressResolution = false

        syncFpsSelection()
        syncTouchSelection()

        suppressLanguage = true
        when (LocalePrefs.stored(settingsPrefs)) {
            LocalePrefs.SPANISH -> languageGroup.check(R.id.langSpanish)
            LocalePrefs.ENGLISH -> languageGroup.check(R.id.langEnglish)
            else -> languageGroup.check(R.id.langSystem)
        }
        suppressLanguage = false
    }

    private fun syncTouchSelection() {
        val mode = settingsPrefs.getString(KEY_TOUCH_MODE, MODE_PET) ?: MODE_PET
        suppressTouch = true
        when (mode) {
            MODE_OUTSIDE -> touchOutside.isChecked = true
            MODE_ACCESSIBILITY -> touchAccessibility.isChecked = true
            else -> touchPet.isChecked = true
        }
        suppressTouch = false
    }

    private fun setResolutionMode(mode: String) {
        if (!ready) return
        io.execute {
            try {
                Mobile.setResolutionMode(mode)
                bumpOverlayRefresh()
                runOnUiThread { refreshHome() }
            } catch (t: Throwable) {
                runOnUiThread { syncSelectors() }
                showError(getString(R.string.error_resolution, t.message ?: t.javaClass.simpleName))
            }
        }
    }

    // syncFpsSelection refleja en los ajustes el límite y el modo GPU guardados.
    private fun syncFpsSelection() {
        val delay = try {
            Mobile.frameDelayMs()
        } catch (_: Throwable) {
            33L
        }
        val gpu = try {
            Mobile.gpuRenderEnabled()
        } catch (_: Throwable) {
            false
        }
        val badge = try {
            Mobile.badgeVisible()
        } catch (_: Throwable) {
            true
        }
        suppressFps = true
        when {
            delay <= 17L -> fpsGroup.check(R.id.fps60)
            delay <= 34L -> fpsGroup.check(R.id.fps30)
            else -> fpsGroup.check(R.id.fpsAuto)
        }
        gpuCheck.isChecked = gpu
        badgeCheck.isChecked = badge
        suppressFps = false
    }

    private fun saveRenderPrefs(fps: Int, gpu: Boolean) {
        if (!ready) return
        io.execute {
            try {
                // 0 = automático; FrameDelayMs decide el valor efectivo (30 FPS).
                Mobile.setRenderPrefs(fps.toLong(), gpu)
                bumpOverlayRefresh()
            } catch (t: Throwable) {
                runOnUiThread { syncFpsSelection() }
                showError(getString(R.string.error_generic, t.message ?: t.javaClass.simpleName))
            }
        }
    }

    private fun selectTouchMode(mode: String) {
        settingsPrefs.edit().putString(KEY_TOUCH_MODE, mode).apply()
        if (mode != MODE_ACCESSIBILITY) return
        if (TouchAccessibilityService.isConnected()) return
        toast(getString(R.string.settings_accessibility_off))
        try {
            startActivity(Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS))
        } catch (_: Throwable) {
        }
    }

    // refreshHome pinta sólo el contador monotónico y el estado corto: nada de
    // sync, cooldown, rutas ni detalles internos (eso vive en cmd/cli).
    private fun refreshHome() {
        if (!ready) return
        val assets = assetsPresent()
        homeAssetsState.text = if (assets) {
            getString(R.string.home_assets_ready)
        } else {
            getString(R.string.home_assets_missing)
        }
        refreshHomeCounters()
    }

    // refreshHomeCounters actualiza contador, saludo y botón de overlay sin
    // tocar el resto de la vista (se llama cada segundo mientras está visible).
    private fun refreshHomeCounters(after: (() -> Unit)? = null) {
        if (!ready) return
        io.execute {
            val st = try {
                Mobile.syncStatus()
            } catch (_: Throwable) {
                null
            }
            val signed = st?.getHasSession() == true || st?.getLoggedIn() == true
            val nick = st?.getNickname().orEmpty()
            val total = st?.getTotalClickCount() ?: 0L
            val live = st?.getLive() == true
            val canRun = signed && assetsPresent()
            runOnUiThread {
                signedIn = signed
                overlayRunning = live
                homeGreeting.text = if (nick.isNotEmpty()) {
                    getString(R.string.home_greeting, nick)
                } else {
                    getString(R.string.home_greeting_anon)
                }
                homeCounter.text = total.toString()
                homeOverlay.text = if (live) {
                    getString(R.string.home_overlay_stop)
                } else {
                    getString(R.string.home_overlay_start)
                }
                homeSetupHint.visibility = if (canRun) View.GONE else View.VISIBLE
                homeSetup.visibility = if (canRun) View.GONE else View.VISIBLE
                // Iniciar sesión sólo sin sesión; cerrar sesión sólo con ella.
                loginButton.visibility = if (signed) View.GONE else View.VISIBLE
                logoutButton.visibility = if (signed) View.VISIBLE else View.GONE
                after?.invoke()
            }
        }
    }

    private fun assetsPresent(): Boolean {
        return try {
            val dir = File(filesDir, "data/$APP_DIR/assets")
            dir.isDirectory && (dir.list()?.isNotEmpty() == true)
        } catch (_: Throwable) {
            false
        }
    }

    private fun toggleOverlay() {
        if (!ready) return
        if (overlayRunning) {
            stopOverlay()
            return
        }
        if (!Settings.canDrawOverlays(this)) {
            toast(getString(R.string.home_overlay_permission))
            startActivity(
                Intent(
                    Settings.ACTION_MANAGE_OVERLAY_PERMISSION,
                    Uri.parse("package:$packageName")
                )
            )
            return
        }
        // Android 13+: sin permiso de notificaciones el foreground service
        // del overlay no muestra su aviso; se pide aquí (no bloquea el flujo).
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS) !=
            android.content.pm.PackageManager.PERMISSION_GRANTED
        ) {
            requestPermissions(arrayOf(android.Manifest.permission.POST_NOTIFICATIONS), 1)
        }
        io.execute {
            try {
                Mobile.startLive()
                runOnUiThread {
                    startService(
                        Intent(this, OverlayService::class.java)
                            .setAction(OverlayService.ACTION_RELOAD_TOUCH_MODE)
                    )
                    toast(getString(R.string.status_overlay_started))
                    refreshHome()
                }
            } catch (t: Throwable) {
                showError(getString(R.string.error_live, t.message ?: t.javaClass.simpleName))
            }
        }
    }

    private fun stopOverlay() {
        stopService(Intent(this, OverlayService::class.java))
        if (!ready) return
        io.execute {
            try {
                Mobile.stopLive()
            } catch (_: Throwable) {
            }
            runOnUiThread { refreshHome() }
        }
    }

    private fun refreshGameplay() {
        if (!ready) return
        io.execute {
            val chars = runCatching { Mobile.listCharacters() }
            val accs = runCatching { Mobile.listAccessories() }
            val chestsRes = runCatching { Mobile.listChests() }
            runOnUiThread {
                populateAppearance(characterList, chars, true)
                populateAppearance(accessoryList, accs, false)
                populateChests(chestsRes)
            }
        }
    }

    private fun refreshAppearanceQuick() {
        if (!ready) return
        io.execute {
            val chars = runCatching { Mobile.listCharacters() }
            val accs = runCatching { Mobile.listAccessories() }
            runOnUiThread {
                updateAppearanceSelection(characterList, chars, true)
                updateAppearanceSelection(accessoryList, accs, false)
            }
        }
    }

    private val appearanceRows = HashMap<LinearLayout, HashMap<Long, AppearanceRowUi>>()

    private class AppearanceRowUi(
        val label: TextView,
        val action: Button
    )

    // previews cachea las miniaturas decodificadas por "tipo:id" para no repetir
    // la decodificación al repintar filas.
    private val previews = HashMap<String, Bitmap?>()

    private fun loadPreview(image: ImageView, row: AppearanceRow, kind: String) {
        val key = "$kind:${row.id}"
        val cached = previews[key]
        if (cached != null) {
            image.setImageBitmap(cached)
            return
        }
        image.setImageDrawable(null)
        io.execute {
            val bmp = try {
                val png = Mobile.thumbnail(kind, row.id, PREVIEW_PX)
                if (png.isEmpty()) {
                    null
                } else {
                    BitmapFactory.decodeByteArray(png, 0, png.size)
                }
            } catch (_: Throwable) {
                null
            }
            if (bmp == null) return@execute
            runOnUiThread {
                previews[key] = bmp
                image.setImageBitmap(bmp)
            }
        }
    }

    // rarityLabel traduce la rareza del bundle a texto legible (ES/EN).
    private fun rarityLabel(rarity: String): String = when (rarity.lowercase()) {
        "common" -> getString(R.string.rarity_common)
        "uncommon" -> getString(R.string.rarity_uncommon)
        "rare" -> getString(R.string.rarity_rare)
        "epic" -> getString(R.string.rarity_epic)
        else -> ""
    }

    // displayName resuelve el nombre legible con el diccionario/catálogo de Go
    // (la fuente real de la app original) y, si de verdad falta, un alias
    // limpio. Nunca se muestra el asset_name técnico (role_*.png).
    private fun displayName(row: AppearanceRow, isCharacter: Boolean): String {
        val kind = if (isCharacter) "character_skin" else "accessory"
        val resolved = try {
            Mobile.nameFor(kind, row.id)
        } catch (_: Throwable) {
            ""
        }
        if (resolved.isNotEmpty()) return resolved
        val alias = if (isCharacter) R.string.fallback_character else R.string.fallback_accessory
        return getString(alias, row.id)
    }

    private fun populateAppearance(
        container: LinearLayout,
        result: Result<String>,
        isCharacter: Boolean
    ) {
        container.removeAllViews()
        val rowsByID = HashMap<Long, AppearanceRowUi>()
        appearanceRows[container] = rowsByID
        val raw = result.getOrElse { t ->
            showSectionMessage(
                container,
                getString(R.string.collection_error, t.message ?: t.javaClass.simpleName)
            )
            return
        }
        val rows = try {
            parseAppearanceList(raw)
        } catch (t: Throwable) {
            showSectionMessage(
                container,
                getString(R.string.collection_error, t.message ?: t.javaClass.simpleName)
            )
            return
        }
        if (rows.isEmpty()) {
            showSectionMessage(container, getString(R.string.collection_empty))
            return
        }
        val inflater = LayoutInflater.from(this)
        for (row in rows) {
            val item = inflater.inflate(R.layout.item_equip, container, false)
            val preview = item.findViewById<ImageView>(R.id.itemPreview)
            val label = item.findViewById<TextView>(R.id.itemLabel)
            val action = item.findViewById<Button>(R.id.itemAction)
            loadPreview(preview, row, if (isCharacter) "character_skin" else "accessory")
            applyRowState(label, action, row, isCharacter)
            rowsByID[row.id] = AppearanceRowUi(label, action)
            applyFontToView(item)
            container.addView(item)
        }
    }

    private fun applyRowState(
        label: TextView,
        action: Button,
        row: AppearanceRow,
        isCharacter: Boolean
    ) {
        val state = when {
            row.locked -> getString(R.string.state_locked)
            row.selected -> getString(R.string.state_equipped)
            else -> getString(R.string.state_available)
        }
        label.text = buildString {
            append(displayName(row, isCharacter))
            val rarity = rarityLabel(row.rarity)
            if (rarity.isNotEmpty()) append(" · ").append(rarity)
            if (row.universal) append(" · ").append(getString(R.string.collection_universal))
            append(" · ").append(state)
            if (row.favorite) append(" ").append(getString(R.string.collection_favorite))
        }
        when {
            row.locked || row.id <= 0L -> {
                action.isEnabled = false
                action.text = getString(R.string.state_locked)
                action.setOnClickListener(null)
            }
            isCharacter -> {
                if (row.selected) {
                    action.isEnabled = false
                    action.text = getString(R.string.state_equipped)
                    action.setOnClickListener(null)
                } else {
                    action.isEnabled = true
                    action.text = getString(R.string.state_equip)
                    action.setOnClickListener { equipCharacter(row.id) }
                }
            }
            row.selected -> {
                action.isEnabled = true
                action.text = getString(R.string.state_unequip)
                action.setOnClickListener { unequipAccessory() }
            }
            else -> {
                action.isEnabled = true
                action.text = getString(R.string.state_equip)
                action.setOnClickListener { equipAccessory(row.id) }
            }
        }
    }

    private fun updateAppearanceSelection(
        container: LinearLayout,
        result: Result<String>,
        isCharacter: Boolean
    ) {
        val raw = result.getOrElse { return }
        val rows = try {
            parseAppearanceList(raw)
        } catch (_: Throwable) {
            return
        }
        val rowsByID = appearanceRows[container]
        if (rowsByID == null || rows.size != rowsByID.size) {
            populateAppearance(container, result, isCharacter)
            return
        }
        for (row in rows) {
            val ui = rowsByID[row.id] ?: run {
                populateAppearance(container, result, isCharacter)
                return
            }
            applyRowState(ui.label, ui.action, row, isCharacter)
        }
    }

    private fun equipCharacter(id: Long) {
        if (!ready) return
        io.execute {
            try {
                Mobile.equipCharacter(id)
                bumpOverlayRefresh()
                runOnUiThread { refreshAppearanceQuick() }
            } catch (t: Throwable) {
                showError(getString(R.string.error_equip, t.message ?: t.javaClass.simpleName))
            }
        }
    }

    private fun equipAccessory(id: Long) {
        if (!ready) return
        io.execute {
            try {
                Mobile.equipAccessory(id)
                bumpOverlayRefresh()
                runOnUiThread { refreshAppearanceQuick() }
            } catch (t: Throwable) {
                showError(getString(R.string.error_equip, t.message ?: t.javaClass.simpleName))
            }
        }
    }

    private fun unequipAccessory() {
        if (!ready) return
        io.execute {
            try {
                Mobile.unequipAccessory()
                bumpOverlayRefresh()
                runOnUiThread { refreshAppearanceQuick() }
            } catch (t: Throwable) {
                showError(getString(R.string.error_equip, t.message ?: t.javaClass.simpleName))
            }
        }
    }

    private fun populateChests(result: Result<String>) {
        chestList.removeAllViews()
        chestRows.clear()
        handler.removeCallbacks(chestTick)
        val raw = result.getOrElse { t ->
            showSectionMessage(
                chestList,
                getString(R.string.collection_error, t.message ?: t.javaClass.simpleName)
            )
            return
        }
        val view = try {
            parseChests(raw)
        } catch (t: Throwable) {
            showSectionMessage(
                chestList,
                getString(R.string.collection_error, t.message ?: t.javaClass.simpleName)
            )
            return
        }
        chestsFetchedElapsed = SystemClock.elapsedRealtime()
        val inflater = LayoutInflater.from(this)
        for (row in view.chests) {
            val item = inflater.inflate(R.layout.item_chest, chestList, false)
            val label = item.findViewById<TextView>(R.id.itemChestLabel)
            val action = item.findViewById<Button>(R.id.itemChestAction)
            val name = if (row.place == "right") {
                getString(R.string.chest_right)
            } else {
                getString(R.string.chest_left)
            }
            action.text = getString(R.string.chest_open)
            applyFontToView(item)
            action.setOnClickListener { confirmOpenChest(row.place, name) }
            chestRows.add(
                ChestUi(row.place, label, action, row.remainingMs, row.ready, row.missingClicks)
            )
            chestList.addView(item)
        }
        if (chestRows.isEmpty()) {
            showSectionMessage(chestList, getString(R.string.collection_empty))
            return
        }
        renderChests()
        if (resumed) {
            handler.postDelayed(chestTick, 1000L)
        }
    }

    private fun renderChests() {
        val elapsed = (SystemClock.elapsedRealtime() - chestsFetchedElapsed).coerceAtLeast(0L)
        for (row in chestRows) {
            val name = if (row.place == "right") {
                getString(R.string.chest_right)
            } else {
                getString(R.string.chest_left)
            }
            val remaining = (row.remainingMs - elapsed).coerceAtLeast(0L)
            val readyNow = if (row.remainingMs > 0L) remaining == 0L && row.ready else row.ready
            row.label.text = when {
                readyNow -> "$name: ${getString(R.string.chest_ready)}"
                remaining > 0L -> "$name: ${getString(R.string.chest_wait, formatRemaining(remaining))}"
                else -> "$name: ${getString(R.string.chest_missing, row.missingClicks)}"
            }
            row.action.isEnabled = readyNow
        }
    }

    private fun confirmOpenChest(place: String, name: String) {
        AlertDialog.Builder(this)
            .setTitle(R.string.chest_open_title)
            .setMessage(getString(R.string.chest_open_confirm, name))
            .setPositiveButton(R.string.chest_panel_open) { _, _ -> openChest(place) }
            .setNegativeButton(R.string.chest_panel_cancel, null)
            .show()
    }

    private fun openChest(place: String) {
        if (!ready) return
        io.execute {
            try {
                val raw = Mobile.openChest(place)
                val reward = parseReward(raw)
                bumpOverlayRefresh()
                runOnUiThread {
                    toast(
                        getString(
                            R.string.chest_reward,
                            reward.assetName,
                            reward.assetType,
                            reward.clickConsume
                        )
                    )
                    refreshGameplay()
                }
            } catch (t: Throwable) {
                showError(getString(R.string.chest_open_error, t.message ?: t.javaClass.simpleName))
            }
        }
    }

    private fun showSectionMessage(container: LinearLayout, msg: String) {
        container.removeAllViews()
        val tv = TextView(this)
        tv.text = msg
        tv.setTextColor(resources.getColor(R.color.brown_secondary))
        tv.textSize = 13f
        applyFontToView(tv)
        container.addView(tv)
    }

    private fun applyFontToView(view: View?) {
        Fonts.apply(view, appFont)
    }

    private fun bumpOverlayRefresh() {
        val seq = settingsPrefs.getLong(KEY_REFRESH_SEQ, 0L) + 1L
        settingsPrefs.edit().putLong(KEY_REFRESH_SEQ, seq).apply()
    }

    private fun startLogin() {
        if (!ready) return
        toast(getString(R.string.status_login_opening))
        io.execute {
            try {
                val url = Mobile.buildLoginURL(Locale.getDefault().language)
                runOnUiThread {
                    startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
                    toast(getString(R.string.status_login_browser))
                }
            } catch (t: Throwable) {
                showError(getString(R.string.error_login, t.message ?: t.javaClass.simpleName))
            }
        }
    }

    private fun completeLogin(callbackUrl: String) {
        if (!ready) {
            pendingCallback = callbackUrl
            return
        }
        io.execute {
            try {
                Mobile.completeWebLogin(callbackUrl)
                runOnUiThread {
                    toast(getString(R.string.status_login_done))
                    refreshHome()
                    refreshGameplay()
                }
            } catch (t: Throwable) {
                showError(getString(R.string.error_login, t.message ?: t.javaClass.simpleName))
            }
        }
    }

    private fun logout() {
        if (!ready) return
        io.execute {
            try {
                Mobile.logout()
            } catch (_: Throwable) {
            }
            runOnUiThread {
                overlayRunning = false
                stopService(Intent(this, OverlayService::class.java))
                refreshHome()
                refreshGameplay()
            }
        }
    }

    private fun syncAssets() {
        if (!ready) return
        toast(getString(R.string.status_syncing_assets))
        io.execute {
            try {
                val res = Mobile.syncActiveAssets()
                bumpOverlayRefresh()
                runOnUiThread {
                    toast(getString(R.string.status_assets_synced, res.getAssets(), res.getDownloaded()))
                    refreshHome()
                }
            } catch (t: Throwable) {
                showError(getString(R.string.error_assets, t.message ?: t.javaClass.simpleName))
            }
        }
    }

    @Suppress("DEPRECATION")
    private fun pickExe() {
        if (!ready) return
        val intent = Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
            addCategory(Intent.CATEGORY_OPENABLE)
            type = "*/*"
        }
        startActivityForResult(intent, REQUEST_PICK_EXE)
    }

    @Suppress("DEPRECATION")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode != REQUEST_PICK_EXE || resultCode != RESULT_OK) return
        val uri = data?.data ?: return
        extractExe(uri)
    }

    private fun extractExe(uri: Uri) {
        val skipFonts = skipFontsCheck.isChecked
        toast(getString(R.string.status_copying_installer))
        io.execute {
            val tmp = File(cacheDir, "byo-wuwa-tappo-setup.exe")
            try {
                val input = contentResolver.openInputStream(uri)
                    ?: throw IllegalStateException(getString(R.string.error_file_open))
                input.use { src ->
                    tmp.outputStream().use { dst -> src.copyTo(dst) }
                }
                runOnUiThread { toast(getString(R.string.status_extracting)) }
                val res = Mobile.extractExe(tmp.absolutePath, skipFonts)
                bumpOverlayRefresh()
                val msg = buildString {
                    append(getString(R.string.status_extract_done, res.getAssets()))
                    if (res.getSkippedFonts() > 0) {
                        append(getString(R.string.status_extract_skipped_fonts, res.getSkippedFonts()))
                    }
                    if (!res.getMatchesRecommended()) {
                        append(getString(R.string.status_extract_sha_warning))
                    }
                }
                tmp.delete()
                runOnUiThread {
                    toast(msg)
                    refreshHome()
                }
            } catch (t: Throwable) {
                tmp.delete()
                showError(getString(R.string.error_extract, t.message ?: t.javaClass.simpleName))
            }
        }
    }

    private fun showError(msg: String) {
        runOnUiThread {
            toast(msg)
        }
    }

    private fun toast(msg: String) {
        Toast.makeText(this, msg, Toast.LENGTH_LONG).show()
    }

    companion object {
        private const val REQUEST_PICK_EXE = 41
        private const val PREVIEW_PX = 96
        private const val SETTINGS_NAME = "settings"
        private const val KEY_TOUCH_MODE = "touch_mode"
        private const val KEY_REFRESH_SEQ = "refresh_seq"
        private const val MODE_PET = "pet"
        private const val MODE_OUTSIDE = "outside"
        private const val MODE_ACCESSIBILITY = "accessibility"
        private const val CALLBACK_SCHEME = "wuwa-buddy://"
        private const val APP_DIR = "wuwa-tappo-any"
        private const val TAB_HOME = 0
        private const val TAB_COLLECTION = 1
        private const val TAB_SETTINGS = 2
    }
}
