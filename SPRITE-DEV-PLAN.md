# Chiron development on the sprite: the plan

Written 2026-09-02, revised the same day after Matt's constraints on wake
and account. The goal: the whole Chiron development environment lives on
the sprite that serves the book, reachable from the Mac and from the iPad
app with the same mechanism, so Claude Code on the sprite can be driven
from either. This document is meant to be executed cold: every fact needed
to start is here or in a file it names.

## 0. Where things stand

- The sprite `chiron` (Fly, personal org `matthew-braun`,
  `https://chiron.example`) runs the Go book server as a
  `sprite-env` service from `/home/sprite/chiron`, which is a copy of the
  repo's server, corpora and config, not a git checkout. Deploys are
  hand-pushed binaries (see the project memory `chiron-deployment`). The
  sprite has Chromium and poppler for page renders and an Anthropic OAuth
  token in the service environment.
- Development happens on the Mac: Xcode for the app, Go for the server, the
  Simulator for verification, `scripts/sim-*.sh` and a debug harness inside
  the app. Claude Code runs on the Mac against the repo.
- The iPad talks to the server over HTTPS with a bearer key stored in the
  Keychain per saved server.

## 1. The two constraints that shape everything

**The sprite hibernates after about 30 seconds idle** and wakes on the next
inbound request. Measured 2026-09-02: the first request to the public URL
after idle took 0.89 s, the next 0.12 s. Memory and filesystem survive
hibernation, so processes (sshd, tmux, a running `claude`) freeze and
resume rather than restart. Consequences: nothing needs a separate "wake"
call, because the connection that opens the shell is itself the request
that wakes the box; but a long Claude Code task with no connection open
will pause until the next connection, so an open shell (with keepalives)
is what keeps it running.

**The `sprite` CLI is per account.** Logged into the work account, the
personal org is invisible (`sprite list` shows only `fly-util`). So
`sprite console`, `sprite exec` and `sprite proxy` cannot be the day-to-day
path in, and cannot be the iPad's path at all. The only thing reachable
without the CLI is the public HTTPS URL on port 8080, which is the book
server. Therefore: **the shell rides port 8080 as a WebSocket carrying a
real SSH session.** The sprite CLI is kept for bootstrap and for rescue.

## 2. The mechanism: SSH over a WebSocket on the book port

Three parts, all small.

1. **`sshd` on the sprite**, listening on `127.0.0.1:22` only, key auth
   only (`PasswordAuthentication no`), run as a `sprite-env` service so it
   comes back after a restore. `~/.ssh/authorized_keys` holds the Mac's key
   and every enrolled iPad key.
2. **A tunnel route on port 8080.** `GET /ssh` with the bearer key upgrades
   to a WebSocket and pipes bytes to `127.0.0.1:22`; nothing else, no
   command execution, target not configurable. Auth is two layers with no
   new code: the bearer key opens the tunnel, then `sshd` demands a key.
   Library: `github.com/coder/websocket` (zero dependencies, has `NetConn`
   for byte piping). Where the route lives is decision 3 below.
3. **Clients speak SSH into the tunnel.**
   - Mac: `chiron-dev` (Go, `server-go/cmd/chiron-dev`) with one job,
     `chiron-dev proxy`: open the WebSocket, retry the connect for up to
     20 s while the sprite wakes, then pipe stdin/stdout. It is an SSH
     `ProxyCommand`, so `ssh`, `scp`, `rsync`, `git push` over ssh, and
     VS Code Remote all work unchanged:
     ```
     Host chiron
       ProxyCommand chiron-dev proxy
       User sprite
       IdentityFile ~/.ssh/chiron_ed25519
       ServerAliveInterval 15
     ```
     `ServerAliveInterval` keeps frames flowing through the tunnel so an
     open-but-quiet session never counts as idle. `chiron-dev` reads the URL
     and an `op://` reference for the key from `~/.config/chiron-dev/config`
     and resolves the key with `op read` at run time; the secret is never
     written to disk.
   - iPad: the same tunnel, an SSH client library, and a terminal view.
     Details in Phase C. The bearer key the app already holds opens the
     tunnel; the device's Ed25519 key, enrolled once, satisfies `sshd`.

Why real SSH instead of a PTY-over-WebSocket: one protocol on both clients,
key auth done by software that has been audited for it, file transfer and
port forwarding for free, and the Mac side needs no custom client at all.

## 3. Phases

**Phase A: the tunnel and the Mac.** Built 2026-09-02: `server-go/gate`
(the handler), `cmd/chiron-gate`, `gate/client` and `cmd/chiron-dev`, the
shared `auth` package, `scripts/sprite-bootstrap-ssh.sh` and the service
layout in `scripts/sprite-service.sh`. Proven on the Mac end to end with a
user-mode sshd behind the real gate binary: ssh, scp, a refused key, and a
25 s idle session with keepalives. Bootstrapped by Matt on 2026-09-02; the first run
dropped the server's key (two `--env` flags, where `sprite-env` keeps only
the last) and the book ran open for a few minutes until the service was
recreated with one comma-separated `--env`. `/ask` is live. Phase A exit
met the same evening: `ssh chiron` from the Mac through the real gate, and
a 130 s idle session with keepalives beside a one-second clock loop on the
sprite showed 131 ticks with no gap, so an open shell keeps the sprite
awake.
- Bootstrap once from the personal account: `sprite -s chiron console`,
  install `openssh-server`, write `sshd_config` (loopback, keys only),
  register the service, install the Mac's public key. Check `/.sprite/llm.txt`
  for whether any port other than 8080 can be exposed; if a raw TCP port
  can, the tunnel is unnecessary and `sshd` listens there directly.
