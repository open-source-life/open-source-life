import Foundation
import SwiftUI

struct WidgetSnapshot: Codable, Sendable {
    var updatedAt: String
    var serviceURL: String
    var widgetToken: String?
    var deviceID: String?
    var stopwatch: WidgetStopwatch
    var hypothesis: WidgetHypothesis?

    enum CodingKeys: String, CodingKey {
        case updatedAt = "updated_at"
        case serviceURL = "service_url"
        case widgetToken = "widget_token"
        case deviceID = "device_id"
        case stopwatch
        case hypothesis
    }

    static var placeholder: WidgetSnapshot {
        WidgetSnapshot(
            updatedAt: WidgetFormat.isoString(from: Date()),
            serviceURL: "",
            widgetToken: nil,
            deviceID: nil,
            stopwatch: WidgetStopwatch(
                running: WidgetTimerEntry(
                    id: "placeholder",
                    revision: "1",
                    title: "Deep study",
                    project: "Study",
                    projectColor: "#0056d2",
                    startTime: WidgetFormat.isoString(from: Date().addingTimeInterval(-1845)),
                    endTime: nil
                ),
                latest: nil,
                todayCompletedSeconds: 7200
            ),
            hypothesis: WidgetHypothesis(
                label: "This week’s hypothesis",
                weekID: "2026-w51",
                dateRange: "Dec 14–20",
                title: "Deferred Optimization",
                hypothesis: "Write ideas down and wait until evening to evaluate them.",
                status: "Testing",
                days: ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"],
                todayIndex: 2,
                primaryMetric: WidgetMetric(
                    key: "study",
                    name: "Net study time",
                    unit: "s",
                    summary: "sum",
                    summaryLabel: "total",
                    value: 21827,
                    formattedValue: "6h 3m",
                    daysMet: 1,
                    goalDays: 6,
                    goal: 21600,
                    formattedGoal: "6h",
                    target: nil,
                    formattedTarget: nil,
                    dailyTarget: [21600, 21600, 21600, 21600, 21600, 21600, 0],
                    values: [21827, nil, nil, nil, nil, nil, nil],
                    dayStates: ["met", "unrecorded", "unrecorded", "unrecorded", "unrecorded", "unrecorded", "rest"]
                ),
                secondaryMetric: WidgetMetric(
                    key: "interruptions",
                    name: "Task switches",
                    unit: "",
                    summary: "sum",
                    summaryLabel: "total",
                    value: 0,
                    formattedValue: "0",
                    daysMet: nil,
                    goalDays: 0,
                    goal: nil,
                    formattedGoal: nil,
                    target: nil,
                    formattedTarget: nil,
                    dailyTarget: nil,
                    values: [0, nil, nil, nil, nil, nil, nil],
                    dayStates: ["recorded", "unrecorded", "unrecorded", "unrecorded", "unrecorded", "unrecorded", "unrecorded"]
                )
            )
        )
    }
}

struct WidgetStopwatch: Codable, Sendable {
    var running: WidgetTimerEntry?
    var latest: WidgetTimerEntry?
    var todayCompletedSeconds: Int64

    enum CodingKeys: String, CodingKey {
        case running
        case latest
        case todayCompletedSeconds = "today_completed_seconds"
    }

    func todayTotalSeconds(now: Date = Date()) -> Int64 {
        guard let running, let startDate = running.startDate else {
            return todayCompletedSeconds
        }
        let dayStart = Calendar.current.startOfDay(for: now)
        let effectiveStart = max(startDate, dayStart)
        let extra = max(0, Int64(now.timeIntervalSince(effectiveStart)))
        return todayCompletedSeconds + extra
    }
}

struct WidgetTimerEntry: Codable, Sendable {
    var id: String
    var revision: String
    var title: String
    var project: String
    var projectColor: String
    var startTime: String
    var endTime: String?

    enum CodingKeys: String, CodingKey {
        case id
        case revision
        case title
        case project
        case projectColor = "project_color"
        case startTime = "start_time"
        case endTime = "end_time"
    }

    var startDate: Date? {
        WidgetFormat.parseISO(startTime)
    }

    var endDate: Date? {
        guard let endTime, !endTime.isEmpty else { return nil }
        return WidgetFormat.parseISO(endTime)
    }

    var displayLabel: String {
        if !title.isEmpty && !project.isEmpty {
            return "\(title) · \(project)"
        }
        if !title.isEmpty { return title }
        if !project.isEmpty { return project }
        return ""
    }
}

struct WidgetHypothesis: Codable, Sendable {
    var label: String
    var weekID: String
    var dateRange: String
    var title: String
    var hypothesis: String
    var status: String
    var days: [String]
    var todayIndex: Int
    var primaryMetric: WidgetMetric?
    var secondaryMetric: WidgetMetric?

    enum CodingKeys: String, CodingKey {
        case label
        case weekID = "week_id"
        case dateRange = "date_range"
        case title
        case hypothesis
        case status
        case days
        case todayIndex = "today_index"
        case primaryMetric = "primary_metric"
        case secondaryMetric = "secondary_metric"
    }
}

