import SwiftUI
import WhoToAskKit

// PageDetail is one page by section 4.4 of the W9 design note: its name, its note, the mount
// slot, then its subjects, channels, and saved asks, each row with a button that takes it off.
struct PageDetail: View {
    // page is the page shown.
    let page: PageAnswer
    // actions fills the mount slot under the note, nil in a free build, where nothing stands.
    var actions: AnyView? = nil
    // openSubject opens Subjects on a subject.
    let openSubject: (String) -> Void
    // openChannel opens Channels on a channel by id.
    let openChannel: (String) -> Void
    // ask opens Search and asks a question.
    let ask: (String) -> Void
    // remove takes the item of a kind and key off the page.
    let remove: (PageItemKind, String) -> Void

    // noSubjects is the subjects table with nothing in it.
    static let noSubjects = "No subjects on this page. Use Add to Page on a subject."
    // noChannels is the channels table with nothing in it.
    static let noChannels = "No channels on this page. Use Add to Page on a channel."
    // noAsks is the saved asks table with nothing in it.
    static let noAsks = "No saved asks on this page. Use Add to Page on Search."
    // absent is the second cell of an item the index no longer holds.
    static let absent = "Not in the index now."

    // body stacks the head of the page over its three tables.
    var body: some View {
        RecordPage(of: page.id) { grid in
            PageHeader(page: page, actions: actions)
            Section {
                if page.subjects.isEmpty { EmptyRow(text: Self.noSubjects) }
                ForEach(page.subjects, id: \.self) { subject in subjectRow(subject, grid: grid) }
            } header: {
                ColumnHead(a: "Subjects", b: "On record").padding(.top, 16)
            }
            Section {
                if page.channels.isEmpty { EmptyRow(text: Self.noChannels) }
                ForEach(page.channels, id: \.self) { channel in channelRow(channel, grid: grid) }
            } header: {
                ColumnHead(a: "Channels", b: "Topic").padding(.top, 24)
            }
            Section {
                if page.asks.isEmpty { EmptyRow(text: Self.noAsks) }
                ForEach(page.asks, id: \.self) { question in askRow(question) }
            } header: {
                HeadLabel("Saved asks").padding(.top, 24)
            }
        }
    }

    // second is a subject's second cell: its heading in words, or that the index lost it.
    static func second(_ subject: PageSubject) -> String {
        subject.present ? subject.heading?.words ?? "" : absent
    }

    // second is a channel's second cell: its topic, or that the index lost it.
    static func second(_ channel: PageChannel) -> String {
        channel.present ? channel.topic ?? "" : absent
    }

    // subjectRow is one subject: its name as a link, or in second text when the index lost it,
    // then its heading.
    private func subjectRow(_ subject: PageSubject, grid: PageGrid) -> some View {
        PageItemRow(name: subject.name, remove: { remove(.subject, subject.name) }) {
            HStack(alignment: .firstTextBaseline, spacing: PageGrid.gap) {
                nameCell(subject.name, present: subject.present) { openSubject(subject.name) }
                    .frame(width: grid.a, alignment: .leading)
                secondCell(Self.second(subject))
            }
        }
    }

    // channelRow is one channel: "#name" as a link, or in second text when the index lost it,
    // then its topic.
    private func channelRow(_ channel: PageChannel, grid: PageGrid) -> some View {
        PageItemRow(name: ChatApp.label(channel.name), remove: { remove(.channel, channel.id) }) {
            HStack(alignment: .firstTextBaseline, spacing: PageGrid.gap) {
                nameCell(ChatApp.label(channel.name), present: channel.present) { openChannel(channel.id) }
                    .frame(width: grid.a, alignment: .leading)
                secondCell(Self.second(channel))
            }
        }
    }

    // askRow is one question as a link across both tracks.
    private func askRow(_ question: String) -> some View {
        PageItemRow(name: question, remove: { remove(.ask, question) }) {
            TextLink(text: question) { ask(question) }
                .multilineTextAlignment(.leading)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    // nameCell is an item's name as a link, or in second text with the absent tooltip when the
    // index no longer holds it.
    @ViewBuilder private func nameCell(_ name: String, present: Bool, open: @escaping () -> Void) -> some View {
        if present {
            TextLink(text: name, help: "Open \(name)", action: open)
        } else {
            Text(name).foregroundStyle(Palette.secondText.swiftUI).help(HomePins.absent)
        }
    }

    // secondCell is the second track's words in second text.
    private func secondCell(_ text: String) -> some View {
        Text(text)
            .foregroundStyle(Palette.secondText.swiftUI)
            .fixedSize(horizontal: false, vertical: true)
            .frame(maxWidth: .infinity, alignment: .leading)
    }
}

// PageHeader is the head of a page: its title, its note or "No note.", and the mount slot, which
// draws and takes space only when it holds something.
struct PageHeader: View {
    // page is the page shown.
    let page: PageAnswer
    // actions fills the mount slot, nil when it is empty.
    var actions: AnyView? = nil

    // noNote stands for a page with no note.
    static let noNote = "No note."

    // body stacks the title, the note, and the slot.
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            PageTitle(text: page.name)
            Text(page.note.isEmpty ? Self.noNote : page.note)
                .font(.system(size: 13))
                .foregroundStyle(page.note.isEmpty ? Palette.secondText.swiftUI : Palette.text.swiftUI)
                .fixedSize(horizontal: false, vertical: true)
                .measured()
                .padding(.top, 4)
            if let actions {
                actions.padding(.top, 16)
            }
        }
    }
}

