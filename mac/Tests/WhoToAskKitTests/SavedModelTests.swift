import Foundation
import Testing

@testable import WhoToAskKit

// openDemoCore returns a core over a fresh demo index and its directory.
private func openDemoCore() throws -> (Core, URL) {
    let dir = try demoDir()
    return (try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(MemorySecrets())), dir)
}

// freshDefaults returns an empty defaults suite of its own.
private func freshDefaults() throws -> UserDefaults {
    try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
}

// SavedModelTests hold the pins, saved asks, and pages model to the demo index.
@MainActor
struct SavedModelTests {
    // Test 0: A fresh index reads as nothing kept, and the read is marked done.
    @Test func loads() async throws {
        let (core, dir) = try openDemoCore()
        defer { try? FileManager.default.removeItem(at: dir) }
        let model = SavedModel(core: core)
        #expect(!model.read && model.saved == nil)
        await model.load()
        #expect(model.read && model.error == nil)
        let saved = try #require(model.saved)
        #expect(saved.groups.isEmpty && saved.asks.isEmpty && saved.pages.isEmpty)
    }

    // Test 1: A pin goes to Pinned and comes off again, for a subject and for a channel.
    @Test func pinToggles() async throws {
        let (core, dir) = try openDemoCore()
        defer { try? FileManager.default.removeItem(at: dir) }
        let model = SavedModel(core: core)
        await model.load()
        #expect(await model.togglePin(.subject, key: "infra"))
        #expect(model.isPinned(.subject, key: "infra"))
        #expect(!model.isPinned(.channel, key: "infra"))
        #expect(await model.togglePin(.channel, key: "infra"))
        #expect(model.saved?.groups.map(\.name) == ["Pinned"])
        #expect(model.saved?.groups.first?.pins.map(\.kind) == [.subject, .channel])
        #expect(await model.togglePin(.subject, key: "infra"))
        #expect(!model.isPinned(.subject, key: "infra"))
        #expect(model.isPinned(.channel, key: "infra"))
        #expect(model.problem == nil)
    }

    // Test 2: A saved ask is the same question whatever its case and spacing, and a second
    // toggle removes it.
    @Test func askToggles() async throws {
        let (core, dir) = try openDemoCore()
        defer { try? FileManager.default.removeItem(at: dir) }
        let model = SavedModel(core: core)
        await model.load()
        #expect(await model.toggleAsk("who runs  terraform"))
        #expect(model.saved?.asks == ["who runs terraform"])
        #expect(model.isSaved("Who Runs TERRAFORM"))
        #expect(await model.toggleAsk("WHO runs terraform"))
        #expect(model.saved?.asks.isEmpty == true)
        #expect(!model.isSaved("who runs terraform"))
    }

    // Test 3: A page is made, gains a subject and a question, shows, is renamed in the list, and
    // is deleted with nothing left showing.
    @Test func pageLifecycle() async throws {
        let (core, dir) = try openDemoCore()
        defer { try? FileManager.default.removeItem(at: dir) }
        let model = SavedModel(core: core)
        await model.load()
        let made = try #require(await model.createPage(name: "Platform on call", note: "Read first."))
        #expect(model.saved?.pages.map(\.name) == ["Platform on call"])
        #expect(await model.toggleOnPage(made.id, kind: .subject, key: "infra"))
        #expect(await model.toggleOnPage(made.id, kind: .ask, key: "who runs terraform"))
        #expect(model.pagesHolding(kind: .subject, key: "infra") == [made.id])
        #expect(model.pagesHolding(kind: .ask, key: "Who runs terraform") == [made.id])
        await model.showPage(made.id)
        #expect(model.page?.subjects.map(\.name) == ["infra"])
        #expect(model.page?.asks == ["who runs terraform"])
        #expect(await model.editPage(made.id, name: "Platform", note: "") != nil)
        #expect(model.saved?.pages.map(\.name) == ["Platform"])
        #expect(model.page?.name == "Platform")
        #expect(await model.toggleOnPage(made.id, kind: .subject, key: "infra"))
        #expect(model.pagesHolding(kind: .subject, key: "infra").isEmpty)
        #expect(await model.deletePage(made.id))
        #expect(model.saved?.pages.isEmpty == true)
        #expect(model.page == nil && model.contents.isEmpty)
        await model.showPage(made.id)
        #expect(model.pageError == "No page with that link on this Mac.")
    }

