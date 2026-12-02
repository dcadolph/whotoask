import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// ToolbarItemTests check Pin, Save Ask, and Add to Page against the demo index, and which items
// each section's toolbar holds.
@MainActor
struct ToolbarItemTests {
    // loadedSaved returns a saved model over a fresh demo index, read once, and the index's
    // directory.
    private func loadedSaved() async throws -> (SavedModel, URL) {
        let (core, dir) = try RecordModelTests.open()
        let saved = SavedModel(core: core)
        await saved.load()
        return (saved, dir)
    }

    // Test 0: Pin is disabled with nothing shown and for a question, enabled on a subject or a
    // channel, and after a click it fills its symbol, changes its tooltip, and reads as pinned.
    @Test func pinItemState() async throws {
        let (saved, dir) = try await loadedSaved()
        defer { try? FileManager.default.removeItem(at: dir) }
        #expect(PinItem.name == "Pin")
        #expect(PinItem.key == "d")
        let none = PinItem.make(nil, saved: saved)
        #expect(!none.enabled && !none.pinned)
        #expect(!PinItem.make(SavedTarget(kind: .ask, key: "who runs terraform"), saved: saved).enabled)
        let subject = SavedTarget(kind: .subject, key: "infra")
        let off = PinItem.make(subject, saved: saved)
        #expect(off.enabled && !off.pinned)
        #expect(off.symbol == "pin")
        #expect(off.help == "Pin this to Home and the owl (⌘D)")
        #expect(off.value == "")
        await off.toggle()
        let on = PinItem.make(subject, saved: saved)
        #expect(on.enabled && on.pinned)
        #expect(on.symbol == "pin.fill")
        #expect(on.help == "Pinned to Home and the owl. Click to unpin (⌘D)")
        #expect(on.value == "Pinned")
        #expect(saved.saved?.groups.map(\.name) == ["Pinned"])
        let channel = PinItem.make(SavedTarget(kind: .channel, key: "infra"), saved: saved)
        #expect(channel.enabled && !channel.pinned)
        await on.toggle()
        #expect(!PinItem.make(subject, saved: saved).pinned)
        #expect(saved.problem == nil)
        for symbol in [off.symbol, on.symbol] {
            #expect(NSImage(systemSymbolName: symbol, accessibilityDescription: nil) != nil, "\(symbol)")
        }
    }

    // Test 1: Save Ask acts on the answered question only when it is not blank and its ask did not
    // fail, is disabled for a subject, and after a click fills its symbol, changes its tooltip,
    // and reads as saved.
    @Test func saveAskItemState() async throws {
        let (saved, dir) = try await loadedSaved()
        defer { try? FileManager.default.removeItem(at: dir) }
        #expect(SaveAskItem.name == "Save Ask")
        #expect(SaveAskItem.key == "s")
        #expect(SavedTarget.ask("", failure: nil) == nil)
        #expect(SavedTarget.ask("   ", failure: nil) == nil)
        #expect(SavedTarget.ask("who runs terraform", failure: "Reading failed.") == nil)
        let question = try #require(SavedTarget.ask("  who runs terraform ", failure: nil))
        #expect(question == SavedTarget(kind: .ask, key: "who runs terraform"))
        #expect(question.pinKind == nil)
        #expect(!SaveAskItem.make(nil, saved: saved).enabled)
        #expect(!SaveAskItem.make(SavedTarget(kind: .subject, key: "infra"), saved: saved).enabled)
        let off = SaveAskItem.make(question, saved: saved)
        #expect(off.enabled && !off.saved)
        #expect(off.symbol == "bookmark")
        #expect(off.help == "Keep this question on Home and in the owl (⌘S)")
        #expect(off.value == "")
        await off.toggle()
        let on = SaveAskItem.make(question, saved: saved)
        #expect(on.enabled && on.saved)
        #expect(on.symbol == "bookmark.fill")
        #expect(on.help == "Kept on Home and in the owl. Click to remove (⌘S)")
        #expect(on.value == "Saved")
        #expect(saved.saved?.asks == ["who runs terraform"])
        await on.toggle()
        #expect(saved.saved?.asks.isEmpty == true)
        for symbol in [off.symbol, on.symbol] {
            #expect(NSImage(systemSymbolName: symbol, accessibilityDescription: nil) != nil, "\(symbol)")
        }
    }

