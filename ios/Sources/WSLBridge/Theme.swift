import BridgeCore
import SwiftUI

enum Theme {
    static let bg = Color(red: 0.07, green: 0.07, blue: 0.08)
    static let panel = Color(red: 0.12, green: 0.12, blue: 0.13)
    static let raised = Color(red: 0.16, green: 0.16, blue: 0.18)
    static let line = Color.white.opacity(0.07)
    static let text = Color(red: 0.92, green: 0.92, blue: 0.93)
    static let muted = Color(red: 0.58, green: 0.59, blue: 0.62)
    static let faint = Color(red: 0.42, green: 0.43, blue: 0.46)
    static let accent = Color(red: 0.52, green: 0.74, blue: 0.96)
    static let user = Color(red: 0.18, green: 0.24, blue: 0.32)
    static let tool = Color(red: 0.13, green: 0.14, blue: 0.16)
    static let danger = Color(red: 0.93, green: 0.46, blue: 0.46)
    static let ok = Color(red: 0.46, green: 0.76, blue: 0.58)
    static let warn = Color(red: 0.93, green: 0.72, blue: 0.40)

    static let screen = Font.system(size: 20, weight: .semibold)
    static let row = Font.system(size: 15, weight: .semibold)
    static let body = Font.system(size: 14)
    static let meta = Font.system(size: 12)
    static let tiny = Font.system(size: 11)
}

struct ThemeBackground: ViewModifier {
    func body(content: Content) -> some View {
        content
            .font(Theme.body)
            .background(Theme.bg.ignoresSafeArea())
            .toolbarBackground(Theme.bg, for: .navigationBar)
            .toolbarBackground(.visible, for: .navigationBar)
            .toolbarColorScheme(.dark, for: .navigationBar)
    }
}

extension View {
    func themedScreen() -> some View {
        modifier(ThemeBackground())
    }
}

struct StatusChip: View {
    let text: String
    let tone: Color

    var body: some View {
        Text(text)
            .font(.system(size: 10, weight: .semibold))
            .foregroundStyle(tone)
            .padding(.horizontal, 6)
            .padding(.vertical, 2)
            .background(tone.opacity(0.16), in: Capsule())
    }
}

struct PillLabel: View {
    let title: String

    var body: some View {
        HStack(spacing: 3) {
            Text(title).lineLimit(1)
            Image(systemName: "chevron.down")
                .font(.system(size: 9, weight: .semibold))
        }
        .font(Theme.tiny.weight(.medium))
        .foregroundStyle(Theme.text)
        .padding(.horizontal, 8)
        .padding(.vertical, 5)
        .background(Theme.raised, in: Capsule())
        .overlay(Capsule().stroke(Theme.line, lineWidth: 1))
    }
}

struct UsageCard: View {
    let usage: UsageInfo

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text("本周期用量")
                    .font(Theme.row)
                    .foregroundStyle(Theme.text)
                Spacer()
                if let plan = usage.plan, !plan.isEmpty {
                    Text(plan)
                        .font(Theme.tiny.weight(.semibold))
                        .foregroundStyle(Theme.muted)
                }
            }
            usageBar(title: "Cursor Models", value: usage.cursorModels, tint: Theme.accent)
            usageBar(title: "Other Models", value: usage.otherModels, tint: Theme.warn)
            if let cycle = usage.cycleEnd, cycle > 0 {
                Text("周期结束 \(cycleText(cycle))")
                    .font(Theme.tiny)
                    .foregroundStyle(Theme.faint)
            }
        }
        .padding(12)
        .background(Theme.panel, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
    }

    private func usageBar(title: String, value: Double, tint: Color) -> some View {
        let percent = max(0, value)
        return VStack(alignment: .leading, spacing: 4) {
            HStack {
                Text(title)
                    .font(Theme.meta)
                    .foregroundStyle(Theme.text)
                Spacer()
                Text(String(format: "%.0f%%", percent))
                    .font(Theme.tiny.weight(.semibold))
                    .foregroundStyle(Theme.muted)
            }
            GeometryReader { geo in
                ZStack(alignment: .leading) {
                    Capsule().fill(Theme.raised)
                    Capsule()
                        .fill(tint)
                        .frame(width: geo.size.width * CGFloat(min(percent, 100) / 100))
                }
            }
            .frame(height: 6)
        }
    }

    private func cycleText(_ ms: Int64) -> String {
        let date = Date(timeIntervalSince1970: TimeInterval(ms) / 1000)
        let formatter = DateFormatter()
        formatter.dateFormat = "M月d日"
        return formatter.string(from: date)
    }
}

struct WorkspaceRow: View {
    let workspace: WorkspaceItem
    let count: Int

    var body: some View {
        HStack(spacing: 10) {
            RoundedRectangle(cornerRadius: 8, style: .continuous)
                .fill(Theme.accent.opacity(0.16))
                .frame(width: 32, height: 32)
                .overlay(
                    Image(systemName: workspace.kind == "workspace" ? "square.stack.3d.up.fill" : "folder.fill")
                        .font(.system(size: 13))
                        .foregroundStyle(Theme.accent)
                )
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(workspace.name)
                        .font(Theme.row)
                        .foregroundStyle(Theme.text)
                    StatusChip(text: hostLabel(workspace), tone: workspace.host == "windows" ? Theme.warn : Theme.accent)
                    if workspace.kind == "workspace" {
                        StatusChip(text: "工作区", tone: Theme.ok)
                    }
                }
                Text(workspaceSubtitle(workspace))
                    .font(Theme.tiny)
                    .foregroundStyle(Theme.muted)
                    .lineLimit(1)
            }
            Spacer()
            Text("\(count)")
                .font(Theme.tiny.weight(.semibold))
                .foregroundStyle(Theme.muted)
            Image(systemName: "chevron.right")
                .font(Theme.tiny)
                .foregroundStyle(Theme.faint)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .background(Theme.panel, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }
}

func hostLabel(_ workspace: WorkspaceItem) -> String {
    workspace.host == "windows" ? "Windows" : "WSL"
}

struct PresenceBadge: View {
    @EnvironmentObject private var model: BridgeModel

    var body: some View {
        HStack(spacing: 6) {
            Image(systemName: model.relayOnline ? "antenna.radiowaves.left.and.right" : "antenna.radiowaves.left.and.right.slash")
                .foregroundStyle(model.relayOnline ? Theme.ok : Theme.warn)
            Image(systemName: model.nodeOnline == true ? "desktopcomputer" : "desktopcomputer.trianglebadge.exclamationmark")
                .foregroundStyle(model.nodeOnline == true ? Theme.ok : Theme.warn)
        }
        .font(.system(size: 11, weight: .semibold))
        .padding(.horizontal, 8)
        .padding(.vertical, 6)
        .background(Theme.panel.opacity(0.94), in: Capsule())
        .overlay(Capsule().stroke(Theme.line, lineWidth: 1))
        .accessibilityLabel(model.liveStatus)
    }
}

func workspaceSubtitle(_ workspace: WorkspaceItem) -> String {
    if let detail = workspace.detail, !detail.isEmpty {
        if workspace.path.isEmpty { return detail }
        return detail + "  ·  " + workspace.path
    }
    return workspace.path.isEmpty ? workspace.id : workspace.path
}

func sessionTopic(_ title: String, id: String) -> String {
    let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
    if trimmed.isEmpty || trimmed == id || (id.count >= 8 && trimmed == String(id.prefix(8))) {
        return "未命名会话"
    }
    return trimmed
}
