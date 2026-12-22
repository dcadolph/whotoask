import Foundation
import Testing

@testable import WhoToAskKit

// slackRun is a recorded read of Slack by an app: with a channel, or in none.
private func slackRun(channels: Int, extra: String = "") -> String {
    #"{"slack":{"public":{"flags":["--episodes"],"ran_at":"2026-12-01T09:00:00Z","found":"#
        + #"{"repos":0,"people":0,"channels":\#(channels),"read":\#(channels)\#(extra)}}}}"#
}

// TokenHelpTests check the token help, the hints and slips of the card fields, and what the settings
// save, through the real core.
@MainActor
struct TokenHelpTests {
    // model returns settings over secrets with record as the directory's past runs when given.
    private func model(_ secrets: MemorySecrets, record: String? = nil) throws -> SettingsModel {
        let dir = tempDir("whotoask-token")
        if let record {
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            try Data(record.utf8).write(to: dir.appendingPathComponent("refresh.json"))
        }
        let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
        return SettingsModel(dir: dir, open: { try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(secrets)) },
                             secrets: secrets, places: MemoryPlaces(), defaults: defaults)
    }

    // Test 0: The core's help is the fixture's, which the Go tests tie to the wizard, for every card
    // that asks for a token and no other, and only Jira and Confluence differ on a Server site.
    @Test func help() throws {
        let want: [SourceHelp] = try Core.decode(fixture("token_help"))
        #expect(!want.isEmpty && SourceHelp.all == want)
        for card in SourceCard.all {
            #expect((card.token != nil) == (TokenHelp.of(card.source) != nil), "\(card.title)")
        }
        let slack = try #require(TokenHelp.of("slack"))
        #expect(slack.steps.count == 5)
        #expect(slack.steps[1].scopes == ["channels:read", "channels:history", "users:read", "users:read.email"])
        #expect(slack.page?.absoluteString == "https://api.slack.com/apps")
        #expect(slack.linkLabel == "Open Slack's app page")
        #expect(TokenHelp.of("slack", server: true) == slack)
        for source in ["jira", "confluence"] {
            let cloud = try #require(TokenHelp.of(source))
            let server = try #require(TokenHelp.of(source, server: true))
            #expect(cloud.page != nil && server.page == nil && cloud != server, "\(source)")
        }
        #expect(TokenHelp.of("pagerduty")?.page == nil)
    }

    // Test 1: An address is tidied by the core's rules.
    @Test func address() throws {
        let want: SiteAddress = try Core.decode(fixture("site_address"))
        #expect(want == SiteAddress(url: "https://acme.atlassian.net", cloud: true))
        #expect(SiteAddress.clean(" acme.atlassian.net/wiki/spaces/ENG?x=1 ") == want)
        #expect(SiteAddress.clean("https://it.acme.com/jira/") == SiteAddress(url: "https://it.acme.com/jira", cloud: false))
    }

    // Test 2: Every typed field but the Teams IDs hints at its shape, and a Server site has its own.
    @Test func placeholders() {
        for name in SourceCard.entered where !SettingsModel.teamsIDNames.contains(name) {
            #expect(TokenField.placeholder(name) != "Not set", "\(name)")
        }
        #expect(TokenField.placeholder(SecretName.slackToken) == "xoxb-...")
        #expect(TokenField.placeholder(SecretName.jiraURL) == "https://your-site.atlassian.net")
        #expect(TokenField.placeholder(SecretName.jiraURL, server: true) == "https://jira.company.com")
        #expect(TokenField.placeholder(SecretName.confluenceURL, server: true) == "https://confluence.company.com")
    }

    // Test 3: An app-level Slack token is a slip that is not saved, a person's or a bot's is none, and
    // a Cloud address on a Server card is pointed out and still saved.
    @Test func slips() {
        #expect(TokenField.slip(SecretName.slackToken, " xapp-1-a")?.blocks == true)
        for fine in ["", "x", "xoxb-1", "xoxp-1"] {
            #expect(TokenField.slip(SecretName.slackToken, fine) == nil, "\(fine)")
        }
        let site = "ACME.atlassian.net/jira"
        #expect(TokenField.slip(SecretName.jiraURL, site, server: true)?.blocks == false)
        #expect(TokenField.slip(SecretName.confluenceURL, site, server: true) != nil)
        #expect(TokenField.slip(SecretName.jiraURL, site) == nil)
        #expect(TokenField.slip(SecretName.jiraURL, "https://notatlassian.net", server: true) == nil)
        #expect(TokenField.slip(SecretName.jiraURL, "", server: true) == nil)
    }

    // Test 4: Saving tidies a site address and shows it, trims a token without showing it, refuses an
    // app-level Slack token over a stored one, and turning the Server switch rewrites nothing.
    @Test func saving() throws {
        let secrets = MemorySecrets()
        let model = try model(secrets)
        model.saveSecret(SecretName.jiraURL, " acme.atlassian.net/jira/software ")
        model.saveSecret(SecretName.confluenceURL, "https://it.acme.com/wiki/?a=b")
        model.saveSecret(SecretName.slackToken, " xoxb-1\n")
        #expect(model.addresses == [SecretName.jiraURL: "https://acme.atlassian.net",
                                    SecretName.confluenceURL: "https://it.acme.com/wiki"])
        #expect(secrets.values[SecretName.jiraURL] == "https://acme.atlassian.net")
        #expect(secrets.values[SecretName.slackToken] == "xoxb-1")
        model.saveSecret(SecretName.slackToken, "xapp-1")
        #expect(secrets.values[SecretName.slackToken] == "xoxb-1")
        #expect(model.lines == ["That's a different kind of Slack token. The one you need starts with xoxb-."])
        model.scopes.jiraServer = true
        #expect(model.addresses[SecretName.jiraURL] == "https://acme.atlassian.net")
        #expect(SourceCard.pick("Jira").fields(in: model.scopes) == [SecretName.jiraURL, SecretName.jiraToken])
        #expect(SourceCard.pick("Confluence").fields(in: model.scopes).count == 3)
    }

    // Test 5: One Atlassian token works on both cards only between two Cloud sites, and only the card
    // without one says so.
    @Test func sameToken() throws {
        let model = try model(MemorySecrets())
        let (jira, confluence) = (SourceCard.pick("Jira"), SourceCard.pick("Confluence"))
        #expect(!model.sameTokenWorks(on: jira) && !model.sameTokenWorks(on: confluence))
        model.saveSecret(SecretName.jiraToken, "t")
        #expect(!model.sameTokenWorks(on: jira) && model.sameTokenWorks(on: confluence))
        #expect(!model.sameTokenWorks(on: SourceCard.pick("GitHub")))
        for path in [\Scopes.jiraServer, \Scopes.confluenceServer] {
            model.scopes[keyPath: path] = true
            #expect(!model.sameTokenWorks(on: confluence))
            model.scopes[keyPath: path] = false
        }
        model.saveSecret(SecretName.confluenceToken, "t")
        #expect(!model.sameTokenWorks(on: confluence))
    }

    // Test 6: A stored app token asks for the invite until a read finds a channel, and a person's
    // token never does.
    @Test func invite() async throws {
        let none = #","in_no_channel":true"#
        let old = #"{"slack":{"public":{"flags":[],"ran_at":"2026-12-01T09:00:00Z"}}}"#
        let cases: [(token: String?, record: String?, want: Bool)] = [
            (nil, nil, false), ("xoxb-1", nil, true), ("xoxp-1", nil, false),
            ("xoxb-1", slackRun(channels: 0), true), ("xoxb-1", slackRun(channels: 3), false),
            ("xoxb-1", slackRun(channels: 3, extra: none), true), ("xoxb-1", old, false),
        ]
        for (n, test) in cases.enumerated() {
            let secrets = MemorySecrets()
            secrets.values[SecretName.slackToken] = test.token
            let model = try model(secrets, record: test.record)
            await model.loadStatus()
            #expect(model.needsSlackInvite == test.want, "case \(n)")
        }
    }
}
