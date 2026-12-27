package com.opensourcelife.mobile

import android.content.Intent
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.view.LayoutInflater
import android.view.View
import android.view.ViewGroup
import android.widget.CheckBox
import android.widget.TextView
import android.widget.Toast
import androidx.activity.enableEdgeToEdge
import androidx.appcompat.app.AppCompatActivity
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.isVisible
import androidx.core.widget.doAfterTextChanged
import androidx.recyclerview.widget.LinearLayoutManager
import androidx.recyclerview.widget.RecyclerView
import com.google.android.material.card.MaterialCardView
import com.google.android.material.shape.ShapeAppearanceModel
import com.opensourcelife.mobile.databinding.ActivityAppSearchBinding
import java.util.concurrent.Executors

/**
 * Intentional app search (empty until typed) with today's compact foreground usage
 * and optional favorite-app chooser mode (up to 5 apps).
 */
class AppSearchActivity : AppCompatActivity() {
    private val io = Executors.newSingleThreadExecutor()
    private val mainHandler = Handler(Looper.getMainLooper())

    private lateinit var ui: ActivityAppSearchBinding
    private lateinit var repo: LauncherRepository
    private lateinit var adapter: SearchAppsAdapter

    private var choosing: Boolean = false
    private var apps: List<LaunchableApp> = emptyList()
    private var labelCounts: Map<String, Int> = emptyMap()
    private var selected: List<String> = emptyList()
    private var usageAllowed: Boolean? = null
    private var usageTotals: Map<String, Long> = emptyMap()
    private var query: String = ""
    private var saving: Boolean = false
    private var usageLoading: Boolean = false

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        choosing = intent.getBooleanExtra(EXTRA_CHOOSING, false)
        repo = LauncherRepository(this)
        ui = ActivityAppSearchBinding.inflate(layoutInflater)
        setContentView(ui.root)

        ViewCompat.setOnApplyWindowInsetsListener(ui.root) { view, insets ->
            val area = insets.getInsets(
                WindowInsetsCompat.Type.systemBars() or
                    WindowInsetsCompat.Type.displayCutout() or
                    WindowInsetsCompat.Type.ime(),
            )
            view.setPadding(area.left, area.top, area.right, area.bottom)
            WindowInsetsCompat.CONSUMED
        }
        bindReadableColumns(ui.searchRoot, maxWidthDp = 640, ui.searchHeader, ui.searchBody)

        ui.btnBack.setOnClickListener { finish() }
        ui.searchTitle.setText(if (choosing) R.string.launcher_choose_five_title else R.string.launcher_apps)
        ui.btnUsageAccess.setOnClickListener {
            runCatching { startActivity(Intent(Settings.ACTION_USAGE_ACCESS_SETTINGS)) }
                .onFailure { Toast.makeText(this, R.string.launcher_action_failed, Toast.LENGTH_SHORT).show() }
        }

        adapter = SearchAppsAdapter(
            choosing = choosing,
            usageText = { app ->
                if (usageAllowed == true) UsageToday.formatDuration(usageTotals[app.packageName] ?: 0L)
                else getString(R.string.launcher_dash)
            },
            isDuplicateName = { app -> (labelCounts[app.name] ?: 0) > 1 },
            isSelected = { app -> app.id in selected },
            onClick = { app ->
                if (!saving) {
                    if (choosing) toggleFavorite(app.id) else launchAndClose(app)
                }
            },
        )
        ui.searchList.layoutManager = LinearLayoutManager(this)
        ui.searchList.adapter = adapter

        ui.searchInput.doAfterTextChanged { editable ->
            query = editable?.toString().orEmpty()
            ui.btnSearchClear.isVisible = query.isNotEmpty()
            renderResults()
        }
        ui.btnSearchClear.setOnClickListener {
            ui.searchInput.text?.clear()
            ui.searchInput.requestFocus()
        }
        ui.searchInput.requestFocus()

