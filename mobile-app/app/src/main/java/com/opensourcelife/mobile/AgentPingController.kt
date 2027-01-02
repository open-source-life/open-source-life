package com.opensourcelife.mobile

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.media.AudioAttributes
import android.media.AudioFocusRequest
import android.media.AudioFormat
import android.media.AudioManager
import android.media.AudioTrack
import android.media.ToneGenerator
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.PowerManager
import android.os.VibrationEffect
import android.os.Vibrator
import android.os.VibratorManager
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat
import java.util.UUID
import java.util.concurrent.CopyOnWriteArraySet
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.math.roundToInt

/**
 * Coordinates loud AI-agent call/ping playback (alarm stream + volume boost/restore + vibration +
 * wake lock), high-priority full-screen notifications, cross-device remote cancellation, and
 * user acknowledgement/dismissal.
 */
object AgentPingController {
    const val CHANNEL_ID = "agent_ping_alerts"
    private const val LEGACY_CHANNEL_ID = "agent_loud_ping"
    const val NOTIFICATION_ID = 1002
    const val ACTION_SELECT_OPTION = "com.opensourcelife.mobile.ping.SELECT_OPTION"
    const val ACTION_ACKNOWLEDGE = "com.opensourcelife.mobile.ping.ACKNOWLEDGE"
    const val ACTION_DISMISS = "com.opensourcelife.mobile.ping.DISMISS"
    const val EXTRA_PING_ID = "ping_id"
    const val EXTRA_OPTION = "option"

    private const val PREFS_NAME = "agent_pings"
    private const val KEY_ENABLED = "enabled"
    private const val KEY_HANDLED_IDS = "handled_ids"
    private const val MAX_HANDLED_IDS = 64

    interface RingerPlayer {
        fun start(context: Context, ping: DevicePing, durationMs: Long)
        fun stop()
    }

    private val lock = Any()
    private val mainHandler = Handler(Looper.getMainLooper())
    private val io = Executors.newSingleThreadExecutor { r ->
        Thread(r, "osl-agent-ping").apply { isDaemon = true }
    }
    private val listeners = CopyOnWriteArraySet<(DevicePing?) -> Unit>()

    @Volatile private var activePing: DevicePing? = null
    @Volatile private var activeDurationMs: Long = 0L
    @Volatile private var activeStopDeadlineMs: Long = 0L
    private var autoStopRunnable: Runnable? = null

    @Volatile internal var ringerPlayer: RingerPlayer = AndroidRingerPlayer()

    fun currentPing(): DevicePing? = activePing
    fun activeDurationMs(): Long = activeDurationMs
    fun stopDeadlineMs(): Long = activeStopDeadlineMs

    fun addListener(listener: (DevicePing?) -> Unit) {
        listeners.add(listener)
    }

    fun removeListener(listener: (DevicePing?) -> Unit) {
        listeners.remove(listener)
    }

    private fun notifyListeners(ping: DevicePing?) {
        val dispatch = {
            for (listener in listeners) listener(ping)
        }
        if (Looper.myLooper() == Looper.getMainLooper()) dispatch() else mainHandler.post(dispatch)
    }

    fun isEnabled(context: Context): Boolean =
        context.applicationContext
            .getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            .getBoolean(KEY_ENABLED, true)

    fun setEnabled(context: Context, enabled: Boolean) {
        context.applicationContext
            .getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            .edit()
            .putBoolean(KEY_ENABLED, enabled)
            .commit()
        if (!enabled) {
            stopRinging(context, markHandled = false)
        }
    }

