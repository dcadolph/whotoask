import AppKit
import SwiftUI
import Testing
import Vision

@testable import WhoToAsk
@testable import WhoToAskKit

// ListRow is one row of the source list as it is drawn.
struct ListRow {
    // title is the source's title.
    let title: String
    // state is the state written under the title, such as "Set up".
    let state: String
    // frame is where the title is drawn, in view points from the top left.
    let frame: NSRect

    // label is the title and the state, such as "Slack, Set up".
    var label: String { "\(title), \(state)" }
}

// Seen is one line of text recognized in the rendered window.
struct Seen {
    // text is what the line says.
    let text: String
    // frame is where the line is drawn, in view points from the top left.
    let frame: NSRect
    // place finds where part of the line is drawn, in view points from the top left.
    var place: (Range<String.Index>) -> NSRect? = { _ in nil }

    // frame returns where words, read without case, are drawn in the line, nil when the line
    // does not hold them.
    func frame(of words: String) -> NSRect? {
        guard let range = text.range(of: words, options: .caseInsensitive) else { return nil }
        return place(range)
    }
}

// Ink counts the colored ink in one place of the rendered window.
struct Ink {
    // orange is how many points carry the orange of a Needs note.
    let orange: Int
    // green is how many points carry the green of Set up.
    let green: Int
}

// Box is where a box drawn on the Sources tab sits, in view points from the top left, measured
// from the ink it draws.
struct Box: Equatable, CustomStringConvertible {
    // minX is the left edge.
    let minX: CGFloat
    // maxX is the right edge.
    let maxX: CGFloat
    // top is the top edge.
    let top: CGFloat

    // description reads the box for a failing check.
    var description: String { "x \(minX) to \(maxX), top \(top)" }
}

// paper returns how light rep is at x and y, in view points from the top left, laid on white as
// the light window shows it, from zero for black to one for white. The source list's box and its
// picked row are translucent, so their color alone says nothing.
func paper(_ rep: NSBitmapImageRep, x: CGFloat, y: CGFloat) -> CGFloat {
    let scale = CGFloat(rep.pixelsWide) / rep.size.width
    guard let c = rep.colorAt(x: Int(x * scale), y: Int(y * scale))?.usingColorSpace(.sRGB) else { return 1 }
    let gray = (c.redComponent + c.greenComponent + c.blueComponent) / 3
    return 1 - c.alphaComponent * (1 - gray)
}

// SourcesTab is the real settings window hosted on its Sources tab.
@MainActor
struct SourcesTab {
    // hosted is the settings window in its fence.
    let hosted: Hosted<SettingsView>
    // model is the settings the window shows.
    let model: SettingsModel
    // dir is the data directory, removed by close.
    let dir: URL

    // open hosts the settings window on its Sources tab at its own size, over secrets and places,
    // with refresh as the data directory's record of past runs when given. A hosted window has no
    // toolbar to hold the tab buttons, so the tab is picked as it opens.
    static func open(_ secrets: MemorySecrets, _ places: MemoryPlaces, refresh: String? = nil) throws -> SourcesTab {
        let dir = tempDir("whotoask-view")
        if let refresh {
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            try refresh.write(to: dir.appendingPathComponent("refresh.json"), atomically: true, encoding: .utf8)
        }
        let defaults = try #require(UserDefaults(suiteName: "whotoask-view-\(UUID().uuidString)"))
        let core = CoreMemorySecrets(secrets)
        let model = SettingsModel(
            dir: dir, open: { try Core.open(dir: dir, key: "", secrets: core) },
            secrets: secrets, places: places, defaults: defaults
        )
        let view = SettingsView(model: model, themes: ThemeStore(defaults: defaults), tab: .sources)
        let hosted = host(view, size: NSSize(width: 640, height: 600))
        return SourcesTab(hosted: hosted, model: model, dir: dir)
    }

