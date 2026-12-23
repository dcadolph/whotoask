import Foundation
import Testing

@testable import WhoToAskKit

// RunLineTests check the first line of the strip at the foot of Settings: it says "Indexed" only
// when something was, how many sources were read when some failed, and when one last worked when
// none was.
@MainActor
struct RunLineTests {
    // at is 2026-12-22 at 1:11 PM in Chicago.
    static let at = ISO8601DateFormatter().date(from: "2026-12-22T19:11:00Z")!
    // before is 2026-12-21 at 6:02 PM in Chicago.
    static let before = ISO8601DateFormatter().date(from: "2026-12-22T00:02:00Z")!

    // words is the line of a run of kind that read and failed those sources, in Chicago.
    static func words(_ kind: LastRun.Kind, read: [String], failed: [String], before: Date? = nil) -> String {
        var run = LastRun(kind: kind, at: at)
        read.forEach { run.note($0, worked: true) }
        failed.forEach { run.note($0, worked: false) }
        run.before = before
        return IndexFooterTests.plain(run.line(calendar: IndexFooterTests.calendar))
    }

    // Test 0: Every source read is one short sentence.
    @Test func allRead() {
        #expect(Self.words(.indexed, read: ["git", "slack"], failed: []) == "Indexed at 1:11 PM.")
        #expect(Self.words(.refreshed, read: ["git"], failed: []) == "Refreshed at 1:11 PM.")
        #expect(Self.words(.refreshedOnItsOwn, read: ["git"], failed: []) == "Refreshed on its own at 1:11 PM.")
    }

    // Test 1: Some failed says how many were read and names up to two that were not.
    @Test(arguments: [
        (["git", "github", "jira"], ["slack"], "Indexed 3 of 4 sources at 1:11 PM. Couldn't read Slack."),
        (["git"], ["slack", "jira"], "Indexed 1 of 3 sources at 1:11 PM. Couldn't read Slack and Jira."),
        (["git"], ["slack", "jira", "github"],
         "Indexed 1 of 4 sources at 1:11 PM. Couldn't read Slack, Jira and 1 more."),
        (["git"], ["slack", "jira", "github", "confluence"],
         "Indexed 1 of 5 sources at 1:11 PM. Couldn't read Slack, Jira and 2 more."),
    ])
    func someFailed(read: [String], failed: [String], want: String) {
        #expect(Self.words(.indexed, read: read, failed: failed) == want)
    }

