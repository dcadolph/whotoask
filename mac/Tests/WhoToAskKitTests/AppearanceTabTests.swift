import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// AppearanceWindow is the real settings window hosted on a tab, over a theme store that shares
// the settings' defaults, as the app's do.
@MainActor
struct AppearanceWindow {
    // tab is the window, with the Sources tab's helpers for reading what it draws.
    let tab: SourcesTab
    // store holds the theme in use and the custom themes.
    let store: ThemeStore

    // open hosts the settings window on tab at its own size. setUp readies the store before the
    // window opens.
    static func open(_ tab: SettingsTab = .appearance, setUp: (ThemeStore) throws -> Void = { _ in }) throws
        -> AppearanceWindow {
        let dir = tempDir("whotoask-view")
        let defaults = try #require(UserDefaults(suiteName: "whotoask-view-\(UUID().uuidString)"))
        let secrets = MemorySecrets()
        let core = CoreMemorySecrets(secrets)
        let model = SettingsModel(
            dir: dir, open: { try Core.open(dir: dir, key: "", secrets: core) },
            secrets: secrets, places: MemoryPlaces(), defaults: defaults
        )
        let store = ThemeStore(defaults: defaults)
        try setUp(store)
        let hosted = host(SettingsView(model: model, themes: store, tab: tab), size: NSSize(width: 640, height: 600))
        return AppearanceWindow(tab: SourcesTab(hosted: hosted, model: model, dir: dir), store: store)
    }

    // listRows are the middles of the five built-in rows of the theme list, in view points from
    // the top, Socrates first.
    static let listRows: [CGFloat] = [55, 83, 111, 139, 167]

    // picked is the index of the built-in row drawn filled as picked: darker at the row's leading
    // inset, where only the fill is drawn, than every other row. It is nil when no row stands out.
    func picked() throws -> Int? {
        let rep = try tab.hosted.render()
        let shades = Self.listRows.map { paper(rep, x: SourcesGrid.edge + 9, y: $0) }
        guard let darkest = shades.min(), let at = shades.firstIndex(of: darkest) else { return nil }
        return shades.enumerated().allSatisfy { $0.offset == at || $0.element > darkest + 0.02 } ? at : nil
    }

    // deleteInk is how dark the darkest point of the Delete button's word is drawn, laid on white,
    // from zero for black to one for white. An enabled button draws it dark and a disabled one
    // faint.
    func deleteInk() throws -> CGFloat {
        let column = NSRect(x: 0, y: 0, width: SourcesGrid.edge + SourcesGrid.list + 8, height: 600)
        let all = try tab.seen(in: column)
        let seen = try #require(all.first { $0.text.hasPrefix("Delete") }, "\(all.map(\.text))")
        let rep = try tab.hosted.render()
        var darkest: CGFloat = 1
        for y in stride(from: seen.frame.minY, to: seen.frame.maxY, by: 0.5) {
            for x in stride(from: seen.frame.minX, to: seen.frame.maxX, by: 0.5) {
                darkest = min(darkest, paper(rep, x: x, y: y))
            }
        }
        return darkest
    }

    // close takes the window down and removes the data directory.
    func close() {
        tab.close()
    }
}

extension ViewTests {
    // AppearanceTabTests check the Appearance tab in the real settings window: the theme list, the
    // preview of the theme in use in both appearances, what a built-in offers, and the Reset
    // WhoToAsk dialog's word on custom themes.
    @MainActor
    @Suite
    struct AppearanceTabTests {
        // hex reads the color at x and y of a render, in view points from the top left.
        static func hex(_ rep: NSBitmapImageRep, _ x: CGFloat, _ y: CGFloat) -> String {
            ThemeSeamTests.hex(rep, x: x, y: y).map { String(format: "%06X", $0) } ?? "none"
        }

        // Test 0: The tab shows every built-in in order with Socrates picked, beside a preview that
        // shares the list's top edge, and nothing reaches the screen.
        @Test func listAndPreview() throws {
            let window = try AppearanceWindow.open()
            defer { window.close() }
            let column = NSRect(x: 0, y: 0, width: SourcesGrid.edge + SourcesGrid.list + 8, height: 600)
            let names = try window.tab.seen(in: column).map(\.text)
            let built = names.filter { ["Socrates", "Moss", "Tide", "Dusk", "Heather"].contains($0) }
            #expect(built == ["Socrates", "Moss", "Tide", "Dusk", "Heather"], "\(names)")
            #expect(!names.contains("My Themes"))
            #expect(try window.picked() == 0)
            let rep = try window.tab.hosted.render()
            #expect(Self.hex(rep, 410, 40) == "3A2316")
            #expect(Self.hex(rep, 410, 37) == "3A2316")
            #expect(Self.hex(rep, 60, 37) == "F7F7F7")
            #expect(!window.tab.hosted.window.isVisible)
            #expect(!NSApp.isActive)
        }

