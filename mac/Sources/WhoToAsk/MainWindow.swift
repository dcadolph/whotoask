import AppKit
import SwiftUI
import WhoToAskKit

// SidebarItem is one section of the main window, in the order the sidebar lists them.
enum SidebarItem: String, CaseIterable, Identifiable {
    case search, home, subjects, areas, channels, teams, people, pages, myRecord, history, sources

    // id is the item's raw name.
    var id: String { rawValue }

    // title is the item's name in the sidebar, the toolbar, and the window title.
    var title: String {
        switch self {
        case .search: "Search"
        case .home: "Home"
        case .subjects: "Subjects"
        case .areas: "Areas"
        case .channels: "Channels"
        case .teams: "Teams"
        case .people: "People"
        case .pages: "Pages"
        case .myRecord: "My record"
        case .history: "History"
        case .sources: "Sources and data"
        }
    }

    // symbol is the item's SF Symbol.
    var symbol: String {
        switch self {
        case .search: "magnifyingglass"
        case .home: "house"
        case .subjects: "tag"
        case .areas: "square.grid.2x2"
        case .channels: "number"
        case .teams: "person.2"
        case .people: "person"
        case .pages: "rectangle.stack"
        case .myRecord: "person.crop.circle"
        case .history: "clock.arrow.circlepath"
        case .sources: "externaldrive"
        }
    }

    // help is the item's tooltip.
    var help: String {
        switch self {
        case .search: "Ask a question or find a name (⌘F)"
        case .home: "Pins, saved asks, and what changed since you last looked (⌘1)"
        case .subjects: "Every subject, with who is on record and where to ask (⌘2)"
        case .areas: "Four counts for any group of subjects or folders (⌘3)"
        case .channels: "Channels, their topics, and matching subjects (⌘4)"
        case .teams: "Each team's members and what it is declared to own (⌘5)"
        case .people: "Everyone in the index, by name (⌘6)"
        case .pages: "Your sets of subjects, channels, and saved asks (⌘7)"
        case .myRecord: "What the index says about you, and how to remove it (⌘8)"
        case .history: "Questions asked on this Mac, with Clear and an off switch (⌘Y)"
        case .sources: "What this Mac reads, when each source ran, and what it holds (⌘9)"
        }
    }

    // key is the item's shortcut with Command, from section 6.1 of the design note.
    var key: KeyEquivalent {
        switch self {
        case .search: "f"
        case .home: "1"
        case .subjects: "2"
        case .areas: "3"
        case .channels: "4"
        case .teams: "5"
        case .people: "6"
        case .pages: "7"
        case .myRecord: "8"
        case .history: "y"
        case .sources: "9"
        }
    }

    // built is the sections whose pages exist. A row appears in the unit that builds its page.
    static let built: Set<SidebarItem> = [.search, .home, .subjects, .areas, .channels, .teams, .people, .pages,
                                          .myRecord, .history, .sources]

    // groups is the sidebar's layout: the items with no group title, then each group, holding
    // only the sections that are built and leaving out a group with none.
    static let groups: [(String?, [SidebarItem])] = [
        (nil, [.search, .home]),
        ("Record", [.subjects, .areas, .channels, .teams, .people]),
        ("Yours", [.pages, .myRecord, .history]),
        ("This Mac", [.sources]),
    ].map { ($0.0, $0.1.filter(built.contains)) }.filter { !$0.1.isEmpty }

    // shown is the built sections in sidebar order.
    static let shown: [SidebarItem] = groups.flatMap(\.1)

    // storeKey is the UserDefaults key the section last shown is kept under.
    static let storeKey = SettingsModel.sectionKey

    // first is the section the window opens on: the one stored when it is built, and Home on a
    // first opening or for a stored value that names no built section.
    static func first(_ stored: String?) -> SidebarItem {
        guard let stored, let item = SidebarItem(rawValue: stored), built.contains(item) else { return .home }
        return item
    }
}

// WindowKeys is what the Go menu acts on while the main window is in front.
struct WindowKeys {
    // open shows a section, and on Search puts the caret in the question field.
    let open: (SidebarItem) -> Void
    // filter puts the caret in the list pane's filter, nil when the page has no list pane.
    let filter: (() -> Void)?
    // link is the link to the page shown, nil on a page no link may name.
    var link: WhoToAskLink? = nil
}

extension FocusedValues {
    // windowKeys is the main window's keys, nil when another window is in front.
    @Entry var windowKeys: WindowKeys?
}

// CopyLinkCommands is Copy Link to This Page in the Edit menu, after the pasteboard group. It has
// no key and is enabled only on a page a link may name, so a link never carries a person, a team,
// or an asked question.
struct CopyLinkCommands: Commands {
    // keys holds the link to the page the main window shows.
    @FocusedValue(\.windowKeys) private var keys

    // name is the item's name.
    static let name = "Copy Link to This Page"

    // body adds the item.
    var body: some Commands {
        CommandGroup(after: .pasteboard) {
            Button(Self.name) {
                if let link = keys?.link { WindowToolbar.copy(link.url.absoluteString) }
            }
            .disabled(keys?.link == nil)
        }
    }
}

// GoCommands is the Go menu: one item per built section with its key, then the filter key. Each
// item is disabled while the main window is not in front, so its keys mean nothing elsewhere.
struct GoCommands: Commands {
    // keys acts on the main window when it is in front.
    @FocusedValue(\.windowKeys) private var keys

    // body lists the sections in sidebar order and the filter item under them.
    var body: some Commands {
        CommandMenu("Go") {
            ForEach(SidebarItem.shown) { item in
                Button(item.title) { keys?.open(item) }
                    .keyboardShortcut(item.key, modifiers: .command)
                    .disabled(keys == nil)
            }
            Divider()
            Button("Filter the List") { keys?.filter?() }
                .keyboardShortcut("f", modifiers: [.command, .option])
                .disabled(keys?.filter == nil)
        }
    }
}

extension Token {
    // swiftUI is the token as the theme in the environment draws it, following the appearance
    // and the contrast setting.
    var swiftUI: ThemeColor { ThemeColor(token: self) }
}

// MainWindowView is the main window: the sidebar, the list pane, and the page. Search has no
// list pane, so the window shows two columns there and three elsewhere.
struct MainWindowView: View {
    // settings loads the people the list pane shows.
    @ObservedObject var settings: SettingsModel
    // owl is the owl's search, which knows whether the sample company is loaded.
    @ObservedObject var owl: SearchModel
    // request is the page the owl asks the window to show.
    @ObservedObject var request: WindowRequest
    // saved holds the pins, saved asks, and pages the window and the owl share.
    @ObservedObject var saved: SavedModel
    // kept holds the questions kept on this Mac and the switch that keeps them.
    @ObservedObject var kept: HistoryModel
    // home reads what changed since the last look for Home.
    @StateObject private var home: HomeModel
    // person reads the person the page shows and what rests on them.
    @StateObject private var person: SearchModel
    // search asks the questions the Search page shows.
    @StateObject private var search: SearchModel
    // mine reads the user's own record for My record.
    @StateObject private var mine: SearchModel
    // record reads Subjects, Channels, and Teams.
    @StateObject private var record: RecordModel
    // area holds the area the Areas page counts.
    @StateObject private var area: AreaModel
    // subjectRow, channelRow, and teamRow are the list pane rows those sections show.
    @State private var subjectRow = 0
    // channelRow is the Channels row the page shows.
    @State private var channelRow = 0
    // teamRow is the Teams row the page shows.
    @State private var teamRow = 0
    // open is the section the window shows, kept under storeKey so the next opening shows it.
    @State private var open: SidebarItem
    // selected is the list pane row the page shows.
    @State private var selected = 0
    // history holds the pages shown before this one, the last one shown last.
    @State private var history: [Place] = []
    // ahead holds the pages Back left, for Forward, the next one last.
    @State private var ahead: [Place] = []
    // askField counts ⌘F presses, each of which puts the caret in the question field.
    @State private var askField = 0
    // filterField counts ⌥⌘F presses, each of which puts the caret in the list pane's filter.
    @State private var filterField = 0
    // peopleRead says the people list has been read once, so an empty list means an empty index.
    @State private var peopleRead = false
    // unread is the person who could not be read and why, nil when the last one was.
    @State private var unread: (id: String, why: String)?
    // personReads counts person reads, so only the newest one says why it failed.
    @State private var personReads = 0
    // wanted is the page asked for before its list was read, nil when none is.
    @State private var wanted: Place?
    // peopleStarted says People has had its first selection, so the start row is picked once a
    // window and the row last shown wins after that.
    @State private var peopleStarted = false
    // sheet is the page or group sheet the window shows, nil when none shows.
    @State private var sheet: SavedSheet?
    // pageRow is the Pages row the page shows.
    @State private var pageRow = 0
    // wantedPage is a page id asked for that the list does not hold, nil when none is.
    @State private var wantedPage: String?
    // deleting is the page Delete Page asks about, nil when it asks about none.
    @State private var deleting: PageRef?
    // rereads counts the times the window read everything again, each of which My record follows.
    @State private var rereads = 0
    // deadLink is the link last pressed when it did not open, nil once another is pressed or another
    // page shows.
    @State private var deadLink: String?
    // openSettings opens the settings window.
    @Environment(\.openSettings) private var openSettings
    // defaults keeps the section last shown and the last look.
    private let defaults: UserDefaults
    // opener opens a link in its own app and reports whether it did.
    private let opener: (URL) -> Bool
    // pickFolder asks for one folder on the first run, nil when none was picked.
    private let pickFolder: () -> URL?
    // presence hears true when the window opens and false when it closes.
    private let presence: @MainActor (Bool) -> Void

