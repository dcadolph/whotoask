import SwiftUI
import WhoToAskKit

// RecordPage is the frame every record page shares: one scroll view on the page color, the
// content block 24 from each side at every width, and the rule at its leading edge. It reads its
// own width and hands the page's grid to its parts and every view inside.
struct RecordPage<Content: View>: View {
    // of is the id of what the page shows, so another one opens at its top.
    let of: String
    // content is the page's parts, top to bottom, laid on the page's grid.
    @ViewBuilder let content: (PageGrid) -> Content
    // width is the width the page is given.
    @State private var width = PageGrid.Kind.listPane.standard

    // body scrolls the content inside the block.
    var body: some View {
        let grid = PageGrid(.listPane, width: width)
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0, pinnedViews: .sectionHeaders) {
                content(grid)
            }
            .padding(.horizontal, 24)
            .padding(.top, 16)
            .padding(.bottom, 24)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .id(of)
        .background(Palette.page.swiftUI)
        .overlay(alignment: .leading) { Palette.rowRule.swiftUI.frame(width: 1).ignoresSafeArea() }
        .grid(grid, width: $width)
    }
}

extension EnvironmentValues {
    // pageGrid is the grid of the page a view sits on, set by the page from its own width.
    @Entry var pageGrid = PageGrid(.listPane, width: PageGrid.Kind.listPane.standard)
}

extension PageGrid {
    // a is track A, the first four columns of a page beside the list pane and of Search.
    var a: CGFloat { track(from: 0, span: 4) }
}

extension View {
    // grid hands grid to every view inside and keeps width at the width this view is given. The
    // page asks for no height of its own, since text that sets its own height wraps to a letter a
    // line at the least width, and the window would grow the split view past its own edges for it. It
    // asks for no width either, since its tracks start at the default width and would hold a smaller
    // window's page there, past both edges.
    func grid(_ grid: PageGrid, width: Binding<CGFloat>) -> some View {
        environment(\.pageGrid, grid)
            .frame(minWidth: 0, maxWidth: .infinity, minHeight: 0, maxHeight: .infinity, alignment: .topLeading)
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width.wrappedValue = $0 }
    }

    // measured lets running text outside a table wrap at the 852-point measure, or at the
    // block's edge where the block is narrower.
    func measured() -> some View {
        frame(maxWidth: PageGrid.measure, alignment: .leading)
    }
}

// PageTitle is a page's serif title, 32 a line.
struct PageTitle: View {
    // text is the title.
    let text: String

    // body sets the title.
    var body: some View {
        Text(text)
            .font(.system(size: 26, weight: .bold, design: .serif))
            .tracking(-0.3)
            .lineHeight(.exact(points: 32))
            .foregroundStyle(Palette.text.swiftUI)
            .fixedSize(horizontal: false, vertical: true)
            .textSelection(.enabled)
            .accessibilityAddTraits(.isHeader)
    }
}

// ColumnHead is a table's head over tracks A and B, closed by the control edge, on the page color
// so it can stay pinned while rows scroll under it.
struct ColumnHead: View {
    // a heads track A.
    let a: String
    // b heads track B.
    let b: String
    // grid is the page's grid.
    @Environment(\.pageGrid) private var grid

    // body sets both heads.
    var body: some View {
        HeadLabel {
            HStack(spacing: PageGrid.gap) {
                Text(a).frame(width: grid.a, alignment: .leading).accessibilityAddTraits(.isHeader)
                Text(b).frame(maxWidth: .infinity, alignment: .leading).accessibilityAddTraits(.isHeader)
            }
        }
    }
}

// HeadLabel is a head in 11 semibold second text, 8 above and 7 below, closed by the control
// edge, on the page color so it can stay pinned while rows scroll under it.
struct HeadLabel<Content: View>: View {
    // content is the head's words.
    let content: Content

    // init sets content as the head.
    init(@ViewBuilder content: () -> Content) {
        self.content = content()
    }

