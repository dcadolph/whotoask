import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// SourcesFixture is the core's status fixture with one more scope that worked, so the page has
// a good row, a failed row, and a row never run, read at an hour past the build in Chicago.
enum SourcesFixture {
    // status decodes the fixture and adds a GitHub scope that found three people.
    static func status() throws -> IndexStatus {
        let s: IndexStatus = try Core.decode(fixture("status"))
        let good = IndexScope(source: "github", scope: "org:acme", ranAt: s.builtAt, ageSeconds: 3600,
                              attemptedAt: s.builtAt, error: nil, found: Found(repos: 0, people: 3, channels: 0))
        return with(s, scopes: [s.scopes[0], good] + s.scopes.dropFirst())
    }

    // with returns s holding scopes, and hosts and policy when given, in place of its own.
    static func with(_ s: IndexStatus, scopes: [IndexScope], hosts: [ContactedHost]? = nil,
                     policy: PolicyInForce? = nil) -> IndexStatus {
        IndexStatus(people: s.people, teams: s.teams, subjects: s.subjects, channels: s.channels, words: s.words,
                    conversations: s.conversations, sources: s.sources, embeddings: s.embeddings, sealed: s.sealed,
                    builtAt: s.builtAt, ageSeconds: s.ageSeconds, scopes: scopes, sample: s.sample,
                    loadedAt: s.loadedAt, deactivated: s.deactivated, hosts: hosts ?? s.hosts,
                    excluded: s.excluded, policy: policy ?? s.policy)
    }

    // now is an hour past the fixture's build.
    static func now(_ s: IndexStatus) throws -> Date {
        let built = try #require(s.builtAt)
        return try #require(IndexFooter.date(built)).addingTimeInterval(3600)
    }

    // data reads s at an hour past its build in Chicago.
    static func data(_ s: IndexStatus) throws -> SourcesData {
        SourcesData(s, now: try now(s), calendar: IndexFooterTests.calendar)
    }
}

extension ViewTests {
    // SourcesPageTests check the Sources and data page, its Copy as Text, the failure symbol on
    // its sidebar row, and the links that open it.
    @MainActor
    @Suite
    struct SourcesPageTests {
        // drawn hosts the page's content for data at the default width and returns the lines it
        // draws.
        func drawn(_ data: SourcesData, height: CGFloat = 900) async throws -> [String] {
            let view = SourcesContent(data: data, working: false, retry: { _ in }, openSettings: {}, clear: {})
            let hosted = host(view, size: NSSize(width: 900, height: height))
            defer { hosted.window.close() }
            await hosted.steady()
            let rep = try hosted.render()
            hosted.expectUntouched()
            return try lines(rep)
        }

