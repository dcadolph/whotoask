import Testing

@testable import WhoToAskKit

// ThemeGuardTests hold the contrast guard to section 5 of the themes design note and Socrates to
// its column of the table in section 3.3.
struct ThemeGuardTests {
    // ratio finds the measured ratio of one named result.
    static func ratio(_ results: [ThemeGuard.Result], _ name: String) -> Double? {
        results.first { $0.name == name }?.ratio
    }

    // close reports whether a ratio rounds to the note's two decimals.
    static func close(_ ratio: Double?, _ want: Double) -> Bool {
        guard let ratio else { return false }
        return abs(ratio - want) < 0.005
    }

    // Test 0: Socrates passes, with its worst text pair link on page in light at 5.23 and its
    // worst mark selection on pane in dark at 3.07.
    @Test func socratesPasses() throws {
        let results = ThemeGuard.results(Theme.socrates)
        #expect(ThemeGuard.failures(Theme.socrates) == [])
        let text = try #require(results.filter { $0.limit == ThemeGuard.text }.min { $0.ratio < $1.ratio })
        #expect(text.name == "link on page, light")
        #expect(Self.close(text.ratio, 5.23), "\(text.ratio)")
        let mark = try #require(results.filter { $0.limit == ThemeGuard.mark }.min { $0.ratio < $1.ratio })
        #expect(mark.name == "selection on pane, dark")
        #expect(Self.close(mark.ratio, 3.07), "\(mark.ratio)")
    }

    // Test 1: Every Socrates ratio in the table of section 3.3 matches the guard's, light then
    // dark, and selection on the Settings card is not checked.
    @Test func socratesTable() {
        let results = ThemeGuard.results(Theme.socrates)
        let rows: [(String, Double, Double)] = [
            ("text on page", 16.43, 15.69),
            ("text on pane", 14.27, 13.63),
            ("text on muted", 9.80, 7.61),
            ("text on field", 16.69, 16.18),
            ("text on button", 16.69, 13.56),
            ("text on backdrop", 12.49, 11.45),
            ("secondText on page", 9.16, 8.95),
            ("secondText on pane", 7.96, 7.77),
            ("secondText on field", 9.31, 9.23),
            ("secondText on button", 9.31, 7.73),
            ("link on page", 5.23, 7.54),
            ("link on field", 5.32, 7.77),
            ("onSelection on selection", 5.23, 5.23),
            ("onMain on main", 5.86, 5.86),
            ("failure on page", 8.21, 8.53),
            ("bandText on band", 12.54, 13.90),
            ("edge on page", 4.29, 4.35),
            ("edge on pane", 3.73, 3.78),
            ("edge on button", 4.36, 3.76),
            ("selection on pane", 4.55, 3.07),
            ("main on band", 4.86, 5.39),
            ("setUp on the Settings card", 4.10, 7.58),
            ("needs on the Settings card", 4.12, 6.87),
            ("setUp on the unfocused picked row", 3.27, 5.54),
            ("needs on the unfocused picked row", 3.28, 5.02),
            ("white on band", 14.67, 16.27),
        ]
        for (pair, light, dark) in rows {
            let gotLight = Self.ratio(results, "\(pair), light"), gotDark = Self.ratio(results, "\(pair), dark")
            #expect(Self.close(gotLight, light), "\(pair), light: \(String(describing: gotLight))")
            #expect(Self.close(gotDark, dark), "\(pair), dark: \(String(describing: gotDark))")
        }
        let blacks = results.filter { $0.pair.hasPrefix("black on ") && $0.appearance == "light" }
        let whites = results.filter { $0.pair.hasPrefix("white on ") && $0.pair != "white on band" && $0.appearance == "dark" }
        #expect(blacks.count == 5 && whites.count == 5)
        #expect(Self.close(blacks.map(\.ratio).min(), 15.71))
        #expect(Self.close(whites.map(\.ratio).min(), 13.74))
        #expect(!results.contains { $0.pair == "selection on the Settings card" })
    }

    // Test 2: Socrates with light link set to the main color fails, and the failure names link on
    // page in light at 2.97 under 4.5.
    @Test func lightLinkFails() throws {
        var theme = Theme.socrates
        theme[.link].light = 0xE8742A
        let failures = ThemeGuard.failures(theme)
        let page = try #require(failures.first { $0.name == "link on page, light" })
        #expect(Self.close(page.ratio, 2.97), "\(page.ratio)")
        #expect(page.limit == 4.5)
        #expect(failures.allSatisfy { $0.pair.hasPrefix("link on ") && $0.appearance == "light" })
    }

    // Test 3: A theme that sets its own accent has selection checked on the Settings card, where
    // Socrates' rust falls to 2.88 in dark, as owner call 2 says, and its deeper Increase Contrast
    // rust falls further.
    @Test func themeAccentChecksCard() throws {
        var theme = Theme.socrates
        theme.accent = .theme
        let failures = ThemeGuard.failures(theme)
        #expect(failures.map(\.name) == [
            "selection on the Settings card, dark", "selection on the Settings card, dark, Increase Contrast",
        ])
        #expect(Self.close(try #require(failures.first).ratio, 2.88))
    }

    // Test 4: In dark with Increase Contrast the list pane's picked row is checked as link on
    // pane, and a theme with no Increase Contrast values is checked in light and dark only.
    @Test func increaseContrast() {
        let results = ThemeGuard.results(Theme.socrates)
        #expect(Self.close(Self.ratio(results, "link on pane, dark, Increase Contrast"), 11.70))
        #expect(Self.ratio(results, "selection on pane, dark, Increase Contrast") == nil)
        #expect(Self.ratio(results, "selection on pane, light, Increase Contrast") != nil)
        #expect(Self.ratio(results, "setUp on the Settings card, light, Increase Contrast") == nil)
        var plain = Theme.socrates
        for token in ThemeToken.allCases {
            plain[token].lightHigh = nil
            plain[token].darkHigh = nil
        }
        let checked = ThemeGuard.pairs.filter { !$0.themeAccent }.count
        #expect(ThemeGuard.results(plain).count == checked * 2)
        #expect(!ThemeGuard.results(plain).contains { $0.appearance.hasSuffix("Increase Contrast") })
    }
}