    // seen recognizes the text drawn inside rect, in view points from the top left, with where
    // each line is drawn.
    func seen(in rect: NSRect) throws -> [Seen] {
        let rep = try hosted.render()
        let scale = CGFloat(rep.pixelsWide) / rep.size.width
        let full = try #require(rep.cgImage)
        let crop = try #require(full.cropping(to: CGRect(
            x: rect.minX * scale, y: rect.minY * scale, width: rect.width * scale, height: rect.height * scale
        )))
        // The list's box is translucent, so the crop is laid on white, as the window shows it,
        // before the text is read.
        let context = try #require(CGContext(
            data: nil, width: crop.width, height: crop.height, bitsPerComponent: 8, bytesPerRow: 0,
            space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue
        ))
        let whole = CGRect(x: 0, y: 0, width: crop.width, height: crop.height)
        context.setFillColor(.white)
        context.fill(whole)
        context.draw(crop, in: whole)
        let flat = try #require(context.makeImage())
        let request = VNRecognizeTextRequest()
        request.recognitionLevel = .accurate
        request.usesLanguageCorrection = false
        try VNImageRequestHandler(cgImage: flat).perform([request])
        func view(_ box: CGRect) -> NSRect {
            NSRect(x: rect.minX + box.minX * rect.width, y: rect.minY + (1 - box.maxY) * rect.height,
                   width: box.width * rect.width, height: box.height * rect.height)
        }
        return (request.results ?? []).compactMap { result in
            guard let candidate = result.topCandidates(1).first else { return nil }
            return Seen(text: candidate.string, frame: view(result.boundingBox)) { range in
                (try? candidate.boundingBox(for: range)).map { view($0.boundingBox) }
            }
        }
    }

    // listArea is the window area the source list is drawn in.
    static let listArea = NSRect(x: 0, y: 0, width: SourcesGrid.edge + SourcesGrid.list + 8, height: 600)

    // states are the words a row can say under its title.
    static let states = ["Not set up", "Set up", "Needs sign-in", "Needs a repository", "Needs a project", "Needs a space"]

    // rows are the source list's rows as drawn, top to bottom: each source's title and the state
    // written under it. A glyph read as a letter before the state is left out, and the state is
    // matched without case, since the reader takes the i of sign-in for a capital.
    func rows() throws -> [ListRow] {
        let seen = try seen(in: Self.listArea)
        return SourceCard.all.compactMap { card in
            guard let title = seen.first(where: { $0.text == card.title }) else { return nil }
            let under = seen.filter {
                $0.frame.minY > title.frame.minY + 4 && $0.frame.minY < title.frame.maxY + 12
                    && $0.frame.maxX > title.frame.minX + 8
            }.first
            let text = under?.text ?? ""
            let state = Self.states.filter { text.lowercased().hasSuffix($0.lowercased()) }
                .max { $0.count < $1.count } ?? text
            return ListRow(title: card.title, state: state, frame: title.frame)
        }.sorted { $0.frame.minY < $1.frame.minY }
    }

    // labels are the source list's row labels, top to bottom.
    func labels() throws -> [String] {
        try rows().map(\.label)
    }

    // row is the row for the source titled title.
    func row(_ title: String) throws -> ListRow {
        let rows = try rows()
        return try #require(rows.first { $0.title == title }, "no row \(title) in \(rows.map(\.label))")
    }

    // rowBand is the band of the window a row's fill covers, from the list's inside edges, in
    // window points as accessibility and the ink count use them.
    func rowBand(_ row: ListRow) -> NSRect {
        let height = hosted.view.bounds.height
        let top = row.frame.minY - 6
        let bottom = row.frame.maxY + 18
        return NSRect(x: SourcesGrid.edge + 6, y: height - bottom, width: SourcesGrid.list - 12, height: bottom - top)
    }

    // selected are the titles of the rows drawn filled as picked: darker at the row's leading
    // inset, where only the fill is drawn, than the list's own box.
    func selected() throws -> [String] {
        let rep = try hosted.render()
        let rows = try rows()
        let shades = rows.map { paper(rep, x: SourcesGrid.edge + 9, y: $0.frame.midY + 6) }
        guard let lightest = shades.max() else { return [] }
        return zip(rows, shades).filter { $0.1 < lightest - 0.02 }.map(\.0.title)
    }

    // pick shows the source titled title and waits for its card, which the list then shows filled
    // as the one picked. A hosted window takes no clicks and SwiftUI gives it no accessibility
    // tree to press through, so the pick goes through the model the rows set, and arrowsMoveThePick
    // checks the keys.
    func pick(_ title: String) throws {
        model.source = title
        settle(0.2)
        #expect(try selected() == [title], "picked \(title)")
    }

    // wordsEdge is where a row's state words start, in view points from the left, read from the
    // ink of the line under its title: from just left of the mark slot, the first run of ink is
    // the mark and the next is the words. Ink is read, not recognized text, since the reader's
    // box for part of a line drifts by a few points. It is nil when the line holds no second run.
    func wordsEdge(_ row: ListRow) throws -> CGFloat? {
        let rep = try hosted.render()
        let scale = CGFloat(rep.pixelsWide) / rep.size.width
        let from = SourcesGrid.edge + 6 + 8 + 22 + 8 - 3
        let to = SourcesGrid.edge + SourcesGrid.list - 6
        let top = row.frame.maxY + 2
        let bottom = row.frame.maxY + 12
        let ground = paper(rep, x: SourcesGrid.edge + 9, y: row.frame.midY + 6)
        func inked(_ px: Int) -> Bool {
            stride(from: top, to: bottom, by: 1 / scale).contains {
                abs(paper(rep, x: CGFloat(px) / scale, y: $0) - ground) > 0.15
            }
        }
        var runs = 0
        var gap = true
        for px in Int(from * scale)..<Int(to * scale) {
            let ink = inked(px)
            if ink, gap {
                runs += 1
                if runs == 2 { return CGFloat(px) / scale }
            }
            gap = !ink
        }
        return nil
    }

    // inkStart is where a recognized line's first ink is drawn, in view points from the left,
    // read across the line's height from a little left of the reader's box, since the reader's
    // box drifts by a couple of points from the ink.
    func inkStart(_ seen: Seen) throws -> CGFloat {
        let rep = try hosted.render()
        let scale = CGFloat(rep.pixelsWide) / rep.size.width
        let ground = paper(rep, x: seen.frame.minX - 10, y: seen.frame.midY)
        let from = Int((seen.frame.minX - 8) * scale)
        let to = Int((seen.frame.minX + 12) * scale)
        for px in from..<to {
            let x = CGFloat(px) / scale
            if stride(from: seen.frame.minY, to: seen.frame.maxY, by: 1 / scale).contains(where: {
                abs(paper(rep, x: x, y: $0) - ground) > 0.15
            }) {
                return x
            }
        }
        Issue.record("no ink near \(seen.text)")
        return seen.frame.minX
    }

    // inkHeight is how tall a recognized line's ink is, from its tallest letter's top to its
    // lowest descender, in view points. The reader's box pads lines unevenly, and ink does not.
    func inkHeight(_ seen: Seen) throws -> CGFloat {
        let rep = try hosted.render()
        let scale = CGFloat(rep.pixelsWide) / rep.size.width
        let ground = paper(rep, x: seen.frame.minX - 4, y: seen.frame.midY)
        let rows = stride(from: seen.frame.minY - 2, to: seen.frame.maxY + 2, by: 1 / scale).filter { y in
            stride(from: seen.frame.minX, to: seen.frame.maxX, by: 1 / scale).contains {
                abs(paper(rep, x: $0, y: y) - ground) > 0.15
            }
        }
        guard let top = rows.first, let bottom = rows.last else { return 0 }
        return bottom - top
    }

    // ink counts the orange and green ink inside rect, in window points. The bounds take both the
    // light marks, #C25A00 and #248A3D, and the brighter dark ones.
    func ink(in rect: NSRect) throws -> Ink {
        let rep = try hosted.render()
        let scale = CGFloat(rep.pixelsWide) / rep.size.width
        let height = rep.size.height
        var orange = 0
        var green = 0
        for y in stride(from: height - rect.maxY, to: height - rect.minY, by: 1) {
            for x in stride(from: rect.minX, to: rect.maxX, by: 1) {
                guard let color = rep.colorAt(x: Int(x * scale), y: Int(y * scale))?
                    .usingColorSpace(.sRGB), color.alphaComponent > 0.5 else { continue }
                let (r, g, b) = (color.redComponent, color.greenComponent, color.blueComponent)
                if r > 0.7, g > 0.28, g < 0.75, b < 0.3, r - g > 0.25 { orange += 1 }
                if g > 0.45, r < 0.45, b < 0.5, g - r > 0.25 { green += 1 }
            }
        }
        return Ink(orange: orange, green: green)
    }

    // cardArea is the window area right of the source list, where the picked card, its footer, and
    // anything that would sit above it are drawn.
    func cardArea() -> NSRect {
        let left = SourcesGrid.edge + SourcesGrid.list + 8
        let bounds = hosted.view.bounds
        return NSRect(x: left, y: bounds.minY, width: bounds.maxX - left, height: bounds.height)
    }

    // boxes measures the source list's box and the card's box from the ink the light window draws:
    // each top is the first ink down a column through the box, and the two boxes are the two
    // runs of ink across a line just under the lower top.
    func boxes() throws -> (list: Box, card: Box) {
        let rep = try hosted.render()
        let scale = CGFloat(rep.pixelsWide) / rep.size.width
        func drawn(_ x: Int, _ y: Int) -> Bool {
            paper(rep, x: CGFloat(x) / scale, y: CGFloat(y) / scale) < 0.985
        }
        func top(_ x: CGFloat) throws -> CGFloat {
            let px = Int(x * scale)
            let y = try #require((0..<rep.pixelsHigh).first { drawn(px, $0) }, "no ink down x \(x)")
            return CGFloat(y) / scale
        }
        let listTop = try top(124)
        let cardTop = try top(418)
        let py = Int((max(listTop, cardTop) + 14) * scale)
        var runs: [(Int, Int)] = []
        for x in 0..<rep.pixelsWide where drawn(x, py) {
            if let last = runs.last, x - last.1 <= Int(12 * scale) {
                runs[runs.count - 1].1 = x
            } else {
                runs.append((x, x))
            }
        }
        try #require(runs.count == 2, "runs \(runs.map { ($0.0 / 2, $0.1 / 2) }) across y \(py / 2)")
        let point = { (px: Int) in CGFloat(px) / scale }
        return (Box(minX: point(runs[0].0), maxX: point(runs[0].1 + 1), top: listTop),
                Box(minX: point(runs[1].0), maxX: point(runs[1].1 + 1), top: cardTop))
    }

    // isOn reports whether the button whose title starts with title is drawn on, from the
    // darkest point of its title: SwiftUI draws the card's buttons itself, so no AppKit button
    // says it, and an off button's title is drawn faint. It is nil when no such title is drawn.
    func isOn(_ title: String) throws -> Bool? {
        guard let seen = try seen(in: cardArea()).first(where: { $0.text.hasPrefix(title) }) else { return nil }
        let rep = try hosted.render()
        var darkest: CGFloat = 1
        for y in stride(from: seen.frame.minY, to: seen.frame.maxY, by: 0.5) {
            for x in stride(from: seen.frame.minX, to: seen.frame.maxX, by: 0.5) {
                darkest = min(darkest, paper(rep, x: x, y: y))
            }
        }
        return darkest < 0.45
    }

    // darkest is how dark the darkest point of the first line in the card area starting with
    // text is drawn, laid on white, from zero for black to one for white. It is nil when no such
    // line is drawn.
    func darkest(_ text: String) throws -> CGFloat? {
        guard let seen = try seen(in: cardArea()).first(where: { $0.text.hasPrefix(text) }) else { return nil }
        let rep = try hosted.render()
        var darkest: CGFloat = 1
        for y in stride(from: seen.frame.minY, to: seen.frame.maxY, by: 0.5) {
            for x in stride(from: seen.frame.minX, to: seen.frame.maxX, by: 0.5) {
                darkest = min(darkest, paper(rep, x: x, y: y))
            }
        }
        return darkest
    }

    // darkest(in:) is how dark the darkest point inside an empty field is drawn, laid on white,
    // from zero for black to one for white: the darkness of its prompt, which a faint prompt
    // keeps too light for the text reader to find.
    func darkest(in field: NSTextField) throws -> CGFloat {
        let rep = try hosted.render()
        let box = field.convert(field.bounds, to: nil).insetBy(dx: 1, dy: 1)
        let height = hosted.view.bounds.height
        var darkest: CGFloat = 1
        for y in stride(from: height - box.maxY, to: height - box.minY, by: 0.5) {
            for x in stride(from: box.minX, to: box.maxX, by: 0.5) {
                darkest = min(darkest, paper(rep, x: x, y: y))
            }
        }
        return darkest
    }

    // rules are the heights, in view points from the top, of the lines drawn the whole way across
    // from x to x plus width: a rule between a card's rows, or the divider over the outcome strip.
    // A line counts when nearly every point across it is darker than the paper just above it.
    func rules(x: CGFloat, width: CGFloat) throws -> [CGFloat] {
        let rep = try hosted.render()
        let scale = CGFloat(rep.pixelsWide) / rep.size.width
        let wide = rep.pixelsWide
        let high = rep.pixelsHigh
        // The bitmap is drawn into one of known layout, so each point is read as bytes.
        var bytes = [UInt8](repeating: 0, count: wide * high * 4)
        let space = CGColorSpace(name: CGColorSpace.sRGB)!
        try bytes.withUnsafeMutableBytes { raw in
            let context = try #require(CGContext(
                data: raw.baseAddress, width: wide, height: high, bitsPerComponent: 8, bytesPerRow: wide * 4,
                space: space, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue))
            context.setFillColor(.white)
            context.fill(CGRect(x: 0, y: 0, width: wide, height: high))
            context.draw(try #require(rep.cgImage), in: CGRect(x: 0, y: 0, width: wide, height: high))
        }
        func light(_ px: Int, _ py: Int) -> Int {
            let i = (py * wide + px) * 4
            return Int(bytes[i]) + Int(bytes[i + 1]) + Int(bytes[i + 2])
        }
        let from = Int(x * scale)
        let to = min(wide, Int((x + width) * scale))
        let gap = Int(2 * scale)
        var found: [CGFloat] = []
        for py in gap..<high {
            var darker = 0
            for px in from..<to where light(px, py) < light(px, py - gap) - 15 {
                darker += 1
            }
            let y = CGFloat(py) / scale
            if darker * 100 >= (to - from) * 95, found.last.map({ y - $0 > 2 }) ?? true {
                found.append(y)
            }
        }
        return found
    }

    // fields are the editable text fields the picked card shows, top to bottom.
    func fields() -> [NSTextField] {
        views(hosted.view, NSTextField.self)
            .filter(\.isEditable)
            .sorted { $0.convert($0.bounds, to: nil).maxY > $1.convert($1.bounds, to: nil).maxY }
    }

    // focus puts the cursor in field and waits until it stays there, since the source list takes
    // the focus as it shows and may do so a beat after the window opens. It reports whether the
    // field holds the cursor.
    func focus(_ field: NSTextField) -> Bool {
        for _ in 0..<10 {
            _ = hosted.window.makeFirstResponder(field)
            settle(0.1)
            if field.currentEditor() != nil { return true }
        }
        return false
    }

    // close takes the window down and removes the data directory.
    func close() {
        hosted.window.close()
        try? FileManager.default.removeItem(at: dir)
    }
}

