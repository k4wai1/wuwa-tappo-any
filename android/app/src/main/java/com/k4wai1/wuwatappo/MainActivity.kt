package com.k4wai1.wuwatappo

import android.app.Activity
import android.app.AlertDialog
import android.content.Intent
import android.content.SharedPreferences
import android.graphics.Typeface
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.provider.Settings
import android.view.LayoutInflater
import android.widget.Button
import android.widget.CheckBox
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
    private lateinit var statusText: TextView
    private lateinit var skipFontsCheck: CheckBox
    private lateinit var characterList: LinearLayout
    private lateinit var accessoryList: LinearLayout
    private lateinit var chestList: LinearLayout
    private lateinit var resolutionGroup: RadioGroup
    private lateinit var resNative: RadioButton
    private lateinit var resHalf: RadioButton
    private lateinit var touchModeGroup: RadioGroup
    private lateinit var touchPet: RadioButton
    private lateinit var touchOutside: RadioButton
    private lateinit var touchAccessibility: RadioButton

    private val io = Executors.newSingleThreadExecutor()
    private val handler = Handler(Looper.getMainLooper())
    private lateinit var settingsPrefs: SharedPreferences

    private var appFont: Typeface? = null
    private var suppressResolution = false
    private var suppressTouch = false
    private var resumed = false

    private data class ChestUi(
        val place: String,
        val label: TextView,
        val action: Button,
        val remainingMs: Long,
        val ready: Boolean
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

    @Volatile
    private var ready = false

    @Volatile
    private var pendingCallback: String? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)

        settingsPrefs = getSharedPreferences(SETTINGS_NAME, MODE_PRIVATE)
        statusText = findViewById(R.id.statusText)
        skipFontsCheck = findViewById(R.id.skipFontsCheck)
        characterList = findViewById(R.id.characterList)
        accessoryList = findViewById(R.id.accessoryList)
        chestList = findViewById(R.id.chestList)

        resolutionGroup = findViewById(R.id.resolutionGroup)
        resNative = findViewById(R.id.resNative)
        resHalf = findViewById(R.id.resHalf)
        touchModeGroup = findViewById(R.id.touchModeGroup)
        touchPet = findViewById(R.id.touchPet)
        touchOutside = findViewById(R.id.touchOutside)
        touchAccessibility = findViewById(R.id.touchAccessibility)

        findViewById<Button>(R.id.loginButton).setOnClickListener { startLogin() }
        findViewById<Button>(R.id.syncButton).setOnClickListener { syncAssets() }
        findViewById<Button>(R.id.pickExeButton).setOnClickListener { pickExe() }
        findViewById<Button>(R.id.startOverlayButton).setOnClickListener { startOverlay() }
        findViewById<Button>(R.id.stopOverlayButton).setOnClickListener { stopOverlay() }
        findViewById<Button>(R.id.refreshGameplayButton).setOnClickListener { refreshGameplay() }

        setupSelectors()
        showSectionMessage(characterList, getString(R.string.gameplay_loading))
        showSectionMessage(accessoryList, getString(R.string.gameplay_loading))
        showSectionMessage(chestList, getString(R.string.gameplay_loading))

        val callback = intent?.data?.toString()
        if (!callback.isNullOrEmpty() && callback.startsWith("wuwa-buddy://")) {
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
                    refreshStatus()
                    refreshGameplay()
                    pendingCallback?.let {
                        pendingCallback = null
                        completeLogin(it)
                    }
                }
            } catch (t: Throwable) {
                showError("Inicializando app", t)
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        val callback = intent.data?.toString() ?: return
        if (!callback.startsWith("wuwa-buddy://")) return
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
            refreshStatus()
        }
        if (chestRows.isNotEmpty()) {
            handler.removeCallbacks(chestTick)
            handler.post(chestTick)
        }
    }

    override fun onPause() {
        resumed = false
        handler.removeCallbacks(chestTick)
        super.onPause()
    }

    override fun onDestroy() {
        handler.removeCallbacksAndMessages(null)
        if (isFinishing) {
            io.shutdownNow()
        }
        super.onDestroy()
    }

    private fun setupSelectors() {
        resolutionGroup.setOnCheckedChangeListener { _, checkedId ->
            if (suppressResolution) return@setOnCheckedChangeListener
            val mode = if (checkedId == R.id.resHalf) "half" else "native"
            setResolutionMode(mode)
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
        syncTouchSelection()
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
        syncTouchSelection()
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
                runOnUiThread {
                    toast(
                        getString(
                            if (mode == "half") R.string.resolution_half else R.string.resolution_native
                        )
                    )
                    refreshStatus()
                }
            } catch (t: Throwable) {
                runOnUiThread { syncSelectors() }
                showError("Resolución", t)
            }
        }
    }

    private fun selectTouchMode(mode: String) {
        settingsPrefs.edit().putString(KEY_TOUCH_MODE, mode).apply()
        if (mode != MODE_ACCESSIBILITY) return
        // Sin root: el modo global depende de que el usuario active el servicio
        // de accesibilidad en los ajustes del sistema.
        if (TouchAccessibilityService.isConnected()) return
        toast(getString(R.string.accessibility_off))
        try {
            startActivity(Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS))
        } catch (_: Throwable) {
        }
    }

    private fun refreshGameplay() {
        if (!ready) return
        showSectionMessage(characterList, getString(R.string.gameplay_loading))
        showSectionMessage(accessoryList, getString(R.string.gameplay_loading))
        showSectionMessage(chestList, getString(R.string.gameplay_loading))
        io.execute {
            val chars = runCatching { Mobile.listCharacters() }
            val accs = runCatching { Mobile.listAccessories() }
            val chestsRes = runCatching { Mobile.listChests() }
            runOnUiThread {
                populateAppearance(characterList, chars, true)
                populateAppearance(accessoryList, accs, false)
                populateChests(chestsRes)
                refreshStatus()
            }
        }
    }

    // refreshAppearanceQuick repinta sólo personajes/accesorios reutilizando la
    // bolsa y el catálogo en memoria de Go (sin recargar cofres ni mostrar el
    // placeholder): equipar un personaje no debe dejar la UI en "Cargando".
    private fun refreshAppearanceQuick() {
        if (!ready) return
        io.execute {
            val chars = runCatching { Mobile.listCharacters() }
            val accs = runCatching { Mobile.listAccessories() }
            runOnUiThread {
                updateAppearanceSelection(characterList, chars, true)
                updateAppearanceSelection(accessoryList, accs, false)
                refreshStatus()
            }
        }
    }

    private val appearanceRows = HashMap<LinearLayout, HashMap<Long, AppearanceRowUi>>()

    private class AppearanceRowUi(
        val label: TextView,
        val action: Button
    )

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
                getString(R.string.gameplay_load_error, t.message ?: t.javaClass.simpleName)
            )
            return
        }
        val rows = try {
            parseAppearanceList(raw)
        } catch (t: Throwable) {
            showSectionMessage(
                container,
                getString(R.string.gameplay_load_error, t.message ?: t.javaClass.simpleName)
            )
            return
        }
        if (rows.isEmpty()) {
            showSectionMessage(container, getString(R.string.gameplay_empty))
            return
        }
        val inflater = LayoutInflater.from(this)
        for (row in rows) {
            val item = inflater.inflate(R.layout.item_equip, container, false)
            val label = item.findViewById<TextView>(R.id.itemLabel)
            val action = item.findViewById<Button>(R.id.itemAction)
            applyRowState(label, action, row, isCharacter)
            rowsByID[row.id] = AppearanceRowUi(label, action)
            applyFontToView(item)
            container.addView(item)
        }
    }

    // applyRowState sólo actualiza texto/estado y listener de una fila: equipar
    // no debe re-inflar cientos de vistas en el hilo de UI.
    private fun applyRowState(
        label: TextView,
        action: Button,
        row: AppearanceRow,
        isCharacter: Boolean
    ) {
        val status = when {
            row.locked -> getString(R.string.locked_action)
            row.selected -> getString(R.string.equipped_action)
            else -> getString(R.string.unlocked_action)
        }
        label.text = buildString {
            append(row.name.ifEmpty { "#${row.id}" })
            if (row.rarity.isNotEmpty()) append(" · ").append(row.rarity)
            if (row.universal) append(" · universal")
            append(" · ").append(status)
            if (row.favorite) append(" · ★")
        }
        when {
            row.locked || row.id <= 0L -> {
                action.isEnabled = false
                action.text = getString(R.string.locked_action)
                action.setOnClickListener(null)
            }
            isCharacter -> {
                if (row.selected) {
                    action.isEnabled = false
                    action.text = getString(R.string.equipped_action)
                    action.setOnClickListener(null)
                } else {
                    action.isEnabled = true
                    action.text = getString(R.string.equip_action)
                    action.setOnClickListener { equipCharacter(row.id) }
                }
            }
            row.selected -> {
                action.isEnabled = true
                action.text = getString(R.string.unequip_action)
                action.setOnClickListener { unequipAccessory() }
            }
            else -> {
                action.isEnabled = true
                action.text = getString(R.string.equip_action)
                action.setOnClickListener { equipAccessory(row.id) }
            }
        }
    }

    // updateAppearanceSelection repinta sólo las filas cuyo estado cambió
    // (la equipada antes y la equipada ahora) reutilizando las vistas.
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
        statusText.text = getString(R.string.equipping_status)
        io.execute {
            try {
                Mobile.equipCharacter(id)
                bumpOverlayRefresh()
                runOnUiThread {
                    toast(getString(R.string.equip_character_ok))
                    refreshAppearanceQuick()
                }
            } catch (t: Throwable) {
                runOnUiThread {
                    toast(getString(R.string.equip_error, t.message ?: t.javaClass.simpleName))
                    refreshStatus()
                }
            }
        }
    }

    private fun equipAccessory(id: Long) {
        if (!ready) return
        statusText.text = getString(R.string.equipping_status)
        io.execute {
            try {
                Mobile.equipAccessory(id)
                bumpOverlayRefresh()
                runOnUiThread {
                    toast(getString(R.string.equip_accessory_ok))
                    refreshAppearanceQuick()
                }
            } catch (t: Throwable) {
                runOnUiThread {
                    toast(getString(R.string.equip_error, t.message ?: t.javaClass.simpleName))
                    refreshStatus()
                }
            }
        }
    }

    private fun unequipAccessory() {
        if (!ready) return
        statusText.text = getString(R.string.equipping_status)
        io.execute {
            try {
                Mobile.unequipAccessory()
                bumpOverlayRefresh()
                runOnUiThread {
                    toast(getString(R.string.unequip_accessory_ok))
                    refreshAppearanceQuick()
                }
            } catch (t: Throwable) {
                runOnUiThread {
                    toast(getString(R.string.equip_error, t.message ?: t.javaClass.simpleName))
                    refreshStatus()
                }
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
                getString(R.string.gameplay_load_error, t.message ?: t.javaClass.simpleName)
            )
            return
        }
        val view = try {
            parseChests(raw)
        } catch (t: Throwable) {
            showSectionMessage(
                chestList,
                getString(R.string.gameplay_load_error, t.message ?: t.javaClass.simpleName)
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
            action.text = getString(R.string.chest_open_action)
            applyFontToView(item)
            action.setOnClickListener { confirmOpenChest(row.place, name) }
            chestRows.add(ChestUi(row.place, label, action, row.remainingMs, row.ready))
            chestList.addView(item)
        }
        if (chestRows.isEmpty()) {
            showSectionMessage(chestList, getString(R.string.gameplay_empty))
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
            val readyNow = if (row.remainingMs > 0L) remaining == 0L else row.ready
            row.label.text = if (readyNow) {
                "$name: ${getString(R.string.chest_ready)}"
            } else {
                "$name: ${getString(R.string.chest_cooldown, formatRemaining(remaining))}"
            }
            row.action.isEnabled = readyNow
        }
    }

    private fun confirmOpenChest(place: String, name: String) {
        AlertDialog.Builder(this)
            .setTitle(R.string.chest_open_title)
            .setMessage(getString(R.string.chest_open_confirm, name))
            .setPositiveButton(R.string.chest_open_ok) { _, _ -> openChest(place) }
            .setNegativeButton(R.string.chest_open_cancel, null)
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
                runOnUiThread {
                    toast(
                        getString(
                            R.string.chest_open_error,
                            t.message ?: t.javaClass.simpleName
                        )
                    )
                    refreshStatus()
                }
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

    private fun applyFontToView(view: android.view.View?) {
        Fonts.apply(view, appFont)
    }

    private fun bumpOverlayRefresh() {
        val seq = settingsPrefs.getLong(KEY_REFRESH_SEQ, 0L) + 1L
        settingsPrefs.edit().putLong(KEY_REFRESH_SEQ, seq).apply()
    }

    private fun startLogin() {
        if (!ready) return
        statusText.text = "Abriendo login de Kuro…"
        io.execute {
            try {
                val url = Mobile.buildLoginURL(Locale.getDefault().language)
                runOnUiThread {
                    startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
                    statusText.text = "Completa el login en el navegador; al volver se guardará la sesión."
                }
            } catch (t: Throwable) {
                showError("Login", t)
            }
        }
    }

    private fun completeLogin(callbackUrl: String) {
        if (!ready) {
            pendingCallback = callbackUrl
            return
        }
        statusText.text = "Completando login…"
        io.execute {
            try {
                Mobile.completeWebLogin(callbackUrl)
                runOnUiThread {
                    toast("Sesión iniciada")
                    refreshStatus()
                    refreshGameplay()
                }
            } catch (t: Throwable) {
                showError("Login", t)
            }
        }
    }

    private fun syncAssets() {
        if (!ready) return
        statusText.text = "Sincronizando assets del pet…"
        io.execute {
            try {
                val res = Mobile.syncActiveAssets()
                bumpOverlayRefresh()
                runOnUiThread {
                    toast(
                        "Assets: ${res.getAssets()} · descargados ${res.getDownloaded()} " +
                            "· caché ${res.getCached()} · base ${res.getBase()}"
                    )
                    refreshStatus()
                }
            } catch (t: Throwable) {
                showError("Assets", t)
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
        statusText.text = "Copiando instalador…"
        io.execute {
            val tmp = File(cacheDir, "byo-wuwa-tappo-setup.exe")
            try {
                val input = contentResolver.openInputStream(uri)
                    ?: throw IllegalStateException("No se pudo abrir el archivo")
                input.use { src ->
                    tmp.outputStream().use { dst -> src.copyTo(dst) }
                }
                runOnUiThread {
                    statusText.text = "Extrayendo assets del instalador (puede tardar)…"
                }
                val res = Mobile.extractExe(tmp.absolutePath, skipFonts)
                bumpOverlayRefresh()
                val msg = buildString {
                    append("Extraídos ${res.getAssets()} assets (${res.getTotalBytes()} bytes)")
                    if (res.getSkippedFonts() > 0) {
                        append(" · ${res.getSkippedFonts()} fuentes omitidas")
                    }
                    if (!res.getMatchesRecommended()) {
                        append(" · AVISO: SHA-256 distinto al recomendado (posible incompatibilidad)")
                    }
                    if (res.getWarning().orEmpty().isNotEmpty()) {
                        append("\n").append(res.getWarning())
                    }
                }
                tmp.delete()
                runOnUiThread {
                    toast(msg)
                    refreshStatus()
                }
            } catch (t: Throwable) {
                tmp.delete()
                showError("Extracción", t)
            }
        }
    }

    private fun startOverlay() {
        if (!ready) return
        if (!Settings.canDrawOverlays(this)) {
            toast(getString(R.string.overlay_permission))
            startActivity(
                Intent(
                    Settings.ACTION_MANAGE_OVERLAY_PERMISSION,
                    Uri.parse("package:$packageName")
                )
            )
            return
        }
        statusText.text = "Iniciando overlay…"
        io.execute {
            try {
                Mobile.startLive()
                runOnUiThread {
                    startService(
                        Intent(this, OverlayService::class.java)
                            .setAction(OverlayService.ACTION_RELOAD_TOUCH_MODE)
                    )
                    toast("Overlay activado")
                    refreshStatus()
                }
            } catch (t: Throwable) {
                showError("Live", t)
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
            runOnUiThread { refreshStatus() }
        }
    }

    private fun refreshStatus() {
        if (!ready) return
        io.execute {
            val text = try {
                val st = Mobile.syncStatus()
                buildString {
                    append("Sesión: ")
                    if (st.getLoggedIn()) {
                        append(st.getNickname().orEmpty().ifEmpty { "conectada" })
                    } else if (st.getHasSession()) {
                        append("guardada")
                    } else {
                        append("sin iniciar")
                    }
                    append("\nContador local: ").append(st.getLocalTotal())
                    append(" · servidor: ").append(st.getServerTotal())
                    append(" · pendientes: ").append(st.getPending())
                    append("\nLive: ").append(if (st.getLive()) "activo" else "detenido")
                    append(" · sprite: ").append(st.getSpriteSource())
                    append(" (").append(st.getSurfaceWidth()).append("x")
                        .append(st.getSurfaceHeight()).append(")")
                    append("\nEscala: ").append(formatScale(st.getScaleFactor()))
                    append(" · resolución: ").append(
                        if (st.getResolutionMode() == "half") {
                            getString(R.string.resolution_half)
                        } else {
                            getString(R.string.resolution_native)
                        }
                    )
                    append("\nCooldown sync: ").append(formatRemaining(st.getCooldownRemainingMs()))
                    append("\nassets: ").append(st.getAssetsDir())
                    if (st.getLastError().orEmpty().isNotEmpty()) {
                        append("\nÚltimo error: ").append(st.getLastError())
                    }
                }
            } catch (t: Throwable) {
                "Error de estado: ${t.message}"
            }
            runOnUiThread { statusText.text = text }
        }
    }

    private fun showError(context: String, t: Throwable) {
        val msg = "$context: ${t.message ?: t.javaClass.simpleName}"
        runOnUiThread {
            statusText.text = msg
            toast(msg)
        }
    }

    private fun toast(msg: String) {
        Toast.makeText(this, msg, Toast.LENGTH_LONG).show()
    }

    companion object {
        private const val REQUEST_PICK_EXE = 41
        private const val SETTINGS_NAME = "settings"
        private const val KEY_TOUCH_MODE = "touch_mode"
        private const val KEY_REFRESH_SEQ = "refresh_seq"
        private const val MODE_PET = "pet"
        private const val MODE_OUTSIDE = "outside"
        private const val MODE_ACCESSIBILITY = "accessibility"
    }
}
