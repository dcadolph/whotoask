import AppKit
import SwiftUI
import WhoToAskKit

// HomePage is the Home section by section 4 of the W9 design note: pins, saved asks, and what
// changed since the last look in three columns, or the three ways to start on an empty index.
struct HomePage: View {
    // settings holds the index's status, the failed sources, and the runs the first run starts.
    @ObservedObject var settings: SettingsModel
    // saved holds the pins and saved asks.
    @ObservedObject var saved: SavedModel
    // home reads what changed since the last look.
    @ObservedObject var home: HomeModel
    // openSubject opens Subjects on a subject.
    let openSubject: (String) -> Void
    // openChannel opens Channels on a channel by id.
    let openChannel: (String) -> Void
    // ask opens Search and asks a question.
    let ask: (String) -> Void
    // openSettings opens the settings window.
    let openSettings: () -> Void
    // openSources opens Sources and data, where a failed source's link goes.
    var openSources: () -> Void = {}
    // sheet opens the window's page or group sheet.
    var sheet: (SavedSheet) -> Void = { _ in }
    // pickFolder asks for one folder, nil when none was picked.
    var pickFolder: () -> URL? = HomeFirstRun.askForFolder
    // statusRead says Home's own read of the status finished.
    @State private var statusRead = false

    // state is what the page shows from what has been read so far.
    private var state: HomeState {
        HomeState.pick(coreOpen: settings.core != nil, status: settings.status,
                       statusRead: statusRead || settings.status != nil,
                       savedError: saved.error, changesError: home.changesError)
    }

    // body shows the page for the state, reads on appear, and reads again after a run or a new
    // core. Leaving Home or closing the window moves the last look.
    var body: some View {
        Group {
            switch state {
            case .loading:
                LoadingPage()
            case .failed(let error):
                HomeFrame { _ in
                    HomeTitle(footer: IndexFooter(settings.status))
                    FailedLines(error: error) { Task { await read(status: true) } }.padding(.top, 16)
                }
            case .firstRun:
                HomeFirstRun(settings: settings, openSettings: openSettings, pickFolder: pickFolder)
            case .ready:
                HomeReady(footer: IndexFooter(settings.status), sample: settings.status?.sample == true,
                          failed: settings.failedSources,
                          saved: saved, changes: changes, openSources: openSources,
                          openPin: openPin, ask: ask, sheet: sheet)
            }
        }
        .task { await read(status: false) }
        .onChange(of: settings.busy) { old, new in
            if old != nil && new == nil { Task { await read(status: false) } }
        }
        .onChange(of: settings.core.map(ObjectIdentifier.init)) { Task { await read(status: false) } }
        .onDisappear { home.left() }
    }

    // changes are the change groups to show, nil before the first read.
    private var changes: HomeChanges? {
        home.changes.map { HomeChanges.groups($0, people: settings.status?.people ?? 0) }
    }

    // read reads the status when it has not been read or when status is set, then the saved
    // items and the changes.
    private func read(status: Bool) async {
        if status || settings.status == nil { await settings.loadStatus() }
        statusRead = true
        await saved.load()
        await home.load(core: settings.core)
    }

    // openPin opens the pin's subject or channel.
    private func openPin(_ pin: SavedPin) {
        switch pin.kind {
        case .subject: openSubject(pin.key)
        case .channel: openChannel(pin.key)
        }
    }
}

// HomeFrame is Home's one scroll view on the page color, 24 from each side, 16 above, and 24
// below, handing the Home grid at its width to its content.
struct HomeFrame<Content: View>: View {
    // content is the page's parts, top to bottom.
    @ViewBuilder let content: (PageGrid) -> Content
    // width is the width the page is given.
    @State private var width = PageGrid.Kind.home.standard

    // body scrolls the content.
    var body: some View {
        let grid = PageGrid(.home, width: width)
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                content(grid)
            }
            .padding(.horizontal, 24)
            .padding(.top, 16)
            .padding(.bottom, 24)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .background(Palette.page.swiftUI)
        .grid(grid, width: $width)
    }
}

extension PageGrid {
    // homeTracks are Home's three column widths.
    var homeTracks: [CGFloat] { [track(from: 0, span: 4), track(from: 4, span: 4), track(from: 8, span: 4)] }
}

// HomeTitle is Home's title and its sub line naming the index and its age.
struct HomeTitle: View {
    // footer names the index and says when it was built.
    let footer: IndexFooter

