import Testing

@testable import WhoToAsk

// ListPaneTests check which rows the People filter lets through.
struct ListPaneTests {
    // keys is one person's name, title, and team.
    static let keys = ["Dwight Bream", "Site Reliability Engineer", "Infrastructure"]

    // matches covers a first name, any case, two words across keys, accents, a miss, and empty.
    @Test(arguments: [
        ("dwight", true),
        ("DWIGHT", true),
        ("dwight infra", true),
        ("bréam", true),
        ("michael", false),
        ("dwight payments", false),
        ("", true),
    ])
    func matches(filter: String, want: Bool) {
        #expect(ListPane.matches(Self.keys, filter) == want)
    }
}
