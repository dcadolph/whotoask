import Foundation
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// ThemeStoreTests hold the theme store to section 4 of the themes design note, each against a
// UserDefaults suite of its own: every action, what is kept and where, what a load skips, and
// what Reset WhoToAsk removes and says.
@MainActor
struct ThemeStoreTests {
    // suite is an empty UserDefaults suite of the test's own.
    static func suite() throws -> UserDefaults {
        try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
    }

    // wrapper is one stored custom theme as the store keeps it: its id beside its theme file.
    static func wrapper(_ id: Any, _ theme: Theme, base: String? = nil) throws -> [String: Any] {
        ["id": id, "file": try JSONSerialization.jsonObject(with: ThemeFile.encode(theme, base: base))]
    }

    // file is a theme file with one unknown key added at the top.
    static func file(_ theme: Theme, extra: String? = nil) throws -> Data {
        var top = try #require(try JSONSerialization.jsonObject(with: ThemeFile.encode(theme)) as? [String: Any])
        if let extra { top[extra] = true }
        return try JSONSerialization.data(withJSONObject: top)
    }

    // Test 0: A fresh store has Socrates in use, the five built-ins, no custom theme, and writes
    // neither key.
    @Test func fresh() throws {
        let defaults = try Self.suite()
        let store = ThemeStore(defaults: defaults)
        #expect(store.current == Theme.socrates)
        #expect(store.all.map(\.id) == ["socrates", "moss", "tide", "dusk", "heather"])
        #expect(store.custom == [])
        #expect(defaults.object(forKey: "WhoToAskTheme") == nil)
        #expect(defaults.object(forKey: "WhoToAskCustomThemes") == nil)
    }

    // Test 1: Choosing a theme puts it in use and keeps its id under WhoToAskTheme, so a new
    // store reads it back. An unknown id changes nothing.
    @Test func choose() throws {
        let defaults = try Self.suite()
        let store = ThemeStore(defaults: defaults)
        try store.choose("moss")
        #expect(store.current == Theme.moss)
        #expect(defaults.string(forKey: "WhoToAskTheme") == "moss")
        #expect(ThemeStore(defaults: defaults).current == Theme.moss)
        #expect(throws: ThemeStore.Refusal.unknown) { try store.choose("nowhere") }
        #expect(store.current == Theme.moss)
    }

    // Test 2: Duplicating gives a copy under a new id and the next free name, with the built-in
    // it came from as its base, and a new store reads the copies back.
    @Test func duplicate() throws {
        let defaults = try Self.suite()
        let store = ThemeStore(defaults: defaults)
        let first = try store.duplicate("moss")
        let second = try store.duplicate("moss")
        let third = try store.duplicate(first.id)
        let socrates = try store.duplicate("socrates")
        #expect([first.name, second.name, third.name, socrates.name] == ["Moss 2", "Moss 3", "Moss 4", "Socrates 2"])
        #expect(Set(store.all.map(\.id)).count == 9)
        #expect(store.custom.map(\.base) == ["moss", "moss", "moss", "socrates"])
        var renamed = first
        renamed.id = "moss"
        renamed.name = "Moss"
        #expect(renamed == Theme.moss)
        #expect(socrates.accent == .system)
        #expect(ThemeStore(defaults: defaults).custom == store.custom)
        #expect(throws: ThemeStore.Refusal.unknown) { try store.duplicate("nowhere") }
    }

    // Test 3: Renaming trims the name and keeps it, refuses a name another theme has with case
    // ignored, a name out of form, and any built-in, and allows a theme's own name in a new case.
    @Test func rename() throws {
        let defaults = try Self.suite()
        let store = ThemeStore(defaults: defaults)
        let copy = try store.duplicate("tide")
        try store.rename(copy.id, to: "  Owl Light  ")
        #expect(store.theme(copy.id)?.name == "Owl Light")
        #expect(ThemeStore(defaults: defaults).theme(copy.id)?.name == "Owl Light")
        #expect(throws: ThemeStore.Refusal.nameTaken("moss")) { try store.rename(copy.id, to: "moss") }
        #expect(throws: ThemeStore.Refusal.badName) { try store.rename(copy.id, to: "  ") }
        #expect(throws: ThemeStore.Refusal.badName) { try store.rename(copy.id, to: String(repeating: "a", count: 41)) }
        #expect(throws: ThemeStore.Refusal.builtIn) { try store.rename("tide", to: "Sea") }
        try store.rename(copy.id, to: "OWL LIGHT")
        #expect(store.theme(copy.id)?.name == "OWL LIGHT")
    }