    // body stacks the title over the sub line.
    var body: some View {
        PageTitle(text: "Home")
        Text("\(footer.name). \(footer.age).")
            .font(.system(size: 13))
            .foregroundStyle(Palette.secondText.swiftUI)
            .measured()
            .padding(.top, 4)
    }
}

// HomeReady is Home with an index: the title, the failure line, then the three heads in one row
// and the three stacks under them, each ending where it ends.
struct HomeReady: View {
    // footer names the index and says when it was built.
    let footer: IndexFooter
    // sample says the index holds the sample company, which shows the example questions.
    var sample = false
    // failed are the sources that failed their last run.
    let failed: [String]
    // saved holds the pins and saved asks.
    @ObservedObject var saved: SavedModel
    // changes are the change groups, nil before the first read.
    let changes: HomeChanges?
    // openSources opens Sources and data, where a failure is explained.
    let openSources: () -> Void
    // openPin opens a pin's subject or channel.
    let openPin: (SavedPin) -> Void
    // ask opens Search and asks a question.
    let ask: (String) -> Void
    // sheet opens the window's page or group sheet.
    var sheet: (SavedSheet) -> Void = { _ in }
    // shownAll holds the change groups opened in full by Show all.
    @State private var shownAll: Set<String> = []

    // heads are the three column heads in order.
    static let heads = ["Pins", "Saved asks", "Changes since you last looked"]

    // body lays the title over the columns.
    var body: some View {
        HomeFrame { grid in
            HomeTitle(footer: footer)
            FailedSourceNote(sources: failed, open: openSources)
            if sample {
                Text(SampleAsks.intro)
                    .font(.system(size: 13))
                    .foregroundStyle(Palette.text.swiftUI)
                    .measured()
                    .padding(.top, 16)
                TryAsking(ask: ask).padding(.top, 8)
            }
            let tracks = grid.homeTracks
            Grid(alignment: .topLeading, horizontalSpacing: PageGrid.gap, verticalSpacing: 0) {
                GridRow(alignment: .bottom) {
                    ForEach(Self.heads.indices, id: \.self) { i in
                        HeadLabel(Self.heads[i]).frame(width: tracks[i])
                    }
                }
                GridRow(alignment: .top) {
                    pins.frame(width: tracks[0], alignment: .topLeading)
                    asks.frame(width: tracks[1], alignment: .topLeading)
                    changeColumn.frame(width: tracks[2], alignment: .topLeading)
                }
            }
            .padding(.top, 16)
        }
    }

