import BridgeCore
import SwiftUI

struct TranscriptBlock: Identifiable {
    let id: String
    let lines: [AgentEvent]
    var kind: String { lines.first?.kind ?? "" }
}

func transcriptBlocks(_ lines: [AgentEvent]) -> [TranscriptBlock] {
    var blocks: [TranscriptBlock] = []
    var tools: [AgentEvent] = []
    func flush() {
        guard let first = tools.first else { return }
        blocks.append(TranscriptBlock(id: "tools-" + first.id, lines: tools))
        tools = []
    }
    var seenThoughts = Set<String>()
    for line in lines {
        if line.kind == "status" && (line.text == "开始执行" || line.text == "执行结束" || line.text.hasPrefix("回合结束")) {
            continue
        }
        if line.kind == "thought" {
            let thought = line.text.trimmingCharacters(in: .whitespacesAndNewlines)
            if thought.isEmpty || seenThoughts.contains(thought) {
                continue
            }
            seenThoughts.insert(thought)
        }
        if line.kind == "tool" {
            tools.append(line)
        } else {
            flush()
            blocks.append(TranscriptBlock(id: line.id, lines: [line]))
        }
    }
    flush()
    return blocks
}

struct TranscriptBlockView: View {
    let block: TranscriptBlock

    var body: some View {
        if block.kind == "tool" {
            ToolGroupView(lines: block.lines)
        } else if let line = block.lines.first {
            EventRow(line: line)
        }
    }
}

private struct EventRow: View {
    let line: AgentEvent

    var body: some View {
        switch line.kind {
        case "user":
            HStack {
                Spacer(minLength: 40)
                MarkdownBody(text: line.text)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 8)
                    .background(Theme.user, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            }
        case "thought":
            DisclosureGroup {
                Text(line.text)
                    .font(Theme.meta)
                    .foregroundStyle(Theme.muted)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            } label: {
                Label("思考", systemImage: "brain")
                    .font(Theme.tiny.weight(.medium))
                    .foregroundStyle(Theme.faint)
            }
            .padding(8)
            .background(Theme.panel, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        case "error":
            Text(line.text)
                .font(Theme.meta)
                .foregroundStyle(Theme.danger)
                .textSelection(.enabled)
                .padding(8)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Theme.danger.opacity(0.12), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        case "status":
            Text(line.text)
                .font(Theme.tiny)
                .foregroundStyle(Theme.faint)
                .frame(maxWidth: .infinity, alignment: .leading)
        default:
            MarkdownBody(text: line.text)
                .padding(.vertical, 1)
        }
    }
}

private struct ToolGroupView: View {
    let lines: [AgentEvent]

    var body: some View {
        DisclosureGroup {
            VStack(alignment: .leading, spacing: 6) {
                ForEach(lines) { line in
                    ToolLine(text: line.text)
                }
            }
            .padding(.top, 4)
        } label: {
            HStack(spacing: 6) {
                Image(systemName: "wrench.and.screwdriver")
                    .font(Theme.tiny)
                Text(title)
                    .font(Theme.tiny.weight(.medium))
                    .lineLimit(1)
            }
            .foregroundStyle(Theme.muted)
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 7)
        .background(Theme.tool, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).stroke(Theme.line, lineWidth: 1))
    }

    private var title: String {
        if lines.count == 1, let line = lines.first {
            return toolTitle(line.text)
        }
        return "\(lines.count) 个工具调用"
    }
}

private struct ToolLine: View {
    let text: String

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(toolTitle(text))
                .font(Theme.tiny.weight(.semibold))
                .foregroundStyle(Theme.accent)
            if let detail = toolDetail(text) {
                Text(detail)
                    .font(.system(size: 11, design: .monospaced))
                    .foregroundStyle(Theme.muted)
                    .textSelection(.enabled)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

private func toolTitle(_ text: String) -> String {
    text.split(whereSeparator: \.isNewline).first.map(String.init) ?? "工具"
}

private func toolDetail(_ text: String) -> String? {
    let parts = text.split(separator: "\n", maxSplits: 1, omittingEmptySubsequences: false)
    guard parts.count == 2 else { return nil }
    let detail = parts[1].trimmingCharacters(in: .whitespacesAndNewlines)
    return detail.isEmpty ? nil : detail
}

struct MarkdownBody: View {
    let text: String

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            ForEach(Array(markdownBlocks(text).enumerated()), id: \.offset) { _, block in
                switch block {
                case .code(let code):
                    ScrollView(.horizontal, showsIndicators: false) {
                        Text(code)
                            .font(.system(size: 12, design: .monospaced))
                            .foregroundStyle(Theme.text)
                            .textSelection(.enabled)
                            .padding(8)
                    }
                    .background(Color.black.opacity(0.35), in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                case .prose(let prose):
                    Text(markdownAttributed(prose))
                        .font(Theme.body)
                        .foregroundStyle(Theme.text)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

private enum MarkdownBlock {
    case prose(String)
    case code(String)
}

private func markdownBlocks(_ text: String) -> [MarkdownBlock] {
    var blocks: [MarkdownBlock] = []
    var prose: [String] = []
    var code: [String] = []
    var inCode = false
    func flushProse() {
        let joined = prose.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
        if !joined.isEmpty { blocks.append(.prose(joined)) }
        prose = []
    }
    func flushCode() {
        blocks.append(.code(code.joined(separator: "\n")))
        code = []
    }
    for line in text.components(separatedBy: "\n") {
        if line.trimmingCharacters(in: .whitespaces).hasPrefix("```") {
            if inCode {
                flushCode()
                inCode = false
            } else {
                flushProse()
                inCode = true
            }
            continue
        }
        if inCode {
            code.append(line)
        } else {
            prose.append(line)
        }
    }
    if inCode { flushCode() } else { flushProse() }
    return blocks.isEmpty ? [.prose(text)] : blocks
}

private func markdownAttributed(_ text: String) -> AttributedString {
    var options = AttributedString.MarkdownParsingOptions()
    options.interpretedSyntax = .inlineOnlyPreservingWhitespace
    let prepared = text.split(separator: "\n", omittingEmptySubsequences: false).map { line -> String in
        let raw = String(line)
        let trimmed = raw.trimmingCharacters(in: .whitespaces)
        if trimmed.hasPrefix("- ") || trimmed.hasPrefix("* ") {
            let indent = raw.prefix { $0 == " " || $0 == "\t" }
            return indent + "• " + trimmed.dropFirst(2)
        }
        return raw
    }.joined(separator: "\n")
    if let parsed = try? AttributedString(markdown: prepared, options: options) {
        return parsed
    }
    return AttributedString(prepared)
}
