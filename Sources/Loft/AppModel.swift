import AppKit
import Combine

@MainActor
final class AppModel: ObservableObject {
    enum Flash { case success, failure }

    @Published var settings: Settings {
        didSet {
            guard settings != oldValue else { return }
            Storage.save(settings, to: Storage.configURL, privateFile: true)
            if settings.watchFolder != oldValue.watchFolder || settings.uploadScreenshots != oldValue.uploadScreenshots {
                startWatching()
            }
        }
    }
    @Published private(set) var uploads: [Upload]
    @Published private(set) var activeCount = 0
    @Published private(set) var flash: Flash?
    @Published private(set) var toast: String?

    private var watcher: FolderWatcher?
    private var flashTask: Task<Void, Never>?
    private var toastTask: Task<Void, Never>?
    private let historyLimit = 100

    init() {
        settings = Storage.load(Settings.self, from: Storage.configURL) ?? Settings()
        uploads = (Storage.load([Upload].self, from: Storage.historyURL) ?? []).map {
            var upload = $0
            if upload.state == .uploading {
                upload.state = .failed
                upload.error = "Interrupted"
            }
            return upload
        }
    }

    func startWatching() {
        watcher?.stop()
        watcher = nil
        guard settings.uploadScreenshots else { return }
        let watcher = FolderWatcher(folder: URL(fileURLWithPath: settings.watchFolder)) { [weak self] url in
            Task { @MainActor in await self?.handleNewFile(url) }
        }
        watcher.start()
        self.watcher = watcher
    }

    // MARK: - Uploading

    private func handleNewFile(_ url: URL) async {
        guard await FileUtil.waitUntilStable(url), FileUtil.isScreenCapture(url) else { return }
        if !settings.copyLinkInsteadOfFile {
            Clipboard.copyFile(url)
            showToast("Screenshot copied")
        }
        await upload(url)
    }

    func uploadFiles(_ urls: [URL]) {
        for url in urls {
            var isDirectory: ObjCBool = false
            guard FileManager.default.fileExists(atPath: url.path, isDirectory: &isDirectory), !isDirectory.boolValue else { continue }
            Task { await upload(url) }
        }
    }

    private func upload(_ file: URL) async {
        let ext = file.pathExtension.lowercased()
        let key = FileUtil.randomID() + (ext.isEmpty ? "" : ".\(ext)")
        let base = settings.publicURL.trimmingCharacters(in: CharacterSet(charactersIn: "/ "))
        let item = Upload(key: key, url: "\(base)/\(key)", filename: file.lastPathComponent, localPath: file.path)
        uploads.insert(item, at: 0)
        if uploads.count > historyLimit { uploads.removeLast(uploads.count - historyLimit) }
        await perform(item.id)
    }

    func retry(_ item: Upload) {
        Task { await perform(item.id) }
    }

    private func perform(_ id: UUID) async {
        guard let item = uploads.first(where: { $0.id == id }) else { return }
        guard settings.isConfigured else {
            return finish(id, error: "Add your R2 keys in Settings")
        }
        guard let path = item.localPath, item.localFileExists else {
            return finish(id, error: "The original file is gone")
        }
        update(id) { $0.state = .uploading; $0.error = nil }
        activeCount += 1
        do {
            let url = URL(fileURLWithPath: path)
            try await R2Client(settings: settings).put(file: url, key: item.key, contentType: FileUtil.mimeType(for: url))
            activeCount -= 1
            finish(id, error: nil)
            if settings.copyLinkInsteadOfFile {
                Clipboard.copyText(item.url)
                showToast("Link copied")
            }
        } catch {
            activeCount -= 1
            finish(id, error: error.localizedDescription)
        }
    }

    private func finish(_ id: UUID, error: String?) {
        update(id) {
            $0.state = error == nil ? .done : .failed
            $0.error = error
        }
        setFlash(error == nil ? .success : .failure)
        saveHistory()
    }

    // MARK: - Row actions

    func copyLink(_ item: Upload) {
        Clipboard.copyText(item.url)
        showToast("Link copied")
    }

    func copyFile(_ item: Upload) {
        guard let path = item.localPath, item.localFileExists else { return }
        Clipboard.copyFile(URL(fileURLWithPath: path))
        showToast("File copied")
    }

    func open(_ item: Upload) {
        if let url = URL(string: item.url) { NSWorkspace.shared.open(url) }
    }

    func revealInFinder(_ item: Upload) {
        guard let path = item.localPath, item.localFileExists else { return }
        NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: path)])
    }

    func remove(_ item: Upload) {
        uploads.removeAll { $0.id == item.id }
        saveHistory()
    }

    func deleteFromBucket(_ item: Upload) {
        Task {
            do {
                try await R2Client(settings: settings).delete(key: item.key)
                remove(item)
                showToast("Deleted from bucket")
            } catch {
                showToast("Delete failed")
                update(item.id) { $0.error = error.localizedDescription }
            }
        }
    }

    func clearHistory() {
        uploads.removeAll { $0.state != .uploading }
        saveHistory()
    }

    // MARK: - Helpers

    private func update(_ id: UUID, _ change: (inout Upload) -> Void) {
        guard let index = uploads.firstIndex(where: { $0.id == id }) else { return }
        change(&uploads[index])
    }

    private func saveHistory() {
        Storage.save(uploads, to: Storage.historyURL)
    }

    private func setFlash(_ value: Flash) {
        flash = value
        flashTask?.cancel()
        flashTask = Task {
            try? await Task.sleep(for: .seconds(value == .success ? 1.5 : 4))
            if !Task.isCancelled { flash = nil }
        }
    }

    func showToast(_ text: String) {
        toast = text
        toastTask?.cancel()
        toastTask = Task {
            try? await Task.sleep(for: .seconds(1.6))
            if !Task.isCancelled { toast = nil }
        }
    }
}