    // pins lists each group's pins under its label, or says nothing is pinned.
    @ViewBuilder private var pins: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let kept = saved.saved {
                let rows = HomePins.rows(kept.groups)
                if rows.isEmpty { EmptyRow(text: HomePins.empty) }
                ForEach(rows.indices, id: \.self) { i in
                    switch rows[i] {
                    case .group(let name):
                        GroupRow(text: name).contextMenu {
                            Button("Rename Group…") { sheet(.renameGroup(name)) }
                        }
                    case .pin(let pin): pinRow(pin, groups: kept.groups.map(\.name))
                    }
                }
            }
        }
    }

    // pinRow is one pin: its kind's symbol, then its name as a link, or in second text with no
    // link when the index no longer holds it. Its menu unpins it or moves it to another group or
    // a new one.
    private func pinRow(_ pin: SavedPin, groups: [String]) -> some View {
        let label = HomePins.label(pin)
        let others = HomePins.others(pin, groups: groups, in: saved.saved)
        return HStack(spacing: 6) {
            Image(systemName: HomePins.symbol(pin.kind))
                .font(.system(size: 12))
                .foregroundStyle(Palette.secondText.swiftUI)
                .accessibilityHidden(true)
            if pin.present {
                TextLink(text: label, help: HomePins.help(pin)) { openPin(pin) }
            } else {
                Text(label).foregroundStyle(Palette.secondText.swiftUI).help(HomePins.help(pin))
            }
        }
        .font(.system(size: 13))
        .frame(maxWidth: .infinity, minHeight: 16, alignment: .leading)
        .padding(.vertical, 6)
        .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
        .padding(.bottom, 1)
        .contentShape(Rectangle())
        .contextMenu {
            Button("Unpin") { Task { await saved.unpin(pin.kind, key: pin.key) } }
            Menu("Move to Group") {
                ForEach(others, id: \.self) { group in
                    Button(group) { Task { await saved.movePin(pin.kind, key: pin.key, to: group) } }
                }
                if !others.isEmpty { Divider() }
                Button("New Group…") { sheet(.newGroup(pin)) }
            }
        }
    }

    // asks lists the saved questions newest first, each a link that asks it on Search.
    @ViewBuilder private var asks: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let kept = saved.saved {
                if kept.asks.isEmpty { EmptyRow(text: HomePins.noAsks) }
                ForEach(kept.asks, id: \.self) { question in
                    askRow(question)
                }
            }
        }
    }

    // askRow is one saved question as a link that wraps, with a menu that removes it or puts it
    // on a page or a new one.
    private func askRow(_ question: String) -> some View {
        TextLink(text: question) { ask(question) }
            .font(.system(size: 13))
            .multilineTextAlignment(.leading)
            .fixedSize(horizontal: false, vertical: true)
            .frame(maxWidth: .infinity, minHeight: 16, alignment: .leading)
            .padding(.vertical, 6)
            .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
            .padding(.bottom, 1)
            .contentShape(Rectangle())
            .contextMenu {
                Button("Remove Saved Ask") { Task { await saved.toggleAsk(question) } }
                Menu(AddToPageItem.name) {
                    AddToPageEntries(item: AddToPageItem.make(SavedTarget(kind: .ask, key: question), saved: saved) {
                        sheet(.newPage(adding: $0))
                    })
                }
            }
    }

    // changeColumn lists what changed by group, or the one line when everything is new.
    @ViewBuilder private var changeColumn: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let changes {
                let rows = HomeChangeRow.rows(changes, shownAll: shownAll)
                ForEach(rows.indices, id: \.self) { i in
                    switch rows[i] {
                    case .label(let label): GroupRow(text: label)
                    case .name(let name): changeLine(name)
                    case .line(let line): changeLine(line)
                    case .empty(let line): EmptyRow(text: line)
                    case .showAll(let label):
                        TextLink(text: HomeChangeRow.showAll) {
                            shownAll.insert(label)
                        }
                        .font(.system(size: 13))
                        .frame(maxWidth: .infinity, minHeight: 16, alignment: .leading)
                        .padding(.vertical, 6)
                        .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
                        .padding(.bottom, 1)
                    }
                }
            }
        }
    }

    // changeLine is one line of the changes column in 13 text color.
    private func changeLine(_ text: String) -> some View {
        Text(text)
            .font(.system(size: 13))
            .foregroundStyle(Palette.text.swiftUI)
            .fixedSize(horizontal: false, vertical: true)
            .frame(maxWidth: .infinity, minHeight: 16, alignment: .leading)
            .padding(.vertical, 6)
            .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
            .padding(.bottom, 1)
    }
}

// HomePinRow is one row of Home's pins column: a group label or a pin.
enum HomePinRow: Equatable {
    // group is a group's label.
    case group(String)
    // pin is one pin.
    case pin(SavedPin)
}

// HomePins words Home's pins and saved asks.
enum HomePins {
    // empty is the pins column with nothing pinned.
    static let empty = "Nothing pinned. Use Pin on a subject or a channel."
    // noAsks is the saved asks column with nothing saved.
    static let noAsks = "No saved asks. Use Save Ask on Search."
    // absent is the tooltip of a pin the index no longer holds.
    static let absent = "Not in the index now. It may come back on the next refresh."

    // rows lists each group's label and then its pins, in the order made and pinned. The label is
    // left out when the only group is the default one.
    static func rows(_ groups: [PinGroupAnswer]) -> [HomePinRow] {
        let held = groups.filter { !$0.pins.isEmpty }
        let labeled = !(held.count == 1 && held[0].name == "Pinned")
        return held.flatMap { group in
            (labeled ? [HomePinRow.group(group.name)] : []) + group.pins.map(HomePinRow.pin)
        }
    }

    // label is the pin's name, a channel's as "#name".
    static func label(_ pin: SavedPin) -> String {
        pin.kind == .channel ? ChatApp.label(pin.name) : pin.name
    }

    // symbol is the pin kind's SF Symbol.
    static func symbol(_ kind: PinKind) -> String {
        kind == .channel ? "number" : "tag"
    }

    // help is the pin's tooltip: what a click and a right-click do, or that it is gone for now.
    static func help(_ pin: SavedPin) -> String {
        pin.present ? "Open \(label(pin)). Right-click to unpin or move it" : absent
    }

