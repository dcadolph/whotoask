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
    // defaults is where the store keeps them.
    let defaults: UserDefaults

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
        return AppearanceWindow(tab: SourcesTab(hosted: hosted, model: model, dir: dir), store: store,
                                defaults: defaults)
    }

    // field is the topmost hex field showing text.
    func field(_ text: String) throws -> NSTextField {
        let fields = tab.fields()
        return try #require(fields.first { $0.stringValue == text }, "\(fields.map(\.stringValue))")
    }

    // type puts the cursor in field, selects what it holds, and types text over it.
    func type(_ text: String, into field: NSTextField) throws {
        #expect(tab.focus(field))
        field.currentEditor()?.selectAll(nil)
        tab.hosted.type(text)
    }

    // wells are the color wells, top to bottom, the light one of a row before its dark one.
    func wells() -> [NSColorWell] {
        views(tab.hosted.view, NSColorWell.self).sorted {
            let a = $0.convert($0.bounds, to: nil), b = $1.convert($1.bounds, to: nil)
            return a.maxY != b.maxY ? a.maxY > b.maxY : a.minX < b.minX
        }
    }

    // saved is the theme in use as a fresh store reads it from defaults.
    func saved() -> Theme {
        ThemeStore(defaults: defaults).current
    }

    // text is every line of text recognized in the window, joined by spaces.
    func text() throws -> String {
        try tab.seen(in: NSRect(x: 0, y: 0, width: 640, height: 600)).map(\.text).joined(separator: " ")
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
                ("question line, light", 300, 63, "FF8A65"), ("question line, dark", 486, 63, "FF8A65"),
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
        // drawn faint. A custom theme in use has wells, Delete on, drawn dark, under My Themes,
        // and no Duplicate to Edit.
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
            #expect(custom.wells().count >= 2)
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
                + "when first installed. The list of people kept out goes too. Your 2 custom themes are deleted too.")

            let none = try AppearanceWindow.open(.general)
            defer { none.close() }
            #expect(none.tab.hosted.view.rootView.resetMessage == "This deletes the index, every token and site "
                + "address, and every picked folder and file from this Mac. WhoToAsk goes back to the way it was "
                + "when first installed. The list of people kept out goes too.")
            #expect(!none.tab.hosted.view.rootView.resetMessage.contains("theme"))
        }

        // Test 5: A color typed into a custom theme's light Page field, in lower case with no #,
        // saves and applies as it is typed: the store and defaults hold #FFFFFF, the preview draws
        // it in light while dark stays Moss's, and Return shows it as #FFFFFF.
        @Test func typedColorSaves() async throws {
            let window = try AppearanceWindow.open { try $0.duplicate("moss") }
            defer { window.close() }
            let page = try window.field("#F7FBF3")
            try window.type("ffffff", into: page)
            try await Task.sleep(for: .milliseconds(300))
            #expect(window.store.current[.page].light == 0xFFFFFF)
            #expect(window.store.draft == nil)
            #expect(window.saved()[.page].light == 0xFFFFFF)
            let rep = try window.tab.hosted.render()
            #expect(Self.hex(rep, 410, 185) == "FFFFFF")
            #expect(Self.hex(rep, 596, 185) == "0E1510")
            window.tab.hosted.press(.enter)
            try await Task.sleep(for: .milliseconds(200))
            #expect(page.stringValue == "#FFFFFF")
        }

        // Test 6: A color picked in the light Page well is stored converted to sRGB and rounded
        // to 8 bits a channel: red 0.999, green 1, and blue 0.996 save as #FFFFFE, which the
        // preview draws.
        @Test func wellPickSaves() async throws {
            let window = try AppearanceWindow.open { try $0.duplicate("moss") }
            defer { window.close() }
            let well = try #require(window.wells().first)
            #expect(ColorWell.hex(well.color) == 0xF7FBF3)
            well.color = NSColor(srgbRed: 0.999, green: 1, blue: 0.996, alpha: 1)
            _ = well.sendAction(well.action, to: well.target)
            try await Task.sleep(for: .milliseconds(300))
            #expect(window.store.current[.page].light == 0xFFFFFE)
            #expect(window.saved()[.page].light == 0xFFFFFE)
            #expect(Self.hex(try window.tab.hosted.render(), 410, 185) == "FFFFFE")
        }

        // Test 7: A typed change that fails a pair saves nothing: the store and defaults keep
        // Moss's light page, #F7FBF3, while the preview shows the draft's #D7E7DF, and the line
        // under the list says Not saved and names control edge on page in light at 2.99, never
        // rounded up to 3.00. Revert puts the preview back.
        @Test func failingChangeHolds() async throws {
            let window = try AppearanceWindow.open { try $0.duplicate("moss") }
            defer { window.close() }
            try window.type("#D7E7DF", into: try window.field("#F7FBF3"))
            try await Task.sleep(for: .milliseconds(300))
            #expect(window.store.current[.page].light == 0xF7FBF3)
            #expect(window.saved()[.page].light == 0xF7FBF3)
            #expect(window.store.draft?[.page].light == 0xD7E7DF)
            #expect(AppearanceTab.failureText(window.store.draftFailures) == "Not saved. These colors are too close to "
                + "read. Make each pair differ more, or click Revert.\nControl edge on Page in light: 2.99 to 1, needs 3.0.")
            #expect(Self.hex(try window.tab.hosted.render(), 410, 185) == "D7E7DF")
            let shown = try window.text()
            for words in ["Not saved", "Control edge on Page in light", "2.99 to 1", "Revert"] {
                #expect(shown.contains(words), "\(words) in \(shown)")
            }
            #expect(!shown.contains("3.00"))
            window.store.revert()
            try await Task.sleep(for: .milliseconds(300))
            #expect(Self.hex(try window.tab.hosted.render(), 410, 185) == "F7FBF3")
            #expect(!(try window.text()).contains("Not saved"))
        }

        // Test 8: Something typed that is not a color saves nothing and leaves no draft, and on
        // Return the field keeps it with a hint under the row.
        @Test func badHexHints() async throws {
            let window = try AppearanceWindow.open { try $0.duplicate("moss") }
            defer { window.close() }
            #expect(!(try window.text()).contains("six hex digits"))
            let page = try window.field("#F7FBF3")
            try window.type("#E0FCF", into: page)
            window.tab.hosted.press(.enter)
            try await Task.sleep(for: .milliseconds(300))
            #expect(window.store.current[.page].light == 0xF7FBF3)
            #expect(window.store.draft == nil)
            #expect(window.saved()[.page].light == 0xF7FBF3)
            #expect(page.stringValue == "#E0FCF")
            #expect(try window.text().contains("Use six hex digits"))
        }

        // Test 9: The name field stores nothing while a name is typed. Return renames, and a taken
        // name is refused on Return with the reason under the list, the stored name kept, and
        // what was typed left in the field.
        @Test func renameOnReturn() async throws {
            let window = try AppearanceWindow.open { try $0.duplicate("moss") }
            defer { window.close() }
            let name = try window.field("Moss 2")
            try window.type("Lichen", into: name)
            try await Task.sleep(for: .milliseconds(200))
            #expect(window.store.current.name == "Moss 2")
            window.tab.hosted.press(.enter)
            try await Task.sleep(for: .milliseconds(300))
            #expect(window.store.current.name == "Lichen")
            #expect(window.saved().name == "Lichen")
            try window.type("Tide", into: name)
            try await Task.sleep(for: .milliseconds(200))
            #expect(window.store.current.name == "Lichen")
            #expect(window.saved().name == "Lichen")
            window.tab.hosted.press(.enter)
            try await Task.sleep(for: .milliseconds(300))
            #expect(window.store.current.name == "Lichen")
            #expect(window.saved().name == "Lichen")
            #expect(name.stringValue == "Tide")
            #expect(try window.text().contains("already named Tide"))
        }

        // Test 10: A color typed into a copy of Socrates drops that token's Increase Contrast
        // values, so the edit shows with Increase Contrast on, while every other token keeps its
        // own.
        @Test func editDropsIncreaseContrast() async throws {
            let window = try AppearanceWindow.open { try $0.duplicate("socrates") }
            defer { window.close() }
            try window.type("fafafa", into: try window.field("#FFFDF9"))
            try await Task.sleep(for: .milliseconds(300))
            #expect(window.store.draft == nil)
            #expect(window.saved()[.page] == Swatch(light: 0xFAFAFA, dark: 0x17100B))
            #expect(window.saved()[.text] == Swatch(light: 0x2B1A10, dark: 0xF3E9DC, lightHigh: 0x1A0F08, darkHigh: 0xFFFFFF))
            #expect(window.saved()[.link] == Swatch(light: 0xB04E18, dark: 0xF08A3C, lightHigh: 0x7A3F1D, darkHigh: 0xFFD2A6))
        }

        // Test 11: Copy as JSON then Paste JSON gives an equal theme under a numbered name: Moss
        // pastes as Moss 2, based on Moss, and a copy of Moss 2 pastes as Moss 3. The list shows
        // both under My Themes, and each paste is put in use.
        @Test func copyThenPaste() async throws {
            let board = NSPasteboard(name: NSPasteboard.Name("whotoask-test-\(UUID().uuidString)"))
            defer { board.releaseGlobally() }
            let window = try AppearanceWindow.open { try $0.choose("moss") }
            defer { window.close() }
            AppearanceTab.copy(window.store, to: board)
            #expect(AppearanceTab.paste(from: board, into: window.store) == "Imported Moss 2.")
            var want = Theme.moss
            want.id = window.store.currentID
            want.name = "Moss 2"
            #expect(window.store.current == want)
            #expect(window.store.custom.first?.base == "moss")
            AppearanceTab.copy(window.store, to: board)
            #expect(AppearanceTab.paste(from: board, into: window.store) == "Imported Moss 3.")
            want.id = window.store.currentID
            want.name = "Moss 3"
            #expect(window.store.current == want)
            #expect(window.store.custom.map(\.base) == ["moss", "moss"])
            try await Task.sleep(for: .milliseconds(300))
            let shown = try window.text()
            for words in ["My Themes", "Moss 2", "Moss 3"] {
                #expect(shown.contains(words), "\(words) in \(shown)")
            }
        }

        // Test 12: A theme file imported from disk is stored with its unknown key named, and the
        // file is read only up to the largest theme file.
        @Test func importFromFile() throws {
            let dir = tempDir("whotoask-theme")
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            defer { try? FileManager.default.removeItem(at: dir) }
            var top = try #require(try JSONSerialization.jsonObject(with: ThemeFile.encode(Theme.tide)) as? [String: Any])
            top["glow"] = true
            let file = dir.appendingPathComponent("Tide.whotoask-theme.json")
            try JSONSerialization.data(withJSONObject: top).write(to: file)
            let store = ThemeStore(defaults: try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)")))
            #expect(AppearanceTab.importFile(at: file, into: store) == "Imported Tide 2. Ignored 1 unknown key: glow.")
            #expect(store.current.name == "Tide 2")
            let big = dir.appendingPathComponent("big.json")
            try Data(repeating: 0x20, count: 200_000).write(to: big)
            #expect(AppearanceTab.importFile(at: big, into: store)
                == "This file is too large to be a theme. A theme file holds at most 65,536 bytes.")
            #expect(AppearanceTab.importFile(at: dir.appendingPathComponent("gone.json"), into: store)
                == "WhoToAsk could not read gone.json.")
            #expect(store.custom.count == 1)
        }

        // Test 13: A refused file, two refused pastes, and an empty pasteboard leave the list as it
        // was, with nothing stored and Moss still in use, and the line says why. A refused paste
        // speaks of pasted text, not a file.
        @Test func refusedLeavesList() async throws {
            let board = NSPasteboard(name: NSPasteboard.Name("whotoask-test-\(UUID().uuidString)"))
            defer { board.releaseGlobally() }
            let window = try AppearanceWindow.open { try $0.choose("moss") }
            defer { window.close() }
            let dir = tempDir("whotoask-theme")
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            defer { try? FileManager.default.removeItem(at: dir) }
            var top = try #require(try JSONSerialization.jsonObject(with: ThemeFile.encode(Theme.moss)) as? [String: Any])
            top["version"] = 2
            let file = dir.appendingPathComponent("Moss.whotoask-theme.json")
            try JSONSerialization.data(withJSONObject: top).write(to: file)
            #expect(AppearanceTab.importFile(at: file, into: window.store) == "This theme needs a newer WhoToAsk.")
            board.clearContents()
            board.setString("not a theme", forType: .string)
            #expect(AppearanceTab.paste(from: board, into: window.store)
                == "The pasted text is not a theme. A theme is one JSON object.")
            board.clearContents()
            board.setString(String(repeating: " ", count: 70_000), forType: .string)
            #expect(AppearanceTab.paste(from: board, into: window.store)
                == "The pasted text is too large to be a theme. A theme holds at most 65,536 bytes.")
            board.clearContents()
            #expect(AppearanceTab.paste(from: board, into: window.store) == "The pasteboard holds no text to read as a theme.")
            #expect(window.store.all.map(\.id) == ["socrates", "moss", "tide", "dusk", "heather"])
            #expect(window.store.currentID == "moss")
            #expect(window.defaults.object(forKey: ThemeStore.customKey) == nil)
            try await Task.sleep(for: .milliseconds(300))
            #expect(try window.picked() == 1)
            #expect(!(try window.text()).contains("My Themes"))
        }

        // Test 14: Letters that are not a color stay with the theme they were typed into: another
        // custom theme shows its own colors, and Reset Colors clears them with their hint.
        @Test func typedLettersStayBehind() async throws {
            let window = try AppearanceWindow.open {
                try $0.duplicate("tide")
                try $0.duplicate("moss")
            }
            defer { window.close() }
            Element.read()
            let moss = window.store.currentID
            let tide = try #require(window.store.custom.first { $0.theme.id != moss }).theme.id
            for leave in ["pick", "reset"] {
                try window.type("#12", into: try window.field("#F7FBF3"))
                window.tab.hosted.press(.enter)
                await rest(0.3)
                #expect(try window.field("#12").stringValue == "#12")
                #expect(try window.text().contains("six hex digits"))
                if leave == "pick" {
                    try window.store.choose(tide)
                } else {
                    let button = try #require(Element.all(in: window.tab.hosted.window).first { $0.has("Reset Colors") },
                                              "\(Element.all(in: window.tab.hosted.window).map(\.words))")
                    #expect(button.press())
                }
                await rest(0.3)
                #expect(!window.tab.fields().contains { $0.stringValue == "#12" }, "after \(leave)")
                #expect(try !window.text().contains("six hex digits"), "after \(leave)")
                try window.store.choose(moss)
                await rest(0.3)
            }
        }
    }
}