    // init reads people and answers through the core settings holds. It keeps what it remembers in
    // defaults, opens links with opener, asks for a folder with pickFolder, and tells presence when it
    // opens and closes, which puts the app in the Dock and takes it out. search answers the Search page,
    // person reads People's page, and record reads Subjects, Channels, and Teams. Each is the window's
    // own model when nil.
    init(settings: SettingsModel, owl: SearchModel, request: WindowRequest, saved: SavedModel, history: HistoryModel,
         defaults: UserDefaults = .standard, opener: @escaping (URL) -> Bool = { NSWorkspace.shared.open($0) },
         search: SearchModel? = nil, person: SearchModel? = nil, record: RecordModel? = nil,
         pickFolder: @escaping () -> URL? = HomeFirstRun.askForFolder,
         presence: @escaping @MainActor (Bool) -> Void = DockPresence.follow) {
        self.defaults = defaults
        self.opener = opener
        self.pickFolder = pickFolder
        self.presence = presence
        self.settings = settings
        self.owl = owl
        self.request = request
        self.saved = saved
        kept = history
        _open = State(initialValue: SidebarItem.first(defaults.string(forKey: SidebarItem.storeKey)))
        _home = StateObject(wrappedValue: HomeModel(defaults: defaults))
        _person = StateObject(wrappedValue: person ?? SearchModel(core: settings.core, defaults: defaults, opener: opener))
        _search = StateObject(wrappedValue: search ?? SearchModel(core: settings.core, defaults: defaults, opener: opener))
        _mine = StateObject(wrappedValue: SearchModel(core: settings.core, defaults: defaults, opener: opener))
        _record = StateObject(wrappedValue: record ?? RecordModel(core: settings.core))
        _area = StateObject(wrappedValue: AreaModel(core: settings.core))
    }

    // body lays out the columns over the color the sidebar's glass takes its tone from.
    var body: some View {
        Group {
            if open == .search {
                NavigationSplitView {
                    sidebar
                } detail: {
                    SearchPage(model: search, openPerson: openPerson, askField: askField,
                               failed: settings.failedSources, openSources: openSources)
                        .toolbar { pageToolbar }
                }
            } else if open == .home {
                NavigationSplitView {
                    sidebar
                } detail: {
                    HomePage(settings: settings, saved: saved, home: home, openSubject: openSubject,
                             openChannel: openChannel, ask: ask, openSettings: showSettings,
                             openSources: openSources, sheet: { sheet = $0 }, pickFolder: pickFolder)
                        .toolbar { pageToolbar }
                }
            } else if open == .history {
                NavigationSplitView {
                    sidebar
                } detail: {
                    HistoryPage(history: kept, ask: ask)
                        .toolbar { pageToolbar }
                }
            } else if open == .sources {
                NavigationSplitView {
                    sidebar
                } detail: {
                    SourcesPage(settings: settings, openSettings: showSettings)
                        .toolbar { pageToolbar }
                }
            } else if open == .myRecord {
                NavigationSplitView {
                    sidebar
                } detail: {
                    MyRecordPage(model: mine, people: people, core: settings.core,
                                 failed: settings.failedSources, openSources: openSources,
                                 openSubject: openSubject, opener: opener, running: settings.busy != nil,
                                 rereads: rereads, onRemoved: removed)
                        .toolbar { pageToolbar }
                }
            } else if open == .areas {
                NavigationSplitView {
                    sidebar
                } detail: {
                    AreasPage(model: area, failed: settings.failedSources, openSources: openSources,
                              openSubject: openSubject)
                        .toolbar { pageToolbar }
                }
            } else {
                NavigationSplitView {
                    sidebar
                } content: {
                    listPane.navigationSplitViewColumnWidth(216)
                } detail: {
                    detailPage.toolbar { pageToolbar }
                }
            }
        }
        .navigationTitle(open.title)
        .focusedSceneValue(\.windowKeys, WindowKeys(
            open: { item in
                if item == .search { askField += 1 }
                if item != open { go(Place(section: item, item: nil)) }
            },
            filter: [.search, .home, .myRecord, .areas, .history, .sources].contains(open) ? nil : { filterField += 1 },
            link: Self.link(open, subject: shownTarget?.kind == .subject ? shownTarget?.key : nil,
                            channel: shownTarget?.kind == .channel ? shownTarget?.key : nil,
                            page: wantedPage == nil && saved.page?.id == shownPage ? shownPage : nil)
        ))
        .containerBackground(Palette.behindSidebar.swiftUI, for: .window)
        .frame(minWidth: 920, minHeight: 666)
        .sheet(item: $sheet) { SavedSheetView(sheet: $0, saved: saved) }
        .alert(NotSaved.title, isPresented: Binding(
            get: { NotSaved.shows(problem: saved.problem, sheet: sheet) },
            set: { if !$0 { saved.problem = nil } }
        )) {
            Button("OK") { saved.problem = nil }
        } message: {
            Text(saved.problem ?? "")
        }
        .task {
            search.onCommit = { question in Task { await kept.record(question) } }
            useCore()
            if settings.status == nil { await settings.loadStatus() }
            if !saved.read { await saved.load() }
            await readPeople()
            await readRecord()
            take()
        }
        .onChange(of: settings.core.map(ObjectIdentifier.init)) {
            useCore()
            Task { await reread() }
        }
        .onChange(of: settings.busy) { old, new in
            if old != nil && new == nil { Task { await reread() } }
        }
        .onChange(of: owl.sample) { _, sample in search.sample = sample }
        .onChange(of: owl.empty) { _, empty in search.empty = empty }
        .onChange(of: selected) { _, row in Task { await show(row) } }
        // Each read starts at once, so the page before is held from the moment the row changes.
        .onChange(of: subjectRow) { _, row in Task.immediate { await showSubject(row) } }
        .onChange(of: teamRow) { _, row in Task.immediate { await showTeam(row) } }
        .onChange(of: pages.map(\.id)) { old, new in keepPage(old: old, new: new) }
        .onChange(of: pageRow) { wantedPage = nil }
        .confirmationDialog(PagesList.deleteTitle(deleting?.name ?? ""), isPresented: Binding(
            get: { deleting != nil },
            set: { if !$0 { deleting = nil } }
        ), presenting: deleting) { page in
            Button("Delete Page", role: .destructive) { Task { await delete(page) } }
        } message: { _ in
            Text(PagesList.deleteMessage)
        }
        .onChange(of: here) { deadLink = nil }
        .onChange(of: request.pending) { _, ask in if ask != nil { take() } }
        .onChange(of: open) { _, item in defaults.set(item.rawValue, forKey: SidebarItem.storeKey) }
        .onAppear { presence(true) }
        .onDisappear {
            if open == .search { search.commit() }
            presence(false)
        }
    }

    // listPane is the open section's list pane, with its filter, groups, and row tooltips from
    // section 7.2 of the design note.
    @ViewBuilder private var listPane: some View {
        let recordRetry: (() -> Void)? = record.listError == nil ? nil : { Task { await readRecord() } }
        switch open {
        case .subjects:
            ListPane(title: "Subjects", rows: record.subjects.map(\.name), keys: record.subjects.map { [$0.name] },
                     selected: $subjectRow, filterField: filterField, loading: !record.read, retry: recordRetry,
                     placeholder: "Filter subjects", filterHelp: "Show subjects whose name has these letters (⌥⌘F)",
                     rowHelp: record.subjects.map(\.heading.words))
        case .channels:
            ListPane(title: "Channels", rows: record.channels.map { ChatApp.label($0.name) },
                     keys: record.channels.map { [$0.name, $0.topic] },
                     selected: $channelRow, filterField: filterField, loading: !record.read, retry: recordRetry,
                     placeholder: "Filter channels", filterHelp: "Show channels whose name or topic matches (⌥⌘F)",
                     rowHelp: record.channels.map(\.topic))
        case .pages:
            ListPane(title: "Pages", rows: pages.map(\.name), keys: pages.map { [$0.name] },
                     selected: $pageRow, filterField: filterField, loading: !saved.read,
                     retry: saved.error == nil ? nil : { Task { await saved.load() } },
                     placeholder: "Filter pages", filterHelp: "Show pages whose name has these letters (⌥⌘F)",
                     rowMenu: { i in AnyView(pageMenu(i)) })
        case .teams:
            ListPane(title: "Teams", rows: record.teams.map(\.name), keys: record.teams.map { [$0.name] },
                     selected: $teamRow, filterField: filterField, loading: !record.read, retry: recordRetry,
                     placeholder: "Filter teams", filterHelp: "Show teams whose name has these letters (⌥⌘F)",
                     groups: teamGroups)
        default:
            ListPane(title: SidebarItem.people.title, rows: people.map(\.name),
                     keys: people.map { [$0.name, $0.title, $0.team] },
                     selected: $selected, filterField: filterField, loading: !peopleRead,
                     retry: settings.peopleError == nil ? nil : { Task { await readPeople() } },
                     rowHelp: people.map { [$0.title, $0.team].filter { !$0.isEmpty }.joined(separator: ", ") })
        }
    }

    // teamGroups labels the teams of record and the code owner groups in the list pane.
    private var teamGroups: [Int: String] {
        var groups: [Int: String] = [:]
        if let first = record.teams.firstIndex(where: { !$0.group }) { groups[first] = "Teams" }
        if let first = record.teams.firstIndex(where: \.group) { groups[first] = "Code owner groups" }
        return groups
    }

    // detailPage is the page beside the list pane for the open section.
    @ViewBuilder private var detailPage: some View {
        switch open {
        case .subjects, .channels, .teams:
            recordPage
        case .pages:
            pagesPage
        default:
            peoplePage
        }
    }

    // recordPage is the Subjects, Channels, or Teams page, or the state of section 11 that stands
    // in its place.
    @ViewBuilder private var recordPage: some View {
        let count = switch open {
        case .subjects: record.subjects.count
        case .channels: record.channels.count
        default: record.teams.count
        }
        if let error = record.listError {
            FailedRead(error: error) { Task { await readRecord() } }
        } else if record.read && count == 0 {
            EmptySection(symbol: open.symbol, sentence: Self.emptySentence(open), link: Self.emptyLink,
                         action: openSources)
        } else if open == .channels {
            if record.channels.indices.contains(channelRow) {
                ChannelPage(channel: record.channels[channelRow], headings: record.headings,
                            chatFailed: settings.failedSources.filter(ChatApp.sources.contains), openSources: openSources,
                            openSubject: openSubject, openLink: openLink, deadLink: deadLink)
            } else {
                LoadingPage()
            }
        } else if open == .subjects, record.subject != nil || record.subjectError != nil {
            HeldPage(late: record.subjectLate, shown: record.subject?.subject ?? "") {
                if let subject = record.subject {
                    SubjectPage(subject: subject, roles: roles, failed: settings.failedSources,
                                openSources: live(openSources), openPerson: live(openPerson),
                                openSubject: live(openSubject), openChannel: live(openChannel),
                                openTeam: live(openTeam), markError: record.markError,
                                undo: { Task { await record.toggleMark() } })
                } else if let error = record.subjectError {
                    FailedRead(error: error) { Task { await showSubject(subjectRow) } }
                }
            }
        } else if open == .teams, record.team != nil || record.teamError != nil {
            HeldPage(late: record.teamLate, shown: record.team?.id ?? "") {
                if let team = record.team {
                    TeamPage(team: team, subjects: Set(record.subjects.map(\.name)), roles: roles,
                             openPerson: live(openPerson), openSubject: live(openSubject))
                } else if let error = record.teamError {
                    FailedRead(error: error) { Task { await showTeam(teamRow) } }
                }
            }
        } else {
            LoadingPage()
        }
    }

