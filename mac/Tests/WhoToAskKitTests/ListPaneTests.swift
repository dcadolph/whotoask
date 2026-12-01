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

// ListPaneStateTests check what the pane says when it has no row to show.
struct ListPaneStateTests {
    // Test 0 to 6: a failure first, then loading, an empty index, a filter that hides every row,
    // and rows.
    @Test(arguments: [
        (true, true, 0, "", ListPane.Empty.failed),
        (false, true, 4, "x", .failed),
        (true, false, 0, "", .loading),
        (true, false, 4, "", .rows),
        (false, false, 0, "", .nothing),
        (false, false, 4, "zed", .noMatch),
        (false, false, 4, "", .rows),
    ] as [(Bool, Bool, Int, String, ListPane.Empty)])
    func state(loading: Bool, failed: Bool, rows: Int, filter: String, want: ListPane.Empty) {
        #expect(ListPane.state(loading: loading, failed: failed, rows: rows, filter: filter) == want)
    }
}
