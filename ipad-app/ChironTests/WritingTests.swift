import Combine
import UIKit
import XCTest
@testable import Chiron

/// The server's side of a piece, kept in memory: versions, revisions and
/// runs behave as the server's do.
final class FakeWriter: WritingService {
    var piece = Piece(id: "piece-0000abcd", title: "Why sbd", text: "", prompt: "", version: 1)
    var puts: [PieceChange] = []
    var revisions: [PieceRevision] = []
    var runs: [String: PieceRun] = [:]
    var polls = 0
    /// What a pass finds, given the text it ran on.
    var findings: (String) -> [Finding] = { _ in [] }
    var dismissals: [(String, Bool)] = []
    var compared: [(String, String)] = []
    var settings = WritingSettings(global: "No encouragement.", passes: [
        WritingPass(id: "sanding", name: "Sanding", prompt: "Flag filler."),
    ])
    var failPuts = false

    func createPiece(title: String) async throws -> Piece {
        piece = Piece(id: "piece-0000abcd", title: title, text: "", prompt: "", version: 1)
        return piece
    }
    func piece(id: String) async throws -> PieceDetail {
        PieceDetail(piece: piece, runs: runs.values.sorted { $0.startedAt > $1.startedAt }, revisions: revisions, notes: notes)
    }
    func putPiece(id: String, _ change: PieceChange) async throws -> PiecePut {
        if failPuts { throw URLError(.cannotConnectToHost) }
        puts.append(change)
        guard change.baseVersion == piece.version else { return .conflict(server: piece) }
        if let t = change.text { piece.text = t }
        if let t = change.title { piece.title = t }
        if let p = change.prompt { piece.prompt = p }
        piece.version += 1
        return .stored(piece)
    }
    func deletePiece(id: String) async throws {}
    func markRevision(id: String, note: String) async throws -> PieceRevision {
        if var last = revisions.last, last.text == piece.text {
            last.major = true
            last.note = note
            revisions[revisions.count - 1] = last
            return last
        }
        let r = PieceRevision(n: revisions.count + 1, at: "now", version: piece.version, major: true, note: note, text: piece.text)
        revisions.append(r)
        return r
    }
    func revision(id: String, n: Int) async throws -> PieceRevision { revisions[n - 1] }
    func startRun(id: String, pass: String) async throws -> PieceRun {
        // As the server does, the pass reads a revision of the text.
        if revisions.last?.text != piece.text {
            revisions.append(PieceRevision(n: revisions.count + 1, at: "now", version: piece.version, text: piece.text))
        }
        let r = PieceRun(id: "run-\(runs.count + 1)", pass: pass, passName: "Sanding", revision: revisions.count, status: "running",
                         startedAt: "2026-11-04T10:0\(runs.count):00Z", findings: [])
        runs[r.id] = r
        return r
    }
    func run(id: String, run: String) async throws -> PieceRun {
        polls += 1
        var r = runs[run]!
        if r.running {
            r.status = "done"
            r.findings = findings(piece.text)
            runs[run] = r
        }
        return r
    }
    func setDismissed(id: String, run: String, finding: String, dismissed: Bool) async throws -> PieceRun {
        guard var r = runs[run] else { throw ServiceError.status(404) }
        dismissals.append((finding, dismissed))
        r.findings = r.findings.map { f in
            var f = f
            if f.id == finding { f.dismissed = dismissed }
            return f
        }
        runs[run] = r
        return r
    }
    var notes: [PieceNote] = []
    var noteTexts: [String: String] = [:]
    func addNote(id: String, title: String, kind: String, text: String) async throws -> PieceNote {
        let n = PieceNote(id: "note-\(notes.count + 1)", title: title, kind: kind, size: text.utf8.count)
        notes.append(n)
        noteTexts[n.id] = text
        return n
    }
    func note(id: String, note: String) async throws -> PieceNote {
        var n = notes.first { $0.id == note }!
        n.text = noteTexts[note]
        return n
    }
    func deleteNote(id: String, note: String) async throws { notes.removeAll { $0.id == note } }
    var queries: [ResearchQuery] = []
    func researchQueries(id: String) async throws -> [ResearchQuery] { queries }
    var reviews: [(String, String)] = []
    func addReview(id: String, name: String, text: String) async throws -> PieceRun {
        reviews.append((name, text))
        _ = try await addNote(id: id, title: name, kind: "review", text: text)
        var r = try await startRun(id: id, pass: "review")
        r.source = "review"
        runs[r.id] = r
        return r
    }
    var replies: [(String, String)] = []
    func reply(id: String, run: String, finding: String, text: String) async throws -> PieceRun {
        guard var r = runs[run] else { throw ServiceError.status(404) }
        replies.append((finding, text))
        r.findings = r.findings.map { f in
            guard f.id == finding else { return f }
            var f = f
            f.thread = (f.thread ?? []) + [.init(who: "writer", text: text), .init(who: "editor", text: "Fair.", verdict: "withdrawn")]
            f.withdrawn = true
            return f
        }
        runs[run] = r
        return r
    }
    func compare(piece: String, a: String, b: String) async throws -> CompareVerdict {
        compared.append((a, b))
        return CompareVerdict(better: "b", why: "the actor is the subject")
    }
    func writingSettings() async throws -> WritingSettings { settings }
    func putWritingSettings(_ s: WritingSettings) async throws -> WritingSettings { settings = s; return s }
}

