import XCTest
@testable import Chiron

/// The transport's second tries: a request the sprite was not up for
/// goes again; one the server answered, or that timed out, does not.
@MainActor
final class SyncTests: XCTestCase {
    private final class Tally { var tries = 0 }

    func testARequestTheSpriteWasNotUpForGoesAgain() async throws {
        let t = Tally()
        let got: Int = try await Sync.retrying(pauses: [0, 0, 0]) {
            t.tries += 1
            if t.tries < 3 { throw URLError(.cannotConnectToHost) }
            return 7
        }
        XCTAssertEqual(got, 7)
        XCTAssertEqual(t.tries, 3, "refused twice, then through")
    }

    func testAGateStillWaitingForItsServerGoesAgain() async throws {
        let t = Tally()
        let got: String = try await Sync.retrying(pauses: [0, 0, 0]) {
            t.tries += 1
            if t.tries == 1 { throw ServiceError.status(502) }
            if t.tries == 2 { throw ServiceError.status(503) }
            return "up"
        }
        XCTAssertEqual(got, "up")
        XCTAssertEqual(t.tries, 3)
    }

    func testARequestTheServerAnsweredDoesNotGoAgain() async {
        for failure in [ServiceError.status(400), ServiceError.status(409), ServiceError.status(500)] {
            let t = Tally()
            do {
                let _: Int = try await Sync.retrying(pauses: [0, 0, 0]) { t.tries += 1; throw failure }
                XCTFail("the failure should have come through")
            } catch {}
            XCTAssertEqual(t.tries, 1, "the server said no; asking again would not change its mind")
        }
    }

    /// A timeout may mean the server took the request and is still on
    /// it; sending it again could do the work twice.
    func testATimeoutDoesNotGoAgain() async {
        let t = Tally()
        do {
            let _: Int = try await Sync.retrying(pauses: [0, 0, 0]) { t.tries += 1; throw URLError(.timedOut) }
            XCTFail("the timeout should have come through")
        } catch {}
        XCTAssertEqual(t.tries, 1)
    }

    /// On the sprite everything of Chiron's is under its name, the book
    /// server's routes and its change requests and builds alike; what the
    /// sprite keeps for every app stays at the root. A book server
    /// reached with no gate before it has no prefix to take off.
    func testChironsRoutesAreUnderItsNameAndTheSpritesOwnAtTheRoot() {
        XCTAssertEqual(Sync.route("/subjects", under: "/chiron"), "/chiron/subjects")
        XCTAssertEqual(Sync.route("/state?subject=ai", under: "/chiron"), "/chiron/state?subject=ai")
        XCTAssertEqual(Sync.route("/dev/requests", under: "/chiron"), "/chiron/dev/requests")
        XCTAssertEqual(Sync.route("/builds/latest", under: "/chiron"), "/chiron/builds/latest")
        XCTAssertEqual(Sync.route("/authors", under: "/chiron"), "/chiron/authors", "only the whole first segment counts")
        XCTAssertEqual(Sync.route("/auth/me", under: "/chiron"), "/auth/me")
        XCTAssertEqual(Sync.route("/oauth/grants/g1", under: "/chiron"), "/oauth/grants/g1")
        XCTAssertEqual(Sync.route("/ssh", under: "/chiron"), "/ssh")
        XCTAssertEqual(Sync.route("/subjects", under: ""), "/subjects")
    }

    func testTheTriesRunOut() async {
        let t = Tally()
        do {
            let _: Int = try await Sync.retrying(pauses: [0, 0]) { t.tries += 1; throw URLError(.cannotConnectToHost) }
            XCTFail("the last refusal should have come through")
        } catch let e as URLError {
            XCTAssertEqual(e.code, .cannotConnectToHost)
        } catch {
            XCTFail("the last refusal comes through as it was: \(error)")
        }
        XCTAssertEqual(t.tries, 3, "one try per pause, and one more")
    }
}

/// A server on the other end of the shared session, answering by path.
/// The badge turned orange on a 404 (the requests card asking for a
/// build that does not exist yet, every fifteen seconds), and green again
/// at the next health probe: an answer of any status is the server there.
private final class StubServer: URLProtocol {
    static let host = "stub.test"
    static let answers: [String: (Int, String)] = [
        "/chiron/health": (200, #"{"ok":true,"llm":{"connected":true}}"#),
        "/chiron/builds/latest": (404, #"{"error":"no build yet"}"#),
    ]

    override class func canInit(with request: URLRequest) -> Bool { request.url?.host == host }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func stopLoading() {}

    override func startLoading() {
        guard let url = request.url, let client else { return }
        let (code, body) = Self.answers[url.path] ?? (404, #"{"error":"not here"}"#)
        let resp = HTTPURLResponse(url: url, statusCode: code, httpVersion: nil,
                                   headerFields: ["Content-Type": "application/json"])!
        client.urlProtocol(self, didReceive: resp, cacheStoragePolicy: .notAllowed)
        client.urlProtocol(self, didLoad: Data(body.utf8))
        client.urlProtocolDidFinishLoading(self)
    }
}

@MainActor
final class ConnectedBadgeTests: XCTestCase {
    override func setUp() { URLProtocol.registerClass(StubServer.self) }
    override func tearDown() { URLProtocol.unregisterClass(StubServer.self) }

    func testAServerThatAnswersNoIsStillThere() async {
        let sync = Sync()
        let saved = sync.baseURL
        defer { sync.baseURL = saved }
        sync.baseURL = "http://\(StubServer.host)"
        await sync.probe()
        XCTAssertTrue(sync.connected, "the stub answers /chiron/health")

        do {
            _ = try await sync.latestBuild()
            XCTFail("there is no build")
        } catch ServiceError.status(let code) {
            XCTAssertEqual(code, 404)
        } catch {
            XCTFail("the 404 comes through as a status: \(error)")
        }
        XCTAssertTrue(sync.connected, "a 404 is the server speaking; only not reaching it is offline")
    }

    /// What an outcome says about the server, for the badge.
    func testWhatAnOutcomeSaysAboutTheServer() {
        XCTAssertEqual(Sync.reached(after: nil), true, "an answer, whatever it says")
        XCTAssertEqual(Sync.reached(after: ServiceError.status(404)), true)
        XCTAssertEqual(Sync.reached(after: URLError(.cannotConnectToHost)), false)
        XCTAssertEqual(Sync.reached(after: URLError(.notConnectedToInternet)), false)
        XCTAssertEqual(Sync.reached(after: ServiceError.status(502)), false, "a gate without its server")
        XCTAssertNil(Sync.reached(after: URLError(.timedOut)), "the server may be on it; the probe decides")
    }
}
