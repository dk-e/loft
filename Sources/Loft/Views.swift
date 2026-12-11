import ServiceManagement
import SwiftUI
import UniformTypeIdentifiers

struct PopoverView: View {
    @EnvironmentObject private var model: AppModel
    @State private var showSettings = false

    var body: some View {
        VStack(spacing: 0) {
            header
            Divider()
            if showSettings {
                SettingsView { showSettings = false }
            } else {
                content
            }
        }
        .frame(width: 340)
    }

    private var header: some View {
        HStack(spacing: 8) {
            Text(showSettings ? "Settings" : "Loft").font(.headline)
            if let toast = model.toast {
                Text(toast)
                    .font(.caption.weight(.medium))
                    .padding(.horizontal, 7).padding(.vertical, 2)
                    .background(Capsule().fill(Color.accentColor.opacity(0.15)))
                    .foregroundStyle(Color.accentColor)
                    .transition(.opacity)
            }
            Spacer()
            if model.activeCount > 0 {
                ProgressView().controlSize(.small)
            }
            Button { showSettings.toggle() } label: {
                Image(systemName: showSettings ? "xmark" : "gearshape")
            }
            .buttonStyle(.borderless)
            .help(showSettings ? "Close settings" : "Settings")
        }
        .padding(.horizontal, 14)
        .frame(height: 40)
        .animation(.easeOut(duration: 0.15), value: model.toast)
    }

    private var content: some View {
        VStack(spacing: 0) {
            if !model.settings.isConfigured {
                Button { showSettings = true } label: {
                    Label("Add your R2 keys in Settings to start uploading", systemImage: "key")
                        .font(.callout)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .buttonStyle(.borderless)
                .padding(.horizontal, 14).padding(.top, 10)
            }

            UpdateBanner()

            DropZone().padding(12)

            if model.uploads.isEmpty {
                Text("Screenshots and dropped files show up here.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .padding(.bottom, 24)
            } else {
                ScrollView {
                    LazyVStack(spacing: 2) {
                        ForEach(model.uploads) { UploadRow(item: $0) }
                    }
                    .padding(.horizontal, 6)
                    .padding(.bottom, 6)
                }
                .frame(height: min(CGFloat(model.uploads.count) * 54 + 8, 380))
            }

            Divider()
            HStack {
                if !model.uploads.isEmpty {
                    Button("Clear list") { model.clearHistory() }
                }
                Spacer()
                Button("Quit") { NSApp.terminate(nil) }
            }
            .buttonStyle(.borderless)
            .font(.callout)
            .foregroundStyle(.secondary)
            .padding(.horizontal, 14)
            .frame(height: 34)
        }
    }
}

private struct DropZone: View {
    @EnvironmentObject private var model: AppModel
    @State private var targeted = false

    var body: some View {
        RoundedRectangle(cornerRadius: 10)
            .fill(targeted ? Color.accentColor.opacity(0.12) : Color.primary.opacity(0.03))
            .overlay(
                RoundedRectangle(cornerRadius: 10)
                    .strokeBorder(style: StrokeStyle(lineWidth: 1.5, dash: [5, 4]))
                    .foregroundStyle(targeted ? Color.accentColor : Color.secondary.opacity(0.45))
            )
            .overlay(
                VStack(spacing: 4) {
                    Image(systemName: "tray.and.arrow.up").font(.title2)
                    Text("Drop files here or click to choose").font(.callout)
                }
                .foregroundStyle(targeted ? Color.accentColor : .secondary)
            )
            .frame(height: 76)
            .contentShape(Rectangle())
            .onTapGesture(perform: choose)
            .onDrop(of: [.fileURL], isTargeted: $targeted) { providers in
                for provider in providers {
                    _ = provider.loadObject(ofClass: URL.self) { url, _ in
                        guard let url else { return }
                        Task { @MainActor in model.uploadFiles([url]) }
                    }
                }
                return true
            }
    }

    private func choose() {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = true
        panel.canChooseDirectories = false
        panel.prompt = "Upload"
        NSApp.activate(ignoringOtherApps: true)
        if panel.runModal() == .OK {
            model.uploadFiles(panel.urls)
        }
    }
}

private struct UploadRow: View {
    @EnvironmentObject private var model: AppModel
    let item: Upload
    @State private var hovering = false

    var body: some View {
        HStack(spacing: 10) {
            Thumbnail(item: item)
                .frame(width: 40, height: 40)
                .clipShape(RoundedRectangle(cornerRadius: 6))
                .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Color.primary.opacity(0.08)))

            VStack(alignment: .leading, spacing: 2) {
                Text(item.filename)
                    .font(.system(size: 12, weight: .medium))
                    .lineLimit(1)
                    .truncationMode(.middle)
                subtitle
                    .font(.system(size: 11))
                    .lineLimit(1)
                    .truncationMode(.tail)
            }

            Spacer(minLength: 4)
            actions
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 6)
        .background(RoundedRectangle(cornerRadius: 8).fill(hovering ? Color.primary.opacity(0.07) : .clear))
        .contentShape(Rectangle())
        .onHover { hovering = $0 }
        .onTapGesture { if item.state == .done { model.copyLink(item) } }
        .help(item.state == .failed ? (item.error ?? "") : "Click to copy \(item.url)")
        .contextMenu { menu }
    }

