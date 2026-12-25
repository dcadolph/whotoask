import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

extension ViewTests {
    // WindowSheetTests work the window's own sheets, its Delete Page question, and what the Go menu's
    // keys call, with every sheet kept off the screen.
    @MainActor
    @Suite
    struct WindowSheetTests {
        // size is the window's default size.
        static let size = NSSize(width: 1100, height: 720)

        // sheet waits for the one sheet open now.
        func sheet() async throws -> NSWindow {
            try #require(await waitFor(5) { ScreenFence.sheets.count == 1 }, "\(ScreenFence.stopped)")
            await rest(0.2)
            return ScreenFence.sheets[0].window
        }

        // button is sheet's button named name.
        func button(_ name: String, _ sheet: NSWindow) throws -> Element {
            try #require(Element.all(in: sheet).first { $0.role == "AXButton" && $0.has(name) },
                         "\(Element.all(in: sheet).filter { !$0.words.isEmpty }.map { "\($0.role) \($0.words)" })")
        }

        // pages are the names of the pages kept, by name.
        func pages(_ bench: WindowBench) -> [String] {
            PagesList.sorted(bench.saved.saved?.pages ?? []).map(\.name)
        }

        // focusName puts the caret in sheet's first field.
        func focusName(_ sheet: NSWindow) throws {
            func find(_ view: NSView) -> NSTextField? {
                if let field = view as? NSTextField, field.isEditable { return field }
                return view.subviews.lazy.compactMap(find).first
            }
            #expect(sheet.makeFirstResponder(try #require(sheet.contentView.flatMap(find))))
            settle(0.05)
        }

        // rows lists what the rows of sheet's table show.
        func rows(_ sheet: NSWindow) -> [Element] {
            func table(_ view: NSView) -> NSTableView? {
                (view as? NSTableView) ?? view.subviews.lazy.compactMap(table).first
            }
            func walk(_ object: NSObject, _ depth: Int) -> [Element] {
                guard depth < 20 else { return [] }
                let element = Element(object)
                let below = element.children + ((object as? NSView)?.subviews ?? [])
                return (element.words.isEmpty ? [] : [element]) + below.flatMap { walk($0, depth + 1) }
            }
            guard let list = sheet.contentView.flatMap(table) else { return [] }
            return (0..<list.numberOfRows).compactMap { list.rowView(atRow: $0, makeIfNecessary: true) }
                .flatMap { walk($0, 0) }
        }