    // body sets the head over its rule.
    var body: some View {
        content
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(Palette.secondText.swiftUI)
            .padding(.top, 8)
            .padding(.bottom, 7)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Palette.page.swiftUI)
            .overlay(alignment: .bottom) { Palette.controlEdge.swiftUI.frame(height: 1) }
    }
}

extension HeadLabel where Content == AnyView {
    // init sets text as the head, marked as a header for VoiceOver.
    init(_ text: String) {
        content = AnyView(Text(text).accessibilityAddTraits(.isHeader))
    }
}

// GroupRow is a group label row inside a table, such as "Account closed".
struct GroupRow: View {
    // text is the label.
    let text: String

    // body sets the label over a row rule.
    var body: some View {
        Text(text)
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(Palette.secondText.swiftUI)
            .frame(maxWidth: .infinity, minHeight: 16, alignment: .leading)
            .padding(.vertical, 6)
            .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
            .padding(.bottom, 1)
            .accessibilityAddTraits(.isHeader)
    }
}

// EmptyRow is the one row of second text a table with nothing in it shows.
struct EmptyRow: View {
    // words say what is missing, with any link inside them.
    let words: AttributedString
    // open opens where a link in words goes.
    var open: () -> Void = {}

    // init sets plain text with no link.
    init(text: String) {
        words = AttributedString(text)
    }

    // init sets words whose link runs open.
    init(words: AttributedString, open: @escaping () -> Void) {
        self.words = words
        self.open = open
    }

    // body sets the words in a ruled row.
    var body: some View {
        Text(words)
            .font(.system(size: 13))
            .foregroundStyle(Palette.secondText.swiftUI)
            .fixedSize(horizontal: false, vertical: true)
            .environment(\.openURL, OpenURLAction { _ in
                open()
                return .handled
            })
            .frame(maxWidth: .infinity, minHeight: 16, alignment: .leading)
            .padding(.vertical, 6)
            .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
            .padding(.bottom, 1)
    }
}

// TextLink is text that opens something in the window, in link color, underlined only with
// Differentiate Without Color on, since it stands alone as a value.
struct TextLink: View {
    // text is the link's words.
    let text: String
    // help is the tooltip.
    var help = ""
    // action opens what the link names.
    let action: () -> Void
    // plainColor says Differentiate Without Color is off.
    @Environment(\.accessibilityDifferentiateWithoutColor) private var noColor

    // body draws the link.
    var body: some View {
        Button(action: action) {
            Text(text).underline(noColor)
        }
        .buttonStyle(.plain)
        .foregroundStyle(Palette.link.swiftUI)
        .pointerStyle(.link)
        .help(help)
    }
}

// DeadLinkLine says, under a link, that it did not open.
struct DeadLinkLine: View {
    // link is the link pressed.
    let link: String

    // body is the line.
    var body: some View {
        Text(SearchModel.notOpened(link))
            .font(.system(size: 13))
            .foregroundStyle(Palette.text.swiftUI)
            .fixedSize(horizontal: false, vertical: true)
            .measured()
    }
}

// PersonTableRow is one person in a table: name over role on A, and on B the reasons when there
// are any, with the chevron. A click opens the person's page.
struct PersonTableRow: View {
    // id is the person's id.
    let id: String
    // name is the person's name.
    let name: String
    // role is the title and team joined from the people list, empty when not known.
    let role: String
    // closed says the account is closed.
    let closed: Bool
    // reasons are why the person is on record, empty where the table gives none.
    var reasons: [String] = []
    // open opens the person's page.
    let open: (String) -> Void
    // grid is the page's grid.
    @Environment(\.pageGrid) private var grid

