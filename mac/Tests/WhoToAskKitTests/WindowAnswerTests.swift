import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

extension ViewTests {
    // WindowAnswerTests check, in the real main window off the screen, that what the window shows
    // follows what the person did last: a late Return, a slow read, and a row out of sight.
    @MainActor
    @Suite
    struct WindowAnswerTests {
        // size is the window's default size.
        static let size = NSSize(width: 1100, height: 720)

        // Test 0: Leaving Search while Return's answer is on its way drops the Return, so the
        // window stays on the section opened since, and coming back still shows the answer.
        @Test func leavingSearchDropsTheReturn() async throws {
            let bench = try WindowBench(.older, size: Self.size)
            defer { bench.close() }
            let question = WalkIndex.older.question
            try await bench.go(.search)
            #expect(await waitFor { bench.field == "" })
            bench.gate.held = [question]
            try await bench.write(question)
            bench.hosted.press(.enter)
            #expect(await waitFor { bench.gate.count(question) == 1 })
            try await bench.go(.sources)
            bench.gate.held = []
            #expect(await waitFor { bench.search.answered == question })
            await rest(0.5)
            #expect(bench.title == "Sources and data")
            try await bench.go(.search)
            #expect(await waitFor { bench.people().count == bench.search.people.count })
            #expect(bench.gate.count(question) == 1)
        }

        // Test 1: A person opened from the owl is brought to the middle of the list, one already in
        // view leaves the list alone, and Back does the same. A filter that hides them is cleared
        // and the caret stays in it.
        @Test func listFollowsThePersonOpened() async throws {
            let bench = try WindowBench(.fresh, size: Self.size)
            defer { bench.close() }
            try await bench.loadSample()
            let people = bench.names
            let (far, near, last) = (people[110], people[112], people[219])
            bench.ask(.person(far.id))
            #expect(await waitFor { bench.heading == far.name && bench.inView(far.name) != nil })
            await rest(0.3)
            #expect(try #require(bench.inView(far.name)) < 30)

            let before = try #require(bench.row(far.name)?.frame)
            bench.ask(.person(near.id))
            #expect(await waitFor { bench.heading == near.name })
            await rest(0.3)
            #expect(bench.row(far.name)?.frame == before)

            bench.ask(.person(last.id))
            #expect(await waitFor { bench.heading == last.name && bench.inView(last.name) != nil })
            #expect(bench.row(far.name) == nil)
            try bench.press("Back")
            #expect(await waitFor { bench.heading == near.name && bench.inView(near.name) != nil })

            try bench.focusFilter()
            try await bench.write("zz")
            #expect(await waitFor { bench.row(near.name) == nil })
            bench.ask(.person(far.id))
            #expect(await waitFor { bench.heading == far.name && bench.inView(far.name) != nil })
            #expect(bench.field == "")

            // A pane that opens on a row already chosen shows it.
            try await bench.go(.history)
            try await bench.go(.people)
            #expect(await waitFor { bench.inView(far.name) != nil })
        }

        // Test 2: A click and the arrow keys leave the list where it stands while the row is in view.
        @Test func clicksAndArrowsLeaveTheList() async throws {
            let bench = try WindowBench(.fresh, size: Self.size)
            defer { bench.close() }
            try await bench.loadSample()
            let people = bench.names
            bench.ask(.person(people[110].id))
            #expect(await waitFor { bench.inView(people[110].name) != nil })
            await rest(0.3)
            let before = try #require(bench.row(people[110].name)?.frame)
            #expect(try #require(bench.row(people[118].name)).press())
            #expect(await waitFor { bench.heading == people[118].name })
            await rest(0.2)
            #expect(bench.row(people[110].name)?.frame == before)
            try bench.focusFilter()
            bench.hosted.press(.down)
            await rest(0.1)
            bench.hosted.press(.down)
            #expect(await waitFor { bench.heading == people[119].name })
            #expect(bench.row(people[110].name)?.frame == before)
        }

