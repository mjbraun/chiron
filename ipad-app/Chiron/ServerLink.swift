import CoreImage.CIFilterBuiltins
import DevRequests
import UIKit

/// One server's setup as a URL, chiron://server?name=&url=&invite=, so
/// that a second device gets it from a QR code rather than a keyboard.
/// The Camera app opens it in Chiron; the scanner in "Add a server" reads
/// the same. The link is the shared package's `SetupLink`; this is
/// Chiron's scheme for it.
extension SetupLink {
    static let chironSchemes = [CaptureInbox.scheme]

    init(name: String, url: String, invite: String = "") {
        self.init(scheme: CaptureInbox.scheme, address: url, invite: invite, name: name)
    }

    init?(chiron url: URL) {
        self.init(url, schemes: Self.chironSchemes)
    }

    init?(chironPasted text: String) {
        self.init(pasted: text, schemes: Self.chironSchemes)
    }
}

/// A QR code of a string, drawn crisp at any size.
enum QRCode {
    static func image(of text: String, side: CGFloat = 512) -> UIImage? {
        let filter = CIFilter.qrCodeGenerator()
        filter.message = Data(text.utf8)
        filter.correctionLevel = "M"
        guard let output = filter.outputImage else { return nil }
        let scale = side / output.extent.width
        let scaled = output.transformed(by: CGAffineTransform(scaleX: scale, y: scale))
        guard let cg = CIContext().createCGImage(scaled, from: scaled.extent) else { return nil }
        return UIImage(cgImage: cg)
    }
}
