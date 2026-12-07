import SwiftUI
import WhoToAskKit

// WindowRequest carries what the owl asks the main window to show, so the window can take it
// whether it was already open or opens because of it.
@MainActor
final class WindowRequest: ObservableObject {
    // Target is a page the owl can open the window on.
    enum Target: Equatable {
        // search is the Search page asking the question.
        case search(String)
        // person is People on the person with the id.
        case person(String)
        // section is a section with no row picked, such as Home.
        case section(SidebarItem)
        // subject is Subjects on the subject with the name, by any folded name.
        case subject(String)
        // channel is Channels on the channel with the id or name.
        case channel(String)
        // page is Pages on the page with the id, or the missing page when this Mac holds none.
        case page(String)
    }

    // Ask is one request, told apart from an equal one before it so asking twice still lands.
    struct Ask: Equatable {
        // id tells this request from the one before it.
        let id = UUID()
        // target is the page asked for.
        let target: Target
    }

    // pending is the request the window has not taken yet.
    @Published var pending: Ask?

    // take returns the pending request and clears it.
    func take() -> Target? {
        defer { pending = nil }
        return pending?.target
    }
}

// PersonCard is the owl's short card for one person: who they are, their manager, what they are
// on record for, and the ways to reach them. What rests on a person shows only in the window.
struct PersonCard: View {
    // person is the person shown.
    let person: PersonDetail
    // model opens the person's message links.
    @ObservedObject var model: SearchModel
    // openInWindow opens the window on this person.
    let openInWindow: () -> Void

    // shown is how many subjects the card lists before it points to the window.
    static let shown = 8

    // body stacks the name, role, email, manager, subjects, and buttons.
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(person.name)
                .font(.system(size: 15, weight: .semibold))
                .foregroundStyle(Palette.text.swiftUI)
                .fixedSize(horizontal: false, vertical: true)
            roleLine
            if let email = person.email, !email.isEmpty {
                Text(email).font(.system(size: 12)).foregroundStyle(Palette.secondText.swiftUI)
                    .textSelection(.enabled)
            }
            if let manager = person.manager {
                labeled("Manager") { Text(manager.name) }.padding(.top, 12)
            }
            if let topics = person.topics, !topics.isEmpty {
                labeled("On record for") {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(topics.prefix(Self.shown).joined(separator: ", "))
                            .fixedSize(horizontal: false, vertical: true)
                        if topics.count > Self.shown {
                            Button("More in the window", action: openInWindow)
                                .buttonStyle(.plain)
                                .foregroundStyle(Palette.link.swiftUI)
                                .underline()
                                .pointerStyle(.link)
                        }
                    }
                }
                .padding(.top, 12)
            }
            HStack(spacing: 8) {
                ForEach(Array(messages.enumerated()), id: \.offset) { index, message in
                    if index == 0 {
                        Button("Message in \(message.app)") { model.openLink(message.link) }
                            .buttonStyle(MainFaceButton())
                    } else {
                        Button("Message in \(message.app)") { model.openLink(message.link) }
                            .buttonStyle(PlainFaceButton())
                    }
                }
                Button("Open in Window", action: openInWindow).buttonStyle(PlainFaceButton())
            }
            .padding(.top, 16)
            if let message = model.message {
                Text(message).font(.system(size: 12)).foregroundStyle(Palette.secondText.swiftUI)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.top, 8)
            }
        }
        .padding(.vertical, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    // messages are the person's message links, one per app, Slack first. A closed account has none.
    var messages: [(app: String, link: String)] {
        var seen = Set<String>()
        let links = SearchModel.contactLinks(person.links ?? [], deactivated: person.isDeactivated)
        return MessageLink.messages(links).compactMap { link in
            guard let app = MessageLink.app(for: link), seen.insert(app).inserted else { return nil }
            return (app, link)
        }
    }

    // roleLine is the title and team in second text, led by "Account closed." for a closed account.
    private var roleLine: some View {
        let role = [person.title, person.team].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", ")
        return HStack(spacing: 4) {
            if person.isDeactivated {
                Text("Account closed.").fontWeight(.semibold).foregroundStyle(Palette.text.swiftUI)
            }
            if !role.isEmpty {
                Text(role).foregroundStyle(Palette.secondText.swiftUI)
            }
        }
        .font(.system(size: 12))
    }

    // labeled sets an 11 semibold label over its value in 13 text.
    private func labeled(_ label: String, @ViewBuilder value: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label).font(.system(size: 11, weight: .semibold)).foregroundStyle(Palette.secondText.swiftUI)
            value().font(.system(size: 13)).foregroundStyle(Palette.text.swiftUI)
        }
    }
}

