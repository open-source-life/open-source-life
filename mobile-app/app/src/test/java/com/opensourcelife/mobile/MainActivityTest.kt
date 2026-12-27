package com.opensourcelife.mobile

import android.Manifest
import android.content.DialogInterface
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Rect
import android.media.AudioManager
import android.net.Uri
import android.os.Handler
import android.os.Looper
import android.os.Message
import android.provider.Settings
import android.view.View
import android.webkit.PermissionRequest
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.widget.Button
import android.widget.EditText
import android.widget.FrameLayout
import androidx.appcompat.app.AlertDialog
import androidx.core.view.isVisible
import com.google.android.material.textfield.TextInputLayout
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.*
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.android.controller.ActivityController
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import org.robolectric.shadows.ShadowDialog

@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "w360dp-h640dp")
class MainActivityTest {
    private lateinit var controller: ActivityController<MainActivity>
    private val app get() = controller.get()
    private val archive get() = app.findViewById<FrameLayout>(R.id.archive)
    private val page get() = archive.getChildAt(0) as WebView
    private val status get() = app.findViewById<View>(R.id.status)

    @Before fun launch() { controller = Robolectric.buildActivity(MainActivity::class.java).setup() }
    @After fun close() { controller.pause().stop().destroy() }

    @Test fun startupAndConnectionDialogDoNotReplaceAnOpenPage() {
        val original = page
        assertEquals("https://open-source-life.com/", shadowOf(original).lastLoadedUrl)
        assertTrue(status.isVisible)
        original.webViewClient.onPageCommitVisible(original, "https://open-source-life.com/")
        assertFalse(status.isVisible)
        app.findViewById<Button>(R.id.connection).performClick()
        val dialog = ShadowDialog.getLatestDialog() as AlertDialog
        dialog.findViewById<EditText>(R.id.server)!!.setText("https://another.example/")
        assertTrue(dialog.findViewById<View>(R.id.token_field)!!.isVisible)
        dialog.findViewById<Button>(R.id.connect)!!.performClick()
        assertNotNull(dialog.findViewById<TextInputLayout>(R.id.token_field)!!.error)
        dialog.cancel()
        assertSame(original, page)
        assertEquals("https://open-source-life.com", ServerConfig(app).server)
        assertFalse(status.isVisible)
    }

    @Test @Config(qualifiers = "w640dp-h360dp-land-mdpi")
    fun tokenEntryKeepsConnectVisibleInLandscape() {
        page.webViewClient.onPageCommitVisible(page, "https://open-source-life.com/")
        app.findViewById<Button>(R.id.connection).performClick()
        val dialog = ShadowDialog.getLatestDialog() as AlertDialog
        shadowOf(Looper.getMainLooper()).idle()
        val connect = dialog.findViewById<Button>(R.id.connect)!!
        val bounds = Rect()
        assertTrue(connect.getGlobalVisibleRect(bounds))
        assertEquals(connect.height, bounds.height())
    }

    @Test @Config(qualifiers = "w320dp-h568dp-night")
    fun onlyMainPageFailuresShowRetryAndOldCallbacksAreIgnored() {
        val original = page
        val client = original.webViewClient
        client.onPageCommitVisible(original, "https://open-source-life.com/")
        val response = WebResourceResponse("text/plain", "utf-8", 503, "Unavailable", emptyMap(), null)
        client.onReceivedHttpError(original, request(false), response)
        assertFalse(status.isVisible)
        client.onReceivedHttpError(original, request(true), response)
        assertTrue(status.isVisible)
        assertEquals(1, archive.childCount)
        app.findViewById<Button>(R.id.retry).performClick()
        assertNotSame(original, page)
        client.onPageCommitVisible(original, "https://open-source-life.com/")
        assertTrue(status.isVisible)
        page.webViewClient.onPageCommitVisible(page, "https://open-source-life.com/")
        assertFalse(status.isVisible)
        assertEquals(2, archive.childCount)
    }

