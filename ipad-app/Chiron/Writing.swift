import Foundation

/// A piece of writing as the server keeps it: the writer's text at a
/// version, with the piece's own prompt (its audience, what it must land).
struct Piece: Codable, Equatable {
    let id: String
    var title: String
    var text: String
    var prompt: String
    var version: Int
    var createdAt: String?
    var updatedAt: String?

    enum CodingKeys: String, CodingKey {
        case id, title, text, prompt, version
        case createdAt = "created_at"
        case updatedAt = "updated_at"
    }
}

/// What a save carries: the version it was made from and what it sets.
struct PieceChange: Encodable, Equatable {
    var baseVersion: Int
    var text: String?
    var title: String?
    var prompt: String?

    enum CodingKeys: String, CodingKey {
        case text, title, prompt
        case baseVersion = "base_version"
    }
}

enum PiecePut: Equatable {
    case stored(Piece)
    case conflict(server: Piece)
}

/// The text as it was: kept when a pass read it, or marked by the writer.
struct PieceRevision: Codable, Equatable, Identifiable {
    let n: Int
    let at: String
    let version: Int
    var major: Bool?
    var note: String?
    var text: String?
    var id: Int { n }
}

/// One problem a pass flagged: the Occurrence-th time Quote appears in
/// the text, counting from zero. A finding about the whole piece quotes
/// nothing.
struct Finding: Codable, Equatable, Identifiable {
    let id: String
    let quote: String
    let occurrence: Int
    let problem: String
    var dismissed: Bool?
    /// Small mechanical fixes within the quoted words, applied only when
    /// the writer taps Apply.
    var fixes: [Fix]?
    /// The writer's answers and the editor's replies, oldest first.
    var thread: [Reply]?
    /// The editor took it back after the writer's answer.
    var withdrawn: Bool?

    struct Fix: Codable, Equatable {
        let from: String
        let to: String
    }

    struct Reply: Codable, Equatable {
        let who: String
        let text: String
        var at: String?
        var verdict: String?
    }

    var isWithdrawn: Bool { withdrawn ?? false }

    init(id: String, quote: String, occurrence: Int, problem: String, dismissed: Bool? = nil, fixes: [Fix]? = nil,
         thread: [Reply]? = nil, withdrawn: Bool? = nil) {
        self.id = id; self.quote = quote; self.occurrence = occurrence; self.problem = problem
        self.dismissed = dismissed; self.fixes = fixes; self.thread = thread; self.withdrawn = withdrawn
    }

    var isDismissed: Bool { dismissed ?? false }
}

/// One pass over one revision.
struct PieceRun: Codable, Equatable, Identifiable {
    let id: String
    let pass: String
    let passName: String
    let revision: Int
    var status: String
    var error: String?
    let startedAt: String
    var finishedAt: String?
    var findings: [Finding]
    var dropped: Int?
    var generated: GeneratedCall?
    /// "review" for a review someone gave, pasted in; nil for a pass.
    var source: String?
    /// The note that keeps a review whole.
    var note: String?

    var running: Bool { status == "running" }
    var failed: Bool { status == "failed" }
    var isReview: Bool { source == "review" }

    enum CodingKeys: String, CodingKey {
        case id, pass, revision, status, error, findings, dropped, generated, source, note
        case passName = "pass_name"
        case startedAt = "started_at"
        case finishedAt = "finished_at"
    }
}

/// What the writer keeps beside the draft: beats, an outline, research,
/// a source, another draft, a review.
struct PieceNote: Codable, Equatable, Identifiable {
    let id: String
    var title: String
    var kind: String
    var size: Int
    var text: String?
    var addedAt: String?

    static let kinds = ["notes", "source", "draft", "review"]

    var symbol: String {
        switch kind {
        case "source": return "books.vertical"
        case "draft": return "doc.on.doc"
        case "review": return "text.bubble"
        default: return "list.bullet.rectangle"
        }
    }

    enum CodingKeys: String, CodingKey {
        case id, title, kind, size, text
        case addedAt = "added_at"
    }
}

/// A piece with what has been done to it.
struct PieceDetail: Codable, Equatable {
    var piece: Piece
    var runs: [PieceRun]
    var revisions: [PieceRevision]
    var notes: [PieceNote]?
}

struct WritingPass: Codable, Equatable, Identifiable, Hashable {
    var id: String
    var name: String
    var prompt: String
    /// The pass reads the piece's notes and sources beside the draft.
    var notes: Bool?
    /// How the pass is applied: a before and an after, on text that is
    /// not the writer's.
    var example: String?
}

/// The writer's: the prompt every pass runs behind, and the passes.
struct WritingSettings: Codable, Equatable {
    var global: String
    var passes: [WritingPass]
}

/// One search a fact-check runs, and the claim of the draft it checks.
struct ResearchQuery: Codable, Equatable {
    let query: String
    let source: String
    let claim: String
}

/// A blind comparison's answer: "a", "b" or "neither", and why.
struct CompareVerdict: Codable, Equatable {
    let better: String
    let why: String
}

