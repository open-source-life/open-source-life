package com.opensourcelife.mobile

import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.WindowManager
import android.widget.LinearLayout
import androidx.activity.enableEdgeToEdge
import androidx.appcompat.app.AppCompatActivity
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import com.google.android.material.button.MaterialButton
import com.opensourcelife.mobile.databinding.ActivityAgentPingBinding

/**
 * Minimal Material 3 Expressive incoming-call screen that wakes the lock screen,
 * shows the agent's message with an animated wavy progress indicator, and presents
 * tappable answer options.
 */
class AgentPingActivity : AppCompatActivity() {
    private lateinit var ui: ActivityAgentPingBinding
    private val mainHandler = Handler(Looper.getMainLooper())
    private var activePingId: String = ""
    private var activeActionPath: String = ""
    private var renderedOptions: List<String> = emptyList()

    private val progressTick = object : Runnable {
        override fun run() {
            updateProgress(animated = true)
            mainHandler.postDelayed(this, PROGRESS_TICK_MS)
        }
    }

    private val pingListener: (DevicePing?) -> Unit = { ping ->
        if (ping == null) {
            finish()
        } else {
            bindPing(ping)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O_MR1) {
            setShowWhenLocked(true)
            setTurnScreenOn(true)
        } else {
            @Suppress("DEPRECATION")
            window.addFlags(
                WindowManager.LayoutParams.FLAG_SHOW_WHEN_LOCKED or
                    WindowManager.LayoutParams.FLAG_TURN_SCREEN_ON,
            )
        }
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        enableEdgeToEdge()

        ui = ActivityAgentPingBinding.inflate(layoutInflater)
        setContentView(ui.root)

        ViewCompat.setOnApplyWindowInsetsListener(ui.scrollRoot) { view, insets ->
            val area = insets.getInsets(
                WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout(),
            )
            view.setPadding(area.left, area.top, area.right, area.bottom)
            WindowInsetsCompat.CONSUMED
        }

        bindReadableColumns(ui.viewport, maxWidthDp = 480, ui.contentColumn)

        val current = AgentPingController.currentPing()
        if (current == null) {
            finish()
            return
        }
        bindPing(current)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        val current = AgentPingController.currentPing()
        if (current == null) {
            finish()
            return
        }
        bindPing(current)
    }

    override fun onStart() {
        super.onStart()
        AgentPingController.addListener(pingListener)
        updateProgress(animated = false)
        mainHandler.removeCallbacks(progressTick)
        mainHandler.postDelayed(progressTick, PROGRESS_TICK_MS)
    }

    override fun onStop() {
        AgentPingController.removeListener(pingListener)
        mainHandler.removeCallbacks(progressTick)
        super.onStop()
    }

    private fun bindPing(ping: DevicePing) {
        activePingId = ping.id
        activeActionPath = ping.safeActionPath().orEmpty()
        ui.textCaller.text = ping.caller.ifBlank { getString(R.string.app_name) }

        val prompt = ping.displayPrompt().ifBlank { getString(R.string.agent_ping_default_body) }
        val textAppearance = when {
            prompt.length <= 80 -> com.google.android.material.R.style.TextAppearance_Material3_HeadlineMedium_Emphasized
            prompt.length <= 160 -> com.google.android.material.R.style.TextAppearance_Material3_HeadlineSmall_Emphasized
            else -> com.google.android.material.R.style.TextAppearance_Material3_TitleLarge
        }
        ui.textPrompt.setTextAppearance(textAppearance)
        ui.textPrompt.text = prompt

        val options = ping.resolvedOptions()
        if (options != renderedOptions) {
            renderedOptions = options
            renderOptions(options)
        }
        updateProgress(animated = false)
    }

    private fun renderOptions(options: List<String>) {
        ui.optionsContainer.removeAllViews()
        val gapPx = dpToPx(10)
        options.forEachIndexed { index, option ->
            val layoutRes = if (index == 0) {
                R.layout.button_agent_ping_primary
            } else {
                R.layout.button_agent_ping_tonal
            }
            val button = layoutInflater.inflate(layoutRes, ui.optionsContainer, false) as MaterialButton
            button.text = option
            val lp = button.layoutParams as LinearLayout.LayoutParams
            lp.topMargin = if (index == 0) 0 else gapPx
            button.layoutParams = lp
            button.setOnClickListener {
                val current = AgentPingController.currentPing()
                val id = activePingId.ifEmpty { current?.id.orEmpty() }
                val actionPath = if (index == 0) activeActionPath.ifEmpty { current?.safeActionPath().orEmpty() } else ""
                AgentPingController.respond(
                    context = this,
                    pingId = id,
                    status = DevicePing.STATUS_ACKNOWLEDGED,
                    selectedOption = option,
                )
                if (actionPath.isNotEmpty()) {
                    startActivity(MainActivity.createStandaloneIntent(this, actionPath))
                }
                finish()
            }
            ui.optionsContainer.addView(button)
        }
    }

    private fun updateProgress(animated: Boolean) {
        val totalMs = AgentPingController.activeDurationMs()
        if (totalMs <= 0L) {
            ui.progressRemaining.setProgressCompat(0, animated)
            return
        }
        val remainingMs = (AgentPingController.stopDeadlineMs() - System.currentTimeMillis()).coerceIn(0L, totalMs)
        val progress = ((remainingMs * PROGRESS_MAX) / totalMs).toInt().coerceIn(0, PROGRESS_MAX)
        ui.progressRemaining.setProgressCompat(progress, animated)
    }

    companion object {
        private const val PROGRESS_MAX = 1_000
        private const val PROGRESS_TICK_MS = 100L

        fun createIntent(context: Context, pingId: String): Intent =
            Intent(context, AgentPingActivity::class.java).apply {
                addFlags(
                    Intent.FLAG_ACTIVITY_NEW_TASK or
                        Intent.FLAG_ACTIVITY_SINGLE_TOP or
                        Intent.FLAG_ACTIVITY_CLEAR_TOP,
                )
                putExtra(AgentPingController.EXTRA_PING_ID, pingId)
            }
    }
}
