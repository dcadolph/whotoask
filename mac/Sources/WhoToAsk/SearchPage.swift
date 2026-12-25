import AppKit
import SwiftUI
import WhoToAskKit

// SearchPage is the Search section of the main window, laid out on tracks A and B of section
// 9.1 of the window's design note: the question field, a hint, then the people in best-match
// order with their reasons in full, the channels to ask in, and the teams of record.
struct SearchPage: View {
    // model asks the core and holds the answer.
    @ObservedObject var model: SearchModel
    // openPerson opens a person's page in People.
    let openPerson: (String) -> Void
    // askField counts ⌘F presses, each of which puts the caret in the question field.
    var askField = 0
    // failed are the sources that failed their last run.
    var failed: [String] = []
    // openSources opens Sources and data, where a failed source's link goes.
    var openSources: () -> Void = {}
    // speak hands words to VoiceOver to read aloud.
    var speak: (String) -> Void = { AccessibilityNotification.Announcement($0).post() }
    // hovered is the person row under the pointer.
    @State private var hovered: String?
    // theme colors the role lines.
    @Environment(\.theme) private var theme
    // fieldFocused says the caret is in the question field.
    @FocusState private var fieldFocused: Bool
    // returning is the last Return, still waiting for its answer or done. Leaving the page drops it.
    @State private var returning: Task<Void, Never>?
    // width is the width the page is given.
    @State private var width = PageGrid.Kind.search.standard

    // appWidth is the width of the app column, fixed at the end of track A in the channel table.
    static let appWidth: CGFloat = 84

    // grid is the page's grid at its width.
    private var grid: PageGrid { PageGrid(.search, width: width) }

    // trackA is the width of the first track.
    private var trackA: CGFloat { grid.a }

    // channelWidth is track A less the app column and its gap, so the topic still starts on
    // track B's edge.
    private var channelWidth: CGFloat { trackA - Self.appWidth - PageGrid.gap }

