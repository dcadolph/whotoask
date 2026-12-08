import AppKit
import WhoToAskKit
import SwiftUI

// SearchView is the owl panel by section 10 of the window's design note: the band with the owl
// and the question, a line in the main color, the answer or one person on the page color, then the
// key hints. It is 400 wide and as tall as its content, up to the screen's height less 16, past which
// the body scrolls between the band and the foot.
struct SearchView: View {
    // model answers the field and holds what the window shows.
    @ObservedObject var model: SearchModel
    // request hands the main window the page the owl opens it on.
    let request: WindowRequest
    // saved holds the pins and saved asks the owl shows while its field is empty.
    @ObservedObject var saved: SavedModel
    // onOpen runs each time the window opens, after the changes are read.
    var onOpen: () async -> Void = {}
    // speak hands a name to VoiceOver to read aloud.
    var speak: (String) -> Void = { AccessibilityNotification.Announcement($0).post() }
    // focused keeps the cursor in the field whenever the window opens.
    @FocusState private var focused: Bool
    // height is the content's height, which the window is sized to.
    @State private var height: CGFloat = 0
    // bodyHeight is the height the body's rows take at full length.
    @State private var bodyHeight: CGFloat = 0
    // chrome is the height of everything but the body: the band, the line, and the lines and
    // foot under the body.
    @State private var chrome: CGFloat = 0
    // openWindow opens the main window.
    @Environment(\.openWindow) private var openWindow

    // width is the panel's width.
    static let width: CGFloat = 400
    // screenGap is how far the panel stays inside the screen's visible height.
    static let screenGap: CGFloat = 16

    // body stacks the band, the main-colored line, the body, and the foot.
    var body: some View {
        VStack(spacing: 0) {
            VStack(spacing: 0) {
                OwlBand(model: model, focused: $focused, announce: announce, openWindow: showWindow)
                Palette.main.swiftUI.frame(height: 2)
            }
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { top = $0 }
            scrolled
            VStack(spacing: 0) {
                if let line = FailedSourceLine(model.failedSources) {
                    OwlFailedLine(line: line)
                }
                if model.detail == nil, !model.changes.isEmpty {
                    ChangesLine { open(Self.homeTarget) }
                }
                KeyHints(hints: KeyHints.owl(model))
            }
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { bottom = $0 }
        }
        .fixedSize(horizontal: false, vertical: true)
        .frame(width: Self.width, alignment: .top)
        .background(Palette.page.swiftUI)
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height = $0 }
        .background(WindowFitter(height: height))
        .onAppear {
            focused = true
            model.openPin = { pin in open(Self.target(pin)) }
            model.rest = OwlRest.rows(saved.saved).rows
            Task {
                await model.opened()
                await saved.load()
                await onOpen()
            }
        }
        .onChange(of: saved.saved) { _, kept in model.rest = OwlRest.rows(kept).rows }
        .onDisappear {
            model.commit()
            model.closed()
        }
    }

    // top is the band and line's height.
    @State private var top: CGFloat = 0
    // bottom is the height of the lines and the foot under the body.
    @State private var bottom: CGFloat = 0

    // room is the most height the body may take before it scrolls.
    private var room: CGFloat {
        let screen = NSScreen.main?.visibleFrame.height ?? 900
        return max(120, screen - Self.screenGap - top - bottom)
    }

    // scrolled is the body as it is when it fits, and in a scroll view of the room left when it
    // does not.
    @ViewBuilder
    private var scrolled: some View {
        if bodyHeight > room {
            ScrollView { measuredBody }.frame(height: room)
        } else {
            measuredBody
        }
    }

    // measuredBody is the body, reporting its full height.
    private var measuredBody: some View {
        OwlBody(model: model, more: OwlRest.rows(saved.saved).more, openInWindow: showWindow,
                openPin: { open(Self.target($0)) }, openHome: { open(Self.homeTarget) })
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { bodyHeight = $0 }
    }

    // showWindow opens the main window on the person the card shows, or on Search with the
    // question the field holds, and brings it forward.
    private func showWindow() {
        if model.detail == nil { model.commit() }
        open(model.detail.map { .person($0.id) } ?? .search(model.query))
    }

    // open opens the main window on target and brings it forward.
    private func open(_ target: WindowRequest.Target) {
        request.pending = WindowRequest.Ask(target: target)
        openWindow(id: MainWindowID.main)
        DockPresence.windowOpened()
    }

    // homeTarget is the window page See Home and More on Home open.
    static let homeTarget = WindowRequest.Target.section(.home)

    // target is the window page a pin opens: Subjects on its subject or Channels on its channel.
    static func target(_ pin: SavedPin) -> WindowRequest.Target {
        pin.kind == .channel ? .channel(pin.key) : .subject(pin.key)
    }

    // announce says what the keys just marked to VoiceOver, since focus stays in the field and
    // the mark alone is never spoken.
    private func announce(_ words: String?) {
        guard let words else { return }
        speak(words)
    }
}