// views returns every view of type under root, root included, in depth-first order.
@MainActor
func views<T: NSView>(_ root: NSView, _ type: T.Type) -> [T] {
    var found: [T] = []
    func walk(_ view: NSView) {
        if let match = view as? T { found.append(match) }
        view.subviews.forEach(walk)
    }
    walk(root)
    return found
}


// everything returns secrets, scopes, and places that set up every source.
func everything() throws -> (MemorySecrets, MemoryPlaces) {
    let secrets = MemorySecrets()
    for name in SourceCard.stored {
        secrets.values[name] = "value"
    }
    var scopes = Scopes()
    scopes.githubRepos = "acme/billing"
    scopes.jiraProjects = "PAY"
    scopes.confluenceSpaces = "ENG"
    try scopes.save(secrets)
    let places = MemoryPlaces()
    places.urls[.csv] = URL(fileURLWithPath: "/nowhere/org.csv")
    return (secrets, places)
}

// teamsIDs are a tenant and a client ID as an admin sends them.
let teamsIDs = [SecretName.teamsTenant: "contoso.onmicrosoft.com",
                SecretName.teamsClientID: "0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0"]

// refusedRead is a data directory's record of a Teams read Microsoft refused for its sign-in, as
// the engine words it, made at a time before any test runs.
let refusedRead = #"{"teams":{"teams":{"flags":[],"attempted_at":"2026-12-07T10:00:00Z","error":"#
    + #""source rejected the request: Microsoft refused the Teams sign-in (invalid_grant AADSTS700082). "#
    + #"Sign in again with whotoask connect teams, or with Sign In on the Microsoft Teams card"}}}"#

// refusal answers Microsoft's sign-in page with a refusal for want of consent.
@MainActor
func refusal(_ page: URL) -> URL? {
    let state = URLComponents(url: page, resolvingAgainstBaseURL: false)?.queryItems?
        .first { $0.name == "state" }?.value ?? ""
    var parts = URLComponents(url: Core.teamsRedirect, resolvingAgainstBaseURL: false)!
    parts.queryItems = [URLQueryItem(name: "error", value: "access_denied"),
                        URLQueryItem(name: "error_description", value: "AADSTS65004: User declined to consent."),
                        URLQueryItem(name: "state", value: state)]
    return parts.url
}

