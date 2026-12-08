import AppKit
import Testing

@testable import WhoToAskKit

// PaletteTests hold the window's colors to the design note: each token to its table and each
// pair the window draws to the contrast floor the note measured.
struct PaletteTests {
    // appearances is every appearance a token has a value for, as (dark, more contrast).
    static let appearances: [(Bool, Bool)] = [(false, false), (true, false), (false, true), (true, true)]

    // values holds a sample of tokens to the hex the note's table gives, in all four columns.
    @Test func values() {
        #expect(Palette.page.value(dark: false, more: false) == 0xFFFDF9)
        #expect(Palette.page.value(dark: true, more: true) == 0x120C08)
        #expect(Palette.selection.value(dark: true, more: false) == 0xB04E18)
        #expect(Palette.link.value(dark: true, more: true) == 0xFFD2A6)
        #expect(Palette.failure.value(dark: false, more: true) == 0x7A0A1C)
    }

    // accentCatalog holds the AccentColor set the build compiles to Palette.accent, in all four
    // appearances, since the system reads the accent from the catalog and the window from code.
    @Test func accentCatalog() throws {
        let file = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("Assets.xcassets/AccentColor.colorset/Contents.json")
        let json = try #require(try JSONSerialization.jsonObject(with: Data(contentsOf: file)) as? [String: Any])
        let colors = try #require(json["colors"] as? [[String: Any]])
        var found: [String: UInt32] = [:]
        for entry in colors {
            let looks = (entry["appearances"] as? [[String: String]] ?? []).compactMap { $0["value"] }
            let parts = try #require((entry["color"] as? [String: Any])?["components"] as? [String: String])
            let hex = ["red", "green", "blue"].map { UInt32((parts[$0] ?? "").dropFirst(2), radix: 16) ?? 0x1000000 }
            found[looks.sorted().joined(separator: "+")] = hex[0] << 16 | hex[1] << 8 | hex[2]
        }
        #expect(found == [
            "": Palette.accent.value(dark: false, more: false),
            "dark": Palette.accent.value(dark: true, more: false),
            "high": Palette.accent.value(dark: false, more: true),
            "dark+high": Palette.accent.value(dark: true, more: true),
        ])
    }

    // pairs holds every pair in section 2.3 that has a floor to the worst value the note
    // measured, in all four appearances.
    @Test func pairs() {
        let pairs: [(String, Token, Token, Double)] = [
            ("text on page", Palette.text, Palette.page, 7.61),
            ("text on list pane", Palette.text, Palette.listPane, 7.61),
            ("text on muted fill", Palette.text, Palette.mutedFill, 7.61),
            ("second text on page", Palette.secondText, Palette.page, 7.73),
            ("second text on list pane", Palette.secondText, Palette.listPane, 7.73),
            ("second text on field face", Palette.secondText, Palette.fieldFace, 7.73),
            ("second text on button face", Palette.secondText, Palette.buttonFace, 7.73),
            ("link on page", Palette.link, Palette.page, 5.23),
            ("link on field face", Palette.link, Palette.fieldFace, 5.23),
            ("on-selection on selection", Palette.onSelection, Palette.selection, 5.23),
            ("control edge on list pane", Palette.controlEdge, Palette.listPane, 3.73),
            ("control edge on page", Palette.controlEdge, Palette.page, 3.73),
            ("control edge on button face", Palette.controlEdge, Palette.buttonFace, 3.73),
            ("main label on its fill", Palette.mainLabel, Palette.mainFill, 5.86),
            ("failure on page", Palette.failure, Palette.page, 8.21),
            ("band text on band", Palette.bandText, Palette.owlBand, 12.54),
            ("main on band", Palette.main, Palette.owlBand, 4.86),
        ]
        for (name, fg, bg, floor) in pairs {
            for (dark, more) in Self.appearances {
                let got = Palette.contrast(fg.value(dark: dark, more: more), bg.value(dark: dark, more: more))
                #expect(got >= floor - 0.005, "\(name), dark \(dark), more \(more): \(got) under \(floor)")
            }
        }
    }

    // rustOnListPane holds the rust row to 3.0 against the list pane, except in dark with more
    // contrast, where the row wears a 1.5-point edge in the link color, #FFD2A6 there, at 11.70 in
    // its place.
    @Test func rustOnListPane() {
        for (dark, more) in Self.appearances {
            let got = Palette.contrast(
                Palette.selection.value(dark: dark, more: more), Palette.listPane.value(dark: dark, more: more)
            )
            if dark && more {
                #expect(Palette.link.darkMore == 0xFFD2A6)
                #expect(Palette.contrast(0xFFD2A6, Palette.listPane.darkMore) >= 11.695)
            } else {
                #expect(got >= 3.0, "dark \(dark), more \(more): \(got)")
            }
        }
    }

    // contrast matches two ratios the note states.
    @Test func contrast() {
        #expect(abs(Palette.contrast(0x2B1A10, 0xFFFDF9) - 16.43) < 0.01)
        #expect(abs(Palette.contrast(0xB04E18, 0x2A1D14) - 3.07) < 0.01)
    }

    // appearance picks each value from the appearance and the Increase Contrast setting.
    @Test func appearance() throws {
        let cases: [(NSAppearance.Name, Bool, UInt32)] = [
            (.aqua, false, 0xFFFDF9), (.darkAqua, false, 0x17100B),
            (.aqua, true, 0xFFFFFF), (.darkAqua, true, 0x120C08),
        ]
        for (name, more, want) in cases {
            let appearance = try #require(NSAppearance(named: name))
            #expect(Palette.page.value(for: appearance, increaseContrast: more) == want, "\(name.rawValue) \(more)")
        }
    }

    // dynamic draws the color in the value its appearance picks, with Increase Contrast off.
    @Test func dynamic() throws {
        try #require(!NSWorkspace.shared.accessibilityDisplayShouldIncreaseContrast)
        for (name, want) in [(NSAppearance.Name.aqua, UInt32(0xFFFDF9)), (.darkAqua, 0x17100B)] {
            var got: NSColor?
            NSAppearance(named: name)?.performAsCurrentDrawingAppearance {
                got = Palette.page.color.usingColorSpace(.sRGB)
            }
            #expect(got == Palette.color(want).usingColorSpace(.sRGB), "\(name.rawValue)")
        }
    }
}
