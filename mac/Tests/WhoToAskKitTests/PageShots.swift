import AppKit
import Foundation
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// shotsDir is the folder the page drawings go in, nil unless WHOTOASK_SHOTS names one.
let shotsDir = ProcessInfo.processInfo.environment["WHOTOASK_SHOTS"].map { URL(fileURLWithPath: $0, isDirectory: true) }

extension ViewTests {
    // PageShots draw the pages a new person meets to PNG files, so they can be read without the
    // app ever reaching the screen. They run only when WHOTOASK_SHOTS names a folder.
    @MainActor
    @Suite(.enabled(if: shotsDir != nil))
    struct PageShots {
        // page is the space beside the sidebar in a window at its default size.
        nonisolated static let page = NSSize(width: 900, height: 700)

        // shoot hosts view at size, waits until ready, and writes it to name.png.
        func shoot<V: View>(_ name: String, _ view: V, size: NSSize = page, dark: Bool = false,
                            ready: () -> Bool = { true }) async throws {
            let hosted = host(view.environment(\.controlActiveState, .key), size: size)
            defer { hosted.window.close() }
            if dark { hosted.window.appearance = NSAppearance(named: .darkAqua) }
            _ = await waitFor(30, ready)
            await hosted.steady()
            settle(0.5)
            let rep = try hosted.render()
            let dir = try #require(shotsDir)
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            let png = try #require(rep.representation(using: .png, properties: [:]))
            try png.write(to: dir.appendingPathComponent("\(name).png"))
        }

        // settings returns the settings a new install has over dir, with the sample company bundled.
        func settings(_ dir: URL, _ defaults: UserDefaults) throws -> SettingsModel {
            SettingsModel(dir: dir, open: { try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(MemorySecrets())) },
                          secrets: MemorySecrets(), places: MemoryPlaces(), defaults: defaults,
                          sampleDir: try sampleCompany.get(), loginItem: MockLoginItem())
        }

        // home is Home over model with nothing its links open.
        func home(_ model: SettingsModel) -> HomePage {
            HomePage(settings: model, saved: SavedModel(core: model.core), home: HomeModel(defaults: UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)")!),
                     openSubject: { _ in }, openChannel: { _ in }, ask: { _ in }, openSettings: {})
        }

        // tabs draws every Settings tab over model, each named with prefix.
        func tabs(_ prefix: String, _ model: SettingsModel, _ defaults: UserDefaults) async throws {
            let shortcut = ShortcutModel(defaults: defaults, registrar: MockHotKey()) {}
            shortcut.start()
            for tab in SettingsTab.allCases {
                let view = SettingsView(model: model, themes: ThemeStore(defaults: defaults), shortcut: shortcut, tab: tab)
                try await shoot("\(prefix)-settings-\(tab)", view, size: NSSize(width: 640, height: 600))
            }
        }

        // search draws the Search page and the owl's panel over model after question.
        func search(_ name: String, _ model: SettingsModel, _ question: String) async throws {
            let search = SearchModel(core: model.core, delay: .milliseconds(1), opener: { _ in true })
            search.sample = model.status?.sample == true
            search.empty = (model.status?.people ?? 0) == 0
            search.query = question
            if !question.isEmpty { await search.ask(question) }
            try await shoot("\(name)-page", SearchPage(model: search, openPerson: { _ in }))
            let owl = SearchView(model: search, request: WindowRequest(), saved: SavedModel(core: model.core))
            try await shoot("\(name)-owl", owl, size: NSSize(width: SearchView.width, height: 600))
        }

        // draw draws every page a new person meets, first with nothing indexed and then with the
        // sample company loaded.
        @Test func draw() async throws {
            let dir = tempDir("whotoask-shots")
            defer { try? FileManager.default.removeItem(at: dir) }
            let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
            let model = try settings(dir, defaults)
            await model.loadStatus()
            try await shoot("1-first-home", home(model))
            try await search("1-first-search", model, "")
            try await search("1-first-search-asked", model, "terraform")
            try await tabs("1-first", model, defaults)

            await model.loadSample()
            try #require(model.status?.people == 220)
            for dark in [false, true] {
                let page = home(model)
                try await shoot("2-sample-home\(dark ? "-dark" : "")", page, dark: dark) { page.home.changes != nil }
                #expect(page.home.changes != nil, "\(page.home.changesError ?? "changes never read")")
            }
            try await search("2-sample-search-blank", model, "")
            try await search("2-sample-search", model, "billing keeps breaking for some customers")
            try await search("2-sample-search-none", model, "zzqx")
            try await tabs("2-sample", model, defaults)
            for card in SourceCard.all {
                model.source = card.title
                let view = SettingsView(model: model, themes: ThemeStore(defaults: defaults), tab: .sources)
                try await shoot("3-source-\(card.symbol)", view, size: NSSize(width: 640, height: 600))
            }
        }

        // drawCards draws every source's card with nothing stored and with its secrets stored, in light
        // and in dark, and the Atlassian cards on a Server site too.
        @Test func drawCards() async throws {
            for stored in [false, true] {
                let dir = tempDir("whotoask-shots")
                defer { try? FileManager.default.removeItem(at: dir) }
                let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
                let secrets = MemorySecrets()
                if stored {
                    for name in SourceCard.entered { secrets.values[name] = teamsIDs[name] ?? "value" }
                    for name in SettingsModel.addressNames { secrets.values[name] = "https://acme.atlassian.net" }
                }
                let model = SettingsModel(
                    dir: dir, open: { try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(secrets)) },
                    secrets: secrets, places: MemoryPlaces(), defaults: defaults)
                for card in SourceCard.all {
                    model.source = card.title
                    let name = "5-card-\(card.source.isEmpty ? "places" : card.source)-\(stored ? "stored" : "empty")"
                    let view = SettingsView(model: model, themes: ThemeStore(defaults: defaults), tab: .sources)
                    let size = NSSize(width: 640, height: 600)
                    try await shoot(name, view, size: size)
                    try await shoot("\(name)-dark", view, size: size, dark: true)
                    guard ["jira", "confluence"].contains(card.source) else { continue }
                    model.scopes.jiraServer = true
                    model.scopes.confluenceServer = true
                    try await shoot("\(name)-server", view, size: size)
                    model.scopes = Scopes()
                }
            }
        }

        // drawNoThreads draws the Index tab for a person whose Slack was read before thread replies.
        @Test func drawNoThreads() async throws {
            let dir = tempDir("whotoask-shots")
            defer { try? FileManager.default.removeItem(at: dir) }
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            let run = #"{"slack":{"public":{"flags":[],"ran_at":"2026-12-01T09:00:00Z"}}}"#
            try Data(run.utf8).write(to: dir.appendingPathComponent("refresh.json"))
            let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
            let model = try settings(dir, defaults)
            await model.loadStatus()
            #expect(model.sourceAges.first?.note == SourceAge.noThreads)
            let view = SettingsView(model: model, themes: ThemeStore(defaults: defaults), tab: .index)
            try await shoot("4-slack-no-threads", view, size: NSSize(width: 640, height: 600))
        }
    }
}
