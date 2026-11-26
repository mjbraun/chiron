# Lessons learned

One entry per thing that cost more than ten minutes to learn: the
symptom, the cause, what to do. Add to it in the same commit as the fix.

## iPad app

- **The build Mac reported one unit test failing that passes everywhere
  else (2026-11-12).** Its `build-for-testing` had died first: the Xcode
  update had also dropped the Metal Toolchain, which SwiftTerm's shader
  needs (`xcodebuild -downloadComponent MetalToolchain` puts it back).
  `sim-run.sh fast` swallowed the build error and ran
  `test-without-building` on the products of an earlier build, so a
  stale binary's verdict went into build.log as if it were this
  commit's. `sim-run.sh` now stops when the build fails and reads only a
  result bundle this run wrote; a build error on truman reads as one.
  When the build Mac's verdict differs from the Simulator here, look
  for `TEST BUILD FAILED` above the test lines before reading the test.
- **The build Mac's unit-test step failed with zero tests after an Xcode
  update (2026-11-11).** `xcodebuild` on truman said "CoreSimulator is
  out of date" and found no Simulator destination, so `sim-run.sh`
  reported `result unknown, 0 tests` and the app build failed. The
  update leaves the CoreSimulator framework behind until `sudo xcodebuild
  -runFirstLaunch` (or Xcode's first launch) installs it; `xcrun simctl
  list devices available` then lists devices again. The sprite's
  `tailscale status` showing the build Mac "offline" is not the test of
  reach either: `ssh macbook` through its forced command is.
- **The connection badge flickered orange and green on a good network
  (2026-11-10).** The requests card asks the server for its latest app
  build every fifteen seconds, the server answers 404 "no build yet"
  (two thousand times in the log), and the transport counted any non-200
  answer as the server being gone; the health probe, also every fifteen
  seconds, then set it green again, so the badge alternated and looked
  like a flaky link. The sign: `http 404: no build yet` lines in
  `chiron-server.log` at the badge's cadence. `Sync.reached(after:)`
  now reads an outcome for the badge: an answer of any status is the
  server there, a refused connection, no network or a gate without its
  server (502/503/504) is not, and a timeout says nothing. The probe's
  own timeout went from three seconds to ten, which leaves a cellular
  radio that idled between probes time to wake. `ConnectedBadgeTests`
  stands a `URLProtocol` server up behind the shared session for this;
  the pattern serves any test of the transport.
- **A UI test that turns the page right after marking loses the push
  (2026-11-11).** A mark goes up after a two-second pause, and the push
  sends the unit open at that moment; turn inside the pause and the old
  unit stays dirty until it is next opened. Wait before turning. Also:
  the Simulator's server keeps what earlier runs imported, so a test
  finds its own import by diffing the shelf before and after, never by
  taking the last row of its kind.
- **A selecting tool must not switch the page's scrolling off (2026-11-11).**
  `scrollView.isScrollEnabled = false` on the reader's web view, there so
  a finger's drag selects instead of scrolling, also stopped a trackpad
  and a wheel: on the Mac the page would not scroll with the ask tool up.
  Take the touches away from the page's pan instead
  (`panGestureRecognizer.allowedTouchTypes = []`) and give them back with
  the tool; a trackpad's scroll is no touch. WebKit's scroll view then
  reports `isScrollEnabled` false while the touches are gone, so a test
  checks the touch types, not that flag.
- **A book past its pretest on the iPad opened on the pretest on the
  phone, again (2026-10-22).** The sprite's record of the Agent Auth book
  stopped at u4 "started": no `pretest` event, no `annotations/u4.json`,
  so the phone was right by the server. The device marked the pretest
  done (`pretestDone`, persisted) before its exchange went, so a pretest
  answered while the sprite was asleep or the link was down failed with
  "The server can't be reached", and leaving instead of Try again kept
  the device in the prose with the server never told; the position never
  followed either, since it goes up with the marks only once the reader
  is in the prose. The exchange now marks the pretest done on its way
  back, so a device that could not send its answers is asked again, like
  the next one. The sign in `events.jsonl`: `unit_started` and nothing
  for the unit after it, while the iPad reads the chapter. Rule as before:
  anything a second device needs to land in the right place is on the
  server before the device acts on it.
- **A chapter opened again showed every beat blank (2026-10-16).** The
  page renders each beat fresh in `initChapter`, and the answers it had
  posted over the bridge lived only in the session's `beats.json`, which
  went to the server at the next exchange and nowhere else; leaving for
  the shelf and coming back looked like the answers were lost, though
  they were not. The page's payload now carries `responses`, and
  `restoreBeat` in book.js shows each answered beat as it was left
  without posting it again. Anything the page shows that the reader did
  has to be replayed into it on every load; the page keeps nothing.
- **The wrench stopped opening the requests card, on every device at
  once (2026-10-15).** Its button had a count badge laid over it with
  `.overlay`, drawn only while a request waits on the reader. The first
  time a request waited for days, the iOS 26 toolbar stopped treating
  the button as a button: no badge drawn, no tap taken, and XCUITest
  could not find it by its label. Set through the harness the card
  opened fine, which is what separated the sheet from the tap. A
  toolbar button stays a plain Label; state goes into the symbol and
  its tint (`wrench.and.screwdriver.fill`, orange), the count into
  `accessibilityValue`. `RequestButtonUITests` seeds a waiting request
  and taps.
- **"Two copies" kept coming back after "Keep this device's copy"
  (2026-10-12).** The server was being redeployed under the reader and
  the gate answered 502 while it came up, so a put of the unit's marks
  and position sat in its retries for seconds. The push's debounce had
  already let go, so the next scroll sent a second put on the same base
  version; the first stored, the second was a 409, and the card showed
  the reader their own copy as "the server's (last from iPad)". Keeping
  this device's copy sent a third put, a scroll during it a fourth on
  the same base, and so on. One put in flight at a time now: a change
  during it goes after it, on the version it stored. The choice is also
  persisted before its put goes, and a dirty copy goes up on opening
  when the server has nothing newer. The sign on the server: the
  conflict's "theirs" names this device, and nothing in the log, since
  a 409 is not logged.
- **A change request lost to a 400 "bad request body: unexpected EOF"
  (2026-10-12).** The screenshot's body was cut short on a poor link,
  the server answered 400, and Sync does not retry an answered request,
  so the reader saw "The sprite did not take the request. Try again."
  Requests now wait on the device (`requests-queued.json` under the
  library's storage) and go when the sprite answers; the request carries
  the id it had on the device as `client_id`, and `POST /dev/requests`
  returns the request already queued under it, so a reply lost after
  the sprite took it does not make a second request.

- **Liquid Glass swallows taps (2026-09-03, again 09-04).** Buttons on a
  view with `.glassEffect()` (plain or `.interactive()`) do not get their
  taps, and the same for a card with buttons on it. Use
  `.buttonStyle(.glass)` on each button inside a `GlassEffectContainer`,
  and material (`.regularMaterial`) for a surface that carries text and
  buttons. The palette UI test is the proof either way.
- **A selection's lift under the title bar selected nothing (2026-10-12).**
  The Question tool's drag previewed a run and then opened no card. The
  page is asked for the run under the drag's two points, and WebKit's
  `caretRangeFromPoint` answers null for any point outside the part of
  the page the bars leave uncovered: a drag up to the first line under
  the bar, or down past the bottom edge, ended there and the lift got
  nothing, with the preview left on the page. (A press held a moment
  before the drag has a second way to the same symptom: WebKit's own
  long-press selection takes the drag.) The native side now keeps the
  drag's points on the shown page, the page steps inward from a miss,
  the preview survives a stray point and the lift takes the run shown,
  a cancelled drag ends like a finished one, and the page's own
  selection is off while a tool's drag is the selection. Not reproduced
  on the device from here: the tests cover the mapping and the page's
  fallbacks.
- **An SF Symbol name that does not exist renders as text (2026-09-04).**
  A `Label` in a toolbar showed its title instead of the symbol:
  `doc.text.badge.plus` is not a symbol. Check a name with
  `swift -e 'import AppKit; print(NSImage(systemSymbolName: "x", accessibilityDescription: nil) != nil)'`.
- **Toolbar items hide a Label's title (2026-09-04).** In iOS 26 bars a
  `Label` shows the symbol only; a titled button needs a `Text` label.
  A `Text` item in a bottom bar gets its own pill and wraps.
- **`hitTest` never sees the touch on the device (2026-09-04).** Deciding
  by `event?.allTouches?.first?.type` worked in the Simulator and let
  nothing through on the iPad. To let a finger scroll under a PencilKit
  canvas, make the canvas the scroll view (`isScrollEnabled`, policy
  `.pencilOnly`) and mirror its offset to the page.
- **Page rectangles are offset by the bar inset (2026-09-04).** With
  `contentInsetAdjustmentBehavior = .always` under a navigation bar, a
  web page's `getBoundingClientRect` is measured from the content's top,
  `adjustedContentInset.top` below the view's top. Convert both ways.
- **A PencilKit canvas inside a WKWebView's scroll view shows strokes late
  (2026-09-03).** WebKit holds touches for the page; strokes appeared on
  lift. Put the canvas over the web view and mirror content size, inset
  and offset.
- **The Simulator draws nothing with the default drawing policy
  (2026-09-03).** No Pencil there; use `.anyInput` under
  `targetEnvironment(simulator)`.
- **XCUI typing into a terminal takes minutes (2026-09-04).** Each
  keystroke waits for the app to idle and the caret never stops blinking.
  Type through the harness; use XCUI for the one key under test.
- **`XCUIApplication.typeText` cannot send control characters
  (2026-09-04).** "\u{03}" arrives as nothing. Send them through the
  harness's `shell/type`.
- **Two sheets in one beat: the second never shows (2026-09-04).** Setting
  the next `sheet(item:)` while the first dismisses loses it. Wait about
  350 ms between them.
- **A ternary between two button styles does not type-check
  (2026-09-04).** `.buttonStyle(cond ? .glass : .glassProminent)` fails;
  branch with `if` around the whole button.
- **`removeLast()` on an empty array crashes the test host silently
  (2026-09-03).** A grep for "passed" hid it. Read the result bundle.
- **New test files need `xcodegen generate` (2026-09-04).** The project
  is generated; a new file is not in it until then, and the count of
  passed tests stays where it was.
- **A new resource file is the worst case of the stale project
  (2026-10-12).** `math.js` arrived from the sprite, the old project
  built fine without it, and two ink tests failed with "textarea, input
  is on the page: found 0": the page errored before any beat rendered,
  and the Simulator shows nothing of that. `sim-run.sh` and `mac-run.sh`
  now go through `scripts/gen-project.sh`, which regenerates whenever
  project.yml or a source is newer than the project and keeps the team
  id from the project when the environment sets none. Pulled a commit
  that adds a file under `ipad-app/` and a test fails oddly? Check the
  bundle before the code.
- **Date fixtures depend on the timezone (2026-09-03).** Use noon UTC.
- **`NWListener` needs its handler before `start` (2026-09-02).** Otherwise
  EINVAL; and `.any` port, `acceptLocalOnly` and the loopback interface
  all fail; pick a random port and check the peer is loopback.
- **SwiftTerm's Metal shaders need the Metal toolchain (2026-09-02).**
  `xcodebuild -downloadComponent MetalToolchain`, and builds need
  `-skipPackagePluginValidation`.
- **Confirmation dialogs on iPad have no cancel button (2026-09-03).**
  They are popovers; a UI test dismisses with `PopoverDismissRegion`.

- **"Export the chapter's text" did nothing (2026-11-16).** Two ways to
  nothing, neither seen on a device before the reader found them. The
  fetch's error went to `shelfError`, which only the shelf shows, so a
  server out of reach was silent on the page. And `.fileExporter` and
  `.fileImporter` sat on one view: of two file dialogs on a view SwiftUI
  presents only the last, so the exporter's binding went true and no
  dialog came. Each dialog now hangs on a background view of its own,
  the fetch is `BookSession.exportChapter` and its failure is an alert
  on the page; the harness says `chapter_export` and `chapter_problem`.
  Written on the sprite, where nothing of the app compiles: which of the
  two bit on the day is not known.

- **"Ask again" did nothing (2026-11-05).** Three review runs were
  deleted on the server (`chiron write unrun`) while the iPad had the
  piece open and still showed the newest of them. An answer to a run
  the server no longer has is a 404, which the server does not log, and
  the app's error went to the banner over the draft, which the findings
  sheet covers on the phone. A run-scoped 404 now reloads the piece's
  runs and says so, and the findings panel shows errors itself. Close
  and reopen a piece after deleting runs from a shell.

- **The draft's selection jiggled on the Mac (2026-11-05).** Every step
  of a drag published the selection, SwiftUI redrew the editor, and the
  redraw restyled the whole text storage to lay the findings over it;
  the text view laid itself out again under the drag. The selection is
  no longer published, and the findings are repainted only when what
  they cover changes.
- **The Mac test bundle would not run after Xcode 27.2 (2026-11-05).**
  "My Mac's macOS 27.0.1 doesn't match ChironTests's macOS 27.2
  deployment target": with no MACOSX_DEPLOYMENT_TARGET set, a Catalyst
  target takes the SDK's own version. project.yml now pins it to 26.0.
- **fly-search from the Mac app hung in `uv run` (2026-11-05).** Under
  the test runner, `uv run --project` held its cache lock and waited on
  the network forever before starting fly-search; the same command in a
  shell took two seconds. The app runs the checkout's
  `.venv/bin/fly-search` directly, with a minimal environment that has
  `~/.local/bin` (for `sprite`) on its PATH.

- **Toolbar buttons on the Mac showed no tooltip (2026-11-07).**
  SwiftUI's `.help` gives a Catalyst control a tooltip, but toolbar items
  become bar button items, which have none, and the help is dropped: the
  accessibility tree showed `help` on the panel's buttons and nothing on
  any toolbar button. Toolbar controls use `.barHelp`, which also sets
  the hint, and `BarToolTips` (Mac only) sweeps the navigation bars once
  a second and sets each bar control's `toolTip` from its hint or label.

## Server and sprite

- **The author was a release behind for a day (2026-11-10).** Fable 5.2
  came out on 2026-11-09 and the book kept writing on 5.1, because the
  model was a constant in the binary, bumped by hand at each release.
  `GET /v1/models` answers the sprite's Claude Code token (the
  `ANTHROPIC_AUTH_TOKEN` the services carry) as a plain Bearer token, no
  beta header, and lists a new model the day it ships. `llm.Latest` asks
  it for the newest `claude-fable-*` every six hours (ten minutes after
  a failure) and every role, the dev agent and handwriting follow;
  `llm.BookModel` is only what the build knew, for a box with no
  credentials. A test never reaches the network: a nil `Latest` is
  `BookModel`, and `NewLatest` is nil without credentials.

- **Finishing a pretest went back to its first question (2026-09-27).**
  After a failed gate the remediation chapter authored in the background
  (since 2026-09-28 nothing is written until the reader chooses: the
  misses alone, the whole chapter again, or override) and the app keeps
  a note of it; the reader took the suggested break,
  and the break report came back with a chapter, because a boundary
  exchange with nothing to grade advanced to the fringe unit and built it
  synchronously (three minutes of model time, and it replaced the
  remediation chapter with a plain rewrite). The app showed that
  chapter's pretest but never cleared its note, so the pretest exchange,
  which delivers nothing, went to wait for the promised chapter, fetched
  it again and reopened the pretest. Now a break report never builds, and
  a chapter arriving in any exchange clears the note. Read
  `events.jsonl` under the book's state dir for this kind of thing: two
  `unit_started` for one unit minutes apart is the sign.
- **Overriding a failed gate sent the reader back to the chapter's pretest
  (2026-09-28).** The app sends the override as its own exchange, no
  answers in it (the check was graded the exchange before), but the server
  recorded the override event only while grading a check. An override alone
  recorded nothing, the failed unit stayed on the fringe, and the "next"
  chapter built was the same unit, pretest first. Now an override with a
  unit and no answers records the debt from the last check's misses and
  goes on. The sign in `events.jsonl`: a failed `check_result` followed by
  `unit_started` for the same unit and no `override` between them. Every
  choice the results screen offers must have its own exchange handled
  without the answers being sent again: sending them again grades the check
  twice.
- **A book read past its pretest on the iPad opened on the pretest on the
  phone (2026-09-29).** Whether a chapter's pretest had been taken lived
  on the device alone (`pretestDone`, reset whenever a chapter arrived),
  while the reading position went through the server with the marks. The
  server now records a `pretest` event when it grades one, `GET
  /chapter/{subject}` says `pretest_done` beside the chapter, and the app
  takes the server's word over its own memory. The position had a second
  gap: the reader loaded the page with the position it remembered (none,
  on a device that had not read there) and the server's copy, arriving a
  moment later, moved nothing. The session now announces a position it
  adopts (`restoredPosition`) and the reader scrolls the page to it
  (`setPosition` in book.js). Anything a second device needs to land in
  the right place belongs on the server, not in the app's per-subject
  `position` file.
- **The first request to a sleeping sprite fails (2026-09-24).** The
  platform wakes the sprite on the first connection and that connection
  is refused, or the gate answers 502 while the server comes up; the
  reader saw "unable to reach the server" and had to send the primer
  twice. `Sync` now sends a request that never reached the server again,
  a few times, a moment apart (connection refused, DNS, 502/503/504),
  and never one that timed out or was answered: a capture sent twice is
  two drafts.
- **A "Teach me" book is invisible until it is written, and a dead
  connection to GitHub makes the writing look stuck (2026-09-27).** The
  shelf lists a generated book only after every unit is on disk; while
  the job runs, only the "Teach me something else" screen shows it
  (`GET /teach/jobs`), so a reader who goes back to the shelf sees nothing.
  A Macaroons primer asked for there sat at `planning` for an hour with
  an empty `corpus-<slug>` dir: the finder was fetching the Rust book's
  eighty chapter files from raw.githubusercontent.com for their titles,
  and the HTTP/2 connection went dead (peer stopped acking; `ss -tnpio`
  showed backoff 13 on the server's socket). Go's client timeout ends each
  request after 60s but keeps reusing the dead connection, so every file
  costs a minute until the kernel drops the socket (`tcp_retries2`, about
  eighteen minutes), a new one works for a few files, and it dies again.
  Symptoms: no log line at all, no `claude` process, `chiron status
  <slug>` stays `planning`, `sources.yaml` never appears. Fix to make:
  the fetch client should not reuse a connection a request timed out on
  (HTTP/1.1 only, or a ping timeout on HTTP/2). Deploying the server
  restarts it and kills the running job, so not while one is running.
- **`sprite-env services create` keeps only the last `--env`
  (2026-09-02).** Two flags left the book server without its key and open.
  One flag, comma-separated.
- **No `--needs` between services (2026-09-03).** It blocks restarts.
- **The sprite user's shadow entry is locked (2026-09-02).** sshd refuses
  key auth until `sudo usermod -p '*' sprite`.
- **`claude --update` hangs on the sprite (2026-09-04).** It shells out to
  `npm -g config get prefix` through the nvm shim. Reinstall with
  `curl -fsSL https://claude.ai/install.sh | bash`.
- **A shell with no locale draws ASCII (2026-09-04).** Claude Code showed
  "__" for its glyphs; the client rendered fine. `export LANG=C.UTF-8` in
  the sprite's `.bashrc`, and `tmux set-environment -g LANG C.UTF-8` for
  the running server.
- **Go installs under `/.sprite` without GOBIN (2026-09-03).** Set it.
- **One heavy job at a time on the sprite (2026-09-03).** 8 GB, serving
  the book; `go test -p 2`, `CHIRON_RENDER=0`, no build beside a test run.
  Checkpoint (`sprite-env checkpoints create`) before anything risky: the
  platform restored an older overlay three times in two days.
- **The Anthropic API now requires `additionalProperties: false` on every
  object in a structured-output schema (2026-09-03).** `llm.strictSchema`
  adds it.
- **An OAuth token gets 429 for Opus and Sonnet on the raw API
  (2026-09-04).** Haiku answers. `CHIRON_PROVIDER=claude-cli` runs the
  models through headless Claude Code instead; PATH must be in the service
  env.
- **`op read` times out when non-interactive (2026-09-02).** Automation
  passes the key as `CHIRON_KEY`.
- **`pkill -f` matches your own ssh command line (2026-09-03).** Anchor
  the pattern.
- **A test that gates every model call deadlocks a new call in front of
  it (2026-09-04).** `gatedChain` now gates the author only.

- **A debounce that resets on every change can wait forever
  (2026-09-06).** The annotation push was rescheduled by each position
  report as the page settled, so the phone never pushed its highlight;
  the iPad, which had not scrolled, did. A push is now due once per pause
  and sends whatever is current.
- **The CLI model writes about 33 tokens a second, and a depth variant
  of a long chapter is a 10k-token reply (2026-09-05).** Three units of
  the first sourced book timed out at fifteen minutes on deeper-math.md,
  three runs in a row; the author's limit is now thirty. And only the
  canon call needs the source material: the later five files are written
  from canon.md, and carrying 30k tokens of sources into them made every
  call slower for nothing.
- **A failed `go test` hidden behind a pipe (2026-09-05).** `go test ./x |
  tail -1 && git push ...` pushed a failing test because the pipe's status
  is tail's; the sprite's `make deploy` then refused, and a book resumed
  on the old binary. Gate on `go test` itself, never on a pipe.
- **The served corpus on the sprite is a copy, not the checkout
  (2026-09-05).** `/home/sprite/chiron/corpus` was copied once in August;
  `make deploy` swapped only the binary, so the new source index was not
  there and the first sourced book planned from the brief alone. Deploy
  now copies the files the server reads at build time (the authoring
  contract, `corpus/sources/index.yaml`); unit files stay as they are.
- **A primer has no chapter until something opens it (2026-09-05).**
  `GET /chapter/{id}` is nil for a ready primer nobody has read; the app
  opens it with `POST /exchange {phase: start}`, which makes the first
  unit current. `chiron read` does the same when it finds nothing.
- **A dev server needs the corpus's `authoring-spec.md` to build a book
  (2026-09-05).** A config with made-up corpus paths captures and writes
  primers, and fails a book draft at planning with that file's name.
- **A book draft fails with "claude-cli: timed out (planner)" (2026-09-05).**
  The planner is one `claude -p` call that emits the whole syllabus and
  the misconception bank as JSON; under the claude-cli provider its
  deadline was 5 minutes and a reference-depth brief blew through it
  three builds in a row, after 2-3 minutes of source resolution. Passage
  size is not the lever: a half-size passage failed at the same step. The
  planner now has the author's 15 minutes (`llm/claudecli.go`,
  `roleTimeouts`). The log line is the only symptom; nothing under the
  corpus dir is written before planning succeeds except `sources.yaml`.