    @ViewBuilder private var subtitle: some View {
        switch item.state {
        case .uploading:
            Text("Uploading…").foregroundStyle(.secondary)
        case .failed:
            Text(item.error ?? "Failed").foregroundStyle(.red)
        case .done:
            Text("\(Self.relative(item.date)) · \(item.key)").foregroundStyle(.secondary)
        }
    }

    @ViewBuilder private var actions: some View {
        switch item.state {
        case .uploading:
            ProgressView().controlSize(.small)
        case .failed:
            iconButton("arrow.clockwise", help: "Retry") { model.retry(item) }
        case .done:
            if hovering {
                HStack(spacing: 2) {
                    if item.localFileExists {
                        iconButton("doc.on.doc", help: "Copy file") { model.copyFile(item) }
                    }
                    iconButton("link", help: "Copy link") { model.copyLink(item) }
                }
            }
        }
    }

    @ViewBuilder private var menu: some View {
        if item.state == .done {
            Button("Copy Link") { model.copyLink(item) }
        }
        if item.localFileExists {
            Button("Copy File") { model.copyFile(item) }
        }
        if item.state == .done {
            Button("Open in Browser") { model.open(item) }
        }
        if item.localFileExists {
            Button("Show in Finder") { model.revealInFinder(item) }
        }
        if item.state == .failed {
            Button("Retry Upload") { model.retry(item) }
        }
        Divider()
        Button("Remove from List") { model.remove(item) }
        if item.state == .done {
            Button("Delete from Bucket", role: .destructive) { model.deleteFromBucket(item) }
        }
    }

    private func iconButton(_ symbol: String, help: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: symbol)
                .frame(width: 24, height: 24)
                .contentShape(Rectangle())
        }
        .buttonStyle(.borderless)
        .help(help)
    }

    private static func relative(_ date: Date) -> String {
        if Date().timeIntervalSince(date) < 60 { return "just now" }
        let formatter = RelativeDateTimeFormatter()
        formatter.unitsStyle = .abbreviated
        return formatter.localizedString(for: date, relativeTo: Date())
    }
}

private struct Thumbnail: View {
    let item: Upload

    var body: some View {
        if let path = item.localPath, let image = Thumbnails.image(for: path) {
            Image(nsImage: image).resizable().scaledToFill()
        } else if item.state == .done, FileUtil.isImage(item.key), let url = URL(string: item.url) {
            AsyncImage(url: url) { image in
                image.resizable().scaledToFill()
            } placeholder: {
                placeholder
            }
        } else {
            placeholder
        }
    }

    private var placeholder: some View {
        ZStack {
            Color.primary.opacity(0.06)
            Image(systemName: "doc").foregroundStyle(.secondary)
        }
    }
}

/// Shown above the drop zone when a newer release is waiting to be installed.
private struct UpdateBanner: View {
    @EnvironmentObject private var updater: Updater

    var body: some View {
        switch updater.state {
        case .available(let release):
            HStack(spacing: 8) {
                Image(systemName: "arrow.down.circle.fill").foregroundStyle(Color.accentColor)
                Text("Loft \(release.version) is available").font(.callout)
                Spacer()
                Button("Install") { updater.install(release) }.controlSize(.small)
            }
            .padding(.horizontal, 14).padding(.top, 10)
        case .installing(let release):
            HStack(spacing: 8) {
                ProgressView().controlSize(.small)
                Text("Installing Loft \(release.version)…").font(.callout).foregroundStyle(.secondary)
                Spacer()
            }
            .padding(.horizontal, 14).padding(.top, 10)
        default:
            EmptyView()
        }
    }
}

