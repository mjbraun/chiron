import DevRequests
import SwiftUI
import UIKit
import UniformTypeIdentifiers

/// A piece open for writing: the writer's text, with the findings of the
/// pass shown highlighted where they are, and beside it (a sheet on the
/// phone) the findings to step through. The model flags; the writer
/// writes every word.
struct WritingView: View {
    @EnvironmentObject var library: Library
    @ObservedObject var piece: PieceSession
    @State private var exporting = false

    var body: some View {
        NavigationStack {
            PieceEditor(piece: piece)
                .ignoresSafeArea(edges: .bottom)
                .safeAreaInset(edge: .top, spacing: 0) { banners }
                .overlay(alignment: .bottomLeading) { status }
                .navigationTitle(piece.title)
                .toolbarTitleDisplayMode(.inline)
                .toolbar { toolbar }
                .inspector(isPresented: $piece.findingsShown) {
                    FindingsPanel(piece: piece)
                        .inspectorColumnWidth(min: 280, ideal: 340, max: 460)
                }
        }
        .fileExporter(isPresented: $exporting, document: MarkdownFile(text: piece.markdown),
                      contentType: MarkdownFile.type, defaultFilename: piece.title) { _ in }
        .sheet(isPresented: $piece.aboutShown) {
            PieceAboutSheet(piece: piece)
        }
        .sheet(isPresented: $piece.compareShown) {
            CompareSheet(piece: piece)
        }
        .sheet(isPresented: $piece.reviewShown) {
            ReviewSheet(piece: piece)
        }
        .sheet(isPresented: $piece.researchShown) {
            ResearchSheet(piece: piece)
        }
        .sheet(isPresented: $piece.settingsShown, onDismiss: { Task { await piece.reloadPasses() } }) {
            WritingSettingsView(service: piece.service)
        }
    }

    @ToolbarContentBuilder private var toolbar: some ToolbarContent {
        ToolbarItem(placement: .topBarLeading) {
            Button { library.closeBook() } label: {
                Label("Bookshelf", systemImage: "books.vertical")
            }
            .accessibilityLabel("Bookshelf")
            .barHelp("Back to the library")
        }
        ToolbarItemGroup(placement: .topBarTrailing) {
            Menu {
                Section("Run a pass") {
                    ForEach(piece.passes) { p in
                        Button(p.name) { Task { await piece.runPass(p.id) } }
                    }
                }
                Button { piece.reviewShown = true } label: {
                    Label("Add a review", systemImage: "text.bubble")
                }
                if piece.research != nil {
                    Section("Fly's record (this Mac)") {
                        Button { piece.researchShown = true } label: {
                            Label("Research with fly-search", systemImage: "magnifyingglass")
                        }
                        Button { Task { await piece.factCheck() } } label: {
                            Label("Fact-check against Fly", systemImage: "checkmark.seal")
                        }
                        .disabled(piece.researching != nil || piece.running)
                    }
                }
                Button { piece.settingsShown = true } label: {
                    Label("Edit the passes and prompt", systemImage: "slider.horizontal.3")
                }
            } label: {
                if piece.running {
                    Label("A pass is running", systemImage: "hourglass")
                } else {
                    Label("Passes", systemImage: "text.magnifyingglass")
                }
            }
            .accessibilityLabel("Passes")
            .barHelp(piece.running ? "A pass is running. Passes, reviews, and the global prompt" : "Run a pass, add a review, or edit the passes and the global prompt")
            Button { piece.previous() } label: { Label("Previous finding", systemImage: "chevron.up") }
                .keyboardShortcut("[", modifiers: .command)
                .disabled(piece.findings.isEmpty)
                .barHelp("Previous finding (⌘[)")
            Button { piece.next() } label: { Label("Next finding", systemImage: "chevron.down") }
                .keyboardShortcut("]", modifiers: .command)
                .disabled(piece.findings.isEmpty)
                .barHelp("Next finding (⌘])")
            Button { piece.compareShown = true } label: {
                Label("Compare blind", systemImage: "arrow.left.arrow.right")
            }
            .keyboardShortcut("b", modifiers: [.command, .shift])
            .barHelp("Compare a rewrite with the original, blind: a fresh model does not know which is new (⇧⌘B)")
        }
        ToolbarSpacer(.fixed, placement: .topBarTrailing)
        ToolbarItemGroup(placement: .topBarTrailing) {
            Button { exporting = true } label: {
                Label("Export as Markdown", systemImage: "square.and.arrow.up")
            }
            .keyboardShortcut("e", modifiers: [.command, .shift])
            .barHelp("Export the piece as a Markdown file (⇧⌘E)")
            Button { piece.aboutShown = true } label: {
                Label("About this piece", systemImage: "info.circle")
            }
            .barHelp("Title, this piece's prompt, and major revisions")
            Button { piece.findingsShown.toggle() } label: {
                Label("Findings", systemImage: "sidebar.right")
            }
            .keyboardShortcut("i", modifiers: [.command, .option])
            .barHelp("Show or hide the findings (⌥⌘I)")
            RequestButton()
        }
    }