        // Test 3: Subjects, Channels, Teams, and Pages bring the row opened into view too.
        @Test func everyListFollows() async throws {
            let bench = try WindowBench(.fresh, size: NSSize(width: 920, height: 666))
            defer { bench.close() }
            try await bench.loadSample()
            let subject = try #require(bench.record.subjects.last)
            let channel = try #require(bench.record.channels.last)
            bench.ask(.subject(subject.name))
            #expect(await waitFor { bench.title == "Subjects" && bench.inView(subject.name) != nil })
            bench.ask(.channel(channel.id))
            #expect(await waitFor { bench.title == "Channels" && bench.inView(ChatApp.label(channel.name)) != nil })
            for i in 10..<50 { _ = await bench.saved.createPage(name: "Page \(i)", note: "") }
            let pages = PagesList.sorted(try #require(bench.saved.saved).pages)
            let page = try #require(pages.last)
            bench.ask(.page(page.id))
            #expect(await waitFor { bench.title == "Pages" && bench.inView(page.name) != nil })
            // The person's page links to their team.
            let team = try #require(bench.record.teams.last { !$0.group })
            let member = try #require(bench.names.first { $0.team == team.name })
            bench.ask(.person(member.id))
            #expect(await waitFor { bench.page().contains { $0.role == "AXButton" && $0.has(team.name) } })
            #expect(try #require(bench.page().first { $0.role == "AXButton" && $0.has(team.name) }).press())
            #expect(await waitFor { bench.title == "Teams" && bench.inView(team.name) != nil })
        }

        // Test 4: A person asked for before the people are read is the one shown, and in view, once
        // they are.
        @Test func waitsForTheRows() async throws {
            let bench = try WindowBench(.fresh, size: Self.size)
            defer { bench.close() }
            try await bench.loadSample()
            let person = bench.names[150]
            bench.shut()
            bench.open()
            #expect(bench.page().allSatisfy { !$0.has(person.name) })
            bench.ask(.person(person.id))
            #expect(await waitFor { bench.heading == person.name && bench.inView(person.name) != nil })
        }

        // Test 5: A person slow to read never leaves the one before under the new selection: the page
        // loads, then shows them. A read that fails says so, and the next person clears it.
        @Test func slowPersonShowsLoading() async throws {
            let bench = try WindowBench(.older, size: Self.size)
            defer { bench.close() }
            try await bench.go(.people)
            #expect(await waitFor { bench.person.risk != nil && bench.heading == bench.person.detail?.name })
            let first = try #require(bench.person.detail)
            let others = bench.names.filter { $0.id != first.id }
            let (slow, broken) = (others[0], others[1])
            // The page before opens nothing once someone else is selected.
            let link = try #require(bench.page().first { $0.role == "AXButton" })
            bench.reads.held = [slow.id]
            #expect(try #require(bench.row(slow.name)).press())
            link.press()
            await rest(0.1)
            #expect(bench.title == "People" && bench.opened.urls.isEmpty, "\(link.words) opened")
            #expect(await waitFor(5) { bench.page().contains { $0.has("Loading") } })
            #expect(!bench.text().contains(first.name))
            bench.reads.held = []
            #expect(await waitFor { bench.heading == slow.name })

            bench.reads.failing = [broken.id]
            #expect(try #require(bench.row(broken.name)).press())
            #expect(await waitFor { bench.text().contains("The test refused the read.") })
            #expect(!bench.text().contains(slow.name))
            #expect(try #require(bench.row(first.name)).press())
            #expect(await waitFor { bench.heading == first.name })
        }

        // Test 6: The same person read again keeps the page as it is, down to what rests on them.
        @Test func samePersonStays() async throws {
            let bench = try WindowBench(.older, size: Self.size)
            defer { bench.close() }
            try await bench.go(.people)
            #expect(await waitFor { bench.person.risk != nil && bench.heading == bench.person.detail?.name })
            #expect(await waitFor { !bench.text().contains("Reading the record…") })
            let id = try #require(bench.person.detail?.id)
            let before = bench.text()
            bench.reads.held = [id]
            let again = Task { await bench.person.select(id) }
            await rest(0.6)
            #expect(bench.text() == before)
            var blank = false
            let watch = bench.person.$risk.dropFirst().sink { if $0 == nil { blank = true } }
            bench.reads.held = []
            await again.value
            watch.cancel()
            #expect(!blank)
            #expect(await waitFor { bench.text() == before })
        }

        // Test 7: A subject on its way shows loading with Pin, Add to Page, and Mark Out of Date off,
        // and a team on its way shows loading.
        @Test func slowSubjectAndTeam() async throws {
            let bench = try WindowBench(.fresh, size: Self.size)
            defer { bench.close() }
            try await bench.loadSample()
            // Add to Page is a menu, so its button stands apart from the others in the toolbar.
            let tools = [PinItem.name, AddToPageItem.name, MarkItem.name]
            try await bench.go(.subjects)
            let (one, two) = (bench.record.subjects[0], bench.record.subjects[1])
            #expect(await waitFor { bench.heading == one.name })
            #expect(await waitFor { tools.allSatisfy { bench.tool($0)?.enabled == true } })
            bench.reads.held = [two.name]
            #expect(try #require(bench.row(two.name)).press())
            await rest(0.05)
            for tool in tools { #expect(bench.tool(tool)?.enabled == false, "\(tool) is on") }
            #expect(await waitFor(5) { bench.page().contains { $0.has("Loading") } })
            #expect(bench.heading != one.name)
            bench.reads.held = []
            #expect(await waitFor { bench.heading == two.name })
            #expect(await waitFor { tools.allSatisfy { bench.tool($0)?.enabled == true } })

            try await bench.go(.teams)
            let next = bench.record.teams[1]
            #expect(await waitFor { bench.heading == bench.record.teams[0].name })
            bench.reads.held = [next.id]
            #expect(try #require(bench.row(next.name)).press())
            #expect(await waitFor(5) { bench.page().contains { $0.has("Loading") } })
            bench.reads.held = []
            #expect(await waitFor { bench.heading == next.name })
        }

        // Test 8: The page before is held as it was drawn, not dimmed.
        @Test func heldPageLooksTheSame() async throws {
            func picture(late: Bool) async throws -> Data? {
                let page = HeldPage(late: late, shown: "one", hold: .seconds(60)) {
                    TextLink(text: "Message") {}.frame(width: 200, height: 60)
                }
                let hosted = host(page, size: NSSize(width: 200, height: 60))
                defer { hosted.window.close() }
                await rest(0.3)
                return try hosted.render().tiffRepresentation
            }
            let still = try await picture(late: false)
            #expect(try await picture(late: true) == still, "the held page is drawn differently")
        }

        // Test 9: An email stays on one line at the largest size that fits, and wraps at 13 points
        // when none does.
        @Test func emailFits() async throws {
            let email = "bartholomew.featherstonehaugh@subsidiary.example.com"
            func width(_ size: CGFloat) -> CGFloat {
                ceil((email as NSString).size(withAttributes: [.font: NSFont.systemFont(ofSize: size)]).width)
            }
            func height(_ width: CGFloat) async -> CGFloat {
                let hosted = host(EmailLine(email: email).frame(width: width), size: NSSize(width: width, height: 80))
                defer { hosted.window.close() }
                await rest(0.1)
                return hosted.view.fittingSize.height
            }
            func line(_ size: CGFloat) async -> CGFloat {
                let hosted = host(Text(email).font(.system(size: size)), size: NSSize(width: 600, height: 80))
                defer { hosted.window.close() }
                return hosted.view.fittingSize.height
            }
            for size in EmailLine.sizes { #expect(await height(width(size) + 2) == line(size), "\(size)") }
            #expect(await height(width(11) - 12) == line(13) * 2)
        }

        // Test 10: My record and Areas say what each will show once a source is indexed.
        @Test func emptySentences() async throws {
            let bench = try WindowBench(.fresh, size: Self.size)
            defer { bench.close() }
            for (section, sentence) in [
                (SidebarItem.myRecord, "Nothing is indexed yet. Index a source and your record can show here."),
                (.areas, "No subjects yet. Index a source, then name some here to see who is on record for them."),
            ] {
                try await bench.go(section)
                #expect(await waitFor { bench.text().contains(sentence) }, "\(bench.text())")
                #expect(bench.text().contains("Open Sources and data"))
            }
        }
    }
}
