import Testing

@testable import WhoToAskKit

// ThemeTests hold the theme type to the themes design note: the token list to section 1 and
// Socrates to Palette in every column.
struct ThemeTests {
    // columns is every column a swatch has a value for, as (dark, more contrast).
    static let columns: [(Bool, Bool)] = [(false, false), (true, false), (false, true), (true, true)]

    // palette pairs each token with every Palette token it folds in, so Socrates is checked
    // against the duplicates as well as the token it is built from.
    static let palette: [(ThemeToken, [Token])] = [
        (.page, [Palette.page]),
        (.pane, [Palette.listPane, Palette.chipFill]),
        (.backdrop, [Palette.behindSidebar]),
        (.field, [Palette.fieldFace]),
        (.button, [Palette.buttonFace]),
        (.muted, [Palette.mutedFill]),
        (.text, [Palette.text]),
        (.secondText, [Palette.secondText]),
        (.rule, [Palette.rowRule]),
        (.edge, [Palette.controlEdge]),
        (.link, [Palette.link, Palette.accent]),
        (.selection, [Palette.selection]),
        (.onSelection, [Palette.onSelection]),
        (.main, [Palette.mainFill, Palette.main]),
        (.onMain, [Palette.mainLabel]),
        (.failure, [Palette.failure]),
        (.band, [Palette.owlBand]),
        (.bandText, [Palette.bandText]),
        (.bandPrompt, [Palette.bandPlaceholder]),
        (.setUp, [Palette.setUp]),
        (.needs, [Palette.needs]),
    ]

    // mismatches names every token and column where a theme differs from Palette.
    static func mismatches(_ theme: Theme) -> [String] {
        var found: [String] = []
        for (token, sources) in palette {
            for source in sources {
                for (dark, more) in columns where theme[token].value(dark: dark, more: more) != source.value(dark: dark, more: more) {
                    found.append("\(token.rawValue) against \(source.name), dark \(dark), more \(more)")
                }
            }
        }
        return found
    }

