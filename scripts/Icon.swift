import AppKit
import Foundation

// Draw at the target pixel density so the mark remains crisp in Finder and Dock.
let directory = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
let paper = NSColor(srgbRed: 0.99, green: 0.99, blue: 0.96, alpha: 1)
let green = NSColor(srgbRed: 0.08, green: 0.43, blue: 0.35, alpha: 1)
let orange = NSColor(srgbRed: 0.96, green: 0.60, blue: 0.39, alpha: 1)

func render(_ pixels: Int) throws -> Data {
    let bitmap = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: pixels, pixelsHigh: pixels,
        bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
        colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    NSGraphicsContext.saveGraphicsState()
    defer { NSGraphicsContext.restoreGraphicsState() }
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: bitmap)
    let scale = CGFloat(pixels) / 1024
    NSGraphicsContext.current?.cgContext.scaleBy(x: scale, y: scale)

    let tile = NSBezierPath(roundedRect: NSRect(x: 98, y: 98, width: 828, height: 828), xRadius: 188, yRadius: 188)
    NSGraphicsContext.saveGraphicsState()
    let shadow = NSShadow()
    shadow.shadowOffset = NSSize(width: 0, height: -11)
    shadow.shadowBlurRadius = 20
    shadow.shadowColor = NSColor.black.withAlphaComponent(0.24)
    shadow.set()
    paper.setFill()
    tile.fill()
    NSGraphicsContext.restoreGraphicsState()
    NSGradient(starting: .white, ending: NSColor(srgbRed: 0.934, green: 0.96, blue: 0.924, alpha: 1))?.draw(in: tile, angle: -90)
    let back = NSBezierPath(roundedRect: NSRect(x: 461, y: 477, width: 346, height: 305), xRadius: 105, yRadius: 105)
    back.move(to: NSPoint(x: 675, y: 490))
    back.line(to: NSPoint(x: 806, y: 590))
    back.line(to: NSPoint(x: 806, y: 455))
    back.curve(to: NSPoint(x: 763, y: 434), controlPoint1: NSPoint(x: 806, y: 425), controlPoint2: NSPoint(x: 785, y: 416))
    back.close()
    orange.setFill()
    back.fill()
    let front = NSBezierPath()
    front.move(to: NSPoint(x: 217, y: 270))
    front.line(to: NSPoint(x: 217, y: 518))
    front.curve(to: NSPoint(x: 390, y: 695), controlPoint1: NSPoint(x: 217, y: 626), controlPoint2: NSPoint(x: 283, y: 695))
    front.line(to: NSPoint(x: 508, y: 695))
    front.curve(to: NSPoint(x: 688, y: 518), controlPoint1: NSPoint(x: 620, y: 695), controlPoint2: NSPoint(x: 688, y: 626))
    front.curve(to: NSPoint(x: 508, y: 310), controlPoint1: NSPoint(x: 688, y: 376), controlPoint2: NSPoint(x: 625, y: 310))
    front.line(to: NSPoint(x: 371, y: 310))
    front.line(to: NSPoint(x: 268, y: 242))
    front.curve(to: NSPoint(x: 217, y: 270), controlPoint1: NSPoint(x: 248, y: 228), controlPoint2: NSPoint(x: 217, y: 237))
    front.close()
    paper.setStroke()
    front.lineWidth = 60
    front.stroke()
    green.setFill()
    front.fill()
    paper.setFill()
    for x in [367, 498] {
        NSBezierPath(roundedRect: NSRect(x: x, y: 462, width: 49, height: 94), xRadius: 25, yRadius: 25).fill()
    }
    return bitmap.representation(using: .png, properties: [:])!
}
for size in [16, 32, 128, 256, 512] {
    for density in 1...2 {
        let suffix = density == 1 ? "" : "@2x"
        let filename = "icon_\(size)x\(size)\(suffix).png"
        try render(size * density).write(to: directory.appendingPathComponent(filename))
    }
}
