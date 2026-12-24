import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// MyRecordStateTests check which state the My record page shows from what has been read.
struct MyRecordStateTests {
    // tie is a record tied to person p1.
    static let tie = MyRecord(person: "p1", name: "Ana", via: ["github"], at: "", conflict: nil, canPick: false)
    // none is an index with no record tied and a pick left.
    static let none = MyRecord(person: "", name: "", via: nil, at: "", conflict: nil, canPick: true)

    // Test 0 to 8: each state from the tie, the person read, and the message left.
    @Test(arguments: [
        (nil, nil, nil, MyRecordState.loading),
        (nil, nil, "Locked.", .failed("Locked.")),
        (none, nil, nil, .untied),
        (none, nil, "Old.", .untied),
        (tie, nil, nil, .loading),
        (tie, "p2", "Gone.", .failed("Gone.")),
        (tie, "p1", nil, .tied),
        (tie, "p1", "Risk failed.", .tied),
        (nil, nil, SearchModel.noIndex, .empty),
    ] as [(MyRecord?, String?, String?, MyRecordState)])
    func pick(me: MyRecord?, shown: String?, message: String?, want: MyRecordState) {
        #expect(MyRecordState.pick(me: me, shown: shown, message: message) == want)
    }
}
