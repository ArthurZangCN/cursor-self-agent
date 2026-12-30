import BridgeCore
import PhotosUI
import SwiftUI
import UIKit
import UniformTypeIdentifiers

struct RootView: View {
    @EnvironmentObject private var model: BridgeModel
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        NavigationStack {
            Group {
                if model.showConnect || model.profiles.isEmpty {
                    ConnectView()
                } else {
                    WorkspaceList()
                }
            }
        }
        .themedScreen()
        .overlay(alignment: .bottomTrailing) {
            if !(model.showConnect || model.profiles.isEmpty) {
                PresenceBadge()
                    .padding(.trailing, 12)
                    .padding(.bottom, 10)
            }
        }
        .onChange(of: scenePhase) { _, phase in
            switch phase {
            case .active:
                ConnectionKeepAlive.endBackgroundWindow()
                model.ensureConnected()
                model.refresh()
                model.refreshSavedStatus()
            case .background:
                ConnectionKeepAlive.beginBackgroundWindow()
                model.refresh()
                ConnectionKeepAlive.scheduleRefresh()
                Task { @MainActor in
                    try? await Task.sleep(nanoseconds: 2_000_000_000)
                    ConnectionKeepAlive.endBackgroundWindow()
                }
            default:
                break
            }
        }
    }
}

struct ConnectView: View {
    @EnvironmentObject private var model: BridgeModel

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                VStack(alignment: .leading, spacing: 4) {
                    Text("Cursor 会话")
                        .font(Theme.screen)
                        .foregroundStyle(Theme.text)
                    Text("连上自己的中继后，就能在手机里打开并继续电脑上的会话。")
                        .font(Theme.meta)
                        .foregroundStyle(Theme.muted)
                }
                VStack(alignment: .leading, spacing: 8) {
                    field("名称，可空", text: $model.profileName)
                    field("ws://relay.example:8080/v1/ws", text: $model.server)
                    SecureField("中继口令", text: $model.token)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .font(Theme.body)
                        .padding(10)
                        .background(Theme.raised, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                        .foregroundStyle(Theme.text)
                    Button {
                        model.connect()
                    } label: {
                        Text("保存并连接")
                            .font(Theme.row)
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 10)
                    }
                    .buttonStyle(.borderedProminent)
                    .disabled(model.server.trimmingCharacters(in: .whitespaces).isEmpty || model.token.trimmingCharacters(in: .whitespaces).isEmpty)
                    Text(model.relayOnline ? model.liveStatus : model.status)
                        .font(Theme.meta)
                        .foregroundStyle(Theme.muted)
                }
                .padding(12)
                .background(Theme.panel, in: RoundedRectangle(cornerRadius: 14, style: .continuous))

                if !model.profiles.isEmpty {
                    VStack(alignment: .leading, spacing: 8) {
                        Text("已保存")
                            .font(Theme.row)
                            .foregroundStyle(Theme.text)
                        ForEach(model.profiles) { profile in
                            Button {
                                model.select(profile)
                            } label: {
                                HStack {
                                    VStack(alignment: .leading, spacing: 3) {
                                        Text(profile.name)
                                            .font(Theme.body)
                                            .foregroundStyle(Theme.text)
                                        Text(profile.url).font(Theme.tiny).foregroundStyle(Theme.muted).lineLimit(1)
                                        Text(model.savedStatus[profile.id] ?? "正在检查")
                                            .font(Theme.tiny)
                                            .foregroundStyle(Theme.faint)
                                    }
                                    Spacer()
                                    Image(systemName: "chevron.right")
                                        .font(Theme.tiny)
                                        .foregroundStyle(Theme.faint)
                                }
                                .padding(10)
                                .background(Theme.raised, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                            }
                            .contextMenu {
                                Button("删除", role: .destructive) { model.delete(profile) }
                            }
                        }
                    }
                    .padding(12)
                    .background(Theme.panel, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                }

                Text("口令是你自己中继的登录口令，不是 Cursor 账号。没有 TLS 就用 ws://，公网请用 wss://。")
                    .font(Theme.tiny)
                    .foregroundStyle(Theme.faint)
            }
            .padding(16)
        }
        .navigationTitle("连接")
        .navigationBarTitleDisplayMode(.inline)
        .onAppear { model.refreshSavedStatus() }
    }

    private func field(_ placeholder: String, text: Binding<String>) -> some View {
        TextField(placeholder, text: text)
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()
            .font(Theme.body)
            .padding(10)
            .background(Theme.raised, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            .foregroundStyle(Theme.text)
    }
}