- Server: the `/ssh` route (decision 3), gated by an env flag so the Mac dev
  servers never carry it. Tests: refuses without the bearer key; pipes
  bytes end to end against a loopback echo listener standing in for `sshd`.
- `chiron-dev proxy` plus the `~/.ssh/config` stanza. Verify: `ssh chiron`
  from the work-account Mac with the sprite hibernated; hold the session
  idle for two minutes and confirm a background `date` loop on the sprite
  shows no gap (the keepalive proves the sprite stays awake).
- Exit: `ssh chiron` works from a cold sprite, from either CLI account.

**Phase B: the repo lives on the sprite.** Done 2026-09-03: checkout at
`/home/sprite/src/chiron` (pushed from the Mac over the tunnel, remote
`sprite`), Go 1.25 and Node 22 from the sprite's own shims, Claude Code
present, `chiron-app` installed and configured there, `make test` green
(16 packages plus the page script), and `make deploy` from the sprite
served the iPad. The evening also had two sprite outages that at first
looked like load from the test suite and were not: the platform logs
(`fly-search logs app sprite66a88ef403`) show a JuiceFS chunk missing from
object storage (404 NoSuchKey), ext4 I/O errors, and the sidecar's
checkpoint-based recovery, which once landed on a snapshot from before the
bootstrap and later held the machine in "replacing" through a sidecar
upgrade to rc48. Fly's status page had a Sprites API incident that
evening. Everything came back intact after the upgrade. The guardrails
stay because they are cheap on an 8 GB box that also serves the book:
`make test` runs `-p 2` with `CHIRON_RENDER=0` (no page images; the iPad
never uses them), one heavy job at a time, and `sprite checkpoint create`
before risky work (checkpoints v1 to v3 exist). Matt then set the
non-expiring repo-scoped PAT (`credential.helper store`) and logged Claude
Code in on the sprite; `origin` fetches, `main` tracks `origin/main`. `sprite-env` keeps only the last `--env`
flag, refuses to restart a service another `--needs`, and installs Go
binaries under `/.sprite` unless `GOBIN` is set. - Clone to `/home/sprite/src/chiron`. Toolchain: Go, Node (for
  `scripts/test-book-js.mjs`), `tmux`, Claude Code (log in once through the
  ssh session). GitHub access is a fine-grained PAT scoped to this one
  repo, Contents read/write, nothing else, one-year expiry, held by the
  sprite user's git credential store (Matt's decision, 2026-09-02). The
  rule for the agent does not change: Claude Code on the sprite never
  pushes unless asked; the sprite's `CLAUDE.md` says so.
- The sprite's `CLAUDE.md` also records that it *is* the server host: the
  live server on 8080 holds Matt's real learner state, test servers use
  drive mode on another port, and deploy means `make deploy` (build, swap
  the binary with the dated rollback name in use today, restart the
  service). The served instance stays a deploy target rather than the
  checkout (decision 1).
- Exit: `go test ./...`, the corpus lint, and the `book.js` test pass on
  the sprite; a deploy from the sprite serves the iPad.

**Phase C: the shell in the app.** Built 2026-09-02, verified in the
Simulator against a user-mode sshd behind the real gate on the Mac: the app
enrols its Ed25519 key through `POST /agent/pubkey`, opens the tunnel,
signs in with that key, and a typed command echoes back in the terminal
(`scripts/sim-verify.sh` step 05f, when `CHIRON_GATE` is set). Files:
`DeviceKey.swift`, `Tunnel.swift`, `ShellSession.swift`, `ShellView.swift`;
server `httpapi/keys.go`. Packages: SwiftTerm 1.20 (needs Xcode's Metal
toolchain and `-skipPackagePluginValidation` on the command line) and
Citadel 0.12. Untested until the sprite is bootstrapped: the real sshd,
tmux attach, and the Magic Keyboard.
- Key enrolment: on saving a server with a shared key, the app generates
  an Ed25519 keypair (CryptoKit `Curve25519.Signing`; the OpenSSH public
  encoding is `ssh-ed25519` plus the 32 raw bytes, base64) in the Keychain
  and `POST /agent/pubkey` appends it to `authorized_keys`. Possessing the
  shared key is what authorizes enrolling a device key. Keys are listed and
  revocable from the settings sheet.
