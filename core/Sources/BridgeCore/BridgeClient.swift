import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

public struct WorkspaceItem: Identifiable, Codable, Hashable, Sendable {
    public var id: String
    public var path: String
    public var name: String
    public var detail: String?
    public var kind: String?
    public var host: String?
    public var folders: [WorkspaceFolder]?
    public var sessionCount: Int?
    public init(id: String, path: String, name: String, detail: String? = nil, kind: String? = nil, host: String? = nil, folders: [WorkspaceFolder]? = nil, sessionCount: Int? = nil) {
        self.id = id
        self.path = path
        self.name = name
        self.detail = detail
        self.kind = kind
        self.host = host
        self.folders = folders
        self.sessionCount = sessionCount
    }
}

public struct WorkspaceFolder: Codable, Hashable, Sendable {
    public var name: String
    public var path: String
    public init(name: String, path: String) {
        self.name = name
        self.path = path
    }
}

public struct UsageInfo: Codable, Hashable, Sendable {
    public var plan: String?
    public var cursorModels: Double
    public var otherModels: Double
    public var total: Double?
    public var cycleEnd: Int64?
}

public struct AgentSession: Identifiable, Codable, Hashable, Sendable {
    public var id: String
    public var workspaceId: String
    public var title: String
    public var status: String
    public var updatedAt: Int64
    public var model: String?
    public var mode: String?
    public var source: String?
    public var parameters: [ModelParameter]?
    public init(id: String, workspaceId: String, title: String, status: String, updatedAt: Int64, model: String? = nil, mode: String? = nil, source: String? = nil, parameters: [ModelParameter]? = nil) {
        self.id = id
        self.workspaceId = workspaceId
        self.title = title
        self.status = status
        self.updatedAt = updatedAt
        self.model = model
        self.mode = mode
        self.source = source
        self.parameters = parameters
    }
}

public struct AgentEvent: Identifiable, Codable, Hashable, Sendable {
    public var id: String
    public var sessionId: String
    public var kind: String
    public var text: String
    public var at: Int64
    public init(id: String, sessionId: String, kind: String, text: String, at: Int64) {
        self.id = id
        self.sessionId = sessionId
        self.kind = kind
        self.text = text
        self.at = at
    }
}

public struct PromptAttachment: Hashable, Sendable {
    public var name: String
    public var mime: String
    public var data: Data
    public init(name: String, mime: String, data: Data) {
        self.name = name
        self.mime = mime
        self.data = data
    }
}

public struct ModelParameter: Identifiable, Codable, Hashable, Sendable {
    public var id: String
    public var name: String
    public var value: String
    public var options: [String]?
    public init(id: String, name: String, value: String, options: [String]? = nil) {
        self.id = id
        self.name = name
        self.value = value
        self.options = options
    }
}

public struct ModelChoice: Identifiable, Codable, Hashable, Sendable {
    public var id: String
    public var name: String
    public var parameters: [ModelParameter]?
    public init(id: String, name: String, parameters: [ModelParameter]? = nil) {
        self.id = id
        self.name = name
        self.parameters = parameters
    }
}

struct Inbound: Decodable {
    var type: String
    var cli: String?
    var cliDetail: String?
    var workspaces: [WorkspaceItem]?
    var sessions: [AgentSession]?
    var models: [ModelChoice]?
    var modes: [String]?
    var usage: UsageInfo?
    var node: Bool?
    var event: AgentEvent?
    var events: [AgentEvent]?
    var sessionId: String?
    var before: String?
    var hasMore: Bool?
    var ready: Bool?
    var ok: Bool?
    var detail: String?
    var url: String?
}

public struct BridgeState: Equatable, Sendable {
    public init() {}
    public var server = ""
    public var token = ""
    public var connected = false
    public var relayOnline = false
    public var nodeOnline: Bool?
    public var modes: [String] = ["agent", "plan", "ask"]
    public var status = "未连接"
    public var cli = "unknown"
    public var cliDetail = ""
    public var workspaces: [WorkspaceItem] = []
    public var sessions: [AgentSession] = []
    public var models: [ModelChoice] = []
    public var usage: UsageInfo?
    public var events: [String: [AgentEvent]] = [:]
    public var loadedSessions: Set<String> = []
    public var moreHistory: Set<String> = []
    public var lastResult = ""
    public var lastResultSession = ""
    public var pauseReconnect = false
    public var historyTick = 0
    public var loginURL = ""
}

public enum BridgeProtocol {
    public static func websocketURL(_ raw: String) -> URL? {
        var text = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if text.hasPrefix("http://") {
            text = "ws://" + text.dropFirst("http://".count)
        } else if text.hasPrefix("https://") {
            text = "wss://" + text.dropFirst("https://".count)
        }
        guard var parts = URLComponents(string: text) else { return nil }
        var items = parts.queryItems ?? []
        if !items.contains(where: { $0.name == "role" }) {
            items.append(URLQueryItem(name: "role", value: "phone"))
        }
        parts.queryItems = items
        return parts.url
    }

