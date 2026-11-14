import BackgroundTasks
import Foundation
import PDFKit
import PencilKit

/// The bookshelf: every subject the server offers, which one is open, and
/// the connection they share. One `BookSession` per subject is kept alive
/// once opened, so switching books later costs nothing.
@MainActor
final class Library: ObservableObject {
    /// One shell for the app, kept across books; the sheet shows it.
    let shell = ShellSession()
    /// An imported book's pictures, fetched once and kept for reading
    /// where there is no server.
    private(set) lazy var bookAssets = BookAssets(service: service, storage: storage)
    @Published var shellShown = false
    @Published var requestsShown = false
    /// The "set up another device" code, on screen.
    @Published var deviceSetupShown = false
    @Published var settingsShown = false
    /// The shelves of the library, and the one open (a path of one id).
    @Published var shelves: [ShelfInfo] = []
    /// What the library's list shows: everything, one kind, or one shelf.
    /// Nil only on a narrow screen, where the sidebar stands alone.
    @Published var scope: LibraryScope? = .all
    /// How the list is ordered, in every scope; the reader's choice, kept
    /// on the device.
    @Published var order: LibrarySort {
        didSet { defaults.set(order.rawValue, forKey: "shelfOrder") }
    }
    private let defaults: UserDefaults
    /// Whether the book takes the breaks the server suggests. The reader's
    /// choice, off unless turned on in the settings; every session reads
    /// it from the same store.
    var breakTime: Bool {
        get { defaults.bool(forKey: BookSession.breakTimeKey) }
        set { defaults.set(newValue, forKey: BookSession.breakTimeKey); objectWillChange.send() }
    }
    #if DEBUG
    /// The last URL the app was opened with, for the harness.
    var lastOpenedURL: String?
    #endif
    /// The sprite agent's line in, off unless the reader turns it on.
    let agent = AgentLink()
    /// A capture waiting for its question; the capture card shows it.
    @Published var pendingCapture: Capture?
    /// A summary or a detail, answered in the capture card.
    @Published var captureAnswer: String?
    /// The call that wrote the capture's answer, for its About card.
    @Published var captureGenerated: GeneratedCall?
    /// A draft being planned in conversation; the planning card shows it.
    @Published var planning: PlanState?
    @Published var planBusy = false
    @Published var planError: String?
    private var shelfPoller: Task<Void, Never>?
    /// The check of the followed blogs in flight, so the shelf asks once.
    private var feedCheck: Task<Void, Never>?
    /// How often the shelf checks back while a primer is being written.
    var shelfPollInterval: TimeInterval = 4
    /// A word to the reader when something they asked for is done.
    var notices: NoticeSender = Notices.shared
    /// What the server is writing for the reader, as of the last look, by
    /// the id it will have when done (a book draft under its book's id)
    /// with the title to name it by.
    private var writing: [String: String] = [:]
    /// Change requests in the agent's hands, as of the last look.
    private var openRequests: Set<String> = []
    private var requestPoller: Task<Void, Never>?
    /// How often the requests are checked while one is in the agent's hands.
    var requestPollInterval: TimeInterval = 15
    /// The primer the reader just asked for: it opens on its own once the
    /// server has written it, as long as the reader is still on the shelf.
    private var awaitedPrimer: String?
    @Published var subjects: [SubjectInfo] = []
    /// The book the server says was last open, across every client.
    @Published var activeSubjectID: String?
    /// The open book, or nil for the shelf.
    @Published var session: BookSession?
    /// A PDF open in the reader; a book and a document are never open together.
    @Published var document: DocumentSession?
    /// The piece open for writing.
    @Published var piece: PieceSession?
    /// How long after a page turn the position goes to the server.
    var documentPositionDelay: TimeInterval = 2
    private var documentPush: Task<Void, Never>?
    private var documentDirty = false
    @Published var teaching = false
    @Published var shelfError: String?
    @Published var loadingShelf = false

    let sync = Sync()
    /// What the shelf and its books talk to: the connection, or a stand-in
    /// under test.
    let service: ChironService
    /// What the writing side talks to.
    let writer: WritingService
    /// Fly's record, searched with fly-search: only on the Mac, where the
    /// tool and its credentials are.
    var research: ResearchTool? = {
        #if targetEnvironment(macCatalyst)
        return FlySearchTool.standard()
        #else
        return nil
        #endif
    }()
    private var sessions: [String: BookSession] = [:]
    let storage: URL

    /// A newer build of the app than the one running, when the server has
    /// one; the shelf offers it.
    @Published var availableBuild: AppBuild?
    /// This app's own build number, CFBundleVersion.
    var runningBuild: Int = Int(Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "") ?? 0

    init(storage: URL? = nil, service: ChironService? = nil, writer: WritingService? = nil, defaults: UserDefaults = .standard) {
        self.storage = storage ?? Library.defaultStorage()
        self.service = service ?? sync
        self.writer = writer ?? (service as? WritingService) ?? sync
        self.defaults = defaults
        self.order = LibrarySort(rawValue: defaults.string(forKey: "shelfOrder") ?? "") ?? .recent
        agent.attach(self)
        loadShelfCache()
        loadQueue()
    }

    /// Change requests, newest first, as the server last told them.
    @Published var requests: [ChangeRequest] = []
    @Published var requestError: String?

