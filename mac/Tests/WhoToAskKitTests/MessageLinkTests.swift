import Foundation
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// slack is a Slack direct message link.
private let slack = "slack://user?team=T0&id=U1"
// teams is a Teams chat link as the connector builds it.
private let teams = "https://teams.microsoft.com/l/chat/0/0?tenantId=t1&users=ada%40example.com"
// profile is a plain web link that is no message link.
private let profile = "https://corp.example.com/u/1"

// MessageLinkTests check which links message a person, and in which app, so a Slack link is never
// taken for Teams and a Teams link never for Slack.
@MainActor
struct MessageLinkTests {
    // Test 0: The rule of the design: a slack link is Slack, an https link to a Teams chat is
    // Teams, and anything else, a look-alike host included, is neither.
    @Test(arguments: [
        (slack, "Slack"),
        ("SLACK://user?team=T0&id=U1", "Slack"),
        (teams, "Teams"),
        ("HTTPS://Teams.Microsoft.com/l/chat/0/0?users=ada", "Teams"),
        ("https://teams.microsoft.com.example.org/l/chat/0/0?users=ada", nil),
        ("https://teams.microsoft.com/l/channel/19%3Aabc/General", nil),
        ("http://teams.microsoft.com/l/chat/0/0?users=ada", nil),
        ("msteams://teams.microsoft.com/l/chat/0/0?users=ada", nil),
        ("https://corp.slack.com/team/U1", nil),
        (profile, nil),
        ("mailto:ada@example.com", nil),
        ("", nil),
    ] as [(String, String?)])
    func app(link: String, want: String?) {
        #expect(MessageLink.app(for: link) == want)
    }

    // Test 1: preferred takes Slack over Teams wherever each sits, Teams over any other link, and
    // the first other link the app opens when there is no message link.
    @Test(arguments: [
        ([teams, slack], slack),
        ([slack, teams], slack),
        ([profile, teams], teams),
        ([teams], teams),
        ([slack], slack),
        (["file:///etc/passwd", profile], profile),
        (["file:///etc/passwd"], nil),
        ([], nil),
    ] as [([String], String?)])
    func preferred(links: [String], want: String?) {
        #expect(MessageLink.preferred(links) == want)
    }

    // Test 2: messages keeps only message links, Slack first.
    @Test func messages() {
        #expect(MessageLink.messages([profile, teams, slack]) == [slack, teams])
        #expect(MessageLink.messages([profile]).isEmpty)
    }

    // Test 3: A deactivated person with a Teams link has no contact link, as with Slack, while
    // a web link still counts and an active person keeps every link.
    @Test func deactivatedTeams() {
        #expect(SearchModel.contactLinks([teams], deactivated: true).isEmpty)
        #expect(SearchModel.contactLinks([slack, teams, profile], deactivated: true) == [profile])
        #expect(SearchModel.contactLinks([slack, teams], deactivated: false) == [slack, teams])
    }

    // Test 4: The person page names each message link's app and lists every message link, Slack
    // first, falling back to the first link when there is no message link.
    @Test func personPage() {
        #expect(PersonPage.title(slack) == "Message in Slack")
        #expect(PersonPage.title(teams) == "Message in Teams")
        #expect(PersonPage.title(profile) == "Open https")
        #expect(PersonPage.shown([profile, teams, slack]) == [slack, teams])
        #expect(PersonPage.shown([profile, "mailto:ada@example.com"]) == [profile])
        #expect(PersonPage.shown([]).isEmpty)
    }

    // Test 5: The owl's card has one message button per app, Slack first, and none for a closed
    // account.
    @Test func card() throws {
        func card(_ links: [String], deactivated: Bool) throws -> PersonCard {
            let json = try JSONSerialization.data(withJSONObject: [
                "id": "ada@example.com", "name": "Ada", "links": links, "deactivated": deactivated,
            ])
            let person = try JSONDecoder().decode(PersonDetail.self, from: json)
            return PersonCard(person: person, model: SearchModel(core: nil, opener: { _ in true }), openInWindow: {})
        }
        let both = try card([teams, slack, "slack://user?team=T9&id=U9"], deactivated: false)
        #expect(both.messages.map(\.app) == ["Slack", "Teams"])
        #expect(both.messages.map(\.link) == [slack, teams])
        #expect(try card([teams], deactivated: false).messages.map(\.app) == ["Teams"])
        #expect(try card([teams, slack], deactivated: true).messages.isEmpty)
    }
}
