#if targetEnvironment(macCatalyst)
import Darwin
import Foundation

/// fly-search, run on the Mac: the tool and its credentials live here and
/// nowhere else Chiron runs. Searches Slack, Slab and Discourse, the
/// sources fly-search treats as internal and trusted-ish. Slack runs with
/// the local broker, on the writer's own token from 1Password.
final class FlySearchTool: ResearchTool {
    /// The command fly-search is run with; fly-search's own arguments
    /// follow it.
    let command: [String]

    init(command: [String]) { self.command = command }

    /// The user's own home, from the user database: the Mac's, not a
    /// container's.
    static var home: String {
        guard let pw = getpwuid(getuid()), let dir = pw.pointee.pw_dir else { return NSHomeDirectory() }
        return String(cString: dir)
    }

    /// The checkout's own fly-search, in its environment (defaults to
    /// ~/dev/superfly/fly-search). Run directly, not through `uv run`:
    /// uv re-checks the environment over the network first, and under a
    /// test runner that wait never ended. uv is the fallback for a
    /// checkout never synced.
    static func standard(defaults: UserDefaults = .standard) -> FlySearchTool? {
        let project = defaults.string(forKey: "flySearchProject") ?? "\(home)/dev/superfly/fly-search"
        let fm = FileManager.default
        let installed = "\(project)/.venv/bin/fly-search"
        if fm.isExecutableFile(atPath: installed) { return FlySearchTool(command: [installed]) }
        let uv = ["/opt/homebrew/bin/uv", "\(home)/.local/bin/uv", "/usr/local/bin/uv"].first { fm.isExecutableFile(atPath: $0) }
        guard let uv, fm.fileExists(atPath: "\(project)/pyproject.toml") else { return nil }
        return FlySearchTool(command: [uv, "run", "--quiet", "--project", project, "fly-search"])
    }

    func search(_ source: String, _ query: String) async throws -> [ResearchHit] {
        let args: [String]
        switch source {
        case "slack": args = ["slack", "search", query, "--limit", "10"]
        case "slab": args = ["slab", "search", query]
        case "discourse": args = ["discourse", "search", query]
        default: throw ResearchError.tool("fly-search does not search \(source) here")
        }
        let out = try await run(args, slack: source == "slack")
        return try FlySearchOutput.hits(source: source, out)
    }

    func fetch(_ hit: ResearchHit) async throws -> String {
        let args: [String]
        switch hit.source {
        case "slack": args = ["slack", "thread", hit.ref, "--limit", "200"]
        case "slab": args = ["slab", "export", hit.ref]
        case "discourse": args = ["discourse", "export", hit.ref]
        default: throw ResearchError.tool("fly-search does not fetch from \(hit.source) here")
        }
        let out = try await run(args, slack: hit.source == "slack")
        return try FlySearchOutput.document(hit, out)
    }

    private func run(_ args: [String], slack: Bool) async throws -> Data {
        // Only what fly-search needs. The app's own environment can carry
        // loader settings (under a test runner, Xcode's library
        // injection) that hang a child that inherits them. An app started
        // from the Dock has a bare PATH; uv, python and op (1Password,
        // for fly-search's credentials) live in these.
        let inherited = ProcessInfo.processInfo.environment
        let home = FlySearchTool.home
        var env: [String: String] = [
            "HOME": home,
            "PATH": "/opt/homebrew/bin:/usr/local/bin:\(home)/.local/bin:/usr/bin:/bin:/usr/sbin:/sbin",
            "LANG": "en_US.UTF-8",
        ]
        for key in ["USER", "LOGNAME", "TMPDIR"] { env[key] = inherited[key] }
        if slack { env["FLY_SEARCH_BROKER"] = "local" }
        let argv = command + args
        return try await withCheckedThrowingContinuation { cont in
            DispatchQueue.global(qos: .userInitiated).async {
                do { cont.resume(returning: try Self.spawn(argv, env: env)) } catch { cont.resume(throwing: error) }
            }
        }
    }

    /// Run argv to the end and return what it printed. A run that fails
    /// throws the end of what it said on stderr.
    static func spawn(_ argv: [String], env: [String: String]) throws -> Data {
        var out: [Int32] = [0, 0], err: [Int32] = [0, 0]
        guard pipe(&out) == 0, pipe(&err) == 0 else { throw ResearchError.tool("no pipe for fly-search") }
        var actions: posix_spawn_file_actions_t?
        posix_spawn_file_actions_init(&actions)
        defer { posix_spawn_file_actions_destroy(&actions) }
        posix_spawn_file_actions_adddup2(&actions, out[1], 1)
        posix_spawn_file_actions_adddup2(&actions, err[1], 2)
        posix_spawn_file_actions_addclose(&actions, out[0])
        posix_spawn_file_actions_addclose(&actions, err[0])
        posix_spawn_file_actions_addopen(&actions, 0, "/dev/null", O_RDONLY, 0)

        let cArgs = argv.map { strdup($0) } + [nil]
        let cEnv = env.map { strdup("\($0.key)=\($0.value)") } + [nil]
        defer {
            cArgs.forEach { free($0) }
            cEnv.forEach { free($0) }
        }
        var pid: pid_t = 0
        let rc = posix_spawn(&pid, argv[0], &actions, nil, cArgs, cEnv)
        close(out[1])
        close(err[1])
        guard rc == 0 else {
            close(out[0]); close(err[0])
            throw ResearchError.tool("fly-search could not be started (\(String(cString: strerror(rc))))")
        }
        // Read stderr beside stdout, or a chatty run fills one pipe and
        // waits on it forever.
        var errData = Data()
        let errDone = DispatchSemaphore(value: 0)
        DispatchQueue.global().async {
            errData = FileHandle(fileDescriptor: err[0], closeOnDealloc: true).readDataToEndOfFile()
            errDone.signal()
        }
        let outData = FileHandle(fileDescriptor: out[0], closeOnDealloc: true).readDataToEndOfFile()
        errDone.wait()
        var status: Int32 = 0
        waitpid(pid, &status, 0)
        let exited = (status & 0x7f) == 0
        let code = (status >> 8) & 0xff
        if !exited || code != 0 {
            let tail = String(decoding: errData.suffix(600), as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
            throw ResearchError.tool(tail.isEmpty ? "fly-search failed (exit \(code))" : tail)
        }
        return outData
    }
}
#endif
