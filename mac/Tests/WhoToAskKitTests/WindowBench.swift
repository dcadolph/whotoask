import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// Element is one thing the window shows, as VoiceOver finds it.
@MainActor
struct Element {
    // object answers for the element. SwiftUI's own answer by name and adopt no protocol.
    let object: NSObject
    // role is what kind of element it is, such as AXButton.
    let role: String
    // words are its label, title, and value, those it has, with none twice.
    let words: [String]
    // frame is its place on the screen, which for a fenced window is only a place.
    let frame: NSRect
    // enabled says it takes a click.
    let enabled: Bool
    // selected says it is the marked or open one.
    let selected: Bool

    // init reads object.
    init(_ object: NSObject) {
        self.object = object
        let answers = { (name: String) in object.responds(to: Selector((name))) }
        let read = { (name: String) in answers(name) ? object.value(forKey: name) : nil }
        role = read("accessibilityRole") as? String ?? ""
        var words: [String] = []
        for name in ["accessibilityLabel", "accessibilityTitle", "accessibilityValue"] {
            let value = read(name)
            let text = value as? String ?? (value as? NSAttributedString)?.string ?? ""
            if !text.isEmpty, !words.contains(text) { words.append(text) }
        }
        self.words = words
        frame = (read("accessibilityFrame") as? NSValue)?.rectValue ?? .zero
        enabled = !answers("isAccessibilityEnabled") || object.value(forKey: "accessibilityEnabled") as? Bool != false
        selected = answers("isAccessibilitySelected") && object.value(forKey: "accessibilitySelected") as? Bool == true
    }

    // children are the elements under this one.
    var children: [NSObject] {
        let call = Selector(("accessibilityChildren"))
        guard object.responds(to: call), let all = object.perform(call)?.takeUnretainedValue() as? NSArray else {
            return []
        }
        return all.compactMap { $0 as? NSObject }
    }

    // has reports whether text is one of the element's words.
    func has(_ text: String) -> Bool { words.contains(text) }
}

extension Hosted {
    // elements lists everything the window shows, as VoiceOver walks it.
    func elements() -> [Element] {
        var found: [Element] = []
        var seen: Set<ObjectIdentifier> = []
        func walk(_ object: NSObject, _ depth: Int) {
            guard depth < 60, seen.insert(ObjectIdentifier(object)).inserted else { return }
            let element = Element(object)
            found.append(element)
            for child in element.children { walk(child, depth + 1) }
        }
        walk(window, 0)
        return found
    }

    // click presses element through its own press action, which runs what a click runs, and reports
    // whether it took it. SwiftUI takes no mouse event in a window that is not on the screen.
    @discardableResult
    func click(_ element: Element) -> Bool {
        typealias Press = @convention(c) (AnyObject, Selector) -> Bool
        let press = Selector(("accessibilityPerformPress"))
        guard element.enabled, element.object.responds(to: press) else { return false }
        let took = unsafeBitCast(element.object.method(for: press), to: Press.self)(element.object, press)
        settle(0.05)
        return took
    }
}

// WalkIndex is what a walked window starts on.
enum WalkIndex: String, CaseIterable, Sendable {
    // fresh is a new install, which loads the sample company.
    case fresh
    // older is the index the released 5.2.1 saved.
    case older
    // sealed is that index sealed with a test key.
    case sealed

    // question is one the index answers with at least two people.
    var question: String { self == .fresh ? "terraform" : "billing kafka" }
}

// Unfinished turns a run that ends in the middle of a walk into a failure, since the runner reports
// a process that exits early as passed.
enum Unfinished {
    // walks is how many benches are open.
    nonisolated(unsafe) static var walks = 0
    // watch ends the process with an error when it exits while a bench is open.
    static let watch: Void = {
        atexit {
            guard Unfinished.walks > 0 else { return }
            FileHandle.standardError.write(Data("error: the run ended in the middle of a window walk\n".utf8))
            _exit(1)
        }
    }()
}

// WindowBench is the real main window in a fence, wired as the app wires it, over its own data
// directory, preferences, and secrets.
@MainActor
final class WindowBench {
    // settings owns the open core.
    let settings: SettingsModel
    // search answers the Search page.
    let search: SearchModel
    // gate lists the questions the Search page asked.
    let gate = Gate()
    // history holds the kept questions.
    let history: HistoryModel
    // opened records the links the window opens.
    let opened = Opened()
    // presence records each time the window told the Dock it opened or closed.
    var presence: [Bool] = []
    // folders counts the times the window asked for a folder.
    var folders = 0
    // hosted is the window on the bench.
    private(set) var hosted: Hosted<MainWindowView>!
    // size is the window's content size.
    let size: NSSize
    // owl is the owl's search.
    private let owl: SearchModel
    // saved holds the pins, saved asks, and pages.
    private let saved: SavedModel
    // themes holds the theme in use.
    private let themes: ThemeStore
    // defaults are the walk's own preferences.
    private let defaults: UserDefaults
    // dir is the walk's own data directory, removed by close.
    private let dir: URL

