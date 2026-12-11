import AppKit

/// Checks GitHub Releases for a newer Loft and installs it in place.
///
/// Each release carries `Loft.zip` (built by CI). Installing downloads it, checks it is an intact
/// Loft bundle of the advertised version, swaps it in for the running app and relaunches.
@MainActor
final class Updater: ObservableObject {
    struct Release: Equatable {
        var version: String
        var zipURL: URL
        var pageURL: URL
    }

    enum State: Equatable {
        case idle
        case checking
        case upToDate
        case available(Release)
        case installing(Release)
        case failed(String)
    }

    @Published private(set) var state: State = .idle

    /// Whether a found update should be installed without asking.
    var autoInstall: () -> Bool = { false }
    /// Whether now is a good moment to relaunch (no uploads running, menu not open).
    var canInstallNow: () -> Bool = { true }

    static let currentVersion = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"
    private static let latestReleaseAPI = URL(string: "https://api.github.com/repos/dk-e/loft/releases/latest")!
    private static let checkInterval: TimeInterval = 6 * 60 * 60

    private var timer: Timer?
    private var autoInstallTask: Task<Void, Never>?

    var availableRelease: Release? {
        if case .available(let release) = state { return release }
        return nil
    }

    func start() {
        Task {
            try? await Task.sleep(for: .seconds(5))
            await check(userInitiated: false)
        }
        timer = Timer.scheduledTimer(withTimeInterval: Self.checkInterval, repeats: true) { [weak self] _ in
            Task { @MainActor in await self?.check(userInitiated: false) }
        }
    }

    func check(userInitiated: Bool) async {
        switch state {
        case .checking, .installing: return
        default: break
        }
        let previous = state
        state = .checking
        do {
            let release = try await Self.fetchLatest()
            if Self.isNewer(release.version, than: Self.currentVersion) {
                state = .available(release)
                if autoInstall() { scheduleAutoInstall(release) }
            } else {
                state = .upToDate
            }
        } catch {
            // Background checks fail quietly (offline, rate limited); keep whatever we knew.
            state = userInitiated ? .failed(error.localizedDescription) : previous
        }
    }

    func install(_ release: Release) {
        autoInstallTask?.cancel()
        state = .installing(release)
        Task {
            do {
                try await Self.download(release)
            } catch {
                state = .failed("Update failed: \(error.localizedDescription)")
            }
        }
    }

    // MARK: - Auto install

    private func scheduleAutoInstall(_ release: Release) {
        autoInstallTask?.cancel()
        autoInstallTask = Task {
            // Don't cut off an upload or yank the menu away mid-use; wait for a quiet moment.
            while !Task.isCancelled && !canInstallNow() {
                try? await Task.sleep(for: .seconds(10))
            }
            guard !Task.isCancelled, autoInstall(), state == .available(release) else { return }
            install(release)
        }
    }

    // MARK: - GitHub

    private struct GitHubRelease: Decodable {
        struct Asset: Decodable {
            var name: String
            var browser_download_url: URL
        }
        var tag_name: String
        var html_url: URL
        var draft: Bool
        var prerelease: Bool
        var assets: [Asset]
    }

    private static func fetchLatest() async throws -> Release {
        var request = URLRequest(url: latestReleaseAPI)
        request.setValue("application/vnd.github+json", forHTTPHeaderField: "Accept")
        request.setValue("Loft/\(currentVersion)", forHTTPHeaderField: "User-Agent")
        request.cachePolicy = .reloadIgnoringLocalCacheData
        let (data, response) = try await URLSession.shared.data(for: request)
        guard let http = response as? HTTPURLResponse, http.statusCode == 200 else {
            throw UpdateError("GitHub returned an unexpected response")
        }
        let release = try JSONDecoder().decode(GitHubRelease.self, from: data)
        guard let zip = release.assets.first(where: { $0.name == "Loft.zip" }) else {
            throw UpdateError("The latest release has no Loft.zip")
        }
        let version = release.tag_name.hasPrefix("v") ? String(release.tag_name.dropFirst()) : release.tag_name
        return Release(version: version, zipURL: zip.browser_download_url, pageURL: release.html_url)
    }

