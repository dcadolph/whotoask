import Foundation

// MessageLink reads which chat app a person's link opens a message in. The core's messageApp and
// the web page's messageApp apply the same rule, so a Slack link is never taken for Teams, nor a
// Teams link for Slack.
public enum MessageLink {
    // app names the chat app link messages a person in: "Slack" for a slack link, "Teams" for an
    // https link to a Teams chat on teams.microsoft.com, and nil for any other link.
    public static func app(for link: String) -> String? {
        guard let url = URL(string: link), let scheme = url.scheme?.lowercased() else { return nil }
        if scheme == "slack" {
            return "Slack"
        }
        if scheme == "https", url.host?.lowercased() == "teams.microsoft.com", url.path.hasPrefix("/l/chat/") {
            return "Teams"
        }
        return nil
    }

    // preferred returns the link Enter opens: the Slack link when there is one, else the Teams
    // link, else the first other link the app opens, and nil when links hold none of these.
    public static func preferred(_ links: [String]) -> String? {
        links.first { app(for: $0) == "Slack" }
            ?? links.first { app(for: $0) == "Teams" }
            ?? links.first { SearchModel.openable($0) != nil }
    }

    // messages returns every message link in links, the Slack ones first, then the Teams ones, each
    // in the order given.
    public static func messages(_ links: [String]) -> [String] {
        links.filter { app(for: $0) == "Slack" } + links.filter { app(for: $0) == "Teams" }
    }
}