    /// A change request the sprite has not taken (asleep, away, a body cut
    /// short on a poor link): kept on the device with where the reader
    /// was when they asked, and sent when the sprite answers. Nothing for
    /// the reader to send again.
    struct QueuedRequest: Codable, Identifiable, Equatable {
        var id: String
        var text: String
        var createdAt: String
        /// The harness state at the ask, as JSON.
        var state: Data
        var pngB64: String?
        /// Why the last try did not go, for the row.
        var lastError: String?
    }
    /// What waits on the device, in the order asked.
    @Published private(set) var queued: [QueuedRequest] = []
    private var sendingQueue = false

    /// The requests as the card lists them: what waits here, newest first,
    /// then the server's.
    var shownRequests: [ChangeRequest] { queued.reversed().map(Self.placeholder) + requests }

    private static func placeholder(_ q: QueuedRequest) -> ChangeRequest {
        var last = "Kept on this device until the sprite takes it."
        if let why = q.lastError { last += " Last try: \(why)." }
        return ChangeRequest(id: q.id, text: q.text, status: ChangeRequest.keptHere, createdAt: q.createdAt, log: [],
                             last: last, summary: nil, reason: nil, commit: nil, build: nil)
    }

    private var queueURL: URL { storage.appendingPathComponent("requests-queued.json") }

    private func saveQueue() {
        try? FileManager.default.createDirectory(at: storage, withIntermediateDirectories: true)
        if queued.isEmpty {
            try? FileManager.default.removeItem(at: queueURL)
        } else if let d = try? JSONEncoder().encode(queued) {
            try? d.write(to: queueURL)
        }
    }

    private func loadQueue() {
        guard let d = try? Data(contentsOf: queueURL),
              let q = try? JSONDecoder().decode([QueuedRequest].self, from: d) else { return }
        queued = q
    }

    /// Send what waits on the device, in order, until one does not go.
    /// What each became on the sprite, by the id it had here.
    @discardableResult
    func sendQueued() async -> [String: ChangeRequest] {
        var sent: [String: ChangeRequest] = [:]
        guard !sendingQueue else { return sent }
        sendingQueue = true
        defer { sendingQueue = false }
        while let q = queued.first {
            let state = ((try? JSONSerialization.jsonObject(with: q.state)) as? [String: Any]) ?? [:]
            do {
                let r = try await service.requestChange(text: q.text, state: state, screenshotPNG: q.pngB64.flatMap { Data(base64Encoded: $0) }, clientID: q.id)
                queued.removeAll { $0.id == q.id }
                saveQueue()
                sent[q.id] = r
                notices.prepare()
            } catch {
                if let i = queued.firstIndex(where: { $0.id == q.id }) { queued[i].lastError = Self.describe(error) }
                saveQueue()
                break
            }
        }
        return sent
    }

    private static func describe(_ error: Error) -> String {
        if let s = error as? ServiceError, case .status(let code) = s { return "the server answered \(code)" }
        return error.localizedDescription
    }

    /// Ask the agent on the sprite for a change, with where the reader is
    /// (the harness state and, if wanted, a screenshot) so it can see what
    /// was meant. The picture is whatever shows the problem best: one the
    /// reader picked, or failing that a picture of where they were when
    /// they asked. Returns the request as the sprite queued it, or as it
    /// waits on the device when the sprite did not take it.
    @discardableResult
    func requestChange(_ text: String, withPicture: Bool, picture: Data? = nil) async -> ChangeRequest {
        var state: [String: Any] = [:]
        var png: Data? = picture
        #if DEBUG
        state = AppCommands.state(self).filter { JSONSerialization.isValidJSONObject([$0.key: $0.value]) }
        if png == nil, withPicture { png = try? AppCommands.screenshot() }
        #endif
        let q = QueuedRequest(id: "kept-\(UUID().uuidString.lowercased().prefix(8))", text: text,
                              createdAt: ISO8601DateFormatter().string(from: Date()),
                              state: (try? JSONSerialization.data(withJSONObject: state)) ?? Data("{}".utf8),
                              pngB64: png?.base64EncodedString(), lastError: nil)
        queued.append(q)
        saveQueue()
        requestError = nil
        let sent = await sendQueued()
        if let r = sent[q.id] {
            await refreshRequests()
            return r
        }
        // The sprite did not take it: it waits here and goes when the
        // sprite answers; asking again this instant would only fail the
        // same way.
        watchRequests()
        return queued.first(where: { $0.id == q.id }).map(Self.placeholder) ?? Self.placeholder(q)
    }

    func refreshRequests() async {
        await sendQueued()
        guard let list = try? await service.changeRequests() else {
            // The sprite is away; what waits here is tried again later.
            if !queued.isEmpty { watchRequests() }
            return
        }
        requests = list
        // A request that was in the agent's hands and is out of them now:
        // done, merged with its build pending, failed, or stopped on a
        // question for the reader.
        for r in list where !r.open && openRequests.contains(r.id) {
            let title: String
            if r.waiting {
                title = "Chiron has a question"
            } else if r.merged {
                title = "Your change is in; its \(r.pending == "deploy" ? "deploy" : "build") is pending"
            } else if r.answered {
                title = "Chiron answered"
            } else {
                title = r.status == "ready" ? "Your change is built" : "The change could not be made"
            }
            let body = r.waiting ? r.question ?? r.text : r.answered ? r.summary ?? r.text : r.text
            notices.notify(id: "request-\(r.id)", title: title, body: body)
        }
        openRequests = Set(list.filter(\.open).map(\.id))
        watchRequests()
    }