    @ViewBuilder private var banners: some View {
        VStack(spacing: 0) {
            if let server = piece.conflict {
                VStack(alignment: .leading, spacing: 8) {
                    Text("This piece changed on another device while it changed here.")
                        .font(.callout.weight(.semibold))
                    Text("Whichever copy you keep, the other is kept as a revision.")
                        .font(.footnote).foregroundStyle(.secondary)
                    HStack {
                        Button("Keep this device's") { Task { await piece.resolve(keepMine: true) } }
                            .buttonStyle(.borderedProminent)
                        Button("Take the other's (\(server.text.split(whereSeparator: \.isWhitespace).count) words)") {
                            Task { await piece.resolve(keepMine: false) }
                        }
                        .buttonStyle(.bordered)
                    }
                }
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Color.orange.opacity(0.12))
            }
            if let err = piece.error {
                Text(err)
                    .font(.footnote)
                    .foregroundStyle(.red)
                    .padding(.horizontal, 12).padding(.vertical, 6)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(.bar)
            }
        }
    }

    private var status: some View {
        Text("\(piece.words) words · \(piece.dirty ? "saving" : "saved")")
            .font(Typography.sans(12, relativeTo: .caption))
            .monospacedDigit()
            .foregroundStyle(.secondary)
            .padding(.horizontal, 10).padding(.vertical, 4)
            .background(.regularMaterial, in: .capsule)
            .padding(12)
            .accessibilityIdentifier("piece-status")
    }
}

/// The writer's text, editable, with the shown pass's findings laid over
/// it: each one tinted, the one the writer is on stronger. Putting the
/// caret in a finding's words picks it in the list.
struct PieceEditor: UIViewRepresentable {
    @ObservedObject var piece: PieceSession

    static var font: UIFont { Typography.uiSerif(19) }

    func makeCoordinator() -> Coordinator { Coordinator(piece: piece) }

    func makeUIView(context: Context) -> UITextView {
        let tv = UITextView()
        tv.font = Self.font
        tv.textColor = .label
        tv.backgroundColor = .systemBackground
        tv.textContainerInset = UIEdgeInsets(top: 28, left: 28, bottom: 160, right: 28)
        tv.alwaysBounceVertical = true
        tv.keyboardDismissMode = .interactive
        tv.isFindInteractionEnabled = true
        tv.text = piece.text
        tv.delegate = context.coordinator
        tv.accessibilityIdentifier = "piece-editor"
        tv.accessibilityLabel = "The draft"
        context.coordinator.view = tv
        context.coordinator.paint()
        return tv
    }

    func updateUIView(_ tv: UITextView, context: Context) {
        let c = context.coordinator
        c.piece = piece
        if tv.text != piece.text {
            let sel = tv.selectedRange
            c.repaint()
            tv.text = piece.text
            let len = (piece.text as NSString).length
            tv.selectedRange = NSRange(location: min(sel.location, len), length: 0)
        }
        c.paint()
        if piece.selected != c.shownFinding {
            c.shownFinding = piece.selected
            if let id = piece.selected, let r = piece.located(id) {
                tv.scrollRangeToVisible(r)
            }
        }
    }

