import BridgeCore
import Foundation

@main
struct BridgeCheck {
    static func main() async {
        let env = ProcessInfo.processInfo.environment
        if let frames = env["BRIDGE_FRAMES"], !frames.isEmpty {
            do {
                try checkFrames(frames)
            } catch {
                print("FAIL \(error.localizedDescription)")
                exit(1)
            }
            return
        }
        guard let url = env["BRIDGE_URL"], let token = env["BRIDGE_TOKEN"], !url.isEmpty, !token.isEmpty else {
            FileHandle.standardError.write(Data("需要 BRIDGE_URL 和 BRIDGE_TOKEN，或 BRIDGE_FRAMES\n".utf8))
            exit(2)
        }
        let client = await MainActor.run { BridgeClient(server: url, token: token) }
        let ok = await client.check()
        exit(ok ? 0 : 1)
    }
}

func checkFrames(_ dir: String) throws {
    var state = BridgeState()
    let snapshot = try Data(contentsOf: URL(fileURLWithPath: dir).appendingPathComponent("snapshot.json"))
    try BridgeProtocol.apply(snapshot, to: &state)
    guard !state.workspaces.isEmpty, !state.sessions.isEmpty else {
        print("FAIL 快照里没有工作区或会话")
        exit(1)
    }
    var failed = false
    for workspace in state.workspaces {
        let rows = BridgeProtocol.sessions(in: workspace.id, from: state.sessions)
        if rows.contains(where: { $0.status == "running" }), rows.first?.status != "running" {
            print("FAIL 工作区 \(workspace.name) 的处理中会话没有排在最前")
            failed = true
        }
    }
    let history = try Data(contentsOf: URL(fileURLWithPath: dir).appendingPathComponent("history.json"))
    try BridgeProtocol.apply(history, to: &state)
    let running = state.sessions.filter { $0.status == "running" }.count
    let watched = state.events.first?.value.count ?? 0
    print("workspaces=\(state.workspaces.count) sessions=\(state.sessions.count) running=\(running) history=\(watched)")
    if watched == 0 {
        print("FAIL 打开会话后没有过程记录")
        failed = true
    }
    let append = BridgeProtocol.commandBody(workspaceID: state.workspaces[0].id, sessionID: "missing-session", prompt: "ping", mode: "plan", model: "custom-model", force: false, requestID: "check")
    if append["command"] as? String != "append" || append["mode"] as? String != "plan" || append["model"] as? String != "custom-model" {
        print("FAIL 追加指令没有带上模式和模型")
        failed = true
    }
    let create = BridgeProtocol.commandBody(workspaceID: state.workspaces[0].id, sessionID: nil, prompt: "new", mode: "agent", model: "", force: true, requestID: "check2")
    if create["command"] as? String != "create" || create["workspaceId"] as? String != state.workspaces[0].id {
        print("FAIL 新建会话指令不正确")
        failed = true
    }
    if failed {
        print("FAIL")
        exit(1)
    }
    print("PASS")
}

extension BridgeClient {
    func check() async -> Bool {
        connect()
        let ready = await waitUntil { !$0.sessions.isEmpty && !$0.workspaces.isEmpty }
        guard ready else {
            print("FAIL 没有收到工作区或会话 status=\(state.status)")
            return false
        }
        var failed = false
        for workspace in state.workspaces {
            let rows = sessions(in: workspace.id)
            let running = rows.contains { $0.status == "running" }
            if running, rows.first?.status != "running" {
                print("FAIL 工作区 \(workspace.name) 的处理中会话没有排在最前")
                failed = true
            }
        }
        let runningCount = state.sessions.filter { $0.status == "running" }.count
        print("workspaces=\(state.workspaces.count) sessions=\(state.sessions.count) running=\(runningCount)")
        if let sample = state.sessions.first {
            watch(sample.id)
            let saw = await waitUntil { ($0.events[sample.id]?.isEmpty == false) || $0.status == "连接断开" }
            let count = state.events[sample.id]?.count ?? 0
            if !saw || count == 0 {
                print("FAIL 打开会话后没有过程记录")
                failed = true
            } else {
                print("history=\(count)")
            }
        }
        sendPrompt(workspaceID: state.workspaces[0].id, sessionID: "missing-session", prompt: "ping", mode: "plan", model: "custom-model", force: false)
        let result = await waitUntil { $0.lastResult.contains("没有这个会话") || $0.status == "连接断开" }
        if !result {
            print("FAIL 追加不存在的会话没有返回错误 last=\(state.lastResult)")
            failed = true
        } else {
            print("append-missing=rejected")
        }
        if failed {
            print("FAIL")
            return false
        }
        print("PASS")
        return true
    }

    private func waitUntil(_ predicate: @MainActor (BridgeState) -> Bool) async -> Bool {
        let clock = ContinuousClock()
        let deadline = clock.now.advanced(by: .seconds(20)) // iOS 16+ clock API; BridgeCheck is host-only
        while clock.now < deadline {
            if predicate(state) { return true }
            try? await Task.sleep(nanoseconds: 200_000_000)
        }
        return predicate(state)
    }
}
