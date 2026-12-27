package com.opensourcelife.mobile

import android.app.PendingIntent
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.view.View
import android.widget.RemoteViews
import java.util.concurrent.Executors

/**
 * Home screen widget displaying the active week's hypothesis, its status,
 * primary metric progress, and 7-day Monday–Sunday bar status.
 */
class HypothesisWidgetProvider : AppWidgetProvider() {

    override fun onUpdate(context: Context, appWidgetManager: AppWidgetManager, appWidgetIds: IntArray) {
        val cached = WidgetStateStore(context).loadHypothesis()
        val views = buildRemoteViews(context, cached)
        for (id in appWidgetIds) {
            appWidgetManager.updateAppWidget(id, views)
        }
        val pending = goAsync()
        io.execute {
            try {
                refreshFromServer(context)
            } finally {
                pending.finish()
            }
        }
    }

    override fun onReceive(context: Context, intent: Intent) {
        super.onReceive(context, intent)
        if (intent.action != ACTION_REFRESH) return
        val pending = goAsync()
        io.execute {
            try {
                refreshFromServer(context)
            } finally {
                pending.finish()
            }
        }
    }

    private fun refreshFromServer(context: Context) {
        val config = ServerConfig(context)
        if (config.useLocalNode && LocalNodeManager.isAvailable(context)) {
            runCatching { LocalNodeManager.ensureRunning(context) }
        }
        val snap = config.snapshot()
        val origin = snap.origin
        val token = if (config.paired) snap.token else ""
        runCatching {
            HypothesisSyncClient(origin, token).fetchState()
        }.onSuccess { state ->
            if (state != null) {
                WidgetStateStore(context).saveHypothesis(state)
                LiveSyncBus.publishHypothesis(state)
                updateAll(context, state)
            }
        }
    }

