import Foundation

// SettingsTab is one tab of the settings window, in the order the window shows them.
public enum SettingsTab: String, CaseIterable, Identifiable, Sendable {
    // general holds opening at login, the version, and About.
    case general
    // appearance holds the themes: the list, a preview of the picked one, and its colors.
    case appearance
    // sources holds one card per place WhoToAsk reads.
    case sources
    // index holds what the index holds and the actions that build it.
    case index
    // privacy holds how the index is kept and the actions that remove it.
    case privacy

    // id names the tab.
    public var id: String { rawValue }

    // title is the tab's name in the window.
    public var title: String {
        switch self {
        case .general: "General"
        case .appearance: "Appearance"
        case .sources: "Sources"
        case .index: "Index"
        case .privacy: "Privacy"
        }
    }

    // symbol is the tab's SF Symbol.
    public var symbol: String {
        switch self {
        case .general: "gearshape"
        case .appearance: "paintpalette"
        case .sources: "tray.full"
        case .index: "magnifyingglass"
        case .privacy: "lock.shield"
        }
    }
}

// ThemeGroup is one group of colors on the Appearance tab, in the order the tab shows them.
public enum ThemeGroup: String, CaseIterable, Identifiable, Sendable {
    // surfaces are the grounds things are drawn on.
    case surfaces
    // textAndLines are the colors of words and the lines between things.
    case textAndLines
    // color is the theme's own hue: links, the picked row, the main button, and failure.
    case color
    // owlBand is the band at the top of the owl panel.
    case owlBand
    // stateMarks are the marks beside each source in Settings.
    case stateMarks

    // id names the group.
    public var id: String { rawValue }

    // title is the group's heading on the tab.
    public var title: String {
        switch self {
        case .surfaces: "Surfaces"
        case .textAndLines: "Text and lines"
        case .color: "Color"
        case .owlBand: "Owl band"
        case .stateMarks: "State marks"
        }
    }

    // tokens are the group's colors, in the order of ThemeToken.allCases.
    public var tokens: [ThemeToken] {
        switch self {
        case .surfaces: [.page, .pane, .backdrop, .field, .button, .muted]
        case .textAndLines: [.text, .secondText, .rule, .edge]
        case .color: [.link, .selection, .onSelection, .main, .onMain, .failure]
        case .owlBand: [.band, .bandText, .bandPrompt]
        case .stateMarks: [.setUp, .needs]
        }
    }
}

extension ThemeToken {
    // title is the token's plain name on the Appearance tab.
    public var title: String {
        switch self {
        case .page: "Page"
        case .pane: "List pane"
        case .backdrop: "Backdrop"
        case .field: "Field"
        case .button: "Button"
        case .muted: "Muted row"
        case .text: "Text"
        case .secondText: "Second text"
        case .rule: "Row rule"
        case .edge: "Control edge"
        case .link: "Link"
        case .selection: "Selection"
        case .onSelection: "Text on selection"
        case .main: "Main"
        case .onMain: "Text on main"
        case .failure: "Failure"
        case .band: "Band"
        case .bandText: "Band text"
        case .bandPrompt: "Band prompt"
        case .setUp: "Set up"
        case .needs: "Needs"
        }
    }
}

// SourceCard is one source on the Sources tab: what it is called and what it needs to run.
public struct SourceCard: Identifiable, Equatable, Sendable {
    // title is the card's heading.
    public let title: String
    // symbol is the card's SF Symbol.
    public let symbol: String
    // source is the index source a token card runs, empty for the places card.
    public let source: String
    // secrets are the secret names the card asks for, in field order.
    public let secrets: [String]
    // slots are the places the card picks, in row order.
    public let slots: [BookmarkSlot]
    // signedIn are the secrets a sign-in on the card stores, which nobody types.
    public var signedIn: [String] = []

    // id names the card.
    public var id: String { title }

    // token is the secret name of the token a person makes and types on the card, nil for the
    // places card and for a card that signs in.
    public var token: String? { signedIn.isEmpty ? secrets.last : nil }

