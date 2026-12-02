import SwiftUI
import Testing

@testable import WhoToAsk

// WindowKeysTests check the Go menu's keys and the list pane's jump by typing.
struct WindowKeysTests {
    // Test 0: Every section has its own key, and none is a key the system menus or the toolbar
    // already take with Command alone.
    @Test func keysAreUnique() {
        let keys = SidebarItem.allCases.map { String($0.key.character) }
        #expect(Set(keys).count == keys.count)
        let taken: Set<String> = ["a", "c", "h", "m", "n", "o", "q", "s", "v", "w", "x", "z", ",", "[", "]"]
        #expect(taken.isDisjoint(with: keys))
    }

    // Test 1: The keys the tooltips name are the keys the menu binds.
    @Test func tooltipsNameTheKey() {
        for item in SidebarItem.allCases {
            #expect(item.help.hasSuffix("(⌘\(String(item.key.character).uppercased()))"), "\(item)")
        }
    }

    // Test 2: The Go menu lists every built section, in sidebar order, and nothing unbuilt.
    @Test func goMenuListsBuiltSections() {
        #expect(SidebarItem.shown == [.search, .home, .subjects, .areas, .channels, .teams, .people, .pages, .myRecord,
                                     .history, .sources])
    }

    // Test 3: The window opens on Home the first time and for a stored section that is not
    // built or not a section, and on the stored section after that.
    @Test func firstSectionIsHome() {
        #expect(SidebarItem.storeKey == "WhoToAskSection")
        #expect(SidebarItem.first(nil) == .home)
        #expect(SidebarItem.first("sources") == .sources)
        #expect(SidebarItem.first("nowhere") == .home)
        #expect(SidebarItem.first("search") == .search)
        #expect(SidebarItem.first("subjects") == .subjects)
        #expect(SidebarItem.first("home") == .home)
    }

    // Test 4: Typing jumps to the first shown row that starts with the letters, ignoring case
    // and accents, and finds nothing for letters no row starts with.
    @Test(arguments: [
        ("d", 2),
        ("DW", 2),
        ("é", 4),
        ("ca", 1),
        ("bream", nil),
        ("z", nil),
    ] as [(String, Int?)])
    func jump(prefix: String, want: Int?) {
        let rows = [(1, "Carol Lee"), (2, "Dwight Bream"), (3, "Dana Ortiz"), (4, "Élise Moreau")]
        #expect(ListPane.firstRow(startingWith: prefix, in: rows) == want)
    }
}
