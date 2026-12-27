package com.opensourcelife.mobile

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.SurfaceTexture
import android.hardware.camera2.CameraCaptureSession
import android.hardware.camera2.CameraCharacteristics
import android.hardware.camera2.CameraDevice
import android.hardware.camera2.CameraManager
import android.hardware.camera2.CaptureRequest
import android.media.MediaRecorder
import android.os.Build
import android.os.Handler
import android.os.HandlerThread
import android.os.Looper
import android.os.SystemClock
import android.util.Size
import android.view.HapticFeedbackConstants
import android.view.MotionEvent
import android.view.Surface
import android.view.TextureView
import android.view.View
import android.view.ViewConfiguration
import java.io.File
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import kotlin.math.abs

enum class CaptureMode { AUDIO, VIDEO }

object RecordingFilenames {
    const val MIN_DURATION_MS = 1_000L

    private val stampFormatter: DateTimeFormatter =
        DateTimeFormatter.ofPattern("yyyy-MM-dd-HH-mm-ss")

    fun create(mode: CaptureMode, now: Instant = Instant.now(), zone: ZoneId = ZoneId.systemDefault()): String {
        val stamp = stampFormatter.format(now.atZone(zone))
        val ext = if (mode == CaptureMode.VIDEO) "mp4" else "m4a"
        return "recording-$stamp.$ext"
    }

    fun contentTypeFor(fileName: String): String = when {
        fileName.endsWith(".mp4", ignoreCase = true) -> "video/mp4"
        fileName.endsWith(".m4a", ignoreCase = true) -> "audio/mp4"
        fileName.endsWith(".webm", ignoreCase = true) -> "video/webm"
        else -> "application/octet-stream"
    }

    fun formatDuration(elapsedMs: Long): String {
        val totalSec = (elapsedMs / 1000L).coerceAtLeast(0L)
        val min = totalSec / 60L
        val sec = totalSec % 60L
        return "%d:%02d".format(min, sec)
    }
}

/**
 * Durable local staging queue for launcher recordings. Every finalized recording is
 * saved locally first and uploaded to OSL's universal `PUT /api/v1/wiki/file`
 * endpoint (local loopback mesh node offline-first, or remote HTTPS node).
 */
class PendingMediaQueue(private val queueDir: File) {
    constructor(context: Context) : this(File(context.filesDir, "pending-recordings"))

    data class FlushResult(val uploaded: Int, val remaining: Int, val lastError: String? = null)

    fun pendingFiles(): List<File> =
        queueDir.listFiles { f -> f.isFile && f.length() > 0L && !f.name.endsWith(".tmp") }
            ?.sortedBy { it.name }
            .orEmpty()

    fun enqueue(tempFile: File, mode: CaptureMode, now: Instant = Instant.now()): File {
        require(tempFile.isFile && tempFile.length() > 0L) { "Recording file is empty" }
        queueDir.mkdirs()
        val baseName = RecordingFilenames.create(mode, now)
        val dot = baseName.lastIndexOf('.')
        val stem = if (dot > 0) baseName.substring(0, dot) else baseName
        val ext = if (dot > 0) baseName.substring(dot) else ""
        var dest = File(queueDir, baseName)
        var n = 2
        while (dest.exists()) {
            dest = File(queueDir, "$stem-$n$ext")
            n++
        }
        if (!tempFile.renameTo(dest)) {
            tempFile.copyTo(dest, overwrite = true)
            tempFile.delete()
        }
        return dest
    }

    fun flush(client: ServerClient): FlushResult {
        val files = pendingFiles()
        var uploaded = 0
        var lastError: String? = null
        for (file in files) {
            val res = runCatching {
                client.putWikiFile(
                    relPath = "media/${file.name}",
                    file = file,
                    contentType = RecordingFilenames.contentTypeFor(file.name),
                )
            }
            if (res.isSuccess) {
                file.delete()
                uploaded++
            } else {
                lastError = res.exceptionOrNull()?.message ?: "Upload failed"
                break
            }
        }
        return FlushResult(uploaded = uploaded, remaining = pendingFiles().size, lastError = lastError)
    }
}

/**
 * Press-and-hold gesture controller modeled after o-OS: brief hold arms recording,
 * release finalizes and saves; accidental quick taps are ignored cleanly.
 */
