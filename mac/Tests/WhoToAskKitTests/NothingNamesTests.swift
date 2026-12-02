import Foundation
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// NothingNamesTests check the person page's row for someone no source names as working on
// anything, and the sources it lists.
@MainActor
struct NothingNamesTests {
    // scope is one scope of source, run once when ran is set.
    static func scope(_ source: String, ran: Bool, error: String? = nil) -> IndexScope {
        IndexScope(source: source, scope: "\(source):a", ranAt: ran ? "2026-12-01T00:00:00Z" : nil, ageSeconds: 0,
                   attemptedAt: nil, error: error, found: nil)
    }

    // Test 0: The indexed sources are the ones that ran, once each, in Settings order, with an
    // unknown source last and a source that never ran left out.
    @Test func indexedSources() {
        let scopes = [Self.scope("pagerduty", ran: true), Self.scope("git", ran: true), Self.scope("git", ran: true),
                      Self.scope("zulip", ran: true), Self.scope("jira", ran: false, error: "401"),
                      Self.scope("slack", ran: true, error: "timeout")]
        #expect(SettingsModel.indexedSources(scopes) == ["Git", "Slack", "PagerDuty", "zulip"])
        #expect(SettingsModel.indexedSources([]).isEmpty)
    }

    // Test 1 to 3: The row names the sources with "or", the first name, and the reason for a
    // manager, someone else, and no sources at all.
    @Test func words() {
        #expect(PersonPage.nothingNames("Angela Tanner", sources: ["Git", "Jira", "Slack"], manages: true)
            == "Nothing in Git, Jira, or Slack names Angela as working on anything. Managers often show up this "
            + "way, because their team's work carries their reports' names.")
        #expect(PersonPage.nothingNames("Holly Bratton", sources: ["GitHub"], manages: false)
            == "Nothing in GitHub names Holly as working on anything. New hires often show up this way until "
            + "their work lands.")
        #expect(PersonPage.nothingNames("Cher", sources: [], manages: false)
            == "Nothing in the sources this Mac indexed names Cher as working on anything. New hires often show "
            + "up this way until their work lands.")
    }

    // Test 4: The list joins with "or" when asked and "and" by default.
    @Test func listWord() {
        #expect(Count.list(["a", "b"], word: "or") == "a or b")
        #expect(Count.list(["a", "b", "c"], word: "or") == "a, b, or c")
        #expect(Count.list(["a", "b"]) == "a and b")
    }
}
