import Foundation
import Testing

@testable import WhoToAsk

// NothingNamesTests check the person page's row for someone no source names as working on
// anything.
@MainActor
struct NothingNamesTests {
    // Test 0 and 1: The row names the person by first name, gives the reason for a manager and
    // for someone else, and says where to check.
    @Test func words() {
        #expect(String(PersonPage.nothingNames("Angela Tanner", manages: true).characters)
            == "No connected source names Angela as working on anything. Managers often show up this way, "
            + "because their team's work carries their reports' names. If that looks wrong, check the sources "
            + "in Settings.")
        #expect(String(PersonPage.nothingNames("Cher", manages: false).characters)
            == "No connected source names Cher as working on anything. New hires often show up this way until "
            + "their work lands. If that looks wrong, check the sources in Settings.")
    }

    // Test 2: Only the link's words carry the link, and it goes to Settings.
    @Test func linkOnlyOnItsWords() {
        let text = PersonPage.nothingNames("Cher", manages: false)
        let linked = text.runs.filter { $0.link != nil }.map { String(text[$0.range].characters) }
        #expect(linked == [PersonPage.settingsLink])
        #expect(text.runs.first { $0.link != nil }?.link == PersonPage.settingsTarget)
    }
}