    // body lays out the row and opens the person on a click.
    var body: some View {
        HStack(alignment: .top, spacing: PageGrid.gap) {
            VStack(alignment: .leading, spacing: 0) {
                Text(name)
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundStyle(Palette.text.swiftUI)
                if !role.isEmpty {
                    Text(role).font(.system(size: 12)).foregroundStyle(Palette.secondText.swiftUI)
                        .frame(minHeight: 16, alignment: .leading)
                }
            }
            .frame(width: grid.a, alignment: .leading)
            HStack(alignment: .top, spacing: 0) {
                ReasonsFlow(reasons: reasons).frame(maxWidth: .infinity, alignment: .leading)
                Image(systemName: "chevron.right")
                    .font(.system(size: 10))
                    .foregroundStyle(Palette.secondText.swiftUI)
                    .frame(width: 20, height: 16, alignment: .trailing)
                    .accessibilityHidden(true)
            }
        }
        .padding(.vertical, 6)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
        .padding(.bottom, 1)
        .contentShape(Rectangle())
        .pointerStyle(.link)
        .onTapGesture { open(id) }
        .help("Open \(name)'s page")
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(SpokenText.person(name: name, role: role, closed: closed, reasons: reasons))
        .accessibilityAddTraits(.isButton)
        .accessibilityAction { open(id) }
    }
}

// FactCell is one cell of a page's fact rows: an 11 semibold label, 4, then its value in 13.
struct FactCell<Value: View>: View {
    // label names the fact.
    let label: String
    // value is what the record holds for it.
    @ViewBuilder let value: () -> Value

    // body stacks the label over the value.
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label)
                .font(.system(size: 11, weight: .semibold))
                .foregroundStyle(Palette.secondText.swiftUI)
                .accessibilityAddTraits(.isHeader)
            value().font(.system(size: 13))
        }
    }
}

// SecondLine is a line of 13 second text, for a value the record does not hold.
struct SecondLine: View {
    // text is the line.
    let text: String

    // body sets the line.
    var body: some View {
        Text(text).font(.system(size: 13)).foregroundStyle(Palette.secondText.swiftUI)
    }
}

// SubjectPage is one subject by section 9.3 of the design note: the heading, where to ask, the
// declared owners apart, related subjects, facts, and everyone on record by name with why.
struct SubjectPage: View {
    // subject is what the record holds about the subject.
    let subject: SubjectAnswer
    // roles maps a person's id to their title and team.
    let roles: [String: String]
    // failed are the sources that failed their last run.
    let failed: [String]
    // openSources opens Sources and data, where a failure is explained.
    let openSources: () -> Void
    // openPerson opens a person's page.
    let openPerson: (String) -> Void
    // openSubject opens another subject's page.
    let openSubject: (String) -> Void
    // openChannel opens a channel's page.
    let openChannel: (String) -> Void
    // openTeam opens a team's page.
    let openTeam: (String) -> Void
    // markError says why the last mark or undo failed, nil when it did not.
    var markError: String? = nil
    // undo takes the out-of-date mark off the subject.
    var undo: () -> Void = {}

