import Foundation
import WhoToAskCore
import Security
import Testing

@testable import WhoToAskKit

// SettingsLayoutTests check the tabs and source cards the settings window is built from, and the
// Privacy tab's line and Reset action through the real core.
@MainActor
struct SettingsLayoutTests {
    // Test 0: The window shows General, Appearance, Sources, Index, and Privacy in that order,
    // each with a name and a symbol, so Appearance is second.
    @Test func tabs() {
        #expect(SettingsTab.allCases.map(\.title) == ["General", "Appearance", "Sources", "Index", "Privacy"])
        #expect(SettingsTab.allCases[1] == .appearance)
        #expect(Set(SettingsTab.allCases.map(\.symbol)).count == SettingsTab.allCases.count)
        #expect(!SettingsTab.allCases.contains { $0.symbol.isEmpty })
    }

    // Test 1: Every token source and every place has exactly one card, every secret a person types
    // sits on the card of the source that needs it, and the cards show in the agreed order.
    @Test func sourceCards() {
        let cards = SourceCard.all
        #expect(cards.map(\.title) == ["Folders and files", "Slack", "Microsoft Teams", "GitHub", "Jira", "Confluence",
                                       "PagerDuty"])
        #expect(Set(cards.map(\.id)).count == cards.count)
        var everything = Scopes()
        everything.githubRepos = "o/a"
        everything.jiraProjects = "A"
        everything.confluenceSpaces = "B"
        let tokenSources = IndexJob.forTokens(everything) { _ in true }.map(\.source)
        #expect(cards.map(\.source).filter { !$0.isEmpty } == tokenSources)
        #expect(cards.flatMap(\.slots) == BookmarkSlot.allCases)
        #expect(SourceCard.stored.count == Set(SourceCard.stored).count)
        for card in cards where !card.source.isEmpty {
            #expect(Set(SecretName.required(by: card.source, in: Scopes())).isSubset(of: card.secrets + card.signedIn), "\(card.title)")
        }
        #expect(!SourceCard.stored.contains(SecretName.indexKey))
        #expect(!SourceCard.stored.contains(SecretName.scopes))
        #expect(!SourceCard.entered.contains(SecretName.teamsRefreshToken))
    }

    // Test 2: A token card is set up once every secret its source needs is saved and, for GitHub,
    // Jira, and Confluence, its scope is filled in. With the secrets saved and no scope it says what
    // to add. An optional secret does not count, and the places card is set up once any place is
    // picked.
    @Test func state() throws {
        let none = Scopes()
        var filled = Scopes()
        filled.jiraProjects = "KAFKA"
        filled.confluenceSpaces = "ENG"
        let jira = try #require(SourceCard.all.first { $0.source == "jira" })
        let jiraSaved: Set<String> = [SecretName.jiraURL, SecretName.jiraEmail, SecretName.jiraToken]
        #expect(jira.state(saved: [], placed: [], scopes: filled) == .notSetUp)
        let noURL: Set<String> = [SecretName.jiraToken, SecretName.jiraEmail]
        #expect(jira.state(saved: noURL, placed: [.git], scopes: filled) == .notSetUp)
        #expect(jira.state(saved: jiraSaved, placed: [], scopes: filled) == .setUp)
        #expect(jira.state(saved: jiraSaved, placed: [], scopes: none) == .needs("Needs a project"))
        var blank = Scopes()
        blank.jiraProjects = " , ,"
        #expect(jira.state(saved: jiraSaved, placed: [], scopes: blank) == .needs("Needs a project"))

        let confluence = try #require(SourceCard.all.first { $0.source == "confluence" })
        let confluenceSaved: Set<String> = [SecretName.confluenceURL, SecretName.confluenceEmail, SecretName.confluenceToken]
        #expect(confluence.state(saved: confluenceSaved, placed: [], scopes: none) == .needs("Needs a space"))
        #expect(confluence.state(saved: confluenceSaved, placed: [], scopes: filled) == .setUp)

        // A Cloud site needs the email, each card its own, and a site the company runs itself does not.
        var server = filled
        server.jiraServer = true
        server.confluenceServer = true
        let jiraNoEmail = jiraSaved.subtracting([SecretName.jiraEmail])
        #expect(jira.state(saved: jiraNoEmail, placed: [], scopes: filled) == .notSetUp)
        #expect(jira.state(saved: jiraNoEmail, placed: [], scopes: server) == .setUp)
        let confluenceNoEmail = jiraSaved.union(confluenceSaved).subtracting([SecretName.confluenceEmail])
        #expect(confluence.state(saved: confluenceNoEmail, placed: [], scopes: filled) == .notSetUp)
        #expect(confluence.state(saved: confluenceNoEmail, placed: [], scopes: server) == .setUp)

        let github = try #require(SourceCard.all.first { $0.source == "github" })
        #expect(github.state(saved: [], placed: [], scopes: none) == .notSetUp)
        #expect(github.state(saved: [SecretName.githubToken], placed: [], scopes: none) == .needs("Needs a repository"))
        var repos = Scopes()
        repos.githubRepos = "o/a"
        #expect(github.state(saved: [SecretName.githubToken], placed: [], scopes: repos) == .setUp)
        var org = Scopes()
        org.githubOrg = " acme "
        #expect(github.state(saved: [SecretName.githubToken], placed: [], scopes: org) == .setUp)

        let slack = try #require(SourceCard.all.first { $0.source == "slack" })
        #expect(slack.state(saved: [SecretName.githubToken], placed: [.git], scopes: none) == .notSetUp)
        #expect(slack.state(saved: [SecretName.slackToken], placed: [], scopes: none) == .setUp)
        let pagerduty = try #require(SourceCard.all.first { $0.source == "pagerduty" })
        #expect(pagerduty.state(saved: [SecretName.pagerdutyToken], placed: [], scopes: none) == .setUp)
        let places = try #require(SourceCard.all.first { !$0.slots.isEmpty })
        #expect(places.state(saved: Set(SourceCard.entered), placed: [], scopes: filled) == .notSetUp)
        for slot in BookmarkSlot.allCases {
            #expect(places.state(saved: [], placed: [slot], scopes: none) == .setUp)
        }
    }

    // Test 6: A card reads set up exactly when Index Now runs its source, for every token card and
    // every way the scopes can be filled in.
    @Test func stateMatchesIndexJobs() {
        var repos = Scopes()
        repos.githubRepos = "o/a"
        var org = Scopes()
        org.githubOrg = "acme"
        var blank = Scopes()
        blank.githubRepos = " , "
        blank.githubOrg = "  "
        blank.jiraProjects = ","
        blank.confluenceSpaces = " "
        var everything = Scopes()
        everything.githubRepos = "o/a"
        everything.jiraProjects = "A"
        everything.confluenceSpaces = "B"
        var server = everything
        server.jiraServer = true
        server.confluenceServer = true
        let noEmail = Set(SourceCard.stored).subtracting([SecretName.jiraEmail, SecretName.confluenceEmail])
        for (n, scopes) in [Scopes(), repos, org, blank, everything, server].enumerated() {
            for saved in [Set(SourceCard.entered), Set(SourceCard.stored), noEmail] {
                let runs = Set(IndexJob.forTokens(scopes) { saved.contains($0) }.map(\.source))
                for card in SourceCard.all where !card.source.isEmpty {
                    let state = card.state(saved: saved, placed: [], scopes: scopes)
                    #expect((state == .setUp) == runs.contains(card.source), "scopes \(n), \(card.title)")
                }
            }
        }
    }

    // Test 8: The Microsoft Teams card types the tenant and client ID in plain fields and is set up
    // only once a sign-in is stored beside them. With both IDs and no sign-in it needs one, with
    // either ID missing it is not set up whatever else is stored, and with all three it is set up.
    // Its scope never holds it back.
    @Test func teamsCardState() throws {
        let teams = try #require(SourceCard.all.first { $0.source == "teams" })
        #expect(teams.title == "Microsoft Teams")
        #expect(teams.symbol == "bubble.left.and.bubble.right")
        #expect(teams.secrets == [SecretName.teamsTenant, SecretName.teamsClientID])
        #expect(teams.signedIn == [SecretName.teamsRefreshToken])
        #expect(teams.state(saved: [], placed: [], scopes: Scopes()) == .notSetUp)
        let three: [String] = [SecretName.teamsTenant, SecretName.teamsClientID, SecretName.teamsRefreshToken]
        for name in three {
            #expect(teams.state(saved: [name], placed: [.git], scopes: Scopes()) == .notSetUp, "only \(name)")
        }
        let ids: Set<String> = [SecretName.teamsTenant, SecretName.teamsClientID]
        #expect(teams.state(saved: ids, placed: [.git], scopes: Scopes()) == .needs("Needs sign-in"))
        #expect(teams.state(saved: ids.union([SecretName.slackToken]), placed: [], scopes: Scopes()) == .needs("Needs sign-in"))
        for id in ids {
            let noID = Set(three.filter { $0 != id })
            #expect(teams.state(saved: noID, placed: [], scopes: Scopes()) == .notSetUp, "without \(id)")
        }
        #expect(teams.state(saved: Set(three), placed: [], scopes: Scopes()) == .setUp)
        #expect(SecretName.required(by: "teams", in: Scopes()) == three)
        for card in SourceCard.all where card.signedIn.isEmpty {
            let all = Set(SourceCard.entered).subtracting(SecretName.required(by: card.source, in: Scopes()).suffix(1))
            #expect(card.state(saved: all, placed: [], scopes: Scopes()) != .needs("Needs sign-in"), "\(card.title)")
        }
    }

    // Test 3: The Privacy line says when the index is not open, and says the index is not
    // encrypted when it opened without a key.
    @Test func privacyLine() async throws {
        let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
        let closed = SettingsModel(dir: tempDir("whotoask-data"), open: { throw KeychainError(status: errSecInteractionNotAllowed) },
                                   secrets: MemorySecrets(), places: MemoryPlaces(), defaults: defaults)
        await closed.loadStatus()
        #expect(closed.privacy == "The index is not open.")
        let dir = tempDir("whotoask-data")
        defer { try? FileManager.default.removeItem(at: dir) }
        let open = SettingsModel(dir: dir, open: { try Core.open(dir: dir, key: "", secrets: KeychainSecrets()) },
                                 secrets: MemorySecrets(), places: MemoryPlaces(), defaults: defaults)
        await open.loadStatus()
        let sealed = try #require(open.status?.sealed)
        #expect(open.privacy.hasPrefix(sealed ? "The index is encrypted on disk." : "The index is not encrypted on disk."))
    }

    // Test 4: Reset deletes every token, scope, place, the index, and its key, and refuses while a
    // run is going.
    @Test func reset() async throws {
        let repo = try gitRepo()
        let dir = tempDir("whotoask-data")
        defer {
            try? FileManager.default.removeItem(at: repo)
            try? FileManager.default.removeItem(at: dir)
        }
        let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
        let secrets = MemorySecrets()
        let places = MemoryPlaces()
        let model = SettingsModel(dir: dir, open: { try Core.open(dir: dir, key: "", secrets: KeychainSecrets()) },
                                  secrets: secrets, places: places, defaults: defaults)
        await model.pick(repo, as: .git)
        #expect(model.status?.scopes.count == 1)

        // Tokens are saved only after the run, so no run ever reaches a real service with them.
        async let running: Void = model.indexAll()
        while model.busy == nil { await Task.yield() }
        await model.reset()
        #expect(model.lines.first?.hasSuffix("is still running. Try again when it finishes.") == true)
        #expect(places.has(.git))
        await running

        for name in SourceCard.stored {
            model.saveSecret(name, "value")
        }
        model.scopes.jiraProjects = "KAFKA"
        secrets.values[SecretName.indexKey] = "old key"
        #expect(model.saved == Set(SourceCard.stored))
        #expect(model.teamsSignedIn)
        await model.reset()
        #expect(model.lines == ["Reset. Nothing is kept."])
        #expect(secrets.values[SecretName.indexKey] == nil)
        #expect(secrets.values[SecretName.scopes] == nil)
        #expect(model.saved.isEmpty)
        #expect(model.placeNames.isEmpty)
        #expect(BookmarkSlot.allCases.allSatisfy { !places.has($0) })
        #expect(SourceCard.stored.allSatisfy { secrets.values[$0] == nil })
        #expect(!model.teamsSignedIn)
        #expect(model.scopes == Scopes())
        #expect(Scopes.load(secrets) == Scopes())
        #expect(model.status?.scopes.isEmpty == true)
        #expect(model.status?.builtAt == nil)
        #expect(model.status?.people == 0)
        #expect(!FileManager.default.fileExists(atPath: dir.path))
        #expect(places.open == 0)
        await model.refresh()
        #expect(model.lines == ["Nothing to refresh yet. Index something first."])
    }

    // Test 5: A source list row's title picks its card, and a title no card has, or none, picks the first.
    @Test func pick() {
        #expect(SourceCard.pick("Jira").title == "Jira")
        #expect(SourceCard.pick("PagerDuty").title == "PagerDuty")
        #expect(SourceCard.pick("nope").title == "Folders and files")
        #expect(SourceCard.pick(nil).title == "Folders and files")
        for card in SourceCard.all {
            #expect(SourceCard.pick(card.title) == card)
        }
    }

    // Test 7: The source list says each state in words under the card's title, and every card
    // says in one sentence of its own what its source reads.
    @Test func stateWordsAndReads() {
        #expect(CardState.setUp.words == "Set up")
        #expect(CardState.notSetUp.words == "Not set up")
        #expect(CardState.needs("Needs a repository").words == "Needs a repository")
        let saved: Set<String> = [SecretName.slackToken, SecretName.teamsTenant, SecretName.teamsClientID]
        let words = SourceCard.all.map { $0.state(saved: saved, placed: [.csv], scopes: Scopes()).words }
        #expect(words == ["Set up", "Set up", "Needs sign-in", "Not set up", "Not set up", "Not set up", "Not set up"])
        let reads = SourceCard.all.map(\.reads)
        #expect(Set(reads).count == reads.count)
        for (card, line) in zip(SourceCard.all, reads) {
            #expect(line.hasSuffix(".") && !line.contains(";") && !line.contains("\u{2014}"), "\(card.title): \(line)")
            #expect(line.first?.isUppercase == true, "\(card.title): \(line)")
        }
        #expect(SourceCard.pick("Microsoft Teams").reads.hasSuffix("Chats and files are never read."))
    }

    // Test 8: The Appearance tab shows every theme color once, in five groups of 6, 4, 6, 3, and 2,
    // in the token order, each color with a plain name of its own.
    @Test func themeGroups() {
        #expect(ThemeGroup.allCases.map(\.title) == ["Surfaces", "Text and lines", "Color", "Owl band", "State marks"])
        #expect(ThemeGroup.allCases.map(\.tokens.count) == [6, 4, 6, 3, 2])
        #expect(ThemeGroup.allCases.flatMap(\.tokens) == ThemeToken.allCases)
        #expect(Set(ThemeToken.allCases.map(\.title)).count == 21)
        #expect(ThemeToken.secondText.title == "Second text")
        #expect(ThemeToken.bandPrompt.title == "Band prompt")
    }
}