@MainActor
final class WritingTests: XCTestCase {
    private func session(_ w: FakeWriter) async -> PieceSession {
        let s = PieceSession(id: w.piece.id, title: w.piece.title, service: w)
        s.saveDelay = 0
        s.pollEvery = 0
        await s.load()
        return s
    }

    // MARK: - Finding the words

    func testAFindingIsFoundAtItsOccurrence() {
        let text = "It is very fast 🚀. It is very small."
        let second = Finding(id: "f2", quote: "very", occurrence: 1, problem: "filler")
        let r = FindingLocator.range(of: second, in: text)
        XCTAssertEqual(r.map { (text as NSString).substring(with: $0) }, "very")
        XCTAssertGreaterThan(r!.location, (text as NSString).range(of: "🚀").location, "the second very is after the rocket")
        XCTAssertNil(FindingLocator.range(of: Finding(id: "f3", quote: "very", occurrence: 2, problem: ""), in: text),
                     "a third occurrence is not there")
        XCTAssertNil(FindingLocator.range(of: Finding(id: "f4", quote: "", occurrence: 0, problem: "whole piece"), in: text))
        XCTAssertEqual(FindingLocator.sentence(around: r!, in: text), "It is very small.")
    }

    // MARK: - Saving

    func testTypingIsSavedAtTheVersionItWasMadeFrom() async {
        let w = FakeWriter()
        let s = await session(w)
        s.edit("A block device.")
        await s.flush()
        XCTAssertEqual(w.puts.last?.baseVersion, 1)
        XCTAssertEqual(w.piece.text, "A block device.")
        XCTAssertEqual(s.version, 2)
        s.edit("A block device, not a filesystem.")
        await s.flush()
        XCTAssertEqual(w.puts.last?.baseVersion, 2)
        XCTAssertEqual(w.piece.version, 3)
    }

    func testAPromptAndTitleGoUpWithoutTouchingTheText() async {
        let w = FakeWriter()
        w.piece.text = "Kept."
        let s = await session(w)
        s.setPrompt("For engineers who use EBS.")
        s.rename("Why a block device")
        await s.flush()
        XCTAssertEqual(w.piece.prompt, "For engineers who use EBS.")
        XCTAssertEqual(w.piece.title, "Why a block device")
        XCTAssertEqual(w.piece.text, "Kept.")
        XCTAssertNil(w.puts.last?.text, "the text is not sent when it did not change")
    }

    /// Two devices both changed the piece: nothing either wrote is lost.
    /// Keeping this device's copy saves it over the other; taking the
    /// other's sets this one aside as a revision first.
    func testAConflictLosesNeitherCopy() async {
        let w = FakeWriter()
        let s = await session(w)
        w.piece.text = "Theirs."
        w.piece.version = 5
        s.edit("Mine.")
        await s.flush()
        XCTAssertEqual(s.conflict?.text, "Theirs.")
        XCTAssertEqual(w.piece.text, "Theirs.", "a stale save changes nothing")

        await s.resolve(keepMine: false)
        XCTAssertNil(s.conflict)
        XCTAssertEqual(s.text, "Theirs.")
        XCTAssertEqual(w.piece.text, "Theirs.")
        XCTAssertEqual(w.revisions.map(\.text), ["Mine."], "this device's copy is kept as a revision")

        w.piece.text = "Theirs again."
        w.piece.version += 1
        s.edit("Mine again.")
        await s.flush()
        XCTAssertNotNil(s.conflict)
        await s.resolve(keepMine: true)
        XCTAssertNil(s.conflict)
        XCTAssertEqual(w.piece.text, "Mine again.")
    }

