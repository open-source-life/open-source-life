package com.opensourcelife.mobile

import android.app.PendingIntent
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.os.SystemClock
import android.view.View
import android.widget.RemoteViews
import java.time.Instant
import java.util.concurrent.Executors

/**
 * Home screen widget showing the live ticking stopwatch (native Chronometer)
 * with instant Start, Continue, and Stop actions synced in real time across devices.
 */
class StopwatchWidgetProvider : AppWidgetProvider() {

    override fun onUpdate(context: Context, appWidgetManager: AppWidgetManager, appWidgetIds: IntArray) {
        val config = ServerConfig(context)
        val cached = WidgetStateStore(context).loadTimer()
        val views = buildRemoteViews(context, cached, config.paired)
        for (id in appWidgetIds) {
            appWidgetManager.updateAppWidget(id, views)
        }
        if (config.paired) {
            TimerNotificationService.sync(context)
            val pending = goAsync()
            io.execute {
                try {
                    refreshFromServer(context)
                } finally {
                    pending.finish()
                }
            }
        }
    }

    override fun onReceive(context: Context, intent: Intent) {
        super.onReceive(context, intent)
        val action = intent.action ?: return
        if (action !in setOf(ACTION_START, ACTION_CONTINUE, ACTION_START_ACTIVITY, ACTION_STOP, ACTION_REFRESH)) return

        val pending = goAsync()
        io.execute {
            try {
                when (action) {
                    ACTION_START -> performStart(context, continueLast = false)
                    ACTION_CONTINUE -> performStart(context, continueLast = true)
                    ACTION_START_ACTIVITY -> performStart(
                        context = context,
                        continueLast = false,
                        explicitTitle = intent.getStringExtra(EXTRA_TITLE).orEmpty(),
                        explicitProject = intent.getStringExtra(EXTRA_PROJECT).orEmpty(),
                        explicitProjectColor = intent.getStringExtra(EXTRA_PROJECT_COLOR).orEmpty(),
                    )
                    ACTION_STOP -> performStop(context)
                    ACTION_REFRESH -> refreshFromServer(context)
                }
            } finally {
                pending.finish()
            }
        }
    }

    private fun ensureLocalNodeIfNeeded(context: Context) {
        val config = ServerConfig(context)
        if (config.useLocalNode && LocalNodeManager.isAvailable(context)) {
            runCatching { LocalNodeManager.ensureRunning(context) }
        }
    }

    private fun refreshFromServer(context: Context) {
        ensureLocalNodeIfNeeded(context)
        val config = ServerConfig(context)
        if (!config.paired) {
            updateAll(context)
            return
        }
        val snap = config.snapshot()
        if (snap.token.isBlank()) {
            updateAll(context)
            return
        }
        runCatching {
            TimerSyncClient(snap.origin, snap.token).fetchState()
        }.onSuccess { state ->
            if (config.isCurrent(snap)) {
                WidgetStateStore(context).saveTimer(state)
                LiveSyncBus.publishTimer(state)
                updateAll(context, state, paired = true)
            }
        }
    }

