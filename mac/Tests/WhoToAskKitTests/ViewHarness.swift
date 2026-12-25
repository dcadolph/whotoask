import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// FencedWindow is a window no view can order in or make key, so a hosted view never reaches the
// screen or takes focus from the person at the Mac. It reports itself key, so the hosted view
// behaves as it does in the focused window.
final class FencedWindow: NSWindow {
    // fenced lists every attempt to show the window or make it key, in order.
    var fenced: [String] = []

    // claimsVisible has the window say it is on the screen while it stays out, since SwiftUI opens a
    // sheet only on a window that is.
    var claimsVisible = false

    // isVisible is what claimsVisible says, or the truth.
    override var isVisible: Bool { claimsVisible || super.isVisible }

    // makeKeyAndOrderFront records the attempt and leaves the window out.
    override func makeKeyAndOrderFront(_ sender: Any?) { fenced.append("makeKeyAndOrderFront") }

    // orderFront records the attempt and leaves the window out.
    override func orderFront(_ sender: Any?) { fenced.append("orderFront") }

    // orderFrontRegardless records the attempt and leaves the window out.
    override func orderFrontRegardless() { fenced.append("orderFrontRegardless") }

    // order records any attempt to order the window in and leaves it out.
    override func order(_ place: NSWindow.OrderingMode, relativeTo otherWin: Int) {
        if place != .out { fenced.append("order") }
    }

    // makeKey records the attempt and leaves key status alone.
    override func makeKey() { fenced.append("makeKey") }

    // makeMain records the attempt and leaves main status alone.
    override func makeMain() { fenced.append("makeMain") }

    // isKeyWindow is always true, as for the window the person is typing in.
    override var isKeyWindow: Bool { true }

    // canBecomeKey is true so the field can hold the cursor.
    override var canBecomeKey: Bool { true }
}

// TerminationGuard refuses every request to quit, since a hosted view's Quit button would end
// the test run with no results.
final class TerminationGuard: NSObject, NSApplicationDelegate {
    // asked counts the refused requests.
    var asked = 0

    // applicationShouldTerminate counts the request and refuses it.
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        asked += 1
        return .terminateCancel
    }
}

// ScreenFence keeps every window and modal dialog this process makes off the screen, such as a
// folder panel, a sheet, or an alert a hosted view opens for itself, and lists what it stopped.
@MainActor
enum ScreenFence {
    // stopped names each thing kept off the screen, in order.
    static var stopped: [String] = []
    // sheets are the sheets open now, each kept off the screen with what its window hears once it
    // ends, so a test can work one as a person would.
    static var sheets: [(window: NSWindow, parent: NSWindow, done: ((NSApplication.ModalResponse) -> Void)?)] = []