    @Test fun targetBlankWindowOpensAllowedUrlsExternally() {
        val original = page
        assertTrue(original.settings.supportMultipleWindows())

        val denied = Message.obtain(Handler(Looper.getMainLooper())).apply {
            obj = original.WebViewTransport()
        }
        assertFalse(original.webChromeClient!!.onCreateWindow(original, false, false, denied))

        val transport = original.WebViewTransport()
        val msg = Message.obtain(Handler(Looper.getMainLooper())).apply { obj = transport }
        assertTrue(original.webChromeClient!!.onCreateWindow(original, false, true, msg))
        val popup = transport.webView
        assertNotNull(popup)
        assertTrue(popup!!.webViewClient.shouldOverrideUrlLoading(popup, request(main = true, url = "http://127.0.0.1:44122/")))

        val intent = shadowOf(app).nextStartedActivity
        assertNotNull(intent)
        assertEquals(Intent.ACTION_VIEW, intent.action)
        assertEquals(Uri.parse("http://127.0.0.1:44122/"), intent.data)

        val unsafeTransport = original.WebViewTransport()
        val unsafeMsg = Message.obtain(Handler(Looper.getMainLooper())).apply { obj = unsafeTransport }
        assertTrue(original.webChromeClient!!.onCreateWindow(original, false, true, unsafeMsg))
        val unsafePopup = unsafeTransport.webView!!
        assertTrue(unsafePopup.webViewClient.shouldOverrideUrlLoading(unsafePopup, request(main = true, url = "file:///etc/passwd")))
        assertNull(shadowOf(app).nextStartedActivity)

        assertTrue(
            original.webViewClient.shouldOverrideUrlLoading(
                original,
                request(main = true, url = "obsidian://open?vault=My%20Vault&file=Notes%2FDaily.md"),
            ),
        )
        val obsidianIntent = shadowOf(app).nextStartedActivity
        assertNotNull(obsidianIntent)
        assertEquals(Intent.ACTION_VIEW, obsidianIntent.action)
        assertEquals(Uri.parse("obsidian://open?vault=My%20Vault&file=Notes%2FDaily.md"), obsidianIntent.data)
    }

    @Test fun manifestDeclaresModifyAudioSettingsAndWebViewGrantsAlreadyAllowedCaptureDirectly() {
        val pkg = app.packageManager.getPackageInfo(app.packageName, PackageManager.GET_PERMISSIONS)
        val requested = pkg.requestedPermissions?.toSet().orEmpty()
        assertTrue(Manifest.permission.RECORD_AUDIO in requested)
        assertTrue(Manifest.permission.CAMERA in requested)
        assertTrue(Manifest.permission.MODIFY_AUDIO_SETTINGS in requested)
        assertFalse(page.settings.mediaPlaybackRequiresUserGesture)

        shadowOf(app).grantPermissions(Manifest.permission.RECORD_AUDIO, Manifest.permission.CAMERA)
        var grantedResources: List<String>? = null
        var denied = false
        val sameOriginReq = object : PermissionRequest() {
            override fun getOrigin(): Uri = Uri.parse("https://open-source-life.com/")
            override fun getResources(): Array<String> = arrayOf(RESOURCE_AUDIO_CAPTURE, RESOURCE_VIDEO_CAPTURE)
            override fun grant(resources: Array<out String>) { grantedResources = resources.toList() }
            override fun deny() { denied = true }
        }
        page.webChromeClient!!.onPermissionRequest(sameOriginReq)
        shadowOf(Looper.getMainLooper()).idle()
        assertFalse(denied)
        assertEquals(
            listOf(PermissionRequest.RESOURCE_AUDIO_CAPTURE, PermissionRequest.RESOURCE_VIDEO_CAPTURE),
            grantedResources,
        )
        assertNull(shadowOf(app).nextStartedActivity)

        var foreignDenied = false
        val foreignReq = object : PermissionRequest() {
            override fun getOrigin(): Uri = Uri.parse("https://evil.example/")
            override fun getResources(): Array<String> = arrayOf(RESOURCE_AUDIO_CAPTURE)
            override fun grant(resources: Array<out String>) { fail("foreign origin must not be granted") }
            override fun deny() { foreignDenied = true }
        }
        page.webChromeClient!!.onPermissionRequest(foreignReq)
        shadowOf(Looper.getMainLooper()).idle()
        assertTrue(foreignDenied)
    }

