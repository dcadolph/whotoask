import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// ClosedMarkTests check the one wording for a closed account: the words lead a single row's role
// line in semibold, and a row under the group's label carries no mark.
@MainActor
struct ClosedMarkTests {
    // Test 0: A closed account's line leads with the words in their own semibold run.
    @Test func markLeadsInSemibold() {
        let text = ClosedMark.words("Account closed, SRE", closed: true, size: 12)
        #expect(String(text.characters) == "Account closed, SRE")
        let runs = text.runs.map { String(text[$0.range].characters) }
        #expect(runs == ["Account closed", ", SRE"])
        #expect(text.runs.first?.font == .system(size: 12, weight: .semibold))
    }

    // Test 1: An active person's line is one run in second text.
    @Test func activeIsOneRun() {
        let text = ClosedMark.words("SRE, Billing", closed: false, size: 12)
        #expect(text.runs.count == 1)
        #expect(text.runs.first?.font == .system(size: 12))
    }

    // Test 2: A row under the "Account closed" label shows the role with no mark.
    @Test func groupedRoleHasNoMark() {
        let person = AnswerTextTests.person("Bo Park", closed: true)
        #expect(person.role == "Account closed, Engineer, Payments")
        #expect(person.groupedRole == "Engineer, Payments")
    }
}