        // Test 0: A status gives a failed row with its reason and the time of the try, a good row
        // with what it found, a row never run, the hosts with the failed one marked, and the
        // totals under their keys.
        @Test func rowsFromStatus() throws {
            let status = try SourcesFixture.status()
            let data = try SourcesFixture.data(status)
            #expect(!data.sample)
            #expect(data.rows.map(\.label) == ["Git", "GitHub", "Slack"])
            #expect(data.rows.map(\.scope) == ["repo:/src/app", "org:acme", ""])
            let git = data.rows[0]
            #expect(IndexFooterTests.plain(git.lastRan ?? "").hasPrefix("Today at "))
            guard case .failed(let reason, let tried) = git.result else {
                Issue.record("git is \(git.result)")
                return
            }
            #expect(reason == "repository not found")
            #expect(IndexFooterTests.plain(tried ?? "").hasPrefix("today at "))
            #expect(SourcesData.failedText(reason: reason, tried: "today at 1:00 AM")
                == "repository not found. Tried today at 1:00 AM.")
            #expect(SourcesData.failedText(reason: "Gone.", tried: nil) == "Gone.")
            #expect(data.rows[1].result == .good("Found 3 people."))
            #expect(data.rows[2].result == .notRun && data.rows[2].lastRan == nil)
            #expect(data.hosts.map(\.host) == ["acme.atlassian.net", "api.github.com"])
            #expect(data.hosts.map(\.failed) == [true, false])
            #expect(data.hosts.map { IndexFooterTests.plain($0.what).hasPrefix("\($0.host == "api.github.com" ? "GitHub" : "Jira"), today at ") }
                == [true, true])
            #expect(data.held.map(\.key)
                == ["People", "People kept out", "Subjects", "Channels", "Conversations", "Policy in force", "Sealed"])
            #expect(data.held.map(\.value) == ["12", "1", "21", "4", "6", "Strict", "No"])
            let locked = SourcesFixture.with(status, scopes: [], policy: PolicyInForce(mode: "strict", locked: true))
            #expect(try SourcesFixture.data(locked).held.first { $0.key == "Policy in force" }?.value
                == "Strict, set by your organization")
        }

        // Test 1: The page draws its title, sub line, every head, each row with Retry on the failed
        // one only, the hosts, the totals, and the Clear block.
        @Test func drawsEachPart() async throws {
            #expect(SourcesData.title == "Sources and data")
            #expect(SourcesData.sub == "What this Mac reads and what it holds.")
            #expect(SourcesContent.retryHelp == "Run this source again now")
            #expect(SourcesContent.clearHelp == "Delete the index on this Mac. Asks first")
            #expect(SourcesData.clearSentence == "Clear Index deletes everything WhoToAsk has indexed on this Mac.")
            let got = try await drawn(try SourcesFixture.data(try SourcesFixture.status()))
            for text in ["Sources and data", "What this Mac reads", "Source", "Last ran", "Result", "Git",
                         "repo:/src/app", "Failed.", "repository not found", "GitHub", "Found 3 people.", "Slack",
                         "Not run yet.", "Host contacted", "For", "acme.atlassian.net", "api.github.com",
                         "This Mac holds", "People kept out", "Conversations", "Policy in force", "Strict", "Sealed",
                         "Clear Index deletes everything"] {
                #expect(count(text, in: got) >= 1, "\(text) in \(got)")
            }
            #expect(SourcesContent.clearButton == "Clear Index…")
            #expect(count("Clear Index", in: got) == 2, "\(got)")
            #expect(count("Retry", in: got) == 1, "\(got)")
            #expect(count("Sample company", in: got) == 0, "\(got)")
            #expect(count(SourcesData.noSource, in: got) == 0, "\(got)")
        }

        // Test 2: With the sample company the sub line gains its second line, each source reads as
        // loaded, and Copy as Text carries the line.
        @Test func sampleSubLine() async throws {
            #expect(SourcesData.sampleLine == "Sample company. Nothing is fetched.")
            let sample: IndexStatus = try Core.decode(fixture("status_sample"))
            let data = SourcesData(sample, now: try SourcesFixture.now(sample), calendar: IndexFooterTests.calendar)
            #expect(data.sample)
            #expect(data.rows.count == 8)
            #expect(data.rows.allSatisfy { $0.result == .good("Loaded.") && $0.scope == "sample" })
            #expect(data.text.contains("\n\(SourcesData.sampleLine)\n"))
            let got = try await drawn(data, height: 1100)
            #expect(count("Sample company. Nothing is fetched.", in: got) == 1, "\(got)")
            #expect(count(SourcesData.noHost, in: got) == 1, "\(got)")
        }

        // Test 3: With no run on record the source table says so with the link to Settings, which
        // carries the only link in its words, and the host table says no host was contacted.
        @Test func emptyState() async throws {
            #expect(SourcesData.noSource == "No source has run.")
            #expect(SourcesData.noHost == "No host contacted yet.")
            let words = SourcesContent.noSourceWords()
            #expect(String(words.characters) == "No source has run. Open Settings")
            let linked = words.runs.filter { $0.link != nil }.map { String(words[$0.range].characters) }
            #expect(linked == [SourcesContent.settingsLink])
            #expect(words.runs.first { $0.link != nil }?.link == SourcesContent.settingsTarget)
            let empty = SourcesFixture.with(try SourcesFixture.status(), scopes: [], hosts: [])
            let data = try SourcesFixture.data(empty)
            #expect(data.rows.isEmpty && data.hosts.isEmpty)
            let got = try await drawn(data)
            for text in ["No source has run.", "Open Settings", "No host contacted yet.", "This Mac holds"] {
                #expect(count(text, in: got) == 1, "\(text) in \(got)")
            }
            #expect(count("Retry", in: got) == 0, "\(got)")
        }

        // Test 4: Copy as Text is plain text of every part, and over the demo index it holds no
        // person's name, so no number stands beside one.
        @Test func copyTextNamesNobody() async throws {
            let data = try SourcesFixture.data(try SourcesFixture.status())
            let text = data.text.replacingOccurrences(of: "\u{202F}", with: " ")
            let lines = text.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
            #expect(lines.prefix(3) == ["Sources and data", "What this Mac reads and what it holds.", ""])
            #expect(lines.contains("Source · Last ran · Result"))
            #expect(lines.contains { $0.hasPrefix("Git, repo:/src/app · Today at ") && $0.hasSuffix(".")
                && $0.contains(" · Failed. repository not found. Tried today at ") })
            #expect(lines.contains { $0.hasPrefix("GitHub, org:acme · Today at ") && $0.hasSuffix(" · Found 3 people.") })
            #expect(lines.contains("Slack · Not run yet."))
            #expect(lines.contains { $0.hasPrefix("acme.atlassian.net · Failed. Jira, today at ") })
            #expect(lines.contains { $0.hasPrefix("api.github.com · GitHub, today at ") })
            #expect(lines.suffix(9) == ["This Mac holds", "People · 12", "People kept out · 1", "Subjects · 21",
                                        "Channels · 4", "Conversations · 6", "Policy in force · Strict", "Sealed · No",
                                        ""])

            let (core, dir) = try RecordModelTests.open()
            defer { try? FileManager.default.removeItem(at: dir) }
            let demo = SourcesData(try await core.status())
            let names = try await core.people().people.map(\.name)
            #expect(!names.isEmpty)
            for name in names {
                #expect(!demo.text.localizedCaseInsensitiveContains(name), "\(name) in \(demo.text)")
            }
        }

        // Test 5: The page shows its loading, failed, and ready states from what was read.
        @Test func pickState() throws {
            let status = try SourcesFixture.status()
            #expect(SourcesState.pick(coreOpen: false, status: status, statusRead: true)
                == .failed("The index is not open."))
            #expect(SourcesState.pick(coreOpen: true, status: nil, statusRead: false) == .loading)
            #expect(SourcesState.pick(coreOpen: true, status: nil, statusRead: true) == .failed(HomeState.statusFailed))
            #expect(SourcesState.pick(coreOpen: true, status: status, statusRead: true) == .ready(status))
        }

        // Test 6: Retry replays the one source it names and no other, and a source still failing
        // stays failed.
        @Test func retryRunsOneSource() async throws {
            let repo = try gitRepo()
            let csv = try rosterCSV()
            let dir = tempDir("whotoask-data")
            defer {
                for url in [repo, csv, dir] { try? FileManager.default.removeItem(at: url) }
            }
            let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
            let model = SettingsModel(
                dir: dir, open: { try Core.open(dir: dir, key: "", secrets: KeychainSecrets()) },
                secrets: MemorySecrets(), places: MemoryPlaces(), defaults: defaults)
            await model.pick(repo, as: .git)
            await model.pick(csv, as: .csv)
            try FileManager.default.removeItem(at: repo)
            await model.refresh()
            #expect(model.failedSources == ["git"])

            await model.retry("git")
            #expect(model.lines.first == model.lastRun?.line)
            #expect(model.lines.count == 2, "\(model.lines)")
            #expect(model.lines.dropFirst().allSatisfy { $0.hasPrefix("Git: ") }, "\(model.lines)")
            #expect(model.failedSources == ["git"])

            await model.retry("org-csv")
            #expect(model.lines.count == 2, "\(model.lines)")
            #expect(model.lines.last?.hasPrefix("Org chart CSV: refreshed and found ") == true, "\(model.lines)")
            #expect(model.failedSources == ["git"])
        }
    }
}