- SSH client: a pure Swift SSH library (Citadel, on SwiftNIO, is the
  current candidate). Libraries connect to host:port, so the app runs a
  loopback `NWListener` and bridges each accepted connection to the
  `/ssh` WebSocket via `URLSessionWebSocketTask`. Terminal: SwiftTerm, with
  the Magic Keyboard's Ctrl, Esc, Tab and arrows passed through. A "Shell"
  icon in the top chrome opens it as a sheet or a split beside the reader.
  `tmux` on the sprite so a dropped connection resumes where it was.
- Fallback if the library fights us: a PTY-over-WebSocket route beside
  `/ssh`, with the enrolled key used for a signed challenge. Same
  enrolment, same terminal view; only the transport differs.
- Exit: from the iPad, open the shell, `claude` is running in tmux, and a
  command there changes the book the reader is holding (Phase D's verbs).

**Phase D: the agent reaches the app.** Built 2026-09-02, verified in the
Simulator: `chiron-app` on the Mac went through the gate to the book server
and the app ran `state`, `shelf`, `open`, and `screenshot` (a PNG of the page
with the purple "driven by the agent" badge). Files: `server-go/agent`
(the hub), `httpapi/agent.go` (`GET /agent/app`, `POST /agent/cmd`,
`GET /agent/status`), `cmd/chiron-app`, `devconfig` (shared with
chiron-dev); app `AppCommands.swift` (the verbs, shared with the debug
harness), `AgentLink.swift`, the Agent section in server settings. The
first screenshot after `open` can be blank while the page loads; take it a
moment later.
- The iPad has no inbound path, so the app connects out: `POST
  /agent/connect` (bearer key) registers the app instance; a WebSocket at
  `/agent/app` carries harness commands from the sprite to the app and
  results back. The existing harness verbs become the command set, plus
  `screenshot`.
- App: an "Agent" toggle in server settings, off by default, with a visible
  badge while connected, so the reader always knows when the app is being
  driven.
- Sprite: `chiron-app` CLI (`cmd/chiron-app`) with the verbs
  `scripts/sim-verify.sh` uses today, so the verify walk can run against
  the real iPad. On the sprite its config points at the book server
  directly: `url = http://127.0.0.1:8081`.
- Exit: from a Claude Code session on the sprite, walk the iPad through
  placement, series, results and a marked passage, screenshots landing on
  the sprite.

**Phase E: a Mac the sprite can build on.** Designed 2026-09-19. An
iPad app needs Xcode and macOS to build and sign; nothing on the sprite
can produce a `.app`. The runner is Matt's idle MacBook (macOS 27, Xcode
27), lid closed, reachable from the sprite over Tailscale. The sprite
starts the conversation, so nothing holds the sprite awake between
builds.

