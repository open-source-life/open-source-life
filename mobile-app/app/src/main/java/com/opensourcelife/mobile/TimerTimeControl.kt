package com.opensourcelife.mobile

import android.content.Context
import android.content.res.ColorStateList
import android.graphics.Color
import android.graphics.drawable.GradientDrawable
import android.text.TextUtils
import android.view.Gravity
import android.view.HapticFeedbackConstants
import android.view.KeyEvent
import android.view.LayoutInflater
import android.view.View
import android.view.WindowManager
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputMethodManager
import android.widget.LinearLayout
import android.widget.PopupMenu
import android.widget.TextView
import androidx.appcompat.app.AlertDialog
import androidx.core.view.isVisible
import androidx.core.widget.doAfterTextChanged
import com.google.android.material.button.MaterialButton
import com.google.android.material.card.MaterialCardView
import com.google.android.material.dialog.MaterialAlertDialogBuilder
import com.google.android.material.shape.ShapeAppearanceModel
import com.opensourcelife.mobile.databinding.DialogStopwatchManageBinding
import java.time.Instant
import java.time.LocalTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter

/**
 * Shared, DRY timer time-math, hold-offset menus, and manage/edit dialog helpers
 * used across the universal StopwatchCardView, LauncherActivity, and widgets.
 */
object TimerTimeControl {
    val TIME_OFFSETS_MIN = intArrayOf(2, 5, 10, 15, 30, 60)

    const val MENU_ID_NOW = 0
    const val MENU_ID_LAST_END = -1

    private val clockFormatter = DateTimeFormatter.ofPattern("HH:mm")

    fun formatOffsetLabel(minutes: Int): String =
        if (minutes >= 60 && minutes % 60 == 0) "-${minutes / 60}h" else "-${minutes}m"

    fun formatTimeOfDay(epochMs: Long, zone: ZoneId = ZoneId.systemDefault()): String =
        clockFormatter.withZone(zone).format(Instant.ofEpochMilli(epochMs))

    /** Short chip label for a timer entry (prefers title, falls back to project). */
    fun chipLabel(entry: TimerEntry): String = when {
        entry.title.isNotBlank() -> entry.title
        entry.project.isNotBlank() -> entry.project
        else -> ""
    }

    private fun entrySignature(entry: TimerEntry): String =
        "${entry.title.trim().lowercase()}|${entry.project.trim().lowercase()}"

    /** Returns up to [limit] unique recent activities, excluding the currently running activity if identical. */
    fun quickLaunchActivities(state: TimerState, limit: Int = 5): List<TimerEntry> {
        val activeSig = state.running
            ?.takeIf { it.title.isNotBlank() || it.project.isNotBlank() }
            ?.let(::entrySignature)
        val source = buildList {
            addAll(state.recentEntries)
            state.latest?.let { add(it) }
        }
        val seen = LinkedHashSet<String>()
        val out = ArrayList<TimerEntry>(limit)
        for (entry in source) {
            if (entry.title.isBlank() && entry.project.isBlank()) continue
            val sig = entrySignature(entry)
            if (sig == activeSig || !seen.add(sig)) continue
            out.add(entry)
            if (out.size >= limit) break
        }
        return out
    }

    /**
     * Finds the most recent completed entry's end timestamp.
     * Supports both snapping a running/new timer to the last completed entry end and
     * snapping a finished entry's start time to the entry that preceded it.
     */
    fun lastEntryEndMs(
        state: TimerState,
        excludeId: String? = null,
        beforeStartMs: Long? = null,
        maxEndMs: Long? = null,
    ): Long? {
        var best: Long? = null
        val candidates = buildList {
            state.latest?.let { add(it) }
            addAll(state.recentEntries)
        }
        for (entry in candidates) {
            val endMs = entry.endEpochMs ?: continue
            if (excludeId != null && entry.id == excludeId) continue
            if (maxEndMs != null && endMs > maxEndMs) continue
            if (beforeStartMs != null && entry.startEpochMs >= beforeStartMs) continue
            if (best == null || endMs > best) {
                best = endMs
            }
        }
        return best
    }