    func testAnEditMadeWhileTheServerIsAwayIsKeptForTheNextSave() async {
        let w = FakeWriter()
        let s = await session(w)
        w.failPuts = true
        s.edit("Offline words.")
        await s.flush()
        XCTAssertNotNil(s.error)
        w.failPuts = false
        await s.flush()
        XCTAssertEqual(w.piece.text, "Offline words.")
        XCTAssertNil(s.error)
    }

    // MARK: - Passes

    func testAPassSavesFirstRunsAndShowsItsFindingsInTheText() async {
        let w = FakeWriter()
        w.findings = { text in
            text.contains("really") ? [
                Finding(id: "f1", quote: "really", occurrence: 0, problem: "filler"),
                Finding(id: "f2", quote: "", occurrence: 0, problem: "the piece never says why"),
                Finding(id: "f3", quote: "really", occurrence: 1, problem: "filler again"),
            ] : []
        }
        let s = await session(w)
        s.edit("It is really fast. It is really small.")
        await s.runPass("sanding")
        XCTAssertEqual(w.piece.text, "It is really fast. It is really small.", "the pass reads what was typed")
        XCTAssertFalse(s.running)
        XCTAssertEqual(s.findings.map(\.id), ["f1", "f2", "f3"])
        XCTAssertEqual(s.selected, "f1", "the first finding is selected")
        XCTAssertEqual(s.located("f1")?.location, 6)
        XCTAssertNil(s.located("f2"), "a finding about the whole piece has no place")

        s.next()
        XCTAssertEqual(s.selected, "f2")
        s.next()
        XCTAssertEqual(s.selected, "f3")
        s.next()
        XCTAssertEqual(s.selected, "f1", "forward wraps")
        s.previous()
        XCTAssertEqual(s.selected, "f3", "and so does back")

        // The writer cut the first "really": that finding is dealt with,
        // and the third stays on its own words, not the first's.
        s.edit("It is fast. It is really small.")
        XCTAssertTrue(s.dealtWith("f1"))
        XCTAssertNil(s.located("f1"))
        XCTAssertFalse(s.dealtWith("f2"), "a whole-piece finding is never dealt with by an edit")
        XCTAssertEqual(s.located("f3")?.location, 18)
        // Typing before it moves it; typing after it leaves it alone.
        s.edit("Now: It is fast. It is really small.")
        XCTAssertEqual(s.located("f3")?.location, 23)
        s.edit("Now: It is fast. It is really small!")
        XCTAssertEqual(s.located("f3")?.location, 23)
        XCTAssertEqual(s.located("f3")?.length, 6)

        await s.dismiss("f3")
        XCTAssertEqual(w.dismissals.first?.0, "f3")
        XCTAssertEqual(s.findings.map(\.id), ["f1", "f2"], "a dismissed finding leaves the list")
    }

    /// Opened again later, a run's findings are found in the revision the
    /// pass read and carried across what the writer has changed since.
    func testFindingsAreCarriedFromTheirRevisionToTheTextNow() async {
        let w = FakeWriter()
        w.findings = { _ in [
            Finding(id: "f1", quote: "really", occurrence: 0, problem: "filler"),
            Finding(id: "f2", quote: "really", occurrence: 1, problem: "filler"),
        ] }
        let first = await session(w)
        first.edit("It is really fast. It is really small.")
        await first.runPass("sanding")
        // Elsewhere, the first "really" is cut and a sentence added before.
        w.piece.text = "Hello. It is fast. It is really small."
        w.piece.version += 1
        let again = await session(w)
        XCTAssertTrue(again.dealtWith("f1"))
        let r = again.located("f2")
        XCTAssertEqual(r.map { (again.text as NSString).substring(with: $0) }, "really")
        XCTAssertEqual(r?.location, 25)
    }

