package com.opensourcelife.mobile

import android.Manifest
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.media.AudioManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Message
import android.provider.Settings
import android.view.inputmethod.InputMethodManager
import android.webkit.*
import android.widget.Toast
import androidx.activity.OnBackPressedCallback
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AlertDialog
import androidx.appcompat.app.AppCompatActivity
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.isVisible
import com.google.android.material.dialog.MaterialAlertDialogBuilder
import com.opensourcelife.mobile.databinding.ActivityMainBinding
import org.json.JSONObject
import java.io.IOException
import java.util.concurrent.Executors

class MainActivity : AppCompatActivity() {
    private val io = Executors.newSingleThreadExecutor()
    private lateinit var config: ServerConfig
    private lateinit var ui: ActivityMainBinding
    private var web: WebView? = null
    @Volatile private var trustedOrigin = false
    private val pageTimeout = Runnable {
        web?.let { pageFailed(it, if (config.isLocalNode) R.string.local_node_error else R.string.connection_error) }
    }
    private var dialog: AlertDialog? = null
    private val active get() = !isFinishing && !isDestroyed
    private var fileCallback: ValueCallback<Array<Uri>>? = null
    private var webPermission: PermissionRequest? = null
    private var pendingPermissionGrant: PermissionRequest? = null
    private var resumed = false
    private val grantPermissionFallback = Runnable { flushPendingWebPermissionNow() }
    private val permissions = registerForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) {
        val request = webPermission ?: return@registerForActivityResult
        webPermission = null
        pendingPermissionGrant?.deny()
        pendingPermissionGrant = request
        schedulePendingWebPermissionGrant()
    }
    private val files = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        fileCallback?.onReceiveValue(WebChromeClient.FileChooserParams.parseResult(result.resultCode, result.data))
        fileCallback = null
    }
    private val notificationPermission = registerForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (granted) TimerNotificationService.sync(this)
        pushPlatformStateToWeb()
    }
    private val legacyStoragePermission = registerForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) {
        val shouldPick = pendingVaultPickAfterStorageGrant
        val initialPath = pendingVaultInitialPath
        pendingVaultPickAfterStorageGrant = false
        pendingVaultInitialPath = null
        pushPlatformStateToWeb()
        if (shouldPick) {
            if (AndroidVaultStorage.hasAllFilesAccess(this)) {
                launchVaultDirectoryPicker(initialPath)
            } else {
                pushVaultDirectoryPickResult("permission_denied")
            }
        }
    }
    private val vaultTreePicker = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        if (result.resultCode != RESULT_OK) {
            pushVaultDirectoryPickResult("cancelled")
            return@registerForActivityResult
        }
        val uri = result.data?.data
        if (uri == null) {
            pushVaultDirectoryPickResult("cancelled")
            return@registerForActivityResult
        }
        runCatching {
            contentResolver.takePersistableUriPermission(
                uri,
                Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION,
            )
        }
        val path = AndroidVaultStorage.resolveTreeUriToPath(this, uri)
        if (path != null) {
            pushVaultDirectoryPickResult("selected", path = path)
        } else {
            pushVaultDirectoryPickResult("error", error = getString(R.string.vault_folder_unsupported))
        }
    }
    private var askedNotificationPermission = false
    private var pendingVaultPickAfterStorageGrant = false
    private var pendingVaultInitialPath: String? = null
    private var pendingPath: String = "/"

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        ensureMediaAudioRouting()
        enableEdgeToEdge()
        config = ServerConfig(this)
        ui = ActivityMainBinding.inflate(layoutInflater)
        setContentView(ui.root)
        ViewCompat.setOnApplyWindowInsetsListener(ui.root) { view, insets ->
            val area = insets.getInsets(WindowInsetsCompat.Type.systemBars() or
                WindowInsetsCompat.Type.displayCutout() or WindowInsetsCompat.Type.ime())
            view.setPadding(area.left, area.top, area.right, area.bottom)
            WindowInsetsCompat.CONSUMED
        }
        ui.connection.setOnClickListener { showSettings() }
        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                if (web?.canGoBack() == true) web?.goBack() else finish()
            }
        })
        handlePingActionIntent(intent)
        readOpenPath(intent)?.let { pendingPath = it }
        openArchive()
    }

    override fun onResume() {
        super.onResume()
        resumed = true
        ensureMediaAudioRouting()
        schedulePendingWebPermissionGrant()
        if (config.paired || (config.useLocalNode && LocalNodeManager.isAvailable(this))) {
            TimerNotificationService.sync(this)
            AgentPingController.ensureChannel(this)
            if (AgentPingController.isEnabled(this)) {
                AgentPingController.refreshFromServer(this)
            }
            if (config.useLocalNode && LocalNodeManager.isRunning()) {
                LocalNodeManager.nudgeMeshSync(reconnect = false, minIntervalMs = 5_000L)
            }
        }
        StopwatchWidgetProvider.requestRefresh(this)
        HypothesisWidgetProvider.requestRefresh(this)
        pushPlatformStateToWeb()
        if (pendingVaultPickAfterStorageGrant) {
            val initialPath = pendingVaultInitialPath
            pendingVaultPickAfterStorageGrant = false
            pendingVaultInitialPath = null
            if (AndroidVaultStorage.hasAllFilesAccess(this)) {
                launchVaultDirectoryPicker(initialPath)
            } else {
                pushVaultDirectoryPickResult("permission_denied")
            }
        }
    }

    override fun onPause() {
        resumed = false
        window.decorView.removeCallbacks(grantPermissionFallback)
        super.onPause()
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus && pendingPermissionGrant != null && resumed) {
            window.decorView.removeCallbacks(grantPermissionFallback)
            window.decorView.post(grantPermissionFallback)
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handlePingActionIntent(intent)
        val path = readOpenPath(intent) ?: return
        pendingPath = path
        navigateInWebView(path)
    }

    private fun navigateInWebView(path: String) {
        val currentWeb = web ?: return
        val currentUrl = currentWeb.url.orEmpty()
        val fullUrl = config.server + path
        if (currentUrl.isNotBlank() && ServerOrigin.sameOrigin(config.server, currentUrl)) {
            val pathJson = JSONObject.quote(path)
            val fullJson = JSONObject.quote(fullUrl)
            currentWeb.requestFocus()
            currentWeb.evaluateJavascript(
                "window.focus(); if (!(window.__oslNavigate && window.__oslNavigate($pathJson))) { window.location.assign($fullJson); }",
                null,
            )
            if (path.contains("focus=title")) {
                showKeyboardForWebView(currentWeb)
            }
        } else {
            currentWeb.loadUrl(fullUrl)
        }
    }

    private fun showKeyboardForWebView(target: WebView) {
        target.postDelayed({
            if (!active || web !== target) return@postDelayed
            target.requestFocus()
            val imm = getSystemService(InputMethodManager::class.java)
            imm?.showSoftInput(target, InputMethodManager.SHOW_IMPLICIT)
        }, 120L)
    }

    internal fun buildPlatformStateJson(): String = JSONObject()
        .put("platform", "android")
        .put("timerNotification", TimerNotificationService.isEnabled(this) && TimerNotificationService.canPostNotifications(this))
        .put("liveNotificationsSupported", Build.VERSION.SDK_INT >= Build.VERSION_CODES.BAKLAVA)
        .put("liveNotifications", TimerNotificationService.canPostPromotedNotifications(this))
        .put("agentPings", AgentPingController.isEnabled(this) && AgentPingController.canPostAlertNotifications(this))
        .put("fullScreenIntentSupported", Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE)
        .put("fullScreenIntent", AgentPingController.canUseFullScreenIntent(this))
        .put("localNode", config.useLocalNode && LocalNodeManager.isAvailable(this))
        .put("storageAccess", AndroidVaultStorage.hasAllFilesAccess(this))
        .put("storageRoot", AndroidVaultStorage.primaryStorageRoot())
        .toString()

    internal fun pushPlatformStateToWeb() {
        val target = web ?: return
        if (!active || !trustedOrigin) return
        val stateJson = buildPlatformStateJson()
        target.evaluateJavascript(
            "window.__oslPlatformState = $stateJson; window.__oslPlatformStateChanged?.($stateJson);",
            null,
        )
    }

    private fun openLiveNotificationSettings() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.BAKLAVA) {
            val intent = Intent(Settings.ACTION_APP_NOTIFICATION_PROMOTION_SETTINGS)
                .putExtra(Settings.EXTRA_APP_PACKAGE, packageName)
            if (runCatching { startActivity(intent) }.isSuccess) return
        }
        openNotificationSettings()
    }

    private fun openFullScreenIntentSettings() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            val intent = Intent(
                Settings.ACTION_MANAGE_APP_USE_FULL_SCREEN_INTENT,
                Uri.fromParts("package", packageName, null),
            )
            if (runCatching { startActivity(intent) }.isSuccess) return
        }
        openAgentPingSoundSettings()
    }

    private fun openAgentPingSoundSettings() {
        AgentPingController.ensureChannel(this)
        val intent = Intent(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS)
            .putExtra(Settings.EXTRA_APP_PACKAGE, packageName)
            .putExtra(Settings.EXTRA_CHANNEL_ID, AgentPingController.CHANNEL_ID)
        runCatching { startActivity(intent) }.onFailure { openNotificationSettings() }
    }

    private fun openNotificationSettings() {
        val intent = Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
            .putExtra(Settings.EXTRA_APP_PACKAGE, packageName)
        runCatching { startActivity(intent) }.onFailure { openAppDetailsSettings() }
    }

    private fun openAppDetailsSettings() {
        val intent = Intent(
            Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
            Uri.fromParts("package", packageName, null),
        )
        runCatching { startActivity(intent) }
            .onFailure { Toast.makeText(this, R.string.launcher_action_failed, Toast.LENGTH_SHORT).show() }
    }

    private fun openStorageAccessSettings() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            val appIntent = AndroidVaultStorage.buildAllFilesAccessIntent(packageName)
            if (runCatching { startActivity(appIntent) }.isSuccess) return
            val fallback = Intent(Settings.ACTION_MANAGE_ALL_FILES_ACCESS_PERMISSION)
            if (runCatching { startActivity(fallback) }.isSuccess) return
            if (pendingVaultPickAfterStorageGrant) {
                pendingVaultPickAfterStorageGrant = false
                pendingVaultInitialPath = null
                pushVaultDirectoryPickResult("error", error = getString(R.string.launcher_action_failed))
            }
            openAppDetailsSettings()
            return
        }
        legacyStoragePermission.launch(
            arrayOf(
                Manifest.permission.READ_EXTERNAL_STORAGE,
                Manifest.permission.WRITE_EXTERNAL_STORAGE,
            ),
        )
    }

    private fun launchVaultDirectoryPicker(currentPath: String?) {
        runCatching {
            vaultTreePicker.launch(AndroidVaultStorage.buildOpenTreeIntent(currentPath))
        }.onFailure {
            pushVaultDirectoryPickResult("error", error = getString(R.string.vault_picker_unavailable))
        }
    }

    internal fun pushVaultDirectoryPickResult(status: String, path: String? = null, error: String? = null) {
        val target = web ?: return
        if (!active || !trustedOrigin) return
        val payload = JSONObject().put("status", status).apply {
            if (!path.isNullOrBlank()) put("path", path)
            if (!error.isNullOrBlank()) put("error", error)
        }.toString()
        target.evaluateJavascript(
            "window.__oslVaultDirectoryPicked?.($payload);",
            null,
        )
    }

    internal fun ensureMediaAudioRouting() {
        volumeControlStream = AudioManager.STREAM_MUSIC
        val audio = getSystemService(AudioManager::class.java) ?: return
        runCatching {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                audio.clearCommunicationDevice()
            }
            if (audio.mode == AudioManager.MODE_IN_COMMUNICATION) {
                if (Build.VERSION.SDK_INT < Build.VERSION_CODES.S) {
                    @Suppress("DEPRECATION")
                    if (audio.isSpeakerphoneOn) {
                        audio.isSpeakerphoneOn = false
                    }
                }
                audio.mode = AudioManager.MODE_NORMAL
            }
        }
    }

    private fun runTrustedUi(action: () -> Unit) {
        runOnUiThread {
            if (!active || !trustedOrigin) return@runOnUiThread
            action()
        }
    }

    internal inner class AndroidWebBridge {
        @JavascriptInterface
        fun showKeyboard() {
            runTrustedUi {
                val target = web ?: return@runTrustedUi
                showKeyboardForWebView(target)
            }
        }

        @JavascriptInterface
        fun getPlatformState(): String {
            if (!trustedOrigin) return "{}"
            return buildPlatformStateJson()
        }

        @JavascriptInterface
        fun setTimerNotificationEnabled(enabled: Boolean) {
            runTrustedUi {
                TimerNotificationService.setEnabled(this@MainActivity, enabled)
                if (!enabled) {
                    TimerNotificationService.stop(this@MainActivity)
                    pushPlatformStateToWeb()
                    return@runTrustedUi
                }
                if (TimerNotificationService.canPostNotifications(this@MainActivity)) {
                    TimerNotificationService.sync(this@MainActivity)
                    pushPlatformStateToWeb()
                } else if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
                    !granted(Manifest.permission.POST_NOTIFICATIONS) &&
                    (!askedNotificationPermission || shouldShowRequestPermissionRationale(Manifest.permission.POST_NOTIFICATIONS))
                ) {
                    askedNotificationPermission = true
                    notificationPermission.launch(Manifest.permission.POST_NOTIFICATIONS)
                } else {
                    openNotificationSettings()
                }
            }
        }

        @JavascriptInterface
        fun openLiveNotificationSettings() {
            runTrustedUi {
                this@MainActivity.openLiveNotificationSettings()
            }
        }

        @JavascriptInterface
        fun setAgentPingsEnabled(enabled: Boolean) {
            runTrustedUi {
                AgentPingController.setEnabled(this@MainActivity, enabled)
                if (!enabled) {
                    pushPlatformStateToWeb()
                    return@runTrustedUi
                }
                AgentPingController.ensureChannel(this@MainActivity)
                if (AgentPingController.canPostAlertNotifications(this@MainActivity)) {
                    TimerNotificationService.sync(this@MainActivity)
                    pushPlatformStateToWeb()
                } else if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
                    !granted(Manifest.permission.POST_NOTIFICATIONS) &&
                    (!askedNotificationPermission || shouldShowRequestPermissionRationale(Manifest.permission.POST_NOTIFICATIONS))
                ) {
                    askedNotificationPermission = true
                    notificationPermission.launch(Manifest.permission.POST_NOTIFICATIONS)
                } else {
                    openAgentPingSoundSettings()
                }
            }
        }

        @JavascriptInterface
        fun openFullScreenIntentSettings() {
            runTrustedUi {
                this@MainActivity.openFullScreenIntentSettings()
            }
        }

        @JavascriptInterface
        fun openAgentPingSoundSettings() {
            runTrustedUi {
                this@MainActivity.openAgentPingSoundSettings()
            }
        }

        @JavascriptInterface
        fun testAgentPing() {
            runTrustedUi {
                AgentPingController.ensureChannel(this@MainActivity)
                AgentPingController.triggerTestPing(this@MainActivity)
                startActivity(AgentPingActivity.createIntent(this@MainActivity, AgentPingController.currentPing()?.id.orEmpty()))
            }
        }

        @JavascriptInterface
        fun openConnectionSettings() {
            runTrustedUi {
                showRemoteConnectionSettings()
            }
        }

        @JavascriptInterface
        fun openAppSettings() {
            runTrustedUi {
                openAppDetailsSettings()
            }
        }

        @JavascriptInterface
        fun ensureMediaAudioRouting() {
            runTrustedUi {
                this@MainActivity.ensureMediaAudioRouting()
            }
        }

        @JavascriptInterface
        fun openStorageAccessSettings() {
            runTrustedUi {
                this@MainActivity.openStorageAccessSettings()
            }
        }

        @JavascriptInterface
        fun pickVaultDirectory(currentPath: String) {
            runTrustedUi {
                val normalized = currentPath.trim().ifEmpty { null }
                if (AndroidVaultStorage.hasAllFilesAccess(this@MainActivity)) {
                    launchVaultDirectoryPicker(normalized)
                } else {
                    pendingVaultPickAfterStorageGrant = true
                    pendingVaultInitialPath = normalized
                    this@MainActivity.openStorageAccessSettings()
                }
            }
        }
    }

    override fun onDestroy() {
        dialog?.dismiss()
        disposeWeb()
        io.shutdownNow()
        super.onDestroy()
    }

    private fun disposeWeb() {
        val old = web ?: return
        web = null
        trustedOrigin = false
        ui.archive.removeCallbacks(pageTimeout)
        window.decorView.removeCallbacks(grantPermissionFallback)
        fileCallback?.onReceiveValue(null)
        fileCallback = null
        webPermission?.deny()
        webPermission = null
        pendingPermissionGrant?.deny()
        pendingPermissionGrant = null
        pendingVaultPickAfterStorageGrant = false
        pendingVaultInitialPath = null
        ui.archive.removeView(old)
        old.destroy()
        ensureMediaAudioRouting()
    }

    private fun granted(permission: String) = checkSelfPermission(permission) == PackageManager.PERMISSION_GRANTED

    private fun schedulePendingWebPermissionGrant() {
        if (pendingPermissionGrant == null) return
        window.decorView.removeCallbacks(grantPermissionFallback)
        if (!resumed) return
        if (hasWindowFocus()) {
            window.decorView.post(grantPermissionFallback)
        } else {
            // Wait briefly for the system permission sheet to dismiss and return focus.
            window.decorView.postDelayed(grantPermissionFallback, 150L)
        }
    }

    private fun flushPendingWebPermissionNow() {
        window.decorView.removeCallbacks(grantPermissionFallback)
        val request = pendingPermissionGrant ?: return
        pendingPermissionGrant = null
        completeWebPermission(request)
    }

    private fun completeWebPermission(request: PermissionRequest) {
        if (!active || web == null || !ServerOrigin.sameOrigin(config.server, request.origin.toString())) {
            request.deny()
            return
        }
        val allowed = request.resources.filter { resource ->
            when (resource) {
                PermissionRequest.RESOURCE_AUDIO_CAPTURE -> granted(Manifest.permission.RECORD_AUDIO)
                PermissionRequest.RESOURCE_VIDEO_CAPTURE -> granted(Manifest.permission.CAMERA)
                else -> false
            }
        }
        if (allowed.isEmpty()) request.deny()
        else request.grant(allowed.toTypedArray())
    }

    private fun showSettings() {
        if (config.useLocalNode && LocalNodeManager.isAvailable(this)) {
            dialog = showLocalNodeDialog(
                openMeshSettings = {
                    val settingsUrl = config.server + "/?view=settings"
                    val currentWeb = web
                    if (currentWeb != null) currentWeb.loadUrl(settingsUrl)
                    else {
                        pendingPath = "/?view=settings"
                        openArchive()
                    }
                },
                useRemoteServer = { showRemoteConnectionSettings() },
            ).also {
                it.setOnDismissListener { dismissed -> if (dialog === dismissed) dialog = null }
            }
            return
        }
        showRemoteConnectionSettings()
    }

    private fun showRemoteConnectionSettings() {
        dialog = showConnectionDialog(config, connect = { origin, token ->
            openArchive { origin to token }
        }, browse = { origin ->
            showStatus(R.string.opening)
            TimerNotificationService.stop(this)
            background({
                config.clearToken(origin)
                WidgetStateStore(this).apply {
                    clearTimer()
                    clearHypothesis()
                }
            }) {
                LiveSyncBus.publishTimer(TimerState())
                LiveSyncBus.publishHypothesis(null)
                StopwatchWidgetProvider.updateAll(this, TimerState(), paired = false)
                HypothesisWidgetProvider.requestRefresh(this)
                disposeWeb()
                CookieManager.getInstance().removeAllCookies { if (active) loadPage() }
            }
        }, useLocalNode = if (LocalNodeManager.isAvailable(this)) {
            {
                config.enableLocalNodeMode()
                openArchive()
            }
        } else null).also {
            it.setOnDismissListener { dismissed -> if (dialog === dismissed) dialog = null }
        }
    }

    private fun updateNativeHeaderVisibility(failed: Boolean = false) {
        val localAppMode = config.useLocalNode && LocalNodeManager.isAvailable(this)
        // In local-node standalone mode, show the universal OSL interface edge-to-edge
        // just like macOS and web (Settings -> Mesh node manages peers/keys directly).
        ui.nativeHeader.isVisible = !localAppMode || failed
    }

    private fun showStatus(message: Int, failed: Boolean = false) {
        updateNativeHeaderVisibility(failed = failed)
        ui.host.text = if (config.isLocalNode) getString(R.string.local_node_title) else config.server.removePrefix("https://").removePrefix("http://")
        ui.message.setText(message)
        ui.progress.isVisible = !failed
        ui.retry.apply {
            isVisible = failed
            val reconnect = message == R.string.auth_error || message == R.string.pair_error
            setText(if (reconnect) R.string.reconnect else R.string.retry)
            setOnClickListener { if (reconnect) showSettings() else openArchive() }
        }
        ui.status.isVisible = true
        ui.connection.isEnabled = failed
    }

    private fun failed(message: Int) {
        if (!active) return
        if (web == null) return showStatus(message, failed = true)
        // A failed attempt to change accounts leaves the previous page intact.
        ui.connection.isEnabled = true
        ui.status.isVisible = false
        dialog = MaterialAlertDialogBuilder(this).setMessage(message)
            .setPositiveButton(R.string.connection) { _, _ -> showSettings() }
            .setNegativeButton(android.R.string.cancel, null).show()
    }

    private fun <T> background(work: () -> T, localMode: Boolean = false, ready: (T) -> Unit) {
        io.execute {
            try {
                val result = work()
                runOnUiThread { if (active) ready(result) }
            } catch (e: Exception) {
                val message = when (e) {
                    is ServerException -> if (e.status in listOf(401, 403)) R.string.auth_error else R.string.session_error
                    is IOException -> if (localMode) R.string.local_node_error else R.string.connection_error
                    is IllegalArgumentException -> R.string.pair_error
                    else -> R.string.session_error
                }
                runOnUiThread { failed(message) }
            }
        }
    }

    private fun openArchive(login: (() -> Pair<String, String>)? = null) {
        val localMode = login == null && config.useLocalNode && LocalNodeManager.isAvailable(this)
        if (login == null && !localMode && !config.paired) return loadPage()
        showStatus(when {
            localMode -> R.string.starting_node
            login == null -> R.string.opening
            else -> R.string.connecting
        })
        val origin = config.server
        val generation = config.generation
        background({
            when {
                localMode -> {
                    val endpoint = LocalNodeManager.ensureRunning(this)
                    val current = config.snapshot()
                    current to ServerClient(endpoint.origin, endpoint.token).localSessionCookies(endpoint.capability)
                }
                login == null -> {
                    val current = config.snapshot()
                    current to ServerClient(current.origin, current.token).sessionCookies()
                }
                else -> {
                    val (target, token) = login()
                    val cookies = ServerClient(target, token).sessionCookies()
                    config.setTokenIfUnchanged(origin, generation, token, target) to cookies
                }
            }
        }, localMode = localMode) { (session, cookies) ->
            val currentSession = if (localMode && config.useLocalNode && config.server == session.origin) {
                true
            } else {
                config.isCurrent(session)
            }
            if (!currentSession) {
                // If another local-node caller restarted on a new port while we were starting,
                // seamlessly re-attach instead of freezing on "Starting local node…".
                if (localMode && config.useLocalNode) openArchive()
                return@background
            }
            disposeWeb()
            val manager = CookieManager.getInstance()
            manager.setAcceptCookie(true)
            // A WebView can request the owner page only after Android has installed all cookies.
            fun install(index: Int) {
                if (!active) return
                val stillCurrent = if (localMode && config.useLocalNode && config.server == session.origin) {
                    true
                } else {
                    config.isCurrent(session)
                }
                if (!stillCurrent) return
                if (index == cookies.size) {
                    manager.flush()
                    return loadPage()
                }
                manager.setCookie(session.origin, cookies[index]) { accepted ->
                    if (accepted) install(index + 1) else failed(R.string.session_error)
                }
            }
            manager.removeAllCookies { install(0) }
        }
    }

    private fun loadPage() {
        showStatus(R.string.opening)
        val view = WebView(this)
        web = view
        view.setBackgroundColor(getColor(R.color.surface))
        view.isFocusable = true
        view.isFocusableInTouchMode = true
        view.addJavascriptInterface(AndroidWebBridge(), "AndroidBridge")
        with(view.settings) {
            javaScriptEnabled = true; domStorageEnabled = true
            allowFileAccess = false
            // Only picker-granted content URIs are available; no storage-read permission is requested.
            allowContentAccess = true
            mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
            mediaPlaybackRequiresUserGesture = false
            setSupportMultipleWindows(true)
            userAgentString = "$userAgentString open-source-life-android/0.1"
        }
        CookieManager.getInstance().setAcceptThirdPartyCookies(view, false)
        view.webViewClient = object : WebViewClient() {
            override fun onPageStarted(v: WebView, url: String?, favicon: Bitmap?) {
                if (v === web) trustedOrigin = url != null && ServerOrigin.sameOrigin(config.server, url)
            }
            override fun shouldOverrideUrlLoading(v: WebView, request: WebResourceRequest): Boolean {
                val uri = request.url
                if (ServerOrigin.sameOrigin(config.server, uri.toString())) return false
                if (request.isForMainFrame || request.hasGesture()) {
                    openExternalUri(uri)
                }
                return true
            }
            private fun markPageReady(v: WebView, url: String?) {
                if (v !== web) return
                trustedOrigin = url != null && ServerOrigin.sameOrigin(config.server, url)
                ui.archive.removeCallbacks(pageTimeout)
                ui.status.isVisible = false
                ui.connection.isEnabled = true
                updateNativeHeaderVisibility(failed = false)
                pushPlatformStateToWeb()
            }
            override fun onPageCommitVisible(v: WebView, url: String) {
                markPageReady(v, url)
            }
            override fun onPageFinished(v: WebView, url: String?) {
                if (v === web && ui.status.isVisible) {
                    markPageReady(v, url)
                }
            }
            override fun onReceivedError(v: WebView, request: WebResourceRequest, error: WebResourceError) {
                if (request.isForMainFrame) {
                    pageFailed(v, if (config.isLocalNode) R.string.local_node_error else R.string.connection_error)
                }
            }
            override fun onReceivedHttpError(v: WebView, request: WebResourceRequest, response: WebResourceResponse) {
                if (request.isForMainFrame) pageFailed(v,
                    if (response.statusCode in listOf(401, 403)) R.string.auth_error
                    else if (config.isLocalNode) R.string.local_node_error else R.string.connection_error)
            }
            override fun onRenderProcessGone(v: WebView, detail: RenderProcessGoneDetail): Boolean {
                pageFailed(v, R.string.render_error)
                return true
            }
        }
        view.webChromeClient = object : WebChromeClient() {
            override fun onCreateWindow(
                v: WebView,
                isDialog: Boolean,
                isUserGesture: Boolean,
                resultMsg: Message?,
            ): Boolean {
                if (web !== v || !isUserGesture || resultMsg == null) return false
                val transport = resultMsg.obj as? WebView.WebViewTransport ?: return false
                val popup = WebView(this@MainActivity)
                var destroyed = false
                val cleanup = Runnable {
                    if (!destroyed) {
                        destroyed = true
                        popup.destroy()
                    }
                }
                popup.webViewClient = object : WebViewClient() {
                    override fun shouldOverrideUrlLoading(pv: WebView, request: WebResourceRequest): Boolean {
                        openExternalUri(request.url)
                        pv.removeCallbacks(cleanup)
                        cleanup.run()
                        return true
                    }
                }
                popup.postDelayed(cleanup, 5_000L)
                transport.webView = popup
                resultMsg.sendToTarget()
                return true
            }
            override fun onShowFileChooser(v: WebView, callback: ValueCallback<Array<Uri>>, params: FileChooserParams): Boolean {
                if (web !== v || fileCallback != null) return false
                fileCallback = callback
                return try { files.launch(params.createIntent()); true } catch (_: Exception) { fileCallback = null; false }
            }
            override fun onPermissionRequest(request: PermissionRequest) {
                runOnUiThread {
                    if (web !== view || !ServerOrigin.sameOrigin(config.server, request.origin.toString())) {
                        request.deny()
                        return@runOnUiThread
                    }
                    val needed = request.resources.mapNotNull {
                        when (it) {
                            PermissionRequest.RESOURCE_AUDIO_CAPTURE -> Manifest.permission.RECORD_AUDIO
                            PermissionRequest.RESOURCE_VIDEO_CAPTURE -> Manifest.permission.CAMERA
                            else -> null
                        }
                    }.distinct()
                    if (needed.isEmpty()) {
                        request.deny()
                        return@runOnUiThread
                    }
                    val missing = needed.filterNot(::granted)
                    if (missing.isEmpty()) {
                        completeWebPermission(request)
                    } else {
                        webPermission?.deny()
                        pendingPermissionGrant?.deny()
                        pendingPermissionGrant = null
                        window.decorView.removeCallbacks(grantPermissionFallback)
                        webPermission = request
                        permissions.launch(missing.toTypedArray())
                    }
                }
            }
            override fun onPermissionRequestCanceled(request: PermissionRequest) {
                if (webPermission == request) webPermission = null
                if (pendingPermissionGrant == request) {
                    pendingPermissionGrant = null
                    window.decorView.removeCallbacks(grantPermissionFallback)
                }
            }
        }
        ui.archive.addView(view, 0)
        ui.archive.postDelayed(pageTimeout, 30_000)
        val initialPath = pendingPath
        pendingPath = "/"
        trustedOrigin = true
        view.loadUrl(config.server + initialPath)
        ensureTimerNotification()
        StopwatchWidgetProvider.requestRefresh(this)
        HypothesisWidgetProvider.requestRefresh(this)
    }

    private fun openExternalUri(uri: Uri?): Boolean {
        val scheme = uri?.scheme?.lowercase() ?: return false
        if (scheme !in listOf("https", "http", "mailto", "tel", "obsidian")) return false
        if (scheme in listOf("https", "http") && uri.host.isNullOrBlank()) return false
        return runCatching { startActivity(Intent(Intent.ACTION_VIEW, uri)) }.isSuccess
    }

    private fun readOpenPath(intent: Intent?): String? {
        val raw = intent?.getStringExtra(TimerNotificationService.EXTRA_OPEN_PATH) ?: return null
        return if (raw.startsWith("/") && !raw.startsWith("//")) raw else null
    }

    private fun handlePingActionIntent(intent: Intent?) {
        val pingId = intent?.getStringExtra(AgentPingController.EXTRA_PING_ID)?.trim().orEmpty()
        if (pingId.isEmpty()) return
        val option = intent?.getStringExtra(AgentPingController.EXTRA_OPTION)?.trim().orEmpty()
        intent?.removeExtra(AgentPingController.EXTRA_PING_ID)
        intent?.removeExtra(AgentPingController.EXTRA_OPTION)
        AgentPingController.respond(
            context = this,
            pingId = pingId,
            status = DevicePing.STATUS_ACKNOWLEDGED,
            selectedOption = option,
        )
    }

    private fun ensureTimerNotification() {
        if (!TimerNotificationService.isEnabled(this)) return
        val ready = config.paired || (config.useLocalNode && LocalNodeManager.isAvailable(this))
        if (!ready) return
        if (TimerNotificationService.canPostNotifications(this)) {
            TimerNotificationService.sync(this)
        } else if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU && !askedNotificationPermission) {
            askedNotificationPermission = true
            notificationPermission.launch(Manifest.permission.POST_NOTIFICATIONS)
        }
    }

    private fun pageFailed(view: WebView, message: Int) {
        if (view !== web || !active) return
        disposeWeb()
        failed(message)
    }

    companion object {
        /** Opens Open Source Life in its own standalone app task, separate from the Home launcher. */
        fun createStandaloneIntent(context: Context, openPath: String? = null): Intent =
            Intent(context, MainActivity::class.java).apply {
                if (openPath == null) {
                    action = Intent.ACTION_MAIN
                    addCategory(Intent.CATEGORY_LAUNCHER)
                    addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_RESET_TASK_IF_NEEDED)
                } else {
                    addFlags(
                        Intent.FLAG_ACTIVITY_NEW_TASK or
                            Intent.FLAG_ACTIVITY_SINGLE_TOP or
                            Intent.FLAG_ACTIVITY_CLEAR_TOP,
                    )
                    putExtra(TimerNotificationService.EXTRA_OPEN_PATH, openPath)
                }
            }
        fun createPingActionIntent(
            context: Context,
            pingId: String,
            option: String,
            openPath: String,
        ): Intent = createStandaloneIntent(context, openPath).apply {
            putExtra(AgentPingController.EXTRA_PING_ID, pingId)
            putExtra(AgentPingController.EXTRA_OPTION, option)
        }
    }
}
