import Foundation

// WhoToAskLink is a whotoask:// link by section 6 of the W9 design note. A link only navigates:
// it opens Home, Pages, History, Search, a subject, a channel, or a page. No form runs an export,
// a forget, an index, or any other write, and every other form is refused before anything runs.
public enum WhoToAskLink: Equatable, Hashable, Sendable {
    // home opens Home.
    case home
    // pages opens Pages.
    case pages
    // history opens History.
    case history
    // search opens Search, asking the question when there is one.
    case search(String?)
    // subject opens Subjects on the subject with the name.
    case subject(String)
    // channel opens Channels on the channel with the id or name.
    case channel(String)
    // page opens Pages on the page with the id.
    case page(String)

    // scheme is the link scheme the app declares.
    public static let scheme = "whotoask"
    // maxName is the longest subject or channel name a link holds.
    public static let maxName = 200
    // maxQuestion is the longest question a link holds.
    public static let maxQuestion = 500

    // parse returns the link url names, nil when url is any form section 6.2 does not allow.
    public static func parse(_ url: URL) -> WhoToAskLink? {
        guard let parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              parts.scheme?.lowercased() == scheme,
              parts.user == nil, parts.password == nil, parts.port == nil, parts.fragment == nil,
              let host = parts.host?.lowercased(), !host.isEmpty
        else { return nil }
        let path = parts.percentEncodedPath
        if host != "search", parts.percentEncodedQuery != nil { return nil }
        switch host {
        case "home": return path.isEmpty ? .home : nil
        case "pages": return path.isEmpty ? .pages : nil
        case "history": return path.isEmpty ? .history : nil
        case "search": return path.isEmpty ? search(parts) : nil
        case "subject": return component(path).flatMap { name($0) }.map(WhoToAskLink.subject)
        case "channel": return component(path).flatMap { name($0) }.map(WhoToAskLink.channel)
        case "page": return component(path).flatMap { pageID($0) }.map(WhoToAskLink.page)
        default: return nil
        }
    }

    // url is the link as a URL, in the form parse reads back to the same link.
    public var url: URL {
        let text: String
        switch self {
        case .home: text = "home"
        case .pages: text = "pages"
        case .history: text = "history"
        case .search(nil): text = "search"
        case .search(let question?): text = "search?q=" + Self.encode(question, allowed: Self.queryAllowed)
        case .subject(let name): text = "subject/" + Self.encode(name, allowed: Self.pathAllowed)
        case .channel(let name): text = "channel/" + Self.encode(name, allowed: Self.pathAllowed)
        case .page(let id): text = "page/" + Self.encode(id, allowed: Self.pathAllowed)
        }
        guard let url = URL(string: "\(Self.scheme)://\(text)") else {
            preconditionFailure("WhoToAskLink.url: \(text) is not a URL")
        }
        return url
    }

    // pathAllowed is what a path component keeps unencoded: the path's characters less "/".
    private static let pathAllowed = CharacterSet.urlPathAllowed.subtracting(CharacterSet(charactersIn: "/"))
    // queryAllowed is what the question keeps unencoded: the query's characters less "&", "=",
    // "+", and "#".
    private static let queryAllowed = CharacterSet.urlQueryAllowed.subtracting(CharacterSet(charactersIn: "&=+#"))

    // encode percent-encodes text, keeping only allowed.
    private static func encode(_ text: String, allowed: CharacterSet) -> String {
        text.addingPercentEncoding(withAllowedCharacters: allowed) ?? text
    }

    // search reads Search's query: none, or exactly one q holding a question.
    private static func search(_ parts: URLComponents) -> WhoToAskLink? {
        guard parts.percentEncodedQuery != nil else { return .search(nil) }
        guard let items = parts.queryItems, items.count == 1, items[0].name == "q",
              let question = items[0].value, valid(question, max: maxQuestion)
        else { return nil }
        return .search(question)
    }

    // component returns the one path component of path, decoded, nil when there is not exactly
    // one or it does not decode.
    private static func component(_ path: String) -> String? {
        let parts = path.split(separator: "/", omittingEmptySubsequences: false)
        guard parts.count == 2, parts[0].isEmpty else { return nil }
        return String(parts[1]).removingPercentEncoding
    }

    // name returns text when it is a name a link may hold.
    private static func name(_ text: String) -> String? {
        valid(text, max: maxName) ? text : nil
    }

    // pageID returns text when it is a page id: 16 lowercase hex characters.
    private static func pageID(_ text: String) -> String? {
        text.count == 16 && text.allSatisfy { "0123456789abcdef".contains($0) } ? text : nil
    }

    // valid reports whether text is 1 to max characters with no control character.
    private static func valid(_ text: String, max: Int) -> Bool {
        (1...max).contains(text.count)
            && text.unicodeScalars.allSatisfy { !CharacterSet.controlCharacters.contains($0) }
    }
}
