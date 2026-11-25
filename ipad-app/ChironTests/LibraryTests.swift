import DevRequests
import XCTest
@testable import Chiron

/// The shelf's own behaviour: what happens to a capture once its question
/// is sent, without a server.
@MainActor
final class LibraryTests: XCTestCase {
    private func subjects(_ status: String, scale: String = "primer", extra: String = "") -> SubjectsResponse {
        let json = """
        {"subjects":[
          {"id":"ai","title":"How AI Works","kind":"book"},
          {"id":"primer-why","title":"Why","kind":"primer","status":"\(status)","scale":"\(scale)","source":{"text":"words"},"captured_at":"2026-09-04T12:00:00Z"}
          \(extra)
        ],"active":"ai"}
        """
        return try! JSONDecoder().decode(SubjectsResponse.self, from: Data(json.utf8))
    }

    private func library(_ fake: FakeService) -> Library {
        let storage = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let l = Library(storage: storage, service: fake)
        l.shelfPollInterval = 0.05
        l.changes.pollInterval = 0.05
        l.notices = FakeNotices()
        return l
    }

    private func fakeNotices(_ library: Library) throws -> FakeNotices {
        try XCTUnwrap(library.notices as? FakeNotices)
    }

    private func decode(_ json: String) -> SubjectsResponse {
        try! JSONDecoder().decode(SubjectsResponse.self, from: Data(json.utf8))
    }

    private func wait(for what: String, _ done: () -> Bool) async throws {
        let deadline = Date().addingTimeInterval(3)
        while !done(), Date() < deadline {
            try await Task.sleep(nanoseconds: 20_000_000)
        }
        XCTAssertTrue(done(), "waited for \(what)")
    }

    private func planned(_ reply: String, done: Bool = false, brief: String? = nil, title: String? = nil) -> CaptureResponse {
        CaptureResponse(scale: "primer", answerMd: nil, subject: "primer-why", status: "planning", title: title ?? "Why",
                        replyMd: reply, done: done, brief: brief)
    }

    private func waitForSession(_ library: Library, _ id: String) async throws {
        let deadline = Date().addingTimeInterval(3)
        while library.session?.subjectID != id, Date() < deadline {
            try await Task.sleep(nanoseconds: 20_000_000)
        }
    }

    /// "Request a change": the words go up with where the reader was (the
    /// harness state and a screenshot), the request comes back queued
    /// and joins the list, and the list is what the server says it is.
    func testAChangeRequestGoesUpWithWhereTheReaderWas() async throws {
        let fake = FakeService()
        fake.onSubjects = { [unowned self] in self.subjects("ready") }
        fake.onRequestChange = { text, state, png in
            ChangeRequest(id: "req-1", text: text, status: "queued", createdAt: "2026-09-20T10:00:00Z", log: [], last: nil, summary: nil, reason: nil, commit: nil, build: nil)
        }
        fake.onChangeRequests = { [ChangeRequest(id: "req-1", text: "the pen is too thin", status: "working", createdAt: "2026-09-20T10:00:00Z", log: ["working on req/req-1"], last: "working on req/req-1", summary: nil, reason: nil, commit: nil, build: nil)] }
        let library = library(fake)
        await library.launch()
        let sent = await library.changes.request("the pen is too thin", withPicture: true)
        XCTAssertEqual(sent.id, "req-1")
        XCTAssertEqual(fake.requests.count, 1)
        XCTAssertEqual(fake.requests[0].text, "the pen is too thin")
        XCTAssertEqual(fake.requests[0].state["screen"] as? String, "bookshelf", "the harness state travels")
        XCTAssertNotNil(fake.requests[0].png, "and a screenshot")
        XCTAssertEqual(library.changes.requests.first?.status, "working", "the list is refreshed after sending")
        XCTAssertNil(library.changes.error)

        _ = await library.changes.request("no picture", withPicture: false)
        XCTAssertNil(fake.requests[1].png)

        fake.onRequestChange = { _, _, _ in throw URLError(.cannotConnectToHost) }
        let kept = await library.changes.request("lost", withPicture: false)
        XCTAssertEqual(kept.status, ChangeRequest.keptHere, "a request the sprite does not take waits on the device")
        XCTAssertNil(library.changes.error)
    }

    /// Launch lands on the shelf: the active book is known, and its card
    /// says so, but the book is not opened for the reader.
    func testLaunchStaysOnTheShelf() async throws {
        let fake = FakeService()
        fake.onSubjects = { [unowned self] in self.subjects("ready") }
        let library = library(fake)
        await library.launch()
        XCTAssertEqual(library.activeSubjectID, "ai")
        XCTAssertEqual(library.subjects.count, 2)
        XCTAssertNil(library.session, "the shelf is the first screen")
    }