struct WidgetMetric: Codable, Sendable {
    var key: String
    var name: String
    var unit: String
    var summary: String
    var summaryLabel: String
    var value: Double?
    var formattedValue: String
    var daysMet: Int?
    var goalDays: Int
    var goal: Double?
    var formattedGoal: String?
    var target: Double?
    var formattedTarget: String?
    var dailyTarget: [Double]?
    var values: [Double?]
    var dayStates: [String]

    enum CodingKeys: String, CodingKey {
        case key
        case name
        case unit
        case summary
        case summaryLabel = "summary_label"
        case value
        case formattedValue = "formatted_value"
        case daysMet = "days_met"
        case goalDays = "goal_days"
        case goal
        case formattedGoal = "formatted_goal"
        case target
        case formattedTarget = "formatted_target"
        case dailyTarget = "daily_target"
        case values
        case dayStates = "day_states"
    }
}

enum WidgetFormat {
    static func parseISO(_ raw: String) -> Date? {
        let withFrac = ISO8601DateFormatter()
        withFrac.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = withFrac.date(from: raw) { return d }
        let plain = ISO8601DateFormatter()
        plain.formatOptions = [.withInternetDateTime]
        return plain.date(from: raw)
    }

    static func isoString(from date: Date) -> String {
        let fmt = ISO8601DateFormatter()
        fmt.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return fmt.string(from: date)
    }

    static func compactDuration(seconds: Int64) -> String {
        let clamped = max(0, seconds)
        if clamped == 0 { return "0m" }
        if clamped < 60 { return "\(clamped)s" }
        let totalMinutes = clamped / 60
        let hours = totalMinutes / 60
        let minutes = totalMinutes % 60
        if hours == 0 { return "\(minutes)m" }
        if minutes == 0 { return "\(hours)h" }
        return "\(hours)h \(minutes)m"
    }

    static func color(fromHex hex: String) -> Color {
        let clean = hex.trimmingCharacters(in: CharacterSet.alphanumerics.inverted)
        guard clean.count == 6, let value = UInt64(clean, radix: 16) else {
            return Color.accentColor
        }
        let r = Double((value >> 16) & 0xFF) / 255.0
        let g = Double((value >> 8) & 0xFF) / 255.0
        let b = Double(value & 0xFF) / 255.0
        return Color(red: r, green: g, blue: b)
    }
}

enum WidgetBridgeStore {
    static var stateFileURL: URL? {
        guard let appSupport = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first else {
            return nil
        }
        return appSupport
            .appendingPathComponent("open-source-life", isDirectory: true)
            .appendingPathComponent("widget-state.json", isDirectory: false)
    }

    static func loadSnapshot() -> WidgetSnapshot? {
        guard let url = stateFileURL,
              let data = try? Data(contentsOf: url) else {
            return nil
        }
        return try? JSONDecoder().decode(WidgetSnapshot.self, from: data)
    }

    static func saveSnapshot(_ snapshot: WidgetSnapshot) {
        guard let url = stateFileURL else { return }
        let dir = url.deletingLastPathComponent()
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
        guard let data = try? encoder.encode(snapshot) else { return }
        try? data.write(to: url, options: .atomic)
    }
}

enum WidgetAPIClient {
    private static func request(_ snapshot: WidgetSnapshot, action: String = "", body: [String: String] = [:]) async -> WidgetStopwatch? {
        guard let url = URL(string: snapshot.serviceURL + "/api/v1/timer" + action),
              let token = snapshot.widgetToken, !token.isEmpty else { return nil }
        var request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 5)
        request.setValue("Bearer " + token, forHTTPHeaderField: "Authorization")
        if !action.isEmpty {
            request.httpMethod = "POST"
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = try? JSONEncoder().encode(body)
        }
        guard let (data, response) = try? await URLSession.shared.data(for: request),
              (response as? HTTPURLResponse)?.statusCode == 200 else { return nil }
        return try? JSONDecoder().decode(WidgetStopwatch.self, from: data)
    }

    static func fetchLiveStopwatch(using snapshot: WidgetSnapshot) async -> WidgetStopwatch? {
        await request(snapshot)
    }

    private static func update(_ snapshot: WidgetSnapshot, _ action: String, _ body: [String: String]) async -> WidgetSnapshot {
        guard let state = await request(snapshot, action: action, body: body) else { return snapshot }
        var next = snapshot
        next.stopwatch = state
        next.updatedAt = WidgetFormat.isoString(from: Date())
        WidgetBridgeStore.saveSnapshot(next)
        return next
    }

    static func startTimer(using snapshot: WidgetSnapshot, continueLast: Bool) async -> WidgetSnapshot {
        let seed = continueLast ? snapshot.stopwatch.latest : nil
        return await update(snapshot, "/start", ["title": seed?.title ?? "", "project": seed?.project ?? "", "project_color": seed?.projectColor ?? ""])
    }

    static func stopTimer(using snapshot: WidgetSnapshot) async -> WidgetSnapshot {
        await update(snapshot, "/stop", [:])
    }
}