    fun canPostAlertNotifications(context: Context): Boolean {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            return false
        }
        val manager = context.getSystemService(NotificationManager::class.java) ?: return true
        if (!manager.areNotificationsEnabled()) return false
        val channel = manager.getNotificationChannel(CHANNEL_ID)
        return channel == null || channel.importance != NotificationManager.IMPORTANCE_NONE
    }

    fun canUseFullScreenIntent(context: Context): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.UPSIDE_DOWN_CAKE) return true
        val manager = context.getSystemService(NotificationManager::class.java) ?: return false
        return runCatching { manager.canUseFullScreenIntent() }.getOrDefault(false)
    }

    fun ensureChannel(context: Context) {
        val manager = context.getSystemService(NotificationManager::class.java) ?: return
        // Replace legacy silent channel (sound=null, vibration=false) which Android/One UI
        // classified as Silent and wearable bridges like Mi Fitness could suppress.
        manager.deleteNotificationChannel(LEGACY_CHANNEL_ID)
        val channel = NotificationChannel(
            CHANNEL_ID,
            context.getString(R.string.agent_ping_channel_name),
            NotificationManager.IMPORTANCE_HIGH,
        ).apply {
            description = context.getString(R.string.agent_ping_channel_desc)
            lockscreenVisibility = Notification.VISIBILITY_PUBLIC
            setBypassDnd(true)
            // Keep channel audio silent so our USAGE_ALARM crescendo preserves its 3s silent
            // lead-in, while enabling a short channel vibration so Android/One UI classify the
            // channel as alerting (not Silent) and wearable bridges like Mi Fitness forward it.
            setSound(null, null)
            enableVibration(true)
            vibrationPattern = longArrayOf(0L, 120L)
            enableLights(true)
            setShowBadge(true)
        }
        manager.createNotificationChannel(channel)
    }

    internal fun isHandled(context: Context, pingId: String): Boolean {
        val raw = context.applicationContext
            .getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            .getString(KEY_HANDLED_IDS, "")
            .orEmpty()
        if (raw.isEmpty()) return false
        return raw.split('\n').any { it == pingId }
    }

    internal fun markHandled(context: Context, pingId: String) {
        if (pingId.isBlank()) return
        val prefs = context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        synchronized(lock) {
            val current = prefs.getString(KEY_HANDLED_IDS, "").orEmpty()
                .split('\n')
                .filter { it.isNotBlank() && it != pingId }
                .toMutableList()
            current.add(pingId)
            val trimmed = if (current.size > MAX_HANDLED_IDS) current.takeLast(MAX_HANDLED_IDS) else current
            prefs.edit().putString(KEY_HANDLED_IDS, trimmed.joinToString("\n")).commit()
        }
    }

    internal fun clearStateForTest(context: Context) {
        stopRinging(context, markHandled = false)
        context.applicationContext
            .getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            .edit()
            .clear()
            .commit()
    }

    fun deviceNameCandidates(context: Context, nodeId: String = "", nodeName: String = ""): List<String> {
        val config = ServerConfig(context.applicationContext)
        return listOfNotNull(
            Build.MODEL?.trim(),
            Build.DEVICE?.trim(),
            Build.PRODUCT?.trim(),
            config.deviceId.trim(),
            nodeId.trim(),
            nodeName.trim(),
        ).filter { it.isNotEmpty() }.distinct()
    }

    /**
     * Reconciles the currently active server pings with local playback state.
     * - Starts ringing for any new unhandled active ping matching this device.
     * - Immediately stops ringing if the currently active ping was dismissed/acknowledged on
     *   another device or cancelled by the agent.
     */
    fun syncActivePings(
        context: Context,
        activePings: List<DevicePing>,
        deviceNames: Collection<String> = deviceNameCandidates(context),
        nowMs: Long = System.currentTimeMillis(),
    ) {
        val appContext = context.applicationContext
        val matching = activePings.filter { ping ->
            ping.active &&
                ping.status == DevicePing.STATUS_RINGING &&
                ping.remainingDurationMs(nowMs) > 0L &&
                ping.matchesDevice(deviceNames)
        }
        val current = activePing
        if (current != null && !current.isTest && matching.none { it.id == current.id }) {
            stopRinging(appContext, markHandled = true)
        }
        if (!isEnabled(appContext)) return

        val next = matching.firstOrNull { !isHandled(appContext, it.id) } ?: return
        if (activePing?.id == next.id) return
        startRinging(appContext, next, nowMs)
    }

    fun triggerTestPing(context: Context) {
        val appContext = context.applicationContext
        val now = System.currentTimeMillis()
        val testPing = DevicePing(
            id = "test-${UUID.randomUUID()}",
            title = appContext.getString(R.string.agent_ping_test_title),
            message = appContext.getString(R.string.agent_ping_test_message),
            options = listOf(
                appContext.getString(R.string.agent_ping_test_option_good),
                appContext.getString(R.string.agent_ping_test_option_later),
            ),
            caller = appContext.getString(R.string.app_name),
            mode = DevicePing.MODE_RING,
            sound = DevicePing.SOUND_ALARM,
            loud = true,
            durationSeconds = 60,
            status = DevicePing.STATUS_RINGING,
            active = true,
            createdEpochMs = now,
            expiresEpochMs = now + 65_000L,
            isTest = true,
        )
        startRinging(appContext, testPing, now)
    }

    fun startRinging(
        context: Context,
        ping: DevicePing,
        nowMs: Long = System.currentTimeMillis(),
    ) {
        val appContext = context.applicationContext
        val durationMs = ping.remainingDurationMs(nowMs)
        if (durationMs <= 0L) return

        synchronized(lock) {
            autoStopRunnable?.let { mainHandler.removeCallbacks(it) }
            autoStopRunnable = null
            runCatching { ringerPlayer.stop() }

            activePing = ping
            activeDurationMs = durationMs
            activeStopDeadlineMs = nowMs + durationMs

            val stopTask = Runnable {
                stopRinging(appContext, markHandled = true)
            }
            autoStopRunnable = stopTask
            mainHandler.postDelayed(stopTask, durationMs)
            runCatching { ringerPlayer.start(appContext, ping, durationMs) }
        }

        ensureChannel(appContext)
        postNotification(appContext, ping, nowMs)
        notifyListeners(ping)
    }

    fun stopRinging(context: Context, markHandled: Boolean = true) {
        val appContext = context.applicationContext
        val previous: DevicePing?
        synchronized(lock) {
            previous = activePing
            activePing = null
            activeDurationMs = 0L
            activeStopDeadlineMs = 0L
            autoStopRunnable?.let { mainHandler.removeCallbacks(it) }
            autoStopRunnable = null
            runCatching { ringerPlayer.stop() }
        }
        if (markHandled && previous != null && !previous.isTest) {
            markHandled(appContext, previous.id)
        }
        runCatching {
            appContext.getSystemService(NotificationManager::class.java)?.cancel(NOTIFICATION_ID)
        }
        if (previous != null) {
            notifyListeners(null)
        }
    }

    fun respond(
        context: Context,
        pingId: String,
        status: String,
        selectedOption: String = "",
        note: String = "",
    ) {
        val appContext = context.applicationContext
        val targetId = pingId.trim().ifEmpty { activePing?.id.orEmpty() }
        val isTest = activePing?.id == targetId && activePing?.isTest == true || targetId.startsWith("test-")
        if (targetId.isNotEmpty() && !isTest) {
            markHandled(appContext, targetId)
        }
        stopRinging(appContext, markHandled = !isTest)
        if (targetId.isEmpty() || isTest) return

        io.execute {
            val config = ServerConfig(appContext)
            if (config.useLocalNode && LocalNodeManager.isAvailable(appContext) && (!LocalNodeManager.isRunning() || !config.paired)) {
                runCatching { LocalNodeManager.ensureRunning(appContext) }
            }
            val snap = config.snapshot()
            if (snap.token.isBlank()) return@execute
            val deviceLabel = (Build.MODEL ?: "Android").trim().ifEmpty { "Android" }
            runCatching {
                AgentPingClient(snap.origin, snap.token).respond(targetId, status, deviceLabel, selectedOption, note)
            }
        }
    }

    fun refreshFromServer(context: Context) {
        val appContext = context.applicationContext
        io.execute {
            val config = ServerConfig(appContext)
            if (config.useLocalNode && LocalNodeManager.isAvailable(appContext) && (!LocalNodeManager.isRunning() || !config.paired)) {
                runCatching { LocalNodeManager.ensureRunning(appContext) }
            }
            val snap = config.snapshot()
            if (snap.token.isBlank()) return@execute
            runCatching {
                AgentPingClient(snap.origin, snap.token).fetchActivePings()
            }.onSuccess { res ->
                val names = deviceNameCandidates(appContext, res.nodeId, res.nodeName)
                syncActivePings(appContext, res.items, names)
            }
        }
    }

    fun buildNotification(
        context: Context,
        ping: DevicePing,
        nowMs: Long = System.currentTimeMillis(),
    ): Notification {
        val fullScreenIntent = AgentPingActivity.createIntent(context, ping.id)
        val fullScreenPending = PendingIntent.getActivity(
            context,
            20,
            fullScreenIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        val dismissPending = actionPendingIntent(context, ACTION_DISMISS, ping.id, 22)

        val callerTitle = ping.caller.ifBlank { context.getString(R.string.app_name) }
        val promptText = ping.displayPrompt().ifBlank { context.getString(R.string.agent_ping_default_body) }
        val ticker = "$callerTitle — $promptText"

        // Keep calling/timer alerts non-ongoing, non-local, and categorized as reminders so
        // smartwatch & fitness band companion apps (e.g. Mi Fitness) forward every alert
        // reliably instead of dropping FLAG_ONGOING_EVENT or non-telephony CATEGORY_CALL items.
        val builder = NotificationCompat.Builder(context, CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_agent_call)
            .setContentTitle(callerTitle)
            .setContentText(promptText)
            .setTicker(ticker)
            .setStyle(NotificationCompat.BigTextStyle().bigText(promptText))
            .setColor(context.getColor(R.color.timer_notification_accent))
            .setCategory(NotificationCompat.CATEGORY_REMINDER)
            .setPriority(NotificationCompat.PRIORITY_MAX)
            .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)
            .setOngoing(false)
            .setAutoCancel(false)
            .setLocalOnly(false)
            .setOnlyAlertOnce(false)
            .setShowWhen(true)
            .setWhen(nowMs)
            .setContentIntent(fullScreenPending)
            .setFullScreenIntent(fullScreenPending, true)
            .setDeleteIntent(dismissPending)

        val actionPath = ping.safeActionPath()
        ping.resolvedOptions().take(3).forEachIndexed { index, option ->
            val optionPending = if (index == 0 && actionPath != null) {
                PendingIntent.getActivity(
                    context,
                    30 + index,
                    MainActivity.createPingActionIntent(context, ping.id, option, actionPath),
                    PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
                )
            } else {
                selectOptionPendingIntent(context, ping.id, option, 30 + index)
            }
            builder.addAction(0, option, optionPending)
        }

        return builder.build()
    }

    private fun postNotification(context: Context, ping: DevicePing, nowMs: Long) {
        if (!canPostAlertNotifications(context)) return
        val manager = context.getSystemService(NotificationManager::class.java) ?: return
        runCatching {
            // Cancel first so Android always emits a fresh onNotificationPosted event to
            // companion listeners (e.g. Mi Fitness) across repeated interval timer cycles.
            manager.cancel(NOTIFICATION_ID)
            manager.notify(NOTIFICATION_ID, buildNotification(context, ping, nowMs))
        }
    }

    private fun selectOptionPendingIntent(
        context: Context,
        pingId: String,
        option: String,
        requestCode: Int,
    ): PendingIntent {
        val intent = Intent(context, AgentPingActionReceiver::class.java)
            .setAction(ACTION_SELECT_OPTION)
            .setPackage(context.packageName)
            .putExtra(EXTRA_PING_ID, pingId)
            .putExtra(EXTRA_OPTION, option)
        return PendingIntent.getBroadcast(
            context,
            requestCode,
            intent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
    }

    private fun actionPendingIntent(context: Context, action: String, pingId: String, requestCode: Int): PendingIntent {
        val intent = Intent(context, AgentPingActionReceiver::class.java)
            .setAction(action)
            .setPackage(context.packageName)
            .putExtra(EXTRA_PING_ID, pingId)
        return PendingIntent.getBroadcast(
            context,
            requestCode,
            intent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
    }
}

class AgentPingActionReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val pingId = intent.getStringExtra(AgentPingController.EXTRA_PING_ID).orEmpty()
        when (intent.action) {
            AgentPingController.ACTION_SELECT_OPTION -> {
                val option = intent.getStringExtra(AgentPingController.EXTRA_OPTION).orEmpty()
                AgentPingController.respond(
                    context = context,
                    pingId = pingId,
                    status = DevicePing.STATUS_ACKNOWLEDGED,
                    selectedOption = option,
                )
            }
            AgentPingController.ACTION_ACKNOWLEDGE ->
                AgentPingController.respond(context, pingId, DevicePing.STATUS_ACKNOWLEDGED)
            AgentPingController.ACTION_DISMISS ->
                AgentPingController.respond(context, pingId, DevicePing.STATUS_DISMISSED)
        }
    }
}

