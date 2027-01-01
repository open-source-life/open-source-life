package com.opensourcelife.mobile

import android.content.Context
import org.json.JSONArray
import org.json.JSONObject

data class LatestMoodState(
    val emotion: String,
    val title: String,
    val colorInt: Int? = null,
)

/**
 * Local persistent snapshot cache for Android home screen widgets so widgets render
 * immediately on reboot, launcher redraw, or transient offline states.
 */
class WidgetStateStore(context: Context) {
    private val prefs = context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    fun saveTimer(state: TimerState) {
        val recentArr = JSONArray()
        for (entry in state.recentEntries) recentArr.put(encodeEntry(entry))
        val json = JSONObject()
            .put("today_completed_ms", state.todayCompletedMs)
            .put("running", state.running?.let(::encodeEntry) ?: JSONObject.NULL)
            .put("latest", state.latest?.let(::encodeEntry) ?: JSONObject.NULL)
            .put("recent", recentArr)
        prefs.edit().putString(KEY_TIMER, json.toString()).apply()
    }

    fun loadTimer(): TimerState {
        val raw = prefs.getString(KEY_TIMER, null) ?: return TimerState()
        return runCatching {
            val obj = JSONObject(raw)
            val recentArr = obj.optJSONArray("recent")
            val recent = if (recentArr != null) {
                List(recentArr.length()) { idx -> recentArr.optJSONObject(idx)?.let(::decodeEntry) }.filterNotNull()
            } else {
                emptyList()
            }
            TimerState(
                running = obj.optJSONObject("running")?.let(::decodeEntry),
                latest = obj.optJSONObject("latest")?.let(::decodeEntry),
                todayCompletedMs = obj.optLong("today_completed_ms", 0L),
                recentEntries = recent,
            )
        }.getOrDefault(TimerState())
    }

    fun clearTimer() {
        prefs.edit().remove(KEY_TIMER).apply()
    }

    fun saveHypothesis(state: HypothesisState) {
        val json = JSONObject()
            .put("label", state.label)
            .put("week_id", state.weekId)
            .put("date_range", state.dateRange)
            .put("title", state.title)
            .put("hypothesis", state.hypothesis)
            .put("status", state.status)
            .put("today_index", state.todayIndex)
            .put("updated_at_ms", state.updatedAtEpochMs)
            .put("primary_metric", state.primaryMetric?.let(::encodeMetric) ?: JSONObject.NULL)
            .put("secondary_metric", state.secondaryMetric?.let(::encodeMetric) ?: JSONObject.NULL)
        prefs.edit().putString(KEY_HYPOTHESIS, json.toString()).apply()
    }

    fun loadHypothesis(): HypothesisState? {
        val raw = prefs.getString(KEY_HYPOTHESIS, null) ?: return null
        return runCatching {
            val obj = JSONObject(raw)
            HypothesisState(
                label = obj.optString("label"),
                weekId = obj.optString("week_id"),
                dateRange = obj.optString("date_range"),
                title = obj.optString("title"),
                hypothesis = obj.optString("hypothesis"),
                status = obj.optString("status"),
                todayIndex = obj.optInt("today_index", -1),
                primaryMetric = obj.optJSONObject("primary_metric")?.let(::decodeMetric),
                secondaryMetric = obj.optJSONObject("secondary_metric")?.let(::decodeMetric),
                updatedAtEpochMs = obj.optLong("updated_at_ms", 0L),
            )
        }.getOrNull()
    }

    fun clearHypothesis() {
        prefs.edit().remove(KEY_HYPOTHESIS).apply()
    }

    fun saveLatestMood(state: LatestMoodState?) {
        if (state == null) {
            prefs.edit().remove(KEY_MOOD).apply()
            return
        }
        val json = JSONObject()
            .put("emotion", state.emotion)
            .put("title", state.title)
            .put("color", state.colorInt ?: JSONObject.NULL)
        prefs.edit().putString(KEY_MOOD, json.toString()).apply()
    }