- **Network.** Tailscale on both ends, one personal tailnet. The MacBook
  runs the Tailscale app. The sprite runs `tailscaled` as a `sprite-env`
  service (the sprite has `/dev/net/tun`, so kernel mode, no userspace
  proxy), joined once with a tagged, pre-authorised auth key from
  1Password (`op read` at bootstrap, never on disk; the node key it
  leaves in `/var/lib/tailscale` is the sprite's own identity and stays).
  The tailnet ACL allows exactly one flow: `tag:chiron-sprite` to the
  MacBook on port 22. Nothing else on the tailnet is reachable from the
  sprite, and the sprite accepts nothing inbound. The sprite is the only
  node that ever connects; `tailscaled` idles quietly and the sprite's
  hibernation is unaffected by a DERP keepalive (to be measured at
  bootstrap; if it is not, `tailscaled` is started for the build and
  stopped after).
- **The runner.** On the MacBook, Remote Login (sshd) on, sleep off with
  the lid closed (`pmset -c disablesleep 1` on power, plus `caffeinate`
  under launchd), automatic login of Matt's user so the login keychain
  (where the signing certificate lives) is unlocked after a restart;
  FileVault therefore off on this machine, or a reboot waits for a hand.
  Xcode 27 with the Metal toolchain, `xcodegen`, the Simulator runtime,
  and the repo at `~/src/chiron` with the sprite as its only remote.
  Signing without a person: an App Store Connect API key
  (`xcodebuild -authenticationKeyPath ... -allowProvisioningUpdates`)
  rather than an Apple ID session that expires; the key file lives in
  `~/.private_keys` on the MacBook only.
- **The sprite's way in.** A dedicated Ed25519 key on the sprite
  (`~/.ssh/macbook_ed25519`), installed in the MacBook's
  `authorized_keys` with a forced command, `~/bin/chiron-runner`, that
  accepts three verbs and nothing else: `git-receive-pack` into the
  checkout (`receive.denyCurrentBranch=updateInstead`), `build <ref>`,
  and `fetch <build-id>` which streams the artefact back. A shell on the
  sprite therefore gets a build server, not a Mac. `ssh macbook` from the
  sprite is a `~/.ssh/config` stanza over the Tailscale address. (Since
  H1, 2026-11-25, the runner and the build script live in
  `~/dev/mjbraun/apple-build` as `apple-build-runner` and `apple-build`,
  and every verb names a project: `build chiron main`.)
- **A build.** `scripts/mac-build.sh` on the MacBook, run by the
  runner's `build` verb: `xcodegen`, the unit suite in the Simulator
  (`sim-run.sh fast`; the UI walk is opt-in, it is minutes), then
  `xcodebuild archive` and `-exportArchive` with method `development`
  (the team's development profile carries the registered devices) to an
  IPA, plus the Catalyst app as a zip. Output under
  `~/builds/<build-id>/` with `manifest.plist`, `Chiron.ipa`,
  `Chiron-mac.zip`, `build.json` (commit, version, timestamp, test
  counts) and the log. From the sprite, `make app-build` is: push
  `main` to the MacBook, run `build`, fetch the artefacts into
  `/home/sprite/chiron/builds/<build-id>/`. A build is `CFBundleVersion`
  = the commit count on main, `CFBundleShortVersionString` = the date,
  so every build is ordered and named.
- Exit: `make app-build` on a cold sprite produces an IPA on the sprite
  from the current `main`, with the unit suite green in the MacBook's
  Simulator, in under ten minutes.

**Phase F: builds reach the devices.**
- **Serving.** The gate serves `/builds/<token>/manifest.plist` and
  `/builds/<token>/Chiron.ipa` without the bearer header, because iOS
  fetches an OTA install with its own downloader and cannot send one.
  The token is 32 random bytes per build, the directory is unlisted, and
  the IPA holds no secret (the server key lives in the Keychain, never
  in the bundle). `GET /builds/latest` (bearer) returns the build's
  version, commit, summary and the manifest URL. (Since H2 every build
  path carries the project: `/builds/chiron/latest`.)
- **Installing.** The app polls `/builds/latest` when it comes to the
  front and shows "Chiron 2026-09-19 (312) is ready" with **Install**;
  the tap opens
  `itms-services://?action=download-manifest&url=<manifest URL>` and iOS
  installs over the running app, keeping its data. The Mac app offers
  the zip the same way and relaunches from it. The Simulator build and
  the harness keep working exactly as now.
- Exit: a build made on the MacBook, fetched to the sprite, installs on
  the iPad and the iPhone from a tap, with nothing plugged in.

**Phase G: the request button.**
- **In the app.** "Request a change" on the shelf and in the reader: a
  text (dictation works), optionally the current screenshot and the
  harness state, `POST /dev/requests` (`/dev/chiron/requests` since H2). A **Requests** list shows each
  request's state: queued, working (with the agent's last line), testing,
  building, ready (with Install), failed (with the reason), and the
  agent's summary of what it changed.
- **On the sprite.** `chiron-dev-agent`, a `sprite-env` service, takes
  requests one at a time. For each: a worktree off `main`, Claude Code
  (`claude -p --model <the newest Fable>`, found through the Models API;
  `llm.Latest`) with the request, the app's
  state and screenshot, and a brief that names the rules (TDD,
  `LESSONS.md`, Simulator before devices, no push to GitHub); `make
  test`; on green, fast-forward `main`, `make deploy` if the server
  changed, `make app-build`; the request becomes ready. The tap on the
  button is the permission for that deploy: the plan says so, and the
  agent's `CLAUDE.md` on the sprite says so. On red, the request fails
  with the agent's report and the worktree is kept for a person. One
  request at a time, because the box serves the book.
- **Merging back.** `main` on the sprite advances; GitHub does not,
  until Matt pushes with the YubiKey as today. The MacBook's checkout
  and the sprite's `main` are always the same commit after a build.
- Exit: a request typed on the iPad becomes a commit on the sprite, a
  green suite, a build, and an Install button on the same iPad, with no
  Mac opened.

**Phase H: a second app on the same loop.** Planned 2026-11-25. Stylish
(`~/dev/mjbraun/stylish`: a SwiftUI app for macOS, iOS and iPadOS with a
share extension, CloudKit, no server, an xcodegen project that takes its
team from `STYLISH_TEAM_ID`, `test.sh` and `build.sh`) is to get the
request button too. Matt's decision: no sprite of its own; this sprite
takes its requests and truman builds it, so the front door, the agent
and the runner each learn a project. Everything in phases E to G is
hard-wired to one project by convention: one queue at
`<served>/state/requests`, one builds tree, one forced command that
accepts a push into `~/src/chiron` only, `make test`, `make deploy` and
`make app-build` by name, `ipad-app/` and `server-go/` as the paths
that mean "app" and "server", `Chiron.ipa` and `dev.mjbraun.chiron` in
the build script and the server's allow-list, a brief that opens with
"this change to Chiron". The seams are clean, and the pieces move in
four steps, each leaving Chiron working.
- **H1, what truman runs moves out.** `chiron-runner`, `mac-build.sh`,
  `mac-runner-bootstrap.sh`, `mac-awake` and their tests leave this
  repo for `~/dev/mjbraun/apple-build`, a repo of its own that truman
  is bootstrapped from, and take a project argument. The forced command
  keeps its three verbs with the project in front: a push lands only in
  `~/src/<project>` for a project it knows, `build <project> <ref>`
  runs the shared build script in that checkout, `fetch <project> <id>
  <file>` reads `~/builds/<project>/<id>/`. One sprite key, since both
  agents run as the one sprite user and a second key would wall off
  nothing. The build script reads `~/.config/apple-build/<project>`:
  the project directory and `.xcodeproj`, the scheme, the test command
  (Chiron's `scripts/sim-run.sh fast ChironTests`, Stylish's
  `./test.sh`), the bundle id and title for the manifest, and whether
  the Mac product is a Catalyst build (Chiron) or a native one
  (Stylish). `team_id` (`AMAA7MY8XC`, Akartis Consulting), `builds_url`
  and the `asc_` key lines are shared and live in
  `~/.config/apple-build/config`; the team id reaches each project's
  `project.yml` through the variable that file names. A build's
  `build.json` gains `project`. Chiron's `Makefile` keeps `app-build`
  but says `ssh macbook build chiron main`.
- **H2, the sprite takes a project.** Built 2026-11-25, with H3, as
  `devagent.Project` read from the same `config.yaml` by server and
  agent; the request store and builds tree became
  `state/requests/<project>` and `builds/<project>` rather than a
  directory per project at the top, so the roots the config already
  names stayed. `config.yaml` gains `projects:`,
  one entry each: the checkout (`/home/sprite/src/<project>`), the
  worktree root, the test command on the sprite (Chiron's `make test`;
  none for Stylish, whose every test needs a Mac), the server deploy
  command and the paths that call for it (none for Stylish), the paths
  that mean the app, and the brief's own lines: the project's name,
  the files to read first, what to run for a quick check. The request
  store and the builds tree become `<served>/<project>/requests` and
  `<served>/<project>/builds`, and the routes carry the project:
  `POST /dev/{project}/requests`, `GET /builds/{project}/latest`, `GET
  /builds/{project}/{token}/{file}` with the file names from that
  project's manifest, open without the bearer as today. The Chiron app
  moves to the new paths in the same change; nothing answers at the old
  ones. One `chiron-dev-agent` service serves every project, one
  request at a time across all of them, oldest first, since the box
  still serves the book; its awake task is named
  `request-<project>-<id>`, its branches `req/<project>/<id>` are in
  that project's repo. The brief loses every Chiron noun to the config.
- **H3, the Mac verifies before the merge.** Built 2026-11-25 (the
  agent pushes the branch, runs the runner's `build`, reads
  `build.json` back, and fetches the files itself; `make app-build` is
  for a hand build). Before: a request was merged
  on the sprite's green and the app is built after, so a Swift change
  the agent could not compile (the sprite has no Xcode) reaches `main`
  broken, as the comment tool did on 2026-11-19. For Stylish, all Swift,
  that would be every request. So the agent pushes `req/<project>/<id>`
  to truman and asks `build <project> <ref>` before it fast-forwards;
  red comes back into the worktree as a second turn of Claude Code with
  the failing lines, once; red again is `failed` with the worktree kept.
  Only after truman's green does `main` move, the server deploy (if
  any) run, and the build that was already made get fetched. One more
  round trip to the Mac per request, and `merged` with `pending:
  app-build` stops existing for app changes; it stays for a deploy that
  fails after the merge.