private class AndroidRingerPlayer : AgentPingController.RingerPlayer {
    private val lock = Any()
    private val mainHandler = Handler(Looper.getMainLooper())
    private var audioTrack: AudioTrack? = null
    private var audioManager: AudioManager? = null
    private var focusRequest: AudioFocusRequest? = null
    private var vibrator: Vibrator? = null
    private var delayedVibration: Runnable? = null
    private var wakeLock: PowerManager.WakeLock? = null
    private var previousAlarmVolume: Int? = null
    private val stopFlag = AtomicBoolean(false)
    private var playbackThread: Thread? = null

    override fun start(context: Context, ping: DevicePing, durationMs: Long) {
        synchronized(lock) {
            stopLocked()
            val appContext = context.applicationContext
            acquireWakeLockLocked(appContext, durationMs + 5_000L)

            val useAlarmStream = ping.loud || ping.sound == DevicePing.SOUND_ALARM
            val usage = if (useAlarmStream) AudioAttributes.USAGE_ALARM else AudioAttributes.USAGE_NOTIFICATION
            val attrs = AudioAttributes.Builder()
                .setUsage(usage)
                .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION)
                .build()

            val am = appContext.getSystemService(AudioManager::class.java)
            audioManager = am
            if (am != null) {
                if (ping.loud) {
                    prepareLoudAlarmHeadroomLocked(am)
                }
                val req = AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN_TRANSIENT)
                    .setAudioAttributes(attrs)
                    .setAcceptsDelayedFocusGain(false)
                    .setWillPauseWhenDucked(false)
                    .build()
                focusRequest = req
                runCatching { am.requestAudioFocus(req) }
            }

