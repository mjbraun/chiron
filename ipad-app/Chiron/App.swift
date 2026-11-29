import DevRequests
import SwiftUI
import UniformTypeIdentifiers

@main
struct ChironApp: App {
    @StateObject private var library = Library()
    @Environment(\.scenePhase) private var scenePhase

    var body: some Scene {
        WindowGroup {
            ContentView()
                .environmentObject(library)
                .environmentObject(library.changes)
                .task {
                    if let server = SelfTest.serverOverride {
                        library.sync.baseURL = server
                        await library.sync.probe()
                    }
                    #if targetEnvironment(macCatalyst)
                    MacServices.register()
                    BarToolTips.start()
                    #endif
                    #if DEBUG
                    KeyboardProbe.shared.start()
                    if Harness.requested {
                        Harness.shared.start(library)
                    }
                    #endif
                    if SelfTest.teachRequested {
                        library.teaching = true
                    } else if SelfTest.requested {
                        await SelfTest.run(library)
                    } else {
                        await library.launch()
                    }
                }
                .onChange(of: scenePhase) { phase in
                    if phase == .inactive || phase == .background {
                        library.session?.persist()
                    }
                    // Something being written or built for the reader is
                    // looked for while the app is away, and on its return.
                    if phase == .background {
                        library.scheduleBackgroundCheck()
                    } else if phase == .active {
                        Task { await library.resume() }
                    }
                }
                // The share extension and the capture intent hand over
                // through a URL naming a capture in the shared inbox; the
                // Camera app hands over another device's server setup.
                .onOpenURL { url in
                    #if DEBUG
                    library.lastOpenedURL = url.absoluteString
                    #endif
                    if let id = CaptureInbox.captureID(in: url) {
                        library.receiveCapture(id: id)
                    } else if let link = SetupLink(chiron: url) {
                        Task { await library.adopt(link) }
                    }
                }
                .onReceive(CaptureRouter.arrivals) { id in library.receiveCapture(id: id) }
        }
        .backgroundTask(.appRefresh(Library.backgroundCheckID)) {
            await library.backgroundCheck()
        }
    }
}

struct ContentView: View {
    @EnvironmentObject var library: Library
    @EnvironmentObject var changes: RequestsStore

    var body: some View {
        Group {
            if library.teaching {
                NavigationStack {
                    TeachView(sync: library.sync, demo: SelfTest.teachDemo)
                }
            } else if let session = library.session {
                BookView()
                    .environmentObject(session)
                    .id(session.subjectID)
            } else if let doc = library.document {
                DocumentReaderView(doc: doc)
                    .id(doc.id)
            } else if let piece = library.piece {
                WritingView(piece: piece)
                    .id(piece.id)
            } else {
                BookshelfView()
            }
        }
        // Fill the screen so the top-right chrome pins to the display corner.
        // Without this the stack shrinks to its content and the badge drifts
        // into the middle of the page on short screens.
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .sheet(isPresented: $changes.shown) {
            RequestsCard()
                .environmentObject(changes)
        }
        .sheet(isPresented: $library.shellShown) {
            ShellView(shell: library.shell)
                .environmentObject(library)
                .presentationSizing(.page)
                .interactiveDismissDisabled()
        }
        .sheet(item: $library.pendingCapture) { capture in
            CaptureCard(capture: capture)
                .environmentObject(library)
        }
        .sheet(item: $library.planning) { _ in
            PlanCard()
                .environmentObject(library)
        }
        .sheet(isPresented: $library.deviceSetupShown) {
            DeviceSetupView()
                .environmentObject(library)
        }
    }
}

/// One open book: whichever screen its session is on, with the chrome that
/// leads back to the contents and the shelf.
struct BookView: View {
    @EnvironmentObject var library: Library
    @EnvironmentObject var session: BookSession
    @Environment(\.horizontalSizeClass) private var sizeClass

    /// Regular width shows the contents as a sidebar beside the page;
    /// compact width (Split View, Slide Over) presents it over the page.
    private var sidebar: Bool { sizeClass == .regular }
    private var chromeHidden: Bool {
        if case .reading = session.screen { return session.chromeHidden }
        return false
    }

