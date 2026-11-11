import PDFKit
import XCTest
@testable import Chiron

/// A revised copy of a PDF in the place of the one on the shelf: the
/// device reads both copies and says where each page went, so the ink
/// follows; the copy kept here is of the version the shelf names.
@MainActor
final class ReplaceTests: XCTestCase {
    private func pdf(pages: [String]) -> Data {
        let renderer = UIGraphicsPDFRenderer(bounds: CGRect(x: 0, y: 0, width: 400, height: 600))
        return renderer.pdfData { ctx in
            for text in pages {
                ctx.beginPage()
                (text as NSString).draw(in: CGRect(x: 40, y: 40, width: 320, height: 520),
                                        withAttributes: [.font: UIFont.systemFont(ofSize: 14)])
            }
        }
    }

    private func library(_ fake: FakeService) -> Library {
        let storage = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        return Library(storage: storage, service: fake)
    }

    func testPagesAreMappedByWhatTheySay() {
        let a = "The first page, about lending.", b = "The second page, about banks and why they lend.", c = "The third page, on collateral."
        XCTAssertEqual(PageMap.map(old: [a, b, c], new: [a, b, c]), [0, 1, 2], "the same pages stay where they are")
        XCTAssertEqual(PageMap.map(old: [a, b, c], new: [a, "A new page in between.", b, c]), [0, 2, 3], "a page added moves the ones after it")
        XCTAssertEqual(PageMap.map(old: [a, b, c], new: [a, c]), [0, -1, 1], "a page cut is gone")
        XCTAssertEqual(PageMap.map(old: [a, b, c], new: [a, "The second page, about banks and why they lend, now with more.", c]),
                       [0, 1, 2], "a page lightly revised is the same page")
        XCTAssertEqual(PageMap.map(old: [a, b, c], new: [a, "Something else entirely, on a different subject altogether.", c]),
                       [0, -1, 2], "a page rewritten is gone, and the new one is new")
        XCTAssertEqual(PageMap.map(old: [a, a, b], new: [a, b, a]), [0, 2, 1], "a repeated page goes to the nearest copy of itself")
        XCTAssertEqual(PageMap.map(old: ["", a], new: ["", a]), [0, 1], "a blank page (a scan, a figure) keeps its place")
        XCTAssertEqual(PageMap.map(old: ["", a], new: [a]), [-1, 0], "a blank page whose place is taken is gone")
    }

    func testThePagesOfAPDFAreRead() {
        let doc = PDFDocument(data: pdf(pages: ["Alpha words on one.", "Beta words on two."]))!
        let pages = PageMap.pages(of: doc)
        XCTAssertEqual(pages.count, 2)
        XCTAssertTrue(pages[0].contains("Alpha") && pages[1].contains("Beta"), "\(pages)")
    }

    func testAReplacedPDFGoesUpWithItsPageMapAndTheKeptCopyFollows() async throws {
        let fake = FakeService()
        let old = pdf(pages: ["Alpha words on one.", "Beta words on two.", "Gamma words on three."])
        let revised = pdf(pages: ["Alpha words on one.", "Inserted words.", "Beta words on two.", "Gamma words on three."])
        fake.onSubjects = { SubjectsResponse(subjects: [SubjectInfo(id: "doc-1", title: "A paper", kind: "pdf", pages: 3, page: 0, version: 1)], active: nil, shelves: []) }
        fake.onDocumentData = { _ in old }
        let library = library(fake)
        await library.refresh()
        await library.open("doc-1")
        XCTAssertEqual(library.document?.id, "doc-1")

        let file = FileManager.default.temporaryDirectory.appendingPathComponent("\(UUID().uuidString).pdf")
        try revised.write(to: file)
        let line = await library.replace("doc-1", with: file)
        XCTAssertEqual(fake.replacedDocuments.count, 1)
        let sent = fake.replacedDocuments[0]
        XCTAssertEqual(sent.0, "doc-1")
        XCTAssertEqual(sent.1, 4, "the revision's page count")
        XCTAssertEqual(sent.2, [0, 2, 3], "where each old page went")
        XCTAssertEqual(sent.3, revised)
        XCTAssertNil(library.document, "the open copy is closed; the revision opens fresh")
        XCTAssertEqual(line, "The revised copy is in place.")
        XCTAssertEqual(fake.documentFetches, ["doc-1"], "the old copy was already here; nothing more is fetched")

        // The copy kept here is now the revision, under the version the
        // server gave it, so the next open does not fetch.
        fake.onSubjects = { SubjectsResponse(subjects: [SubjectInfo(id: "doc-1", title: "A paper", kind: "pdf", pages: 4, page: 0, version: 2)], active: nil, shelves: []) }
        fake.onDocumentData = { _ in XCTFail("the revision was kept"); return Data() }
        await library.refresh()
        await library.open("doc-1")
        XCTAssertEqual(library.document?.pages, 4)
        XCTAssertEqual(try? Data(contentsOf: library.document!.fileURL), revised)

        // A revised copy put in place on another device: the shelf names a
        // version the kept copy is not, and the file is fetched anew.
        library.closeBook()
        fake.onSubjects = { SubjectsResponse(subjects: [SubjectInfo(id: "doc-1", title: "A paper", kind: "pdf", pages: 3, page: 0, version: 3)], active: nil, shelves: []) }
        fake.onDocumentData = { _ in old }
        await library.refresh()
        await library.open("doc-1")
        XCTAssertEqual(fake.documentFetches, ["doc-1", "doc-1"])
        XCTAssertEqual(try? Data(contentsOf: library.document!.fileURL), old)
    }

