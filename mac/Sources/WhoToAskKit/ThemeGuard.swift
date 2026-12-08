import Foundation

// ThemeGuard holds a theme to the contrast floors of section 5 of the themes design note: text
// pairs at 4.5 to 1, marks and large shapes at 3 to 1, and the system's own labels at 7 to 1 on
// every ground they are drawn on.
public enum ThemeGuard {
    // Side is one color of a checked pair: a theme's token, or a color the system draws.
    public enum Side: Sendable, Equatable {
        // token is a color the theme sets.
        case token(ThemeToken)
        // label is the system's label color: black in light, white in dark.
        case label
        // white is white in both appearances, as the band's system labels are drawn.
        case white
        // card is the Settings window's grouped card.
        case card
        // pickedRow is the Settings source list's unfocused picked row, drawn over the card.
        case pickedRow

        // name is the side as a failure names it in an appearance.
        func name(dark: Bool) -> String {
            switch self {
            case .token(let token): token.rawValue
            case .label: dark ? "white" : "black"
            case .white: "white"
            case .card: "the Settings card"
            case .pickedRow: "the unfocused picked row"
            }
        }

        // plain is the side in the words the Appearance tab uses, in an appearance.
        func plain(dark: Bool) -> String {
            switch self {
            case .token(let token): token.title
            case .label: dark ? "White system text" : "Black system text"
            case .white: "White system text"
            case .card: "the Settings card"
            case .pickedRow: "the unfocused picked row in Settings"
            }
        }

        // value is the side's hex in a theme and an appearance.
        func value(in theme: Theme, dark: Bool, more: Bool) -> UInt32 {
            switch self {
            case .token(let token): theme[token].value(dark: dark, more: more)
            case .label: dark ? 0xFFFFFF : 0x000000
            case .white: 0xFFFFFF
            case .card: dark ? 0x252525 : 0xF7F7F7
            case .pickedRow: dark ? 0x3B3B3B : 0xDEDEDE
            }
        }

        // setsHigh reports whether the side is a token the theme gives an Increase Contrast value
        // in an appearance.
        func setsHigh(in theme: Theme, dark: Bool) -> Bool {
            guard case .token(let token) = self else { return false }
            return (dark ? theme[token].darkHigh : theme[token].lightHigh) != nil
        }
    }

    // Pair is one color drawn on another and the floor it holds.
    public struct Pair: Sendable, Equatable {
        // front is the color drawn on top.
        public let front: Side
        // back is the ground it is drawn on.
        public let back: Side
        // limit is the lowest contrast ratio the pair may have.
        public let limit: Double
        // themeAccent limits the pair to themes that set their own accent.
        public let themeAccent: Bool
        // darkHighFront is the color checked in front instead, in dark with Increase Contrast.
        public let darkHighFront: Side?
        // frontDark draws the front at its dark value in both appearances, as the band draws its
        // words in the dark scheme, so the pair is measured in light only, where it differs from
        // the pair of plain values.
        public let frontDark: Bool

        // init takes a pair, its floor, and its three exceptions.
        init(_ front: Side, _ back: Side, _ limit: Double, themeAccent: Bool = false, darkHighFront: Side? = nil,
             frontDark: Bool = false) {
            self.front = front
            self.back = back
            self.limit = limit
            self.themeAccent = themeAccent
            self.darkHighFront = darkHighFront
            self.frontDark = frontDark
        }
    }

    // Result is one pair measured in one appearance.
    public struct Result: Sendable, Equatable {
        // pair names the two colors, front first, e.g. "link on page".
        public let pair: String
        // appearance is "light" or "dark", with ", Increase Contrast" when that value was used.
        public let appearance: String
        // ratio is the measured contrast ratio.
        public let ratio: Double
        // limit is the floor the pair holds.
        public let limit: Double
        // plainPair names the pair and the appearance in the Appearance tab's words, e.g. "Link
        // on Page in light".
        public let plainPair: String

        // name is the pair and the appearance, e.g. "link on page, light".
        public var name: String { "\(pair), \(appearance)" }
        // passes reports whether the ratio meets the floor.
        public var passes: Bool { ratio >= limit }
    }

    // text is the floor of a text pair, WCAG AA.
    public static let text = 4.5
    // mark is the floor of a mark or a large shape.
    public static let mark = 3.0
    // polarity is the floor of the system's labels on a theme's grounds.
    public static let polarity = 7.0