    @Test fun platformSettingsBridgeExposesStateAndLaunchesNativeIntents() {
        page.webViewClient.onPageCommitVisible(page, "https://open-source-life.com/")
        val bridge = shadowOf(page).getJavascriptInterface("AndroidBridge") as MainActivity.AndroidWebBridge

        val initial = JSONObject(bridge.getPlatformState())
        assertEquals("android", initial.getString("platform"))
        assertEquals(LauncherRepository.MAX_FAVORITES, initial.getInt("favoriteAppsMax"))
        assertFalse(initial.getBoolean("defaultHome"))

        bridge.toggleDefaultHome()
        shadowOf(Looper.getMainLooper()).idle()
        val homeIntent = shadowOf(app).nextStartedActivity
        assertNotNull(homeIntent)
        assertTrue(
            homeIntent.action == Settings.ACTION_HOME_SETTINGS ||
                homeIntent.action == "android.app.role.action.REQUEST_ROLE",
        )

        bridge.openHomeApps()
        shadowOf(Looper.getMainLooper()).idle()
        val appsIntent = shadowOf(app).nextStartedActivity
        assertEquals(AppSearchActivity::class.java.name, appsIntent.component?.className)
        assertTrue(appsIntent.getBooleanExtra(AppSearchActivity.EXTRA_CHOOSING, false))

        bridge.openUsageAccessSettings()
        shadowOf(Looper.getMainLooper()).idle()
        assertEquals(Settings.ACTION_USAGE_ACCESS_SETTINGS, shadowOf(app).nextStartedActivity.action)

        bridge.openLauncher()
        shadowOf(Looper.getMainLooper()).idle()
        assertEquals(LauncherActivity::class.java.name, shadowOf(app).nextStartedActivity.component?.className)

        bridge.openAppSettings()
        shadowOf(Looper.getMainLooper()).idle()
        val detailsIntent = shadowOf(app).nextStartedActivity
        assertEquals(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, detailsIntent.action)
        assertEquals(Uri.fromParts("package", app.packageName, null), detailsIntent.data)

        shadowOf(app).grantPermissions(Manifest.permission.POST_NOTIFICATIONS)
        bridge.setTimerNotificationEnabled(false)
        shadowOf(Looper.getMainLooper()).idle()
        assertFalse(TimerNotificationService.isEnabled(app))
        assertFalse(JSONObject(bridge.getPlatformState()).getBoolean("timerNotification"))

        bridge.setTimerNotificationEnabled(true)
        shadowOf(Looper.getMainLooper()).idle()
        assertTrue(TimerNotificationService.isEnabled(app))
        val afterEnable = JSONObject(bridge.getPlatformState())
        assertTrue(afterEnable.getBoolean("timerNotification"))
        assertTrue(afterEnable.has("liveNotificationsSupported"))
        assertTrue(afterEnable.has("liveNotifications"))

        bridge.openLiveNotificationSettings()
        shadowOf(Looper.getMainLooper()).idle()
        val liveNotifIntent = shadowOf(app).nextStartedActivity
        assertNotNull(liveNotifIntent)
        assertTrue(
            liveNotifIntent.action == Settings.ACTION_APP_NOTIFICATION_SETTINGS ||
                liveNotifIntent.action == Settings.ACTION_APP_NOTIFICATION_PROMOTION_SETTINGS,
        )
    }

    @Test fun mediaAudioRoutingUsesMusicStreamAndClearsCommunicationMode() {
        val audio = app.getSystemService(AudioManager::class.java)!!
        assertEquals(AudioManager.STREAM_MUSIC, app.volumeControlStream)

        audio.mode = AudioManager.MODE_IN_COMMUNICATION
        page.webViewClient.onPageCommitVisible(page, "https://open-source-life.com/")
        val bridge = shadowOf(page).getJavascriptInterface("AndroidBridge") as MainActivity.AndroidWebBridge
        bridge.ensureMediaAudioRouting()
        shadowOf(Looper.getMainLooper()).idle()
        assertEquals(AudioManager.MODE_NORMAL, audio.mode)
        assertEquals(AudioManager.STREAM_MUSIC, app.volumeControlStream)

        // Do not disturb an active cellular call.
        audio.mode = AudioManager.MODE_IN_CALL
        app.ensureMediaAudioRouting()
        assertEquals(AudioManager.MODE_IN_CALL, audio.mode)
    }

    private fun request(main: Boolean, url: String = "https://open-source-life.com/") = object : WebResourceRequest {
        override fun isForMainFrame() = main
        override fun getUrl(): Uri = Uri.parse(url)
        override fun isRedirect() = false
        override fun hasGesture() = false
        override fun getMethod() = "GET"
        override fun getRequestHeaders(): Map<String, String> = emptyMap()
    }
}