    final class Coordinator: NSObject, UITextViewDelegate {
        var piece: PieceSession
        weak var view: UITextView?
        var shownFinding: String?
        /// What was last laid over the text, so a redraw that changes
        /// none of it leaves the text alone.
        private var painted: [String]?

        init(piece: PieceSession) { self.piece = piece }

        func textViewDidChange(_ tv: UITextView) {
            MainActor.assumeIsolated { piece.edit(tv.text) }
        }

        func textViewDidChangeSelection(_ tv: UITextView) {
            // Typing inside a tinted finding must not carry the tint on.
            tv.typingAttributes = [.font: PieceEditor.font, .foregroundColor: UIColor.label]
            let sel = tv.selectedRange
            MainActor.assumeIsolated {
                piece.selection = sel
                guard sel.length == 0 else { return }
                for f in piece.findings {
                    if let r = piece.located(f.id), NSLocationInRange(sel.location, r) || sel.location == NSMaxRange(r) {
                        if piece.selected != f.id {
                            shownFinding = f.id
                            piece.select(f.id)
                        }
                        return
                    }
                }
            }
        }

        /// Forget what was painted: the text was replaced underneath it.
        func repaint() { painted = nil }

        /// Lay the findings over the text. Left alone while the keyboard
        /// is composing (marked text), which restyling would break.
        func paint() {
            guard let tv = view, tv.markedTextRange == nil else { return }
            let storage = tv.textStorage
            let all = NSRange(location: 0, length: storage.length)
            let found: [(NSRange, Bool)] = MainActor.assumeIsolated {
                piece.findings.filter { !$0.isWithdrawn }.compactMap { f in piece.located(f.id).map { ($0, f.id == piece.selected) } }
            }
            let signature = ["\(storage.length)"] + found.map { "\($0.0.location),\($0.0.length),\($0.1)" }
            guard signature != painted else { return }
            painted = signature
            storage.beginEditing()
            storage.removeAttribute(.backgroundColor, range: all)
            storage.removeAttribute(.underlineStyle, range: all)
            for (r, on) in found where NSMaxRange(r) <= storage.length {
                storage.addAttribute(.backgroundColor, value: UIColor.systemYellow.withAlphaComponent(on ? 0.55 : 0.22), range: r)
                if on { storage.addAttribute(.underlineStyle, value: NSUnderlineStyle.thick.rawValue, range: r) }
            }
            storage.endEditing()
        }
    }
}

/// The shown pass's findings, to step through, with the runs so far and
/// the revisions kept.
struct FindingsPanel: View {
    @ObservedObject var piece: PieceSession
    @State private var revisionShown: PieceRevision?
    @State private var noteShown: PieceNote?
    @State private var addingNote = false

