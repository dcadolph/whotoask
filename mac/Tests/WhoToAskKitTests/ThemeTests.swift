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

    // Test 0: The token list has the 20 names of section 1 in its order, and the Palette pairs
    // above cover each of them once.
    @Test func tokens() {
        #expect(ThemeToken.allCases.map(\.rawValue) == [
            "page", "pane", "backdrop", "field", "button", "muted", "text", "secondText", "rule", "edge",
            "link", "selection", "onSelection", "main", "onMain", "failure", "band", "bandText", "setUp", "needs",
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
}