class HoldToRecordController(
    private val target: View,
    private val onStartHold: (onResult: (Boolean) -> Unit) -> Unit,
    private val onReleaseHold: () -> Unit,
    private val onShortTap: () -> Unit,
    private val holdDelayMs: Long = 160L,
) : View.OnTouchListener {
    private var downX = 0f
    private var downY = 0f
    private var holding = false
    private var active = false
    private var starting = false
    private val touchSlop = ViewConfiguration.get(target.context).scaledTouchSlop

    private val beginHold = Runnable {
        if (!holding) return@Runnable
        starting = true
        onStartHold { started ->
            starting = false
            if (started && holding) {
                active = true
                target.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS)
            } else if (started && !holding) {
                // Finger released while MediaRecorder/Camera was still starting.
                onReleaseHold()
            }
        }
    }

    init {
        target.setOnTouchListener(this)
    }

    fun cancel() {
        target.removeCallbacks(beginHold)
        val shouldStop = active || starting
        holding = false
        active = false
        starting = false
        if (shouldStop) onReleaseHold()
    }

    override fun onTouch(v: View, event: MotionEvent): Boolean {
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                downX = event.rawX
                downY = event.rawY
                holding = true
                active = false
                starting = false
                v.parent?.requestDisallowInterceptTouchEvent(true)
                v.removeCallbacks(beginHold)
                v.postDelayed(beginHold, holdDelayMs)
                return true
            }
            MotionEvent.ACTION_MOVE -> {
                if (!active && !starting && holding) {
                    if (abs(event.rawX - downX) > touchSlop * 2 || abs(event.rawY - downY) > touchSlop * 2) {
                        holding = false
                        v.removeCallbacks(beginHold)
                    }
                }
                return true
            }
            MotionEvent.ACTION_UP -> {
                val wasShortTap = holding && !active && !starting
                cancel()
                if (wasShortTap) {
                    v.performClick()
                    onShortTap()
                }
                return true
            }
            MotionEvent.ACTION_CANCEL -> {
                cancel()
                return true
            }
        }
        return false
    }
}

/**
 * Minimal platform-native Audio (AAC .m4a) & Video (Camera2 + H.264/AAC .mp4) capture
 * with compact rounded live preview and front/back camera switching.
 */
class LauncherMediaCapture(context: Context) {
    private val appContext = context.applicationContext
    private val mainHandler = Handler(Looper.getMainLooper())
    private val cameraManager = appContext.getSystemService(CameraManager::class.java)

    private val cameraLock = Any()
    private var cameraThread: HandlerThread? = null
    private var cameraHandler: Handler? = null
    private var cameraDevice: CameraDevice? = null
    private var captureSession: CameraCaptureSession? = null
    private var previewTexture: TextureView? = null
    private var previewSurface: Surface? = null

    private var recorder: MediaRecorder? = null
    private var activeFile: File? = null
    private var activeMode: CaptureMode = CaptureMode.AUDIO
    private var startedAtMs: Long = 0L
    private var recording: Boolean = false
    private var frontCamera: Boolean = true
    @Volatile private var previewRequested: Boolean = false

    val isRecording: Boolean get() = recording
    val isFrontCamera: Boolean get() = frontCamera
    val elapsedMs: Long get() = if (recording) maxOf(0L, SystemClock.elapsedRealtime() - startedAtMs) else 0L

    fun hasDualCameras(): Boolean = runCatching {
        val cm = cameraManager ?: return false
        val facings = cm.cameraIdList.mapNotNull { id ->
            cm.getCameraCharacteristics(id).get(CameraCharacteristics.LENS_FACING)
        }.toSet()
        CameraCharacteristics.LENS_FACING_FRONT in facings &&
            CameraCharacteristics.LENS_FACING_BACK in facings
    }.getOrDefault(false)

    fun resetCameraFacing() {
        frontCamera = true
    }

    fun toggleCameraFacing(textureView: TextureView) {
        if (recording) return
        frontCamera = !frontCamera
        if (previewRequested) {
            stopCameraOnly()
            startVideoPreview(textureView)
        }
    }