    // emptyLink is the words of the link a section with nothing in it shows, by section 11.2.
    static let emptyLink = "Open Sources and data"

    // emptySentence says a section holds nothing yet, by section 11.2.
    static func emptySentence(_ item: SidebarItem) -> String {
        switch item {
        case .subjects: "No subjects yet. Index a source and they show here."
        case .areas: "No subjects yet. Index a source, then name some here to see who is on record for them."
        case .channels: "No channels yet. Channels come from Slack or Microsoft Teams."
        case .teams: "No teams yet. Teams come from the org chart and CODEOWNERS."
        case .myRecord: "Nothing is indexed yet. Index a source and your record can show here."
        default: "Nobody is in the index yet."
        }
    }

    // roles maps each person's id to their title and team, for the rows that name people the core
    // gives without either.
    private var roles: [String: String] {
        Dictionary(settings.people.map { person in
            (person.id, [person.title, person.team].filter { !$0.isEmpty }.joined(separator: ", "))
        }, uniquingKeysWith: { first, _ in first })
    }

    // pages is every page by name ignoring case, as the list pane lists them.
    private var pages: [PageRef] {
        PagesList.sorted(saved.saved?.pages ?? [])
    }

    // shownPage is the id of the page on the selected row, nil with no pages.
    private var shownPage: String? {
        pages.indices.contains(pageRow) ? pages[pageRow].id : nil
    }

    // pagesPage is the selected page, or the state that stands in its place.
    @ViewBuilder private var pagesPage: some View {
        let page = saved.page?.id == shownPage ? saved.page : nil
        Group {
            switch PagesState.pick(read: saved.read, error: saved.error, pages: pages.count,
                                   missing: wantedPage != nil, pageError: saved.pageError, shown: page != nil) {
            case .failed(let error):
                FailedRead(error: error) { Task { await saved.load() } }
            case .missing:
                MissingPage()
            case .none:
                EmptySection(symbol: SidebarItem.pages.symbol, sentence: PagesList.noPages,
                             link: AddToPageItem.newPage, plain: true) { sheet = .newPage(adding: nil) }
            case .pageFailed(let error):
                FailedRead(error: error) { Task { await showPage() } }
            case .page:
                if let page {
                    PageDetail(page: page, actions: nil, openSubject: openSubject, openChannel: openChannel,
                               ask: ask) { kind, key in
                        Task { await saved.removeFromPage(page.id, kind: kind, key: key) }
                    }
                }
            case .loading:
                LoadingPage()
            }
        }
        .task(id: shownPage) { await showPage() }
    }

    // pageMenu is the context menu of the Pages row at i.
    @ViewBuilder private func pageMenu(_ i: Int) -> some View {
        if pages.indices.contains(i) {
            let ref = pages[i]
            Button("Copy Link") { WindowToolbar.copy(WhoToAskLink.page(ref.id).url.absoluteString) }
            Button("Edit Page…") { sheet = editSheet(ref.id) }
            Button("Delete Page…") { deleting = ref }
        }
    }

    // editSheet is the Edit Page sheet for the page with id, holding its name and note.
    private func editSheet(_ id: String) -> SavedSheet? {
        let page = saved.page?.id == id ? saved.page : saved.contents[id]
        guard let page else { return nil }
        return .editPage(id: page.id, name: page.name, note: page.note)
    }

    // showPage reads the page on the selected row.
    private func showPage() async {
        guard let id = shownPage else { return }
        await saved.showPage(id)
    }

    // keepPage keeps the selection on the same page when the list changes: a page just made on
    // Pages is selected, a page asked for that has arrived is selected, and a page renamed keeps
    // its selection as it moves.
    private func keepPage(old: [String], new: [String]) {
        if let wanted = wantedPage, let row = new.firstIndex(of: wanted) {
            wantedPage = nil
            pageRow = row
            return
        }
        let added = Set(new).subtracting(old)
        if open == .pages, added.count == 1, let made = added.first, let row = new.firstIndex(of: made) {
            pageRow = row
            return
        }
        if old.indices.contains(pageRow), let row = new.firstIndex(of: old[pageRow]) {
            pageRow = row
        }
    }

    // delete deletes page once confirmed and drops it from Back and Forward. When it was the page
    // shown, the row now at the same place is selected, or the one before. Any other leaves the
    // selection on its page.
    private func delete(_ page: PageRef) async {
        let (row, count, shown) = (pageRow, pages.count, shownPage == page.id)
        guard await saved.deletePage(page.id) else { return }
        history.removeAll { $0.section == .pages && $0.item == page.id }
        ahead.removeAll { $0.section == .pages && $0.item == page.id }
        if shown { pageRow = PagesList.after(deleting: row, of: count) ?? 0 }
    }

    // useCore points the window's own models at the core the settings hold now.
    private func useCore() {
        person.use(settings.core)
        unread = nil
        search.use(settings.core)
        mine.use(settings.core)
        record.use(settings.core)
        area.use(settings.core)
        search.sample = owl.sample
        search.empty = owl.empty
        // My record was just emptied, so it reads again even when its page read first.
        rereads += 1
    }

    // reread reads every list and answer the window holds again, after a run or on a new core. The
    // question in Search goes first, so one asked while the lists are read is not asked again.
    private func reread() async {
        rereads += 1
        await search.reask()
        await readPeople()
        await readRecord()
        await area.reread()
        await saved.load()
        await showPage()
        await kept.load()
    }

    // removed drops the person with id, whom Remove Me just took out of the index, from everything
    // the window and the owl hold: Back and Forward, every list, answer, and page, and the person the
    // owl shows, whose page may name them.
    private func removed(_ id: String) async {
        let gone = Place(section: .people, item: id)
        history.removeAll { $0 == gone }
        ahead.removeAll { $0 == gone }
        if owl.detail != nil { owl.back() }
        await settings.loadStatus()
        await reread()
        await settings.onIndexChanged?()
    }

    // readRecord reads the Subjects, Channels, and Teams lists, keeps each section on the item it
    // showed, then reads the subject and team their rows show.
    private func readRecord() async {
        let (subjects, channels, teams) = (record.subjects.map(\.id), record.channels.map(\.id), record.teams.map(\.id))
        await record.loadLists()
        subjectRow = KeptRow.row(subjectRow, old: subjects, new: record.subjects.map(\.id))
        channelRow = KeptRow.row(channelRow, old: channels, new: record.channels.map(\.id))
        teamRow = KeptRow.row(teamRow, old: teams, new: record.teams.map(\.id))
        if let place = wanted, [.subjects, .channels, .teams].contains(place.section) { pick(place) }
        await showSubject(subjectRow)
        await showTeam(teamRow)
    }

    // showSubject reads the subject on row into its page.
    private func showSubject(_ row: Int) async {
        guard record.subjects.indices.contains(row) else { return }
        await record.showSubject(record.subjects[row].name)
    }

    // showTeam reads the team on row into its page.
    private func showTeam(_ row: Int) async {
        guard record.teams.indices.contains(row) else { return }
        await record.showTeam(record.teams[row].id)
    }

    // peoplePage is the People page: the person selected, or the state of section 11 that stands
    // in its place while there is no person to show.
    @ViewBuilder private var peoplePage: some View {
        switch PeopleState.pick(listError: settings.peopleError, listRead: peopleRead, count: people.count,
                                personError: unread?.why, shown: person.detail != nil) {
        case .listFailed(let error):
            FailedRead(error: error) { Task { await readPeople() } }
        case .empty:
            EmptySection(symbol: SidebarItem.people.symbol, sentence: "Nobody is in the index yet.",
                         link: Self.emptyLink, action: openSources)
        case .personFailed(let error):
            HeldPage(late: personLate, shown: unread?.id ?? "") {
                FailedRead(error: error) { Task { await show(selected) } }
            }
        case .person:
            if let detail = person.detail {
                HeldPage(late: personLate, shown: detail.id) {
                    PersonPage(person: detail, risk: person.risk, openLink: live(openLink), deadLink: deadLink,
                               roles: roles, openPerson: live(openPerson), openSubject: live(openSubject),
                               openTeam: live(openTeam), failed: settings.failedSources,
                               openSources: live(openSources),
                               openSettings: live(showSettings))
                }
            }
        case .loading:
            LoadingPage()
        }
    }

    // live is action for a link on the open section's page, dropped while that page is still the one
    // before, since its links are for someone or something no longer selected.
    private func live<T>(_ action: @escaping (T) -> Void) -> (T) -> Void {
        { target in
            let late = switch open {
            case .people: personLate
            case .subjects: record.subjectLate
            case .teams: record.teamLate
            default: false
            }
            if !late { action(target) }
        }
    }

    // live is the same for a link that names nothing.
    private func live(_ action: @escaping () -> Void) -> () -> Void {
        let held: (Void) -> Void = live { (_: Void) in action() }
        return { held(()) }
    }

    // personLate says the page still shows someone other than the person selected.
    private var personLate: Bool {
        people.indices.contains(selected) && people[selected].id != (unread?.id ?? person.detail?.id)
    }

    // readPeople reads everyone in the index into the list pane, then the selected person. The
    // window's first read, and the first after the index was empty, selects the first person by name
    // who is on record for a subject. Any other keeps the person shown.
    private func readPeople() async {
        let old = people.map(\.id)
        await settings.loadPeople()
        peopleRead = true
        selected = KeptRow.row(selected, old: old, new: people.map(\.id))
        if people.isEmpty {
            peopleStarted = false
        } else if !peopleStarted {
            peopleStarted = true
            selected = PeopleStart.row(people)
        }
        if let place = wanted, place.section == .people { pick(place) }
        Probe.note("people", "\(settings.people.count) loaded")
        await show(selected)
    }

    // sidebar is the sidebar column at its fixed width.
    private var sidebar: some View {
        SidebarView(open: open, footer: IndexFooter(settings.status), failed: settings.failedSources) {
            if $0 != open { go(Self.place($0)) }
        }
            .navigationSplitViewColumnWidth(200)
    }

