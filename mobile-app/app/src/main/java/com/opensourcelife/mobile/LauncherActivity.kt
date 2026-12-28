package com.opensourcelife.mobile

import android.Manifest
import android.animation.ObjectAnimator
import android.animation.ValueAnimator
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.ColorStateList
import android.content.res.Configuration
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.Gravity
import android.view.HapticFeedbackConstants
import android.view.KeyEvent
import android.view.LayoutInflater
import android.view.View
import android.view.ViewGroup
import android.view.WindowManager
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputMethodManager
import android.widget.LinearLayout
import android.widget.PopupMenu
import android.widget.TextView
import android.widget.Toast
import androidx.core.widget.doAfterTextChanged
import androidx.activity.OnBackPressedCallback
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AlertDialog
import androidx.appcompat.app.AppCompatActivity
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.isVisible
import androidx.recyclerview.widget.ItemTouchHelper
import androidx.recyclerview.widget.LinearLayoutManager
import androidx.recyclerview.widget.RecyclerView
import com.google.android.material.button.MaterialButton
import com.google.android.material.card.MaterialCardView
import com.google.android.material.dialog.MaterialAlertDialogBuilder
import com.google.android.material.shape.ShapeAppearanceModel
import com.opensourcelife.mobile.databinding.ActivityLauncherBinding
import com.opensourcelife.mobile.databinding.DialogStopwatchManageBinding
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Collections
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference

/**
 * Minimal Android home screen launcher combining o-OS text-only chosen apps
 * with a live realtime-synced stopwatch and weekly hypothesis strip.
 */
class LauncherActivity : AppCompatActivity() {
    private val io = Executors.newSingleThreadExecutor()
    private val sseExecutor = Executors.newSingleThreadExecutor()
    private val mainHandler = Handler(Looper.getMainLooper())

    private lateinit var ui: ActivityLauncherBinding
    private lateinit var config: ServerConfig
    private lateinit var repo: LauncherRepository
    private lateinit var store: WidgetStateStore
    private lateinit var adapter: FavoriteAppsAdapter
    private lateinit var mediaCapture: LauncherMediaCapture
    private lateinit var mediaQueue: PendingMediaQueue
    private var holdController: HoldToRecordController? = null

    private var allApps: List<LaunchableApp> = emptyList()
    private var favoriteIds: List<String> = emptyList()
    private var isDefaultHome: Boolean = false
    private var orderRevision: Int = 0
    private var savingOrder: Boolean = false
    private var timerState: TimerState = TimerState()
    private var hypothesisState: HypothesisState? = null
    private var activeDialog: AlertDialog? = null
    private var dotPulseAnimator: ObjectAnimator? = null
    private var captureMode: CaptureMode = CaptureMode.AUDIO
    private var pendingVideoSelect: Boolean = false
    private var dualCameras: Boolean = false
    private var lastResponsiveKey: String = ""
    private var baseBottomInsetPx: Int = 0

    private val foregroundSseAlive = AtomicBoolean(false)
    private val foregroundSseClient = AtomicReference<TimerSyncClient?>(null)
    private var askedNotificationPermission = false

    private val capturePermissions = registerForActivityResult(
        ActivityResultContracts.RequestMultiplePermissions(),
    ) { results ->
        val micGranted = results[Manifest.permission.RECORD_AUDIO] == true || hasPermission(Manifest.permission.RECORD_AUDIO)
        val camGranted = results[Manifest.permission.CAMERA] == true || hasPermission(Manifest.permission.CAMERA)
        if (pendingVideoSelect) {
            pendingVideoSelect = false
            if (micGranted && camGranted) {
                selectCaptureMode(CaptureMode.VIDEO)
            } else {
                selectCaptureMode(CaptureMode.AUDIO)
                showRecordStatus(getString(R.string.launcher_record_permission_needed))
            }
        } else if (!micGranted) {
            showRecordStatus(getString(R.string.launcher_record_permission_needed))
        }
    }

    private val recordTicker = object : Runnable {
        override fun run() {
            if (isFinishing || isDestroyed || !mediaCapture.isRecording) return
            ui.recordLabel.text = getString(
                R.string.launcher_record_live,
                RecordingFilenames.formatDuration(mediaCapture.elapsedMs),
            )
            mainHandler.postDelayed(this, 250L)
        }
    }

    private val clearRecordStatus = Runnable {
        if (!isFinishing && !isDestroyed && ::ui.isInitialized) {
            ui.recordStatus.isVisible = false
        }
    }

