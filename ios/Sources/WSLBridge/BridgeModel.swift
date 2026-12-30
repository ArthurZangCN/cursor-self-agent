import BridgeCore
import Foundation
import SwiftUI

struct RelayProfile: Identifiable, Codable, Hashable {
    var id: UUID
    var name: String
    var url: String
    var token: String
}

@MainActor
final class BridgeModel: ObservableObject {
    @Published var server: String
    @Published var token: String
    @Published var profileName = ""
    @Published private(set) var profiles: [RelayProfile] = []
    @Published var showConnect = false
    @Published private(set) var connected = false
    @Published private(set) var relayOnline = false
    @Published private(set) var nodeOnline: Bool?
    @Published private(set) var modes: [String] = ["agent", "plan", "ask"]
    @Published private(set) var savedStatus: [UUID: String] = [:]
    @Published private(set) var status = "未连接"
    @Published private(set) var cli = "unknown"
    @Published private(set) var cliDetail = ""
    @Published private(set) var workspaces: [WorkspaceItem] = []
    @Published private(set) var sessions: [AgentSession] = []
    @Published private(set) var models: [ModelChoice] = []
    @Published private(set) var usage: UsageInfo?
    @Published private(set) var hiddenWorkspaceIDs: Set<String> = []
    @Published private(set) var events: [String: [AgentEvent]] = [:]
    @Published private(set) var loadedSessions: Set<String> = []
    @Published private(set) var moreHistory: Set<String> = []
    @Published private(set) var historyTick = 0
    @Published private(set) var loginURL = ""
    @Published private(set) var lastResult = ""
    @Published private(set) var lastResultSession = ""
    @Published private(set) var updateNote = ""
    @Published private(set) var updateURL: URL?

    private let client: BridgeClient
    private var activeID: UUID?
    private let profilesKey = "relay-profiles"
    private let activeKey = "relay-active"
    private static weak var activeModel: BridgeModel?

    init() {
        let loaded = Self.loadProfiles()
        let active = UserDefaults.standard.string(forKey: "relay-active").flatMap(UUID.init(uuidString:))
        let profile = loaded.first { $0.id == active } ?? loaded.first
        let client = BridgeClient(server: profile?.url ?? "", token: profile?.token ?? "")
        self.client = client
        profiles = loaded
        server = profile?.url ?? ""
        token = profile?.token ?? ""
        profileName = profile?.name ?? ""
        activeID = profile?.id
        if let profile {
            restoreCache(profile.id)
        }
        hiddenWorkspaceIDs = Set(UserDefaults.standard.stringArray(forKey: "hidden-workspaces") ?? [])
        client.setDevice(DeviceIdentity.current())
        client.onState = { [weak self] state in
            self?.mirror(state)
        }
        if profile != nil {
            client.connect()
        }
        if profiles.contains(where: { !$0.token.isEmpty }) {
            persistProfiles()
        }
        Self.activeModel = self
    }

    static func backgroundRefresh() {
        activeModel?.ensureConnected()
        activeModel?.refresh()
        activeModel?.refreshSavedStatus()
    }

    func connect() {
        let raw = server.trimmingCharacters(in: .whitespacesAndNewlines)
        let secret = token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !raw.isEmpty, !secret.isEmpty else { return }
        var saved = profiles
        let name = profileName.trimmingCharacters(in: .whitespacesAndNewlines)
        if let index = saved.firstIndex(where: { $0.url == raw }) {
            saved[index].token = secret
            if !name.isEmpty { saved[index].name = name }
            activeID = saved[index].id
        } else if let id = activeID, let index = saved.firstIndex(where: { $0.id == id }), saved[index].url == raw {
            saved[index].token = secret
            if !name.isEmpty { saved[index].name = name }
        } else {
            let created = RelayProfile(id: UUID(), name: name.isEmpty ? raw : name, url: raw, token: secret)
            saved.append(created)
            activeID = created.id
        }
        profiles = saved
        persistProfiles()
        showConnect = false
        client.setServer(raw)
        client.setToken(secret)
        client.connect(login: true)
        checkUpdate()
    }

