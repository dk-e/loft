// Renders the 1024px app icon PNG: swift scripts/make-icon.swift out.png
import AppKit
let size: CGFloat = 1024
let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: 1024, pixelsHigh: 1024, bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
NSGraphicsContext.saveGraphicsState()
NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
let tile = NSRect(x: 100, y: 100, width: 824, height: 824)
let shape = NSBezierPath(roundedRect: tile, xRadius: 185, yRadius: 185)
// Drop shadow
NSGraphicsContext.saveGraphicsState()
let sh = NSShadow(); sh.shadowColor = NSColor.black.withAlphaComponent(0.3); sh.shadowBlurRadius = 24; sh.shadowOffset = NSSize(width: 0, height: -10); sh.set()
NSColor.black.setFill(); shape.fill()
NSGraphicsContext.restoreGraphicsState()
// Dusk sky gradient
NSGraphicsContext.saveGraphicsState(); shape.addClip()
NSGradient(colors: [NSColor(srgbRed: 0.10, green: 0.11, blue: 0.24, alpha: 1), NSColor(srgbRed: 0.23, green: 0.20, blue: 0.47, alpha: 1), NSColor(srgbRed: 0.55, green: 0.36, blue: 0.62, alpha: 1)],
           atLocations: [0, 0.6, 1], colorSpace: .sRGB)!.draw(in: tile, angle: 90)
// Mark, mapped from the 18pt glyph into the tile
let k: CGFloat = 33, ox: CGFloat = 512 - 9.5 * k, oy: CGFloat = 512 - 9 * k
func P(_ x: CGFloat, _ y: CGFloat) -> NSPoint { NSPoint(x: ox + x * k, y: oy + y * k) }
let l = NSBezierPath()
l.move(to: P(4, 16)); l.line(to: P(4, 5)); l.curve(to: P(8, 1.8), controlPoint1: P(4, 2.8), controlPoint2: P(5.6, 1.8)); l.line(to: P(15, 1.8))
l.lineWidth = 2.6 * k; l.lineCapStyle = .round
NSColor.white.setStroke(); l.stroke()
// Glowing ball
let c = P(12.8, 12.2), r = 3.3 * k
NSGraphicsContext.saveGraphicsState()
let glow = NSShadow(); glow.shadowColor = NSColor(srgbRed: 1, green: 0.72, blue: 0.35, alpha: 0.75); glow.shadowBlurRadius = 70; glow.set()
NSColor(srgbRed: 1, green: 0.66, blue: 0.30, alpha: 1).setFill()
NSBezierPath(ovalIn: NSRect(x: c.x - r, y: c.y - r, width: 2 * r, height: 2 * r)).fill()
NSGraphicsContext.restoreGraphicsState()
NSGradient(colors: [NSColor(srgbRed: 1, green: 0.85, blue: 0.55, alpha: 1), NSColor(srgbRed: 1, green: 0.55, blue: 0.27, alpha: 1)])!
    .draw(in: NSBezierPath(ovalIn: NSRect(x: c.x - r, y: c.y - r, width: 2 * r, height: 2 * r)), angle: -60)
NSGraphicsContext.restoreGraphicsState()
NSGraphicsContext.restoreGraphicsState()
try! rep.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: CommandLine.arguments[1]))