// OwlBand is the band at the panel's top: the color owl, the question, the spinner's slot, and the
// menu button, drawn in a dark scheme on the band color. It grows with the question to three
// lines.
struct OwlBand: View {
    // model answers the field.
    @ObservedObject var model: SearchModel
    // focused keeps the cursor in the field.
    var focused: FocusState<Bool>.Binding
    // announce speaks the words for a newly marked row.
    let announce: (String?) -> Void
    // openWindow opens the window on what the panel shows.
    let openWindow: () -> Void

    // lineHeight is one line of the question.
    static let lineHeight: CGFloat = 20
    // inset is the space above and below the question.
    static let inset: CGFloat = 18
    // backTab is the key Shift Tab types.
    static let backTab = KeyEquivalent("\u{19}")

    // body lays the parts out 16, 12, 8, 8, and 10 apart, leading to trailing, on the first line.
    var body: some View {
        let first = Self.inset + Self.lineHeight / 2
        HStack(alignment: .top, spacing: 0) {
            OwlArt()
                .padding(.top, first - OwlArt.size.height / 2)
                .padding(.leading, 16)
            field
                .frame(width: 280, alignment: .leading)
                .padding(.vertical, Self.inset)
                .padding(.leading, 12)
            Group {
                if model.asking { LateSpinner() }
            }
            .frame(width: 16, height: 16)
            .padding(.top, first - 8)
            .padding(.leading, 8)
            OwlMenu(openWindow: openWindow)
                .foregroundStyle(Palette.bandText.swiftUI)
                .padding(.top, first - 14)
                .padding(.leading, 8)
            Spacer(minLength: 10)
        }
        .environment(\.colorScheme, .dark)
        .frame(maxWidth: .infinity, minHeight: Self.inset * 2 + Self.lineHeight, alignment: .topLeading)
        .background(Palette.owlBand.swiftUI)
    }

    // field is the question, with the keys that move the mark, act on it, and open the window.
    private var field: some View {
        TextField(
            "Question",
            text: $model.query,
            prompt: Text("Who to ask about…").foregroundStyle(Palette.bandPlaceholder.swiftUI),
            axis: .vertical
        )
        .textFieldStyle(.plain)
        .font(.system(size: 17))
        .foregroundStyle(Palette.bandText.swiftUI)
        .tint(Palette.main.swiftUI)
        .lineLimit(1...3)
        .focused(focused)
        .onSubmit { Task { await model.submit() } }
        .onChange(of: model.query) { _, text in model.typed(text) }
        .onKeyPress(.downArrow) {
            announce(model.moveDown())
            return .handled
        }
        .onKeyPress(.upArrow) {
            announce(model.moveUp())
            return .handled
        }
        .onKeyPress(.escape) { model.escape() ? .handled : .ignored }
        .onKeyPress(keys: [.tab, Self.backTab]) { press in
            let back = press.key == Self.backTab || press.modifiers.contains(.shift)
            guard let words = back ? model.toPeople() : model.toChannels() else { return .ignored }
            announce(words)
            return .handled
        }
        .onKeyPress(keys: [.return]) { press in
            guard press.modifiers.contains(.command) else { return .ignored }
            Task { await model.showMarked() }
            return .handled
        }
        .onKeyPress(keys: ["o"]) { press in
            guard press.modifiers == .command else { return .ignored }
            openWindow()
            return .handled
        }
    }
}

// OwlArt is the site's color owl, rendered from site/logo.svg into the bundle at build time. A
// build with no bundled image keeps its space empty. VoiceOver skips it.
struct OwlArt: View {
    // size is the owl's size in points.
    static let size = CGSize(width: 22, height: 29)
    // image is the bundled owl, nil outside a built app.
    static let image = Bundle.main.image(forResource: "Owl")

