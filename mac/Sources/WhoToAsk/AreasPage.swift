import SwiftUI
import WhoToAskKit

// AreasPage counts an area by section 9.4 of the design note: a field that names subjects and
// folders, then four columns, one per heading, each with its count and the subjects filed there.
// It has no New Area control and saves no area.
struct AreasPage: View {
    // model holds the area and its coverage.
    @ObservedObject var model: AreaModel
    // failed are the sources that failed their last run.
    let failed: [String]
    // openSources opens Sources and data, where a failure is explained.
    let openSources: () -> Void
    // openSubject opens a subject's page.
    let openSubject: (String) -> Void
    // speak hands words to VoiceOver to read aloud.
    var speak: (String) -> Void = { AccessibilityNotification.Announcement($0).post() }
    // width is the width the page is given.
    @State private var width = PageGrid.Kind.areas.standard

    // grid is the page's grid at its width.
    private var grid: PageGrid { PageGrid(.areas, width: width) }

    // body is the page, or what stands in its place while the index is not built yet.
    var body: some View {
        Group {
            if model.error == SearchModel.noIndex {
                EmptySection(symbol: SidebarItem.areas.symbol, sentence: MainWindowView.emptySentence(.areas),
                             link: MainWindowView.emptyLink, action: openSources)
            } else {
                content
            }
        }
        .background(Palette.page.swiftUI)
        .grid(grid, width: $width)
        .task { if model.choices.isEmpty { await model.loadChoices() } }
    }

    // content stacks the title, the sub line, the field, the note, the columns, and the notice.
    private var content: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                PageTitle(text: model.title)
                Text(model.answer == nil
                     ? "Name subjects or folders to see how many have nobody, one, two, or more people on record."
                     : "Each subject is filed by how many people with an open account are on record for it.")
                    .font(.system(size: 13))
                    .foregroundStyle(Palette.secondText.swiftUI)
                    .fixedSize(horizontal: false, vertical: true)
                    .measured()
                    .padding(.top, 4)
                FailedSourceNote(sources: failed, open: openSources)
                AreaField(model: model, speak: speak).padding(.top, 16)
                if let note = model.note {
                    Text(note)
                        .font(.system(size: 13))
                        .foregroundStyle(Palette.secondText.swiftUI)
                        .fixedSize(horizontal: false, vertical: true)
                        .measured()
                        .padding(.top, 8)
                }
                if let error = model.error {
                    FailedLines(error: error) { Task { await model.count() } }.padding(.top, 16)
                } else if let answer = model.answer {
                    columns(answer).padding(.top, 24)
                    Text(PersonRisk.notice)
                        .font(.system(size: 11))
                        .foregroundStyle(Palette.secondText.swiftUI)
                        .fixedSize(horizontal: false, vertical: true)
                        .measured()
                        .padding(.top, 24)
                }
            }
            .padding(.horizontal, 24)
            .padding(.top, 16)
            .padding(.bottom, 24)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    // columns lays the four heads in one grid row so their rules stay level, and each column's
    // subjects under its head.
    private func columns(_ answer: CoverageAnswer) -> some View {
        Grid(alignment: .topLeading, horizontalSpacing: 12, verticalSpacing: 0) {
            GridRow(alignment: .bottom) {
                ForEach(Heading.all, id: \.self) { heading in
                    head(heading, count: answer.counts.count(heading))
                }
            }
            GridRow(alignment: .top) {
                ForEach(Heading.all, id: \.self) { heading in
                    column(heading)
                }
            }
        }
    }

    // head is a column's count, then its label, then the head rule.
    private func head(_ heading: Heading, count: Int) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Text("\(count)")
                .font(.system(size: 26, weight: .semibold))
                .foregroundStyle(Palette.text.swiftUI)
                .frame(height: 30, alignment: .bottomLeading)
            Text(heading.label)
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(Palette.text.swiftUI)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.top, 2)
            Palette.controlEdge.swiftUI.frame(height: 1).padding(.top, 8)
        }
        .frame(width: track(heading), alignment: .leading)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(count) \(count == 1 ? "subject" : "subjects") with \(Self.spoken(heading))")
        .accessibilityAddTraits(.isHeader)
    }

    // spoken is a heading as VoiceOver reads it after a count.
    static func spoken(_ heading: Heading) -> String {
        switch heading {
        case .nobody: "nobody active on record"
        case .one: "one active person on record"
        case .two: "two active people on record"
        case .more: "three or more active people on record"
        }
    }

    // column lists the subjects filed under heading. Under one and two the active people are
    // named under the subject. A closed account adds its own line.
    private func column(_ heading: Heading) -> some View {
        let filed = model.filed(heading)
        return VStack(alignment: .leading, spacing: 0) {
            if filed.isEmpty {
                Text("No subjects.")
                    .font(.system(size: 13))
                    .foregroundStyle(Palette.secondText.swiftUI)
                    .padding(.top, 8)
            }
            ForEach(filed, id: \.subject) { item in
                VStack(alignment: .leading, spacing: 0) {
                    TextLink(text: item.subject, help: "Open \(item.subject)") { openSubject(item.subject) }
                        .frame(minHeight: 16)
                    if heading == .one || heading == .two, let active = item.active, !active.isEmpty {
                        Text(active.map(\.name).joined(separator: ", "))
                            .font(.system(size: 13))
                            .foregroundStyle(Palette.text.swiftUI)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if let line = AreaModel.closedLine(item) {
                        Text(line)
                            .font(.system(size: 11))
                            .foregroundStyle(Palette.secondText.swiftUI)
                    }
                }
                .padding(.top, 8)
            }
        }
        .frame(width: track(heading), alignment: .leading)
    }

    // track is the width of heading's column, three lattice columns of the page's twelve.
    private func track(_ heading: Heading) -> CGFloat {
        grid.track(from: 3 * (Heading.all.firstIndex(of: heading) ?? 0), span: 3)
    }
}