    /**
     * Parses a user-entered clock time ("14:25") or negative offset ("-5m", "-1h", "15m")
     * anchored to [referenceDayMs], bounded by [maxMs] (and optional [minMs]).
     */
    fun parseClockOrOffset(
        raw: String,
        referenceDayMs: Long,
        nowMs: Long,
        maxMs: Long = nowMs,
        minMs: Long? = null,
        zone: ZoneId = ZoneId.systemDefault(),
    ): Long? {
        val text = raw.trim().lowercase()
        if (text.isEmpty()) return null

        val resolved: Long = when {
            text.startsWith("-") || text.startsWith("−") -> {
                val durMs = parseDurationMs(text.substring(1)) ?: return null
                nowMs - durMs
            }
            text.contains(":") -> {
                val parts = text.split(":")
                if (parts.size !in 2..3) return null
                val hh = parts[0].toIntOrNull() ?: return null
                val mm = parts[1].toIntOrNull() ?: return null
                val ss = if (parts.size == 3) parts[2].toIntOrNull() ?: return null else 0
                if (hh !in 0..23 || mm !in 0..59 || ss !in 0..59) return null
                val refDate = Instant.ofEpochMilli(referenceDayMs).atZone(zone).toLocalDate()
                val sameDay = refDate.atTime(LocalTime.of(hh, mm, ss)).atZone(zone).toInstant().toEpochMilli()
                if (sameDay <= maxMs) {
                    sameDay
                } else {
                    val prevDay = refDate.minusDays(1).atTime(LocalTime.of(hh, mm, ss)).atZone(zone).toInstant().toEpochMilli()
                    val floor = minMs ?: (maxMs - 6 * 3_600_000L)
                    if (prevDay in floor..maxMs) prevDay else return null
                }
            }
            else -> {
                val durMs = parseDurationMs(text) ?: return null
                nowMs - durMs
            }
        }
        if (resolved > maxMs) return null
        if (minMs != null && resolved < minMs) return null
        return resolved
    }

    private fun parseDurationMs(raw: String): Long? {
        val text = raw.trim()
        if (text.isEmpty()) return null
        text.toDoubleOrNull()?.let { mins ->
            return if (mins >= 0) Math.round(mins * 60_000.0) else null
        }
        val regex = Regex("""(\d+(?:\.\d+)?)\s*(h|hr|hrs|m|min|mins|s|sec|secs)\b""")
        var totalMs = 0.0
        var matched = false
        var remainder = text
        for (m in regex.findAll(text)) {
            matched = true
            val v = m.groupValues[1].toDoubleOrNull() ?: return null
            totalMs += when {
                m.groupValues[2].startsWith("h") -> v * 3_600_000.0
                m.groupValues[2].startsWith("m") -> v * 60_000.0
                else -> v * 1_000.0
            }
            remainder = remainder.replaceFirst(m.value, "")
        }
        return if (matched && remainder.isBlank()) Math.round(totalMs) else null
    }

    fun showStartOffsetMenu(
        context: Context,
        anchor: View,
        lastEndMs: Long?,
        nowMs: Long = System.currentTimeMillis(),
        onSelect: (startEpochMs: Long?) -> Unit,
    ): PopupMenu {
        val menu = PopupMenu(context, anchor, Gravity.START)
        menu.menu.add(0, MENU_ID_NOW, 0, context.getString(R.string.timer_start_now_at, formatTimeOfDay(nowMs)))
        var order = 1
        if (lastEndMs != null && lastEndMs < nowMs) {
            menu.menu.add(
                0,
                MENU_ID_LAST_END,
                order++,
                context.getString(R.string.timer_last_end_at, formatTimeOfDay(lastEndMs)),
            )
        }
        for (mins in TIME_OFFSETS_MIN) {
            val startMs = nowMs - mins * 60_000L
            menu.menu.add(
                0,
                mins,
                order++,
                context.getString(R.string.timer_finish_offset_at, formatOffsetLabel(mins), formatTimeOfDay(startMs)),
            )
        }
        menu.setOnMenuItemClickListener { item ->
            when (item.itemId) {
                MENU_ID_NOW -> onSelect(null)
                MENU_ID_LAST_END -> if (lastEndMs != null) onSelect(lastEndMs)
                else -> onSelect(System.currentTimeMillis() - item.itemId * 60_000L)
            }
            true
        }
        menu.show()
        return menu
    }

