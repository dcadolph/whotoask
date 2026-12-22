import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

extension ViewTests {
    // MyRecordPageTests pin that My record asks the window for no height of its own, whether or
    // not a record is tied, so the window never grows the split view past its own edges.
    @MainActor
    struct MyRecordPageTests {
        // Test 0: At the least size the page takes no height, with no record tied and with one.
        @Test func asksForNoHeight() async throws {
            let dir = try demoDir()
            defer { try? FileManager.default.removeItem(at: dir) }
            let core = try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(MemorySecrets()))
            let model = SearchModel(core: core, delay: .milliseconds(1)) { _ in true }
            await model.loadMe()
            #expect(model.me?.isTied == false)
            #expect(least(MyRecordPage(model: model, people: [], core: core)) < 1)
            await model.claimMe("angela@example.com")
            await model.showMe()
            #expect(model.me?.isTied == true)
            #expect(model.detail != nil)
            #expect(least(MyRecordPage(model: model, people: [], core: core)) < 1)
        }

        // least is the height page takes when it is offered none.
        private func least(_ page: MyRecordPage) -> CGFloat {
            NSHostingController(rootView: page).sizeThatFits(in: .zero).height
        }
    }
}