    // body draws the owl at its size.
    var body: some View {
        Group {
            if let image = Self.image {
                Image(nsImage: image).resizable().interpolation(.high)
            } else {
                Color.clear
            }
        }
        .frame(width: Self.size.width, height: Self.size.height)
        .accessibilityHidden(true)
    }
}

// OwlBody is what the panel shows under the band: a person's card, the empty index's welcome, or
// the answer, with a line for each state in between.
struct OwlBody: View {
    // model holds what the panel shows.
    @ObservedObject var model: SearchModel
    // more says the resting lists hold more than the owl shows.
    var more = false
    // openInWindow opens the window on what the panel shows.
    let openInWindow: () -> Void
    // openPin opens the window on a pin.
    var openPin: (SavedPin) -> Void = { _ in }
    // openHome opens the window on Home.
    var openHome: () -> Void = {}

    // body picks the state and pads it 8 from every side.
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let person = model.detail {
                PersonCard(person: person, model: model, openInWindow: openInWindow)
                    .padding(.horizontal, 8)
            } else if model.empty {
                EmptyIndex(openInWindow: openInWindow)
            } else {
                if model.sample {
                    PanelLabel(text: "Sample company")
                }
                if model.resting {
                    OwlRestList(model: model, more: more, openPin: openPin, openHome: openHome)
                } else {
                    ResultsView(model: model)
                }
            }
        }
        .padding(.vertical, 8)
        .padding(.horizontal, 8)
        .frame(width: SearchView.width, alignment: .leading)
    }
}

// OwlRestList is the owl at rest by section 5.1 of the W9 design note: the pins the index holds
// now under "Pins", the saved asks under "Saved asks", and "More on Home" when there are more.
// A label with no rows is left out. A past question is never here.
struct OwlRestList: View {
    // model holds the rows and the mark.
    @ObservedObject var model: SearchModel
    // more says there are more pins or asks than the owl shows.
    let more: Bool
    // openPin opens the window on a pin.
    let openPin: (SavedPin) -> Void
    // openHome opens the window on Home.
    let openHome: () -> Void

    // moreLink is the words of the link to Home.
    static let moreLink = "More on Home"

