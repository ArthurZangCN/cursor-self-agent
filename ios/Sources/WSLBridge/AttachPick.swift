import BridgeCore
import PhotosUI
import SwiftUI
import UIKit
import UniformTypeIdentifiers

struct DraftAttachment: Identifiable, Hashable {
    let id = UUID()
    var name: String
    var mime: String
    var data: Data
}

enum AttachPick {
    static let maxCount = 6
    static let maxBytes = 10 * 1024 * 1024
    static let maxTotal = 18 * 1024 * 1024

    static func payload(_ items: [DraftAttachment]) -> [PromptAttachment] {
        items.map { PromptAttachment(name: $0.name, mime: $0.mime, data: $0.data) }
    }

    static func totalBytes(_ items: [DraftAttachment]) -> Int {
        items.reduce(0) { $0 + $1.data.count }
    }

    static func compressPhoto(_ data: Data, name: String) -> DraftAttachment? {
        guard let image = UIImage(data: data) else { return nil }
        let scaled = scale(image, maxSide: 1600)
        var quality: CGFloat = 0.72
        var jpeg = scaled.jpegData(compressionQuality: quality)
        while let current = jpeg, current.count > maxBytes, quality > 0.35 {
            quality -= 0.12
            jpeg = scaled.jpegData(compressionQuality: quality)
        }
        guard let jpeg, jpeg.count <= maxBytes else { return nil }
        let base = (name as NSString).deletingPathExtension
        let file = (base.isEmpty ? "photo" : base) + ".jpg"
        return DraftAttachment(name: file, mime: "image/jpeg", data: jpeg)
    }

    static func loadFile(_ url: URL) -> DraftAttachment? {
        let accessed = url.startAccessingSecurityScopedResource()
        defer {
            if accessed { url.stopAccessingSecurityScopedResource() }
        }
        guard let data = try? Data(contentsOf: url), !data.isEmpty else {
            return nil
        }
        let mime = UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream"
        if mime.hasPrefix("image/") {
            if let photo = compressPhoto(data, name: url.lastPathComponent) {
                return photo
            }
            guard data.count <= maxBytes else { return nil }
            return DraftAttachment(name: url.lastPathComponent, mime: mime, data: data)
        }
        guard data.count <= maxBytes else { return nil }
        return DraftAttachment(name: url.lastPathComponent, mime: mime, data: data)
    }

    private static func scale(_ image: UIImage, maxSide: CGFloat) -> UIImage {
        let size = image.size
        let longest = max(size.width, size.height)
        guard longest > maxSide, longest > 0 else { return image }
        let ratio = maxSide / longest
        let target = CGSize(width: size.width * ratio, height: size.height * ratio)
        let renderer = UIGraphicsImageRenderer(size: target)
        return renderer.image { _ in
            image.draw(in: CGRect(origin: .zero, size: target))
        }
    }
}

struct AttachmentStrip: View {
    @Binding var items: [DraftAttachment]

    var body: some View {
        if !items.isEmpty {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    ForEach(items) { item in
                        HStack(spacing: 4) {
                            Image(systemName: item.mime.hasPrefix("image/") ? "photo" : "doc")
                            Text(item.name)
                                .lineLimit(1)
                            Button {
                                items.removeAll { $0.id == item.id }
                            } label: {
                                Image(systemName: "xmark.circle.fill")
                            }
                            .accessibilityLabel("去掉附件")
                        }
                        .font(Theme.tiny)
                        .foregroundStyle(Theme.muted)
                        .padding(.horizontal, 8)
                        .padding(.vertical, 5)
                        .background(Theme.raised, in: Capsule())
                    }
                }
            }
        }
    }
}
