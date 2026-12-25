import Foundation
import Testing

@testable import WhoToAskKit

// OfflineTests check what the app does when the Mac has no network, one site cannot be reached, or
// a site has trouble of its own: being offline is recorded as no source's failure, and only a
// source that stays that way for a day is marked as something to fix.
@MainActor
struct OfflineTests {
    // TestNetwork is a network path the test switches.
    final class TestNetwork: NetworkPath {
        // up is what online answers.
        var up = true
        // onReturn hears the network come back.
        var onReturn: (@MainActor () -> Void)?

        // online returns up.
        func online() async -> Bool { up }
    }

    // Site is a Jira site on this Mac that can be stopped and started again at one address. It
    // answers the token "good" with one issue and refuses any other. It knows no project named NOPE.
    final class Site: @unchecked Sendable {
        // port is where it listens.
        private var port: UInt16 = 0
        // socket is the listening socket, negative while stopped.
        private var socket: Int32 = -1
        // code is the HTTP status it answers everything with, nil to answer as usual.
        var code: Int?
        // held keeps every answer waiting until it is false again.
        var held = false
        // asked counts the requests that came.
        private(set) var asked = 0
        // host is its address as a message names it.
        var host: String { "127.0.0.1:\(port)" }

        // init starts the site on a free port.
        init() throws { try start() }