    // body lists the pins, then the asks, then the link.
    var body: some View {
        let rows = Array(model.rest.enumerated())
        let pins = rows.filter { if case .pin = $0.element { true } else { false } }
        let asks = rows.filter { if case .ask = $0.element { true } else { false } }
        VStack(alignment: .leading, spacing: 0) {
            if !pins.isEmpty { PanelLabel(text: "Pins") }
            ForEach(pins, id: \.offset) { index, row in
                if case .pin(let pin) = row {
                    Button { openPin(pin) } label: {
                        HStack(spacing: 6) {
                            Image(systemName: HomePins.symbol(pin.kind))
                                .font(.system(size: 12))
                                .foregroundStyle(Palette.secondText.swiftUI)
                                .accessibilityHidden(true)
                            Text(HomePins.label(pin)).font(.system(size: 13)).foregroundStyle(Palette.text.swiftUI)
                        }
                        .padding(.horizontal, 8)
                        .frame(maxWidth: .infinity, minHeight: 28, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .background { MarkBackground(marked: model.restMark == index) }
                    .accessibilityAddTraits(model.restMark == index ? .isSelected : [])
                }
            }
            if !asks.isEmpty { PanelLabel(text: "Saved asks") }
            ForEach(asks, id: \.offset) { index, row in
                if case .ask(let question) = row {
                    Button { Task { await model.askSaved(question) } } label: {
                        Text(question)
                            .font(.system(size: 13))
                            .foregroundStyle(Palette.text.swiftUI)
                            .multilineTextAlignment(.leading)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.vertical, 6)
                            .padding(.horizontal, 8)
                            .frame(maxWidth: .infinity, minHeight: 28, alignment: .leading)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .background { MarkBackground(marked: model.restMark == index) }
                    .accessibilityAddTraits(model.restMark == index ? .isSelected : [])
                }
            }
            if more {
                Button(Self.moreLink, action: openHome)
                    .buttonStyle(.plain)
                    .font(.system(size: 12))
                    .foregroundStyle(Palette.link.swiftUI)
                    .underline()
                    .pointerStyle(.link)
                    .padding(.horizontal, 8)
                    .frame(maxWidth: .infinity, minHeight: 28, alignment: .leading)
            }
        }
    }
}

// PanelLabel is a label row in the panel: 11 semibold second text, 8 above and 3 under, 16 from the
// panel's side.
struct PanelLabel: View {
    // text is the label's words.
    let text: String

    // body sets the label in its row.
    var body: some View {
        Text(text)
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(Palette.secondText.swiftUI)
            .frame(height: 13, alignment: .leading)
            .padding(.top, 8)
            .padding(.bottom, 3)
            .padding(.horizontal, 8)
            .accessibilityAddTraits(.isHeader)
    }
}

// EmptyIndex is the panel over an index that holds no one, by section 10.8.
struct EmptyIndex: View {
    // openInWindow opens the window, where a folder, a token, or the sample is picked.
    let openInWindow: () -> Void

    // body stacks the title, the sentence, and the button 16 from the panel's side.
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text("I know nothing yet.")
                .font(.system(size: 22, weight: .bold, design: .serif))
                .foregroundStyle(Palette.text.swiftUI)
                .frame(minHeight: 26, alignment: .leading)
                .accessibilityAddTraits(.isHeader)
            Text("Open the window to pick a folder, add a token, or load the sample company.")
                .font(.system(size: 12))
                .foregroundStyle(Palette.secondText.swiftUI)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.top, 6)
            Button("Open Window", action: openInWindow)
                .buttonStyle(MainFaceButton())
                .padding(.top, 16)
        }
        .padding(.top, 20)
        .padding(.bottom, 20)
        .padding(.horizontal, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

// WindowFitter sizes the window it sits in to height whenever height changes.
struct WindowFitter: NSViewRepresentable {
    // height is the content height the window should have.
    let height: CGFloat

    // makeNSView returns an empty view, used only to reach its window.
    func makeNSView(context: Context) -> NSView { NSView() }

    // updateNSView resizes the window after the current layout pass finishes.
    func updateNSView(_ view: NSView, context: Context) {
        let height = height
        DispatchQueue.main.async { WindowFit.apply(view.window, height: height) }
    }
}

// ResultsView lists the people and channels the last question suggests, by section 10.3, or
// says why there is nothing.
struct ResultsView: View {
    // model holds the answer and shows a person on click.
    @ObservedObject var model: SearchModel

    // body lists people first, closed accounts after a rule, then channels and teams.
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let message = model.message {
                Text(message)
                    .font(.system(size: 13))
                    .foregroundStyle(Palette.text.swiftUI)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.vertical, 12)
                    .padding(.horizontal, 8)
            } else if model.query.isEmpty, model.people.isEmpty {
                Text("Type a question or a name.")
                    .font(.system(size: 12))
                    .foregroundStyle(Palette.secondText.swiftUI)
                    .padding(.vertical, 12)
                    .padding(.horizontal, 8)
            }
            ForEach(Array(model.people.enumerated()), id: \.element.id) { index, person in
                if person.isDeactivated, index == model.people.firstIndex(where: \.isDeactivated), index > 0 {
                    Palette.rowRule.swiftUI.frame(height: 1)
                        .padding(.vertical, 4)
                        .padding(.horizontal, 8)
                }
                Button { Task { await model.select(person.id) } } label: {
                    PersonRow(person: person)
                }
                .buttonStyle(.plain)
                .background { MarkBackground(marked: model.selected == index) }
                .accessibilityAddTraits(model.selected == index ? .isSelected : [])
            }
            if !model.closest.isEmpty {
                PanelLabel(text: "Closest by name")
                ForEach(model.closest) { hit in
                    Button { Task { await model.select(hit.id) } } label: {
                        ClosestRow(hit: hit)
                    }
                    .buttonStyle(.plain)
                }
            }
            if !model.channels.isEmpty {
                PanelLabel(text: "Ask in")
                ForEach(Array(model.channels.enumerated()), id: \.element.name) { index, channel in
                    ChannelRow(channel: channel, model: model)
                        .background { MarkBackground(marked: model.channelMark == index) }
                        .accessibilityAddTraits(model.channelMark == index ? .isSelected : [])
                }
            }
            if !model.teams.isEmpty {
                PanelLabel(text: "Teams of record")
                ForEach(model.teams) { team in
                    TeamRow(team: team)
                }
            }
        }
    }
}

// MarkBackground is the shape behind a result row: the muted fill with a 1-point control edge at
// radius 6 when the row is marked, nothing otherwise. It is never rust.
struct MarkBackground: View {
    // marked reports whether the row is the one Return acts on.
    let marked: Bool

