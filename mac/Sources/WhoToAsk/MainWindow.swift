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
        case .teams: "person.3"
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
    static let built: Set<SidebarItem> = [.search, .people, .myRecord]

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
}

// WindowKeys is what the Go menu acts on while the main window is in front.
struct WindowKeys {
    // open shows a section, and on Search puts the caret in the question field.
    let open: (SidebarItem) -> Void
    // filter puts the caret in the list pane's filter, nil when the page has no list pane.
    let filter: (() -> Void)?
}

extension FocusedValues {
    // windowKeys is the main window's keys, nil when another window is in front.
    @Entry var windowKeys: WindowKeys?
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
    // swiftUI is the token as a SwiftUI color that follows the appearance.
    var swiftUI: Color { Color(nsColor: color) }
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
    // person reads the person the page shows and what rests on them.
    @StateObject private var person: SearchModel
    // search asks the questions the Search page shows.
    @StateObject private var search: SearchModel
    // mine reads the user's own record for My record.
    @StateObject private var mine: SearchModel
    // open is the section the window shows.
    @State private var open: SidebarItem = .search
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
    // personError says why the selected person could not be read, nil when they were.
    @State private var personError: String?
    // openSettings opens the settings window.
    @Environment(\.openSettings) private var openSettings

    // init reads people and answers through the core settings holds.
    init(settings: SettingsModel, owl: SearchModel, request: WindowRequest) {
        self.settings = settings
        self.owl = owl
        self.request = request
        _person = StateObject(wrappedValue: SearchModel(core: settings.core) { NSWorkspace.shared.open($0) })
        _search = StateObject(wrappedValue: SearchModel(core: settings.core) { NSWorkspace.shared.open($0) })
        _mine = StateObject(wrappedValue: SearchModel(core: settings.core) { NSWorkspace.shared.open($0) })
    }

    // body lays out the columns over the color the sidebar's glass takes its tone from.
    var body: some View {
        Group {
            if open == .search {
                NavigationSplitView {
                    sidebar
                } detail: {
                    SearchPage(model: search, openPerson: openPerson, askField: askField,
                               failed: settings.failedSources, openSettings: showSettings)
                        .toolbar { searchToolbar }
                }
            } else if open == .myRecord {
                NavigationSplitView {
                    sidebar
                } detail: {
                    MyRecordPage(model: mine, people: people, core: settings.core,
                                 failed: settings.failedSources, openSettings: showSettings)
                        .toolbar { toolbar }
                }
            } else {
                NavigationSplitView {
                    sidebar
                } content: {
                    ListPane(title: SidebarItem.people.title, rows: people.map(\.name),
                             keys: people.map { [$0.name, $0.title, $0.team] },
                             selected: $selected, filterField: filterField, loading: !peopleRead,
                             retry: settings.peopleError == nil ? nil : { Task { await readPeople() } })
                        .navigationSplitViewColumnWidth(216)
                } detail: {
                    peoplePage.toolbar { toolbar }
                }
            }
        }
        .navigationTitle(open.title)
        .focusedSceneValue(\.windowKeys, WindowKeys(
            open: { item in
                if item == .search { askField += 1 }
                if item != open { go(Place(section: item, person: nil)) }
            },
            filter: open == .search || open == .myRecord ? nil : { filterField += 1 }
        ))
        .containerBackground(Palette.behindSidebar.swiftUI, for: .window)
        .frame(minWidth: 920, minHeight: 666)
        .task {
            person.use(settings.core)
            search.use(settings.core)
            mine.use(settings.core)
            search.sample = owl.sample
            search.empty = owl.empty
            if settings.status == nil { await settings.loadStatus() }
            await readPeople()
            take()
        }
        .onChange(of: selected) { _, row in Task { await show(row) } }
        .onChange(of: request.pending) { _, ask in if ask != nil { take() } }
        .onAppear { DockPresence.windowOpened() }
        .onDisappear { DockPresence.windowClosed() }
    }