        // start listens at the site's port, picking one the first time.
        func start() throws {
            let fd = Darwin.socket(AF_INET, SOCK_STREAM, 0)
            var yes: Int32 = 1
            setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &yes, socklen_t(MemoryLayout<Int32>.size))
            var addr = sockaddr_in()
            addr.sin_family = sa_family_t(AF_INET)
            addr.sin_addr.s_addr = inet_addr("127.0.0.1")
            addr.sin_port = port.bigEndian
            var size = socklen_t(MemoryLayout<sockaddr_in>.size)
            let bound = withUnsafeMutablePointer(to: &addr) {
                $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                    bind(fd, $0, size) == 0 && listen(fd, 8) == 0 && getsockname(fd, $0, &size) == 0
                }
            }
            guard fd >= 0, bound else { throw POSIXError(.EADDRNOTAVAIL) }
            port = UInt16(bigEndian: addr.sin_port)
            socket = fd
            Thread.detachNewThread { [self] in
                while true {
                    let conn = accept(fd, nil, nil)
                    guard conn >= 0 else { return }
                    answer(conn)
                }
            }
        }

        // stop closes the port, so a connection to it is refused.
        func stop() {
            shutdown(socket, SHUT_RDWR)
            Darwin.close(socket)
            socket = -1
        }

        // answer reads one request from conn, answers it, and closes conn.
        private func answer(_ conn: Int32) {
            defer { Darwin.close(conn) }
            var asked = Data()
            var buffer = [UInt8](repeating: 0, count: 4096)
            while asked.range(of: Data("\r\n\r\n".utf8)) == nil {
                let n = read(conn, &buffer, buffer.count)
                guard n > 0 else { return }
                asked.append(contentsOf: buffer[..<n])
            }
            let request = String(decoding: asked, as: UTF8.self)
            self.asked += 1
            while held { usleep(5000) }
            let status = code ?? (!request.contains("Bearer good") ? 401 : request.contains("NOPE") ? 400 : 200)
            let body = status == 200 ? #"{"startAt":0,"maxResults":100,"total":1,"issues":[{"key":"A-1","fields":{"#
                + #""summary":"consumer rebalance","updated":"2026-06-20T09:30:00.000+0000","#
                + #""project":{"key":"A","name":"Apps"},"assignee":{"name":"dana","displayName":"Dana Roe","#
                + #""emailAddress":"dana@example.invalid"}}}]}"# : "{}"
            let reply = "HTTP/1.1 \(status) Status\r\nContent-Type: application/json\r\nRetry-After: 0\r\n"
                + "Content-Length: \(body.utf8.count)\r\nConnection: close\r\n\r\n\(body)"
            _ = reply.withCString { write(conn, $0, strlen($0)) }
        }
    }

    // Bench is a model whose index holds a git folder and Jira, both read at start.
    @MainActor
    final class Bench {
        // site is the Jira site.
        let site: Site
        // network is the network path the model reads.
        let network = TestNetwork()
        // secrets hold the Jira address and token.
        let secrets = MemorySecrets()
        // places hold the picked folder.
        let places = MemoryPlaces()
        // defaults hold the refresh interval.
        let defaults: UserDefaults
        // dir is the index's directory and repo the picked folder.
        let dir = tempDir("whotoask-data"), repo: URL
        // start is when both sources were read.
        let start = Date()
        // now is what the model's clock reads.
        var now = Date()
        // rest is the wait after the network comes back, which ends when the test says.
        let rest = AsyncStream<Void>.makeStream()
        // model is the model under test.
        private(set) var model: SettingsModel!

        // init indexes both sources.
        init() async throws {
            site = try Site()
            repo = try gitRepo()
            defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
            try secrets.set(SecretName.jiraURL, "http://\(site.host)")
            try secrets.set(SecretName.jiraToken, "good")
            places.urls = [.git: repo]
            let (dir, secrets, rest) = (dir, secrets, rest.stream)
            model = SettingsModel(
                dir: dir, open: { try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(secrets)) },
                secrets: secrets, places: places, defaults: defaults, clock: { [unowned self] in now },
                network: network, networkRest: { for await _ in rest { return } })
            model.scopes.jiraServer = true
            model.scopes.jiraProjects = "A"
            await model.indexAll()
            try #require(model.status?.scopes.map(\.source) == ["git", "jira"], "\(model.lines)")
            try #require(model.failedSources.isEmpty)
        }

        // jira is the recorded Jira run as the model last read it.
        var jira: IndexScope? { model.status?.scopes.first { $0.source == "jira" } }

        // at is a time after start.
        func at(_ hours: Double) -> Date { start.addingTimeInterval(hours * 3600) }

        // check runs refreshIfStale at hours after start and reports whether it refreshed.
        func check(_ hours: Double) async -> Bool {
            now = at(hours)
            let ran = await model.refreshIfStale(now: now)
            await model.loadStatus(now: now)
            return ran
        }

        // clean stops the site and removes the files.
        func clean() {
            site.stop()
            [dir, repo].forEach { try? FileManager.default.removeItem(at: $0) }
        }
    }

    // Test 0: A Mac that wakes with no network starts nothing, records nothing, and shows no mark.
    // Once the network is back and has settled it reads every source.
    @Test func wakeWithNoNetwork() async throws {
        let bench = try await Bench()
        defer { bench.clean() }
        bench.site.stop()
        bench.network.up = false
        let before = bench.jira?.attemptedAt
        #expect(await !bench.check(7))
        #expect(bench.model.failedSources.isEmpty)
        #expect(bench.jira?.attemptedAt == before && bench.jira?.error == nil)
        #expect(bench.model.lastRun?.kind == .indexed)

        try bench.site.start()
        bench.network.up = true
        bench.network.onReturn?()
        #expect(await !bench.check(7.001), "nothing starts while the network settles")
        bench.rest.continuation.yield()
        for _ in 0..<500 where bench.model.lastRun?.kind != .refreshedOnItsOwn || bench.model.busy != nil {
            try await Task.sleep(for: .milliseconds(10))
        }
        #expect(bench.model.lastRun?.read == ["git", "jira"])
        #expect(bench.model.failedSources.isEmpty)
    }

    // Test 1: With the network up and one site down, only that site is tried again, 15 minutes
    // later and then hourly. It shows no mark until a day after it last worked, and says in plain
    // words meanwhile that it could not be reached.
    @Test func oneSiteDown() async throws {
        let bench = try await Bench()
        defer { bench.clean() }
        bench.site.stop()
        #expect(await bench.check(7))
        #expect(bench.model.lastRun?.read == ["git"] && bench.model.lastRun?.failed == ["jira"])
        #expect(bench.model.failedSources.isEmpty && bench.model.refreshFailure == nil)
        #expect(bench.jira?.kind == "unreachable" && bench.jira?.host == bench.site.host)

        await bench.model.loadStatus(now: bench.at(7).addingTimeInterval(300))
        let quiet = "Couldn't reach \(bench.site.host) 5 minutes ago. WhoToAsk will try again."
        let row = try #require(bench.model.sourceAges.first { $0.source == "jira" })
        #expect(row.detail.hasSuffix(quiet), "\(row.detail)")
        #expect(!row.detail.contains("failed"))
        let page = SourcesData(try #require(bench.model.status), now: bench.at(7).addingTimeInterval(300))
        let shown = try #require(page.rows.first { $0.source == "jira" })
        #expect(shown.result == .waiting(quiet) && shown.canRetry)
        #expect(page.hosts.allSatisfy { $0.waiting })

        #expect(await !bench.check(7.2))
        #expect(await bench.check(7.26))
        #expect(bench.model.lastRun?.read == [] && bench.model.lastRun?.failed == ["jira"])
        #expect(await !bench.check(8.2))
        #expect(await bench.check(8.27))
        #expect(bench.model.lastRun?.failed == ["jira"] && bench.model.lastRun?.read == [])
        #expect(bench.jira?.misses == 3)
        #expect(bench.model.failedSources.isEmpty)

        #expect(await bench.check(23.9))
        #expect(bench.model.failedSources.isEmpty)
        #expect(await bench.check(25))
        #expect(bench.model.failedSources == ["jira"])
        let late = try #require(bench.model.sourceAges.first { $0.source == "jira" })
        #expect(late.detail.contains("Last try failed just now: couldn't reach \(bench.site.host). Check the site"))
        #expect(late.detail.hasSuffix(".") && !late.detail.hasSuffix(".."))

        try bench.site.start()
        #expect(await bench.check(26.1))
        #expect(bench.jira?.error == nil && bench.jira?.misses == nil)
        #expect(bench.model.failedSources.isEmpty)
    }

    // Test 2: A rejected token is marked at once and is not tried again early.
    @Test func rejectedToken() async throws {
        let bench = try await Bench()
        defer { bench.clean() }
        try bench.secrets.set(SecretName.jiraToken, "revoked")
        #expect(await bench.check(7))
        #expect(bench.model.failedSources == ["jira"])
        #expect(bench.jira?.kind == nil && bench.jira?.misses == nil)
        #expect(await !bench.check(7.3))
        #expect(await !bench.check(12.9))
    }

    // Test 11: A mark a rejected token put up stays while the site cannot be reached, with the full
    // sentence of the latest failure, and goes once the source works.
    @Test func markOutlivesOutage() async throws {
        let bench = try await Bench()
        defer { bench.clean() }
        try bench.secrets.set(SecretName.jiraToken, "revoked")
        #expect(await bench.check(7))
        #expect(bench.model.failedSources == ["jira"])
        try bench.secrets.set(SecretName.jiraToken, "good")
        bench.site.stop()
        #expect(await bench.check(14))
        #expect(bench.jira?.kind == "unreachable")
        #expect(bench.model.failedSources == ["jira"])
        let row = try #require(bench.model.sourceAges.first { $0.source == "jira" })
        #expect(row.detail.contains("Last try failed just now: couldn't reach \(bench.site.host). Check the site"))
        try bench.site.start()
        #expect(await bench.check(14.26))
        #expect(bench.jira?.error == nil && bench.model.failedSources.isEmpty)
    }

    // Test 3: A refresh a person asks for always tries, marks an unreachable site at once, and
    // leaves the app's own tries going.
    @Test func askedForShowsAtOnce() async throws {
        let bench = try await Bench()
        defer { bench.clean() }
        bench.site.stop()
        await bench.model.refresh()
        #expect(bench.model.failedSources == ["jira"])
        #expect(bench.model.lines.first?.hasSuffix("Couldn't read Jira.") == true)
        let line = try #require(bench.model.lines.first { $0.hasPrefix("Jira: ") })
        #expect(line == "Jira: couldn't reach \(bench.site.host). Check the site address and your connection. "
            + "If it only opens on your company's VPN, connect to that first.")
        await bench.model.indexAll()
        #expect(bench.model.lines.contains(line), "\(bench.model.lines)")
        #expect(bench.model.lines.allSatisfy { !$0.contains("http") && !$0.contains("Get") && !$0.contains("?") })
    }

    // Test 4: With no network a refresh a person asks for still reads the picked folder, and the
    // strip says the Mac is not online in place of naming the sources.
    @Test func askedForWithNoNetwork() async throws {
        let bench = try await Bench()
        defer { bench.clean() }
        bench.site.stop()
        bench.network.up = false
        for run in ["index", "refresh"] {
            if run == "index" { await bench.model.indexAll() } else { await bench.model.refresh() }
            #expect(bench.model.lastRun?.read == ["git"])
            let line = try #require(bench.model.lines.first)
            #expect(line.contains("1 of 2 sources at ") && line.hasSuffix(". This Mac isn't online."), "\(line)")
            #expect(!line.contains("Couldn't read"))
            #expect(bench.model.failedSources.isEmpty)
            #expect(bench.jira?.waiting == true && bench.jira?.misses == 1)
            let row = try #require(bench.model.sourceAges.first { $0.source == "jira" })
            #expect(row.detail.hasSuffix("Couldn't reach \(bench.site.host) just now. WhoToAsk will try again."))
        }
        try bench.site.start()
        bench.network.up = true
        #expect(await !bench.check(0.24))
        #expect(await bench.check(0.27))
        #expect(bench.model.lastRun?.read == ["jira"] && bench.jira?.error == nil)
    }

    // Test 12: Pressing a button again with the site down keeps the next try 15 minutes away. The
    // app's own miss after that keeps the mark, and the first try that works clears it.
    @Test func pressedAgainAndAgain() async throws {
        let bench = try await Bench()
        defer { bench.clean() }
        bench.site.stop()
        await bench.model.indexAll()
        #expect(bench.jira?.misses == 1 && bench.model.failedSources == ["jira"])
        await bench.model.refresh()
        await bench.model.retry("jira")
        #expect(bench.jira?.misses == 1 && bench.model.failedSources == ["jira"])
        #expect(await !bench.check(0.24))
        #expect(await bench.check(0.27))
        #expect(bench.jira?.misses == 2 && bench.model.failedSources == ["jira"])
        let row = try #require(bench.model.sourceAges.first { $0.source == "jira" })
        #expect(row.detail.contains("Last try failed just now: couldn't reach \(bench.site.host). Check the site"))
        try bench.site.start()
        #expect(await !bench.check(1.2))
        #expect(await bench.check(1.3))
        #expect(bench.jira?.error == nil && bench.model.failedSources.isEmpty)
    }

    // Test 13: A mark that was there before the network went stays through a press with none.
    @Test func markedThenOffline() async throws {
        let bench = try await Bench()
        defer { bench.clean() }
        bench.site.stop()
        await bench.model.refresh()
        bench.network.up = false
        await bench.model.refresh()
        #expect(bench.model.lines.first?.hasSuffix("This Mac isn't online.") == true)
        #expect(bench.model.failedSources == ["jira"] && bench.jira?.waiting == false)
    }

    // Test 14: A site with trouble of its own waits like one out of reach: a server error and then a
    // spent rate limit show no mark, say so in plain words, and are tried again early.
    @Test func siteHasTrouble() async throws {
        let bench = try await Bench()
        defer { bench.clean() }
        bench.site.code = 503
        #expect(await bench.check(7))
        #expect(bench.model.failedSources.isEmpty)
        var row = try #require(bench.model.sourceAges.first { $0.source == "jira" })
        #expect(row.detail.hasSuffix(" Jira had a problem on its end just now. WhoToAsk will try again."), "\(row.detail)")
        #expect(await !bench.check(7.24))
        bench.site.code = 429
        #expect(await bench.check(7.26))
        #expect(bench.model.failedSources.isEmpty && bench.jira?.misses == 2)
        row = try #require(bench.model.sourceAges.first { $0.source == "jira" })
        #expect(row.detail.hasSuffix(" Jira asked WhoToAsk to slow down just now. WhoToAsk will try again."), "\(row.detail)")
        #expect(await !bench.check(8.2))
        bench.site.code = nil
        #expect(await bench.check(8.3))
        #expect(bench.jira?.error == nil && bench.model.failedSources.isEmpty)
    }

    // Test 15: Trouble that lasts more than a day is marked with the full sentence until a read
    // works, and trouble a person's own try meets is marked at once.
    @Test func troubleLasts() async throws {
        let bench = try await Bench()
        defer { bench.clean() }
        bench.site.code = 503
        #expect(await bench.check(23.9))
        #expect(bench.model.failedSources.isEmpty)
        #expect(await bench.check(25))
        #expect(bench.model.failedSources == ["jira"])
        let row = try #require(bench.model.sourceAges.first { $0.source == "jira" })
        #expect(row.detail.hasSuffix("Last try failed just now: Jira had a problem on its end (HTTP 503). Try again later."))
        bench.site.code = nil
        #expect(await bench.check(26.1))
        #expect(bench.model.failedSources.isEmpty)
        bench.site.code = 503
        await bench.model.refresh()
        #expect(bench.model.failedSources == ["jira"] && bench.jira?.misses == 1)
    }

    // Test 16: A rejected token's mark stays when the site then has trouble of its own.
    @Test func rejectedThenTrouble() async throws {
        let bench = try await Bench()
        defer { bench.clean() }
        bench.site.code = 401
        #expect(await bench.check(7))
        bench.site.code = 503
        #expect(await bench.check(14))
        #expect(bench.model.failedSources == ["jira"] && bench.jira?.misses == 1)
    }

    // Test 17: The count of tries carries on when an unreachable site comes back in trouble, so
    // hourly tries stay hourly.
    @Test func unreachableThenTrouble() async throws {
        let bench = try await Bench()
        defer { bench.clean() }
        bench.site.stop()
        #expect(await bench.check(7))
        #expect(await bench.check(7.3))
        try bench.site.start()
        bench.site.code = 503
        #expect(await bench.check(8.4))
        #expect(bench.jira?.misses == 3 && bench.model.failedSources.isEmpty)
        #expect(await !bench.check(8.9))
    }

    // Test 18: Index Now with a rejected token marks every recorded run of the source, and Index
    // Now with a good one leaves no mark.
    @Test func indexNowRejected() async throws {
        let bench = try await Bench()
        defer { bench.clean() }
        let core = try Core.open(dir: bench.dir, key: "", secrets: CoreMemorySecrets(bench.secrets))
        _ = try await core.index("jira", flags: ["--jira-server", "--jira-project", "B"])
        try bench.secrets.set(SecretName.jiraToken, "revoked")
        await bench.model.indexAll()
        var runs = bench.model.status?.scopes.filter { $0.source == "jira" } ?? []
        #expect(runs.count == 2 && runs.allSatisfy { $0.error != nil && !$0.waiting })
        #expect(bench.model.failedSources == ["jira"])
        try bench.secrets.set(SecretName.jiraToken, "good")
        await bench.model.indexAll()
        runs = bench.model.status?.scopes.filter { $0.source == "jira" } ?? []
        #expect(!runs.isEmpty && runs.allSatisfy { $0.error == nil })
        #expect(bench.model.failedSources.isEmpty)
    }

    // Test 19: Index Now that fails over what was asked for says so and marks nothing, since the
    // recorded run may still work.
    @Test func indexNowAskedForTooMuch() async throws {
        let bench = try await Bench()
        defer { bench.clean() }
        bench.model.scopes.jiraProjects = "NOPE"
        await bench.model.indexAll()
        #expect(bench.model.lines.contains { $0.hasPrefix("Jira: ") }, "\(bench.model.lines)")
        #expect(bench.jira?.error == nil && bench.model.failedSources.isEmpty)
        bench.site.code = 403
        await bench.model.indexAll()
        #expect(bench.model.lines.contains { $0.contains("HTTP 403") }, "\(bench.model.lines)")
        #expect(bench.jira?.error == nil && bench.model.failedSources.isEmpty)
    }

    // Test 5: An index of picked places alone refreshes on its own with no network.
    @Test func localSourcesNeedNoNetwork() async throws {
        let bench = try await Bench()
        defer { bench.clean() }
        await bench.model.forgetSecret(SecretName.jiraToken)
        bench.network.up = false
        #expect(await bench.check(7))
        #expect(bench.model.lastRun?.read == ["git"])
    }

    // Test 6: A shorter interval wins over both waits, and a source with no miss is never due.
    @Test func retryTimes() {
        let tried = Date(timeIntervalSince1970: 1_800_000_000)
        func due(_ misses: Int?, after: TimeInterval, interval: TimeInterval = 21600) -> Bool {
            var scope = IndexScope(source: "jira", scope: "project:A", ranAt: nil, ageSeconds: 0,
                                   attemptedAt: tried.formatted(.iso8601), error: "x", found: nil)
            scope.misses = misses
            return !SettingsModel.retriesDue([scope], now: tried.addingTimeInterval(after), interval: interval).isEmpty
        }
        #expect(!due(1, after: 899) && due(1, after: 900))
        #expect(!due(2, after: 3599) && due(2, after: 3600))
        #expect(due(2, after: 60, interval: 60) && due(1, after: 60, interval: 60))
        #expect(!due(nil, after: 90000))
    }

    // Test 7: A failed try shows as waiting only when the core says it is.
    @Test func whoWaits() {
        for waiting in [true, false] {
            var scope = IndexScope(source: "git", scope: "a", ranAt: nil, ageSeconds: 0, attemptedAt: nil,
                                   error: "x", found: nil)
            (scope.kind, scope.host, scope.waiting) = ("unreachable", "x.test", waiting)
            #expect(SettingsModel.failedSources([scope], saved: [], reading: Scopes()) == (waiting ? [] : ["git"]))
            #expect(SourceAge.lastFailure([scope], now: Date())
                == (waiting ? "Couldn't reach x.test. WhoToAsk will try again." : "Last try failed: x."))
        }
    }

    // Test 8: The run line with no network names a picked place that failed and no online source.
    @Test func runLineOffline() {
        func words(read: [String], failed: [String], before: Date? = nil) -> String {
            var run = LastRun(kind: .refreshed, at: RunLineTests.at)
            read.forEach { run.note($0, worked: true) }
            failed.forEach { run.note($0, worked: false) }
            (run.before, run.offline) = (before, true)
            return IndexFooterTests.plain(run.line(calendar: IndexFooterTests.calendar))
        }
        #expect(words(read: ["git"], failed: ["jira", "slack"])
            == "Refreshed 1 of 3 sources at 1:11 PM. This Mac isn't online.")
        #expect(words(read: ["org-csv"], failed: ["git", "jira"])
            == "Refreshed 1 of 3 sources at 1:11 PM. Couldn't read Git. This Mac isn't online.")
        #expect(words(read: [], failed: ["jira"], before: RunLineTests.before)
            == "Couldn't refresh at 1:11 PM. Last indexed Dec 21 at 6:02 PM. This Mac isn't online.")
        #expect(words(read: ["git"], failed: []) == "Refreshed at 1:11 PM.")
        #expect(words(read: ["org-csv"], failed: ["git"]) == "Refreshed 1 of 2 sources at 1:11 PM. Couldn't read Git.")
    }

    // Test 9: A source's name is said once, whether or not the sentence opens with it.
    @Test func namedOnce() {
        #expect(SourceLabel.failed("jira", "couldn't reach x.test. Check your connection.")
            == "Jira: couldn't reach x.test. Check your connection.")
        #expect(SourceLabel.failed("jira", "Jira had a problem on its end (HTTP 503). Try again later.")
            == "Jira had a problem on its end (HTTP 503). Try again later.")
        #expect(SourceLabel.failed("git", "repository not found") == "Git: repository not found.")
    }

    // Test 10: The system's own path answers without a hang.
    @Test func systemPathAnswers() async {
        _ = await SystemNetworkPath().online()
    }
}
