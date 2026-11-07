import XCTest
@testable import Chiron

/// A stand-in for fly-search: canned hits per source and a document per
/// hit, recording what it was asked.
final class FakeResearch: ResearchTool {
    var hits: [String: [ResearchHit]] = [:]
    var searches: [(String, String)] = []
    var fetches: [String] = []
    func search(_ source: String, _ query: String) async throws -> [ResearchHit] {
        searches.append((source, query))
        return hits[source] ?? []
    }
    func fetch(_ hit: ResearchHit) async throws -> String {
        fetches.append(hit.id)
        return "The whole of \(hit.title)."
    }
}

@MainActor
final class ResearchTests: XCTestCase {
    // MARK: - fly-search's output

    func testSlabDiscourseAndSlackResultsBecomeHits() throws {
        let slab = #"{"results":[{"type":"post","id":"fz3lp76v","title":"petsem","topics":["Infra Map"],"updatedAt":"2026-02-24T22:19:08Z","url":"https://flyio.slab.com/posts/fz3lp76v"},{"type":"user","id":"u1"}]}"#
        let hits = try FlySearchOutput.hits(source: "slab", Data(slab.utf8))
        XCTAssertEqual(hits.map(\.ref), ["fz3lp76v"], "posts only")
        XCTAssertEqual(hits[0].place, "Slab · Infra Map")
        XCTAssertEqual(hits[0].date, "2026-02-24")

        let discourse = #"[{"id":10913,"title":"Petsem and Postgres: status","createdAt":"2026-09-08T21:50:42Z","lastPostedAt":"2026-09-09T03:12:20Z","excerpt":"","url":"https://flyio.discourse.team/t/x/10913"}]"#
        let d = try FlySearchOutput.hits(source: "discourse", Data(discourse.utf8))
        XCTAssertEqual(d.first?.ref, "10913")
        XCTAssertEqual(d.first?.date, "2026-09-09")

        let slack = #"[{"channel_id":"C1","channel_name":"petsem-rollout","user":"tim","text":"Flyd service token","ts":"1724179694.996059","permalink":"https://flyio.slack.com/archives/C1/p1724179694996059"}]"#
        let s = try FlySearchOutput.hits(source: "slack", Data(slack.utf8))
        XCTAssertEqual(s.first?.title, "#petsem-rollout · tim")
        XCTAssertEqual(s.first?.snippet, "Flyd service token")
        XCTAssertEqual(s.first?.date, "2024-08-20")
    }

    func testFlySearchErrorsAreSaidPlainly() {
        let refused = #"[{"error":"no_action_token","message":"Slack search needs an @mention."}]"#
        XCTAssertThrowsError(try FlySearchOutput.hits(source: "slack", Data(refused.utf8))) { e in
            XCTAssertEqual(e.localizedDescription, "Slack search needs an @mention.")
        }
    }

    func testExportsAndThreadsBecomeText() throws {
        let hit = ResearchHit(source: "slab", ref: "x", title: "petsem", place: "", date: "", snippet: "", url: "u")
        XCTAssertEqual(try FlySearchOutput.document(hit, Data("\"# petsem\\n\\nbody\"".utf8)), "# petsem\n\nbody")
        let thread = #"[{"user":"U1","text":"first","ts":"1724179694.0"},{"user":"U2","text":"second","ts":"1724181602.0"}]"#
        let text = try FlySearchOutput.document(hit, Data(thread.utf8))
        XCTAssertTrue(text.contains("U1 (2024-08-20): first") && text.contains("U2 (2024-08-20): second"), text)
    }

    // MARK: - In a piece

    private func session(_ w: FakeWriter, _ r: FakeResearch?) async -> PieceSession {
        let s = PieceSession(id: w.piece.id, title: w.piece.title, service: w, research: r)
        s.saveDelay = 0
        s.pollEvery = 0
        await s.load()
        return s
    }

    func testChosenHitsAreKeptAsSourceNotes() async {
        let w = FakeWriter()
        let r = FakeResearch()
        let s = await session(w, r)
        let hit = ResearchHit(source: "slab", ref: "fz3lp76v", title: "petsem", place: "Slab", date: "", snippet: "", url: "https://flyio.slab.com/posts/fz3lp76v")
        let kept = await s.keepSources([hit])
        XCTAssertEqual(kept, 1)
        XCTAssertEqual(s.notes.map(\.title), ["Slab: petsem"])
        XCTAssertEqual(s.notes.first?.kind, "source")
        XCTAssertTrue(w.noteTexts.values.first?.contains("https://flyio.slab.com/posts/fz3lp76v") == true, "the note says where it came from")
        XCTAssertNil(s.researching)
    }

