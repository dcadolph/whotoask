import AppKit
import SwiftUI
import WhoToAskKit

// AppDelegate hears whotoask:// links. It takes the URL Apple event before the app finishes
// launching, so a link arrives in one place on a cold launch and a warm one.
final class AppDelegate: NSObject, NSApplicationDelegate {
    // applicationWillFinishLaunching sets the handler for the URL Apple event.
    func applicationWillFinishLaunching(_ notification: Notification) {
        NSAppleEventManager.shared().setEventHandler(
            self, andSelector: #selector(handle(_:reply:)),
            forEventClass: AEEventClass(kInternetEventClass), andEventID: AEEventID(kAEGetURL)
        )
    }

    // handle reads the link from the event and hands it to the inbox. A form the link rules
    // refuse does nothing at all: no window, no core call, and no sound.
    @objc func handle(_ event: NSAppleEventDescriptor, reply: NSAppleEventDescriptor) {
        guard let text = event.paramDescriptor(forKeyword: keyDirectObject)?.stringValue,
              let url = URL(string: text), let link = WhoToAskLink.parse(url)
        else { return }
        MainActor.assumeIsolated { LinkInbox.shared.pending = link }
    }
}

// LinkInbox holds a link that arrived and has not opened the window yet.
@MainActor
final class LinkInbox: ObservableObject {
    // shared is the one inbox the delegate fills and the owl's label empties.
    static let shared = LinkInbox()
    // pending is the link waiting to open the window, nil when none is.
    @Published var pending: WhoToAskLink?
}

// LinkRoute maps a link to the window page it opens. Every target only navigates.
enum LinkRoute {
    // target is the page link opens: a section, Search with its question, or a record.
    static func target(_ link: WhoToAskLink) -> WindowRequest.Target {
        switch link {
        case .home: .section(.home)
        case .pages: .section(.pages)
        case .history: .section(.history)
        case .search(let question): .search(question ?? "")
        case .subject(let name): .subject(name)
        case .channel(let name): .channel(name)
        case .page(let id): .page(id)
        }
    }
}
