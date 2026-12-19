import SwiftUI

@main
struct WSLBridgeApp: App {
    @StateObject private var model = BridgeModel()

    var body: some Scene {
        WindowGroup {
            RootView()
                .environmentObject(model)
                .preferredColorScheme(.dark)
                .tint(Theme.accent)
                .onAppear { ConnectionKeepAlive.start() }
        }
    }
}