- **A finished book fails with "generated corpus did not load" and the
  corpus lints with a duplicate `check` key (2026-09-06).** The pass that
  adds `check: choice` to bare MCQs looked for an existing check line only
  up to the first blank line, and a prompt written as a block scalar has
  one between paragraphs, so an author-supplied check below the prompt was
  missed and a second one inserted above it. The scan now ends where the
  indent drops back (`generate.go`, `withChoiceChecks`). To find the file:
  `go run ./cmd/corpus-lint <corpus dir>` on the sprite. A rebuild after
  this failure does not reuse the corpus (the failed job holds the slug, so
  the next build takes `-2` and re-plans); repair the file, lint, and
  `sprite-env services restart chiron-server` so discovery registers it.

- **`simctl openurl` for a custom scheme waits behind an "Open in
  Chiron?" alert (2026-09-05).** The app's `onOpenURL` never fires until
  it is tapped, which looks like a dead handler. `idb ui describe-all`
  shows the alert; `idb ui tap` on its Open button delivers the URL.
  Several opens stack several alerts.
- **A `.confirmationDialog` or `.alert` on a button inside a `Menu` or
  `.contextMenu` never shows (2026-09-05).** The menu's content is torn
  down as it closes, and the state that would present the dialog goes
  with it: "Delete shelf" did nothing on the iPad. Keep the presenting
  state and the modifier on the view that stays on screen; the menu item
  only flips the binding. The harness verb had bypassed the menu, so a UI
  test now goes through it.
