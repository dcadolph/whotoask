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
        #expect(PersonPage.nothingNames("Angela Tanner", manages: true)
            == "No connected source names Angela as working on anything. Managers often show up this way, "
            + "because their team's work carries their reports' names. If that looks wrong, check the sources "
            + "in Settings.")
        #expect(PersonPage.nothingNames("Cher", manages: false)
            == "No connected source names Cher as working on anything. New hires often show up this way until "
            + "their work lands. If that looks wrong, check the sources in Settings.")
    }
}