    // body fills and outlines the row's shape when marked.
    var body: some View {
        if marked {
            RoundedRectangle(cornerRadius: 6)
                .fill(Palette.mutedFill.swiftUI)
                .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Palette.controlEdge.swiftUI, lineWidth: 1))
        }
    }
}

// TeamRow is one team of record: its handle and the org chart team it names. It is plain text
// on purpose, since a team has no profile to show and nobody to message.
struct TeamRow: View {
    // team is the team shown.
    let team: AskTeam

    // body shows the handle, with the org chart team beside it when one matches.
    var body: some View {
        HStack(spacing: 6) {
            Text(team.name).font(.system(size: 13)).foregroundStyle(Palette.text.swiftUI)
            if let label = team.team?.nonEmpty {
                Text(label).font(.system(size: 12)).foregroundStyle(Palette.secondText.swiftUI)
            }
        }
        .frame(maxWidth: .infinity, minHeight: 28, alignment: .leading)
        .padding(.horizontal, 8)
    }
}

// PersonRow is one suggested person: the name, the role, "Account closed" on its own line for a
// closed account, and every reason. It shows no strength: the list is already best match first,
// and the reasons say why.
struct PersonRow: View {
    // person is the suggestion shown.
    let person: AskPerson

    // body stacks the name, role, and reasons 8 inside the row's edges.
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(person.name)
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(Palette.text.swiftUI)
                .frame(minHeight: 16, alignment: .leading)
            if !person.groupedRole.isEmpty {
                Text(person.groupedRole)
                    .font(.system(size: 12))
                    .foregroundStyle(Palette.secondText.swiftUI)
                    .frame(minHeight: 15, alignment: .leading)
            }
            if person.isDeactivated {
                Text(Role.mark)
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(Palette.text.swiftUI)
                    .frame(minHeight: 15, alignment: .leading)
            }
            if let reasons = person.reasons, !reasons.isEmpty {
                ReasonsFlow(reasons: reasons, size: 12)
                    .padding(.top, 2)
            }
        }
        .padding(.vertical, 6)
        .padding(.horizontal, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(SpokenText.person(name: person.name, role: person.groupedRole, closed: person.isDeactivated,
                                          reasons: person.reasons ?? []))
    }
}

// ClosestRow is one person the name search found when the answer named no one: name over role,
// the role led by "Account closed" for a person who can no longer be reached.
struct ClosestRow: View {
    // hit is the person found.
    let hit: SearchResult
    // theme colors the role line.
    @Environment(\.theme) private var theme

    // body shows the name with the role line under it in a 43-point row.
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(hit.name)
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(Palette.text.swiftUI)
            if !hit.role.isEmpty {
                Text(ClosedMark.words(hit.role, closed: hit.isDeactivated, size: 12, theme: theme))
            }
        }
        .padding(.horizontal, 8)
        .frame(maxWidth: .infinity, minHeight: 43, alignment: .leading)
        .contentShape(Rectangle())
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(SpokenText.person(
            name: hit.name, role: Role.line(title: hit.title, team: hit.team, deactivated: false),
            closed: hit.isDeactivated))
    }
}

// ChannelRow is one suggested channel: the "#name" link when it has one, and the app it opens in
// at the trailing edge.
struct ChannelRow: View {
    // channel is the suggestion shown.
    let channel: AskChannel
    // model opens the channel's link.
    let model: SearchModel

    // body shows the channel name, as a link when it has one.
    var body: some View {
        HStack(spacing: 8) {
            if let url = channel.url, SearchModel.openable(url) != nil {
                Button(ChatApp.label(channel.name)) { model.openLink(url) }
                    .buttonStyle(.plain)
                    .font(.system(size: 13))
                    .foregroundStyle(Palette.link.swiftUI)
                    .pointerStyle(.link)
                    .accessibilityLabel(SpokenText.link("Open in \(ChatApp.name(for: url))", to: channel.name))
                Spacer(minLength: 8)
                Text("Opens in \(ChatApp.name(for: url))")
                    .font(.system(size: 12))
                    .foregroundStyle(Palette.secondText.swiftUI)
                    .accessibilityHidden(true)
            } else {
                Text(ChatApp.label(channel.name)).font(.system(size: 13)).foregroundStyle(Palette.text.swiftUI)
            }
        }
        .frame(maxWidth: .infinity, minHeight: 28, alignment: .leading)
        .padding(.horizontal, 8)
    }
}

extension String {
    // nonEmpty is the string, or nil when it is empty.
    var nonEmpty: String? { isEmpty ? nil : self }
}
