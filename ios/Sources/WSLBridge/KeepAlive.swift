import BackgroundTasks
import UIKit

@MainActor
enum ConnectionKeepAlive {
    static let refreshID = "app.wslbridge.phone.refresh"
    private static var taskID = UIBackgroundTaskIdentifier.invalid

    static func beginBackgroundWindow() {
        guard taskID == .invalid else { return }
        taskID = UIApplication.shared.beginBackgroundTask {
            endBackgroundWindow()
        }
    }

    static func endBackgroundWindow() {
        guard taskID != .invalid else { return }
        UIApplication.shared.endBackgroundTask(taskID)
        taskID = .invalid
    }

    static func scheduleRefresh() {
        let request = BGAppRefreshTaskRequest(identifier: refreshID)
        request.earliestBeginDate = Date(timeIntervalSinceNow: 15 * 60)
        try? BGTaskScheduler.shared.submit(request)
    }
}