        // act runs the action named name that element offers, as a click on its button does.
        func act(_ name: String, on element: Element) throws {
            let all = element.object.value(forKey: "accessibilityCustomActions") as? [NSAccessibilityCustomAction]
            let action = try #require(all?.first { $0.name == name })
            if let handler = action.handler {
                _ = handler()
            } else {
                _ = action.target?.perform(try #require(action.selector), with: action)
            }
            settle(0.05)
        }

        // open opens index with a clean fence.
        func open(_ index: WalkIndex) throws -> WindowBench {
            ScreenFence.stopped = []
            ScreenFence.sheets = []
            let bench = try WindowBench(index, size: Self.size)
            bench.hosted.window.claimsVisible = true
            return bench
        }

        // close takes bench down and clears the fence.
        func close(_ bench: WindowBench) {
            bench.close()
            ScreenFence.stopped = []
            ScreenFence.sheets = []
        }

        // Test 0: New Page saves nothing without a name, saves on Return, and is dropped by Escape.
        // Edit Page starts from the page's name, saves on Return, and is dropped by Escape.
        @Test func pageSheets() async throws {
            let bench = try open(.older)
            defer { close(bench) }
            try await bench.go(.pages)
            #expect(await waitFor { bench.saved.read })
            try bench.press(PageItems.newName)
            var up = try await sheet()
            #expect(try !button("Create", up).enabled)
            try focusName(up)
            Key.enter.press(in: up)
            await rest(0.3)
            #expect(pages(bench).isEmpty && ScreenFence.sheets.count == 1)
            Key.type("  ", in: up)
            await rest(0.1)
            #expect(try !button("Create", up).enabled)
            Key.type("On call", in: up)
            await rest(0.1)
            Key.enter.press(in: up)
            #expect(await waitFor(5) { pages(bench) == ["On call"] && ScreenFence.sheets.isEmpty })
            #expect(await waitFor { bench.heading == "On call" })

            try bench.press(PageItems.newName)
            up = try await sheet()
            try focusName(up)
            Key.type("Dropped", in: up)
            Key.escape.press(in: up)
            #expect(await waitFor(5) { ScreenFence.sheets.isEmpty })
            await rest(0.2)
            #expect(pages(bench) == ["On call"])

            try bench.press(PageItems.editName)
            up = try await sheet()
            try focusName(up)
            let held = try #require(up.firstResponder as? NSTextView)
            #expect(held.string == "On call")
            held.selectAll(nil)
            Key.delete.press(in: up)
            await rest(0.1)
            #expect(try !button("Save", up).enabled)
            Key.type("Pager", in: up)
            await rest(0.1)
            Key.enter.press(in: up)
            #expect(await waitFor(5) { pages(bench) == ["Pager"] && ScreenFence.sheets.isEmpty })
            #expect(await waitFor { bench.heading == "Pager" })

            try bench.press(PageItems.editName)
            up = try await sheet()
            try focusName(up)
            Key.type("Other", in: up)
            Key.escape.press(in: up)
            #expect(await waitFor(5) { ScreenFence.sheets.isEmpty })
            await rest(0.2)
            #expect(pages(bench) == ["Pager"])
        }

        // Test 1: Delete Page asks first. Cancel and Escape keep the page, and only the confirm button
        // deletes it. The page now at its place is selected, or the one before when it was the last.
        @Test func deletePage() async throws {
            let bench = try open(.older)
            defer { close(bench) }
            for name in ["A", "B", "C"] { _ = await bench.saved.createPage(name: name, note: "") }
            try await bench.go(.pages)
            #expect(await waitFor { bench.row("B") != nil })
            #expect(try #require(bench.row("B")).press())
            #expect(await waitFor { bench.heading == "B" && bench.tool(PageItems.deleteName)?.enabled == true })
            try bench.press(PageItems.deleteName)
            try await button("Cancel", sheet()).press()
            #expect(await waitFor(5) { ScreenFence.sheets.isEmpty })
            try bench.press(PageItems.deleteName)
            Key.escape.press(in: try await sheet())
            #expect(await waitFor(5) { ScreenFence.sheets.isEmpty })
            await rest(0.2)
            #expect(pages(bench) == ["A", "B", "C"])
            for (left, next) in [(["A", "C"], "C"), (["A"], "A")] {
                try bench.press(PageItems.deleteName)
                try await button("Delete Page", sheet()).press()
                #expect(await waitFor(5) { pages(bench) == left && ScreenFence.sheets.isEmpty })
                #expect(await waitFor { bench.heading == next && bench.row(next)?.selected == true },
                        "\(bench.heading ?? "nothing"), not \(next)")
            }
        }

        // Test 2: The pick sheet narrows to what is typed, marks a row, asks once more, and ties the
        // record. Return ties no one, and Escape closes the sheet and ties nothing.
        @Test func pickSheet() async throws {
            let bench = try open(.older)
            defer { close(bench) }
            let person = bench.names.isEmpty ? nil : bench.names.last
            try await bench.go(.myRecord)
            #expect(await waitFor { bench.page().contains { $0.has("Pick My Record…") } }, "\(bench.text())")
            try bench.press("Pick My Record…")
            var up = try await sheet()
            Key.escape.press(in: up)
            #expect(await waitFor(5) { ScreenFence.sheets.isEmpty })

            try bench.press("Pick My Record…")
            up = try await sheet()
            let name = try #require(person ?? bench.names.last).name
            try focusName(up)
            Key.type(name, in: up)
            await rest(0.3)
            Key.enter.press(in: up)
            await rest(0.2)
            #expect(ScreenFence.sheets.count == 1)
            #expect(bench.page().contains { $0.has("Pick My Record…") })
            let row = try #require(rows(up).first { $0.words.contains { $0.contains(name) } })
            row.press()
            await rest(0.2)
            let marked = try #require(rows(up).first { $0.selected })
            #expect(marked.words.contains { $0.contains(name) })
            try act("This Is Me", on: marked)
            #expect(await waitFor(5) { ScreenFence.sheets.count == 2 })
            await rest(0.2)
            let asks = Element.all(in: ScreenFence.sheets[1].window).flatMap(\.words)
            #expect(asks.contains("You can pick only once. Only Clear Index or Reset changes it."), "\(asks)")
            try button("This Is Me", ScreenFence.sheets[1].window).press()
            #expect(await waitFor { ScreenFence.sheets.isEmpty && bench.heading == name }, "\(bench.text())")
        }

        // Test 3: What each Go menu key calls opens its section.
        @Test func goMenuOpensSections() async throws {
            let bench = try open(.older)
            defer { close(bench) }
            #expect(await waitFor(5) { bench.keys != nil }, "the window offers the menus nothing")
            for item in SidebarItem.shown.reversed() {
                try #require(bench.keys).open(item)
                #expect(await waitFor { bench.title == item.title }, "\(item) opened \(bench.title)")
            }
        }
    }
}
