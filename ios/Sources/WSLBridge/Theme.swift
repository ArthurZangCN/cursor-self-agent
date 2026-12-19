import SwiftUI

enum Theme {
    static let bg = Color(red: 0.09, green: 0.09, blue: 0.10)
    static let panel = Color(red: 0.14, green: 0.14, blue: 0.16)
    static let raised = Color(red: 0.18, green: 0.18, blue: 0.20)
    static let line = Color.white.opacity(0.08)
    static let text = Color(red: 0.93, green: 0.93, blue: 0.94)
    static let muted = Color(red: 0.62, green: 0.63, blue: 0.66)
    static let faint = Color(red: 0.45, green: 0.46, blue: 0.49)
    static let accent = Color(red: 0.55, green: 0.76, blue: 0.98)
    static let user = Color(red: 0.20, green: 0.27, blue: 0.36)
    static let tool = Color(red: 0.16, green: 0.17, blue: 0.19)
    static let danger = Color(red: 0.95, green: 0.45, blue: 0.45)
    static let ok = Color(red: 0.45, green: 0.78, blue: 0.58)
    static let warn = Color(red: 0.95, green: 0.72, blue: 0.38)
}

struct ThemeBackground: ViewModifier {
    func body(content: Content) -> some View {
        content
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
            .font(.caption2.weight(.semibold))
            .foregroundStyle(tone)
            .padding(.horizontal, 8)
            .padding(.vertical, 3)
            .background(tone.opacity(0.16), in: Capsule())
    }
}

struct PillLabel: View {
    let title: String

    var body: some View {
        HStack(spacing: 4) {
            Text(title).lineLimit(1)
            Image(systemName: "chevron.down")
                .font(.caption2)
        }
        .font(.caption.weight(.medium))
        .foregroundStyle(Theme.text)
        .padding(.horizontal, 10)
        .padding(.vertical, 6)
        .background(Theme.raised, in: Capsule())
        .overlay(Capsule().stroke(Theme.line, lineWidth: 1))
    }
}
