# Chiron

An adaptive textbook: a Go server (`server-go/`), two corpora (`corpus/`
is the subject `ai`, `corpus-v2/` is `data`), and an iPad app
(`ipad-app/`, iOS 26, built only on a Mac with Xcode).

## If this session is on the sprite

You are on the machine that serves the book. Facts that matter:

- The live server is `chiron-server` on `127.0.0.1:8081`, behind
  `chiron-gate` on `0.0.0.0:8080` (the public URL). Both check who is
  asking (`Authorization: Bearer` only, never in the URL) on everything
  but `/ping`, `/auth/enrol` and an installer's files: the root key
  (`CHIRON_AUTH_TOKEN`, on the sprite and with the shell tools only) or
  a device's own token, which reaches what its scopes do (`owner`:
  everything; `<project>:request`: that project's change requests and
  builds). Devices are in `state/auth/devices.json`; `chiron invite`,
  `chiron devices` and `chiron revoke` manage them (SPRITE-DEV-PLAN.md
  phase J). The gate's check means a book server without its key is
  still closed. Its state
  under `/home/sprite/chiron/state` is Matt's real learner record. Never
  point a test or a script at 8080 or 8081.
- A throwaway server for experiments: from `server-go`,
  `CHIRON_DRIVE=1 CHIRON_TRANSCRIBE=stub go run ./cmd/chiron-server -addr :8084 -config <a copy of config.yaml with its own state dirs>`.
  Drive mode grades mechanically, serves cached chapters and stubs
  handwriting, so no model budget is spent.
- Deploy is `make deploy` from this checkout; it keeps a dated copy of the
  previous binary in `/home/sprite/chiron/bin` for rollback. `make
  deploy-gate` replaces the way in; do it from tmux.
- The iPad app is driven with `chiron-app` (`chiron-app state`,
  `chiron-app open subject=ai`, `chiron-app shot page.png`); it works only
  while the reader has the agent switched on in the app's server settings.
