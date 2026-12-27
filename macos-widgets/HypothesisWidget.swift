import AppIntents
import SwiftUI
import WidgetKit

struct HypothesisTimelineEntry: TimelineEntry {
    let date: Date
    let hypothesis: WidgetHypothesis?
}

struct HypothesisTimelineProvider: TimelineProvider {
    func placeholder(in context: Context) -> HypothesisTimelineEntry {
        HypothesisTimelineEntry(date: Date(), hypothesis: WidgetSnapshot.placeholder.hypothesis)
    }

    func getSnapshot(in context: Context, completion: @escaping (HypothesisTimelineEntry) -> Void) {
        let snap = WidgetBridgeStore.loadSnapshot()
        let hyp = snap?.hypothesis ?? (context.isPreview ? WidgetSnapshot.placeholder.hypothesis : nil)
        completion(HypothesisTimelineEntry(date: Date(), hypothesis: hyp))
    }

    func getTimeline(in context: Context, completion: @escaping (Timeline<HypothesisTimelineEntry>) -> Void) {
        let now = Date()
        let hyp = WidgetBridgeStore.loadSnapshot()?.hypothesis
        let entry = HypothesisTimelineEntry(date: now, hypothesis: hyp)
        let nextRefresh = now.addingTimeInterval(15 * 60)
        completion(Timeline(entries: [entry], policy: .after(nextRefresh)))
    }
}

struct HypothesisWidget: Widget {
    nonisolated static let kind = "HypothesisWidget"

    var body: some WidgetConfiguration {
        StaticConfiguration(kind: Self.kind, provider: HypothesisTimelineProvider()) { entry in
            HypothesisWidgetView(entry: entry)
                .oslWidgetBackground()
        }
        .configurationDisplayName("Week Hypothesis")
        .description("Weekly hypothesis progress.")
        .supportedFamilies([.systemSmall, .systemMedium, .systemLarge])
    }
}

struct HypothesisWidgetView: View {
    @Environment(\.widgetFamily) private var family
    let entry: HypothesisTimelineEntry

    private var deepLink: URL {
        if let weekID = entry.hypothesis?.weekID, !weekID.isEmpty {
            return URL(string: "open-source-life://hypothesis/\(weekID)")!
        }
        return URL(string: "open-source-life://hypothesis")!
    }

    var body: some View {
        Group {
            if let hyp = entry.hypothesis {
                content(hyp)
            } else {
                emptyState
            }
        }
        .widgetURL(deepLink)
    }