    /// The library as last seen shows without the server, and says so.
    func testTheLibraryShowsFromItsCacheWhenTheServerIsAway() async throws {
        let fake = FakeService()
        fake.onSubjects = { [unowned self] in self.subjects("ready") }
        let storage = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let first = Library(storage: storage, service: fake)
        await first.refresh()
        XCTAssertEqual(first.subjects.count, 2)

        let away = FakeService()  // every call fails
        let second = Library(storage: storage, service: away)
        XCTAssertEqual(second.subjects.map(\.id), ["ai", "primer-why"], "loaded from disk before any call")
        XCTAssertEqual(second.activeSubjectID, "ai")
        await second.refresh()
        XCTAssertEqual(second.subjects.count, 2, "a failed refresh keeps what was seen")
        XCTAssertEqual(second.shelfError, Library.offline)

        let empty = Library(storage: FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString), service: away)
        await empty.refresh()
        XCTAssertEqual(empty.shelfError, BookSession.unreachable, "nothing cached reads as unreachable")
    }

    /// A summary comes back into the card; the shelf is untouched.
    func testASummaryIsAnsweredInTheCard() async throws {
        let fake = FakeService()
        fake.onSubjects = { [unowned self] in self.subjects("ready") }
        fake.onCapture = { _ in CaptureResponse(scale: "summary", answerMd: "It is a robots.txt line.") }
        let library = library(fake)
        library.pendingCapture = Capture(text: "words")
        let reply = try await library.submitCapture(Capture(text: "words"), prompt: "what is this?", scale: .summary)
        XCTAssertEqual(reply.answerMd, "It is a robots.txt line.")
        XCTAssertEqual(library.captureAnswer, "It is a robots.txt line.")
        XCTAssertNotNil(library.pendingCapture, "the card stays up with the answer in it")
        XCTAssertNil(library.planning)
        XCTAssertEqual(fake.captures.first?.scale, .summary)
    }

    /// A primer capture from inside a book: the tutor's first question
    /// opens the planning card, the reader answers, the brief arrives, the
    /// build sends them to the shelf, and the primer opens when written.
    func testAPrimerIsPlannedThenOpensWhenWritten() async throws {
        let fake = FakeService()
        fake.onSubjects = { [unowned self] in self.subjects("planning") }
        fake.onCapture = { [unowned self] _ in self.planned("Which part matters to you?") }
        let library = library(fake)
        await library.refresh()
        await library.open("ai")
        library.pendingCapture = Capture(text: "words")

        let reply = try await library.submitCapture(Capture(text: "words"), prompt: "why?")
        XCTAssertEqual(reply.subject, "primer-why")
        XCTAssertNil(library.pendingCapture, "the capture card gave way")
        let plan = try XCTUnwrap(library.planning, "the planning card opened")
        XCTAssertEqual(plan.plan, [PlanMessage(role: "tutor", text: "Which part matters to you?")])
        XCTAssertFalse(plan.done)
        XCTAssertEqual(library.session?.subjectID, "ai", "planning does not close the book")
        XCTAssertTrue(library.subjects.contains(where: { $0.id == "primer-why" && $0.drafting }), "the draft is on the shelf")

        fake.onPlanTurn = { [unowned self] _, _ in self.planned("A primer on the ai-input part, then.", done: true, brief: "I want the ai-input part.", title: "Content-Signal") }
        await library.planReply("the ai-input part")
        let after = try XCTUnwrap(library.planning)
        XCTAssertEqual(after.plan.count, 3)
        XCTAssertEqual(after.plan[1], PlanMessage(role: "learner", text: "the ai-input part"))
        XCTAssertTrue(after.done)
        XCTAssertEqual(after.brief, "I want the ai-input part.")
        XCTAssertEqual(after.title, "Content-Signal")
        XCTAssertEqual(fake.planTurns.first?.text, "the ai-input part")

        fake.onBuild = { id in BuildResponse(subject: id, status: "authoring", title: "Content-Signal", book: nil) }
        fake.onSubjects = { [unowned self] in self.subjects("authoring") }
        await library.buildDraft()
        XCTAssertEqual(fake.builds, ["primer-why"])
        XCTAssertNil(library.planning)
        XCTAssertNil(library.session, "the shelf shows the primer being written")

        fake.onSubjects = { [unowned self] in self.subjects("ready") }
        try await waitForSession(library, "primer-why")
        XCTAssertEqual(library.session?.subjectID, "primer-why", "the primer opened on its own")
        XCTAssertEqual(library.session?.kind, "primer")
    }

    /// A book draft: the build starts a generation; the book opens when
    /// it arrives on the shelf under its own name.
    func testABookDraftOpensTheBookWhenItArrives() async throws {
        let fake = FakeService()
        fake.onSubjects = { [unowned self] in self.subjects("planning", scale: "book") }
        fake.onCapture = { _ in CaptureResponse(scale: "book", subject: "primer-why", status: "planning", title: "Why", replyMd: "Enough.", done: true, brief: "a book") }
        let library = library(fake)
        _ = try await library.submitCapture(Capture(text: "words"), prompt: "why?", scale: .book)
        XCTAssertEqual(library.planning?.isBook, true)
        fake.onBuild = { id in BuildResponse(subject: id, status: "building", title: nil, book: "why-book") }
        fake.onSubjects = { [unowned self] in self.subjects("building", scale: "book") }
        await library.buildDraft()
        XCTAssertTrue(library.subjects.contains(where: { $0.id == "primer-why" && $0.building && $0.authoring }))
        fake.onSubjects = { [unowned self] in
            self.subjects("building", scale: "book", extra: ",{\"id\":\"why-book\",\"title\":\"Why, the book\",\"kind\":\"book\"}")
        }
        try await waitForSession(library, "why-book")
        XCTAssertEqual(library.session?.subjectID, "why-book", "the book opened when it arrived")
    }

    /// Leaving the plan keeps the draft; the shelf reopens it with its
    /// conversation, and a discard removes it.
    func testADraftLeftOnTheShelfReopensAndCanBeDiscarded() async throws {
        let fake = FakeService()
        fake.onSubjects = { [unowned self] in self.subjects("planning") }
        fake.onCapture = { [unowned self] _ in self.planned("Which part?") }
        let library = library(fake)
        _ = try await library.submitCapture(Capture(text: "words"), prompt: "why?")
        library.planning = nil
        XCTAssertTrue(library.subjects.contains(where: { $0.id == "primer-why" && $0.drafting }))

        fake.onPlan = { id in
            PlanState(id: id, title: "Why", scale: "primer", status: "planning", error: nil, prompt: "why?",
                      source: PrimerSource(text: "words", url: nil, app: nil), brief: nil, done: false,
                      plan: [PlanMessage(role: "tutor", text: "Which part?")], book: nil)
        }
        await library.openDraft("primer-why")
        XCTAssertEqual(library.planning?.plan.count, 1)
        fake.onSubjects = { [unowned self] in self.subjects("ready", extra: "") }
        await library.discardDraft()
        XCTAssertEqual(fake.discards, ["primer-why"])
        XCTAssertNil(library.planning)
    }

    /// The capture tool inside a book: the passage lands in the capture
    /// card, credited to the book, and the tool goes down.
    func testAPassageOfTheOpenBookBecomesACapture() async throws {
        let fake = FakeService()
        fake.onSubjects = { [unowned self] in self.subjects("ready") }
        let library = library(fake)
        await library.refresh()
        await library.open("ai")
        let s = try XCTUnwrap(library.session)
        s.tool = .capture
        s.capturePassage("a model trained to do nothing but predict the next token")
        XCTAssertEqual(library.pendingCapture?.text, "a model trained to do nothing but predict the next token")
        XCTAssertEqual(library.pendingCapture?.sourceApp, "How AI Works")
        XCTAssertEqual(s.tool, .none, "the tool went down")
        XCTAssertEqual(library.session?.subjectID, "ai", "the book stays open under the card")
    }

    /// A primer that failed stays on the shelf with its error; nothing opens.
    func testAFailedPrimerStaysOnTheShelf() async throws {
        let fake = FakeService()
        fake.onSubjects = { [unowned self] in self.subjects("planning") }
        fake.onCapture = { [unowned self] _ in self.planned("Which part?") }
        fake.onBuild = { id in BuildResponse(subject: id, status: "authoring", title: "Why", book: nil) }
        let library = library(fake)
        _ = try await library.submitCapture(Capture(text: "words"), prompt: "why?")
        fake.onSubjects = { [unowned self] in self.subjects("authoring") }
        await library.buildDraft()
        fake.onSubjects = { [unowned self] in self.subjects("failed") }
        try await Task.sleep(nanoseconds: 300_000_000)
        XCTAssertNil(library.session)
        XCTAssertTrue(library.subjects.contains(where: { $0.id == "primer-why" && $0.failed }))
        XCTAssertEqual(try fakeNotices(library).sent.map(\.title), ["The primer could not be written"], "and the reader hears why")
    }

    // The reader may put the iPad down while the server writes: a word
    // when it is done, once, and none before.

    func testTheReaderIsToldWhenThePrimerIsWritten() async throws {
        let fake = FakeService()
        fake.onSubjects = { [unowned self] in self.subjects("planning") }
        fake.onCapture = { [unowned self] _ in self.planned("Which part?", done: true) }
        fake.onBuild = { id in BuildResponse(subject: id, status: "authoring", title: "Why", book: nil) }
        let library = library(fake)
        let notices = try fakeNotices(library)
        _ = try await library.submitCapture(Capture(text: "words"), prompt: "why?")
        fake.onSubjects = { [unowned self] in self.subjects("authoring") }
        await library.buildDraft()
        XCTAssertEqual(notices.prepared, 1, "the system is asked once there is something coming")
        XCTAssertTrue(notices.sent.isEmpty, "nothing to say while it is written")
        XCTAssertTrue(library.awaiting)

        fake.onSubjects = { [unowned self] in self.subjects("ready") }
        try await waitForSession(library, "primer-why")
        XCTAssertEqual(notices.sent.map(\.title), ["Your primer is ready"])
        XCTAssertEqual(notices.sent.first?.body, "Why")
        XCTAssertEqual(notices.sent.first?.id, "primer-why")
        await library.refresh()
        XCTAssertEqual(notices.sent.count, 1, "said once")
        XCTAssertFalse(library.awaiting)
    }

    /// A primer written while a book is open still gets its word: the
    /// shelf keeps checking back for it behind the book.
    func testAPrimerWrittenBehindAnOpenBookStillGetsItsWord() async throws {
        let fake = FakeService()
        fake.onSubjects = { [unowned self] in self.subjects("authoring") }
        let library = library(fake)
        let notices = try fakeNotices(library)
        await library.launch()
        await library.open("ai")
        fake.onSubjects = { [unowned self] in self.subjects("ready") }
        try await wait(for: "the word") { !notices.sent.isEmpty }
        XCTAssertEqual(notices.sent.map(\.title), ["Your primer is ready"])
        XCTAssertEqual(library.session?.subjectID, "ai", "the book stays open; the primer was not asked for here")
    }

    /// A book draft is watched under its book's name: the draft leaves
    /// the shelf when the book takes its place, and the word names the book.
    func testTheReaderIsToldWhenTheBookArrives() async throws {
        let fake = FakeService()
        fake.onSubjects = { [unowned self] in self.decode("""
        {"subjects":[{"id":"primer-why","title":"Why","kind":"primer","status":"building","scale":"book","book":"why-book","progress":"writing chapter 2 of 5"}]}
        """) }
        let library = library(fake)
        let notices = try fakeNotices(library)
        await library.refresh()
        XCTAssertTrue(notices.sent.isEmpty)
        fake.onSubjects = { [unowned self] in self.decode("""
        {"subjects":[{"id":"why-book","title":"Why, the book","kind":"book"}]}
        """) }
        try await wait(for: "the word") { !notices.sent.isEmpty }
        XCTAssertEqual(notices.sent.map(\.title), ["Your book is ready"])
        XCTAssertEqual(notices.sent.first?.body, "Why, the book")
        XCTAssertEqual(notices.sent.first?.id, "why-book")
    }

    func testTheReaderIsToldWhenABookCannotBeBuilt() async throws {
        let fake = FakeService()
        fake.onSubjects = { [unowned self] in self.decode("""
        {"subjects":[{"id":"primer-why","title":"Why","kind":"primer","status":"building","scale":"book","book":"why-book"}]}
        """) }
        let library = library(fake)
        let notices = try fakeNotices(library)
        await library.refresh()
        fake.onSubjects = { [unowned self] in self.decode("""
        {"subjects":[{"id":"primer-why","title":"Why","kind":"primer","status":"failed","error":"the model timed out","scale":"book","book":"why-book"}]}
        """) }
        try await wait(for: "the word") { !notices.sent.isEmpty }
        XCTAssertEqual(notices.sent.map(\.title), ["The book could not be built"])
        XCTAssertEqual(notices.sent.first?.body, "the model timed out")
    }

}

/// Notices as the tests see them: kept, not shown.
final class FakeNotices: NoticeSender {
    var sent: [(id: String, title: String, body: String)] = []
    var prepared = 0
    func prepare() { prepared += 1 }
    func notify(id: String, title: String, body: String) { sent.append((id, title, body)) }
}
