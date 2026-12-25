import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

extension ViewTests {
    // WindowFollowTests check that the open window follows what changed under it: a record removed,
    // an index cleared, a run that ended, and a link that leads nowhere.
    @MainActor
    @Suite
    struct WindowFollowTests {
        // size is the window's content size.
        static let size = NSSize(width: 1100, height: 700)

        // sheet waits for a dialog to be up and returns the newest.
        func sheet() async throws -> NSWindow {
            #expect(await waitFor(5) { !ScreenFence.sheets.isEmpty }, "no sheet came up")
            await rest(0.2)
            return try #require(ScreenFence.sheets.last).window
        }

        // close takes bench down and clears the fence.
        func close(_ bench: WindowBench) {
            bench.close()
            ScreenFence.stopped = []
            ScreenFence.sheets = []
        }

        // Roster is an org chart CSV a test rewrites, picked for a new window over it.
        @MainActor
        final class Roster {
            // csv is the picked file.
            let csv = tempDir("whotoask-roster").appendingPathExtension("csv")
            // bench is the window over what was read from it.
            private(set) var bench: WindowBench!

            // init writes rows, reads them, and opens the window over them. owners is the text of a
            // CODEOWNERS file read beside them, nil for none.
            init(_ rows: String..., owners: String? = nil) async throws {
                ScreenFence.stopped = []
                ScreenFence.sheets = []
                try write(rows)
                let places = MemoryPlaces()
                places.urls = [.csv: csv]
                if let owners {
                    let file = csv.deletingPathExtension().appendingPathExtension("owners")
                    try owners.write(to: file, atomically: true, encoding: .utf8)
                    places.urls[.codeowners] = file
                }
                bench = try WindowBench(.fresh, size: WindowFollowTests.size, places: places)
                bench.hosted.window.claimsVisible = true
                // The window's first read ends before the index starts, so it never lists half of it.
                #expect(await waitFor { self.bench.record.read })
                await rest(0.2)
                await bench.settings.indexAll()
                try #require(bench.settings.lastRun?.failed.isEmpty == true, "\(bench.settings.lines)")
                #expect(await waitFor { self.bench.record.read && !self.bench.record.subjects.isEmpty })
            }

            // write puts rows in the file under the head.
            func write(_ rows: [String]) throws {
                try (["name,email,title,team,manager,topics"] + rows).joined(separator: "\n").appending("\n")
                    .write(to: csv, atomically: true, encoding: .utf8)
            }

            // reread writes rows and refreshes the index from them.
            func reread(_ rows: String...) async throws {
                try write(rows)
                await bench.settings.refresh()
                try #require(bench.settings.lastRun?.failed.isEmpty == true, "\(bench.settings.lines)")
            }

            // clean closes the window and removes the files.
            func clean() {
                bench.close()
                ScreenFence.stopped = []
                ScreenFence.sheets = []
                for kind in ["csv", "owners"] {
                    try? FileManager.default.removeItem(at: csv.deletingPathExtension().appendingPathExtension(kind))
                }
            }
        }

        // says reports whether any element of the page or the list pane holds text.
        func says(_ text: String, _ bench: WindowBench) -> Bool {
            (bench.page() + bench.list()).contains { $0.words.contains { $0.contains(text) } }
        }

        // Test 0: Copy as Text says it copies the page on Sources and data and the answer on Search.
        @Test func copyNamesWhatItCopies() async throws {
            let bench = try WindowBench(.older, size: Self.size)
            defer { close(bench) }
            for (section, what) in [(SidebarItem.search, "answer"), (.sources, "page")] {
                try await bench.go(section)
                let want = "Copy this \(what) as plain text (⇧⌘C)"
                #expect(await waitFor(5) { bench.tool("Copy as Text") != nil })
                let help = bench.tool("Copy as Text")?.object.value(forKey: "accessibilityHelp") as? String
                #expect(help == want)
            }
        }

        // Test 1: Remove Me pressed while a refresh runs says it waits, with its button off, and
        // removes the record once the refresh ends.
        @Test func removeMeSaysItWaits() async throws {
            ScreenFence.stopped = []
            ScreenFence.sheets = []
            let site = try OfflineTests.Site()
            defer { site.stop() }
            let secrets = MemorySecrets()
            try secrets.set(SecretName.jiraURL, "http://\(site.host)")
            try secrets.set(SecretName.jiraToken, "good")
            let bench = try WindowBench(.fresh, size: Self.size, secrets: secrets)
            defer { close(bench) }
            bench.hosted.window.claimsVisible = true
            bench.settings.scopes.jiraServer = true
            bench.settings.scopes.jiraProjects = "A"
            await bench.settings.indexAll()
            _ = try await #require(bench.settings.core).claimSelf("dana@example.invalid")
            try await bench.go(.myRecord)
            #expect(await waitFor { bench.heading == "Dana Roe" }, "\(bench.text())")

            let (before, name) = (site.asked, "Remove Me from This Index…")
            let waits = "Removing. This waits for the refresh to finish."
            site.held = true
            defer { site.held = false }
            let run = Task { await bench.settings.refresh() }
            #expect(await waitFor { site.asked > before })
            #expect(!bench.page().contains { $0.has(waits) })
            try bench.press(name)
            let ask = try await sheet()
            let sure = try #require(Element.all(in: ask).first { $0.role == "AXButton" && $0.has("Remove Me") })
            sure.press()
            #expect(await waitFor(5) { bench.page().contains { $0.has(waits) } }, "\(bench.text())")
            #expect(bench.page().first { $0.role == "AXButton" && $0.has(name) }?.enabled == false)
            site.held = false
            await run.value
            #expect(await waitFor { bench.heading == "My record" }, "\(bench.text())")
            #expect(!bench.page().contains { $0.has(waits) })
        }
    }
}
