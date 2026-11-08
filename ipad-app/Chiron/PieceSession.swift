import Foundation

/// One piece open for writing: the text as the writer types it, saved to
/// the server a moment after they stop, and the passes run over it with
/// the findings of the one shown, found in the text as it is now.
@MainActor
final class PieceSession: ObservableObject, Identifiable {
    let id: String
    let service: WritingService
    @Published private(set) var title: String
    @Published private(set) var text = ""
    @Published private(set) var prompt = ""
    @Published private(set) var version = 0
    @Published private(set) var runs: [PieceRun] = []
    @Published private(set) var revisions: [PieceRevision] = []
    @Published private(set) var notes: [PieceNote] = []
    @Published private(set) var passes: [WritingPass] = []
    @Published private(set) var loaded = false
    /// The run whose findings are shown; the newest when nil.
    @Published var shownRun: String?
    /// The finding the writer is on.
    @Published var selected: String?
    /// The server's copy, when it and this device both changed the piece.
    @Published private(set) var conflict: Piece?
    @Published var error: String?
    @Published private(set) var comparing = false
    @Published var verdict: CompareVerdict?
    /// The editor's selection, for a comparison's "after".
    /// Not published: it changes with every step of a drag, and a redraw
    /// on each one restyles the text under the selection.
    var selection = NSRange(location: 0, length: 0)
    /// The findings list beside the text (a sheet on the phone).
    @Published var findingsShown = true
    /// The sheets the writing view raises.
    @Published var aboutShown = false
    @Published var compareShown = false
    @Published var settingsShown = false
    @Published var reviewShown = false

    /// Where the shown run's findings are in the text now: found in the
    /// revision the pass read, carried across the edits since, and kept
    /// up as the writer types. An edit into a finding's words touches it.
    struct Anchor: Equatable {
        var range: NSRange
        var touched: Bool
    }
    @Published private(set) var anchors: [String: Anchor] = [:]
    private var revisionTexts: [Int: String] = [:]

    var saveDelay: TimeInterval = 1.5
    var pollEvery: TimeInterval = 3

    private var textDirty = false
    private var pendingTitle: String?
    private var pendingPrompt: String?
    private var saveTask: Task<Void, Never>?
    private var saving = false

    /// Fly's record, searched from the Mac; nil everywhere else.
    let research: ResearchTool?

    init(id: String, title: String, service: WritingService, research: ResearchTool? = nil) {
        self.id = id
        self.title = title
        self.service = service
        self.research = research
    }

    // MARK: - Loading and saving

    func load() async {
        do {
            let d = try await service.piece(id: id)
            adopt(d.piece)
            runs = d.runs
            revisions = d.revisions
            notes = d.notes ?? []
            loaded = true
            error = nil
        } catch {
            self.error = "The piece could not be fetched: \(error.localizedDescription)"
        }
        if let set = try? await service.writingSettings() { passes = set.passes }
        await anchor()
        if shownRun == nil, selected == nil { selected = findings.first?.id }
        for r in runs where r.running { await poll(r.id) }
    }

    private func adopt(_ p: Piece) {
        title = p.title
        text = p.text
        prompt = p.prompt
        version = p.version
    }

    var dirty: Bool { textDirty || pendingTitle != nil || pendingPrompt != nil }

    func edit(_ newText: String) {
        guard newText != text else { return }
        let e = FindingLocator.edit(from: text, to: newText)
        anchors = anchors.mapValues { Self.carry($0, across: e) }
        text = newText
        textDirty = true
        scheduleSave()
    }

    func rename(_ t: String) {
        let t = t.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !t.isEmpty, t != title else { return }
        title = t
        pendingTitle = t
        scheduleSave()
    }

    func setPrompt(_ p: String) {
        guard p != prompt else { return }
        prompt = p
        pendingPrompt = p
        scheduleSave()
    }

