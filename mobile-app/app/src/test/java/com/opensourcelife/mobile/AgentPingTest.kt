package com.opensourcelife.mobile

import android.Manifest
import android.app.Notification
import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import android.widget.LinearLayout
import android.widget.TextView
import androidx.test.core.app.ApplicationProvider
import com.google.android.material.button.MaterialButton
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.*
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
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
class AgentPingTest {
    private class FakeRingerPlayer : AgentPingController.RingerPlayer {
        val started = mutableListOf<DevicePing>()
        var stopCount = 0
        override fun start(context: Context, ping: DevicePing, durationMs: Long) {
            started.add(ping)
        }
        override fun stop() {
            stopCount++
        }
    }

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

    private lateinit var context: Context
    private lateinit var fakePlayer: FakeRingerPlayer
    private lateinit var originalPlayer: AgentPingController.RingerPlayer

    @Before fun setUp() {
        context = ApplicationProvider.getApplicationContext()
        originalPlayer = AgentPingController.ringerPlayer
        fakePlayer = FakeRingerPlayer()
        AgentPingController.ringerPlayer = fakePlayer
        AgentPingController.clearStateForTest(context)
        shadowOf(context as android.app.Application).grantPermissions(Manifest.permission.POST_NOTIFICATIONS)
    }

    @After fun tearDown() {
        AgentPingController.clearStateForTest(context)
        AgentPingController.ringerPlayer = originalPlayer
    }

    @Test fun parsesDevicePingOptionsAndMatchesTargets() {
        val now = Instant.parse("2026-12-29T18:00:00Z")
        val payload = JSONObject(
            """{
                "id":"ping_1",
                "title":"Production alert",
                "message":"Database CPU is at 99% — fail over now?",
                "options":["Fail over","Wait 5m","Ignore"],
                "selected_option":"",
                "caller":"Monitor Agent",
                "mode":"ring",
                "sound":"alarm",
                "loud":true,
                "duration_seconds":90,
                "target_devices":["Pixel 9","Galaxy Tab"],
                "status":"ringing",
                "active":true,
                "created_at":"2026-12-29T18:00:00Z",
                "expires_at":"2026-12-29T18:05:00Z"
            }""",
        )
        val ping = requireNotNull(DevicePing.parse(payload))
        assertEquals("ping_1", ping.id)
        assertEquals("Database CPU is at 99% — fail over now?", ping.displayPrompt())
        assertEquals(listOf("Fail over", "Wait 5m", "Ignore"), ping.resolvedOptions())
        assertEquals("Monitor Agent", ping.caller)
        assertTrue(ping.loud)
        assertEquals(90_000L, ping.remainingDurationMs(now.toEpochMilli()))
        assertEquals(0L, ping.remainingDurationMs(now.plusSeconds(400).toEpochMilli()))
        assertTrue(ping.matchesDevice(listOf("Pixel 9 Pro")))
        assertFalse(ping.matchesDevice(listOf("iPhone 16")))
    }

    @Test fun sseWatcherRoutesDevicePingEvents() {
        val sseStream = ("""
            : connected

            id: 7
            event: invalidate
            data: {"item_id":"ping_42","stream_id":"","revision":"h1","kind":"device.ping"}
        """.trimIndent() + "\n\n").toByteArray()

        val seen = mutableListOf<WatchEventKind>()
        val client = TimerSyncClient("https://example.test", "secret-token") { url ->
            MockConnection(url, 200, sseStream)
        }
        client.watchWidgetEvents(shouldContinue = { true }) { seen.add(it) }
        assertEquals(listOf(WatchEventKind.DEVICE_PINGS), seen)
    }

