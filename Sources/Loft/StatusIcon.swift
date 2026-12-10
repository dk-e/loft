import AppKit

/// The Loft mark: an L with a ball lofted above it.
enum StatusIcon {
    enum State { case idle, failed }

    /// `phase` (0..<1) bobs the ball; animate it while uploading.
    static func image(phase: CGFloat = 0, state: State = .idle) -> NSImage {
        let image = NSImage(size: NSSize(width: 18, height: 18), flipped: false) { _ in
            NSColor.black.set()

            let l = NSBezierPath()
            l.move(to: NSPoint(x: 4, y: 16))
            l.line(to: NSPoint(x: 4, y: 5))
            l.curve(to: NSPoint(x: 8, y: 1.8), controlPoint1: NSPoint(x: 4, y: 2.8), controlPoint2: NSPoint(x: 5.6, y: 1.8))
            l.line(to: NSPoint(x: 15, y: 1.8))
            l.lineWidth = 2.6
            l.lineCapStyle = .round
            l.stroke()

            let lift = 1.6 * sin(phase * 2 * .pi)
            let radius: CGFloat = 3.3
            let ball = NSRect(x: 12.8 - radius, y: 12.2 - radius + lift, width: radius * 2, height: radius * 2)
            if state == .failed {
                let ring = NSBezierPath(ovalIn: ball.insetBy(dx: 0.75, dy: 0.75))
                ring.lineWidth = 1.5
                ring.stroke()
            } else {
                NSBezierPath(ovalIn: ball).fill()
            }
            return true
        }
        image.isTemplate = true
        image.accessibilityDescription = "Loft"
        return image
    }
}