// MainFaceButton is the face of a page's one main button.
struct MainFaceButton: ButtonStyle {
    // makeBody draws the main fill, darkened by the label color at 12 percent while pressed.
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.system(size: 13, weight: .semibold))
            .foregroundStyle(Palette.mainLabel.swiftUI)
            .padding(.horizontal, 14)
            .frame(height: 28)
            .background(Palette.mainFill.swiftUI, in: RoundedRectangle(cornerRadius: 7))
            .overlay {
                if configuration.isPressed {
                    RoundedRectangle(cornerRadius: 7).fill(Palette.mainLabel.swiftUI.opacity(0.12))
                }
            }
    }
}

// KeyHint is one key the owl acts on: its keycap and what it does.
struct KeyHint: Identifiable {
    // key is the keycap's glyph.
    let key: String
    // word says what the key does.
    let word: String
    // help is the tooltip, for a word too short to say it all.
    var help: String?

    // id is the word, which no two hints share.
    var id: String { word }

    // spoken is a keycap's glyphs as VoiceOver reads them, as in "Command Return".
    static func spoken(_ key: String) -> String {
        let names: [Character: String] = ["⌘": "Command", "↩": "Return", "⇥": "Tab", "⇧": "Shift", "⌥": "Option"]
        if key == "esc" { return "Escape" }
        return key.map { names[$0] ?? String($0).uppercased() }.joined(separator: " ")
    }
}

// KeyHints is the owl's foot: a row of keycaps, each with the word for what it does.
struct KeyHints: View {
    // hints are the keys shown, leading to trailing.
    let hints: [KeyHint]

    // body lays the hints 12 apart, 16 from each side, under a row rule.
    var body: some View {
        HStack(spacing: 12) {
            ForEach(hints) { hint in
                HStack(spacing: 4) {
                    Text(hint.key)
                        .font(.system(size: 11))
                        .foregroundStyle(Palette.text.swiftUI)
                        .padding(.horizontal, 4)
                        .frame(minWidth: 18, minHeight: 16)
                        .background(Palette.buttonFace.swiftUI, in: RoundedRectangle(cornerRadius: 4))
                        .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(Palette.controlEdge.swiftUI, lineWidth: 1))
                    Text(hint.word).font(.system(size: 11)).foregroundStyle(Palette.secondText.swiftUI)
                }
                .help(hint.help ?? "")
                .accessibilityElement(children: .ignore)
                .accessibilityLabel("\(KeyHint.spoken(hint.key)), \(hint.word.lowercased())")
            }
        }
        .padding(.horizontal, 16)
        .frame(maxWidth: .infinity, minHeight: 33, alignment: .leading)
        .overlay(alignment: .top) { Palette.rowRule.swiftUI.frame(height: 1).offset(y: -1) }
        .padding(.top, 1)
    }

    // owl picks the hints for what the owl shows. Return messages a person with a message link and
    // shows anyone else, opens a marked channel or pin, or asks a marked saved question, and the
    // hint says which. Tab and Shift Tab show while they would move the mark.
    @MainActor
    static func owl(_ model: SearchModel) -> [KeyHint] {
        let window = KeyHint(key: "⌘O", word: "Window", help: "Open the window on what this shows")
        if model.resting {
            switch model.restRow {
            case .pin: return [KeyHint(key: "↩", word: "Open", help: "Open the marked pin in the window"), window]
            case .ask: return [KeyHint(key: "↩", word: "Ask", help: "Ask the marked question here"), window]
            case nil: return [window]
            }
        }
        if model.detail == nil, let channel = model.markedChannel {
            var hints: [KeyHint] = []
            if let url = channel.url, SearchModel.openable(url) != nil {
                hints.append(KeyHint(key: "↩", word: "Open",
                                     help: "Open the marked channel in \(ChatApp.name(for: url))"))
            }
            if !model.people.isEmpty {
                hints.append(KeyHint(key: "⇧⇥", word: "People", help: "Mark the first person again"))
            }
            return hints + [window]
        }
        let channels = model.channels.isEmpty
            ? [] : [KeyHint(key: "⇥", word: "Channels", help: "Mark the first channel to ask in")]
        if let detail = model.detail {
            let links = SearchModel.contactLinks(detail.links ?? [], deactivated: detail.isDeactivated)
            let app = MessageLink.preferred(links).flatMap(MessageLink.app(for:))
            var hints = app.map { [KeyHint(key: "↩", word: "Message", help: "Open a \($0) message to this person")] } ?? []
            hints += [window, KeyHint(key: "esc", word: "Back", help: "Go back to the answer")]
            return hints
        }
        guard let marked = model.marked else { return [window] }
        if marked.isReachable {
            return [
                KeyHint(key: "↩", word: "Message", help: "Open a message to the marked person"),
                KeyHint(key: "⌘↩", word: "Person", help: "Show the marked person here"),
            ] + channels + [window]
        }
        return [KeyHint(key: "↩", word: "Person", help: "Show the marked person here")] + channels + [window]
    }
}