/// Current version, update status and the matching action, for the Settings screen.
private struct UpdateStatus: View {
    @EnvironmentObject private var updater: Updater

    var body: some View {
        HStack(spacing: 8) {
            Text(message)
                .font(.callout)
                .foregroundStyle(isError ? Color.red : Color.secondary)
                .lineLimit(2)
                .help(message)
            Spacer()
            switch updater.state {
            case .checking, .installing:
                ProgressView().controlSize(.small)
            case .available(let release):
                Button("Install") { updater.install(release) }.controlSize(.small)
            default:
                Button("Check Now") { Task { await updater.check(userInitiated: true) } }.controlSize(.small)
            }
        }
    }

    private var isError: Bool {
        if case .failed = updater.state { return true }
        return false
    }

    private var message: String {
        let current = "Loft \(Updater.currentVersion)"
        switch updater.state {
        case .idle: return current
        case .checking: return "\(current) · Checking…"
        case .upToDate: return "\(current) · Up to date"
        case .available(let release): return "Loft \(release.version) is available"
        case .installing(let release): return "Installing Loft \(release.version)…"
        case .failed(let error): return error
        }
    }
}

private struct SettingsView: View {
    @EnvironmentObject private var model: AppModel
    var done: () -> Void
    @State private var launchAtLogin = SMAppService.mainApp.status == .enabled

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            section("Cloudflare R2") {
                Grid(alignment: .leading, horizontalSpacing: 10, verticalSpacing: 8) {
                    row("Account ID") { TextField("", text: $model.settings.accountID) }
                    row("Access key") { TextField("", text: $model.settings.accessKeyID) }
                    row("Secret") { SecureField("", text: $model.settings.secretAccessKey) }
                    row("Bucket") { TextField("", text: $model.settings.bucket) }
                    row("Public URL") { TextField("https://files.example.com", text: $model.settings.publicURL) }
                }
                .textFieldStyle(.roundedBorder)
            }

            section("Screenshots") {
                Toggle("Upload new screenshots", isOn: $model.settings.uploadScreenshots)
                HStack {
                    Text(displayPath(model.settings.watchFolder))
                        .font(.callout)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .truncationMode(.head)
                    Spacer()
                    Button("Change…", action: chooseFolder).controlSize(.small)
                }
            }

            section("Clipboard") {
                Toggle("Copy link instead of file", isOn: $model.settings.copyLinkInsteadOfFile)
                Text(model.settings.copyLinkInsteadOfFile
                     ? "The link is copied once the upload finishes."
                     : "New screenshots are copied as files. Copy links from the list.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            section("Updates") {
                Toggle("Install updates automatically", isOn: $model.settings.autoInstallUpdates)
                UpdateStatus()
            }

            Toggle("Open at login", isOn: $launchAtLogin)
                .onChange(of: launchAtLogin) { _, enabled in
                    do {
                        if enabled { try SMAppService.mainApp.register() } else { try SMAppService.mainApp.unregister() }
                    } catch {
                        launchAtLogin = SMAppService.mainApp.status == .enabled
                    }
                }

            HStack {
                Spacer()
                Button("Done", action: done).keyboardShortcut(.defaultAction)
            }
        }
        .toggleStyle(.switch)
        .padding(14)
    }

    private func section<Content: View>(_ title: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title).font(.caption.weight(.semibold)).foregroundStyle(.secondary).textCase(.uppercase)
            content()
        }
    }

    private func row<Field: View>(_ label: String, @ViewBuilder field: () -> Field) -> some View {
        GridRow {
            Text(label).font(.callout).gridColumnAlignment(.trailing)
            field()
        }
    }

    private func displayPath(_ path: String) -> String {
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        return path.hasPrefix(home) ? "~" + path.dropFirst(home.count) : path
    }

    private func chooseFolder() {
        let panel = NSOpenPanel()
        panel.canChooseFiles = false
        panel.canChooseDirectories = true
        panel.directoryURL = URL(fileURLWithPath: model.settings.watchFolder)
        panel.prompt = "Watch Folder"
        NSApp.activate(ignoringOtherApps: true)
        if panel.runModal() == .OK, let url = panel.url {
            model.settings.watchFolder = url.path
        }
    }
}
