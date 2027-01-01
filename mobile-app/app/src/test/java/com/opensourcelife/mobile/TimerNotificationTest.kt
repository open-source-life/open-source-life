package com.opensourcelife.mobile

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.Intent
import android.content.pm.ServiceInfo
import android.graphics.Color
import androidx.core.graphics.ColorUtils
import androidx.test.core.app.ApplicationProvider
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.time.Instant

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class TimerNotificationTest {
    private class MockConnection(
        url: URL,
        private val status: Int = 200,
        private val response: ByteArray = "{}".toByteArray(),
    ) : HttpURLConnection(url) {
        val body = ByteArrayOutputStream()
        override fun connect() {}
        override fun disconnect() {}
        override fun usingProxy() = false
        override fun getResponseCode() = status
        override fun getInputStream() = ByteArrayInputStream(response)
        override fun getOutputStream() = body
    }

    @Test fun parsesRunningAndLatestEntries() {
        val payload = JSONObject("""{
            "running":{"id":"t-run","title":"Deep focus","project":"open-source-life","start_time":"2026-12-27T07:00:00Z"},
            "latest":{"id":"t-done","title":"Design review","project":"Health","start_time":"2026-12-27T05:00:00Z","end_time":"2026-12-27T06:00:00Z"}
        }""")
        val state = TimerSyncClient.parseState(payload)
        assertEquals("t-run", state.running?.id)
        assertEquals("Deep focus", state.running?.title)
        assertEquals("open-source-life", state.running?.project)
        assertNull(state.running?.endEpochMs)
        assertEquals("t-done", state.latest?.id)
        assertEquals("Design review · Health", state.latest?.displayLabel)
    }

    @Test fun startStopsExistingTimerAndCreatesNewOne() {
        val requests = mutableListOf<Pair<String, MockConnection>>()
        val client = TimerSyncClient("https://example.test", "secret-token") { url ->
            val bytes = """{"running":{"id":"timer","title":"Writing","project":"Blog","start_time":"2026-12-27T07:30:00Z"}}""".toByteArray()
            MockConnection(url, 200, bytes).also { requests.add(url.path to it) }
        }
        val now = Instant.parse("2026-12-27T07:30:00Z")
        val created = client.startTimer("dev-1", title = "Writing", project = "Blog", now = now)
        assertEquals("Writing", created.title)
        assertEquals("Blog", created.project)
        assertNull(created.endEpochMs)
        assertEquals("/api/v1/timer/start", requests.single().first)
        val fields = JSONObject(requests.single().second.body.toString("UTF-8"))
        assertEquals("Writing", fields.getString("title"))
        assertEquals("Blog", fields.getString("project"))
    }

    @Test fun sseWatcherFiresOnlyForTimeEntries() {
        val sseStream = ("""
            : connected

            event: ping
            data: {}

            id: 1
            event: invalidate
            data: {"stream_id":"notes","kind":"item.create"}

            id: 2
            event: invalidate
            data: {"stream_id":"time_entries","kind":"item.update"}
        """.trimIndent() + "\n\n").toByteArray()

        var hits = 0
        val client = TimerSyncClient("https://example.test", "secret-token") { url ->
            MockConnection(url, 200, sseStream)
        }
        client.watchEvents(shouldContinue = { true }) { hits++ }
        assertEquals(1, hits)
    }

    @Test fun sseWatcherRefreshesAllStreamsOnResetEvent() {
        val sseStream = ("""
            : connected

            event: reset
            data: {}
        """.trimIndent() + "\n\n").toByteArray()

        val seen = mutableListOf<WatchEventKind>()
        val client = TimerSyncClient("https://example.test", "secret-token") { url ->
            MockConnection(url, 200, sseStream)
        }
        client.watchWidgetEvents(shouldContinue = { true }) { seen.add(it) }
        assertEquals(
            listOf(
                WatchEventKind.TIME_ENTRIES,
                WatchEventKind.HYPOTHESES,
                WatchEventKind.DEVICE_PINGS,
                WatchEventKind.MOOD,
            ),
            seen,
        )
    }

    @Test fun sseWatcherFiresForMoodEvent() {
        val sseStream = ("""
            : connected

            id: 3
            event: invalidate
            data: {"stream_id":"mood","kind":"item.create"}
        """.trimIndent() + "\n\n").toByteArray()

        val seen = mutableListOf<WatchEventKind>()
        val client = TimerSyncClient("https://example.test", "secret-token") { url ->
            MockConnection(url, 200, sseStream)
        }
        client.watchWidgetEvents(shouldContinue = { true }) { seen.add(it) }
        assertEquals(listOf(WatchEventKind.MOOD), seen)
    }

    @Test fun buildsOngoingRunningAndIdleNotificationsWithActions() {
        val context = ApplicationProvider.getApplicationContext<android.content.Context>()
        val manager = context.getSystemService(NotificationManager::class.java)
        manager.createNotificationChannel(
            NotificationChannel("stopwatch_status", "Legacy", NotificationManager.IMPORTANCE_LOW),
        )
        TimerNotificationService.ensureChannel(context)

        assertNull(manager.getNotificationChannel("stopwatch_status"))
        val liveChannel = manager.getNotificationChannel(TimerNotificationService.CHANNEL_ID)
        assertNotNull(liveChannel)
        assertEquals(NotificationManager.IMPORTANCE_DEFAULT, liveChannel.importance)
        assertNull(liveChannel.sound)
        assertFalse(liveChannel.shouldVibrate())
        assertFalse(liveChannel.shouldShowLights())
        assertEquals(Notification.VISIBILITY_PUBLIC, liveChannel.lockscreenVisibility)

        val startMs = Instant.parse("2026-12-27T07:00:00Z").toEpochMilli()
        val nowMs = startMs + 900_000L
        val running = TimerEntry("t1", "r1", "Focus", "open-source-life", "#0b57d0", startMs, null)
        val runningNotif = TimerNotificationService.buildNotification(
            context,
            TimerState(running = running, todayCompletedMs = 3_600_000L),
            nowMs = nowMs,
        )

        assertTrue((runningNotif.flags and Notification.FLAG_ONGOING_EVENT) != 0)
        assertTrue((runningNotif.flags and Notification.FLAG_NO_CLEAR) != 0)
        assertTrue((runningNotif.flags and Notification.FLAG_AUTO_CANCEL) == 0)
        assertNull(runningNotif.group)
        assertEquals(Notification.VISIBILITY_PUBLIC, runningNotif.visibility)
        assertNotNull(runningNotif.deleteIntent)
        assertEquals(startMs, runningNotif.`when`)
        assertTrue(runningNotif.extras.getBoolean(Notification.EXTRA_SHOW_CHRONOMETER))
        assertTrue(runningNotif.extras.getBoolean(TimerNotificationService.EXTRA_REQUEST_PROMOTED_ONGOING))
        assertFalse(runningNotif.extras.getBoolean(Notification.EXTRA_COLORIZED, false))
        assertEquals(Color.parseColor("#0b57d0"), runningNotif.color)
        assertEquals("Focus", runningNotif.extras.getString(Notification.EXTRA_TITLE))
        assertEquals("open-source-life", runningNotif.extras.getString(Notification.EXTRA_TEXT))
        assertEquals("Today 1h 15m", runningNotif.extras.getString(Notification.EXTRA_SUB_TEXT))
        assertEquals(listOf("Stop"), runningNotif.actions.orEmpty().map { it.title.toString() })

        val latest = TimerEntry("t0", "r0", "Design", "App", "#0b57d0", startMs - 3600_000, startMs)
        val idleNotif = TimerNotificationService.buildNotification(
            context,
            TimerState(running = null, latest = latest, todayCompletedMs = 3_600_000L),
            nowMs = nowMs,
        )

        assertTrue((idleNotif.flags and Notification.FLAG_ONGOING_EVENT) != 0)
        assertTrue((idleNotif.flags and Notification.FLAG_NO_CLEAR) != 0)
        assertNull(idleNotif.group)
        assertNotNull(idleNotif.deleteIntent)
        assertFalse(idleNotif.extras.getBoolean(Notification.EXTRA_SHOW_CHRONOMETER))
        assertFalse(idleNotif.extras.getBoolean(TimerNotificationService.EXTRA_REQUEST_PROMOTED_ONGOING))
        assertEquals("Idle", idleNotif.extras.getString(Notification.EXTRA_TITLE))
        assertEquals("Last: Design · App", idleNotif.extras.getString(Notification.EXTRA_TEXT))
        assertEquals("Today 1h", idleNotif.extras.getString(Notification.EXTRA_SUB_TEXT))
        assertEquals(listOf("Start", "Continue"), idleNotif.actions.orEmpty().map { it.title.toString() })

        // Future start time from cross-device clock skew is clamped so chronometer chips never go negative.
        val skewedRunning = running.copy(startEpochMs = nowMs + 15_000L)
        val skewedNotif = TimerNotificationService.buildNotification(
            context,
            TimerState(running = skewedRunning),
            nowMs = nowMs,
        )
        assertEquals(nowMs, skewedNotif.`when`)

        val untitledRunning = TimerEntry("t2", "r2", "", "", "", startMs, null)
        val untitledNotif = TimerNotificationService.buildNotification(
            context,
            TimerState(running = untitledRunning),
            nowMs = nowMs,
        )
        assertEquals("Tap to name…", untitledNotif.extras.getString(Notification.EXTRA_TEXT))
        assertTrue(TimerNotificationService.TIME_PANEL_PATH.contains("focus=title"))

        val emptyIdleNotif = TimerNotificationService.buildNotification(context, TimerState(), nowMs = nowMs)
        assertEquals(listOf("Start"), emptyIdleNotif.actions.orEmpty().map { it.title.toString() })
    }

    @Test
    @Config(sdk = [35], qualifiers = "night")
    fun darkModeAndLightProjectColorsKeepHighContrastForNowBarPill() {
        val context = ApplicationProvider.getApplicationContext<android.content.Context>()
        val startMs = Instant.parse("2026-12-27T07:00:00Z").toEpochMilli()
        val nowMs = startMs + 60_000L

        val defaultAccentNotif = TimerNotificationService.buildNotification(
            context,
            TimerState(running = TimerEntry("t1", "r1", "Deep work", "", "", startMs, null)),
            nowMs = nowMs,
        )
        assertTrue(
            "Default accent must remain high-contrast against white text in dark mode",
            ColorUtils.calculateContrast(Color.WHITE, defaultAccentNotif.color) >= 4.5,
        )

        val pastelProjectNotif = TimerNotificationService.buildNotification(
            context,
            TimerState(running = TimerEntry("t2", "r2", "Reading", "Books", "#FFF59D", startMs, null)),
            nowMs = nowMs,
        )
        assertTrue(
            "Light pastel project colors must darken for legible white pill text",
            ColorUtils.calculateContrast(Color.WHITE, pastelProjectNotif.color) >= 4.5,
        )
    }

    @Test fun swipeDismissRepostsWhenEnabledAndRespectsDisableAndRateLimit() {
        val context = ApplicationProvider.getApplicationContext<android.app.Application>()
        val manager = context.getSystemService(NotificationManager::class.java)
        val shadowNm = shadowOf(manager)
        shadowOf(context).grantPermissions(Manifest.permission.POST_NOTIFICATIONS)
        context.getSharedPreferences("connection", android.content.Context.MODE_PRIVATE)
            .edit().putString("token", "test-token").commit()
        TimerNotificationService.setEnabled(context, true)
        TimerNotificationService.resetRepostGuard()

        val startMs = Instant.parse("2026-12-27T07:00:00Z").toEpochMilli()
        WidgetStateStore(context).saveTimer(
            TimerState(running = TimerEntry("t1", "r1", "Focus", "OSL", "#0b57d0", startMs, null)),
        )

        // Simulating swipe-dismiss on Android 14+/One UI 9.0 triggers immediate repost.
        val receiver = TimerNotificationDismissReceiver()
        receiver.onReceive(context, Intent(TimerNotificationService.ACTION_NOTIFICATION_DISMISSED))
        val posted = shadowNm.getNotification(TimerNotificationService.NOTIFICATION_ID)
        assertNotNull(posted)
        assertEquals("Focus", posted.extras.getString(Notification.EXTRA_TITLE))
        assertTrue((posted.flags and Notification.FLAG_NO_CLEAR) != 0)

        // Rate limit prevents runaway loops if the OS repeatedly dismisses within the window.
        TimerNotificationService.resetRepostGuard()
        val baseMs = 1_000_000L
        repeat(5) { idx -> assertTrue(TimerNotificationService.allowRepost(baseMs + idx * 100L)) }
        assertFalse(TimerNotificationService.allowRepost(baseMs + 600L))
        assertTrue(TimerNotificationService.allowRepost(baseMs + 11_000L))

        // Turning the stopwatch notification off suppresses reposting.
        manager.cancelAll()
        TimerNotificationService.setEnabled(context, false)
        TimerNotificationService.resetRepostGuard()
        receiver.onReceive(context, Intent(TimerNotificationService.ACTION_NOTIFICATION_DISMISSED))
        assertNull(shadowNm.getNotification(TimerNotificationService.NOTIFICATION_ID))

        // Channel blocked check in canPostNotifications.
        TimerNotificationService.setEnabled(context, true)
        assertTrue(TimerNotificationService.canPostNotifications(context))
        manager.createNotificationChannel(
            NotificationChannel(TimerNotificationService.CHANNEL_ID, "Stopwatch", NotificationManager.IMPORTANCE_NONE),
        )
        assertFalse(TimerNotificationService.canPostNotifications(context))
    }

    @Test fun bootAndPackageReplaceRestoresNotificationAndServiceStaysAliveWithoutTask() {
        val context = ApplicationProvider.getApplicationContext<android.app.Application>()
        shadowOf(context).grantPermissions(Manifest.permission.POST_NOTIFICATIONS)
        context.getSharedPreferences("connection", android.content.Context.MODE_PRIVATE)
            .edit().putString("token", "test-token").commit()
        TimerNotificationService.setEnabled(context, true)

        val pkgInfo = context.packageManager.getPackageInfo(
            context.packageName,
            android.content.pm.PackageManager.GET_SERVICES or
                android.content.pm.PackageManager.GET_RECEIVERS or
                android.content.pm.PackageManager.GET_PERMISSIONS or
                android.content.pm.PackageManager.GET_META_DATA,
        )
        assertTrue(
            "android.permission.POST_PROMOTED_NOTIFICATIONS" in pkgInfo.requestedPermissions.orEmpty(),
        )
        assertEquals(
            true,
            pkgInfo.applicationInfo?.metaData?.getBoolean("com.samsung.android.support.ongoing_activity"),
        )
        val timerService = pkgInfo.services?.firstOrNull { it.name == TimerNotificationService::class.java.name }
        assertNotNull(timerService)
        assertEquals(0, timerService!!.flags and ServiceInfo.FLAG_STOP_WITH_TASK)

        val receiverNames = pkgInfo.receivers?.map { it.name }.orEmpty()
        assertTrue(TimerNotificationDismissReceiver::class.java.name in receiverNames)

        val bootReceiver = TimerBootReceiver()
        bootReceiver.onReceive(context, Intent(Intent.ACTION_MY_PACKAGE_REPLACED))
        val started = shadowOf(context).nextStartedService
        assertNotNull(started)
        assertEquals(TimerNotificationService::class.java.name, started.component?.className)
        assertEquals(TimerNotificationService.ACTION_SYNC, started.action)
    }

    @Test fun extractsDistinctRecentEntriesAndUpdatesRunningTimer() {
        val payload = JSONObject("""{"recent":[
            {"id":"a","title":"Writing","project":"Blog","start_time":"2026-12-27T05:00:00Z","end_time":"2026-12-27T06:00:00Z"},
            {"id":"b","title":"Workout","project":"Health","start_time":"2026-12-27T04:00:00Z","end_time":"2026-12-27T04:45:00Z"}
        ]}""")
        val state = TimerSyncClient.parseState(payload)
        assertEquals(2, state.recentEntries.size)
        assertEquals("Writing · Blog", state.recentEntries[0].displayLabel)
        assertEquals("Workout · Health", state.recentEntries[1].displayLabel)
        assertEquals("0:00:00", TimerSyncClient.formatElapsedClock(0L))
        assertEquals("1:02:05", TimerSyncClient.formatElapsedClock(3_725_000L))

        val requests = mutableListOf<MockConnection>()
        val client = TimerSyncClient("https://example.test", "tok") { url ->
            MockConnection(url, 200, "{}".toByteArray()).also { requests.add(it) }
        }
        val running = TimerEntry("t-run", "rev-1", "", "", "", Instant.parse("2026-12-27T07:00:00Z").toEpochMilli(), null)
        val updated = client.updateTimer(
            deviceId = "dev-1",
            entry = running,
            title = "Refactor launcher",
            project = "OSL",
            now = Instant.parse("2026-12-27T07:05:00Z"),
        )
        assertEquals("Refactor launcher", updated.title)
        assertEquals("OSL", updated.project)
        val body = JSONObject(requests.single().body.toString("UTF-8"))
        assertEquals("item.update", body.getString("kind"))
        assertEquals("Refactor launcher", body.getJSONObject("payload").getJSONObject("fields").getString("title"))
        assertEquals("OSL", body.getJSONObject("payload").getJSONObject("fields").getString("project"))
    }
}