    /// An anchor after one edit: shifted by an edit before it, left by one
    /// after it, touched by one into it.
    static func carry(_ a: Anchor, across e: (at: Int, removed: Int, inserted: Int)) -> Anchor {
        var a = a
        let start = a.range.location, end = NSMaxRange(a.range)
        let delta = e.inserted - e.removed
        if e.at + e.removed <= start {
            a.range.location += delta
        } else if e.at >= end {
            // after it: nothing moves
        } else {
            a.touched = true
            let from = min(start, e.at)
            let to = max(end + delta, e.at + e.inserted)
            a.range = NSRange(location: from, length: max(0, to - from))
        }
        return a
    }

    private func scheduleSave() {
        saveTask?.cancel()
        let delay = saveDelay
        saveTask = Task { [weak self] in
            if delay > 0 { try? await Task.sleep(for: .seconds(delay)) }
            guard !Task.isCancelled else { return }
            await self?.save()
        }
    }

    /// Save now whatever is waiting.
    func flush() async {
        saveTask?.cancel()
        await save()
    }

    private func save() async {
        guard dirty, !saving, conflict == nil, loaded else { return }
        saving = true
        defer { saving = false }
        let change = PieceChange(baseVersion: version, text: textDirty ? text : nil, title: pendingTitle, prompt: pendingPrompt)
        let sentText = text
        do {
            switch try await service.putPiece(id: id, change) {
            case .stored(let p):
                version = p.version
                // What was typed while the save was out goes with the next.
                if text == sentText { textDirty = false }
                if pendingTitle == change.title { pendingTitle = nil }
                if pendingPrompt == change.prompt { pendingPrompt = nil }
                error = nil
            case .conflict(let server):
                conflict = server
            }
        } catch {
            self.error = "Not saved yet: \(error.localizedDescription). It is kept here and goes up on the next save."
        }
    }

    /// Both devices changed the piece. Keeping this device's copy saves it
    /// over the other's; taking the other's first keeps this one as a
    /// marked revision, so neither is lost.
    func resolve(keepMine: Bool) async {
        guard let server = conflict else { return }
        conflict = nil
        version = server.version
        if keepMine {
            textDirty = true
            await save()
            return
        }
        let mine = text
        do {
            if case .stored(let p) = try await service.putPiece(id: id, PieceChange(baseVersion: version, text: mine)) {
                version = p.version
                let kept = try await service.markRevision(id: id, note: "This device's copy, set aside for the other's")
                revisions.append(kept)
                if case .stored(let back) = try await service.putPiece(id: id, PieceChange(baseVersion: version, text: server.text)) {
                    adopt(back)
                }
            }
            textDirty = false
            error = nil
        } catch {
            self.error = "The other copy could not be taken: \(error.localizedDescription)"
        }
    }

    // MARK: - Passes

    var running: Bool { runs.contains(where: \.running) }

    var run: PieceRun? {
        if let id = shownRun, let r = runs.first(where: { $0.id == id }) { return r }
        return runs.first
    }

    /// The shown run's findings the writer has not dismissed.
    var findings: [Finding] { run?.findings.filter { !$0.isDismissed } ?? [] }

    func located(_ finding: String) -> NSRange? {
        guard findings.contains(where: { $0.id == finding }), let a = anchors[finding], !a.touched else { return nil }
        return a.range
    }

    /// The writer has rewritten its words, or they are gone.
    func dealtWith(_ finding: String) -> Bool {
        guard let f = run?.findings.first(where: { $0.id == finding }), !f.quote.isEmpty else { return false }
        return anchors[finding]?.touched ?? true
    }

    /// Find the shown run's findings in the text as it is now.
    func anchor() async {
        guard let r = run else {
            anchors = [:]
            return
        }
        var base = revisionTexts[r.revision]
        if base == nil, let t = await revisionText(r.revision) {
            revisionTexts[r.revision] = t
            base = t
        }
        // Without the revision the best guess is the text as it stands.
        let from = base ?? text
        let mapping = from == text ? nil : FindingLocator.mapping(from: from, to: text)
        var out: [String: Anchor] = [:]
        for f in r.findings {
            guard let at = FindingLocator.range(of: f, in: from) else { continue }
            if let m = mapping {
                let (range, touched) = m.map(at)
                out[f.id] = Anchor(range: range, touched: touched)
            } else {
                out[f.id] = Anchor(range: at, touched: false)
            }
        }
        anchors = out
    }

