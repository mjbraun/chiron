import DevRequests
import XCTest
@testable import Chiron

/// A server's setup travels to another device as a chiron://server URL,
/// in a QR code: the name, the address and an invite to trade for the
/// device's own key, and nothing the other device has to type. The link
/// itself is the shared package's and is tested there.
@MainActor
final class ServerLinkTests: XCTestCase {
    func testALinkIsChironsOwnScheme() throws {
        let link = SetupLink(name: "sprite", url: "https://chiron.example", invite: "c0de")
        XCTAssertEqual(link.asURL.scheme, "chiron")
        XCTAssertEqual(try XCTUnwrap(SetupLink(chiron: link.asURL)), link)
        XCTAssertEqual(SetupLink(chironPasted: "  \(link.asURL.absoluteString)\n"), link)
        XCTAssertNil(SetupLink(chiron: URL(string: "chiron://capture/abc")!))
        XCTAssertNil(SetupLink(chiron: URL(string: "stylish://server?url=https://chiron.example&invite=c0de")!), "another app's link")
    }

    private func store() -> ServerStore {
        let suite = "test-\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite)!
        addTeardownBlock { defaults.removePersistentDomain(forName: suite) }
        return ServerStore(defaults: defaults)
    }

    func testAdoptingALinkAddsAndSelectsTheServerAndHoldsNothingForItYet() {
        let store = store()
        let s = store.adopt(SetupLink(name: "sprite", url: "https://chiron.example", invite: "c0de"))
        XCTAssertEqual(store.servers.map(\.url), ["https://chiron.example"])
        XCTAssertEqual(store.selectedID, s.id)
        XCTAssertEqual(s.name, "sprite")
        XCTAssertNil(Credentials.token(for: s.id), "the invite is traded with the server, not kept")
        store.delete(s)
    }

    func testAdoptingTheSameAddressAgainUpdatesRatherThanDuplicates() {
        let store = store()
        let first = store.adopt(SetupLink(name: "sprite", url: "https://chiron.example"))
        Credentials.setToken("dev_mine", for: first.id)
        let again = store.adopt(SetupLink(name: "", url: "https://chiron.example", invite: "c0de"))
        XCTAssertEqual(again.id, first.id)
        XCTAssertEqual(store.servers.count, 1)
        XCTAssertEqual(store.servers.first?.name, "sprite", "an unnamed link keeps the name it had")
        XCTAssertEqual(Credentials.token(for: first.id), "dev_mine", "what the device holds stays until the invite is traded")
        store.delete(first)
    }

    func testTheCodeRenders() {
        XCTAssertNotNil(QRCode.image(of: "chiron://server?url=http://x"))
    }
}
