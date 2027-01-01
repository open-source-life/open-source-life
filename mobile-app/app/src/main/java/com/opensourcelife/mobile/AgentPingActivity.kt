package com.opensourcelife.mobile

import android.animation.ObjectAnimator
import android.animation.ValueAnimator
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.util.TypedValue
import android.view.View
import android.view.WindowManager
import android.widget.LinearLayout
import androidx.activity.enableEdgeToEdge
import androidx.appcompat.app.AppCompatActivity
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import com.google.android.material.button.MaterialButton
import com.opensourcelife.mobile.databinding.ActivityAgentPingBinding
import java.util.Locale

/**
 * Minimal Material 3 Expressive incoming-call screen that wakes the lock screen,
 * shows only the agent's quote/question, and presents tappable answer options.
 */
class AgentPingActivity : AppCompatActivity() {
    private lateinit var ui: ActivityAgentPingBinding
    private val mainHandler = Handler(Looper.getMainLooper())
    private var activePingId: String = ""
    private var activeCaller: String = ""
    private var renderedOptions: List<String> = emptyList()
    private var dotPulse: ObjectAnimator? = null

    private val countdownTick = object : Runnable {
        override fun run() {
            updateMeta()
            mainHandler.postDelayed(this, 500L)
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
        mainHandler.removeCallbacks(countdownTick)
        mainHandler.post(countdownTick)
        startDotPulse()
    }

    override fun onStop() {
        stopDotPulse()
        AgentPingController.removeListener(pingListener)
        mainHandler.removeCallbacks(countdownTick)
        super.onStop()
    }

    private fun startDotPulse() {
        stopDotPulse()
        dotPulse = ObjectAnimator.ofFloat(ui.liveDot, View.ALPHA, 1f, 0.3f).apply {
            duration = 1_200L
            repeatMode = ValueAnimator.REVERSE
            repeatCount = ValueAnimator.INFINITE
            start()
        }
    }

    private fun stopDotPulse() {
        dotPulse?.cancel()
        dotPulse = null
        ui.liveDot.alpha = 1f
    }

    private fun bindPing(ping: DevicePing) {
        activePingId = ping.id
        activeCaller = ping.caller.ifBlank { getString(R.string.app_name) }

        val quote = ping.displayPrompt().ifBlank { getString(R.string.agent_ping_default_body) }
        val textSizeSp = when {
            quote.length <= 75 -> 28f
            quote.length <= 150 -> 24f
            else -> 20f
        }
        ui.textQuote.setTextSize(TypedValue.COMPLEX_UNIT_SP, textSizeSp)
        ui.textQuote.text = quote

        val options = ping.resolvedOptions()
        if (options != renderedOptions) {
            renderedOptions = options
            renderOptions(options)
        }
        updateMeta()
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
                val id = activePingId.ifEmpty { AgentPingController.currentPing()?.id.orEmpty() }
                AgentPingController.respond(
                    context = this,
                    pingId = id,
                    status = DevicePing.STATUS_ACKNOWLEDGED,
                    selectedOption = option,
                )
                finish()
            }
            ui.optionsContainer.addView(button)
        }
    }

    private fun updateMeta() {
        val remainingMs = maxOf(0L, AgentPingController.stopDeadlineMs() - System.currentTimeMillis())
        val secs = ((remainingMs + 999L) / 1_000L).toInt()
        val mins = secs / 60
        val rem = secs % 60
        val timer = String.format(Locale.US, "%d:%02d", mins, rem)
        ui.textMeta.text = getString(R.string.agent_ping_meta, activeCaller, timer)
    }

    companion object {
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