- **XCUITest drags a `.draggable` card only if the press is short
  (2026-09-05).** A card with both `.contextMenu` and `.draggable` opens
  its menu at about a second; `press(forDuration: 0.6, thenDragTo:,
  withVelocity: .slow, thenHoldForDuration: 0.8)` lifts the drag first.
  And a failed assertion with `continueAfterFailure = false` skips Swift
  `defer`: clean up in `tearDown`, and at the start of the test.
- **A VStack with `maxHeight: .infinity` centres its overflow
  (2026-09-05).** The shelf lost its header at the top once the cards
  outgrew the screen; a ScrollView is what a growing list needs.
- **Nothing on the sprite keeps it awake for the dev agent
  (2026-09-24).** A request sat in `make test` for three hours: the
  sprite hibernates when no one is connected, and its processes freeze
  with it. Tried and failed: a service on the sprite, a loop curling the
  sprite's own public URL, and Truman curling `/ping` every 20 seconds
  from outside. The only thing that kept it running was a live `sprite
  exec` session printing a line every ten seconds. The frozen time still
  counts on the wall clock, so `go test`'s ten-minute limit fired in
  `httpapi` (621 s) and failed a request that had not touched Go. The
  runtime has a documented hold for exactly this: a task, made on
  `/.sprite/api.sock` (`sprite-env curl -X POST /v1/tasks -d
  '{"name":"x","expire":900}'`, at most an hour, renewed with PUT,
  dropped with DELETE, expiring on its own if the holder dies). The
  agent holds one per request (`devagent/awake.go`). Short HTTP pings
  do not count as activity between them; a task does.