    fun showStopOffsetMenu(
        context: Context,
        anchor: View,
        running: TimerEntry,
        nowMs: Long = System.currentTimeMillis(),
        onSelect: (endEpochMs: Long?) -> Unit,
    ): PopupMenu {
        val menu = PopupMenu(context, anchor, Gravity.END)
        menu.menu.add(0, MENU_ID_NOW, 0, context.getString(R.string.timer_finish_now_at, formatTimeOfDay(nowMs)))
        TIME_OFFSETS_MIN.forEachIndexed { index, mins ->
            val endMs = nowMs - mins * 60_000L
            val valid = endMs > running.startEpochMs
            val offsetLabel = formatOffsetLabel(mins)
            val title = if (valid) {
                context.getString(R.string.timer_finish_offset_at, offsetLabel, formatTimeOfDay(endMs))
            } else {
                offsetLabel
            }
            menu.menu.add(0, mins, index + 1, title).isEnabled = valid
        }
        menu.setOnMenuItemClickListener { item ->
            if (item.itemId == MENU_ID_NOW) {
                onSelect(null)
            } else {
                val endMs = System.currentTimeMillis() - item.itemId * 60_000L
                if (endMs > running.startEpochMs) onSelect(endMs)
            }
            true
        }
        menu.show()
        return menu
    }

    fun makeColorDotDrawable(context: Context, hexColor: String): GradientDrawable? {
        val clean = hexColor.trim()
        if (clean.length != 7 || !clean.startsWith("#")) return null
        val parsed = runCatching { Color.parseColor(clean) }.getOrNull() ?: return null
        val sizePx = (8 * context.resources.displayMetrics.density).toInt().coerceAtLeast(6)
        return GradientDrawable().apply {
            shape = GradientDrawable.OVAL
            setColor(parsed)
            setSize(sizePx, sizePx)
        }
    }

    interface ManageDialogCallbacks {
        fun onStartTimer(title: String, project: String, projectColor: String, startEpochMs: Long?)
        fun onUpdateTimer(
            entry: TimerEntry,
            title: String,
            project: String,
            projectColor: String?,
            startEpochMs: Long,
            endEpochMs: Long?,
        )
        fun onDiscardTimer(entry: TimerEntry)
        fun onOpenTracker()
    }

    /**
     * Universal Material 3 Expressive dialog to start a new timer, edit the running timer,
     * or edit a finished timer — with quick start-time offsets and one-tap "Last end".
     */
    fun showManageDialog(
        context: Context,
        state: TimerState,
        editingEntry: TimerEntry? = state.running,
        callbacks: ManageDialogCallbacks,
    ): AlertDialog {
        val builder = MaterialAlertDialogBuilder(context)
        val form = DialogStopwatchManageBinding.inflate(LayoutInflater.from(builder.context))
        val nowMs = System.currentTimeMillis()
        val isEditing = editingEntry != null
        val isFinishedEdit = editingEntry != null && !editingEntry.isRunning
        val lastEndMs = lastEntryEndMs(
            state = state,
            excludeId = editingEntry?.id,
            beforeStartMs = if (isFinishedEdit) editingEntry?.startEpochMs else null,
            maxEndMs = editingEntry?.endEpochMs ?: nowMs,
        )

        var exactStartMs: Long? = editingEntry?.startEpochMs
        var exactEndMs: Long? = editingEntry?.endEpochMs

        if (editingEntry != null) {
            form.timerTitleInput.setText(editingEntry.title)
            form.timerTitleInput.setSelection(editingEntry.title.length)
            form.timerProjectInput.setText(editingEntry.project)
            form.timerStartInput.setText(formatTimeOfDay(editingEntry.startEpochMs))
            form.timerSheetSubmit.setText(R.string.launcher_stopwatch_save)
            form.timerSheetDiscard.isVisible = true
            if (isFinishedEdit && editingEntry.endEpochMs != null) {
                form.timerEndLayout.isVisible = true
                form.timerEndInput.setText(formatTimeOfDay(editingEntry.endEpochMs))
            } else {
                form.timerEndLayout.isVisible = false
            }
            form.timerSheetEditLast.isVisible = false
        } else {
            form.timerSheetSubmit.setText(R.string.timer_start)
            form.timerSheetDiscard.isVisible = false
            form.timerEndLayout.isVisible = false
            val latest = state.latest
            if (latest != null && latest.endEpochMs != null) {
                val label = latest.displayLabel.ifBlank { context.getString(R.string.widget_stopwatch_name) }
                form.timerSheetEditLast.text = context.getString(R.string.launcher_stopwatch_edit_last, label)
                form.timerSheetEditLast.isVisible = true
            } else {
                form.timerSheetEditLast.isVisible = false
            }
        }

        val dialog = builder
            .setTitle(if (isEditing) R.string.launcher_stopwatch_edit_title else R.string.launcher_stopwatch_manage_title)
            .setView(form.root)
            .setNegativeButton(android.R.string.cancel, null)
            .create()

        dialog.window?.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_STATE_ALWAYS_VISIBLE)
        dialog.show()