    fun startVideoPreview(textureView: TextureView) {
        previewRequested = true
        previewTexture = textureView
        if (textureView.isAvailable) {
            openCameraForPreview(textureView.surfaceTexture)
        } else {
            textureView.surfaceTextureListener = object : TextureView.SurfaceTextureListener {
                override fun onSurfaceTextureAvailable(surface: SurfaceTexture, width: Int, height: Int) {
                    if (previewRequested && previewTexture === textureView) {
                        openCameraForPreview(surface)
                    }
                }
                override fun onSurfaceTextureSizeChanged(surface: SurfaceTexture, width: Int, height: Int) {}
                override fun onSurfaceTextureDestroyed(surface: SurfaceTexture): Boolean {
                    stopCameraOnly()
                    return true
                }
                override fun onSurfaceTextureUpdated(surface: SurfaceTexture) {}
            }
        }
    }

    fun stopVideoPreview() {
        previewRequested = false
        previewTexture?.surfaceTextureListener = null
        previewTexture = null
        if (!recording) {
            stopCameraOnly()
        }
    }

    fun startRecording(mode: CaptureMode, onReady: (Boolean) -> Unit) {
        if (recording) {
            onReady(false)
            return
        }
        activeMode = mode
        val outFile = createTempFile(mode)
        if (mode == CaptureMode.AUDIO) {
            val ok = startAudioRecorder(outFile)
            onReady(ok)
        } else {
            startVideoRecorder(outFile, onReady)
        }
    }

    fun stopRecording(): StopOutcome {
        if (!recording) return StopOutcome.None
        val elapsed = elapsedMs
        val mode = activeMode
        val file = activeFile
        recording = false
        activeFile = null

        val stopOk = runCatching {
            recorder?.stop()
        }.isSuccess
        releaseRecorderOnly()

        if (mode == CaptureMode.VIDEO) {
            val tex = previewTexture
            if (previewRequested && tex != null && tex.isAvailable && cameraDevice != null) {
                createPreviewOnlySession(tex.surfaceTexture)
            } else {
                stopCameraOnly()
            }
        }

        if (!stopOk || file == null || !file.isFile || file.length() == 0L) {
            file?.delete()
            return StopOutcome.Failed
        }
        if (elapsed < RecordingFilenames.MIN_DURATION_MS) {
            file.delete()
            return StopOutcome.TooShort
        }
        return StopOutcome.Saved(file, mode, elapsed)
    }

    fun release(): StopOutcome {
        val outcome = stopRecording()
        stopVideoPreview()
        stopCameraOnly()
        stopCameraThread()
        return outcome
    }

    sealed class StopOutcome {
        data object None : StopOutcome()
        data object TooShort : StopOutcome()
        data object Failed : StopOutcome()
        data class Saved(val file: File, val mode: CaptureMode, val durationMs: Long) : StopOutcome()
    }

    private fun createTempFile(mode: CaptureMode): File {
        val dir = File(appContext.cacheDir, "recording-tmp").apply { mkdirs() }
        val ext = if (mode == CaptureMode.VIDEO) "mp4" else "m4a"
        return File(dir, "capture-${System.currentTimeMillis()}.$ext.tmp")
    }

