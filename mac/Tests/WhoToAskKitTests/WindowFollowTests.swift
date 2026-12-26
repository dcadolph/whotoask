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
            convenience init(_ rows: String..., owners: String? = nil) async throws {
                try await self.init(rows, owners: owners)
            }

            // init does the same for rows in a list.
            init(_ rows: [String], owners: String? = nil) async throws {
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

        // Test 2: Once Remove Me is done, no section, no page Back returns to, and no answer in the
        // window or the owl names the person.
        @Test func removedLeavesEveryPage() async throws {
            let roster = try await Roster("Ann Lee,ann@x.com,Engineer,Billing,,ledger",
                                          "Bea Poe,bea@x.com,Engineer,Billing,ann@x.com,ledger")
            defer { roster.clean() }
            let bench = try #require(roster.bench)
            _ = try await #require(bench.settings.core).claimSelf("ann@x.com")
            await bench.owl.askSaved("ledger")
            await bench.owl.select("ann@x.com")
            #expect(bench.owl.detail?.name == "Ann Lee")
            bench.ask(.search("ledger"))
            #expect(await waitFor { bench.search.people.contains { $0.name == "Ann Lee" } })
            bench.ask(.person("ann@x.com"))
            #expect(await waitFor { bench.heading == "Ann Lee" })
            for section in [SidebarItem.subjects, .teams] {
                try await bench.go(section)
                #expect(await waitFor { says("Ann Lee", bench) }, "\(section)")
            }
            try await bench.go(.myRecord)
            #expect(await waitFor { bench.heading == "Ann Lee" })
            try bench.press("Remove Me from This Index…")
            let ask = try await sheet()
            try #require(Element.all(in: ask).first { $0.role == "AXButton" && $0.has("Remove Me") }).press()
            #expect(await waitFor { bench.heading == "My record" }, "\(bench.text())")
            #expect(await waitFor(5) { !bench.settings.people.contains { $0.name == "Ann Lee" } })
            #expect(await waitFor(5) { !bench.search.people.contains { $0.name == "Ann Lee" } })
            #expect(await waitFor(5) { bench.owl.detail == nil })
            #expect(await waitFor(5) { !bench.owl.people.contains { $0.name == "Ann Lee" } })
            var backs = 0
            while bench.tool("Back")?.enabled == true, backs < 20 {
                try bench.press("Back")
                await rest(0.3)
                #expect(!says("Ann Lee", bench) && !says("ann@x.com", bench), "Back to \(bench.title)")
                backs += 1
            }
            #expect(backs > 0)
            for section in SidebarItem.shown {
                try await bench.go(section)
                await rest(0.3)
                #expect(!says("Ann Lee", bench) && !says("ann@x.com", bench), "\(section): \(bench.text())")
            }
        }

        // Test 3: A name declared for a team that Subjects does not hold is plain text on the team's
        // page, and one it does hold is a link to itself.
        @Test func undeclaredNameIsText() async throws {
            let roster = try await Roster("Ann Lee,ann@x.com,Engineer,Billing,,ledger",
                                          owners: "*.sql @acme/dba\n/ledger/ @acme/dba\n")
            defer { roster.clean() }
            let bench = try #require(roster.bench)
            try await bench.go(.teams)
            let group = try #require(bench.record.teams.first { $0.group })
            #expect(try #require(bench.row(group.name)).press())
            #expect(await waitFor { bench.heading == group.name && bench.record.team?.name == group.name })
            let declared = try #require(bench.record.team).declared.map(\.subject)
            let held = Set(bench.record.subjects.map(\.name))
            #expect(declared.contains("sql") && !held.contains("sql"), "\(declared) \(held)")
            #expect(says("sql", bench))
            #expect(!bench.page().contains { $0.role == "AXButton" && $0.has("sql") })
            #expect(declared.contains("ledger") && held.contains("ledger"), "\(declared) \(held)")
            let link = try #require(bench.page().first { $0.role == "AXButton" && $0.has("ledger") })
            #expect(link.press())
            #expect(await waitFor { bench.title == "Subjects" && bench.heading == "ledger" })
        }

        // Test 4: My record left open follows a refresh that changed the manager and not the number of
        // people.
        @Test func myRecordFollowsARefresh() async throws {
            let roster = try await Roster("Ann Lee,ann@x.com,Engineer,Billing,bea@x.com,ledger",
                                          "Bea Poe,bea@x.com,Lead,Billing,,ledger", "Cal Roe,cal@x.com,Lead,Billing,,ledger")
            defer { roster.clean() }
            let bench = try #require(roster.bench)
            _ = try await #require(bench.settings.core).claimSelf("ann@x.com")
            try await bench.go(.myRecord)
            #expect(await waitFor { says("Bea Poe", bench) }, "\(bench.text())")
            try await roster.reread("Ann Lee,ann@x.com,Engineer,Billing,cal@x.com,ledger",
                                    "Bea Poe,bea@x.com,Lead,Billing,,ledger", "Cal Roe,cal@x.com,Lead,Billing,,ledger")
            #expect(await waitFor(5) { says("Cal Roe", bench) && !says("Bea Poe", bench) }, "\(bench.text())")
        }

        // Test 11: A window that opens on My record shows the record, however its first reads fall.
        @Test func opensOnMyRecord() async throws {
            let roster = try await Roster("Ann Lee,ann@x.com,Engineer,Billing,,ledger")
            defer { roster.clean() }
            let bench = try #require(roster.bench)
            _ = try await #require(bench.settings.core).claimSelf("ann@x.com")
            try await bench.go(.myRecord)
            #expect(await waitFor { bench.heading == "Ann Lee" })
            for _ in 0..<3 {
                bench.shut()
                bench.open()
                #expect(await waitFor(5) { bench.title == "My record" && bench.heading == "Ann Lee" }, "\(bench.text())")
                await rest(0.3)
                #expect(bench.heading == "Ann Lee", "\(bench.text())")
            }
        }

        // Test 5: A page left open follows a refresh that dropped its subject and one that brought it
        // back.
        @Test func openPageFollowsARefresh() async throws {
            let roster = try await Roster("Ann Lee,ann@x.com,Engineer,Billing,,ledger",
                                          "Bea Poe,bea@x.com,Engineer,Billing,,kafka")
            defer { roster.clean() }
            let bench = try #require(roster.bench)
            let page = try #require(await bench.saved.createPage(name: "Money", note: ""))
            #expect(await bench.saved.toggleOnPage(page.id, kind: .subject, key: "ledger"))
            try await bench.go(.pages)
            #expect(await waitFor { bench.heading == "Money" && says("ledger", bench) }, "\(bench.text())")
            #expect(!says("Not in the index now.", bench))
            try await roster.reread("Bea Poe,bea@x.com,Engineer,Billing,,kafka")
            #expect(await waitFor(5) { says("Not in the index now.", bench) }, "\(bench.text())")
            try await roster.reread("Ann Lee,ann@x.com,Engineer,Billing,,ledger",
                                    "Bea Poe,bea@x.com,Engineer,Billing,,kafka")
            #expect(await waitFor(5) { !says("Not in the index now.", bench) }, "\(bench.text())")
        }

        // Test 6: After Clear Index, Pages opened without a visit to Home says there are none, and
        // History left open says it has no questions.
        @Test func clearedListsSaySo() async throws {
            let roster = try await Roster("Ann Lee,ann@x.com,Engineer,Billing,,ledger")
            defer { roster.clean() }
            let bench = try #require(roster.bench)
            try await bench.go(.subjects)
            await bench.settings.clearIndex()
            await rest(0.3)
            try await bench.go(.pages)
            #expect(await waitFor(5) { says(PagesList.noPages, bench) }, "\(bench.text())")

            try await bench.go(.history)
            #expect(await waitFor(5) { says(HistoryPage.empty, bench) }, "\(bench.text())")
            await bench.settings.clearIndex()
            await rest(0.3)
            #expect(await waitFor(5) { says(HistoryPage.empty, bench) }, "\(bench.text())")
        }

        // Test 7: A link to a subject this Mac does not hold is asked as a question and leaves Subjects
        // on the row it had.
        @Test func unknownSubjectIsAsked() async throws {
            let roster = try await Roster("Ann Lee,ann@x.com,Engineer,Billing,,ledger",
                                          "Bea Poe,bea@x.com,Engineer,Billing,,kafka")
            defer { roster.clean() }
            let bench = try #require(roster.bench)
            try await bench.go(.subjects)
            let first = try #require(bench.record.subjects.first).name
            #expect(await waitFor { bench.heading == first })
            bench.ask(.subject("nope"))
            #expect(await waitFor { bench.title == "Search" && bench.search.answered == "nope" })
            try await bench.go(.subjects)
            await rest(0.3)
            #expect(bench.heading == first && !says("Unknown subject", bench), "\(bench.text())")

            // One it does hold opens, however it is typed.
            let last = try #require(bench.record.subjects.last).name
            bench.ask(.subject(last.uppercased()))
            #expect(await waitFor { bench.title == "Subjects" && bench.heading == last }, "\(bench.text())")
        }

        // Test 8: Clicking the section already open leaves Back and Forward as they were.
        @Test func openSectionAgainKeepsBack() async throws {
            let roster = try await Roster("Ann Lee,ann@x.com,Engineer,Billing,,ledger",
                                          "Bea Poe,bea@x.com,Engineer,Billing,,ledger")
            defer { roster.clean() }
            let bench = try #require(roster.bench)
            try await bench.go(.home)
            try await bench.go(.people)
            #expect(try #require(bench.row("Bea Poe")).press())
            #expect(await waitFor { bench.heading == "Bea Poe" })
            try await bench.go(.people)
            try bench.press("Back")
            #expect(await waitFor(3) { bench.title == "Home" }, "Back stayed on \(bench.title)")
            #expect(bench.tool("Forward")?.enabled == true)
            try await bench.go(.home)
            await rest(0.2)
            #expect(bench.tool("Forward")?.enabled == true)
        }

        // Test 9: A message link and a channel link that will not open say so under the link, and the
        // words go with the next link that opens and with the page.
        @Test func deadLinkSaysSo() async throws {
            ScreenFence.stopped = []
            ScreenFence.sheets = []
            let bench = try WindowBench(.fresh, size: Self.size)
            defer { close(bench) }
            bench.hosted.window.claimsVisible = true
            try await bench.loadSample()
            let core = try #require(bench.settings.core)
            var who: PersonDetail?
            for one in bench.names where who == nil {
                let detail = try await core.person(one.id)
                if !detail.isDeactivated, !MessageLink.messages(detail.links ?? []).isEmpty { who = detail }
            }
            let person = try #require(who, "nobody in the sample has a message link")
            let other = try #require(bench.names.first { $0.id != person.id })
            let message = PersonPage.title(try #require(PersonPage.shown(person.links ?? []).first))
            let channel = try #require(bench.record.channels.first { SearchModel.openable($0.url) != nil })
            let open = SpokenText.link("Open in \(ChatApp.name(for: channel.url))", to: channel.name)
            for (target, name, title) in [(WindowRequest.Target.person(person.id), message, person.name),
                                          (.channel(channel.id), open, ChatApp.label(channel.name))] {
                bench.opened.result = false
                bench.ask(target)
                #expect(await waitFor { bench.heading == title }, "\(bench.text())")
                await rest(0.3)
                #expect(!says("Could not open", bench))
                try bench.press(name)
                #expect(await waitFor(3) { says("Could not open", bench) }, "\(bench.text())")
                bench.opened.result = true
                try bench.press(name)
                #expect(await waitFor(3) { !says("Could not open", bench) }, "\(bench.text())")
                bench.opened.result = false
                try bench.press(name)
                #expect(await waitFor(3) { says("Could not open", bench) }, "\(bench.text())")
                bench.ask(.person(other.id))
                #expect(await waitFor { bench.heading == other.name })
                #expect(!says("Could not open", bench))
                try bench.press("Back")
                #expect(await waitFor { bench.heading == title })
                #expect(!says("Could not open", bench))
            }
        }

        // Test 10: A person or subject picked while the page before is scrolled down opens at its top.
        @Test(arguments: [SidebarItem.people, .subjects])
        func pickedPageOpensAtTheTop(section: SidebarItem) async throws {
            let people = (10..<54).map { n in
                "Report \(n),r\(n)@x.com,Engineer,Billing,\(n % 2 == 0 ? "ann" : "bea")@x.com,ledger; kafka"
            }
            let roster = try await Roster(["Ann Lee,ann@x.com,Lead,Billing,,ledger", "Bea Poe,bea@x.com,Lead,Billing,,kafka"]
                + people)
            defer { roster.clean() }
            let bench = try #require(roster.bench)
            try await bench.go(section)
            let names = section == .people ? ["Ann Lee", "Bea Poe"] : ["kafka", "ledger"]
            // shown reads the model, since walking a page this long over and over is slow.
            let shown = { section == .people ? bench.person.detail?.name : bench.record.subject?.subject }
            #expect(try #require(bench.row(names[0])).press())
            #expect(await waitFor { shown() == names[0] })
            await rest(0.3)
            let page = try #require(pageScroll(bench))
            let top = page.contentView.bounds.minY
            page.contentView.scroll(to: NSPoint(x: 0, y: top + 200))
            page.reflectScrolledClipView(page.contentView)
            await rest(0.3)
            #expect(page.contentView.bounds.minY > top + 150)
            #expect(try #require(bench.row(names[1])).press())
            #expect(await waitFor { shown() == names[1] })
            await rest(0.5)
            #expect(try #require(pageScroll(bench)).contentView.bounds.minY <= top + 1)
        }

        // pageScroll is the page's own scroll view, the tallest beside the list pane whose content is
        // longer than it.
        func pageScroll(_ bench: WindowBench) -> NSScrollView? {
            views(bench.hosted.view, NSScrollView.self).filter {
                $0.convert($0.bounds, to: nil).minX >= WindowBench.listEdge - 1
                    && ($0.documentView?.frame.height ?? 0) > $0.frame.height + 200
            }.max { $0.frame.height < $1.frame.height }
        }
    }
}
