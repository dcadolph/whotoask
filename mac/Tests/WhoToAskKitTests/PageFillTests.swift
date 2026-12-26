import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// PageInk reads a rendered page against the colors it is drawn in.
@MainActor
struct PageInk {
    // rep is the rendered page.
    let rep: NSBitmapImageRep
    // width is the page's width.
    let width: CGFloat

    // value returns token's hex in the light appearance the harness hosts under.
    static func value(_ token: Token) -> UInt32 {
        let more = NSWorkspace.shared.accessibilityDisplayShouldIncreaseContrast
        return token.value(dark: false, more: more)
    }

    // distance returns how far the color at x and y is from hex, from zero for the same color to
    // one for the farthest.
    func distance(x: CGFloat, y: CGFloat, from hex: UInt32) -> CGFloat {
        let scale = CGFloat(rep.pixelsWide) / rep.size.width
        guard let c = rep.colorAt(x: Int(x * scale), y: Int(y * scale))?.usingColorSpace(.sRGB) else { return 1 }
        let part = { (shift: UInt32) in CGFloat((hex >> shift) & 0xFF) / 255 }
        return max(abs(c.redComponent - part(16)), abs(c.greenComponent - part(8)), abs(c.blueComponent - part(0)))
    }

    // inked says something other than the page color is drawn at x and y.
    func inked(x: CGFloat, y: CGFloat) -> Bool {
        distance(x: x, y: y, from: Self.value(Palette.page)) > 0.08
    }

    // headRule returns the top of the first column head rule under y: the first line in the
    // control edge color across track A, from 6 inside the block to 270.
    func headRule(below y: CGFloat) -> CGFloat? {
        let edge = Self.value(Palette.controlEdge)
        return stride(from: y, to: rep.size.height, by: 0.5).first { line in
            stride(from: 30, through: 270, by: 20).allSatisfy { distance(x: $0, y: line, from: edge) < 0.06 }
        }
    }

    // trackB returns where the first ink falls in the head label over the rule at y, read from
    // 30 before b and on, so it is where track B's label starts.
    func trackB(rule y: CGFloat, near b: CGFloat) -> CGFloat? {
        stride(from: b - 30, to: b + 30, by: 0.5).first { x in
            stride(from: y - 21, to: y - 8, by: 0.5).contains { inked(x: x, y: $0) }
        }
    }

    // clearEnd says nothing is drawn on the line at y in the page's last 24 points.
    func clearEnd(y: CGFloat) -> Bool {
        !stride(from: width - 23.5, to: width, by: 0.5).contains { inked(x: $0, y: y) }
    }
}

extension ViewTests {
    // PageFillTests pin that a page's block fills the page past the default width and keeps its
    // tracks at the default width.
    @MainActor
    @Suite
    struct PageFillTests {
        // search hosts the Search page with the demo answer for terraform at width.
        func search(_ width: CGFloat, check: (PageInk) throws -> Void) async throws {
            let dir = try demoDir()
            defer { try? FileManager.default.removeItem(at: dir) }
            let core = try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(MemorySecrets()))
            let model = SearchModel(core: core, delay: .milliseconds(1), opener: Opened().open)
            await model.ask("terraform")
            try #require(!model.people.isEmpty)
            let hosted = host(SearchPage(model: model, openPerson: { _ in }), size: NSSize(width: width, height: 1000))
            defer { hosted.window.close() }
            await hosted.steady()
            let rep = try hosted.render()
            try check(PageInk(rep: rep, width: width))
            hosted.expectUntouched()
        }

        // person hosts the person page for the core's person fixture at width.
        func person(_ width: CGFloat, check: (PageInk) throws -> Void) async throws {
            let detail: PersonDetail = try Core.decode(fixture("person"))
            let risk = PersonRisk(try Core.decode(fixture("departure")))
            let model = SearchModel(core: nil, opener: { _ in true })
            let page = PersonPage(person: detail, risk: risk, openLink: { model.openLink($0) })
            let hosted = host(page, size: NSSize(width: width, height: 1000))
            defer { hosted.window.close() }
            await hosted.steady()
            let rep = try hosted.render()
            try check(PageInk(rep: rep, width: width))
            hosted.expectUntouched()
        }

        // fills checks the column head rule reaches 30 from the trailing edge, nothing on its
        // line falls in the last 24, and track B's label starts at b.
        func fills(_ ink: PageInk, b: CGFloat) throws {
            let rule = try #require(ink.headRule(below: 60), "no column head rule")
            #expect(ink.inked(x: ink.width - 30, y: rule), "rule at \(rule) stops short of \(ink.width - 30)")
            #expect(ink.clearEnd(y: rule), "ink in the last 24 on the rule at \(rule)")
            let start = try #require(ink.trackB(rule: rule, near: b), "no head label near \(b)")
            #expect(start >= b && start < b + 2, "track B starts at \(start), want \(b)")
        }

        // Test 0: Search at 1750 wide, the owner's 1950-point window less the sidebar, fills to
        // 24 from its trailing edge and starts track B at 595.
        @Test func searchFillsWide() async throws {
            try await search(1750) { try fills($0, b: 595) }
        }

        // Test 1: A person at 1489 wide, the owner's 1905-point window less the sidebar and the
        // list pane, fills to 24 from its trailing edge and starts track B at 670.
        @Test func personFillsWide() async throws {
            try await person(1489) { try fills($0, b: 670) }
        }

        // Test 2: Search at its default width of 900 starts track B at 312, as before.
        @Test func searchDefault() async throws {
            try await search(900) { try fills($0, b: 312) }
        }

        // Test 3: A person at the default width of 684 starts track B at 312, as before.
        @Test func personDefault() async throws {
            try await person(684) { try fills($0, b: 312) }
        }

        // Test 4: No view in the app's sources caps its block at 900 wide.
        @Test func noCap() throws {
            let sources = repoRoot.appendingPathComponent("mac/Sources")
            let files = FileManager.default.enumerator(at: sources, includingPropertiesForKeys: nil)?
                .compactMap { $0 as? URL }.filter { $0.pathExtension == "swift" } ?? []
            #expect(!files.isEmpty)
            for file in files {
                let text = try String(contentsOf: file, encoding: .utf8)
                #expect(!text.contains("maxWidth: 900"), "\(file.lastPathComponent)")
            }
        }
    }
}