    // peoplePage is the People page: the person selected, or the state of section 11 that stands
    // in its place while there is no person to show.
    @ViewBuilder private var peoplePage: some View {
        switch PeopleState.pick(listError: settings.peopleError, listRead: peopleRead, count: people.count,
                                personError: personError, shown: person.detail != nil) {
        case .listFailed(let error):
            FailedRead(error: error) { Task { await readPeople() } }
        case .empty:
            EmptySection(symbol: SidebarItem.people.symbol, sentence: "Nobody is in the index yet.",
                         link: "Open Settings", action: showSettings)
        case .personFailed(let error):
            FailedRead(error: error) { Task { await show(selected) } }
        case .person:
            if let detail = person.detail {
                PersonPage(person: detail, risk: person.risk, model: person, openPerson: openPerson,
                           failed: settings.failedSources, openSettings: showSettings)
            }
        case .loading:
            LoadingPage()
        }
    }

    // readPeople reads everyone in the index into the list pane, then the selected person.
    private func readPeople() async {
        await settings.loadPeople()
        peopleRead = true
        Probe.note("people", "\(settings.people.count) loaded")
        await show(selected)
    }

    // sidebar is the sidebar column at its fixed width.
    private var sidebar: some View {
        SidebarView(open: open, footer: IndexFooter(settings.status)) { go(Place(section: $0, person: nil)) }.navigationSplitViewColumnWidth(200)
    }

    // toolbar is the toolbar with Back and Forward wired to the history.
    private var toolbar: WindowToolbar {
        WindowToolbar(
            back: history.isEmpty ? nil : { step(from: &history, to: &ahead) },
            forward: ahead.isEmpty ? nil : { step(from: &ahead, to: &history) }
        )
    }

    // searchToolbar is the toolbar with Copy as Text copying the answer Search shows.
    private var searchToolbar: WindowToolbar {
        var bar = toolbar
        bar.copyText = { search.answerText }
        return bar
    }