    var body: some View {
        List {
            // The panel is where the writer acts on findings, and on the
            // phone it covers the draft's own banner.
            if let err = piece.error {
                Section {
                    Text(err).font(.footnote).foregroundStyle(.red)
                        .accessibilityIdentifier("findings-error")
                }
            }
            if let step = piece.researching {
                Section {
                    HStack(spacing: 8) {
                        ProgressView()
                        Text(step).font(.callout).foregroundStyle(.secondary)
                    }
                }
            }
            if piece.runs.isEmpty {
                Section {
                    Text("Run a pass from the magnifier. Each pass looks for one kind of problem and quotes where it is. It says what is wrong, never how to word it.")
                        .font(.callout).foregroundStyle(.secondary)
                }
            }
            if let run = piece.run {
                Section {
                    Picker("Pass", selection: Binding(get: { run.id }, set: { id in Task { await piece.show(run: id) } })) {
                        ForEach(piece.runs) { r in
                            Text("\(r.passName)\(r.isReview ? " (review)" : "") · \(stamp(r.startedAt))").tag(r.id)
                        }
                    }
                    .accessibilityIdentifier("run-picker")
                    if let example = piece.example {
                        VStack(alignment: .leading, spacing: 4) {
                            Text("How to apply this pass").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                            Text(example).font(Typography.sans(13, relativeTo: .caption)).textSelection(.enabled)
                        }
                        .accessibilityIdentifier("pass-example")
                    }
                    if run.running {
                        HStack(spacing: 8) {
                            ProgressView()
                            Text("Reading the draft for \(run.passName.lowercased())").foregroundStyle(.secondary)
                        }
                    } else if run.failed {
                        Text(run.error ?? "The pass failed.").font(.footnote).foregroundStyle(.red)
                    } else if piece.findings.isEmpty {
                        Text(run.isReview ? "Nothing left from this review." : "Nothing left from this pass.").foregroundStyle(.secondary)
                    }
                    ForEach(piece.findings) { f in
                        FindingRow(piece: piece, finding: f)
                    }
                } footer: {
                    if let n = run.dropped, n > 0 {
                        Text("\(n) more quoted words the draft does not hold, and were left out.")
                    }
                }
            }
            Section("Notes") {
                ForEach(piece.notes) { n in
                    Button {
                        noteShown = n
                    } label: {
                        Label {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(n.title).lineLimit(2)
                                Text("\(n.kind) · \(ByteCountFormatter.string(fromByteCount: Int64(n.size), countStyle: .file))")
                                    .font(.caption).foregroundStyle(.secondary)
                            }
                        } icon: {
                            Image(systemName: n.symbol)
                        }
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("note-\(n.title)")
                }
                .onDelete { idx in
                    let ids = idx.map { piece.notes[$0].id }
                    Task { for id in ids { await piece.deleteNote(id) } }
                }
                Button { addingNote = true } label: { Label("Add a note", systemImage: "plus") }
            }
            if !piece.revisions.isEmpty {
                Section("Revisions") {
                    ForEach(piece.revisions.reversed()) { r in
                        Button {
                            revisionShown = r
                        } label: {
                            VStack(alignment: .leading, spacing: 2) {
                                HStack {
                                    Text("Revision \(r.n)").font(.callout.weight(r.major == true ? .semibold : .regular))
                                    if r.major == true { Image(systemName: "bookmark.fill").foregroundStyle(.orange).font(.caption) }
                                    Spacer()
                                    Text(stamp(r.at)).font(.caption).foregroundStyle(.secondary)
                                }
                                if let note = r.note, !note.isEmpty {
                                    Text(note).font(.footnote).foregroundStyle(.secondary)
                                }
                            }
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .sheet(item: $revisionShown) { r in
            RevisionSheet(piece: piece, revision: r)
        }
        .sheet(item: $noteShown) { n in
            NoteSheet(piece: piece, note: n)
        }
        .sheet(isPresented: $addingNote) {
            AddNoteSheet(piece: piece)
        }
    }

    private func stamp(_ raw: String) -> String {
        guard let d = ISO8601DateFormatter().date(from: raw) else { return raw }
        return d.formatted(.dateTime.month(.abbreviated).day().hour().minute())
    }
}

struct FindingRow: View {
    @ObservedObject var piece: PieceSession
    let finding: Finding
    @State private var answer = ""

    private var on: Bool { piece.selected == finding.id }
    private var dealt: Bool { piece.dealtWith(finding.id) }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .firstTextBaseline) {
                if finding.quote.isEmpty {
                    Text("The whole piece").font(Typography.sans(13, weight: .semibold, relativeTo: .caption)).foregroundStyle(.secondary)
                } else {
                    Text(finding.quote)
                        .font(Typography.serifItalic(16))
                        .lineLimit(3)
                        .strikethrough(dealt)
                }
                Spacer()
                if finding.isWithdrawn {
                    Text("withdrawn").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                } else if dealt {
                    Text("rewritten").font(.caption.weight(.semibold)).foregroundStyle(.green)
                }
            }
            Text(finding.problem)
                .font(Typography.sans(14, relativeTo: .callout))
                .foregroundStyle(dealt || finding.isWithdrawn ? .secondary : .primary)
                .textSelection(.enabled)
            ForEach(Array((finding.thread ?? []).enumerated()), id: \.offset) { _, t in
                VStack(alignment: .leading, spacing: 2) {
                    Text(t.who == "writer" ? "You" : "Editor\(t.verdict.map { " · \($0)" } ?? "")")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(t.who == "writer" ? Color.accentColor : .orange)
                    Text(t.text).font(Typography.sans(13, relativeTo: .caption)).textSelection(.enabled)
                }
                .padding(.leading, t.who == "writer" ? 0 : 10)
            }
            if let fixes = finding.fixes, !fixes.isEmpty, !dealt {
                HStack(alignment: .firstTextBaseline) {
                    VStack(alignment: .leading, spacing: 2) {
                        ForEach(Array(fixes.enumerated()), id: \.offset) { _, x in
                            Text("\(x.from.trimmingCharacters(in: .whitespaces)) → \(x.to.isEmpty ? "(cut)" : x.to)")
                                .font(Typography.sans(13, weight: .semibold, relativeTo: .caption))
                        }
                    }
                    Spacer()
                    Button("Apply") { piece.applyFix(finding.id) }
                        .buttonStyle(.borderedProminent).controlSize(.small)
                        .disabled(!piece.canFix(finding.id))
                        .accessibilityIdentifier("apply-\(finding.id)")
                        .help("Make this change to the finding's words, and only those")
                }
            }
            if let last = piece.lastFix, last.finding == finding.id, piece.text == last.after {
                Button("Undo the fix") { Task { await piece.undoFix() } }
                    .buttonStyle(.bordered).controlSize(.small)
                    .help("Put the words back as they were")
            }
            if on {
                VStack(alignment: .leading, spacing: 6) {
                    TextField("Answer this: why it does not apply, or what you meant", text: $answer, axis: .vertical)
                        .lineLimit(1...5)
                        .textFieldStyle(.roundedBorder)
                        .font(.callout)
                        .accessibilityLabel("Your answer to the finding")
                    HStack {
                        Spacer()
                        if piece.reconsidering == finding.id {
                            ProgressView().controlSize(.small)
                            Text("Reconsidering").font(.caption).foregroundStyle(.secondary)
                        } else {
                            Button("Ask again") {
                                let t = answer
                                Task { if await piece.reply(to: finding.id, t) { answer = "" } }
                            }
                            .buttonStyle(.bordered).controlSize(.small)
                            .disabled(answer.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || piece.reconsidering != nil)
                            .accessibilityIdentifier("reply-\(finding.id)")
                            .help("Send your answer; the editor reconsiders the finding, and later passes are told")
                        }
                    }
                }
                HStack {
                    Button("Compare blind") { piece.compareShown = true }
                        .buttonStyle(.bordered).controlSize(.small)
                        .help("Compare your rewrite of this with the original, blind")
                    Spacer()
                    Button(role: .destructive) {
                        Task { await piece.dismiss(finding.id) }
                    } label: { Text("Dismiss") }
                        .buttonStyle(.bordered).controlSize(.small).tint(.red)
                        .help("Drop this finding from the list")
                }
            }
        }
        .padding(.vertical, 4)
        .contentShape(Rectangle())
        .onTapGesture { piece.select(finding.id) }
        .listRowBackground(on ? Color.yellow.opacity(0.18) : nil)
        .swipeActions {
            Button(role: .destructive) { Task { await piece.dismiss(finding.id) } } label: {
                Label("Dismiss", systemImage: "xmark")
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("finding-\(finding.id)")
    }
}

/// The piece's title and its own prompt: who it is for and what it must
/// land, which every pass reads.
struct PieceAboutSheet: View {
    @ObservedObject var piece: PieceSession
    @Environment(\.dismiss) private var dismiss
    @State private var title = ""
    @State private var prompt = ""
    @State private var note = ""

    var body: some View {
        NavigationStack {
            Form {
                Section("Title") {
                    TextField("Title", text: $title)
                }
                Section {
                    TextEditor(text: $prompt)
                        .frame(minHeight: 140)
                        .font(Typography.serif(16))
                        .accessibilityLabel("This piece's prompt")
                } header: {
                    Text("This piece's prompt")
                } footer: {
                    Text("Who it is for and the one thing it must land. Every pass reads it after the global prompt.")
                }
                Section {
                    TextField("What changed, for later", text: $note)
                    Button("Mark a major revision") {
                        let n = note
                        Task { await piece.markRevision(note: n) }
                        note = ""
                    }
                } header: {
                    Text("Revisions")
                } footer: {
                    Text("Every pass keeps the text it read. Mark the ones that matter: after a workshop, before a rewrite.")
                }
            }
            .navigationTitle("About this piece")
            .toolbarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") {
                        piece.rename(title)
                        piece.setPrompt(prompt)
                        dismiss()
                    }
                }
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
            }
            .onAppear {
                title = piece.title
                prompt = piece.prompt
            }
        }
        .presentationSizing(.form)
    }
}

/// The blind comparison: the words as they were and as they are, to a
/// fresh call that sees them in random order and nothing of which is
/// the rewrite.
struct CompareSheet: View {
    @ObservedObject var piece: PieceSession
    @Environment(\.dismiss) private var dismiss
    @State private var before = ""
    @State private var after = ""