    var body: some View {
        HStack(spacing: 0) {
            if sidebar && session.contentsShown {
                ContentsList()
                    .frame(width: 320)
                    .transition(.move(edge: .leading))
                Divider()
            }
            page
        }
        .animation(.easeInOut(duration: 0.2), value: session.contentsShown)
        .sheet(isPresented: Binding(
            get: { !sidebar && session.contentsShown },
            set: { session.contentsShown = $0 })) {
            ContentsView()
                .environmentObject(session)
        }
        .sheet(item: $session.conflict) { c in
            ConflictCard(conflict: c)
                .environmentObject(session)
                .presentationDetents([.medium, .large])
        }
    }

    /// The page's chrome is the navigation bar and, while reading a book,
    /// a bottom bar: system bars, so they take the system's glass and the
    /// page scrolls beneath them. A tap on the page hides both.
    private var page: some View {
        NavigationStack {
            ZStack {
                switch session.screen {
                case .empty:
                    Color.clear
                case .placement:
                    if let screener = session.chapter?.screener {
                        PlacementView(screener: screener)
                    }
                case .series:
                    if let ch = session.chapter {
                        ItemFlowView(
                            title: ch.title,
                            subtitle: "A measurement, not a test. Answer what you can; \"I don't know\" is an answer.",
                            items: ch.check,
                            reveal: false,
                            submitLabel: "Finish",
                            flagged: session.flagged,
                            onFlag: { item, concern, response in
                                try await session.flag(item: item, concern: concern, response: response)
                            }
                        ) { responses in
                            await session.submitCheck(responses)
                        }
                    }
                case .reading:
                    if let chapter = session.chapter {
                        ReaderContainer(chapter: chapter)
                    }
                case .pretest:
                    if let ch = session.chapter {
                        ItemFlowView(
                            title: "Before you read",
                            subtitle: "You are not supposed to know these yet - answering wrong here is part of how the chapter calibrates.",
                            items: ch.pretest,
                            reveal: true,
                            submitLabel: "Start the chapter",
                            flagged: session.flagged,
                            onFlag: { item, concern, response in
                                try await session.flag(item: item, concern: concern, response: response)
                            }
                        ) { responses in
                            await session.submitPretest(responses)
                        }
                    }
                case .check:
                    if let ch = session.chapter {
                        ItemFlowView(
                            title: "Comprehension check - \(ch.title)",
                            subtitle: "Closed book. Rate your confidence before each reveal.",
                            items: ch.check,
                            reveal: true,
                            submitLabel: "Submit check",
                            onExit: { session.leaveCheck() },
                            flagged: session.flagged,
                            onFlag: { item, concern, response in
                                try await session.flag(item: item, concern: concern, response: response)
                            }
                        ) { responses in
                            await session.submitCheck(responses)
                        }
                    }
                case .results(let doc, let gate):
                    ResultsView(doc: doc, gate: gate)
                case .authoring:
                    AuthoringView()
                case .takingBreak(let suggestion):
                    BreakView(suggestion: suggestion)
                case .error(let message):
                    ErrorView(message: message)
                }

                if let wait = session.wait {
                    WaitOverlay(text: wait.rawValue)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .modifier(ChapterFiles(session: session))
            .navigationTitle(session.title)
            .toolbarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Button { library.closeBook() } label: {
                        Label("Bookshelf", systemImage: "books.vertical")
                    }
                    .accessibilityLabel("Bookshelf")
                    .barHelp("Back to the library")
                }
                ToolbarItem(placement: .topBarTrailing) {
                    ConnectionBadge(compact: true)
                }
                ToolbarSpacer(.fixed, placement: .topBarTrailing)
                ToolbarItemGroup(placement: .topBarTrailing) {
                    Button { session.contentsShown.toggle() } label: {
                        Label("Contents", systemImage: "list.bullet.rectangle")
                    }
                    .keyboardShortcut("c", modifiers: [.command, .shift])
                    .accessibilityLabel("Contents")
                    .barHelp("Contents (⇧⌘C)")
                    // Who wrote the chapter: shown only for one a model wrote.
                    if session.chapterProvenance != nil {
                        Button { session.showAbout() } label: {
                            Label("About this chapter", systemImage: "info.circle")
                        }
                        .keyboardShortcut("i", modifiers: [.command, .shift])
                        .accessibilityLabel("About this chapter")
                        .accessibilityHint("The model that wrote it, when, and the prompt")
                        .barHelp("About this chapter: the model that wrote it, when, and the prompt (⇧⌘I)")
                    }
                    if session.chapterIsText, session.chapter != nil {
                        ChapterMenu(session: session)
                    }
                    // The comments made on this chapter, out to whoever
                    // is to answer them: shown once there is one.
                    if let comments = session.commentsMarkdown {
                        ShareLink(item: comments, subject: Text("Comments on \(session.title)")) {
                            Label("Share comments", systemImage: "exclamationmark.bubble")
                        }
                        .accessibilityLabel("Share comments")
                        .barHelp("Share the comments on this chapter, each under its passage")
                    }
                    RequestButton()
                    ShellButton()
                }
                // A book read as it is turns pages: it has no check at the
                // end of a chapter to carry the reader on.
                if case .reading = session.screen, session.readsAsIs, session.chapter != nil {
                    ToolbarItemGroup(placement: .bottomBar) {
                        Button {
                            Task { await session.turnTo(session.previousChapter) }
                        } label: {
                            Label(session.previousChapter?.title ?? "Back", systemImage: "chevron.left")
                                .lineLimit(1)
                        }
                        .disabled(session.previousChapter == nil || session.busy)
                        .accessibilityLabel("Previous chapter")
                        .barHelp("Previous chapter")
                        Spacer()
                        Button {
                            Task { await session.turnTo(session.nextChapter) }
                        } label: {
                            Label(session.nextChapter?.title ?? "On", systemImage: "chevron.right")
                                .labelStyle(.titleAndIcon)
                                .lineLimit(1)
                        }
                        .buttonStyle(.borderedProminent)
                        .disabled(session.nextChapter == nil || session.busy)
                        .keyboardShortcut(.rightArrow, modifiers: .command)
                        .accessibilityLabel("Next chapter")
                        .barHelp("Next chapter (⌘→)")
                    }
                }
                if case .reading = session.screen, !session.readsAsIs, let chapter = session.chapter {
                    ToolbarItemGroup(placement: .bottomBar) {
                        if let state = session.bookState, !state.debt.isEmpty {
                            Button {
                                Task { await session.catchMeUp() }
                            } label: {
                                Label("Catch me up", systemImage: "arrow.uturn.backward.circle")
                            }
                            .disabled(session.busy)
                            .barHelp("Go back over what this chapter needs that you have not yet shown")
                        }
                        Spacer()
                        Button {
                            session.beginCheck()
                        } label: {
                            Text("Take the check")
                        }
                        .buttonStyle(.borderedProminent)
                        .keyboardShortcut(.return, modifiers: .command)
                        .disabled(session.busy)
                        .accessibilityHint("\(chapter.check.count) questions, closed book")
                        .barHelp("\(chapter.check.count) questions, closed book (⌘↩)")
                        Button("Skip") {
                            Task { await session.skipCheck() }
                        }
                        .tint(.orange)
                        .disabled(session.busy)
                        .barHelp("Go on without taking the check")
                    }
                }
            }
            .toolbar(chromeHidden ? .hidden : .visible, for: .navigationBar, .bottomBar)
            .sheet(item: $session.about) { p in
                ProvenanceCard(provenance: p, fetch: { subject, ref in
                    try await library.service.generated(subject: subject, ref: ref)
                })
            }
        }
        .animation(.easeInOut(duration: 0.2), value: chromeHidden)
    }
}