    func select(_ profile: RelayProfile) {
        activeID = profile.id
        server = profile.url
        token = profile.token
        profileName = profile.name
        UserDefaults.standard.set(profile.id.uuidString, forKey: activeKey)
        restoreCache(profile.id)
        client.setServer(profile.url)
        client.setToken(profile.token)
        client.connect(login: true)
        checkUpdate()
        showConnect = false
    }

    func delete(_ profile: RelayProfile) {
        profiles.removeAll { $0.id == profile.id }
        UserDefaults.standard.removeObject(forKey: cacheKey(profile.id))
        SecretStore.delete(account: profile.id.uuidString)
        persistProfiles()
        if activeID == profile.id {
            activeID = nil
            client.disconnect()
            workspaces = []
            sessions = []
            events = [:]
            loadedSessions = []
        }
    }

    func disconnect() { client.disconnect() }
    func refresh() { client.refresh() }
    func watch(_ id: String) { client.watch(id) }
    func loadOlder(_ id: String, before: String) { client.loadOlder(id, before: before) }
    func moreSessions(_ workspaceID: String, limit: Int) { client.moreSessions(workspaceID: workspaceID, limit: limit) }
    func hasMore(_ id: String) -> Bool { moreHistory.contains(id) }
    func historyLoaded(_ id: String) -> Bool { loadedSessions.contains(id) }
    func refreshModels() { client.refreshModels() }
    func ensureConnected() { client.ensureConnected() }

    func sessions(in workspaceID: String) -> [AgentSession] {
        client.sessions(in: workspaceID)
    }

    var visibleWorkspaces: [WorkspaceItem] {
        workspaces.filter { !hiddenWorkspaceIDs.contains($0.id) }
    }

    var hiddenWorkspaces: [WorkspaceItem] {
        workspaces.filter { hiddenWorkspaceIDs.contains($0.id) }
    }

    func hideWorkspace(_ id: String) {
        hiddenWorkspaceIDs = hiddenWorkspaceIDs.union([id])
        persistHiddenWorkspaces()
    }

    func showWorkspace(_ id: String) {
        hiddenWorkspaceIDs = hiddenWorkspaceIDs.subtracting([id])
        persistHiddenWorkspaces()
    }

    func showAllWorkspaces() {
        hiddenWorkspaceIDs = []
        persistHiddenWorkspaces()
    }

    private func persistHiddenWorkspaces() {
        UserDefaults.standard.set(Array(hiddenWorkspaceIDs).sorted(), forKey: "hidden-workspaces")
    }

    func sendPrompt(workspaceID: String, sessionID: String?, prompt: String, mode: String, model: String, force: Bool, parameters: [[String: String]] = [], attachments: [PromptAttachment] = []) {
        if let note = unsupported(mode) {
            lastResult = note
            lastResultSession = sessionID ?? ""
            return
        }
        client.sendPrompt(workspaceID: workspaceID, sessionID: sessionID, prompt: prompt, mode: mode, model: model, force: force, parameters: parameters, attachments: attachments)
    }

    func showsLastResult(on sessionID: String) -> Bool {
        if lastResult.isEmpty || lastResult == "模型列表已更新" {
            return false
        }
        return lastResultSession.isEmpty || lastResultSession == sessionID
    }

    func unsupported(_ mode: String) -> String? {
        if mode.isEmpty || mode == "agent" || modes.contains(mode) { return nil }
        let names = modes.map(Self.modeTitle).joined(separator: "、")
        return "这台终端上的 cursor-agent 还不能切换到 \(Self.modeTitle(mode))。当前可选的是 \(names)。"
    }

    static func modeTitle(_ mode: String) -> String {
        switch mode {
        case "agent": return "Agent"
        case "plan": return "Plan"
        case "debug": return "Debug"
        case "ask": return "Ask"
        default: return mode
        }
    }

    var liveStatus: String {
        BridgeProtocol.presenceText(relay: relayOnline, node: nodeOnline)
    }

    func checkUpdate() {
        guard let url = BridgeProtocol.appURL(server) else { return }
        let mine = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"
        Task {
            var request = URLRequest(url: url)
            request.timeoutInterval = 8
            do {
                let (data, response) = try await URLSession.shared.data(for: request)
                guard let http = response as? HTTPURLResponse, http.statusCode == 200 else { return }
                let info = try JSONDecoder().decode(AppNotice.self, from: data)
                guard BridgeProtocol.versionLess(mine, info.version), let page = URL(string: info.url), !info.url.isEmpty else {
                    self.updateNote = ""
                    self.updateURL = nil
                    return
                }
                self.updateNote = (info.note?.isEmpty == false) ? info.note! : "有新版本 \(info.version)"
                self.updateURL = page
            } catch {
                return
            }
        }
    }