    // Test 4: Deleting the theme in use puts Socrates in use and keeps that, and the last custom
    // theme gone removes WhoToAskCustomThemes. A built-in cannot be deleted.
    @Test func deleteInUse() throws {
        let defaults = try Self.suite()
        let store = ThemeStore(defaults: defaults)
        let copy = try store.duplicate("dusk")
        try store.choose(copy.id)
        #expect(store.current.id == copy.id)
        #expect(defaults.object(forKey: "WhoToAskCustomThemes") != nil)
        try store.delete(copy.id)
        #expect(store.current == Theme.socrates)
        #expect(store.custom == [])
        #expect(defaults.string(forKey: "WhoToAskTheme") == "socrates")
        #expect(defaults.object(forKey: "WhoToAskCustomThemes") == nil)
        #expect(throws: ThemeStore.Refusal.builtIn) { try store.delete("dusk") }
    }

    // Test 5: A change that passes the guard is kept, Reset Colors puts every token back to the
    // base and keeps the name, and a change that fails a pair leaves the store untouched.
    @Test func resetColors() throws {
        let defaults = try Self.suite()
        let store = ThemeStore(defaults: defaults)
        var copy = try store.duplicate("moss")
        copy[.link].light = 0x2E6B32
        try store.update(copy)
        #expect(store.theme(copy.id)?[.link].light == 0x2E6B32)
        #expect(ThemeStore(defaults: defaults).theme(copy.id)?[.link].light == 0x2E6B32)
        try store.rename(copy.id, to: "Fern")
        try store.resetColors(copy.id)
        let reset = try #require(store.theme(copy.id))
        #expect(reset.name == "Fern")
        #expect(ThemeToken.allCases.allSatisfy { reset[$0] == Theme.moss[$0] })

        let before = store.custom
        var failing = reset
        failing[.link].light = 0xB5DC7A
        do {
            try store.update(failing)
            Issue.record("a failing change was kept")
        } catch {
            guard case .failing(let results) = error as? ThemeStore.Refusal else {
                Issue.record("\(error)")
                return
            }
            #expect(results.first?.name == "link on page, light")
        }
        #expect(store.custom == before)
        #expect(ThemeStore(defaults: defaults).custom == before)
        #expect(throws: ThemeStore.Refusal.builtIn) { try store.resetColors("moss") }
    }