/// The library: a sidebar of what the reader is in the middle of, the
/// kinds of thing kept, and the shelves, beside a list of what is picked.
/// On a narrow screen the sidebar stands alone and the list comes in over it.
struct BookshelfView: View {
    @EnvironmentObject var library: Library

    @State private var namingShelf = false
    @State private var importingPDF = false
    @State private var newShelfName = ""
    @State private var readingLink = false
    @State private var link = ""
    @State private var namingPiece = false
    @State private var newPieceTitle = ""
    /// The sidebar shows from the start, in portrait too; it is how the
    /// library is found and filed.
    @State private var columns: NavigationSplitViewVisibility = .all

    var body: some View {
        NavigationSplitView(columnVisibility: $columns) {
            LibrarySidebar(newShelf: startNewShelf)
        } detail: {
            LibraryList(scope: library.scope ?? .all)
                .toolbar {
                    ToolbarItem(placement: .topBarLeading) {
                        ConnectionBadge(compact: true)
                    }
                    ToolbarItemGroup(placement: .topBarTrailing) {
                        addMenu
                        Button {
                            Task { await library.refresh() }
                        } label: { Label("Refresh the library", systemImage: "arrow.clockwise") }
                        .barHelp("Refresh the library")
                        Button {
                            library.settingsShown = true
                        } label: { Label("Server", systemImage: "gearshape") }
                        .barHelp("Servers, this device's key, and reading options")
                        RequestButton()
                        ShellButton()
                    }
                }
        }
        .navigationSplitViewStyle(.balanced)
        .task { await library.refresh() }
        // Every sheet carries the objects its view asks the environment
        // for. A sheet is its own presentation, and on the Mac its own
        // window: what the presenting view holds does not reach it, and a
        // view that asks for what is not there stops the app.
        .sheet(isPresented: $library.settingsShown) {
            ConnectionSettings(store: library.sync.servers)
                .environmentObject(library)
        }
        .fileImporter(isPresented: $importingPDF, allowedContentTypes: [.pdf, .epub]) { result in
            if case .success(let url) = result {
                Task {
                    if url.pathExtension.lowercased() == "epub" {
                        await library.importBook(at: url)
                    } else {
                        await library.importPDF(at: url)
                    }
                }
            }
        }
        .alert("Read a link", isPresented: $readingLink) {
            TextField("https://", text: $link)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            Button("Read it") { Task { await library.readPage(link) } }
            Button("Follow the blog") { Task { await library.followFeed(link) } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("A page is kept here to read and ask about. A feed is followed: its posts become chapters, newest first.")
        }
        .alert("New piece of writing", isPresented: $namingPiece) {
            TextField("Title", text: $newPieceTitle)
            Button("Start writing") { Task { await library.newPiece(titled: newPieceTitle) } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("You write every word. Passes flag what to look at again; they never offer wording.")
        }
        .alert("New shelf", isPresented: $namingShelf) {
            TextField("Name", text: $newShelfName)
            Button("Make it") { Task { await library.createShelf(named: newShelfName) } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("A shelf holds the books and primers you keep together.")
        }
    }

    private func startNewShelf() {
        newShelfName = ""
        namingShelf = true
    }

    /// Everything that puts something new in the library, in one place.
    private var addMenu: some View {
        Menu {
            Button {
                library.pendingCapture = Capture()
            } label: {
                Label("Capture", systemImage: "text.badge.plus")
            }
            .accessibilityHint("Paste something and ask about it; a primer appears in the library")
            Button {
                library.teaching = true
            } label: {
                Label("Teach me something else", systemImage: "sparkles")
            }
            Button {
                link = UIPasteboard.general.url?.absoluteString ?? ""
                readingLink = true
            } label: {
                Label("Read a link or follow a blog", systemImage: "link.badge.plus")
            }
            .accessibilityHint("A page on the web is read here; a feed is followed")
            Button {
                importingPDF = true
            } label: {
                Label("Import a PDF or EPUB", systemImage: "doc.badge.plus")
            }
            Button {
                newPieceTitle = ""
                namingPiece = true
            } label: {
                Label("New piece of writing", systemImage: "square.and.pencil")
            }
            Button(action: startNewShelf) {
                Label("New shelf", systemImage: "folder.badge.plus")
            }
        } label: {
            Label("Add to the library", systemImage: "plus")
        }
        .barHelp("Add to the library: capture, import, a link, a piece of writing, a shelf")
        .disabled(!library.sync.connected)
    }
}

/// Saved servers: pick one, add, edit, delete.
struct ConnectionSettings: View {
    @EnvironmentObject var library: Library
    @Environment(\.dismiss) private var dismiss
    @ObservedObject private var store: ServerStore
    @State private var editing: SavedServer?
    @State private var addingNew = false
    @State private var settingUp = false

    init(store: ServerStore) { self.store = store }

    var body: some View {
        NavigationStack {
            List {
                Section {
                    if store.servers.isEmpty {
                        Text("No servers saved yet.").foregroundStyle(.secondary)
                    }
                    ForEach(store.servers) { server in
                        Button {
                            store.select(server)
                            library.sync.baseURL = server.url
                            Task { await refresh() }
                        } label: {
                            HStack {
                                Image(systemName: server.id == store.selectedID
                                      ? "largecircle.fill.circle" : "circle")
                                    .foregroundStyle(server.id == store.selectedID ? Color.accentColor : .secondary)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(server.name)
                                    Text(server.url).font(.caption).foregroundStyle(.secondary)
                                }
                                Spacer()
                                Button {
                                    editing = server
                                } label: {
                                    Image(systemName: "pencil")
                                }
                                .buttonStyle(.borderless)
                                .accessibilityLabel("Edit \(server.name)")
                                .help("Edit \(server.name)")
                            }
                        }
                        .buttonStyle(.plain)
                    }
                    .onDelete { offsets in
                        offsets.map { store.servers[$0] }.forEach(store.delete)
                        if let s = store.selected { library.sync.baseURL = s.url }
                        Task { await library.sync.probe() }
                    }
                } header: {
                    Text("Servers")
                } footer: {
                    Text("Swipe a server to delete it. A server on the open internet lets this device in with a key of the device's own.")
                }

                Section {
                    Button {
                        addingNew = true
                    } label: {
                        Label("Add a server", systemImage: "plus")
                    }
                    Button {
                        settingUp = true
                    } label: {
                        Label("Set up another device", systemImage: "qrcode")
                    }
                    .disabled(store.selected == nil)
                }

                // Every device the server lets in, on an owner's device.
                DevicesSection(access: library.access)

                DeviceKeySection(sync: library.sync)

                ReadingSection()

                AgentSection(agent: library.agent)

                // What Claude holds through the MCP server on the sprite
                // (SPRITE-DEV-PLAN.md phase I); the list and the revoke
                // live in the shared package, like the approval card.
                GrantsSection().environmentObject(library.changes)

                Section { ConnectionBadge() }
            }
            .navigationTitle("Connection")
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") { dismiss() }
                }
            }
        }
        .sheet(isPresented: $addingNew) {
            ServerEditor(store: store, server: nil) { Task { await refresh() } }
                .environmentObject(library)
        }
        .sheet(item: $editing) { server in
            ServerEditor(store: store, server: server) { Task { await refresh() } }
                .environmentObject(library)
        }
        .sheet(isPresented: $settingUp) {
            DeviceSetupView()
                .environmentObject(library)
        }
    }