    // toolbar is the toolbar with Back and Forward wired to the history.
    private var toolbar: WindowToolbar {
        WindowToolbar(
            back: history.isEmpty ? nil : { step(from: &history, to: &ahead) },
            forward: ahead.isEmpty ? nil : { step(from: &ahead, to: &history) }
        )
    }

    // pageToolbar is the toolbar with the open section's items: Copy as Text on the answer
    // Search shows and on Sources and data, Save Ask on its question, Pin on the subject or channel
    // shown, Add to Page on either, Mark Out of Date on the subject shown, and Refresh Now and Open
    // Settings on Sources and data. Each is disabled while there is nothing to act on.
    private var pageToolbar: WindowToolbar {
        var bar = toolbar
        let question = SavedTarget.ask(search.answered, failure: search.failure)
        let shown = shownTarget
        if open == .sources {
            bar.copyText = { settings.status.map { SourcesData($0, now: settings.statusAt).text } }
            bar.copyHelp = "Copy this page as plain text (⇧⌘C)"
            bar.copied = {}
        } else {
            bar.copyText = { search.answerText }
            bar.copied = { search.commit() }
        }
        bar.refreshNow = RefreshNowItem(enabled: RefreshNowItem.can(settings.status, busy: settings.busy)) {
            Task { await settings.refresh() }
        }
        bar.openSettings = showSettings
        let save = SaveAskItem.make(question, saved: saved)
        bar.saveAsk = SaveAskItem(saved: save.saved, enabled: save.enabled) {
            search.commit()
            await save.toggle()
        }
        bar.pin = PinItem.make(shown, saved: saved)
        let add = AddToPageItem.make(open == .search ? question : shown, saved: saved) {
            sheet = .newPage(adding: $0)
        }
        bar.addToPage = open != .search ? add : AddToPageItem(
            pages: add.pages, holding: add.holding, enabled: add.enabled,
            choose: { id in
                search.commit()
                await add.choose(id)
            },
            start: {
                search.commit()
                add.start()
            }
        )
        let subject = record.listError == nil && !record.subjectLate ? record.subject : nil
        bar.mark = MarkItem(marked: subject?.marked != nil, enabled: subject != nil) {
            Task { await record.toggleMark() }
        }
        let page = open == .pages && wantedPage == nil && saved.page?.id == shownPage ? saved.page : nil
        bar.pageItems = PageItems(shown: page != nil,
                                  new: { sheet = .newPage(adding: nil) },
                                  edit: { if let page { sheet = editSheet(page.id) } },
                                  delete: { deleting = pages.first { $0.id == page?.id } })
        return bar.kept(for: open)
    }

    // shownTarget is the subject or channel the page shows, nil on any other page or while none
    // shows.
    private var shownTarget: SavedTarget? {
        guard record.listError == nil else { return nil }
        switch open {
        case .subjects:
            guard !record.subjectLate, let subject = record.subject else { return nil }
            return SavedTarget(kind: .subject, key: subject.subject)
        case .channels:
            guard record.channels.indices.contains(channelRow) else { return nil }
            return SavedTarget(kind: .channel, key: record.channels[channelRow].id)
        default:
            return nil
        }
    }

    // here is the page the window shows now.
    private var here: Place {
        if let wanted, wanted.section == open { return wanted }
        return switch open {
        case .people: Place(section: open, item: people.indices.contains(selected) ? people[selected].id : nil)
        case .subjects:
            Place(section: open,
                  item: record.subjects.indices.contains(subjectRow) ? record.subjects[subjectRow].id : nil)
        case .channels:
            Place(section: open,
                  item: record.channels.indices.contains(channelRow) ? record.channels[channelRow].id : nil)
        case .teams: Place(section: open, item: record.teams.indices.contains(teamRow) ? record.teams[teamRow].id : nil)
        case .pages: Place(section: open, item: wantedPage ?? shownPage)
        default: Place(section: open, item: nil)
        }
    }

    // go shows place and records the page it leaves, so Back returns to it.
    private func go(_ place: Place) {
        guard place != here else { return }
        history.append(here)
        ahead.removeAll()
        apply(place)
    }

    // step moves to the last page in from, recording the page it leaves in to.
    private func step(from: inout [Place], to: inout [Place]) {
        guard let place = from.popLast() else { return }
        to.append(here)
        apply(place)
    }

    // apply shows place's section and the row its item names.
    private func apply(_ place: Place) {
        if open == .search && place.section != .search { search.commit() }
        open = place.section
        wantedPage = nil
        wanted = nil
        pick(place)
    }

    // pick selects the row place's item names. An item whose list is still being read is kept in
    // wanted, and picked once the list is in.
    private func pick(_ place: Place) {
        wanted = nil
        guard let id = place.item else { return }
        switch place.section {
        case .people:
            guard peopleRead else {
                wanted = place
                return
            }
            peopleStarted = true
            if let row = people.firstIndex(where: { $0.id == id }) { selected = row }
        case .subjects, .channels, .teams:
            guard record.read else {
                wanted = place
                return
            }
            pickRecord(place.section, id)
        case .pages:
            if let row = pages.firstIndex(where: { $0.id == id }) {
                pageRow = row
            } else {
                wantedPage = id
            }
        default: break
        }
    }

    // pickRecord selects the row of the subject, channel, or team with id. A team the list does not
    // hold is read into the page alone.
    private func pickRecord(_ section: SidebarItem, _ id: String) {
        switch section {
        case .subjects: if let row = record.subjects.firstIndex(where: { $0.id == id }) { subjectRow = row }
        case .channels: if let row = record.channels.firstIndex(where: { $0.id == id }) { channelRow = row }
        default:
            if let row = record.teams.firstIndex(where: { $0.id == id }) {
                teamRow = row
            } else {
                Task { await record.showTeam(id) }
            }
        }
    }

    // people is everyone in the index, by name.
    private var people: [ListedPerson] {
        settings.people.sorted { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
    }

    // show reads the person on row into the page, and records why when they could not be read.
    // A read that a newer one overtook changes nothing.
    private func show(_ row: Int) async {
        guard people.indices.contains(row) else { return }
        let id = people[row].id
        personReads += 1
        let mine = personReads
        await person.select(id)
        guard mine == personReads else { return }
        unread = person.detail?.id == id ? nil : (id, person.message ?? "The person could not be read.")
    }

    // take shows the page the owl asked for, if it asked for one. Search asks the owl's question
    // at once, since its field only asks again as it is typed in.
    private func take() {
        switch request.take() {
        case .search(let question):
            ask(question)
        case .person(let id):
            openPerson(id)
        case .section(let item):
            go(Self.place(item))
        case .subject(let name):
            Task {
                if let subject = try? await settings.core?.subject(name) {
                    openSubject(subject.subject)
                } else {
                    ask(name)
                }
            }
        case .page(let id):
            go(Place(section: .pages, item: id))
        case .channel(let idOrName):
            Task {
                if let channel = try? await settings.core?.channel(idOrName) {
                    openChannel(channel.id)
                } else {
                    ask(idOrName)
                }
            }
        case nil:
            break
        }
    }

    // link is the link Copy Link copies for section: Home and History, a page when one shows, a
    // subject, or a channel. Every other section has none, so no link names a person, a team, an
    // area, or an asked question.
    static func link(_ section: SidebarItem, subject: String?, channel: String?, page: String?) -> WhoToAskLink? {
        switch section {
        case .home: .home
        case .history: .history
        case .pages: page.map(WhoToAskLink.page)
        case .subjects: subject.map(WhoToAskLink.subject)
        case .channels: channel.map(WhoToAskLink.channel)
        default: nil
        }
    }

    // place is the page a section target opens: the section with no row picked.
    static func place(_ section: SidebarItem) -> Place {
        Place(section: section, item: nil)
    }

    // ask opens Search and asks question at once, since its field only asks again as it is typed in.
    private func ask(_ question: String) {
        go(Place(section: .search, item: nil))
        search.query = question
        Task { await search.ask(question) }
    }

    // showSettings opens the settings window, where tokens, folders, and the way to index are.
    private func showSettings() {
        SettingsWindow.open(openSettings)
    }

    // openSources opens Sources and data, where each source's failure says why.
    private func openSources() {
        go(Self.place(.sources))
    }

    // openLink opens a person's or a channel's link in its own app, and keeps one that did not open so
    // the page says so under it.
    private func openLink(_ link: String) {
        deadLink = person.openLink(link) ? nil : link
    }

    // openPerson opens People on the person with id, so Back returns to the answer.
    private func openPerson(_ id: String) {
        go(Place(section: .people, item: id))
    }

    // openSubject opens Subjects on the subject called name.
    private func openSubject(_ name: String) {
        go(Place(section: .subjects, item: name))
    }

    // openChannel opens Channels on the channel with id.
    private func openChannel(_ id: String) {
        go(Place(section: .channels, item: id))
    }

    // openTeam opens Teams on the team with id.
    private func openTeam(_ id: String) {
        go(Place(section: .teams, item: id))
    }
}

// PeopleState is what the People page shows, from what has been read so far.
enum PeopleState: Equatable {
    // listFailed is the people list that could not be read, with why.
    case listFailed(String)
    // empty is an index with nobody in it.
    case empty
    // personFailed is the selected person who could not be read, with why.
    case personFailed(String)
    // person is the selected person, read.
    case person
    // loading is a list or a person still being read.
    case loading

    // pick chooses the state. A failed list comes first, since no person can show without it,
    // then an empty index, then a failed person, and the person last read stays shown while the
    // next one loads.
    static func pick(listError: String?, listRead: Bool, count: Int, personError: String?, shown: Bool) -> PeopleState {
        if let listError { return .listFailed(listError) }
        if listRead && count == 0 { return .empty }
        if let personError { return .personFailed(personError) }
        return shown ? .person : .loading
    }
}

// Place is one page the window has shown: a section and the id of the row it shows.
struct Place: Equatable {
    // section is the section shown.
    let section: SidebarItem
    // item is the id of the person, subject, channel, or team shown, nil in a section with no
    // list pane.
    let item: String?
}

// SidebarView is the sidebar: one plain button per section, the open one filled, and the index's
// name and age pinned at the bottom.
struct SidebarView: View {
    // open is the section the window shows.
    let open: SidebarItem
    // footer names the index and says when it was built.
    let footer: IndexFooter
    // failed are the sources that failed their last run, which the Sources and data row marks.
    var failed: [String] = []
    // choose opens a section.
    let choose: (SidebarItem) -> Void
    // scheme picks the open row's fill strength.
    @Environment(\.colorScheme) private var scheme
    // theme gives the open row's fill its text color.
    @Environment(\.theme) private var theme