    // body stacks the title, the heading, the facts, and the people.
    var body: some View {
        RecordPage(of: subject.subject) { grid in
            PageTitle(text: subject.subject)
            Text(subject.heading.words)
                .font(.system(size: 13))
                .foregroundStyle(Palette.secondText.swiftUI)
                .measured()
                .padding(.top, 4)
            FailedSourceNote(sources: failed, open: openSources)
            markNote
            HStack(alignment: .top, spacing: PageGrid.gap) {
                FactCell(label: "Where to ask") { channels }.frame(width: grid.a, alignment: .leading)
                FactCell(label: "Declared owner") { owners }.frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(.top, 16)
            HStack(alignment: .top, spacing: PageGrid.gap) {
                FactCell(label: "Related subjects") { related }.frame(width: grid.a, alignment: .leading)
                FactCell(label: "Facts") { facts }.frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(.top, 12)
            Section {
                people
            } header: {
                ColumnHead(a: "On record, by name", b: "Why on record").padding(.top, 16)
            }
        }
    }

    // markNote is the out-of-date line with Undo while the subject is marked, or why the last
    // mark or undo failed. It shows nothing otherwise.
    @ViewBuilder private var markNote: some View {
        if let markError {
            Text(markError)
                .font(.system(size: 13))
                .foregroundStyle(Palette.text.swiftUI)
                .measured()
                .padding(.top, 8)
        } else if let marked = subject.marked, let line = RecordModel.markLine(marked) {
            HStack(spacing: 6) {
                Text(line)
                    .font(.system(size: 13))
                    .foregroundStyle(Palette.secondText.swiftUI)
                TextLink(text: "Undo", help: "Take the out-of-date mark off this subject", action: undo)
                    .font(.system(size: 13))
            }
            .measured()
            .padding(.top, 8)
        }
    }

    // channels lists where to ask, one channel link a line.
    @ViewBuilder private var channels: some View {
        if subject.channels.isEmpty {
            SecondLine(text: "No channel matches.")
        } else {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(subject.channels) { channel in
                    TextLink(text: ChatApp.label(channel.name), help: "Open the \(ChatApp.label(channel.name)) page") {
                        openChannel(channel.id)
                    }
                    .frame(minHeight: 16)
                }
            }
        }
    }

    // owners lists the declared owners: a person in text color with a chevron, a group as a link
    // to its team page. No word judges an owner.
    @ViewBuilder private var owners: some View {
        if subject.declared.isEmpty {
            SecondLine(text: "None declared.")
        } else {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(subject.declared) { owner in
                    if owner.isGroup {
                        TextLink(text: owner.name, help: "Open the \(owner.name) team page") { openTeam(owner.id) }
                            .frame(minHeight: 16)
                    } else {
                        Button { openPerson(owner.id) } label: {
                            HStack(spacing: 4) {
                                Text(owner.name).foregroundStyle(Palette.text.swiftUI)
                                Image(systemName: "chevron.right").font(.system(size: 10))
                                    .foregroundStyle(Palette.secondText.swiftUI)
                                    .accessibilityHidden(true)
                            }
                        }
                        .buttonStyle(.plain)
                        .pointerStyle(.link)
                        .help("Open \(owner.name)'s page")
                        .frame(minHeight: 16)
                    }
                }
            }
        }
    }

    // related lists the related subjects as links with commas, wrapping between names.
    @ViewBuilder private var related: some View {
        if subject.related.isEmpty {
            SecondLine(text: "None on record.")
        } else {
            FlowLayout(spacing: 4, lineSpacing: 0) {
                ForEach(subject.related.indices, id: \.self) { i in
                    let name = subject.related[i]
                    TextLink(text: i < subject.related.count - 1 ? "\(name)," : name, help: "Open \(name)") {
                        openSubject(name)
                    }
                    .accessibilityLabel(name)
                }
            }
        }
    }

    // facts lists each fact as the command line words it, with its source and day under it.
    @ViewBuilder private var facts: some View {
        if subject.facts.isEmpty {
            SecondLine(text: "No facts on record.")
        } else {
            VStack(alignment: .leading, spacing: 4) {
                ForEach(subject.facts.indices, id: \.self) { i in
                    let fact = subject.facts[i]
                    VStack(alignment: .leading, spacing: 0) {
                        Text(fact.statement)
                            .foregroundStyle(Palette.text.swiftUI)
                            .fixedSize(horizontal: false, vertical: true)
                        if !fact.origin.isEmpty {
                            Text(fact.origin).font(.system(size: 12)).foregroundStyle(Palette.secondText.swiftUI)
                        }
                    }
                    .accessibilityElement(children: .combine)
                }
            }
        }
    }