    @Suppress("DEPRECATION")
    private fun newMediaRecorder(): MediaRecorder =
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) MediaRecorder(appContext)
        else MediaRecorder()

    private fun startAudioRecorder(outFile: File): Boolean = runCatching {
        releaseRecorderOnly()
        val mr = newMediaRecorder().apply {
            setAudioSource(MediaRecorder.AudioSource.MIC)
            setOutputFormat(MediaRecorder.OutputFormat.MPEG_4)
            setAudioEncoder(MediaRecorder.AudioEncoder.AAC)
            setAudioEncodingBitRate(128_000)
            setAudioSamplingRate(44_100)
            setOutputFile(outFile.absolutePath)
            prepare()
            start()
        }
        recorder = mr
        activeFile = outFile
        startedAtMs = SystemClock.elapsedRealtime()
        recording = true
        true
    }.getOrElse {
        releaseRecorderOnly()
        outFile.delete()
        false
    }

    private fun startVideoRecorder(outFile: File, onReady: (Boolean) -> Unit) {
        val device = cameraDevice
        val tex = previewTexture?.takeIf { it.isAvailable }
        if (device == null || tex == null) {
            // Try opening camera first, then start video session.
            val targetTex = previewTexture
            if (targetTex == null || !targetTex.isAvailable) {
                onReady(false)
                return
            }
            openCameraForPreview(targetTex.surfaceTexture) { opened ->
                if (!opened) {
                    mainHandler.post { onReady(false) }
                } else {
                    mainHandler.post { beginVideoCaptureSession(outFile, onReady) }
                }
            }
            return
        }
        beginVideoCaptureSession(outFile, onReady)
    }

    @Suppress("DEPRECATION")
    private fun beginVideoCaptureSession(outFile: File, onReady: (Boolean) -> Unit) {
        val device = cameraDevice
        val tex = previewTexture?.takeIf { it.isAvailable }
        if (device == null || tex == null) {
            onReady(false)
            return
        }
        val cameraId = device.id
        val orientationHint = computeVideoOrientationHint(cameraId)
        val size = chooseVideoSize(cameraId)
        val mr = runCatching {
            releaseRecorderOnly()
            newMediaRecorder().apply {
                setAudioSource(MediaRecorder.AudioSource.MIC)
                setVideoSource(MediaRecorder.VideoSource.SURFACE)
                setOutputFormat(MediaRecorder.OutputFormat.MPEG_4)
                setVideoEncoder(MediaRecorder.VideoEncoder.H264)
                setAudioEncoder(MediaRecorder.AudioEncoder.AAC)
                setVideoSize(size.width, size.height)
                setVideoFrameRate(30)
                setVideoEncodingBitRate(2_500_000)
                setAudioEncodingBitRate(128_000)
                setAudioSamplingRate(44_100)
                setOrientationHint(orientationHint)
                setOutputFile(outFile.absolutePath)
                prepare()
            }
        }.getOrElse {
            releaseRecorderOnly()
            outFile.delete()
            onReady(false)
            return
        }

        val handler = ensureCameraHandler()
        val surfaceTexture = tex.surfaceTexture
        if (surfaceTexture == null) {
            runCatching { mr.release() }
            outFile.delete()
            onReady(false)
            return
        }
        val pSurface = previewSurface?.takeIf { it.isValid }
            ?: Surface(surfaceTexture.apply { setDefaultBufferSize(size.width, size.height) }).also { previewSurface = it }
        val rSurface = mr.surface

        runCatching {
            captureSession?.close()
            captureSession = null
            device.createCaptureSession(
                listOf(pSurface, rSurface),
                object : CameraCaptureSession.StateCallback() {
                    override fun onConfigured(session: CameraCaptureSession) {
                        captureSession = session
                        runCatching {
                            val req = device.createCaptureRequest(CameraDevice.TEMPLATE_RECORD).apply {
                                addTarget(pSurface)
                                addTarget(rSurface)
                                set(CaptureRequest.CONTROL_AF_MODE, CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_VIDEO)
                            }
                            session.setRepeatingRequest(req.build(), null, handler)
                            mr.start()
                            recorder = mr
                            activeFile = outFile
                            startedAtMs = SystemClock.elapsedRealtime()
                            recording = true
                            mainHandler.post { onReady(true) }
                        }.onFailure {
                            runCatching { mr.release() }
                            outFile.delete()
                            mainHandler.post { onReady(false) }
                        }
                    }

                    override fun onConfigureFailed(session: CameraCaptureSession) {
                        runCatching { mr.release() }
                        outFile.delete()
                        mainHandler.post { onReady(false) }
                    }
                },
                handler,
            )
        }.onFailure {
            runCatching { mr.release() }
            outFile.delete()
            onReady(false)
        }
    }

    @SuppressLint("MissingPermission")
    private fun openCameraForPreview(surfaceTexture: SurfaceTexture?, onOpened: ((Boolean) -> Unit)? = null) {
        val cm = cameraManager
        val cameraId = selectCameraId()
        if (cm == null || cameraId == null || surfaceTexture == null) {
            onOpened?.invoke(false)
            return
        }
        val handler = ensureCameraHandler()
        runCatching {
            stopCameraOnly()
            cm.openCamera(
                cameraId,
                object : CameraDevice.StateCallback() {
                    override fun onOpened(camera: CameraDevice) {
                        val keep = synchronized(cameraLock) {
                            if (!previewRequested && onOpened == null) {
                                false
                            } else {
                                cameraDevice = camera
                                true
                            }
                        }
                        if (!keep) {
                            runCatching { camera.close() }
                            return
                        }
                        if (onOpened != null) {
                            onOpened(true)
                        } else {
                            createPreviewOnlySession(surfaceTexture)
                        }
                    }

                    override fun onDisconnected(camera: CameraDevice) {
                        synchronized(cameraLock) {
                            if (cameraDevice === camera) cameraDevice = null
                        }
                        runCatching { camera.close() }
                        onOpened?.invoke(false)
                    }

                    override fun onError(camera: CameraDevice, error: Int) {
                        synchronized(cameraLock) {
                            if (cameraDevice === camera) cameraDevice = null
                        }
                        runCatching { camera.close() }
                        onOpened?.invoke(false)
                    }
                },
                handler,
            )
        }.onFailure {
            onOpened?.invoke(false)
        }
    }

    @Suppress("DEPRECATION")
    private fun createPreviewOnlySession(surfaceTexture: SurfaceTexture?) {
        val device = cameraDevice ?: return
        if (surfaceTexture == null) return
        val handler = ensureCameraHandler()
        val size = chooseVideoSize(device.id)
        surfaceTexture.setDefaultBufferSize(size.width, size.height)
        previewSurface?.release()
        val surface = Surface(surfaceTexture).also { previewSurface = it }
        runCatching {
            captureSession?.close()
            captureSession = null
            device.createCaptureSession(
                listOf(surface),
                object : CameraCaptureSession.StateCallback() {
                    override fun onConfigured(session: CameraCaptureSession) {
                        captureSession = session
                        runCatching {
                            val req = device.createCaptureRequest(CameraDevice.TEMPLATE_PREVIEW).apply {
                                addTarget(surface)
                                set(CaptureRequest.CONTROL_AF_MODE, CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_VIDEO)
                            }
                            session.setRepeatingRequest(req.build(), null, handler)
                        }
                    }
                    override fun onConfigureFailed(session: CameraCaptureSession) {}
                },
                handler,
            )
        }
    }

    private fun selectCameraId(): String? = runCatching {
        val cm = cameraManager ?: return null
        val desired = if (frontCamera) CameraCharacteristics.LENS_FACING_FRONT else CameraCharacteristics.LENS_FACING_BACK
        cm.cameraIdList.firstOrNull { id ->
            cm.getCameraCharacteristics(id).get(CameraCharacteristics.LENS_FACING) == desired
        } ?: cm.cameraIdList.firstOrNull()
    }.getOrNull()

    private fun chooseVideoSize(cameraId: String): Size = runCatching {
        val cm = cameraManager ?: return Size(1280, 720)
        val map = cm.getCameraCharacteristics(cameraId).get(CameraCharacteristics.SCALER_STREAM_CONFIGURATION_MAP)
        val sizes = map?.getOutputSizes(MediaRecorder::class.java).orEmpty()
        sizes.firstOrNull { it.width == 1280 && it.height == 720 }
            ?: sizes.filter { it.width <= 1280 && it.height <= 720 }.maxByOrNull { it.width * it.height }
            ?: sizes.minByOrNull { it.width * it.height }
            ?: Size(1280, 720)
    }.getOrDefault(Size(1280, 720))

    private fun computeVideoOrientationHint(cameraId: String): Int = runCatching {
        val cm = cameraManager ?: return 90
        cm.getCameraCharacteristics(cameraId).get(CameraCharacteristics.SENSOR_ORIENTATION) ?: 90
    }.getOrDefault(90)

    private fun ensureCameraHandler(): Handler {
        cameraHandler?.let { return it }
        val thread = HandlerThread("osl-launcher-camera").apply { start() }
        cameraThread = thread
        return Handler(thread.looper).also { cameraHandler = it }
    }

    private fun releaseRecorderOnly() {
        runCatching { recorder?.reset() }
        runCatching { recorder?.release() }
        recorder = null
    }

    private fun stopCameraOnly() {
        val session: CameraCaptureSession?
        val device: CameraDevice?
        val surface: Surface?
        synchronized(cameraLock) {
            session = captureSession
            captureSession = null
            device = cameraDevice
            cameraDevice = null
            surface = previewSurface
            previewSurface = null
        }
        runCatching { session?.close() }
        runCatching { device?.close() }
        runCatching { surface?.release() }
    }

    private fun stopCameraThread() {
        cameraThread?.quitSafely()
        cameraThread = null
        cameraHandler = null
    }
}
