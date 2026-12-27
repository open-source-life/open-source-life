package com.opensourcelife.mobile

import org.json.JSONArray
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.temporal.ChronoUnit
import java.util.Locale
import kotlin.math.abs
import kotlin.math.roundToInt
import kotlin.math.roundToLong

enum class DayStatus {
    MET,
    MISSED,
    UNRECORDED,
    REST,
    RECORDED,
}

data class HypothesisMetricSummary(
    val key: String,
    val name: String,
    val unit: String,
    val summary: String,
    val summaryLabel: String,
    val value: Double?,
    val formattedValue: String,
    val daysMet: Int?,
    val goalDays: Int,
    val formattedGoal: String,
    val formattedTarget: String,
    val dayLabels: List<String>,
    val dayStates: List<DayStatus>,
)

data class HypothesisState(
    val label: String,
    val weekId: String,
    val dateRange: String,
    val title: String,
    val hypothesis: String,
    val status: String,
    val todayIndex: Int,
    val primaryMetric: HypothesisMetricSummary?,
    val secondaryMetric: HypothesisMetricSummary?,
    val updatedAtEpochMs: Long = System.currentTimeMillis(),
)

class HypothesisSyncClient(
    private val origin: String,
    private val token: String = "",
    private val openConnection: (URL) -> HttpURLConnection = { it.openConnection() as HttpURLConnection },
) {
    private val api = ServerClient(origin, token, openConnection)

    fun fetchState(now: Instant = Instant.now()): HypothesisState? {
        val dataJson = api.request("/data.json").json
        val statusByWeek = runCatching {
            val itemsJson = api.request("/api/v1/collections/hypotheses/items?limit=20").json
            extractStatuses(itemsJson)
        }.getOrDefault(emptyMap())
        return parseJournalData(dataJson, statusByWeek, now)
    }

    companion object {
        private val WEEK_ID_REGEX = Regex("^(\\d{4})-w(0[1-9]|[1-4]\\d|5[0-3])$")
        private val MONTH_FORMAT = DateTimeFormatter.ofPattern("MMM", Locale.US)

        fun extractStatuses(itemsJson: JSONObject): Map<String, String> {
            val items = itemsJson.optJSONArray("items") ?: return emptyMap()
            val out = mutableMapOf<String, String>()
            for (i in 0 until items.length()) {
                val item = items.optJSONObject(i) ?: continue
                if (item.optBoolean("deleted", false)) continue
                val fields = item.optJSONObject("fields") ?: continue
                val weekId = fields.optString("week_id").trim()
                val status = fields.optString("status").trim()
                if (weekId.isNotEmpty() && status.isNotEmpty()) {
                    out[weekId] = status
                }
            }
            return out
        }

        fun mondayOfWeek(weekId: String): LocalDate? {
            val match = WEEK_ID_REGEX.matchEntire(weekId) ?: return null
            val year = match.groupValues[1].toIntOrNull() ?: return null
            val weekNum = match.groupValues[2].toIntOrNull() ?: return null
            val jan4 = LocalDate.of(year, 1, 4)
            val jan4Offset = (jan4.dayOfWeek.value - 1).toLong() // Monday = 0
            val start = jan4.plusDays(7L * (weekNum - 1) - jan4Offset)
            if (start.plusDays(3).year != year) return null
            return start
        }

        fun formatWeekRange(start: LocalDate): String {
            val end = start.plusDays(6)
            return if (start.month == end.month) {
                "${MONTH_FORMAT.format(start)} ${start.dayOfMonth}–${end.dayOfMonth}"
            } else {
                "${MONTH_FORMAT.format(start)} ${start.dayOfMonth}–${MONTH_FORMAT.format(end)} ${end.dayOfMonth}"
            }
        }

        fun formatMetricValue(value: Double?, unit: String): String {
            if (value == null || value.isNaN() || value.isInfinite()) return "—"
            if (unit == "s" && value >= 0.0) {
                val totalSec = value.roundToLong()
                if (totalSec == 0L) return "0s"
                val hours = totalSec / 3600
                val minutes = (totalSec % 3600) / 60
                val seconds = totalSec % 60
                val parts = ArrayList<String>(3)
                if (hours > 0) parts.add("${hours}h")
                if (minutes > 0) parts.add("${minutes}m")
                if (hours == 0L && seconds > 0) parts.add("${seconds}s")
                return if (parts.isEmpty()) "0s" else parts.joinToString(" ")
            }
            val num = if (abs(value - value.roundToLong()) < 1e-9) {
                value.roundToLong().toString()
            } else {
                String.format(Locale.US, "%.1f", value).trimEnd('0').trimEnd('.')
            }
            val trimmed = unit.trim()
            return when {
                trimmed.isEmpty() -> num
                trimmed.length > 1 -> "$num $trimmed"
                else -> "$num$trimmed"
            }
        }

        fun parseJournalData(
            data: JSONObject,
            statusByWeek: Map<String, String> = emptyMap(),
            now: Instant = Instant.now(),
        ): HypothesisState? {
            val weeksObj = data.optJSONObject("weeks") ?: return null
            val daysArr = data.optJSONArray("days")
            val days = if (daysArr != null && daysArr.length() == 7) {
                List(7) { daysArr.optString(it, "") }
            } else {
                listOf("Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun")
            }
            val measuresObj = data.optJSONObject("measures") ?: JSONObject()
            val zone = runCatching {
                val tz = data.optString("timeZone").trim()
                if (tz.isNotEmpty()) ZoneId.of(tz) else ZoneId.systemDefault()
            }.getOrDefault(ZoneId.systemDefault())

            data class CandidateWeek(val id: String, val start: LocalDate, val obj: JSONObject)

            val candidates = ArrayList<CandidateWeek>()
            val keys = weeksObj.keys()
            while (keys.hasNext()) {
                val id = keys.next()
                val start = mondayOfWeek(id) ?: continue
                val obj = weeksObj.optJSONObject(id) ?: continue
                candidates.add(CandidateWeek(id, start, obj))
            }
            if (candidates.isEmpty()) return null
            candidates.sortByDescending { it.id }

            val today = now.atZone(zone).toLocalDate()
            val selected = candidates.firstOrNull { !it.start.isAfter(today) } ?: candidates.last()
            val label = when {
                today.isBefore(selected.start) -> "Upcoming hypothesis"
                today.isBefore(selected.start.plusDays(7)) -> "This week’s hypothesis"
                else -> "Latest hypothesis"
            }

            val week = selected.obj
            val title = week.optString("title").trim().ifEmpty { week.optString("question").trim() }
            val hypothesis = week.optString("hypothesis").trim()
            val discussion = if (week.isNull("discussion")) "" else week.optString("discussion").trim()
            val defaultStatus = if (discussion.isNotEmpty()) "Inference" else "Testing"
            val status = statusByWeek[selected.id]?.takeIf { it.isNotBlank() } ?: defaultStatus

            val diffDays = ChronoUnit.DAYS.between(selected.start, today).toInt()
            val todayIndex = if (diffDays in 0 until days.size) diffDays else -1

            val metricsArr = week.optJSONArray("metrics")
            val parsedMetrics = ArrayList<HypothesisMetricSummary>()
            if (metricsArr != null) {
                for (i in 0 until metricsArr.length()) {
                    val mObj = metricsArr.optJSONObject(i) ?: continue
                    parseMetric(mObj, measuresObj, days)?.let { parsedMetrics.add(it) }
                }
            }

            return HypothesisState(
                label = label,
                weekId = selected.id,
                dateRange = formatWeekRange(selected.start),
                title = title.ifEmpty { selected.id },
                hypothesis = hypothesis,
                status = status,
                todayIndex = todayIndex,
                primaryMetric = parsedMetrics.getOrNull(0),
                secondaryMetric = parsedMetrics.getOrNull(1),
                updatedAtEpochMs = now.toEpochMilli(),
            )
        }

        private fun parseMetric(
            metricObj: JSONObject,
            measuresObj: JSONObject,
            days: List<String>,
        ): HypothesisMetricSummary? {
            val key = metricObj.optString("key").trim()
            if (key.isEmpty()) return null
            val def = measuresObj.optJSONObject(key) ?: return null
            val name = def.optString("name").trim().ifEmpty { key }
            val unit = def.optString("unit")
            val summary = def.optString("summary", "sum")
            val summaryLabel = when (summary) {
                "mean" -> "daily avg"
                "last" -> "latest"
                else -> "total"
            }

            val valuesArr = metricObj.optJSONArray("values") ?: return null
            val values = List(days.size) { idx ->
                if (idx < valuesArr.length() && !valuesArr.isNull(idx)) {
                    valuesArr.optDouble(idx).takeIf { !it.isNaN() && !it.isInfinite() }
                } else {
                    null
                }
            }

            val dailyTargets = parseDailyTarget(metricObj, days.size)
            val target = if (metricObj.has("target") && !metricObj.isNull("target")) {
                metricObj.optDouble("target").takeIf { !it.isNaN() && !it.isInfinite() }
            } else {
                null
            }

            val summarized = summarize(values, summary)
            var daysMet: Int? = null
            var goalDays = 0
            var uniqueGoal: Double? = null

            if (dailyTargets != null) {
                var metCount = 0
                var scoredAny = false
                val positiveGoals = HashSet<Double>()
                for (i in days.indices) {
                    val g = dailyTargets[i]
                    if (g > 0.0) {
                        goalDays++
                        positiveGoals.add(g)
                        val v = values[i]
                        if (v != null) {
                            scoredAny = true
                            if (v >= g) metCount++
                        }
                    }
                }
                daysMet = if (scoredAny) metCount else 0
                if (positiveGoals.size == 1) uniqueGoal = positiveGoals.first()
            }

            val dayStates = List(days.size) { i ->
                val v = values[i]
                if (dailyTargets != null) {
                    val g = dailyTargets[i]
                    when {
                        g == 0.0 -> if (v != null && v > 0.0) DayStatus.RECORDED else DayStatus.REST
                        v == null -> DayStatus.UNRECORDED
                        v >= g -> DayStatus.MET
                        else -> DayStatus.MISSED
                    }
                } else {
                    if (v == null) DayStatus.UNRECORDED else DayStatus.RECORDED
                }
            }

            return HypothesisMetricSummary(
                key = key,
                name = name,
                unit = unit,
                summary = summary,
                summaryLabel = summaryLabel,
                value = summarized,
                formattedValue = formatMetricValue(summarized, unit),
                daysMet = daysMet,
                goalDays = goalDays,
                formattedGoal = if (uniqueGoal != null) formatMetricValue(uniqueGoal, unit) else "",
                formattedTarget = if (target != null) formatMetricValue(target, unit) else "",
                dayLabels = days,
                dayStates = dayStates,
            )
        }

        private fun parseDailyTarget(metricObj: JSONObject, count: Int): List<Double>? {
            if (!metricObj.has("dailyTarget") || metricObj.isNull("dailyTarget")) return null
            val raw = metricObj.opt("dailyTarget")
            return when (raw) {
                is Number -> List(count) { raw.toDouble() }
                is JSONArray -> if (raw.length() == count) {
                    List(count) { idx -> raw.optDouble(idx, 0.0) }
                } else {
                    null
                }
                else -> null
            }
        }

        private fun summarize(values: List<Double?>, summary: String): Double? {
            val readings = values.filterNotNull()
            if (readings.isEmpty()) return null
            return when (summary) {
                "last" -> readings.last()
                "mean" -> {
                    val mean = readings.sum() / readings.size
                    val allInt = readings.all { abs(it - it.roundToLong()) < 1e-9 }
                    if (allInt) (mean * 10.0).roundToInt() / 10.0 else mean
                }
                else -> readings.sum()
            }
        }
    }
}
