import AppKit
import Foundation
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// pageLink is the page id the note's link forms use.
let pageLink = "9f2c41d07a3be815"

// refusedForms are the forms of section 6.4 of the W9 design note, each of which parses to
// nothing.
let refusedForms = [
    "whotoask://export", "whotoask://export/page/\(pageLink)", "whotoask://forget/alice",
    "whotoask://index?source=git", "whotoask://refresh", "whotoask://wipe", "whotoask://clear",
    "whotoask://reset", "whotoask://sample", "whotoask://settings", "whotoask://person/alice",
    "whotoask://team/t1", "whotoask://areas", "whotoask://pin/subject/infra",
    "whotoask://page/\(pageLink)/export", "whotoask://subject/infra?export=1",
    "whotoask://search?q=x&forget=alice", "whotoask://search?q=a&q=b", "whotoask://subject/infra#export",
    "whotoask://user@subject/infra", "whotoask://subject:80/infra", "https://subject/infra",
    "whotoask:subject/infra", "whotoask://", "whotoask://subject/", "whotoask://subject",
    "whotoask://page/XYZ", "whotoask://subject/a%0Ab",
    "whotoask://search?q=" + String(repeating: "a", count: 501),
]

// LinkTests also check the whotoask:// forms, that every other form is refused, where each link
// goes, where Copy Link is offered, and that the app declares the scheme.
extension LinkTests {
    // Test 0: Each form of section 6.1 parses to its link, ignoring the case of the scheme and
    // host, with a subject name holding "/" kept whole and the longest question allowed.
    @Test func parsesForms() throws {
        let forms: [(String, WhoToAskLink)] = [
            ("whotoask://home", .home),
            ("WhoToAsk://HOME", .home),
            ("whotoask://pages", .pages),
            ("whotoask://history", .history),
            ("whotoask://search", .search(nil)),
            ("whotoask://search?q=who%20runs%20terraform", .search("who runs terraform")),
            ("whotoask://search?q=a%2Bb%20%26%20c", .search("a+b & c")),
            ("whotoask://subject/services%2Fpayments", .subject("services/payments")),
            ("whotoask://subject/infra", .subject("infra")),
            ("whotoask://channel/infra", .channel("infra")),
            ("whotoask://channel/C024", .channel("C024")),
            ("whotoask://page/\(pageLink)", .page(pageLink)),
            ("whotoask://search?q=" + String(repeating: "a", count: 500), .search(String(repeating: "a", count: 500))),
        ]
        for (text, want) in forms {
            let url = try #require(URL(string: text), "\(text)")
            #expect(WhoToAskLink.parse(url) == want, "\(text)")
        }
        #expect(WhoToAskLink.scheme == "whotoask")
    }

    // Test 1: Every link reads back from its own URL, whatever its name or question holds, and
    // the plain forms are written as the note writes them.
    @Test func roundTrips() {
        let links: [WhoToAskLink] = [
            .home, .pages, .history, .search(nil), .search("who runs terraform"), .search("a+b & c=d #1 ?"),
            .search("100% sure"), .subject("services/payments"), .subject("naïve café"), .subject("C++ & co"),
            .channel("infra"), .channel("#infra"), .channel("C024"), .page(pageLink),
        ]
        for link in links {
            #expect(WhoToAskLink.parse(link.url) == link, "\(link) as \(link.url)")
        }
        #expect(WhoToAskLink.home.url.absoluteString == "whotoask://home")
        #expect(WhoToAskLink.search(nil).url.absoluteString == "whotoask://search")
        #expect(WhoToAskLink.search("who runs terraform").url.absoluteString
            == "whotoask://search?q=who%20runs%20terraform")
        #expect(WhoToAskLink.subject("services/payments").url.absoluteString
            == "whotoask://subject/services%2Fpayments")
        #expect(WhoToAskLink.page(pageLink).url.absoluteString == "whotoask://page/\(pageLink)")
    }

    // Test 2: Every form of section 6.4 is refused.
    @Test(arguments: refusedForms)
    func refusesForms(_ text: String) {
        let url = URL(string: text)
        #expect(url.flatMap(WhoToAskLink.parse) == nil, "\(text)")
    }

    // Test 3: Each link maps to the window page it opens, and every target only navigates.
    @Test func routeTargets() {
        let routes: [(WhoToAskLink, WindowRequest.Target)] = [
            (.home, .section(.home)),
            (.pages, .section(.pages)),
            (.history, .section(.history)),
            (.search(nil), .search("")),
            (.search("who runs terraform"), .search("who runs terraform")),
            (.subject("services/payments"), .subject("services/payments")),
            (.channel("infra"), .channel("infra")),
            (.page(pageLink), .page(pageLink)),
        ]
        for (link, want) in routes {
            let target = LinkRoute.target(link)
            #expect(target == want, "\(link)")
            switch target {
            case .section, .search, .subject, .channel, .page, .person: break
            }
        }
    }

    // Test 4: Copy Link is offered on Home, History, a page shown, a subject, and a channel, and
    // on no other section, with or without a record shown, and it copies the link as plain text.
    @Test func copyLinkPerSection() {
        #expect(CopyLinkCommands.name == "Copy Link to This Page")
        let want: [SidebarItem: WhoToAskLink] = [
            .home: .home, .history: .history, .pages: .page(pageLink), .subjects: .subject("infra"),
            .channels: .channel("C024"),
        ]
        for section in SidebarItem.allCases {
            let got = MainWindowView.link(section, subject: "infra", channel: "C024", page: pageLink)
            #expect(got == want[section], "\(section)")
        }
        for section in [SidebarItem.pages, .subjects, .channels] {
            #expect(MainWindowView.link(section, subject: nil, channel: nil, page: nil) == nil, "\(section)")
        }
        let board = NSPasteboard(name: NSPasteboard.Name("whotoask-test-\(UUID().uuidString)"))
        defer { board.releaseGlobally() }
        WindowToolbar.copy(WhoToAskLink.page(pageLink).url.absoluteString, to: board)
        #expect(board.string(forType: .string) == "whotoask://page/\(pageLink)")
    }

    // Test 5: The app's source Info.plist declares the one whotoask scheme under its link name,
    // the Host app declares none, and the bundle check fails a build without it.
    @Test func plistDeclaresScheme() throws {
        func plist(_ path: String) throws -> [String: Any] {
            let data = try Data(contentsOf: repoRoot.appendingPathComponent(path))
            return try #require(try PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any])
        }
        let app = try plist("mac/Sources/WhoToAsk/Info.plist")
        let types = try #require(app["CFBundleURLTypes"] as? [[String: Any]])
        #expect(types.count == 1)
        #expect(types.first?["CFBundleURLName"] as? String == "com.dcadolph.whotoask.link")
        #expect(types.first?["CFBundleURLSchemes"] as? [String] == ["whotoask"])
        #expect(try plist("mac/Sources/Host/Info.plist")["CFBundleURLTypes"] == nil)
        let check = try String(contentsOf: repoRoot.appendingPathComponent("mac/verify-bundle.sh"), encoding: .utf8)
        #expect(check.contains("CFBundleURLTypes.0.CFBundleURLSchemes.0)\" = whotoask"))
    }
}