    // body stacks the field, the hint, and each table that has rows.
    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                field
                hint.measured().padding(.top, 8)
                if model.offersExamples {
                    TryAsking(ask: askExample).padding(.top, 12)
                }
                FailedSourceNote(sources: failed, open: openSources)
                if let failure = model.failure {
                    FailedLines(error: failure) { Task { await model.ask(model.query) } }
                        .padding(.top, 16)
                } else if let message = model.message, model.people.isEmpty {
                    Text(message)
                        .font(.system(size: 13))
                        .foregroundStyle(Palette.text.swiftUI)
                        .fixedSize(horizontal: false, vertical: true)
                        .measured()
                        .padding(.top, 16)
                }
                if !model.closest.isEmpty { closest.padding(.top, 16) }
                if !model.people.isEmpty { people.padding(.top, 16) }
                if !model.channels.isEmpty { channels.padding(.top, 16) }
                if !model.teams.isEmpty { teams.padding(.top, 16) }
            }
            .padding(.horizontal, 24)
            .padding(.top, 16)
            .padding(.bottom, 24)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .background(Palette.page.swiftUI)
        .grid(grid, width: $width)
        .onAppear { fieldFocused = true }
        .onDisappear { returning?.cancel() }
        .onChange(of: askField) { fieldFocused = true }
    }

    // field is the question field, 36 tall, with the magnifying glass and the focus ring.
    private var field: some View {
        HStack(spacing: 8) {
            Image(systemName: "magnifyingglass")
                .font(.system(size: 14))
                .foregroundStyle(Palette.secondText.swiftUI)
            TextField("Ask a question or type a name", text: $model.query)
                .textFieldStyle(.plain)
                .font(.system(size: 17))
                .focused($fieldFocused)
                .onChange(of: model.query) { _, new in model.typed(new) }
                .onSubmit { openMarked() }
                .onKeyPress(.downArrow) { announce(model.moveDown()) }
                .onKeyPress(.upArrow) { announce(model.moveUp()) }
            if model.asking { LateSpinner() }
        }
        .padding(.horizontal, 10)
        .frame(height: 36)
        .background(Palette.fieldFace.swiftUI, in: RoundedRectangle(cornerRadius: 8))
        .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Palette.controlEdge.swiftUI, lineWidth: 1))
        .overlay {
            if fieldFocused {
                RoundedRectangle(cornerRadius: 11)
                    .strokeBorder(Color(nsColor: .keyboardFocusIndicatorColor), lineWidth: 3)
                    .padding(-3)
            }
        }
        .help("Return opens the marked person. Up and Down move the mark (⌘F)")
    }

    // announce speaks what an arrow key just marked, since focus stays in the field and the mark
    // alone is never spoken. The key is always taken.
    private func announce(_ words: String?) -> KeyPress.Result {
        if let words { speak(words) }
        return .handled
    }

    // hint says what the field takes, or that the sample company is loaded. An answer that already
    // says nothing is indexed takes its place.
    @ViewBuilder private var hint: some View {
        if model.message == SearchModel.noIndex {
            EmptyView()
        } else if model.empty {
            Text("Nothing is indexed yet.").font(.system(size: 13)).foregroundStyle(Palette.secondText.swiftUI)
        } else if model.sample {
            Text("Sample company").font(.system(size: 11, weight: .semibold)).foregroundStyle(Palette.secondText.swiftUI)
        } else {
            Text("Ask who knows about something, or type a name.")
                .font(.system(size: 13))
                .foregroundStyle(Palette.secondText.swiftUI)
        }
    }

    // people is the people table, best match first, with the closed accounts as the last group.
    private var people: some View {
        VStack(alignment: .leading, spacing: 0) {
            head("People, best match first", "Why")
            let open = model.people.filter { !$0.isDeactivated }
            let closed = model.people.filter(\.isDeactivated)
            ForEach(open) { personRow($0) }
            if !closed.isEmpty {
                groupLabel("Account closed")
                ForEach(closed) { personRow($0) }
            }
        }
    }

    // personRow is a name over a role on A and the reasons on B, muted when marked, opening the
    // person's page on a click. Under the pointer it lights at once: the muted fill with a link
    // edge, the name in link color and underlined, and a larger chevron, by the owner's ask.
    private func personRow(_ person: AskPerson) -> some View {
        let marked = model.selected.map { model.people.indices.contains($0) && model.people[$0].id == person.id } ?? false
        let over = hovered == person.id
        let lit = marked || over
        return HStack(alignment: .top, spacing: 12) {
            VStack(alignment: .leading, spacing: 0) {
                Text(person.name)
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundStyle(over ? Palette.link.swiftUI : Palette.text.swiftUI)
                    .underline(over)
                if !person.groupedRole.isEmpty {
                    Text(person.groupedRole).font(.system(size: 12)).foregroundStyle(Palette.secondText.swiftUI)
                        .frame(minHeight: 16, alignment: .leading)
                }
            }
            .frame(width: trackA, alignment: .leading)
            HStack(alignment: .top, spacing: 0) {
                ReasonsFlow(reasons: person.reasons ?? [])
                    .frame(maxWidth: .infinity, alignment: .leading)
                Image(systemName: "chevron.right")
                    .font(.system(size: over ? 12 : 10, weight: lit ? .bold : .regular))
                    .foregroundStyle(over ? Palette.link.swiftUI : lit ? Palette.text.swiftUI : Palette.secondText.swiftUI)
                    .frame(width: 20, height: 16, alignment: .trailing)
                    .accessibilityHidden(true)
            }
        }
        .padding(.vertical, 6)
        .background {
            if lit {
                RoundedRectangle(cornerRadius: 6)
                    .fill(Palette.mutedFill.swiftUI)
                    .overlay(RoundedRectangle(cornerRadius: 6)
                        .strokeBorder(over ? Palette.link.swiftUI : Palette.controlEdge.swiftUI, lineWidth: over ? 1.5 : 1))
                    .padding(.horizontal, -8)
            }
        }
        .transaction { $0.animation = nil }
        .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
        .padding(.bottom, 1)
        .contentShape(Rectangle())
        .onContinuousHover { phase in
            switch phase {
            case .active: if hovered != person.id { hovered = person.id }
            case .ended: if hovered == person.id { hovered = nil }
            }
        }
        .pointerStyle(.link)
        .onTapGesture { open(person.id) }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(SpokenText.person(name: person.name, role: person.groupedRole, closed: person.isDeactivated,
                                          reasons: person.reasons ?? []))
        .accessibilityAddTraits(marked ? [.isButton, .isSelected] : .isButton)
        .accessibilityAction { open(person.id) }
    }

    // channels is the table of channels to ask in, each a link with its topic.
    private var channels: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 12) {
                Text("Ask in").frame(width: channelWidth, alignment: .leading).accessibilityAddTraits(.isHeader)
                Text("App").frame(width: Self.appWidth, alignment: .leading).accessibilityAddTraits(.isHeader)
                Text("Topic").frame(maxWidth: .infinity, alignment: .leading).accessibilityAddTraits(.isHeader)
            }
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(Palette.secondText.swiftUI)
            .padding(.top, 8)
            .padding(.bottom, 7)
            .overlay(alignment: .bottom) { Palette.controlEdge.swiftUI.frame(height: 1) }
            ForEach(Array(model.channels.enumerated()), id: \.element.name) { index, channel in
                let app = ChatApp.name(for: channel.url)
                let marked = model.channelMark == index
                ruled {
                    Group {
                        if let link = channel.url, SearchModel.openable(link) != nil {
                            Button(ChatApp.label(channel.name)) { model.openLink(link) }
                                .buttonStyle(.plain)
                                .foregroundStyle(Palette.link.swiftUI)
                                .pointerStyle(.link)
                                .help("\(channel.topic.map { "\($0). " } ?? "")Opens in \(app).")
                                .accessibilityLabel(SpokenText.link("Open in \(app)", to: channel.name))
                        } else {
                            Text(ChatApp.label(channel.name))
                                .foregroundStyle(Palette.text.swiftUI)
                                .help("No link on record for this channel.")
                        }
                    }
                    .frame(width: channelWidth, alignment: .leading)
                    Text(app)
                        .foregroundStyle(Palette.secondText.swiftUI)
                        .frame(width: Self.appWidth, alignment: .leading)
                    Text(channel.topic ?? "")
                        .foregroundStyle(Palette.text.swiftUI)
                        .fixedSize(horizontal: false, vertical: true)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .background {
                    if marked {
                        RoundedRectangle(cornerRadius: 6)
                            .fill(Palette.mutedFill.swiftUI)
                            .overlay(RoundedRectangle(cornerRadius: 6)
                                .strokeBorder(Palette.controlEdge.swiftUI, lineWidth: 1))
                            .padding(.horizontal, -8)
                    }
                }
                .accessibilityAddTraits(marked ? .isSelected : [])
            }
        }
    }

    // teams is the table of the teams of record and their team in the org chart.
    private var teams: some View {
        VStack(alignment: .leading, spacing: 0) {
            head("Teams of record", "Team in the org chart")
            ForEach(model.teams) { team in
                ruled {
                    Text(team.name).foregroundStyle(Palette.text.swiftUI).frame(width: trackA, alignment: .leading)
                    Text(team.team ?? "").foregroundStyle(Palette.secondText.swiftUI)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
        }
    }

    // closest is the names nearest the question when it found no one.
    private var closest: some View {
        VStack(alignment: .leading, spacing: 0) {
            head("Closest by name", "")
            ForEach(model.closest) { result in
                ruled {
                    VStack(alignment: .leading, spacing: 0) {
                        Text(result.name).fontWeight(.semibold).foregroundStyle(Palette.text.swiftUI)
                        if !result.role.isEmpty {
                            Text(ClosedMark.words(result.role, closed: result.isDeactivated, size: 12, theme: theme))
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .contentShape(Rectangle())
                .pointerStyle(.link)
                .onTapGesture { open(result.id) }
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(SpokenText.person(
                    name: result.name, role: Role.line(title: result.title, team: result.team, deactivated: false),
                    closed: result.isDeactivated))
                .accessibilityAddTraits(.isButton)
                .accessibilityAction { open(result.id) }
            }
        }
    }

    // askExample puts an example question in the field and asks it, as typing it would. The caret
    // goes back to the field, so Return opens the marked person.
    private func askExample(_ question: String) {
        fieldFocused = true
        Task { await model.askSaved(question) }
    }

    // open keeps the question the answer is for, then opens the person's page.
    private func open(_ id: String) {
        model.commit()
        openPerson(id)
    }

    // openMarked opens the page of the person Return acts on, once the answer is for what the field
    // holds and only while the page still shows.
    private func openMarked() {
        returning?.cancel()
        returning = Task {
            if let id = await model.submitOnPage() { openPerson(id) }
        }
    }

    // head is a column head over tracks A and B.
    private func head(_ a: String, _ b: String) -> some View {
        HStack(spacing: 12) {
            Text(a).frame(width: trackA, alignment: .leading).accessibilityAddTraits(.isHeader)
            Text(b).frame(maxWidth: .infinity, alignment: .leading).accessibilityAddTraits(.isHeader)
        }
        .font(.system(size: 11, weight: .semibold))
        .foregroundStyle(Palette.secondText.swiftUI)
        .padding(.top, 8)
        .padding(.bottom, 7)
        .overlay(alignment: .bottom) { Palette.controlEdge.swiftUI.frame(height: 1) }
    }

    // groupLabel is a group label row inside a table.
    private func groupLabel(_ text: String) -> some View {
        Text(text)
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(Palette.secondText.swiftUI)
            .frame(maxWidth: .infinity, minHeight: 16, alignment: .leading)
            .padding(.vertical, 6)
            .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
            .padding(.bottom, 1)
            .accessibilityAddTraits(.isHeader)
    }

    // ruled is one ruled table row of 13-point text.
    private func ruled<C: View>(@ViewBuilder _ content: () -> C) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) { content() }
            .font(.system(size: 13))
            .frame(minHeight: 16)
            .padding(.vertical, 6)
            .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
            .padding(.bottom, 1)
    }
}

// ReasonsFlow sets reasons by the rule in section 5.7: each reason is one unit with its dot, a
// unit that does not fit starts the next line, a unit wider than the track breaks at spaces, and
// nothing is cut.
struct ReasonsFlow: View {
    // reasons are the reasons in order.
    let reasons: [String]
    // size is the reasons' type size.
    var size: CGFloat = 13

    // body lays out one text per unit and reads them to VoiceOver as one element.
    var body: some View {
        FlowLayout(spacing: 4, lineSpacing: 0) {
            ForEach(reasons.indices, id: \.self) { i in
                Text(i < reasons.count - 1 ? "\(reasons[i]) ·" : reasons[i])
                    .font(.system(size: size))
                    .foregroundStyle(Palette.text.swiftUI)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(reasons.joined(separator: ", "))
    }
}

// FlowLayout places its subviews left to right and starts a new line for one that does not fit.
// A subview wider than the whole width takes the whole width and wraps inside itself.
struct FlowLayout: Layout {
    // spacing is the gap between units on a line.
    var spacing: CGFloat
    // lineSpacing is the gap between lines.
    var lineSpacing: CGFloat

    // sizeThatFits returns the width offered and the height of every line.
    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? .infinity
        let frames = place(subviews, width: width)
        let height = frames.map(\.maxY).max() ?? 0
        let used = frames.map(\.maxX).max() ?? 0
        return CGSize(width: proposal.width ?? used, height: height)
    }

    // placeSubviews puts each subview at the frame place works out.
    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        for (view, frame) in zip(subviews, place(subviews, width: bounds.width)) {
            view.place(at: CGPoint(x: bounds.minX + frame.minX, y: bounds.minY + frame.minY),
                       proposal: ProposedViewSize(frame.size))
        }
    }

    // place works out each subview's frame for a line width.
    private func place(_ subviews: Subviews, width: CGFloat) -> [CGRect] {
        var frames: [CGRect] = []
        var x: CGFloat = 0, y: CGFloat = 0, lineHeight: CGFloat = 0
        for view in subviews {
            var size = view.sizeThatFits(.unspecified)
            if size.width > width {
                size = view.sizeThatFits(ProposedViewSize(width: width, height: nil))
                size.width = width
            }
            if x > 0 && x + size.width > width {
                x = 0
                y += lineHeight + lineSpacing
                lineHeight = 0
            }
            frames.append(CGRect(origin: CGPoint(x: x, y: y), size: size))
            x += size.width + spacing
            lineHeight = max(lineHeight, size.height)
            if size.width >= width {
                x = width
            }
        }
        return frames
    }
}
