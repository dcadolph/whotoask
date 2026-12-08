import Foundation

// TeamsSetup holds the words the Microsoft Teams card hands a person to send to their Microsoft
// admin: the request that asks for the app registration, and the details of a refused sign-in.
public enum TeamsSetup {
    // permissions are the delegated Microsoft Graph permissions the registration needs, in the
    // order the sign-in asks for them.
    public static let permissions = [
        "offline_access", "User.Read", "Team.ReadBasic.All", "Channel.ReadBasic.All",
        "ChannelMessage.Read.All", "User.ReadBasic.All",
    ]

    // tenantLabel names the tenant ID the way the registration's Overview page does.
    public static let tenantLabel = "Directory (tenant) ID"
    // clientLabel names the client ID the way the registration's Overview page does.
    public static let clientLabel = "Application (client) ID"

    // request is the message a person sends their admin, with the redirect address the Mac app
    // needs registered.
    public static func request(redirect: String) -> String {
        """
        Subject: Please register WhoToAsk for Microsoft Teams

        Hello,

        I would like to use WhoToAsk, a Mac app that shows who to ask about a topic. To read \
        Microsoft Teams it needs an app registration in our Microsoft Entra directory. It takes \
        about 10 minutes, once for the whole organization, and needs a Cloud Application \
        Administrator or higher.

        What it reads: the channels of the teams the signed-in person belongs to and the messages \
        in them, as that person, and the names and basic profiles of people in the directory, so \
        it can tie each message to a person. It never reads chats, files, or who belongs to a \
        team, and it cannot write anything. No client secret is created, and nothing goes through a WhoToAsk \
        server.

        The steps, in the Microsoft Entra admin center:

        1. App registrations, New registration. Name it WhoToAsk. Under Supported account types \
        choose Accounts in this organizational directory only.

        2. Authentication, Add a platform, Mobile and desktop applications. Add this redirect \
        URI, spelled exactly:

            \(redirect)

        For people who use the WhoToAsk command line, also add http://localhost. Leave Allow \
        public client flows off.

        3. API permissions, Add a permission, Microsoft Graph, Delegated permissions. Add these six:

        \(permissions.map { "    " + $0 }.joined(separator: "\n"))

        4. Select Grant admin consent for our organization. ChannelMessage.Read.All needs it, and \
        nobody can sign in until it is done.

        5. From Overview, send me these two values. Neither is a secret:

            \(clientLabel), which WhoToAsk calls Client ID
            \(tenantLabel), which WhoToAsk calls Tenant ID

        Thank you.
        """
    }

    // tenantHint says what a tenant ID looks like when value, trimmed, is not one: a 36-character
    // directory ID or a domain such as contoso.onmicrosoft.com. It is nil for a good value and
    // for an empty one, which the field's prompt covers.
    public static func tenantHint(_ value: String) -> String? {
        let value = value.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !value.isEmpty, !isGUID(value), !isDomain(value) else { return nil }
        return "Use a domain or the 36-character ID."
    }

    // clientHint says what a client ID looks like when value, trimmed, is not one: the
    // 36-character application ID. It is nil for a good value and for an empty one.
    public static func clientHint(_ value: String) -> String? {
        let value = value.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !value.isEmpty, !isGUID(value) else { return nil }
        return "Use the 36-character ID on the Overview page."
    }

    // hint is the shape hint for the Teams ID stored as name, nil for any other name.
    public static func hint(_ name: String, _ value: String) -> String? {
        switch name {
        case SecretName.teamsTenant: tenantHint(value)
        case SecretName.teamsClientID: clientHint(value)
        default: nil
        }
    }

    // wellFormed reports whether value, trimmed, has the shape of the Teams ID stored as name.
    public static func wellFormed(_ name: String, _ value: String) -> Bool {
        let value = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return !value.isEmpty && hint(name, value) == nil
    }

    // isGUID reports whether value is an ID of 32 hex digits in groups of 8, 4, 4, 4, and 12.
    static func isGUID(_ value: String) -> Bool {
        value.range(of: "^[0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}$", options: .regularExpression) != nil
    }

    // isDomain reports whether value is a domain name of at least two labels ending in letters.
    static func isDomain(_ value: String) -> Bool {
        value.range(of: "^([A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?\\.)+[A-Za-z]{2,}$", options: .regularExpression) != nil
    }