        form.timerTitleInput.requestFocus()
        form.timerTitleInput.post {
            form.timerTitleInput.requestFocus()
            form.timerTitleInput.setSelection(form.timerTitleInput.text?.length ?: 0)
            val imm = context.getSystemService(InputMethodManager::class.java)
            imm?.showSoftInput(form.timerTitleInput, InputMethodManager.SHOW_IMPLICIT)
        }

        var updatingProgrammatically = false
        fun setStartTimeProgrammatically(ms: Long) {
            exactStartMs = ms
            updatingProgrammatically = true
            form.timerStartInput.setText(formatTimeOfDay(ms))
            form.timerTimeError.isVisible = false
            updatingProgrammatically = false
        }

        form.timerStartInput.doAfterTextChanged {
            if (!updatingProgrammatically) {
                exactStartMs = null
                form.timerTimeError.isVisible = false
            }
        }
        form.timerEndInput.doAfterTextChanged {
            if (!updatingProgrammatically) {
                exactEndMs = null
                form.timerTimeError.isVisible = false
            }
        }

        // Populate quick start-time chips: Last end · HH:MM + quick relative adjustments.
        val density = context.resources.displayMetrics.density
        val chipGapPx = (6 * density).toInt()
        val chipH = (36 * density).toInt()
        val tonalBg = ColorStateList.valueOf(context.getColor(R.color.tonal))
        val tonalFg = context.getColor(R.color.on_tonal)
        val neutralBg = ColorStateList.valueOf(context.getColor(R.color.container_high))
        val neutralFg = context.getColor(R.color.on_surface)