- Services are `sprite-env services ...`; logs under `/.sprite/logs/services/`.
- An app whose project has `stylist: true` in `config.yaml` (Stylish)
  puts its members' questions to a stylist here: `POST
  /apps/<project>/stylist/turns` starts one, `GET .../turns/{id}` reads
  the answer, turns kept under `state/stylist/<project>/`
  (`httpapi/stylist.go`, `server-go/stylist`). The answer is one `claude
  -p` call (`ClaudeCLI.Research`) whose system prompt and conversation
  come from the device, so it has web search and no other tool, and none
  of the server's `CHIRON_` environment; one runs at a time. A device
  with `<project>:request` reaches these two routes and reads only its
  own user's turns.
- `personal-mcp` (`make deploy-mcp`) on `127.0.0.1:8083` is the MCP
  server Claude's connector reaches through the gate at `/mcp`
  (SPRITE-DEV-PLAN.md phase I): its own OAuth authorization server
  (`/oauth/*`, `/.well-known/*`), tokens under `state/mcp/`, tool packs
  in `server-go/personal` that call the book server on 8081 with the
  server's key. A new client's code is approved from an owner's device
  (`POST /oauth/approvals`); `GET /oauth/grants` lists
  what is granted and `DELETE /oauth/grants/{id}` takes it back. Each
  call renews a ten-minute hold on the sprite (runtime task `mcp`), since
  a paused sprite answers Claude's handshake too late; its log has one
  line per call.
- The sprite has 8 GB and serves the book while you work. Run one heavy
  thing at a time (`make test` uses `-p 2` and `CHIRON_RENDER=0`, so no
  Chromium; do not run a build beside it).
  On 2026-09-03 the sprite twice came back from a platform storage fault
  restored to an older checkpoint; a checkpoint you made yourself is what
  limits the loss. Before anything risky: `sprite-env checkpoints create`.
- `claude --update` hangs here: it shells out to `npm -g config get prefix`
  through the sprite's nvm shim and never returns. Update with
  `curl -fsSL https://claude.ai/install.sh | bash` instead.
- Never push to GitHub unless Matt asks in the conversation, even though
  the credential here allows it.
- `chiron-dev-agent` (a service; `make deploy-agent`) takes change
  requests the apps send (`state/requests/<project>/`, one project per
  entry in `config.yaml`'s `projects:`) and runs Claude Code on them in
  a worktree under `~/src/work/<project>`, then the project's test
  command, then, if the app changed, has the build Mac build and test
  the branch (`ssh macbook build <project> <branch>`) with one retry
  through Claude Code on red; only then fast-forwards `main`, runs the
  project's deploy if its server changed, and fetches the build under
  `builds/<project>/`. Matt's tap on "Request a change" is the permission
  for that deploy. A failed request keeps its worktree for a person; `git
  worktree list` in the project's repo shows them. Once `main` has the
  change a deploy or a build fetch that fails leaves the request `merged`
  (with `pending`: `deploy` or `app-build`), worktree gone; the next
  request that gets through that step carries every merged one to
  `ready`. When Claude Code would be guessing it ends
  with `QUESTION: ...`; the request waits (status `waiting`, the
  wrench fills orange), Matt answers in the requests card (`POST
  /dev/{project}/requests/{id}/answer`), and the request is queued again into the
  same worktree with the questions and answers in its brief. A request that was a question ends with `ANSWER: ...`: the request is
  `answered`, nothing is changed, and its worktree goes. While it works a request, the agent holds
  the sprite awake with a runtime task (`sprite-env curl /v1/tasks`
  lists it as `request-<project>-<id>`); nothing else keeps a sprite from pausing
  when no one is connected.

## Everywhere

- `LESSONS.md` holds what cost more than ten minutes to learn. Read it
  before debugging; add to it in the same commit as the fix. A lesson
  about building, signing, testing or shipping any of Matt's apps, not
  Chiron's own code, goes in `~/dev/mjbraun/apple-build/LESSONS.md`
  (the `apple-build` skill), which Stylish's sessions read too.
- Tests: `make test` (Go and the page script); corpus lint: `make lint`.
- `corpus-taps <unit dir>` (from `server-go`, `go run ./cmd/corpus-taps`)
  rewrites a bank's prose items as tap-answered ones, with `-beats`
  a chapter's prose beats as choices (canon.md and every depth), and with
  `-even` gives the choices whose correct option stands out by its size
  options of about the same length;
  `corpus-calibrate <book dir>` gives a built book its placement unit.
  `corpus-v2` and generated books have no spec copy, so pass
  `-spec corpus/authoring-spec.md`. A stored chapter of a unit in
  progress is dropped when its bank changes; nothing else to clear.
- App tests and Simulator walks need the Mac: `scripts/sim-run.sh test`,
  `scripts/sim-verify.sh`. The Mac runs the same app as a Catalyst build:
  `scripts/mac-run.sh` (build, run, test, harness).
- "Request a change" in the app is the `DevRequests` package from
  `~/dev/mjbraun/apple-build` (a path dependency in `project.yml`),
  shared with Matt's other apps: `Library.changes` is its store, the
  views take it from the environment, and the harness's state and
  screenshot go with a request as the `RequestContext`. Chiron keeps no
  copy of the client; a change to it is made in that repo.
- Writing: a piece is a library row of kind `piece` (`server-go/writing`,
  `httpapi/pieces.go`, the app's `WritingView`). The writer writes every
  word; a pass flags one mechanical problem, anchored by the draft's own
  words, and wording a model offers is struck on the server
  (`writing.StrikeWording`). Passes run as background jobs; drive mode
  stubs them with a filler finder. Design: `WRITING-PLAN.md`.
- A revised copy of a PDF, an imported book or a page replaces the one on
  the shelf under the same id (`httpapi/replace.go`), and a primer's text
  or one chapter of a built book is replaced by a revised Markdown
  (`httpapi/unittext.go`); the old copy is a version beside it, PDF ink
  follows the device's page map, and marks follow their chapters and find
  their words again on the device (`reanchor` in book.js), or wait
  detached at the chapter's top. Design: `IPAD-PLAN.md` section 15.
- A book built here from a brief (a `corpus-<id>` directory beside the
  server, discovered at boot) is the reader's to take off the shelf:
  `DELETE /subjects/{id}` removes its corpus and state for good, the
  shelf row says `built`, the app's shelf menu and `chiron delete` use
  it. A book the server is configured with refuses (409).
- A comment is a mark of kind `comment`, made with the palette's "!"
  tool: the ask card with no tutor behind it, the reader's remarks kept
  as written for another reader (the first in the mark's `question`, the
  rest its `thread`). They leave by the reader's "Share comments" button
  and by `chiron comments ID`, the same Markdown from both
  (`Mark.commentsMarkdown`, `comments` in `cmd/chiron`).
- Plans and status: `IPAD-PLAN.md`, `SPRITE-DEV-PLAN.md`. Open material
  the book builder may adapt, with licences and fetch recipes, and the
  design for building from it: `OPEN-SOURCES.md`.
- `chiron` (`go install ./cmd/chiron` from `server-go`) drives the live
  server from a shell: shelf, captures at every scale, plan, build, wait,
  read, `page URL` (a page on the web read here), `follow URL` (a blog by
  its feed) and `feeds [-check]`. `skills/chiron/SKILL.md` is the agent skill that uses it; link it
  with `ln -sfn $PWD/skills/chiron ~/.claude/skills/chiron`.