    func testWhatIsNotAPDFIsRefused() async throws {
        let fake = FakeService()
        fake.onSubjects = { SubjectsResponse(subjects: [SubjectInfo(id: "doc-1", title: "A paper", kind: "pdf", pages: 3, version: 1)], active: nil, shelves: []) }
        let library = library(fake)
        await library.refresh()
        let file = FileManager.default.temporaryDirectory.appendingPathComponent("\(UUID().uuidString).pdf")
        try Data("not a pdf".utf8).write(to: file)
        let line = await library.replace("doc-1", with: file)
        XCTAssertNil(line)
        XCTAssertTrue(fake.replacedDocuments.isEmpty)
        XCTAssertEqual(library.shelfError, "\(file.lastPathComponent) is not a PDF.")
    }

    func testAPDFCanBeTakenOffTheShelf() async {
        let fake = FakeService()
        fake.onSubjects = { SubjectsResponse(subjects: [SubjectInfo(id: "doc-1", title: "A paper", kind: "pdf", pages: 3, version: 1)], active: nil, shelves: []) }
        let library = library(fake)
        await library.refresh()
        await library.forget("doc-1")
        XCTAssertEqual(fake.documentsDeleted, ["doc-1"])
    }

    func testAPrimersRevisedTextGoesUpAsMarkdown() async throws {
        let fake = FakeService()
        fake.onSubjects = { SubjectsResponse(subjects: [SubjectInfo(id: "primer-1", title: "Robots", kind: "primer", status: "ready", version: 1)], active: nil, shelves: []) }
        let library = library(fake)
        await library.refresh()
        let file = FileManager.default.temporaryDirectory.appendingPathComponent("\(UUID().uuidString).md")
        try Data("## Robots, revised\n\nWhat a crawler may read.\n".utf8).write(to: file)
        let line = await library.replace("primer-1", with: file)
        XCTAssertEqual(fake.replacedTexts.count, 1)
        XCTAssertEqual(fake.replacedTexts[0].0, "primer-1")
        XCTAssertEqual(fake.replacedTexts[0].1, "p1", "a primer is its one chapter")
        XCTAssertTrue(fake.replacedTexts[0].2.hasPrefix("## Robots, revised"))
        XCTAssertEqual(line, Library.textLine(authored: false))
    }

    func testAChapterOfABuiltBookIsRevisedFromItsText() async throws {
        let fake = FakeService()
        fake.onSubjects = { SubjectsResponse(subjects: [SubjectInfo(id: "ai", title: "How AI Works", kind: "book", version: 1)], active: nil, shelves: []) }
        fake.onUnitText = { subject, unit in "## \(subject) \(unit)\n\nThe chapter's text.\n" }
        let library = library(fake)
        await library.refresh()
        let text = await library.chapterText("ai", unit: "u3")
        XCTAssertEqual(text, "## ai u3\n\nThe chapter's text.\n", "the text, to edit")
        let file = FileManager.default.temporaryDirectory.appendingPathComponent("\(UUID().uuidString).md")
        try Data("## u3\n\nThe chapter's text, revised.\n".utf8).write(to: file)
        let line = await library.replaceChapter("ai", unit: "u3", with: file)
        XCTAssertEqual(fake.replacedTexts.map { $0.1 }, ["u3"])
        XCTAssertEqual(line, Library.textLine(authored: true))
        XCTAssertFalse(SubjectInfo(id: "ai", title: "t", kind: "book").replaceable, "a built book is revised from a chapter, not the shelf")
        XCTAssertTrue(SubjectInfo(id: "primer-1", title: "t", kind: "primer").replaceable)
    }

    func testTheLinesSaidAfterAReplacement() {
        XCTAssertEqual(Library.inkLine(.init(carried: 0, detached: 0)), "The revised copy is in place.")
        XCTAssertEqual(Library.inkLine(.init(carried: 3, detached: 1)),
                       "The revised copy is in place. Ink on 3 pages came with it. Ink on 1 page that is gone stays with the old version.")
        XCTAssertEqual(Library.chaptersLine(.init(carried: 2, moved: 1)),
                       "The revised copy is in place. Your marks follow their chapters and find their words as each one opens; a mark whose passage is gone waits at the top of its chapter. 1 chapter is gone; its marks wait on the last chapter.")
    }
}
