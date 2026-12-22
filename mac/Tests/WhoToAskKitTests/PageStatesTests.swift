import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

extension ViewTests {
    // PageStatesTests pin that a page standing in for a section with nothing to show asks the
    // window for no height of its own, so the sidebar beside it stays where it is.
    @MainActor
    struct PageStatesTests {
        // Test 0: At the least size an empty section and a failed read take no height.
        @Test func asksForNoHeight() {
            for plain in [false, true] {
                #expect(least(EmptySection(symbol: "number", sentence: PagesList.noPages, link: "New Page…",
                                           plain: plain) {}) < 1, "plain \(plain)")
            }
            #expect(least(FailedRead(error: "The index could not be opened with the key on this Mac.") {}) < 1)
            #expect(least(LoadingPage()) < 100)
        }

        // least is the height page takes when it is offered none.
        private func least(_ page: some View) -> CGFloat {
            NSHostingController(rootView: page).sizeThatFits(in: .zero).height
        }
    }
}
