import AppIntents
import SwiftUI
import WidgetKit

struct StopwatchTimelineEntry: TimelineEntry {
    let date: Date
    let snapshot: WidgetSnapshot?
}

struct StopwatchTimelineProvider: TimelineProvider {
    func placeholder(in context: Context) -> StopwatchTimelineEntry {
        StopwatchTimelineEntry(date: Date(), snapshot: .placeholder)
    }

    func getSnapshot(in context: Context, completion: @escaping (StopwatchTimelineEntry) -> Void) {
        let cached = WidgetBridgeStore.loadSnapshot() ?? (context.isPreview ? .placeholder : nil)
        completion(StopwatchTimelineEntry(date: Date(), snapshot: cached))
    }

    func getTimeline(in context: Context, completion: @escaping (Timeline<StopwatchTimelineEntry>) -> Void) {
        Task {
            var snap = WidgetBridgeStore.loadSnapshot()
            if let existing = snap, !existing.serviceURL.isEmpty {
                if let live = await WidgetAPIClient.fetchLiveStopwatch(using: existing) {
                    var updated = existing
                    updated.stopwatch = live
                    updated.updatedAt = WidgetFormat.isoString(from: Date())
                    WidgetBridgeStore.saveSnapshot(updated)
                    snap = updated
                }
            }
            let now = Date()
            let entry = StopwatchTimelineEntry(date: now, snapshot: snap)
            let nextRefresh = now.addingTimeInterval(15 * 60)
            completion(Timeline(entries: [entry], policy: .after(nextRefresh)))
        }
    }
}

struct StopwatchWidget: Widget {
    nonisolated static let kind = "StopwatchWidget"

    var body: some WidgetConfiguration {
        StaticConfiguration(kind: Self.kind, provider: StopwatchTimelineProvider()) { entry in
            StopwatchWidgetView(entry: entry)
                .oslWidgetBackground()
        }
        .configurationDisplayName("Stopwatch")
        .description("Live stopwatch.")
        .supportedFamilies([.systemSmall, .systemMedium])
    }
}

struct StopwatchWidgetView: View {
    @Environment(\.widgetFamily) private var family
    let entry: StopwatchTimelineEntry

    private var stopwatch: WidgetStopwatch? {
        entry.snapshot?.stopwatch
    }

    private var isConnected: Bool {
        guard let snap = entry.snapshot else { return false }
        return !snap.serviceURL.isEmpty
    }

    var body: some View {
        Group {
            if let stopwatch {
                content(stopwatch: stopwatch)
            } else {
                emptyState
            }
        }
        .widgetURL(URL(string: "open-source-life://stopwatch"))
    }

