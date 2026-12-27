import Foundation
import WidgetKit

WidgetCenter.shared.reloadAllTimelines()
// Allow the asynchronous XPC reload message to flush to chronod before exiting.
RunLoop.current.run(until: Date().addingTimeInterval(0.2))
