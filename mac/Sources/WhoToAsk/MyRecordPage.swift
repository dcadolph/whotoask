import AppKit
import SwiftUI
import WhoToAskKit

// MyRecordPage is the My record section of the main window, laid out by section 9.9 of the
// window's design note: what the index says about the user on the left, their own past
// conversations on the right, how the tie was made, and Remove Me in a bar pinned to the foot.
struct MyRecordPage: View {
    // model reads the user's own record, the person it names, and what rests on them.
    @ObservedObject var model: SearchModel
    // people is everyone in the index, for the pick sheet.
    let people: [ListedPerson]
    // core reads the user's own conversations.
    let core: Core?
    // failed are the sources that failed their last run.
    var failed: [String] = []
    // openSources opens Sources and data, where a failed source's link goes.
    var openSources: () -> Void = {}
    // openSubject opens a subject's page.
    var openSubject: (String) -> Void = { _ in }
    // opener opens a conversation's link in its own app and reports whether it did.
    var opener: (URL) -> Bool = { NSWorkspace.shared.open($0) }
    // running says a run is reading the sources, which Remove Me waits for.
    var running = false
    // rereads counts the times the window read everything again, each of which reads the record again.
    var rereads = 0
    // onRemoved hears the id of the person Remove Me took out of the index.
    var onRemoved: (String) async -> Void = { _ in }
    // conversations are the user's most recent conversations, newest first.
    @State private var conversations: [Episode] = []
    // picking shows the sheet that picks the user's record by hand.
    @State private var picking = false
    // removing asks the user to confirm Remove Me.
    @State private var removing = false
    // forgetting says Remove Me was confirmed and is not done yet.
    @State private var forgetting = false
    // width is the width the page is given.
    @State private var width = PageGrid.Kind.myRecord.standard

    // keyWidth is the key track, fixed at the start of the left half.
    static let keyWidth: CGFloat = 132

    // grid is the page's grid at its width.
    private var grid: PageGrid { PageGrid(.myRecord, width: width) }

    // body shows the tied record, the sentence for why none is tied, a failed read, or the late
    // spinner while the record is read.
    var body: some View {
        Group {
            switch MyRecordState.pick(me: model.me, shown: model.detail?.id, message: model.message) {
            case .tied:
                if let me = model.me, let person = model.detail { tied(me, person) }
            case .untied:
                untied
            case .empty:
                EmptySection(symbol: SidebarItem.myRecord.symbol, sentence: MainWindowView.emptySentence(.myRecord),
                             link: MainWindowView.emptyLink, action: openSources)
            case .failed(let error):
                FailedRead(error: error) { Task { await load() } }
            case .loading:
                LoadingPage()
            }
        }
        .background(Palette.page.swiftUI)
        .grid(grid, width: $width)
        .task(id: rereads) { await load() }
        .sheet(isPresented: $picking) { PickSheet(people: people, model: model) { Task { await load() } } }
    }

