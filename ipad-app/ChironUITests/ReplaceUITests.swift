import XCTest

/// A revised copy of an imported book in its place, through the real
/// server: the marks follow their chapters, find their words in the new
/// text, and a mark whose passage is gone waits at the top of a chapter
/// rather than vanishing.
final class ReplaceUITests: HarnessTestCase {
    private func fixture(_ name: String) -> String {
        URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("fixtures/\(name)").path
    }

    /// The chapter's prose is on the page, so its words can be found.
    private func pageUp() throws {
        try waitUntil("the page") { (try self.post("reader/rect", ["selector": "#chapter p"]))["found"] as? Bool == true }
    }

    private func turn(to unit: String) throws {
        try post("turn", ["unit": unit])
        try waitUntil("the chapter \(unit)") { (try self.state()["unit"] as? String) == unit }
        try pageUp()
    }

    func testARevisedBookKeepsItsMarksAndSetsAsideThoseWhosePassageIsGone() throws {
        _ = app
        try waitUntil("the server to answer") { (try? self.state()["connected"] as? Bool) == true }
        // The server keeps what earlier runs imported; the book is the row
        // that was not there before.
        let before = Set((try state()["shelf_rows"] as? [[String: Any]] ?? []).compactMap { $0["id"] as? String })
        try post("import", ["path": fixture("borrowed.epub")])
        var rows = try state()["shelf_rows"] as? [[String: Any]] ?? []
        let book = try XCTUnwrap(rows.first { $0["kind"] as? String == "reading" && !before.contains($0["id"] as? String ?? "") }?["id"] as? String,
                                 "the imported book is on the shelf: \(rows)")
        try post("open", ["subject": book])
        try waitUntil("the first chapter") { (try self.state()["unit"] as? String) == "u1" }
        try pageUp()
        try post("mark", ["text": "money now", "kind": "question"])
        try waitUntil("the question on the page") { (try self.marks()).count == 1 }
        // A mark goes up after a pause; the page is not turned inside it.
        sleep(3)
        try turn(to: "u2")
        try post("mark", ["text": "Banks lend because deposits cost less"])
        try waitUntil("the highlight on the page") { (try self.marks()).count == 1 }
        // The marks reach the server before the book is put down.
        sleep(3)
        try post("shelf")

        // The revision puts a preface first and cuts the second chapter.
        let outcome = try post("replace", ["subject": book, "path": fixture("borrowed-revised.epub")])["outcome"] as? String ?? ""
        XCTAssertTrue(outcome.hasPrefix("The revised copy is in place."), outcome)
        rows = try state()["shelf_rows"] as? [[String: Any]] ?? []
        XCTAssertEqual(rows.first { $0["id"] as? String == book }?["version"] as? Int, 2, "the same row, a version on")

        try post("open", ["subject": book])
        try turn(to: "u2")
        try waitUntil("the question, found again in the revised chapter") {
            let marks = try self.marks()
            return marks.count == 1 && marks[0]["detached"] as? Bool == false
        }
        let placed = try marks()[0]
        XCTAssertEqual(placed["text"] as? String, "money now")
        XCTAssertNotEqual(try rect(markID: placed["id"] as? String ?? ""), .zero, "its badge is on the page")

        try turn(to: "u3")
        try waitUntil("the cut chapter's highlight, waiting here") {
            let marks = try self.marks()
            return marks.count == 1 && marks[0]["detached"] as? Bool == true
        }
        XCTAssertEqual(try eval("document.querySelectorAll('aside.detached .detached-mark').length"), "1",
                       "the chapter's top lists the mark whose passage is gone")
        XCTAssertEqual(try eval("document.querySelectorAll('mark.mark').length"), "0", "and nothing is painted on the wrong words")
    }
}
