package com.opensourcelife.mobile

import android.content.Intent
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.widget.Toast
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AlertDialog
import androidx.appcompat.app.AppCompatActivity
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import com.opensourcelife.mobile.databinding.ActivityLauncherSettingsBinding
import java.util.concurrent.Executors

/** Minimal launcher settings: home apps, default home role, server connection, archive, and Android settings. */
class LauncherSettingsActivity : AppCompatActivity() {
    private val io = Executors.newSingleThreadExecutor()
    private val mainHandler = Handler(Looper.getMainLooper())

    private lateinit var ui: ActivityLauncherSettingsBinding
    private lateinit var config: ServerConfig
    private lateinit var repo: LauncherRepository
    private var dialog: AlertDialog? = null

    private val roleLauncher = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        refreshSummary()
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        config = ServerConfig(this)
        repo = LauncherRepository(this)
        ui = ActivityLauncherSettingsBinding.inflate(layoutInflater)
        setContentView(ui.root)

        ViewCompat.setOnApplyWindowInsetsListener(ui.root) { view, insets ->
            val area = insets.getInsets(
                WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout(),
            )
            view.setPadding(area.left, area.top, area.right, area.bottom)
            WindowInsetsCompat.CONSUMED
        }
        bindReadableColumns(ui.settingsRoot, maxWidthDp = 640, ui.settingsHeader, ui.settingsBody)

        ui.btnBack.setOnClickListener { finish() }
        ui.rowChooseApps.setOnClickListener {
            startActivity(
                Intent(this, AppSearchActivity::class.java)
                    .putExtra(AppSearchActivity.EXTRA_CHOOSING, true),
            )
        }
        ui.rowDefaultHome.setOnClickListener {
            runCatching { roleLauncher.launch(repo.createChooseHomeIntent()) }
                .onFailure { Toast.makeText(this, R.string.launcher_action_failed, Toast.LENGTH_SHORT).show() }
        }
        ui.rowConnection.setOnClickListener { openConnection() }
        ui.rowOpenArchive.setOnClickListener {
            startActivity(
                Intent(this, MainActivity::class.java)
                    .addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP),
            )
        }
        ui.rowAndroidSettings.setOnClickListener {
            runCatching { startActivity(Intent(Settings.ACTION_SETTINGS)) }
                .onFailure { Toast.makeText(this, R.string.launcher_action_failed, Toast.LENGTH_SHORT).show() }
        }
        refreshSummary()
    }

    override fun onResume() {
        super.onResume()
        refreshSummary()
    }

    override fun onDestroy() {
        dialog?.dismiss()
        io.shutdownNow()
        super.onDestroy()
    }

    private fun refreshSummary() {
        val isHome = repo.isDefaultHome()
        ui.textDefaultHome.setText(
            if (isHome) R.string.launcher_change_home else R.string.launcher_use_as_home,
        )
        val host = config.server.removePrefix("https://").removePrefix("http://")
        ui.textConnectionSub.text = when {
            config.useLocalNode && LocalNodeManager.isAvailable(this) -> getString(R.string.launcher_local_node_sub)
            config.paired -> getString(R.string.launcher_connected_sub, host)
            else -> getString(R.string.launcher_not_connected_sub)
        }
    }

    private fun openConnection() {
        if (config.useLocalNode && LocalNodeManager.isAvailable(this)) {
            dialog = showLocalNodeDialog(
                openMeshSettings = {
                    startActivity(
                        Intent(this, MainActivity::class.java)
                            .addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP)
                            .putExtra(TimerNotificationService.EXTRA_OPEN_PATH, "/?view=settings"),
                    )
                },
                useRemoteServer = { openRemoteConnection() },
            ).also { shown ->
                shown.setOnDismissListener { if (dialog === shown) dialog = null }
            }
            return
        }
        openRemoteConnection()
    }

    private fun openRemoteConnection() {
        dialog = showConnectionDialog(
            config = config,
            useLocalNode = if (LocalNodeManager.isAvailable(this)) {
                {
                    config.enableLocalNodeMode()
                    io.execute {
                        runCatching { LocalNodeManager.ensureRunning(this) }
                        mainHandler.post {
                            if (isFinishing || isDestroyed) return@post
                            TimerNotificationService.sync(this)
                            StopwatchWidgetProvider.requestRefresh(this)
                            HypothesisWidgetProvider.requestRefresh(this)
                            refreshSummary()
                        }
                    }
                }
            } else null,
            connect = { origin, token ->
                val prevOrigin = config.server
                val generation = config.generation
                io.execute {
                    val res = runCatching {
                        ServerClient(origin, token).sessionCookies()
                        config.setTokenIfUnchanged(prevOrigin, generation, token, origin)
                    }
                    mainHandler.post {
                        if (isFinishing || isDestroyed) return@post
                        res.onSuccess {
                            TimerNotificationService.sync(this)
                            StopwatchWidgetProvider.requestRefresh(this)
                            HypothesisWidgetProvider.requestRefresh(this)
                            refreshSummary()
                        }.onFailure {
                            Toast.makeText(this, R.string.session_error, Toast.LENGTH_SHORT).show()
                        }
                    }
                }
            },
            browse = { origin ->
                TimerNotificationService.stop(this)
                io.execute {
                    config.clearToken(origin)
                    WidgetStateStore(this).apply {
                        clearTimer()
                        clearHypothesis()
                    }
                    mainHandler.post {
                        if (isFinishing || isDestroyed) return@post
                        LiveSyncBus.publishTimer(TimerState())
                        LiveSyncBus.publishHypothesis(null)
                        StopwatchWidgetProvider.updateAll(this, TimerState(), paired = false)
                        HypothesisWidgetProvider.requestRefresh(this)
                        refreshSummary()
                    }
                }
            },
        ).also { shown ->
            shown.setOnDismissListener { if (dialog === shown) dialog = null }
        }
    }
}