    // Test 4: A refused write says why in problem and changes nothing kept.
    @Test func refusalSetsProblem() async throws {
        let (core, dir) = try openDemoCore()
        defer { try? FileManager.default.removeItem(at: dir) }
        let model = SavedModel(core: core)
        await model.load()
        #expect(await model.togglePin(.subject, key: "infra"))
        let before = model.saved
        #expect(await model.togglePin(.subject, key: "no-such-subject-anywhere") == false)
        #expect(model.problem == "Unknown subject: no-such-subject-anywhere.")
        #expect(model.saved == before)
        model.problem = nil
        #expect(await model.toggleAsk("what does Carol Lee know") == false)
        #expect(model.problem == "Pins, saved asks, and pages hold subjects and channels, never a person.")
        #expect(model.saved == before)
        #expect(await model.createPage(name: "", note: "") == nil)
        #expect(model.problem == "A page needs its own name of 1 to 80 characters.")
        #expect(model.saved == before)
    }

    // Test 5: A new core clears everything read through the old one.
    @Test func swapClears() async throws {
        let (core, dir) = try openDemoCore()
        defer { try? FileManager.default.removeItem(at: dir) }
        let model = SavedModel(core: core)
        await model.load()
        let page = try #require(await model.createPage(name: "Platform on call", note: ""))
        await model.showPage(page.id)
        #expect(await model.togglePin(.subject, key: "no-such-subject-anywhere") == false)
        #expect(model.page != nil && model.problem != nil && !model.contents.isEmpty)
        model.use(nil)
        #expect(model.saved == nil && !model.read && model.error == nil && model.problem == nil)
        #expect(model.page == nil && model.pageError == nil && model.contents.isEmpty)
        await model.load()
        #expect(model.read && model.error == "The index is not open.")
    }
}

// HistoryModelTests hold the History model and its switch to the demo index.
@MainActor
struct HistoryModelTests {
    // Test 0: A kept question shows at the top once the list has been read, and keeping it
    // again moves it back to the top.
    @Test func records() async throws {
        let (core, dir) = try openDemoCore()
        defer { try? FileManager.default.removeItem(at: dir) }
        let model = HistoryModel(core: core, defaults: try freshDefaults())
        #expect(model.keep == HistoryModel.keepByDefault)
        await model.load()
        #expect(model.read && model.entries.isEmpty)
        let start = Date(timeIntervalSince1970: 1_800_000_000)
        await model.record("who runs terraform", now: start)
        await model.record("who knows billing retries", now: start.addingTimeInterval(60))
        #expect(model.entries.map(\.question) == ["who knows billing retries", "who runs terraform"])
        await model.record("Who runs  terraform", now: start.addingTimeInterval(120))
        #expect(model.entries.map(\.question) == ["Who runs terraform", "who knows billing retries"])
        await model.record("what does Carol Lee know", now: start.addingTimeInterval(180))
        #expect(model.entries.count == 2)
        #expect(model.error == nil)
    }

    // Test 1: With the switch off nothing is kept, and the switch holds across a new model.
    @Test func offKeepsNothing() async throws {
        let (core, dir) = try openDemoCore()
        defer { try? FileManager.default.removeItem(at: dir) }
        let defaults = try freshDefaults()
        let model = HistoryModel(core: core, defaults: defaults)
        model.keep = false
        await model.load()
        await model.record("who runs terraform")
        #expect(model.entries.isEmpty)
        #expect(try await core.history().entries.isEmpty)
        #expect(defaults.object(forKey: HistoryModel.keepKey) as? Bool == false)
        #expect(HistoryModel(core: core, defaults: defaults).keep == false)
        model.use(nil)
        #expect(model.keep == false)
    }

