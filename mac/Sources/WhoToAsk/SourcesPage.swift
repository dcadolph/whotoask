import SwiftUI
import WhoToAskKit

// SourcesPage is the Sources and data section by section 9.11 of the window's design note: what
// this Mac reads, when each source ran and how, the hosts each source contacted, the totals the
// index holds, and Clear Index. It reads and never edits a source. Tokens, folders, and the
// unlock stay in Settings.
struct SourcesPage: View {
    // settings holds the status the page reads and runs Retry and Clear Index.
    @ObservedObject var settings: SettingsModel
    // openSettings opens the settings window.
    let openSettings: () -> Void
    // statusRead says the page's own read of the status finished.
    @State private var statusRead = false
    // clearing shows the Clear Index confirmation.
    @State private var clearing = false

    // clearTitle is the confirmation's title, the same as in Settings.
    static let clearTitle = "Clear the index?"
    // clearAction is the confirmation's destructive button.
    static let clearAction = "Clear Index"

    // body shows the page for what has been read, and asks before Clear Index deletes anything.
    var body: some View {
        Group {
            switch SourcesState.pick(coreOpen: settings.core != nil, status: settings.status,
                                     statusRead: statusRead || settings.status != nil) {
            case .loading:
                LoadingPage()
            case .failed(let error):
                FailedRead(error: error) { Task { await settings.loadStatus() } }
            case .ready(let status):
                SourcesContent(data: SourcesData(status, now: settings.statusAt), working: settings.busy != nil,
                               retry: { source in Task { await settings.retry(source) } },
                               openSettings: openSettings, clear: { clearing = true })
            }
        }
        .task {
            await settings.loadStatus()
            statusRead = true
        }
        .confirmationDialog(Self.clearTitle, isPresented: $clearing) {
            Button(Self.clearAction, role: .destructive) { Task { await settings.clearIndex() } }
        } message: {
            Text(SettingsView.clearSentence)
        }
    }
}

// SourcesContent lays one status out on the Sources and data grid: the title and sub lines, the
// source table, the host table, the totals, and the Clear block.
struct SourcesContent: View {
    // data is what the page shows.
    let data: SourcesData
    // working says a run is going, so Retry and Clear Index wait for it.
    let working: Bool
    // retry runs one source again by its registry name.
    let retry: (String) -> Void
    // openSettings opens the settings window.
    let openSettings: () -> Void
    // clear asks before Clear Index deletes the index.
    let clear: () -> Void
    // theme colors the empty table's link.
    @Environment(\.theme) private var theme
    // width is the width the page is given.
    @State private var width = PageGrid.Kind.sources.standard

    // actionWidth is the action track, fixed at the trailing end of the last six columns.
    static let actionWidth: CGFloat = 96
    // retryName is the words of a failed row's button.
    static let retryName = "Retry"
    // retryHelp is that button's tooltip.
    static let retryHelp = "Run this source again now"
    // clearButton is the words of the button that clears the index.
    static let clearButton = "Clear Index…"
    // clearHelp is that button's tooltip.
    static let clearHelp = "Delete the index on this Mac. Asks first"
    // settingsLink is the words of the empty source table's link.
    static let settingsLink = "Open Settings"
    // settingsTarget is the URL that link carries, caught before it leaves the app.
    static let settingsTarget = URL(string: "whotoask-window:settings")!

    // Tracks holds the widths the page's parts take at one width, the action track aside.
    struct Tracks {
        // source is the source track.
        let source: CGFloat
        // lastRan is the last ran track.
        let lastRan: CGFloat
        // result is the last six columns less the action track and its gap.
        let result: CGFloat

        // init reads the tracks off grid.
        init(_ grid: PageGrid) {
            source = grid.track(from: 0, span: 3)
            lastRan = grid.track(from: 3, span: 3)
            result = max(0, grid.track(from: 6, span: 6) - SourcesContent.actionWidth - PageGrid.gap)
        }

        // sourceToLastRan is the source and last ran tracks with the gap between them.
        var sourceToLastRan: CGFloat { source + PageGrid.gap + lastRan }

        // lastRanToResult is the last ran and result tracks with the gap between them.
        var lastRanToResult: CGFloat { lastRan + PageGrid.gap + result }
    }

