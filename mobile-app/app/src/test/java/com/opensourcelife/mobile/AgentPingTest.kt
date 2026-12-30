package com.opensourcelife.mobile

import android.Manifest
import android.app.Notification
import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import androidx.test.core.app.ApplicationProvider
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.*
import org.junit.Before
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

    @Test fun parsesDevicePingAndMatchesTargets() {
        val now = Instant.parse("2026-12-29T18:00:00Z")
        val payload = JSONObject(
            """{
                "id":"ping_1",
                "title":"Production alert",
                "message":"Database CPU at 99%",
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
        assertEquals("Production alert", ping.title)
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

    @Test fun syncStartsRingingPostsFullScreenNotificationAndStopsOnRemoteCancel() {
        val now = System.currentTimeMillis()
        val ping = DevicePing(
            id = "ping_live_1",
            title = "Wake up",
            message = "Build needs approval",
            caller = "Claude",
            mode = DevicePing.MODE_RING,
            sound = DevicePing.SOUND_ALARM,
            loud = true,
            durationSeconds = 60,
            status = DevicePing.STATUS_RINGING,
            active = true,
            createdEpochMs = now,
            expiresEpochMs = now + 120_000L,
        )

        AgentPingController.syncActivePings(context, listOf(ping), listOf("Pixel 9"), nowMs = now)
        assertEquals("ping_live_1", AgentPingController.currentPing()?.id)
        assertEquals(1, fakePlayer.started.size)

        val nm = context.getSystemService(NotificationManager::class.java)
        val channel = nm.getNotificationChannel(AgentPingController.CHANNEL_ID)
        assertNotNull(channel)
        assertEquals(NotificationManager.IMPORTANCE_HIGH, channel.importance)
        assertTrue(channel.canBypassDnd())

        val posted = shadowOf(nm).getNotification(AgentPingController.NOTIFICATION_ID)
        assertNotNull(posted)
        assertEquals(Notification.CATEGORY_CALL, posted.category)
        assertNotNull(posted.fullScreenIntent)
        assertEquals(2, posted.actions.size)

        // When another device dismisses or agent cancels (active list becomes empty), stop immediately.
        AgentPingController.syncActivePings(context, emptyList(), listOf("Pixel 9"), nowMs = now + 2_000L)
        assertNull(AgentPingController.currentPing())
        assertNull(shadowOf(nm).getNotification(AgentPingController.NOTIFICATION_ID))

        // Re-syncing the same ping ID after it was handled must NOT re-ring.
        AgentPingController.syncActivePings(context, listOf(ping), listOf("Pixel 9"), nowMs = now + 3_000L)
        assertNull(AgentPingController.currentPing())
        assertEquals(1, fakePlayer.started.size)
    }

    @Test fun actionReceiverStopsRingingImmediately() {
        val now = System.currentTimeMillis()
        val ping = DevicePing(
            id = "test-local-1",
            title = "Test",
            status = DevicePing.STATUS_RINGING,
            active = true,
            createdEpochMs = now,
            expiresEpochMs = now + 30_000L,
            isTest = true,
        )
        AgentPingController.startRinging(context, ping, now)
        assertNotNull(AgentPingController.currentPing())

        val intent = Intent(AgentPingController.ACTION_DISMISS)
            .putExtra(AgentPingController.EXTRA_PING_ID, "test-local-1")
        AgentPingActionReceiver().onReceive(context, intent)
        assertNull(AgentPingController.currentPing())
    }

    @Test fun clientFetchesActivePingsAndPostsResponse() {
        val calls = mutableListOf<Pair<String, MockConnection>>()
        val client = AgentPingClient("https://example.test", "secret-token") { url ->
            val payload = if (url.path == "/api/v1/pings") {
                """{"items":[{"id":"ping_9","title":"Check in","status":"ringing","active":true,"duration_seconds":30}],"node_id":"n1","node_name":"Pixel 9"}"""
            } else {
                """{"id":"ping_9","title":"Check in","status":"acknowledged","active":false}"""
            }
            MockConnection(url, 200, payload.toByteArray()).also { calls.add(url.path to it) }
        }

        val fetched = client.fetchActivePings()
        assertEquals(1, fetched.items.size)
        assertEquals("ping_9", fetched.items.single().id)
        assertEquals("Pixel 9", fetched.nodeName)

        val responded = client.respond("ping_9", DevicePing.STATUS_ACKNOWLEDGED, "Pixel 9")
        assertEquals(DevicePing.STATUS_ACKNOWLEDGED, responded?.status)
        val reqBody = JSONObject(calls.last().second.body.toString("UTF-8"))
        assertEquals("acknowledged", reqBody.getString("status"))
        assertEquals("Pixel 9", reqBody.getString("device"))
    }
}