    // body lists the sections in their groups over the system's glass.
    var body: some View {
        List {
            ForEach(SidebarItem.groups, id: \.1.first!.id) { title, items in
                if let title {
                    Section(title) { ForEach(items) { row($0) } }
                } else {
                    ForEach(items) { row($0) }
                }
            }
        }
        .listStyle(.sidebar)
        .safeAreaInset(edge: .bottom, spacing: 0) { footerLines }
    }

    // row is one section's button, with the open section's fill and weight.
    private func row(_ item: SidebarItem) -> some View {
        Button {
            choose(item)
        } label: {
            HStack(spacing: 8) {
                Label {
                    Text(item.title)
                } icon: {
                    Image(systemName: item.symbol).frame(width: 20)
                }
                    .fontWeight(item == open ? .semibold : .regular)
                    .foregroundStyle(.primary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                if let failure = Self.failure(item, failed: failed) {
                    Image(systemName: SidebarFailure.symbol)
                        .font(.system(size: 12))
                        .foregroundStyle(Palette.failure.swiftUI)
                        .padding(.trailing, 8)
                        .help(failure.help)
                        .accessibilityLabel(failure.label)
                }
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(item.help)
        .accessibilityAddTraits(item == open ? .isSelected : [])
        .accessibilityHint(SpokenText.hint(item.help))
        .listRowBackground(
            item == open
                ? RoundedRectangle(cornerRadius: 6)
                    .fill(theme.color(Palette.text, dark: scheme == .dark, more: false))
                    .opacity(scheme == .dark ? 0.14 : 0.12)
                    .padding(.horizontal, 10)
                : nil
        )
    }

    // failure is the failure symbol item's row carries, by section 6.4: only Sources and data
    // carries one, and only while a source failed its last run. Nil when the row carries none.
    static func failure(_ item: SidebarItem, failed: [String]) -> SidebarFailure? {
        guard item == .sources, let line = FailedSourceLine(failed) else { return nil }
        return SidebarFailure(help: "\(line.lead) \(failed.count == 1 ? "its" : "their") last run.")
    }

    // footerLines names the index and says when it was last built.
    private var footerLines: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(footer.name).fontWeight(.semibold).foregroundStyle(.primary)
            Text(footer.age).foregroundStyle(.secondary)
        }
        .font(.system(size: 11))
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 18)
        .padding(.bottom, 14)
        .padding(.top, 8)
        .help("The index this Mac holds and when it was last built.")
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Index: \(footer.name). \(footer.age).")
    }
}

// SidebarFailure is the failure symbol on the Sources and data row: crimson, the one fixed color
// in the sidebar, on the open row too. The row has no room for the word "failed" in sight, so
// its tooltip and VoiceOver label carry it.
struct SidebarFailure: Equatable {
    // symbol is the symbol's SF Symbol.
    static let symbol = "exclamationmark.triangle.fill"
    // help names the sources, as in "Slack failed its last run.".
    let help: String
    // label is what VoiceOver reads.
    var label = "A source failed."
}

// ListPane is the list pane: a pinned filter bar, then one row per item, with the row the page
// shows in rust.
struct ListPane: View {
    // title names the pane to VoiceOver, as in "People".
    var title = ""
    // rows is the pane's labels, in order.
    let rows: [String]
    // keys holds the words each row is found by, such as a person's name, title, and team.
    let keys: [[String]]
    // selected is the index of the row the page shows.
    @Binding var selected: Int
    // filterField counts ⌥⌘F presses, each of which puts the caret in the filter.
    var filterField = 0
    // loading says the rows are still being read.
    var loading = false
    // retry reads the rows again, set only when the last read failed.
    var retry: (() -> Void)? = nil
    // placeholder is the filter's placeholder.
    var placeholder = "Name, title, or team"
    // filterHelp is the filter's tooltip.
    var filterHelp = "Show people whose name, title, or team matches (⌥⌘F)"
    // rowHelp is each row's tooltip, giving what its label leaves out.
    var rowHelp: [String] = []
    // groups labels the row each group starts at.
    var groups: [Int: String] = [:]
    // rowMenu is each row's context menu, nil when the rows have none.
    var rowMenu: ((Int) -> AnyView)? = nil
    // filter is the text in the filter field.
    @State private var filter = ""
    // focused says the keys are in the list.
    @FocusState private var focused: Bool
    // filtering says the caret is in the filter.
    @FocusState private var filtering: Bool
    // typed is the letters typed into the list in a row, for jumping to a name.
    @State private var typed = ""
    // typedAt is when the last letter was typed, so a pause starts a new jump.
    @State private var typedAt = Date.distantPast
    // picked is the row a click or an arrow key just selected, which stays where it is in the list.
    @State private var picked: Int?
    // waiting says the row selected has yet to be brought into view, since its rows are not in.
    @State private var waiting = false
    // place knows where the rows and the pane's edges are.
    @State private var place = ListPlace()
    // active says the window is the key window.
    @Environment(\.appearsActive) private var active
    // scheme and contrast say when the picked row wears its link-colored edge.
    @Environment(\.colorScheme) private var scheme
    @Environment(\.colorSchemeContrast) private var contrast