    @Test fun syncStartsRingingPostsOptionActionsAndStopsOnRemoteCancel() {
        val now = System.currentTimeMillis()
        val ping = DevicePing(
            id = "ping_live_1",
            message = "Build needs approval — deploy v2.4 now?",
            options = listOf("Deploy now", "Wait 30m", "Cancel"),
            caller = "Claude",
            mode = DevicePing.MODE_RING,
            sound = DevicePing.SOUND_ALARM,
            loud = true,
            durationSeconds = 120,
            status = DevicePing.STATUS_RINGING,
            active = true,
            createdEpochMs = now,
            expiresEpochMs = now + 180_000L,
        )

        val nm = context.getSystemService(NotificationManager::class.java)
        nm.createNotificationChannel(
            android.app.NotificationChannel("agent_loud_ping", "Legacy", NotificationManager.IMPORTANCE_HIGH),
        )

        AgentPingController.syncActivePings(context, listOf(ping), listOf("Pixel 9"), nowMs = now)
        assertEquals("ping_live_1", AgentPingController.currentPing()?.id)
        assertEquals(1, fakePlayer.started.size)

        assertNull(nm.getNotificationChannel("agent_loud_ping"))
        val channel = nm.getNotificationChannel(AgentPingController.CHANNEL_ID)
        assertNotNull(channel)
        assertEquals(NotificationManager.IMPORTANCE_HIGH, channel.importance)
        assertTrue(channel.canBypassDnd())
        assertTrue(channel.shouldVibrate())
        assertNull(channel.sound)

        val posted = shadowOf(nm).getNotification(AgentPingController.NOTIFICATION_ID)
        assertNotNull(posted)
        assertEquals(Notification.CATEGORY_REMINDER, posted.category)
        assertEquals(0, posted.flags and Notification.FLAG_ONGOING_EVENT)
        assertEquals(0, posted.flags and Notification.FLAG_NO_CLEAR)
        assertEquals(0, posted.flags and Notification.FLAG_LOCAL_ONLY)
        assertEquals(0, posted.flags and Notification.FLAG_ONLY_ALERT_ONCE)
        assertEquals(now, posted.`when`)
        assertEquals("Claude", posted.extras.getString(Notification.EXTRA_TITLE))
        assertEquals("Build needs approval — deploy v2.4 now?", posted.extras.getString(Notification.EXTRA_TEXT))
        assertEquals("Claude — Build needs approval — deploy v2.4 now?", posted.tickerText?.toString())
        assertNotNull(posted.fullScreenIntent)
        assertEquals(3, posted.actions.size)
        assertEquals("Deploy now", posted.actions[0].title.toString())
        assertEquals("Wait 30m", posted.actions[1].title.toString())
        assertEquals("Cancel", posted.actions[2].title.toString())

        // When another device answers or agent cancels (active list becomes empty), stop immediately.
        AgentPingController.syncActivePings(context, emptyList(), listOf("Pixel 9"), nowMs = now + 2_000L)
        assertNull(AgentPingController.currentPing())
        assertNull(shadowOf(nm).getNotification(AgentPingController.NOTIFICATION_ID))

        // Re-syncing the same ping ID after it was handled must NOT re-ring.
        AgentPingController.syncActivePings(context, listOf(ping), listOf("Pixel 9"), nowMs = now + 3_000L)
        assertNull(AgentPingController.currentPing())
        assertEquals(1, fakePlayer.started.size)
    }

    @Test fun actionReceiverSelectOptionStopsRingingImmediately() {
        val now = System.currentTimeMillis()
        val ping = DevicePing(
            id = "test-local-1",
            message = "Ready to ship?",
            options = listOf("Ship", "Hold"),
            status = DevicePing.STATUS_RINGING,
            active = true,
            createdEpochMs = now,
            expiresEpochMs = now + 30_000L,
            isTest = true,
        )
        AgentPingController.startRinging(context, ping, now)
        assertNotNull(AgentPingController.currentPing())

        val intent = Intent(AgentPingController.ACTION_SELECT_OPTION)
            .putExtra(AgentPingController.EXTRA_PING_ID, "test-local-1")
            .putExtra(AgentPingController.EXTRA_OPTION, "Ship")
        AgentPingActionReceiver().onReceive(context, intent)
        assertNull(AgentPingController.currentPing())
    }

    @Test fun activityShowsOnlyAgentQuoteAndTappableAnswerOptions() {
        val now = System.currentTimeMillis()
        val ping = DevicePing(
            id = "test-ui-1",
            title = "Redundant headline",
            message = "Should I merge the PR and deploy?",
            options = listOf("Merge & deploy", "Wait for review", "Skip"),
            caller = "Claude",
            status = DevicePing.STATUS_RINGING,
            active = true,
            createdEpochMs = now,
            expiresEpochMs = now + 60_000L,
            isTest = true,
        )
        AgentPingController.startRinging(context, ping, now)

        val controller = Robolectric.buildActivity(
            AgentPingActivity::class.java,
            AgentPingActivity.createIntent(context, ping.id),
        ).setup()
        val activity = controller.get()

        val caller = activity.findViewById<TextView>(R.id.textCaller)
        assertEquals("Claude", caller.text.toString())

        val prompt = activity.findViewById<TextView>(R.id.textPrompt)
        assertEquals("Should I merge the PR and deploy?", prompt.text.toString())

        val progress = activity.findViewById<com.google.android.material.progressindicator.LinearProgressIndicator>(R.id.progressRemaining)
        assertEquals(1_000, progress.max)
        assertTrue("expected animated progress > 0, got ${progress.progress}", progress.progress > 0)

        val container = activity.findViewById<LinearLayout>(R.id.optionsContainer)
        assertEquals(3, container.childCount)
        val labels = (0 until container.childCount).map { (container.getChildAt(it) as MaterialButton).text.toString() }
        assertEquals(listOf("Merge & deploy", "Wait for review", "Skip"), labels)

        // Tapping an option stops ringing and finishes the call screen.
        container.getChildAt(1).performClick()
        assertNull(AgentPingController.currentPing())
        assertTrue(activity.isFinishing)
    }

