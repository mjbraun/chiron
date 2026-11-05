import XCTest

/// Writing, by taps: a new piece from the library's add menu, words typed
/// into the draft and saved, a pass run from its menu, its findings
/// stepped through and one compared blind. The Simulator's server has no
/// model, so a pass is the filler finder, which names itself a stub.
final class WritingUITests: HarnessTestCase {
    private var made: String?

    override func tearDown() {
        if let made {
            try? post("shelf")
            try? post("forget", ["subject": made])
        }
        super.tearDown()
    }

    private func piece() throws -> [String: Any] {
        try XCTUnwrap(try state()["piece"] as? [String: Any], "a piece is open")
    }

    func testAPieceIsWrittenPassedAndCompared() throws {
        _ = app
        try post("shelf")
        let add = app.buttons["Add to the library"].firstMatch
        XCTAssertTrue(add.waitForExistence(timeout: 10))
        add.tap()
        let new = app.buttons["New piece of writing"].firstMatch
        XCTAssertTrue(new.waitForExistence(timeout: 5), "the add menu offers a new piece")
        new.tap()
        let title = app.textFields["Title"].firstMatch
        XCTAssertTrue(title.waitForExistence(timeout: 5))
        title.typeText("A UI test piece")
        app.buttons["Start writing"].tap()
        try waitUntil("the piece to open") { (try self.state()["piece"] as? [String: Any])?["loaded"] as? Bool == true }
        made = try piece()["id"] as? String

        let editor = app.textViews["piece-editor"].firstMatch
        XCTAssertTrue(editor.waitForExistence(timeout: 10), "the draft is on screen")
        editor.tap()
        editor.typeText("It is really fast. It is very small.")
        try waitUntil("the words to be saved", timeout: 20) {
            let p = try self.piece()
            return (p["text"] as? String) == "It is really fast. It is very small." && (p["dirty"] as? Bool) == false
        }

        app.buttons["Passes"].firstMatch.tap()
        let sanding = app.buttons["Sanding"].firstMatch
        XCTAssertTrue(sanding.waitForExistence(timeout: 5), "the pass library is in the menu")
        sanding.tap()
        try waitUntil("the pass's findings", timeout: 30) { (try self.piece()["findings"] as? [[String: Any]])?.count == 2 }
        let findings = try XCTUnwrap(try piece()["findings"] as? [[String: Any]])
        XCTAssertEqual(findings.map { $0["quote"] as? String }, ["really", "very"])
        XCTAssertEqual(findings[0]["located"] as? [Int], [6, 6], "a finding is found in the draft")
        XCTAssertEqual(try piece()["selected"] as? String, "f1", "the first finding is selected")

        app.buttons["Next finding"].firstMatch.tap()
        try waitUntil("the next finding") { (try self.piece()["selected"] as? String) == "f2" }

        app.buttons["Compare blind"].firstMatch.tap()
        try waitUntil("the comparison sheet") { (try self.piece()["compare_shown"] as? Bool) == true }
        let compare = app.buttons["compare-run"].firstMatch
        XCTAssertTrue(compare.waitForExistence(timeout: 5), "the sheet's own button")
        compare.tap()
        try waitUntil("a verdict", timeout: 20) {
            ((try self.piece()["verdict"] as? [String: Any])?["why"] as? String)?.contains("[stub]") == true
        }
        app.buttons["Done"].firstMatch.tap()
        try waitUntil("the sheet to close") { (try self.piece()["compare_shown"] as? Bool) == false }

        XCTAssertTrue(app.navigationBars["A UI test piece"].exists || app.staticTexts["A UI test piece"].exists,
                      "the bar carries the piece's title")

        // Back on the shelf, the piece is a row of its own kind.
        app.buttons["Bookshelf"].firstMatch.tap()
        try waitUntil("the library") { try self.state()["piece"] == nil }
        let rows = try XCTUnwrap(try state()["shelf_rows"] as? [[String: Any]])
        XCTAssertEqual(rows.first { $0["id"] as? String == made }?["kind"] as? String, "piece")
    }

    /// A finding is answered by typing in its row and tapping Ask again;
    /// the editor's reply (a stub here) joins the thread.
    func testAFindingIsAnsweredByTaps() throws {
        _ = app
        try post("shelf")
        try post("piece/new", ["title": "An answer test"])
        try waitUntil("the piece to open") { (try self.state()["piece"] as? [String: Any])?["loaded"] as? Bool == true }
        made = try piece()["id"] as? String
        try post("piece/type", ["text": "It is really fast."])
        try post("piece/pass", ["pass": "sanding"])
        try waitUntil("the finding", timeout: 30) { (try self.piece()["findings"] as? [[String: Any]])?.count == 1 }

        let field = app.textFields["Your answer to the finding"].firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 10), "the selected finding offers an answer field")
        field.tap()
        field.typeText("It is emphatic on purpose.")
        let ask = app.buttons["reply-f1"].firstMatch
        XCTAssertTrue(ask.waitForExistence(timeout: 5))
        XCTAssertTrue(ask.isEnabled, "Ask again is enabled once there is an answer")
        ask.tap()
        try waitUntil("the editor's reply", timeout: 30) {
            let f = (try self.piece()["findings"] as? [[String: Any]])?.first
            return (f?["thread"] as? Int) == 2
        }
    }
}
