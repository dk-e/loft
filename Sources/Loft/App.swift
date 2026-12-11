import AppKit
import Combine
import SwiftUI

@main
struct LoftApp {
    @MainActor private static var delegate: AppDelegate?

    @MainActor static func main() {
        let app = NSApplication.shared
        let delegate = AppDelegate()
        Self.delegate = delegate
        app.delegate = delegate
        app.run()
    }
}

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate, NSPopoverDelegate {
    private let model = AppModel()
    private let updater = Updater()
    private var statusItem: NSStatusItem!
    private let popover = NSPopover()
    private var cancellables: Set<AnyCancellable> = []
    /// When the popover last closed, on the same clock as `NSEvent.timestamp` (seconds since boot).
    private var popoverClosedAt: TimeInterval = 0

    func applicationDidFinishLaunching(_ notification: Notification) {
        NSApp.setActivationPolicy(.accessory)

        statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
        let button = statusItem.button!
        let dropView = StatusDropView(frame: button.bounds)
        dropView.autoresizingMask = [.width, .height]
        dropView.onClick = { [weak self] event in self?.togglePopover(for: event) }
        dropView.onDrop = { [weak self] urls in self?.model.uploadFiles(urls) }
        dropView.onTargeted = { [weak self] targeted in
            guard let self else { return }
            button.highlight(targeted || self.popover.isShown)
        }
        button.addSubview(dropView)

        let host = NSHostingController(rootView: PopoverView().environmentObject(model).environmentObject(updater))
        host.sizingOptions = [.preferredContentSize]
        popover.contentViewController = host
        popover.behavior = .transient
        popover.animates = false
        popover.delegate = self

        model.$activeCount.combineLatest(model.$flash)
            .receive(on: RunLoop.main)
            .sink { [weak self] active, flash in self?.updateIcon(active: active, flash: flash) }
            .store(in: &cancellables)

        model.startWatching()

        updater.autoInstall = { [weak self] in self?.model.settings.autoInstallUpdates ?? false }
        updater.canInstallNow = { [weak self] in
            guard let self else { return false }
            return self.model.activeCount == 0 && !self.popover.isShown
        }
        updater.start()
    }

    private var animationTimer: Timer?
    private var phase: CGFloat = 0

    private func updateIcon(active: Int, flash: AppModel.Flash?) {
        if active > 0 {
            guard animationTimer == nil else { return }
            animationTimer = Timer.scheduledTimer(withTimeInterval: 1.0 / 20, repeats: true) { [weak self] _ in
                MainActor.assumeIsolated {
                    guard let self else { return }
                    self.phase = (self.phase + 0.05).truncatingRemainder(dividingBy: 1)
                    self.statusItem.button?.image = StatusIcon.image(phase: self.phase)
                }
            }
            return
        }
        animationTimer?.invalidate()
        animationTimer = nil
        phase = 0
        statusItem.button?.image = StatusIcon.image(state: flash == .failure ? .failed : .idle)
    }

    private func togglePopover(for event: NSEvent) {
        guard let button = statusItem.button else { return }
        if popover.isShown {
            popover.performClose(nil)
        } else if popoverClosedAt >= event.timestamp {
            // A transient popover dismisses itself on any click outside it, including this click on
            // the menu bar icon. Depending on event ordering that can happen just before this handler
            // runs, so without this check the same click would immediately reopen it.
            return
        } else {
            NSApp.activate(ignoringOtherApps: true)
            popover.show(relativeTo: button.bounds, of: button, preferredEdge: .minY)
            popover.contentViewController?.view.window?.makeKey()
            button.highlight(true)
        }
    }

    func popoverDidClose(_ notification: Notification) {
        popoverClosedAt = ProcessInfo.processInfo.systemUptime
        statusItem.button?.highlight(false)
    }
}

/// Sits on top of the menu bar button: handles clicks and accepts files dropped onto the icon.
final class StatusDropView: NSView {
    var onClick: ((NSEvent) -> Void)?
    var onDrop: (([URL]) -> Void)?
    var onTargeted: ((Bool) -> Void)?

    override init(frame: NSRect) {
        super.init(frame: frame)
        registerForDraggedTypes([.fileURL])
    }

    required init?(coder: NSCoder) { fatalError() }

    override func mouseDown(with event: NSEvent) { onClick?(event) }
    override func rightMouseDown(with event: NSEvent) { onClick?(event) }

    override func draggingEntered(_ sender: NSDraggingInfo) -> NSDragOperation {
        onTargeted?(true)
        return .copy
    }

    override func draggingExited(_ sender: NSDraggingInfo?) {
        onTargeted?(false)
    }

    override func performDragOperation(_ sender: NSDraggingInfo) -> Bool {
        onTargeted?(false)
        let urls = sender.draggingPasteboard.readObjects(forClasses: [NSURL.self],
                                                         options: [.urlReadingFileURLsOnly: true]) as? [URL] ?? []
        guard !urls.isEmpty else { return false }
        onDrop?(urls)
        return true
    }
}