    // tied lays out the record with the foot bar pinned under it.
    private func tied(_ me: MyRecord, _ person: PersonDetail) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                title(person.name)
                let role = [person.title, person.team].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", ")
                if !role.isEmpty { second(role).padding(.top, 4) }
                if let email = person.email, !email.isEmpty { second(email).textSelection(.enabled) }
                FailedSourceNote(sources: failed, open: openSources)
                HStack(alignment: .top, spacing: 12) {
                    VStack(alignment: .leading, spacing: 0) {
                        head("What the index says about you")
                        facts(person)
                        head("How the tie was made").padding(.top, 16)
                        Text(me.line)
                            .font(.system(size: 13))
                            .foregroundStyle(Palette.text.swiftUI)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.top, 6)
                    }
                    .frame(width: grid.track(from: 0, span: 6), alignment: .leading)
                    VStack(alignment: .leading, spacing: 0) {
                        head("Your past conversations")
                        if conversations.isEmpty {
                            second("No conversations on record.").padding(.vertical, 6)
                        }
                        ForEach(conversations.indices, id: \.self) { conversationRow(conversations[$0]) }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .padding(.top, 16)
            }
            .padding(.horizontal, 24)
            .padding(.top, 16)
            .padding(.bottom, 24)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .safeAreaInset(edge: .bottom, spacing: 0) { footBar }
    }

    // noFacts stands under the facts head when the index holds none, so the head is never bare.
    static let noFacts = "Nothing on record yet."

    // facts is the key and value rows, each left out when the index has nothing for it, or one
    // line saying so when it has nothing at all. "On
    // record for" is every subject from the three groups of the person page, by name, as links.
    private func facts(_ person: PersonDetail) -> some View {
        let risk = model.risk
        let subjects = risk?.subjects ?? []
        let before: [(String, String)] = [
            ("Manager", person.manager?.name ?? ""),
            ("Team", person.team ?? ""),
        ].filter { !$0.1.isEmpty }
        let after: [(String, String)] = [
            ("Alone on record for", (risk?.sole ?? []).joined(separator: ", ")),
            ("Lead on record for", (risk?.led ?? []).map(\.subject).joined(separator: ", ")),
            ("Accounts tied", (person.identities ?? []).joined(separator: ", ")),
            ("Your channels", model.ownChannels(person).map(ChatApp.label).joined(separator: ", ")),
        ].filter { !$0.1.isEmpty }
        return VStack(alignment: .leading, spacing: 0) {
            if before.isEmpty, subjects.isEmpty, after.isEmpty {
                second(Self.noFacts).padding(.vertical, 6)
            }
            ForEach(before, id: \.0) { keyRow($0, value: $1) }
            if !subjects.isEmpty {
                keyRow("On record for") {
                    FlowLayout(spacing: 4, lineSpacing: 0) {
                        ForEach(subjects.indices, id: \.self) { i in
                            let name = subjects[i]
                            TextLink(text: i < subjects.count - 1 ? "\(name)," : name, help: "Open \(name)") {
                                openSubject(name)
                            }
                            .accessibilityLabel(name)
                        }
                    }
                }
            }
            ForEach(after, id: \.0) { keyRow($0, value: $1) }
        }
    }

    // keyRow is one key and value row with the value in text color.
    private func keyRow(_ key: String, value: String) -> some View {
        keyRow(key) {
            Text(value).foregroundStyle(Palette.text.swiftUI)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
        }
    }

    // keyRow is one row: the key in second text on the key track, then value.
    private func keyRow<V: View>(_ key: String, @ViewBuilder value: () -> V) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(key).foregroundStyle(Palette.secondText.swiftUI).frame(width: Self.keyWidth, alignment: .leading)
            value().frame(maxWidth: .infinity, alignment: .leading)
        }
        .font(.system(size: 13))
        .padding(.vertical, 6)
    }

    // conversationRow is the place over the source and the day, with a link to open it.
    private func conversationRow(_ episode: Episode) -> some View {
        let source = SourceLabel.of(episode.source)
        return VStack(alignment: .leading, spacing: 0) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(episode.place ?? episode.kind)
                    .font(.system(size: 13))
                    .foregroundStyle(Palette.text.swiftUI)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                if let link = episode.permalink, let url = URL(string: link) {
                    Button("Open in \(source)") { _ = opener(url) }
                        .buttonStyle(.plain)
                        .font(.system(size: 13))
                        .foregroundStyle(Palette.link.swiftUI)
                        .pointerStyle(.link)
                        .frame(width: 110, alignment: .trailing)
                }
            }
            Text("\(source). \(Self.day(episode.when)).")
                .font(.system(size: 12))
                .foregroundStyle(Palette.secondText.swiftUI)
        }
        .padding(.vertical, 6)
        .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
        .padding(.bottom, 1)
    }

    // footBar is the sentence about Remove Me and its button, pinned to the foot of the page.
    private var footBar: some View {
        HStack(alignment: .bottom, spacing: 12) {
            Text("Remove Me takes you out of the index, your conversations, facts, and votes on this Mac, "
                + "and keeps you out of every later index. What other people wrote stays and can still "
                + "name you, such as a channel's topic. It cannot be undone.")
                .font(.system(size: 12))
                .foregroundStyle(Palette.secondText.swiftUI)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: 564, alignment: .leading)
            Spacer(minLength: 0)
            if forgetting && running {
                Text("Removing. This waits for the refresh to finish.")
                    .font(.system(size: 12))
                    .foregroundStyle(Palette.text.swiftUI)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Button("Remove Me from This Index…") { removing = true }
                .disabled(forgetting)
                .buttonStyle(PlainFaceButton())
                .help("Remove your record from this index. Asks first")
                .accessibilityHint("Asks before it removes anything")
        }
        .padding(.horizontal, 24)
        .padding(.top, 16)
        .padding(.bottom, 24)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Palette.page.swiftUI)
        .overlay(alignment: .top) { Palette.rowRule.swiftUI.frame(height: 1) }
        .confirmationDialog("Remove your record from this index?", isPresented: $removing) {
            Button("Remove Me", role: .destructive) {
                Task {
                    forgetting = true
                    let id = model.me?.person
                    if await model.forgetMe(), let id { await onRemoved(id) }
                    forgetting = false
                    await load()
                }
            }
        } message: {
            Text("This cannot be undone. You stay out of every later index on this Mac.")
        }
    }

    // untied is the page when no record is tied: the title, the kit's sentence, and the pick
    // button when a pick is allowed.
    private var untied: some View {
        VStack(alignment: .leading, spacing: 0) {
            title("My record")
            FailedSourceNote(sources: failed, open: openSources)
            if let me = model.me {
                Text(me.line)
                    .font(.system(size: 13))
                    .foregroundStyle(Palette.text.swiftUI)
                    .fixedSize(horizontal: false, vertical: true)
                    .measured()
                    .padding(.top, 4)
                if me.canPick && (me.conflict ?? []).isEmpty {
                    Button("Pick My Record…") { picking = true }
                        .buttonStyle(PlainFaceButton())
                        .padding(.top, 16)
                }
            }
        }
        .padding(.horizontal, 24)
        .padding(.top, 16)
        .frame(maxHeight: .infinity, alignment: .topLeading)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    // load reads the user's own record, the person it names, and their recent conversations.
    private func load() async {
        await model.loadMe()
        guard let me = model.me, me.isTied else {
            conversations = []
            return
        }
        await model.showMe()
        conversations = (try? await core?.recall(query: "", limit: 10).episodes) ?? []
    }

    // title is the serif page title.
    private func title(_ text: String) -> some View {
        Text(text)
            .font(.system(size: 26, weight: .bold, design: .serif))
            .tracking(-0.3)
            .lineHeight(.exact(points: 32))
            .foregroundStyle(Palette.text.swiftUI)
            .fixedSize(horizontal: false, vertical: true)
            .accessibilityAddTraits(.isHeader)
    }

    // second is a line of 13-point second text.
    private func second(_ text: String) -> some View {
        Text(text).font(.system(size: 13)).foregroundStyle(Palette.secondText.swiftUI)
    }

    // head is a column head with its rule.
    private func head(_ text: String) -> some View {
        Text(text)
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(Palette.secondText.swiftUI)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.top, 8)
            .padding(.bottom, 7)
            .overlay(alignment: .bottom) { Palette.controlEdge.swiftUI.frame(height: 1) }
            .accessibilityAddTraits(.isHeader)
    }

    // day writes a conversation's time as a date, such as "Nov 26, 2026".
    static func day(_ when: String) -> String {
        let parser = ISO8601DateFormatter()
        guard let date = parser.date(from: when) else { return when }
        return date.formatted(.dateTime.month(.abbreviated).day().year())
    }
}