    @Test fun clientFetchesActivePingsAndPostsSelectedOption() {
        val calls = mutableListOf<Pair<String, MockConnection>>()
        val client = AgentPingClient("https://example.test", "secret-token") { url ->
            val payload = if (url.path == "/api/v1/pings") {
                """{"items":[{"id":"ping_9","message":"Run backup now?","options":["Run now","Later"],"status":"ringing","active":true,"duration_seconds":30}],"node_id":"n1","node_name":"Pixel 9"}"""
            } else {
                """{"id":"ping_9","message":"Run backup now?","options":["Run now","Later"],"selected_option":"Run now","status":"acknowledged","active":false}"""
            }
            MockConnection(url, 200, payload.toByteArray()).also { calls.add(url.path to it) }
        }

        val fetched = client.fetchActivePings()
        assertEquals(1, fetched.items.size)
        assertEquals("ping_9", fetched.items.single().id)
        assertEquals(listOf("Run now", "Later"), fetched.items.single().options)
        assertEquals("Pixel 9", fetched.nodeName)

        val responded = client.respond("ping_9", DevicePing.STATUS_ACKNOWLEDGED, "Pixel 9", selectedOption = "Run now")
        assertEquals(DevicePing.STATUS_ACKNOWLEDGED, responded?.status)
        assertEquals("Run now", responded?.selectedOption)
        val reqBody = JSONObject(calls.last().second.body.toString("UTF-8"))
        assertEquals("acknowledged", reqBody.getString("status"))
        assertEquals("Pixel 9", reqBody.getString("device"))
        assertEquals("Run now", reqBody.getString("selected_option"))
    }

    @Test fun intervalPingPrimaryOptionLaunchesCaptureRoute() {
        val now = System.currentTimeMillis()
        val parsed = requireNotNull(
            DevicePing.parse(
                JSONObject(
                    """{
                        "id":"test-interval-1",
                        "message":"Audio · Mood",
                        "options":["Start","Skip","Stop timer"],
                        "caller":"Every 5 min",
                        "action_path":"/?capture=audio,mood",
                        "status":"ringing",
                        "active":true,
                        "duration_seconds":90
                    }""",
                ),
            ),
        )
        assertEquals("/?capture=audio,mood", parsed.safeActionPath())
        val unsafe = parsed.copy(actionPath = "//evil.example/x")
        assertNull(unsafe.safeActionPath())

        val testPing = parsed.copy(createdEpochMs = now, expiresEpochMs = now + 90_000L, isTest = true)
        AgentPingController.startRinging(context, testPing, now)

        val nm = context.getSystemService(NotificationManager::class.java)
        val posted = shadowOf(nm).getNotification(AgentPingController.NOTIFICATION_ID)
        assertNotNull(posted)
        assertEquals(0, posted.flags and Notification.FLAG_ONGOING_EVENT)
        assertEquals(0, posted.flags and Notification.FLAG_LOCAL_ONLY)
        assertEquals("Every 5 min", posted.extras.getString(Notification.EXTRA_TITLE))
        assertEquals("Audio · Mood", posted.extras.getString(Notification.EXTRA_TEXT))

        val controller = Robolectric.buildActivity(
            AgentPingActivity::class.java,
            AgentPingActivity.createIntent(context, testPing.id),
        ).setup()
        val activity = controller.get()
        val container = activity.findViewById<LinearLayout>(R.id.optionsContainer)
        assertEquals(3, container.childCount)

        // Tapping the primary option acknowledges the ping and launches MainActivity at the capture path.
        container.getChildAt(0).performClick()
        assertNull(AgentPingController.currentPing())
        assertTrue(activity.isFinishing)
        val launched = shadowOf(activity).nextStartedActivity
        assertNotNull(launched)
        assertEquals(MainActivity::class.java.name, launched.component?.className)
        assertEquals("/?capture=audio,mood", launched.getStringExtra(TimerNotificationService.EXTRA_OPEN_PATH))
    }
}