    func testTheMappingCarriesRangesAcrossEdits() {
        let m = FindingLocator.mapping(from: "abc def ghi", to: "XX abc dZf ghi!")
        XCTAssertEqual(m.map(NSRange(location: 0, length: 3)).range, NSRange(location: 3, length: 3), "insertions before shift")
        XCTAssertFalse(m.map(NSRange(location: 0, length: 3)).touched)
        XCTAssertTrue(m.map(NSRange(location: 4, length: 3)).touched, "a change inside touches")
        XCTAssertEqual(m.map(NSRange(location: 8, length: 3)).range, NSRange(location: 11, length: 3), "the end stops before what was typed after")
        XCTAssertFalse(m.map(NSRange(location: 8, length: 3)).touched)
    }

    func testABlindComparisonSendsBeforeAndAfter() async {
        let w = FakeWriter()
        let s = await session(w)
        await s.compare(before: "The decision was made by the team.", after: "The team decided.")
        XCTAssertEqual(w.compared.first?.0, "The decision was made by the team.")
        XCTAssertEqual(w.compared.first?.1, "The team decided.")
        XCTAssertEqual(s.verdict?.better, "b")
    }

    func testMarkingARevisionSavesFirst() async {
        let w = FakeWriter()
        let s = await session(w)
        s.edit("After the workshop.")
        await s.markRevision(note: "after the workshop")
        XCTAssertEqual(w.revisions.first?.text, "After the workshop.")
        XCTAssertEqual(s.revisions.first?.note, "after the workshop")
    }

    // MARK: - Answering a finding

    func testAnAnswerIsSentAndTheEditorsReplyShown() async {
        let w = FakeWriter()
        w.findings = { _ in [Finding(id: "f1", quote: "halted", occurrence: 0, problem: "not true of Fly")] }
        let s = await session(w)
        s.edit("Not from a halted system.")
        await s.runPass("accuracy")
        let ok = await s.reply(to: "f1", "The gist is what we're capturing.")
        XCTAssertTrue(ok)
        XCTAssertEqual(w.replies.first?.1, "The gist is what we're capturing.")
        let f = s.findings.first { $0.id == "f1" }
        XCTAssertEqual(f?.thread?.count, 2)
        XCTAssertEqual(f?.isWithdrawn, true)
        XCTAssertNil(s.reconsidering)
        let empty = await s.reply(to: "f1", "   ")
        XCTAssertFalse(empty, "an empty answer is not sent")
    }

    /// A run deleted on the server while this device showed it: an
    /// answer to it fails as not found, the runs are fetched afresh, and
    /// the writer is told rather than left with a tap that did nothing.
    func testAnAnswerToADeletedRunReloadsTheRuns() async {
        let w = FakeWriter()
        w.findings = { _ in [Finding(id: "f1", quote: "really", occurrence: 0, problem: "filler")] }
        let s = await session(w)
        s.edit("It is really fast.")
        await s.runPass("sanding")
        let gone = s.run!.id
        await s.runPass("sanding")
        w.runs[s.run!.id] = nil
        s.shownRun = s.runs.first?.id
        let ok = await s.reply(to: "f1", "It is emphatic on purpose.")
        XCTAssertFalse(ok)
        XCTAssertEqual(s.runs.map(\.id), [gone], "the deleted run is gone from the list")
        XCTAssertEqual(s.run?.id, gone, "the run still there is shown")
        XCTAssertTrue(s.error?.contains("no longer on the server") == true, s.error ?? "no error")
        let again = await s.reply(to: "f1", "It is emphatic on purpose.")
        XCTAssertTrue(again, "answered on the run that is there")
    }

    // MARK: - Fixes

