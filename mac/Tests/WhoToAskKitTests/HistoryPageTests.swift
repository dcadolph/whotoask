import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// keptQuestions are questions about subjects that History keeps, none naming a person.
let keptQuestions = ["who runs terraform", "kafka deploys", "infra oncall", "billing service", "payments ledger"]

extension ViewTests {
    // HistoryPageTests check the History page, the points that keep a question, that the owl never
    // shows one, and that Reset forgets the switch.
    @MainActor
    @Suite
    struct HistoryPageTests {
        // open returns a core over a fresh demo index, a fresh defaults suite, and the index's
        // directory.
        func open() throws -> (Core, UserDefaults, URL) {
            let (core, dir) = try RecordModelTests.open()
            let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
            return (core, defaults, dir)
        }

        // drawn hosts view and returns the lines it draws.
        func drawn<V: View>(_ view: V, size: NSSize) async throws -> [String] {
            let hosted = host(view, size: size)
            defer { hosted.window.close() }
            await hosted.steady()
            let rep = try hosted.render()
            hosted.expectUntouched()
            return try lines(rep)
        }

        // Test 0: The page draws its title, sub line, heads, each kept question newest first with
        // when it was asked, and an empty History draws its one line.
        @Test func rendersRows() async throws {
            let (core, defaults, dir) = try open()
            defer { try? FileManager.default.removeItem(at: dir) }
            #expect(HistoryPage.sub
                == "Questions asked on this Mac. They never leave it, and a question that names a person is not kept.")
            #expect(HistoryPage.empty == "No questions yet.")
            let history = HistoryModel(core: core, defaults: defaults)
            let size = NSSize(width: 900, height: 500)
            let empty = try await drawn(HistoryPage(history: history, ask: { _ in }), size: size)
            #expect(count("No questions yet.", in: empty) == 1, "\(empty)")
            for question in keptQuestions.prefix(3) {
                await history.record(question)
            }
            await history.load()
            #expect(history.entries.map(\.question) == keptQuestions.prefix(3).reversed())
            let got = try await drawn(HistoryPage(history: history, ask: { _ in }), size: size)
            for text in ["History", "Questions asked on this Mac", "Question", "Asked"] + keptQuestions.prefix(3) {
                #expect(count(text, in: got) >= 1, "\(text) in \(got)")
            }
            #expect(count("Today at", in: got) == 3, "\(got)")
            #expect(count("No questions yet.", in: got) == 0, "\(got)")
        }

        // Test 1: With the switch off the page says so and a commit keeps nothing, and with it on
        // the line is gone. The switch is kept in defaults.
        @Test func offLine() async throws {
            let (core, defaults, dir) = try open()
            defer { try? FileManager.default.removeItem(at: dir) }
            #expect(HistoryPage.offLine == "History is off. Nothing is being kept.")
            #expect(HistoryPage.switchName == "Keep history")
            #expect(HistoryPage.switchHelp == "When off, no question is kept")
            let history = HistoryModel(core: core, defaults: defaults)
            #expect(history.keep)
            history.keep = false
            #expect(defaults.object(forKey: HistoryModel.keepKey) as? Bool == false)
            await history.record(keptQuestions[0])
            await history.load()
            #expect(history.entries.isEmpty)
            let size = NSSize(width: 900, height: 400)
            let off = try await drawn(HistoryPage(history: history, ask: { _ in }), size: size)
            #expect(count("History is off.", in: off) == 1, "\(off)")
            history.keep = true
            let on = try await drawn(HistoryPage(history: history, ask: { _ in }), size: size)
            #expect(count("History is off.", in: on) == 0, "\(on)")
        }

        // Test 2: Clear History asks with the note's words, is off with no rows, and clears every
        // question, and a row's menu removes one.
        @Test func clearAsks() async throws {
            let (core, defaults, dir) = try open()
            defer { try? FileManager.default.removeItem(at: dir) }
            #expect(HistoryPage.clearButton == "Clear History…")
            #expect(HistoryPage.clearHelp == "Delete every question kept on this Mac. Asks first")
            #expect(HistoryPage.clearTitle == "Clear History?")
            #expect(HistoryPage.clearMessage == "This deletes every question kept on this Mac. It cannot be undone.")
            #expect(HistoryPage.clearAction == "Clear History")
            #expect(HistoryPage.removeName == "Remove from History")
            #expect(!HistoryPage.canClear(0))
            #expect(HistoryPage.canClear(1))
            let history = HistoryModel(core: core, defaults: defaults)
            await history.load()
            for question in keptQuestions.prefix(3) {
                await history.record(question)
            }
            #expect(history.entries.count == 3)
            await history.remove(keptQuestions[1])
            #expect(history.entries.map(\.question) == [keptQuestions[2], keptQuestions[0]])
            await history.clear()
            #expect(history.entries.isEmpty && history.error == nil)
            let again = HistoryModel(core: core, defaults: defaults)
            await again.load()
            #expect(again.entries.isEmpty)
        }