    var body: some View {
        NavigationStack {
            Form {
                Section("Before") {
                    TextEditor(text: $before).frame(minHeight: 90).font(Typography.serif(16))
                        .accessibilityLabel("Before")
                }
                Section("After") {
                    TextEditor(text: $after).frame(minHeight: 90).font(Typography.serif(16))
                        .accessibilityLabel("After")
                }
                Section {
                    Button {
                        let (b, a) = (before, after)
                        Task { await piece.compare(before: b, after: a) }
                    } label: {
                        if piece.comparing { ProgressView() } else { Text("Compare blind") }
                    }
                    .accessibilityIdentifier("compare-run")
                    .disabled(piece.comparing || before.isBlank || after.isBlank)
                } footer: {
                    Text("A fresh call reads the two in random order and is told nothing of which is the rewrite, so it cannot favour the newer one.")
                }
                if let v = piece.verdict {
                    Section("Verdict") {
                        Text(v.better == "b" ? "After reads better." : v.better == "a" ? "Before reads better." : "Nothing between them.")
                            .font(.headline)
                        Text(v.why).textSelection(.enabled)
                    }
                }
            }
            .navigationTitle("Compare blind")
            .toolbarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } }
            }
            .onAppear {
                piece.verdict = nil
                (before, after) = piece.beforeAndAfter(piece.selected)
            }
        }
        .presentationSizing(.form)
    }
}

