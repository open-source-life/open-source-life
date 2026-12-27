package com.opensourcelife.mobile

import android.content.Context
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.FrameLayout
import android.widget.LinearLayout
import kotlin.math.min
import kotlin.math.roundToInt

/** Pure responsive geometry for Android launcher and native screens across phones, foldables, and tablets. */
internal data class LauncherLayoutSpec(
    val twoPane: Boolean,
    val horizontalPaddingDp: Int,
    val topPaddingDp: Int,
    val bottomPaddingDp: Int,
    val topBarMaxWidthDp: Int?,
    val bodyMaxWidthDp: Int?,
    val paneGapDp: Int,
    val cardsPaneWidthDp: Int?,
)

internal fun computeLauncherLayoutSpec(widthDp: Int, heightDp: Int): LauncherLayoutSpec {
    val twoPane = widthDp >= 600 && widthDp > heightDp
    if (twoPane) {
        val expanded = widthDp >= 900
        return LauncherLayoutSpec(
            twoPane = true,
            horizontalPaddingDp = if (expanded) 32 else 24,
            topPaddingDp = if (heightDp >= 520) 16 else 8,
            bottomPaddingDp = if (heightDp >= 520) 24 else 12,
            topBarMaxWidthDp = 1120,
            bodyMaxWidthDp = 1040,
            paneGapDp = if (expanded) 32 else 20,
            cardsPaneWidthDp = if (expanded) 460 else null,
        )
    }
    if (widthDp >= 600) {
        return LauncherLayoutSpec(
            twoPane = false,
            horizontalPaddingDp = 28,
            topPaddingDp = 16,
            bottomPaddingDp = 24,
            topBarMaxWidthDp = 1040,
            bodyMaxWidthDp = 560,
            paneGapDp = 0,
            cardsPaneWidthDp = null,
        )
    }
    return LauncherLayoutSpec(
        twoPane = false,
        horizontalPaddingDp = 20,
        topPaddingDp = 12,
        bottomPaddingDp = 16,
        topBarMaxWidthDp = null,
        bodyMaxWidthDp = null,
        paneGapDp = 0,
        cardsPaneWidthDp = null,
    )
}

internal fun Context.dpToPx(dp: Int): Int = (dp * resources.displayMetrics.density).roundToInt()

/** Centers a view with a readable maximum width on tablets while keeping full width on phones. */
internal fun applyReadableMaxWidth(view: View, availableWidthPx: Int, maxWidthDp: Int?) {
    val lp = view.layoutParams ?: return
    val targetWidth = if (maxWidthDp != null && availableWidthPx > 0) {
        val maxPx = view.context.dpToPx(maxWidthDp)
        if (availableWidthPx > maxPx) maxPx else ViewGroup.LayoutParams.MATCH_PARENT
    } else {
        ViewGroup.LayoutParams.MATCH_PARENT
    }
    var changed = false
    if (lp.width != targetWidth) {
        lp.width = targetWidth
        changed = true
    }
    if (lp is LinearLayout.LayoutParams && lp.gravity != Gravity.CENTER_HORIZONTAL) {
        lp.gravity = Gravity.CENTER_HORIZONTAL
        changed = true
    } else if (lp is FrameLayout.LayoutParams && lp.gravity != Gravity.CENTER_HORIZONTAL) {
        lp.gravity = Gravity.CENTER_HORIZONTAL
        changed = true
    }
    if (changed) {
        view.layoutParams = lp
    }
}

/** Keeps header and content columns comfortably centered on wide tablet screens. */
internal fun bindReadableColumns(root: View, maxWidthDp: Int = 640, vararg columns: View) {
    fun update(availableWidthPx: Int) {
        val widthPx = if (availableWidthPx > 0) {
            availableWidthPx
        } else {
            val dm = root.resources.displayMetrics
            val cfg = root.resources.configuration
            if (cfg.screenWidthDp > 0) root.context.dpToPx(cfg.screenWidthDp) else dm.widthPixels
        }
        val usable = (widthPx - root.paddingLeft - root.paddingRight).coerceAtLeast(0)
        val widthDp = (usable / root.resources.displayMetrics.density).roundToInt()
        val cap = if (widthDp >= 600) min(maxWidthDp, widthDp) else null
        for (column in columns) {
            applyReadableMaxWidth(column, usable, cap)
        }
    }

    update(root.width)
    root.addOnLayoutChangeListener { _, left, _, right, _, oldLeft, _, oldRight, _ ->
        val newW = right - left
        val oldW = oldRight - oldLeft
        if (newW > 0 && newW != oldW) {
            update(newW)
        }
    }
}