    // up puts the fence up, once, by replacing the calls AppKit shows a window or a dialog through.
    static let up: Void = {
        replace(NSWindow.self, "orderWindow:relativeTo:", with: { (window: NSWindow, place: Int, _: Int) in
            if place != 0 { note("window \(type(of: window))") }
        } as @convention(block) (NSWindow, Int, Int) -> Void)
        for name in ["makeKeyAndOrderFront:", "orderFront:"] {
            replace(NSWindow.self, name, with: { (window: NSWindow, _: Any?) in
                note("window \(type(of: window))")
            } as @convention(block) (NSWindow, Any?) -> Void)
        }
        replace(NSWindow.self, "orderFrontRegardless", with: { (window: NSWindow) in
            note("window \(type(of: window))")
        } as @convention(block) (NSWindow) -> Void)
        replace(NSApplication.self, "runModalForWindow:", with: { (_: NSApplication, window: NSWindow) in
            note("modal \(type(of: window))")
            return NSApplication.ModalResponse.cancel.rawValue
        } as @convention(block) (NSApplication, NSWindow) -> Int)
        for name in ["runModal"] {
            replace(NSSavePanel.self, name, with: { (_: NSSavePanel) in
                note("panel")
                return NSApplication.ModalResponse.cancel.rawValue
            } as @convention(block) (NSSavePanel) -> Int)
            replace(NSAlert.self, name, with: { (_: NSAlert) in
                note("alert")
                return NSApplication.ModalResponse.cancel.rawValue
            } as @convention(block) (NSAlert) -> Int)
        }
        // A text field hands Return to the default button through the app's current event.
        let current = class_getInstanceMethod(NSApplication.self, #selector(getter: NSApplication.currentEvent))
            .map(method_getImplementation)
        replace(NSApplication.self, "currentEvent", with: { (app: NSApplication) in
            typealias Read = @convention(c) (NSApplication, Selector) -> NSEvent?
            return MainActor.assumeIsolated { Key.pressing }
                ?? current.flatMap { unsafeBitCast($0, to: Read.self)(app, Selector(("currentEvent"))) }
        } as @convention(block) (NSApplication) -> NSEvent?)
        replace(NSWindow.self, "beginSheet:completionHandler:", with: { (parent: NSWindow, sheet: NSWindow, done: AnyObject?) in
            note("sheet \(type(of: sheet))")
            let hear = done.map { unsafeBitCast($0, to: (@convention(block) (Int) -> Void).self) }
            MainActor.assumeIsolated {
                sheets.append((sheet, parent, hear.map { hear in { hear($0.rawValue) } }))
            }
        } as @convention(block) (NSWindow, NSWindow, AnyObject?) -> Void)
        // A dialog's button ends its sheet through the window the sheet sits on, so each open sheet
        // names its own.
        replace(NSWindow.self, "sheetParent", with: { (window: NSWindow) in
            MainActor.assumeIsolated { sheets.first { $0.window === window }?.parent }
        } as @convention(block) (NSWindow) -> NSWindow?)
        replace(NSWindow.self, "isSheet", with: { (window: NSWindow) in
            MainActor.assumeIsolated { sheets.contains { $0.window === window } }
        } as @convention(block) (NSWindow) -> Bool)
        replace(NSWindow.self, "endSheet:", with: { (_: NSWindow, sheet: NSWindow) in
            MainActor.assumeIsolated { end(sheet, .stop) }
        } as @convention(block) (NSWindow, NSWindow) -> Void)
        replace(NSWindow.self, "endSheet:returnCode:", with: { (_: NSWindow, sheet: NSWindow, code: Int) in
            MainActor.assumeIsolated { end(sheet, NSApplication.ModalResponse(rawValue: code)) }
        } as @convention(block) (NSWindow, NSWindow, Int) -> Void)
        replace(NSApplication.self, "activateIgnoringOtherApps:", with: { (_: NSApplication, _: Bool) in
            note("activate")
        } as @convention(block) (NSApplication, Bool) -> Void)
        replace(NSApplication.self, "activate", with: { (_: NSApplication) in
            note("activate")
        } as @convention(block) (NSApplication) -> Void)
    }()

    // end takes sheet off the open ones and tells its window how it ended.
    private static func end(_ sheet: NSWindow, _ code: NSApplication.ModalResponse) {
        guard let at = sheets.firstIndex(where: { $0.window === sheet }) else { return }
        sheets.remove(at: at).done?(code)
    }

    // note records one thing kept off the screen.
    nonisolated private static func note(_ what: String) {
        MainActor.assumeIsolated { stopped.append(what) }
    }

    // replace makes block what kind does when it is sent name.
    private static func replace(_ kind: AnyClass, _ name: String, with block: Any) {
        guard let method = class_getInstanceMethod(kind, Selector((name))) else { return }
        class_replaceMethod(kind, Selector((name)), imp_implementationWithBlock(block), method_getTypeEncoding(method))
    }
}

// terminationGuard is held here because NSApplication keeps its delegate weakly.
@MainActor let terminationGuard = TerminationGuard()

// Key is one key press as AppKit delivers it.
struct Key {
    // characters is the text the key types.
    let characters: String
    // code is the hardware key code.
    let code: UInt16
    // modifiers are the modifier keys held.
    let modifiers: NSEvent.ModifierFlags

    // pressing is the key event being delivered, which the app reports as its current one.
    @MainActor static var pressing: NSEvent?

    // down is the Down arrow.
    static let down = Key(characters: "\u{F701}", code: 125, modifiers: [.numericPad, .function])
    // up is the Up arrow.
    static let up = Key(characters: "\u{F700}", code: 126, modifiers: [.numericPad, .function])
    // escape is the Escape key.
    static let escape = Key(characters: "\u{1B}", code: 53, modifiers: [])
    // enter is the Return key.
    static let enter = Key(characters: "\r", code: 36, modifiers: [])
    // commandEnter is Command-Return.
    static let commandEnter = Key(characters: "\r", code: 36, modifiers: .command)
    // delete is the Delete key.
    static let delete = Key(characters: "\u{7F}", code: 51, modifiers: [])