private extension String {
    var isBlank: Bool { trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
}

/// A piece as a Markdown file, for the save dialog.
struct MarkdownFile: FileDocument {
    static let type = UTType(filenameExtension: "md", conformingTo: .plainText) ?? .plainText
    static var readableContentTypes: [UTType] { [type] }
    var text: String

    init(text: String) { self.text = text }

    init(configuration: ReadConfiguration) throws {
        text = String(decoding: configuration.file.regularFileContents ?? Data(), as: UTF8.self)
    }

    func fileWrapper(configuration: WriteConfiguration) throws -> FileWrapper {
        FileWrapper(regularFileWithContents: Data(text.utf8))
    }
}

/// A note, read beside the draft.
struct NoteSheet: View {
    @ObservedObject var piece: PieceSession
    let note: PieceNote
    @Environment(\.dismiss) private var dismiss
    @State private var text: String?

    var body: some View {
        NavigationStack {
            ScrollView {
                if let text {
                    SelectableText(text: text, font: Typography.uiSerif(16))
                        .padding()
                } else {
                    ProgressView().padding()
                }
            }
            .navigationTitle(note.title)
            .toolbarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } }
            }
            .task { text = await piece.noteText(note.id) ?? "The note could not be fetched." }
        }
    }
}

/// Keep something beside the draft: pasted beats, an outline, research.
struct AddNoteSheet: View {
    @ObservedObject var piece: PieceSession
    @Environment(\.dismiss) private var dismiss
    @State private var title = ""
    @State private var kind = "notes"
    @State private var text = ""
    @State private var saving = false

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("Title", text: $title)
                    Picker("Kind", selection: $kind) {
                        ForEach(PieceNote.kinds, id: \.self) { Text($0).tag($0) }
                    }
                }
                Section("Text") {
                    TextEditor(text: $text).frame(minHeight: 240).font(Typography.serif(15))
                        .accessibilityLabel("The note's text")
                }
            }
            .navigationTitle("Add a note")
            .toolbarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Keep") {
                        saving = true
                        Task {
                            if await piece.addNote(title: title, kind: kind, text: text) { dismiss() }
                            saving = false
                        }
                    }
                    .disabled(saving || title.isBlank || text.isBlank)
                }
            }
        }
        .presentationSizing(.form)
    }
}