    public static func statusURL(_ raw: String) -> URL? {
        guard let ws = websocketURL(raw), var parts = URLComponents(url: ws, resolvingAgainstBaseURL: false) else {
            return nil
        }
        switch parts.scheme {
        case "ws": parts.scheme = "http"
        case "wss": parts.scheme = "https"
        default: break
        }
        parts.path = "/v1/status"
        parts.queryItems = nil
        return parts.url
    }

    public static func appURL(_ raw: String) -> URL? {
        guard let status = statusURL(raw), var parts = URLComponents(url: status, resolvingAgainstBaseURL: false) else {
            return nil
        }
        parts.path = "/v1/app"
        return parts.url
    }

    public static func versionLess(_ current: String, _ offered: String) -> Bool {
        let left = current.split(separator: ".").map { Int($0) ?? 0 }
        let right = offered.split(separator: ".").map { Int($0) ?? 0 }
        let count = max(left.count, right.count)
        if count == 0 { return false }
        for index in 0..<count {
            let lhs = index < left.count ? left[index] : 0
            let rhs = index < right.count ? right[index] : 0
            if lhs != rhs { return lhs < rhs }
        }
        return false
    }

    public static func sessions(in workspaceID: String, from sessions: [AgentSession]) -> [AgentSession] {
        sessions.filter { $0.workspaceId == workspaceID }.sorted { lhs, rhs in
            lhs.updatedAt > rhs.updatedAt
        }
    }

    public static func commandBody(workspaceID: String, sessionID: String?, prompt: String, mode: String, model: String, force: Bool, requestID: String, parameters: [[String: String]] = [], attachments: [PromptAttachment] = []) -> [String: Any] {
        var body: [String: Any] = [
            "type": "command",
            "command": sessionID == nil ? "create" : "append",
            "requestId": requestID,
            "prompt": prompt,
            "mode": mode,
            "model": model,
            "force": force,
        ]
        if !parameters.isEmpty {
            body["parameters"] = parameters
        }
        if !attachments.isEmpty {
            body["attachments"] = attachments.map { item in
                [
                    "name": item.name,
                    "mime": item.mime,
                    "data": item.data.base64EncodedString(),
                ]
            }
        }
        if let sessionID {
            body["sessionId"] = sessionID
        } else {
            body["workspaceId"] = workspaceID
        }
        return body
    }

    public static func apply(_ data: Data, to state: inout BridgeState) throws {
        let inbound = try JSONDecoder().decode(Inbound.self, from: data)
        state.relayOnline = true
        state.connected = true
        switch inbound.type {
        case "presence":
            state.nodeOnline = inbound.node
            state.status = presenceText(relay: true, node: inbound.node)
        case "snapshot":
            state.status = "已连接"
            if let value = inbound.cli { state.cli = value }
            if let value = inbound.cliDetail { state.cliDetail = value }
            state.workspaces = inbound.workspaces ?? []
            state.sessions = inbound.sessions ?? []
            state.models = inbound.models ?? []
            state.usage = inbound.usage
            if let modes = inbound.modes, !modes.isEmpty { state.modes = modes }
            if let node = inbound.node { state.nodeOnline = node }
        case "event":
            if let event = inbound.event {
                var list = state.events[event.sessionId] ?? []
                if let index = list.firstIndex(where: { $0.id == event.id }) {
                    list[index] = event
                    state.events[event.sessionId] = list
                } else if event.kind == "user", let index = list.lastIndex(where: { $0.id.hasPrefix("local-") && $0.text == event.text }) {
                    list[index] = event
                    state.events[event.sessionId] = list
                } else {
                    list.append(event)
                    state.events[event.sessionId] = list
                }
                if let index = state.sessions.firstIndex(where: { $0.id == event.sessionId }) {
                    state.sessions[index].updatedAt = event.at
                    if event.kind == "status", event.text.contains("结束") {
                        state.sessions[index].status = "idle"
                    } else if event.kind != "status" {
                        state.sessions[index].status = "running"
                    }
                }
            }
        case "history":
            if let id = inbound.sessionId {
                let incoming = inbound.events ?? []
                let incomingIDs = Set(incoming.map(\.id))
                var list = state.events[id] ?? []
                if let before = inbound.before, !before.isEmpty {
                    let have = Set(list.map(\.id))
                    list = incoming.filter { !have.contains($0.id) } + list
                } else if inbound.ready == true {
                    // A finished history page is the ordering source. Hook events
                    // use different ids and would otherwise be appended after the
                    // conclusion. Keep only a local prompt the page does not have yet.
                    let incomingText = Set(incoming.map { $0.kind + "\n" + $0.text })
                    let tail = list.filter { event in
                        event.id.hasPrefix("local-") && !incomingText.contains(event.kind + "\n" + event.text)
                    }
                    list = incoming + tail
                } else if list.isEmpty {
                    list = incoming
                } else if list.contains(where: { incomingIDs.contains($0.id) }) {
                    var older: [AgentEvent] = []
                    for event in list {
                        if incomingIDs.contains(event.id) { break }
                        older.append(event)
                    }
                    list = older + incoming
                } else {
                    list = incoming
                }
                state.events[id] = list
                state.historyTick += 1
                if inbound.ready == false && incoming.isEmpty {
                    state.loadedSessions.remove(id)
                } else {
                    state.loadedSessions.insert(id)
                }
                if inbound.ready == true {
                    if inbound.hasMore == true {
                        state.moreHistory.insert(id)
                    } else {
                        state.moreHistory.remove(id)
                    }
                } else if inbound.hasMore == true {
                    state.moreHistory.insert(id)
                }
            }
        case "login":
            state.loginURL = inbound.url ?? ""
        case "result":
            state.lastResult = inbound.detail ?? ((inbound.ok == true) ? "已发送" : "失败")
            state.lastResultSession = inbound.sessionId ?? ""
            state.status = state.lastResult
            state.pauseReconnect = state.lastResult.contains("授权") || state.lastResult.contains("重新登录") || state.lastResult.contains("这台手机")
        default:
            break
        }
    }