    // body stacks the parts on the Sources and data grid.
    var body: some View {
        let grid = PageGrid(.sources, width: width)
        let tracks = Tracks(grid)
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0, pinnedViews: .sectionHeaders) {
                HStack(alignment: .center, spacing: 8) {
                    PageTitle(text: SourcesData.title)
                    if working { LateSpinner() }
                }
                subLines
                Section {
                    sourceRows(tracks)
                } header: {
                    head(SourcesData.sourceHeads, widths: [tracks.source, tracks.lastRan, tracks.result])
                        .padding(.top, 16)
                }
                Section {
                    hostRows(tracks)
                } header: {
                    head(SourcesData.hostHeads, widths: [tracks.sourceToLastRan, tracks.result]).padding(.top, 24)
                }
                Section {
                    heldRows(tracks)
                } header: {
                    head([SourcesData.heldHead], widths: [tracks.source]).padding(.top, 24)
                }
                clearBlock(tracks).padding(.top, 24)
            }
            .padding(.horizontal, 24)
            .padding(.top, 16)
            .padding(.bottom, 24)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .background(Palette.page.swiftUI)
        .grid(grid, width: $width)
    }

    // subLines are the sub line and, with the sample company, the line that says nothing is
    // fetched.
    @ViewBuilder private var subLines: some View {
        ForEach([SourcesData.sub] + (data.sample ? [SourcesData.sampleLine] : []), id: \.self) { line in
            Text(line)
                .font(.system(size: 13))
                .foregroundStyle(Palette.secondText.swiftUI)
                .fixedSize(horizontal: false, vertical: true)
                .frame(minHeight: 16, alignment: .leading)
                .measured()
                .padding(.top, 4)
        }
    }

    // head is a column head with one label on each width, marked as headers for VoiceOver.
    private func head(_ labels: [String], widths: [CGFloat]) -> some View {
        HeadLabel {
            HStack(spacing: PageGrid.gap) {
                ForEach(labels.indices, id: \.self) { i in
                    Text(labels[i]).frame(width: widths[i], alignment: .leading).accessibilityAddTraits(.isHeader)
                }
            }
        }
    }

    // ruled closes a row with the row rule under it.
    private func ruled<Content: View>(@ViewBuilder _ content: () -> Content) -> some View {
        content()
            .font(.system(size: 13))
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.vertical, 6)
            .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
            .padding(.bottom, 1)
    }

    // sourceRows are the recorded runs, or the one row that says none has run with the link to
    // Settings.
    @ViewBuilder private func sourceRows(_ tracks: Tracks) -> some View {
        if data.rows.isEmpty {
            EmptyRow(words: Self.noSourceWords(theme: theme), open: openSettings)
        }
        ForEach(data.rows) { row in
            ruled {
                HStack(alignment: .firstTextBaseline, spacing: PageGrid.gap) {
                    VStack(alignment: .leading, spacing: 0) {
                        Text(row.label).fontWeight(.semibold).foregroundStyle(Palette.text.swiftUI)
                        if !row.scope.isEmpty {
                            Text(row.scope)
                                .font(.system(size: 12))
                                .foregroundStyle(Palette.secondText.swiftUI)
                                .fixedSize(horizontal: false, vertical: true)
                                .frame(minHeight: 16, alignment: .leading)
                        }
                    }
                    .frame(width: tracks.source, alignment: .leading)
                    .frame(minHeight: 32, alignment: .topLeading)
                    Text(row.lastRan ?? "")
                        .foregroundStyle(Palette.secondText.swiftUI)
                        .monospacedDigit()
                        .frame(width: tracks.lastRan, alignment: .leading)
                    result(row.result).frame(width: tracks.result, alignment: .leading)
                    action(row).frame(width: Self.actionWidth, alignment: .trailing)
                }
            }
        }
    }

    // result sets how a run went: one sentence in text color, "Not run yet." in second text, or
    // the failure symbol and "Failed." in crimson before the reason and the time of the try.
    @ViewBuilder private func result(_ result: SourcesData.Result) -> some View {
        switch result {
        case .good(let sentence), .waiting(let sentence):
            Text(sentence).foregroundStyle(Palette.text.swiftUI).fixedSize(horizontal: false, vertical: true)
        case .notRun:
            Text(SourcesData.notRun).foregroundStyle(Palette.secondText.swiftUI)
        case .failed(let reason, let tried):
            FailedWords(rest: SourcesData.failedText(reason: reason, tried: tried))
        }
    }

    // action is Retry on a row whose last try failed, one the app will try again included, and
    // nothing on any other.
    @ViewBuilder private func action(_ row: SourcesData.SourceRow) -> some View {
        if row.canRetry {
            Button(Self.retryName) { retry(row.source) }
                .controlSize(.small)
                .disabled(working)
                .help(Self.retryHelp)
        }
    }

    // hostRows are the hosts contacted, each with the source it was for and when, or the one row
    // that says none was.
    @ViewBuilder private func hostRows(_ tracks: Tracks) -> some View {
        if data.hosts.isEmpty {
            EmptyRow(text: SourcesData.noHost)
        }
        ForEach(data.hosts) { host in
            ruled {
                HStack(alignment: .firstTextBaseline, spacing: PageGrid.gap) {
                    Text(host.host)
                        .foregroundStyle(Palette.text.swiftUI)
                        .fixedSize(horizontal: false, vertical: true)
                        .frame(width: tracks.sourceToLastRan, alignment: .leading)
                    Group {
                        if host.waiting {
                            Text("\(SourcesData.failedWord) \(host.what)").foregroundStyle(Palette.text.swiftUI)
                        } else if host.failed {
                            FailedWords(rest: host.what)
                        } else {
                            Text(host.what).foregroundStyle(Palette.text.swiftUI)
                        }
                    }
                    .frame(width: tracks.result, alignment: .leading)
                }
            }
        }
    }

    // heldRows are the totals, each key in second text beside its value.
    private func heldRows(_ tracks: Tracks) -> some View {
        ForEach(data.held) { held in
            ruled {
                HStack(alignment: .firstTextBaseline, spacing: PageGrid.gap) {
                    Text(held.key).foregroundStyle(Palette.secondText.swiftUI)
                        .frame(width: tracks.source, alignment: .leading)
                    Text(held.value).foregroundStyle(Palette.text.swiftUI).monospacedDigit()
                        .frame(width: tracks.lastRanToResult, alignment: .leading)
                }
            }
        }
    }

    // clearBlock is the sentence that says what Clear Index deletes and the button at the
    // trailing edge.
    private func clearBlock(_ tracks: Tracks) -> some View {
        HStack(alignment: .center, spacing: PageGrid.gap) {
            Text(SourcesData.clearSentence)
                .font(.system(size: 12))
                .foregroundStyle(Palette.secondText.swiftUI)
                .fixedSize(horizontal: false, vertical: true)
                .frame(width: tracks.sourceToLastRan, alignment: .leading)
            Button(Self.clearButton, action: clear)
                .buttonStyle(PlainFaceButton())
                .disabled(working)
                .help(Self.clearHelp)
                .frame(maxWidth: .infinity, alignment: .trailing)
        }
        .frame(minHeight: 28)
    }

    // noSourceWords is the empty source table's sentence with its link to Settings underlined, in
    // theme's link color.
    static func noSourceWords(theme: Theme = .socrates) -> AttributedString {
        var link = AttributedString(settingsLink)
        link.foregroundColor = theme.dynamic(Palette.link)
        link.underlineStyle = .single
        link.link = settingsTarget
        return AttributedString("\(SourcesData.noSource) ") + link
    }
}

// FailedWords is a failed cell: the failure symbol and "Failed." in crimson, then the rest in text
// color, wrapping as one text.
struct FailedWords: View {
    // rest is what follows "Failed.", such as the reason and when it was tried.
    let rest: String
    // theme colors the words.
    @Environment(\.theme) private var theme

    // body sets the symbol beside the words.
    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 4) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: 12))
                .foregroundStyle(Palette.failure.swiftUI)
                .accessibilityHidden(true)
            Text(Self.words(rest, theme: theme)).fixedSize(horizontal: false, vertical: true)
        }
    }

    // words sets "Failed." in semibold failure color and rest in text color after it, in theme's
    // colors.
    static func words(_ rest: String, theme: Theme = .socrates) -> AttributedString {
        var lead = AttributedString(SourcesData.failedWord)
        lead.font = .system(size: 13, weight: .semibold)
        lead.foregroundColor = theme.dynamic(Palette.failure)
        var tail = AttributedString(" \(rest)")
        tail.font = .system(size: 13)
        tail.foregroundColor = theme.dynamic(Palette.text)
        return lead + tail
    }
}