        // Test 1: A pick, made through the store as a row's click makes it, puts the theme in use:
        // the list shows Tide filled, and the preview draws Tide in light and in dark at once, at
        // points where it drew Socrates before.
        @Test func pickChangesTheme() async throws {
            let window = try AppearanceWindow.open()
            defer { window.close() }
            let before = try window.tab.hosted.render()
            #expect(Self.hex(before, 410, 185) == "FFFDF9")
            #expect(Self.hex(before, 596, 185) == "17100B")
            try window.store.choose("tide")
            try await Task.sleep(for: .milliseconds(300))
            #expect(window.store.current == Theme.tide)
            #expect(try window.picked() == 2)
            let rep = try window.tab.hosted.render()
            let points: [(String, CGFloat, CGFloat, String)] = [
                ("band, light", 410, 40, "12303A"), ("band, dark", 596, 40, "0F262E"),
                ("question line, light", 300, 63, "7FD6EA"), ("question line, dark", 486, 63, "7FD6EA"),
                ("backdrop, light", 238, 150, "CFE4EA"), ("backdrop, dark", 424, 150, "1F3138"),
                ("pane, light", 260, 185, "E2F0F4"), ("pane, dark", 446, 185, "142329"),
                ("selection, light", 290, 76, "1A7A96"), ("selection, dark", 476, 76, "1A7A96"),
                ("page, light", 410, 185, "F3FAFC"), ("page, dark", 596, 185, "0B1418"),
                ("card, light", 400, 200, "F7F7F7"), ("card, dark", 590, 200, "252525"),
            ]
            for (name, x, y, want) in points {
                #expect(Self.hex(rep, x, y) == want, "\(name)")
            }
        }

        // Test 2: The theme list holds the keyboard focus as the tab shows, so Down puts the next
        // theme in use and Up the one before, stopping at the top.
        @Test func arrowsMoveThePick() throws {
            let window = try AppearanceWindow.open()
            defer { window.close() }
            window.tab.hosted.press(.up)
            #expect(window.store.currentID == "socrates")
            window.tab.hosted.press(.down)
            #expect(window.store.currentID == "moss")
            window.tab.hosted.press(.down)
            #expect(window.store.currentID == "tide")
            window.tab.hosted.press(.up)
            #expect(window.store.currentID == "moss")
            #expect(try window.picked() == 1)
        }

        // Test 3: A built-in shows no color wells, offers Duplicate to Edit, and has Delete off,
        // drawn faint. A custom theme in use has Delete on, drawn dark, under My Themes, and no
        // Duplicate to Edit.
        @Test func builtInIsReadOnly() throws {
            let builtIn = try AppearanceWindow.open { try $0.choose("moss") }
            defer { builtIn.close() }
            #expect(views(builtIn.tab.hosted.view, NSColorWell.self).isEmpty)
            let off = try builtIn.deleteInk()
            #expect(off > 0.6, "Delete on a built-in: \(off)")
            let builtInLines = try lines(try builtIn.tab.hosted.render())
            #expect(count("Duplicate to Edit", in: builtInLines) == 1, "\(builtInLines)")

            let custom = try AppearanceWindow.open { try $0.duplicate("moss") }
            defer { custom.close() }
            #expect(custom.store.current.name == "Moss 2")
            let on = try custom.deleteInk()
            #expect(on < 0.45, "Delete on a custom theme: \(on)")
            let customLines = try lines(try custom.tab.hosted.render())
            #expect(count("My Themes", in: customLines) == 1, "\(customLines)")
            #expect(count("Moss 2", in: customLines) >= 1, "\(customLines)")
            #expect(count("Duplicate to Edit", in: customLines) == 0, "\(customLines)")
        }

        // Test 4: On the General tab with two custom themes stored, the Reset WhoToAsk dialog's
        // message, as the window builds it, says both are deleted. With none it is the plain
        // sentence and says nothing of themes.
        @Test func resetNamesCustomThemes() throws {
            let two = try AppearanceWindow.open(.general) { store in
                try store.duplicate("moss")
                try store.duplicate("tide")
            }
            defer { two.close() }
            #expect(two.tab.hosted.view.rootView.resetMessage == "This deletes the index, every token and site "
                + "address, and every picked folder and file from this Mac. WhoToAsk goes back to the way it was "
                + "when first installed. Your 2 custom themes are deleted too.")

            let none = try AppearanceWindow.open(.general)
            defer { none.close() }
            #expect(none.tab.hosted.view.rootView.resetMessage == "This deletes the index, every token and site "
                + "address, and every picked folder and file from this Mac. WhoToAsk goes back to the way it was "
                + "when first installed.")
            #expect(!none.tab.hosted.view.rootView.resetMessage.contains("theme"))
        }
    }
}