    // Test 2: A refresh that read some says so in its own word.
    @Test func someFailedToRefresh() {
        #expect(Self.words(.refreshed, read: ["git"], failed: ["slack"])
            == "Refreshed 1 of 2 sources at 1:11 PM. Couldn't read Slack.")
        #expect(Self.words(.refreshedOnItsOwn, read: ["git"], failed: ["slack"])
            == "Refreshed 1 of 2 sources on its own at 1:11 PM. Couldn't read Slack.")
    }

    // Test 3: All failed never says indexed at the run's time, and says when one last worked only
    // when one has.
    @Test func allFailed() {
        #expect(Self.words(.indexed, read: [], failed: ["slack"]) == "Couldn't index at 1:11 PM.")
        #expect(Self.words(.indexed, read: [], failed: ["slack", "git"], before: Self.before)
            == "Couldn't index at 1:11 PM. Last indexed Dec 21 at 6:02 PM.")
        #expect(Self.words(.refreshed, read: [], failed: ["slack"], before: Self.before)
            == "Couldn't refresh at 1:11 PM. Last indexed Dec 21 at 6:02 PM.")
        #expect(Self.words(.refreshedOnItsOwn, read: [], failed: ["slack"]) == "Couldn't refresh on its own at 1:11 PM.")
    }

    // Test 4: A source tried twice counts once, as read when either try worked.
    @Test func countsSourcesOnce() {
        var run = LastRun(kind: .refreshed, at: Self.at)
        run.note("git", worked: false)
        run.note("git", worked: false)
        #expect(run.failed == ["git"] && run.read.isEmpty)
        run.note("git", worked: true)
        run.note("git", worked: false)
        #expect(run.failed.isEmpty && run.read == ["git"])
    }

    // Bench is a settings model over a fresh index with a clock the test sets.
    @MainActor
    final class Bench {
        // places are the picked places.
        let places = MemoryPlaces()
        // dir is the index's directory.
        let dir = tempDir("whotoask-data")
        // now is what the model's clock reads.
        var now = RunLineTests.before
        // model is the model under test.
        private(set) var model: SettingsModel!

        // init opens a fresh index with no source set up.
        init() throws {
            let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
            let dir = dir
            model = SettingsModel(dir: dir, open: { try Core.open(dir: dir, key: "", secrets: KeychainSecrets()) },
                                  secrets: MemorySecrets(), places: places, defaults: defaults,
                                  clock: { [unowned self] in now })
        }

        // clock is a time of day as the strip writes it on this Mac.
        func clock(_ at: Date) -> String { at.formatted(date: .omitted, time: .shortened) }
    }

    // Test 5: A first index in which every source fails says it could not, with each reason on
    // its own line, and no time an index last worked, since none has.
    @Test func firstIndexAllFailed() async throws {
        let bench = try Bench()
        defer { try? FileManager.default.removeItem(at: bench.dir) }
        bench.places.urls = [.git: tempDir("whotoask-missing"), .csv: tempDir("whotoask-missing")]
        bench.now = Self.at
        await bench.model.indexAll()
        #expect(bench.model.lines.first == "Couldn't index at \(bench.clock(Self.at)).")
        #expect(bench.model.lines.count == 3)
        #expect(bench.model.lines.contains { $0.hasPrefix("Git: ") })
        #expect(bench.model.lines.contains { $0.hasPrefix("Org chart CSV: ") })
        #expect(!bench.model.lines.contains { $0.contains("Indexed") })
    }

    // Test 6: One source of two failing names it and counts the other, and once both fail the line
    // says when one last worked. The sidebar keeps that time throughout.
    @Test func someThenAllFailed() async throws {
        let (repo, csv) = (try gitRepo(), try rosterCSV())
        let bench = try Bench()
        defer { [repo, csv, bench.dir].forEach { try? FileManager.default.removeItem(at: $0) } }
        bench.places.urls = [.git: repo, .csv: csv]
        await bench.model.indexAll()
        #expect(bench.model.lines.first == "Indexed at \(bench.clock(Self.before)).")

        try FileManager.default.removeItem(at: repo)
        await bench.model.indexAll()
        #expect(bench.model.lines.first
            == "Indexed 1 of 2 sources at \(bench.clock(Self.before)). Couldn't read Git.")
        #expect(bench.model.lines.contains { $0.hasPrefix("Git: ") })

        let read = try #require(bench.model.status?.readAt)
        try FileManager.default.removeItem(at: csv)
        bench.now = Self.at
        for run in ["index", "refresh"] {
            if run == "index" { await bench.model.indexAll() } else { await bench.model.refresh() }
            let last = IndexFooter.day(try #require(IndexFooter.date(read)), now: Self.at, calendar: .current)
            #expect(bench.model.lines.first
                == "Couldn't \(run) at \(bench.clock(Self.at)). Last indexed \(last).")
            #expect(bench.model.status?.readAt == read)
        }
    }

    // Test 7: A refresh skips a source whose token is gone, so it is no failure in the count, and
    // a refresh of nothing else names no run at all.
    @Test func refreshLeavesOutMissingSetup() async throws {
        let repo = try gitRepo()
        let bench = try Bench()
        defer { [repo, bench.dir].forEach { try? FileManager.default.removeItem(at: $0) } }
        await bench.model.pick(repo, as: .git)
        let file = bench.dir.appendingPathComponent("refresh.json")
        var recorded = try #require(try JSONSerialization.jsonObject(with: Data(contentsOf: file)) as? [String: Any])
        recorded["github"] = ["repos:x/y": ["flags": ["--repos", "x/y"]]]
        try JSONSerialization.data(withJSONObject: recorded).write(to: file)
        await bench.model.refresh()
        #expect(bench.model.lines.first == "Refreshed at \(bench.clock(Self.before)).")
        #expect(bench.model.lines.contains { $0.hasPrefix("GitHub: ") })
        await bench.model.retry("github")
        #expect(bench.model.lines.allSatisfy { $0.hasPrefix("GitHub: ") })
    }
}