struct WorkspaceList: View {
    @EnvironmentObject private var model: BridgeModel
    @State private var showHidden = false
    @State private var detailWorkspace: WorkspaceItem?

    var body: some View {
        List {
                if let usage = model.usage {
                    UsageCard(usage: usage)
                        .listRowInsets(EdgeInsets(top: 4, leading: 12, bottom: 4, trailing: 12))
                        .listRowBackground(Color.clear)
                        .listRowSeparator(.hidden)
                }
                if model.visibleWorkspaces.isEmpty {
                    VStack(spacing: 6) {
                        Text(model.connected ? (model.hiddenWorkspaces.isEmpty ? "还没有看到工作区" : "工作区都已隐藏") : "正在连接")
                            .font(Theme.row)
                            .foregroundStyle(Theme.text)
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.top, model.usage == nil ? 72 : 24)
                    .listRowBackground(Color.clear)
                    .listRowSeparator(.hidden)
                }
                ForEach(model.visibleWorkspaces) { workspace in
                    NavigationLink {
                        SessionList(workspace: workspace)
                    } label: {
                        WorkspaceRow(workspace: workspace, count: workspace.sessionCount ?? model.sessions(in: workspace.id).count)
                    }
                    .listRowInsets(EdgeInsets(top: 4, leading: 12, bottom: 4, trailing: 12))
                    .listRowBackground(Color.clear)
                    .listRowSeparator(.hidden)
                    .contextMenu {
                        Button("详情") { detailWorkspace = workspace }
                        Button("隐藏工作区") { model.hideWorkspace(workspace.id) }
                    }
                    .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                        Button("隐藏") { model.hideWorkspace(workspace.id) }
                            .tint(Theme.warn)
                        Button("详情") { detailWorkspace = workspace }
                            .tint(Theme.accent)
                    }
                }
                if !model.hiddenWorkspaces.isEmpty {
                    HStack {
                        Button {
                            showHidden.toggle()
                        } label: {
                            HStack {
                                Text(showHidden ? "收起已隐藏" : "已隐藏 \(model.hiddenWorkspaces.count) 个工作区")
                                    .font(Theme.meta)
                                    .foregroundStyle(Theme.muted)
                                Spacer()
                                Image(systemName: showHidden ? "chevron.up" : "chevron.down")
                                    .font(Theme.tiny)
                                    .foregroundStyle(Theme.faint)
                            }
                        }
                        if showHidden {
                            Button("全部显示") { model.showAllWorkspaces() }
                                .font(Theme.tiny.weight(.semibold))
                                .foregroundStyle(Theme.accent)
                        }
                    }
                    .padding(.horizontal, 4)
                    .padding(.top, 6)
                    .listRowBackground(Color.clear)
                    .listRowSeparator(.hidden)
                    if showHidden {
                        ForEach(model.hiddenWorkspaces) { workspace in
                            Button {
                                model.showWorkspace(workspace.id)
                            } label: {
                                HStack(spacing: 10) {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(workspace.name)
                                            .font(Theme.row)
                                            .foregroundStyle(Theme.text)
                                        Text(workspaceSubtitle(workspace))
                                            .font(Theme.tiny)
                                            .foregroundStyle(Theme.muted)
                                            .lineLimit(1)
                                    }
                                    Spacer()
                                    Text("显示")
                                        .font(Theme.tiny.weight(.semibold))
                                        .foregroundStyle(Theme.accent)
                                }
                                .padding(.horizontal, 12)
                                .padding(.vertical, 10)
                                .background(Theme.panel, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                            }
                            .buttonStyle(.plain)
                            .listRowInsets(EdgeInsets(top: 4, leading: 12, bottom: 4, trailing: 12))
                            .listRowBackground(Color.clear)
                            .listRowSeparator(.hidden)
                        }
                    }
                }
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .navigationTitle("工作区")
        .navigationDestination(item: $detailWorkspace) { workspace in
            WorkspaceDetail(workspace: workspace)
        }
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                Button("连接") { model.showConnect = true }
            }
            ToolbarItemGroup(placement: .topBarTrailing) {
                Button("刷新") { model.refresh() }
                if let updateURL = model.updateURL {
                    Button("升级") { UIApplication.shared.open(updateURL) }
                }
            }
        }
        .onAppear { model.checkUpdate() }
    }
}

