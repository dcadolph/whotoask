import AppKit
import WhoToAskKit
import SwiftUI

// WhoToAskApp is the menu bar app: the owl's search field over the index, the main window, and
// a settings window.
@main
struct WhoToAskApp: App {
    // app holds the search and the settings over one open index.
    @StateObject private var app = AppModel()
    // delegate hears whotoask:// links.
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var delegate

    // body declares the menu bar item, the main window, and the settings window.
    var body: some Scene {
        MenuBarExtra {
            SearchView(model: app.search, request: app.request, saved: app.saved) {
                app.settings.reopenIfClosed()
                await app.settings.loadStatus()
                await app.settings.refreshIfStale()
            }
            .themed(app.themes)
        } label: {
            OwlLabel(request: app.request)
        }
        .menuBarExtraStyle(.window)
        Window("WhoToAsk", id: MainWindowID.main) {
            MainWindowView(settings: app.settings, owl: app.search, request: app.request, saved: app.saved,
                           history: app.history)
                .themed(app.themes)
        }
        .defaultSize(width: 1100, height: 720)
        .windowResizability(.contentMinSize)
        .defaultLaunchBehavior(.suppressed)
        .commands {
            GoCommands()
            CopyLinkCommands()
        }
        Settings {
            SettingsView(model: app.settings, themes: app.themes, shortcut: app.shortcut)
                .themed(app.themes)
        }
    }
}

// MainWindowID names the main window's scene.
enum MainWindowID {
    // main is the scene id openWindow takes.
    static let main = "main"
}

// OwlLabel is the owl in the menu bar. It is drawn at launch, so it is where the app opens the
// main window when a person, not the login items, started it, and where a whotoask:// link opens
// the window on its page.
struct OwlLabel: View {
    // request hands the main window the page a link opens.
    let request: WindowRequest
    // inbox holds a link that arrived.
    @ObservedObject private var inbox = LinkInbox.shared
    // openWindow opens the main window.
    @Environment(\.openWindow) private var openWindow

    // body draws the owl, opens the main window once, and opens it on each link that arrives.
    var body: some View {
        Image(nsImage: MenuBarOwl.image)
            .task {
                let login = LaunchKind.atLogin
                Probe.note("launch", login ? "at login, window stays shut" : "by a person, opening the window")
                if !login { openWindow(id: MainWindowID.main) }
                take()
            }
            .onChange(of: inbox.pending) { _, link in if link != nil { take() } }
    }

    // take opens the window on the pending link's page and empties the inbox. The only path a
    // link takes is inbox, target, window, so it never reaches a write.
    private func take() {
        guard let link = inbox.pending else { return }
        Probe.note("link", "\(link)")
        request.pending = WindowRequest.Ask(target: LinkRoute.target(link))
        inbox.pending = nil
        openWindow(id: MainWindowID.main)
        DockPresence.windowOpened()
    }
}

// AppModel opens the data directory in the app's container under the Keychain's index key and
// shares it between the search and the settings, which reopens it after a wipe.
@MainActor
final class AppModel: ObservableObject {
    // search drives the menu bar search.
    let search: SearchModel
    // settings drives the settings window and owns the open core.
    let settings: SettingsModel
    // saved holds the pins, saved asks, and pages the window and the owl share.
    let saved: SavedModel
    // history holds the questions kept on this Mac and the switch that keeps them.
    let history: HistoryModel
    // themes holds the theme in use and the custom themes.
    let themes = ThemeStore()
    // request carries the page the owl opens the main window on.
    let request = WindowRequest()
    // shortcut is the key combination that opens the owl from any app.
    let shortcut = ShortcutModel(registrar: CarbonHotKey()) { OwlPanel.toggle() }
    // timer checks for a stale index while the app runs.
    private var timer: Timer?
    // wake is the observer that checks for a stale index when the Mac wakes.
    private var wake: NSObjectProtocol?

    // init opens the index and wires the search to every core the settings open.
    init() {
        let dir = DataDir.url
        settings = SettingsModel(
            dir: dir,
            open: { try Core.open(dir: dir, key: try IndexKey.load(), secrets: KeychainSecrets()) },
            secrets: KeychainStore(),
            places: BookmarkStore(),
            sampleDir: Bundle.main.url(forResource: "SampleCompany", withExtension: nil),
            loginItem: SystemLoginItem(),
            key: { try IndexKey.load() },
            network: SystemNetworkPath()
        )
        search = SearchModel(core: settings.core, openError: settings.lines.first) { NSWorkspace.shared.open($0) }
        saved = SavedModel(core: settings.core)
        history = HistoryModel(core: settings.core)
        Self.connect(settings, search: search, saved: saved, history: history, themes: themes,
                     shortcut: shortcut)
        shortcut.start()
        let tick = max(15, min(settings.refreshInterval / 4, 300))
        timer = Timer.scheduledTimer(withTimeInterval: tick, repeats: true) { [weak self] _ in
            Task { @MainActor in await self?.settings.refreshIfStale() }
        }
        wake = NSWorkspace.shared.notificationCenter.addObserver(
            forName: NSWorkspace.didWakeNotification, object: nil, queue: .main
        ) { [weak self] _ in
            Task { @MainActor in
                self?.settings.reopenIfClosed()
                await self?.settings.refreshIfStale()
            }
        }
    }
}

extension AppModel {
    // connect has search, saved, and history follow every core and status settings opens, and
    // history, themes, and shortcut read their settings again after a Reset.
    static func connect(_ settings: SettingsModel, search: SearchModel, saved: SavedModel, history: HistoryModel,
                        themes: ThemeStore, shortcut: ShortcutModel) {
        settings.onCore = { [weak search, weak saved, weak history] core in
            search?.use(core)
            saved?.use(core)
            history?.use(core)
        }
        settings.onReset = { [weak history, weak themes, weak shortcut] in
            history?.reread()
            themes?.reread()
            shortcut?.reread()
        }
        search.onCommit = { [weak history] question in Task { await history?.record(question) } }
        settings.onSample = { [weak search] sample in search?.sample = sample }
        settings.onEmpty = { [weak search] empty in search?.empty = empty }
        settings.onFailedSources = { [weak search] sources in search?.failedSources = sources }
        settings.onIndexChanged = { [weak search] in await search?.reask() }
    }
}

// OwlPanel opens and closes the owl's panel from the shortcut, as a click on the owl does.
enum OwlPanel {
    // toggle clicks the owl in the menu bar. When the owl cannot be found, as when the menu bar
    // hides it, the main window opens on Search instead, so the shortcut always leads somewhere.
    @MainActor
    static func toggle() {
        NSApp.activate()
        for window in NSApp.windows where window.className.contains("StatusBarWindow") {
            if let owl = button(in: window.contentView) {
                Probe.note("shortcut", "owl panel")
                owl.performClick(nil)
                return
            }
        }
        Probe.note("shortcut", "main window")
        LinkInbox.shared.pending = .search(nil)
    }

    // button is the first button in view or beneath it, the owl in the status bar's window.
    @MainActor
    private static func button(in view: NSView?) -> NSButton? {
        guard let view else { return nil }
        if let button = view as? NSButton { return button }
        for child in view.subviews {
            if let found = button(in: child) { return found }
        }
        return nil
    }
}
