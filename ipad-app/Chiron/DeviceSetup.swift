import DevRequests
import SwiftUI
import VisionKit

/// A setup code for the selected server, for the Camera app or Chiron's
/// own scanner on another device. The code carries an invite, good once
/// and for a quarter of an hour, and never a key: the device that takes
/// it gets a key of its own, an owner's, so the code is for the reader's
/// own devices and says so.
struct DeviceSetupView: View {
    @EnvironmentObject var library: Library
    @Environment(\.dismiss) private var dismiss
    @State private var link: SetupLink?
    @State private var failed = false

    var body: some View {
        NavigationStack {
            VStack(spacing: 24) {
                if let link, let image = QRCode.image(of: link.asURL.absoluteString) {
                    Image(uiImage: image)
                        .resizable()
                        .interpolation(.none)
                        .scaledToFit()
                        .frame(maxWidth: 320)
                        .padding(16)
                        .background(.white, in: .rect(cornerRadius: 22))
                        .accessibilityLabel("Setup code for \(link.name)")
                    VStack(spacing: 6) {
                        Text(link.name).font(Typography.sans(20, weight: .semibold))
                        Text(link.address).font(.footnote.monospaced()).foregroundStyle(.secondary)
                    }
                    Text("On your other device, point the Camera at this code and open it in Chiron, or use \"Scan a code\" under Add a server. A Mac cannot scan: copy the link, and paste it there instead.")
                        .font(.callout)
                        .multilineTextAlignment(.center)
                    Button("Copy link") { UIPasteboard.general.url = link.asURL }
                    Text(link.invite.isEmpty
                         ? "This server asks for no key."
                         : "The code lets one device in, once, within 15 minutes. That device can do everything this one can, so show it to your own devices only.")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                } else if failed {
                    Text("The server gave no code. Only a device let in for everything hands one out.")
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                } else if library.sync.servers.selected == nil {
                    Text("Select a server first.").foregroundStyle(.secondary)
                } else {
                    ProgressView()
                }
            }
            .padding(24)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .navigationTitle("Set up another device")
            .toolbarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") { dismiss() }
                }
            }
        }
        .task { await makeLink() }
    }

    /// A server with nothing held for it asks for nothing, and its code
    /// is its address; any other gives an invite for an owner's device.
    private func makeLink() async {
        guard let s = library.sync.servers.selected else { return }
        guard Credentials.token(for: s.id) != nil else {
            link = SetupLink(name: s.name, url: s.url)
            return
        }
        do {
            let invite = try await library.access.invite(user: nil, scopes: [SpriteAccess.ownerScope])
            link = SetupLink(name: s.name, url: s.url, invite: invite.code)
        } catch {
            failed = true
        }
    }
}

/// The camera, looking for one setup code. Calls back with the link the
/// first time a chiron://server code is in view.
struct CodeScanner: View {
    let found: (SetupLink) -> Void
    @Environment(\.dismiss) private var dismiss

    /// Whether this device can read a code at all. VisionKit's scanner is
    /// not built for the Mac, where the link arrives by paste.
    static var available: Bool {
#if targetEnvironment(macCatalyst)
        false
#else
        DataScannerViewController.isSupported && DataScannerViewController.isAvailable
#endif
    }

    var body: some View {
        NavigationStack {
            Group {
                if Self.available {
                    ScannerView(found: found)
                        .ignoresSafeArea()
                } else {
                    Text("Scanning needs a camera. Type the server in instead, or open the code with the Camera app.")
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                        .padding()
                }
            }
            .navigationTitle("Scan a code")
            .toolbarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
            }
        }
    }
}

#if targetEnvironment(macCatalyst)
private struct ScannerView: View {
    let found: (SetupLink) -> Void
    var body: some View { EmptyView() }
}
#else
private struct ScannerView: UIViewControllerRepresentable {
    let found: (SetupLink) -> Void

    func makeUIViewController(context: Context) -> DataScannerViewController {
        let scanner = DataScannerViewController(
            recognizedDataTypes: [.barcode(symbologies: [.qr])],
            qualityLevel: .balanced,
            isHighlightingEnabled: true)
        scanner.delegate = context.coordinator
        return scanner
    }

    func updateUIViewController(_ scanner: DataScannerViewController, context: Context) {
        if !scanner.isScanning { try? scanner.startScanning() }
    }

    func makeCoordinator() -> Coordinator { Coordinator(found: found) }

    final class Coordinator: NSObject, DataScannerViewControllerDelegate {
        let found: (SetupLink) -> Void
        private var done = false
        init(found: @escaping (SetupLink) -> Void) { self.found = found }

        func dataScanner(_ scanner: DataScannerViewController, didAdd added: [RecognizedItem], allItems: [RecognizedItem]) {
            guard !done else { return }
            for item in added {
                if case .barcode(let code) = item, let text = code.payloadStringValue,
                   let link = SetupLink(chironPasted: text) {
                    done = true
                    scanner.stopScanning()
                    found(link)
                    return
                }
            }
        }
    }
}
#endif