    // body stacks the rows under the filter bar and moves the selection on Up and Down.
    var body: some View {
        ScrollViewReader { scroll in
            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(visible, id: \.self) { i in
                        if let label = groupLabel(at: i) {
                            Text(label)
                                .font(.system(size: 11, weight: .semibold))
                                .foregroundStyle(Palette.secondText.swiftUI)
                                .frame(maxWidth: .infinity, minHeight: 13, alignment: .leading)
                                .padding(.top, 8)
                                .padding(.bottom, 3)
                                .padding(.horizontal, 24)
                                .accessibilityAddTraits(.isHeader)
                        }
                        Group {
                            if let rowMenu {
                                row(i).contextMenu { rowMenu(i) }
                            } else {
                                row(i)
                            }
                        }
                        .id(i)
                        .onGeometryChange(for: CGRect.self) {
                            $0.frame(in: .named(ListPlace.space))
                        } action: { place.rows[i] = $0 }
                        .onDisappear { place.rows[i] = nil }
                    }
                }
                .padding(.bottom, 8)
                .coordinateSpace(.named(ListPlace.space))
                if visible.isEmpty { emptyLine }
            }
            .onScrollGeometryChange(for: CGRect.self) {
                CGRect(x: 0, y: $0.contentOffset.y + $0.contentInsets.top, width: $0.containerSize.width,
                       height: $0.containerSize.height - $0.contentInsets.top - $0.contentInsets.bottom)
            } action: { _, shown in place.shown = shown }
            .focusable()
            .focused($focused)
            .accessibilityElement(children: .contain)
            .accessibilityLabel(title)
            .onKeyPress(keys: [.upArrow, .downArrow]) { press in
                let down = press.key == .downArrow
                return move(down ? 1 : -1, toEdge: press.modifiers.contains(.option), scroll)
            }
            .onKeyPress(characters: .alphanumerics) { press in
                guard press.modifiers.isDisjoint(with: [.command, .control, .option]) else { return .ignored }
                return jump(press.characters, scroll)
            }
            .onAppear { reveal(scroll) }
            .onChange(of: selected) { _, row in
                defer { picked = nil }
                if picked != row { reveal(scroll) }
            }
            .onChange(of: rows) { if waiting { reveal(scroll) } }
        }
        .safeAreaInset(edge: .top, spacing: 0) { filterBar }
        .background(Palette.listPane.swiftUI)
        .onChange(of: filter) {
            if let first = visible.first, !visible.contains(selected) { selected = first }
        }
        .onChange(of: filterField) { filtering = true }
    }

    // emptyLine is what the pane shows with no row to list, by section 7.4 of the design note.
    @ViewBuilder private var emptyLine: some View {
        Group {
            switch Self.state(loading: loading, failed: retry != nil, rows: rows.count, filter: filter) {
            case .loading:
                LateSpinner()
            case .failed:
                VStack(alignment: .leading, spacing: 8) {
                    HStack(spacing: 4) {
                        Image(systemName: "exclamationmark.triangle.fill").accessibilityHidden(true)
                        Text("Reading failed.").fontWeight(.semibold)
                    }
                    .foregroundStyle(Palette.failure.swiftUI)
                    Button("Retry") { retry?() }.controlSize(.small)
                }
            case .nothing:
                Text("Nothing here yet.").foregroundStyle(Palette.secondText.swiftUI)
            case .noMatch:
                Text("No match.").foregroundStyle(Palette.secondText.swiftUI)
            case .rows:
                EmptyView()
            }
        }
        .font(.system(size: 12))
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 24)
        .padding(.top, 4)
    }

    // Empty is why the pane has no row to show, or rows when it has some.
    enum Empty: Equatable {
        // loading is rows still being read.
        case loading
        // failed is a read that failed.
        case failed
        // nothing is a list with no rows in the index.
        case nothing
        // noMatch is a filter that hides every row.
        case noMatch
        // rows is a pane with rows to show.
        case rows
    }

    // state says why no row shows, given the rows held and the filter. A failed read comes
    // before a load, so Retry shows while the next read waits.
    static func state(loading: Bool, failed: Bool, rows: Int, filter: String) -> Empty {
        if failed { return .failed }
        if loading && rows == 0 { return .loading }
        if rows == 0 { return .nothing }
        return filter.isEmpty ? .rows : .noMatch
    }

    // reveal brings the selected row into view, in the middle of the pane, and leaves the list alone
    // when the row is in full view already. A filter that hides the row is cleared. With no such row
    // yet it waits for the rows. The keys stay where they are.
    private func reveal(_ scroll: ScrollViewProxy) {
        waiting = !rows.indices.contains(selected)
        guard !waiting else { return }
        if !visible.contains(selected) { filter = "" }
        Task {
            // The rows are placed on the next pass, after a filter is cleared or the pane appears.
            try? await Task.sleep(for: .milliseconds(20))
            guard rows.indices.contains(selected), !place.holds(selected) else { return }
            scroll.scrollTo(selected, anchor: .center)
        }
    }

    // jump selects the first shown row whose label starts with the letters typed in a row, a
    // pause of a second starting over, and brings it into view.
    private func jump(_ letters: String, _ scroll: ScrollViewProxy) -> KeyPress.Result {
        let now = Date()
        typed = now.timeIntervalSince(typedAt) > 1 ? letters : typed + letters
        typedAt = now
        guard let row = Self.firstRow(startingWith: typed, in: visible.map { ($0, rows[$0]) }) else {
            return .handled
        }
        picked = row
        selected = row
        reveal(scroll)
        return .handled
    }

    // firstRow returns the first row whose label starts with prefix, ignoring case and accents.
    static func firstRow(startingWith prefix: String, in rows: [(Int, String)]) -> Int? {
        rows.first { $0.1.range(of: prefix, options: [.anchored, .caseInsensitive, .diacriticInsensitive]) != nil }?.0
    }

    // visible is the rows the filter lets through, in order: each row with a key that holds
    // every word typed, ignoring case and accents.
    private var visible: [Int] {
        rows.indices.filter { Self.matches(keys.indices.contains($0) ? keys[$0] : [rows[$0]], filter) }
    }

    // matches reports whether keys hold every word of filter, ignoring case and accents. An empty
    // filter matches every row.
    static func matches(_ keys: [String], _ filter: String) -> Bool {
        filter.split(separator: " ").allSatisfy { word in
            keys.contains { $0.range(of: word, options: [.caseInsensitive, .diacriticInsensitive]) != nil }
        }
    }

    // row is one label in its fill: the selection color when it is the page's row in an active
    // window, the muted fill with an edge when the window is inactive. In dark with Increase
    // Contrast the selection fill wears a 1.5-point edge in the link color, since the fill alone
    // stands too close to the list pane there.
    private func row(_ i: Int) -> some View {
        let on = i == selected
        return Text(rows[i])
            .font(.system(size: 13, weight: on ? .semibold : .regular))
            .foregroundStyle(on && active ? Palette.onSelection.swiftUI : Palette.text.swiftUI)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 12)
            .padding(.vertical, 4)
            .background {
                if on {
                    RoundedRectangle(cornerRadius: 5)
                        .fill(active ? Palette.selection.swiftUI : Palette.mutedFill.swiftUI)
                        .overlay {
                            if !active {
                                RoundedRectangle(cornerRadius: 5)
                                    .strokeBorder(Palette.controlEdge.swiftUI, lineWidth: 1)
                            } else if scheme == .dark && contrast == .increased {
                                RoundedRectangle(cornerRadius: 5)
                                    .strokeBorder(Palette.link.swiftUI, lineWidth: 1.5)
                            }
                        }
                }
            }
            .contentShape(Rectangle())
            .padding(.horizontal, 12)
            .onTapGesture {
                pick(i)
                focused = true
                Probe.note("B10 click", "row \(i), focused \(focused)")
            }
            .help(rowHelp.indices.contains(i) ? rowHelp[i] : "")
            .accessibilityAddTraits(on ? [.isButton, .isSelected] : .isButton)
            .accessibilityAction { pick(i) }
    }

    // pick selects row i where it stands in the list, as a click does.
    private func pick(_ i: Int) {
        guard i != selected else { return }
        picked = i
        selected = i
    }

    // move steps the selection by delta, or to the last or first shown row when toEdge is set,
    // and keeps the row in view.
    private func move(_ delta: Int, toEdge: Bool = false, _ scroll: ScrollViewProxy) -> KeyPress.Result {
        let shown = visible
        guard !shown.isEmpty else { return .handled }
        let at = shown.firstIndex(of: selected) ?? (delta > 0 ? -1 : shown.count)
        let step = toEdge ? (delta > 0 ? shown.count : -shown.count) : delta
        let next = shown[min(max(at + step, 0), shown.count - 1)]
        Probe.note("B10 arrow", "from \(selected) to \(next)")
        pick(next)
        scroll.scrollTo(next)
        return .handled
    }

    // filterBar is the opaque bar at the top of the pane with its field.
    private var filterBar: some View {
        HStack(spacing: 6) {
            Image(systemName: "line.3.horizontal.decrease")
                .font(.system(size: 11))
                .foregroundStyle(Palette.secondText.swiftUI)
            TextField(placeholder, text: $filter)
                .textFieldStyle(.plain)
                .font(.system(size: 13))
                .focused($filtering)
                .disabled(Self.state(loading: loading, failed: retry != nil, rows: rows.count, filter: "") == .nothing)
                .onSubmit { focused = true }
                .onKeyPress(.downArrow) {
                    focused = true
                    return .handled
                }
                .onKeyPress(.escape) {
                    guard !filter.isEmpty else { return .ignored }
                    filter = ""
                    return .handled
                }
        }
        .padding(.horizontal, 7)
        .frame(width: 192, height: 24)
        .background(Palette.fieldFace.swiftUI, in: RoundedRectangle(cornerRadius: 6))
        .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Palette.controlEdge.swiftUI, lineWidth: 1))
        .padding(.top, 8)
        .padding(.bottom, 8)
        .frame(maxWidth: .infinity)
        .background(Palette.listPane.swiftUI)
        .help(filterHelp)
    }

    // groupLabel returns the label to set above row i: the label of the group i belongs to, when
    // i is the first row of that group the filter lets through.
    private func groupLabel(at i: Int) -> String? {
        guard let start = groups.keys.filter({ $0 <= i }).max(), let label = groups[start] else { return nil }
        let first = visible.first { $0 >= start }
        return first == i ? label : nil
    }
}

// ListPlace is where a list pane's rows and its edges are, read by a scroll and never drawn, so a
// change to it draws nothing again.
@MainActor
final class ListPlace {
    // space names the rows' own space, which scrolls with them.
    static let space = "rows"
    // rows holds the frame of each row laid out.
    var rows: [Int: CGRect] = [:]
    // shown is the part of the rows' space in the pane, under the filter bar.
    var shown = CGRect.zero

    // holds reports whether row is in full view.
    func holds(_ row: Int) -> Bool {
        guard let frame = rows[row] else { return false }
        return frame.minY >= shown.minY - 0.5 && frame.maxY <= shown.maxY + 0.5
    }
}

// ToolbarSlot is one item a page's toolbar can hold on its trailing side, in the order they show.
enum ToolbarSlot: CaseIterable {
    // copyText is Copy as Text.
    case copyText
    // saveAsk is Save Ask.
    case saveAsk
    // pin is Pin.
    case pin
    // addToPage is Add to Page.
    case addToPage
    // mark is Mark Out of Date.
    case mark
    // pageItems is New Page, Edit Page, and Delete Page.
    case pageItems
    // refreshNow is Refresh Now.
    case refreshNow
    // openSettings is Open Settings.
    case openSettings
}

// WindowToolbar is the toolbar: Back and Forward on the leading side, the page's items on the
// trailing side. An item appears only on the pages section 4.6 of the W9 design note names.
struct WindowToolbar: ToolbarContent {
    // back returns to the last page shown, nil when there is none.
    let back: (() -> Void)?
    // forward goes to the page Back left, nil when there is none.
    let forward: (() -> Void)?
    // copyText is the page's text for Copy as Text: absent on a page without the item, and an
    // empty answer when the page has the item and nothing to copy yet.
    var copyText: (() -> String?)? = nil
    // copyHelp is what Copy as Text says it copies.
    var copyHelp = "Copy this answer as plain text (⇧⌘C)"
    // copied runs once Copy as Text has put the text on the pasteboard.
    var copied: () -> Void = {}
    // saveAsk is Save Ask on Search, absent on every other page.
    var saveAsk: SaveAskItem? = nil
    // pin is Pin on Subjects and Channels, absent on every other page.
    var pin: PinItem? = nil
    // addToPage is Add to Page on Subjects, Channels, and Search, absent on every other page.
    var addToPage: AddToPageItem? = nil
    // mark is Mark Out of Date on the Subjects page, absent on every other page.
    var mark: MarkItem? = nil
    // pageItems is New Page, Edit Page, and Delete Page on Pages, absent on every other page.
    var pageItems: PageItems? = nil
    // refreshNow is Refresh Now on Sources and data, absent on every other page.
    var refreshNow: RefreshNowItem? = nil
    // openSettings opens the settings window from Sources and data, absent on every other page.
    var openSettings: (() -> Void)? = nil

    // slots lists the trailing items section holds, in the order they show.
    static func slots(_ section: SidebarItem) -> [ToolbarSlot] {
        switch section {
        case .search: [.copyText, .saveAsk, .addToPage]
        case .subjects: [.pin, .addToPage, .mark]
        case .channels: [.pin, .addToPage]
        case .pages: [.pageItems]
        case .sources: [.copyText, .refreshNow, .openSettings]
        default: []
        }
    }

    // held lists the trailing items this toolbar holds, in the order it shows them.
    var held: [ToolbarSlot] {
        ToolbarSlot.allCases.filter { slot in
            switch slot {
            case .copyText: copyText != nil
            case .saveAsk: saveAsk != nil
            case .pin: pin != nil
            case .addToPage: addToPage != nil
            case .mark: mark != nil
            case .pageItems: pageItems != nil
            case .refreshNow: refreshNow != nil
            case .openSettings: openSettings != nil
            }
        }
    }

    // kept returns this toolbar with only the trailing items section holds.
    func kept(for section: SidebarItem) -> WindowToolbar {
        let keep = Set(Self.slots(section))
        var bar = self
        if !keep.contains(.copyText) { bar.copyText = nil }
        if !keep.contains(.saveAsk) { bar.saveAsk = nil }
        if !keep.contains(.pin) { bar.pin = nil }
        if !keep.contains(.addToPage) { bar.addToPage = nil }
        if !keep.contains(.mark) { bar.mark = nil }
        if !keep.contains(.pageItems) { bar.pageItems = nil }
        if !keep.contains(.refreshNow) { bar.refreshNow = nil }
        if !keep.contains(.openSettings) { bar.openSettings = nil }
        return bar
    }

