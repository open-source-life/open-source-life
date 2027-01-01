package com.opensourcelife.mobile

import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedReader
import java.io.InputStreamReader
import java.net.HttpURLConnection
import java.net.URL
import java.time.Instant
import java.time.ZoneId
import java.util.UUID
import java.util.concurrent.atomic.AtomicReference

enum class WatchEventKind {
    TIME_ENTRIES,
    HYPOTHESES,
    DEVICE_PINGS,
    MOOD,
}

data class TimerEntry(
    val id: String,
    val revision: String,
    val title: String,
    val project: String,
    val projectColor: String,
    val startEpochMs: Long,
    val endEpochMs: Long?,
) {
    val isRunning: Boolean get() = endEpochMs == null
    val displayLabel: String
        get() = when {
            title.isNotBlank() && project.isNotBlank() -> "$title · $project"
            title.isNotBlank() -> title
            project.isNotBlank() -> project
            else -> ""
        }
}

data class TimerState(
    val running: TimerEntry? = null,
    val latest: TimerEntry? = null,
    val todayCompletedMs: Long = 0L,
    val recentEntries: List<TimerEntry> = emptyList(),
) {
    fun todayTotalMs(nowMs: Long = System.currentTimeMillis()): Long {
        val r = running ?: return todayCompletedMs
        val zone = ZoneId.systemDefault()
        val dayStart = Instant.ofEpochMilli(nowMs).atZone(zone).toLocalDate().atStartOfDay(zone).toInstant().toEpochMilli()
        val effectiveStart = maxOf(r.startEpochMs, dayStart)
        val runningToday = maxOf(0L, nowMs - effectiveStart)
        return todayCompletedMs + runningToday
    }
}