    // Test 0: The token list has the 21 names of section 1, with bandPrompt after bandText, in its
    // order, and the Palette pairs
    // above cover each of them once.
    @Test func tokens() {
        #expect(ThemeToken.allCases.map(\.rawValue) == [
            "page", "pane", "backdrop", "field", "button", "muted", "text", "secondText", "rule", "edge",
            "link", "selection", "onSelection", "main", "onMain", "failure", "band", "bandText", "bandPrompt", "setUp", "needs",
        ])
        #expect(Self.palette.map(\.0) == ThemeToken.allCases)
    }

    // Test 1: Socrates equals Palette for every token in all four columns, the folded duplicates
    // included.
    @Test func socratesIsPalette() {
        #expect(Self.mismatches(Theme.socrates) == [])
    }

    // Test 2: Socrates follows the system accent, carries the deepened light state marks of owner
    // call 3, and leaves the state marks' Increase Contrast values unset as its file does.
    @Test func socrates() {
        let socrates = Theme.socrates
        #expect(socrates.id == "socrates")
        #expect(socrates.name == "Socrates")
        #expect(socrates.accent == .system)
        #expect(socrates[.setUp] == Swatch(light: 0x248A3D, dark: 0x30D158))
        #expect(socrates[.needs] == Swatch(light: 0xC25A00, dark: 0xFF9230))
        #expect(socrates[.page] == Swatch(light: 0xFFFDF9, dark: 0x17100B, lightHigh: 0xFFFFFF, darkHigh: 0x120C08))
    }

    // Test 3: A copy of Socrates with one hex changed is not equal, and the Palette check names
    // the one token and column that moved. An unchanged copy is equal.
    @Test func oneHexChanged() {
        var copy = Theme.socrates
        #expect(copy == Theme.socrates)
        copy[.link].darkHigh = 0xFFD2A7
        #expect(copy != Theme.socrates)
        #expect(Self.mismatches(copy) == [
            "link against link, dark true, more true", "link against accent, dark true, more true",
        ])
    }

    // Test 4: An absent Increase Contrast value gives the normal one.
    @Test func fallback() {
        let swatch = Swatch(light: 0x112233, dark: 0x445566)
        #expect(swatch.value(dark: false, more: true) == 0x112233)
        #expect(swatch.value(dark: true, more: true) == 0x445566)
    }

    // spreads is the least channel spread, largest channel minus smallest, each token must show
    // in a built-in, in light and in dark, so no built-in reads as ink on gray paper.
    static let spreads: [(ThemeToken, UInt32)] = [
        (.link, 60), (.selection, 60), (.main, 60), (.muted, 20), (.backdrop, 16), (.pane, 12), (.text, 12), (.page, 6),
    ]

    // hueFailures names every token and appearance where a theme falls under its spread.
    static func hueFailures(_ theme: Theme) -> [String] {
        var found: [String] = []
        for (token, least) in spreads {
            for dark in [false, true] {
                let hex = theme[token].value(dark: dark, more: false)
                let channels = [hex >> 16 & 0xFF, hex >> 8 & 0xFF, hex & 0xFF]
                if channels.max()! - channels.min()! < least {
                    found.append("\(token.rawValue), \(dark ? "dark" : "light")")
                }
            }
        }
        return found
    }

    // Test 5: The built-ins are Socrates, Moss, Tide, Dusk, and Heather, with unique ids and
    // names, and every alternate sets its own accent.
    @Test func builtIns() {
        let themes = Theme.builtIns
        #expect(themes.map(\.id) == ["socrates", "moss", "tide", "dusk", "heather"])
        #expect(themes.map(\.name) == ["Socrates", "Moss", "Tide", "Dusk", "Heather"])
        #expect(Set(themes.map(\.id)).count == themes.count)
        #expect(Set(themes.map { $0.name.lowercased() }).count == themes.count)
        #expect(themes.dropFirst().allSatisfy { $0.accent == .theme })
    }

    // Test 6: Every built-in holds the same failure red and state marks, and the alternates carry
    // no Increase Contrast value on any token.
    @Test func sharedMarks() {
        for theme in Theme.builtIns {
            #expect(theme[.failure].light == 0x9C1027 && theme[.failure].dark == 0xFF8E8E, "\(theme.id)")
            #expect(theme[.setUp] == Swatch(light: 0x248A3D, dark: 0x30D158), "\(theme.id)")
            #expect(theme[.needs] == Swatch(light: 0xC25A00, dark: 0xFF9230), "\(theme.id)")
        }
        for theme in Theme.builtIns.dropFirst() {
            for token in ThemeToken.allCases {
                #expect(theme[token].lightHigh == nil && theme[token].darkHigh == nil, "\(theme.id) \(token.rawValue)")
            }
        }
    }

    // Test 7: Every built-in shows a visible hue on each token of section 3, in both appearances.
    @Test func hue() {
        for theme in Theme.builtIns {
            #expect(Self.hueFailures(theme) == [], "\(theme.id)")
        }
    }

    // Test 8: A gray fixture, every surface an equal-channel gray, fails the hue test on each
    // surface it checks, in both appearances.
    @Test func grayFails() {
        var gray = Theme.moss
        for token in [ThemeToken.page, .pane, .backdrop, .field, .button, .muted] {
            gray[token] = Swatch(light: 0xE0E0E0, dark: 0x202020)
        }
        #expect(Self.hueFailures(gray) == [
            "muted, light", "muted, dark", "backdrop, light", "backdrop, dark",
            "pane, light", "pane, dark", "page, light", "page, dark",
        ])
    }

    // Test 9: Each alternate's rule matches section 3.1. Rule is the one token no guard pair and
    // no hue floor reads, so it is pinned here.
    @Test func alternateRules() {
        let rules: [(Theme, Swatch)] = [
            (Theme.moss, Swatch(light: 0xC0D3B1, dark: 0x3C533D)),
            (Theme.tide, Swatch(light: 0xB3D1DA, dark: 0x37525B)),
            (Theme.dusk, Swatch(light: 0xBCC4E6, dark: 0x384066)),
            (Theme.heather, Swatch(light: 0xD7BCE0, dark: 0x523A5C)),
        ]
        for (theme, rule) in rules {
            #expect(theme[.rule] == rule, "\(theme.id)")
        }
    }

    // Test 10: Under Socrates every Palette color draws its Palette value in all four columns,
    // the band placeholder included, so the seam changes nothing tonight.
    @Test func paletteUnderSocrates() {
        let tokens = [
            Palette.page, Palette.listPane, Palette.behindSidebar, Palette.fieldFace, Palette.buttonFace,
            Palette.mutedFill, Palette.chipFill, Palette.text, Palette.secondText, Palette.rowRule,
            Palette.controlEdge, Palette.link, Palette.selection, Palette.onSelection, Palette.mainFill,
            Palette.mainLabel, Palette.failure, Palette.owlBand, Palette.bandText, Palette.bandPlaceholder,
            Palette.main, Palette.accent, Palette.setUp, Palette.needs,
        ]
        for token in tokens {
            for (dark, more) in Self.columns {
                #expect(Theme.socrates.value(token, dark: dark, more: more) == token.value(dark: dark, more: more),
                        "\(token.name), dark \(dark), more \(more)")
            }
        }
    }

    // Test 11: Under Moss each Palette color draws the Moss token it reads, the doubles included,
    // and the band placeholder reads Moss's bandPrompt.
    @Test func paletteUnderMoss() {
        let cases: [(Token, UInt32)] = [
            (Palette.listPane, 0xE8F1E0), (Palette.chipFill, 0xE8F1E0), (Palette.behindSidebar, 0xD8E6CD),
            (Palette.accent, 0x38803C), (Palette.main, 0xB5DC7A), (Palette.mainLabel, 0x15240F),
            (Palette.owlBand, 0x1F3322), (Palette.rowRule, 0xC0D3B1), (Palette.bandPlaceholder, 0xC0CBBA),
        ]
        for (token, want) in cases {
            #expect(Theme.moss.value(token, dark: false, more: false) == want, "\(token.name)")
        }
        #expect(ThemeToken(palette: Palette.bandPlaceholder) == .bandPrompt)
        #expect(ThemeToken.allCases.count == 21)
    }

    // Test 12: Setting a token's light or dark value drops both of its Increase Contrast values,
    // so the edit shows with Increase Contrast on. Every other token keeps its own.
    @Test func setDropsIncreaseContrast() {
        var theme = Theme.socrates
        theme.set(.page, dark: false, to: 0xFAFAFA)
        #expect(theme[.page] == Swatch(light: 0xFAFAFA, dark: 0x17100B))
        theme.set(.link, dark: true, to: 0xF5A060)
        #expect(theme[.link] == Swatch(light: 0xB04E18, dark: 0xF5A060))
        #expect(theme[.text] == Swatch(light: 0x2B1A10, dark: 0xF3E9DC, lightHigh: 0x1A0F08, darkHigh: 0xFFFFFF))
        #expect(theme[.band] == Swatch(light: 0x3A2316, dark: 0x2E1C12, lightHigh: 0x24150C, darkHigh: 0x120C08))
    }
}
