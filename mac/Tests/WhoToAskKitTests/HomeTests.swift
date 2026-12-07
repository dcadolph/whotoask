import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// homeStatus returns an index status holding people, the sample company when sample is set.
func homeStatus(people: Int, sample: Bool = false) -> IndexStatus {
    IndexStatus(people: people, teams: 0, subjects: 0, channels: 0, words: 0, conversations: 0, sources: [:],
                embeddings: false, sealed: false, builtAt: people > 0 ? "2026-12-01T08:50:00Z" : nil, ageSeconds: 0,
                scopes: [], sample: sample, loadedAt: nil, deactivated: nil, hosts: [], excluded: 0,
                policy: PolicyInForce(mode: "strict", locked: false))
}

// homeChanges returns changes with the given names in each group.
func homeChanges(joined: [String] = [], left: [String] = [], teamsAdded: [String] = [],
                 teamsRemoved: [String] = [], channelsAdded: [String] = [],
                 channelsRemoved: [String] = []) -> IndexChanges {
    IndexChanges(peopleJoined: joined, peopleLeft: left, teamsAdded: teamsAdded, teamsRemoved: teamsRemoved,
                 channelsAdded: channelsAdded, channelsRemoved: channelsRemoved)
}

// inventedNames returns count made-up names with no digit in them.
func inventedNames(_ count: Int) -> [String] {
    let first = ["Ada", "Bram", "Cleo", "Dov", "Esme", "Fitz"]
    let last = ["Quillon", "Rasker", "Stoval", "Tamberlin", "Uxley"]
    return (0..<count).map { "\(first[$0 % first.count]) \(last[$0 / first.count % last.count])" }
}

