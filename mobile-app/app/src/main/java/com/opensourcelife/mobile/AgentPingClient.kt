package com.opensourcelife.mobile

import org.json.JSONArray
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder
import java.time.Instant

data class DevicePing(
    val id: String,
    val title: String,
    val message: String = "",
    val caller: String = "AI Agent",
    val mode: String = MODE_RING,
    val sound: String = SOUND_ALARM,
    val loud: Boolean = true,
    val durationSeconds: Int = 60,
    val targetDevices: List<String> = emptyList(),
    val status: String = STATUS_RINGING,
    val active: Boolean = true,
    val createdEpochMs: Long = System.currentTimeMillis(),
    val expiresEpochMs: Long = 0L,
    val isTest: Boolean = false,
) {
    fun matchesDevice(candidates: Collection<String>): Boolean {
        if (targetDevices.isEmpty()) return true
        val normalizedCandidates = candidates
            .map { it.trim().lowercase() }
            .filter { it.isNotEmpty() }
        if (normalizedCandidates.isEmpty()) return false
        return targetDevices.any { rawTarget ->
            val target = rawTarget.trim().lowercase()
            target.isNotEmpty() && normalizedCandidates.any { candidate ->
                candidate == target || candidate.contains(target) || target.contains(candidate)
            }
        }
    }

    fun remainingDurationMs(nowMs: Long = System.currentTimeMillis()): Long {
        if (status != STATUS_RINGING || !active) return 0L
        val configuredMs = maxOf(3, durationSeconds) * 1_000L
        if (expiresEpochMs <= 0L) return configuredMs
        val untilExpiry = expiresEpochMs - nowMs
        if (untilExpiry <= 0L) return 0L
        return minOf(configuredMs, untilExpiry)
    }

    companion object {
        const val MODE_RING = "ring"
        const val MODE_PING = "ping"
        const val SOUND_ALARM = "alarm"
        const val SOUND_RINGTONE = "ringtone"
        const val SOUND_NOTIFICATION = "notification"
        const val STATUS_RINGING = "ringing"
        const val STATUS_ACKNOWLEDGED = "acknowledged"
        const val STATUS_DISMISSED = "dismissed"
        const val STATUS_CANCELLED = "cancelled"

        fun parse(json: JSONObject): DevicePing? {
            val id = json.optString("id").trim()
            if (id.isEmpty()) return null
            val createdMs = runCatching { Instant.parse(json.optString("created_at").trim()).toEpochMilli() }
                .getOrDefault(System.currentTimeMillis())
            val expiresMs = runCatching { Instant.parse(json.optString("expires_at").trim()).toEpochMilli() }
                .getOrDefault(0L)
            val targetsArr = json.optJSONArray("target_devices") ?: JSONArray()
            val targets = (0 until targetsArr.length()).mapNotNull { i ->
                targetsArr.optString(i).trim().takeIf { it.isNotEmpty() }
            }
            val mode = json.optString("mode", MODE_RING).trim().ifEmpty { MODE_RING }
            val defaultDur = if (mode == MODE_PING) 10 else 60
            return DevicePing(
                id = id,
                title = json.optString("title", "AI Agent Call").trim().ifEmpty { "AI Agent Call" },
                message = json.optString("message").trim(),
                caller = json.optString("caller", "AI Agent").trim().ifEmpty { "AI Agent" },
                mode = mode,
                sound = json.optString("sound", SOUND_ALARM).trim().ifEmpty { SOUND_ALARM },
                loud = json.optBoolean("loud", true),
                durationSeconds = json.optInt("duration_seconds", defaultDur).coerceIn(3, 300),
                targetDevices = targets,
                status = json.optString("status", STATUS_RINGING).trim().ifEmpty { STATUS_RINGING },
                active = json.optBoolean("active", false),
                createdEpochMs = createdMs,
                expiresEpochMs = expiresMs,
            )
        }
    }
}

data class ActivePingsResult(
    val items: List<DevicePing>,
    val nodeId: String = "",
    val nodeName: String = "",
)

class AgentPingClient(
    private val origin: String,
    private val token: String,
    private val openConnection: (URL) -> HttpURLConnection = { it.openConnection() as HttpURLConnection },
) {
    private val api = ServerClient(origin, token, openConnection)

    fun fetchActivePings(): ActivePingsResult {
        val json = api.request("/api/v1/pings?active=true&limit=20").json
        val arr = json.optJSONArray("items") ?: JSONArray()
        val items = (0 until arr.length()).mapNotNull { i ->
            arr.optJSONObject(i)?.let(DevicePing::parse)
        }
        return ActivePingsResult(
            items = items,
            nodeId = json.optString("node_id").trim(),
            nodeName = json.optString("node_name").trim(),
        )
    }

    fun respond(pingId: String, status: String, device: String, note: String = ""): DevicePing? {
        val encoded = URLEncoder.encode(pingId, "UTF-8").replace("+", "%20")
        val body = JSONObject()
            .put("status", status)
            .apply {
                if (device.isNotBlank()) put("device", device.trim())
                if (note.isNotBlank()) put("note", note.trim())
            }
        val json = api.request("/api/v1/pings/$encoded/respond", body).json
        return DevicePing.parse(json)
    }
}