    // init sets up index in a new directory and opens the window over it at size.
    init(_ index: WalkIndex, size: NSSize) throws {
        self.size = size
        dir = tempDir("whotoask-walk")
        let dir = dir
        let key = index == .sealed ? Data((0..<32).map { _ in UInt8.random(in: 0...255) }).base64EncodedString() : ""
        if index != .fresh {
            try FileManager.default.copyItem(at: repoRoot.appendingPathComponent("core/testdata/index-5.2.1"), to: dir)
        }
        if index == .sealed { try Self.seal(dir, key: key) }
        defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
        settings = SettingsModel(
            dir: dir, open: { try Core.open(dir: dir, key: key, secrets: CoreMemorySecrets(MemorySecrets())) },
            secrets: MemorySecrets(), places: MemoryPlaces(), defaults: defaults, sampleDir: try sampleCompany.get(),
            loginItem: MockLoginItem())
        try #require(settings.core != nil, "\(settings.lines)")
        owl = SearchModel(core: settings.core, defaults: defaults, opener: opened.open)
        search = SearchModel(core: settings.core, delay: .milliseconds(400), defaults: defaults, opener: opened.open)
        saved = SavedModel(core: settings.core)
        history = HistoryModel(core: settings.core, defaults: defaults)
        themes = ThemeStore(defaults: defaults)
        AppModel.connect(settings, search: owl, saved: saved, history: history, themes: themes)
        gate.stand(before: search)
        Unfinished.watch
        Unfinished.walks += 1
        open()
    }

    // seal seals the index in dir with key, through the command line's vault encrypt.
    private static func seal(_ dir: URL, key: String) throws {
        let go = Process()
        go.executableURL = URL(fileURLWithPath: "/usr/bin/env")
        go.arguments = ["go", "run", ".", "vault", "encrypt", "--data-dir", dir.path]
        go.currentDirectoryURL = repoRoot
        go.environment = ProcessInfo.processInfo.environment.merging(["WHOTOASK_INDEX_KEY": key]) { $1 }
        go.standardOutput = FileHandle.nullDevice
        go.standardError = FileHandle.nullDevice
        try go.run()
        go.waitUntilExit()
        try #require(go.terminationStatus == 0, "vault encrypt exited \(go.terminationStatus)")
        let raw = try Data(contentsOf: dir.appendingPathComponent("index.json"))
        try #require(raw.range(of: Data("example.com".utf8)) == nil, "the index is still plain")
    }

    // open puts a new window over the same data on the bench.
    func open() {
        let view = MainWindowView(
            settings: settings, owl: owl, request: WindowRequest(), saved: saved, history: history,
            defaults: defaults, opener: opened.open, search: search,
            pickFolder: { [weak self] in
                self?.folders += 1
                return nil
            }, presence: { [weak self] in self?.presence.append($0) })
        hosted = host(view, size: size, style: [.titled, .closable, .resizable, .fullSizeContentView])
        // SwiftUI lists its elements only once something says it reads them.
        NSApp.accessibilitySetValue(true, forAttribute: NSAccessibility.Attribute(rawValue: "AXEnhancedUserInterface"))
    }

    // shut closes the window and takes its view down, as the system does.
    func shut() {
        hosted.window.close()
        hosted.window.contentView = nil
        settle(0.1)
    }

    // close shuts the window and removes its data.
    func close() {
        shut()
        Unfinished.walks -= 1
        try? FileManager.default.removeItem(at: dir)
    }

    // title is the open section's name, as the window's title bar shows it.
    var title: String { hosted.window.title }

    // sidebarWidth is where the sidebar ends and the page or its list pane starts.
    static let sidebarWidth: CGFloat = 200
    // listEdge is where the list pane ends in the sections that have one.
    static let listEdge: CGFloat = sidebarWidth + 216

    // page lists what the page shows, without the sidebar, the toolbar, or, in a section with one,
    // the list pane.
    func page() -> [Element] {
        let left = hosted.window.frame.minX + (hasList ? Self.listEdge : Self.sidebarWidth)
        return shown().filter { $0.frame.minX >= left - 1 }
    }

    // list lists what the list pane shows.
    func list() -> [Element] {
        guard hasList else { return [] }
        let left = hosted.window.frame.minX
        return shown().filter {
            $0.frame.minX >= left + Self.sidebarWidth - 1 && $0.frame.minX < left + Self.listEdge - 1
        }
    }

    // hasList says the open section has a list pane.
    private var hasList: Bool { ["Subjects", "Channels", "Teams", "People", "Pages"].contains(title) }

    // shown lists the elements with words under the toolbar.
    private func shown() -> [Element] {
        let top = hosted.window.frame.maxY - 52
        return hosted.elements().filter { !$0.words.isEmpty && $0.frame.height > 0 && $0.frame.minY < top }
            .filter { $0.role != "AXWindow" }
    }

    // spilled lists what the window shows past its left or right edge.
    func spilled() -> [String] {
        let frame = hosted.window.frame.insetBy(dx: -2, dy: 0)
        return shown().filter { $0.role != "AXOutline" && ($0.frame.minX < frame.minX || $0.frame.maxX > frame.maxX) }
            .map { "\($0.words[0]) at \(Int($0.frame.minX - frame.minX)) to \(Int($0.frame.maxX - frame.minX))" }
    }