/// A review someone gave, pasted in: a person in the workshop, or a model
/// asked to check facts. Kept whole as a note; each comment, in the
/// reviewer's words, is pinned to the words of the draft it is about.
struct ReviewSheet: View {
    @ObservedObject var piece: PieceSession
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var text = ""

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("Whose review, or what kind", text: $name)
                        .accessibilityLabel("Review name")
                }
                Section {
                    TextEditor(text: $text).frame(minHeight: 280).font(Typography.serif(15))
                        .accessibilityLabel("The review")
                } header: {
                    Text("The review")
                } footer: {
                    Text("Each bullet or paragraph is one comment, kept as written. A comment that quotes the draft, or sits under a \"Line N\" heading, is pinned there; a model points the rest at the words they are about, and never changes what they say.")
                }
            }
            .navigationTitle("Add a review")
            .toolbarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Add") {
                        let (n, t) = (name, text)
                        dismiss()
                        Task { await piece.addReview(name: n.isBlank ? "Review" : n, text: t) }
                    }
                    .disabled(text.isBlank)
                }
            }
        }
        .presentationSizing(.form)
    }
}

/// Search Fly's Slack, Slab and Discourse from the Mac, and keep what is
/// useful beside the draft as source notes.
struct ResearchSheet: View {
    @ObservedObject var piece: PieceSession
    @Environment(\.dismiss) private var dismiss
    @State private var source = "slab"
    @State private var query = ""
    @State private var hits: [ResearchHit] = []
    @State private var picked = Set<String>()
    @State private var searching = false
    @State private var problem: String?

    var body: some View {
        NavigationStack {
            List {
                Section {
                    Picker("Where", selection: $source) {
                        Text("Slab").tag("slab")
                        Text("Discourse").tag("discourse")
                        Text("Slack").tag("slack")
                    }
                    .pickerStyle(.segmented)
                    HStack {
                        TextField("Search", text: $query)
                            .onSubmit { Task { await search() } }
                            .accessibilityLabel("Research query")
                        Button("Search") { Task { await search() } }
                            .disabled(searching || query.trimmingCharacters(in: .whitespaces).isEmpty)
                    }
                } footer: {
                    Text("Runs fly-search on this Mac. What you keep goes to the piece as a source note, on the sprite with the rest of the piece.")
                }
                if searching { ProgressView() }
                if let problem { Text(problem).font(.footnote).foregroundStyle(.red) }
                ForEach(hits) { h in
                    Button {
                        if picked.contains(h.id) { picked.remove(h.id) } else { picked.insert(h.id) }
                    } label: {
                        HStack(alignment: .top) {
                            Image(systemName: picked.contains(h.id) ? "checkmark.circle.fill" : "circle")
                                .foregroundStyle(picked.contains(h.id) ? Color.accentColor : .secondary)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(h.title).font(.callout.weight(.semibold)).lineLimit(2)
                                Text("\(h.place) · \(h.date)").font(.caption).foregroundStyle(.secondary)
                                if !h.snippet.isEmpty {
                                    Text(h.snippet).font(.caption).lineLimit(4)
                                }
                            }
                        }
                    }
                    .buttonStyle(.plain)
                }
            }
            .navigationTitle("Research")
            .toolbarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Done") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Keep \(picked.count)") {
                        let chosen = hits.filter { picked.contains($0.id) }
                        dismiss()
                        Task { _ = await piece.keepSources(chosen) }
                    }
                    .disabled(picked.isEmpty)
                }
            }
        }
        .presentationSizing(.page)
    }

    private func search() async {
        guard let tool = piece.research else { return }
        searching = true
        problem = nil
        defer { searching = false }
        do {
            hits = try await tool.search(source, query.trimmingCharacters(in: .whitespaces))
            picked = []
            if hits.isEmpty { problem = "Nothing found." }
        } catch {
            problem = error.localizedDescription
        }
    }
}

