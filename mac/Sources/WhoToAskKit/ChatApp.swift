import Foundation

// ChatApp names the chat app a channel lives in, read from the channel's link, so a company that
// runs more than one chat app can tell its channels apart.
public enum ChatApp {
    // sources are the index sources channels come from.
    public static let sources = ["slack", "teams"]

    // known maps a link's host, or the domain it ends in, to the app's name.
    static let known: [(String, String)] = [
        ("slack.com", "Slack"),
        ("teams.microsoft.com", "Teams"),
        ("teams.cloud.microsoft", "Teams"),
        ("teams.live.com", "Teams"),
        ("discord.com", "Discord"),
        ("chat.google.com", "Google Chat"),
        ("zoom.us", "Zoom"),
        ("mattermost.com", "Mattermost"),
        ("webex.com", "Webex"),
    ]

    // name returns the app a channel's link opens. A host this list does not know is shown as the
    // host itself, so a new app still reads as something a person can recognize. No link gives
    // "Not known".
    public static func name(for link: String?) -> String {
        guard let link, let host = URL(string: link)?.host?.lowercased(), !host.isEmpty else {
            return "Not known"
        }
        for (domain, name) in known where host == domain || host.hasSuffix("." + domain) {
            return name
        }
        return host.hasPrefix("www.") ? String(host.dropFirst(4)) : host
    }

    // label shows a channel's name with a leading "#" when the name has no space. Slack names never
    // hold one, and every Teams name does, such as "Payments / General", which is shown as it is.
    public static func label(_ name: String) -> String {
        name.isEmpty || name.contains(" ") ? name : "#" + name
    }
}