    // text is every word page shows, one element to a line.
    func text() -> String { page().map { $0.words.joined(separator: " | ") }.joined(separator: "\n") }

    // press presses the button named name on the page or in the toolbar, and fails when there is none
    // or it is off.
    func press(_ name: String, sourceLocation: SourceLocation = #_sourceLocation) throws {
        let item = hosted.window.toolbar?.items.first { $0.label == name }?.view
        let button = item.flatMap { Self.button(name, under: $0) }
            ?? hosted.elements().first { $0.role == "AXButton" && $0.has(name) }
        let found = try #require(button, "no \(name) button on \(title)", sourceLocation: sourceLocation)
        try #require(found.enabled, "\(name) is off", sourceLocation: sourceLocation)
        #expect(hosted.click(found), "\(name) took no press", sourceLocation: sourceLocation)
    }

    // go presses section's row in the sidebar and waits for the window to show it.
    func go(_ section: SidebarItem, sourceLocation: SourceLocation = #_sourceLocation) async throws {
        let outline = try #require(Self.find(NSOutlineView.self, in: hosted.view), sourceLocation: sourceLocation)
        // The sidebar's rows are the sections in order, with a row for each group's title.
        let rows = SidebarItem.groups.flatMap { group in (group.0 == nil ? [] : [nil]) + group.1.map(Optional.some) }
        try #require(outline.numberOfRows == rows.count, sourceLocation: sourceLocation)
        let row = try #require(rows.firstIndex(of: section), sourceLocation: sourceLocation)
        let cell = try #require(outline.rowView(atRow: row, makeIfNecessary: true), sourceLocation: sourceLocation)
        let button = try #require(Self.button(section.title, under: cell), "no \(section.title) row",
                                  sourceLocation: sourceLocation)
        #expect(hosted.click(button), sourceLocation: sourceLocation)
        let landed = await waitFor(5) { title == section.title }
        try #require(landed, "clicked \(section.title), still on \(title)", sourceLocation: sourceLocation)
    }

    // button returns the button named name in view or beneath it.
    private static func button(_ name: String, under view: NSView) -> Element? {
        func search(_ object: NSObject, _ depth: Int) -> Element? {
            let element = Element(object)
            if element.role == "AXButton", element.has(name) { return element }
            guard depth < 20 else { return nil }
            let below = element.children + ((object as? NSView)?.subviews ?? [])
            for child in below { if let found = search(child, depth + 1) { return found } }
            return nil
        }
        return search(view, 0)
    }

    // focusFilter puts the caret in the list pane's filter, the one field the window has there.
    func focusFilter(sourceLocation: SourceLocation = #_sourceLocation) throws {
        let field = try #require(Self.find(NSTextField.self, in: hosted.view) { $0.isEditable },
                                 sourceLocation: sourceLocation)
        #expect(hosted.window.makeFirstResponder(field), sourceLocation: sourceLocation)
        settle(0.05)
    }

    // find returns the first view of kind in view that fits.
    private static func find<V: NSView>(_ kind: V.Type, in view: NSView, _ fits: (V) -> Bool = { _ in true }) -> V? {
        if let view = view as? V, fits(view) { return view }
        for child in view.subviews {
            if let found = find(kind, in: child, fits) { return found }
        }
        return nil
    }

    // field is the text of the field the caret is in, nil when it is in none.
    var field: String? { (hosted.window.firstResponder as? NSTextView)?.string }

    // write empties the field the caret is in and types text into it, a key at a time with the
    // window running between keys.
    func write(_ text: String, sourceLocation: SourceLocation = #_sourceLocation) async throws {
        let held = try #require(field, "the caret is in no field", sourceLocation: sourceLocation)
        for _ in 0..<held.count { hosted.press(.delete) }
        for character in text {
            hosted.type(String(character))
            await Task.yield()
        }
        #expect(field == text, sourceLocation: sourceLocation)
    }

    // people are the people rows Search shows, in order.
    func people() -> [Element] {
        let names = Set(search.people.map(\.name))
        return page().filter { row in
            row.role == "AXButton" && names.contains { row.words.first?.hasPrefix($0) == true }
        }
    }

    // draw writes the window to name.png in the pictures folder when one is named.
    func draw(_ name: String, dark: Bool) async throws {
        guard let shotsDir else { return }
        hosted.window.appearance = NSAppearance(named: dark ? .darkAqua : .aqua)
        await rest(0.4)
        let frame = try #require(hosted.view.superview)
        let rep = try #require(frame.bitmapImageRepForCachingDisplay(in: frame.bounds))
        frame.cacheDisplay(in: frame.bounds, to: rep)
        try FileManager.default.createDirectory(at: shotsDir, withIntermediateDirectories: true)
        let file = "walk-\(name)-\(Int(size.width))\(dark ? "-dark" : "").png"
        try #require(rep.representation(using: .png, properties: [:])).write(to: shotsDir.appendingPathComponent(file))
        hosted.window.appearance = NSAppearance(named: .aqua)
    }
}