class TimerSyncClient(
    private val origin: String,
    private val token: String,
    private val openConnection: (URL) -> HttpURLConnection = { it.openConnection() as HttpURLConnection },
) {
    private val api = ServerClient(origin, token, openConnection)
    private val activeStream = AtomicReference<HttpURLConnection?>(null)
    @Volatile private var lastEventId: String = ""

    fun fetchState(): TimerState {
        val json = api.request("/api/v1/timer").json
        return parseState(json)
    }

    fun fetchLatestMood(): LatestMoodState? {
        val json = api.request("/api/v1/collections/mood/items?limit=1").json
        val items = json.optJSONArray("items") ?: return null
        val first = items.optJSONObject(0) ?: return null
        val fields = first.optJSONObject("fields") ?: return null
        val emotion = fields.optString("emotion").trim().lowercase()
        val core = fields.optString("core").trim().lowercase()
        val ring = fields.optInt("ring", 1).coerceIn(1, 3)
        val rawTitle = fields.optString("title").trim()
        val title = rawTitle.ifBlank { emotion.replaceFirstChar { it.uppercase() } }
        if (title.isBlank()) return null
        return LatestMoodState(
            emotion = emotion,
            title = title,
            colorInt = moodColorFor(core, ring),
        )
    }

    fun startTimer(
        deviceId: String,
        title: String = "",
        project: String = "",
        projectColor: String = "",
        now: Instant = Instant.now(),
    ): TimerEntry {
        val command = JSONObject()
            .put("title", title.trim())
            .put("project", project.trim())
            .put("project_color", projectColor.trim())
            .put("start_time", now.toString())
        return requireNotNull(parseState(api.request("/api/v1/timer/start", command).json).running)
    }

    fun stopTimer(deviceId: String, knownRunning: TimerEntry? = null, now: Instant = Instant.now()): TimerState {
        val command = JSONObject().put("end_time", now.toString())
        knownRunning?.let { command.put("id", it.id).put("revision", it.revision) }
        return parseState(api.request("/api/v1/timer/stop", command).json)
    }

    fun updateTimer(
        deviceId: String,
        entry: TimerEntry,
        title: String,
        project: String = entry.project,
        projectColor: String = entry.projectColor,
        startEpochMs: Long = entry.startEpochMs,
        endEpochMs: Long? = entry.endEpochMs,
        now: Instant = Instant.now(),
    ): TimerEntry {
        val cleanTitle = title.trim()
        val cleanProject = project.trim()
        val cleanColor = if (cleanProject.isNotBlank()) projectColor.trim() else ""
        val clampedEnd = endEpochMs?.let { maxOf(startEpochMs, it) }
        val fields = JSONObject()
            .put("title", cleanTitle)
            .put("start_time", Instant.ofEpochMilli(startEpochMs).toString())
            .put("end_time", clampedEnd?.let { Instant.ofEpochMilli(it).toString() } ?: JSONObject.NULL)
            .put("project", cleanProject)
            .put("project_color", cleanColor)
        val res = submitOperation(
            deviceId = deviceId,
            kind = "item.update",
            itemId = entry.id,
            baseRevision = entry.revision,
            editedAt = now.toString(),
            payload = JSONObject().put("fields", fields),
        )
        return res.optJSONObject("item")?.let(::parseItem) ?: entry.copy(
            revision = res.optString("revision", entry.revision),
            title = cleanTitle,
            project = cleanProject,
            projectColor = cleanColor,
            startEpochMs = startEpochMs,
            endEpochMs = clampedEnd,
        )
    }

    fun deleteTimer(
        deviceId: String,
        entry: TimerEntry,
        now: Instant = Instant.now(),
    ): TimerState {
        submitOperation(
            deviceId = deviceId,
            kind = "item.delete",
            itemId = entry.id,
            baseRevision = entry.revision,
            editedAt = now.toString(),
            payload = JSONObject().put("confirmed", true),
        )
        return fetchState()
    }

    /** Connects to the server SSE invalidation stream and invokes [onTimeEvent] on time_entries changes. */
    fun watchEvents(shouldContinue: () -> Boolean, onTimeEvent: () -> Unit) {
        watchWidgetEvents(shouldContinue) { kind ->
            if (kind == WatchEventKind.TIME_ENTRIES) onTimeEvent()
        }
    }

    /** Connects to the server SSE invalidation stream and invokes [onEvent] on stopwatch or hypothesis changes. */
    fun watchWidgetEvents(shouldContinue: () -> Boolean, onEvent: (WatchEventKind) -> Unit) {
        if (lastEventId.isEmpty()) {
            runCatching {
                val boot = api.request("/api/v1/bootstrap").json
                val cursor = boot.optString("event_cursor").trim()
                if (cursor.isNotEmpty()) lastEventId = cursor
            }
        }
        val path = if (lastEventId.isNotEmpty()) "/api/v1/events?cursor=$lastEventId" else "/api/v1/events"
        val connection = openConnection(URL(origin + path))
        activeStream.set(connection)
        try {
            connection.instanceFollowRedirects = false
            connection.connectTimeout = 10_000
            connection.readTimeout = 45_000
            connection.requestMethod = "GET"
            connection.setRequestProperty("Accept", "text/event-stream")
            if (token.isNotEmpty()) connection.setRequestProperty("Authorization", "Bearer $token")
            if (lastEventId.isNotEmpty()) connection.setRequestProperty("Last-Event-ID", lastEventId)

            val status = connection.responseCode
            if (status !in 200..299) throw ServerException(status)

            BufferedReader(InputStreamReader(connection.inputStream, Charsets.UTF_8)).use { reader ->
                var eventName = ""
                var eventData = StringBuilder()
                while (shouldContinue()) {
                    val line = reader.readLine() ?: break
                    when {
                        line.startsWith("event:") -> eventName = line.substring(6).trim()
                        line.startsWith("id:") -> lastEventId = line.substring(3).trim()
                        line.startsWith("data:") -> {
                            if (eventData.isNotEmpty()) eventData.append('\n')
                            eventData.append(line.substring(5).trim())
                        }
                        line.isEmpty() -> {
                            val name = eventName
                            val raw = eventData.toString()
                            eventName = ""
                            eventData = StringBuilder()
                            if (name == "reset") {
                                lastEventId = ""
                                onEvent(WatchEventKind.TIME_ENTRIES)
                                onEvent(WatchEventKind.HYPOTHESES)
                                onEvent(WatchEventKind.DEVICE_PINGS)
                                onEvent(WatchEventKind.MOOD)
                                break
                            }
                            if (raw.isNotEmpty() && (name.isEmpty() || name == "invalidate")) {
                                when {
                                    isTimeEvent(raw) -> onEvent(WatchEventKind.TIME_ENTRIES)
                                    isMoodEvent(raw) -> onEvent(WatchEventKind.MOOD)
                                    isHypothesisEvent(raw) -> onEvent(WatchEventKind.HYPOTHESES)
                                    isDevicePingEvent(raw) -> onEvent(WatchEventKind.DEVICE_PINGS)
                                }
                            }
                        }
                    }
                }
            }
        } finally {
            activeStream.compareAndSet(connection, null)
            connection.disconnect()
        }
    }

    fun disconnectStream() {
        activeStream.getAndSet(null)?.disconnect()
    }

    private fun submitOperation(
        deviceId: String,
        kind: String,
        itemId: String,
        baseRevision: String,
        editedAt: String,
        payload: JSONObject,
    ): JSONObject {
        val op = JSONObject()
            .put("id", "op-${UUID.randomUUID()}")
            .put("device_id", deviceId)
            .put("kind", kind)
            .put("item_id", itemId)
            .put("base_revision", baseRevision)
            .put("schema_version", 1)
            .put("edited_at", editedAt)
            .put("dependencies", JSONArray())
            .put("payload", payload)
        return api.request("/api/v1/operations", op).json
    }

    companion object {
        const val STREAM_ID = "time_entries"


        fun formatElapsedClock(elapsedMs: Long): String {
            val totalSeconds = maxOf(0L, elapsedMs / 1000L)
            val hours = totalSeconds / 3600L
            val minutes = (totalSeconds % 3600L) / 60L
            val seconds = totalSeconds % 60L
            return String.format(java.util.Locale.US, "%d:%02d:%02d", hours, minutes, seconds)
        }

        fun parseState(json: JSONObject): TimerState {
            val recent = json.optJSONArray("recent") ?: JSONArray()
            return TimerState(
                running = json.optJSONObject("running")?.let(::parseEntry),
                latest = json.optJSONObject("latest")?.let(::parseEntry),
                todayCompletedMs = json.optLong("today_completed_seconds") * 1000L,
                recentEntries = (0 until recent.length()).mapNotNull { recent.optJSONObject(it)?.let(::parseEntry) },
            )
        }

        private fun parseEntry(item: JSONObject): TimerEntry? = parseFields(item, item)

        private fun parseItem(item: JSONObject): TimerEntry? {
            return parseFields(item, item.optJSONObject("fields") ?: return null)
        }

        private fun parseFields(item: JSONObject, fields: JSONObject): TimerEntry? {
            val startRaw = fields.optString("start_time").trim()
            if (startRaw.isEmpty()) return null
            val startMs = runCatching { Instant.parse(startRaw).toEpochMilli() }.getOrNull() ?: return null
            val endRaw = if (fields.isNull("end_time")) "" else fields.optString("end_time").trim()
            val endMs = if (endRaw.isEmpty()) null else runCatching {
                maxOf(startMs, Instant.parse(endRaw).toEpochMilli())
            }.getOrNull()
            return TimerEntry(
                id = item.optString("id"),
                revision = item.optString("revision"),
                title = fields.optString("title").trim(),
                project = fields.optString("project").trim(),
                projectColor = fields.optString("project_color").trim(),
                startEpochMs = startMs,
                endEpochMs = endMs,
            )
        }

        fun moodColorFor(core: String, ring: Int = 1): Int? {
            val palette = when (core.trim().lowercase()) {
                "joyful" -> intArrayOf(0xFFB45309.toInt(), 0xFFD97706.toInt(), 0xFFFDE68A.toInt())
                "powerful" -> intArrayOf(0xFF047857.toInt(), 0xFF10B981.toInt(), 0xFFA7F3D0.toInt())
                "peaceful" -> intArrayOf(0xFF0F766E.toInt(), 0xFF14B8A6.toInt(), 0xFF99F6E4.toInt())
                "sad" -> intArrayOf(0xFF1D4ED8.toInt(), 0xFF3B82F6.toInt(), 0xFFBFDBFE.toInt())
                "mad" -> intArrayOf(0xFFB91C1C.toInt(), 0xFFEF4444.toInt(), 0xFFFECACA.toInt())
                "scared" -> intArrayOf(0xFF6D28D9.toInt(), 0xFF8B5CF6.toInt(), 0xFFDDD6FE.toInt())
                else -> return null
            }
            return palette[(ring - 1).coerceIn(0, 2)]
        }

        fun isTimeEvent(rawData: String): Boolean {
            val obj = runCatching { JSONObject(rawData) }.getOrNull() ?: return false
            return obj.optString("stream_id") == STREAM_ID
        }

        fun isHypothesisEvent(rawData: String): Boolean {
            val obj = runCatching { JSONObject(rawData) }.getOrNull() ?: return false
            if (obj.optString("stream_id") == "hypotheses") return true
            return obj.optString("kind") == "preferences.update" && obj.optString("item_id") == "journal"
        }

        fun isDevicePingEvent(rawData: String): Boolean {
            val obj = runCatching { JSONObject(rawData) }.getOrNull() ?: return false
            return obj.optString("kind") == "device.ping"
        }

        fun isMoodEvent(rawData: String): Boolean {
            val obj = runCatching { JSONObject(rawData) }.getOrNull() ?: return false
            return obj.optString("stream_id") == "mood"
        }
    }
}
