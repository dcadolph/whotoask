import Foundation
import Security
import Testing

@testable import WhoToAskKit

// IndexRunTests check what Index Now, Refresh Now, Clear Index, and Reset leave out, keep, and say,
// through the real core.
@MainActor
struct IndexRunTests {
    // Bench is a model over an org chart CSV of two people, in its own directory.
    @MainActor
    final class Bench {
        // places hold the picked CSV.
        let places = MemoryPlaces()
        // dir is the index's directory and csv the picked file.
        let dir = tempDir("whotoask-data"), csv = tempDir("whotoask-roster").appendingPathExtension("csv")
        // key is what the key read answers, and refusal the error it throws in its place.
        var key: String, refusal: Error?
        // model is the model under test.
        private(set) var model: SettingsModel!

        // init writes the CSV and picks it, over an index sealed with key. Nothing is read yet.
        init(key: String = "") throws {
            self.key = key
            try "name,email,title,team,topics\nAnn Lee,ann@x.com,Engineer,Billing,ledger\nBea Poe,bea@x.com,Engineer,Billing,ledger\n"
                .write(to: csv, atomically: true, encoding: .utf8)
            places.urls = [.csv: csv]
            let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
            let dir = dir
            let sealed = { [unowned self] in self.key }
            model = SettingsModel(
                dir: dir, open: { try Core.open(dir: dir, key: sealed(), secrets: CoreMemorySecrets(MemorySecrets())) },
                secrets: MemorySecrets(), places: places, defaults: defaults,
                key: { [unowned self] in
                    if let refusal { throw refusal }
                    return self.key
                })
        }

        // names are everyone in the index after a fresh read.
        func names() async -> [String] {
            await model.loadPeople()
            return model.people.map(\.name).sorted()
        }

        // clean removes the files.
        func clean() { [dir, csv].forEach { try? FileManager.default.removeItem(at: $0) } }
    }

    // Test 0: A person removed from the index stays out after Clear Index and a new read, and Reset
    // lets them back in.
    @Test func clearKeepsPeopleOut() async throws {
        let bench = try Bench()
        defer { bench.clean() }
        await bench.model.indexAll()
        #expect(await bench.names() == ["Ann Lee", "Bea Poe"])
        let core = try #require(bench.model.core)
        let me = try await core.claimSelf("ann@x.com")
        _ = try await core.forgetPerson(me.person)
        await bench.model.clearIndex()
        #expect(bench.model.status?.builtAt == nil)
        #expect(bench.model.lines.count == 1 && bench.model.lines[0].hasPrefix("Deleted "), "\(bench.model.lines)")
        await bench.model.indexAll()
        #expect(await bench.names() == ["Bea Poe"])
        #expect(bench.model.status?.excluded == 1)

        await bench.model.reset()
        bench.places.urls = [.csv: bench.csv]
        await bench.model.indexAll()
        #expect(await bench.names() == ["Ann Lee", "Bea Poe"])
        #expect(bench.model.status?.excluded == 0)
    }

    // Test 1: Clear Index with no key to be had deletes nothing, and one with another key than the
    // list was sealed under says the list went too.
    @Test func clearNeedsTheKey() async throws {
        let bench = try Bench(key: Data(repeating: 7, count: 32).base64EncodedString())
        defer { bench.clean() }
        await bench.model.indexAll()
        let core = try #require(bench.model.core)
        let me = try await core.claimSelf("ann@x.com")
        _ = try await core.forgetPerson(me.person)
        bench.refusal = KeychainError(status: errSecAuthFailed)
        await bench.model.clearIndex()
        #expect(bench.model.lines.first?.hasPrefix("Clear Index failed: ") == true, "\(bench.model.lines)")
        #expect(await bench.names() == ["Bea Poe"])

        bench.refusal = nil
        bench.key = Data(repeating: 8, count: 32).base64EncodedString()
        await bench.model.clearIndex()
        #expect(bench.model.lines.last == SettingsModel.listLost, "\(bench.model.lines)")
        #expect(bench.model.status?.excluded == 0)
    }

    // Test 2: Index Now on a source left with nothing to read stops a refresh reading it, with
    // another source to read and with none.
    @Test(arguments: [true, false])
    func emptiedSourceStops(alone: Bool) async throws {
        let bench = try await OfflineTests.Bench()
        defer { bench.clean() }
        if alone { bench.places.urls = [:] }
        bench.model.scopes.jiraProjects = ""
        await bench.model.indexAll()
        #expect(bench.model.lines.last == "Jira: add a project key to read.")
        #expect(bench.model.status?.scopes.contains { $0.source == "jira" } == false)
        let before = bench.site.asked
        await bench.model.refresh()
        #expect(bench.site.asked == before)
    }

    // Test 3: A picked place that is gone is named on a line of its own, and every other source is
    // still read.
    @Test func gonePlaceNamesItself() async throws {
        let bench = try Bench()
        defer { bench.clean() }
        bench.places.urls[.git] = tempDir("whotoask-gone")
        bench.places.failing = [.git]
        await bench.model.indexAll()
        #expect(await bench.names() == ["Ann Lee", "Bea Poe"])
        let gone = "Git: The file or folder you picked is gone. Pick it again in Settings."
        #expect(bench.model.lines.filter { $0 == gone }.count == 1, "\(bench.model.lines)")
        #expect(bench.model.lastRun?.read == ["org-csv"] && bench.model.lastRun?.failed == ["git"])

        // With no other source to read, the line still says why.
        bench.places.urls[.csv] = nil
        await bench.model.indexAll()
        #expect(bench.model.lines.last == gone, "\(bench.model.lines)")
        #expect(bench.places.open == 0)
    }

    // Test 4: A refresh whose one source was read less than a day ago says so when a person asked,
    // and nothing when the app started it.
    @Test func heldSourceSaysSo() throws {
        let held: RefreshResult = try Core.decode(#"""
            {"ok":true,"results":[],"held":[{"source":"teams","scope":"all","until":"2026-12-25T14:00:00Z"}],"log":""}
            """#)
        #expect(SettingsModel.unread(held, onItsOwn: false)
            == ["Microsoft Teams was read less than a day ago. Index Now reads it now."])
        #expect(SettingsModel.unread(held, onItsOwn: true).isEmpty)
        let none: RefreshResult = try Core.decode(#"{"ok":true,"results":[],"log":""}"#)
        #expect(SettingsModel.unread(none, onItsOwn: false)
            == ["Nothing to refresh: index a source at least once first."])
    }

    // Test 5: Marking a subject out of date, and taking the mark off, lands while a refresh is still
    // waiting on a slow site.
    @Test func markDoesNotWait() async throws {
        let bench = try await OfflineTests.Bench()
        defer { bench.clean() }
        let core = try #require(bench.model.core)
        let subject = try #require(try await core.subjects().subjects.first).name
        let before = bench.site.asked
        bench.site.held = true
        let run = Task { await bench.model.refresh() }
        for _ in 0..<1000 where bench.site.asked == before { try await Task.sleep(for: .milliseconds(10)) }
        #expect(bench.site.asked > before)
        var marks: [Bool] = []
        let mark = Task {
            marks.append(try await core.markSubject(subject).marked != nil)
            marks.append(try await core.unmarkSubject(subject).marked != nil)
        }
        for _ in 0..<500 where marks.count < 2 { try await Task.sleep(for: .milliseconds(10)) }
        #expect(marks == [true, false])
        #expect(bench.model.busy != nil, "the refresh ended before the mark was checked")
        bench.site.held = false
        try await mark.value
        await run.value
    }
}
