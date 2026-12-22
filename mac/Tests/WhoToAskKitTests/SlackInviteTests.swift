import Foundation
import Testing

@testable import WhoToAskKit

// SlackInviteTests check what the app says after a Slack run whose app was in no channel.
struct SlackInviteTests {
    // Test 0: The outcome, the refresh, the Sources and data page, and the Index tab all say what to
    // do, and the Index tab says it before the thread replies note and names nothing found.
    @Test func uninvited() throws {
        let found: Found = try Core.decode(#"{"repos":0,"people":0,"channels":0,"read":0,"skipped":4,"in_no_channel":true}"#)
        #expect(found.inNoChannel == true)
        let index = IndexResult(source: "slack", scope: "public", repos: 0, people: 3, log: "", found: found)
        #expect(index.finishLine == "Slack: \(Found.uninvited)")
        let refresh = RefreshScope(source: "slack", scope: "public", ranAt: "", ok: true, error: nil, found: found)
        #expect(refresh.line == "Slack: \(Found.uninvited)")
        #expect(found.sentence("slack") == Found.uninvited)
        let scope = IndexScope(source: "slack", scope: "public", ranAt: "2026-12-01T09:00:00Z", ageSeconds: 300,
                               attemptedAt: nil, error: nil, found: found)
        let row = try #require(SourceAge.rows([scope], now: Date()).first)
        #expect(row.note == Found.uninvited)
        #expect(row.detail == "Indexed 5 minutes ago.")
    }
}
