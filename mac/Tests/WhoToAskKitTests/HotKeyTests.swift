import AppKit
import Carbon.HIToolbox
import Foundation
import Testing

@testable import WhoToAskKit

// MockHotKey records what the model asks the system for and gives or refuses the shortcut.
@MainActor
final class MockHotKey: HotKeyRegistrar {
    // taken is the shortcut held now, nil when none is.
    var taken: KeyCombo?
    // refuse says the system refuses every shortcut, as when another app holds it.
    var refuse = false
    // action is the last action registered.
    var action: (@MainActor () -> Void)?

    func register(_ combo: KeyCombo, action: @escaping @MainActor () -> Void) -> Bool {
        taken = nil
        guard !refuse else { return false }
        taken = combo
        self.action = action
        return true
    }

    func unregister() { taken = nil }
}

// HotKeyTests check the shortcut that opens the owl from any app.
@MainActor
struct HotKeyTests {
    // defaults is a suite of its own for each test.
    let defaults: UserDefaults

    init() {
        let name = "HotKeyTests-\(UUID().uuidString)"
        defaults = UserDefaults(suiteName: name)!
        defaults.removePersistentDomain(forName: name)
    }

    @Test func newInstallTakesControlOptionSpace() {
        let keys = MockHotKey()
        let model = ShortcutModel(defaults: defaults, registrar: keys) {}
        #expect(keys.taken == nil)
        model.start()
        #expect(model.enabled)
        #expect(keys.taken == .standard)
        #expect(KeyCombo.standard.display == "⌃⌥Space")
        #expect(KeyCombo.standard.keyCode == UInt32(kVK_Space))
    }

    @Test func pressRunsTheAction() {
        let keys = MockHotKey()
        var presses = 0
        let model = ShortcutModel(defaults: defaults, registrar: keys) { presses += 1 }
        model.start()
        keys.action?()
        #expect(presses == 1)
    }

    @Test func offGivesTheShortcutBackAndStaysOff() {
        let keys = MockHotKey()
        let model = ShortcutModel(defaults: defaults, registrar: keys) {}
        model.start()
        model.setEnabled(false)
        #expect(keys.taken == nil)
        let later = MockHotKey()
        let again = ShortcutModel(defaults: defaults, registrar: later) {}
        again.start()
        #expect(!again.enabled)
        #expect(later.taken == nil)
    }

    @Test func pickedShortcutRoundTripsThroughDefaults() {
        let keys = MockHotKey()
        let model = ShortcutModel(defaults: defaults, registrar: keys) {}
        model.start()
        let picked = KeyCombo(keyCode: UInt32(kVK_ANSI_K), modifiers: [.command, .shift], key: "K")
        #expect(model.set(picked))
        #expect(keys.taken == picked)
        #expect(picked.display == "⇧⌘K")
        let again = ShortcutModel(defaults: defaults, registrar: MockHotKey()) {}
        #expect(again.combo == picked)
    }

    @Test func shortcutWithoutControlOptionOrCommandIsRefused() {
        let keys = MockHotKey()
        let model = ShortcutModel(defaults: defaults, registrar: keys) {}
        model.start()
        let plain = KeyCombo(keyCode: UInt32(kVK_ANSI_K), modifiers: [], key: "K")
        let shifted = KeyCombo(keyCode: UInt32(kVK_ANSI_K), modifiers: [.shift], key: "K")
        #expect(!model.set(plain))
        #expect(!model.set(shifted))
        #expect(model.combo == .standard)
        #expect(keys.taken == .standard)
        #expect(model.note?.contains("Control, Option, or Command") == true)
        #expect(ShortcutModel(defaults: defaults, registrar: MockHotKey()) {}.combo == .standard)
    }

    @Test func refusedBySystemSaysSo() {
        let keys = MockHotKey()
        keys.refuse = true
        let model = ShortcutModel(defaults: defaults, registrar: keys) {}
        model.start()
        #expect(model.note == "Another app is using ⌃⌥Space. Pick another shortcut.")
        keys.refuse = false
        model.setEnabled(false)
        #expect(model.note == nil)
    }

    @Test func pauseFreesTheKeysForThePicker() {
        let keys = MockHotKey()
        let model = ShortcutModel(defaults: defaults, registrar: keys) {}
        model.start()
        model.pause()
        #expect(keys.taken == nil)
        model.resume()
        #expect(keys.taken == .standard)
    }

    @Test func keptShortcutThatCannotBeReadFallsBack() {
        defaults.set(["code": 40, "modifiers": 0, "key": "K"], forKey: ShortcutModel.comboKey)
        #expect(ShortcutModel(defaults: defaults, registrar: MockHotKey()) {}.combo == .standard)
        defaults.set("junk", forKey: ShortcutModel.comboKey)
        #expect(ShortcutModel(defaults: defaults, registrar: MockHotKey()) {}.combo == .standard)
    }

    @Test func systemGivesAShortcutAndTakesItBack() {
        let keys = CarbonHotKey()
        let rare = KeyCombo(keyCode: UInt32(kVK_F19), modifiers: [.control, .option, .shift, .command], key: "F19")
        #expect(keys.register(rare) {})
        keys.unregister()
        #expect(keys.register(rare) {})
        keys.unregister()
    }

    @Test func keyPressReadsAsAShortcut() {
        let space = KeyCombo(keyCode: UInt16(kVK_Space), flags: [.control, .option], characters: " ")
        #expect(space == .standard)
        let letter = KeyCombo(keyCode: UInt16(kVK_ANSI_J), flags: [.command, .option], characters: "j")
        #expect(letter?.display == "⌥⌘J")
        #expect(KeyCombo(keyCode: UInt16(kVK_Escape), flags: [.control], characters: "\u{1b}") == nil)
    }
}