    // body lays out the items. An item with nothing to act on is disabled, never hidden.
    var body: some ToolbarContent {
        ToolbarItemGroup(placement: .navigation) {
            Button("Back", systemImage: "chevron.left") { back?() }
                .disabled(back == nil)
                .keyboardShortcut("[", modifiers: .command)
                .help("Go back to the last page shown (⌘[)")
            Button("Forward", systemImage: "chevron.right") { forward?() }
                .disabled(forward == nil)
                .keyboardShortcut("]", modifiers: .command)
                .help("Go forward again (⌘])")
        }
        if !held.isEmpty {
            ToolbarItemGroup(placement: .primaryAction) {
                if let copyText {
                    Button("Copy as Text", systemImage: "doc.on.doc") {
                        if let text = copyText() {
                            Self.copy(text)
                            copied()
                        }
                    }
                    .disabled(copyText() == nil)
                    .keyboardShortcut("c", modifiers: [.command, .shift])
                    .help(copyHelp)
                }
                if let saveAsk {
                    Button(SaveAskItem.name, systemImage: saveAsk.symbol) { Task { await saveAsk.toggle() } }
                        .disabled(!saveAsk.enabled)
                        .keyboardShortcut(SaveAskItem.key, modifiers: .command)
                        .help(saveAsk.help)
                        .accessibilityLabel(SaveAskItem.name)
                        .accessibilityValue(saveAsk.value)
                }
                if let pin {
                    Button(PinItem.name, systemImage: pin.symbol) { Task { await pin.toggle() } }
                        .disabled(!pin.enabled)
                        .keyboardShortcut(PinItem.key, modifiers: .command)
                        .help(pin.help)
                        .accessibilityLabel(PinItem.name)
                        .accessibilityValue(pin.value)
                }
                if let addToPage {
                    Menu {
                        AddToPageEntries(item: addToPage)
                    } label: {
                        Label(AddToPageItem.name, systemImage: AddToPageItem.symbol)
                    }
                    .disabled(!addToPage.enabled)
                    .help(AddToPageItem.help)
                    .accessibilityLabel(AddToPageItem.name)
                }
                if let mark {
                    Button(MarkItem.name, systemImage: mark.symbol) { mark.toggle() }
                        .disabled(!mark.enabled)
                        .help(mark.help)
                        .accessibilityLabel(MarkItem.name)
                        .accessibilityValue(mark.marked ? "Marked" : "")
                }
                if let pageItems {
                    Button(PageItems.newName, systemImage: "plus") { pageItems.new() }
                        .keyboardShortcut(PageItems.newKey, modifiers: .command)
                        .help(PageItems.newHelp)
                    Button(PageItems.editName, systemImage: "pencil") { pageItems.edit() }
                        .disabled(!pageItems.shown)
                        .help(PageItems.editHelp)
                    Button(PageItems.deleteName, systemImage: "trash") { pageItems.delete() }
                        .disabled(!pageItems.shown)
                        .help(PageItems.deleteHelp)
                }
                if let refreshNow {
                    Button(RefreshNowItem.name, systemImage: RefreshNowItem.symbol) { refreshNow.refresh() }
                        .disabled(!refreshNow.enabled)
                        .keyboardShortcut(RefreshNowItem.key, modifiers: .command)
                        .help(RefreshNowItem.help)
                }
                if let openSettings {
                    // The app menu's Settings item holds ⌘,, so this item names the key and binds none.
                    Button(OpenSettingsItem.name, systemImage: OpenSettingsItem.symbol) { openSettings() }
                        .help(OpenSettingsItem.help)
                }
            }
        }
    }

    // copy puts text on the general pasteboard as plain text, in place of what was there.
    static func copy(_ text: String, to board: NSPasteboard = .general) {
        board.clearContents()
        board.setString(text, forType: .string)
    }
}

// MarkItem is Mark Out of Date: its state on the subject shown and what a click does. It has no
// key, so a stray key never writes a mark.
struct MarkItem {
    // name is the item's name, the same marked or not.
    static let name = "Mark Out of Date"
    // marked says the subject shown is marked.
    let marked: Bool
    // enabled says a subject is on the page to mark.
    let enabled: Bool
    // toggle marks the subject, or takes the mark off when it is marked.
    let toggle: () -> Void

    // symbol is the clock with a badge, filled while the subject is marked.
    var symbol: String {
        marked ? "clock.badge.exclamationmark.fill" : "clock.badge.exclamationmark"
    }

    // help is the tooltip for the item's state.
    var help: String {
        marked
            ? "You marked this subject out of date. Click to undo. Kept on this Mac"
            : "Say this subject's record is out of date. Kept on this Mac"
    }
}

// RefreshNowItem is Refresh Now on Sources and data: whether it can act and what a click does.
struct RefreshNowItem {
    // name is the item's name.
    static let name = "Refresh Now"
    // symbol is the item's SF Symbol.
    static let symbol = "arrow.clockwise"
    // key is the item's shortcut with Command.
    static let key: KeyEquivalent = "r"
    // help is the item's tooltip.
    static let help = "Read every source again now (⌘R)"
    // enabled says a refresh can run now.
    let enabled: Bool
    // refresh reads every source again.
    let refresh: () -> Void

    // can says a refresh can run: an index was built, it is not the sample company, and no run is
    // going.
    static func can(_ status: IndexStatus?, busy: String?) -> Bool {
        guard let status, busy == nil else { return false }
        return status.builtAt != nil && !status.sample
    }
}

// OpenSettingsItem is Open Settings on Sources and data, which opens the settings window.
enum OpenSettingsItem {
    // name is the item's name.
    static let name = "Open Settings"
    // symbol is the item's SF Symbol.
    static let symbol = "gearshape"
    // help is the item's tooltip.
    static let help = "Tokens, folders, and Open at login are in Settings (⌘,)"
}

// PageItems is New Page, Edit Page, and Delete Page on Pages. Edit and Delete act on the page
// shown and are disabled while none shows.
struct PageItems {
    // newName is New Page's name.
    static let newName = "New Page"
    // newKey is New Page's shortcut with Command.
    static let newKey: KeyEquivalent = "n"
    // newHelp is New Page's tooltip.
    static let newHelp = "Start a new page (⌘N)"
    // editName is Edit Page's name.
    static let editName = "Edit Page"
    // editHelp is Edit Page's tooltip.
    static let editHelp = "Rename this page or change its note"
    // deleteName is Delete Page's name.
    static let deleteName = "Delete Page"
    // deleteHelp is Delete Page's tooltip.
    static let deleteHelp = "Delete this page. Asks first"
    // shown says a page shows for Edit and Delete to act on.
    let shown: Bool
    // new opens the sheet for a new page.
    let new: () -> Void
    // edit opens the sheet for the page shown.
    let edit: () -> Void
    // delete asks before it deletes the page shown.
    let delete: () -> Void
}

// SavedTarget is what Pin, Save Ask, and Add to Page act on: a subject by name, a channel by id,
// or an asked question. It never holds a person or a team.
struct SavedTarget: Hashable {
    // kind says whether the target is a subject, a channel, or a question.
    let kind: PageItemKind
    // key is the subject's name, the channel's id, or the question.
    let key: String

    // pinKind is the pin kind of a subject or a channel, nil for a question.
    var pinKind: PinKind? {
        switch kind {
        case .subject: .subject
        case .channel: .channel
        case .ask: nil
        }
    }

    // ask returns the answered question as a target, nil when it is blank or its ask failed.
    static func ask(_ answered: String, failure: String?) -> SavedTarget? {
        let question = answered.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !question.isEmpty, failure == nil else { return nil }
        return SavedTarget(kind: .ask, key: question)
    }
}

// PinItem is Pin on Subjects and Channels: its state on the subject or channel shown and what a
// click does. It pins to Pinned and unpins from any group.
struct PinItem {
    // name is the item's name, the same pinned or not.
    static let name = "Pin"
    // key is the item's shortcut with Command.
    static let key: KeyEquivalent = "d"
    // pinned says the subject or channel shown is pinned.
    let pinned: Bool
    // enabled says a subject or channel is on the page to pin.
    let enabled: Bool
    // toggle pins the subject or channel, or unpins it when it is pinned.
    let toggle: () async -> Void

    // symbol is the pin, filled while the subject or channel is pinned.
    var symbol: String { pinned ? "pin.fill" : "pin" }

    // help is the tooltip for the item's state.
    var help: String {
        pinned ? "Pinned to Home and the owl. Click to unpin (⌘D)" : "Pin this to Home and the owl (⌘D)"
    }

    // value is what VoiceOver reads after the name.
    var value: String { pinned ? "Pinned" : "" }

    // make builds the item for target through saved. A missing target or a question has nothing
    // to pin, so the item is disabled.
    @MainActor
    static func make(_ target: SavedTarget?, saved: SavedModel) -> PinItem {
        guard let target, let kind = target.pinKind else { return PinItem(pinned: false, enabled: false) {} }
        return PinItem(pinned: saved.isPinned(kind, key: target.key), enabled: true) {
            await saved.togglePin(kind, key: target.key)
        }
    }
}

// SaveAskItem is Save Ask on Search: its state on the answered question and what a click does.
struct SaveAskItem {
    // name is the item's name, the same saved or not.
    static let name = "Save Ask"
    // key is the item's shortcut with Command.
    static let key: KeyEquivalent = "s"
    // saved says the answered question is a saved ask.
    let saved: Bool
    // enabled says a question was answered to save.
    let enabled: Bool
    // toggle saves the question, or removes it when it is saved.
    let toggle: () async -> Void

    // symbol is the bookmark, filled while the question is saved.
    var symbol: String { saved ? "bookmark.fill" : "bookmark" }

    // help is the tooltip for the item's state.
    var help: String {
        saved
            ? "Kept on Home and in the owl. Click to remove (⌘S)"
            : "Keep this question on Home and in the owl (⌘S)"
    }

    // value is what VoiceOver reads after the name.
    var value: String { saved ? "Saved" : "" }

    // make builds the item for target through saved. A missing target or one that is not a
    // question has nothing to save, so the item is disabled.
    @MainActor
    static func make(_ target: SavedTarget?, saved model: SavedModel) -> SaveAskItem {
        guard let target, target.kind == .ask else { return SaveAskItem(saved: false, enabled: false) {} }
        return SaveAskItem(saved: model.isSaved(target.key), enabled: true) {
            await model.toggleAsk(target.key)
        }
    }
}

// AddToPageEntry is one item of the Add to Page menu.
enum AddToPageEntry: Hashable, Identifiable {
    // page is a page by name, checked when the target is already on it.
    case page(id: String, name: String, checked: Bool)
    // divider sets the pages apart from New Page….
    case divider
    // newPage opens the page sheet and adds the target to the page it makes.
    case newPage