    // details is what a person sends their admin after a sign-in that did not go through: what
    // Microsoft answered when it did, which registration it was, and the likely fix.
    public static func details(_ trouble: TeamsTrouble, tenant: String, clientID: String, redirect: String) -> String {
        var lines = ["WhoToAsk could not sign in to Microsoft Teams."]
        if let code = trouble.code {
            lines.append("Microsoft answered: \(code)")
        }
        lines.append("\(tenantLabel): \(tenant)")
        lines.append("\(clientLabel): \(clientID)")
        switch trouble {
        case .consent:
            lines.append("Likely fix: in the Microsoft Entra admin center, open App registrations, WhoToAsk, "
                + "API permissions, and select Grant admin consent for the organization. "
                + "ChannelMessage.Read.All needs it.")
        case .platform:
            lines.append("Likely fix: in the Microsoft Entra admin center, open App registrations, WhoToAsk, "
                + "Authentication. Remove \(redirect) from Web and add it under Mobile and desktop applications.")
        case .closed:
            lines.append("The sign-in closed before Microsoft answered, so WhoToAsk has no code from it. "
                + "If Microsoft's page showed an error, these are the likely fixes:")
            lines.append("Need admin approval, or AADSTS65001: in App registrations, WhoToAsk, API permissions, "
                + "select Grant admin consent for the organization.")
            lines.append("AADSTS50011, the redirect URI does not match: in App registrations, WhoToAsk, "
                + "Authentication, add \(redirect) under Mobile and desktop applications, spelled exactly.")
            lines.append("AADSTS700016 or AADSTS90002, the application or tenant was not found: check that "
                + "the two IDs above are the ones on the registration's Overview page and are not swapped.")
        case .noRefresh:
            lines.append("Likely fix: in App registrations, WhoToAsk, API permissions, add the delegated "
                + "Microsoft Graph permission offline_access and grant admin consent again.")
        default:
            lines.append("The registration needs the redirect URI \(redirect) under Mobile and desktop "
                + "applications, these delegated Microsoft Graph permissions: \(permissions.joined(separator: ", ")), "
                + "and admin consent granted.")
        }
        return lines.joined(separator: "\n")
    }
}

// TeamsTrouble is a Microsoft Teams sign-in that did not go through, as the card's note says it.
public enum TeamsTrouble: Equatable, Sendable {
    // closed is a sign-in that closed before Microsoft answered: the person closed Microsoft's
    // page, canceled the alert asking to use it, or closed it after an error the page showed and
    // never sent back, such as missing consent or a redirect URI that does not match.
    case closed
    // consent is Microsoft denying access, holding its code, most often for want of admin consent.
    case consent(String)
    // platform is a registration that expects a client secret, holding Microsoft's code.
    case platform(String)
    // noRefresh is Microsoft signing in without the lasting sign-in WhoToAsk keeps, which a
    // registration without offline_access gives.
    case noRefresh
    // tenant is a tenant ID the core would not put in an address.
    case tenant
    // clientID is a client ID the core would not put in an address.
    case clientID
    // refused is any other answer from Microsoft, holding its code.
    case refused(String)
    // other is a failure Microsoft did not answer, holding a plain sentence that says what to do.
    case other(String)

    // refusedOpening is how the core's sentence starts when Microsoft answered, before the code
    // in parentheses.
    private static let refusedOpening = "Microsoft refused the Teams sign-in ("

    // init reads sentence, the core's sentence for a sign-in that failed as Settings words it, or
    // the sign-in page's own error. Only a sentence that says Microsoft refused carries a code, so
    // parentheses anywhere else, such as in a Keychain error, never pick a Microsoft case. A
    // sentence Microsoft did not answer becomes a plain one, since the core's tail and the page's
    // error name Go and system internals a person cannot act on.
    public init(describing sentence: String) {
        if sentence.contains("tenant must be a directory id or domain") {
            self = .tenant
        } else if sentence.contains("client id must be the application id") {
            self = .clientID
        } else if sentence.contains("Microsoft sent no refresh token") {
            self = .noRefresh
        } else if sentence.hasPrefix(Self.refusedOpening), let close = sentence.lastIndex(of: ")") {
            let code = String(sentence[sentence.index(sentence.startIndex, offsetBy: Self.refusedOpening.count)..<close])
            if code.contains("access_denied") || code.contains("consent_required") || code.contains("AADSTS65001") {
                self = .consent(code)
            } else if code.contains("AADSTS7000218") {
                self = .platform(code)
            } else if code.range(of: "^[a-z_]+( AADSTS[0-9]+)?$", options: .regularExpression) != nil {
                self = .refused(code)
            } else {
                self = .other("Microsoft's sign-in service did not answer as expected. Try again in a few minutes.")
            }
        } else {
            self = .other(Self.plain(sentence))
        }
    }

