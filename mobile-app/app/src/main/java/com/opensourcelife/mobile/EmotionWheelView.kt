package com.opensourcelife.mobile

import android.content.Context
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.Path
import android.graphics.RectF
import android.graphics.Typeface
import android.util.AttributeSet
import android.view.HapticFeedbackConstants
import android.view.MotionEvent
import android.view.View
import kotlin.math.atan2
import kotlin.math.cos
import kotlin.math.hypot
import kotlin.math.roundToInt
import kotlin.math.sin

data class WillcoxCore(
    val id: String,
    val label: String,
    val coreIndex: Int,
    val valence: Double,
    val arousal: Double,
    val ring1Color: Int,
    val ring2Color: Int,
    val ring3Color: Int,
    val ring1Ink: Int,
    val ring2Ink: Int,
    val ring3Ink: Int,
)

data class WillcoxFeeling(
    val id: String,
    val label: String,
    val core: String,
    val coreIndex: Int,
    val secondary: String?,
    val ring: Int, // 1 = core, 2 = secondary, 3 = outer
    val branchIndex: Int,
    val valence: Double,
    val arousal: Double,
    val fillColor: Int,
    val inkColor: Int,
)

data class EmotionSelectionSummary(
    val emotion: String,
    val core: String,
    val secondary: String?,
    val ring: Int,
    val emotions: List<String>,
    val valence: Double,
    val arousal: Double,
    val title: String,
)

/**
 * Dr. Gloria Willcox's Feeling Wheel (1982):
 * 6 core emotions -> 36 secondary feelings -> 36 outer feelings (78 total).
 */
object WillcoxWheelCatalog {
    val cores: List<WillcoxCore> = listOf(
        WillcoxCore("joyful", "Joyful", 0, 0.85, 0.45, Color.parseColor("#D97706"), Color.parseColor("#F59E0B"), Color.parseColor("#FDE68A"), Color.WHITE, Color.parseColor("#18181B"), Color.parseColor("#451A03")),
        WillcoxCore("powerful", "Powerful", 1, 0.75, 0.55, Color.parseColor("#C2410C"), Color.parseColor("#F97316"), Color.parseColor("#FED7AA"), Color.WHITE, Color.WHITE, Color.parseColor("#7C2D12")),
        WillcoxCore("peaceful", "Peaceful", 2, 0.75, -0.50, Color.parseColor("#15803D"), Color.parseColor("#22C55E"), Color.parseColor("#BBF7D0"), Color.WHITE, Color.parseColor("#052E16"), Color.parseColor("#14532D")),
        WillcoxCore("sad", "Sad", 3, -0.75, -0.50, Color.parseColor("#1D4ED8"), Color.parseColor("#3B82F6"), Color.parseColor("#BFDBFE"), Color.WHITE, Color.WHITE, Color.parseColor("#1E3A8A")),
        WillcoxCore("mad", "Mad", 4, -0.80, 0.75, Color.parseColor("#B91C1C"), Color.parseColor("#EF4444"), Color.parseColor("#FECACA"), Color.WHITE, Color.WHITE, Color.parseColor("#7F1D1D")),
        WillcoxCore("scared", "Scared", 5, -0.75, 0.70, Color.parseColor("#6D28D9"), Color.parseColor("#8B5CF6"), Color.parseColor("#DDD6FE"), Color.WHITE, Color.WHITE, Color.parseColor("#3B0764")),
    )

    val coreById: Map<String, WillcoxCore> = cores.associateBy { it.id }

    private data class Branch(
        val core: String,
        val midId: String,
        val midLabel: String,
        val midV: Double,
        val midA: Double,
        val outId: String,
        val outLabel: String,
        val outV: Double,
        val outA: Double,
    )