    // id tells the entries apart.
    var id: String {
        switch self {
        case .page(let id, _, _): "page \(id)"
        case .divider: "divider"
        case .newPage: "new page"
        }
    }
}

// AddToPageItem is Add to Page: the pages to put the target on, which of them hold it already,
// and New Page….
struct AddToPageItem {
    // name is the item's name.
    static let name = "Add to Page"
    // symbol is the item's SF Symbol.
    static let symbol = "rectangle.stack.badge.plus"
    // help is the item's tooltip.
    static let help = "Add this to one of your pages"
    // newPage is the words of the menu item that makes a page.
    static let newPage = "New Page…"
    // pages are every page.
    let pages: [PageRef]
    // holding holds the ids of the pages the target is on.
    let holding: Set<String>
    // enabled says there is a target to add.
    let enabled: Bool
    // choose adds the target to the page with an id, or takes it off when the page holds it.
    let choose: (String) async -> Void
    // start opens the page sheet for a new page that gets the target.
    let start: () -> Void

    // entries are the menu's items: each page by name ignoring case with its check, a divider,
    // then New Page…, which stands alone when there are no pages.
    var entries: [AddToPageEntry] {
        let rows = PagesList.sorted(pages).map {
            AddToPageEntry.page(id: $0.id, name: $0.name, checked: holding.contains($0.id))
        }
        return rows + (rows.isEmpty ? [] : [.divider]) + [.newPage]
    }

    // make builds the item for target through saved. start gets the target when New Page… is
    // chosen. With no target the item is disabled.
    @MainActor
    static func make(_ target: SavedTarget?, saved: SavedModel,
                     start: @escaping (SavedTarget) -> Void) -> AddToPageItem {
        let pages = saved.saved?.pages ?? []
        guard let target else {
            return AddToPageItem(pages: pages, holding: [], enabled: false, choose: { _ in }, start: {})
        }
        return AddToPageItem(
            pages: pages, holding: saved.pagesHolding(kind: target.kind, key: target.key), enabled: true,
            choose: { id in await saved.toggleOnPage(id, kind: target.kind, key: target.key) },
            start: { start(target) }
        )
    }
}

// AddToPageEntries draws the Add to Page menu's items, for the toolbar and for a context menu.
struct AddToPageEntries: View {
    // item holds the pages and what choosing one does.
    let item: AddToPageItem

    // body lists each page with its check, the divider, and New Page….
    var body: some View {
        ForEach(item.entries) { entry in
            switch entry {
            case .page(let id, let name, let checked):
                Toggle(name, isOn: Binding(get: { checked }, set: { _ in Task { await item.choose(id) } }))
            case .divider:
                Divider()
            case .newPage:
                Button(AddToPageItem.newPage) { item.start() }
            }
        }
    }
}

// SavedSheet is a sheet the window shows for pages and groups, by section 4.7 of the W9 design
// note.
enum SavedSheet: Identifiable, Hashable {
    // newPage makes a page, then puts the target on it when there is one.
    case newPage(adding: SavedTarget?)
    // editPage renames the page with an id or changes its note.
    case editPage(id: String, name: String, note: String)
    // newGroup makes a group by moving the pin into it.
    case newGroup(SavedPin)
    // renameGroup renames the group with a name.
    case renameGroup(String)

    // id tells the sheets apart.
    var id: Self { self }

    // title is the sheet's title.
    var title: String {
        switch self {
        case .newPage: "New Page"
        case .editPage: "Edit Page"
        case .newGroup: "New Group"
        case .renameGroup: "Rename Group"
        }
    }

    // action is the words of the sheet's main button.
    var action: String {
        switch self {
        case .newPage: "Create"
        case .editPage: "Save"
        case .newGroup: "Move"
        case .renameGroup: "Rename"
        }
    }

    // withNote says the sheet has a Note field, as a page sheet does.
    var withNote: Bool {
        switch self {
        case .newPage, .editPage: true
        case .newGroup, .renameGroup: false
        }
    }

    // width is the sheet's width.
    var width: CGFloat { withNote ? 420 : 360 }

    // name is the name the field starts with.
    var name: String {
        switch self {
        case .editPage(_, let name, _): name
        case .renameGroup(let name): name
        case .newPage, .newGroup: ""
        }
    }

    // note is the note the field starts with.
    var note: String {
        if case .editPage(_, _, let note) = self { return note }
        return ""
    }

    // canSubmit says the main button can act: the name holds more than spaces.
    static func canSubmit(_ name: String) -> Bool {
        !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }
}

// SavedSheetView is the page or group sheet: its fields, a refusal under them, then Cancel and the
// main button. A refusal keeps the sheet open, and the main button closes it once the write lands.
struct SavedSheetView: View {
    // sheet says which sheet this is.
    let sheet: SavedSheet
    // saved makes the write and says why the core refused one.
    @ObservedObject var saved: SavedModel
    // name is the text in the Name field.
    @State private var name: String
    // note is the text in the Note field.
    @State private var note: String
    // refusal says why the core refused the last write, nil before one.
    @State private var refusal: String?
    // working says a write is under way, so the main button waits for it.
    @State private var working = false
    // dismiss closes the sheet.
    @Environment(\.dismiss) private var dismiss

    // init starts the fields from what sheet holds.
    init(sheet: SavedSheet, saved: SavedModel) {
        self.sheet = sheet
        self.saved = saved
        _name = State(initialValue: sheet.name)
        _note = State(initialValue: sheet.note)
    }

    // body lays out the title, the fields, the refusal, and the buttons.
    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(sheet.title).font(.system(size: 15, weight: .semibold)).accessibilityAddTraits(.isHeader)
            Form {
                TextField("Name", text: $name, prompt: sheet.withNote ? Text("Page name") : nil)
                    .frame(height: 24)
                if sheet.withNote {
                    TextField("Note", text: $note, prompt: Text("What this page is for"), axis: .vertical)
                        .lineLimit(4, reservesSpace: true)
                        .frame(minHeight: 72, alignment: .top)
                }
            }
            if let refusal {
                Text(refusal)
                    .font(.system(size: 12))
                    .foregroundStyle(Palette.text.swiftUI)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Button(sheet.action, action: submit)
                    .keyboardShortcut(.defaultAction)
                    .disabled(working || !SavedSheet.canSubmit(name))
            }
        }
        .padding(20)
        .frame(width: sheet.width)
    }

    // submit runs the sheet's write, closing the sheet when it lands and showing why when it was
    // refused.
    private func submit() {
        working = true
        Task {
            let why = await write(name.trimmingCharacters(in: .whitespacesAndNewlines))
            working = false
            if let why {
                refusal = why
            } else {
                dismiss()
            }
        }
    }

    // write makes the sheet's change with name and returns why it was refused, nil when it landed.
    // A new page then gets the target the sheet was opened for.
    private func write(_ name: String) async -> String? {
        switch sheet {
        case .newPage(let adding):
            guard let page = await saved.createPage(name: name, note: note) else { return refused() }
            if let adding { await saved.toggleOnPage(page.id, kind: adding.kind, key: adding.key) }
            return nil
        case .editPage(let id, _, _):
            return await saved.editPage(id, name: name, note: note) == nil ? refused() : nil
        case .newGroup(let pin):
            return await saved.movePin(pin.kind, key: pin.key, to: name) ? nil : refused()
        case .renameGroup(let from):
            return await saved.renameGroup(from, to: name) ? nil : refused()
        }
    }

    // refused takes the core's sentence from saved, so the sheet shows it in place of the window's
    // alert.
    private func refused() -> String {
        let why = saved.problem ?? "The index is not open."
        saved.problem = nil
        return why
    }
}

// NotSaved is the window's one alert for a refused write outside a sheet.
enum NotSaved {
    // title is the alert's title.
    static let title = "Not saved"

    // shows says the alert is up: the core refused a write and no sheet is taking the sentence.
    static func shows(problem: String?, sheet: SavedSheet?) -> Bool {
        problem != nil && sheet == nil
    }
}

// DockPresence puts the app in the Dock and Command Tab while the main window is open and takes
// it out when the window closes.
@MainActor
enum DockPresence {
    // follow puts the app in the Dock when the window opens and takes it out when it closes.
    static func follow(_ open: Bool) {
        if open { windowOpened() } else { windowClosed() }
    }

    // windowOpened makes the app a regular app and brings it forward on the next run loop turn,
    // so its menus arrive with it.
    static func windowOpened() {
        NSApp.setActivationPolicy(.regular)
        DispatchQueue.main.async {
            // A cooperative activate() is refused when the app in front has not yielded, and an
            // accessory app launched from Finder or the owl has nothing in front yielding to it.
            NSRunningApplication.current.activate(options: [.activateAllWindows])
            NSApp.windows.first { $0.identifier?.rawValue.hasPrefix(MainWindowID.main) == true }?
                .makeKeyAndOrderFront(nil)
            Probe.note("B11 open", "policy \(NSApp.activationPolicy().rawValue), active \(NSApp.isActive), menus \(NSApp.mainMenu?.items.map(\.title) ?? [])")
            Probe.note("keys", menuKeys(NSApp.mainMenu).joined(separator: "; "))
        }
    }

    // menuKeys lists every menu item with a key as "Menu > Item = key", for the check that no
    // window key collides with a menu key.
    static func menuKeys(_ menu: NSMenu?, path: String = "") -> [String] {
        (menu?.items ?? []).flatMap { item -> [String] in
            let name = path.isEmpty ? item.title : "\(path) > \(item.title)"
            let own = item.keyEquivalent.isEmpty ? [] : ["\(name) = \(item.keyEquivalentModifierMask.rawValue >> 17):\(item.keyEquivalent)"]
            return own + menuKeys(item.submenu, path: name)
        }
    }

    // windowClosed returns the app to the menu bar only.
    static func windowClosed() {
        NSApp.setActivationPolicy(.accessory)
        Probe.note("B11 close", "policy \(NSApp.activationPolicy().rawValue)")
    }
}

// LaunchKind tells a launch at login from one a person started.
@MainActor
enum LaunchKind {
    // atLogin says the current launch event came from the login items.
    static var atLogin: Bool {
        guard let event = NSAppleEventManager.shared().currentAppleEvent,
              event.eventID == kAEOpenApplication
        else { return false }
        return event.paramDescriptor(forKeyword: keyAEPropData)?.enumCodeValue == keyAELaunchedAsLogInItem
    }
}