    companion object {
        const val ACTION_REFRESH = "com.opensourcelife.mobile.widget.hypothesis.REFRESH"

        private val io = Executors.newSingleThreadExecutor()

        private val DAY_CONTAINERS = intArrayOf(
            R.id.widget_day_0,
            R.id.widget_day_1,
            R.id.widget_day_2,
            R.id.widget_day_3,
            R.id.widget_day_4,
            R.id.widget_day_5,
            R.id.widget_day_6,
        )
        private val DAY_BARS = intArrayOf(
            R.id.widget_day_bar_0,
            R.id.widget_day_bar_1,
            R.id.widget_day_bar_2,
            R.id.widget_day_bar_3,
            R.id.widget_day_bar_4,
            R.id.widget_day_bar_5,
            R.id.widget_day_bar_6,
        )
        private val DAY_LABELS = intArrayOf(
            R.id.widget_day_label_0,
            R.id.widget_day_label_1,
            R.id.widget_day_label_2,
            R.id.widget_day_label_3,
            R.id.widget_day_label_4,
            R.id.widget_day_label_5,
            R.id.widget_day_label_6,
        )

        fun updateAll(
            context: Context,
            state: HypothesisState? = WidgetStateStore(context).loadHypothesis(),
        ) {
            val manager = AppWidgetManager.getInstance(context) ?: return
            val component = ComponentName(context, HypothesisWidgetProvider::class.java)
            val ids = manager.getAppWidgetIds(component)
            if (ids.isEmpty()) return
            val views = buildRemoteViews(context, state)
            for (id in ids) {
                manager.updateAppWidget(id, views)
            }
        }

        fun requestRefresh(context: Context) {
            val manager = AppWidgetManager.getInstance(context) ?: return
            val ids = manager.getAppWidgetIds(ComponentName(context, HypothesisWidgetProvider::class.java))
            if (ids.isEmpty()) return
            val intent = Intent(context, HypothesisWidgetProvider::class.java).setAction(ACTION_REFRESH)
            context.sendBroadcast(intent)
        }

        fun buildRemoteViews(context: Context, state: HypothesisState?): RemoteViews {
            val views = RemoteViews(context.packageName, R.layout.widget_hypothesis)

            val targetPath = if (state != null && state.weekId.isNotBlank()) "/${state.weekId}/" else "/"
            val openIntent = Intent(context, MainActivity::class.java).apply {
                flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
                putExtra(TimerNotificationService.EXTRA_OPEN_PATH, targetPath)
            }
            val openPending = PendingIntent.getActivity(
                context,
                201,
                openIntent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
            views.setOnClickPendingIntent(R.id.widget_hypothesis_root, openPending)

            val refreshIntent = Intent(context, HypothesisWidgetProvider::class.java).setAction(ACTION_REFRESH)
            val refreshPending = PendingIntent.getBroadcast(
                context,
                202,
                refreshIntent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
            views.setOnClickPendingIntent(R.id.widget_hyp_refresh, refreshPending)

            if (state == null) {
                views.setTextViewText(R.id.widget_hyp_label, context.getString(R.string.widget_hypothesis_name))
                views.setViewVisibility(R.id.widget_hyp_week_id, View.GONE)
                views.setViewVisibility(R.id.widget_hyp_status, View.GONE)
                views.setTextViewText(R.id.widget_hyp_title, context.getString(R.string.widget_hypothesis_empty))
                views.setViewVisibility(R.id.widget_hyp_meta, View.GONE)
                views.setViewVisibility(R.id.widget_hyp_metric_card, View.GONE)
                views.setViewVisibility(R.id.widget_hyp_days_row, View.GONE)
                return views
            }

            views.setTextViewText(R.id.widget_hyp_label, state.label.ifBlank { context.getString(R.string.widget_hypothesis_name) })
            views.setTextViewText(R.id.widget_hyp_week_id, state.weekId)
            views.setViewVisibility(R.id.widget_hyp_week_id, if (state.weekId.isNotBlank()) View.VISIBLE else View.GONE)
            views.setTextViewText(R.id.widget_hyp_status, state.status)
            views.setViewVisibility(R.id.widget_hyp_status, if (state.status.isNotBlank()) View.VISIBLE else View.GONE)
            views.setTextViewText(R.id.widget_hyp_title, state.title)

            val metaParts = ArrayList<String>(2)
            if (state.dateRange.isNotBlank()) metaParts.add(state.dateRange)
            state.secondaryMetric?.let { sec ->
                metaParts.add("${sec.name}: ${sec.formattedValue}")
            }
            if (metaParts.isNotEmpty()) {
                views.setTextViewText(R.id.widget_hyp_meta, metaParts.joinToString(" · "))
                views.setViewVisibility(R.id.widget_hyp_meta, View.VISIBLE)
            } else {
                views.setViewVisibility(R.id.widget_hyp_meta, View.GONE)
            }

            val primary = state.primaryMetric
            if (primary != null) {
                views.setViewVisibility(R.id.widget_hyp_metric_card, View.VISIBLE)
                views.setTextViewText(R.id.widget_hyp_metric_name, primary.name)

                val hero = if (primary.daysMet != null && primary.goalDays > 0) {
                    context.getString(R.string.widget_hypothesis_days, primary.daysMet, primary.goalDays)
                } else {
                    primary.formattedValue
                }
                views.setTextViewText(R.id.widget_hyp_metric_hero, hero)

                val subParts = ArrayList<String>(2)
                if (primary.formattedGoal.isNotBlank()) {
                    subParts.add(context.getString(R.string.widget_hypothesis_goal, primary.formattedGoal))
                } else if (primary.formattedTarget.isNotBlank()) {
                    subParts.add(context.getString(R.string.widget_hypothesis_goal, primary.formattedTarget))
                }
                if (primary.daysMet != null && primary.goalDays > 0) {
                    subParts.add("${primary.formattedValue} ${primary.summaryLabel}")
                } else {
                    subParts.add(primary.summaryLabel)
                }
                views.setTextViewText(R.id.widget_hyp_metric_sub, subParts.joinToString(" · "))

                views.setViewVisibility(R.id.widget_hyp_days_row, View.VISIBLE)
                for (i in 0 until 7) {
                    val label = primary.dayLabels.getOrNull(i)?.take(3)?.ifBlank { "" } ?: ""
                    val shortLabel = if (label.length >= 2) label.take(2) else label
                    views.setTextViewText(DAY_LABELS[i], shortLabel)

                    val drawable = when (primary.dayStates.getOrNull(i)) {
                        DayStatus.MET -> R.drawable.widget_day_met
                        DayStatus.MISSED -> R.drawable.widget_day_missed
                        DayStatus.RECORDED -> R.drawable.widget_day_recorded
                        DayStatus.REST -> R.drawable.widget_day_rest
                        else -> R.drawable.widget_day_unrecorded
                    }
                    views.setImageViewResource(DAY_BARS[i], drawable)

                    val isToday = i == state.todayIndex
                    views.setInt(
                        DAY_CONTAINERS[i],
                        "setBackgroundResource",
                        if (isToday) R.drawable.widget_day_today_bg else 0,
                    )
                }
            } else {
                views.setViewVisibility(R.id.widget_hyp_metric_card, View.GONE)
                views.setViewVisibility(R.id.widget_hyp_days_row, View.GONE)
            }

            return views
        }
    }
}