    // here is the page the window shows now.
    private var here: Place {
        Place(section: open, person: open != .people || !people.indices.contains(selected) ? nil : people[selected].id)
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

    // apply shows place's section and, in People, its person.
    private func apply(_ place: Place) {
        open = place.section
        if let id = place.person, let row = people.firstIndex(where: { $0.id == id }) {
            selected = row
        }
    }

    // people is everyone in the index, by name.
    private var people: [ListedPerson] {
        settings.people.sorted { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
    }

    // show reads the person on row into the page, and records why when they could not be read.
    // A read that a newer selection overtook changes nothing.
    private func show(_ row: Int) async {
        guard people.indices.contains(row) else { return }
        let id = people[row].id
        await person.select(id)
        guard people.indices.contains(selected), people[selected].id == id else { return }
        personError = person.detail?.id == id ? nil : (person.message ?? "The person could not be read.")
    }

    // take shows the page the owl asked for, if it asked for one. Search asks the owl's question
    // at once, since its field only asks again as it is typed in.
    private func take() {
        switch request.take() {
        case .search(let question):
            go(Place(section: .search, person: nil))
            search.query = question
            Task { await search.ask(question) }
        case .person(let id):
            openPerson(id)
        case nil:
            break
        }
    }

    // showSettings opens the settings window, where a source's failure and the way to index are.
    private func showSettings() {
        SettingsWindow.open(openSettings)
    }

    // openPerson opens People on the person with id, so Back returns to the answer.
    private func openPerson(_ id: String) {
        go(Place(section: .people, person: id))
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

// Place is one page the window has shown: a section and, in People, the person.
struct Place: Equatable {
    // section is the section shown.
    let section: SidebarItem
    // person is the id of the person shown, nil outside People.
    let person: String?
}

// SidebarView is the sidebar: one plain button per section, the open one filled, and the index's
// name and age pinned at the bottom.
struct SidebarView: View {
    // open is the section the window shows.
    let open: SidebarItem
    // footer names the index and says when it was built.
    let footer: IndexFooter
    // choose opens a section.
    let choose: (SidebarItem) -> Void
    // scheme picks the open row's fill strength.
    @Environment(\.colorScheme) private var scheme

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
            Label(item.title, systemImage: item.symbol)
                .fontWeight(item == open ? .semibold : .regular)
                .foregroundStyle(.primary)
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(item.help)
        .accessibilityAddTraits(item == open ? .isSelected : [])
        .accessibilityHint(SpokenText.hint(item.help))
        .listRowBackground(
            item == open
                ? RoundedRectangle(cornerRadius: 6)
                    .fill(Color(nsColor: Palette.color(Palette.text.value(dark: scheme == .dark, more: false))))
                    .opacity(scheme == .dark ? 0.14 : 0.12)
                    .padding(.horizontal, 10)
                : nil
        )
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
    // active says the window is the key window.
    @Environment(\.appearsActive) private var active

    // body stacks the rows under the filter bar and moves the selection on Up and Down.
    var body: some View {
        ScrollViewReader { scroll in
            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(visible, id: \.self) { i in
                        row(i).id(i)
                    }
                }
                .padding(.bottom, 8)
                if visible.isEmpty { emptyLine }
            }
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

    // jump selects the first shown row whose label starts with the letters typed in a row, a
    // pause of a second starting over, and keeps it in view.
    private func jump(_ letters: String, _ scroll: ScrollViewProxy) -> KeyPress.Result {
        let now = Date()
        typed = now.timeIntervalSince(typedAt) > 1 ? letters : typed + letters
        typedAt = now
        guard let row = Self.firstRow(startingWith: typed, in: visible.map { ($0, rows[$0]) }) else {
            return .handled
        }
        selected = row
        scroll.scrollTo(row)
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

    // row is one label in its fill: rust when it is the page's row in an active window, the
    // muted fill with an edge when the window is inactive.
    private func row(_ i: Int) -> some View {
        let on = i == selected
        return Text(rows[i])
            .font(.system(size: 13, weight: on ? .semibold : .regular))
            .foregroundStyle(on && active ? Palette.rustLabel.swiftUI : Palette.text.swiftUI)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 12)
            .padding(.vertical, 4)
            .background {
                if on {
                    RoundedRectangle(cornerRadius: 5)
                        .fill(active ? Palette.rustFill.swiftUI : Palette.mutedFill.swiftUI)
                        .overlay {
                            if !active {
                                RoundedRectangle(cornerRadius: 5)
                                    .strokeBorder(Palette.controlEdge.swiftUI, lineWidth: 1)
                            }
                        }
                }
            }
            .contentShape(Rectangle())
            .padding(.horizontal, 12)
            .onTapGesture {
                selected = i
                focused = true
                Probe.note("B10 click", "row \(i), focused \(focused)")
            }
            .accessibilityAddTraits(on ? [.isButton, .isSelected] : .isButton)
            .accessibilityAction { selected = i }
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
        selected = next
        scroll.scrollTo(next)
        return .handled
    }

    // filterBar is the opaque bar at the top of the pane with its field.
    private var filterBar: some View {
        HStack(spacing: 6) {
            Image(systemName: "line.3.horizontal.decrease")
                .font(.system(size: 11))
                .foregroundStyle(Palette.secondText.swiftUI)
            TextField("Name, title, or team", text: $filter)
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
        .help("Show people whose name, title, or team matches (⌥⌘F)")
    }
}

// WindowToolbar is the toolbar: Back and Forward on the leading side, the page's items on the
// trailing side. An item appears only on the pages section 8.2 of the design note names, and only
// once its unit builds it, so Pin and Add to Page wait for Home and Pages.
struct WindowToolbar: ToolbarContent {
    // back returns to the last page shown, nil when there is none.
    let back: (() -> Void)?
    // forward goes to the page Back left, nil when there is none.
    let forward: (() -> Void)?
    // copyText is the page's text for Copy as Text: absent on a page without the item, and an
    // empty answer when the page has the item and nothing to copy yet.
    var copyText: (() -> String?)? = nil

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
        if let copyText {
            ToolbarItemGroup(placement: .primaryAction) {
                Button("Copy as Text", systemImage: "doc.on.doc") {
                    if let text = copyText() { Self.copy(text) }
                }
                .disabled(copyText() == nil)
                .keyboardShortcut("c", modifiers: [.command, .shift])
                .help("Copy this answer as plain text (⇧⌘C)")
            }
        }
    }

    // copy puts text on the general pasteboard as plain text, in place of what was there.
    static func copy(_ text: String, to board: NSPasteboard = .general) {
        board.clearContents()
        board.setString(text, forType: .string)
    }
}

// DockPresence puts the app in the Dock and Command Tab while the main window is open and takes
// it out when the window closes.
@MainActor
enum DockPresence {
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
