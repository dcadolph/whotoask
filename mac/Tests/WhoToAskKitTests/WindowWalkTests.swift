import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

extension ViewTests {
    // WindowWalkTests take a new person's first steps through the real main window, off the screen,
    // with key presses and each button's press action, reading what it shows as VoiceOver would.
    @MainActor
    @Suite
    struct WindowWalkTests {
        // sizes are the window's default size and its smallest.
        nonisolated static let sizes = [NSSize(width: 1100, height: 720), NSSize(width: 920, height: 666)]

        // Test 0: The walk on a new install that loads the sample company.
        @Test(arguments: sizes) func sampleCompany(size: NSSize) async throws {
            try await walk(.fresh, size)
        }

        // Test 1: The walk on the index 5.2.1 saved.
        @Test(arguments: sizes) func olderIndex(size: NSSize) async throws {
            try await walk(.older, size)
        }

        // Test 2: The walk on that index sealed.
        @Test(arguments: sizes) func sealedIndex(size: NSSize) async throws {
            try await walk(.sealed, size)
        }

        // walk takes every step of the design's walk on index at size.
        func walk(_ index: WalkIndex, _ size: NSSize) async throws {
            ScreenFence.stopped = []
            let bench = try WindowBench(index, size: size)
            defer { bench.close() }
            #expect(await waitFor(10) { bench.title == "Home" && bench.settings.status != nil })
            if index == .fresh {
                try await firstRun(bench)
                try await example(bench)
            } else {
                await settled(bench, .home)
                try await drawBoth(bench, "\(index)-home")
                try await bench.go(.search)
                #expect(await waitFor(15) { bench.field == "" }, "the caret is not in the question field")
            }
            try await typeAndOpen(bench, index.question)
            try await noMatch(bench)
            try await everySection(bench)
            try await filter(bench)
            try await historyHolds(bench, [index.question])
            try await reopen(bench, index.question)
            if index == .fresh { try await clear(bench) }
            #expect(bench.folders == 0)
            #expect(bench.opened.urls.isEmpty, "\(bench.opened.urls)")
            #expect(ScreenFence.stopped.isEmpty, "\(ScreenFence.stopped)")
            bench.hosted.expectUntouched()
        }

        // firstRun is step 1: Home knows nothing, and loading the sample company changes it by itself.
        func firstRun(_ bench: WindowBench) async throws {
            #expect(await waitFor(20) { bench.text().contains(HomeFirstRun.sentence) })
            try await drawBoth(bench, "first-run")
            try bench.press("Load Sample Company")
            let loaded = await waitFor(30) { bench.settings.status?.people == 220 && bench.settings.busy == nil }
            try #require(loaded, "\(bench.settings.lines)")
            #expect(await waitFor(20) { SampleAsks.questions.allSatisfy { exampleButton(bench, $0) != nil } })
            #expect(!bench.text().contains(HomeFirstRun.sentence))
            // The example is pressed at once, while the window may still be reading its other lists.
            if shotsDir != nil { try await drawBoth(bench, "sample-home") }
        }

        // exampleButton is the button that asks question, nil when the page shows none.
        func exampleButton(_ bench: WindowBench, _ question: String) -> Element? {
            bench.page().first { $0.role == "AXButton" && $0.has(SampleAsks.spoken(question)) }
        }

        // example is step 2: the first example opens Search on its answer, asked once, with the caret in
        // the field.
        func example(_ bench: WindowBench) async throws {
            let question = SampleAsks.questions[0]
            #expect(bench.hosted.click(try #require(exampleButton(bench, question))))
            #expect(await waitFor(20) { bench.title == "Search" && !bench.people().isEmpty })
            #expect(bench.search.answered == question)
            #expect(await waitFor(15) { bench.field == question }, "the field holds \(bench.field ?? "no caret")")
            await rest(2)
            #expect(bench.gate.asked == [question])
        }

        // typeAndOpen is steps 3 to 5: typing lands one answer, Down and Return open the second
        // person, and Back and Forward go between the answer and the person.
        func typeAndOpen(_ bench: WindowBench, _ question: String) async throws {
            let before = bench.gate.asked.count
            try await bench.write(question)
            #expect(await waitFor(20) { bench.search.answered == question })
            await rest(0.6)
            #expect(Array(bench.gate.asked.dropFirst(before)) == [question])
            let people = bench.search.people
            try #require(people.count > 1, "\(question) names \(people.map(\.name))")
            #expect(bench.people().map(\.selected) == people.indices.map { $0 == 0 })
            try await drawBoth(bench, "\(question.prefix(5))-search")

            bench.hosted.press(.down)
            #expect(await waitFor(15) { bench.people().map(\.selected) == people.indices.map { $0 == 1 } })
            bench.hosted.press(.enter)
            #expect(await waitFor(20) { bench.title == "People" && heading(bench) == people[1].name },
                    "\(bench.title) shows \(heading(bench) ?? "no one"), not \(people[1].name)")
            try await drawBoth(bench, "\(question.prefix(5))-person")

            try bench.press("Back")
            #expect(await waitFor(20) { bench.title == "Search" && bench.people().count == people.count })
            #expect(await waitFor(15) { bench.field == question })
            #expect(bench.people().map(\.selected) == people.indices.map { $0 == 1 })
            #expect(bench.gate.asked.count == before + 1)
            try bench.press("Forward")
            #expect(await waitFor(20) { bench.title == "People" && heading(bench) == people[1].name })
        }