struct WorkspaceDetail: View {
    @EnvironmentObject private var model: BridgeModel
    let workspace: WorkspaceItem

    var body: some View {
        let current = model.workspaces.first { $0.id == workspace.id } ?? workspace
        ScrollView {
            VStack(alignment: .leading, spacing: 10) {
                HStack(spacing: 6) {
                    Text(current.name)
                        .font(Theme.screen)
                        .foregroundStyle(Theme.text)
                    StatusChip(text: hostLabel(current), tone: current.host == "windows" ? Theme.warn : Theme.accent)
                }
                Text(current.path.isEmpty ? current.id : current.path)
                    .font(Theme.tiny)
                    .foregroundStyle(Theme.muted)
                Text("代码目录")
                    .font(Theme.row)
                    .foregroundStyle(Theme.text)
                    .padding(.top, 6)
                let folders = current.folders ?? []
                if folders.isEmpty {
                    Text("还没有解析到代码目录")
                        .font(Theme.meta)
                        .foregroundStyle(Theme.muted)
                }
                ForEach(folders, id: \.path) { folder in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(folder.name)
                            .font(Theme.row)
                            .foregroundStyle(Theme.text)
                        Text(folder.path)
                            .font(Theme.tiny)
                            .foregroundStyle(Theme.muted)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(12)
                    .background(Theme.panel, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                }
            }
            .padding(12)
        }
        .navigationTitle("详情")
        .navigationBarTitleDisplayMode(.inline)
    }
}

struct SessionList: View {
    @EnvironmentObject private var model: BridgeModel
    let workspace: WorkspaceItem
    @State private var compose = false
    @State private var openSession: String?

    var body: some View {
        let current = model.workspaces.first { $0.id == workspace.id } ?? workspace
        let rows = model.sessions(in: workspace.id)
        let total = current.sessionCount ?? rows.count
        ScrollView {
            VStack(spacing: 8) {
                if rows.isEmpty {
                    Text("这个工作区还没有会话")
                        .font(Theme.meta)
                        .foregroundStyle(Theme.muted)
                        .padding(.top, 56)
                }
                ForEach(rows) { session in
                    Button {
                        openSession = session.id
                    } label: {
                        VStack(alignment: .leading, spacing: 5) {
                            HStack(alignment: .top, spacing: 8) {
                                Text(sessionTopic(session.title, id: session.id))
                                    .font(Theme.row)
                                    .foregroundStyle(Theme.text)
                                    .lineLimit(2)
                                    .multilineTextAlignment(.leading)
                                Spacer(minLength: 8)
                                StatusChip(text: statusTitle(session.status), tone: statusTone(session.status))
                            }
                            HStack {
                                Text([session.mode, session.model].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · "))
                                    .font(Theme.tiny)
                                    .foregroundStyle(Theme.muted)
                                    .lineLimit(1)
                                Spacer()
                                TimelineView(.periodic(from: .now, by: 30)) { _ in
                                    Text(sessionAge(session.updatedAt))
                                        .font(Theme.tiny)
                                        .foregroundStyle(Theme.faint)
                                }
                            }
                        }
                        .padding(.horizontal, 12)
                        .padding(.vertical, 10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(Theme.panel, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                    }
                    .buttonStyle(.plain)
                }
                if rows.count < total {
                    Button("更多") {
                        model.moreSessions(workspace.id, limit: rows.count + 10)
                    }
                    .font(Theme.meta)
                    .foregroundStyle(Theme.accent)
                    .padding(.vertical, 6)
                }
            }
            .padding(12)
        }
        .navigationTitle(workspace.name)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button("刷新") { model.refresh() }
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button("新建") { compose = true }
            }
        }
        .sheet(isPresented: $compose) {
            ComposeSheet(workspaceID: workspace.id, sessionID: nil)
        }
        .navigationDestination(item: $openSession) { sessionID in
            SessionDetail(sessionID: sessionID, workspaceID: workspace.id)
        }
        .onAppear { model.refresh() }
    }

    private func statusTitle(_ status: String) -> String {
        switch status {
        case "running": return "处理中"
        case "error": return "失败"
        default: return "空闲"
        }
    }

    private func statusTone(_ status: String) -> Color {
        switch status {
        case "running": return Theme.ok
        case "error": return Theme.danger
        default: return Theme.muted
        }
    }

    private func sessionAge(_ ms: Int64) -> String {
        let date = Date(timeIntervalSince1970: TimeInterval(ms) / 1000)
        let delta = max(0, Date().timeIntervalSince(date))
        if delta < 60 { return "刚刚" }
        if delta < 3600 { return "\(Int(delta / 60))分钟前" }
        if delta < 86400 { return "\(Int(delta / 3600))小时前" }
        if delta < 86400 * 7 { return "\(Int(delta / 86400))天前" }
        let fmt = DateFormatter()
        fmt.locale = Locale(identifier: "zh_CN")
        fmt.dateFormat = "M/d"
        return fmt.string(from: date)
    }
}

struct SessionDetail: View {
    @EnvironmentObject private var model: BridgeModel
    let sessionID: String
    let workspaceID: String
    @State private var draft = ""
    @State private var mode = "agent"
    @State private var modelID = ""
    @State private var parameterValues: [String: String] = [:]
    @State private var force = false
    @State private var stickToBottom = true
    @State private var landed = false
    @State private var loadingOlder = false
    @State private var holdID: String?
    @State private var viewportHeight: CGFloat = 0
    @State private var contentHeight: CGFloat = 0
    @State private var attachments: [DraftAttachment] = []
    @State private var photoItems: [PhotosPickerItem] = []
    @State private var showFiles = false
    @FocusState private var inputFocused: Bool