            val rampMs = AgentPingTone.rampDurationMs(durationMs)
            val startedTrack = startHarmonicChimeLocked(attrs, rampMs, useAlarmStream)
            if (!startedTrack) {
                startFallbackToneLocked(useAlarmStream)
            }
            startVibrationLocked(appContext, attrs)
        }
    }

    override fun stop() {
        synchronized(lock) {
            stopLocked()
        }
    }

    /**
     * Raises STREAM_ALARM headroom while PCM playback starts strictly at 0.0, so the
     * sample-accurate crescendo glides smoothly from silence (0) up to full loud volume
     * with zero sudden pop and restores the user's alarm volume on stop.
     */
    private fun prepareLoudAlarmHeadroomLocked(am: AudioManager) {
        runCatching {
            val maxVol = am.getStreamMaxVolume(AudioManager.STREAM_ALARM)
            val currentVol = am.getStreamVolume(AudioManager.STREAM_ALARM)
            val targetVol = maxOf(1, (maxVol * 0.90f).roundToInt())
            if (maxVol > 0 && currentVol < targetVol) {
                previousAlarmVolume = currentVol
                am.setStreamVolume(AudioManager.STREAM_ALARM, targetVol, 0)
            }
        }
    }

    private fun startHarmonicChimeLocked(attrs: AudioAttributes, rampMs: Long, useAlarmStream: Boolean): Boolean {
        val sampleRate = AgentPingTone.SAMPLE_RATE
        val minBufBytes = AudioTrack.getMinBufferSize(
            sampleRate,
            AudioFormat.CHANNEL_OUT_MONO,
            AudioFormat.ENCODING_PCM_16BIT,
        )
        if (minBufBytes <= 0) return false
        val chunkSamples = sampleRate / 20 // 50ms chunks
        val bufferBytes = maxOf(minBufBytes, chunkSamples * 2 * 4)

        val track = runCatching {
            AudioTrack.Builder()
                .setAudioAttributes(attrs)
                .setAudioFormat(
                    AudioFormat.Builder()
                        .setEncoding(AudioFormat.ENCODING_PCM_16BIT)
                        .setSampleRate(sampleRate)
                        .setChannelMask(AudioFormat.CHANNEL_OUT_MONO)
                        .build(),
                )
                .setBufferSizeInBytes(bufferBytes)
                .setTransferMode(AudioTrack.MODE_STREAM)
                .build()
        }.getOrNull() ?: return false

        if (track.state != AudioTrack.STATE_INITIALIZED) {
            runCatching { track.release() }
            return false
        }

        audioTrack = track
        stopFlag.set(false)
        val t = Thread({
            val chunk = ShortArray(chunkSamples)
            var sampleCursor = 0L
            try {
                track.play()
                while (!stopFlag.get()) {
                    AgentPingTone.fillPcmChunk(
                        out = chunk,
                        startSampleIndex = sampleCursor,
                        rampDurationMs = rampMs,
                        peakGain = if (useAlarmStream) 1.0f else 0.85f,
                    )
                    val written = track.write(chunk, 0, chunk.size, AudioTrack.WRITE_BLOCKING)
                    if (written < 0) break
                    sampleCursor += written
                }
            } catch (_: Throwable) {
                // Playback interrupted or audio device changed.
            } finally {
                runCatching { track.pause() }
                runCatching { track.flush() }
                runCatching { track.stop() }
                runCatching { track.release() }
            }
        }, "osl-ping-chime").apply {
            isDaemon = true
            start()
        }
        playbackThread = t
        return true
    }

    private fun startFallbackToneLocked(useAlarmStream: Boolean) {
        stopFlag.set(false)
        val stream = if (useAlarmStream) AudioManager.STREAM_ALARM else AudioManager.STREAM_NOTIFICATION
        val t = Thread({
            try {
                Thread.sleep(AgentPingTone.SILENT_LEAD_IN_MS)
            } catch (_: InterruptedException) {
                return@Thread
            }
            var step = 0
            while (!stopFlag.get()) {
                val vol = minOf(100, 4 + step * 2)
                val gen = runCatching { ToneGenerator(stream, vol) }.getOrNull() ?: break
                try {
                    runCatching { gen.startTone(ToneGenerator.TONE_PROP_BEEP2, 450) }
                    try {
                        Thread.sleep(AgentPingTone.LOOP_DURATION_MS)
                    } catch (_: InterruptedException) {
                        break
                    }
                } finally {
                    runCatching { gen.stopTone() }
                    runCatching { gen.release() }
                }
                step++
            }
        }, "osl-ping-tone").apply {
            isDaemon = true
            start()
        }
        playbackThread = t
    }

    private fun startVibrationLocked(context: Context, attrs: AudioAttributes) {
        val vib = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            context.getSystemService(VibratorManager::class.java)?.defaultVibrator
        } else {
            @Suppress("DEPRECATION")
            context.getSystemService(Vibrator::class.java)
        } ?: return
        if (!vib.hasVibrator()) return
        vibrator = vib
        // Delay repeating alarm vibration until the 3s silent lead-in finishes so it never
        // collides with the initial notification channel vibration and stays in sync with the chime.
        val task = Runnable {
            synchronized(lock) {
                if (stopFlag.get() || vibrator !== vib) return@synchronized
                val pattern = longArrayOf(0L, 250L, 2_150L)
                val effect = VibrationEffect.createWaveform(pattern, 0)
                runCatching {
                    @Suppress("DEPRECATION")
                    vib.vibrate(effect, attrs)
                }
            }
        }
        delayedVibration = task
        mainHandler.postDelayed(task, AgentPingTone.SILENT_LEAD_IN_MS)
    }

    private fun acquireWakeLockLocked(context: Context, timeoutMs: Long) {
        val pm = context.getSystemService(PowerManager::class.java) ?: return
        runCatching {
            val wl = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "opensourcelife:agent_ping")
            wl.setReferenceCounted(false)
            wl.acquire(timeoutMs.coerceIn(5_000L, 310_000L))
            wakeLock = wl
        }
    }

    private fun stopLocked() {
        stopFlag.set(true)
        audioTrack?.let { tr ->
            runCatching { tr.pause() }
            runCatching { tr.flush() }
            runCatching { tr.stop() }
        }
        audioTrack = null
        playbackThread?.interrupt()
        playbackThread = null

        delayedVibration?.let { mainHandler.removeCallbacks(it) }
        delayedVibration = null
        vibrator?.let { v -> runCatching { v.cancel() } }
        vibrator = null

        val am = audioManager
        if (am != null) {
            focusRequest?.let { req -> runCatching { am.abandonAudioFocusRequest(req) } }
            previousAlarmVolume?.let { prev ->
                runCatching { am.setStreamVolume(AudioManager.STREAM_ALARM, prev, 0) }
            }
        }
        focusRequest = null
        previousAlarmVolume = null
        audioManager = null

        wakeLock?.let { wl ->
            runCatching { if (wl.isHeld) wl.release() }
        }
        wakeLock = null
    }
}
