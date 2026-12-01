import Testing

@testable import WhoToAskKit

// SpokenTextTests hold what VoiceOver reads for rows and links to section 12.1 of the design note.
struct SpokenTextTests {
    // Test 0: A person row reads the name, the role, then why, with commas.
    @Test func personRow() {
        #expect(SpokenText.person(name: "Grace Hopper", role: "Engineer, Payments", closed: false,
                              reasons: ["wrote billing-retries", "on call"])
            == "Grace Hopper, Engineer, Payments, On record because wrote billing-retries, on call")
    }

    // Test 1: A closed account is read right after the name, and empty parts are left out.
    @Test func closedAccount() {
        #expect(SpokenText.person(name: "Pam Vance", role: "Analyst", closed: true)
            == "Pam Vance, Account closed, Analyst")
        #expect(SpokenText.person(name: "Pam Vance", role: "", closed: true) == "Pam Vance, Account closed")
        #expect(SpokenText.person(name: "Pam Vance", role: "", closed: false) == "Pam Vance")
    }

    // Test 2: A link reads its words, then where it goes.
    @Test func outsideLink() {
        #expect(SpokenText.link("Open in Slack", to: "database-migrations") == "Open in Slack, database-migrations")
    }

    // Test 3: A hint is the tooltip without its shortcut, ending in a period.
    @Test func hintDropsShortcut() {
        #expect(SpokenText.hint("Everyone in the index, by name (⌘6)") == "Everyone in the index, by name.")
        #expect(SpokenText.hint("Remove your record.") == "Remove your record.")
        #expect(SpokenText.hint("Go back (to it) now") == "Go back (to it) now.")
    }
}