    private func refresh() async {
        if let s = store.selected { library.sync.baseURL = s.url }
        // A server saved with its own key is the moment to trade the key
        // for this device's token, and to enrol an owner's ssh key.
        await library.settle()
    }
}

/// This device's ssh key on the selected server: enrol it, see what the
/// server holds, revoke what should not be there.
struct DeviceKeySection: View {
    @ObservedObject var sync: Sync
    @State private var keys: [EnrolledKey] = []
    @State private var note: String?
    @State private var fingerprint: String?

    static var deviceName: String {
        // On a Mac the system calls every Catalyst app's device "iPad".
        #if targetEnvironment(macCatalyst)
        let name = macName(host: ProcessInfo.processInfo.hostName)
        #else
        let name = UIDevice.current.name
        #endif
        let allowed = name.filter { $0.isLetter || $0.isNumber || $0 == " " || $0 == "." || $0 == "_" || $0 == "-" || $0 == "'" }
        return allowed.isEmpty ? "iPad" : String(allowed.prefix(64))
    }

    /// A Mac's name from its host name: "Eisenhower.local" is Eisenhower.
    static func macName(host: String) -> String {
        let first = host.split(separator: ".").first.map(String.init) ?? ""
        return first.isEmpty || first == "localhost" ? "Mac" : first
    }