- **H4, the client is a package, and Stylish joins.** Chiron's side built
  2026-11-25: `apple-build/DevRequests` (`RequestsStore`, `SpriteService`,
  the card, the wrench, the banner; seven tests of its own), Chiron
  depending on it by path with `Library.changes` as the store and only
  its wiring left (the harness state and screenshot as the
  `RequestContext`, `Sync` conforming to `RequestsService`). Stylish's
  side waits on its own session: the package's README is the recipe.
  The request client
  (`Sync`'s four calls, `ChangeRequest` and `AppBuild`, the offline
  queue, the poller with its notifications, the build check against
  `CFBundleVersion`, `RequestsCard`, `BuildBanner`, the install URL) is
  Chiron's today, spread over `Library.swift`, `Sync.swift`,
  `Models.swift`, `RequestsCard.swift` and `App.swift`. It becomes a
  Swift package `DevRequests` in the `apple-build` repo, taking a base
  URL, a bearer key, a project name, and closures for the state and the
  screenshot an app wants to send (Chiron passes its harness's; Stylish
  passes a screenshot alone). It brings a settings view for the server
  URL and key, stored in the keychain, for an app that has no server
  settings of its own. Chiron depends on it by path and loses the
  copied code; Stylish adds the dependency, the wrench button, and a
  `projects:` entry on the sprite, and gets a checkout at
  `/home/sprite/src/stylish` and on truman at `~/src/stylish`. Stylish's
  CloudKit container and its two App IDs have to exist on the team
  before truman can sign it: one run from Xcode on this Mac, as the
  iPad's registration needed on 2026-11-25.