    private val notificationPermission = registerForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (granted && (config.paired || (config.useLocalNode && LocalNodeManager.isAvailable(this)))) {
            TimerNotificationService.sync(this)
            stopForegroundSse()
        }
    }

    private val clockTicker = object : Runnable {
        override fun run() {
            if (isFinishing || isDestroyed) return
            updateClockTexts()
            if (timerState.running != null) {
                mainHandler.postDelayed(this, 1000L)
            }
        }
    }

    private val onTimerUpdate: (TimerState) -> Unit = { state ->
        if (!isFinishing && !isDestroyed) {
            timerState = state
            renderStopwatch()
        }
    }

    private val onHypothesisUpdate: (HypothesisState?) -> Unit = { state ->
        if (!isFinishing && !isDestroyed) {
            hypothesisState = state
            renderHypothesis()
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        config = ServerConfig(this)
        repo = LauncherRepository(this)
        store = WidgetStateStore(this)
        mediaCapture = LauncherMediaCapture(this)
        mediaQueue = PendingMediaQueue(this)
        dualCameras = mediaCapture.hasDualCameras()
        repo.registerPackageWatcher()

        ui = ActivityLauncherBinding.inflate(layoutInflater)
        setContentView(ui.root)

        ViewCompat.setOnApplyWindowInsetsListener(ui.root) { view, insets ->
            val area = insets.getInsets(
                WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout(),
            )
            val ime = insets.getInsets(WindowInsetsCompat.Type.ime())
            baseBottomInsetPx = area.bottom
            view.setPadding(area.left, area.top, area.right, maxOf(area.bottom, ime.bottom))
            applyResponsiveLayout()
            if (ime.bottom > area.bottom && captureMode == CaptureMode.NOTE) {
                ui.launcherCardsScroll.post { ui.launcherCardsScroll.fullScroll(View.FOCUS_DOWN) }
            }
            WindowInsetsCompat.CONSUMED
        }

        ui.launcherRoot.addOnLayoutChangeListener { _, left, top, right, bottom, oldLeft, oldTop, oldRight, oldBottom ->
            val w = right - left
            val h = bottom - top
            if (w > 0 && h > 0 && (w != oldRight - oldLeft || h != oldBottom - oldTop)) {
                applyResponsiveLayout(w, h)
            }
        }
        applyResponsiveLayout()

        setupTopBar()
        setupFavoritesList()
        setupStopwatchViews()
        setupRecordCard()
        setupHypothesisStrip()

        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                if (activeDialog?.isShowing == true) {
                    activeDialog?.dismiss()
                } else if (captureMode == CaptureMode.NOTE) {
                    selectCaptureMode(CaptureMode.AUDIO)
                } else if (!isDefaultHome) {
                    isEnabled = false
                    onBackPressedDispatcher.onBackPressed()
                }
            }
        })

        // Immediately render cached state for zero-flicker cold start.
        timerState = store.loadTimer()
        hypothesisState = store.loadHypothesis()
        renderStopwatch()
        renderHypothesis()
        loadLauncherState()
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        lastResponsiveKey = ""
        applyResponsiveLayout()
        updateRecordPreviewCardOrientation()
        mediaCapture.updatePreviewTransform()
    }

    override fun onStart() {
        super.onStart()
        LiveSyncBus.addTimerListener(onTimerUpdate)
        LiveSyncBus.addHypothesisListener(onHypothesisUpdate)

        timerState = store.loadTimer()
        hypothesisState = store.loadHypothesis()
        renderStopwatch()
        renderHypothesis()

        val ready = config.paired || (config.useLocalNode && LocalNodeManager.isAvailable(this))
        if (ready) {
            ensureTimerNotification()
            if (config.paired && !TimerNotificationService.isSseActive()) {
                startForegroundSse()
            }
        }
        refreshRemoteStates()
    }

    override fun onResume() {
        super.onResume()
        loadLauncherState()
        if (config.paired || (config.useLocalNode && LocalNodeManager.isAvailable(this))) {
            TimerNotificationService.sync(this)
            flushPendingRecordings(silent = true)
        }
        if (captureMode == CaptureMode.VIDEO && hasPermission(Manifest.permission.CAMERA)) {
            mediaCapture.startVideoPreview(ui.recordPreview)
        }
    }

    override fun onPause() {
        stopActiveCaptureAndResetPreview()
        super.onPause()
    }

    override fun onStop() {
        LiveSyncBus.removeTimerListener(onTimerUpdate)
        LiveSyncBus.removeHypothesisListener(onHypothesisUpdate)
        stopClockTicker()
        stopDotPulse()
        stopActiveCaptureAndResetPreview()
        stopForegroundSse()
        super.onStop()
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        if (intent.hasCategory(Intent.CATEGORY_HOME)) {
            activeDialog?.dismiss()
            stopActiveCaptureAndResetPreview()
            mediaCapture.resetCameraFacing()
            selectCaptureMode(CaptureMode.AUDIO)
            loadLauncherState()
            refreshRemoteStates()
        }
    }

    override fun onDestroy() {
        activeDialog?.dismiss()
        stopClockTicker()
        stopDotPulse()
        mainHandler.removeCallbacks(recordTicker)
        mainHandler.removeCallbacks(clearRecordStatus)
        handleCaptureOutcome(mediaCapture.release())
        stopForegroundSse()
        repo.unregisterPackageWatcher()
        io.shutdownNow()
        sseExecutor.shutdownNow()
        super.onDestroy()
    }

    private fun setupTopBar() {
        ui.btnApps.setOnClickListener { openAppSearch(choosing = false) }
        ui.btnArchive.setOnClickListener { openArchive("/") }
        ui.btnSettings.setOnClickListener {
            startActivity(Intent(this, LauncherSettingsActivity::class.java))
        }
        ui.btnChooseApps.setOnClickListener { openAppSearch(choosing = true) }
    }

    private fun applyResponsiveLayout(rootWidthPx: Int = ui.launcherRoot.width, rootHeightPx: Int = ui.launcherRoot.height) {
        val density = resources.displayMetrics.density.coerceAtLeast(1f)
        val cfg = resources.configuration
        val usableW = if (rootWidthPx > 0) {
            (rootWidthPx - ui.launcherRoot.paddingLeft - ui.launcherRoot.paddingRight).coerceAtLeast(0)
        } else if (cfg.screenWidthDp > 0) {
            dpToPx(cfg.screenWidthDp)
        } else {
            resources.displayMetrics.widthPixels
        }
        val usableH = if (rootHeightPx > 0) {
            (rootHeightPx - ui.launcherRoot.paddingTop - baseBottomInsetPx).coerceAtLeast(0)
        } else if (cfg.screenHeightDp > 0) {
            dpToPx(cfg.screenHeightDp)
        } else {
            resources.displayMetrics.heightPixels
        }
        val widthDp = (usableW / density).toInt()
        val heightDp = (usableH / density).toInt()
        val spec = computeLauncherLayoutSpec(widthDp, heightDp)
        val hPadPx = dpToPx(spec.horizontalPaddingDp)
        val innerW = (usableW - hPadPx * 2).coerceAtLeast(0)
        val key = "${spec.twoPane}:$innerW:${spec.bodyMaxWidthDp}:${spec.cardsPaneWidthDp}:${spec.horizontalPaddingDp}:${spec.topPaddingDp}"
        if (key == lastResponsiveKey) return
        lastResponsiveKey = key

        ui.launcherContainer.setPaddingRelative(
            hPadPx,
            dpToPx(spec.topPaddingDp),
            hPadPx,
            dpToPx(spec.bottomPaddingDp),
        )
        applyReadableMaxWidth(ui.launcherTopBar, innerW, spec.topBarMaxWidthDp)
        applyReadableMaxWidth(ui.launcherBody, innerW, spec.bodyMaxWidthDp)

        ui.launcherBody.orientation = if (spec.twoPane) LinearLayout.HORIZONTAL else LinearLayout.VERTICAL
        ui.launcherBody.gravity = if (spec.twoPane) Gravity.CENTER_VERTICAL else Gravity.NO_GRAVITY

        val targetHypParent: ViewGroup = if (spec.twoPane) ui.launcherCardsPane else ui.launcherBody
        if (ui.hypothesisStrip.parent !== targetHypParent) {
            (ui.hypothesisStrip.parent as? ViewGroup)?.removeView(ui.hypothesisStrip)
            targetHypParent.addView(ui.hypothesisStrip, 0)
        }
        (ui.hypothesisStrip.layoutParams as? ViewGroup.MarginLayoutParams)?.let { lp ->
            lp.topMargin = if (spec.twoPane) 0 else dpToPx(12)
            lp.bottomMargin = if (spec.twoPane) dpToPx(12) else 0
            ui.hypothesisStrip.layoutParams = lp
        }

        (ui.launcherAppsPane.layoutParams as? LinearLayout.LayoutParams)?.let { lp ->
            if (spec.twoPane) {
                lp.width = 0
                lp.height = ViewGroup.LayoutParams.MATCH_PARENT
                lp.weight = 1f
                lp.marginEnd = dpToPx(spec.paneGapDp)
            } else {
                lp.width = ViewGroup.LayoutParams.MATCH_PARENT
                lp.height = 0
                lp.weight = 1f
                lp.marginEnd = 0
            }
            ui.launcherAppsPane.layoutParams = lp
        }

        (ui.launcherCardsScroll.layoutParams as? LinearLayout.LayoutParams)?.let { lp ->
            if (spec.twoPane) {
                lp.width = spec.cardsPaneWidthDp?.let { dpToPx(it) } ?: 0
                lp.height = ViewGroup.LayoutParams.MATCH_PARENT
                lp.weight = if (spec.cardsPaneWidthDp != null) 0f else 1f
            } else {
                lp.width = ViewGroup.LayoutParams.MATCH_PARENT
                lp.height = ViewGroup.LayoutParams.WRAP_CONTENT
                lp.weight = 0f
            }
            ui.launcherCardsScroll.layoutParams = lp
        }
        ui.launcherCardsPane.gravity = if (spec.twoPane) Gravity.CENTER_VERTICAL else Gravity.BOTTOM
        updateRecordPreviewCardOrientation()
    }

    private fun updateRecordPreviewCardOrientation() {
        val isLandscape = resources.configuration.orientation == Configuration.ORIENTATION_LANDSCAPE
        val targetW = dpToPx(if (isLandscape) 96 else 54)
        val targetH = dpToPx(if (isLandscape) 54 else 96)
        ui.recordPreviewCard.layoutParams?.let { lp ->
            if (lp.width != targetW || lp.height != targetH) {
                lp.width = targetW
                lp.height = targetH
                ui.recordPreviewCard.layoutParams = lp
            }
        }
        if (captureMode == CaptureMode.VIDEO) {
            mediaCapture.updatePreviewTransform()
        }
    }

    private fun setupFavoritesList() {
        adapter = FavoriteAppsAdapter(onClick = { app -> launchApp(app) })
        ui.favoritesList.layoutManager = LinearLayoutManager(this)
        ui.favoritesList.adapter = adapter

        val touchHelper = ItemTouchHelper(object : ItemTouchHelper.SimpleCallback(
            ItemTouchHelper.UP or ItemTouchHelper.DOWN,
            0,
        ) {
            private var dragStartOrder: List<String>? = null

            override fun isLongPressDragEnabled(): Boolean = !savingOrder

            override fun onSelectedChanged(viewHolder: RecyclerView.ViewHolder?, actionState: Int) {
                super.onSelectedChanged(viewHolder, actionState)
                if (actionState == ItemTouchHelper.ACTION_STATE_DRAG) {
                    dragStartOrder = favoriteIds.toList()
                    viewHolder?.itemView?.apply {
                        setBackgroundResource(R.drawable.launcher_drag_bg)
                        animate().scaleX(1.03f).scaleY(1.03f).alpha(0.96f).setDuration(140L).start()
                    }
                }
            }

            override fun onMove(
                recyclerView: RecyclerView,
                viewHolder: RecyclerView.ViewHolder,
                target: RecyclerView.ViewHolder,
            ): Boolean {
                val from = viewHolder.bindingAdapterPosition
                val to = target.bindingAdapterPosition
                if (from == RecyclerView.NO_POSITION || to == RecyclerView.NO_POSITION) return false
                adapter.move(from, to)
                return true
            }

            override fun onSwiped(viewHolder: RecyclerView.ViewHolder, direction: Int) {}

            override fun clearView(recyclerView: RecyclerView, viewHolder: RecyclerView.ViewHolder) {
                super.clearView(recyclerView, viewHolder)
                viewHolder.itemView.apply {
                    setBackgroundResource(R.drawable.launcher_item_ripple)
                    animate().scaleX(1f).scaleY(1f).alpha(1f).setDuration(140L).start()
                }
                val before = dragStartOrder
                dragStartOrder = null
                val after = adapter.currentIds()
                if (before != null && before != after) {
                    persistReorderedFavorites(before, after)
                }
            }
        })
        touchHelper.attachToRecyclerView(ui.favoritesList)
    }

    private fun setupStopwatchViews() {
        ui.stopwatchBody.setOnClickListener {
            if (!config.paired) {
                openConnectionDialog()
            } else {
                showStopwatchManageDialog()
            }
        }
        ui.btnStopwatchPrimary.setOnClickListener {
            if (!config.paired) {
                openConnectionDialog()
            } else if (timerState.running != null) {
                performStopTimer()
            } else {
                performStartTimer(title = "", project = "", projectColor = "")
            }
        }
        ui.btnStopwatchPrimary.setOnLongClickListener { view ->
            val running = timerState.running
            if (!config.paired || running == null) return@setOnLongClickListener false
            view.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS)
            showStopEarlierMenu(view, running)
            true
        }
        ui.btnStopwatchSecondary.setOnClickListener {
            if (!config.paired) return@setOnClickListener
            if (timerState.running != null) {
                showStopwatchManageDialog()
            } else {
                val last = timerState.latest ?: return@setOnClickListener
                performStartTimer(
                    title = last.title,
                    project = last.project,
                    projectColor = last.projectColor,
                )
            }
        }
    }

    private fun setupHypothesisStrip() {
        ui.hypothesisStrip.setOnClickListener {
            val weekId = hypothesisState?.weekId.orEmpty()
            val path = if (weekId.isNotBlank()) "/$weekId/" else "/"
            openArchive(path)
        }
    }

    private fun setupRecordCard() {
        ui.btnModeAudio.setOnClickListener {
            if (!mediaCapture.isRecording) selectCaptureMode(CaptureMode.AUDIO)
        }
        ui.btnModeVideo.setOnClickListener {
            if (mediaCapture.isRecording) return@setOnClickListener
            val needed = missingPermissionsFor(CaptureMode.VIDEO)
            if (needed.isEmpty()) {
                selectCaptureMode(CaptureMode.VIDEO)
            } else {
                pendingVideoSelect = true
                selectCaptureMode(captureMode)
                capturePermissions.launch(needed)
            }
        }
        ui.btnModeNote.setOnClickListener {
            if (mediaCapture.isRecording) return@setOnClickListener
            selectCaptureMode(CaptureMode.NOTE, focusNote = true)
        }
        ui.btnRecordFlip.setOnClickListener {
            if (!mediaCapture.isRecording && captureMode == CaptureMode.VIDEO) {
                mediaCapture.toggleCameraFacing(ui.recordPreview)
            }
        }
        ui.noteInput.doAfterTextChanged { text ->
            ui.btnNoteSave.isEnabled = !text.isNullOrBlank()
        }
        ui.btnNoteSave.setOnClickListener { submitInlineNote() }

        holdController = HoldToRecordController(
            target = ui.btnRecord,
            onStartHold = { onResult ->
                val needed = missingPermissionsFor(captureMode)
                if (needed.isNotEmpty()) {
                    pendingVideoSelect = captureMode == CaptureMode.VIDEO
                    capturePermissions.launch(needed)
                    onResult(false)
                    return@HoldToRecordController
                }
                ui.recordLabel.setText(R.string.launcher_record_starting)
                mediaCapture.startRecording(captureMode) { started ->
                    if (isFinishing || isDestroyed) {
                        onResult(false)
                        return@startRecording
                    }
                    if (started) {
                        applyRecordSurface(recording = true)
                        mainHandler.removeCallbacks(recordTicker)
                        mainHandler.post(recordTicker)
                        onResult(true)
                    } else {
                        applyRecordSurface(recording = false)
                        showRecordStatus(getString(R.string.launcher_record_failed))
                        onResult(false)
                    }
                }
            },
            onReleaseHold = {
                mainHandler.removeCallbacks(recordTicker)
                val outcome = mediaCapture.stopRecording()
                applyRecordSurface(recording = false)
                handleCaptureOutcome(outcome)
            },
            onShortTap = {
                showRecordStatus(getString(R.string.launcher_record_too_short))
            },
        )
        selectCaptureMode(CaptureMode.AUDIO)
    }

    private fun hasPermission(permission: String): Boolean =
        checkSelfPermission(permission) == PackageManager.PERMISSION_GRANTED

    private fun missingPermissionsFor(mode: CaptureMode): Array<String> = when (mode) {
        CaptureMode.NOTE -> emptyArray()
        CaptureMode.AUDIO, CaptureMode.VIDEO -> buildList {
            if (!hasPermission(Manifest.permission.RECORD_AUDIO)) add(Manifest.permission.RECORD_AUDIO)
            if (mode == CaptureMode.VIDEO && !hasPermission(Manifest.permission.CAMERA)) add(Manifest.permission.CAMERA)
        }.toTypedArray()
    }

    private fun selectCaptureMode(mode: CaptureMode, focusNote: Boolean = false) {
        captureMode = mode
        ui.recordModeGroup.check(
            when (mode) {
                CaptureMode.AUDIO -> R.id.btn_mode_audio
                CaptureMode.VIDEO -> R.id.btn_mode_video
                CaptureMode.NOTE -> R.id.btn_mode_note
            },
        )
        val isVideo = mode == CaptureMode.VIDEO
        val isNote = mode == CaptureMode.NOTE
        ui.recordPreviewCard.isVisible = isVideo
        ui.btnRecordFlip.isVisible = isVideo && dualCameras
        ui.btnRecord.isVisible = !isNote
        ui.noteComposer.isVisible = isNote
        if (isVideo && hasPermission(Manifest.permission.CAMERA)) {
            mediaCapture.startVideoPreview(ui.recordPreview)
        } else {
            mediaCapture.stopVideoPreview()
        }
        applyRecordSurface(recording = mediaCapture.isRecording)
        if (isNote && focusNote) {
            focusNoteInput()
        } else if (!isNote) {
            hideNoteKeyboard()
        }
    }

    private fun applyRecordSurface(recording: Boolean) {
        val density = resources.displayMetrics.density
        ui.recordCard.strokeWidth = 0
        ui.btnRecord.strokeWidth = 0
        ui.noteComposer.strokeWidth = 0
        ui.btnModeAudio.isEnabled = !recording
        ui.btnModeVideo.isEnabled = !recording
        ui.btnModeNote.isEnabled = !recording
        ui.btnRecordFlip.isEnabled = !recording

        val selectedBg = ColorStateList.valueOf(getColor(R.color.primary))
        val selectedFg = getColor(R.color.on_primary)
        val idleBg = ColorStateList.valueOf(getColor(R.color.container_high))
        val idleFg = getColor(R.color.on_surface_variant)
        fun styleModeButton(button: MaterialButton, selected: Boolean) {
            button.backgroundTintList = if (selected) selectedBg else idleBg
            button.setTextColor(if (selected) selectedFg else idleFg)
            button.iconTint = ColorStateList.valueOf(if (selected) selectedFg else idleFg)
        }
        styleModeButton(ui.btnModeAudio, captureMode == CaptureMode.AUDIO)
        styleModeButton(ui.btnModeVideo, captureMode == CaptureMode.VIDEO)
        styleModeButton(ui.btnModeNote, captureMode == CaptureMode.NOTE)

        if (recording) {
            ui.recordCard.setCardBackgroundColor(getColor(R.color.error_container))
            ui.recordCard.radius = 32f * density
            ui.btnRecord.setCardBackgroundColor(getColor(R.color.error))
            ui.btnRecord.radius = 28f * density
            val onError = getColor(R.color.on_error)
            ui.recordIcon.setImageResource(R.drawable.ic_launcher_stop)
            ui.recordIcon.imageTintList = ColorStateList.valueOf(onError)
            ui.recordLabel.setTextColor(onError)
            ui.recordLabel.text = getString(
                R.string.launcher_record_live,
                RecordingFilenames.formatDuration(mediaCapture.elapsedMs),
            )
            ui.btnRecord.contentDescription = ui.recordLabel.text
        } else {
            ui.recordCard.setCardBackgroundColor(getColor(R.color.container))
            ui.recordCard.radius = 28f * density
            ui.btnRecord.setCardBackgroundColor(getColor(R.color.container_high))
            ui.btnRecord.radius = 22f * density
            ui.recordIcon.setImageResource(
                if (captureMode == CaptureMode.VIDEO) R.drawable.ic_launcher_videocam else R.drawable.ic_launcher_mic,
            )
            ui.recordIcon.imageTintList = ColorStateList.valueOf(getColor(R.color.primary))
            ui.recordLabel.setTextColor(getColor(R.color.on_surface))
            ui.recordLabel.setText(R.string.launcher_record_hold)
            ui.btnRecord.contentDescription = getString(R.string.launcher_record_hold)
        }
    }

    private fun focusNoteInput() {
        ui.noteInput.requestFocus()
        ui.noteInput.post {
            if (isFinishing || isDestroyed || captureMode != CaptureMode.NOTE) return@post
            ui.noteInput.requestFocus()
            ui.noteInput.setSelection(ui.noteInput.text?.length ?: 0)
            val imm = getSystemService(InputMethodManager::class.java)
            imm?.showSoftInput(ui.noteInput, InputMethodManager.SHOW_IMPLICIT)
        }
    }

    private fun hideNoteKeyboard() {
        ui.noteInput.clearFocus()
        val imm = getSystemService(InputMethodManager::class.java)
        imm?.hideSoftInputFromWindow(ui.noteInput.windowToken, 0)
    }

    private fun submitInlineNote() {
        val body = ui.noteInput.text?.toString().orEmpty()
        if (body.isBlank()) return
        ui.noteInput.setText("")
        hideNoteKeyboard()
        showRecordStatus(getString(R.string.launcher_record_saving), autoHide = false)
        io.execute {
            val queued = runCatching { mediaQueue.enqueueNote(body = body) }
            if (queued.isFailure) {
                mainHandler.post { showRecordStatus(getString(R.string.launcher_note_failed)) }
                return@execute
            }
            flushPendingRecordingsSync(silent = false)
        }
    }

    private fun stopActiveCaptureAndResetPreview() {
        mainHandler.removeCallbacks(recordTicker)
        holdController?.cancel()
        if (mediaCapture.isRecording) {
            val outcome = mediaCapture.stopRecording()
            applyRecordSurface(recording = false)
            handleCaptureOutcome(outcome)
        }
        mediaCapture.stopVideoPreview()
    }

    private fun handleCaptureOutcome(outcome: LauncherMediaCapture.StopOutcome) {
        when (outcome) {
            LauncherMediaCapture.StopOutcome.None -> Unit
            LauncherMediaCapture.StopOutcome.TooShort -> showRecordStatus(getString(R.string.launcher_record_too_short))
            LauncherMediaCapture.StopOutcome.Failed -> showRecordStatus(getString(R.string.launcher_record_failed))
            is LauncherMediaCapture.StopOutcome.Saved -> {
                showRecordStatus(getString(R.string.launcher_record_saving), autoHide = false)
                io.execute {
                    runCatching { mediaQueue.enqueue(outcome.file, outcome.mode) }
                    flushPendingRecordingsSync(silent = false)
                }
            }
        }
    }

    private fun flushPendingRecordings(silent: Boolean) {
        if (mediaQueue.pendingFiles().isEmpty()) return
        io.execute { flushPendingRecordingsSync(silent = silent) }
    }

    private fun flushPendingRecordingsSync(silent: Boolean) {
        if (mediaQueue.pendingFiles().isEmpty()) return
        if (config.useLocalNode && LocalNodeManager.isAvailable(this)) {
            runCatching { LocalNodeManager.ensureRunning(this) }
        }
        val snap = if (config.paired) runCatching { config.snapshot() }.getOrNull() else null
        if (snap == null || snap.token.isBlank()) {
            if (!silent) {
                mainHandler.post { showRecordStatus(getString(R.string.launcher_record_queued)) }
            }
            return
        }
        val res = mediaQueue.flush(ServerClient(snap.origin, snap.token))
        if (!silent || res.uploaded > 0) {
            mainHandler.post {
                if (isFinishing || isDestroyed) return@post
                if (res.remaining == 0 && res.uploaded > 0) {
                    showRecordStatus(getString(R.string.launcher_record_saved))
                } else if (res.remaining > 0) {
                    showRecordStatus(getString(R.string.launcher_record_queued))
                }
            }
        }
    }

    private fun showRecordStatus(text: String, autoHide: Boolean = true) {
        if (isFinishing || isDestroyed || !::ui.isInitialized) return
        mainHandler.removeCallbacks(clearRecordStatus)
        ui.recordStatus.text = text
        ui.recordStatus.isVisible = true
        if (autoHide) {
            mainHandler.postDelayed(clearRecordStatus, 2_500L)
        }
    }

    private fun loadLauncherState() {
        if (savingOrder) return
        val revision = orderRevision
        io.execute {
            val result = runCatching {
                val apps = repo.loadApps()
                val favs = repo.loadAvailableFavorites(apps)
                val home = repo.isDefaultHome()
                LauncherLoadResult(apps, favs, home)
            }
            mainHandler.post {
                if (isFinishing || isDestroyed || revision != orderRevision) return@post
                result.onSuccess { data ->
                    allApps = data.apps
                    favoriteIds = data.favorites
                    isDefaultHome = data.isHome
                    renderFavorites()
                }.onFailure { err ->
                    ui.launcherError.text = err.message ?: getString(R.string.launcher_action_failed)
                    ui.launcherError.isVisible = true
                }
            }
        }
    }

    private fun renderFavorites(error: String? = null) {
        val byId = allApps.associateBy { it.id }
        val resolved = favoriteIds.mapNotNull { byId[it] }
        adapter.submit(resolved)
        ui.btnChooseApps.isVisible = resolved.isEmpty()
        ui.launcherError.isVisible = !error.isNullOrBlank()
        ui.launcherError.text = error.orEmpty()
    }

    private fun persistReorderedFavorites(previous: List<String>, next: List<String>) {
        if (savingOrder) return
        savingOrder = true
        orderRevision++
        favoriteIds = next
        val snapshotApps = allApps
        io.execute {
            val result = runCatching { repo.saveFavorites(next, snapshotApps) }
            mainHandler.post {
                savingOrder = false
                if (isFinishing || isDestroyed) return@post
                result.onFailure { err ->
                    favoriteIds = previous
                    renderFavorites()
                    Toast.makeText(
                        this,
                        err.message ?: getString(R.string.launcher_save_order_failed),
                        Toast.LENGTH_SHORT,
                    ).show()
                }
            }
        }
    }

    private fun launchApp(app: LaunchableApp) {
        runCatching {
            startActivity(repo.createLaunchIntent(app.id))
        }.onFailure { err ->
            Toast.makeText(
                this,
                err.message ?: getString(R.string.launcher_action_failed),
                Toast.LENGTH_SHORT,
            ).show()
        }
    }

    private fun openAppSearch(choosing: Boolean) {
        startActivity(
            Intent(this, AppSearchActivity::class.java)
                .putExtra(AppSearchActivity.EXTRA_CHOOSING, choosing),
        )
    }

    private fun openArchive(path: String) {
        startActivity(
            Intent(this, MainActivity::class.java)
                .addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP)
                .putExtra(TimerNotificationService.EXTRA_OPEN_PATH, path),
        )
    }

    private fun applyStopwatchSurface(running: Boolean) {
        val density = resources.displayMetrics.density
        ui.stopwatchCard.strokeWidth = 0
        if (running) {
            ui.stopwatchCard.setCardBackgroundColor(getColor(R.color.primary_container))
            ui.stopwatchCard.radius = 32f * density
            ui.stopwatchDot.setImageResource(R.drawable.widget_status_running)
            startDotPulse()
            val onContainer = getColor(R.color.on_primary_container)
            ui.stopwatchStatus.setTextColor(onContainer)
            ui.stopwatchClock.setTextColor(onContainer)
            ui.stopwatchLabel.setTextColor(onContainer)
            ui.stopwatchToday.setBackgroundResource(R.drawable.launcher_chip_running)
            ui.stopwatchToday.setTextColor(getColor(R.color.on_primary))
            val onError = getColor(R.color.on_error)
            ui.btnStopwatchPrimary.backgroundTintList = ColorStateList.valueOf(getColor(R.color.error))
            ui.btnStopwatchPrimary.setTextColor(onError)
            ui.btnStopwatchPrimary.iconTint = ColorStateList.valueOf(onError)
            val onSurface = getColor(R.color.on_surface)
            ui.btnStopwatchSecondary.backgroundTintList = ColorStateList.valueOf(getColor(R.color.surface))
            ui.btnStopwatchSecondary.setTextColor(onSurface)
            ui.btnStopwatchSecondary.iconTint = ColorStateList.valueOf(onSurface)
        } else {
            ui.stopwatchCard.setCardBackgroundColor(getColor(R.color.container))
            ui.stopwatchCard.radius = 28f * density
            ui.stopwatchDot.setImageResource(R.drawable.widget_status_idle)
            stopDotPulse()
            ui.stopwatchStatus.setTextColor(getColor(R.color.on_surface_variant))
            ui.stopwatchClock.setTextColor(getColor(R.color.on_surface))
            ui.stopwatchLabel.setTextColor(getColor(R.color.on_surface_variant))
            ui.stopwatchToday.setBackgroundResource(R.drawable.widget_chip_bg)
            ui.stopwatchToday.setTextColor(getColor(R.color.on_primary_container))
            val onPrimary = getColor(R.color.on_primary)
            ui.btnStopwatchPrimary.backgroundTintList = ColorStateList.valueOf(getColor(R.color.primary))
            ui.btnStopwatchPrimary.setTextColor(onPrimary)
            ui.btnStopwatchPrimary.iconTint = ColorStateList.valueOf(onPrimary)
            val onTonal = getColor(R.color.on_tonal)
            ui.btnStopwatchSecondary.backgroundTintList = ColorStateList.valueOf(getColor(R.color.tonal))
            ui.btnStopwatchSecondary.setTextColor(onTonal)
            ui.btnStopwatchSecondary.iconTint = ColorStateList.valueOf(onTonal)
        }
    }

    private fun startDotPulse() {
        if (dotPulseAnimator?.isRunning == true) return
        dotPulseAnimator = ObjectAnimator.ofFloat(ui.stopwatchDot, View.ALPHA, 1f, 0.35f).apply {
            duration = 900L
            repeatMode = ValueAnimator.REVERSE
            repeatCount = ValueAnimator.INFINITE
            start()
        }
    }

    private fun stopDotPulse() {
        dotPulseAnimator?.cancel()
        dotPulseAnimator = null
        if (::ui.isInitialized) {
            ui.stopwatchDot.alpha = 1f
        }
    }

    private fun renderStopwatch() {
        val paired = config.paired
        if (!paired) {
            stopClockTicker()
            applyStopwatchSurface(running = false)
            ui.stopwatchStatus.setText(R.string.widget_stopwatch_status_unpaired)
            ui.stopwatchToday.isVisible = false
            ui.stopwatchClock.setText(R.string.widget_stopwatch_zero)
            ui.stopwatchLabel.setText(R.string.widget_stopwatch_connect_hint)
            ui.btnStopwatchPrimary.setText(R.string.connect_owner)
            ui.btnStopwatchPrimary.icon = null
            ui.btnStopwatchSecondary.isVisible = false
            return
        }

        val running = timerState.running
        if (running != null) {
            applyStopwatchSurface(running = true)
            ui.stopwatchStatus.setText(R.string.widget_stopwatch_status_running)
            val label = running.displayLabel
            ui.stopwatchLabel.text = if (label.isNotBlank()) label else getString(R.string.launcher_stopwatch_untitled_hint)
            ui.btnStopwatchPrimary.setText(R.string.timer_stop)
            ui.btnStopwatchPrimary.setIconResource(R.drawable.ic_launcher_stop)
            ui.btnStopwatchSecondary.setText(R.string.launcher_stopwatch_edit)
            ui.btnStopwatchSecondary.setIconResource(R.drawable.ic_launcher_edit)
            ui.btnStopwatchSecondary.isVisible = true
            startClockTicker()
        } else {
            stopClockTicker()
            applyStopwatchSurface(running = false)
            ui.stopwatchStatus.setText(R.string.widget_stopwatch_status_idle)
            ui.stopwatchClock.setText(R.string.widget_stopwatch_zero)
            val lastLabel = timerState.latest?.displayLabel.orEmpty()
            ui.stopwatchLabel.text = if (lastLabel.isNotBlank()) {
                getString(R.string.timer_last, lastLabel)
            } else {
                getString(R.string.launcher_stopwatch_idle_hint)
            }
            ui.btnStopwatchPrimary.setText(R.string.timer_start)
            ui.btnStopwatchPrimary.setIconResource(R.drawable.ic_launcher_play)
            if (lastLabel.isNotBlank()) {
                ui.btnStopwatchSecondary.setText(R.string.timer_continue)
                ui.btnStopwatchSecondary.setIconResource(R.drawable.ic_launcher_replay)
                ui.btnStopwatchSecondary.isVisible = true
            } else {
                ui.btnStopwatchSecondary.isVisible = false
            }
        }
        updateClockTexts()
    }

    private fun updateClockTexts() {
        val nowMs = System.currentTimeMillis()
        val running = timerState.running
        if (running != null) {
            val elapsedMs = maxOf(0L, nowMs - running.startEpochMs)
            ui.stopwatchClock.text = TimerSyncClient.formatElapsedClock(elapsedMs)
        }
        val todayMs = timerState.todayTotalMs(nowMs)
        if (config.paired && todayMs > 0L) {
            ui.stopwatchToday.text = getString(
                R.string.widget_stopwatch_today,
                WidgetStateStore.formatDurationCompact(todayMs),
            )
            ui.stopwatchToday.isVisible = true
        } else {
            ui.stopwatchToday.isVisible = false
        }
    }

    private fun startClockTicker() {
        mainHandler.removeCallbacks(clockTicker)
        mainHandler.post(clockTicker)
    }

    private fun stopClockTicker() {
        mainHandler.removeCallbacks(clockTicker)
    }

    private fun renderHypothesis() {
        val state = hypothesisState
        if (state == null || state.title.isBlank()) {
            ui.hypothesisStrip.isVisible = false
            return
        }
        ui.hypothesisStrip.isVisible = true
        ui.hypTitle.text = state.title

        val primary = state.primaryMetric
        if (primary != null) {
            val progress = if (primary.daysMet != null && primary.goalDays > 0) {
                getString(R.string.widget_hypothesis_days, primary.daysMet, primary.goalDays)
            } else {
                primary.formattedValue
            }
            ui.hypProgress.text = progress
            ui.hypProgress.isVisible = progress.isNotBlank()
            ui.hypDays.isVisible = true
            val bars = arrayOf(
                ui.hypBar0, ui.hypBar1, ui.hypBar2, ui.hypBar3,
                ui.hypBar4, ui.hypBar5, ui.hypBar6,
            )
            for (i in bars.indices) {
                val res = when (primary.dayStates.getOrNull(i)) {
                    DayStatus.MET -> R.drawable.widget_day_met
                    DayStatus.RECORDED -> R.drawable.widget_day_recorded
                    DayStatus.MISSED -> R.drawable.widget_day_missed
                    DayStatus.REST -> R.drawable.widget_day_rest
                    else -> R.drawable.widget_day_unrecorded
                }
                bars[i].setBackgroundResource(res)
            }
        } else {
            ui.hypProgress.text = state.status
            ui.hypProgress.isVisible = state.status.isNotBlank()
            ui.hypDays.isVisible = false
        }
    }

    private fun showStopwatchManageDialog() {
        val running = timerState.running
        val builder = MaterialAlertDialogBuilder(this)
        val form = DialogStopwatchManageBinding.inflate(LayoutInflater.from(builder.context))

        if (running != null) {
            form.timerTitleInput.setText(running.title)
            form.timerTitleInput.setSelection(running.title.length)
            form.timerProjectInput.setText(running.project)
            form.timerSheetSubmit.setText(R.string.launcher_stopwatch_save)
            form.timerSheetDiscard.isVisible = true
        } else {
            form.timerSheetSubmit.setText(R.string.timer_start)
            form.timerSheetDiscard.isVisible = false
        }

        val dialog = builder
            .setTitle(if (running != null) R.string.launcher_stopwatch_edit_title else R.string.launcher_stopwatch_manage_title)
            .setView(form.root)
            .setNegativeButton(android.R.string.cancel, null)
            .create()

        dialog.window?.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_STATE_ALWAYS_VISIBLE)
        dialog.show()

        activeDialog = dialog
        dialog.setOnDismissListener { if (activeDialog === dialog) activeDialog = null }

        // Immediately focus the Title field and open the soft keyboard.
        form.timerTitleInput.requestFocus()
        form.timerTitleInput.post {
            form.timerTitleInput.requestFocus()
            form.timerTitleInput.setSelection(form.timerTitleInput.text?.length ?: 0)
            val imm = getSystemService(InputMethodManager::class.java)
            imm?.showSoftInput(form.timerTitleInput, InputMethodManager.SHOW_IMPLICIT)
        }

        fun submitForm() {
            val title = form.timerTitleInput.text?.toString().orEmpty().trim()
            val project = form.timerProjectInput.text?.toString().orEmpty().trim()
            dialog.dismiss()
            if (running != null) {
                performUpdateRunningTimer(running, title, project)
            } else {
                performStartTimer(title = title, project = project, projectColor = "")
            }
        }

        val imeSubmit = TextView.OnEditorActionListener { _, actionId, event ->
            val isEnter = event?.keyCode == KeyEvent.KEYCODE_ENTER && event.action == KeyEvent.ACTION_DOWN
            if (actionId == EditorInfo.IME_ACTION_DONE || actionId == EditorInfo.IME_ACTION_GO || isEnter) {
                submitForm()
                true
            } else {
                false
            }
        }
        form.timerTitleInput.setOnEditorActionListener(imeSubmit)
        form.timerProjectInput.setOnEditorActionListener(imeSubmit)
        form.timerSheetSubmit.setOnClickListener { submitForm() }

        var confirmDiscard = false
        form.timerSheetDiscard.setOnClickListener {
            val target = running ?: return@setOnClickListener
            if (!confirmDiscard) {
                confirmDiscard = true
                form.timerSheetDiscard.setText(R.string.launcher_stopwatch_discard_confirm)
                return@setOnClickListener
            }
            dialog.dismiss()
            performDiscardRunningTimer(target)
        }

        form.timerSheetOpenTracker.setOnClickListener {
            dialog.dismiss()
            openArchive(TimerNotificationService.TIME_PANEL_PATH)
        }

        fun renderRecents(query: String) {
            val needle = query.trim().lowercase()
            val filtered = timerState.recentEntries.filter { entry ->
                if (needle.isEmpty()) true
                else entry.displayLabel.lowercase().contains(needle)
            }.take(5)
            form.timerRecentContainer.isVisible = filtered.isNotEmpty()
            form.timerRecentList.removeAllViews()
            val untitledRunning = running?.takeIf { it.title.isBlank() && it.project.isBlank() }
            val density = resources.displayMetrics.density
            val padH = (16 * density).toInt()
            val padV = (11 * density).toInt()
            val gapPx = (2 * density).toInt()
            val containerBg = getColor(R.color.container)
            val onSurface = getColor(R.color.on_surface)
            for ((index, entry) in filtered.withIndex()) {
                val shapeOverlay = when {
                    filtered.size == 1 -> R.style.ShapeAppearanceOverlay_OSL_ListCard_Single
                    index == 0 -> R.style.ShapeAppearanceOverlay_OSL_ListCard_Top
                    index == filtered.lastIndex -> R.style.ShapeAppearanceOverlay_OSL_ListCard_Bottom
                    else -> R.style.ShapeAppearanceOverlay_OSL_ListCard_Middle
                }
                val card = MaterialCardView(builder.context).apply {
                    layoutParams = LinearLayout.LayoutParams(
                        LinearLayout.LayoutParams.MATCH_PARENT,
                        LinearLayout.LayoutParams.WRAP_CONTENT,
                    ).apply {
                        if (index > 0) topMargin = gapPx
                    }
                    setCardBackgroundColor(containerBg)
                    cardElevation = 0f
                    strokeWidth = 0
                    shapeAppearanceModel = ShapeAppearanceModel.builder(builder.context, 0, shapeOverlay).build()
                    isClickable = true
                    isFocusable = true
                    setOnClickListener {
                        dialog.dismiss()
                        if (untitledRunning != null) {
                            performUpdateRunningTimer(
                                entry = untitledRunning,
                                title = entry.title,
                                project = entry.project,
                                projectColor = entry.projectColor,
                            )
                        } else {
                            performStartTimer(
                                title = entry.title,
                                project = entry.project,
                                projectColor = entry.projectColor,
                            )
                        }
                    }
                }
                val row = TextView(builder.context).apply {
                    text = entry.displayLabel
                    textSize = 15f
                    setTextColor(onSurface)
                    minHeight = (46 * density).toInt()
                    gravity = android.view.Gravity.CENTER_VERTICAL
                    maxLines = 1
                    ellipsize = android.text.TextUtils.TruncateAt.END
                    setPadding(padH, padV, padH, padV)
                }
                card.addView(row)
                form.timerRecentList.addView(card)
            }
        }

        renderRecents(form.timerTitleInput.text?.toString().orEmpty())
        form.timerTitleInput.doAfterTextChanged { text ->
            renderRecents(text?.toString().orEmpty())
        }
    }

    private fun openConnectionDialog() {
        activeDialog = showConnectionDialog(
            config = config,
            connect = { origin, token ->
                connectWithToken(origin, token)
            },
            browse = { origin ->
                disconnectToPublic(origin)
            },
        ).also { dialog ->
            dialog.setOnDismissListener { if (activeDialog === dialog) activeDialog = null }
        }
    }

    private fun connectWithToken(origin: String, token: String) {
        val prevOrigin = config.server
        val generation = config.generation
        io.execute {
            val res = runCatching {
                ServerClient(origin, token).sessionCookies()
                config.setTokenIfUnchanged(prevOrigin, generation, token, origin)
            }
            mainHandler.post {
                if (isFinishing || isDestroyed) return@post
                res.onSuccess {
                    renderStopwatch()
                    ensureTimerNotification()
                    refreshRemoteStates()
                    if (!TimerNotificationService.isSseActive()) startForegroundSse()
                }.onFailure {
                    Toast.makeText(this, R.string.session_error, Toast.LENGTH_SHORT).show()
                }
            }
        }
    }

    private fun disconnectToPublic(origin: String) {
        stopForegroundSse()
        TimerNotificationService.stop(this)
        io.execute {
            config.clearToken(origin)
            store.clearTimer()
            store.clearHypothesis()
            mainHandler.post {
                if (isFinishing || isDestroyed) return@post
                timerState = TimerState()
                hypothesisState = null
                LiveSyncBus.publishTimer(timerState)
                LiveSyncBus.publishHypothesis(null)
                StopwatchWidgetProvider.updateAll(this, timerState, paired = false)
                HypothesisWidgetProvider.requestRefresh(this)
                renderStopwatch()
                renderHypothesis()
                refreshRemoteStates()
            }
        }
    }

    private fun performStartTimer(title: String, project: String, projectColor: String) {
        if (!config.paired) return
        val snap = config.snapshot()
        if (snap.token.isBlank()) return
        val now = Instant.now()
        val optimistic = TimerEntry(
            id = "pending",
            revision = "",
            title = title.trim(),
            project = project.trim(),
            projectColor = projectColor.trim(),
            startEpochMs = now.toEpochMilli(),
            endEpochMs = null,
        )
        applyLocalTimerState(timerState.copy(running = optimistic))

        io.execute {
            val client = TimerSyncClient(snap.origin, snap.token)
            val res = runCatching {
                client.startTimer(
                    deviceId = config.deviceId,
                    title = optimistic.title,
                    project = optimistic.project,
                    projectColor = optimistic.projectColor,
                    now = now,
                )
                client.fetchState()
            }
            val finalState = res.getOrElse {
                runCatching { client.fetchState() }.getOrNull()
            }
            if (finalState != null && config.isCurrent(snap)) {
                publishTimerEverywhere(finalState)
            }
        }
    }

    private fun showStopEarlierMenu(anchor: View, running: TimerEntry) {
        val nowMs = System.currentTimeMillis()
        val timeFmt = DateTimeFormatter.ofPattern("HH:mm").withZone(ZoneId.systemDefault())
        val menu = PopupMenu(this, anchor, Gravity.END)
        menu.menu.add(0, 0, 0, getString(R.string.timer_finish_now_at, timeFmt.format(Instant.ofEpochMilli(nowMs))))
        val offsetsMin = intArrayOf(2, 5, 10, 15, 30, 60)
        offsetsMin.forEachIndexed { index, mins ->
            val endMs = nowMs - mins * 60_000L
            val offsetLabel = if (mins >= 60 && mins % 60 == 0) "-${mins / 60}h" else "-${mins}m"
            val valid = endMs > running.startEpochMs
            val title = if (valid) {
                getString(R.string.timer_finish_offset_at, offsetLabel, timeFmt.format(Instant.ofEpochMilli(endMs)))
            } else {
                offsetLabel
            }
            val item = menu.menu.add(0, mins, index + 1, title)
            item.isEnabled = valid
        }
        menu.setOnMenuItemClickListener { item ->
            val mins = item.itemId
            if (mins == 0) {
                performStopTimer()
            } else {
                val endMs = System.currentTimeMillis() - mins * 60_000L
                if (endMs <= running.startEpochMs) return@setOnMenuItemClickListener true
                performStopTimer(endEpochMs = endMs)
            }
            true
        }
        menu.show()
    }

    private fun performStopTimer(endEpochMs: Long? = null) {
        if (!config.paired) return
        val snap = config.snapshot()
        if (snap.token.isBlank()) return
        val running = timerState.running
        val nowMs = System.currentTimeMillis()
        val effectiveEndMs = when {
            endEpochMs == null -> nowMs
            running != null -> maxOf(running.startEpochMs, minOf(endEpochMs, nowMs))
            else -> minOf(endEpochMs, nowMs)
        }
        val optimisticLatest = running?.let {
            if (it.displayLabel.isNotBlank()) it.copy(endEpochMs = effectiveEndMs) else timerState.latest
        } ?: timerState.latest
        val optimisticState = TimerState(
            running = null,
            latest = optimisticLatest,
            todayCompletedMs = timerState.todayTotalMs(effectiveEndMs),
            recentEntries = timerState.recentEntries,
        )
        applyLocalTimerState(optimisticState)
        if (endEpochMs != null) {
            val timeText = DateTimeFormatter.ofPattern("HH:mm")
                .withZone(ZoneId.systemDefault())
                .format(Instant.ofEpochMilli(effectiveEndMs))
            Toast.makeText(this, getString(R.string.timer_stopped_at, timeText), Toast.LENGTH_SHORT).show()
        }

        io.execute {
            val client = TimerSyncClient(snap.origin, snap.token)
            val res = runCatching { client.stopTimer(config.deviceId, running, Instant.ofEpochMilli(effectiveEndMs)) }
            val finalState = res.getOrElse {
                runCatching { client.fetchState() }.getOrNull()
            }
            if (finalState != null && config.isCurrent(snap)) {
                publishTimerEverywhere(finalState)
            }
        }
    }

    private fun performUpdateRunningTimer(
        entry: TimerEntry,
        title: String,
        project: String,
        projectColor: String? = null,
    ) {
        if (!config.paired) return
        val snap = config.snapshot()
        if (snap.token.isBlank()) return
        val resolvedColor = projectColor ?: if (project.equals(entry.project, ignoreCase = true)) entry.projectColor else ""
        val updatedLocal = entry.copy(title = title.trim(), project = project.trim(), projectColor = resolvedColor)
        applyLocalTimerState(timerState.copy(running = updatedLocal))

        io.execute {
            val client = TimerSyncClient(snap.origin, snap.token)
            val res = runCatching {
                val target = if (entry.id == "pending" || entry.revision.isBlank()) {
                    client.fetchState().running ?: entry
                } else {
                    entry
                }
                client.updateTimer(
                    deviceId = config.deviceId,
                    entry = target,
                    title = title,
                    project = project,
                    projectColor = projectColor ?: if (project.equals(target.project, ignoreCase = true)) target.projectColor else "",
                )
                client.fetchState()
            }
            val finalState = res.getOrElse {
                runCatching { client.fetchState() }.getOrNull()
            }
            if (finalState != null && config.isCurrent(snap)) {
                publishTimerEverywhere(finalState)
            }
        }
    }

    private fun performDiscardRunningTimer(entry: TimerEntry) {
        if (!config.paired) return
        val snap = config.snapshot()
        if (snap.token.isBlank()) return
        applyLocalTimerState(timerState.copy(running = null))

        io.execute {
            val client = TimerSyncClient(snap.origin, snap.token)
            val res = runCatching {
                val target = if (entry.id == "pending" || entry.revision.isBlank()) {
                    client.fetchState().running ?: entry
                } else {
                    entry
                }
                client.deleteTimer(config.deviceId, target)
            }
            val finalState = res.getOrElse {
                runCatching { client.fetchState() }.getOrNull()
            }
            if (finalState != null && config.isCurrent(snap)) {
                publishTimerEverywhere(finalState)
            }
        }
    }

    private fun applyLocalTimerState(state: TimerState) {
        timerState = state
        store.saveTimer(state)
        LiveSyncBus.publishTimer(state)
        StopwatchWidgetProvider.updateAll(this, state, paired = config.paired)
        TimerNotificationService.notifyLocalTimerUpdate(this, state)
        renderStopwatch()
    }

    private fun publishTimerEverywhere(state: TimerState) {
        store.saveTimer(state)
        LiveSyncBus.publishTimer(state)
        StopwatchWidgetProvider.updateAll(this, state, paired = config.paired)
        TimerNotificationService.notifyLocalTimerUpdate(this, state)
    }

    private fun refreshRemoteStates() {
        io.execute {
            if (config.useLocalNode && LocalNodeManager.isAvailable(this)) {
                runCatching { LocalNodeManager.ensureRunning(this) }
                    .onSuccess {
                        mainHandler.post {
                            if (isFinishing || isDestroyed) return@post
                            ensureTimerNotification()
                            if (!TimerNotificationService.isSseActive()) startForegroundSse()
                        }
                    }
            }
            val paired = config.paired
            val snap = if (paired) runCatching { config.snapshot() }.getOrNull() else null
            val origin = snap?.origin ?: config.server
            if (paired && snap != null && snap.token.isNotBlank()) {
                runCatching {
                    TimerSyncClient(snap.origin, snap.token).fetchState()
                }.onSuccess { state ->
                    if (config.isCurrent(snap)) publishTimerEverywhere(state)
                }
            }
            val token = if (paired && snap != null) snap.token else ""
            runCatching {
                HypothesisSyncClient(origin, token).fetchState()
            }.onSuccess { hyp ->
                if (hyp != null) {
                    store.saveHypothesis(hyp)
                    LiveSyncBus.publishHypothesis(hyp)
                    HypothesisWidgetProvider.updateAll(this, hyp)
                }
            }
        }
    }

    private fun startForegroundSse() {
        if (!foregroundSseAlive.compareAndSet(false, true)) return
        sseExecutor.execute {
            var backoffMs = 2_000L
            try {
                while (foregroundSseAlive.get()) {
                    if (!config.paired || TimerNotificationService.isSseActive()) break
                    val snap = runCatching { config.snapshot() }.getOrNull() ?: break
                    if (snap.token.isBlank()) break
                    val client = TimerSyncClient(snap.origin, snap.token)
                    foregroundSseClient.set(client)
                    try {
                        backoffMs = 2_000L
                        client.watchWidgetEvents(
                            shouldContinue = {
                                foregroundSseAlive.get() &&
                                    config.isCurrent(snap) &&
                                    !TimerNotificationService.isSseActive()
                            },
                        ) { kind ->
                            when (kind) {
                                WatchEventKind.TIME_ENTRIES -> refreshRemoteStates()
                                WatchEventKind.HYPOTHESES -> refreshRemoteStates()
                            }
                        }
                    } catch (_: Exception) {
                        // Back off cleanly while offline.
                    } finally {
                        foregroundSseClient.compareAndSet(client, null)
                    }
                    if (!foregroundSseAlive.get()) break
                    try {
                        Thread.sleep(backoffMs)
                    } catch (_: InterruptedException) {
                        break
                    }
                    backoffMs = minOf(backoffMs * 2, 30_000L)
                }
            } finally {
                foregroundSseAlive.set(false)
            }
        }
    }

    private fun stopForegroundSse() {
        foregroundSseAlive.set(false)
        foregroundSseClient.getAndSet(null)?.disconnectStream()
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

    private data class LauncherLoadResult(
        val apps: List<LaunchableApp>,
        val favorites: List<String>,
        val isHome: Boolean,
    )

    private class FavoriteAppsAdapter(
        private val onClick: (LaunchableApp) -> Unit,
    ) : RecyclerView.Adapter<FavoriteAppsAdapter.Holder>() {
        private val items = mutableListOf<LaunchableApp>()

        fun submit(next: List<LaunchableApp>) {
            items.clear()
            items.addAll(next)
            notifyDataSetChanged()
        }

        fun move(from: Int, to: Int) {
            if (from == to || from !in items.indices || to !in items.indices) return
            Collections.swap(items, from, to)
            notifyItemMoved(from, to)
        }

        fun currentIds(): List<String> = items.map { it.id }

        override fun onCreateViewHolder(parent: ViewGroup, viewType: Int): Holder {
            val view = LayoutInflater.from(parent.context)
                .inflate(R.layout.item_favorite_app, parent, false) as TextView
            return Holder(view)
        }

        override fun onBindViewHolder(holder: Holder, position: Int) {
            val app = items[position]
            holder.label.text = app.name
            holder.label.setOnClickListener { onClick(app) }
        }

        override fun getItemCount(): Int = items.size

        class Holder(val label: TextView) : RecyclerView.ViewHolder(label)
    }
}