    /// What machines behind the book posted since the last look, each a
    /// notice once. A device's first look only marks the place: what was
    /// posted before it ever looked is not news.
    func checkAlerts() async {
        let seen = defaults.string(forKey: "alertsSeen")
        guard let list = try? await service.alerts(since: seen), let newest = list.last else { return }
        if seen != nil {
            for a in list {
                notices.notify(id: "alert-\(a.at)", title: a.text, body: "from \(a.source)")
            }
        }
        defaults.set(newest.at, forKey: "alertsSeen")
    }

    /// Requests the agent stopped on, waiting for the reader's answer.
    var waitingOnReader: Int { requests.filter(\.waiting).count }

    /// The reader's answer to what the agent asked; the request goes back
    /// to the agent. False, with requestError set, when it did not go.
    func answerRequest(_ id: String, _ answer: String) async -> Bool {
        let answer = answer.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !answer.isEmpty else { return false }
        do {
            _ = try await service.answerRequest(id: id, answer: answer)
            requestError = nil
            await refreshRequests()
            return true
        } catch {
            requestError = "The sprite did not take the answer. Try again."
            return false
        }
    }

    /// While a request is in the agent's hands, or waits on the device for
    /// the sprite, the app checks back on its own, card open or not, so
    /// the request goes and the reader hears when it is done.
    private func watchRequests() {
        guard !openRequests.isEmpty || !queued.isEmpty, requestPoller == nil else { return }
        requestPoller = Task { [weak self] in
            guard let self else { return }
            try? await Task.sleep(nanoseconds: UInt64(self.requestPollInterval * 1_000_000_000))
            self.requestPoller = nil
            await self.refreshRequests()
            await self.checkForBuild()
        }
    }

    /// Something the reader is waiting on: a primer or a book being
    /// written, a change request in the agent's hands.
    var awaiting: Bool { !writing.isEmpty || !openRequests.isEmpty || !queued.isEmpty }