    // fields are the secrets the card asks for under scopes. A site the company runs itself signs in
    // with a token alone, so its card asks for no email.
    public func fields(in scopes: Scopes) -> [String] {
        guard scopes.server(source) else { return secrets }
        return secrets.filter { $0 != SecretName.jiraEmail && $0 != SecretName.confluenceEmail }
    }

    // all lists every card in the order the tab shows them. Folders and files leads because it needs no
    // token, so it is where every first run starts.
    public static let all: [SourceCard] = [
        SourceCard(title: "Folders and files", symbol: "folder", source: "", secrets: [], slots: [.git, .csv, .codeowners]),
        SourceCard(title: "Slack", symbol: "number", source: "slack", secrets: [SecretName.slackToken], slots: []),
        SourceCard(title: "Microsoft Teams", symbol: "bubble.left.and.bubble.right", source: "teams",
                   secrets: [SecretName.teamsTenant, SecretName.teamsClientID], slots: [],
                   signedIn: [SecretName.teamsRefreshToken]),
        SourceCard(title: "GitHub", symbol: "chevron.left.forwardslash.chevron.right", source: "github",
                   secrets: [SecretName.githubToken], slots: []),
        SourceCard(title: "Jira", symbol: "checklist", source: "jira",
                   secrets: [SecretName.jiraURL, SecretName.jiraEmail, SecretName.jiraToken], slots: []),
        SourceCard(title: "Confluence", symbol: "doc.text", source: "confluence",
                   secrets: [SecretName.confluenceURL, SecretName.confluenceEmail, SecretName.confluenceToken], slots: []),
        SourceCard(title: "PagerDuty", symbol: "bell", source: "pagerduty", secrets: [SecretName.pagerdutyToken], slots: []),
    ]

    // pick returns the card titled title, or the first card when no card has that title.
    public static func pick(_ title: String?) -> SourceCard {
        all.first { $0.title == title } ?? all[0]
    }

    // entered lists every secret a person types into a card.
    public static var entered: [String] { all.flatMap(\.secrets) }

    // stored lists every secret a card keeps: each one a person types, then each one a sign-in
    // stores.
    public static var stored: [String] { entered + all.flatMap(\.signedIn) }

    // state says whether the card holds what its source needs: every required secret and a scope
    // for a token card, and at least one picked place for the places card.
    public func state(saved: Set<String>, placed: Set<BookmarkSlot>, scopes: Scopes) -> CardState {
        if !slots.isEmpty {
            return slots.contains(where: placed.contains) ? .setUp : .notSetUp
        }
        guard SecretName.required(by: source, in: scopes).allSatisfy(saved.contains) else {
            // A card that signs in and holds everything a person types needs only the sign-in.
            if !signedIn.isEmpty, secrets.allSatisfy(saved.contains) {
                return .needs("Needs sign-in")
            }
            return .notSetUp
        }
        if let need = scopes.need(source) {
            return .needs(need.badge)
        }
        return .setUp
    }

    // reads says in one line what the card's source gives WhoToAsk, under the card's rows.
    public var reads: String {
        switch source {
        case "slack": "Channels, what they are about, and who is active on each topic."
        case "teams": "Your teams' channels and who is active on each topic. Chats and files are never read."
        case "github": "Who writes, reviews, and is assigned work in each repository."
        case "jira": "Who is assigned and who reports issues in each project."
        case "confluence": "Who writes and edits pages in each space."
        case "pagerduty": "Every service and who is on call for it now."
        default: "The org chart, commit history, and code owners on this Mac."
        }
    }
}

// CardState is what the source list says under a card's title.
public enum CardState: Equatable, Sendable {
    // notSetUp is a token card missing a secret its source needs, or the places card with nothing
    // picked.
    case notSetUp
    // needs is a token card with its secrets saved and nothing to read, holding what to add, such
    // as "Needs a repository".
    case needs(String)
    // setUp is a card Index Now reads.
    case setUp

    // words is the state as the source list says it under the card's title.
    public var words: String {
        switch self {
        case .notSetUp: "Not set up"
        case .needs(let what): what
        case .setUp: "Set up"
        }
    }
}