        // Test 3: A question asked alone is not kept. Acting on its answer keeps it once, a new
        // answer can be kept again, Return, Command-Return, a click, and a channel link each keep
        // it, an answer with no row is never kept, and a question naming a person reaches the
        // core and is skipped there.
        @Test func commitPoints() async throws {
            let (core, defaults, dir) = try open()
            defer { try? FileManager.default.removeItem(at: dir) }
            let history = HistoryModel(core: core, defaults: defaults)
            await history.load()
            let model = SearchModel(core: core, delay: .milliseconds(1), defaults: defaults, opener: Opened().open)
            var handed: [String] = []
            model.onCommit = { handed.append($0) }

            await model.ask("terraform")
            #expect(!model.people.isEmpty)
            #expect(handed.isEmpty)
            model.commit()
            model.commit()
            #expect(handed == ["terraform"])

            model.query = "terraform"
            await model.ask("terraform")
            await model.submit()
            #expect(handed == ["terraform", "terraform"])

            model.query = "kafka"
            await model.ask("kafka")
            await model.showMarked()
            #expect(handed.last == "kafka" && handed.count == 3)
            model.back()
            if let first = model.people.first { await model.select(first.id) }
            #expect(handed.count == 3)

            await model.ask("infra")
            let person = try #require(model.people.first)
            await model.select(person.id)
            #expect(handed.last == "infra" && handed.count == 4)
            model.back()

            await model.ask("terraform")
            model.openLink("https://example.com/infra")
            #expect(handed.count == 5)

            await model.ask("qqzzxv")
            #expect(model.people.isEmpty && model.channels.isEmpty && model.teams.isEmpty && model.closest.isEmpty)
            model.commit()
            #expect(handed.count == 5)

            model.onCommit = nil
            for question in ["terraform", person.name] {
                await model.ask(question)
                model.commit()
                await history.record(model.answered)
            }
            #expect(history.entries.map(\.question).contains("terraform"))
            #expect(!history.entries.map(\.question).contains { $0.localizedCaseInsensitiveContains(person.name) })
        }

        // Test 4: The owl with an empty field draws none of five kept questions, though History
        // holds all five.
        @Test func owlNeverShowsHistory() async throws {
            let (core, defaults, dir) = try open()
            defer { try? FileManager.default.removeItem(at: dir) }
            let history = HistoryModel(core: core, defaults: defaults)
            await history.load()
            for question in keptQuestions {
                await history.record(question)
            }
            #expect(history.entries.count == 5)
            let model = SearchModel(core: core, delay: .milliseconds(1), defaults: defaults, opener: Opened().open)
            let got = try await drawn(SearchView(model: model, request: WindowRequest(), saved: SavedModel(core: core)),
                                      size: NSSize(width: SearchView.width, height: 500))
            #expect(model.query.isEmpty)
            #expect(!got.isEmpty)
            for question in keptQuestions {
                #expect(!got.contains { $0.localizedCaseInsensitiveContains(question) }, "\(question) in \(got)")
            }
        }

