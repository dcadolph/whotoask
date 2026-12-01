import Testing

@testable import WhoToAsk

// PeopleStateTests check which state the People page shows from what has been read.
struct PeopleStateTests {
    // Test 0 to 6: each state in its order of precedence.
    @Test(arguments: [
        (nil, false, 0, nil, false, PeopleState.loading),
        ("The index is not open.", true, 0, nil, false, .listFailed("The index is not open.")),
        ("Locked.", true, 5, "Gone.", true, .listFailed("Locked.")),
        (nil, true, 0, nil, false, .empty),
        (nil, true, 5, "Gone.", true, .personFailed("Gone.")),
        (nil, true, 5, nil, true, .person),
        (nil, true, 5, nil, false, .loading),
    ] as [(String?, Bool, Int, String?, Bool, PeopleState)])
    func pick(listError: String?, listRead: Bool, count: Int, personError: String?, shown: Bool, want: PeopleState) {
        #expect(PeopleState.pick(listError: listError, listRead: listRead, count: count,
                                 personError: personError, shown: shown) == want)
    }
}
