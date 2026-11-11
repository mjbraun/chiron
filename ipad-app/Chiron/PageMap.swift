import Foundation
import PDFKit

/// Where each page of a PDF is in a revised copy of it, by what the pages
/// say: the device reads both copies, so the server, which reads neither,
/// can move the ink to the pages it was drawn on.
enum PageMap {
    /// The words on each page, as the page reads.
    static func pages(of doc: PDFDocument) -> [String] {
        (0..<doc.pageCount).map { doc.page(at: $0)?.string ?? "" }
    }

    /// The new page of each old page, -1 for one that is gone: a page
    /// with the same words first (the nearest, if a book repeats a page),
    /// then the page most like it when it is like enough, and a blank
    /// page (a scan, a figure) keeps its place when that place is free.
    static func map(old: [String], new: [String]) -> [Int] {
        let oldWords = old.map(words), newWords = new.map(words)
        var out = Array(repeating: -1, count: old.count)
        var taken = Set<Int>()
        for (i, w) in oldWords.enumerated() where !w.isEmpty {
            let same = newWords.indices.filter { !taken.contains($0) && newWords[$0] == w }
            if let j = same.min(by: { abs($0 - i) < abs($1 - i) }) {
                out[i] = j
                taken.insert(j)
            }
        }
        for (i, w) in oldWords.enumerated() where out[i] < 0 && !w.isEmpty {
            let a = Set(w)
            var best: (page: Int, score: Double)?
            for j in newWords.indices where !taken.contains(j) && !newWords[j].isEmpty {
                let b = Set(newWords[j])
                let score = Double(a.intersection(b).count) / Double(a.union(b).count)
                if score > (best?.score ?? 0) { best = (j, score) }
            }
            if let best, best.score >= likeEnough {
                out[i] = best.page
                taken.insert(best.page)
            }
        }
        for i in oldWords.indices where out[i] < 0 && oldWords[i].isEmpty && i < new.count && !taken.contains(i) {
            out[i] = i
            taken.insert(i)
        }
        return out
    }

    /// How much of a page's words two pages must share to be one page
    /// revised rather than two pages.
    static let likeEnough = 0.5

    private static func words(_ s: String) -> [String] {
        s.lowercased().split(whereSeparator: { !$0.isLetter && !$0.isNumber }).map(String.init)
    }
}