- **The skill.** None of this is visible to a Claude Code session in
  another repo: auto-memory is keyed to the project directory. A
  user-level skill, `~/.claude/skills/apple-build/SKILL.md`, carries
  what any session building one of Matt's apps has to know and nothing
  secret: the team and the Apple ID signed into Xcode, the devices and
  their UDIDs, that only an Xcode GUI run registers a device or a
  CloudKit container, the `xcodebuild -allowProvisioningUpdates` and
  `devicectl` recipe with its USB gotchas, truman's name, its
  Tailscale-only reach and the `macbook` alias, the runner's verbs, the
  config files, and the habits (Simulator before a device, Debug
  builds, never a free team). A line in `~/.claude/CLAUDE.md` points at
  it the way one points at `sprites.md`. Written first, since every
  fact in it is in hand.
- **Order.** The skill, then H1 (truman's side changes under Chiron
  alone, verified by `make app-build` still working), then H2 and H3
  together (one change to the agent and the routes, the Chiron app
  moving with them), then H4. Stylish's own session is not touched until
  H4; what it needs by then is in the skill.
- Exit: a request typed in Stylish on the iPad becomes a commit in
  Stylish's repo on the sprite, a green `test.sh` on truman, a signed
  build, and an Install button in Stylish, with Chiron's loop unchanged
  for Chiron's reader.

**Phase I: the apps in Claude, through one MCP server.** Planned
2026-11-25. Matt wants to be in the Claude app on the phone, the iPad or
the Mac and have Claude look things up in Chiron, and in Stylish, and in
whatever comes next. The Claude apps reach tools one way: an MCP
connector, a remote MCP server over HTTPS added once under claude.ai's
Settings, Connectors, after which every Claude app on the account has
it. So this sprite grows one such server for all of Matt's apps, behind
the gate it already has, with an app's tools as a pack it registers
rather than a server of its own. Two things make it a phase rather than
an afternoon: a custom connector takes either no auth or OAuth 2.1 with
dynamic client registration, never a static bearer, and Matt's data is
nobody else's, so the sprite has to be an authorization server too; and
Stylish keeps its records in CloudKit, which the sprite cannot read, so
each app has to bring its data within reach of its pack.
- **I1, the probe.** Not built: I2 came first, so the probe would
  teach nothing it does not. Claude Desktop on the Mac also runs local MCP
  servers over stdio from its config file. `chiron-mcp`, a Go binary in
  this repo wrapping the `chiron` CLI's client (shelf, read, comments,
  the captures, `page`), gets Chiron into Claude on the Mac in a day with
  no auth, running as Matt with the CLI's token. It reaches no phone and
  is thrown away once I2 exists; its point is to learn which tools Matt
  reaches for before the remote server is designed around them.
