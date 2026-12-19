package com.k4wai1.wuwatappo

import android.app.Activity
import android.content.Intent
import android.net.Uri
import android.os.Bundle
import android.provider.Settings
import android.widget.Button
import android.widget.CheckBox
import android.widget.TextView
import android.widget.Toast
import com.k4wai1.wuwatappo.mobile.Mobile
import java.io.File
import java.util.Locale
import java.util.concurrent.Executors

class MainActivity : Activity() {
    private lateinit var statusText: TextView
    private lateinit var skipFontsCheck: CheckBox

    private val io = Executors.newSingleThreadExecutor()

    @Volatile
    private var ready = false

    @Volatile
    private var pendingCallback: String? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)

        statusText = findViewById(R.id.statusText)
        skipFontsCheck = findViewById(R.id.skipFontsCheck)

        findViewById<Button>(R.id.loginButton).setOnClickListener { startLogin() }
        findViewById<Button>(R.id.syncButton).setOnClickListener { syncAssets() }
        findViewById<Button>(R.id.pickExeButton).setOnClickListener { pickExe() }
        findViewById<Button>(R.id.startOverlayButton).setOnClickListener { startOverlay() }
        findViewById<Button>(R.id.stopOverlayButton).setOnClickListener { stopOverlay() }

        val callback = intent?.data?.toString()
        if (!callback.isNullOrEmpty() && callback.startsWith("wuwa-buddy://")) {
            pendingCallback = callback
        }

        io.execute {
            try {
                Mobile.`init`(filesDir.absolutePath, cacheDir.absolutePath)
                ready = true
                runOnUiThread {
                    refreshStatus()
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
        refreshStatus()
    }

    override fun onDestroy() {
        if (isFinishing) {
            io.shutdownNow()
        }
        super.onDestroy()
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
                    startService(Intent(this, OverlayService::class.java))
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
                    append("\nEscala: ").append(st.getScaleFactor())
                    append(" · assets: ").append(st.getAssetsDir())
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
    }
}