    private val branches: List<Branch> = listOf(
        // Joyful
        Branch("joyful", "excited", "Excited", 0.85, 0.80, "daring", "Daring", 0.70, 0.85),
        Branch("joyful", "sensuous", "Sensuous", 0.75, 0.40, "fascinating", "Fascinating", 0.75, 0.55),
        Branch("joyful", "energetic", "Energetic", 0.80, 0.85, "stimulating", "Stimulating", 0.75, 0.75),
        Branch("joyful", "cheerful", "Cheerful", 0.85, 0.50, "amused", "Amused", 0.80, 0.45),
        Branch("joyful", "creative", "Creative", 0.75, 0.50, "extravagant", "Extravagant", 0.65, 0.70),
        Branch("joyful", "aware", "Aware", 0.60, 0.25, "delightful", "Delightful", 0.90, 0.45),
        // Powerful
        Branch("powerful", "faithful", "Faithful", 0.65, 0.15, "confident", "Confident", 0.80, 0.45),
        Branch("powerful", "important", "Important", 0.65, 0.35, "discerning", "Discerning", 0.55, 0.25),
        Branch("powerful", "hopeful", "Hopeful", 0.75, 0.35, "surprised", "Surprised", 0.30, 0.80),
        Branch("powerful", "appreciated", "Appreciated", 0.80, 0.20, "valuable", "Valuable", 0.80, 0.25),
        Branch("powerful", "respected", "Respected", 0.80, 0.25, "worthwhile", "Worthwhile", 0.75, 0.20),
        Branch("powerful", "proud", "Proud", 0.85, 0.50, "successful", "Successful", 0.90, 0.55),
        // Peaceful
        Branch("peaceful", "content", "Content", 0.75, -0.45, "relaxed", "Relaxed", 0.75, -0.60),
        Branch("peaceful", "thoughtful", "Thoughtful", 0.45, -0.25, "pensive", "Pensive", 0.20, -0.35),
        Branch("peaceful", "intimate", "Intimate", 0.80, -0.20, "responsive", "Responsive", 0.65, 0.05),
        Branch("peaceful", "loving", "Loving", 0.90, -0.10, "serene", "Serene", 0.80, -0.65),
        Branch("peaceful", "trusting", "Trusting", 0.70, -0.25, "sentimental", "Sentimental", 0.40, -0.35),
        Branch("peaceful", "nurturing", "Nurturing", 0.80, -0.15, "thankful", "Thankful", 0.85, -0.20),
        // Sad
        Branch("sad", "sleepy", "Sleepy", -0.25, -0.80, "apathetic", "Apathetic", -0.50, -0.75),
        Branch("sad", "bored", "Bored", -0.40, -0.65, "tired", "Tired", -0.35, -0.75),
        Branch("sad", "lonely", "Lonely", -0.75, -0.55, "isolated", "Isolated", -0.80, -0.60),
        Branch("sad", "depressed", "Depressed", -0.90, -0.70, "inferior", "Inferior", -0.80, -0.45),
        Branch("sad", "ashamed", "Ashamed", -0.80, -0.25, "stupid", "Stupid", -0.75, -0.30),
        Branch("sad", "guilty", "Guilty", -0.75, -0.20, "remorseful", "Remorseful", -0.75, -0.35),
        // Mad
        Branch("mad", "hurt", "Hurt", -0.75, 0.25, "jealous", "Jealous", -0.70, 0.50),
        Branch("mad", "hostile", "Hostile", -0.85, 0.80, "sarcastic", "Sarcastic", -0.45, 0.30),
        Branch("mad", "angry", "Angry", -0.80, 0.80, "frustrated", "Frustrated", -0.70, 0.65),
        Branch("mad", "selfish", "Selfish", -0.55, 0.25, "distant", "Distant", -0.45, -0.35),
        Branch("mad", "hateful", "Hateful", -0.95, 0.80, "irritated", "Irritated", -0.60, 0.55),
        Branch("mad", "critical", "Critical", -0.55, 0.40, "skeptical", "Skeptical", -0.30, 0.20),
        // Scared
        Branch("scared", "rejected", "Rejected", -0.80, 0.20, "bewildered", "Bewildered", -0.50, 0.45),
        Branch("scared", "confused", "Confused", -0.45, 0.35, "discouraged", "Discouraged", -0.65, -0.30),
        Branch("scared", "helpless", "Helpless", -0.80, 0.15, "insignificant", "Insignificant", -0.75, -0.35),
        Branch("scared", "submissive", "Submissive", -0.45, -0.25, "inadequate", "Inadequate", -0.75, -0.15),
        Branch("scared", "insecure", "Insecure", -0.65, 0.40, "embarrassed", "Embarrassed", -0.65, 0.50),
        Branch("scared", "anxious", "Anxious", -0.70, 0.75, "overwhelmed", "Overwhelmed", -0.75, 0.85),
    )

