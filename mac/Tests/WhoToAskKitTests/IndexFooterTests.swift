import Foundation
import Testing

@testable import WhoToAskKit

// IndexFooterTests check the sidebar footer's two lines against the index status.
struct IndexFooterTests {
    // calendar is a fixed calendar in Chicago, in American English.
    static let calendar: Calendar = {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "America/Chicago")!
        calendar.locale = Locale(identifier: "en_US")
        return calendar
    }()

    // plain swaps the narrow space the system sets before AM and PM for a plain one.
    static func plain(_ text: String) -> String {
        text.replacingOccurrences(of: "\u{202F}", with: " ")
    }

    // now is 2026-11-30 at 9:45 PM in Chicago.
    static let now = ISO8601DateFormatter().date(from: "2026-12-01T03:45:00Z")!

    // status decodes a status with the times and sample flag given.
    static func status(built: String?, read: String? = nil, loaded: String? = nil, sample: Bool = false) throws -> IndexStatus {
        let builtAt = built.map { "\"built_at\":\"\($0)\"," } ?? ""
        let readAt = read.map { "\"read_at\":\"\($0)\"," } ?? ""
        let loadedAt = loaded.map { "\"loaded_at\":\"\($0)\"," } ?? ""
        return try Core.decode("""
            {"people":1,"teams":0,"channels":0,"subjects":0,"words":0,"conversations":0,"sources":{},
             "embeddings":false,"sealed":false,\(builtAt)\(readAt)\(loadedAt)"age_seconds":10,"scopes":[],"sample":\(sample),
             "hosts":[],"excluded":0,"policy":{"mode":"strict","locked":false}}
            """)
    }

    // Test 0: A real index names this Mac's index and when it was built, today, yesterday, or
    // on a day, with the year only when it is not this year's.
    @Test(arguments: [
        ("2026-11-30T14:50:00Z", "Indexed today at 8:50 AM"),
        ("2026-11-29T20:05:00Z", "Indexed yesterday at 2:05 PM"),
        ("2026-11-26T14:50:00.123Z", "Indexed on Nov 26 at 8:50 AM"),
        ("2025-11-26T14:50:00Z", "Indexed on Nov 26, 2025 at 8:50 AM"),
    ])
    func realIndex(built: String, want: String) throws {
        let footer = IndexFooter(try Self.status(built: built), now: Self.now, calendar: Self.calendar)
        #expect(footer.name == "This Mac's index" && Self.plain(footer.age) == want)
    }

    // Test 3: The time is the last read that worked, not a later write that read nothing.
    @Test func lastRead() throws {
        let status = try Self.status(built: "2026-11-30T14:50:00Z", read: "2026-11-29T20:05:00Z")
        let footer = IndexFooter(status, now: Self.now, calendar: Self.calendar)
        #expect(Self.plain(footer.age) == "Indexed yesterday at 2:05 PM")
    }

    // Test 1: The sample company says when it was loaded, not when its index was first written.
    @Test func sample() throws {
        let status = try Self.status(built: "2026-01-02T15:00:00Z", loaded: "2026-12-01T02:10:00Z", sample: true)
        let footer = IndexFooter(status, now: Self.now, calendar: Self.calendar)
        #expect(footer.name == "Sample company" && Self.plain(footer.age) == "Loaded today at 8:10 PM")
    }

    // Test 2: An index never built, or not open, says nothing has been read.
    @Test func nothingRead() throws {
        let empty = IndexFooter(try Self.status(built: nil), now: Self.now, calendar: Self.calendar)
        #expect(empty.name == "This Mac's index" && empty.age == "Nothing has been read")
        #expect(IndexFooter(nil, now: Self.now, calendar: Self.calendar).age == "Nothing has been read")
    }
}