extension ViewTests {
    // SourcesTabTests check the Sources tab in the real settings window: the source list, the
    // state under each source, the grid the list and card share, typed site addresses, and the
    // Microsoft Teams card.
    @MainActor
    @Suite
    struct SourcesTabTests {
        // Test 0: The source list shows every source in order, Folders and files first, each row
        // with its whole title and its state, inside the list and one under another at an even
        // pitch, the first one picked, and nothing reaches the screen.
        @Test func listShowsEverySource() throws {
            let tab = try SourcesTab.open(MemorySecrets(), MemoryPlaces())
            defer { tab.close() }
            let titles = SourceCard.all.map(\.title)
            #expect(titles.first == "Folders and files")
            #expect(try tab.labels() == titles.map { "\($0), Not set up" })
            #expect(try tab.selected() == ["Folders and files"])
            let rows = try tab.rows()
            let list = NSRect(x: SourcesGrid.edge, y: 0, width: SourcesGrid.list, height: tab.hosted.view.bounds.height)
            let pitch = rows[1].frame.minY - rows[0].frame.minY
            for (above, below) in zip(rows, rows.dropFirst()) {
                #expect(above.frame.maxY < below.frame.minY, "\(above.label) overlaps \(below.label)")
                #expect(abs(above.frame.minX - below.frame.minX) < 4, "\(above.label) and \(below.label) start apart")
                #expect(abs(below.frame.minY - above.frame.minY - pitch) < 2, "\(below.label) breaks the row pitch")
            }
            for row in rows {
                #expect(list.contains(row.frame), "\(row.label) at \(row.frame) leaves the list")
            }
            #expect(tab.hosted.window.fenced == ["makeKeyAndOrderFront"])
            #expect(!tab.hosted.window.isVisible)
            #expect(!NSApp.isActive)
        }