    public static func presenceText(relay: Bool, node: Bool?) -> String {
        if !relay { return "中继不在线" }
        if node == false { return "中继在线，终端不在线" }
        if node == true { return "中继在线，终端在线" }
        return "中继在线，正在确认终端"
    }
}

@MainActor
public final class BridgeClient {
    public private(set) var state: BridgeState
    public var onState: (@MainActor (BridgeState) -> Void)?

    private var task: URLSessionWebSocketTask?
    private var deviceID = ""
    private var authorizeDevice = false
    private var watchedID: String?
    private var readTask: Task<Void, Never>?
    private var retryTask: Task<Void, Never>?
    private var pingTask: Task<Void, Never>?
    private var stayConnected = false
    private var retryCount = 0
    private let session: URLSession

    public init(server: String = "", token: String = "", session: URLSession = .shared) {
        state = BridgeState()
        state.server = server
        state.token = token
        self.session = session
    }

    public func setServer(_ value: String) {
        state.server = value
        publish()
    }

    public func setToken(_ value: String) {
        state.token = value
        publish()
    }

    public func setDevice(_ id: String) {
        deviceID = id
    }

    public func sessions(in workspaceID: String) -> [AgentSession] {
        BridgeProtocol.sessions(in: workspaceID, from: state.sessions)
    }

    public func connect(login: Bool = false) {
        stayConnected = true
        retryCount = 0
        authorizeDevice = login
        state.pauseReconnect = false
        openSocket()
    }

    public func ensureConnected() {
        guard stayConnected, task == nil else { return }
        openSocket()
    }

    public func disconnect() {
        stayConnected = false
        retryTask?.cancel()
        closeSocket(status: "已断开")
    }

    private func openSocket() {
        let raw = state.server.trimmingCharacters(in: .whitespacesAndNewlines)
        let secret = state.token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let url = BridgeProtocol.websocketURL(raw), !secret.isEmpty else {
            state.status = "填写中继地址和令牌"
            publish()
            return
        }
        closeSocket(status: nil)
        state.server = raw
        state.token = secret
        var request = URLRequest(url: url)
        request.setValue("Bearer \(secret)", forHTTPHeaderField: "Authorization")
        if !deviceID.isEmpty {
            request.setValue(deviceID, forHTTPHeaderField: "X-Device-Id")
        }
        if authorizeDevice {
            request.setValue("1", forHTTPHeaderField: "X-Device-Login")
            authorizeDevice = false
        }
        let socket = session.webSocketTask(with: request)
        socket.maximumMessageSize = 32 * 1024 * 1024
        task = socket
        socket.resume()
        state.connected = false
        state.relayOnline = false
        state.nodeOnline = nil
        state.status = retryCount == 0 ? "正在连接中继" : "中继不在线，正在重连"
        publish()
        readTask = Task { [weak self] in
            await self?.read(socket)
        }
        pingTask = Task { [weak self] in
            await self?.ping(socket)
        }
        send(["type": "hello", "role": "phone"])
        sendWatch()
    }

