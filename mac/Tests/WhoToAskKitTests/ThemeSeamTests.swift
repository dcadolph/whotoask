import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

extension ViewTests {
    // ThemeSeamTests check that hosted views draw the theme in their environment, follow the
    // store's theme in use with no rebuild, and draw Socrates when nothing is injected.
    @MainActor
    @Suite
    struct ThemeSeamTests {
        // hex reads the color at x and y, in view points from the top left, as 0xRRGGBB.
        static func hex(_ rep: NSBitmapImageRep, x: CGFloat, y: CGFloat) -> UInt32? {
            let scale = CGFloat(rep.pixelsWide) / rep.size.width
            guard let c = rep.colorAt(x: Int(x * scale), y: Int(y * scale))?.usingColorSpace(.sRGB) else {
                return nil
            }
            let byte = { (v: CGFloat) in UInt32((v * 255).rounded()) }
            return byte(c.redComponent) << 16 | byte(c.greenComponent) << 8 | byte(c.blueComponent)
        }

        // brightest is the brightest point in a region of a render, as 0xRRGGBB.
        static func brightest(_ rep: NSBitmapImageRep, x: ClosedRange<CGFloat>, y: ClosedRange<CGFloat>) -> UInt32 {
            var best: (hex: UInt32, sum: UInt32) = (0, 0)
            for row in stride(from: y.lowerBound, through: y.upperBound, by: 0.5) {
                for column in stride(from: x.lowerBound, through: x.upperBound, by: 0.5) {
                    guard let h = hex(rep, x: column, y: row) else { continue }
                    let sum = (h >> 16 & 0xFF) + (h >> 8 & 0xFF) + (h & 0xFF)
                    if sum > best.sum { best = (h, sum) }
                }
            }
            return best.hex
        }

        // count is how many pixels of a render are within 6 of want in every channel.
        static func count(_ rep: NSBitmapImageRep, near want: UInt32) -> Int {
            var found = 0
            for y in 0..<rep.pixelsHigh {
                for x in 0..<rep.pixelsWide {
                    guard let c = rep.colorAt(x: x, y: y)?.usingColorSpace(.sRGB) else { continue }
                    let got = [c.redComponent, c.greenComponent, c.blueComponent].map { Int(($0 * 255).rounded()) }
                    let goal = [Int(want >> 16 & 0xFF), Int(want >> 8 & 0xFF), Int(want & 0xFF)]
                    if zip(got, goal).allSatisfy({ abs($0 - $1) <= 6 }) { found += 1 }
                }
            }
            return found
        }

        // Test 0: The owl panel under Moss draws Moss's band, main line, and page at the points
        // Socrates draws its own.
        @Test func mossPanel() async throws {
            let search = try SearchWindow.open(theme: Theme.moss)
            defer { search.close() }
            #expect(await search.ask("billing kafka", people: 4))
            await search.hosted.steady()
            let rep = try search.hosted.render()
            #expect(Self.hex(rep, x: 390, y: 4) == 0x1F3322)
            #expect(Self.hex(rep, x: 390, y: 57) == 0xB5DC7A)
            #expect(Self.hex(rep, x: 396, y: 70) == 0xF7FBF3)
            search.hosted.expectUntouched()
        }

        // Test 1: The same panel with nothing injected draws Socrates' page, #FFFDF9, and not
        // Moss's.
        @Test func nothingInjected() async throws {
            let search = try SearchWindow.open()
            defer { search.close() }
            #expect(await search.ask("billing kafka", people: 4))
            await search.hosted.steady()
            let rep = try search.hosted.render()
            #expect(Self.hex(rep, x: 396, y: 70) == 0xFFFDF9)
            #expect(Self.hex(rep, x: 396, y: 70) != 0xF7FBF3)
            #expect(Self.hex(rep, x: 390, y: 4) == 0x3A2316)
        }

        // Test 2: Choosing a theme in the store redraws a hosted panel in it, with the same
        // hosting view, the same answer, and the same question, so nothing was rebuilt.
        @Test func storeChangeRedraws() async throws {
            let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
            let store = ThemeStore(defaults: defaults)
            let search = try SearchWindow.open(store: store)
            defer { search.close() }
            #expect(await search.ask("billing kafka", people: 4))
            await search.hosted.steady()
            #expect(Self.hex(try search.hosted.render(), x: 396, y: 70) == 0xFFFDF9)
            let view = ObjectIdentifier(search.hosted.view)
            let people = search.model.people.map(\.name)
            try store.choose("moss")
            try await Task.sleep(for: .milliseconds(300))
            #expect(Self.hex(try search.hosted.render(), x: 396, y: 70) == 0xF7FBF3)
            #expect(ObjectIdentifier(search.hosted.view) == view)
            #expect(search.model.people.map(\.name) == people)
            #expect(search.model.query == "billing kafka")
            try store.choose("socrates")
            try await Task.sleep(for: .milliseconds(300))
            #expect(Self.hex(try search.hosted.render(), x: 396, y: 70) == 0xFFFDF9)
        }

        // Test 3: The empty question's placeholder on the band draws in the theme's bandPrompt:
        // #D9C3A8 under Socrates, and Moss's own under Moss. The band's words are drawn dark, so
        // the dark value shows.
        @Test func bandPrompt() async throws {
            for (theme, want) in [(Theme.socrates, UInt32(0xD9C3A8)), (Theme.moss, 0xBFCAB9)] {
                let search = try SearchWindow.open(theme: theme)
                defer { search.close() }
                try await Task.sleep(for: .milliseconds(300))
                let rep = try search.hosted.render()
                #expect(Self.brightest(rep, x: 50...330, y: 6...50) == want, "\(theme.id)")
            }
        }

        // listPane hosts a list pane with its first row picked in an active window, in the dark
        // appearance at contrast.
        static func listPane(_ contrast: ColorSchemeContrast) throws -> NSBitmapImageRep {
            let view = ListPane(rows: ["Ada Park", "Bo Lee"], keys: [["Ada Park"], ["Bo Lee"]], selected: .constant(0))
                .environment(\.appearsActive, true)
                .environment(\._colorSchemeContrast, contrast)
            let hosted = host(view, size: NSSize(width: 260, height: 160))
            defer { hosted.window.close() }
            hosted.window.appearance = NSAppearance(named: .darkAqua)
            settle(0.3)
            return try hosted.render()
        }

        // Test 4: In dark with Increase Contrast the picked row of the list pane wears an edge in
        // Socrates' link color there, #FFD2A6, around its fill, #7A3F1D.
        @Test func pickedRowEdge() throws {
            let rep = try Self.listPane(.increased)
            #expect(Self.count(rep, near: 0x7A3F1D) > 200)
            #expect(Self.count(rep, near: 0xFFD2A6) > 100)
        }

        // Test 5: Without Increase Contrast the picked row is its fill, #B04E18, with no edge in
        // either link color.
        @Test func noEdgeAtStandardContrast() throws {
            let rep = try Self.listPane(.standard)
            #expect(Self.count(rep, near: 0xB04E18) > 200)
            #expect(Self.count(rep, near: 0xFFD2A6) == 0)
            #expect(Self.count(rep, near: 0xF08A3C) == 0)
        }
    }
}