    var body: some View {
        let lines = model.events[sessionID] ?? []
        let blocks = transcriptBlocks(lines)
        let session = model.sessions.first { $0.id == sessionID }
        let running = session?.status == "running"
        let title = sessionTopic(session?.title ?? "", id: sessionID)
        VStack(spacing: 0) {
            if model.hasMore(sessionID) {
                Button(loadingOlder ? "正在读取更早的内容" : "更早") {
                    loadOlder(lines)
                }
                .font(Theme.tiny.weight(.medium))
                .foregroundStyle(Theme.accent)
                .disabled(loadingOlder || lines.first == nil)
                .padding(.vertical, 6)
            }
            ScrollViewReader { proxy in
                ScrollView {
                    if lines.isEmpty {
                        Text(emptyTitle)
                            .font(Theme.meta)
                            .foregroundStyle(Theme.muted)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(12)
                    }
                    VStack(alignment: .leading, spacing: 8) {
                        Color.clear.frame(height: 1).id("top")
                        ForEach(blocks) { block in
                            TranscriptBlockView(block: block)
                                .id(block.id)
                        }
                        Color.clear.frame(height: 1).id("bottom")
                    }
                    .padding(12)
                    .background(
                        GeometryReader { geo in
                            Color.clear.preference(key: TranscriptHeightKey.self, value: geo.size.height)
                        }
                    )
                }
                .background(
                    GeometryReader { geo in
                        Color.clear.preference(key: TranscriptViewportKey.self, value: geo.size.height)
                    }
                )
                .onPreferenceChange(TranscriptHeightKey.self) { contentHeight = $0 }
                .onPreferenceChange(TranscriptViewportKey.self) { viewportHeight = $0 }
                .defaultScrollAnchor(.top)
                .scrollDismissesKeyboard(.interactively)
                .onAppear {
                    if let saved = session?.model, !saved.isEmpty {
                        modelID = saved
                    } else {
                        modelID = ""
                    }
                    parameterValues = [:]
                    if let saved = session?.parameters {
                        for param in saved where !param.id.isEmpty && !param.value.isEmpty {
                            parameterValues[param.id] = param.value
                        }
                    }
                    model.watch(sessionID)
                    model.refreshModels()
                    scrollToBottom(proxy, animated: false)
                    inputFocused = true
                }
                .task(id: sessionID) {
                    var tries = 0
                    while !Task.isCancelled && tries < 15 {
                        if !(model.events[sessionID] ?? []).isEmpty || model.historyLoaded(sessionID) {
                            scrollToBottom(proxy, animated: false)
                            landed = true
                            return
                        }
                        model.watch(sessionID)
                        tries += 1
                        try? await Task.sleep(nanoseconds: 2_000_000_000)
                    }
                }
                .onChange(of: contentHeight) { _, _ in
                    if stickToBottom {
                        scrollToBottom(proxy, animated: false)
                    }
                }
                .onChange(of: model.connected) { _, isUp in
                    if isUp {
                        model.watch(sessionID)
                    }
                }
                .onChange(of: lines.last?.id) { _, _ in
                    if stickToBottom {
                        scrollToBottom(proxy, animated: false)
                        landed = true
                    }
                }
                .onChange(of: lines.last?.text) { _, _ in
                    if stickToBottom {
                        scrollToBottom(proxy, animated: false)
                    }
                }
                .onChange(of: model.historyTick) { _, _ in
                    loadingOlder = false
                    if stickToBottom {
                        scrollToBottom(proxy, animated: false)
                        landed = true
                    } else if let holdID {
                        proxy.scrollTo(holdID, anchor: .top)
                        self.holdID = nil
                    }
                }
                .simultaneousGesture(
                    DragGesture(minimumDistance: 12).onChanged { value in
                        if landed && value.translation.height > 24 {
                            stickToBottom = false
                        }
                    }
                )
                .overlay(alignment: .bottomTrailing) {
                    if !stickToBottom {
                        Button("底部") {
                            stickToBottom = true
                            scrollToBottom(proxy, animated: true)
                        }
                        .font(Theme.meta)
                        .buttonStyle(.borderedProminent)
                        .padding(10)
                    }
                }
                .safeAreaInset(edge: .bottom) {
                    composer(running: running, proxy: proxy)
                }
            }
        }
        .background(Theme.bg)
        .navigationTitle(title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button("刷新") {
                    model.refresh()
                    model.watch(sessionID)
                }
            }
        }
    }

