import BackgroundTasks
import SwiftUI

@main
struct WSLBridgeApp: App {
    @StateObject private var model = BridgeModel()

    init() {
        BGTaskScheduler.shared.register(forTaskWithIdentifier: ConnectionKeepAlive.refreshID, using: nil) { task in
            guard let refresh = task as? BGAppRefreshTask else {
                task.setTaskCompleted(success: false)
                return
            }
            Task { @MainActor in
                BridgeModel.backgroundRefresh()
                refresh.setTaskCompleted(success: true)
            }
            refresh.expirationHandler = {
                refresh.setTaskCompleted(success: false)
            }
        }
    }

    var body: some Scene {
        WindowGroup {
            RootView()
                .environmentObject(model)
                .preferredColorScheme(.dark)
                .tint(Theme.accent)
        }
    }
}
