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
            ("bandPrompt on band", 8.61, 9.54),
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
        #expect(ThemeGuard.results(plain).count == 66)
        #expect(!ThemeGuard.results(plain).contains { $0.appearance.hasSuffix("Increase Contrast") })
    }

    // Test 5: Every alternate passes, with its worst text pair onSelection on selection in light and its
    // worst mark selection on the Settings card in dark, at the ratios section 3.3 pins.
    @Test func alternatesPass() throws {
        let worst: [(Theme, Double, Double)] = [
            (Theme.moss, 4.64, 3.15), (Theme.tide, 4.66, 3.12), (Theme.dusk, 4.69, 3.08), (Theme.heather, 4.70, 3.07),
        ]
        for (theme, textRatio, markRatio) in worst {
            let results = ThemeGuard.results(theme)
            #expect(ThemeGuard.failures(theme) == [], "\(theme.id)")
            let text = try #require(results.filter { $0.limit == ThemeGuard.text }.min { $0.ratio < $1.ratio })
            #expect(text.name == "onSelection on selection, light", "\(theme.id)")
            #expect(Self.close(text.ratio, textRatio), "\(theme.id): \(text.ratio)")
            let mark = try #require(results.filter { $0.limit == ThemeGuard.mark }.min { $0.ratio < $1.ratio })
            #expect(mark.name == "selection on the Settings card, dark", "\(theme.id)")
            #expect(Self.close(mark.ratio, markRatio), "\(theme.id): \(mark.ratio)")
        }
    }

    // Test 6: Every alternate's ratios in the table of section 3.3 match the guard's, light then
    // dark, for Moss, Tide, Dusk, and Heather in that order.
    @Test func alternatesTable() {
        let themes = [Theme.moss, Theme.tide, Theme.dusk, Theme.heather]
        let rows: [(String, [Double])] = [
            ("text on page", [15.06, 15.80, 15.19, 15.68, 15.81, 15.68, 15.72, 15.75]),
            ("text on pane", [13.59, 13.56, 13.75, 13.58, 13.86, 13.95, 13.90, 14.15]),
            ("text on muted", [9.91, 7.17, 9.97, 7.02, 9.71, 8.30, 9.68, 8.20]),
            ("text on field", [15.78, 16.51, 16.04, 16.37, 16.75, 16.33, 16.72, 16.37]),
            ("text on button", [15.78, 12.65, 16.04, 12.66, 16.75, 13.15, 16.72, 13.42]),
            ("text on backdrop", [12.11, 11.09, 12.17, 11.37, 12.07, 11.83, 12.01, 12.08]),
            ("secondText on page", [8.09, 9.78, 8.11, 9.56, 8.62, 9.16, 8.81, 9.38]),
            ("secondText on pane", [7.30, 8.40, 7.34, 8.28, 7.56, 8.15, 7.79, 8.43]),
            ("secondText on field", [8.47, 10.22, 8.56, 9.98, 9.13, 9.54, 9.37, 9.75]),
            ("secondText on button", [8.47, 7.83, 8.56, 7.72, 9.13, 7.68, 9.37, 7.99]),
            ("link on page", [6.08, 8.66, 5.66, 9.27, 5.90, 13.87, 6.39, 11.20]),
            ("link on field", [6.37, 9.05, 5.98, 9.68, 6.25, 14.45, 6.80, 11.64]),
            ("onSelection on selection", [4.64, 4.64, 4.66, 4.66, 4.69, 4.69, 4.70, 4.70]),
            ("onMain on main", [7.00, 7.00, 7.80, 7.80, 12.06, 12.06, 8.91, 8.91]),
            ("failure on page", [7.97, 8.39, 7.90, 8.44, 7.87, 8.58, 7.84, 8.63]),
            ("bandText on band", [11.63, 12.72, 11.93, 13.47, 12.72, 13.75, 12.69, 13.82]),
            ("bandPrompt on band", [8.03, 8.70, 8.21, 9.10, 8.60, 9.19, 8.58, 9.21]),
            ("edge on page", [3.66, 5.34, 3.71, 5.38, 3.97, 5.00, 3.86, 5.29]),
            ("edge on pane", [3.30, 4.58, 3.35, 4.66, 3.48, 4.45, 3.41, 4.75]),
            ("edge on button", [3.83, 4.27, 3.91, 4.34, 4.21, 4.19, 4.11, 4.51]),
            ("selection on pane", [4.19, 3.27, 4.22, 3.28, 4.11, 3.39, 4.16, 3.42]),
            ("main on band", [5.10, 5.58, 6.01, 6.79, 10.64, 11.51, 7.81, 8.50]),
            ("selection on the Settings card", [4.54, 3.15, 4.59, 3.12, 4.64, 3.08, 4.67, 3.07]),
            ("setUp on the Settings card", [4.10, 7.58, 4.10, 7.58, 4.10, 7.58, 4.10, 7.58]),
            ("needs on the Settings card", [4.12, 6.87, 4.12, 6.87, 4.12, 6.87, 4.12, 6.87]),
            ("setUp on the unfocused picked row", [3.27, 5.54, 3.27, 5.54, 3.27, 5.54, 3.27, 5.54]),
            ("needs on the unfocused picked row", [3.28, 5.02, 3.28, 5.02, 3.28, 5.02, 3.28, 5.02]),
            ("white on band", [13.51, 14.77, 13.91, 15.71, 15.37, 16.62, 15.27, 16.62]),
        ]
        let polarity: [Double] = [16.12, 13.01, 15.94, 13.51, 15.13, 14.30, 15.08, 14.61]
        for (i, theme) in themes.enumerated() {
            let results = ThemeGuard.results(theme)
            for (pair, ratios) in rows {
                for (j, look) in ["light", "dark"].enumerated() {
                    let got = Self.ratio(results, "\(pair), \(look)")
                    #expect(Self.close(got, ratios[2 * i + j]), "\(theme.id) \(pair), \(look): \(String(describing: got))")
                }
            }
            let blacks = results.filter { $0.pair.hasPrefix("black on ") }
            let whites = results.filter { $0.pair.hasPrefix("white on ") && $0.pair != "white on band" }
            #expect(blacks.count == 5 && whites.count == 5, "\(theme.id)")
            #expect(Self.close(blacks.map(\.ratio).min(), polarity[2 * i]), "\(theme.id) polarity, light")
            #expect(Self.close(whites.map(\.ratio).min(), polarity[2 * i + 1]), "\(theme.id) polarity, dark")
            #expect(!results.contains { $0.appearance.hasSuffix("Increase Contrast") }, "\(theme.id)")
        }
    }

    // Test 7: The band draws its words in the dark scheme over the band's light value too, so
    // bandText and bandPrompt at their dark values are checked on band in light, and every
    // built-in passes them at these ratios. The pair is not checked in dark, where it is the
    // plain pair.
    @Test func bandWordsInDark() {
        let want: [(Theme, Double, Double)] = [
            (Theme.socrates, 12.54, 8.61), (Theme.moss, 11.63, 7.95), (Theme.tide, 11.93, 8.06),
            (Theme.dusk, 12.72, 8.50), (Theme.heather, 12.69, 8.46),
        ]
        for (theme, words, prompt) in want {
            let results = ThemeGuard.results(theme)
            let gotWords = Self.ratio(results, "bandText in dark on band, light")
            let gotPrompt = Self.ratio(results, "bandPrompt in dark on band, light")
            #expect(Self.close(gotWords, words), "\(theme.id): \(String(describing: gotWords))")
            #expect(Self.close(gotPrompt, prompt), "\(theme.id): \(String(describing: gotPrompt))")
            #expect(!results.contains { $0.pair.hasSuffix("in dark on band") && $0.appearance.hasPrefix("dark") })
        }
        #expect(Self.close(Self.ratio(ThemeGuard.results(Theme.socrates),
                                      "bandPrompt in dark on band, light, Increase Contrast"), 13.23))
    }

    // Test 8: A band prompt that passes on the band in light and in dark but is too dark at its
    // dark value for the band's light value fails that pair alone, at 4.21 under 4.5.
    @Test func bandPromptInDarkFails() throws {
        var theme = Theme.socrates
        theme[.bandPrompt].dark = 0x9A8672
        theme[.band].dark = 0x120C08
        let failures = ThemeGuard.failures(theme)
        #expect(failures.map(\.name) == ["bandPrompt in dark on band, light"])
        #expect(Self.close(try #require(failures.first).ratio, 4.21))
    }

    // Test 9: The editor names a failing pair in the tab's plain words with its appearance, its
    // ratio to two decimals never rounded up to the floor, and the floor. Moss with a light link
    // of #B3585A fails link on page alone, at 4.4948.
    @Test func advice() {
        var theme = Theme.moss
        theme[.link].light = 0xB3585A
        #expect(ThemeGuard.advice(ThemeGuard.failures(theme)) == ["Link on Page in light: 4.49 to 1, needs 4.5."])
        #expect(ThemeGuard.editorHeading
            == "Not saved. These colors are too close to read. Make each pair differ more, or click Revert.")
    }

    // Test 10: The plain words name a dark value drawn on the band in light, the system's text,
    // the Settings card, and Increase Contrast, and more than five failures end with a count.
    @Test func adviceWords() {
        var band = Theme.socrates
        band[.bandPrompt].dark = 0x9A8672
        band[.band].dark = 0x120C08
        #expect(ThemeGuard.advice(ThemeGuard.failures(band))
            == ["Band prompt's dark value on Band in light: 4.21 to 1, needs 4.5."])
        let names = ThemeGuard.results(Theme.socrates).map(\.plainPair)
        #expect(names.contains("Black system text on Page in light"))
        #expect(names.contains("White system text on Band in dark"))
        #expect(names.contains("Needs on the unfocused picked row in Settings in light"))
        #expect(names.contains("Set up on the Settings card in dark"))
        #expect(names.contains("Link on List pane in dark with Increase Contrast"))
        var gray = Theme.moss
        gray[.page].light = 0x777777
        let lines = ThemeGuard.advice(ThemeGuard.failures(gray))
        #expect(lines.count == 6)
        #expect(lines.last?.hasPrefix("And ") == true && lines.last?.hasSuffix(" more.") == true)
    }
}