    /// The text saved first, so the pass reads what is on the screen.
    func runPass(_ pass: String) async {
        await flush()
        guard conflict == nil else {
            error = "Settle which copy to keep before running a pass."
            return
        }
        do {
            let r = try await service.startRun(id: id, pass: pass)
            runs.insert(r, at: 0)
            shownRun = r.id
            selected = nil
            anchors = [:]
            error = nil
            await poll(r.id)
        } catch {
            self.error = "The pass could not start: \(error.localizedDescription)"
        }
    }

    /// A review someone gave: kept whole as a note, and its comments, in
    /// the reviewer's words, shown like a pass's findings.
    func addReview(name: String, text: String) async {
        await flush()
        guard conflict == nil else {
            error = "Settle which copy to keep before adding a review."
            return
        }
        do {
            let r = try await service.addReview(id: id, name: name, text: text)
            runs.insert(r, at: 0)
            shownRun = r.id
            selected = nil
            anchors = [:]
            error = nil
            if let n = try? await service.piece(id: id).notes { notes = n }
            await poll(r.id)
        } catch {
            self.error = "The review could not be added: \(error.localizedDescription)"
        }
    }

    // MARK: - Notes

    func addNote(title: String, kind: String, text: String) async -> Bool {
        do {
            notes.append(try await service.addNote(id: id, title: title, kind: kind, text: text))
            error = nil
            return true
        } catch {
            self.error = "The note could not be kept: \(error.localizedDescription)"
            return false
        }
    }

    func noteText(_ note: String) async -> String? {
        try? await service.note(id: id, note: note).text
    }

    func deleteNote(_ note: String) async {
        do {
            try await service.deleteNote(id: id, note: note)
            notes.removeAll { $0.id == note }
        } catch {
            self.error = "The note could not be removed: \(error.localizedDescription)"
        }
    }

    private func poll(_ run: String) async {
        while runs.first(where: { $0.id == run })?.running == true {
            if pollEvery > 0 { try? await Task.sleep(for: .seconds(pollEvery)) }
            guard !Task.isCancelled else { return }
            guard let r = try? await service.run(id: id, run: run) else { continue }
            replace(r)
        }
        if self.run?.id == run {
            await anchor()
            if selected == nil { selected = findings.first?.id }
        }
    }

    private func replace(_ r: PieceRun) {
        if let i = runs.firstIndex(where: { $0.id == r.id }) { runs[i] = r }
    }

    func show(run: String) async {
        shownRun = run
        await anchor()
        selected = findings.first?.id
    }

    func select(_ finding: String?) { selected = finding }

    func next() { step(1) }
    func previous() { step(-1) }

    private func step(_ by: Int) {
        let list = findings
        guard !list.isEmpty else { return }
        guard let cur = selected, let i = list.firstIndex(where: { $0.id == cur }) else {
            selected = (by > 0 ? list.first : list.last)?.id
            return
        }
        selected = list[(i + by + list.count) % list.count].id
    }

    func dismiss(_ finding: String) async {
        guard let r = run else { return }
        let list = findings
        if selected == finding, let i = list.firstIndex(where: { $0.id == finding }) {
            selected = list.count > 1 ? list[(i + 1) % list.count].id : nil
        }
        do {
            replace(try await service.setDismissed(id: id, run: r.id, finding: finding, dismissed: true))
        } catch {
            if await runGone(error) { return }
            self.error = "That could not be dismissed: \(error.localizedDescription)"
        }
    }

    /// A run this device still shows was deleted on the server (from
    /// another device, or by `chiron write unrun`). Anything sent to it
    /// fails as not found; the piece's runs are fetched afresh and the
    /// writer is told.
    private func runGone(_ error: Error) async -> Bool {
        guard let e = error as? ServiceError, case .status(404) = e else { return false }
        await reloadRuns()
        self.error = "That run is no longer on the server, so the piece's runs are shown afresh. Try again on the current one."
        return true
    }

    /// The piece's runs, notes and revisions as the server has them now.
    func reloadRuns() async {
        guard let d = try? await service.piece(id: id) else { return }
        runs = d.runs
        revisions = d.revisions
        notes = d.notes ?? notes
        if let shown = shownRun, !runs.contains(where: { $0.id == shown }) { shownRun = nil }
        selected = nil
        await anchor()
        selected = findings.first?.id
    }