// MyRecordState is what the My record page shows, from what has been read so far.
enum MyRecordState: Equatable {
    // tied is the user's record, read.
    case tied
    // untied is an index with no record tied to the user.
    case untied
    // empty is an index not built yet, which holds no record to tie.
    case empty
    // failed is a read that failed, with why.
    case failed(String)
    // loading is the record still being read.
    case loading

    // pick chooses the state from the tie me, the id of the person read, and the message a failed
    // read left. A tie with its person read is shown even beside a message, such as a failed read
    // of what rests on them, since the record itself is there. An index not built yet is empty, not
    // failed.
    static func pick(me: MyRecord?, shown: String?, message: String?) -> MyRecordState {
        if message == SearchModel.noIndex { return .empty }
        guard let me else { return message.map { .failed($0) } ?? .loading }
        guard me.isTied else { return .untied }
        if shown == me.person { return .tied }
        return message.map { .failed($0) } ?? .loading
    }
}

// PickSheet picks the user's record by hand: a filter, people as name over role, and a This Is
// Me button on the marked row that asks once more before it ties.
struct PickSheet: View {
    // people is everyone in the index, by name.
    let people: [ListedPerson]
    // model ties the pick.
    let model: SearchModel
    // done reloads the page after a tie.
    let done: () -> Void
    // dismiss closes the sheet.
    @Environment(\.dismiss) private var dismiss
    // filter is the text in the filter field.
    @State private var filter = ""
    // marked is the id of the row marked.
    @State private var marked: String?
    // confirming asks once more before the tie.
    @State private var confirming = false