    func refreshSavedStatus() {
        for profile in profiles {
            let id = profile.id
            let url = profile.url
            let secret = profile.token
            Task {
                let text = await Self.probe(url: url, token: secret)
                self.savedStatus[id] = text
            }
        }
    }

    private static func probe(url: String, token: String) async -> String {
        guard let status = BridgeProtocol.statusURL(url) else { return "中继不在线" }
        if token.isEmpty { return "需要填写口令" }
        var request = URLRequest(url: status)
        request.timeoutInterval = 8
        request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        do {
            let (data, response) = try await URLSession.shared.data(for: request)
            if let http = response as? HTTPURLResponse, http.statusCode == 401 {
                return "口令不正确"
            }
            let body = try JSONDecoder().decode(StatusBody.self, from: data)
            return BridgeProtocol.presenceText(relay: body.relay ?? true, node: body.node)
        } catch {
            return "中继不在线"
        }
    }

    private func mirror(_ state: BridgeState) {
        connected = state.connected
        relayOnline = state.relayOnline
        nodeOnline = state.nodeOnline
        if !state.modes.isEmpty { modes = state.modes }
        status = state.status
        cli = state.cli
        cliDetail = state.cliDetail
        if !state.workspaces.isEmpty || state.connected {
            workspaces = state.workspaces
            sessions = state.sessions
            models = state.models
            usage = state.usage
            events = state.events
            loadedSessions = state.loadedSessions
            moreHistory = state.moreHistory
            historyTick = state.historyTick
            loginURL = state.loginURL
        }
        lastResult = state.lastResult
        lastResultSession = state.lastResultSession
        if let activeID, state.connected {
            saveCache(activeID, state)
        }
    }

    private func persistProfiles() {
        let stored = profiles.map { profile -> RelayProfile in
            if !profile.token.isEmpty {
                SecretStore.save(account: profile.id.uuidString, value: profile.token)
            }
            var copy = profile
            copy.token = ""
            return copy
        }
        if let data = try? JSONEncoder().encode(stored) {
            UserDefaults.standard.set(data, forKey: profilesKey)
        }
        if let activeID {
            UserDefaults.standard.set(activeID.uuidString, forKey: activeKey)
        }
    }

    private static func loadProfiles() -> [RelayProfile] {
        guard let data = UserDefaults.standard.data(forKey: "relay-profiles"),
              let decoded = try? JSONDecoder().decode([RelayProfile].self, from: data) else {
            return []
        }
        return decoded.map { profile in
            var copy = profile
            if copy.token.isEmpty {
                copy.token = SecretStore.load(account: copy.id.uuidString) ?? ""
            }
            return copy
        }
    }

    private struct StatusBody: Decodable {
        var relay: Bool?
        var node: Bool?
    }

    private struct AppNotice: Decodable {
        var version: String
        var note: String?
        var url: String
    }

    private func cacheKey(_ id: UUID) -> String { "relay-cache-" + id.uuidString }

    private struct Cache: Codable {
        var workspaces: [WorkspaceItem]
        var sessions: [AgentSession]
    }

    private func saveCache(_ id: UUID, _ state: BridgeState) {
        let cache = Cache(workspaces: state.workspaces, sessions: state.sessions)
        if let data = try? JSONEncoder().encode(cache) {
            UserDefaults.standard.set(data, forKey: cacheKey(id))
        }
    }

    private func restoreCache(_ id: UUID) {
        guard let data = UserDefaults.standard.data(forKey: cacheKey(id)),
              let cache = try? JSONDecoder().decode(Cache.self, from: data) else { return }
        workspaces = cache.workspaces
        sessions = cache.sessions
    }
}

enum DeviceIdentity {
    @MainActor
    static func current() -> String {
        if let saved = SecretStore.load(account: "device-id"), !saved.isEmpty {
            return saved
        }
        let id = UIDevice.current.identifierForVendor?.uuidString ?? UUID().uuidString
        SecretStore.save(account: "device-id", value: id)
        return id
    }
}