    private func composer(running: Bool, proxy: ScrollViewProxy) -> some View {
        VStack(spacing: 6) {
            if model.showsLastResult(on: sessionID) {
                Text(model.lastResult)
                    .font(Theme.tiny)
                    .foregroundStyle(Theme.muted)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            AttachmentStrip(items: $attachments)
            HStack(alignment: .bottom, spacing: 8) {
                PhotosPicker(selection: $photoItems, maxSelectionCount: AttachPick.maxCount, matching: .images) {
                    Image(systemName: "photo")
                        .font(.system(size: 18))
                        .foregroundStyle(Theme.accent)
                        .frame(width: 28, height: 28)
                }
                .accessibilityLabel("照片")
                Button {
                    showFiles = true
                } label: {
                    Image(systemName: "paperclip")
                        .font(.system(size: 18))
                        .foregroundStyle(Theme.accent)
                        .frame(width: 28, height: 28)
                }
                .accessibilityLabel("文件")
                TextField(running ? "引导当前这轮" : "在这个会话里继续", text: $draft, axis: .vertical)
                    .font(Theme.body)
                    .lineLimit(1...5)
                    .focused($inputFocused)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 8)
                    .background(Theme.raised, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                    .foregroundStyle(Theme.text)
                Button {
                    send(proxy)
                } label: {
                    Image(systemName: "arrow.up.circle.fill")
                        .font(.system(size: 26))
                        .foregroundStyle(canSend ? Theme.accent : Theme.faint)
                }
                .disabled(!canSend)
                .accessibilityLabel(running ? "引导" : "发送")
            }
            .onChange(of: photoItems) { _, items in
                Task { await addPhotos(items) }
            }
            .fileImporter(isPresented: $showFiles, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
                if case .success(let urls) = result {
                    addFiles(urls)
                }
            }
            ComposerBar(mode: $mode, modelID: $modelID, parameterValues: $parameterValues)
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .background(Theme.panel.opacity(0.98))
        .overlay(alignment: .top) { Theme.line.frame(height: 1) }
    }

    private var emptyTitle: String {
        if model.historyLoaded(sessionID) {
            return "这份会话没有可读内容"
        }
        return model.connected ? "正在读取会话内容" : "正在连接"
    }

    private func loadOlder(_ lines: [AgentEvent]) {
        guard !loadingOlder, let first = lines.first?.id else { return }
        loadingOlder = true
        stickToBottom = false
        holdID = first
        model.loadOlder(sessionID, before: first)
    }

    private var canSend: Bool {
        !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !attachments.isEmpty
    }

    private func addPhotos(_ items: [PhotosPickerItem]) async {
        var next = attachments
        for item in items {
            guard next.count < AttachPick.maxCount else { break }
            guard let data = try? await item.loadTransferable(type: Data.self),
                  let photo = AttachPick.compressPhoto(data, name: "photo.jpg") else { continue }
            if AttachPick.totalBytes(next) + photo.data.count > AttachPick.maxTotal { break }
            next.append(photo)
        }
        attachments = next
        photoItems = []
    }

    private func addFiles(_ urls: [URL]) {
        var next = attachments
        for url in urls {
            guard next.count < AttachPick.maxCount else { break }
            guard let file = AttachPick.loadFile(url) else { continue }
            if AttachPick.totalBytes(next) + file.data.count > AttachPick.maxTotal { break }
            next.append(file)
        }
        attachments = next
    }

    private func send(_ proxy: ScrollViewProxy) {
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard canSend else { return }
        model.sendPrompt(
            workspaceID: workspaceID,
            sessionID: sessionID,
            prompt: text,
            mode: mode,
            model: modelID,
            force: force,
            parameters: parameterPayload(modelID: modelID, values: parameterValues, models: model.models),
            attachments: AttachPick.payload(attachments)
        )
        draft = ""
        attachments = []
        stickToBottom = true
        scrollToBottom(proxy, animated: true)
        inputFocused = true
    }

    private func scrollToBottom(_ proxy: ScrollViewProxy, animated: Bool) {
        // A short page pinned to the bottom leaves a blank band above the
        // latest question. Keep that page at the top until it fills the screen.
        if contentHeight > 0 && viewportHeight > 0 && contentHeight <= viewportHeight + 1 {
            DispatchQueue.main.async {
                proxy.scrollTo("top", anchor: .top)
            }
            return
        }
        DispatchQueue.main.async {
            if animated {
                withAnimation { proxy.scrollTo("bottom", anchor: .bottom) }
            } else {
                proxy.scrollTo("bottom", anchor: .bottom)
            }
        }
        if !animated {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.2) {
                proxy.scrollTo("bottom", anchor: .bottom)
            }
        }
    }
}

private struct TranscriptHeightKey: PreferenceKey {
    static let defaultValue: CGFloat = 0
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) {
        value = max(value, nextValue())
    }
}

private struct TranscriptViewportKey: PreferenceKey {
    static let defaultValue: CGFloat = 0
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) {
        value = max(value, nextValue())
    }
}