    // Test 2: Remove drops one question and clear drops the rest.
    @Test func clearAndRemove() async throws {
        let (core, dir) = try openDemoCore()
        defer { try? FileManager.default.removeItem(at: dir) }
        let model = HistoryModel(core: core, defaults: try freshDefaults())
        await model.load()
        let start = Date(timeIntervalSince1970: 1_800_000_000)
        await model.record("who runs terraform", now: start)
        await model.record("who knows billing retries", now: start.addingTimeInterval(60))
        await model.remove("WHO runs terraform")
        #expect(model.entries.map(\.question) == ["who knows billing retries"])
        await model.clear()
        #expect(model.entries.isEmpty && model.read && model.error == nil)
        #expect(try await core.history().entries.isEmpty)
    }

    // Test 3: A row's time reads as today, yesterday, or a day, with a capital first letter, and
    // a time that does not read is shown as given.
    @Test(arguments: [
        ("2026-11-30T14:50:00Z", "Today at 8:50 AM"),
        ("2026-11-29T20:05:00Z", "Yesterday at 2:05 PM"),
        ("2026-11-26T14:50:00Z", "On Nov 26 at 8:50 AM"),
        ("not a time", "not a time"),
    ])
    func whenWords(at: String, want: String) {
        let got = HistoryModel.when(at, now: IndexFooterTests.now, calendar: IndexFooterTests.calendar)
        #expect(IndexFooterTests.plain(got) == want)
    }
}

// LastLookTests hold the last look Home and the owl share.
@MainActor
struct LastLookTests {
    // Test 0: The first look starts the clock and a later start leaves it, and Home's first load
    // starts it too.
    @Test func firstLookStartsClock() async throws {
        let defaults = try freshDefaults()
        let look = LastLook(defaults: defaults)
        #expect(look.read() == nil)
        let first = Date(timeIntervalSince1970: 1_800_000_000)
        look.start(now: first)
        look.start(now: first.addingTimeInterval(60))
        #expect(look.read() == first)

        let (core, dir) = try openDemoCore()
        defer { try? FileManager.default.removeItem(at: dir) }
        let fresh = try freshDefaults()
        let home = HomeModel(defaults: fresh)
        await home.load(core: core, now: first)
        #expect(home.changesError == nil && home.changes != nil)
        #expect(LastLook(defaults: fresh).read() == first)
    }

    // Test 1: Leaving Home moves the last look only after a load that read the changes, and only
    // once per load.
    @Test func moveOnlyAfterRead() async throws {
        let defaults = try freshDefaults()
        let first = Date(timeIntervalSince1970: 1_800_000_000)
        LastLook(defaults: defaults).move(now: first)
        let home = HomeModel(defaults: defaults)
        home.left(now: first.addingTimeInterval(10))
        #expect(LastLook(defaults: defaults).read() == first)
        await home.load(core: nil, now: first.addingTimeInterval(20))
        #expect(home.changesError == "The index is not open.")
        home.left(now: first.addingTimeInterval(30))
        #expect(LastLook(defaults: defaults).read() == first)

        let (core, dir) = try openDemoCore()
        defer { try? FileManager.default.removeItem(at: dir) }
        await home.load(core: core, now: first.addingTimeInterval(40))
        #expect(home.changesError == nil)
        #expect(LastLook(defaults: defaults).read() == first)
        home.left(now: first.addingTimeInterval(50))
        #expect(LastLook(defaults: defaults).read() == first.addingTimeInterval(50))
        home.left(now: first.addingTimeInterval(60))
        #expect(LastLook(defaults: defaults).read() == first.addingTimeInterval(50))
    }
}