    /// Compares dotted numeric versions; anything after a `-` (e.g. `0.0.0-abc1234`) is ignored.
    static func isNewer(_ candidate: String, than current: String) -> Bool {
        func parts(_ v: String) -> [Int] {
            let core = v.split(separator: "-", maxSplits: 1).first.map(String.init) ?? v
            return core.split(separator: ".").map { Int($0) ?? 0 }
        }
        let a = parts(candidate), b = parts(current)
        for i in 0..<max(a.count, b.count) {
            let x = i < a.count ? a[i] : 0, y = i < b.count ? b[i] : 0
            if x != y { return x > y }
        }
        return false
    }

    // MARK: - Installing

    private static func download(_ release: Release) async throws {
        let appURL = Bundle.main.bundleURL
        guard appURL.pathExtension == "app" else { throw UpdateError("Loft isn't running from an app bundle") }
        if appURL.path.contains("/AppTranslocation/") {
            throw UpdateError("Move Loft to Applications and clear the quarantine flag first (see the README)")
        }
        let parent = appURL.deletingLastPathComponent()
        guard FileManager.default.isWritableFile(atPath: parent.path) else {
            throw UpdateError("Loft can't write to \(parent.path)")
        }

        let (downloaded, response) = try await URLSession.shared.download(from: release.zipURL)
        guard (response as? HTTPURLResponse)?.statusCode == 200 else { throw UpdateError("Download failed") }

        // Stage on the same volume as the app so the final swap is a rename.
        let work = try FileManager.default.url(for: .itemReplacementDirectory, in: .userDomainMask,
                                               appropriateFor: appURL, create: true)
        defer { try? FileManager.default.removeItem(at: work) }
        let zip = work.appendingPathComponent("Loft.zip")
        try FileManager.default.moveItem(at: downloaded, to: zip)

        try await run("/usr/bin/ditto", ["-x", "-k", zip.path, work.path])
        let newApp = work.appendingPathComponent("Loft.app")
        guard let bundle = Bundle(url: newApp),
              bundle.bundleIdentifier == Bundle.main.bundleIdentifier,
              bundle.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String == release.version
        else { throw UpdateError("The download isn't the expected Loft version") }
        try await run("/usr/bin/codesign", ["--verify", "--deep", "--strict", newApp.path])
        try? await run("/usr/bin/xattr", ["-dr", "com.apple.quarantine", newApp.path])

        _ = try FileManager.default.replaceItemAt(appURL, withItemAt: newApp)
        relaunch(appURL)
    }

    /// Opens the app again once this process has exited, then quits.
    private static func relaunch(_ appURL: URL) {
        let pid = ProcessInfo.processInfo.processIdentifier
        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/bin/sh")
        process.arguments = ["-c", "while kill -0 \"$0\" 2>/dev/null; do sleep 0.2; done; /usr/bin/open \"$1\"",
                             String(pid), appURL.path]
        try? process.run()
        NSApp.terminate(nil)
    }

    private static func run(_ tool: String, _ arguments: [String]) async throws {
        try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Void, Error>) in
            let process = Process()
            process.executableURL = URL(fileURLWithPath: tool)
            process.arguments = arguments
            process.standardOutput = FileHandle.nullDevice
            process.standardError = FileHandle.nullDevice
            process.terminationHandler = { p in
                if p.terminationStatus == 0 {
                    continuation.resume()
                } else {
                    let name = (tool as NSString).lastPathComponent
                    continuation.resume(throwing: UpdateError("\(name) failed (\(p.terminationStatus))"))
                }
            }
            do { try process.run() } catch { continuation.resume(throwing: error) }
        }
    }
}

struct UpdateError: LocalizedError {
    var errorDescription: String?
    init(_ message: String) { errorDescription = message }
}