    private fun performStart(
        context: Context,
        continueLast: Boolean,
        explicitTitle: String? = null,
        explicitProject: String? = null,
        explicitProjectColor: String? = null,
    ) {
        ensureLocalNodeIfNeeded(context)
        val config = ServerConfig(context)
        if (!config.paired) {
            updateAll(context)
            return
        }
        val snap = config.snapshot()
        if (snap.token.isBlank()) return

        val store = WidgetStateStore(context)
        val prev = store.loadTimer()
        val seed = if (continueLast) prev.latest else null
        val now = Instant.now()
        val optimistic = TimerEntry(
            id = "pending",
            revision = "",
            title = explicitTitle ?: seed?.title.orEmpty(),
            project = explicitProject ?: seed?.project.orEmpty(),
            projectColor = explicitProjectColor ?: seed?.projectColor.orEmpty(),
            startEpochMs = now.toEpochMilli(),
            endEpochMs = null,
        )
        val optimisticState = prev.copy(running = optimistic)
        store.saveTimer(optimisticState)
        LiveSyncBus.publishTimer(optimisticState)
        updateAll(context, optimisticState, paired = true)
        TimerNotificationService.notifyLocalTimerUpdate(context, optimisticState)

        val client = TimerSyncClient(snap.origin, snap.token)
        runCatching {
            client.startTimer(
                deviceId = config.deviceId,
                title = optimistic.title,
                project = optimistic.project,
                projectColor = optimistic.projectColor,
                now = now,
            )
            client.fetchState()
        }.onSuccess { state ->
            if (config.isCurrent(snap)) {
                store.saveTimer(state)
                LiveSyncBus.publishTimer(state)
                updateAll(context, state, paired = true)
                TimerNotificationService.sync(context)
            }
        }.onFailure {
            runCatching { client.fetchState() }.onSuccess { state ->
                if (config.isCurrent(snap)) {
                    store.saveTimer(state)
                    LiveSyncBus.publishTimer(state)
                    updateAll(context, state, paired = true)
                }
            }
        }
    }

    private fun performStop(context: Context) {
        ensureLocalNodeIfNeeded(context)
        val config = ServerConfig(context)
        if (!config.paired) {
            updateAll(context)
            return
        }
        val snap = config.snapshot()
        if (snap.token.isBlank()) return

        val store = WidgetStateStore(context)
        val prev = store.loadTimer()
        val running = prev.running
        val nowMs = System.currentTimeMillis()
        val optimisticLatest = running?.let {
            if (it.displayLabel.isNotBlank()) it.copy(endEpochMs = nowMs) else prev.latest
        } ?: prev.latest
        val optimisticState = TimerState(
            running = null,
            latest = optimisticLatest,
            todayCompletedMs = prev.todayTotalMs(nowMs),
            recentEntries = prev.recentEntries,
        )
        store.saveTimer(optimisticState)
        LiveSyncBus.publishTimer(optimisticState)
        updateAll(context, optimisticState, paired = true)
        TimerNotificationService.notifyLocalTimerUpdate(context, optimisticState)

        val client = TimerSyncClient(snap.origin, snap.token)
        runCatching {
            client.stopTimer(config.deviceId, running)
        }.onSuccess { state ->
            if (config.isCurrent(snap)) {
                store.saveTimer(state)
                LiveSyncBus.publishTimer(state)
                updateAll(context, state, paired = true)
                TimerNotificationService.sync(context)
            }
        }.onFailure {
            runCatching { client.fetchState() }.onSuccess { state ->
                if (config.isCurrent(snap)) {
                    store.saveTimer(state)
                    LiveSyncBus.publishTimer(state)
                    updateAll(context, state, paired = true)
                }
            }
        }
    }