    // press delivers the key down and up the way NSApplication does for its key window: a Command
    // key is offered as a key equivalent first, then everything goes through the window.
    @MainActor
    func press(in window: NSWindow) {
        for type in [NSEvent.EventType.keyDown, .keyUp] {
            guard let event = NSEvent.keyEvent(
                with: type, location: .zero, modifierFlags: modifiers,
                timestamp: ProcessInfo.processInfo.systemUptime,
                windowNumber: window.windowNumber, context: nil, characters: characters,
                charactersIgnoringModifiers: characters, isARepeat: false, keyCode: code
            ) else { continue }
            Key.pressing = event
            defer { Key.pressing = nil }
            let command = type == .keyDown && modifiers.contains(.command)
            if command, window.performKeyEquivalent(with: event) { continue }
            window.sendEvent(event)
        }
        settle(0.03)
    }

    // type presses one key per character of text in window.
    @MainActor
    static func type(_ text: String, in window: NSWindow) {
        for character in text {
            let code: UInt16 = character == " " ? 49 : 0
            Key(characters: String(character), code: code, modifiers: []).press(in: window)
        }
    }
}

// Hosted is a view in a fenced window, with what a test needs to drive and read it.
@MainActor
struct Hosted<V: View> {
    // window is the fenced window the view sits in.
    let window: FencedWindow
    // view is the hosting view.
    let view: NSHostingView<V>

    // press delivers key down and up to the window.
    func press(_ key: Key) { key.press(in: window) }

    // type presses one key per character of text.
    func type(_ text: String) { Key.type(text, in: window) }

    // render draws the view at twice its point size.
    func render() throws -> NSBitmapImageRep {
        let size = view.bounds.size
        let rep = try #require(NSBitmapImageRep(
            bitmapDataPlanes: nil,
            pixelsWide: Int(size.width * 2), pixelsHigh: Int(size.height * 2),
            bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
            colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0
        ))
        rep.size = size
        view.cacheDisplay(in: view.bounds, to: rep)
        return rep
    }

    // steady waits until the window's frame and the view's fitting size hold for a fifth of a
    // second, since the window fits itself to its content a beat after the content changes.
    func steady(timeout: TimeInterval = 5) async {
        let end = Date().addingTimeInterval(timeout)
        var last = (window.frame, view.fittingSize)
        while Date() < end {
            settle(0.2)
            await Task.yield()
            let now = (window.frame, view.fittingSize)
            if now == last { return }
            last = now
        }
    }

    // expectUntouched checks that nothing reached the screen or took focus: the fence stopped
    // nothing, the window is out, and this process is neither active nor frontmost.
    func expectUntouched(sourceLocation: SourceLocation = #_sourceLocation) {
        #expect(window.fenced.isEmpty, "fenced \(window.fenced)", sourceLocation: sourceLocation)
        #expect(!window.isVisible, sourceLocation: sourceLocation)
        #expect(!NSApp.isActive, sourceLocation: sourceLocation)
        let front = NSWorkspace.shared.frontmostApplication?.processIdentifier
        #expect(front != ProcessInfo.processInfo.processIdentifier, sourceLocation: sourceLocation)
    }
}

// host puts view in a fenced window of size and style, under the light appearance, with this process
// kept from ever becoming active and from quitting. The view's toolbar and title land in the window.
@MainActor
func host<V: View>(_ view: V, size: NSSize, style: NSWindow.StyleMask = [.titled, .closable]) -> Hosted<V> {
    _ = NSApplication.shared.setActivationPolicy(.prohibited)
    ScreenFence.up
    NSApp.delegate = terminationGuard
    let window = FencedWindow(
        contentRect: NSRect(x: -30000, y: -30000, width: size.width, height: size.height),
        styleMask: style, backing: .buffered, defer: false
    )
    window.isReleasedWhenClosed = false
    window.appearance = NSAppearance(named: .aqua)
    let hosting = NSHostingView(rootView: view)
    hosting.frame = NSRect(origin: .zero, size: size)
    if style.contains(.fullSizeContentView) { hosting.sceneBridgingOptions = .all }
    window.contentView = hosting
    if style.contains(.fullSizeContentView) { window.setContentSize(size) }
    settle(0.2)
    return Hosted(window: window, view: hosting)
}