/// What the writing side asks of the server.
protocol WritingService: AnyObject {
    func createPiece(title: String) async throws -> Piece
    func piece(id: String) async throws -> PieceDetail
    func putPiece(id: String, _ change: PieceChange) async throws -> PiecePut
    func deletePiece(id: String) async throws
    func markRevision(id: String, note: String) async throws -> PieceRevision
    func revision(id: String, n: Int) async throws -> PieceRevision
    func startRun(id: String, pass: String) async throws -> PieceRun
    func run(id: String, run: String) async throws -> PieceRun
    func setDismissed(id: String, run: String, finding: String, dismissed: Bool) async throws -> PieceRun
    func reply(id: String, run: String, finding: String, text: String) async throws -> PieceRun
    func addNote(id: String, title: String, kind: String, text: String) async throws -> PieceNote
    func note(id: String, note: String) async throws -> PieceNote
    func deleteNote(id: String, note: String) async throws
    func addReview(id: String, name: String, text: String) async throws -> PieceRun
    func researchQueries(id: String) async throws -> [ResearchQuery]
    func compare(piece: String, a: String, b: String) async throws -> CompareVerdict
    func writingSettings() async throws -> WritingSettings
    func putWritingSettings(_ settings: WritingSettings) async throws -> WritingSettings
}

/// Where a finding's words are in the text now. The server counts
/// occurrences the same way: from the start, each search picking up after
/// the last match.
enum FindingLocator {
    static func range(of f: Finding, in text: String) -> NSRange? {
        guard !f.quote.isEmpty else { return nil }
        let s = text as NSString
        var from = 0
        var seen = 0
        while from <= s.length {
            let r = s.range(of: f.quote, options: [.literal], range: NSRange(location: from, length: s.length - from))
            if r.location == NSNotFound { return nil }
            if seen == f.occurrence { return r }
            seen += 1
            from = r.location + r.length
        }
        return nil
    }

    /// Where every UTF-16 position of `old` lands in `new`, after the
    /// changes between them, and which positions of `old` were removed or
    /// had something inserted before them. The writer's edits since a
    /// pass read the text are what this carries a finding across.
    struct Mapping {
        /// Where a range starting at a position starts in the new text:
        /// after anything inserted just before it.
        let start: [Int]
        /// Where a range ending at a position ends: before anything
        /// inserted just after it.
        let end: [Int]
        let removed: Set<Int>
        let insertedBefore: Set<Int>

        /// The range in the new text, and whether an edit touched it.
        func map(_ r: NSRange) -> (range: NSRange, touched: Bool) {
            let from = start[r.location], to = end[NSMaxRange(r)]
            var touched = false
            for i in r.location..<NSMaxRange(r) where removed.contains(i) { touched = true; break }
            if !touched, r.length > 1 {
                for i in (r.location + 1)..<NSMaxRange(r) where insertedBefore.contains(i) { touched = true; break }
            }
            return (NSRange(location: from, length: max(0, to - from)), touched)
        }
    }

    static func mapping(from old: String, to new: String) -> Mapping {
        let a = Array(old.utf16), b = Array(new.utf16)
        var removed = Set<Int>(), inserted = Set<Int>()
        for change in b.difference(from: a) {
            switch change {
            case .remove(let offset, _, _): removed.insert(offset)
            case .insert(let offset, _, _): inserted.insert(offset)
            }
        }
        var start = [Int](repeating: 0, count: a.count + 1)
        var end = start
        var insertedBefore = Set<Int>()
        var i = 0, j = 0
        while true {
            end[i] = j
            while j < b.count, inserted.contains(j) { j += 1; insertedBefore.insert(i) }
            start[i] = j
            if i == a.count { break }
            if !removed.contains(i) { j += 1 }
            i += 1
        }
        return Mapping(start: start, end: end, removed: removed, insertedBefore: insertedBefore)
    }

    /// The one region an edit changed: where it starts, how much of the
    /// old text it took out and how much it put in. Typing, a paste and a
    /// cut are each one region.
    static func edit(from old: String, to new: String) -> (at: Int, removed: Int, inserted: Int) {
        let a = Array(old.utf16), b = Array(new.utf16)
        var p = 0
        while p < a.count, p < b.count, a[p] == b[p] { p += 1 }
        var sa = a.count, sb = b.count
        while sa > p, sb > p, a[sa - 1] == b[sb - 1] { sa -= 1; sb -= 1 }
        return (p, sa - p, sb - p)
    }

    /// The sentence the range sits in, for a comparison's "before".
    static func sentence(around r: NSRange, in text: String) -> String {
        let s = text as NSString
        var found = s.substring(with: r)
        s.enumerateSubstrings(in: NSRange(location: 0, length: s.length), options: .bySentences) { sub, range, _, stop in
            if NSLocationInRange(r.location, range), let sub {
                found = sub.trimmingCharacters(in: .whitespacesAndNewlines)
                stop.pointee = true
            }
        }
        return found
    }
}
