import XCTest
@testable import Chiron

/// "Teach me something else" settles on a primer or a book: the tutor's
/// last turn says which, the reader may change it, and the build asks
/// the server for that and nothing larger.
@MainActor
final class TeachTests: XCTestCase {
    private func turn(_ extra: String) throws -> TeachModel.TurnResponse {
        let json = "{\"reply_md\":\"Writing it.\",\"done\":true,\"brief\":\"the short version\",\"slug\":\"iso\",\"title\":\"ISO 42001 and 27001\"\(extra)}"
        return try JSONDecoder().decode(TeachModel.TurnResponse.self, from: Data(json.utf8))
    }

    func testATurnSaysWhetherAPrimerWasAskedFor() throws {
        XCTAssertEqual(try turn(",\"scale\":\"primer\"").asked, .primer)
        XCTAssertEqual(try turn(",\"scale\":\"book\"").asked, .book)
        // An older server names no scale, and a scale this screen does
        // not build is a book, as it always was.
        XCTAssertEqual(try turn("").asked, .book)
        XCTAssertEqual(try turn(",\"scale\":\"summary\"").asked, .book)
    }

    func testTheBuildAsksForThePrimerTheConversationSettledOn() throws {
        let teach = TeachModel(sync: Sync())
        teach.messages = [TeachModel.Message(role: "learner", text: "write me a primer on ISO 42001 and 27001"),
                          TeachModel.Message(role: "tutor", text: "Writing it.")]
        teach.settle(try turn(",\"scale\":\"primer\""))
        XCTAssertTrue(teach.readyToBuild)
        XCTAssertEqual(teach.scale, .primer)
        XCTAssertEqual(teach.buildLabel, "Write this primer")
        let body = try JSONSerialization.jsonObject(with: teach.createBody()) as? [String: String]
        XCTAssertEqual(body?["scale"], "primer")
        XCTAssertEqual(body?["prompt"], "write me a primer on ISO 42001 and 27001")
        XCTAssertEqual(body?["brief"], "the short version")
        XCTAssertEqual(body?["title"], "ISO 42001 and 27001")

        // The reader's choice wins over the tutor's reading of them.
        teach.scale = .book
        XCTAssertEqual(teach.buildLabel, "Build this book")
        let book = try JSONSerialization.jsonObject(with: teach.createBody()) as? [String: String]
        XCTAssertEqual(book?["scale"], "book")
    }

    func testAPrimerStartedDecodesItsShelfRow() throws {
        let reply = try JSONDecoder().decode(TeachModel.PrimerStarted.self,
                                             from: Data("{\"subject\":\"primer-iso\",\"status\":\"authoring\",\"title\":\"ISO\",\"scale\":\"primer\"}".utf8))
        XCTAssertEqual(reply.subject, "primer-iso")
    }
}