    val all: List<WillcoxFeeling> = buildList {
        for (c in cores) {
            add(WillcoxFeeling(c.id, c.label, c.id, c.coreIndex, null, 1, -1, c.valence, c.arousal, c.ring1Color, c.ring1Ink))
        }
        val counts = mutableMapOf<String, Int>()
        for (b in branches) {
            val c = coreById.getValue(b.core)
            val idx = counts[b.core] ?: 0
            counts[b.core] = idx + 1
            add(WillcoxFeeling(b.midId, b.midLabel, b.core, c.coreIndex, null, 2, idx, b.midV, b.midA, c.ring2Color, c.ring2Ink))
            add(WillcoxFeeling(b.outId, b.outLabel, b.core, c.coreIndex, b.midId, 3, idx, b.outV, b.outA, c.ring3Color, c.ring3Ink))
        }
    }

    val byId: Map<String, WillcoxFeeling> = all.associateBy { it.id }

    fun ringFeelingsForCore(coreId: String, ring: Int): List<WillcoxFeeling> =
        all.filter { it.core == coreId && it.ring == ring }.sortedBy { it.branchIndex }

    fun toggleSelection(currentIds: List<String>, targetId: String, maxCores: Int = 3): List<String> {
        val target = byId[targetId] ?: return currentIds.toList()
        if (targetId in currentIds) return currentIds.filter { it != targetId }
        val sameCoreIdx = currentIds.indexOfFirst { byId[it]?.core == target.core }
        if (sameCoreIdx >= 0) {
            return currentIds.toMutableList().apply { this[sameCoreIdx] = targetId }
        }
        val next = if (currentIds.size >= maxCores) currentIds.drop(1) else currentIds
        return next + targetId
    }

    fun summarize(selected: List<WillcoxFeeling>): EmotionSelectionSummary? {
        if (selected.isEmpty()) return null
        val primary = selected.first()
        val valence = ((selected.sumOf { it.valence } / selected.size) * 100.0).roundToInt() / 100.0
        val arousal = ((selected.sumOf { it.arousal } / selected.size) * 100.0).roundToInt() / 100.0
        val title = selected.joinToString(" + ") { it.label }
        return EmotionSelectionSummary(
            emotion = primary.id,
            core = primary.core,
            secondary = primary.secondary,
            ring = primary.ring,
            emotions = selected.map { it.id },
            valence = valence,
            arousal = arousal,
            title = title,
        )
    }
}

/**
 * Interactive Gloria Willcox (1982) Feeling Wheel on Canvas.
 * Overview shows the 6 core emotions with radial outer aura; tapping any core zooms into its
 * 6 secondary + 6 outer wedges (large 60° slices) so all 78 feelings are effortless to tap on a phone.
 * Tapping the center hub returns to the 6-core overview.
 */
