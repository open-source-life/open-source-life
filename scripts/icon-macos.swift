// Build-only algorithmic responsive macOS icon generator: Euclid Orbits (Reuleaux 3-section pyramid).
// 100% pure circular arcs from Euclid Prop. 1 centers A, B, C; concentric orbit gaps from apex A (gap/R = 10/74).
// No images, network resources or fonts are required.
import AppKit
import Foundation

let output = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
try FileManager.default.createDirectory(at: output, withIntermediateDirectories: true)

let brandBlue = NSColor(srgbRed: 0.0, green: 86.0 / 255.0, blue: 210.0 / 255.0, alpha: 1.0)
let gapRatio: CGFloat = 10.0 / 74.0

func deg(_ center: NSPoint, _ pt: NSPoint) -> CGFloat {
    atan2(pt.y - center.y, pt.x - center.x) * 180.0 / .pi
}

func intersectRightFlank(A: NSPoint, C: NSPoint, R: CGFloat, r: CGFloat) -> NSPoint {
    let dx = A.x - C.x
    let dy = A.y - C.y
    let dist = hypot(dx, dy)
    let a = (R * R - r * r + dist * dist) / (2.0 * dist)
    let h = sqrt(max(0.0, R * R - a * a))
    let mx = C.x + (a * dx) / dist
    let my = C.y + (a * dy) / dist
    let p1 = NSPoint(x: mx + (h * -dy) / dist, y: my + (h * dx) / dist)
    let p2 = NSPoint(x: mx - (h * -dy) / dist, y: my - (h * dx) / dist)
    return p1.x >= p2.x ? p1 : p2
}

for pointSize in [16, 32, 128, 256, 512] {
    for scale in [1, 2] {
        let pixels = pointSize * scale
        let d = CGFloat(pixels)
        let isMicro = pointSize <= 16

        let bitmap = NSBitmapImageRep(
            bitmapDataPlanes: nil, pixelsWide: pixels, pixelsHigh: pixels,
            bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
            colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
        NSGraphicsContext.saveGraphicsState()
        NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: bitmap)

        // Apple HIG squircle canvas (flat solid brand blue)
        let inset = isMicro ? d * 0.05 : d * 0.08
        let bodySize = d - inset * 2.0
        let cornerRadius = bodySize * 0.225
        let bodyRect = NSRect(x: inset, y: inset, width: bodySize, height: bodySize)
        brandBlue.setFill()
        NSBezierPath(roundedRect: bodyRect, xRadius: cornerRadius, yRadius: cornerRadius).fill()

        // Euclid Orbits Reuleaux 3-section pyramid (AppKit y-up coordinates, 100% pure circular arcs)
        let R = d * (isMicro ? 0.62 : 0.56)
        let hTri = R * sqrt(3.0) / 2.0
        let cx = d * 0.5
        let cy = d * 0.5
        let A = NSPoint(x: cx, y: cy + R / 2.0)
        let B = NSPoint(x: cx + R / 2.0, y: A.y - hTri)
        let C = NSPoint(x: cx - R / 2.0, y: A.y - hTri)
        let mirror: (NSPoint) -> NSPoint = { NSPoint(x: 2.0 * cx - $0.x, y: $0.y) }

        let gap = R * gapRatio
        let band = (R - 2.0 * gap) / 3.0
        let r1 = band
        let r2 = band + gap
        let r3 = 2.0 * band + gap
        let r4 = 2.0 * band + 2.0 * gap

        let p1R = intersectRightFlank(A: A, C: C, R: R, r: r1), p1L = mirror(p1R)
        let p2R = intersectRightFlank(A: A, C: C, R: R, r: r2), p2L = mirror(p2R)
        let p3R = intersectRightFlank(A: A, C: C, R: R, r: r3), p3L = mirror(p3R)
        let p4R = intersectRightFlank(A: A, C: C, R: R, r: r4), p4L = mirror(p4R)

        NSColor.white.setFill()

        // Tier 1 (Open — apex)
        let tier1 = NSBezierPath()
        tier1.appendArc(withCenter: C, radius: R, startAngle: deg(C, A), endAngle: deg(C, p1R), clockwise: true)
        tier1.appendArc(withCenter: A, radius: r1, startAngle: deg(A, p1R), endAngle: deg(A, p1L), clockwise: true)
        tier1.appendArc(withCenter: B, radius: R, startAngle: deg(B, p1L), endAngle: deg(B, A), clockwise: true)
        tier1.close()
        tier1.fill()

        // Tier 2 (Source — middle orbit)
        let tier2 = NSBezierPath()
        tier2.appendArc(withCenter: A, radius: r2, startAngle: deg(A, p2L), endAngle: deg(A, p2R), clockwise: false)
        tier2.appendArc(withCenter: C, radius: R, startAngle: deg(C, p2R), endAngle: deg(C, p3R), clockwise: true)
        tier2.appendArc(withCenter: A, radius: r3, startAngle: deg(A, p3R), endAngle: deg(A, p3L), clockwise: true)
        tier2.appendArc(withCenter: B, radius: R, startAngle: deg(B, p3L), endAngle: deg(B, p2L), clockwise: true)
        tier2.close()
        tier2.fill()

        // Tier 3 (Life — base orbit)
        let tier3 = NSBezierPath()
        tier3.appendArc(withCenter: A, radius: r4, startAngle: deg(A, p4L), endAngle: deg(A, p4R), clockwise: false)
        tier3.appendArc(withCenter: C, radius: R, startAngle: deg(C, p4R), endAngle: deg(C, B), clockwise: true)
        tier3.appendArc(withCenter: A, radius: R, startAngle: deg(A, B), endAngle: deg(A, C), clockwise: true)
        tier3.appendArc(withCenter: B, radius: R, startAngle: deg(B, C), endAngle: deg(B, p4L), clockwise: true)
        tier3.close()
        tier3.fill()

        NSGraphicsContext.restoreGraphicsState()
        let suffix = scale == 2 ? "@2x" : ""
        let filename = "icon_\(pointSize)x\(pointSize)\(suffix).png"
        try bitmap.representation(using: .png, properties: [:])!.write(
            to: output.appendingPathComponent(filename))
    }
}