// ChangesLine says the index changed since the owl was last opened, with a link to Home, where
// the changes are. It never names a person.
struct ChangesLine: View {
    // openHome opens the window on Home.
    let openHome: () -> Void

    // sentence is the line's words.
    static let sentence = "The index changed since you last looked."
    // link is the words of the link to Home.
    static let link = "See Home"

    // body draws the sentence and the link under a row rule.
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Palette.rowRule.swiftUI.frame(height: 1)
            HStack(spacing: 4) {
                Text(Self.sentence).foregroundStyle(Palette.secondText.swiftUI)
                Button(Self.link, action: openHome)
                    .buttonStyle(.plain)
                    .foregroundStyle(Palette.link.swiftUI)
                    .underline()
                    .pointerStyle(.link)
            }
            .font(.system(size: 12))
            .frame(maxWidth: .infinity, minHeight: 27, alignment: .leading)
            .padding(.horizontal, 16)
        }
    }
}

// OwlMenu is the owl's menu button: open the window, Settings, or quit.
struct OwlMenu: View {
    // openWindow opens the window on what the owl shows.
    let openWindow: () -> Void
    // openSettings opens the settings scene.
    @Environment(\.openSettings) private var openSettings

    // body is the ellipsis button and its three items.
    var body: some View {
        Menu {
            Button("Open Window", action: openWindow).keyboardShortcut("o")
            Button("Settings…") { SettingsWindow.open(openSettings) }.keyboardShortcut(",")
            Divider()
            Button("Quit WhoToAsk") { NSApp.terminate(nil) }.keyboardShortcut("q")
        } label: {
            Image(systemName: "ellipsis.circle").font(.system(size: 15))
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .fixedSize()
        .frame(width: 28, height: 28)
        .help("Open the window, Settings, or quit")
        .accessibilityLabel("More")
    }
}

// OwlFailedLine is the panel's line for sources that failed their last run, by section 10.7: the
// symbol and the sources with "failed" in crimson, then that answers may be out of date. It sits
// over the foot under a row rule, one element to VoiceOver.
struct OwlFailedLine: View {
    // line names the failed sources.
    let line: FailedSourceLine

    // rest is the words after the crimson lead.
    var rest: String {
        let run = line.rest.hasPrefix("its ") ? "its last run." : "their last run."
        return " \(run) Answers may be out of date."
    }

    // body draws the symbol and the sentence, wrapping, 16 from each side.
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Palette.rowRule.swiftUI.frame(height: 1)
            HStack(alignment: .firstTextBaseline, spacing: 4) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.system(size: 11))
                    .foregroundStyle(Palette.failure.swiftUI)
                Text("\(Text(line.lead).fontWeight(.semibold).foregroundStyle(Palette.failure.swiftUI))\(Text(rest).foregroundStyle(Palette.text.swiftUI))")
                    .font(.system(size: 12))
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(.vertical, 6)
            .padding(.horizontal, 16)
            .frame(maxWidth: .infinity, minHeight: 27, alignment: .leading)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(line.lead + rest)
    }
}
