import Foundation

// TokenHelp says how to make the token one kind of site needs, in the words the connect wizard
// prints.
public struct TokenHelp: Decodable, Equatable, Sendable {
    // Step is one thing to do.
    public struct Step: Decodable, Equatable, Sendable {
        // text is the whole step, with any scopes written out in it.
        public let text: String
        // scopes are the permissions the step adds, for a button that copies them, nil when none.
        public let scopes: [String]?
    }

    // source is the index source the token is for.
    public let source: String
    // lead names the kind of token and who can make it.
    public let lead: String
    // steps are the things to do, in order.
    public let steps: [Step]
    // note is a line to read after the steps, nil when there is none.
    public let note: String?
    // link is the page the token is made on, nil when it has no fixed address.
    public let link: String?
    // linkLabel says where link goes, nil when there is no link.
    public let linkLabel: String?

    // CodingKeys maps the core's snake case names.
    enum CodingKeys: String, CodingKey {
        case source, lead, steps, note, link
        case linkLabel = "link_label"
    }

    // page is link as an address a browser opens, nil when there is none.
    public var page: URL? { link.flatMap(URL.init(string:)) }

    // kept says where a token goes once it is saved.
    public static let kept = "The token is kept in this Mac's Keychain."
    // sameToken says the token saved on the other Atlassian card works on this one.
    public static let sameToken = "The same token works here."

    // of returns the help for source on a Cloud site, or on one the company runs itself when
    // server is set and the source has such sites. It is nil for a source with no typed token.
    public static func of(_ source: String, server: Bool = false) -> TokenHelp? {
        guard let help = SourceHelp.all.first(where: { $0.cloud.source == source }) else { return nil }
        return server ? help.server ?? help.cloud : help.cloud
    }
}

// SourceHelp is one source's token help, for each kind of site it can have.
public struct SourceHelp: Decodable, Equatable, Sendable {
    // cloud is the help for the usual site.
    public let cloud: TokenHelp
    // server is the help for a site the company runs itself, nil for a source with one kind of site.
    public let server: TokenHelp?

    // CodingKeys names the help nested in the usual site's.
    enum CodingKeys: String, CodingKey {
        case server
    }

    // init reads the usual site's help from the object itself and the other from inside it.
    public init(from decoder: Decoder) throws {
        cloud = try TokenHelp(from: decoder)
        server = try decoder.container(keyedBy: CodingKeys.self).decodeIfPresent(TokenHelp.self, forKey: .server)
    }

    // all is the help for every source that takes a typed token, read from the core once. The
    // words are built into the core, so they are empty only when the core is broken.
    public static let all: [SourceHelp] = (try? Core.tokenHelp()) ?? []
}

// SiteAddress is a Jira or Confluence site address the way it is saved.
public struct SiteAddress: Decodable, Equatable, Sendable {
    // url is the tidied address.
    public let url: String
    // cloud reports whether the site is on Atlassian's own cloud.
    public let cloud: Bool

    // clean tidies raw by the connect wizard's rules, or only trims it when the core cannot say.
    public static func clean(_ raw: String) -> SiteAddress {
        (try? Core.siteAddress(raw))
            ?? SiteAddress(url: raw.trimmingCharacters(in: .whitespacesAndNewlines), cloud: false)
    }
}

// TokenField says what the fields on a source's card hint at while empty, and which clear slips in
// what is typed they point out.
public enum TokenField {
    // Slip is a mistake that shows in the shape of what is typed.
    public struct Slip: Equatable, Sendable {
        // line says what is wrong and what to do.
        public let line: String
        // blocks reports that the value could never work, so it is not saved.
        public let blocks: Bool
    }

    // wrongSlackToken is an app-level Slack token, which reads no channel.
    static let wrongSlackToken = Slip(
        line: "That's a different kind of Slack token. The one you need starts with xoxb-.", blocks: true)
    // cloudOnServer is an Atlassian Cloud address on a card set to a site the company runs itself.
    static let cloudOnServer = Slip(
        line: "Addresses ending in .atlassian.net are Cloud sites. Turn off Server or Data Center for this one.",
        blocks: false)

    // placeholder shows the shape of what goes in the field for the secret name, on a site the
    // company runs itself when server is set.
    public static func placeholder(_ name: String, server: Bool = false) -> String {
        switch name {
        case SecretName.slackToken: return "xoxb-..."
        case SecretName.githubToken: return "github_pat_... or ghp_..."
        case SecretName.jiraURL: return server ? "https://jira.company.com" : "https://your-site.atlassian.net"
        case SecretName.confluenceURL:
            return server ? "https://confluence.company.com" : "https://your-site.atlassian.net"
        case SecretName.jiraEmail, SecretName.confluenceEmail: return "you@company.com"
        case SecretName.jiraToken, SecretName.confluenceToken:
            return server ? "Paste your personal access token" : "Paste your API token"
        case SecretName.pagerdutyToken: return "Paste your read-only key"
        default: return "Not set"
        }
    }

    // slip returns the clear mistake in text, the value of the field for the secret name, nil when
    // there is none. Anything it does not know is left for the first read to judge.
    public static func slip(_ name: String, _ text: String, server: Bool = false) -> Slip? {
        switch name {
        case SecretName.slackToken:
            let token = text.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            return token.hasPrefix("xapp-") ? wrongSlackToken : nil
        case SecretName.jiraURL, SecretName.confluenceURL:
            return server && SiteAddress.clean(text).cloud ? cloudOnServer : nil
        default:
            return nil
        }
    }
}