// SourcesWindowTests check that Sources and data is a built section, the failure symbol its
// sidebar row carries, the links that open it, and its toolbar.
@MainActor
struct SourcesWindowTests {
    // Test 0: Sources and data is built, last in the sidebar under This Mac, with its own key,
    // and the window opens on it when it was the section last shown.
    @Test func sourcesIsBuilt() {
        #expect(SidebarItem.built.contains(.sources))
        #expect(SidebarItem.shown.last == .sources)
        #expect(SidebarItem.groups.last?.0 == "This Mac")
        #expect(SidebarItem.groups.last?.1 == [.sources])
        #expect(SidebarItem.sources.symbol == "externaldrive")
        #expect(SidebarItem.sources.key == "9")
        #expect(SidebarItem.sources.help == "What this Mac reads, when each source ran, and what it holds (⌘9)")
        #expect(SidebarItem.first("sources") == .sources)
    }

    // Test 1: Only the Sources and data row carries the failure symbol, and only while a source
    // failed. Its tooltip names the sources with "failed" and VoiceOver reads "A source failed."
    @Test func sidebarFailureSymbol() {
        for item in SidebarItem.allCases {
            #expect(SidebarView.failure(item, failed: []) == nil, "\(item)")
            if item != .sources {
                #expect(SidebarView.failure(item, failed: ["slack"]) == nil, "\(item)")
            }
        }
        let one = SidebarView.failure(.sources, failed: ["slack"])
        #expect(one == SidebarFailure(help: "Slack failed its last run."))
        #expect(one?.label == "A source failed.")
        #expect(SidebarView.failure(.sources, failed: ["jira", "slack"])?.help == "Jira and Slack failed their last run.")
        #expect(NSImage(systemSymbolName: SidebarFailure.symbol, accessibilityDescription: nil) != nil)
    }