- **I2, the server.** Built 2026-11-25 as planned, with these facts
  (and, from 2026-11-26, one line in its log per call, and a ten-minute
  hold on the sprite renewed by each call, since a paused sprite answers
  Claude's handshake too late):
  the package is `server-go/personal` (`mcp` is the SDK's name), on the
  official Go SDK's streamable HTTP transport, stateless; the gate's
  `-mcp` flag defaults to 8083, so `make deploy-gate` is all it needs;
  `make deploy-mcp` makes the service, taking the key from the book
  server's definition and the issuer from `sprite-env info`. The
  authorize page carries no script: it shows the code and refreshes
  itself every three seconds at `/oauth/authorize/{id}` until the
  answer comes, then redirects. The device sees and answers codes at
  `/oauth/approvals` with the gate's key, and lists and revokes grants
  at `/oauth/grants`; both are what the approval card in the
  `DevRequests` package speaks. A session's tools are the packs' tools
  as far as its scopes reach, so Claude never lists what it may not
  call; `request_change` is a pack of its own over every project in
  `projects:`, with `<project>:write` as its scope, so a token can file
  Stylish requests without reading Chiron. An authorization code tried
  with the wrong verifier is burnt. `search` waits for an index worth
  the name: Claude gets the same from `chiron_shelf` and `chiron_read`.
  The plan as written: `personal-mcp`, a `sprite-env` service on
  127.0.0.1:8083 in this repo (`server-go/cmd/personal-mcp`, package
  `mcp`), speaking MCP's streamable HTTP transport at `/mcp`; the gate
  routes `/mcp`, `/.well-known/oauth-authorization-server` and
  `/oauth/*` to it and everything else to the book server as now. It is
  its own authorization server for one user: discovery, dynamic client
  registration (Claude registers itself), `/oauth/authorize` with PKCE,
  which shows a short code that Matt approves on a device already linked
  to Chiron (a card in the app, the way a new device is adopted from a
  QR code), `/oauth/token` issuing bearer tokens kept under
  `state/mcp/`, with refresh and revocation. Tokens carry scopes per
  app and per power: `chiron:read`, `chiron:write` (captures, a change
  request), `stylish:read`. Tool packs are registered by config, each
  with its backend: Chiron's pack calls the book server on 8081 with the
  server's own token, so nothing in the book server changes for it. Its
  tools: `shelf`, `search` across primers and readings, `read` a primer
  or a unit, `comments` on a document, `capture` at the three scales, and
  `request_change(project, text)` into `/dev/{project}/requests`, so a
  conversation in Claude can end with a request on the sprite. The
  server knows its projects from the same `projects:` the agent reads.
- **I3, Stylish's pack, and the shape for the next app.** Stylish has no
  server; its store is CloudKit, per member. Its pack reads a snapshot
  the app posts to the sprite: Stylish's existing export (the records,
  items, looks, buy plan, as JSON) sent to `PUT /apps/stylish/snapshot`
  behind the device key whenever its store changes, kept under
  `state/apps/stylish/`, which is also a backup Matt did not have. Tools:
  `lookup` a member's sizes for a brand or garment, `items` and `looks`
  by filter, `buy_plan`. Any later app joins the same way: a pack in
  this repo, and either a server on the sprite or a snapshot route; the
  pack's tools are its API to Claude. The `DevRequests` package from H4
  is where the snapshot sender lives, since it is already the one piece
  every app carries that talks to the sprite.
- **I4, the connector.** Done 2026-11-26. Added once at claude.ai,
  Settings, Connectors, "Add custom connector", with the gate's `/mcp`
  URL; Claude registered itself (redirect URI
  `https://claude.ai/api/mcp/auth_callback`), Matt approved the code in
  Chiron on the iPhone with all three scopes, and Claude's first tool
  calls followed within seconds. The waiting page's 3-second refresh
  carried the approval to the browser without script. One snag, not
  ours: the sprite's public proxy sometimes drops the request after the
  SDK's unauthenticated 401 on `/mcp` (LESSONS.md, 2026-11-26), which is
  the one call the connector check makes; adding the connector again when
  the proxy is behaving gets past it, and a connector holding a token
  never sees that 401 again. There was no stdio probe to retire.
- **Security.** The gate's bearer key stays the wall for everything the
  apps do; the MCP tokens are a second kind of credential, scoped,
  revocable from the Chiron app's server settings, never the server
  token itself. The authorize step approves on a linked device, so a
  stranger with the URL gets a code they cannot approve. Claude's own
  servers hold the tokens; that is the trust the connector asks for, and
  the scopes bound what it buys: read by default, write only where Matt
  grants it.
- **Order.** I1 now if Matt wants the probe, independent of everything
  else; I2 after H4, since the approval card and the snapshot sender
  both live in the shared package; I3 with Stylish's first snapshot; I4
  last.
- Exit: a question asked of Claude on the phone is answered from Chiron's
  shelf or Stylish's records, and "ask Chiron to change ..." in Claude
  becomes a request on the sprite, with nothing new installed on any
  device.

**Phase J: each device is let in on its own.** Built 2026-11-28, not
yet deployed. Until now one shared key (`CHIRON_AUTH_TOKEN`) was the
whole of who is let in: every device of both apps held it, a setup QR
carried it, and it opened everything, the tunnel and ssh key enrolment
included. Stylish is a household's app, and a member who is not Matt
was one QR code away from a shell on this sprite. Now:

```mermaid
flowchart LR
  O["Owner's device"] -- "POST /auth/invites" --> S["Sprite"]
  S -- "code, good once, 15 min" --> O
  O -- "QR or link: url + invite" --> N["New device"]
  N -- "POST /auth/enrol (the code)" --> S
  S -- "the device's own token" --> N
```

- **The root key** is `CHIRON_AUTH_TOKEN` still, and stays on the
  sprite and with the tools run from a shell (`chiron`, `chiron-dev`,
  `chiron-app`, the MCP server's calls to the book), read from
  1Password or the service environment. No app keeps it and no link
  carries it.
- **A device's token** (`dev_` and 32 random bytes) is issued for one
  user with scopes, kept in the device's this-device-only keychain,
  and sent as the bearer where the key was. The sprite keeps its
  SHA-256 only, in `state/auth/devices.json` (0600), which the book
  server writes and the gate and the MCP server read at each request
  (`server-go/auth`: `Store`, `Guard`, `Principal`).
- **Scopes.** `owner` reaches everything the root key does.
  `<project>:request` reaches that project's change requests (file,
  list, read, answer) and its latest build, and nothing else: not the
  book, not `/ssh`, not `/agent/*`, not the approvals or the grants,
  not another project. The rule is a list of what a member may reach
  (`Principal.Allows`), so a route added later is closed to members
  until it is named there. Both the gate and the book server apply it.
- **A member's requests are their own.** A request records the user
  and device that filed it; a member lists, reads and answers only
  their user's, an owner all. Matt's decision: a member's request goes
  to the agent directly, as his own do, with no approval step. That is
  the one power a member holds worth naming: the words of a request
  are a prompt to an agent with the standing of a shell on this box.
- **Invites.** `POST /auth/invites` (an owner) gives a code good once
  and for 15 minutes; `POST /auth/enrol` (open: the code is the
  credential) trades it for a token. The setup QR and link are
  `<app>://server?url=&invite=`. `chiron invite [-user U] [-member
  PROJECT] [-url PUBLIC]` makes one from a shell with the root key,
  which is how the first device, or the next after every device is
  lost, gets in.
- **Devices already set up** hold the root key. On coming to the front
  an app that holds something that is not a device token trades it
  (`POST /auth/devices`, root key only) for an owner's token and keeps
  only that (Matt's decision: no re-enrolment by hand). The root key
  works until it is rotated, so the migration ends with a rotation:
  once every device shows under "Devices let in",
  `scripts/sprite-set-auth.sh` with a new key, then `make deploy-gate`
  and `make deploy-mcp`, and the new key into 1Password for the CLIs.
- **Seeing and revoking.** `GET /auth/devices`, `DELETE
  /auth/devices/{id}` (an owner), `chiron devices`, `chiron revoke`,
  and "Devices let in" in both apps' settings (`DevicesSection` in the
  `DevRequests` package). `DELETE /auth/me` is a device giving its own
  token up, when the sprite is taken off it.
- **In the apps.** `SpriteAccess` and `SetupLink` in the `DevRequests`
  package are the one client both apps use. Stylish has no key field:
  a device is set up from a code, and an owner's device asks whose
  device the code is for (the owner's, or a named member's). Chiron
  keeps a "Server key" field for the first device and for a dev
  server; what is typed there is traded at once.
- **Deploy**, in this order, from tmux on the sprite: `make deploy`
  (the book server issues and checks tokens), `make deploy-gate` (the
  gate reads `state/auth` by its `-auth` default), `make deploy-mcp`
  (now passes `-auth`). Until the gate is deployed a device token is
  refused at the door, so the apps go out after all three.
- **Not done.** A token is a bearer secret: a stolen one works until
  revoked. Signing each request with a Secure Enclave key would close
  that; it was weighed and left (every client, both share extensions,
  the tunnel and the Go tools would carry signing code). Devices do
  not record when they were last seen.

**Security, phases E to J.** The sprite gains two secrets: its Tailscale
node identity and the MacBook key, and the MacBook key opens only the
runner's three verbs, each on a project the runner knows. The tailnet ACL is the second wall. A compromise of
the sprite through port 8080 (the bearer key) yields: the book, the
repo, the Anthropic token, the PAT, and now the ability to build the
app and offer it to the devices. The last is the new exposure: an
installed build runs on Matt's devices, so `/builds/latest` is bearer
gated, the app shows the commit it is about to install, and the runner
signs only what it built from the checkout it holds. Phase I adds the
MCP tokens, scoped and revocable, approved on a linked device. The request
endpoint is bearer gated like everything else; the agent runs with the
same standing as the Claude Code session Matt already runs on the box.

## 4. Security notes

- The root key, and an owner's device token, gate the book, the tunnel,
  key enrolment and the agent channel (phase J). Keep the root key long,
  keep it off the devices, rotate it when the sprite is exposed to
  anything new; a device's token is taken back alone. The tunnel alone is not a shell: `sshd` still
  demands a key. The gate checks it in front of the book by the book's own
  rule (`auth.Open` names what is served without it: `/ping` and an
  installer's files at a build's token), so a book server that lost its
  key is still closed at the gate; the MCP routes pass through to their
  own OAuth check. The key travels only in the `Authorization` header: a
  `?token=` in the URL is refused, since it would land in every proxy's
  log on the way (the retired Paper Pro client under `rmpp/` was the one
  client that needed it).
- The sprite holds two secrets after Phase B: the Anthropic OAuth token and
  the repo-scoped PAT. A full shell on the box can read both; the PAT is
  the smaller of the two.
- The app must show when it is being driven.
- The shell path is only as safe as the iPad's Keychain; a device passcode
  is assumed.

## 5. Decisions

Settled by Matt on 2026-09-02:
- Served instance stays a deploy target; `/ssh` lives in `chiron-gate` on
  8080 with the book server behind it on 8081.
- GitHub access from the sprite: a read/write fine-grained PAT scoped to
  this repo.
- Shell transport: real SSH tunnelled over the book port; `chiron-dev` on
  the Mac, an in-app client on the iPad, one mechanism for both.

Settled by Matt on 2026-09-19: builds happen on the idle MacBook over
Tailscale, reached only by the sprite (phases E to G); the tailnet is
Matt's personal one; signing is headless with an App Store Connect API
key; FileVault stays on, so a restart of the MacBook waits for a hand at
the lid (rare, accepted); `tailscaled` on the sprite freezes and thaws
with hibernation and reconnects on wake, and the sprite's ssh to the
MacBook retries its connect for a short while to cover that.

Still open:
1. Bootstrap timing: `scripts/sprite-bootstrap-ssh.sh` from the Mac with
   the sprite CLI on the personal account. It builds and pushes the gate
   and the current server (which brings `/ask` along), installs sshd and
   the Mac keys, and recreates the three services. Matt runs it; everything
   after goes through `ssh chiron`.

## 6. After this plan

Capture: primers from anything on the iPad (share extension, App Intent,
`kind` on subjects). Design and status in `IPAD-PLAN.md` section 12; built
2026-09-03, device checks pending.
