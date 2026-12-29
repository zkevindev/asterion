import AppKit
import CoreImage

// A local-only window. The credential arrives via stdin, never in argv,
// the plugin panel's shared messages, an image file or a log.
struct Offer: Decodable {
    let link: String
    let name: String
    let expires: Double
}

func qrImage(_ value: String) -> NSImage? {
    guard let filter = CIFilter(name: "CIQRCodeGenerator") else { return nil }
    filter.setValue(Data(value.utf8), forKey: "inputMessage")
    filter.setValue("M", forKey: "inputCorrectionLevel")
    guard let raw = filter.outputImage else { return nil }
    let image = raw.transformed(by: CGAffineTransform(scaleX: 8, y: 8))
    guard let pixels = CIContext().createCGImage(image, from: image.extent) else { return nil }
    return NSImage(cgImage: pixels, size: image.extent.size)
}

guard let offer = try? JSONDecoder().decode(Offer.self, from: FileHandle.standardInput.readDataToEndOfFile()),
      ["T3 Code", "Orca"].contains(offer.name),
      !offer.link.isEmpty, let qr = qrImage(offer.link) else { exit(1) }
let expiry = Date(timeIntervalSince1970: offer.expires)
guard expiry.timeIntervalSinceNow > 0 else { exit(1) }
if CommandLine.arguments.contains("--check") { exit(0) }
let app = NSApplication.shared
app.setActivationPolicy(.accessory)
let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 404, height: 470),
                      styleMask: [.titled, .closable], backing: .buffered, defer: false)
window.title = "Asterion Bridge · " + offer.name
window.isReleasedWhenClosed = false
window.sharingType = .none
window.center()
func label(_ text: String, _ y: Int, _ size: CGFloat, _ bold: Bool = false) {
    let field = NSTextField(labelWithString: text)
    field.frame = NSRect(x: 10, y: y, width: 384, height: 26)
    field.font = .systemFont(ofSize: size, weight: bold ? .semibold : .regular)
    field.alignment = .center
    field.textColor = bold ? .labelColor : .secondaryLabelColor
    window.contentView?.addSubview(field)
}
label("用 " + offer.name + " 添加此 Mac", 424, 19, true)
label("请让 iPhone 与 Mac 连接同一可信局域网", 393, 13)
let card = NSView(frame: NSRect(x: 40, y: 84, width: 324, height: 324))
card.wantsLayer = true
card.layer?.backgroundColor = NSColor.white.cgColor
card.layer?.cornerRadius = 14
let view = NSImageView(frame: NSRect(x: 20, y: 20, width: 284, height: 284))
view.imageScaling = .scaleProportionallyUpOrDown
view.image = qr
card.addSubview(view)
window.contentView?.addSubview(card)
let fmt = DateFormatter()
fmt.dateFormat = "HH:mm:ss"
label("配对码将在 " + fmt.string(from: expiry) + " 隐藏，请勿分享", 43, 13)
label(offer.name == "Orca" ? "配对后可访问工作区和 Mac 终端" : "配对后可读取会话及发起任务", 18, 12)
let owner = getppid()
let observer = NotificationCenter.default.addObserver(forName: NSWindow.willCloseNotification,
    object: window, queue: .main) { _ in NSApp.terminate(nil) }
Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { _ in
    if getppid() != owner || owner == 1 || Date() >= expiry { NSApp.terminate(nil) }
}
window.makeKeyAndOrderFront(nil)
app.activate(ignoringOtherApps: true)
app.run()
