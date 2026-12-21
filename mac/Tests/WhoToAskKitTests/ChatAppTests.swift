import Testing

@testable import WhoToAskKit

// ChatAppTests name the chat app from a channel's link.
struct ChatAppTests {
    // names covers known apps, a workspace subdomain, an unknown host, and no link.
    @Test(arguments: [
        ("https://corp.slack.com/archives/C3", "Slack"),
        ("https://teams.microsoft.com/l/channel/19%3Aabc/General", "Teams"),
        ("https://teams.cloud.microsoft/l/channel/19%3Aabc/General?groupId=g", "Teams"),
        ("https://teams.cloud.microsoft.example.org/l/channel/x", "teams.cloud.microsoft.example.org"),
        ("https://discord.com/channels/1/2", "Discord"),
        ("https://www.chat.example.com/room/7", "chat.example.com"),
        ("not a link", "Not known"),
    ])
    func names(link: String, want: String) {
        #expect(ChatApp.name(for: link) == want)
    }

    // missing gives "Not known" when the channel has no link.
    @Test func missing() {
        #expect(ChatApp.name(for: nil) == "Not known")
    }

    // label puts "#" before a name with no space, such as a Slack channel's, and leaves a name
    // with a space, such as a Teams channel's, as it is.
    @Test(arguments: [
        ("payments", "#payments"),
        ("payments-oncall", "#payments-oncall"),
        ("Payments / General", "Payments / General"),
        ("", ""),
    ])
    func label(name: String, want: String) {
        #expect(ChatApp.label(name) == want)
    }
}
