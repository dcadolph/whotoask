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

        // Test 1: A record that holds nothing keeps its head and says so under it, and one that
        // holds a team does not.
        @Test(arguments: [("bea@example.com", 1), ("ann@example.com", 0)])
        func saysNothingOnRecord(id: String, want: Int) async throws {
            let dir = tempDir("whotoask-data")
            let csv = tempDir("whotoask-roster").appendingPathExtension("csv")
            defer { [dir, csv].forEach { try? FileManager.default.removeItem(at: $0) } }
            try "name,email,title,team,topics\nBea Poe,bea@example.com,,,\nAnn Lee,ann@example.com,Engineer,Billing,ledger\n"
                .write(to: csv, atomically: true, encoding: .utf8)
            let core = try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(MemorySecrets()))
            let job = IndexJob.forPlace(.csv, csv)
            _ = try await core.index(job.source, flags: job.flags)
            let model = SearchModel(core: core, delay: .milliseconds(1)) { _ in true }
            await model.claimMe(id)
            await model.showMe()
            #expect(model.detail?.id == id)
            let hosted = host(MyRecordPage(model: model, people: [], core: core), size: NSSize(width: 900, height: 600))
            await hosted.steady()
            let seen = try lines(hosted.render())
            #expect(count("What the index says about you", in: seen) == 1, "\(seen)")
            #expect(count("Nothing on record yet", in: seen) == want, "\(seen)")
            Element.read()
            await rest(0.2)
            let words = Element.all(in: hosted.window).flatMap(\.words)
            #expect(words.contains("Remove Me takes you out of the index, your conversations, facts, and votes on "
                + "this Mac, and keeps you out of every later index. What other people wrote stays and can still "
                + "name you, such as a channel's topic. It cannot be undone."), "\(words)")
            hosted.expectUntouched()
        }

        // least is the height page takes when it is offered none.
        private func least(_ page: MyRecordPage) -> CGFloat {
            NSHostingController(rootView: page).sizeThatFits(in: .zero).height
        }
    }
}