// AreaField names the area's subjects and folders as chips, by section 5.8. Typing lists the
// names the index offers under the field. Only those can be added.
struct AreaField: View {
    // model holds the names and what can be named.
    @ObservedObject var model: AreaModel
    // speak hands words to VoiceOver to read aloud.
    let speak: (String) -> Void
    // text is what is typed.
    @State private var text = ""
    // mark is the suggestion Return adds.
    @State private var mark = 0
    // chosen is the chip Delete removes, nil when none is selected.
    @State private var chosen: String?
    // focused says the caret is in the field.
    @FocusState private var focused: Bool

    // body is the box of chips and the text field, with the list of names under it.
    var body: some View {
        let shown = model.suggestions(text)
        VStack(alignment: .leading, spacing: 4) {
            FlowLayout(spacing: 4, lineSpacing: 4) {
                ForEach(model.names, id: \.self) { chip($0) }
                TextField("Add a subject or folder", text: $text)
                    .textFieldStyle(.plain)
                    .font(.system(size: 13))
                    .frame(minWidth: 120)
                    .focused($focused)
                    .onChange(of: text) { mark = 0; chosen = nil }
                    .onSubmit { add(shown) }
                    .onKeyPress(.downArrow) { move(to: mark + 1, in: shown) }
                    .onKeyPress(.upArrow) { move(to: mark - 1, in: shown) }
                    .onKeyPress(.escape) {
                        guard !text.isEmpty else { return .ignored }
                        text = ""
                        return .handled
                    }
                    .onKeyPress(characters: [","]) { _ in
                        add(shown)
                        return .handled
                    }
                    .onKeyPress(.delete) { deleteKey() }
                    .help("Type to find a subject or folder. Return or a comma adds it")
            }
            .padding(3)
            .padding(.horizontal, 4)
            .frame(minHeight: 30, alignment: .leading)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Palette.fieldFace.swiftUI, in: RoundedRectangle(cornerRadius: 6))
            .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Palette.controlEdge.swiftUI, lineWidth: 1))
            .contentShape(Rectangle())
            .onTapGesture { focused = true }
            if !shown.isEmpty, focused {
                suggestions(shown)
            }
        }
    }

    // chip is one named subject or folder with its remove button.
    private func chip(_ name: String) -> some View {
        let known = model.kind(name) != nil
        let kind = model.kind(name)?.rawValue ?? "name"
        return HStack(spacing: 6) {
            if !known {
                Image(systemName: "exclamationmark.circle")
                    .font(.system(size: 11))
                    .foregroundStyle(Palette.secondText.swiftUI)
                    .accessibilityHidden(true)
            }
            Text(name)
                .font(.system(size: 12))
                .foregroundStyle(known ? Palette.text.swiftUI : Palette.secondText.swiftUI)
            Button {
                Task { await model.remove(name) }
            } label: {
                Image(systemName: "xmark").font(.system(size: 9, weight: .semibold))
            }
            .buttonStyle(.plain)
            .foregroundStyle(Palette.secondText.swiftUI)
            .help("Take \(name) out of the area")
            .accessibilityLabel("Remove \(name)")
        }
        .padding(.horizontal, 8)
        .frame(height: 22)
        .background(Palette.chipFill.swiftUI, in: RoundedRectangle(cornerRadius: 5))
        .overlay(RoundedRectangle(cornerRadius: 5).strokeBorder(Palette.rowRule.swiftUI, lineWidth: 1))
        .overlay {
            if chosen == name {
                RoundedRectangle(cornerRadius: 7)
                    .strokeBorder(Color(nsColor: .keyboardFocusIndicatorColor), lineWidth: 3)
                    .padding(-2)
            }
        }
        .help(known ? "A \(kind) in this area" : "Nothing on record matches this name")
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(name), \(kind)")
    }

    // suggestions is the list of names under the field, at most eight rows before it scrolls.
    private func suggestions(_ shown: [AreaChoice]) -> some View {
        ScrollView {
            VStack(spacing: 0) {
                ForEach(shown.indices, id: \.self) { i in
                    let choice = shown[i]
                    HStack {
                        Text(choice.name).font(.system(size: 13)).foregroundStyle(Palette.text.swiftUI)
                        Spacer(minLength: 8)
                        Text(choice.kind.rawValue).font(.system(size: 12)).foregroundStyle(Palette.secondText.swiftUI)
                    }
                    .padding(.horizontal, 8)
                    .frame(height: 24)
                    .background(Palette.mutedFill.swiftUI.opacity(i == mark ? 1 : 0), in: RoundedRectangle(cornerRadius: 4))
                    .contentShape(Rectangle())
                    .onTapGesture {
                        mark = i
                        add(shown)
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityAddTraits(i == mark ? [.isButton, .isSelected] : .isButton)
                }
            }
            .padding(4)
        }
        .frame(maxHeight: 8 * 24 + 8)
        .fixedSize(horizontal: false, vertical: true)
        .background(Palette.fieldFace.swiftUI, in: RoundedRectangle(cornerRadius: 6))
        .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Palette.controlEdge.swiftUI, lineWidth: 1))
    }

    // move marks the suggestion on row and speaks its name, since focus stays in the field. Past
    // either end the mark stays and nothing is spoken. The key is always taken.
    private func move(to row: Int, in shown: [AreaChoice]) -> KeyPress.Result {
        if shown.indices.contains(row) {
            mark = row
            speak(shown[row].name)
        }
        return .handled
    }

    // add names the marked suggestion and empties the field. Free text is never added.
    private func add(_ shown: [AreaChoice]) {
        guard shown.indices.contains(mark) else { return }
        let name = shown[mark].name
        text = ""
        mark = 0
        Task { await model.add(name) }
    }

    // deleteKey selects the last chip on the first Delete in an empty field and removes it on the
    // second.
    private func deleteKey() -> KeyPress.Result {
        guard text.isEmpty, let last = model.names.last else { return .ignored }
        if chosen == last {
            chosen = nil
            Task { await model.remove(last) }
        } else {
            chosen = last
        }
        return .handled
    }
}
