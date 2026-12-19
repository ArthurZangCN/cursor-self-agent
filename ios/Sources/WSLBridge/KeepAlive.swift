import AVFoundation
import UIKit

@MainActor
enum ConnectionKeepAlive {
    private static var engine: AVAudioEngine?
    private static var player: AVAudioPlayerNode?
    private static var taskID = UIBackgroundTaskIdentifier.invalid

    static func start() {
        #if targetEnvironment(simulator)
        return
        #else
        let session = AVAudioSession.sharedInstance()
        try? session.setCategory(.playback, mode: .default, options: [.mixWithOthers])
        try? session.setActive(true)
        guard engine == nil else {
            try? engine?.start()
            player?.play()
            return
        }
        let audio = AVAudioEngine()
        let node = AVAudioPlayerNode()
        audio.attach(node)
        let format = AVAudioFormat(standardFormatWithSampleRate: 44_100, channels: 1)!
        audio.connect(node, to: audio.mainMixerNode, format: format)
        node.volume = 0
        try? audio.start()
        scheduleSilence(node: node, format: format)
        node.play()
        engine = audio
        player = node
        #endif
    }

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

    private static func scheduleSilence(node: AVAudioPlayerNode, format: AVAudioFormat) {
        let frames = AVAudioFrameCount(format.sampleRate)
        guard let buffer = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: frames) else { return }
        buffer.frameLength = frames
        node.scheduleBuffer(buffer, at: nil, options: []) { [weak node] in
            guard let node else { return }
            DispatchQueue.main.async {
                scheduleSilence(node: node, format: format)
            }
        }
    }
}