    // Test 6: Import adds the file's theme under a new id with a number on a name in use, reports
    // the unknown keys it ignored, and a refused file changes nothing.
    @Test func importFile() throws {
        let defaults = try Self.suite()
        let store = ThemeStore(defaults: defaults)
        let socrates = try store.importFile(Self.file(Theme.socrates))
        #expect(socrates.theme.name == "Socrates 2")
        #expect(socrates.ignored == [])
        let moss = try store.importFile(Self.file(Theme.moss, extra: "glow"))
        #expect(moss.theme.name == "Moss 2")
        #expect(moss.ignored == ["glow"])
        #expect(try store.importFile(Self.file(Theme.moss)).theme.name == "Moss 3")
        #expect(!Theme.builtIns.contains { $0.id == moss.theme.id })
        #expect(store.custom.map(\.base) == ["socrates", "socrates", "socrates"])

        var newer = try #require(try JSONSerialization.jsonObject(with: ThemeFile.encode(Theme.tide)) as? [String: Any])
        newer["version"] = 2
        let before = store.custom
        #expect(throws: ThemeStore.Refusal.file(.newer)) {
            try store.importFile(JSONSerialization.data(withJSONObject: newer))
        }
        #expect(store.custom == before)
    }

    // Test 7: A name in use gets the lowest free number, and a long name is shortened so the
    // numbered name stays within 40 characters.
    @Test func nameCollision() throws {
        let store = ThemeStore(defaults: try Self.suite())
        var long = Theme.heather
        long.name = String(repeating: "b", count: 40)
        let first = try store.importFile(Self.file(long))
        let second = try store.importFile(Self.file(long))
        #expect(first.theme.name == long.name)
        #expect(second.theme.name == String(repeating: "b", count: 38) + " 2")
        var heather = Theme.heather
        heather.name = "heather"
        #expect(try store.importFile(Self.file(heather)).theme.name == "heather 2")
    }

    // Test 8: The store holds 50 custom themes. A 51st import or duplicate is refused, and a new
    // store reads all 50 back.
    @Test func cap() throws {
        let defaults = try Self.suite()
        let store = ThemeStore(defaults: defaults)
        for _ in 0..<50 {
            try store.importFile(Self.file(Theme.dusk))
        }
        #expect(store.custom.count == 50)
        #expect(throws: ThemeStore.Refusal.full) { try store.importFile(Self.file(Theme.dusk)) }
        #expect(throws: ThemeStore.Refusal.full) { try store.duplicate("dusk") }
        #expect(store.custom.count == 50)
        #expect(ThemeStore(defaults: defaults).custom.count == 50)
        #expect(ThemeStore.customCount(in: defaults) == 50)
    }

    // Test 9: A load skips a stored theme that fails the guard, one under a built-in's id, a
    // repeated id, an empty id, and an entry that is not a wrapper. A failing theme in use gives
    // Socrates.
    @Test func loadSkipsFailing() throws {
        let defaults = try Self.suite()
        var failing = Theme.socrates
        failing.name = "Bad"
        failing[.link].light = 0xE8742A
        var good = Theme.moss
        good.name = "Good"
        let entries: [Any] = [
            try Self.wrapper("bad", failing),
            try Self.wrapper("good", good, base: "moss"),
            try Self.wrapper("moss", good),
            try Self.wrapper("good", Theme.tide),
            try Self.wrapper("", good),
            try Self.wrapper(7, good),
            "not a wrapper",
        ]
        defaults.set(try JSONSerialization.data(withJSONObject: entries), forKey: "WhoToAskCustomThemes")
        defaults.set("bad", forKey: "WhoToAskTheme")
        let store = ThemeStore(defaults: defaults)
        #expect(store.custom.map(\.theme.id) == ["good"])
        #expect(store.custom.first?.theme.name == "Good")
        #expect(store.custom.first?.base == "moss")
        #expect(store.current == Theme.socrates)
        #expect(ThemeStore.customCount(in: defaults) == 1)
    }

    // Test 10: An unknown id in WhoToAskTheme gives Socrates.
    @Test func unknownID() throws {
        let defaults = try Self.suite()
        defaults.set("nowhere", forKey: "WhoToAskTheme")
        let store = ThemeStore(defaults: defaults)
        #expect(store.current == Theme.socrates)
        #expect(store.currentID == "socrates")
    }

    // Test 11: Reset WhoToAsk removes both keys, so a store that reads again has Socrates in use
    // and no custom theme, and Clear Index keeps them.
    @Test func resetRemovesKeys() async throws {
        let defaults = try Self.suite()
        let dir = tempDir("whotoask-theme-reset")
        defer { try? FileManager.default.removeItem(at: dir) }
        let settings = SettingsModel(
            dir: dir, open: { try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(MemorySecrets())) },
            secrets: MemorySecrets(), places: MemoryPlaces(), defaults: defaults)
        let store = ThemeStore(defaults: defaults)
        settings.onReset = { store.reread() }
        let copy = try store.duplicate("heather")
        try store.duplicate("tide")
        try store.choose(copy.id)
        #expect(settings.customThemeCount == 2)

        await settings.clearIndex()
        #expect(defaults.string(forKey: "WhoToAskTheme") == copy.id)
        #expect(defaults.object(forKey: "WhoToAskCustomThemes") != nil)

        await settings.reset()
        #expect(settings.lines == ["Reset. Nothing is kept."])
        #expect(defaults.object(forKey: "WhoToAskTheme") == nil)
        #expect(defaults.object(forKey: "WhoToAskCustomThemes") == nil)
        #expect(store.current == Theme.socrates)
        #expect(store.custom == [])
        #expect(settings.customThemeCount == 0)
    }

    // Test 12: The Reset WhoToAsk dialog says how many custom themes it deletes, one in the
    // singular, and with none it says nothing about themes.
    @Test func resetSentence() {
        let plain = "This deletes the index, every token and site address, and every picked folder and file from "
            + "this Mac. WhoToAsk goes back to the way it was when first installed. "
            + "The list of people kept out goes too."
        #expect(SettingsView.resetSentence(customThemes: 0) == plain)
        #expect(!SettingsView.resetSentence(customThemes: 0).localizedCaseInsensitiveContains("theme"))
        #expect(SettingsView.resetSentence(customThemes: 1) == plain + " Your 1 custom theme is deleted too.")
        #expect(SettingsView.resetSentence(customThemes: 2) == plain + " Your 2 custom themes are deleted too.")
    }

    // Test 13: Duplicate and import each put the new theme in use and keep its id under
    // WhoToAskTheme.
    @Test func addPutsInUse() throws {
        let defaults = try Self.suite()
        let store = ThemeStore(defaults: defaults)
        let copy = try store.duplicate("tide")
        #expect(store.currentID == copy.id)
        #expect(defaults.string(forKey: "WhoToAskTheme") == copy.id)
        #expect(store.current[.page] == Swatch(light: 0xF3FAFC, dark: 0x0B1418))
        let imported = try store.importFile(Self.file(Theme.heather)).theme
        #expect(store.currentID == imported.id)
        #expect(defaults.string(forKey: "WhoToAskTheme") == imported.id)
        #expect(store.current[.page] == Swatch(light: 0xFCF6FD, dark: 0x150D18))
    }

    // Test 14: A number on the end of a name in use comes off before the lowest free number goes
    // on, for a copy and an import alike, and a numbered name not in use stays as it is.
    @Test func numbering() throws {
        let store = ThemeStore(defaults: try Self.suite())
        let two = try store.duplicate("moss")
        #expect(two.name == "Moss 2")
        #expect(try store.duplicate(two.id).name == "Moss 3")
        var file = Theme.moss
        file.name = "Moss 2"
        #expect(try store.importFile(Self.file(file)).theme.name == "Moss 4")
        file.name = "Owl 7"
        #expect(try store.importFile(Self.file(file)).theme.name == "Owl 7")
        #expect(try store.importFile(Self.file(file)).theme.name == "Owl 2")
        file.name = "Route 66x"
        #expect(try store.importFile(Self.file(file)).theme.name == "Route 66x")
        #expect(try store.importFile(Self.file(file)).theme.name == "Route 66x 2")
    }

    // Test 15: Reset Colors puts back the base's accent with its colors, so a copy of Moss set to
    // follow the system accent sets its own again, and the name stays.
    @Test func resetAccent() throws {
        let store = ThemeStore(defaults: try Self.suite())
        var copy = try store.duplicate("moss")
        copy.accent = .system
        copy[.page].light = 0xFFFFFF
        try store.update(copy)
        #expect(store.theme(copy.id)?.accent == .system)
        try store.rename(copy.id, to: "Lichen")
        try store.resetColors(copy.id)
        let reset = try #require(store.theme(copy.id))
        #expect(reset.accent == .theme)
        #expect(reset[.page] == Swatch(light: 0xF7FBF3, dark: 0x0E1510))
        #expect(reset.name == "Lichen")
        #expect(reset.id == copy.id)
    }

    // Test 16: An edit that passes the guard is saved, kept in defaults, and leaves no draft. An
    // edit that fails is held as the draft and changes nothing saved, until Revert drops it.
    @Test func editSavesOrHolds() throws {
        let defaults = try Self.suite()
        let store = ThemeStore(defaults: defaults)
        var copy = try store.duplicate("moss")
        copy[.text].light = 0x000000
        #expect(try store.edit(copy) == [])
        #expect(store.draft == nil)
        #expect(ThemeStore(defaults: defaults).current[.text].light == 0x000000)

        var failing = copy
        failing[.link].light = 0xB3585A
        let failures = try store.edit(failing)
        #expect(failures.map(\.name) == ["link on page, light"])
        #expect(store.draft == failing)
        #expect(store.shown[.link].light == 0xB3585A)
        #expect(store.current[.link].light == 0xB0285A)
        #expect(store.draftFailures.map(\.name) == ["link on page, light"])
        #expect(ThemeStore(defaults: defaults).current[.link].light == 0xB0285A)
        store.revert()
        #expect(store.draft == nil)
        #expect(store.shown[.link].light == 0xB0285A)
    }

    // Test 17: The draft goes when another theme is put in use or the theme's colors are reset,
    // follows a rename, and an edit of a built-in or of a theme not in use is refused.
    @Test func draftLifetime() throws {
        let store = ThemeStore(defaults: try Self.suite())
        var copy = try store.duplicate("moss")
        copy[.link].light = 0xB3585A
        try store.edit(copy)
        try store.rename(copy.id, to: "Lichen")
        #expect(store.draft?.name == "Lichen")
        try store.resetColors(copy.id)
        #expect(store.draft == nil)
        try store.edit(copy)
        #expect(store.draft != nil)
        try store.choose("tide")
        #expect(store.draft == nil)
        #expect(throws: ThemeStore.Refusal.unknown) { try store.edit(copy) }
        var tide = Theme.tide
        tide[.page].light = 0xFFFFFF
        #expect(throws: ThemeStore.Refusal.builtIn) { try store.edit(tide) }
        #expect(store.draft == nil)
    }
}