struct ComposeSheet: View {
    @EnvironmentObject private var model: BridgeModel
    @Environment(\.dismiss) private var dismiss
    let workspaceID: String
    let sessionID: String?

    @State private var prompt = ""
    @State private var mode = "agent"
    @State private var modelID = ""
    @State private var parameterValues: [String: String] = [:]
    @State private var force = false
    @State private var attachments: [DraftAttachment] = []
    @State private var photoItems: [PhotosPickerItem] = []
    @State private var showFiles = false

    var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: 12) {
                TextEditor(text: $prompt)
                    .font(Theme.body)
                    .scrollContentBackground(.hidden)
                    .padding(8)
                    .frame(minHeight: 120)
                    .background(Theme.raised, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                    .foregroundStyle(Theme.text)
                AttachmentStrip(items: $attachments)
                HStack(spacing: 12) {
                    PhotosPicker(selection: $photoItems, maxSelectionCount: AttachPick.maxCount, matching: .images) {
                        Label("照片", systemImage: "photo")
                    }
                    Button {
                        showFiles = true
                    } label: {
                        Label("文件", systemImage: "paperclip")
                    }
                }
                .font(Theme.meta)
                .foregroundStyle(Theme.accent)
                ComposerBar(mode: $mode, modelID: $modelID, parameterValues: $parameterValues)
                Toggle("自动批准命令", isOn: $force)
                    .font(Theme.body)
                    .foregroundStyle(Theme.text)
                Text("新会话会在这台电脑上创建。空闲会话里直接输入，就会在原会话继续执行。")
                    .font(Theme.meta)
                    .foregroundStyle(Theme.muted)
                Spacer()
            }
            .padding(12)
            .background(Theme.bg)
            .navigationTitle(sessionID == nil ? "新建会话" : "追加")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("发送") { submit() }
                        .disabled(prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && attachments.isEmpty)
                }
            }
            .onAppear { model.refreshModels() }
            .onChange(of: photoItems) { _, items in
                Task { await addPhotos(items) }
            }
            .fileImporter(isPresented: $showFiles, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
                if case .success(let urls) = result {
                    addFiles(urls)
                }
            }
        }
        .preferredColorScheme(.dark)
    }

    private func addPhotos(_ items: [PhotosPickerItem]) async {
        var next = attachments
        for item in items {
            guard next.count < AttachPick.maxCount else { break }
            guard let data = try? await item.loadTransferable(type: Data.self),
                  let photo = AttachPick.compressPhoto(data, name: "photo.jpg") else { continue }
            if AttachPick.totalBytes(next) + photo.data.count > AttachPick.maxTotal { break }
            next.append(photo)
        }
        attachments = next
        photoItems = []
    }

    private func addFiles(_ urls: [URL]) {
        var next = attachments
        for url in urls {
            guard next.count < AttachPick.maxCount else { break }
            guard let file = AttachPick.loadFile(url) else { continue }
            if AttachPick.totalBytes(next) + file.data.count > AttachPick.maxTotal { break }
            next.append(file)
        }
        attachments = next
    }

    private func submit() {
        model.sendPrompt(
            workspaceID: workspaceID,
            sessionID: sessionID,
            prompt: prompt.trimmingCharacters(in: .whitespacesAndNewlines),
            mode: mode,
            model: modelID,
            force: force,
            parameters: parameterPayload(modelID: modelID, values: parameterValues, models: model.models),
            attachments: AttachPick.payload(attachments)
        )
        dismiss()
    }
}