    var body: some View {
        Section {
            Button {
                Task { await enrol() }
            } label: {
                Label("Enroll this iPad's key", systemImage: "key")
            }
            .disabled(sync.serverID == nil || Credentials.token(for: sync.serverID!) == nil)
            if let note {
                Text(note).font(.footnote).foregroundStyle(.secondary)
            }
            ForEach(keys) { key in
                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(key.name.isEmpty ? key.type : key.name)
                        Text(key.fingerprint).font(.caption.monospaced()).foregroundStyle(.secondary)
                    }
                    Spacer()
                    if key.fingerprint == fingerprint {
                        Text("this iPad").font(.caption).foregroundStyle(.secondary)
                    }
                }
                .swipeActions {
                    Button(role: .destructive) {
                        Task { await revoke(key) }
                    } label: { Label("Revoke", systemImage: "trash") }
                }
            }
        } header: {
            Text("Shell access")
        } footer: {
            Text("The shell signs in with a key made on this iPad. Only an owner's device enrolls one; swipe a key to revoke it.")
        }
        .task(id: sync.serverID) { await load() }
    }

    private func load() async {
        do {
            keys = try await sync.serverKeys()
            note = nil
        } catch ServiceError.status(404) {
            keys = []
            note = "This server does not enroll keys (a Mac dev server, or the gate is not installed yet)."
        } catch {
            keys = []
            note = nil
        }
    }

    private func enrol() async {
        do {
            let r = try await sync.enrolDeviceKey(name: Self.deviceName)
            fingerprint = r.fingerprint
            note = r.installed ? "Enrolled as \(r.name)." : "Already enrolled as \(r.name)."
            await load()
        } catch ServiceError.status(let code) {
            note = code == 404 ? "This server does not enroll keys." : "The server refused the key (\(code))."
        } catch {
            note = error.localizedDescription
        }
    }

    private func revoke(_ key: EnrolledKey) async {
        try? await sync.revokeKey(fingerprint: key.fingerprint)
        await load()
    }
}