    /// Whatever was being written at the last look and is done now gets
    /// a word to the reader; whatever is being written now is remembered.
    private func noticeWriting() {
        let byID = Dictionary(subjects.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        for (id, title) in writing {
            if let s = byID[id] {
                guard !s.authoring else { continue }
                if s.failed {
                    notices.notify(id: id, title: "The primer could not be written", body: s.error ?? s.title)
                } else {
                    notices.notify(id: id, title: s.isPrimer ? "Your primer is ready" : "Your book is ready", body: s.title)
                }
            } else if let draft = subjects.first(where: { $0.book == id }) {
                // A book draft stays on the shelf until its book arrives or
                // its generation fails.
                guard !draft.authoring else { continue }
                if draft.failed {
                    notices.notify(id: id, title: "The book could not be built", body: draft.error ?? title)
                }
            }
            // Gone from the shelf altogether: discarded, or another device's
            // doing; nothing to say.
            writing[id] = nil
        }
        for s in subjects where s.authoring {
            writing[s.book ?? s.id] = s.title
        }
    }

    // MARK: - Away from the app

    /// The system's name for a look at the shelf while the app is in the
    /// background, so a notice can reach the reader in another app.
    nonisolated static let backgroundCheckID = "dev.mjbraun.chiron.check"

    /// Ask for a look at the shelf while the app is away: soon while
    /// something is awaited, and now and then otherwise, for the alerts a
    /// machine behind the book may post. The system decides when, if at all.
    func scheduleBackgroundCheck() {
        let request = BGAppRefreshTaskRequest(identifier: Self.backgroundCheckID)
        request.earliestBeginDate = Date().addingTimeInterval(awaiting ? 60 : 15 * 60)
        try? BGTaskScheduler.shared.submit(request)
    }

    /// The look itself: the shelf, the requests and the alerts, then the
    /// next look asked for.
    func backgroundCheck() async {
        await refresh()
        await refreshRequests()
        scheduleBackgroundCheck()
    }

    /// Back in front: what was waited on may be done.
    func resume() async {
        guard awaiting else { return }
        await refresh()
        await refreshRequests()
    }

    /// Ask the server for its latest build and offer it if it is newer
    /// than this one and finished; nothing to say otherwise.
    func checkForBuild() async {
        guard let latest = try? await service.latestBuild(), latest.status == "ready", latest.build > runningBuild else {
            availableBuild = nil
            return
        }
        availableBuild = latest
    }

    /// What a tap on Install opens: on iOS the itms-services link that
    /// has the system install over this app; on the Mac the zip itself.
    var installURL: URL? {
        guard let b = availableBuild, var base = URL(string: sync.baseURL) else { return nil }
        #if targetEnvironment(macCatalyst)
        base.append(path: b.macPath)
        return base
        #else
        base.append(path: b.manifestPath)
        var c = URLComponents()
        c.scheme = "itms-services"
        c.host = ""
        c.queryItems = [URLQueryItem(name: "action", value: "download-manifest"), URLQueryItem(name: "url", value: base.absoluteString)]
        return c.url
        #endif
    }

    /// Per-subject caches live in Application Support, not Documents: they
    /// are rebuilt from the server and have no business in a backup.
    static func defaultStorage() -> URL {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        var dir = base.appendingPathComponent("Chiron", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try? dir.setResourceValues(values)
        return dir
    }

    func refresh() async {
        loadingShelf = true
        defer { loadingShelf = false }
        do {
            let shelf = try await service.subjects()
            subjects = shelf.subjects
            shelves = shelf.shelves ?? []
            activeSubjectID = shelf.activeID
            shelfError = nil
            noticeWriting()
            // A shelf deleted elsewhere closes here.
            if case .shelf(let id) = scope, !shelves.contains(where: { $0.id == id }) { scope = .all }
            saveShelfCache(shelf)
            // The server is back: whatever was marked up while it was away goes up.
            await session?.pushAnnotations()
            await checkForBuild()
            await checkAlerts()
            checkFeeds()
        } catch {
            shelfError = subjects.isEmpty ? BookSession.unreachable : Library.offline
        }
        if let id = awaitedPrimer, let primer = subjects.first(where: { $0.id == id }), !primer.authoring {
            awaitedPrimer = nil
            if !primer.failed && session == nil { await open(id) }
        }
        // A primer still authoring turns into a book without the reader
        // asking: the shelf checks back while any card is grey.
        if subjects.contains(where: \.authoring), shelfPoller == nil {
            shelfPoller = Task { [weak self] in
                guard let self else { return }
                try? await Task.sleep(nanoseconds: UInt64(self.shelfPollInterval * 1_000_000_000))
                self.shelfPoller = nil
                if self.session == nil || self.awaitedPrimer != nil || !self.writing.isEmpty { await self.refresh() }
            }
        }
    }

    /// A capture with its question and its scale: a summary or a
    /// detail comes back into the card; a primer or a book opens its
    /// planning conversation.
    @discardableResult
    func submitCapture(_ c: Capture, prompt: String, scale: CaptureScale = .primer) async throws -> CaptureResponse {
        var req = CaptureRequest(prompt: prompt, scale: scale)
        let text = c.text.trimmingCharacters(in: .whitespacesAndNewlines)
        if !text.isEmpty { req.text = text }
        if let png = c.imagePNG { req.imagePngB64 = png.base64EncodedString() }
        req.sourceUrl = c.sourceURL
        req.sourceApp = c.sourceApp
        let reply = try await service.capture(req)
        if scale.immediate {
            captureAnswer = reply.answerMd ?? ""
            captureGenerated = reply.generated
            return reply
        }
        guard let id = reply.subject else { throw URLError(.badServerResponse) }
        var plan: [PlanMessage] = []
        if let line = reply.replyMd, !line.isEmpty { plan.append(PlanMessage(role: "tutor", text: line)) }
        let state = PlanState(id: id, title: reply.title ?? prompt, scale: scale.rawValue, status: reply.status ?? "planning",
                              error: nil, prompt: prompt,
                              source: PrimerSource(text: text.isEmpty ? nil : text, url: c.sourceURL, app: c.sourceApp),
                              brief: reply.brief, done: reply.done ?? false, plan: plan, book: nil)
        pendingCapture = nil
        captureAnswer = nil
        captureGenerated = nil
        await refresh()
        // One sheet gives way to the next; presenting both in the same
        // beat leaves the second unshown.
        try? await Task.sleep(nanoseconds: 350_000_000)
        planning = state
        return reply
    }

    /// A draft on the shelf reopens its conversation.
    func openDraft(_ id: String) async {
        do {
            planning = try await service.plan(subject: id)
            planError = nil
        } catch {
            shelfError = BookSession.unreachable
        }
    }

    /// The reader's next line to the tutor.
    func planReply(_ text: String) async {
        guard var state = planning else { return }
        let line = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !line.isEmpty else { return }
        state.plan.append(PlanMessage(role: "learner", text: line))
        planning = state
        planBusy = true
        planError = nil
        defer { planBusy = false }
        do {
            let turn = try await service.planTurn(subject: state.id, text: line)
            guard var now = planning, now.id == state.id else { return }
            if let reply = turn.replyMd { now.plan.append(PlanMessage(role: "tutor", text: reply)) }
            if turn.done == true {
                now.done = true
                now.brief = turn.brief
                if let t = turn.title, !t.isEmpty { now.title = t }
            }
            planning = now
        } catch {
            // The line stays in the transcript; the next send carries on.
            planError = "The tutor could not be reached. Send again."
        }
    }

    /// Build what the plan has: the reader lands on the shelf and the
    /// primer, or the book, opens when it is done.
    func buildDraft() async {
        guard let state = planning else { return }
        planBusy = true
        defer { planBusy = false }
        do {
            let built = try await service.build(subject: state.id)
            awaitedPrimer = built.book ?? built.subject
            planning = nil
            planError = nil
            notices.prepare()
            session?.persist()
            session = nil
            await refresh()
        } catch {
            planError = "The server could not start the build. Try again."
        }
    }

    /// The draft is not wanted after all.
    func discardDraft() async {
        guard let state = planning else { return }
        do {
            try await service.discard(subject: state.id)
            planning = nil
            planError = nil
            await refresh()
        } catch {
            planError = "The server could not discard it. Try again."
        }
    }

    static let offline = "The server is out of reach; this is the library as it was last seen."

    // The library as last seen, kept on disk so it shows without the server.

    private var shelfCacheURL: URL { storage.appendingPathComponent("library.json") }

    private func saveShelfCache(_ shelf: SubjectsResponse) {
        try? FileManager.default.createDirectory(at: storage, withIntermediateDirectories: true)
        if let d = try? JSONEncoder().encode(shelf) { try? d.write(to: shelfCacheURL) }
    }

    private func loadShelfCache() {
        guard let d = try? Data(contentsOf: shelfCacheURL),
              let shelf = try? JSONDecoder().decode(SubjectsResponse.self, from: d) else { return }
        subjects = shelf.subjects
        shelves = shelf.shelves ?? []
        activeSubjectID = shelf.activeID
    }

    // The library's shape: what is on no shelf, and what is on one, each
    // in the reader's order.

    var unfiled: [SubjectInfo] { order.apply(subjects.filter { $0.shelf == nil }) }

    func subjects(on shelf: String) -> [SubjectInfo] { order.apply(subjects.filter { $0.shelf == shelf }) }

    func shelf(_ id: String) -> ShelfInfo? { shelves.first { $0.id == id } }

    /// What the sidebar's pick holds, in the reader's order.
    func listed(in scope: LibraryScope) -> [SubjectInfo] {
        switch scope {
        case .all: return order.apply(subjects)
        case .kind(let k): return order.apply(subjects.filter { $0.libraryKind == k })
        case .shelf(let id): return subjects(on: id)
        }
    }

    /// Posts waiting across every followed blog.
    var unreadTotal: Int { subjects.reduce(0) { $0 + ($1.isFeed ? $1.unread ?? 0 : 0) } }

    /// What the reader is in the middle of: the one open, then whatever is
    /// started and not finished, and a primer still being written. A feed
    /// only while it is the one open; its unread count says the rest.
    var continuing: [SubjectInfo] {
        let open = subjects.filter { $0.id == activeSubjectID }
        return open + subjects.filter { $0.id != activeSubjectID && $0.underway }
    }

    func createShelf(named name: String) async {
        let trimmed = name.trimmingCharacters(in: .whitespaces)
        guard !trimmed.isEmpty else { return }
        do {
            _ = try await service.createShelf(name: trimmed)
            shelfError = nil
        } catch {
            shelfError = "The server could not make the shelf."
        }
        await refresh()
    }

    func renameShelf(_ id: String, to name: String) async {
        let trimmed = name.trimmingCharacters(in: .whitespaces)
        guard !trimmed.isEmpty else { return }
        do {
            _ = try await service.renameShelf(id, name: trimmed)
            shelfError = nil
        } catch {
            shelfError = "The server could not rename the shelf."
        }
        await refresh()
    }

    /// Deleting a shelf returns what it held to the library.
    func deleteShelf(_ id: String) async {
        do {
            try await service.deleteShelf(id)
            shelfError = nil
        } catch {
            shelfError = "The server could not delete the shelf."
        }
        await refresh()
    }

    /// File a subject on a shelf, or, with nil, back in the library.
    func move(_ subject: String, to shelf: String?) async {
        do {
            try await service.move(subject: subject, toShelf: shelf)
            shelfError = nil
        } catch {
            shelfError = "The server could not move it."
        }
        await refresh()
    }

    /// A server from another device's code: saved, selected, probed, and
    /// this device's ssh key enrolled when the link carries the shared key,
    /// as the settings sheet does on save.
    func adopt(_ link: ServerLink) async {
        let server = sync.servers.adopt(link)
        sync.baseURL = server.url
        await sync.probe()
        await refresh()
        if link.key != nil {
            _ = try? await sync.enrolDeviceKey(name: DeviceKeySection.deviceName)
        }
    }

    /// A chiron://capture/<id> URL, from the share extension or an intent.
    func receiveCapture(id: String) {
        guard let c = CaptureInbox.take(id) else { return }
        if let name = c.pdfFile {
            // A PDF shared in goes on the shelf as itself, not as text.
            let url = CaptureInbox.directory.appendingPathComponent(name)
            Task {
                await importPDF(at: url, title: c.sourceApp)
                try? FileManager.default.removeItem(at: url)
            }
            return
        }
        pendingCapture = c
    }

    /// At launch the app lands on the shelf; the book last open, on
    /// whichever client, is the card marked "Open now".
    func launch() async {
        await refresh()
        // A request left with the agent last time is watched again.
        await refreshRequests()
    }

    func open(_ id: String) async {
        let info = subjects.first(where: { $0.id == id })
        if let info, info.isPDF {
            await openDocument(info)
            return
        }
        if let info, info.isPiece {
            await openPiece(id: info.id, title: info.title)
            return
        }
        let s = sessions[id] ?? BookSession(
            subjectID: id,
            title: info?.title ?? id,
            service: service, storage: storage, defaults: defaults)
        if let k = info?.kind { s.kind = k }
        s.textVersion = info?.version ?? 0
        s.assets = bookAssets
        s.localTutor = LocalTutor.ifAvailable
        // A passage sent on from inside the book: the card opens over it,
        // naming the book as where the words came from.
        // A post opened in a followed blog stops counting as unread.
        if info?.isFeed == true {
            s.onChapterRead = { [weak self] unit in self?.markRead(subject: id, unit: unit) }
        }
        s.onCapture = { [weak self] text in
            self?.captureAnswer = nil
            self?.pendingCapture = Capture(text: text, sourceApp: s.title)
        }
        sessions[id] = s
        session = s
        activeSubjectID = id
        await s.open()
        s.refreshKept()
    }

    func closeBook() {
        session?.persist()
        session = nil
        if let p = piece {
            piece = nil
            // What was typed in the last moment goes up as the piece closes.
            Task { await p.flush() }
        }
        if let d = document {
            documentPush?.cancel()
            document = nil
            Task { await pushDocumentPosition(d) }
        }
        Task { await refresh() }
    }

    // MARK: - Writing

    private func openPiece(id: String, title: String) async {
        let p = PieceSession(id: id, title: title, service: writer, research: research)
        piece = p
        activeSubjectID = id
        shelfError = nil
        await p.load()
    }

    /// A new piece, opened to write in.
    func newPiece(titled title: String) async {
        let t = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !t.isEmpty else { return }
        do {
            let p = try await writer.createPiece(title: t)
            await openPiece(id: p.id, title: p.title)
            Task { await refresh() }
        } catch {
            shelfError = "The piece could not be made: \(error.localizedDescription)"
        }
    }

    // MARK: - Documents

    private var documentsDir: URL {
        let dir = storage.appendingPathComponent("documents", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir
    }

    private func documentFile(_ id: String) -> URL { documentsDir.appendingPathComponent("\(id).pdf") }
    private func documentVersionMarker(_ id: String) -> URL { documentsDir.appendingPathComponent("\(id).version") }

    /// The copy kept here is of this version of the document, or there is
    /// none: a revised copy put in place elsewhere is fetched anew.
    private func cachedDocument(_ info: SubjectInfo) -> URL? {
        let file = documentFile(info.id)
        guard FileManager.default.fileExists(atPath: file.path) else { return nil }
        let known = (try? String(contentsOf: documentVersionMarker(info.id), encoding: .utf8)).flatMap { Int($0.trimmingCharacters(in: .whitespacesAndNewlines)) } ?? 1
        guard known == (info.version ?? 1) else {
            try? FileManager.default.removeItem(at: file)
            return nil
        }
        return file
    }

    private func keepDocument(_ data: Data, id: String, version: Int) throws {
        try data.write(to: documentFile(id), options: .atomic)
        try Data(String(version).utf8).write(to: documentVersionMarker(id), options: .atomic)
    }

    /// The file is fetched once and kept, so the document opens offline.
    private func openDocument(_ info: SubjectInfo) async {
        let file = documentFile(info.id)
        if cachedDocument(info) == nil {
            do {
                let data = try await service.documentData(id: info.id)
                try keepDocument(data, id: info.id, version: info.version ?? 1)
            } catch {
                shelfError = "The PDF could not be fetched: \(error.localizedDescription)"
                return
            }
        }
        let d = DocumentSession(id: info.id, title: info.title, pages: info.pages ?? 0,
                                page: info.page ?? 0, position: 0, fileURL: file)
        // The ink drawn on the other device comes down with the document;
        // when the server is away the page opens clean and any ink drawn
        // now goes up on the next open.
        if let ink = try? await service.documentInk(id: info.id) {
            d.adopt(ink: ink)
        }
        d.onTurn = { [weak self, weak d] _, _ in
            guard let self, let d else { return }
            self.documentDirty = true
            self.scheduleDocumentPush(d)
        }
        d.onInk = { [weak self, weak d] _ in
            guard let self, let d else { return }
            self.scheduleDocumentPush(d)
        }
        // A passage of the PDF sent on: the card opens over the page,
        // naming the document and the page as where the words came from.
        d.onCapture = { [weak self, weak d] text, page in
            guard let self, let d else { return }
            self.captureAnswer = nil
            self.pendingCapture = Capture(text: text, sourceApp: "\(d.title), page \(page + 1)")
        }
        document = d
        shelfError = nil
    }

    private func scheduleDocumentPush(_ d: DocumentSession) {
        documentPush?.cancel()
        documentPush = Task { [weak self] in
            try? await Task.sleep(nanoseconds: UInt64((self?.documentPositionDelay ?? 2) * 1_000_000_000))
            guard !Task.isCancelled else { return }
            await self?.pushDocumentPosition(d)
        }
    }

    /// Whatever changed goes up: the page, and every page drawn on. A page
    /// the other device also drew on while apart comes back as a conflict
    /// with its ink, which lies over this one; nothing drawn is lost.
    private func pushDocumentPosition(_ d: DocumentSession) async {
        if documentDirty {
            documentDirty = false
            try? await service.documentPosition(id: d.id, page: d.page, position: d.position)
        }
        for page in d.takeDirtyInk() {
            guard let ink = d.ink[page] else { continue }
            let b64 = ink.dataRepresentation().base64EncodedString()
            do {
                switch try await service.putDocumentInk(id: d.id, page: page, inkB64: b64, baseVersion: d.inkVersions[page] ?? 0) {
                case .stored(let stored):
                    d.inkVersions[page] = stored.version
                case .conflict(let server):
                    if let theirs = Data(base64Encoded: server.inkB64).flatMap({ try? PKDrawing(data: $0) }) {
                        d.merge(theirs, on: page)
                    }
                    let merged = d.ink[page]?.dataRepresentation().base64EncodedString() ?? b64
                    if case .stored(let stored) = try await service.putDocumentInk(id: d.id, page: page, inkB64: merged, baseVersion: server.version) {
                        d.inkVersions[page] = stored.version
                    } else {
                        d.markInkDirty(page)
                    }
                }
            } catch {
                d.markInkDirty(page)
            }
        }
    }

    /// A PDF from Files or the share sheet goes to the server and onto the
    /// shelf; the title is the file's name unless the sender knew better.
    /// An EPUB the reader owns: it goes to the server whole, which reads
    /// it into a subject whose chapters are the book's own. Nothing about
    /// it is adapted; what the reader adds to it is theirs.
    func importBook(at url: URL, title: String? = nil) async {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        // Every EPUB is a zip, and every zip starts the same way.
        guard let data = try? Data(contentsOf: url), data.starts(with: [0x50, 0x4B, 0x03, 0x04]) else {
            shelfError = "\(url.lastPathComponent) is not an EPUB."
            return
        }
        let name = title?.trimmingCharacters(in: .whitespacesAndNewlines)
        do {
            _ = try await service.importBook(title: (name?.isEmpty == false ? name! : url.deletingPathExtension().lastPathComponent),
                                             data: data)
            shelfError = nil
            await refresh()
        } catch {
            shelfError = "The book could not be sent: \(error.localizedDescription)"
        }
    }

    /// A blog to follow: the feed goes up, the server reads its posts in
    /// as chapters, and it lands on the shelf with a count of what has
    /// not been read.
    func followFeed(_ link: String) async {
        guard let url = webLink(link) else {
            shelfError = "That is not a link Chiron can follow."
            return
        }
        loadingShelf = true
        defer { loadingShelf = false }
        do {
            let blog = try await service.followFeed(url: url)
            shelfError = nil
            pendingCapture = nil
            captureAnswer = nil
            await refresh()
            await open(blog.id)
        } catch {
            shelfError = "That blog could not be followed: \(error.localizedDescription)"
        }
    }

    /// Nothing polls on the server: it sleeps between readers. Opening
    /// the app is what asks the blogs what is new, and what came back
    /// goes on the shelf straight away.
    func checkFeeds() {
        guard feedCheck == nil, subjects.contains(where: \.isFeed) else { return }
        feedCheck = Task { [weak self] in
            guard let self else { return }
            defer { self.feedCheck = nil }
            guard let check = try? await self.service.checkFeeds(), check.added > 0 else { return }
            await self.refresh()
        }
    }

    /// Off the shelf: a blog no longer followed, a page, an imported book
    /// or a PDF no longer wanted. What the reader wrote on it goes with it.
    func forget(_ id: String) async {
        if session?.subjectID == id || document?.id == id { closeBook() }
        if planning?.id == id { planning = nil }
        sessions[id] = nil
        let primer = subjects.first(where: { $0.id == id })?.isPrimer == true
        let isPiece = subjects.first(where: { $0.id == id })?.isPiece == true
        let isPDF = subjects.first(where: { $0.id == id })?.isPDF == true
        let built = subjects.first(where: { $0.id == id })?.isBuiltBook == true
        if piece?.id == id { piece = nil }
        do {
            if isPiece {
                try await writer.deletePiece(id: id)
            } else if primer {
                try await service.deletePrimer(id: id)
            } else if isPDF {
                try await service.deleteDocument(id: id)
                try? FileManager.default.removeItem(at: documentFile(id))
                try? FileManager.default.removeItem(at: documentVersionMarker(id))
            } else if built {
                try await service.deleteSubject(id: id)
            } else {
                try await service.forgetReading(id: id)
            }
            shelfError = nil
        } catch {
            shelfError = "That could not be taken off the shelf: \(error.localizedDescription)"
        }
        await refresh()
    }

    /// A post the reader has opened is read, on every device.
    func markRead(subject: String, unit: String) {
        Task { try? await service.markRead(subject: subject, unit: unit) }
    }

    private func webLink(_ link: String) -> String? {
        let trimmed = link.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let url = URL(string: trimmed), let scheme = url.scheme?.lowercased(),
              scheme == "http" || scheme == "https", url.host != nil else { return nil }
        return trimmed
    }

    /// A page the reader is reading somewhere else: the link goes up, the
    /// server fetches the article and keeps it with its pictures, and it
    /// opens here as a reading. What is read is the writer's own words,
    /// so a highlight in it asks about the piece, not about a fragment
    /// of it.
    func readPage(_ link: String) async {
        guard let url = webLink(link) else {
            shelfError = "That is not a link Chiron can read."
            return
        }
        loadingShelf = true
        defer { loadingShelf = false }
        do {
            let page = try await service.readPage(url: url)
            shelfError = nil
            pendingCapture = nil
            captureAnswer = nil
            await refresh()
            await open(page.id)
        } catch {
            shelfError = "That page could not be read: \(error.localizedDescription)"
        }
    }

    /// A revised copy in the place of a PDF or an imported book: the
    /// shelf, the place in it and what the reader added stay with it, and
    /// the copy replaced is kept as a version. Says in a line what became
    /// of the ink or the chapters, or nil when it could not be done.
    func replace(_ id: String, with url: URL) async -> String? {
        let line = await put(id, inPlaceOf: url)
        // A refusal changed nothing on the shelf, and the error stays up.
        if line != nil { await refresh() }
        return line
    }

    private func put(_ id: String, inPlaceOf url: URL) async -> String? {
        guard let info = subjects.first(where: { $0.id == id }) else { return nil }
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        guard let data = try? Data(contentsOf: url) else {
            shelfError = "\(url.lastPathComponent) could not be read."
            return nil
        }
        if session?.subjectID == id || document?.id == id { closeBook() }
        sessions[id] = nil
        do {
            if info.isPrimer {
                guard let text = String(data: data, encoding: .utf8), !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
                    shelfError = "\(url.lastPathComponent) is not a text file."
                    return nil
                }
                _ = try await service.replaceUnitText(subject: id, unit: SubjectInfo.primerUnit, markdown: text)
                shelfError = nil
                return Self.textLine(authored: false)
            }
            if info.isPDF {
                guard data.starts(with: Array("%PDF".utf8)), let revised = PDFDocument(data: data) else {
                    shelfError = "\(url.lastPathComponent) is not a PDF."
                    return nil
                }
                let currentData: Data
                if let cached = cachedDocument(info), let kept = try? Data(contentsOf: cached) {
                    currentData = kept
                } else {
                    currentData = try await service.documentData(id: id)
                }
                let current = PDFDocument(data: currentData)
                let map = PageMap.map(old: current.map(PageMap.pages) ?? [], new: PageMap.pages(of: revised))
                let out = try await service.replaceDocument(id: id, pages: revised.pageCount, pageMap: map, data: data)
                try? keepDocument(data, id: id, version: out.document.version ?? 1)
                shelfError = nil
                return Self.inkLine(out.ink)
            }
            guard data.starts(with: [0x50, 0x4B, 0x03, 0x04]) else {
                shelfError = "\(url.lastPathComponent) is not an EPUB."
                return nil
            }
            let out = try await service.replaceReading(id: id, data: data)
            shelfError = nil
            return Self.chaptersLine(out.annotations)
        } catch {
            shelfError = "The revised copy could not be put in place: \(error.localizedDescription)"
            return nil
        }
    }

    /// One chapter of a built book, or a primer's text, as the markdown a
    /// revision is made from.
    func chapterText(_ id: String, unit: String) async -> String? {
        do {
            return try await service.unitText(subject: id, unit: unit)
        } catch {
            shelfError = "The chapter's text could not be fetched: \(error.localizedDescription)"
            return nil
        }
    }

    /// A revised markdown in a chapter's place. A primer is read as it is,
    /// so the revision is what the reader sees; a built book's chapter is
    /// written again from it the next time it opens.
    func replaceChapter(_ id: String, unit: String, with url: URL) async -> String? {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        guard let data = try? Data(contentsOf: url), let text = String(data: data, encoding: .utf8),
              !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            shelfError = "\(url.lastPathComponent) is not a text file."
            return nil
        }
        let authored = subjects.first(where: { $0.id == id })?.isPrimer != true
        if session?.subjectID == id { closeBook() }
        sessions[id] = nil
        do {
            _ = try await service.replaceUnitText(subject: id, unit: unit, markdown: text)
            shelfError = nil
        } catch {
            shelfError = "The revised copy could not be put in place: \(error.localizedDescription)"
            return nil
        }
        await refresh()
        await open(id)
        return Self.textLine(authored: authored)
    }

    static func textLine(authored: Bool) -> String {
        if authored {
            return "The revised text is in place. The chapter is written again from it when it next opens; marks whose words survive find them, and the rest wait at the top of the chapter."
        }
        return "The revised text is in place. Your marks find their words as it opens; a mark whose passage is gone waits at the top."
    }

    /// A page read from the web, fetched again in its place.
    func refetch(_ id: String) async -> String? {
        if session?.subjectID == id { closeBook() }
        sessions[id] = nil
        do {
            let out = try await service.refetchPage(id: id)
            shelfError = nil
            await refresh()
            return Self.chaptersLine(out.annotations)
        } catch {
            shelfError = "The page could not be fetched again: \(error.localizedDescription)"
            return nil
        }
    }

    static func inkLine(_ ink: ReplacedDocument.InkCarried) -> String {
        var parts = ["The revised copy is in place."]
        if ink.carried > 0 { parts.append("Ink on \(ink.carried) \(ink.carried == 1 ? "page" : "pages") came with it.") }
        if ink.detached > 0 { parts.append("Ink on \(ink.detached) \(ink.detached == 1 ? "page that is" : "pages that are") gone stays with the old version.") }
        return parts.joined(separator: " ")
    }

    static func chaptersLine(_ f: ReplacedReading.ChaptersFollowed) -> String {
        var parts = ["The revised copy is in place."]
        if f.carried + f.moved > 0 {
            parts.append("Your marks follow their chapters and find their words as each one opens; a mark whose passage is gone waits at the top of its chapter.")
        }
        if f.moved > 0 { parts.append("\(f.moved) \(f.moved == 1 ? "chapter is" : "chapters are") gone; its marks wait on the last chapter.") }
        return parts.joined(separator: " ")
    }

    func importPDF(at url: URL, title: String? = nil) async {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        guard let data = try? Data(contentsOf: url), data.starts(with: Array("%PDF".utf8)) else {
            shelfError = "\(url.lastPathComponent) is not a PDF."
            return
        }
        let name = title?.trimmingCharacters(in: .whitespacesAndNewlines)
        let pages = PDFDocument(data: data)?.pageCount ?? 0
        do {
            _ = try await service.uploadDocument(title: (name?.isEmpty == false ? name! : url.deletingPathExtension().lastPathComponent),
                                                 pages: pages, data: data)
            shelfError = nil
            await refresh()
        } catch {
            shelfError = "The PDF could not be sent: \(error.localizedDescription)"
        }
    }
}