        fun addTimeChip(label: String, highlighted: Boolean, onClick: () -> Unit) {
            val btn = MaterialButton(builder.context, null, com.google.android.material.R.attr.materialButtonTonalStyle).apply {
                text = label
                textSize = 12.5f
                isAllCaps = false
                minWidth = 0
                minimumWidth = 0
                minHeight = chipH
                minimumHeight = chipH
                insetTop = 0
                insetBottom = 0
                cornerRadius = (18 * density).toInt()
                setPadding((12 * density).toInt(), 0, (12 * density).toInt(), 0)
                backgroundTintList = if (highlighted) tonalBg else neutralBg
                setTextColor(if (highlighted) tonalFg else neutralFg)
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.WRAP_CONTENT,
                    chipH,
                ).apply {
                    if (form.timerTimeChips.childCount > 0) marginStart = chipGapPx
                }
                setOnClickListener { onClick() }
            }
            form.timerTimeChips.addView(btn)
        }

        if (lastEndMs != null) {
            addTimeChip(
                label = context.getString(R.string.timer_last_end_at, formatTimeOfDay(lastEndMs)),
                highlighted = true,
            ) {
                setStartTimeProgrammatically(lastEndMs)
            }
        }
        for (mins in intArrayOf(5, 15, 30)) {
            addTimeChip(label = "-${mins}m", highlighted = false) {
                val base = exactStartMs ?: System.currentTimeMillis()
                setStartTimeProgrammatically(base - mins * 60_000L)
            }
        }
        if (isEditing) {
            addTimeChip(label = "+5m", highlighted = false) {
                val base = exactStartMs ?: editingEntry!!.startEpochMs
                val ceiling = exactEndMs ?: System.currentTimeMillis()
                setStartTimeProgrammatically(minOf(base + 5 * 60_000L, ceiling))
            }
        }

        fun submitForm() {
            val title = form.timerTitleInput.text?.toString().orEmpty().trim()
            val project = form.timerProjectInput.text?.toString().orEmpty().trim()
            val startRaw = form.timerStartInput.text?.toString().orEmpty().trim()
            val submitNowMs = System.currentTimeMillis()

            val resolvedStartMs: Long? = when {
                startRaw.isEmpty() -> if (isEditing) editingEntry!!.startEpochMs else null
                exactStartMs != null && startRaw == formatTimeOfDay(exactStartMs!!) -> exactStartMs
                else -> {
                    val refMs = editingEntry?.startEpochMs ?: submitNowMs
                    val parsed = parseClockOrOffset(startRaw, refMs, submitNowMs, maxMs = submitNowMs)
                    if (parsed == null) {
                        form.timerTimeError.setText(R.string.launcher_stopwatch_invalid_time)
                        form.timerTimeError.isVisible = true
                        return
                    }
                    parsed
                }
            }

            if (editingEntry != null) {
                val finalStartMs = resolvedStartMs ?: editingEntry.startEpochMs
                var finalEndMs: Long? = editingEntry.endEpochMs
                if (isFinishedEdit) {
                    val endRaw = form.timerEndInput.text?.toString().orEmpty().trim()
                    finalEndMs = when {
                        endRaw.isEmpty() -> editingEntry.endEpochMs
                        exactEndMs != null && endRaw == formatTimeOfDay(exactEndMs!!) -> exactEndMs
                        else -> {
                            val parsed = parseClockOrOffset(
                                raw = endRaw,
                                referenceDayMs = editingEntry.endEpochMs ?: finalStartMs,
                                nowMs = submitNowMs,
                                maxMs = submitNowMs + 86_400_000L,
                                minMs = finalStartMs,
                            )
                            if (parsed == null) {
                                form.timerTimeError.setText(R.string.launcher_stopwatch_end_before_start)
                                form.timerTimeError.isVisible = true
                                return
                            }
                            parsed
                        }
                    }
                    if (finalEndMs != null && finalEndMs < finalStartMs) {
                        form.timerTimeError.setText(R.string.launcher_stopwatch_end_before_start)
                        form.timerTimeError.isVisible = true
                        return
                    }
                }
                dialog.dismiss()
                callbacks.onUpdateTimer(editingEntry, title, project, null, finalStartMs, finalEndMs)
            } else {
                dialog.dismiss()
                callbacks.onStartTimer(title, project, "", resolvedStartMs)
            }
        }

        val imeSubmit = TextView.OnEditorActionListener { _, actionId, event ->
            val isEnter = event?.keyCode == KeyEvent.KEYCODE_ENTER && event.action == KeyEvent.ACTION_DOWN
            if (actionId == EditorInfo.IME_ACTION_DONE || actionId == EditorInfo.IME_ACTION_GO || isEnter) {
                submitForm()
                true
            } else {
                false
            }
        }
        form.timerTitleInput.setOnEditorActionListener(imeSubmit)
        form.timerProjectInput.setOnEditorActionListener(imeSubmit)
        form.timerStartInput.setOnEditorActionListener(imeSubmit)
        form.timerEndInput.setOnEditorActionListener(imeSubmit)
        form.timerSheetSubmit.setOnClickListener { submitForm() }

        form.timerSheetEditLast.setOnClickListener {
            val latest = state.latest ?: return@setOnClickListener
            dialog.dismiss()
            showManageDialog(context, state, editingEntry = latest, callbacks = callbacks)
        }

        var confirmDiscard = false
        form.timerSheetDiscard.setOnClickListener {
            val target = editingEntry ?: return@setOnClickListener
            if (!confirmDiscard) {
                confirmDiscard = true
                form.timerSheetDiscard.setText(R.string.launcher_stopwatch_discard_confirm)
                return@setOnClickListener
            }
            dialog.dismiss()
            callbacks.onDiscardTimer(target)
        }

        form.timerSheetOpenTracker.setOnClickListener {
            dialog.dismiss()
            callbacks.onOpenTracker()
        }

        fun renderRecents(query: String) {
            if (isFinishedEdit) {
                form.timerRecentContainer.isVisible = false
                return
            }
            val needle = query.trim().lowercase()
            val filtered = state.recentEntries.filter { entry ->
                if (needle.isEmpty()) true
                else entry.displayLabel.lowercase().contains(needle)
            }.take(5)
            form.timerRecentContainer.isVisible = filtered.isNotEmpty()
            form.timerRecentList.removeAllViews()
            val untitledRunning = state.running?.takeIf { it.title.isBlank() && it.project.isBlank() }
            val padH = (16 * density).toInt()
            val padV = (11 * density).toInt()
            val gapPx = (2 * density).toInt()
            val containerBg = context.getColor(R.color.container)
            val onSurface = context.getColor(R.color.on_surface)
            for ((index, entry) in filtered.withIndex()) {
                val shapeOverlay = when {
                    filtered.size == 1 -> R.style.ShapeAppearanceOverlay_OSL_ListCard_Single
                    index == 0 -> R.style.ShapeAppearanceOverlay_OSL_ListCard_Top
                    index == filtered.lastIndex -> R.style.ShapeAppearanceOverlay_OSL_ListCard_Bottom
                    else -> R.style.ShapeAppearanceOverlay_OSL_ListCard_Middle
                }
                val card = MaterialCardView(builder.context).apply {
                    layoutParams = LinearLayout.LayoutParams(
                        LinearLayout.LayoutParams.MATCH_PARENT,
                        LinearLayout.LayoutParams.WRAP_CONTENT,
                    ).apply {
                        if (index > 0) topMargin = gapPx
                    }
                    setCardBackgroundColor(containerBg)
                    cardElevation = 0f
                    strokeWidth = 0
                    shapeAppearanceModel = ShapeAppearanceModel.builder(builder.context, 0, shapeOverlay).build()
                    isClickable = true
                    isFocusable = true
                    setOnClickListener {
                        dialog.dismiss()
                        if (untitledRunning != null) {
                            callbacks.onUpdateTimer(
                                entry = untitledRunning,
                                title = entry.title,
                                project = entry.project,
                                projectColor = entry.projectColor,
                                startEpochMs = untitledRunning.startEpochMs,
                                endEpochMs = null,
                            )
                        } else {
                            callbacks.onStartTimer(entry.title, entry.project, entry.projectColor, null)
                        }
                    }
                    setOnLongClickListener { v ->
                        v.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS)
                        showStartOffsetMenu(context, v, lastEndMs) { chosenStartMs ->
                            dialog.dismiss()
                            callbacks.onStartTimer(entry.title, entry.project, entry.projectColor, chosenStartMs)
                        }
                        true
                    }
                }
                val row = TextView(builder.context).apply {
                    text = entry.displayLabel
                    textSize = 15f
                    setTextColor(onSurface)
                    minHeight = (46 * density).toInt()
                    gravity = Gravity.CENTER_VERTICAL
                    maxLines = 1
                    ellipsize = TextUtils.TruncateAt.END
                    setPadding(padH, padV, padH, padV)
                }
                card.addView(row)
                form.timerRecentList.addView(card)
            }
        }

        renderRecents(form.timerTitleInput.text?.toString().orEmpty())
        form.timerTitleInput.doAfterTextChanged { text ->
            renderRecents(text?.toString().orEmpty())
        }
        return dialog
    }
}