    // group returns the name of the group that holds pin, nil when none does.
    static func group(of pin: SavedPin, in saved: SavedAnswer?) -> String? {
        saved?.groups.first { $0.pins.contains { $0.kind == pin.kind && $0.key == pin.key } }?.name
    }

    // others returns the groups pin can move to, every group but its own, by name ignoring case.
    static func others(_ pin: SavedPin, groups: [String], in saved: SavedAnswer?) -> [String] {
        let own = group(of: pin, in: saved)
        return groups.filter { $0 != own }.sorted { $0.localizedCaseInsensitiveCompare($1) == .orderedAscending }
    }
}

// HomeChangeRow is one row of Home's changes column.
enum HomeChangeRow: Equatable {
    // label is a group's label.
    case label(String)
    // name is one name in a group.
    case name(String)
    // showAll is the link that opens the group with this label in full.
    case showAll(String)
    // line is the one line that stands for every group when everything is new.
    case line(String)
    // empty is the column with nothing changed.
    case empty(String)

    // limit is how many names a group shows before Show all.
    static let limit = 12
    // showAll is the words of the link that opens a group in full.
    static let showAll = "Show all"
    // nothing is the column with nothing changed.
    static let nothing = "Nothing changed since you last looked."

    // rows lists the column's rows: each group's label and its first names, with Show all on a
    // group past the limit unless shownAll holds its label.
    static func rows(_ changes: HomeChanges, shownAll: Set<String>) -> [HomeChangeRow] {
        switch changes {
        case .everythingNew:
            return [.line(HomeChanges.everythingNewLine)]
        case .groups(let groups):
            if groups.isEmpty { return [.empty(nothing)] }
            return groups.flatMap { group -> [HomeChangeRow] in
                let full = shownAll.contains(group.label) || group.names.count <= limit
                let names = full ? group.names : Array(group.names.prefix(limit))
                return [.label(group.label)] + names.map(HomeChangeRow.name) + (full ? [] : [.showAll(group.label)])
            }
        }
    }

    // text is the words the row shows.
    var text: String {
        switch self {
        case .label(let text), .name(let text), .line(let text), .empty(let text): text
        case .showAll: Self.showAll
        }
    }
}

// HomeWay is one of the three ways to start on Home's first run.
struct HomeWay: Equatable {
    // title is the way's title.
    let title: String
    // text says what the way does.
    let text: String
    // button is the button's words.
    let button: String
    // help is the button's tooltip.
    let help: String
}

// HomeFirstRun is Home on an empty index by section 4.3 of the W9 design note: the app's icon,
// the sentence, the lead, the three ways to start, the run going, and what each column will hold.
struct HomeFirstRun: View {
    // settings runs the way picked and says how it went.
    @ObservedObject var settings: SettingsModel
    // openSettings opens the settings window.
    let openSettings: () -> Void
    // pickFolder asks for one folder, nil when none was picked.
    var pickFolder: () -> URL? = Self.askForFolder

    // sentence is the page's title line.
    static let sentence = "I know nothing yet."
    // lead says what the app does and where to start.
    static let lead = "WhoToAsk reads the tools your team already uses and answers who to ask, with the "
        + "reason and the channel. The index stays on this Mac. Start with one of these three."
    // samplePeople is how many people the bundled sample company holds.
    static let samplePeople = 220
    // ways are the three ways to start, in order.
    static let ways = [
        HomeWay(title: "Pick a folder",
                text: "Reads the git history of the repositories in a folder you choose. No token is needed, "
                    + "and nothing is fetched.",
                button: "Choose Folder…", help: "Choose a folder of repositories to read (Return)"),
        HomeWay(title: "Add a token",
                text: "Slack, Microsoft Teams, GitHub, Jira, Confluence, or PagerDuty. Each uses your own token, kept in the "
                    + "Keychain.",
                button: "Add a Source…", help: "Open Settings to add a token for a source"),
        HomeWay(title: "Load the sample company",
                text: "A made-up company of \(samplePeople) people, to try every section first. Loading it "
                    + "never replaces real data.",
                button: "Load Sample Company", help: "Load a made-up company to try every section with no token"),
    ]
    // heads are the three Home heads, each with the line of what will show under it.
    static let heads = [
        ("Pins", "Subjects and channels you pin show here."),
        ("Saved asks", "Questions you save on Search show here."),
        ("Changes since you last looked", "What joins or leaves the index shows here."),
    ]