/// The reader's options for the book itself.
struct ReadingSection: View {
    @EnvironmentObject var library: Library

    var body: some View {
        Section {
            Toggle(isOn: Binding(get: { library.breakTime }, set: { library.breakTime = $0 })) {
                Label("Break time", systemImage: "moon.zzz")
            }
        } header: {
            Text("Reading")
        } footer: {
            Text("With this on, a long stretch or a finished chunk earns a timed break between the results and the next chapter. Off, the book goes straight on.")
        }
    }
}

/// Whether the sprite's agent may drive this app.
struct AgentSection: View {
    @ObservedObject var agent: AgentLink

    var body: some View {
        Section {
            Toggle(isOn: Binding(
                get: { agent.enabled },
                set: { on in
                    agent.enabled = on
                    if on { agent.start() } else { agent.stop() }
                })) {
                Label("Let the sprite's agent drive this app", systemImage: "hand.point.up.left")
            }
            if agent.enabled {
                Text(agent.connected ? "The agent is connected." : "Waiting for the server.")
                    .font(.footnote).foregroundStyle(.secondary)
            }
        } header: {
            Text("Agent")
        } footer: {
            Text("With this on, Claude Code on the sprite can open books, answer checks and take screenshots here, and a badge shows while it is connected.")
        }
    }
}

/// The chrome's way into the shell.
struct ShellButton: View {
    @EnvironmentObject var library: Library

    var body: some View {
        Button { library.shellShown = true } label: {
            Label("Shell", systemImage: "terminal")
        }
        .keyboardShortcut("`", modifiers: [.command])
        .accessibilityLabel("Shell")
        .barHelp("A shell on the sprite (⌘`)")
    }
}

/// Add or edit one server.
struct ServerEditor: View {
    @Environment(\.dismiss) private var dismiss
    @EnvironmentObject var library: Library
    @ObservedObject var store: ServerStore
    let server: SavedServer?
    let onSave: () -> Void

    @State private var name = ""
    @State private var url = ""
    @State private var key = ""
    /// Typing a server's key on a tablet keyboard without being able to see it is
    /// how you end up debugging a 401 that was a transposed character.
    @State private var revealKey = false
    @State private var scanning = false

