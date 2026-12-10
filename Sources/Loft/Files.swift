import AppKit
import ImageIO
import UniformTypeIdentifiers

/// Watches one folder and reports files that newly appear in it.
final class FolderWatcher {
    private let folder: URL
    private let onNewFile: (URL) -> Void
    private var source: DispatchSourceFileSystemObject?
    private var known: Set<String> = []

    init(folder: URL, onNewFile: @escaping (URL) -> Void) {
        self.folder = folder
        self.onNewFile = onNewFile
    }

    func start() {
        known = Set(listing())
        let fd = open(folder.path, O_EVTONLY)
        guard fd >= 0 else {
            // Folder missing or folder access not granted yet: try again shortly.
            DispatchQueue.main.asyncAfter(deadline: .now() + 5) { [weak self] in
                guard let self, self.source == nil, !self.stopped else { return }
                self.start()
            }
            return
        }
        let source = DispatchSource.makeFileSystemObjectSource(fileDescriptor: fd, eventMask: [.write, .rename, .link], queue: .main)
        source.setEventHandler { [weak self] in self?.scan() }
        source.setCancelHandler { close(fd) }
        source.resume()
        self.source = source
    }

    private var stopped = false

    func stop() {
        stopped = true
        source?.cancel()
        source = nil
    }

    deinit { stop() }

    private func listing() -> [String] {
        (try? FileManager.default.contentsOfDirectory(atPath: folder.path)) ?? []
    }

    private func scan() {
        let current = Set(listing())
        let added = current.subtracting(known)
        known = current
        // macOS writes screenshots as hidden temp files, then renames them into place.
        for name in added.sorted() where !name.hasPrefix(".") {
            onNewFile(folder.appendingPathComponent(name))
        }
    }
}

enum FileUtil {
    /// Waits until the file exists with a non-zero size that has stopped changing.
    static func waitUntilStable(_ url: URL) async -> Bool {
        var lastSize: Int64 = -1
        for _ in 0..<40 {
            let size = (try? FileManager.default.attributesOfItem(atPath: url.path)[.size] as? Int64) ?? nil
            if let size, size > 0, size == lastSize { return true }
            lastSize = size ?? -1
            try? await Task.sleep(for: .milliseconds(250))
        }
        return false
    }

    /// True for files macOS marked as screenshots or screen recordings.
    static func isScreenCapture(_ url: URL) -> Bool {
        if getxattr(url.path, "com.apple.metadata:kMDItemIsScreenCapture", nil, 0, 0, 0) >= 0 { return true }
        let name = url.lastPathComponent
        return ["Screenshot", "Screen Shot", "Screen Recording", "SCR-"].contains { name.hasPrefix($0) }
    }

    static func mimeType(for url: URL) -> String {
        UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream"
    }

    static func isImage(_ path: String) -> Bool {
        UTType(filenameExtension: (path as NSString).pathExtension)?.conforms(to: .image) ?? false
    }

    static func randomID(length: Int = 8) -> String {
        let alphabet = Array("abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789")
        return String((0..<length).map { _ in alphabet.randomElement()! })
    }
}

enum Clipboard {
    /// Copies the file itself, so pasting into chat apps, Finder or image editors gives the actual file/image.
    static func copyFile(_ url: URL) {
        let item = NSPasteboardItem()
        item.setString(url.absoluteString, forType: .fileURL)
        if FileUtil.isImage(url.path), let image = NSImage(contentsOf: url) {
            if url.pathExtension.lowercased() == "png", let data = try? Data(contentsOf: url) {
                item.setData(data, forType: .png)
            }
            if let tiff = image.tiffRepresentation {
                item.setData(tiff, forType: .tiff)
            }
        }
        let pasteboard = NSPasteboard.general
        pasteboard.clearContents()
        pasteboard.writeObjects([item])
    }

    static func copyText(_ text: String) {
        let pasteboard = NSPasteboard.general
        pasteboard.clearContents()
        pasteboard.setString(text, forType: .string)
    }
}

enum Thumbnails {
    private static let cache = NSCache<NSString, NSImage>()

    static func image(for path: String) -> NSImage? {
        if let cached = cache.object(forKey: path as NSString) { return cached }
        guard FileManager.default.fileExists(atPath: path) else { return nil }
        let image: NSImage
        let options = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: 120,
        ] as CFDictionary
        if let source = CGImageSourceCreateWithURL(URL(fileURLWithPath: path) as CFURL, nil),
           let cgImage = CGImageSourceCreateThumbnailAtIndex(source, 0, options) {
            image = NSImage(cgImage: cgImage, size: .zero)
        } else {
            image = NSWorkspace.shared.icon(forFile: path)
        }
        cache.setObject(image, forKey: path as NSString)
        return image
    }
}
