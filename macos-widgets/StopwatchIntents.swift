import AppIntents
import Foundation
import WidgetKit

@available(macOS 14.0, *)
struct StartStopwatchIntent: AppIntent {
    static let title: LocalizedStringResource = "Start Stopwatch"
    static let description = IntentDescription("Start a new stopwatch timer in Open Source Life.")

    func perform() async throws -> some IntentResult {
        if let snap = WidgetBridgeStore.loadSnapshot() {
            _ = await WidgetAPIClient.startTimer(using: snap, continueLast: false)
        }
        WidgetCenter.shared.reloadTimelines(ofKind: StopwatchWidget.kind)
        return .result()
    }
}

@available(macOS 14.0, *)
struct ContinueStopwatchIntent: AppIntent {
    static let title: LocalizedStringResource = "Continue Last Timer"
    static let description = IntentDescription("Continue the most recent stopwatch task in Open Source Life.")

    func perform() async throws -> some IntentResult {
        if let snap = WidgetBridgeStore.loadSnapshot() {
            _ = await WidgetAPIClient.startTimer(using: snap, continueLast: true)
        }
        WidgetCenter.shared.reloadTimelines(ofKind: StopwatchWidget.kind)
        return .result()
    }
}

@available(macOS 14.0, *)
struct StopStopwatchIntent: AppIntent {
    static let title: LocalizedStringResource = "Stop Stopwatch"
    static let description = IntentDescription("Stop the currently running stopwatch in Open Source Life.")

    func perform() async throws -> some IntentResult {
        if let snap = WidgetBridgeStore.loadSnapshot() {
            _ = await WidgetAPIClient.stopTimer(using: snap)
        }
        WidgetCenter.shared.reloadTimelines(ofKind: StopwatchWidget.kind)
        return .result()
    }
}

@available(macOS 14.0, *)
struct RefreshWidgetsIntent: AppIntent {
    static let title: LocalizedStringResource = "Refresh Widgets"
    static let description = IntentDescription("Refresh stopwatch and weekly hypothesis status.")

    func perform() async throws -> some IntentResult {
        WidgetCenter.shared.reloadAllTimelines()
        return .result()
    }
}
