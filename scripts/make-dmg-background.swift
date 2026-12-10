// Renders the DMG window background at 1x and 2x.
// Usage: swift scripts/make-dmg-background.swift out-dir
// Layout must match scripts/dmg-settings.py (640x400 window, icons at x=160 and x=480, y=190).
import AppKit

let width: CGFloat = 640, height: CGFloat = 400
let outDir = URL(fileURLWithPath: CommandLine.arguments.count > 1 ? CommandLine.arguments[1] : ".")

func rgb(_ r: CGFloat, _ g: CGFloat, _ b: CGFloat, _ a: CGFloat = 1) -> NSColor {
    NSColor(srgbRed: r / 255, green: g / 255, blue: b / 255, alpha: a)
}

func render(scale: CGFloat) -> Data {
    let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(width * scale), pixelsHigh: Int(height * scale),
                               bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
                               colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    rep.size = NSSize(width: width, height: height)
    NSGraphicsContext.saveGraphicsState()
    let context = NSGraphicsContext(bitmapImageRep: rep)!
    NSGraphicsContext.current = context
    // Work in top-left coordinates, like Finder's icon positions.
    let cg = context.cgContext
    cg.translateBy(x: 0, y: height)
    cg.scaleBy(x: 1, y: -1)

    // Soft dusk wash: pale lavender at the top fading to warm white.
    let bounds = NSRect(x: 0, y: 0, width: width, height: height)
    NSGradient(colors: [rgb(236, 232, 248), rgb(250, 247, 244)])!.draw(in: bounds, angle: 90)

    // Faint sun glow behind the arc's apex.
    let apex = NSPoint(x: 320, y: 96.5)
    NSGradient(colors: [rgb(255, 176, 90, 0.28), rgb(255, 176, 90, 0)])!
        .draw(fromCenter: apex, radius: 0, toCenter: apex, radius: 130, options: [])

    // The lob: a dotted arc from the app over to Applications, ending in an arrowhead.
    let start = NSPoint(x: 232, y: 176), end = NSPoint(x: 404, y: 176)
    let cp1 = NSPoint(x: 262, y: 70), cp2 = NSPoint(x: 378, y: 70)
    let arc = NSBezierPath()
    arc.move(to: start)
    arc.curve(to: end, controlPoint1: cp1, controlPoint2: cp2)
    let ink = rgb(92, 76, 160, 0.6)
    ink.setStroke()
    ink.setFill()
    // Stop the dots short of the tip so they don't crowd the arrowhead.
    NSGraphicsContext.saveGraphicsState()
    NSBezierPath(rect: NSRect(x: 0, y: 0, width: end.x - 5, height: height)).addClip()
    arc.lineWidth = 3.2
    arc.lineCapStyle = .round
    arc.setLineDash([0.1, 9.5], count: 2, phase: 0)
    arc.stroke()
    NSGraphicsContext.restoreGraphicsState()

    let angle = atan2(end.y - cp2.y, end.x - cp2.x)
    func point(_ distance: CGFloat, _ offset: CGFloat) -> NSPoint {
        NSPoint(x: end.x + distance * cos(angle) - offset * sin(angle), y: end.y + distance * sin(angle) + offset * cos(angle))
    }
    let head = NSBezierPath()
    head.move(to: point(4, 0))
    head.line(to: point(-9, 6.5))
    head.line(to: point(-6, 0))
    head.line(to: point(-9, -6.5))
    head.close()
    head.lineJoinStyle = .round
    head.lineWidth = 1.5
    head.fill()
    head.stroke()

    // The ball at the top of its flight.
    let r: CGFloat = 11
    let ball = NSBezierPath(ovalIn: NSRect(x: apex.x - r, y: apex.y - r, width: 2 * r, height: 2 * r))
    NSGraphicsContext.saveGraphicsState()
    let glow = NSShadow()
    glow.shadowColor = rgb(255, 150, 60, 0.55)
    glow.shadowBlurRadius = 14
    glow.set()
    rgb(255, 168, 77).setFill()
    ball.fill()
    NSGraphicsContext.restoreGraphicsState()
    NSGradient(colors: [rgb(255, 217, 140), rgb(255, 140, 69)])!.draw(in: ball, angle: 120)

    // Hint text.
    let style = NSMutableParagraphStyle()
    style.alignment = .center
    let text = NSAttributedString(string: "Drag Loft into Applications", attributes: [
        .font: NSFont.systemFont(ofSize: 13, weight: .medium),
        .foregroundColor: rgb(60, 56, 80, 0.55),
        .paragraphStyle: style,
    ])
    NSGraphicsContext.saveGraphicsState()
    cg.translateBy(x: 0, y: height)
    cg.scaleBy(x: 1, y: -1)
    text.draw(in: NSRect(x: 0, y: 42, width: width, height: 20))
    NSGraphicsContext.restoreGraphicsState()

    NSGraphicsContext.restoreGraphicsState()
    return rep.representation(using: .png, properties: [:])!
}

try! render(scale: 1).write(to: outDir.appendingPathComponent("background.png"))
try! render(scale: 2).write(to: outDir.appendingPathComponent("background@2x.png"))