// settle runs the main run loop for seconds, so views lay out and events land.
@MainActor
func settle(_ seconds: TimeInterval) {
    let end = Date().addingTimeInterval(seconds)
    while Date() < end {
        RunLoop.main.run(until: Date().addingTimeInterval(0.01))
    }
}

// waitFor runs the main run loop until done reports true or timeout passes, and returns done's
// last answer.
@MainActor
func waitFor(_ timeout: TimeInterval = 15, _ done: () -> Bool) async -> Bool {
    let end = Date().addingTimeInterval(timeout)
    while Date() < end {
        if done() { return true }
        settle(0.02)
        await Task.yield()
    }
    return done()
}

// ink returns how opaque rep is at x and y, in view points from the top left, from zero for
// nothing drawn to one for solid.
func ink(_ rep: NSBitmapImageRep, x: CGFloat, y: CGFloat) -> CGFloat {
    let scale = CGFloat(rep.pixelsWide) / rep.size.width
    return rep.colorAt(x: Int(x * scale), y: Int(y * scale))?.alphaComponent ?? 0
}

// ViewTests runs every suite that hosts a view one test at a time, since two hosted windows that
// both report key at once leave SwiftUI unsure which one the keys are for.
@MainActor
@Suite(.serialized)
enum ViewTests {}

extension ViewTests {
    // ViewHarnessTests pin that the harness drives a real view and never touches the screen.
    @MainActor
    @Suite
    struct ViewHarnessTests {
        // Test 0: Keys typed into the real search window answer, the window grows to show the
        // answer, and nothing reaches the screen.
        @Test func searchAnswersTypedKeys() async throws {
            let dir = try demoDir()
            defer { try? FileManager.default.removeItem(at: dir) }
            let core = try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(MemorySecrets()))
            let model = SearchModel(core: core, delay: .milliseconds(1), opener: Opened().open)
            let hosted = host(SearchView(model: model, request: WindowRequest(), saved: SavedModel(core: core)),
                              size: NSSize(width: SearchView.width, height: 500))
            defer { hosted.window.close() }
            await hosted.steady()
            let empty = hosted.view.fittingSize.height
            hosted.type("terraform")
            #expect(await waitFor { model.people.first?.name == "Carol Lee" })
            await hosted.steady()
            #expect(hosted.view.fittingSize.height > empty + 40)
            hosted.expectUntouched()
        }

        // Test 1: The fence stops a view that tries to show its window or make it key.
        @Test func fenceStopsShowing() {
            let hosted = host(Text("Fenced"), size: NSSize(width: 100, height: 40))
            defer { hosted.window.close() }
            hosted.window.makeKeyAndOrderFront(nil)
            hosted.window.orderFrontRegardless()
            #expect(hosted.window.fenced == ["makeKeyAndOrderFront", "orderFrontRegardless"])
            #expect(!hosted.window.isVisible)
        }

        // Test 3: A folder panel, an alert, and a window a view opens for itself are all kept off the
        // screen, and each asks for nothing.
        @Test func fenceStopsDialogs() {
            let hosted = host(Text("Fenced"), size: NSSize(width: 100, height: 40))
            defer { hosted.window.close() }
            ScreenFence.stopped = []
            defer { ScreenFence.stopped = [] }
            #expect(HomeFirstRun.askForFolder() == nil)
            #expect(NSAlert().runModal() == .cancel)
            let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 10, height: 10), styleMask: [.titled],
                                  backing: .buffered, defer: true)
            window.isReleasedWhenClosed = false
            window.makeKeyAndOrderFront(nil)
            window.orderFrontRegardless()
            #expect(NSApp.runModal(for: window) == .cancel)
            #expect(!window.isVisible)
            #expect(ScreenFence.stopped.count == 5, "\(ScreenFence.stopped)")
        }

        // Test 2: The Quit button's request to quit is refused while views are hosted.
        @Test func quitIsRefused() {
            let hosted = host(Text("Guarded"), size: NSSize(width: 100, height: 40))
            defer { hosted.window.close() }
            let before = terminationGuard.asked
            NSApp.terminate(nil)
            #expect(terminationGuard.asked == before + 1)
        }
    }
}
