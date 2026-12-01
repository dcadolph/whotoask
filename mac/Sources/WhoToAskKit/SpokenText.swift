import Foundation

// SpokenText writes what VoiceOver reads for the window's rows and links, by section 12.1 of the
// window's design note, so every page and the owl say a person the same way.
public enum SpokenText {
    // person is one person row as one element: the name, "Account closed" right after it for a
    // closed account, the role, then "On record because" and the reasons with commas. Empty parts
    // are left out.
    public static func person(name: String, role: String, closed: Bool, reasons: [String] = []) -> String {
        var parts = [name]
        if closed { parts.append("Account closed") }
        if !role.isEmpty { parts.append(role) }
        if !reasons.isEmpty { parts.append("On record because " + reasons.joined(separator: ", ")) }
        return parts.joined(separator: ", ")
    }

    // link is a link to an outside tool: its words, then where it goes, as in "Open in Slack,
    // database-migrations".
    public static func link(_ words: String, to place: String) -> String {
        "\(words), \(place)"
    }

    // hint is a tooltip as a VoiceOver hint: the same words with the shortcut in parentheses at
    // the end taken off, and a closing period.
    public static func hint(_ tooltip: String) -> String {
        var text = tooltip
        if text.hasSuffix(")"), let open = text.range(of: " (", options: .backwards) {
            text = String(text[..<open.lowerBound])
        }
        return text.hasSuffix(".") ? text : text + "."
    }
}