    var body: some View {
        NavigationStack {
            Form {
                if server == nil {
                    Section {
                        if CodeScanner.available {
                            Button {
                                scanning = true
                            } label: {
                                Label("Scan a code", systemImage: "qrcode.viewfinder")
                            }
                        }
                        Button {
                            if let link = SetupLink(chironPasted: UIPasteboard.general.string ?? "") { take(link) }
                        } label: {
                            Label("Paste a setup link", systemImage: "doc.on.clipboard")
                        }
                    } footer: {
                        Text("The code, or the copied link, from \"Set up another device\" on a device that already has the server.")
                    }
                }
                Section("Name") {
                    TextField("Mac, sprite, ...", text: $name)
                        .autocorrectionDisabled()
                }
                Section("Address") {
                    TextField("http://192.168.2.1:8080", text: $url)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .keyboardType(.URL)
                }
                Section {
                    HStack(spacing: 8) {
                        Group {
                            if revealKey {
                                TextField("blank on the local network", text: $key)
                            } else {
                                SecureField("blank on the local network", text: $key)
                            }
                        }
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        Button {
                            revealKey.toggle()
                        } label: {
                            Image(systemName: revealKey ? "eye.slash" : "eye")
                        }
                        .buttonStyle(.borderless)
                        .accessibilityLabel(revealKey ? "Hide the key" : "Show the key")
                        .help(revealKey ? "Hide the key" : "Show the key")
                    }
                } header: {
                    Text("Server key")
                } footer: {
                    Text(server == nil
                         ? "The server's own key, for the first device only: this device trades it for a key of its own and forgets it. Every other device is set up from a code, with nothing typed."
                         : "Leave blank to keep what this device holds for the server.")
                }
            }
            .navigationTitle(server == nil ? "Add a server" : "Edit server")
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save") {
                        if let existing = server {
                            // What the device holds is its own token, not
                            // shown; blank keeps it.
                            store.update(existing, name: name, url: url,
                                         key: key.isEmpty ? Credentials.token(for: existing.id) : key)
                        } else {
                            store.add(name: name, url: url, key: key)
                        }
                        onSave()
                        dismiss()
                    }
                    .disabled(url.trimmingCharacters(in: .whitespaces).isEmpty)
                }
            }
            .onAppear {
                if let s = server {
                    name = s.name
                    url = s.url
                }
            }
            .sheet(isPresented: $scanning) {
                CodeScanner { link in
                    scanning = false
                    take(link)
                }
            }
        }
    }
}

extension ServerEditor {
    /// A setup link is the whole of a server's setup: its invite is
    /// traded at once, since it is good only briefly, and the editor goes.
    private func take(_ link: SetupLink) {
        Task {
            await library.adopt(link)
            dismiss()
        }
    }
}

/// Whether the server is reachable, and whether the sprite's agent has the
/// app. In a toolbar it is the symbols alone; on a page, the words too.
struct ConnectionBadge: View {
    @EnvironmentObject var library: Library
    @ObservedObject private var agentState = AgentBadgeState.shared
    var compact = false

    var body: some View {
        let connected = library.sync.connected
        Group {
            if compact {
                labels(connected).labelStyle(.iconOnly).font(.body)
                    .help(connected ? (agentState.driven ? "Server connected; the sprite's agent is driving this app" : "Server connected") : "Server offline")
            } else {
                labels(connected).labelStyle(.titleAndIcon).font(.caption)
            }
        }
        .task {
            while !Task.isCancelled {
                await library.sync.probe()
                try? await Task.sleep(nanoseconds: 15_000_000_000)
            }
        }
    }

    private func labels(_ connected: Bool) -> some View {
        HStack(spacing: 10) {
            if agentState.driven {
                Label("driven by the agent", systemImage: "hand.point.up.left.fill")
                    .foregroundStyle(.purple)
                    .accessibilityLabel("The sprite's agent is driving this app")
            }
            Label(connected ? "connected" : "offline", systemImage: connected ? "wifi" : "wifi.slash")
                .foregroundStyle(connected ? .green : .orange)
                .accessibilityLabel(connected ? "Server connected" : "Server offline")
        }
    }
}


/// The badge's view of the agent link, mirrored so the badge (which is
/// used in several places) needs no extra plumbing.
@MainActor
final class AgentBadgeState: ObservableObject {
    static let shared = AgentBadgeState()
    @Published var driven = false
}
