import AppKit
import Foundation
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// AnswerTextTests check the plain text Copy as Text puts on the pasteboard from the Search page.
@MainActor
struct AnswerTextTests {
    // person is one person row with a title, a team, and two reasons.
    static func person(_ name: String, closed: Bool = false) -> AskPerson {
        AskPerson(id: name.lowercased(), name: name, email: nil, title: "Engineer", team: "Payments",
                  topics: nil, reasons: ["Wrote the refunds code", "Reviewed the ledger"], score: 3,
                  strength: 0.42, deactivated: closed ? true : nil)
    }

    // Test 0: Every table becomes a block under the page's heading, in the page's order, with
    // the closed accounts last and no score or strength anywhere.
    @Test func blocksInPageOrder() throws {
        let channel = AskChannel(name: "payments", url: "https://acme.slack.com/archives/C1",
                                 topic: "Refunds and payouts", members: nil, reasons: nil, score: 2,
                                 strength: 0.5)
        let team = AskTeam(id: "codeowners:acme/pay", name: "@acme/pay", team: "Payments",
                           topics: nil, reasons: nil, score: 1, strength: nil)
        let text = try #require(SearchModel.text(
            question: " refunds ", people: [Self.person("Ann Lee"), Self.person("Bo Park", closed: true)],
            channels: [channel], teams: [team], closest: []))
        #expect(text == """
            Who to ask: refunds

            People, best match first
            Ann Lee, Engineer, Payments
              Wrote the refunds code · Reviewed the ledger

            Account closed
            Bo Park, Deactivated, Engineer, Payments
              Wrote the refunds code · Reviewed the ledger

            Ask in
            #payments (Slack): Refunds and payouts
              https://acme.slack.com/archives/C1

            Teams of record
            @acme/pay, Payments

            """)
        #expect(!text.contains("%"))
        #expect(!text.contains("0.42"))
    }

    // Test 1: The closest names show title and team, the same as the page.
    @Test func closestByName() throws {
        let near = SearchResult(id: "dw", name: "Dwight Bream", kind: "name", email: nil,
                                title: "Site Reliability Engineer", team: nil, topics: nil,
                                matched: nil, score: 1)
        let text = try #require(SearchModel.text(question: "dwight", people: [], channels: [], teams: [],
                                                 closest: [near]))
        #expect(text == "Who to ask: dwight\n\nClosest by name\nDwight Bream, Site Reliability Engineer\n")
    }

    // Test 2: With nothing shown there is nothing to copy, so the item is disabled.
    @Test func emptyIsNil() {
        #expect(SearchModel.text(question: "x", people: [], channels: [], teams: [], closest: []) == nil)
    }

    // Test 3: On the demo index the answer copies the question it answers, not newer typing,
    // and leads its people with the page's first person.
    @Test func demoAnswer() async throws {
        let dir = try demoDir()
        defer { try? FileManager.default.removeItem(at: dir) }
        let model = SearchModel(core: try Core.open(dir: dir, key: "", secrets: KeychainSecrets()),
                                delay: .seconds(60), opener: { _ in true })
        #expect(model.answerText == nil)
        await model.ask("terraform")
        model.query = "terraform and more"
        let text = try #require(model.answerText)
        #expect(text.hasPrefix("Who to ask: terraform\n\nPeople, best match first\nCarol Lee"))
        #expect(!text.contains("%"))
    }

    // Test 4: Copy replaces what the pasteboard held with the text alone.
    @Test func copyReplacesPasteboard() {
        let board = NSPasteboard(name: NSPasteboard.Name("whotoask-test-\(UUID().uuidString)"))
        defer { board.releaseGlobally() }
        board.clearContents()
        board.setString("old", forType: .string)
        WindowToolbar.copy("new answer\n", to: board)
        #expect(board.string(forType: .string) == "new answer\n")
        #expect(board.pasteboardItems?.count == 1)
    }
}
