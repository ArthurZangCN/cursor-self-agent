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

func sessionTopic(_ title: String, id: String) -> String {
    let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
    if trimmed.isEmpty || trimmed == id || (id.count >= 8 && trimmed == String(id.prefix(8))) {
        return "未命名会话"
    }
    return trimmed
}
