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
    }
}