    private var emptyState: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("Week Hypothesis")
                .font(.caption.weight(.semibold))
                .foregroundStyle(Color.accentColor)
            Spacer()
            Text("No active hypothesis")
                .font(.subheadline.weight(.semibold))
            Text("Open app to add one.")
                .font(.caption2)
                .foregroundStyle(.secondary)
                .lineLimit(3)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
    }

    @ViewBuilder
    private func content(_ hyp: WidgetHypothesis) -> some View {
        VStack(alignment: .leading, spacing: family == .systemLarge ? 10 : 6) {
            // Top metadata bar: Label + Week ID + Status
            HStack(spacing: 6) {
                Text(family == .systemSmall ? hyp.weekID : hyp.label)
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(Color.accentColor)
                    .lineLimit(1)

                if family != .systemSmall {
                    Text(hyp.weekID)
                        .font(.caption2.weight(.semibold))
                        .monospacedDigit()
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background(Color.accentColor.opacity(0.14), in: Capsule())
                        .foregroundStyle(Color.accentColor)
                }

                Spacer(minLength: 2)

                Text(hyp.status)
                    .font(.caption2.weight(.semibold))
                    .padding(.horizontal, 6)
                    .padding(.vertical, 2)
                    .background(statusColor(hyp.status).opacity(0.15), in: Capsule())
                    .foregroundStyle(statusColor(hyp.status))
                    .lineLimit(1)
            }

            // Title & optional hypothesis statement
            VStack(alignment: .leading, spacing: 2) {
                Text(hyp.title)
                    .font(family == .systemLarge ? .headline.weight(.semibold) : .subheadline.weight(.semibold))
                    .lineLimit(family == .systemSmall ? 2 : 1)

                if family == .systemLarge && !hyp.hypothesis.isEmpty {
                    Text(hyp.hypothesis)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(3)
                        .padding(.top, 2)
                }

                HStack(spacing: 6) {
                    Text(hyp.dateRange)
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                    if let sec = hyp.secondaryMetric, family != .systemSmall {
                        Text("·")
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                        Text("\(sec.name): \(sec.formattedValue)")
                            .font(.caption2.weight(.medium))
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                }
            }

            if let primary = hyp.primaryMetric {
                Spacer(minLength: 2)

                // Primary metric summary strip
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    VStack(alignment: .leading, spacing: 1) {
                        Text(primary.name)
                            .font(.caption2.weight(.semibold))
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                        if family != .systemSmall {
                            Text(metricSubline(primary))
                                .font(.caption2)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                        }
                    }
                    Spacer(minLength: 4)
                    Text(metricHero(primary))
                        .font(.system(size: family == .systemSmall ? 18 : 22, weight: .bold, design: .rounded))
                        .monospacedDigit()
                        .foregroundStyle(Color.accentColor)
                        .lineLimit(1)
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 6)
                .background(Color.accentColor.opacity(0.10), in: RoundedRectangle(cornerRadius: 12, style: .continuous))

                // 7-day Monday–Sunday bar status
                dayBars(metric: primary, days: hyp.days, todayIndex: hyp.todayIndex, tall: family == .systemLarge)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
    }

    @ViewBuilder
    private func dayBars(metric: WidgetMetric, days: [String], todayIndex: Int, tall: Bool) -> some View {
        let maxVal: Double = {
            let valueMax = metric.values.compactMap { $0 }.max() ?? 0
            let targetMax = metric.dailyTarget?.max() ?? 0
            return max(valueMax, targetMax, 1)
        }()
        let barMaxHeight: CGFloat = tall ? 52 : (family == .systemSmall ? 12 : 24)

        HStack(alignment: .bottom, spacing: 4) {
            ForEach(0..<min(7, days.count), id: \.self) { idx in
                let state = idx < metric.dayStates.count ? metric.dayStates[idx] : "unrecorded"
                let val = idx < metric.values.count ? metric.values[idx] : nil
                let isToday = idx == todayIndex
                let ratio: CGFloat = {
                    guard let v = val, v > 0 else { return 0.25 }
                    return min(1.0, max(0.22, CGFloat(v / maxVal)))
                }()

                VStack(spacing: 3) {
                    if family == .systemSmall {
                        RoundedRectangle(cornerRadius: 3, style: .continuous)
                            .fill(barFill(state: state))
                            .overlay(
                                RoundedRectangle(cornerRadius: 3, style: .continuous)
                                    .strokeBorder(state == "unrecorded" ? Color.secondary.opacity(0.35) : .clear, lineWidth: 1)
                            )
                            .frame(height: 8)
                    } else {
                        ZStack(alignment: .bottom) {
                            Color.clear.frame(height: barMaxHeight)
                            RoundedRectangle(cornerRadius: 4, style: .continuous)
                                .fill(barFill(state: state))
                                .overlay(
                                    RoundedRectangle(cornerRadius: 4, style: .continuous)
                                        .strokeBorder(state == "unrecorded" ? Color.secondary.opacity(0.35) : .clear, lineWidth: 1)
                                )
                                .frame(height: state == "unrecorded" || state == "rest" ? 6 : barMaxHeight * ratio)
                        }
                    }

                    Text(String(days[idx].prefix(family == .systemSmall ? 1 : 2)))
                        .font(.system(size: 9, weight: isToday ? .bold : .medium))
                        .foregroundStyle(isToday ? Color.accentColor : .secondary)
                }
                .padding(.vertical, 2)
                .padding(.horizontal, 1)
                .background(
                    isToday ? Color.accentColor.opacity(0.10) : Color.clear,
                    in: RoundedRectangle(cornerRadius: 6, style: .continuous)
                )
                .frame(maxWidth: .infinity)
            }
        }
    }

    private func metricHero(_ m: WidgetMetric) -> String {
        if let daysMet = m.daysMet, m.goalDays > 0 {
            return "\(daysMet)/\(m.goalDays)d"
        }
        return m.formattedValue
    }

    private func metricSubline(_ m: WidgetMetric) -> String {
        var parts: [String] = []
        if let goal = m.formattedGoal, !goal.isEmpty {
            parts.append("Goal \(goal)")
        } else if let target = m.formattedTarget, !target.isEmpty {
            parts.append("Goal \(target)")
        }
        if m.daysMet != nil && m.goalDays > 0 {
            parts.append("\(m.formattedValue) \(m.summaryLabel)")
        } else {
            parts.append(m.summaryLabel)
        }
        return parts.joined(separator: " · ")
    }

    private func barFill(state: String) -> Color {
        switch state {
        case "met": return Color.accentColor
        case "missed": return Color.red.opacity(0.82)
        case "recorded": return Color.purple.opacity(0.85)
        case "rest": return Color.secondary.opacity(0.22)
        default: return Color.clear
        }
    }

    private func statusColor(_ status: String) -> Color {
        switch status.lowercased() {
        case "confirmed": return .green
        case "refuted": return .red
        case "inference": return .purple
        case "testing", "action": return .accentColor
        default: return .secondary
        }
    }
}
