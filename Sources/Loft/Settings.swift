import Foundation

struct Settings: Codable, Equatable {
    var accountID = ""
    var accessKeyID = ""
    var secretAccessKey = ""
    var bucket = ""
    var publicURL = ""
    var watchFolder = Settings.systemScreenshotFolder()
    var uploadScreenshots = true
    /// Off (default): the screenshot image itself goes on the clipboard and links live in the menu.
    var copyLinkInsteadOfFile = false
    /// Install new releases as soon as they're found instead of offering them in the menu.
    var autoInstallUpdates = false

    var isConfigured: Bool {
        !accountID.isEmpty && !accessKeyID.isEmpty && !secretAccessKey.isEmpty && !bucket.isEmpty
    }

    /// Where macOS saves screenshots (Screenshot app → Options → Save to), defaulting to the Desktop.
    static func systemScreenshotFolder() -> String {
        if let location = UserDefaults(suiteName: "com.apple.screencapture")?.string(forKey: "location"),
           !location.isEmpty {
            return (location as NSString).expandingTildeInPath
        }
        return FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Desktop").path
    }

    init() {}

    // Tolerate missing keys so older config files keep loading as settings are added.
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let d = Settings()
        accountID = try c.decodeIfPresent(String.self, forKey: .accountID) ?? d.accountID
        accessKeyID = try c.decodeIfPresent(String.self, forKey: .accessKeyID) ?? d.accessKeyID
        secretAccessKey = try c.decodeIfPresent(String.self, forKey: .secretAccessKey) ?? d.secretAccessKey
        bucket = try c.decodeIfPresent(String.self, forKey: .bucket) ?? d.bucket
        publicURL = try c.decodeIfPresent(String.self, forKey: .publicURL) ?? d.publicURL
        watchFolder = try c.decodeIfPresent(String.self, forKey: .watchFolder) ?? d.watchFolder
        uploadScreenshots = try c.decodeIfPresent(Bool.self, forKey: .uploadScreenshots) ?? d.uploadScreenshots
        copyLinkInsteadOfFile = try c.decodeIfPresent(Bool.self, forKey: .copyLinkInsteadOfFile) ?? d.copyLinkInsteadOfFile
        autoInstallUpdates = try c.decodeIfPresent(Bool.self, forKey: .autoInstallUpdates) ?? d.autoInstallUpdates
    }
}

struct Upload: Codable, Identifiable, Equatable {
    enum State: String, Codable { case uploading, done, failed }

    var id = UUID()
    var key: String
    var url: String
    var filename: String
    var localPath: String?
    var date = Date()
    var state: State = .uploading
    var error: String?

    var localFileExists: Bool {
        localPath.map { FileManager.default.fileExists(atPath: $0) } ?? false
    }
}

enum Storage {
    static let folder: URL = {
        let support = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        let url = support.appendingPathComponent("Loft", isDirectory: true)
        // Carry over config and history from before the rename.
        let legacy = support.appendingPathComponent("File", isDirectory: true)
        if !FileManager.default.fileExists(atPath: url.path),
           FileManager.default.fileExists(atPath: legacy.appendingPathComponent("config.json").path) {
            try? FileManager.default.moveItem(at: legacy, to: url)
        }
        try? FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        return url
    }()
    static let configURL = folder.appendingPathComponent("config.json")
    static let historyURL = folder.appendingPathComponent("history.json")

    static func load<T: Decodable>(_ type: T.Type, from url: URL) -> T? {
        guard let data = try? Data(contentsOf: url) else { return nil }
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        return try? decoder.decode(type, from: data)
    }

    static func save<T: Encodable>(_ value: T, to url: URL, privateFile: Bool = false) {
        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .iso8601
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
        guard let data = try? encoder.encode(value) else { return }
        try? data.write(to: url, options: .atomic)
        if privateFile {
            try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: url.path)
        }
    }
}