    // MARK: - Answering a finding

    /// The finding the editor is reconsidering now.
    @Published private(set) var reconsidering: String?

    /// The writer's answer to a finding; the editor reconsiders it and
    /// says whether it stands, is withdrawn or narrowed. Later passes are
    /// told what the writer said.
    func reply(to finding: String, _ text: String) async -> Bool {
        guard let r = run, !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return false }
        await flush()
        reconsidering = finding
        defer { reconsidering = nil }
        do {
            replace(try await service.reply(id: id, run: r.id, finding: finding, text: text))
            error = nil
            return true
        } catch {
            if await runGone(error) { return false }
            self.error = "The editor could not reconsider it: \(error.localizedDescription). Your answer was kept."
            if let fresh = try? await service.run(id: id, run: r.id) { replace(fresh) }
            return false
        }
    }

    // MARK: - Export

    /// The piece as a Markdown file: its title as the heading, unless the
    /// draft opens on a heading of its own, and a final newline.
    var markdown: String {
        var body = text
        while body.hasSuffix("\n") { body.removeLast() }
        body += "\n"
        let lead = body.drop { $0 == "\n" }
        if lead.hasPrefix("# ") { return String(lead) }
        return "# \(title)\n\n" + body
    }

    /// The worked example of the pass the shown run came from.
    var example: String? {
        guard let r = run, !r.isReview else { return nil }
        return passes.first { $0.id == r.pass }?.example.flatMap { $0.isEmpty ? nil : $0 }
    }

    // MARK: - Research (the Mac)

    @Published var researchShown = false
    /// Where a fact-check has got to, for the panel; nil when none runs.
    @Published private(set) var researching: String?

    /// The most a fact-check keeps of what it found, and of any one
    /// document: the Accuracy pass reads it with the rest of the notes.
    static let factCheckBudget = 300_000
    static let factCheckDocument = 40_000

    /// Hits fetched whole and kept as source notes, one each.
    func keepSources(_ hits: [ResearchHit]) async -> Int {
        guard let tool = research else { return 0 }
        var kept = 0
        for (i, hit) in hits.enumerated() {
            researching = "Fetching \(i + 1) of \(hits.count): \(hit.title)"
            do {
                let text = try await tool.fetch(hit)
                if await addNote(title: "\(hit.sourceName): \(hit.title)", kind: "source", text: FlySearchOutput.note(hit, text)) {
                    kept += 1
                }
            } catch {
                self.error = "\(hit.title) could not be fetched: \(error.localizedDescription)"
            }
        }
        researching = nil
        return kept
    }

    /// Check the draft's facts against Fly's record: the model proposes
    /// searches from the draft alone, the Mac runs them and keeps what
    /// they find as one source note, and the Accuracy pass reads it.
    func factCheck() async {
        guard let tool = research else { return }
        await flush()
        do {
            researching = "Choosing what to look up"
            let queries = try await service.researchQueries(id: id)
            var text = "Fact-check research for \"\(title)\", fetched with fly-search on \(Date().formatted(date: .abbreviated, time: .shortened)).\n"
            var seen = Set<String>()
            var budget = Self.factCheckBudget
            var found = 0
            for (i, q) in queries.enumerated() where budget > 0 {
                researching = "Searching \(i + 1) of \(queries.count): \(q.query)"
                text += "\n\n=== Search: \(q.query) (\(q.source)) - checks: \(q.claim)\n"
                let hits: [ResearchHit]
                do { hits = try await tool.search(q.source, q.query) } catch {
                    text += "(the search failed: \(error.localizedDescription))\n"
                    continue
                }
                if hits.isEmpty { text += "(nothing found)\n" }
                for hit in hits.prefix(2) where !seen.contains(hit.id) && budget > 0 {
                    seen.insert(hit.id)
                    let body: String
                    if hit.source == "slack" {
                        // A Slack hit's message is what was found; its whole
                        // thread is fetched only when the message is short.
                        body = hit.snippet.count > 400 ? hit.snippet : ((try? await tool.fetch(hit)) ?? hit.snippet)
                    } else {
                        guard let doc = try? await tool.fetch(hit) else { continue }
                        body = doc
                    }
                    let piece = String(FlySearchOutput.note(hit, body).prefix(min(Self.factCheckDocument, budget)))
                    text += "\n--- \(hit.sourceName): \(hit.title)\n\(piece)\n"
                    budget -= piece.count
                    found += 1
                }
            }
            guard found > 0 else {
                researching = nil
                error = "The fact-check found nothing in Slack, Slab or Discourse to check against."
                return
            }
            researching = "Keeping what was found"
            guard await addNote(title: "Fact-check research, \(Date().formatted(date: .abbreviated, time: .omitted))", kind: "source", text: text) else {
                researching = nil
                return
            }
            researching = nil
            await runPass("accuracy")
        } catch {
            researching = nil
            self.error = "The fact-check could not start: \(error.localizedDescription)"
        }
    }

    // MARK: - Fixes

    /// The text before and after the last fix applied, for its undo.
    @Published private(set) var lastFix: (finding: String, before: String, after: String)?

    /// A finding's fixes can be applied while its words are untouched.
    func canFix(_ finding: String) -> Bool {
        guard let f = findings.first(where: { $0.id == finding }), let fixes = f.fixes, !fixes.isEmpty else { return false }
        return located(finding) != nil
    }

    /// Apply a finding's fixes to its words, and only its words.
    func applyFix(_ finding: String) {
        guard let f = findings.first(where: { $0.id == finding }), let fixes = f.fixes,
              let r = located(finding) else { return }
        let s = text as NSString
        var words = s.substring(with: r)
        for x in fixes {
            if let at = words.range(of: x.from) { words.replaceSubrange(at, with: x.to) }
        }
        let before = text
        edit(s.replacingCharacters(in: r, with: words))
        lastFix = (finding, before, text)
    }

    /// Put the words back, while nothing else has changed since.
    func undoFix() async {
        guard let f = lastFix, text == f.after else { return }
        lastFix = nil
        edit(f.before)
        // Carried edit by edit, the finding was touched; found afresh from
        // its revision, it is where it was.
        await anchor()
    }

    // MARK: - Revisions and comparison

    func markRevision(note: String) async {
        await flush()
        do {
            let r = try await service.markRevision(id: id, note: note)
            revisions.removeAll { $0.n == r.n }
            revisions.append(r)
            error = nil
        } catch {
            self.error = "The revision could not be marked: \(error.localizedDescription)"
        }
    }

    func revisionText(_ n: Int) async -> String? {
        try? await service.revision(id: id, n: n).text
    }

    /// What a comparison starts from for a finding: before, the sentence
    /// it was in when the pass read it; after, the words selected, or the
    /// sentence it is in now.
    func beforeAndAfter(_ finding: String?) -> (before: String, after: String) {
        var after = selectedText
        guard let finding, let r = run, let f = r.findings.first(where: { $0.id == finding }) else { return ("", after) }
        var before = f.quote
        if let base = revisionTexts[r.revision], let at = FindingLocator.range(of: f, in: base) {
            before = FindingLocator.sentence(around: at, in: base)
        }
        if after.isEmpty, let a = anchors[finding] {
            after = FindingLocator.sentence(around: a.range, in: text)
        }
        return (before, after)
    }

    var words: Int {
        var n = 0
        text.enumerateSubstrings(in: text.startIndex..., options: [.byWords, .substringNotRequired]) { _, _, _, _ in n += 1 }
        return n
    }

    var selectedText: String {
        let s = text as NSString
        guard selection.length > 0, NSMaxRange(selection) <= s.length else { return "" }
        return s.substring(with: selection)
    }

    func compare(before: String, after: String) async {
        comparing = true
        defer { comparing = false }
        do {
            verdict = try await service.compare(piece: id, a: before, b: after)
            error = nil
        } catch {
            self.error = "No comparison: \(error.localizedDescription)"
        }
    }

    func reloadPasses() async {
        if let set = try? await service.writingSettings() { passes = set.passes }
    }
}