    /// A fix changes the finding's own words and nothing else, marks it
    /// dealt with, and can be undone.
    func testAFixIsAppliedToItsWordsAndUndone() async {
        let w = FakeWriter()
        w.findings = { _ in [
            Finding(id: "f1", quote: "Hasicorp's Vault", occurrence: 0, problem: "misspelt",
                    fixes: [.init(from: "Hasicorp", to: "HashiCorp")]),
            Finding(id: "f2", quote: "really ", occurrence: 0, problem: "filler", fixes: [.init(from: "really ", to: "")]),
            Finding(id: "f3", quote: "slow", occurrence: 0, problem: "vague"),
        ] }
        let s = await session(w)
        s.edit("Hasicorp in the name, then Hasicorp's Vault was really slow.")
        await s.runPass("sanding")
        XCTAssertTrue(s.canFix("f1"))
        XCTAssertFalse(s.canFix("f3"), "a finding without a fix has nothing to apply")

        s.applyFix("f1")
        XCTAssertEqual(s.text, "Hasicorp in the name, then HashiCorp's Vault was really slow.", "only the finding's own words change")
        XCTAssertTrue(s.dealtWith("f1"))
        XCTAssertFalse(s.canFix("f1"))
        XCTAssertEqual(s.located("f2").map { (s.text as NSString).substring(with: $0) }, "really ", "the others stay on their words")

        await s.undoFix()
        XCTAssertEqual(s.text, "Hasicorp in the name, then Hasicorp's Vault was really slow.")
        XCTAssertFalse(s.dealtWith("f1"), "undone, the finding is back on its words")
        XCTAssertTrue(s.canFix("f1"))

        s.applyFix("f2")
        XCTAssertEqual(s.text, "Hasicorp in the name, then Hasicorp's Vault was slow.", "a cut is a fix")
        await s.flush()
        XCTAssertEqual(w.piece.text, s.text, "a fix is saved like typing")
    }

    // MARK: - Export and examples

    func testAPieceExportsAsMarkdown() async {
        let w = FakeWriter()
        let s = await session(w)
        s.edit("A block device.\n\nNot a filesystem.\n\n\n")
        XCTAssertEqual(s.markdown, "# Why sbd\n\nA block device.\n\nNot a filesystem.\n")
        s.edit("# Its own heading\n\nBody")
        XCTAssertEqual(s.markdown, "# Its own heading\n\nBody\n", "a draft with its own heading keeps it")
    }

    func testAPassesWorkedExampleIsShownWithItsFindings() async {
        let w = FakeWriter()
        w.settings.passes = [WritingPass(id: "sanding", name: "Sanding", prompt: "p", example: "Before: really fast\nAfter: fast")]
        w.findings = { _ in [Finding(id: "f1", quote: "really", occurrence: 0, problem: "filler")] }
        let s = await session(w)
        s.edit("It is really fast.")
        await s.runPass("sanding")
        XCTAssertEqual(s.example, "Before: really fast\nAfter: fast")
        await s.addReview(name: "r", text: "- x")
        XCTAssertNil(s.example, "a review has no pass and no example")
    }

    // MARK: - Notes and reviews

    /// A pass that reads the notes keeps saying so through an edit of the
    /// library: the app must not drop what it does not show.
    func testThePassLibraryKeepsWhetherAPassReadsTheNotes() throws {
        let json = #"{"global":"g","passes":[{"id":"accuracy","name":"Accuracy","prompt":"p","notes":true},{"id":"sanding","name":"Sanding","prompt":"q"}]}"#
        var set = try JSONDecoder().decode(WritingSettings.self, from: Data(json.utf8))
        XCTAssertEqual(set.passes[0].notes, true)
        set.passes[1].prompt = "edited"
        let back = try JSONSerialization.jsonObject(with: try JSONEncoder().encode(set)) as! [String: Any]
        let passes = back["passes"] as! [[String: Any]]
        XCTAssertEqual(passes[0]["notes"] as? Bool, true)
    }

    func testNotesAreKeptReadAndRemoved() async {
        let w = FakeWriter()
        let s = await session(w)
        let kept = await s.addNote(title: "Beats", kind: "notes", text: "* Vault was slow")
        XCTAssertTrue(kept)
        XCTAssertEqual(s.notes.map(\.title), ["Beats"])
        let text = await s.noteText(s.notes[0].id)
        XCTAssertEqual(text, "* Vault was slow")
        await s.deleteNote(s.notes[0].id)
        XCTAssertTrue(s.notes.isEmpty)
    }

