import SwiftUI
import UniformTypeIdentifiers

/// The reader's Chapter menu: the chapter's text out to a Markdown file,
/// and a revised copy back in its place. A primer is read as it is, so
/// the revision is what the reader sees; a built book's chapter is
/// written again from it when it next opens.
struct ChapterMenu: View {
    @EnvironmentObject var library: Library
    @ObservedObject var session: BookSession

    var body: some View {
        Menu {
            Button {
                Task { await session.exportChapter() }
            } label: {
                Label("Export the chapter's text…", systemImage: "square.and.arrow.up")
            }
            Button {
                session.chapterReplacing = true
            } label: {
                Label("Replace with a revised copy…", systemImage: "arrow.triangle.2.circlepath.doc.on.clipboard")
            }
        } label: {
            Label("Chapter", systemImage: "doc.text")
        }
        .accessibilityLabel("Chapter")
        .accessibilityHint("The chapter's text: export it, or put a revised copy in its place")
        .barHelp("The chapter's text: export it, or put a revised copy in its place")
    }
}

/// The file dialogs the Chapter menu opens, on the reader's content view:
/// a dialog hung on a toolbar item does not reliably show. Each dialog
/// has a view of its own: of two file dialogs on one view only the last
/// is presented, which left the export doing nothing.
struct ChapterFiles: ViewModifier {
    @EnvironmentObject var library: Library
    @ObservedObject var session: BookSession

    func body(content: Content) -> some View {
        content
            .background {
                Color.clear
                    .fileExporter(isPresented: Binding(get: { session.chapterExport != nil }, set: { if !$0 { session.chapterExport = nil } }),
                                  document: MarkdownFile(text: session.chapterExport ?? ""), contentType: MarkdownFile.type,
                                  defaultFilename: "\(session.title) - \(session.chapter?.unit ?? "chapter")") { result in
                        if case .failure(let error) = result {
                            session.chapterProblem = "The chapter's text could not be saved: \(error.localizedDescription)"
                        }
                    }
            }
            .background {
                Color.clear
                    .fileImporter(isPresented: $session.chapterReplacing, allowedContentTypes: [MarkdownFile.type, .plainText]) { result in
                        if case .success(let url) = result, let unit = session.chapter?.unit {
                            let id = session.subjectID
                            Task { library.session?.chapterOutcome = await library.replaceChapter(id, unit: unit, with: url) }
                        }
                    }
            }
            .alert("Replaced", isPresented: Binding(get: { session.chapterOutcome != nil }, set: { if !$0 { session.chapterOutcome = nil } })) {
                Button("OK") { session.chapterOutcome = nil }
            } message: {
                Text(session.chapterOutcome ?? "")
            }
            .background {
                Color.clear
                    .alert("Not exported", isPresented: Binding(get: { session.chapterProblem != nil }, set: { if !$0 { session.chapterProblem = nil } })) {
                        Button("OK") { session.chapterProblem = nil }
                    } message: {
                        Text(session.chapterProblem ?? "")
                    }
            }
    }
}