    fun loadLatestMood(): LatestMoodState? {
        val raw = prefs.getString(KEY_MOOD, null) ?: return null
        return runCatching {
            val obj = JSONObject(raw)
            val title = obj.optString("title").trim()
            if (title.isEmpty()) return null
            LatestMoodState(
                emotion = obj.optString("emotion").trim(),
                title = title,
                colorInt = if (obj.isNull("color")) null else obj.optInt("color"),
            )
        }.getOrNull()
    }

    fun clearLatestMood() {
        prefs.edit().remove(KEY_MOOD).apply()
    }

    private fun encodeEntry(entry: TimerEntry): JSONObject = JSONObject()
        .put("id", entry.id)
        .put("revision", entry.revision)
        .put("title", entry.title)
        .put("project", entry.project)
        .put("project_color", entry.projectColor)
        .put("start_epoch_ms", entry.startEpochMs)
        .put("end_epoch_ms", entry.endEpochMs ?: JSONObject.NULL)

    private fun decodeEntry(obj: JSONObject): TimerEntry = TimerEntry(
        id = obj.optString("id"),
        revision = obj.optString("revision"),
        title = obj.optString("title"),
        project = obj.optString("project"),
        projectColor = obj.optString("project_color"),
        startEpochMs = obj.optLong("start_epoch_ms"),
        endEpochMs = if (obj.isNull("end_epoch_ms")) null else obj.optLong("end_epoch_ms"),
    )

    private fun encodeMetric(m: HypothesisMetricSummary): JSONObject = JSONObject()
        .put("key", m.key)
        .put("name", m.name)
        .put("unit", m.unit)
        .put("summary", m.summary)
        .put("summary_label", m.summaryLabel)
        .put("value", m.value ?: JSONObject.NULL)
        .put("formatted_value", m.formattedValue)
        .put("days_met", m.daysMet ?: JSONObject.NULL)
        .put("goal_days", m.goalDays)
        .put("formatted_goal", m.formattedGoal)
        .put("formatted_target", m.formattedTarget)
        .put("day_labels", JSONArray(m.dayLabels))
        .put("day_states", JSONArray(m.dayStates.map { it.name }))

    private fun decodeMetric(obj: JSONObject): HypothesisMetricSummary {
        val labelsArr = obj.optJSONArray("day_labels") ?: JSONArray()
        val statesArr = obj.optJSONArray("day_states") ?: JSONArray()
        return HypothesisMetricSummary(
            key = obj.optString("key"),
            name = obj.optString("name"),
            unit = obj.optString("unit"),
            summary = obj.optString("summary"),
            summaryLabel = obj.optString("summary_label"),
            value = if (obj.isNull("value")) null else obj.optDouble("value"),
            formattedValue = obj.optString("formatted_value"),
            daysMet = if (obj.isNull("days_met")) null else obj.optInt("days_met"),
            goalDays = obj.optInt("goal_days", 0),
            formattedGoal = obj.optString("formatted_goal"),
            formattedTarget = obj.optString("formatted_target"),
            dayLabels = List(labelsArr.length()) { labelsArr.optString(it) },
            dayStates = List(statesArr.length()) {
                runCatching { DayStatus.valueOf(statesArr.optString(it)) }.getOrDefault(DayStatus.UNRECORDED)
            },
        )
    }

    companion object {
        private const val PREFS_NAME = "widget_state"
        private const val KEY_TIMER = "timer_json"
        private const val KEY_HYPOTHESIS = "hypothesis_json"
        private const val KEY_MOOD = "mood_json"

        fun formatDurationCompact(ms: Long): String {
            val totalSec = maxOf(0L, ms / 1000L)
            if (totalSec == 0L) return "0m"
            if (totalSec < 60L) return "${totalSec}s"
            val totalMin = totalSec / 60L
            val hours = totalMin / 60L
            val mins = totalMin % 60L
            return when {
                hours == 0L -> "${mins}m"
                mins == 0L -> "${hours}h"
                else -> "${hours}h ${mins}m"
            }
        }
    }
}
