import Foundation

/// One thing a search of Fly's record found: a Slack message, a Slab
/// post, a Discourse topic.
struct ResearchHit: Identifiable, Hashable {
    /// slack, slab or discourse.
    let source: String
    /// What fetches it whole: a Slack permalink, a Slab post id, a
    /// Discourse topic id.
    let ref: String
    let title: String
    let place: String
    let date: String
    let snippet: String
    let url: String
    var id: String { "\(source):\(ref)" }

    var sourceName: String {
        switch source {
        case "slack": return "Slack"
        case "slab": return "Slab"
        case "discourse": return "Discourse"
        default: return source
        }
    }
}

/// What the Mac searches Fly's record with. Only the Mac has one: the
/// credentials and the tool live there.
protocol ResearchTool: AnyObject {
    func search(_ source: String, _ query: String) async throws -> [ResearchHit]
    /// The hit whole, as text to keep as a source note.
    func fetch(_ hit: ResearchHit) async throws -> String
}

enum ResearchError: Error, LocalizedError {
    case tool(String)
    var errorDescription: String? {
        switch self {
        case .tool(let why): return why
        }
    }
}

/// fly-search's JSON, read into hits and documents. fly-search defangs
/// links in what it returns (hxxps://); a note keeps them as given.
enum FlySearchOutput {
    static func hits(source: String, _ data: Data) throws -> [ResearchHit] {
        let json = try JSONSerialization.jsonObject(with: data)
        if let list = json as? [[String: Any]], let err = list.first?["error"] as? String {
            throw ResearchError.tool((list.first?["message"] as? String) ?? err)
        }
        if let obj = json as? [String: Any], let err = obj["error"] as? String {
            throw ResearchError.tool(err)
        }
        switch source {
        case "slab":
            let results = (json as? [String: Any])?["results"] as? [[String: Any]] ?? []
            return results.filter { $0["type"] as? String == "post" }.compactMap { r in
                guard let id = r["id"] as? String else { return nil }
                let topics = (r["topics"] as? [String])?.joined(separator: ", ") ?? ""
                return ResearchHit(source: source, ref: id, title: r["title"] as? String ?? id,
                                   place: topics.isEmpty ? "Slab" : "Slab · \(topics)",
                                   date: day(r["updatedAt"] as? String), snippet: "",
                                   url: r["url"] as? String ?? "")
            }
        case "discourse":
            let results = json as? [[String: Any]] ?? []
            return results.compactMap { r in
                guard let id = r["id"] as? Int else { return nil }
                return ResearchHit(source: source, ref: String(id), title: r["title"] as? String ?? "#\(id)",
                                   place: "Discourse", date: day(r["lastPostedAt"] as? String ?? r["createdAt"] as? String),
                                   snippet: r["excerpt"] as? String ?? "", url: r["url"] as? String ?? "")
            }
        case "slack":
            let results = json as? [[String: Any]] ?? []
            return results.compactMap { r in
                guard let link = r["permalink"] as? String else { return nil }
                let channel = r["channel_name"] as? String ?? "?"
                let who = r["user"] as? String ?? ""
                return ResearchHit(source: source, ref: link, title: "#\(channel)\(who.isEmpty ? "" : " · \(who)")",
                                   place: "Slack", date: slackDay(r["ts"] as? String),
                                   snippet: r["text"] as? String ?? "", url: link)
            }
        default:
            return []
        }
    }

    /// A Slab or Discourse export (a JSON string of markdown), or a Slack
    /// thread (a list of messages), as a note's text.
    static func document(_ hit: ResearchHit, _ data: Data) throws -> String {
        let json = try JSONSerialization.jsonObject(with: data, options: [.fragmentsAllowed])
        if let text = json as? String { return text }
        if let obj = json as? [String: Any], let err = obj["error"] as? String { throw ResearchError.tool(err) }
        if let list = json as? [[String: Any]] {
            if let err = list.first?["error"] as? String { throw ResearchError.tool(err) }
            return list.map { m in
                let who = m["user"] as? String ?? "?"
                return "\(who) (\(slackDay(m["ts"] as? String))): \(m["text"] as? String ?? "")"
            }.joined(separator: "\n\n")
        }
        throw ResearchError.tool("fly-search returned something unexpected for \(hit.title)")
    }

    private static func day(_ raw: String?) -> String { String((raw ?? "").prefix(10)) }

    private static func slackDay(_ ts: String?) -> String {
        guard let ts, let secs = Double(ts) else { return "" }
        return String(ISO8601DateFormatter().string(from: Date(timeIntervalSince1970: secs)).prefix(10))
    }

    /// A kept source: where it came from, when it was fetched, then the
    /// text.
    static func note(_ hit: ResearchHit, _ text: String, fetched: Date = Date()) -> String {
        let when = String(ISO8601DateFormatter().string(from: fetched).prefix(10))
        return "\(hit.sourceName): \(hit.title)\n\(hit.url)\nFetched with fly-search on \(when).\n\n\(text)"
    }
}