class EmotionWheelView @JvmOverloads constructor(
    context: Context,
    attrs: AttributeSet? = null,
    defStyleAttr: Int = 0,
) : View(context, attrs, defStyleAttr) {

    var onSelectionChanged: ((EmotionSelectionSummary?) -> Unit)? = null

    private val selectedIds = mutableListOf<String>()
    private var focusedCoreId: String? = null

    private val wedgePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val gapStrokePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = 1.6f * resources.displayMetrics.density
    }
    private val selectedStrokePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = 3f * resources.displayMetrics.density
    }
    private val labelPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textAlign = Paint.Align.CENTER
        typeface = Typeface.create(Typeface.DEFAULT, Typeface.BOLD)
    }
    private val hubPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val hubTitlePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textAlign = Paint.Align.CENTER
        typeface = Typeface.create(Typeface.DEFAULT, Typeface.BOLD)
    }
    private val hubSubPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textAlign = Paint.Align.CENTER
    }
    private val outerRect = RectF()
    private val innerRect = RectF()
    private val wedgePath = Path()

    init {
        isClickable = true
        isFocusable = true
        contentDescription = "Gloria Willcox Feeling Wheel"
    }

    fun currentSummary(): EmotionSelectionSummary? =
        WillcoxWheelCatalog.summarize(selectedIds.mapNotNull { WillcoxWheelCatalog.byId[it] })

    fun focusedCore(): String? = focusedCoreId

    fun toggleEmotionById(id: String) {
        val spec = WillcoxWheelCatalog.byId[id] ?: return
        toggleFeeling(spec)
    }

    fun clearSelection() {
        selectedIds.clear()
        focusedCoreId = null
        invalidate()
        onSelectionChanged?.invoke(null)
    }

    private fun toggleFeeling(spec: WillcoxFeeling) {
        val next = WillcoxWheelCatalog.toggleSelection(selectedIds, spec.id)
        selectedIds.clear()
        selectedIds.addAll(next)
        invalidate()
        onSelectionChanged?.invoke(currentSummary())
    }

    override fun onTouchEvent(event: MotionEvent): Boolean {
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                parent?.requestDisallowInterceptTouchEvent(true)
                return true
            }
            MotionEvent.ACTION_UP -> {
                handleTap(event.x, event.y)
                return true
            }
        }
        return super.onTouchEvent(event)
    }

    override fun performClick(): Boolean {
        super.performClick()
        return true
    }

    private fun handleTap(x: Float, y: Float) {
        val cx = width / 2f
        val cy = height / 2f
        val radius = minOf(width, height) / 2f - 4f * resources.displayMetrics.density
        if (radius <= 0f) return
        val dx = x - cx
        val dy = y - cy
        val normDist = hypot(dx.toDouble(), dy.toDouble()).toFloat() / radius

        var angleDeg = Math.toDegrees(atan2(dy.toDouble(), dx.toDouble())) + 90.0
        while (angleDeg < 0.0) angleDeg += 360.0
        while (angleDeg >= 360.0) angleDeg -= 360.0
        val sector = (angleDeg / 60.0).toInt().coerceIn(0, 5)

        val coreId = focusedCoreId
        if (coreId == null) {
            // Overview mode: tap any of the 6 core sectors to zoom into its 12 feelings (and select/keep core option).
            if (normDist in 0.24f..0.98f) {
                val core = WillcoxWheelCatalog.cores[sector]
                focusedCoreId = core.id
                performHapticFeedback(HapticFeedbackConstants.KEYBOARD_TAP)
                invalidate()
                performClick()
            }
        } else {
            // Zoomed sector mode: center hub returns to overview; inner ring = 6 secondary; outer ring = 6 outer.
            if (normDist < 0.27f) {
                focusedCoreId = null
                performHapticFeedback(HapticFeedbackConstants.KEYBOARD_TAP)
                invalidate()
                performClick()
                return
            }
            val hit = when {
                normDist in 0.27f..0.61f -> WillcoxWheelCatalog.ringFeelingsForCore(coreId, 2).getOrNull(sector)
                normDist in 0.61f..0.98f -> WillcoxWheelCatalog.ringFeelingsForCore(coreId, 3).getOrNull(sector)
                else -> null
            }
            if (hit != null) {
                performHapticFeedback(HapticFeedbackConstants.KEYBOARD_TAP)
                toggleFeeling(hit)
                performClick()
            }
        }
    }

    override fun onDraw(canvas: Canvas) {
        super.onDraw(canvas)
        val cx = width / 2f
        val cy = height / 2f
        val density = resources.displayMetrics.density
        val radius = minOf(width, height) / 2f - 4f * density
        if (radius <= 0f) return

        val bgSurface = context.getColor(R.color.container_high)
        val onSurface = context.getColor(R.color.on_surface)
        val onSurfaceVariant = context.getColor(R.color.on_surface_variant)
        gapStrokePaint.color = bgSurface
        selectedStrokePaint.color = onSurface
        hubPaint.color = bgSurface

        val coreId = focusedCoreId
        if (coreId == null) {
            drawOverviewWheel(canvas, cx, cy, radius, onSurface, onSurfaceVariant)
        } else {
            drawFocusedCoreWheel(canvas, cx, cy, radius, coreId, onSurface, onSurfaceVariant)
        }
    }

    private fun drawWedge(
        canvas: Canvas,
        cx: Float,
        cy: Float,
        rIn: Float,
        rOut: Float,
        startClockDeg: Float,
        sweepDeg: Float,
        fillColor: Int,
        alpha: Int,
        selected: Boolean,
    ) {
        val startCanvasDeg = startClockDeg - 90f
        outerRect.set(cx - rOut, cy - rOut, cx + rOut, cy + rOut)
        innerRect.set(cx - rIn, cy - rIn, cx + rIn, cy + rIn)
        wedgePath.reset()
        wedgePath.arcTo(outerRect, startCanvasDeg, sweepDeg, true)
        wedgePath.arcTo(innerRect, startCanvasDeg + sweepDeg, -sweepDeg, false)
        wedgePath.close()

        wedgePaint.color = fillColor
        wedgePaint.alpha = alpha
        canvas.drawPath(wedgePath, wedgePaint)
        canvas.drawPath(wedgePath, if (selected) selectedStrokePaint else gapStrokePaint)
    }

    private fun drawTangentialLabel(
        canvas: Canvas,
        text: String,
        cx: Float,
        cy: Float,
        rMid: Float,
        midClockDeg: Float,
        inkColor: Int,
        textSizePx: Float,
    ) {
        val rad = Math.toRadians((midClockDeg - 90f).toDouble())
        val lx = cx + (rMid * cos(rad)).toFloat()
        val ly = cy + (rMid * sin(rad)).toFloat()
        val rot = if (midClockDeg > 90f && midClockDeg < 270f) midClockDeg + 180f else midClockDeg
        labelPaint.color = inkColor
        labelPaint.alpha = 255
        labelPaint.textSize = textSizePx
        val fm = labelPaint.fontMetrics
        val baseline = -(fm.ascent + fm.descent) / 2f
        canvas.save()
        canvas.rotate(rot, lx, ly)
        canvas.drawText(text, lx, ly + baseline, labelPaint)
        canvas.restore()
    }

    private fun drawOverviewWheel(
        canvas: Canvas,
        cx: Float,
        cy: Float,
        radius: Float,
        onSurface: Int,
        onSurfaceVariant: Int,
    ) {
        val selectedCores = selectedIds.mapNotNull { WillcoxWheelCatalog.byId[it]?.core }.toSet()
        for (core in WillcoxWheelCatalog.cores) {
            val baseDeg = core.coreIndex * 60f
            // Subtle 6-ray outer bands showing the full 72-feeling Willcox structure.
            for (b in 0 until 6) {
                val bStart = baseDeg + b * 10f + 0.5f
                drawWedge(canvas, cx, cy, radius * 0.72f, radius * 0.85f, bStart, 9f, core.ring2Color, 220, false)
                drawWedge(canvas, cx, cy, radius * 0.86f, radius * 0.98f, bStart, 9f, core.ring3Color, 220, false)
            }
            val coreSelected = core.id in selectedCores
            drawWedge(
                canvas,
                cx,
                cy,
                radius * 0.25f,
                radius * 0.70f,
                baseDeg + 0.8f,
                58.4f,
                core.ring1Color,
                255,
                coreSelected,
            )
            drawTangentialLabel(
                canvas,
                core.label,
                cx,
                cy,
                radius * 0.48f,
                baseDeg + 30f,
                core.ring1Ink,
                radius * 0.088f,
            )
        }

        canvas.drawCircle(cx, cy, radius * 0.23f, hubPaint)
        hubTitlePaint.color = onSurface
        hubTitlePaint.textSize = radius * 0.068f
        hubSubPaint.color = onSurfaceVariant
        hubSubPaint.textSize = radius * 0.052f
        val fm1 = hubTitlePaint.fontMetrics
        val fm2 = hubSubPaint.fontMetrics
        canvas.drawText("Feelings", cx, cy - radius * 0.03f - (fm1.ascent + fm1.descent) / 2f, hubTitlePaint)
        canvas.drawText("Tap core", cx, cy + radius * 0.06f - (fm2.ascent + fm2.descent) / 2f, hubSubPaint)
    }

    private fun drawFocusedCoreWheel(
        canvas: Canvas,
        cx: Float,
        cy: Float,
        radius: Float,
        coreId: String,
        onSurface: Int,
        onSurfaceVariant: Int,
    ) {
        val core = WillcoxWheelCatalog.coreById[coreId] ?: return
        val mids = WillcoxWheelCatalog.ringFeelingsForCore(coreId, 2)
        val outs = WillcoxWheelCatalog.ringFeelingsForCore(coreId, 3)
        val hasSelection = selectedIds.isNotEmpty()

        for (i in 0 until 6) {
            val baseDeg = i * 60f
            mids.getOrNull(i)?.let { f ->
                val picked = f.id in selectedIds
                drawWedge(
                    canvas, cx, cy,
                    radius * 0.28f, radius * 0.60f,
                    baseDeg + 0.9f, 58.2f,
                    f.fillColor,
                    if (hasSelection && !picked) 185 else 255,
                    picked,
                )
                drawTangentialLabel(canvas, f.label, cx, cy, radius * 0.44f, baseDeg + 30f, f.inkColor, radius * 0.072f)
            }
            outs.getOrNull(i)?.let { f ->
                val picked = f.id in selectedIds
                drawWedge(
                    canvas, cx, cy,
                    radius * 0.62f, radius * 0.98f,
                    baseDeg + 0.7f, 58.6f,
                    f.fillColor,
                    if (hasSelection && !picked) 185 else 255,
                    picked,
                )
                drawTangentialLabel(canvas, f.label, cx, cy, radius * 0.80f, baseDeg + 30f, f.inkColor, radius * 0.072f)
            }
        }

        // Center hub: colored back button to return to the 6-core overview.
        hubPaint.color = core.ring1Color
        canvas.drawCircle(cx, cy, radius * 0.255f, hubPaint)
        hubTitlePaint.color = core.ring1Ink
        hubTitlePaint.textSize = radius * 0.072f
        hubSubPaint.color = core.ring1Ink
        hubSubPaint.alpha = 215
        hubSubPaint.textSize = radius * 0.052f
        val fm1 = hubTitlePaint.fontMetrics
        val fm2 = hubSubPaint.fontMetrics
        canvas.drawText(core.label, cx, cy - radius * 0.03f - (fm1.ascent + fm1.descent) / 2f, hubTitlePaint)
        canvas.drawText("← All", cx, cy + radius * 0.065f - (fm2.ascent + fm2.descent) / 2f, hubSubPaint)
        hubSubPaint.alpha = 255
    }
}