        // Test 5: Clear Index keeps the History switch, the last look, the window's section, when
        // Teams was signed in, the theme in use, the custom themes, and the owl's shortcut, and says
        // it deletes the history. Reset removes them all, and the switch is back on without being
        // written.
        @Test func resetForgetsSwitch() async throws {
            #expect(SettingsView.clearSentence == "This deletes everything WhoToAsk has indexed on this Mac, with your "
                + "pins, saved asks, pages, and history. Your tokens and picked folders stay, so Index Now can build "
                + "it again. People removed from the index stay out.")
            #expect(SidebarItem.storeKey == SettingsModel.sectionKey)
            #expect(Set(SettingsModel.resetKeys) == [HistoryModel.keepKey, LastLook.key, SidebarItem.storeKey,
                                                     SettingsModel.teamsSignedInKey, "WhoToAskTheme",
                                                     "WhoToAskCustomThemes", ShortcutModel.enabledKey,
                                                     ShortcutModel.comboKey])
            let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
            let dir = tempDir("whotoask-reset")
            defer { try? FileManager.default.removeItem(at: dir) }
            let settings = SettingsModel(
                dir: dir, open: { try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(MemorySecrets())) },
                secrets: MemorySecrets(), places: MemoryPlaces(), defaults: defaults)
            let history = HistoryModel(core: settings.core, defaults: defaults)
            settings.onReset = { history.reread() }
            history.keep = false
            LastLook(defaults: defaults).move(now: Date())
            defaults.set(SidebarItem.pages.rawValue, forKey: SidebarItem.storeKey)
            defaults.set(Date(), forKey: SettingsModel.teamsSignedInKey)
            defaults.set("moss", forKey: "WhoToAskTheme")
            defaults.set(Data("[]".utf8), forKey: "WhoToAskCustomThemes")
            defaults.set(false, forKey: ShortcutModel.enabledKey)
            defaults.set(["code": 40, "modifiers": 9, "key": "K"], forKey: ShortcutModel.comboKey)

            await settings.clearIndex()
            for key in SettingsModel.resetKeys {
                #expect(defaults.object(forKey: key) != nil, "\(key)")
            }
            #expect(!history.keep)

            await settings.reset()
            #expect(settings.lines == ["Reset. Nothing is kept."])
            for key in SettingsModel.resetKeys {
                #expect(defaults.object(forKey: key) == nil, "\(key)")
            }
            #expect(history.keep)
            #expect(SidebarItem.first(defaults.string(forKey: SidebarItem.storeKey)) == .home)
        }

        // Test 6: A question cleared from History stays cleared when the app asks it again, as the
        // owl does each time it opens. Typing it again by hand keeps it again, once.
        @Test func clearedStaysCleared() async throws {
            let (core, defaults, dir) = try open()
            defer { try? FileManager.default.removeItem(at: dir) }
            let model = SearchModel(core: core, delay: .milliseconds(1), defaults: defaults, opener: Opened().open)
            var kept: [String] = []
            model.onCommit = { kept.append($0) }
            model.query = "terraform"
            await model.ask("terraform")
            #expect(!model.people.isEmpty)
            model.commit()
            #expect(kept == ["terraform"])

            kept = []
            await model.opened()
            #expect(model.answered == "terraform" && !model.people.isEmpty)
            model.commit()
            #expect(kept.isEmpty)
            await model.reask()
            model.commit()
            #expect(kept.isEmpty)

            model.typed("terrafor")
            model.typed("terraform")
            model.commit()
            model.commit()
            #expect(kept == ["terraform"])

            // A question never kept is still kept after the app asks it again.
            kept = []
            model.query = "kafka"
            await model.ask("kafka")
            await model.reask()
            model.commit()
            #expect(kept == ["kafka"])
        }

        // Test 7: Reset puts the owl's shortcut back to a first install's: on, Control Option Space,
        // and taken from the system. Clear Index leaves it as picked.
        @Test func resetRestoresShortcut() async throws {
            let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
            let dir = tempDir("whotoask-reset")
            defer { try? FileManager.default.removeItem(at: dir) }
            let settings = SettingsModel(
                dir: dir, open: { try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(MemorySecrets())) },
                secrets: MemorySecrets(), places: MemoryPlaces(), defaults: defaults)
            let keys = MockHotKey()
            let shortcut = ShortcutModel(defaults: defaults, registrar: keys) {}
            let search = SearchModel(core: settings.core, defaults: defaults, opener: Opened().open)
            let saved = SavedModel(core: settings.core)
            let history = HistoryModel(core: settings.core, defaults: defaults)
            let themes = ThemeStore(defaults: defaults)
            AppModel.connect(settings, search: search, saved: saved, history: history, themes: themes,
                             shortcut: shortcut)
            let picked = KeyCombo(keyCode: 40, modifiers: [.command, .option], key: "K")
            #expect(shortcut.set(picked))
            shortcut.setEnabled(false)
            #expect(keys.taken == nil)

            await settings.clearIndex()
            #expect(!shortcut.enabled && shortcut.combo == picked)

            await settings.reset()
            #expect(shortcut.enabled)
            #expect(shortcut.combo == .standard)
            #expect(keys.taken == .standard)
            #expect(defaults.object(forKey: ShortcutModel.enabledKey) == nil)
            #expect(defaults.object(forKey: ShortcutModel.comboKey) == nil)
        }
    }
}