private struct ComposerBar: View {
    @EnvironmentObject private var model: BridgeModel
    @Binding var mode: String
    @Binding var modelID: String
    @Binding var parameterValues: [String: String]

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 6) {
                Menu {
                    modeButton("agent")
                    modeButton("plan")
                    modeButton("debug")
                    modeButton("ask")
                } label: {
                    PillLabel(title: BridgeModel.modeTitle(mode))
                }
                Menu {
                    Button("当前默认") { selectModel("") }
                    ForEach(model.models) { item in
                        Button(item.name) { selectModel(item.id) }
                    }
                } label: {
                    PillLabel(title: modelTitle)
                }
            }
            if !parameters.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach(selectedParameters) { param in
                            Menu {
                                ForEach(param.options ?? [param.value], id: \.self) { option in
                                    Button(optionLabel(param, option)) {
                                        parameterValues[param.id] = option
                                    }
                                }
                            } label: {
                                PillLabel(title: "\(param.name.isEmpty ? param.id : param.name) · \(optionLabel(param, parameterValues[param.id] ?? param.value))")
                            }
                        }
                    }
                }
            }
            if let note = model.unsupported(mode) {
                Text(note)
                    .font(Theme.tiny)
                    .foregroundStyle(Theme.warn)
            }
        }
        .onAppear { fillDefaults() }
        .onChange(of: modelID) { _, _ in fillDefaults() }
    }

    private var modelTitle: String {
        if modelID.isEmpty { return "当前默认" }
        return model.models.first { $0.id == modelID }?.name ?? modelID
    }

    private var selectedParameters: [ModelParameter] {
        model.models.first { $0.id == modelID }?.parameters ?? []
    }

    private var parameters: [ModelParameter] { selectedParameters }

    private func modeButton(_ value: String) -> some View {
        Button(BridgeModel.modeTitle(value)) { mode = value }
    }

    private func selectModel(_ id: String) {
        modelID = id
        fillDefaults()
    }

    private func fillDefaults() {
        var next: [String: String] = [:]
        for param in selectedParameters {
            next[param.id] = parameterValues[param.id] ?? param.value
        }
        parameterValues = next
    }

    private func optionLabel(_ param: ModelParameter, _ option: String) -> String {
        if param.id == "fast" {
            return option == "true" ? "快速" : "标准"
        }
        return option
    }
}

private func parameterPayload(modelID: String, values: [String: String], models: [ModelChoice]) -> [[String: String]] {
    guard !modelID.isEmpty, let params = models.first(where: { $0.id == modelID })?.parameters else { return [] }
    return params.map { param in
        ["id": param.id, "value": values[param.id] ?? param.value]
    }
}
