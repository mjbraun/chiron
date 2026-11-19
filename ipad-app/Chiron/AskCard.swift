import SwiftUI

/// A question about a highlighted passage, the tutor's answer, and the
/// exchange that follows. A card over the page's corner rather than a
/// sheet: the passage stays readable while the question is typed and the
/// answer read. Closing keeps the highlight and its badge on the page;
/// the bin removes the question with its highlight. On a primer the same
/// card carries a margin note, whose answer is a new section on the page.
/// A comment's card is the same box with nobody behind it: what is
/// written is kept on the passage for another reader, and more can be
/// added under it.
struct AskCard: View {
    @EnvironmentObject var session: BookSession
    /// In a sheet (compact width) the card fills it and the sheet is the
    /// surface; on the page it is a card of its own width.
    var sheet = false
    @State private var question = ""
    @State private var confirmingDelete = false
    @FocusState private var typing: Bool

    private var asking: BookSession.Asking? { session.asking }
    private var isNote: Bool { asking?.mark.kind == .note }
    private var isComment: Bool { asking?.mark.kind == .comment }
    /// What the bin and its dialog call the thing in the card.
    private var noun: String { isNote ? "note" : isComment ? "comment" : "question" }
    private var answered: Bool { asking?.mark.answer != nil }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .top) {
                Text(asking?.mark.text ?? "")
                    .font(Typography.serifItalic(15))
                    .foregroundStyle(.secondary)
                    .lineLimit(3)
                Spacer(minLength: 8)
                if answered || asking?.mark.question != nil {
                    // The bin sits a thumb's width from the close button, so
                    // it asks before it acts.
                    Button {
                        confirmingDelete = true
                    } label: {
                        Image(systemName: "trash")
                            .font(.body)
                            .foregroundStyle(.secondary)
                    }
                    .buttonStyle(.borderless)
                    .accessibilityLabel("Delete")
                    .accessibilityHint(isNote ? "Removes the note; the section it added stays" : "Removes the \(noun) and its highlight")
                    .help(isNote ? "Delete the note; the section it added stays" : "Delete the \(noun) and its highlight")
                    .confirmationDialog("Delete this \(noun)?",
                                        isPresented: $confirmingDelete, titleVisibility: .visible) {
                        Button(isNote ? "Delete the note" : "Delete the \(noun) and its highlight", role: .destructive) {
                            session.deleteAsking()
                        }
                        Button("Keep it", role: .cancel) {}
                    } message: {
                        Text(isNote ? "The section it added to the primer stays."
                             : isComment ? "Everything written on this passage goes with it."
                             : "The exchange with the tutor goes with it.")
                    }
                }
                Button {
                    session.closeAsking()
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.title3)
                        .foregroundStyle(.secondary)
                }
                .buttonStyle(.borderless)
                .accessibilityLabel("Close")
                .keyboardShortcut(.cancelAction)
                .help("Close (Esc)")
            }

            if asking?.mark.detached == true {
                Label("This passage is no longer in the text; the exchange about it is kept.", systemImage: "link.badge.plus")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
            }

            if let a = asking, let q = a.mark.question {
                ScrollViewReader { proxy in
                    ScrollView {
                        VStack(alignment: .leading, spacing: 10) {
                            turn(0, question: q, answer: a.mark.answer, generated: a.mark.generated)
                            ForEach(Array((a.mark.thread ?? []).enumerated()), id: \.offset) { i, t in
                                Divider()
                                turn(i + 1, question: t.question, answer: t.answer, generated: t.generated)
                            }
                        }
                    }
                    .frame(maxHeight: 360)
                    .fixedSize(horizontal: false, vertical: true)
                    // A follow-up lands at the end of a thread the box may
                    // have scrolled away from: bring the new question to the
                    // top of the box as it lands, and again as its answer
                    // arrives under it, so the reader sees the question they
                    // asked and the start of the answer.
                    .onChange(of: a.mark.thread?.count) { _, _ in
                        withAnimation { proxy.scrollTo(a.mark.thread?.count ?? 0, anchor: .top) }
                    }
                    .onChange(of: a.mark.history.count) { _, _ in
                        withAnimation { proxy.scrollTo(a.mark.thread?.count ?? 0, anchor: .top) }
                    }
                }
                if a.busy {
                    HStack(spacing: 10) {
                        ProgressView()
                        Text(isNote ? "Extending the primer." : "Asking the tutor.")
                            .font(Typography.serif(16))
                            .foregroundStyle(.secondary)
                    }
                } else if let err = a.error {
                    Text(err)
                        .font(Typography.serif(16))
                        .foregroundStyle(.red)
                    Button("Try again") { Task { await retry(a) } }
                        .buttonStyle(.bordered)
                } else if isComment {
                    // More to say on the same passage joins the comment.
                    askField(placeholder: "Add to this comment", label: "Add")
                } else if answered && !isNote {
                    // Keep chatting: the next question joins the thread.
                    askField(placeholder: "Ask more about this", label: "Ask")
                }
            } else {
                askField(placeholder: isNote ? "Your note on this passage"
                         : isComment ? "Your comment or question, for another reader" : "Your question about this passage",
                         label: isNote ? "Add to the primer" : isComment ? "Comment" : "Ask")
            }
        }
        .padding(18)
        .modifier(Surface(sheet: sheet))
        .onAppear { typing = asking?.mark.question == nil }
        .onChange(of: asking?.mark.id) { _, _ in
            question = ""
            typing = asking?.mark.question == nil
        }
    }

    private struct Surface: ViewModifier {
        let sheet: Bool
        func body(content: Content) -> some View {
            if sheet {
                content.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
            } else {
                // Material, not glass: a glass surface takes the taps meant
                // for the buttons on it (the UI test proves it), and the card
                // carries text to read, which the guidance keeps off glass.
                content
                    .frame(width: 400)
                    .background(.regularMaterial, in: .rect(cornerRadius: 26))
                    .shadow(color: .black.opacity(0.1), radius: 16, y: 4)
            }
        }
    }

    /// One exchange; `index` is 0 for the first question, then the
    /// thread's position plus one, and is the id the box scrolls to.
    @ViewBuilder
    private func turn(_ index: Int, question: String, answer: String?, generated: GeneratedCall? = nil) -> some View {
        Text(question)
            .font(Typography.sans(17, weight: .semibold))
            .id(index)
        if let answer {
            if isNote {
                // The section is on the page; the card only says where.
                Label("Added at the end: \(answer)", systemImage: "text.append")
                    .font(Typography.serif(16))
            } else {
                MathText(text: answer, size: 16, rich: true)
                if let generated {
                    GeneratedLine(calls: [generated]) { session.showAbout(answer: generated) }
                }
            }
        }
    }

    private func askField(placeholder: String, label: String) -> some View {
        Group {
            TextField(placeholder, text: $question, axis: .vertical)
                .font(Typography.serif(17))
                .lineLimit(1...4)
                .textFieldStyle(.roundedBorder)
                .focused($typing)
                .onSubmit { submit() }
            HStack {
                Spacer()
                Button(label) { submit() }
                    .buttonStyle(.borderedProminent)
                    .keyboardShortcut(.defaultAction)
                    .disabled(question.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
    }

    private func submit() {
        let q = question
        guard !q.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return }
        question = ""
        Task { await send(q) }
    }

    private func send(_ q: String) async {
        if isNote { await session.extend(q) } else if isComment { session.comment(q) } else { await session.ask(q) }
    }

    /// The question that failed is the last one in hand.
    private func retry(_ a: BookSession.Asking) async {
        let q = a.mark.thread?.last.flatMap { $0.answer == nil ? $0.question : nil } ?? a.mark.question ?? ""
        await send(q)
    }
}