    private var emptyState: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Circle()
                    .fill(Color.secondary.opacity(0.5))
                    .frame(width: 8, height: 8)
                Text("Stopwatch")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.secondary)
            }
            Spacer()
            Text("0:00:00")
                .font(.system(size: 26, weight: .bold, design: .rounded))
                .monospacedDigit()
                .foregroundStyle(.secondary)
            Text("Open app to connect")
                .font(.caption2)
                .foregroundStyle(.secondary)
                .lineLimit(2)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
    }

    @ViewBuilder
    private func content(stopwatch: WidgetStopwatch) -> some View {
        let running = stopwatch.running
        let todaySec = stopwatch.todayTotalSeconds(now: entry.date)

        VStack(alignment: .leading, spacing: 6) {
            // Header row: status dot + Running/Idle + Today total badge
            HStack(spacing: 6) {
                Circle()
                    .fill(running != nil ? Color.green : Color.secondary.opacity(0.45))
                    .frame(width: 8, height: 8)
                Text(running != nil ? "Running" : "Idle")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(running != nil ? Color.green : .secondary)
                Spacer(minLength: 4)
                if todaySec > 0 {
                    Text("Today \(WidgetFormat.compactDuration(seconds: todaySec))")
                        .font(.caption2.weight(.semibold))
                        .padding(.horizontal, 7)
                        .padding(.vertical, 2)
                        .background(Color.accentColor.opacity(0.14), in: Capsule())
                        .foregroundStyle(Color.accentColor)
                        .lineLimit(1)
                }
            }

            Spacer(minLength: 2)

            // Live ticking clock + active/last task details
            if let running, let startDate = running.startDate {
                Text(startDate, style: .timer)
                    .font(.system(size: family == .systemSmall ? 26 : 32, weight: .bold, design: .rounded))
                    .monospacedDigit()
                    .foregroundStyle(Color.accentColor)
                    .lineLimit(1)
                    .minimumScaleFactor(0.75)

                VStack(alignment: .leading, spacing: 2) {
                    if running.title.isEmpty && running.project.isEmpty {
                        Text("Tap to name…")
                            .font(.subheadline.weight(.medium))
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    } else if running.title.isEmpty {
                        HStack(spacing: 5) {
                            Circle()
                                .fill(WidgetFormat.color(fromHex: running.projectColor))
                                .frame(width: 7, height: 7)
                            Text(running.project)
                                .font(.subheadline.weight(.semibold))
                                .lineLimit(1)
                        }
                        if family != .systemSmall {
                            Text("Tap to add title…")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                        }
                    } else {
                        Text(running.title)
                            .font(.subheadline.weight(.semibold))
                            .lineLimit(1)
                        if !running.project.isEmpty {
                            HStack(spacing: 5) {
                                Circle()
                                    .fill(WidgetFormat.color(fromHex: running.projectColor))
                                    .frame(width: 6, height: 6)
                                Text(running.project)
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                    .lineLimit(1)
                            }
                        }
                    }
                }
            } else {
                Text("0:00:00")
                    .font(.system(size: family == .systemSmall ? 26 : 32, weight: .bold, design: .rounded))
                    .monospacedDigit()
                    .foregroundStyle(.primary)
                    .lineLimit(1)

                if let latest = stopwatch.latest, !latest.displayLabel.isEmpty {
                    HStack(spacing: 5) {
                        if !latest.project.isEmpty {
                            Circle()
                                .fill(WidgetFormat.color(fromHex: latest.projectColor))
                                .frame(width: 6, height: 6)
                        }
                        Text("Last: \(latest.displayLabel)")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                } else {
                    Text("Tap to start & name…")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
            }

            Spacer(minLength: 4)

            // Interactive action controls (macOS 14+ AppIntents)
            actionBar(stopwatch: stopwatch)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
    }

    @ViewBuilder
    private func actionBar(stopwatch: WidgetStopwatch) -> some View {
        if #available(macOS 14.0, *), isConnected {
            if let running = stopwatch.running {
                HStack(spacing: 8) {
                    Button(intent: StopStopwatchIntent()) {
                        Label("Stop", systemImage: "stop.fill")
                            .font(.caption.weight(.semibold))
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 6)
                    }
                    .buttonStyle(.plain)
                    .background(Color.red.opacity(0.16), in: Capsule())
                    .foregroundStyle(Color.red)

                    if family != .systemSmall, let editURL = URL(string: "open-source-life://stopwatch") {
                        Link(destination: editURL) {
                            Label(running.title.isEmpty ? "Name" : "Edit", systemImage: "pencil")
                                .font(.caption.weight(.semibold))
                                .frame(maxWidth: .infinity)
                                .padding(.vertical, 6)
                        }
                        .background(Color.secondary.opacity(0.16), in: Capsule())
                        .foregroundStyle(.primary)
                    }
                }
            } else {
                HStack(spacing: 8) {
                    Button(intent: StartStopwatchIntent()) {
                        Label("Start", systemImage: "play.fill")
                            .font(.caption.weight(.semibold))
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 6)
                    }
                    .buttonStyle(.plain)
                    .background(Color.accentColor, in: Capsule())
                    .foregroundStyle(.white)

                    if let latest = stopwatch.latest, !latest.displayLabel.isEmpty {
                        if family == .systemSmall {
                            Button(intent: ContinueStopwatchIntent()) {
                                Image(systemName: "arrow.clockwise")
                                    .font(.caption.weight(.semibold))
                                    .frame(width: 30, height: 26)
                            }
                            .buttonStyle(.plain)
                            .background(Color.secondary.opacity(0.16), in: Capsule())
                            .foregroundStyle(.primary)
                            .accessibilityLabel("Continue \(latest.displayLabel)")
                        } else {
                            Button(intent: ContinueStopwatchIntent()) {
                                Label("Continue", systemImage: "arrow.clockwise")
                                    .font(.caption.weight(.semibold))
                                    .frame(maxWidth: .infinity)
                                    .padding(.vertical, 6)
                            }
                            .buttonStyle(.plain)
                            .background(Color.secondary.opacity(0.16), in: Capsule())
                            .foregroundStyle(.primary)
                        }
                    }
                }
            }
        }
    }
}

extension View {
    @ViewBuilder
    func oslWidgetBackground() -> some View {
        if #available(macOS 14.0, *) {
            self.containerBackground(.fill.tertiary, for: .widget)
        } else {
            self.padding()
                .background(Color(nsColor: .windowBackgroundColor))
        }
    }
}
