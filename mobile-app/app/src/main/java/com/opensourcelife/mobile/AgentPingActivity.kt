package com.opensourcelife.mobile

import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.WindowManager
import androidx.activity.enableEdgeToEdge
import androidx.appcompat.app.AppCompatActivity
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.isVisible
import com.opensourcelife.mobile.databinding.ActivityAgentPingBinding
import java.util.Locale

/**
 * Full-screen Material 3 Expressive incoming-call / loud-ping screen that wakes the lock screen
 * when an AI agent rings this Android device.
 */
class AgentPingActivity : AppCompatActivity() {
    private lateinit var ui: ActivityAgentPingBinding
    private val mainHandler = Handler(Looper.getMainLooper())
    private var activePingId: String = ""

    private val countdownTick = object : Runnable {
        override fun run() {
            updateCountdown()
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

        ViewCompat.setOnApplyWindowInsetsListener(ui.root) { view, insets ->
            val area = insets.getInsets(
                WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout(),
            )
            view.setPadding(area.left, area.top, area.right, area.bottom)
            WindowInsetsCompat.CONSUMED
        }

        ui.btnAcknowledge.setOnClickListener {
            val id = activePingId.ifEmpty { AgentPingController.currentPing()?.id.orEmpty() }
            AgentPingController.respond(this, id, DevicePing.STATUS_ACKNOWLEDGED)
            finish()
        }
        ui.btnDismiss.setOnClickListener {
            val id = activePingId.ifEmpty { AgentPingController.currentPing()?.id.orEmpty() }
            AgentPingController.respond(this, id, DevicePing.STATUS_DISMISSED)
            finish()
        }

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
    }

    override fun onStop() {
        AgentPingController.removeListener(pingListener)
        mainHandler.removeCallbacks(countdownTick)
        super.onStop()
    }

    private fun bindPing(ping: DevicePing) {
        activePingId = ping.id
        ui.textCaller.text = ping.caller.ifBlank { getString(R.string.app_name) }
        ui.textTitle.text = ping.title
        ui.textMessage.text = ping.message
        ui.textMessage.isVisible = ping.message.isNotBlank()
        ui.textModeBadge.text = if (ping.mode == DevicePing.MODE_PING) {
            getString(R.string.agent_ping_badge_ping)
        } else {
            getString(R.string.agent_ping_badge_call)
        }
        updateCountdown()
    }

    private fun updateCountdown() {
        val remainingMs = maxOf(0L, AgentPingController.stopDeadlineMs() - System.currentTimeMillis())
        val secs = ((remainingMs + 999L) / 1_000L).toInt()
        val mins = secs / 60
        val rem = secs % 60
        ui.textCountdown.text = getString(
            R.string.agent_ping_ringing_countdown,
            String.format(Locale.US, "%d:%02d", mins, rem),
        )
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