/// A kept revision, read only.
struct RevisionSheet: View {
    @ObservedObject var piece: PieceSession
    let revision: PieceRevision
    @Environment(\.dismiss) private var dismiss
    @State private var text: String?

    var body: some View {
        NavigationStack {
            ScrollView {
                if let text {
                    SelectableText(text: text, font: Typography.uiSerif(17))
                        .padding()
                } else {
                    ProgressView().padding()
                }
            }
            .navigationTitle("Revision \(revision.n)")
            .toolbarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } }
            }
            .task { text = await piece.revisionText(revision.n) ?? "The revision could not be fetched." }
        }
    }
}

/// The global prompt every pass runs behind, and the library of passes:
/// the writer's own, to edit into their list.
struct WritingSettingsView: View {
    let service: WritingService
    @Environment(\.dismiss) private var dismiss
    @State private var settings: WritingSettings?
    @State private var error: String?
    @State private var saving = false

    var body: some View {
        NavigationStack {
            Group {
                if let binding = Binding($settings) {
                    Form {
                        Section {
                            TextEditor(text: binding.global)
                                .frame(minHeight: 200)
                                .font(Typography.serif(15))
                                .accessibilityLabel("The global prompt")
                        } header: {
                            Text("Global prompt")
                        } footer: {
                            Text("Every pass runs behind this. No encouragement, no wording: whatever the model offers as wording is struck before you see it.")
                        }
                        Section("Passes") {
                            ForEach(binding.passes) { $p in
                                NavigationLink {
                                    PassEditor(pass: $p)
                                } label: {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(p.name)
                                        Text(p.prompt).font(.caption).foregroundStyle(.secondary).lineLimit(2)
                                    }
                                }
                            }
                            .onDelete { binding.passes.wrappedValue.remove(atOffsets: $0) }
                            .onMove { binding.passes.wrappedValue.move(fromOffsets: $0, toOffset: $1) }
                            Button {
                                binding.passes.wrappedValue.append(WritingPass(id: "", name: "New pass", prompt: ""))
                            } label: { Label("Add a pass", systemImage: "plus") }
                        }
                        if let error {
                            Text(error).foregroundStyle(.red).font(.callout)
                        }
                    }
                } else if let error {
                    Text(error).foregroundStyle(.red).padding()
                } else {
                    ProgressView()
                }
            }
            .navigationTitle("Passes and prompt")
            .toolbarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save") { Task { await save() } }
                        .disabled(settings == nil || saving)
                }
                ToolbarItem(placement: .topBarLeading) { EditButton() }
            }
            .task {
                do { settings = try await service.writingSettings() } catch {
                    self.error = "The passes could not be fetched: \(error.localizedDescription)"
                }
            }
        }
    }

    private func save() async {
        guard let s = settings else { return }
        saving = true
        defer { saving = false }
        do {
            settings = try await service.putWritingSettings(s)
            dismiss()
        } catch {
            self.error = "Not saved: every pass needs a name and a prompt, and the global prompt cannot be empty. (\(error.localizedDescription))"
        }
    }
}

struct PassEditor: View {
    @Binding var pass: WritingPass

    var body: some View {
        Form {
            Section("Name") { TextField("Name", text: $pass.name) }
            Section {
                TextEditor(text: Binding(get: { pass.example ?? "" }, set: { pass.example = $0 }))
                    .frame(minHeight: 90).font(Typography.serif(14))
                    .accessibilityLabel("How to apply this pass")
            } header: {
                Text("How to apply it")
            } footer: {
                Text("A before and an after, on text that is not yours. Shown with the findings; never sent to the model.")
            }
            Section {
                Toggle("Reads the piece's notes", isOn: Binding(get: { pass.notes ?? false }, set: { pass.notes = $0 }))
            } footer: {
                Text("The notes, sources and reviews go with the draft, for checking it against them. Other drafts never do.")
            }
            Section {
                TextEditor(text: $pass.prompt).frame(minHeight: 220).font(Typography.serif(15))
            } header: {
                Text("What this pass looks for")
            } footer: {
                Text("A mechanical check, not a matter of taste: say what to flag and what to leave alone.")
            }
        }
        .navigationTitle(pass.name)
    }
}