    // body lays out the filter, the rows, and Cancel.
    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Pick your record").font(.system(size: 15, weight: .semibold))
            TextField("Name, title, or team", text: $filter).textFieldStyle(.roundedBorder)
            List(shown) { person in
                HStack {
                    VStack(alignment: .leading, spacing: 0) {
                        Text(person.name).font(.system(size: 13, weight: .semibold))
                        let role = [person.title, person.team].filter { !$0.isEmpty }.joined(separator: ", ")
                        if !role.isEmpty { Text(role).font(.system(size: 12)).foregroundStyle(.secondary) }
                    }
                    Spacer()
                    if marked == person.id {
                        Button("This Is Me") { confirming = true }.controlSize(.small)
                    }
                }
                .contentShape(Rectangle())
                .onTapGesture { marked = person.id }
                .accessibilityElement(children: .combine)
                .accessibilityAddTraits(marked == person.id ? [.isButton, .isSelected] : .isButton)
                .accessibilityAction { marked = person.id }
            }
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
            }
        }
        .padding(20)
        .frame(width: 480, height: 520)
        .confirmationDialog("Tie this record to you?", isPresented: $confirming) {
            Button("This Is Me") {
                guard let id = marked else { return }
                Task {
                    await model.claimMe(id)
                    done()
                    dismiss()
                }
            }
        } message: {
            Text("You can pick only once. Only Clear Index or Reset changes it.")
        }
    }

    // shown is the people whose name, title, or team has the filter's letters.
    private var shown: [ListedPerson] {
        let f = filter.trimmingCharacters(in: .whitespaces)
        guard !f.isEmpty else { return people }
        return people.filter { "\($0.name) \($0.title) \($0.team)".localizedCaseInsensitiveContains(f) }
    }
}

// PlainFaceButton is the plain button of section 5.3: 28 tall, radius 7, the button face, a
// 1-point control edge, and a text-color label.
struct PlainFaceButton: ButtonStyle {
    // makeBody draws the face, darkened by the text color at 8 percent while pressed.
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.system(size: 13))
            .foregroundStyle(Palette.text.swiftUI)
            .padding(.horizontal, 14)
            .frame(height: 28)
            .background(Palette.buttonFace.swiftUI, in: RoundedRectangle(cornerRadius: 7))
            .overlay {
                if configuration.isPressed {
                    RoundedRectangle(cornerRadius: 7).fill(Palette.text.swiftUI.opacity(0.08))
                }
            }
            .overlay(RoundedRectangle(cornerRadius: 7).strokeBorder(Palette.controlEdge.swiftUI, lineWidth: 1))
    }
}