        loadCatalog()
    }

    override fun onResume() {
        super.onResume()
        loadUsage()
    }

    override fun onDestroy() {
        io.shutdownNow()
        super.onDestroy()
    }

    private fun loadCatalog() {
        io.execute {
            val loadedApps = runCatching { repo.loadApps() }.getOrDefault(emptyList())
            val favs = repo.loadAvailableFavorites(loadedApps)
            val counts = loadedApps.groupingBy { it.name }.eachCount()
            mainHandler.post {
                if (isFinishing || isDestroyed) return@post
                apps = loadedApps
                selected = favs
                labelCounts = counts
                renderResults()
            }
        }
    }

    private fun loadUsage() {
        if (usageLoading) return
        usageLoading = true
        io.execute {
            val result = runCatching { UsageToday.read(this) }
            mainHandler.post {
                usageLoading = false
                if (isFinishing || isDestroyed) return@post
                result.onSuccess { snap ->
                    usageAllowed = snap.allowed
                    usageTotals = snap.totalsByPackage
                    ui.btnUsageAccess.isVisible = !snap.allowed
                    ui.usageError.isVisible = false
                    adapter.notifyDataSetChanged()
                }.onFailure {
                    usageAllowed = null
                    ui.btnUsageAccess.isVisible = false
                    ui.usageError.setText(R.string.launcher_usage_unavailable)
                    ui.usageError.isVisible = true
                    adapter.notifyDataSetChanged()
                }
            }
        }
    }

    private fun renderResults() {
        val visible = if (choosing && query.trim().isEmpty()) {
            val byId = apps.associateBy { it.id }
            selected.mapNotNull { byId[it] }
        } else {
            searchApps(apps, query)
        }
        adapter.submit(visible)
        if (visible.isEmpty()) {
            ui.searchEmpty.setText(
                if (query.trim().isEmpty()) R.string.launcher_type_app_name else R.string.launcher_no_matching_apps,
            )
            ui.searchEmpty.isVisible = true
        } else {
            ui.searchEmpty.isVisible = false
        }
    }

    private fun toggleFavorite(id: String) {
        if (saving) return
        val next = selected.toMutableList()
        if (next.contains(id)) {
            next.remove(id)
        } else if (next.size < LauncherRepository.MAX_FAVORITES) {
            next.add(id)
        } else {
            Toast.makeText(this, R.string.launcher_max_five, Toast.LENGTH_SHORT).show()
            return
        }
        saving = true
        val snapshotApps = apps
        io.execute {
            val result = runCatching { repo.saveFavorites(next, snapshotApps) }
            mainHandler.post {
                saving = false
                if (isFinishing || isDestroyed) return@post
                result.onSuccess {
                    selected = next
                    renderResults()
                }.onFailure { err ->
                    Toast.makeText(
                        this,
                        err.message ?: getString(R.string.launcher_action_failed),
                        Toast.LENGTH_SHORT,
                    ).show()
                }
            }
        }
    }

    private fun launchAndClose(app: LaunchableApp) {
        runCatching {
            startActivity(repo.createLaunchIntent(app.id))
            finish()
        }.onFailure { err ->
            Toast.makeText(
                this,
                err.message ?: getString(R.string.launcher_action_failed),
                Toast.LENGTH_SHORT,
            ).show()
        }
    }

    private class SearchAppsAdapter(
        private val choosing: Boolean,
        private val usageText: (LaunchableApp) -> String,
        private val isDuplicateName: (LaunchableApp) -> Boolean,
        private val isSelected: (LaunchableApp) -> Boolean,
        private val onClick: (LaunchableApp) -> Unit,
    ) : RecyclerView.Adapter<SearchAppsAdapter.Holder>() {
        private var items: List<LaunchableApp> = emptyList()

        fun submit(next: List<LaunchableApp>) {
            items = next
            notifyDataSetChanged()
        }

        override fun onCreateViewHolder(parent: ViewGroup, viewType: Int): Holder {
            val view = LayoutInflater.from(parent.context)
                .inflate(R.layout.item_search_app, parent, false)
            return Holder(view)
        }

        override fun onBindViewHolder(holder: Holder, position: Int) {
            val app = items[position]
            val ctx = holder.card.context
            val shapeOverlay = when {
                items.size == 1 -> R.style.ShapeAppearanceOverlay_OSL_ListCard_Single
                position == 0 -> R.style.ShapeAppearanceOverlay_OSL_ListCard_Top
                position == items.lastIndex -> R.style.ShapeAppearanceOverlay_OSL_ListCard_Bottom
                else -> R.style.ShapeAppearanceOverlay_OSL_ListCard_Middle
            }
            holder.card.shapeAppearanceModel = ShapeAppearanceModel.builder(ctx, 0, shapeOverlay).build()
            val lp = holder.card.layoutParams as? ViewGroup.MarginLayoutParams
            if (lp != null) {
                val gapPx = if (position == 0) 0 else (2 * ctx.resources.displayMetrics.density).toInt()
                if (lp.topMargin != gapPx) {
                    lp.topMargin = gapPx
                    holder.card.layoutParams = lp
                }
            }
            val checked = choosing && isSelected(app)
            holder.card.setCardBackgroundColor(
                ctx.getColor(if (checked) R.color.tonal else R.color.container),
            )
            holder.name.setTextColor(
                ctx.getColor(if (checked) R.color.on_tonal else R.color.on_surface),
            )
            holder.name.text = app.name
            holder.usage.text = usageText(app)
            val showPkg = isDuplicateName(app)
            holder.pkg.isVisible = showPkg
            if (showPkg) holder.pkg.text = app.packageName
            holder.check.isVisible = choosing
            if (choosing) holder.check.isChecked = checked
            holder.card.setOnClickListener { onClick(app) }
        }

        override fun getItemCount(): Int = items.size

        class Holder(view: View) : RecyclerView.ViewHolder(view) {
            val card: MaterialCardView = view.findViewById(R.id.search_app_card)
            val name: TextView = view.findViewById(R.id.search_app_name)
            val usage: TextView = view.findViewById(R.id.search_app_usage)
            val pkg: TextView = view.findViewById(R.id.search_app_package)
            val check: CheckBox = view.findViewById(R.id.search_app_check)
        }
    }

    companion object {
        const val EXTRA_CHOOSING = "choosing"
    }
}