    // plain is the sentence the note shows for a failure Microsoft did not answer.
    static func plain(_ sentence: String) -> String {
        let known: [(String, String)] = [
            ("no sign-in was waiting", "WhoToAsk lost track of this sign-in. Try again."),
            ("the answer did not come back to WhoToAsk",
             "Microsoft's answer did not come back to WhoToAsk. Try again."),
            ("did not carry this sign-in's state", "The answer was not for this sign-in, so WhoToAsk set it aside. Try again."),
            ("the answer carried no code", "Microsoft answered without a sign-in code. Try again."),
            ("could not be stored under", "Microsoft signed you in, but the Keychain would not keep the sign-in. Try again."),
            ("sign-in page did not open", "The sign-in page did not open. Try again."),
            ("AuthenticationServices", "The sign-in page could not be shown. Try again."),
        ]
        if let match = known.first(where: { sentence.contains($0.0) }) {
            return match.1
        }
        let offline = ["no such host", "dial tcp", "timed out", "timeout", "network", "connection", "offline"]
        if offline.contains(where: { sentence.localizedCaseInsensitiveContains($0) }) {
            return "WhoToAsk could not reach Microsoft. Check the network and try again."
        }
        return "Something stopped the sign-in. Try again."
    }

    // code is what Microsoft answered, nil when Microsoft never answered.
    public var code: String? {
        switch self {
        case .consent(let code), .platform(let code), .refused(let code): code
        default: nil
        }
    }

    // title is the note's first line. It names only what the card shows, such as Tenant ID.
    public var title: String {
        switch self {
        case .closed, .other: "Sign-in did not finish"
        case .consent: "Microsoft did not grant access"
        case .platform: "The registration is the wrong kind"
        case .noRefresh: "Microsoft did not allow a lasting sign-in"
        case .tenant: "Check the Tenant ID"
        case .clientID: "Check the Client ID"
        case .refused: "Microsoft refused the sign-in"
        }
    }

    // detail says what it means and what to do.
    public var detail: String {
        switch self {
        case .closed:
            "The sign-in closed before Microsoft answered. If Microsoft's page showed an error, send your admin "
                + "the details."
        case .consent:
            "Most often your admin has not granted consent for your organization yet. Send them the details."
        case .platform:
            "The redirect address was added under Web. Your admin needs to add it under Mobile and desktop "
                + "applications. Send them the details."
        case .noRefresh:
            "The registration needs the offline_access permission. Send your admin the details."
        case .tenant:
            "It is a domain such as contoso.onmicrosoft.com, or 36 letters and digits with dashes."
        case .clientID:
            "It is 36 letters and digits with dashes, from the registration's Overview page."
        case .refused(let code):
            "Microsoft answered \(code). Try again. If it repeats, send your admin the details."
        case .other(let sentence):
            sentence
        }
    }

    // warns reports whether the note carries the orange warning glyph. A closed sign-in does not,
    // since the app cannot tell a person who closed it on purpose from an error Microsoft showed.
    public var warns: Bool { self != .closed }

    // forAdmin reports whether the note offers details to send the admin: when Microsoft answered,
    // when the registration lacks offline_access, and when the sign-in closed, since Microsoft
    // keeps a missing consent or a redirect URI that does not match on its own page.
    public var forAdmin: Bool {
        switch self {
        case .closed, .noRefresh: true
        default: code != nil
        }
    }

    // aboutIDs reports whether the note is about a typed ID, so editing an ID clears it.
    public var aboutIDs: Bool { self == .tenant || self == .clientID }
}