- **The agent's Swift is never compiled on the sprite (2026-09-24).**
  The sprite has no Xcode, so `make test` there proves the Go side only.
  Request 1 came back with a main-actor `static var` used as a default
  argument (does not build) and new keys written into `Info.plist`,
  which XcodeGen regenerates from `project.yml` - they vanished on the
  next `xcodegen generate`. An app change from the agent is untested
  until the Mac builds it; plist keys go in `project.yml`.
  The same holds for anything behind `CHIRON_RENDER`: the sprite runs
  the suite with renders off, so a test that only bites on a rendered
  page (the flag request asserted text inside a results page, which is
  a PNG) passes there and fails on the Mac. And the app tests the agent
  writes can be wrong themselves: two of its repair tests served a
  chapter from `/chapter` before any was asked for, and never passed.

- **A book's first chapter has no colophon, and that is right
  (2026-10-14).** Every chapter the tutor writes now ends in a quiet
  "Written by <model>" line and carries its provenance (the planner's and
  the author's calls, prompts and times, plus the calls that wrote the
  unit when a model did: `provenance.json` beside the unit's files) for
  the About card; an answer carries the brief and its prompt is fetched
  by ref from `GET /generated/{subject}/{ref}`. A test that opened a fresh
  book and looked for the line found nothing, and it was not a bug: on a
  cold start (no check yet, no misconceptions, no debt) the planner
  returns default directives without a call and the author rewrites
  nothing, so the chapter is the canon as a person wrote it. The line
  appears from the second chapter on for the hand-written books, and from
  the first for a generated book, whose units were written by a model.
  A chapter stored before this change has no record either; it gains one
  when it is next built.
- **A third of authoring calls came back empty after six to seven minutes
  (2026-10-17).** The server logged `1 KB reply` then `unparseable output:
  no JSON object`, on chapters with nothing to refuse. The CLI's per-call
  debug log (`server/claude/debug/`, kept only on a deadline kill) showed
  the cause: once the stream is open, the CLI's byte watchdog aborts it
  after 180 s with no bytes ("Streaming idle timeout (byte-level)"), which
  a long think on an 80 KB authoring prompt exceeds; it retries once
  ("after thinking-only yield"), falls back to a non-streaming request,
  and exits 0 with an empty `result`. Two idle windows plus overhead is
  the six to seven minutes. `cliEnv` now sets
  `CLAUDE_BYTE_STREAM_IDLE_TIMEOUT_MS` and `CLAUDE_STREAM_IDLE_TIMEOUT_MS`
  to the request timeout, beside the first-byte setting that fixed the
  same shape of loss at the start of a call. The CLI clamps the byte
  value at 1,800,000 ms. The watchdog's env names are in the CLI bundle
  (`grep -a -o "CLAUDE_[A-Z_]*IDLE[A-Z_]*"`), not in its docs.
- **A book build died "interrupted by a restart" and, another night, as a
  run of 40-53 minute author timeouts (2026-10-16/17).** The sprite pauses
  when no one is connected, and only the dev agent held it awake (a
  runtime task per request). A generation job runs for hours after the
  client that asked has gone, so the server now holds a task for each
  book generation (`generate-<slug>`) and primer authoring
  (`primer-<id>`) through `devagent.KeepAwake`, released when the job
  ends either way. Wired in `cmd/chiron-server` from `-sprite-api`
  (`/.sprite/api.sock`), like the agent. `sprite-env curl /v1/tasks`
  lists the holds.



## Mac side

- **"cannot execute tool 'metal' due to missing Metal Toolchain" with
  the toolchain installed (2026-10-16).** SwiftTerm 1.20 ships a Metal
  shader, so every clean build of the app compiles one. Xcode 26 keeps
  the Metal toolchain in a cryptex mounted on demand; now and then the
  mount is not there when `metal` is called and the build fails with
  that message, on the device and Mac builds together. `xcodebuild
  -showComponent MetalToolchain -json` says "installed" and brings the
  mount up; the next build goes through. Do not download the component
  again; check it and retry. When it says "uninstalled" instead
  (2026-11-04, after Xcode moved to 27B47), the toolchain is gone for
  that Xcode build and `xcodebuild -downloadComponent MetalToolchain` is
  the fix.
- **xcodebuild will not register a new device (2026-09-05).** With a
  phone plugged in for the first time it fails with "No Accounts: Add a
  new account in Accounts settings" and "provisioning profile doesn't
  include the currently selected device", even with both Apple IDs signed
  into Xcode and outside the sandbox. Open the project in Xcode, pick the
  device as the run destination, and Run once: that registers it and
  refreshes the profiles; `xcodebuild` works from then on.
- **The Mac build is the same target (2026-09-17).** Mac Catalyst on the
  app, the share extension and the test bundles; `scripts/mac-run.sh`
  builds, launches and runs the unit suite on the Mac. The whole app
  compiled first time, one thing excepted: VisionKit's QR scanner is not
  built for the Mac, so a setup link also travels as pasted text. Three
  things only showed up at run time. `xcodebuild` signs a Mac build only
  with an account signed into Xcode plus `-allowProvisioningUpdates
  -allowProvisioningDeviceRegistration` (the Mac counts as a device); the
  iOS profiles on disk had hidden that the account was signed out. An
  Xcode update drops the Metal toolchain that SwiftTerm's shader needs,
  so every build, Simulator included, fails with "cannot execute tool
  'metal'" until `xcodebuild -downloadComponent MetalToolchain` (839 MB).
  And the keychain: macOS has two, and `kSecAttrAccessible` is refused by
  the file keychain, so `kSecUseDataProtectionKeychain` says which (a
  no-op on iOS, where there is only the one).
- **Xcode 27 has no Simulator.app where it was (2026-09-19).** `open -a
  Simulator` fails, and under `set -e` that took `sim-run.sh` down after
  a successful build. Simulators boot and run headless without it; the
  open is now best effort. The sim server also kept readings and
  primers beside /tmp rather than under its own state dir, since the
  server's defaults are relative to the config's parent: the throwaway
  config now names all three directories.
- **The app builds Debug only (2026-09-19).** `xcodebuild archive`
  defaults to Release, and the Release build has never compiled: the
  harness under `#if DEBUG` names members that only exist in Debug.
  Every build on a device has been Debug, which is also where the
  harness and the agent link live, so the build Mac's `apple-build` archives Debug.
  Making Release build is a separate job, not a prerequisite.
- **macOS's `/bin/bash` is 3.2 and an apostrophe inside `${1:?...}`
  breaks it (2026-09-19)**, and bash 5 too: "unexpected EOF while
  looking for matching `'`" pointing at a line far below. A double
  quote inside single quotes inside `$( )` trips 3.2 as well. Scripts a
  person runs on a Mac get checked with `/bin/bash -n`, not just `bash`.
- **The development agent on the sprite handled its first request end
  to end (2026-09-20).** A tap on "Request a change" in the app queues a
  file under `state/requests/`; `chiron-dev-agent` makes a worktree off
  main under `~/src/work`, runs Claude Code on the request there, then
  `make test`, fast-forwards main, `make deploy` if the server changed
  and `make app-build` if the app did. A docs-only request needs neither
  deploy nor build: the suite passes and main moves, and that is the
  whole loop.
- **A service without `NSRequiredContext` is registered and never shown
  (2026-09-17).** `pbs -dump_pboard` listed "Send to Chiron" with every
  key it needs, `NSPerformService` ran it, and no app's Services menu
  offered it, Chrome or TextEdit. The one difference from an entry that
  shows (Bear's) was an empty `NSRequiredContext = {}`; with it the item
  appears everywhere. Chrome has no share sheet for a selection at all,
  so the Services menu is the only way selected text reaches Chiron
  from it.
- **`sim-server.sh` died silently on a fresh /tmp (2026-09-17).** The
  donor search piped an `ls` of nothing under `set -o pipefail`, so
  after a reboot the first server never started and printed nothing. The
  pipeline now tolerates having no donor.
- **ssh tries IdentityFiles in config order, `Host *` included
  (2026-09-04).** A catch-all with the YubiKey identities above the sprite
  stanza prompted for the YubiKey first. Put specific hosts above `Host *`.
- **The 1Password prompt on `ssh chiron` is the tunnel reading the key
  (2026-09-04).** Expected; the YubiKey prompt was not.

- **A rewritten unit file does not reach the sprite by deploying
  (2026-09-06).** `make deploy` carries the binary, the spec and the source
  index; unit files stay because the served corpus is the live book. After
  editing a bank in the checkout (`corpus-taps` on the calibration units),
  check the served copy still matches the version you started from, back it
  up under `~/backups/<date>/`, copy the file over, and restart
  `chiron-server` - it reads units at start. Generated books live only on
  the sprite: copy the unit down, run the tool with
  `-spec corpus/authoring-spec.md`, copy it back.
- **A change to a chapter's prose is a change to two files
  (2026-10-12).** A reader's request to rewrite a section of a generated
  book ("the state discussion should be numbered steps") touches nothing
  in the repo: the unit's `canon.md` and its three depth files under
  `~/chiron/corpus-<book>/units/<unit>/` are the source, and the chapter
  the iPad shows is the stored copy under
  `~/chiron/state/<book>/chapters/<unit>.json`, written when the chapter
  was authored. Editing the canon alone changes nothing the reader sees,
  and the server only drops a stored chapter when the bank or the beats
  change, so a prose edit never triggers a rebuild (and should not: a
  rebuild costs model time and loses the planner's note). Back both up
  under `~/backups/<date>/`, edit the markdown, render the one section
  with `render.RenderMarkdown` (a throwaway `main` under `cmd/`, deleted
  after) and splice it into the `html` field between the section's `<h2>`
  and the next beat `<div>`; keep `bank_hash` as it was and confirm it
  still matches the unit (the same formula as `httpapi.bankHash`). The
  app takes the server's copy over its cache whenever the HTML differs,
  so the next open shows it; no restart, since `loadChapter` reads the
  file each time. The canon edit reaches a re-authoring only after the
  next server start, because units are read at boot. Look at the stored
  section before replacing it: the author role may have condensed the
  canon ("the recap stays short"), and the stored text is then not the
  canon at all. For an addition, render only the new passage and splice
  it at the same anchor in both files (a `<!-- fade -->` comment or the
  paragraph it replaces survive rendering verbatim), so the author's
  wording around it stays (2026-10-12, the PKCE and nonce runs). When the
  edit reaches the bank's prose (an `explain`, a distractor), the stored
  chapter's `bank_hash` no longer matches and the next open drops it;
  rather than let it rebuild, recompute the hash from the edited corpus
  with the `httpapi.bankHash` formula (a throwaway `main` over
  `corpus.Load`) and write it into the chapter together with the same
  text change in its baked `beats`, `check` and `pretest`. The planner
  and the tutor wrote unit ids ("your u1 result") because the prompts
  hand them `unit.ID`; `unitNameRule` in `roles/style.go` now tells every
  role that writes for the reader to use the title (2026-10-12, Matt
  could not tell what u1 or u12 stood for).

- **A pretest item with options but no `kind` reached the iPad as a prose
  box with no answer behind it (2026-10-12).** The spec's pretest schema
  has no `kind` line (the check items' does), and the taps rewriter
  writes pretest choices that way, so eight items of the Agent Auth book
  (u3, u5, u8, u9) had `check: choice` and four options and loaded with
  Kind empty. Everything downstream tests `Kind == "mcq"`: the baked
  chapter item became `constructed` with no options and an empty reveal,
  the app showed a text field, and the commit revealed nothing. Matt
  asked where the answer was. The loader now derives the kind from the
  shape (`deriveKind`, next to the option shuffle) and marks it
  `KindImplied`; `bankHash` fingerprints the bank as authored
  (`Questions.Authored()`), so the stored chapters kept their hashes and
  nothing was re-authored. A derived field must stay out of the
  fingerprint, or fixing the loader drops every chapter it touches. The
  sign in a stored chapter: a pretest item with `"kind": "constructed"`,
  `"check": "choice"` and `"reveal": {}`.
- **A new Swift file needs `xcodegen generate` before it builds
  (2026-09-06).** `Chiron.xcodeproj` is generated from `project.yml`; a
  file added on disk is not in the project until then, and the error
  reads as "cannot find type in scope" from the first file that uses it.
  Test fixtures live under `fixtures/` as a folder reference: load them
  with `url(forResource: "fixtures", withExtension: nil)` and append the
  name, not `forResource: "name"`. A crash in a test class's stored
  property initialiser takes the whole runner down ("early unexpected
  exit ... at DocumentTests.init").
- **The palette UI tests need the dev server's placed learner
  (2026-09-06).** `PaletteUITests` open `ai` on `:8084` and expect a
  chapter with the palette; a server started on a fresh state dir puts
  the book on the screener and three tests fail on the pen button. Run
  the dev server on `ipadbase/config.yaml`, whose state is past
  placement, and use a copy of the config only for throwaway walks.

- **PDFKit asks for a page's overlay only if the provider is set before
  the document (2026-09-06).** With `pageOverlayViewProvider` assigned
  after `document`, `overlayViewFor` is never called and nothing shows,
  with no error. Set the provider first. And a test that returns a
  `Library` from a helper and drops it (`let (_, doc) = ...`) silently
  loses every `[weak self]` push: keep the library bound until the end.
- **A stored chapter is a snapshot with its items baked in
  (2026-09-06).** The server keeps `state/<subject>/chapters/<unit>.json`
  from the moment a unit is first opened and serves it on every open
  until the unit is cleared, so rewriting `questions.yaml` changed
  nothing on the iPad for a unit already begun (the Agent Auth intake
  kept its prose items). Chapters now carry `bank_hash`, a fingerprint of
  the bank they were built from, and a mismatch drops the snapshot so the
  next open rebuilds it; chapters stored before the hash existed are kept
  as they are, so after rewriting a bank by hand, move the unit's stored
  chapter aside (`~/backups/...`) for any unit in progress.
- **The correct option was always A (2026-09-06).** Authors, human and
  model, write the right option first. Options are now shuffled at load
  in an order fixed by the item's id (`corpus.Shuffled`), in both places
  a beat is parsed (the corpus loader and the renderer), so delivery and
  grading agree without the files changing; the screener keeps its
  authored novice-to-expert order. Never write an option that refers to
  another's position.
- **The long option was always the right one (2026-11-10).** Matt noticed
  it in the self-explain beats of the Agent Auth book and the corpora bear
  him out: in every book, hand-written and generated, the correct option
  of every self-explain beat was the longest, and of four check items in
  five, with a median of half again the longest distractor. Authors give
  the right answer every qualification and leave the wrong ones bare, and
  a shuffle does nothing about it. `checkers.SizeTell` is the rule (half
  again as long as every distractor and four words longer, or the same
  the other way); the lint warns once per unit, the author's contract
  says it, and the pipeline runs `taps.Even` after a unit's bank and
  chapter are written, so only the choices that tell go back to the model,
  before the depths are written from the chapter. `corpus-taps -even
  <unit dir>` does the same to a book already built. Telling the model
  the rule is not enough on its own; the check is what holds.
- **Models put LaTeX in double-quoted YAML (2026-09-06).** `"\sqrt{d}"`
  is an unknown escape and the whole block fails to parse. The rewrite
  prompts now say single quotes or a block scalar; the tools skip the one
  bad item and report it, so a rerun picks it up.
- **zsh does not word-split `$var` (2026-09-06).** `for d in "a b c"; do
  set -- $d` leaves `$1` as the whole string; the device install loop
  built nothing and `devicectl` complained about a missing path. Use
  `${=d}` or write the commands out.
- **A dropped chapter snapshot did not reach the iPad (2026-09-06).**
  The app keeps its own copy of the chapter for reading detached and, with
  the server reachable but answering "no chapter, not writing", showed the
  copy. It now treats that answer as "the server dropped it" and asks for
  the chapter afresh. The fingerprint also covers the beats, since a beat
  rewrite changes what a chapter bakes in as much as a bank rewrite does.
- **PDFKit overlays are hit-tested only in markup mode (2026-09-07).**
  A `PDFPageOverlayViewProvider` canvas came up and showed ink the
  harness injected, but on the iPad a Pencil stroke scrolled the page and
  a long press selected nothing: with `isInMarkupMode` false PDFView keeps
  every gesture for itself, and the overlays never see a touch. Markup
  mode is on for the pen and eraser, off for the select tool, since in
  markup mode PDFView's own text selection is off. The Simulator could not
  show this because the harness's stroke verb writes into the canvas
  directly; `DocumentUITests` now drags and long-presses through XCUITest.
- **A timed-out CLI call took 108 minutes to return (2026-09-07).** Four
  author calls hung at startup (no session file ever appeared; the CLI's
  update check goes through the npm shim that never returns here), the
  thirty-minute deadline killed them, and `cmd.Output()` then sat on the
  output pipe until the children they had spawned let go. `run` now sets
  `WaitDelay`, so Wait gives up on the pipe fifteen seconds after the
  kill, and every call carries `DISABLE_AUTOUPDATER=1` and
  `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`. A unit that failed this
  way is re-authored by running the same `chiron teach` again: files on
  disk are kept, only the missing ones are written.
- **Every author call stalled for a day, and it was extended thinking
  (2026-09-08).** After the first few calls of a run, each CLI call opened
  its stream within a second and then delivered only thinking events for
  thirty minutes, never a word of text; the 20 KB cut of the same prompt
  finished in 23 s. Not the network (the sockets were live), not auth, not
  input size (20, 40 and 81 KB inputs all streamed at 150 chars/s), not
  the sprite's hooks or stale credentials (ruled out by a config dir of
  the server's own, which stays). The CLI left to itself thinks at high
  effort with no bound, and an 80 KB "write a whole unit" prompt is a task
  it will think about indefinitely. Every call now names `--effort`
  (medium; `CHIRON_CLI_EFFORT`) and caps `MAX_THINKING_TOKENS`
  (`CHIRON_THINKING_TOKENS`); at low effort the stalled call finished in
  82 s. How to see it next time: replay a hung process's argv and
  environment from /proc by hand with `--output-format stream-json
  --include-partial-messages` and count text deltas per 30 s.
- **The first PDF-built book would not load: prose in plain YAML scalars
  (2026-09-08).** Thirteen of eighteen misconception files failed to
  parse: a value opening with a quotation mark, a colon and space inside
  a sentence, a continuation line starting with a dash. The prose was
  fine. `generate.RepairYAMLProse` rewrites such values as block scalars
  when a written file does not parse, and `corpus-lint -repair` does the
  same for files on disk; unit-local misconception ids are lowercased
  everywhere, since the author wrote U11-M1 in one file and u11-m1 in
  the next. A build that says "generated corpus did not load" is
  diagnosed by copying the corpus down and running `corpus-lint` on it.
- **The Simulator borrows the Mac's keyboard (2026-09-08).** A test that
  taps a text field and types passes whether or not the software keyboard
  ever appeared: XCUITest types through the hardware keys. Any test about
  the keyboard needs `defaults write com.apple.iphonesimulator
  ConnectHardwareKeyboard -bool false` first, which `sim-run.sh test` and
  `sim-run.sh fast` now do. `GCKeyboard.coalesced` is no help there: the
  Simulator reports the Mac's keyboard either way. On a device it is the
  signal, since iPadOS shows no software keyboard while one is attached.
- **Test runs, not builds, are what cost (2026-09-08).** An incremental
  simulator build is 3-9 seconds; the full suite is 183. Of that, the 85
  unit tests are 9 seconds and the 8 UI tests are the rest. `sim-run.sh
  fast [test id ...]` builds once with `build-for-testing` and then runs
  `test-without-building` against the built products: 13 seconds for the
  whole unit target, 39 for one UI test instead of 70. Use it for the
  red-green loop and keep `sim-run.sh test` for the run before a commit.
  `test-without-building` writes no bundle into the scheme's log
  directory, so it must be given `-resultBundlePath`; reading the newest
  bundle there reports the previous full run's verdict.
- **UI tests: the app is shared, the waits are not fixed (2026-09-08).**
  Every UI test now builds on `HarnessTestCase`: one app per class rather
  than one per test, and `waitUntil`/`waitFor` polling the harness instead
  of `Thread.sleep`. That took the UI target from about 174 seconds to 143
  and turned bare timeouts into failures that carry the app's state. Two
  things it uncovered: tests in a class share the page, so a beat's field
  keeps what an earlier test typed (`openBook` clears it), and an app
  container with nothing in it cannot reach a server from the launch
  override alone, since the shelf and the exchange both go to the *saved*
  server (the base class saves it, as the settings screen would).
- **A stale app answers for a new one (2026-09-08).** Simulators share the
  Mac's loopback, so an app left running in any booted simulator holds the
  harness port and answers a test that just launched its own. Every launch
  now carries `harness_nonce=` and the state carries it back; the runner
  terminates the app in every booted simulator first. Without the nonce
  this shows up as a test that cannot find the palette in an app that
  looks connected and healthy.
- **Parallel UI testing does not pay at this size (2026-09-08).**
  `sim-run.sh parallel` exists and works: a dev server per worker
  (`sim-server.sh start <port>`, seeded from an existing sim state), a
  harness port per clone. But with 8 UI tests the clone setup costs about
  what the split saves (144 seconds either way), and two simulators
  contending for the Mac drop touches: `canvas_touches` stays 0 and drags
  never land. Keep it for when the suite is long enough to win.
- **A blog post is not marked up as an article (2026-09-20).** Reading a
  page in Chiron meant pulling the writing out of the page, and the
  obvious route, `<article>` or `<main>`, is not there on most sites:
  simonwillison.net has neither (its post is a `div.entry`), so the first
  cut returned the masthead, the sponsor line and the box of recent
  posts along with the piece. What works is the old readability trick,
  in `sources/page.go`: score every container by the prose in it (a
  paragraph is worth 1, plus its length and its commas, and half of that
  to the grandparent), discount by link density so a list of other posts
  loses, then lift or sink it by what the site calls it (`entry`, `post`,
  `content` up; `sponsor`, `recent`, `footer` down), and prune the named
  furniture out of whatever wins. Two smaller things fell out of it: a
  page's title comes from its own `h1` before `og:title`, since `og:title`
  often carries the site's name too, and the heading the article repeats
  has to be dropped at whatever level it is written or the chapter shows
  its title twice. Pages that render their body in JavaScript (Mintlify
  docs, say) still come back nearly empty; that needs a headless browser,
  not a better heuristic.
- **A picture kept from the web is often a webp (2026-09-20).** The
  imported-book path re-encodes pictures with Go's image package, which
  cannot decode webp, so it keeps them as they came - and the asset route
  answered `image/jpeg` for everything it did not recognise, which the
  reader will not draw. `contentTypeOf` now names webp and avif.
- **A feed reader's unread count is about the chapter, not the post
  (2026-09-20).** The obvious rule - a post is unread until you open it,
  compare the read time to the post's date - is wrong the moment several
  short posts share a chapter: the week of notes gains a note that was
  published before you last read the week, and the count stays at zero.
  Each chapter carries `updated`, set whenever anything is written into
  it, and unread is "read before it last changed". The marks and the
  stamps are RFC3339Nano and compared as times, not as strings: nano
  timestamps drop trailing zeros, so ".5Z" sorts after ".50001Z".
- **Atom and RSS are one struct (2026-09-20).** They name the same
  things differently (`entry`/`item`, `updated`/`pubDate`,
  `content`/`content:encoded`/`description`, `id`/`guid`), so one struct
  with both spellings side by side reads either, taking whichever field
  is there. The catch: leave `XMLName` off the root struct or the
  decoder refuses `<rss>` while expecting `<feed>`, and set
  `Strict = false` with a pass-through `CharsetReader`, since feeds in
  the wild declare encodings Go does not carry.
- **A sheet is its own environment, and on the Mac its own window
  (2026-09-21).** `ConnectionSettings` read `@EnvironmentObject var
  library`, and the sheet that presents it never handed it one. On the
  iPad that works - the sheet inherits the screen's environment - so it
  went unnoticed for weeks; on Mac Catalyst the sheet is hosted
  separately, the lookup fails, and SwiftUI traps: `EXC_BREAKPOINT` in
  `EnvironmentObject.error()`, with nothing in the backtrace but the
  view's own `body`. The gear icon killed the app on the Mac, and so
  would the setup sheet inside it and the reader's contents. Every
  presentation now hands over what its view asks for. The guard is
  `ChironUITests/SheetsUITests`, which opens each sheet and asserts the
  app is still running - and it only catches this **on Catalyst**:
  `xcodebuild test -destination 'platform=macOS,variant=Mac Catalyst'
  -only-testing:ChironUITests/SheetsUITests`. In the Simulator it passes
  either way.
- **The server and KaTeX disagreed about a dollar (2026-10-12).** The
  server's `findMathSpans` takes "costs $5 or $10" as prose (an opener is
  not followed by a space, a closer not preceded by one), and its test
  says so - but it then shipped the dollars raw, and KaTeX's auto-render,
  given `$` as a delimiter, pairs any two dollars in a run of text. A
  primer with "about $33K MRR ... (Nous at $74.8K MRR" read as one italic
  equation on the iPad and would have on paper. The page now applies the
  server's rules itself (`Resources/math.js`, also the native math card)
  and sets only those spans, and the print shell renders only backslash
  delimiters after `render.TeXDelimiters` rewrites the server's spans to
  them. The fix had to be in the page script: a chapter is delivered in
  an exchange and cached by the app, so a renderer change alone would
  never have reached the chapter being read. The span cases live in both
  `render_test.go` and `scripts/test-book-js.mjs`; keep them the same.
  The strict rule then went too far: a model writes "$\rho = $ sheets"
  with a space before the closer, which auto-render had set and the new
  rule showed raw. A closer may now follow a space when what follows it
  is a space, punctuation or the end of the text; a word or a digit after
  it still means a price or the next opener. `TestFindMathSpans` holds
  the cases.
- **A primer that says its material "cuts off partway" was fed a prefix
  (2026-11-15).** The ISO primer, built from the eight units of a book,
  wrote its back half from general knowledge and said so. Nothing had
  failed: `captureContext` clipped the captured material at 60 KB, the
  units ran to 140 KB, and the only trace was the model's own honesty.
  The cap is 400 KB now, room for a whole captured course, and
  `TestCaptureContextKeepsAWholeCapturedCourse` holds it. When a built
  primer or answer hedges that its source is incomplete, check the
  capture's size against the clip before trusting the hedge. Lifting the
  cap found the second wall: the sprite's model path is the `claude` CLI
  and the prompt rode as one argument, which Linux caps at 128 KB, so a
  140 KB capture failed at exec with "argument list too long". The
  prompt goes to the CLI on stdin now (`run` in `llm/claudecli.go`);
  `TestAPromptLargerThanAnArgumentReachesTheCLIOnStdin` holds it.
- **XCUITest refuses a label query over 128 characters (2026-11-15).**
  `app.staticTexts[question]` with a question of 170 characters fails
  the test before it looks ("string identifier ... exceeds maximum
  length of 128 characters"), so a test about a thread of long
  questions never ran. Match the element on the opening of its label
  (`NSPredicate(format: "label BEGINSWITH %@", ...)`) and keep the
  long text, which is the point of the test. The test is
  `AskCardUITests.testFollowUpScrollsTheThreadToTheNewQuestion` in
  `PaletteUITests.swift`, a file that holds three classes; the test id
  for `-only-testing` takes the class, not the file.
- **The MCP SDK's bearer check and rebinding guard read the real world,
  not the server's (2026-11-25).** Two traps in the official Go SDK
  behind `personal-mcp`. `auth.RequireBearerToken` rejects a token whose
  `Expiration` is before `time.Now()`, whatever clock the server itself
  keeps, so a test that fakes the clock at noon today finds its fresh
  token "expired" once the afternoon is real; the tests' clock starts
  years ahead. And `NewStreamableHTTPHandler` answers 403 to a request
  that arrives on a loopback address with a Host that is not loopback,
  which is every request the gate hands on, since the reverse proxy
  keeps the public Host; `DisableLocalhostProtection: true` is right
  there, because the gate is the public face. `TestTokensGuardTheServer`
  and `TestTheShelfInClaude` in `server-go/personal` hold both.

## The sprite's public proxy drops some requests after the MCP SDK's 401 (2026-11-26)

Claude's connector check failed twice with "Couldn't check the server", and
the gate log (new that day: one line per MCP request, with the proxy's
connection address) showed each failing request arriving with its
connection already closed, so the gate's reverse proxy answered 502
"context canceled" in 0 ms. From outside, `GET /mcp` answers in a rhythm,
`401 000 000 401 000 000 ...`, while every other response from the same
server through the same gate route (metadata 200, `/oauth/token` 400, the
gate key's own 401 on `/oauth/approvals`) answers every time, and inside
the sprite the same requests pass every time.

What ruled our code out: a bare Python `http.server` stood in for the gate
on 8080 for two minutes (stop `chiron-gate`, run the listener under
`timeout`, start the gate from a trap) and reproduced the rhythm. It saw
each dropped request arrive and got `BrokenPipeError` writing the answer:
the proxy sends the request and closes. In that listener the drops needed
all three of path `/mcp`, a `WWW-Authenticate: Bearer` header and the
SDK's body `no bearer token`; change any one and nine of nine passed. But
a third window passed everything, control included, so the trigger is
stateful on the platform side, not a fixed rule. Stripping
`WWW-Authenticate` at the gate did not help while the state was bad.

Lessons: when the public URL misbehaves, test from inside the sprite
(`curl http://127.0.0.1:8080/...` with the public `Host`) before touching
the Go; a Python listener on 8080 is the cleanest way to take our code out
of the question, and the gate's own log is how to see what the proxy
actually delivered. The repro for the sprites team:
`for i in $(seq 12); do curl -s -m 6 -o /dev/null -w '%{http_code} ' https://chiron2-btph.sprites.app/mcp; done`.

## A paused sprite loses Claude's connector (2026-11-26)

With the connector approved and working, Claude on the phone reported
"timed out on connect (30s)" and three failed shelf calls, while the MCP
server's log showed every `initialize` answered in 0 ms. The gate's log
had the tell: those same handshakes held for 15, 16 or 31 seconds, and
lines the MCP server wrote at 19:04:09 reached the log collector at
19:04:25. The sprite was being paused between Claude's calls, since
nothing kept it awake once the ssh session ended, and a handshake that
lands on a paused sprite is answered after Claude's 30-second limit. A
duration in the gate log that the upstream did not spend is a freeze.

The fix is the one the dev agent and the book server already use: a
runtime task (`PUT /v1/tasks/mcp`, which creates or extends) renewed on
each call, at most once a minute, for ten minutes. Off the sprite there
is no socket and nothing is held. The sprite's own `/v1/tasks` API
answers 409 to a second `POST` of the same name and 200 to a `PUT` of a
name that does not exist yet, so `Renew` alone is the whole protocol.

Also found on the way: the OAuth test harness read the user code with a
regex over the whole page, and the refresh link above it carries the
pending id, which now and then contains three code characters, a hyphen
and three more. One run in twenty approved the wrong "code" and failed
with "no such code waiting". The code is read from its own element now.