    private func closeSocket(status: String?) {
        readTask?.cancel()
        pingTask?.cancel()
        task?.cancel(with: .goingAway, reason: nil)
        task = nil
        readTask = nil
        pingTask = nil
        state.connected = false
        if let status {
            state.status = status
            publish()
        }
    }

    private func scheduleReconnect() {
        guard stayConnected else { return }
        retryTask?.cancel()
        let delay = min(retryCount, 5)
        retryCount += 1
        retryTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: UInt64(max(1, delay)) * 1_000_000_000)
            guard let self, self.stayConnected else { return }
            self.openSocket()
        }
    }

    private func ping(_ socket: URLSessionWebSocketTask) async {
        while !Task.isCancelled {
            try? await Task.sleep(nanoseconds: 15_000_000_000)
            if Task.isCancelled { return }
            #if os(iOS) || os(macOS)
            socket.sendPing { _ in }
            #else
            _ = socket
            #endif
        }
    }

    public func refresh() {
        send(["type": "refresh"])
    }

    public func watch(_ id: String) {
        watchedID = id
        sendWatch()
    }

    public func loadOlder(_ id: String, before: String) {
        guard !id.isEmpty, !before.isEmpty else { return }
        send(["type": "watch", "sessionId": id, "before": before])
    }

    public func moreSessions(workspaceID: String, limit: Int) {
        guard !workspaceID.isEmpty, limit > 0 else { return }
        send(["type": "sessions", "workspaceId": workspaceID, "limit": limit])
    }

    private func sendWatch() {
        guard let watchedID, !watchedID.isEmpty else { return }
        send(["type": "watch", "sessionId": watchedID])
    }

    public func refreshModels() {
        send([
            "type": "command",
            "command": "refresh_models",
            "requestId": UUID().uuidString,
        ])
    }

    public func sendPrompt(workspaceID: String, sessionID: String?, prompt: String, mode: String, model: String, force: Bool, parameters: [[String: String]] = [], attachments: [PromptAttachment] = []) {
        let text = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty || !attachments.isEmpty else {
            state.lastResult = "请输入内容"
            state.lastResultSession = sessionID ?? ""
            publish()
            return
        }
        guard task != nil, state.connected else {
            state.lastResult = "还没有连上中继，这条消息没有发出"
            state.lastResultSession = sessionID ?? ""
            publish()
            return
        }
        if let sessionID, !sessionID.isEmpty {
            var shown = text
            if !attachments.isEmpty {
                let names = attachments.map(\.name).joined(separator: "、")
                shown = shown.isEmpty ? "附件：\(names)" : "\(shown)\n附件：\(names)"
            }
            let event = AgentEvent(id: "local-\(UUID().uuidString)", sessionId: sessionID, kind: "user", text: shown, at: Int64(Date().timeIntervalSince1970 * 1000))
            var list = state.events[sessionID] ?? []
            list.append(event)
            state.events[sessionID] = list
            if let index = state.sessions.firstIndex(where: { $0.id == sessionID }) {
                state.sessions[index].status = "running"
                state.sessions[index].updatedAt = event.at
            }
            publish()
        }
        send(BridgeProtocol.commandBody(workspaceID: workspaceID, sessionID: sessionID, prompt: text, mode: mode, model: model, force: force, requestID: UUID().uuidString, parameters: parameters, attachments: attachments), reportFailure: true)
    }

    public func apply(_ data: Data) throws {
        try BridgeProtocol.apply(data, to: &state)
        publish()
    }

    private func publish() {
        onState?(state)
    }

    private func send(_ body: [String: Any], reportFailure: Bool = false) {
        guard let task,
              let data = try? JSONSerialization.data(withJSONObject: body),
              let text = String(data: data, encoding: .utf8) else {
            if reportFailure {
                state.lastResult = "还没有连上中继，这条消息没有发出"
                publish()
            }
            return
        }
        task.send(.string(text)) { [weak self] error in
            guard reportFailure, let error else { return }
            Task { @MainActor in
                self?.state.lastResult = "消息没有发出：\(error.localizedDescription)"
                self?.publish()
            }
        }
    }

    private func read(_ socket: URLSessionWebSocketTask) async {
        while !Task.isCancelled {
            do {
                let message = try await socket.receive()
                let data: Data
                switch message {
                case .data(let value):
                    data = value
                case .string(let value):
                    data = Data(value.utf8)
                @unknown default:
                    continue
                }
                do {
                    try apply(data)
                } catch {
                    state.status = "有一条消息无法解析"
                    publish()
                }
            } catch {
                if Task.isCancelled { return }
                state.connected = false
                if state.pauseReconnect {
                    publish()
                    return
                }
                state.relayOnline = false
                state.nodeOnline = nil
                state.status = stayConnected ? "中继不在线，正在重连" : "中继不在线"
                publish()
                scheduleReconnect()
                return
            }
        }
    }
}
