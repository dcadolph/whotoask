import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

extension ViewTests {
    // SettingsThemeTests check what a theme reaches in Settings: the source list's marks, the
    // picked row's fill and ink, and the tint of a switch.
    @MainActor
    @Suite
    struct SettingsThemeTests {
        // render hosts view in a key window's environment and draws it.
        static func render<V: View>(_ view: V, size: NSSize) throws -> NSBitmapImageRep {
            let hosted = host(view.environment(\.controlActiveState, .key), size: size)
            defer { hosted.window.close() }
            settle(0.2)
            return try hosted.render()
        }

        // row draws the Slack row in state, picked and focused as given, under theme when given.
        static func row(_ state: CardState, picked: Bool, focused: Bool, theme: Theme?) throws -> NSBitmapImageRep {
            let row = SourceRow(card: SourceCard.all[1], state: state, picked: picked, focused: focused) {}
                .frame(width: 160).padding(10)
            if let theme { return try render(row.environment(\.theme, theme), size: NSSize(width: 180, height: 64)) }
            return try render(row, size: NSSize(width: 180, height: 64))
        }

        // lightest is the lightest point of the row's title, where its letters are solid.
        static func lightest(_ rep: NSBitmapImageRep) -> UInt32 {
            var best: (hex: UInt32, sum: UInt32) = (0, 0)
            for y in stride(from: 18.0, to: 30, by: 0.5) {
                for x in stride(from: 50.0, to: 80, by: 0.5) {
                    guard let h = ThemeSeamTests.hex(rep, x: x, y: y) else { continue }
                    let sum = (h >> 16 & 0xFF) + (h >> 8 & 0xFF) + (h & 0xFF)
                    if sum > best.sum { best = (h, sum) }
                }
            }
            return best.hex
        }

        // near reports whether two colors are within 6 in every channel.
        static func near(_ a: UInt32, _ b: UInt32) -> Bool {
            [16, 8, 0].allSatisfy { abs(Int(a >> UInt32($0) & 0xFF) - Int(b >> UInt32($0) & 0xFF)) <= 6 }
        }

        // Test 0: Under Moss the focused picked row is Moss's selection, #38803C, with its title in
        // onSelection, #F7FBF3, and its mark in onSelection too, with no green left on it.
        @Test func mossPickedRow() throws {
            let rep = try Self.row(.setUp, picked: true, focused: true, theme: Theme.moss)
            #expect(ThemeSeamTests.hex(rep, x: 14, y: 32) == 0x38803C)
            #expect(Self.near(Self.lightest(rep), 0xF7FBF3), "\(String(format: "%06X", Self.lightest(rep)))")
            #expect(ThemeSeamTests.count(rep, near: 0x248A3D) == 0)
        }

        // Test 1: The marks draw the theme's setUp, #248A3D, and needs, #C25A00, in light, under
        // Moss and under Socrates alike, each with none of the other.
        @Test func marks() throws {
            for theme in [Theme.moss, Theme.socrates] {
                let set = try Self.row(.setUp, picked: false, focused: false, theme: theme)
                #expect(ThemeSeamTests.count(set, near: 0x248A3D) > 10, "\(theme.id)")
                #expect(ThemeSeamTests.count(set, near: 0xC25A00) == 0, "\(theme.id)")
                let needs = try Self.row(.needs("Needs a project"), picked: false, focused: false, theme: theme)
                #expect(ThemeSeamTests.count(needs, near: 0xC25A00) > 10, "\(theme.id)")
                #expect(ThemeSeamTests.count(needs, near: 0x248A3D) == 0, "\(theme.id)")
            }
        }

        // Test 2: Under Socrates, injected or not, the focused picked row still matches the system
        // accent in the light appearance it is hosted in, with white letters, and is not Moss's
        // selection.
        @Test func socratesKeepsSystemAccent() throws {
            var light: NSColor?
            NSAppearance(named: .aqua)?.performAsCurrentDrawingAppearance {
                light = NSColor.controlAccentColor.usingColorSpace(.sRGB)
            }
            let accent = try #require(light)
            let byte = { (v: CGFloat) in UInt32((v * 255).rounded()) }
            let want = byte(accent.redComponent) << 16 | byte(accent.greenComponent) << 8 | byte(accent.blueComponent)
            for theme in [nil, Theme.socrates] {
                let rep = try Self.row(.setUp, picked: true, focused: true, theme: theme)
                let fill = try #require(ThemeSeamTests.hex(rep, x: 14, y: 32))
                #expect(Self.near(fill, want), "fill \(String(format: "%06X", fill)), accent \(String(format: "%06X", want))")
                #expect(fill != 0x38803C)
                #expect(Self.near(Self.lightest(rep), 0xFFFFFF))
            }
        }

        // Test 3: The switch's on color, measured. The switch is an AppKit switch that is on, and
        // its track is drawn outside what an offscreen render captures, so a render shows only the
        // white knob and is the same under Socrates and under Moss's tint. The on color is not
        // measurable here, and unit 8's docs must not claim the tint reaches switches until it is
        // seen in the app.
        @Test func switchOnColor() throws {
            var renders: [Data] = []
            for theme in [Theme.socrates, Theme.moss] {
                let store = ThemeStore(defaults: try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)")))
                try store.choose(theme.id)
                let view = Toggle("On", isOn: .constant(true)).toggleStyle(.switch).labelsHidden()
                    .padding(10).themed(store)
                let rep = try Self.render(view, size: NSSize(width: 80, height: 44))
                #expect(ThemeSeamTests.count(rep, near: 0xFFFFFF) > 1000, "\(theme.id) knob")
                #expect(ThemeSeamTests.count(rep, near: 0x38803C) == 0, "\(theme.id)")
                renders.append(try #require(rep.tiffRepresentation))
            }
            #expect(renders[0] == renders[1])
        }
    }
}