    companion object {
        const val ACTION_START = "com.opensourcelife.mobile.widget.stopwatch.START"
        const val ACTION_CONTINUE = "com.opensourcelife.mobile.widget.stopwatch.CONTINUE"
        const val ACTION_START_ACTIVITY = "com.opensourcelife.mobile.widget.stopwatch.START_ACTIVITY"
        const val ACTION_STOP = "com.opensourcelife.mobile.widget.stopwatch.STOP"
        const val ACTION_REFRESH = "com.opensourcelife.mobile.widget.stopwatch.REFRESH"
        const val EXTRA_TITLE = "extra_title"
        const val EXTRA_PROJECT = "extra_project"
        const val EXTRA_PROJECT_COLOR = "extra_project_color"

        private val RECENT_SLOT_IDS = intArrayOf(
            R.id.widget_recent_0,
            R.id.widget_recent_1,
            R.id.widget_recent_2,
            R.id.widget_recent_3,
        )

        private val io = Executors.newSingleThreadExecutor()

        fun updateAll(
            context: Context,
            state: TimerState = WidgetStateStore(context).loadTimer(),
            paired: Boolean = ServerConfig(context).paired,
        ) {
            val manager = AppWidgetManager.getInstance(context) ?: return
            val component = ComponentName(context, StopwatchWidgetProvider::class.java)
            val ids = manager.getAppWidgetIds(component)
            if (ids.isEmpty()) return
            val views = buildRemoteViews(context, state, paired)
            for (id in ids) {
                manager.updateAppWidget(id, views)
            }
        }

        fun requestRefresh(context: Context) {
            val manager = AppWidgetManager.getInstance(context) ?: return
            val ids = manager.getAppWidgetIds(ComponentName(context, StopwatchWidgetProvider::class.java))
            if (ids.isEmpty()) return
            val intent = Intent(context, StopwatchWidgetProvider::class.java).setAction(ACTION_REFRESH)
            context.sendBroadcast(intent)
        }

        fun buildRemoteViews(
            context: Context,
            state: TimerState,
            paired: Boolean,
            nowMs: Long = System.currentTimeMillis(),
            elapsedRealtimeMs: Long = SystemClock.elapsedRealtime(),
        ): RemoteViews {
            val views = RemoteViews(context.packageName, R.layout.widget_stopwatch)

            val openIntent = MainActivity.createStandaloneIntent(context, TimerNotificationService.TIME_PANEL_PATH)
            val openPending = PendingIntent.getActivity(
                context,
                101,
                openIntent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
            views.setOnClickPendingIntent(R.id.widget_stopwatch_root, openPending)

            if (!paired) {
                views.setImageViewResource(R.id.widget_timer_dot, R.drawable.widget_status_idle)
                views.setTextViewText(R.id.widget_timer_status, context.getString(R.string.widget_stopwatch_status_unpaired))
                views.setViewVisibility(R.id.widget_timer_today, View.GONE)
                views.setViewVisibility(R.id.widget_timer_chronometer, View.GONE)
                views.setViewVisibility(R.id.widget_timer_idle_clock, View.VISIBLE)
                views.setTextViewText(R.id.widget_timer_idle_clock, "0:00:00")
                views.setTextViewText(R.id.widget_timer_title, context.getString(R.string.widget_stopwatch_name))
                views.setTextViewText(R.id.widget_timer_subtitle, context.getString(R.string.widget_stopwatch_connect_hint))
                views.setViewVisibility(R.id.widget_btn_stop, View.GONE)
                views.setViewVisibility(R.id.widget_btn_start, View.GONE)
                views.setViewVisibility(R.id.widget_btn_connect, View.VISIBLE)
                views.setViewVisibility(R.id.widget_recents_row, View.GONE)
                views.setOnClickPendingIntent(R.id.widget_btn_connect, openPending)
                return views
            }

            val todayMs = state.todayTotalMs(nowMs)
            if (todayMs > 0L) {
                val formattedToday = WidgetStateStore.formatDurationCompact(todayMs)
                views.setTextViewText(
                    R.id.widget_timer_today,
                    context.getString(R.string.widget_stopwatch_today, formattedToday),
                )
                views.setViewVisibility(R.id.widget_timer_today, View.VISIBLE)
            } else {
                views.setViewVisibility(R.id.widget_timer_today, View.GONE)
            }

            val running = state.running
            if (running != null) {
                val elapsedMs = maxOf(0L, nowMs - running.startEpochMs)
                val base = elapsedRealtimeMs - elapsedMs
                views.setImageViewResource(R.id.widget_timer_dot, R.drawable.widget_status_running)
                views.setTextViewText(R.id.widget_timer_status, context.getString(R.string.widget_stopwatch_status_running))
                views.setViewVisibility(R.id.widget_timer_chronometer, View.VISIBLE)
                views.setViewVisibility(R.id.widget_timer_idle_clock, View.GONE)
                views.setChronometer(R.id.widget_timer_chronometer, base, "%s", true)

                val title = when {
                    running.title.isNotBlank() -> running.title
                    running.project.isNotBlank() -> running.project
                    else -> context.getString(R.string.timer_running)
                }
                val subtitle = when {
                    running.title.isNotBlank() && running.project.isNotBlank() -> running.project
                    running.title.isBlank() -> context.getString(R.string.timer_tap_to_name)
                    else -> context.getString(R.string.timer_running_sub)
                }
                views.setTextViewText(R.id.widget_timer_title, title)
                views.setTextViewText(R.id.widget_timer_subtitle, subtitle)

                views.setViewVisibility(R.id.widget_btn_stop, View.VISIBLE)
                views.setViewVisibility(R.id.widget_btn_start, View.GONE)
                views.setViewVisibility(R.id.widget_btn_connect, View.GONE)
                views.setOnClickPendingIntent(R.id.widget_btn_stop, actionIntent(context, ACTION_STOP, 102))
            } else {
                views.setImageViewResource(R.id.widget_timer_dot, R.drawable.widget_status_idle)
                views.setTextViewText(R.id.widget_timer_status, context.getString(R.string.widget_stopwatch_status_idle))
                views.setViewVisibility(R.id.widget_timer_chronometer, View.GONE)
                views.setChronometer(R.id.widget_timer_chronometer, elapsedRealtimeMs, "%s", false)
                views.setViewVisibility(R.id.widget_timer_idle_clock, View.VISIBLE)
                views.setTextViewText(R.id.widget_timer_idle_clock, "0:00:00")

                val lastLabel = state.latest?.displayLabel.orEmpty()
                views.setTextViewText(R.id.widget_timer_title, context.getString(R.string.timer_idle))
                views.setTextViewText(
                    R.id.widget_timer_subtitle,
                    if (lastLabel.isNotBlank()) context.getString(R.string.timer_last, lastLabel)
                    else context.getString(R.string.timer_idle_sub),
                )

                views.setViewVisibility(R.id.widget_btn_stop, View.GONE)
                views.setViewVisibility(R.id.widget_btn_start, View.VISIBLE)
                views.setViewVisibility(R.id.widget_btn_connect, View.GONE)
                views.setOnClickPendingIntent(R.id.widget_btn_start, actionIntent(context, ACTION_START, 103))
            }

            val recents = TimerTimeControl.quickLaunchActivities(state, limit = RECENT_SLOT_IDS.size)
            if (recents.isNotEmpty()) {
                views.setViewVisibility(R.id.widget_recents_row, View.VISIBLE)
                RECENT_SLOT_IDS.forEachIndexed { idx, viewId ->
                    val entry = recents.getOrNull(idx)
                    if (entry != null) {
                        views.setViewVisibility(viewId, View.VISIBLE)
                        views.setTextViewText(viewId, TimerTimeControl.chipLabel(entry))
                        views.setOnClickPendingIntent(viewId, activityActionIntent(context, entry, 110 + idx))
                    } else {
                        views.setViewVisibility(viewId, View.GONE)
                    }
                }
            } else {
                views.setViewVisibility(R.id.widget_recents_row, View.GONE)
            }

            return views
        }

        private fun activityActionIntent(context: Context, entry: TimerEntry, requestCode: Int): PendingIntent {
            val intent = Intent(context, StopwatchWidgetProvider::class.java)
                .setAction(ACTION_START_ACTIVITY)
                .putExtra(EXTRA_TITLE, entry.title)
                .putExtra(EXTRA_PROJECT, entry.project)
                .putExtra(EXTRA_PROJECT_COLOR, entry.projectColor)
            return PendingIntent.getBroadcast(
                context,
                requestCode,
                intent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
        }

        private fun actionIntent(context: Context, action: String, requestCode: Int): PendingIntent {
            val intent = Intent(context, StopwatchWidgetProvider::class.java).setAction(action)
            return PendingIntent.getBroadcast(
                context,
                requestCode,
                intent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
        }
    }
}
