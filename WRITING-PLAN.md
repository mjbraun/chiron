# Writing in Chiron

Chiron reads; this adds writing. The method is tqbf's (see
`~/Desktop/tqbf-writing-process.md`): the writer writes every word, and a
model copyedits in passes that flag mechanical problems. It never
supplies wording and never praises.

## Decisions

- **One library, one more kind.** A piece of writing is a row in the
  library like a PDF is, with its own kind, "Writing". The sidebar's
  kinds already filter by kind, so "show only my writing" is the Writing
  row and "show everything" is All. Shelves hold pieces beside books, so
  a piece and what it draws on can share a shelf. No separate mode.
- **The draft is plain text.** A native text view with Markdown left as
  typed: the writer's own characters, nothing converted. Findings are
  highlighted in place; there is no rich formatting.
- **Findings are anchored by quotation.** A finding names the exact words
  it is about. The app finds them in the current text, so a finding
  survives edits elsewhere and shows as dealt with once its words are
  gone.
- **Rule 1 is enforced, not only asked for.** The schema a pass answers
  has a quote and a problem, and no field for replacement wording. Any
  quoted wording in a problem that is not in the draft is struck out on
  the server before it reaches the writer.
- **Fixes, the one exception.** A mechanical slip (a misspelling, a
  wrong name, capital or number, a word to cut) can come with a fix the
  writer applies with a tap, and undoes. A fix acts on at most five of
  the finding's own words and adds at most two; anything larger is
  rephrasing, refused on the server. A review's fix must be the
  reviewer's own words.
- **Answering a finding.** The writer can answer any finding (it is
  deliberate, out of scope, the gist is what matters). The editor
  reconsiders it there and then, with the thread, and says it stands,
  is withdrawn or narrowed. Every later pass on the piece is told what
  the writer said, so the same point is not raised again.
- **How to apply a pass.** Each pass carries a worked example: a before
  and an after on text that is not the writer's, shown with its
  findings and never sent to the model. The writer sees the technique
  without seeing their own sentence rewritten (decided 2026-11-08 over a
  sample revision on every finding).
- **Rule 2 likewise.** No field for strengths; the global prompt forbids
  encouragement.
- **Revisions.** Every pass run keeps the text it read, so findings
  always refer to a revision. The writer can also mark a major revision
  with a note. Saving is continuous and versioned, as annotations are,
  so two devices that both edited are caught.
- **Blind comparison.** Pick a finding, rewrite its words, and ask for a
  comparison: the original and the rewrite go to a fresh call in random
  order with no history, and the answer says which reads better and why.
- **Prompts.** One global prompt and a pass library, both editable and
  kept on the server; a per-piece prompt for audience and purpose.
  Defaults follow the doc: the five-point global prompt and thirty
  mechanical passes after Williams' *Style*, plus two from the process
  itself: the questions a reader would ask, and paragraphs that would
  read better elsewhere. The pass prompts are written for Chiron, from
  the doc's descriptions; edit them into your own list.
- **Notes and reviews.** A piece keeps notes beside the draft: beats,
  outlines, research, sources, other drafts. A review someone gave (a
  person in the workshop, or a model asked to check facts) is pasted in
  whole and kept as a note, and becomes a run like a pass: split into its
  comments, each in the reviewer's words, pinned to the words it is about
  by what it quotes, by a "Line N" heading, or where a model points. The
  model returns only a quote per comment, so it cannot reword one.
- **Accuracy.** A pass can read the piece's notes, sources and reviews
  beside the draft (never its other drafts), up to a budget; the
  Accuracy pass checks the draft's facts against them. Wording quoted
  from a source is the source's, so it is not struck.
- **Fly's record, from the Mac.** On the Mac only, a piece can be
  researched with fly-search (Slack, Slab and Discourse, which fly-search
  treats as internal and trusted-ish; Slack on the writer's own token),
  and what is kept becomes source notes. Fact-check against Fly: the
  model proposes searches from the draft alone, the Mac runs them, what
  they find is kept as one source note, and the Accuracy pass reads it.
  Admin, support, billing and logs never leave the Mac.
- **Runs are background jobs.** A pass on a long piece takes minutes on
  the sprite, so it runs as a job the app polls, holding the sprite
  awake like a book's generation does.

```mermaid
flowchart LR
    A[Write in the app] -->|autosave| S[(Server: piece, versions)]
    A -->|run a pass| J[Pass job]
    J -->|model, no wording| F[Findings anchored by quote]
    F --> A
    A -->|rewrite a finding's words| C[Blind compare, fresh call]
    C --> A
```

## Server

| Route | What |
|---|---|
| `POST /pieces` | a new piece (title) |
| `GET /pieces/{id}` | text, version, prompt, runs |
| `PUT /pieces/{id}` | text, title or prompt at a base version; 409 with the server's copy |
| `DELETE /pieces/{id}` | gone, with its revisions and runs |
| `GET /pieces/{id}/revisions`, `GET .../revisions/{n}` | revisions kept |
| `POST /pieces/{id}/revisions` | mark a major revision with a note |
| `POST /pieces/{id}/runs` | start a pass on the current text |
| `GET /pieces/{id}/runs/{run}` | the run: running, done (findings) or failed |
| `PUT /pieces/{id}/runs/{run}/findings/{f}` | dismiss or restore a finding |
| `POST /pieces/{id}/runs/{run}/findings/{f}/replies` | the writer's answer; the editor reconsiders |
| `DELETE /pieces/{id}/runs/{run}` | forget a run |
| `GET/POST /pieces/{id}/notes`, `GET/DELETE .../notes/{note}` | notes beside the draft |
| `POST /pieces/{id}/reviews` | a review, kept as a note and pinned as a run |
| `POST /writing/compare` | blind comparison of two passages |
| `GET /writing/settings`, `PUT /writing/settings` | global prompt and pass library |

Pieces live under `state/pieces/<id>/`. Drive mode stubs a pass with a
mechanical filler-word finder, so the Simulator spends no model budget.

## App

- The library's Writing kind; "New piece" beside the import actions.
- The writing view: the draft, with the selected pass's findings
  highlighted; an inspector (a sidebar on the iPad, a sheet on the phone)
  lists findings with forward and back; a pass menu; the piece's prompt;
  mark a revision; compare a rewrite blind.
- The global prompt and pass library are edited from the writing view's
  menu.
- Harness commands to make, open, type into and run passes on a piece,
  for UI tests and `chiron-app`.

## Not in the first cut

Reading only sentence openings or endings as a view (passes 9 and 10 do
it in the model instead), a diff between revisions, and ink on drafts.