    // people lists everyone on record alphabetically, the closed accounts as the last group.
    @ViewBuilder private var people: some View {
        let sorted = subject.people.sorted { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
        let open = sorted.filter { !$0.isDeactivated }
        let closed = sorted.filter(\.isDeactivated)
        if sorted.isEmpty {
            EmptyRow(text: "Nobody on record.")
        }
        ForEach(open) { row($0) }
        if !closed.isEmpty {
            GroupRow(text: "Account closed")
            ForEach(closed) { row($0) }
        }
    }

    // row is one person on record with why.
    private func row(_ person: SubjectPerson) -> some View {
        PersonTableRow(id: person.id, name: person.name, role: roles[person.id] ?? "",
                       closed: person.isDeactivated, reasons: person.reasons, open: openPerson)
    }
}

// ChannelPage is one channel by section 9.5: its topic, a link out, and the subjects it matches
// with each one's heading. It lists no members.
struct ChannelPage: View {
    // channel is the channel shown.
    let channel: ListedChannel
    // headings maps a subject's name to its heading.
    let headings: [String: Heading]
    // chatFailed names the chat sources a channel comes from that failed their last run, empty
    // when none did.
    let chatFailed: [String]
    // openSources opens Sources and data, where a failure is explained.
    let openSources: () -> Void
    // openSubject opens a subject's page.
    let openSubject: (String) -> Void
    // openLink opens the channel in its own app.
    let openLink: (String) -> Void
    // deadLink is the link that was pressed and did not open, nil when none is.
    var deadLink: String?

    // body stacks the title, the topic, the link, and the subjects.
    var body: some View {
        RecordPage(of: channel.id) { grid in
            PageTitle(text: ChatApp.label(channel.name))
            Text(channel.topic.isEmpty ? "No topic set." : channel.topic)
                .font(.system(size: 13))
                .foregroundStyle(channel.topic.isEmpty ? Palette.secondText.swiftUI : Palette.text.swiftUI)
                .fixedSize(horizontal: false, vertical: true)
                .measured()
                .padding(.top, 4)
            if !chatFailed.isEmpty {
                FailedSourceNote(sources: chatFailed, open: openSources)
            }
            if !channel.url.isEmpty, SearchModel.openable(channel.url) != nil {
                let app = ChatApp.name(for: channel.url)
                TextLink(text: "Open in \(app)", help: "Open \(ChatApp.label(channel.name)) in \(app)") { openLink(channel.url) }
                    .accessibilityLabel(SpokenText.link("Open in \(app)", to: channel.name))
                    .padding(.top, 8)
                if deadLink == channel.url { DeadLinkLine(link: channel.url) }
            }
            Section {
                if channel.subjects.isEmpty {
                    EmptyRow(text: "No subject matches this channel.")
                }
                ForEach(channel.subjects, id: \.self) { name in
                    HStack(alignment: .firstTextBaseline, spacing: PageGrid.gap) {
                        TextLink(text: name, help: "Open \(name)") { openSubject(name) }
                            .frame(width: grid.a, alignment: .leading)
                        Text(headings[name]?.words ?? "")
                            .font(.system(size: 13))
                            .foregroundStyle(Palette.secondText.swiftUI)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .padding(.vertical, 6)
                    .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
                    .padding(.bottom, 1)
                }
            } header: {
                ColumnHead(a: "Matching subjects", b: "On record").padding(.top, 16)
            }
        }
    }
}

// TeamPage is one team by section 9.6: what kind it is, its members by name, and what it is
// declared to own. It holds no subjects by people, no heading, and no count.
struct TeamPage: View {
    // team is what the record declares about the team.
    let team: TeamAnswer
    // subjects are the names Subjects holds. Only those link to a page.
    let subjects: Set<String>
    // roles maps a person's id to their title and team.
    let roles: [String: String]
    // openPerson opens a person's page.
    let openPerson: (String) -> Void
    // openSubject opens a subject's page.
    let openSubject: (String) -> Void

    // only says what the page cannot show yet.
    static let only = "Members and declared ownership only. The index has no channel or on-call yet"