    // pairs lists every pair the guard checks: the rows of the table in section 3.3, the band's
    // placeholder on the band, and the band's two word colors at their dark values on the band
    // in light, as the band draws them.
    public static let pairs: [Pair] = [
        Pair(.token(.text), .token(.page), text),
        Pair(.token(.text), .token(.pane), text),
        Pair(.token(.text), .token(.muted), text),
        Pair(.token(.text), .token(.field), text),
        Pair(.token(.text), .token(.button), text),
        Pair(.token(.text), .token(.backdrop), text),
        Pair(.token(.secondText), .token(.page), text),
        Pair(.token(.secondText), .token(.pane), text),
        Pair(.token(.secondText), .token(.field), text),
        Pair(.token(.secondText), .token(.button), text),
        Pair(.token(.link), .token(.page), text),
        Pair(.token(.link), .token(.field), text),
        Pair(.token(.onSelection), .token(.selection), text),
        Pair(.token(.onMain), .token(.main), text),
        Pair(.token(.failure), .token(.page), text),
        Pair(.token(.bandText), .token(.band), text),
        Pair(.token(.bandPrompt), .token(.band), text),
        Pair(.token(.bandText), .token(.band), text, frontDark: true),
        Pair(.token(.bandPrompt), .token(.band), text, frontDark: true),
        Pair(.token(.edge), .token(.page), mark),
        Pair(.token(.edge), .token(.pane), mark),
        Pair(.token(.edge), .token(.button), mark),
        Pair(.token(.selection), .token(.pane), mark, darkHighFront: .token(.link)),
        Pair(.token(.main), .token(.band), mark),
        Pair(.token(.selection), .card, mark, themeAccent: true),
        Pair(.token(.setUp), .card, mark),
        Pair(.token(.needs), .card, mark),
        Pair(.token(.setUp), .pickedRow, mark),
        Pair(.token(.needs), .pickedRow, mark),
        Pair(.label, .token(.page), polarity),
        Pair(.label, .token(.pane), polarity),
        Pair(.label, .token(.backdrop), polarity),
        Pair(.label, .token(.field), polarity),
        Pair(.label, .token(.button), polarity),
        Pair(.white, .token(.band), polarity),
    ]

    // results measures every pair that applies to a theme in light and in dark, and again with
    // Increase Contrast wherever a token of the pair has a value for it. In dark with Increase
    // Contrast the list pane's picked row wears a link-colored edge, so that pair checks link on
    // pane there in place of selection. A pair whose front is drawn dark is measured in light
    // only.
    public static func results(_ theme: Theme) -> [Result] {
        var found: [Result] = []
        for pair in pairs where !pair.themeAccent || theme.accent == .theme {
            for dark in pair.frontDark ? [false] : [false, true] {
                found.append(measure(pair, pair.front, theme, dark: dark, more: false))
                let front = dark ? pair.darkHighFront ?? pair.front : pair.front
                let frontHigh = front.setsHigh(in: theme, dark: dark || pair.frontDark)
                if frontHigh || pair.back.setsHigh(in: theme, dark: dark) {
                    found.append(measure(pair, front, theme, dark: dark, more: true))
                }
            }
        }
        return found
    }

    // editorHeading opens the editor's line when a change fails, saying what to do.
    public static let editorHeading = "Not saved. These colors are too close to read. "
        + "Make each pair differ more, or click Revert."

    // advice names up to five failing pairs in plain words, e.g. "Link on Page in light: 1.52 to
    // 1, needs 4.5.", then counts the rest. A ratio is printed to two decimals and never rounded
    // up to its limit.
    public static func advice(_ results: [Result]) -> [String] {
        var lines = results.prefix(ThemeFile.shown).map { result in
            "\(result.plainPair): \(ThemeFile.ratioText(result.ratio, limit: result.limit)) to 1, "
                + "needs \(String(format: "%.1f", result.limit))."
        }
        if results.count > ThemeFile.shown { lines.append("And \(results.count - ThemeFile.shown) more.") }
        return lines
    }

    // failures lists every pair that falls under its floor, in the order of pairs. An empty list
    // means the theme passes.
    public static func failures(_ theme: Theme) -> [Result] {
        results(theme).filter { !$0.passes }
    }

    // measure is one pair in one appearance, with front standing in for the pair's own front. A
    // front drawn dark is named as such, e.g. "bandText in dark on band".
    private static func measure(_ pair: Pair, _ front: Side, _ theme: Theme, dark: Bool, more: Bool) -> Result {
        let ratio = Palette.contrast(
            front.value(in: theme, dark: dark || pair.frontDark, more: more),
            pair.back.value(in: theme, dark: dark, more: more)
        )
        let name = front.name(dark: dark || pair.frontDark) + (pair.frontDark ? " in dark" : "")
        let plain = front.plain(dark: dark || pair.frontDark) + (pair.frontDark ? "'s dark value" : "")
        let look = (dark ? "in dark" : "in light") + (more ? " with Increase Contrast" : "")
        return Result(
            pair: "\(name) on \(pair.back.name(dark: dark))",
            appearance: (dark ? "dark" : "light") + (more ? ", Increase Contrast" : ""),
            ratio: ratio,
            limit: pair.limit,
            plainPair: "\(plain) on \(pair.back.plain(dark: dark)) \(look)"
        )
    }
}