// PageItemRow is one ruled row of a page's table with the remove button in its last 20 points.
struct PageItemRow<Content: View>: View {
    // name names the item to VoiceOver.
    let name: String
    // remove takes the item off the page at once.
    let remove: () -> Void
    // content is the row's cells.
    @ViewBuilder let content: () -> Content

    // body sets the cells and the button over a row rule.
    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 0) {
            content()
            Button(action: remove) {
                Image(systemName: "xmark")
                    .font(.system(size: 8, weight: .semibold))
                    .frame(width: 14, height: 14)
                    .background(Palette.chipFill.swiftUI, in: RoundedRectangle(cornerRadius: 7))
            }
            .buttonStyle(.plain)
            .foregroundStyle(Palette.secondText.swiftUI)
            .help(Self.removeHelp)
            .accessibilityLabel(Self.removeLabel(name))
            .frame(width: 20, alignment: .trailing)
        }
        .font(.system(size: 13))
        .frame(maxWidth: .infinity, minHeight: 16, alignment: .leading)
        .padding(.vertical, 6)
        .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
        .padding(.bottom, 1)
    }

    // removeHelp is the remove button's tooltip.
    static var removeHelp: String { "Take this off the page" }

    // removeLabel is what VoiceOver reads for the remove button of the item called name.
    static func removeLabel(_ name: String) -> String { "Remove \(name) from this page" }
}

// MissingPage stands on Pages for a page id this Mac does not hold.
struct MissingPage: View {
    // title is the page's title.
    static let title = "Page not found"
    // line says why and where a page lives.
    static let line = "No page on this Mac has that link. A page stays on the Mac that made it."

    // body sets the title over the line.
    var body: some View {
        RecordPage(of: "") { _ in
            PageTitle(text: Self.title)
            Text(Self.line)
                .font(.system(size: 13))
                .foregroundStyle(Palette.secondText.swiftUI)
                .fixedSize(horizontal: false, vertical: true)
                .measured()
                .padding(.top, 4)
        }
    }
}

// PagesState is what the Pages section shows, from what has been read so far.
enum PagesState: Equatable {
    // failed is the list of pages that could not be read, with why.
    case failed(String)
    // missing is a page id asked for that this Mac does not hold.
    case missing
    // loading is the list or the page still being read.
    case loading
    // none is a Mac with no pages.
    case none
    // pageFailed is the selected page that could not be read, with why.
    case pageFailed(String)
    // page is the selected page, read.
    case page

    // pick chooses the state. A failed list comes first, then a missing page once the list is
    // read, then no pages, then a failed page, and the page shows once it is the one selected.
    static func pick(read: Bool, error: String?, pages: Int, missing: Bool, pageError: String?,
                     shown: Bool) -> PagesState {
        if let error { return .failed(error) }
        if !read { return .loading }
        if missing { return .missing }
        if pages == 0 { return .none }
        if let pageError { return .pageFailed(pageError) }
        return shown ? .page : .loading
    }
}

// PagesList holds the list pane's order and words for Pages.
enum PagesList {
    // noPages is the sentence of the section with no pages.
    static let noPages = "No pages yet. A page keeps subjects, channels, and saved asks together."
    // deleteMessage is the delete confirmation's message.
    static let deleteMessage = "The subjects, channels, and asks stay in WhoToAsk. Only this page goes."

    // sorted returns pages by name ignoring case, then by id.
    static func sorted(_ pages: [PageRef]) -> [PageRef] {
        pages.sorted {
            let order = $0.name.localizedCaseInsensitiveCompare($1.name)
            return order == .orderedSame ? $0.id < $1.id : order == .orderedAscending
        }
    }

    // deleteTitle is the delete confirmation's title for the page called name.
    static func deleteTitle(_ name: String) -> String {
        "Delete the page “\(name)”?"
    }

    // after returns the row to select once row of count is deleted: the row now at the same
    // place, or the one before, or nil when no page is left.
    static func after(deleting row: Int, of count: Int) -> Int? {
        let left = count - 1
        guard left > 0 else { return nil }
        return min(max(row, 0), left - 1)
    }
}