    // Test 2: With no pages the menu holds New Page alone. With pages it lists them by name
    // ignoring case, checks the ones that hold the item, then a divider and New Page. Choosing a
    // page adds the item and choosing it again takes it off, and New Page hands over the item.
    @Test func addToPageMenu() async throws {
        let (saved, dir) = try await loadedSaved()
        defer { try? FileManager.default.removeItem(at: dir) }
        #expect(AddToPageItem.name == "Add to Page")
        #expect(AddToPageItem.help == "Add this to one of your pages")
        #expect(AddToPageItem.newPage == "New Page…")
        #expect(NSImage(systemSymbolName: AddToPageItem.symbol, accessibilityDescription: nil) != nil)
        let subject = SavedTarget(kind: .subject, key: "infra")
        var started: SavedTarget?
        let empty = AddToPageItem.make(subject, saved: saved) { started = $0 }
        #expect(empty.enabled)
        #expect(empty.entries == [.newPage])
        empty.start()
        #expect(started == subject)
        #expect(!AddToPageItem.make(nil, saved: saved) { _ in }.enabled)

        let oncall = try #require(await saved.createPage(name: "platform on call", note: ""))
        let billing = try #require(await saved.createPage(name: "Billing", note: ""))
        let alpha = try #require(await saved.createPage(name: "alpha notes", note: ""))
        let item = AddToPageItem.make(subject, saved: saved) { _ in }
        #expect(item.entries == [
            .page(id: alpha.id, name: "alpha notes", checked: false),
            .page(id: billing.id, name: "Billing", checked: false),
            .page(id: oncall.id, name: "platform on call", checked: false),
            .divider,
            .newPage,
        ])
        await item.choose(billing.id)
        let held = AddToPageItem.make(subject, saved: saved) { _ in }
        #expect(held.entries[1] == .page(id: billing.id, name: "Billing", checked: true))
        #expect(held.entries.filter { if case .page(_, _, true) = $0 { true } else { false } }.count == 1)
        await held.choose(billing.id)
        #expect(saved.pagesHolding(kind: .subject, key: "infra").isEmpty)

        let question = SavedTarget(kind: .ask, key: "who runs terraform")
        await AddToPageItem.make(question, saved: saved) { _ in }.choose(alpha.id)
        #expect(saved.pagesHolding(kind: .ask, key: "who runs terraform") == [alpha.id])
        #expect(saved.problem == nil)
    }

    // Test 3: Search holds Copy as Text, Save Ask, and Add to Page, Subjects holds Pin, Add to
    // Page, and Mark Out of Date, Channels holds Pin and Add to Page, Pages holds its own three,
    // Sources and data holds Copy as Text, Refresh Now, and Open Settings, every other section
    // holds none, and the item keys meet no section key.
    @Test func itemsPerSection() {
        let all = WindowToolbar(
            back: nil, forward: nil, copyText: { nil },
            saveAsk: SaveAskItem(saved: false, enabled: false) {},
            pin: PinItem(pinned: false, enabled: false) {},
            addToPage: AddToPageItem(pages: [], holding: [], enabled: false, choose: { _ in }, start: {}),
            mark: MarkItem(marked: false, enabled: false) {},
            pageItems: PageItems(shown: false, new: {}, edit: {}, delete: {}),
            refreshNow: RefreshNowItem(enabled: false) {},
            openSettings: {}
        )
        #expect(all.held == ToolbarSlot.allCases)
        #expect(WindowToolbar(back: nil, forward: nil).held.isEmpty)
        let want: [SidebarItem: [ToolbarSlot]] = [
            .search: [.copyText, .saveAsk, .addToPage],
            .subjects: [.pin, .addToPage, .mark],
            .channels: [.pin, .addToPage],
            .pages: [.pageItems],
            .sources: [.copyText, .refreshNow, .openSettings],
        ]
        for section in SidebarItem.allCases {
            #expect(all.kept(for: section).held == want[section, default: []], "\(section)")
        }
        let keys = SidebarItem.allCases.map { String($0.key.character) }
        for key in [PinItem.key, SaveAskItem.key, PageItems.newKey, RefreshNowItem.key] {
            #expect(!keys.contains(String(key.character)), "\(key.character)")
        }
        #expect(PinItem.key != SaveAskItem.key)
    }
}