    // Test 2: The failed source line and the empty sections link to Sources and data, and the
    // place they open is that section with no row picked.
    @Test func failedLineOpensSources() throws {
        #expect(FailedSourceNote.link == "Open Sources and data")
        #expect(FailedSourceNote.target == URL(string: "whotoask-window:sources"))
        let words = FailedSourceNote.words(try #require(FailedSourceLine(["jira"])))
        #expect(words.runs.compactMap(\.link) == [FailedSourceNote.target])
        #expect(MainWindowView.emptyLink == FailedSourceNote.link)
        #expect(MainWindowView.place(.sources) == Place(section: .sources, item: nil))
    }

    // Test 3: Sources and data holds Copy as Text, Refresh Now, and Open Settings. Refresh Now
    // binds a key no section uses and acts only on a built index of this Mac's own with no run
    // going, and Open Settings binds no key, since the app menu holds it.
    @Test func toolbar() throws {
        #expect(WindowToolbar.slots(.sources) == [.copyText, .refreshNow, .openSettings])
        #expect(RefreshNowItem.name == "Refresh Now")
        #expect(RefreshNowItem.help == "Read every source again now (⌘R)")
        #expect(OpenSettingsItem.name == "Open Settings")
        #expect(OpenSettingsItem.help == "Tokens, folders, and Open at login are in Settings (⌘,)")
        for symbol in [RefreshNowItem.symbol, OpenSettingsItem.symbol] {
            #expect(NSImage(systemSymbolName: symbol, accessibilityDescription: nil) != nil, "\(symbol)")
        }
        #expect(!SidebarItem.allCases.map { String($0.key.character) }.contains(String(RefreshNowItem.key.character)))
        let status = try SourcesFixture.status()
        let sample: IndexStatus = try Core.decode(fixture("status_sample"))
        #expect(RefreshNowItem.can(status, busy: nil))
        #expect(!RefreshNowItem.can(status, busy: "Refreshing"))
        #expect(!RefreshNowItem.can(sample, busy: nil))
        #expect(!RefreshNowItem.can(nil, busy: nil))
    }
}
