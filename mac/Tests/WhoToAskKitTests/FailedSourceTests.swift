import Foundation
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// FailedSourceTests check the line a page shows under its title when sources failed.
@MainActor
struct FailedSourceTests {
    // scope is one scope of source, failed when error is set.
    static func scope(_ source: String, error: String? = nil) -> IndexScope {
        IndexScope(source: source, scope: "\(source):a", ranAt: nil, ageSeconds: 0, attemptedAt: nil, error: error,
                   found: nil)
    }

    // Test 0: The window and the menu name the same sources, once each and sorted, leaving out a
    // source missing a secret it needs.
    @Test func sameSourcesAsTheMenu() {
        let scopes = [Self.scope("slack", error: "401"), Self.scope("git", error: "lost"), Self.scope("git", error: "lost"),
                      Self.scope("jira", error: "no token"), Self.scope("confluence")]
        let saved = Set(SecretName.required(by: "slack", in: Scopes()))
        #expect(SettingsModel.failedSources(scopes, saved: saved, reading: Scopes()) == ["git", "slack"])
        #expect(SettingsModel.refreshFailure(scopes, saved: saved, reading: Scopes())
            == "Last refresh failed for Git, Slack. Open Settings to see why.")
        #expect(SettingsModel.failedSources([Self.scope("git")], saved: [], reading: Scopes()).isEmpty)
    }

    // Test 1 to 4: The words for none, one, Slack, and two sources.
    @Test func words() {
        #expect(FailedSourceLine([]) == nil)
        let slack = FailedSourceLine(["slack"])
        #expect(slack?.lead == "Slack failed")
        #expect(slack?.rest == "its last run. People and channels from Slack may be out of date.")
        #expect(FailedSourceLine(["jira"])?.rest == "its last run. Subjects and people from Jira may be out of date.")
        let two = FailedSourceLine(["jira", "slack"])
        #expect(two?.lead == "Jira and Slack failed")
        #expect(two?.rest == "their last run. What came from them may be out of date.")
    }

    // Test 6: Microsoft Teams is named in full, says it holds people and channels, counts as a
    // failure only while its sign-in is stored, and a channel page names each chat source that
    // failed and no other.
    @Test func teams() {
        let teams = FailedSourceLine(["teams"])
        #expect(teams?.lead == "Microsoft Teams failed")
        #expect(teams?.rest == "its last run. People and channels from Microsoft Teams may be out of date.")
        #expect(FailedSourceLine(["slack", "teams"])?.lead == "Slack and Microsoft Teams failed")
        let scopes = [Self.scope("teams", error: "AADSTS70000"), Self.scope("slack", error: "401"),
                      Self.scope("jira", error: "no token")]
        let signedOut: Set<String> = [SecretName.teamsTenant, SecretName.teamsClientID, SecretName.slackToken]
        #expect(SettingsModel.failedSources(scopes, saved: signedOut, reading: Scopes()) == ["slack"])
        let signedIn = signedOut.union([SecretName.teamsRefreshToken])
        let failed = SettingsModel.failedSources(scopes, saved: signedIn, reading: Scopes())
        #expect(failed == ["slack", "teams"])
        #expect(failed.filter(ChatApp.sources.contains) == ["slack", "teams"])
        #expect(["git", "teams"].filter(ChatApp.sources.contains) == ["teams"])
    }

    // Test 5: The line reads as one sentence and only the link's words carry the link.
    @Test func linkOnlyOnItsWords() throws {
        let line = try #require(FailedSourceLine(["slack"]))
        let text = FailedSourceNote.words(line)
        #expect(String(text.characters)
            == "Slack failed its last run. People and channels from Slack may be out of date. Open Sources and data")
        let linked = text.runs.filter { $0.link != nil }.map { String(text[$0.range].characters) }
        #expect(linked == [FailedSourceNote.link])
        #expect(text.runs.first { $0.link != nil }?.link == FailedSourceNote.target)
    }
}