    /// A review is saved after the text, runs like a pass, and its whole
    /// text is among the notes.
    func testAReviewIsShownLikeAPassAndKeptAsANote() async {
        let w = FakeWriter()
        w.findings = { _ in [Finding(id: "f1", quote: "Hasicorp", occurrence: 0, problem: "\"Hasicorp\" should be HashiCorp.")] }
        let s = await session(w)
        s.edit("We used Hasicorp's Vault.")
        await s.addReview(name: "Accuracy", text: "- \"Hasicorp\" should be HashiCorp.")
        XCTAssertEqual(w.piece.text, "We used Hasicorp's Vault.", "the review reads what was typed")
        XCTAssertEqual(w.reviews.first?.0, "Accuracy")
        XCTAssertTrue(s.run?.isReview == true)
        XCTAssertEqual(s.findings.map(\.id), ["f1"])
        XCTAssertEqual(s.located("f1")?.location, 8)
        XCTAssertEqual(s.notes.map(\.kind), ["review"])
    }

    // MARK: - In the library

    func testAPieceRowOpensTheWritingView() async {
        let fake = FakeService()
        fake.onSubjects = {
            SubjectsResponse(subjects: [SubjectInfo(id: "piece-0000abcd", title: "Why sbd", kind: "piece")], active: nil, shelves: [])
        }
        let w = FakeWriter()
        let storage = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let library = Library(storage: storage, service: fake, writer: w)
        await library.refresh()
        XCTAssertEqual(library.subjects.first?.libraryKind, .writing)
        XCTAssertEqual(library.listed(in: .kind(.writing)).map(\.id), ["piece-0000abcd"])
        await library.open("piece-0000abcd")
        XCTAssertNil(library.session, "a piece is not a book")
        XCTAssertEqual(library.piece?.id, "piece-0000abcd")
        library.piece?.saveDelay = 60
        library.piece?.edit("Typed just before closing.")
        library.closeBook()
        XCTAssertNil(library.piece)
        for _ in 0..<50 where w.piece.text.isEmpty { try? await Task.sleep(for: .milliseconds(20)) }
        XCTAssertEqual(w.piece.text, "Typed just before closing.", "closing saves what was typed")
    }

    func testANewPieceIsMadeAndOpened() async {
        let fake = FakeService()
        fake.onSubjects = { SubjectsResponse(subjects: [], active: nil, shelves: []) }
        let w = FakeWriter()
        let storage = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let library = Library(storage: storage, service: fake, writer: w)
        await library.newPiece(titled: "A new post")
        XCTAssertEqual(library.piece?.title, "A new post")
    }
}

/// Selecting text in the draft must not restyle it: a restyle mid-drag
/// lays the text out again and the selection jumps (seen on the Mac).
@MainActor
final class PieceEditorTests: XCTestCase {
    func testASelectionChangeDoesNotRedrawThePiece() async {
        let s = PieceSession(id: "piece-0000abcd", title: "x", service: FakeWriter())
        var redraws = 0
        let sub = s.objectWillChange.sink { redraws += 1 }
        s.selection = NSRange(location: 3, length: 9)
        XCTAssertEqual(redraws, 0)
        sub.cancel()
    }

    func testPaintingTheSameFindingsAgainLeavesTheTextAlone() async {
        let w = FakeWriter()
        w.findings = { _ in [Finding(id: "f1", quote: "really", occurrence: 0, problem: "filler")] }
        let s = PieceSession(id: w.piece.id, title: "x", service: w)
        s.saveDelay = 0
        s.pollEvery = 0
        await s.load()
        s.edit("It is really fast.")
        await s.runPass("sanding")
        let c = PieceEditor.Coordinator(piece: s)
        let tv = UITextView()
        tv.text = s.text
        c.view = tv
        c.paint()
        let counter = EditCounter()
        tv.textStorage.delegate = counter
        c.paint()
        c.paint()
        XCTAssertEqual(counter.edits, 0, "nothing changed, so nothing is restyled")
        s.select(nil)
        c.paint()
        XCTAssertGreaterThan(counter.edits, 0, "a change of finding restyles")
    }
}

final class EditCounter: NSObject, NSTextStorageDelegate {
    var edits = 0
    func textStorage(_ textStorage: NSTextStorage, didProcessEditing editedMask: NSTextStorage.EditActions, range: NSRange, changeInLength: Int) {
        edits += 1
    }
}