extension ViewTests {
    // HomeTests check what Home shows: its state, its change groups, its pins, its first run, and
    // that it draws with no count about people.
    @MainActor
    @Suite
    struct HomeTests {
        // Test 0: A core that did not open fails first, then a failed read, then a status still
        // loading, then an empty index is the first run, and the sample or people make Home ready.
        @Test func statePick() {
            let empty = homeStatus(people: 0)
            let full = homeStatus(people: 12)
            let sample = homeStatus(people: 0, sample: true)
            #expect(HomeState.pick(coreOpen: false, status: full, statusRead: true, savedError: nil, changesError: nil)
                == .failed("The index is not open."))
            #expect(HomeState.pick(coreOpen: true, status: full, statusRead: true, savedError: "saved broke",
                                   changesError: "changes broke") == .failed("saved broke"))
            #expect(HomeState.pick(coreOpen: true, status: full, statusRead: true, savedError: nil,
                                   changesError: "changes broke") == .failed("changes broke"))
            #expect(HomeState.pick(coreOpen: true, status: nil, statusRead: false, savedError: nil, changesError: nil)
                == .loading)
            #expect(HomeState.pick(coreOpen: true, status: nil, statusRead: true, savedError: nil, changesError: nil)
                == .failed(HomeState.statusFailed))
            #expect(HomeState.pick(coreOpen: true, status: empty, statusRead: true, savedError: nil, changesError: nil)
                == .firstRun)
            #expect(HomeState.pick(coreOpen: true, status: sample, statusRead: true, savedError: nil, changesError: nil)
                == .ready)
            #expect(HomeState.pick(coreOpen: true, status: full, statusRead: true, savedError: nil, changesError: nil)
                == .ready)
        }

        // Test 1: The groups come in the note's order with their labels, empty groups are left out,
        // channels read "#name", names keep the core's order, and no label or field holds a count.
        @Test func changeGroups() throws {
            let changes = homeChanges(joined: ["Bram Rasker", "Ada Quillon"], left: ["Cleo Stoval"],
                                      teamsAdded: ["ledger"], channelsAdded: ["infra"], channelsRemoved: ["old-ops"])
            guard case .groups(let groups) = HomeChanges.groups(changes, people: 40) else {
                Issue.record("everything new for two joined of forty")
                return
            }
            #expect(groups.map(\.label) == ["Joined", "No longer in the index", "Teams added", "Channels added",
                                            "Channels removed"])
            #expect(groups[0].names == ["Bram Rasker", "Ada Quillon"])
            #expect(groups[3].names == ["#infra"])
            #expect(groups[4].names == ["#old-ops"])
            let all = homeChanges(joined: ["a"], left: ["b"], teamsAdded: ["c"], teamsRemoved: ["d"],
                                  channelsAdded: ["e"], channelsRemoved: ["f"])
            guard case .groups(let every) = HomeChanges.groups(all, people: 40) else {
                Issue.record("everything new for one joined of forty")
                return
            }
            #expect(every.map(\.label) == ["Joined", "No longer in the index", "Teams added", "Teams removed",
                                           "Channels added", "Channels removed"])
            for group in every {
                #expect(group.label.rangeOfCharacter(from: .decimalDigits) == nil, "\(group.label)")
            }
            #expect(Mirror(reflecting: every[0]).children.map(\.label) == ["label", "names"])
            #expect(HomeChanges.groups(homeChanges(), people: 40) == .groups([]))
            #expect(HomeChangeRow.rows(.groups([]), shownAll: []) == [.empty("Nothing changed since you last looked.")])
        }

        // Test 2: When the people who joined number at least the people the index holds, and it holds
        // someone, the column gives its one line, and fewer joined or an empty index give the groups.
        @Test func everythingNew() {
            let names = inventedNames(30)
            #expect(HomeChanges.groups(homeChanges(joined: names), people: 30) == .everythingNew)
            #expect(HomeChanges.groups(homeChanges(joined: names), people: 20) == .everythingNew)
            #expect(HomeChanges.groups(homeChanges(joined: names), people: 31)
                == .groups([HomeChangeGroup(label: "Joined", names: names)]))
            #expect(HomeChanges.groups(homeChanges(), people: 0) == .groups([]))
            #expect(HomeChangeRow.rows(.everythingNew, shownAll: [])
                == [.line("Everything in the index is new since you last looked.")])
        }

        // Test 3: The default group's label is left out when it is the only group, every named group
        // is labeled in order, a channel reads "#name", and a pin the index lost says so.
        @Test func pinLabels() {
            let infra = SavedPin(kind: .subject, key: "infra", name: "infra", present: true)
            let channel = SavedPin(kind: .channel, key: "C024", name: "infra", present: true)
            let gone = SavedPin(kind: .subject, key: "retired-subject", name: "retired-subject", present: false)
            let alone = [PinGroupAnswer(name: "Pinned", pins: [infra, channel])]
            #expect(HomePins.rows(alone) == [.pin(infra), .pin(channel)])
            let two = [PinGroupAnswer(name: "Pinned", pins: [infra]), PinGroupAnswer(name: "Platform", pins: [channel, gone])]
            #expect(HomePins.rows(two) == [.group("Pinned"), .pin(infra), .group("Platform"), .pin(channel), .pin(gone)])
            let named = [PinGroupAnswer(name: "Platform", pins: [infra])]
            #expect(HomePins.rows(named) == [.group("Platform"), .pin(infra)])
            #expect(HomePins.rows([]).isEmpty)
            #expect(HomePins.label(infra) == "infra")
            #expect(HomePins.label(channel) == "#infra")
            #expect(HomePins.help(infra) == "Open infra. Right-click to unpin or move it")
            #expect(HomePins.help(channel) == "Open #infra. Right-click to unpin or move it")
            #expect(HomePins.help(gone) == "Not in the index now. It may come back on the next refresh.")
            #expect(HomePins.symbol(.subject) == "tag")
            #expect(HomePins.symbol(.channel) == "number")
            for symbol in [HomePins.symbol(.subject), HomePins.symbol(.channel)] {
                #expect(NSImage(systemSymbolName: symbol, accessibilityDescription: nil) != nil, "\(symbol)")
            }
            #expect(HomePins.empty == "Nothing pinned. Use Pin on a subject or a channel.")
            #expect(HomePins.noAsks == "No saved asks. Use Save Ask on Search.")
        }

        // Test 4: The first run's words are the design note's, and the sample company the third way
        // names holds the people it says.
        @Test func firstRunCopy() async throws {
            #expect(HomeFirstRun.sentence == "I know nothing yet.")
            #expect(HomeFirstRun.lead == "WhoToAsk reads the tools your team already uses and answers who to ask, "
                + "with the reason and the channel. The index stays on this Mac. Start with one of these three.")
            #expect(HomeFirstRun.ways == [
                HomeWay(title: "Pick a folder",
                        text: "Reads the git history of the repositories in a folder you choose. No token is needed, "
                            + "and nothing is fetched.",
                        button: "Choose Folder…", help: "Choose a folder of repositories to read (Return)"),
                HomeWay(title: "Add a token",
                        text: "Slack, Microsoft Teams, GitHub, Jira, Confluence, or PagerDuty. Each uses your own token, kept in the "
                            + "Keychain.",
                        button: "Add a Source…", help: "Open Settings to add a token for a source"),
                HomeWay(title: "Load the sample company",
                        text: "A made-up company of 220 people, to try every section first. Loading it never "
                            + "replaces real data.",
                        button: "Load Sample Company",
                        help: "Load a made-up company to try every section with no token"),
            ])
            #expect(HomeFirstRun.heads.map(\.0) == HomeReady.heads)
            #expect(HomeFirstRun.heads.map(\.1) == ["Subjects and channels you pin show here.",
                                                    "Questions you save on Search show here.",
                                                    "What joins or leaves the index shows here."])
            let dir = tempDir("whotoask-home")
            defer { try? FileManager.default.removeItem(at: dir) }
            let core = try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(MemorySecrets()))
            let got = try await core.importSample(from: try sampleCompany.get())
            #expect(got.people == HomeFirstRun.samplePeople)
            #expect(HomeFirstRun.ways[2].text.contains("\(got.people) people"))
        }

        // Test 5: Home draws with thirty joined names showing the first twelve and Show all, no
        // digit anywhere in the changes column's words, the first run draws, and nothing reaches the
        // screen.
        @Test func homeRenders() async throws {
            let changes = HomeChanges.groups(homeChanges(joined: inventedNames(30), channelsAdded: ["infra"]), people: 200)
            let rows = HomeChangeRow.rows(changes, shownAll: [])
            #expect(rows.filter { if case .name = $0 { true } else { false } }.count == 13)
            #expect(rows.contains(.showAll("Joined")))
            for row in rows {
                #expect(row.text.rangeOfCharacter(from: .decimalDigits) == nil, "\(row.text)")
            }
            let opened = HomeChangeRow.rows(changes, shownAll: ["Joined"])
            #expect(opened.filter { if case .name = $0 { true } else { false } }.count == 31)
            #expect(!opened.contains(.showAll("Joined")))

            let ready = HomeReady(footer: IndexFooter(homeStatus(people: 200)), failed: ["slack"],
                                  saved: SavedModel(core: nil), changes: changes, openSources: {},
                                  openPin: { _ in }, ask: { _ in })
            let hosted = host(ready, size: NSSize(width: 900, height: 700))
            defer { hosted.window.close() }
            await hosted.steady()
            let rep = try hosted.render()
            #expect(rep.pixelsWide > 0 && hosted.view.fittingSize.height > 100, "\(hosted.view.fittingSize)")
            hosted.expectUntouched()

            let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
            let dir = tempDir("whotoask-home")
            defer { try? FileManager.default.removeItem(at: dir) }
            let settings = SettingsModel(dir: dir, open: { try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(MemorySecrets())) },
                                         secrets: MemorySecrets(), places: MemoryPlaces(), defaults: defaults)
            let first = host(HomeFirstRun(settings: settings, openSettings: {}), size: NSSize(width: 900, height: 600))
            defer { first.window.close() }
            await first.steady()
            let drawn = try first.render()
            #expect(drawn.pixelsWide > 0 && first.view.fittingSize.height > 100, "\(first.view.fittingSize)")
            first.expectUntouched()
        }
    }
}