        // Test 1: Each row says its source's state under its title, with a green mark for set up,
        // an orange one for a source that needs something, and a gray circle for one not set up,
        // so every state's words start on one edge. GitHub, Jira, and Confluence with their secrets
        // and nothing to read say what to add, Microsoft Teams with both IDs and no sign-in says it
        // needs one, and no state shows anywhere right of the list, where a badge over the card
        // once sat.
        @Test func statesInTheList() throws {
            let secrets = MemorySecrets()
            for name in SourceCard.entered where name != SecretName.pagerdutyToken {
                secrets.values[name] = teamsIDs[name] ?? "value"
            }
            let places = MemoryPlaces()
            places.urls[.csv] = URL(fileURLWithPath: "/nowhere/org.csv")
            let tab = try SourcesTab.open(secrets, places)
            defer { tab.close() }
            #expect(try tab.labels() == [
                "Folders and files, Set up", "Slack, Set up", "Microsoft Teams, Needs sign-in",
                "GitHub, Needs a repository", "Jira, Needs a project", "Confluence, Needs a space",
                "PagerDuty, Not set up",
            ])
            let wants: [(String, CardState)] = [
                ("Folders and files", .setUp), ("Slack", .setUp), ("Microsoft Teams", .needs("Needs sign-in")),
                ("GitHub", .needs("Needs a repository")), ("Jira", .needs("Needs a project")),
                ("Confluence", .needs("Needs a space")), ("PagerDuty", .notSetUp),
            ]
            let edges = try tab.rows().compactMap { try tab.wordsEdge($0) }
            #expect(edges.count == SourceCard.all.count, "\(edges)")
            for edge in edges {
                #expect(abs(edge - edges[0]) < 1.5, "state words start at \(edges)")
            }
            for (title, want) in wants {
                try tab.pick(title)
                #expect(tab.model.state(of: SourceCard.pick(title)) == want, "\(title)")
                // The picked row is drawn on its fill, so its mark is read with another picked.
                try tab.pick(title == "Folders and files" ? "Slack" : "Folders and files")
                let mark = try tab.ink(in: tab.rowBand(try tab.row(title)))
                switch want {
                case .setUp: #expect(mark.green > 10 && mark.orange == 0, "\(title) \(mark)")
                case .needs: #expect(mark.orange > 10 && mark.green == 0, "\(title) \(mark)")
                case .notSetUp: #expect(mark.orange == 0 && mark.green == 0, "\(title) \(mark)")
                }
                let beside = try tab.ink(in: tab.cardArea())
                #expect(beside.orange == 0 && beside.green == 0, "\(title) shows a state beside the list: \(beside)")
            }
            tab.model.scopes.githubRepos = "acme/billing"
            tab.model.scopes.jiraProjects = "PAY"
            tab.model.scopes.confluenceSpaces = "ENG"
            settle(0.2)
            #expect(try tab.labels() == [
                "Folders and files, Set up", "Slack, Set up", "Microsoft Teams, Needs sign-in", "GitHub, Set up",
                "Jira, Set up", "Confluence, Set up", "PagerDuty, Not set up",
            ])
            let jira = try tab.ink(in: tab.rowBand(try tab.row("Jira")))
            #expect(jira.green > 10 && jira.orange == 0, "Jira \(jira)")
        }

        // Test 2: A site address typed and not saved is still there after switching to another
        // source and back, and a typed token is not.
        @Test func typedSiteAddressStays() throws {
            let tab = try SourcesTab.open(MemorySecrets(), MemoryPlaces())
            defer { tab.close() }
            #expect(SourceCard.pick("Jira").secrets.first == SecretName.jiraURL)
            try tab.pick("Jira")
            let site = try #require(tab.fields().first { !($0 is NSSecureTextField) })
            #expect(tab.focus(site))
            tab.hosted.type("acme.atlassian.net")
            let token = try #require(tab.fields().first { $0 is NSSecureTextField })
            #expect(tab.focus(token))
            tab.hosted.type("secret")
            try tab.pick("Slack")
            try tab.pick("Jira")
            let again = try #require(tab.fields().first { !($0 is NSSecureTextField) })
            #expect(again.stringValue == "acme.atlassian.net")
            #expect(tab.fields().first { $0 is NSSecureTextField }?.stringValue == "")
            #expect(tab.model.saved.isEmpty, "nothing is saved until Save")
        }

        // Test 3: The list and the card share their top edge, and the card's left, right, and top
        // edges and the list's are the same for every source with nothing set up, with everything
        // set up, and in every state of the Microsoft Teams card. The outcome strip starts on the
        // list's left edge, where every other tab's cards start.
        @Test func oneGrid() async throws {
            var seen: [(String, Box, Box)] = []
            func measure(_ tab: SourcesTab, _ name: String) throws {
                let (list, card) = try tab.boxes()
                seen.append((name, list, card))
            }
            let empty = try SourcesTab.open(MemorySecrets(), MemoryPlaces())
            for card in SourceCard.all {
                try empty.pick(card.title)
                try measure(empty, "\(card.title), nothing set up")
            }
            empty.close()
            let (secrets, places) = try everything()
            let full = try SourcesTab.open(secrets, places)
            for card in SourceCard.all {
                try full.pick(card.title)
                try measure(full, "\(card.title), everything set up")
            }
            await full.model.refresh()
            settle(0.3)
            let height = full.hosted.view.bounds.height
            let strip = try full.seen(in: NSRect(x: 0, y: height - 80, width: 640, height: 80))
            let line = try #require(strip.first { $0.text.hasPrefix("Nothing to refresh yet") }, "\(strip.map(\.text))")
            #expect(abs(line.frame.minX - SourcesGrid.edge) < 2, "the strip starts at \(line.frame.minX)")
            full.close()
            let ids = MemorySecrets()
            ids.values = teamsIDs
            let needs = try SourcesTab.open(ids, MemoryPlaces())
            defer { needs.close() }
            try needs.pick("Microsoft Teams")
            try measure(needs, "Teams needs sign-in")
            await needs.model.signInToTeams(tenant: "", clientID: "", authenticate: refusal)
            settle(0.2)
            #expect(needs.model.teamsTrouble == .consent("access_denied AADSTS65004"))
            try measure(needs, "Teams consent refused")

            let (_, list, card) = try #require(seen.first)
            #expect(list.top == card.top, "list \(list), card \(card)")
            #expect(list.minX == SourcesGrid.edge, "list \(list)")
            for (name, otherList, otherCard) in seen {
                #expect(otherList == list, "\(name): list \(otherList), first \(list)")
                #expect(otherCard == card, "\(name): card \(otherCard), first \(card)")
            }
        }

        // Test 4: Until a sign-in is stored the Microsoft Teams card asks for the admin's two IDs
        // in plain fields, with Copy Request above them and Sign In off until both are in, and says
        // where the IDs come from under the card. Once one is stored the IDs are read-only text
        // and the card holds Sign Out and says where the sign-in lives. Neither says signed in or
        // not in words, since the list row says it.
        @Test func teamsCard() throws {
            let tab = try SourcesTab.open(MemorySecrets(), MemoryPlaces())
            defer { tab.close() }
            try tab.pick("Microsoft Teams")
            let fields = tab.fields()
            #expect(fields.count == 2)
            #expect(fields.allSatisfy { !($0 is NSSecureTextField) })
            #expect(fields.map { $0.placeholderString ?? $0.placeholderAttributedString?.string ?? "" }
                == ["Directory (tenant) ID", "Application (client) ID"])
            let out = try lines(try tab.hosted.render())
            for text in ["Ask your admin for the two IDs", "Copy Request", "Tenant ID", "Client ID",
                         "Microsoft account", "Sign In", "Neither ID is a secret."] {
                #expect(count(text, in: out) == 1, "\(text) in \(out)")
            }
            for text in ["Sign Out", "Copy Details", "90 days", "admin registers"] {
                #expect(count(text, in: out) == 0, "\(text) in \(out)")
            }
            #expect(!out.contains { $0.lowercased().contains("signed in") }, "\(out)")
            #expect(try tab.isOn("Sign In") == false)
            #expect(try tab.isOn("Copy Request") == true)
            // Prompts are drawn fainter than the labels and values beside them. A Mac text field
            // draws its prompt in the system's placeholder gray whatever style SwiftUI asks for.
            let label = try #require(try tab.darkest("Tenant ID"))
            let prompt = try tab.darkest(in: try #require(fields.first))
            #expect(label < 0.3 && prompt > 0.45, "label \(label), prompt \(prompt)")

            let signedIn = MemorySecrets()
            signedIn.values = teamsIDs.merging([SecretName.teamsRefreshToken: "r"]) { a, _ in a }
            let done = try SourcesTab.open(signedIn, MemoryPlaces())
            defer { done.close() }
            try done.pick("Microsoft Teams")
            #expect(done.fields().isEmpty)
            let after = try lines(try done.hosted.render())
            for text in ["Tenant ID", "Client ID", "contoso.onmicrosoft.com", "Microsoft account", "Sign Out",
                         "WhoToAsk renews the sign-in each time it reads Teams.",
                         "After 90 days without a read, sign in again."] {
                #expect(after.joined(separator: " ").contains(text), "\(text) in \(after)")
            }
            for text in ["Sign In", "Copy Request", "Ask your admin", "Keychain"] {
                #expect(count(text, in: after) == 0, "\(text) in \(after)")
            }
            #expect(!after.contains { $0.lowercased().contains("signed in") }, "\(after)")
            #expect(try done.isOn("Sign Out") == true)
            #expect(try done.row("Microsoft Teams").label == "Microsoft Teams, Set up")
        }

        // Test 5: The Teams IDs save as typed, trimmed, so the row reads Needs sign-in and Sign In
        // turns on once both are in, and a window opened again shows them. Emptying a field forgets
        // its ID.
        @Test func teamsSavesAsTyped() throws {
            let secrets = MemorySecrets()
            let tab = try SourcesTab.open(secrets, MemoryPlaces())
            try tab.pick("Microsoft Teams")
            let tenant = try #require(tab.fields().first)
            #expect(tab.focus(tenant))
            tab.hosted.type(" contoso.onmicrosoft.com")
            #expect(secrets.values == [SecretName.teamsTenant: "contoso.onmicrosoft.com"])
            #expect(try tab.row("Microsoft Teams").label == "Microsoft Teams, Not set up")
            #expect(try tab.isOn("Sign In") == false)
            let client = try #require(tab.fields().last)
            #expect(tab.focus(client))
            tab.hosted.type("0f1e")
            #expect(secrets.values == [SecretName.teamsTenant: "contoso.onmicrosoft.com",
                                       SecretName.teamsClientID: "0f1e"])
            #expect(tab.model.saved == [SecretName.teamsTenant, SecretName.teamsClientID])
            // A half-typed client ID is saved but does not count, and a hint says what it is.
            #expect(try tab.row("Microsoft Teams").label == "Microsoft Teams, Not set up")
            #expect(try tab.isOn("Sign In") == false)
            var out = try lines(try tab.hosted.render())
            #expect(count("Use the 36-character ID on the Overview page.", in: out) == 1, "\(out)")
            #expect(count("Use a domain", in: out) == 0, "\(out)")
            let guid = teamsIDs[SecretName.teamsClientID]!
            tab.hosted.type(String(guid.dropFirst(4)))
            #expect(secrets.values[SecretName.teamsClientID] == guid)
            #expect(try tab.row("Microsoft Teams").label == "Microsoft Teams, Needs sign-in")
            #expect(try tab.isOn("Sign In") == true)
            out = try lines(try tab.hosted.render())
            #expect(count("36-character", in: out) == 0, "\(out)")
            tab.close()

            let again = try SourcesTab.open(secrets, MemoryPlaces())
            defer { again.close() }
            try again.pick("Microsoft Teams")
            #expect(again.fields().map(\.stringValue) == ["contoso.onmicrosoft.com", guid])
            #expect(try again.isOn("Sign In") == true)
            let field = try #require(again.fields().last)
            #expect(again.focus(field))
            field.currentEditor()?.selectAll(nil)
            again.hosted.press(.delete)
            #expect(secrets.values == [SecretName.teamsTenant: "contoso.onmicrosoft.com"])
            #expect(try again.row("Microsoft Teams").label == "Microsoft Teams, Not set up")
            #expect(try again.isOn("Sign In") == false)
        }

        // Test 6: A sign-in Microsoft refused shows a note under the account row: its title on the
        // rows' text edge with an orange glyph after it and Copy Details on the same line, and the
        // detail under it across the card. It puts no line in the outcome strip. A closed sign-in
        // shows a plain note with no glyph, and Copy Details, since Microsoft keeps a missing
        // consent or a redirect that does not match on its own page.
        @Test func teamsNote() async throws {
            let secrets = MemorySecrets()
            secrets.values = teamsIDs
            let tab = try SourcesTab.open(secrets, MemoryPlaces())
            defer { tab.close() }
            try tab.pick("Microsoft Teams")
            let before = try tab.ink(in: tab.cardArea())
            #expect(before.orange == 0)

            await tab.model.signInToTeams(tenant: "", clientID: "", authenticate: refusal)
            settle(0.2)
            #expect(tab.model.lines.isEmpty)
            var out = try lines(try tab.hosted.render())
            for text in ["Microsoft did not grant access", "has not granted", "Copy Details"] {
                #expect(count(text, in: out) == 1, "\(text) in \(out)")
            }
            let refused = try tab.ink(in: tab.cardArea())
            #expect(refused.orange > 10 && refused.orange < 400, "only the glyph is orange: \(refused)")
            let seen = try tab.seen(in: tab.cardArea())
            let account = try #require(seen.first { $0.text == "Microsoft account" })
            let title = try #require(seen.first { $0.text.hasPrefix("Microsoft did not grant access") })
            let copy = try #require(seen.first { $0.text == "Copy Details" })
            let detail = try #require(seen.first { $0.text.hasPrefix("Most often your admin") })
            let edge = try tab.inkStart(account)
            let titleEdge = try tab.inkStart(title)
            let detailEdge = try tab.inkStart(detail)
            #expect(abs(titleEdge - edge) < 1, "title at \(titleEdge), rows at \(edge)")
            #expect(abs(title.frame.midY - copy.frame.midY) < 3, "Copy Details sits off the title line")
            #expect(abs(detailEdge - edge) < 1, "detail at \(detailEdge), rows at \(edge)")
            #expect(detail.frame.minY > title.frame.maxY)
            #expect(detail.frame.maxX > copy.frame.minX, "the detail runs the card's width: \(detail.frame)")
            let glyph = try tab.ink(in: NSRect(
                x: title.frame.minX, y: tab.hosted.view.bounds.height - title.frame.maxY - 4,
                width: copy.frame.minX - title.frame.minX, height: title.frame.height + 8))
            #expect(glyph.orange > 10, "the glyph sits on the title line before Copy Details: \(glyph)")

            await tab.model.signInToTeams(tenant: "", clientID: "") { _ in nil }
            settle(0.2)
            #expect(tab.model.lines.isEmpty)
            #expect(tab.model.teamsTrouble == .closed)
            out = try lines(try tab.hosted.render())
            for text in ["Sign-in did not finish", "closed before Microsoft answered", "Copy Details"] {
                #expect(count(text, in: out) == 1, "\(text) in \(out)")
            }
            for text in ["Microsoft did not grant access"] {
                #expect(count(text, in: out) == 0, "\(text) in \(out)")
            }
            let closed = try tab.ink(in: tab.cardArea())
            #expect(closed.orange == 0, "a closed page is not a warning: \(closed)")
        }

        // Test 7: The list holds the keyboard focus as the tab shows, so Up and Down move the pick
        // through it and its fill, and stop at its ends.
        @Test func arrowsMoveThePick() throws {
            let tab = try SourcesTab.open(MemorySecrets(), MemoryPlaces())
            defer { tab.close() }
            #expect(try tab.selected() == ["Folders and files"])
            tab.hosted.press(.up)
            #expect(try tab.selected() == ["Folders and files"])
            tab.hosted.press(.down)
            tab.hosted.press(.down)
            #expect(try tab.selected() == ["Microsoft Teams"])
            #expect(tab.model.source == "Microsoft Teams")
            #expect(tab.fields().count == 2, "the Teams card shows")
            for _ in 0..<6 { tab.hosted.press(.down) }
            #expect(try tab.selected() == ["PagerDuty"])
            tab.hosted.press(.up)
            #expect(try tab.selected() == ["Confluence"])
        }

        // Test 8: A Teams read Microsoft refused for its stored sign-in, as when it ran out or the
        // admin revoked it, turns the row to Needs sign-in in orange and puts Sign In Again beside
        // Sign Out, and the card still shows no Copy Request or fields.
        @Test func expiredSignIn() async throws {
            let secrets = MemorySecrets()
            secrets.values = teamsIDs.merging([SecretName.teamsRefreshToken: "r"]) { a, _ in a }
            let tab = try SourcesTab.open(secrets, MemoryPlaces(), refresh: refusedRead)
            defer { tab.close() }
            await tab.model.loadStatus()
            try tab.pick("Microsoft Teams")
            #expect(try tab.row("Microsoft Teams").label == "Microsoft Teams, Needs sign-in")
            try tab.pick("Slack")
            let mark = try tab.ink(in: tab.rowBand(try tab.row("Microsoft Teams")))
            #expect(mark.orange > 10 && mark.green == 0, "\(mark)")
            try tab.pick("Microsoft Teams")
            #expect(try tab.isOn("Sign In Again") == true)
            #expect(try tab.isOn("Sign Out") == true)
            #expect(tab.fields().isEmpty)
            let out = try lines(try tab.hosted.render())
            for text in ["Copy Request", "Copy Details"] {
                #expect(count(text, in: out) == 0, "\(text) in \(out)")
            }
            await tab.model.signOutOfTeams()
            settle(0.2)
            #expect(try tab.isOn("Sign In Again") == nil)
            #expect(tab.fields().count == 2)
        }

        // Test 9: Both ID fields hold still while a sign-in runs, so its finish never overwrites
        // an edit, and Cancel in the outcome strip ends it and gives them back.
        @Test func fieldsHoldDuringSignIn() async throws {
            let secrets = MemorySecrets()
            secrets.values = teamsIDs
            let tab = try SourcesTab.open(secrets, MemoryPlaces())
            defer { tab.close() }
            try tab.pick("Microsoft Teams")
            let open = tab.fields()
            #expect(open.count == 2 && open.allSatisfy { $0.isEnabled })
            var waiting: CheckedContinuation<URL?, Never>?
            let run = Task {
                await tab.model.signInToTeams(tenant: "", clientID: "", authenticate: { _ in
                    await withCheckedContinuation { waiting = $0 }
                }, stop: {
                    waiting?.resume(returning: nil)
                    waiting = nil
                })
            }
            // The test waits by sleeping, not by spinning the run loop, since the sign-in runs on
            // the main actor and gets no turn while this test holds it.
            for _ in 0..<100 where waiting == nil {
                try await Task.sleep(for: .milliseconds(20))
            }
            // A sign-in that never reached its page would leave run waiting for good.
            guard waiting != nil else {
                run.cancel()
                Issue.record("the sign-in never opened its page")
                return
            }
            settle(0.2)
            let held = tab.fields()
            #expect(held.count == 2 && held.allSatisfy { !$0.isEnabled }, "\(held.map(\.isEnabled))")
            #expect(try tab.isOn("Cancel") == true)
            tab.model.cancel()
            #expect(await run.value == false)
            settle(0.2)
            let given = tab.fields()
            #expect(given.count == 2 && given.allSatisfy { $0.isEnabled })
            #expect(tab.model.teamsTrouble == nil)
        }

        // Test 10: Every row of every card is at least as tall as a row holding a button, so the
        // rules between rows fall at one pitch on each card, whatever the row holds.
        @Test func oneRowHeight() throws {
            let (secrets, places) = try everything()
            let full = try SourcesTab.open(secrets, places)
            defer { full.close() }
            let ids = MemorySecrets()
            ids.values = teamsIDs
            let teams = try SourcesTab.open(ids, MemoryPlaces())
            defer { teams.close() }
            var pitches: [(String, CGFloat)] = []
            for (tab, title) in [(full, "Folders and files"), (full, "Slack"), (full, "GitHub"), (full, "Jira"),
                                 (full, "Confluence"), (full, "PagerDuty"), (teams, "Microsoft Teams")] {
                try tab.pick(title)
                let (_, card) = try tab.boxes()
                let rules = try tab.rules(x: card.minX + 16, width: card.maxX - card.minX - 32)
                    .filter { $0 > card.top }
                for (above, below) in zip(rules, rules.dropFirst()) {
                    pitches.append(("\(title) at \(above)", below - above))
                }
            }
            #expect(pitches.count >= 8, "\(pitches)")
            let pitch = try #require(pitches.first).1
            for (name, other) in pitches {
                #expect(abs(other - pitch) < 1, "\(name): \(other), first \(pitch)")
            }
        }

        // Test 11: A divider sits over the outcome strip, whose lines are drawn as large as the
        // card's footer.
        @Test func stripDivider() async throws {
            let (secrets, places) = try everything()
            let tab = try SourcesTab.open(secrets, places)
            defer { tab.close() }
            try tab.pick("GitHub")
            let height = tab.hosted.view.bounds.height
            #expect(try tab.rules(x: 0, width: 640).filter { $0 > height - 120 }.isEmpty)
            await tab.model.refresh()
            settle(0.3)
            let strip = try tab.seen(in: NSRect(x: 0, y: height - 80, width: 640, height: 80))
            let line = try #require(strip.first { $0.text.hasPrefix("Nothing to refresh yet") }, "\(strip.map(\.text))")
            let divider = try tab.rules(x: 0, width: 640).filter { $0 > height - 120 && $0 < line.frame.minY }
            #expect(divider.count == 1, "\(divider)")
            let footer = try #require(try tab.seen(in: tab.cardArea()).first { $0.text.hasPrefix("Who writes") })
            let stripInk = try tab.inkHeight(line)
            let footerInk = try tab.inkHeight(footer)
            // The footer's gray loses its faintest edge points to the ink count, so a point of
            // difference is the same size, and the next size down is two points shorter.
            #expect(abs(stripInk - footerInk) < 1.5, "strip \(stripInk), footer \(footerInk)")
        }

        // Test 12: The source list's box is drawn with the card's fill and corner, in light and in
        // dark.
        @Test func listMatchesCard() throws {
            let tab = try SourcesTab.open(MemorySecrets(), MemoryPlaces())
            defer { tab.close() }
            let (list, card) = try tab.boxes()
            for look in [NSAppearance.Name.aqua, .darkAqua] {
                tab.hosted.window.appearance = NSAppearance(named: look)
                settle(0.3)
                let rep = try tab.hosted.render()
                let scale = CGFloat(rep.pixelsWide) / rep.size.width
                func color(_ x: CGFloat, _ y: CGFloat) -> NSColor {
                    rep.colorAt(x: Int(x * scale), y: Int(y * scale))?.usingColorSpace(.sRGB) ?? .clear
                }
                let a = color(list.minX + 3, list.top + 60)
                let b = color(card.minX + 3, card.top + 20)
                for (x, y) in [(a.redComponent, b.redComponent), (a.greenComponent, b.greenComponent),
                               (a.blueComponent, b.blueComponent), (a.alphaComponent, b.alphaComponent)] {
                    #expect(abs(x - y) < 0.01, "\(look.rawValue): list \(a), card \(b)")
                }
                // Each point is laid on white before it is compared, since the render leaves the
                // window's own backdrop beside the list unpainted.
                let fill = paper(rep, x: card.minX + 3, y: card.top + 20)
                func corner(_ box: Box) -> [Bool] {
                    let back = paper(rep, x: box.minX - 6, y: box.top + 20)
                    var out: [Bool] = []
                    for row in 0..<Int(12 * scale) {
                        for col in 0..<Int(12 * scale) {
                            let c = paper(rep, x: box.minX + CGFloat(col) / scale, y: box.top + CGFloat(row) / scale)
                            out.append(abs(c - back) > abs(c - fill))
                        }
                    }
                    return out
                }
                let differ = zip(corner(list), corner(card)).filter { $0 != $1 }.count
                // The matching corner differs at a few smoothed points, and one a point rounder or
                // squarer differs at nearly twenty.
                #expect(differ <= 10, "\(look.rawValue): the corners differ at \(differ) points")
            }
        }

        // Test 13: The picked row is filled with the accent and drawn in white while the list has
        // the focus in the key window, and in gray with plain ink otherwise.
        @Test func focusFill() throws {
            func row(focused: Bool, active: ControlActiveState) throws -> (fill: NSColor, title: CGFloat, light: CGFloat) {
                let view = SourceRow(card: SourceCard.all[1], state: .setUp, picked: true, focused: focused) {}
                    .environment(\.controlActiveState, active)
                    .frame(width: 160).padding(10)
                let hosted = host(view, size: NSSize(width: 180, height: 64))
                defer { hosted.window.close() }
                settle(0.2)
                let rep = try hosted.render()
                let scale = CGFloat(rep.pixelsWide) / rep.size.width
                let fill = rep.colorAt(x: Int(14 * scale), y: Int(32 * scale))?.usingColorSpace(.sRGB) ?? .clear
                // title is the darkest point of the title, and light its lightest: white letters on
                // the accent show in the lightest point, dark letters on gray in the darkest.
                var title: CGFloat = 1
                var light: CGFloat = 0
                for y in stride(from: 18.0, to: 30, by: 0.5) {
                    for x in stride(from: 50.0, to: 80, by: 0.5) {
                        guard let c = rep.colorAt(x: Int(x * scale), y: Int(y * scale))?.usingColorSpace(.sRGB),
                              c.alphaComponent > 0.5 else { continue }
                        let gray = (c.redComponent + c.greenComponent + c.blueComponent) / 3
                        title = min(title, gray)
                        light = max(light, gray)
                    }
                }
                return (fill, title, light)
            }
            // The row is drawn in light mode whatever the Mac is set to, so the accent is read in it.
            var accent = NSColor.clear
            try #require(NSAppearance(named: .aqua)).performAsCurrentDrawingAppearance {
                accent = NSColor.controlAccentColor.usingColorSpace(.sRGB)!
            }
            let lit = try row(focused: true, active: .key)
            #expect(lit.fill.alphaComponent > 0.95, "\(lit.fill)")
            #expect(abs(lit.fill.redComponent - accent.redComponent) < 0.05
                && abs(lit.fill.blueComponent - accent.blueComponent) < 0.05, "fill \(lit.fill), accent \(accent)")
            #expect(lit.light > 0.9, "the title is drawn white on the accent: \(lit.light)")
            for (focused, active) in [(false, ControlActiveState.key), (true, .inactive)] {
                let plain = try row(focused: focused, active: active)
                #expect(plain.fill.alphaComponent < 0.3, "\(focused) \(active): \(plain.fill)")
                #expect(plain.title < 0.3, "\(focused) \(active): \(plain.title)")
            }
        }

        // Test 14: Copy Request keeps its width when it reads Copied, and the GitHub card names
        // its organization field Organization, with a faint prompt.
        @Test func steadyWords() throws {
            func width(_ copied: Bool) -> CGFloat {
                let view = NSHostingView(rootView: CopyButton(title: "Copy Request", copied: copied) {})
                return view.fittingSize.width
            }
            #expect(width(false) > 40)
            #expect(width(true) == width(false))
            let tab = try SourcesTab.open(MemorySecrets(), MemoryPlaces())
            defer { tab.close() }
            try tab.pick("GitHub")
            let out = try lines(try tab.hosted.render())
            for text in ["Organization", "Every repository in it"] {
                #expect(count(text, in: out) == 1, "\(text) in \(out)")
            }
            #expect(count("Or every repository in org", in: out) == 0)
            // shown is the prompt a field draws while it is empty.
            func shown(_ field: NSTextField) -> String {
                field.placeholderString ?? field.placeholderAttributedString?.string ?? ""
            }
            let org = try #require(tab.fields().first { shown($0) == "Every repository in it" },
                                   "\(tab.fields().map(shown))")
            let prompt = try tab.darkest(in: org)
            #expect(prompt > 0.45, "prompt \(prompt)")
            try tab.pick("Slack")
            let empty = try #require(tab.fields().first { shown($0) == "xoxb-..." }, "\(tab.fields().map(shown))")
            let shape = try tab.darkest(in: empty)
            #expect(shape > 0.45, "xoxb-... \(shape)")
        }

        // Test 16: The Slack card with no token shows every step, the scopes button, and the link.
        // With one stored the block folds to a line and the invite line shows under the field.
        @Test func slackHelp() throws {
            let tab = try SourcesTab.open(MemorySecrets(), MemoryPlaces())
            defer { tab.close() }
            try tab.pick("Slack")
            var out = try lines(try tab.hosted.render()).joined(separator: " ")
            for text in ["needs a bot token", "Create an app from scratch", "Copy Scopes", "Install the app",
                         "Copy the Bot User", "/invite", "Open Slack's app page", "Keychain"] {
                #expect(out.contains(text), "\(text) in \(out)")
            }
            #expect(!out.contains("How to get a token") && !out.contains("Next, invite"))
            tab.model.saveSecret(SecretName.slackToken, "xoxb-1")
            settle(0.3)
            out = try lines(try tab.hosted.render()).joined(separator: " ")
            #expect(out.contains("How to get a token") && out.contains("Next, invite your app"), "\(out)")
            #expect(!out.contains("Install the app") && !out.contains("xoxb-1"), "\(out)")
        }

        // Test 20: The folded help shows only its line, and opened it shows every step under the line.
        @Test func foldedHelp() throws {
            let help = try #require(TokenHelp.of("jira", server: true))
            for open in [false, true] {
                let block = TokenHelpBlock(help: help, stored: true, sameToken: false, copied: false,
                                           copy: { _ in }, open: open)
                let hosted = host(Form { block }.formStyle(.grouped), size: NSSize(width: 420, height: 500))
                defer { hosted.window.close() }
                let out = try lines(try hosted.render()).joined(separator: " ")
                #expect(out.contains("How to get a token"), "\(out)")
                #expect(out.contains("kept in this Mac's Keychain") == open, "open \(open): \(out)")
            }
        }

        // Test 19: Every token card draws its help to the last line, on a Cloud site and on a Server one,
        // so the block never comes out shorter than its words.
        @Test func helpIsWhole() throws {
            let tab = try SourcesTab.open(MemorySecrets(), MemoryPlaces())
            defer { tab.close() }
            for server in [false, true] {
                tab.model.scopes.jiraServer = server
                tab.model.scopes.confluenceServer = server
                for card in SourceCard.all where card.token != nil && (!server || tab.model.scopes.server(card.source)) {
                    try tab.pick(card.title)
                    let out = try lines(try tab.hosted.render()).joined(separator: " ")
                    #expect(out.contains("kept in this Mac's Keychain"), "\(card.title), server \(server): \(out)")
                }
            }
        }

        // Test 17: An app-level Slack token shows why it will not do as it is typed, with Save off, and
        // Return saves nothing. A bot token clears the line.
        @Test func slackSlip() throws {
            let tab = try SourcesTab.open(MemorySecrets(), MemoryPlaces())
            defer { tab.close() }
            try tab.pick("Slack")
            let field = try #require(tab.fields().first)
            #expect(tab.focus(field))
            tab.hosted.type("xapp-1")
            #expect(try lines(try tab.hosted.render()).contains { $0.contains("different kind of Slack token") })
            #expect(try tab.isOn("Save") == false)
            tab.hosted.press(.enter)
            #expect(tab.model.saved.isEmpty)
        }

        // Test 18: A saved site address shows tidied in its field, Save turns on only for a change, an
        // emptied field forgets it, and the Server switch takes Email off and swaps the steps.
        @Test func siteAddressRow() async throws {
            let secrets = MemorySecrets()
            let tab = try SourcesTab.open(secrets, MemoryPlaces())
            defer { tab.close() }
            try tab.pick("Jira")
            #expect(tab.fields().count == 4)
            let site = try #require(tab.fields().first)
            #expect(tab.focus(site))
            tab.hosted.type("acme.atlassian.net/jira")
            tab.hosted.press(.enter)
            settle(0.2)
            #expect(secrets.values[SecretName.jiraURL] == "https://acme.atlassian.net")
            #expect(tab.fields().first?.stringValue == "https://acme.atlassian.net")
            tab.model.scopes.jiraServer = true
            settle(0.3)
            #expect(tab.fields().count == 3, "no Email on a Server card")
            let out = try lines(try tab.hosted.render()).joined(separator: " ")
            #expect(out.contains("are Cloud sites") && out.contains("personal access token"), "\(out)")
            #expect(secrets.values[SecretName.jiraURL] == "https://acme.atlassian.net")
            let again = try #require(tab.fields().first)
            #expect(tab.focus(again))
            again.currentEditor()?.selectAll(nil)
            tab.hosted.press(.delete)
            tab.hosted.press(.enter)
            let gone = await waitFor(10) { secrets.values[SecretName.jiraURL] == nil }
            #expect(gone, "an emptied field forgets its address")
        }

        // Test 15: No button on the Sources tab is the default, so Return on the focused list
        // never opens Microsoft's page. SwiftUI draws the default button only in a key window, so
        // the source is read.
        @Test func noDefaultButton() throws {
            let file = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
                .deletingLastPathComponent().appendingPathComponent("Sources/WhoToAsk/SettingsView.swift")
            let source = try String(contentsOf: file, encoding: .utf8)
            #expect(source.contains("struct SettingsView"))
            #expect(!source.contains(".keyboardShortcut(.defaultAction)"))
            #expect(!source.contains(".keyboardShortcut(.return"))
        }
    }
}