    // body stacks the parts on the Home grid.
    var body: some View {
        HomeFrame { grid in
            let tracks = grid.homeTracks
            Image(nsImage: NSApplication.shared.applicationIconImage)
                .resizable()
                .frame(width: 64, height: 64)
                .accessibilityLabel("WhoToAsk")
                .padding(.top, 24)
            Text(Self.sentence)
                .font(.system(size: 26, weight: .bold, design: .serif))
                .tracking(-0.3)
                .lineHeight(.exact(points: 32))
                .foregroundStyle(Palette.text.swiftUI)
                .accessibilityAddTraits(.isHeader)
                .padding(.top, 20)
            Text(Self.lead)
                .font(.system(size: 13))
                .foregroundStyle(Palette.secondText.swiftUI)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: 564, alignment: .leading)
                .padding(.top, 6)
            Grid(alignment: .topLeading, horizontalSpacing: PageGrid.gap, verticalSpacing: 0) {
                GridRow(alignment: .top) {
                    ForEach(Self.ways.indices, id: \.self) { i in way(Self.ways[i]).frame(width: tracks[i]) }
                }
                GridRow(alignment: .top) {
                    ForEach(Self.ways.indices, id: \.self) { i in
                        button(i).frame(width: tracks[i], height: 28, alignment: .leading).padding(.top, 12)
                    }
                }
            }
            .padding(.top, 28)
            runLine
            Grid(alignment: .topLeading, horizontalSpacing: PageGrid.gap, verticalSpacing: 0) {
                GridRow(alignment: .bottom) {
                    ForEach(Self.heads.indices, id: \.self) { i in HeadLabel(Self.heads[i].0).frame(width: tracks[i]) }
                }
                GridRow(alignment: .top) {
                    ForEach(Self.heads.indices, id: \.self) { i in
                        Text(Self.heads[i].1)
                            .font(.system(size: 12))
                            .foregroundStyle(Palette.secondText.swiftUI)
                            .fixedSize(horizontal: false, vertical: true)
                            .frame(width: tracks[i], alignment: .leading)
                            .padding(.top, 6)
                    }
                }
            }
            .padding(.top, 40)
        }
    }

    // way is a way's head rule, title, and text.
    private func way(_ way: HomeWay) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Palette.controlEdge.swiftUI.frame(height: 1)
            Text(way.title)
                .font(.system(size: 15, weight: .semibold))
                .foregroundStyle(Palette.text.swiftUI)
                .accessibilityAddTraits(.isHeader)
                .padding(.top, 12)
            Text(way.text)
                .font(.system(size: 12))
                .foregroundStyle(Palette.secondText.swiftUI)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.top, 4)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    // button is the button of the way at i. Choose Folder… is the main button.
    @ViewBuilder private func button(_ i: Int) -> some View {
        let way = Self.ways[i]
        let busy = settings.busy != nil
        switch i {
        case 0:
            Button(way.button, action: chooseFolder)
                .keyboardShortcut(.defaultAction)
                .disabled(busy)
                .help(way.help)
        case 1:
            Button(way.button, action: openSettings)
                .disabled(busy)
                .help(way.help)
        default:
            Button(way.button) { Task { await settings.loadSample() } }
                .disabled(busy || !settings.canLoadSample)
                .help(way.help)
        }
    }

    // runLine is the run going, or what the last run said when it left the index empty.
    @ViewBuilder private var runLine: some View {
        if let busy = settings.busy {
            HStack(spacing: 6) {
                LateSpinner()
                Text(settings.progress ?? busy)
                    .font(.system(size: 13))
                    .foregroundStyle(Palette.secondText.swiftUI)
            }
            .frame(height: 16)
            .padding(.top, 16)
        } else if let line = settings.lines.first {
            Text(line)
                .font(.system(size: 13))
                .foregroundStyle(Palette.text.swiftUI)
                .fixedSize(horizontal: false, vertical: true)
                .measured()
                .padding(.top, 16)
        }
    }

    // chooseFolder asks for one folder of repositories and indexes it as the git source.
    private func chooseFolder() {
        guard let url = pickFolder() else { return }
        Task { await settings.pick(url, as: .git) }
    }

    // askForFolder asks for one folder of repositories in the system's panel.
    static func askForFolder() -> URL? {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.allowsMultipleSelection = false
        panel.message = BookmarkSlot.gitMessage
        return panel.runModal() == .OK ? panel.url : nil
    }
}
