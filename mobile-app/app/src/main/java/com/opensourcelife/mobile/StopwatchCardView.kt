package com.opensourcelife.mobile

import android.animation.ObjectAnimator
import android.animation.ValueAnimator
import android.content.Context
import android.content.res.ColorStateList
import android.os.Handler
import android.os.Looper
import android.text.TextUtils
import android.util.AttributeSet
import android.view.HapticFeedbackConstants
import android.view.LayoutInflater
import android.view.View
import android.widget.LinearLayout
import androidx.core.view.isVisible
import com.google.android.material.button.MaterialButton
import com.google.android.material.card.MaterialCardView
import com.opensourcelife.mobile.databinding.ViewStopwatchCardBinding

/**
 * Minimal Material 3 Expressive realtime stopwatch card matching the web TimerBar:
 * live clock, active task label (tap to edit), circular Play/Stop icon button,
 * and quick-launch recent activity pills.
 */
class StopwatchCardView @JvmOverloads constructor(
    context: Context,
    attrs: AttributeSet? = null,
    defStyleAttr: Int = com.google.android.material.R.attr.materialCardViewFilledStyle,
) : MaterialCardView(context, attrs, defStyleAttr) {

    interface Listener {
        fun onStart(title: String, project: String, projectColor: String, startEpochMs: Long?)
        fun onStop(endEpochMs: Long?)
        fun onManage()
        fun onConnect()
    }

    private val ui: ViewStopwatchCardBinding
    private val mainHandler = Handler(Looper.getMainLooper())
    private var dotPulseAnimator: ObjectAnimator? = null
    private var state: TimerState = TimerState()
    private var paired: Boolean = false
    private var active: Boolean = true
    private var lastChipsSignature: String = ""
    var listener: Listener? = null

    private val clockTicker = object : Runnable {
        override fun run() {
            if (!isAttachedToWindow || !active) return
            updateClockText()
            if (state.running != null) {
                mainHandler.postDelayed(this, 1000L)
            }
        }
    }

    init {
        cardElevation = 0f
        strokeWidth = 0
        radius = 28f * resources.displayMetrics.density
        setCardBackgroundColor(context.getColor(R.color.container))
        ui = ViewStopwatchCardBinding.inflate(LayoutInflater.from(context), this)

        ui.stopwatchBody.setOnClickListener {
            if (!paired) listener?.onConnect() else listener?.onManage()
        }
        ui.btnStopwatchPrimary.setOnClickListener {
            when {
                !paired -> listener?.onConnect()
                state.running != null -> listener?.onStop(null)
                else -> listener?.onStart("", "", "", null)
            }
        }
        ui.btnStopwatchPrimary.setOnLongClickListener { view ->
            if (!paired) return@setOnLongClickListener false
            view.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS)
            val running = state.running
            if (running != null) {
                TimerTimeControl.showStopOffsetMenu(context, view, running) { endMs ->
                    listener?.onStop(endMs)
                }
            } else {
                val lastEndMs = TimerTimeControl.lastEntryEndMs(state, maxEndMs = System.currentTimeMillis())
                TimerTimeControl.showStartOffsetMenu(context, view, lastEndMs) { startMs ->
                    listener?.onStart("", "", "", startMs)
                }
            }
            true
        }
    }

    fun setActive(isActive: Boolean) {
        active = isActive
        if (!isActive) {
            stopClockTicker()
            stopDotPulse()
        } else {
            render()
        }
    }

    fun bind(nextState: TimerState, isPaired: Boolean) {
        state = nextState
        paired = isPaired
        render()
    }

    override fun onAttachedToWindow() {
        super.onAttachedToWindow()
        if (active) render()
    }

    override fun onDetachedFromWindow() {
        stopClockTicker()
        stopDotPulse()
        super.onDetachedFromWindow()
    }

    private fun render() {
        if (!paired) {
            stopClockTicker()
            applySurface(running = false)
            ui.stopwatchDot.isVisible = false
            ui.stopwatchClock.setText(R.string.widget_stopwatch_zero)
            ui.stopwatchLabel.setText(R.string.widget_stopwatch_connect_hint)
            ui.stopwatchLabel.isVisible = true
            ui.btnStopwatchPrimary.setIconResource(R.drawable.ic_launcher_play)
            ui.btnStopwatchPrimary.contentDescription = context.getString(R.string.connect_owner)
            ui.stopwatchRecentsScroll.isVisible = false
            lastChipsSignature = ""
            return
        }

        val running = state.running
        if (running != null) {
            applySurface(running = true)
            ui.stopwatchDot.isVisible = true
            val label = running.displayLabel
            ui.stopwatchLabel.text =
                if (label.isNotBlank()) label else context.getString(R.string.launcher_stopwatch_untitled_hint)
            ui.stopwatchLabel.isVisible = true
            ui.btnStopwatchPrimary.setIconResource(R.drawable.ic_launcher_stop)
            ui.btnStopwatchPrimary.contentDescription = context.getString(R.string.timer_stop)
            startClockTicker()
        } else {
            stopClockTicker()
            applySurface(running = false)
            ui.stopwatchDot.isVisible = false
            ui.stopwatchClock.setText(R.string.widget_stopwatch_zero)
            ui.stopwatchLabel.isVisible = false
            ui.btnStopwatchPrimary.setIconResource(R.drawable.ic_launcher_play)
            ui.btnStopwatchPrimary.contentDescription = context.getString(R.string.timer_start)
        }

        renderRecentChips(isRunning = running != null)
        updateClockText()
    }

    private fun renderRecentChips(isRunning: Boolean) {
        val activities = TimerTimeControl.quickLaunchActivities(state, limit = 5)
        ui.stopwatchRecentsScroll.isVisible = activities.isNotEmpty()
        if (activities.isEmpty()) {
            lastChipsSignature = ""
            ui.stopwatchRecentsRow.removeAllViews()
            return
        }
        val sig = "$isRunning|" + activities.joinToString(";") { "${it.id}:${it.title}:${it.project}:${it.projectColor}" }
        if (sig == lastChipsSignature) return
        lastChipsSignature = sig

        ui.stopwatchRecentsRow.removeAllViews()
        val density = resources.displayMetrics.density
        val chipH = (34 * density).toInt()
        val chipGap = (6 * density).toInt()
        val chipPadH = (12 * density).toInt()
        val chipMaxW = (156 * density).toInt()
        val chipBg = ColorStateList.valueOf(context.getColor(if (isRunning) R.color.surface else R.color.container_high))
        val chipFg = context.getColor(R.color.on_surface)

        for ((index, entry) in activities.withIndex()) {
            val chipLabel = TimerTimeControl.chipLabel(entry)
            val btn = MaterialButton(context, null, com.google.android.material.R.attr.materialButtonTonalStyle).apply {
                text = chipLabel
                textSize = 12.5f
                isAllCaps = false
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
                maxWidth = chipMaxW
                minWidth = 0
                minimumWidth = 0
                minHeight = chipH
                minimumHeight = chipH
                insetTop = 0
                insetBottom = 0
                cornerRadius = (17 * density).toInt()
                setPadding(chipPadH, 0, chipPadH, 0)
                backgroundTintList = chipBg
                setTextColor(chipFg)
                val dot = TimerTimeControl.makeColorDotDrawable(context, entry.projectColor)
                if (dot != null) {
                    icon = dot
                    iconTint = null
                    iconGravity = MaterialButton.ICON_GRAVITY_TEXT_START
                    iconSize = (8 * density).toInt()
                    iconPadding = (6 * density).toInt()
                }
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.WRAP_CONTENT,
                    chipH,
                ).apply {
                    if (index > 0) marginStart = chipGap
                }
                setOnClickListener {
                    listener?.onStart(entry.title, entry.project, entry.projectColor, null)
                }
                setOnLongClickListener { v ->
                    v.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS)
                    val lastEndMs = TimerTimeControl.lastEntryEndMs(
                        state = state,
                        excludeId = state.running?.id,
                        maxEndMs = System.currentTimeMillis(),
                    )
                    TimerTimeControl.showStartOffsetMenu(context, v, lastEndMs) { startMs ->
                        listener?.onStart(entry.title, entry.project, entry.projectColor, startMs)
                    }
                    true
                }
            }
            ui.stopwatchRecentsRow.addView(btn)
        }
    }

    private fun applySurface(running: Boolean) {
        val density = resources.displayMetrics.density
        strokeWidth = 0
        if (running) {
            setCardBackgroundColor(context.getColor(R.color.primary_container))
            radius = 30f * density
            if (active && isAttachedToWindow) startDotPulse()
            val onContainer = context.getColor(R.color.on_primary_container)
            ui.stopwatchClock.setTextColor(onContainer)
            ui.stopwatchLabel.setTextColor(onContainer)
            val onError = context.getColor(R.color.on_error)
            ui.btnStopwatchPrimary.backgroundTintList = ColorStateList.valueOf(context.getColor(R.color.error))
            ui.btnStopwatchPrimary.iconTint = ColorStateList.valueOf(onError)
        } else {
            setCardBackgroundColor(context.getColor(R.color.container))
            radius = 28f * density
            stopDotPulse()
            ui.stopwatchClock.setTextColor(context.getColor(R.color.on_surface))
            ui.stopwatchLabel.setTextColor(context.getColor(R.color.on_surface_variant))
            val onPrimary = context.getColor(R.color.on_primary)
            ui.btnStopwatchPrimary.backgroundTintList = ColorStateList.valueOf(context.getColor(R.color.primary))
            ui.btnStopwatchPrimary.iconTint = ColorStateList.valueOf(onPrimary)
        }
    }

    private fun updateClockText() {
        val running = state.running ?: return
        val elapsedMs = maxOf(0L, System.currentTimeMillis() - running.startEpochMs)
        ui.stopwatchClock.text = TimerSyncClient.formatElapsedClock(elapsedMs)
    }

    private fun startClockTicker() {
        mainHandler.removeCallbacks(clockTicker)
        if (active && isAttachedToWindow) {
            mainHandler.post(clockTicker)
        }
    }

    private fun stopClockTicker() {
        mainHandler.removeCallbacks(clockTicker)
    }

    private fun startDotPulse() {
        if (dotPulseAnimator?.isRunning == true) return
        dotPulseAnimator = ObjectAnimator.ofFloat(ui.stopwatchDot, View.ALPHA, 1f, 0.35f).apply {
            duration = 900L
            repeatMode = ValueAnimator.REVERSE
            repeatCount = ValueAnimator.INFINITE
            start()
        }
    }

    private fun stopDotPulse() {
        dotPulseAnimator?.cancel()
        dotPulseAnimator = null
        ui.stopwatchDot.alpha = 1f
    }
}