    // body stacks the title, the kind, the members, and what is declared.
    var body: some View {
        RecordPage(of: team.id) { grid in
            PageTitle(text: team.name)
            Text(kind)
                .font(.system(size: 13))
                .foregroundStyle(Palette.secondText.swiftUI)
                .measured()
                .padding(.top, 4)
                .help(Self.only)
                .accessibilityHint(Self.only)
            Section {
                members
            } header: {
                ColumnHead(a: "Members, by name", b: "Role").padding(.top, 16)
            }
            Section {
                if team.declared.isEmpty {
                    EmptyRow(text: "Nothing declared.")
                }
                ForEach(team.declared.indices, id: \.self) { i in
                    let item = team.declared[i]
                    HStack(alignment: .firstTextBaseline, spacing: PageGrid.gap) {
                        Group {
                            if subjects.contains(item.subject) {
                                TextLink(text: item.subject, help: "Open \(item.subject)") { openSubject(item.subject) }
                            } else {
                                Text(item.subject).foregroundStyle(Palette.text.swiftUI)
                            }
                        }
                        .font(.system(size: 13))
                        .frame(width: grid.a, alignment: .leading)
                        Text(item.by)
                            .font(.system(size: 13))
                            .foregroundStyle(Palette.text.swiftUI)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .padding(.vertical, 6)
                    .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
                    .padding(.bottom, 1)
                }
            } header: {
                ColumnHead(a: "Declared to own", b: "Declared by").padding(.top, 24)
            }
        }
    }

    // kind says whether the team is from the org chart or a code owner group, with its org.
    private var kind: String {
        let base = team.group ? "Code owner group" : "Team in the org chart"
        return team.org.isEmpty ? base : "\(base), \(team.org)"
    }

    // members lists the members by name, the closed accounts as the last group.
    @ViewBuilder private var members: some View {
        if team.members.isEmpty {
            EmptyRow(text: "No members on record.")
        }
        MemberRows(people: team.members, roles: roles, openPerson: openPerson)
    }
}

// MemberRows lists people in a table by name: the open accounts, then the closed ones under
// "Account closed". The team page lists its members with it and the person page the direct
// reports. It shows nothing for an empty list, so each table says that in its own words.
struct MemberRows: View {
    // people are the people listed, in any order.
    let people: [CoverPerson]
    // roles maps a person's id to their title and team, joined from the people list.
    let roles: [String: String]
    // openPerson opens a person's page.
    let openPerson: (String) -> Void

    // body lists the open accounts by name, then the closed ones under their label.
    var body: some View {
        let sorted = people.sorted { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
        let closed = sorted.filter(\.isDeactivated)
        ForEach(sorted.filter { !$0.isDeactivated }) { MemberRow(person: $0, role: roles[$0.id] ?? "", open: openPerson) }
        if !closed.isEmpty {
            GroupRow(text: "Account closed")
            ForEach(closed) { MemberRow(person: $0, role: roles[$0.id] ?? "", open: openPerson) }
        }
    }
}

// MemberRow is one person in a member table: the name in 13 semibold on A, the role in 12 second
// text on B, and the chevron in the last 20. A click opens the person's page.
struct MemberRow: View {
    // person is the person shown.
    let person: CoverPerson
    // role is the title and team joined from the people list, empty when the join finds none.
    let role: String
    // open opens the person's page.
    let open: (String) -> Void
    // grid is the page's grid.
    @Environment(\.pageGrid) private var grid

    // body lays out the row and opens the person on a click.
    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: PageGrid.gap) {
            Text(person.name)
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(Palette.text.swiftUI)
                .frame(width: grid.a, alignment: .leading)
            Text(role)
                .font(.system(size: 12))
                .foregroundStyle(Palette.secondText.swiftUI)
                .frame(maxWidth: .infinity, alignment: .leading)
            Image(systemName: "chevron.right")
                .font(.system(size: 10))
                .foregroundStyle(Palette.secondText.swiftUI)
                .frame(width: 20, alignment: .trailing)
                .accessibilityHidden(true)
        }
        .padding(.vertical, 6)
        .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
        .padding(.bottom, 1)
        .contentShape(Rectangle())
        .pointerStyle(.link)
        .onTapGesture { open(person.id) }
        .help("Open \(person.name)'s page")
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(SpokenText.person(name: person.name, role: role, closed: person.isDeactivated))
        .accessibilityAddTraits(.isButton)
        .accessibilityAction { open(person.id) }
    }
}