        // heading is the page's title, the topmost thing on it.
        func heading(_ bench: WindowBench) -> String? {
            bench.page().max { $0.frame.maxY < $1.frame.maxY }?.words.first
        }

        // noMatch is step 6: a question no one matches says so, and Return opens nobody.
        func noMatch(_ bench: WindowBench) async throws {
            try await bench.go(.search)
            #expect(await waitFor(15) { bench.field != nil })
            try await bench.write("zzqx")
            #expect(await waitFor(20) { bench.text().contains("No one matches \"zzqx\" yet.") })
            bench.hosted.press(.enter)
            await rest(0.6)
            #expect(bench.title == "Search")
            #expect(bench.people().isEmpty)
        }

        // everySection is step 7: every section settles on something to read, with no failed read.
        func everySection(_ bench: WindowBench) async throws {
            for section in SidebarItem.shown {
                if bench.title != section.title { try await bench.go(section) }
                await settled(bench, section)
            }
        }

        // settled checks that section's page stops loading, stays that way for a moment, fits the
        // window, and shows content and no failure.
        func settled(_ bench: WindowBench, _ section: SidebarItem) async {
            var since = Date.distantFuture
            let done = await waitFor(15) {
                let page = bench.page()
                let still = !page.isEmpty && !page.contains { $0.has("Loading") }
                since = still ? min(since, Date()) : .distantFuture
                return Date().timeIntervalSince(since) > 0.4
            }
            let text = bench.text()
            #expect(done, "\(section.title) never settled: \(text)")
            for raw in ["Reading the index failed", "Reading failed", "core:", "engine:", "Optional(", "NSError"] {
                #expect(!text.contains(raw), "\(section.title) shows \(raw): \(text)")
            }
            let spilled = bench.spilled()
            #expect(spilled.isEmpty, "\(section.title) runs past the window: \(spilled)")
            if walkWords { print("== \(section.title)\n\(text)") }
        }

        // filter is step 8: the page follows the filter's first match, and Escape brings the list back.
        func filter(_ bench: WindowBench) async throws {
            try await bench.go(.people)
            await settled(bench, .people)
            let shown = heading(bench)
            let last = try #require(bench.settings.people.map(\.name)
                .sorted { $0.localizedCaseInsensitiveCompare($1) == .orderedAscending }.last { $0 != shown })
            let part = String(last.dropFirst(1).prefix(5)).lowercased()
            let matches = bench.settings.people.filter { person in
                part.split(separator: " ").allSatisfy { word in
                    [person.name, person.title, person.team].contains { $0.localizedCaseInsensitiveContains(word) }
                }
            }.map(\.name).sorted { $0.localizedCaseInsensitiveCompare($1) == .orderedAscending }
            let before = bench.list().filter { $0.role == "AXButton" }.count
            try bench.focusFilter()
            try await bench.write(part)
            let first = matches.contains(shown ?? "") ? shown : matches.first
            #expect(await waitFor(20) { heading(bench) == first }, "\(heading(bench) ?? "no one") for \(part)")
            #expect(bench.list().filter { $0.role == "AXButton" }.count == min(matches.count, before))
            bench.hosted.press(.escape)
            #expect(await waitFor(15) { bench.list().filter { $0.role == "AXButton" }.count >= before })
            #expect(bench.field == "")
        }

        // historyHolds is step 9: History lists questions, newest first and once each, and nothing else.
        func historyHolds(_ bench: WindowBench, _ questions: [String]) async throws {
            try await bench.go(.history)
            #expect(await waitFor(20) { bench.history.read && bench.history.entries.map(\.question) == questions },
                    "\(bench.history.entries.map(\.question))")
            for question in questions { #expect(bench.text().contains(question)) }
            #expect(!bench.text().contains("zzqx"))
        }

        // reopen is step 10: a new window over the same data opens on the last section and answers.
        func reopen(_ bench: WindowBench, _ question: String) async throws {
            #expect(bench.presence == [true])
            bench.shut()
            #expect(await waitFor(15) { bench.presence == [true, false] })
            bench.open()
            #expect(await waitFor(20) { bench.title == "History" })
            #expect(await waitFor(15) { bench.presence == [true, false, true] })
            await settled(bench, .history)
            try await bench.go(.search)
            #expect(await waitFor(15) { bench.field != nil })
            try await bench.write(question)
            #expect(await waitFor(20) { bench.search.answered == question && bench.people().count > 1 })
        }

        // clear is step 11: Clear Index goes back to the first run, and no section keeps an old person.
        func clear(_ bench: WindowBench) async throws {
            let names = bench.settings.people.map(\.name)
            try #require(names.count == 220)
            await bench.settings.clearIndex()
            for section in SidebarItem.shown {
                if bench.title != section.title { try await bench.go(section) }
                await settled(bench, section)
                let text = (bench.page() + bench.list()).map { $0.words.joined(separator: " ") }.joined(separator: "\n")
                let left = names.filter(text.contains)
                #expect(left.isEmpty, "\(section.title) still shows \(left.prefix(3))")
                if section == .home { #expect(text.contains(HomeFirstRun.sentence)) }
            }
        }

        // drawBoth draws the window in light and in dark when a pictures folder is named.
        func drawBoth(_ bench: WindowBench, _ name: String) async throws {
            for dark in [false, true] { try await bench.draw(name, dark: dark) }
        }
    }
}

// walkWords prints what each section says when WHOTOASK_WALK_WORDS is set.
let walkWords = ProcessInfo.processInfo.environment["WHOTOASK_WALK_WORDS"] != nil