    /// The fact-check asks the server what to look up, runs the searches
    /// here, keeps what it found as one note, and runs the Accuracy pass.
    func testAFactCheckSearchesKeepsOneNoteAndRunsAccuracy() async {
        let w = FakeWriter()
        w.queries = [ResearchQuery(query: "petsem tkdb", source: "slack", claim: "tkdb says"),
                     ResearchQuery(query: "vault consul", source: "slab", claim: "Vault ran Raft")]
        let r = FakeResearch()
        r.hits["slack"] = [ResearchHit(source: "slack", ref: "https://s/p1", title: "#petsem-rollout · tim", place: "Slack", date: "", snippet: "short", url: "https://s/p1")]
        r.hits["slab"] = [ResearchHit(source: "slab", ref: "p2", title: "Vault storage", place: "Slab", date: "", snippet: "", url: "https://slab/p2")]
        let s = await session(w, r)
        s.edit("Vault ran Raft. tkdb says so.")
        await s.factCheck()
        XCTAssertEqual(r.searches.map(\.1), ["petsem tkdb", "vault consul"])
        XCTAssertEqual(r.fetches.count, 2, "a short Slack hit's thread and the Slab post are fetched")
        XCTAssertEqual(s.notes.count, 1)
        let text = w.noteTexts.values.first ?? ""
        XCTAssertTrue(text.contains("=== Search: petsem tkdb (slack) - checks: tkdb says") && text.contains("The whole of Vault storage."), text)
        XCTAssertEqual(s.run?.pass, "accuracy", "the Accuracy pass runs on what was found")
        XCTAssertNil(s.researching)
    }

    func testOffTheMacThereIsNoResearch() async {
        let s = await session(FakeWriter(), nil)
        await s.factCheck()
        XCTAssertTrue(s.runs.isEmpty)
        XCTAssertNil(s.research)
    }
}

#if targetEnvironment(macCatalyst)
/// fly-search run for real on the Mac: a process started, its output read,
/// a failure's own words reported.
final class FlySearchToolTests: XCTestCase {
    func testAProgramsOutputIsReadAndAFailureSaysWhy() throws {
        let out = try FlySearchTool.spawn(["/bin/sh", "-c", "printf '[1,2]'; echo noise >&2"], env: ["PATH": "/usr/bin:/bin"])
        XCTAssertEqual(String(decoding: out, as: UTF8.self), "[1,2]")
        XCTAssertThrowsError(try FlySearchTool.spawn(["/bin/sh", "-c", "echo 'no VPN' >&2; exit 3"], env: [:])) { e in
            XCTAssertEqual(e.localizedDescription, "no VPN")
        }
    }

    func testTheCommandIsGivenFlySearchsArguments() async throws {
        let tool = FlySearchTool(command: ["/bin/sh", "-c", #"[ "$1 $2 $3" = "slab search petsem" ] && printf '{"results":[{"type":"post","id":"p1","title":"petsem","url":"u"}]}'"#, "sh"])
        let hits = try await tool.search("slab", "petsem")
        XCTAssertEqual(hits.map(\.ref), ["p1"])
    }

    /// The real thing, where fly-search is installed: Slab, which needs
    /// no token of the writer's.
    func testARealSlabSearch() async throws {
        guard let tool = FlySearchTool.standard() else { throw XCTSkip("fly-search is not installed on this Mac") }
        let hits = try await tool.search("slab", "petsem")
        XCTAssertFalse(hits.isEmpty, "Slab has petsem posts")
    }
}
#endif

#if targetEnvironment(macCatalyst)
/// Toolbar items are bar button items, which take no tooltip; the
/// controls the bar draws for them are given one.
@MainActor
final class BarToolTipsTests: XCTestCase {
    func testTheBarsControlsGetTheirHintOrLabelAsATooltip() throws {
        let root = UIViewController()
        let add = UIBarButtonItem(image: UIImage(systemName: "plus"), style: .plain, target: nil, action: nil)
        add.accessibilityLabel = "Add to the library"
        add.accessibilityHint = "Add to the library: capture, import, a link"
        let refresh = UIBarButtonItem(image: UIImage(systemName: "arrow.clockwise"), style: .plain, target: nil, action: nil)
        refresh.accessibilityLabel = "Refresh the library"
        root.navigationItem.rightBarButtonItems = [add, refresh]
        let nav = UINavigationController(rootViewController: root)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.first as? UIWindowScene)
        let window = UIWindow(windowScene: scene)
        window.rootViewController = nav
        window.makeKeyAndVisible()
        window.layoutIfNeeded()
        nav.navigationBar.layoutIfNeeded()
        BarToolTips.sweep()

        var tips: [String] = []
        func collect(_ v: UIView) {
            if let c = v as? UIControl, let t = c.toolTip { tips.append(t) }
            v.subviews.forEach(collect)
        }
        collect(nav.navigationBar)
        XCTAssertTrue(tips.contains("Add to the library: capture, import, a link"), "\(tips)")
        XCTAssertTrue(tips.contains("Refresh the library"), "\(tips)")
        window.isHidden = true
    }
}
#endif
