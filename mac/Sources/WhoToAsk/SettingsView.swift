import AppKit
import WhoToAskKit
import SwiftUI

// SettingsWindow brings the settings window to the front. The app lives in the menu bar with no
// Dock icon, and macOS leaves a window it opens behind the app in front unless the app activates
// from the person's click and orders the window front itself.
@MainActor
enum SettingsWindow {
    // window is the settings window, recorded when the settings view lands in it.
    static weak var window: NSWindow?

    // open activates the app, opens the settings scene, and raises its window when it is
    // already open, since opening an open scene does not raise it.
    static func open(_ openSettings: OpenSettingsAction) {
        NSApp.activate()
        openSettings()
        raise()
    }

    // raise activates the app and makes the settings window key and front.
    static func raise() {
        guard let window else { return }
        NSApp.activate()
        window.makeKeyAndOrderFront(nil)
    }
}

// WindowReader records the window its view lands in as the settings window and raises it, so a
// settings window opened for the first time comes to the front.
struct WindowReader: NSViewRepresentable {
    // makeNSView returns the view that watches for its window.
    func makeNSView(context: Context) -> NSView { Reader() }

    // updateNSView has nothing to update.
    func updateNSView(_ nsView: NSView, context: Context) {}

    // Reader is an empty view that reports the window it moves into.
    final class Reader: NSView {
        // viewDidMoveToWindow records and raises the window once the view is in one.
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            guard let window else { return }
            SettingsWindow.window = window
            SettingsWindow.raise()
        }
    }
}

// SettingsView is the settings window: one tab each for general choices, the app's themes, the
// sources WhoToAsk reads, the index, and privacy, above a strip showing the action running and
// its outcome.
struct SettingsView: View {
    // model holds the settings and runs the actions.
    @ObservedObject var model: SettingsModel
    // themes holds the theme in use and the custom themes the Appearance tab shows.
    let themes: ThemeStore
    // shortcut is the key combination that opens the owl from any app, nil where the app has none.
    let shortcut: ShortcutModel?
    // tab is the tab showing.
    @State private var tab: SettingsTab
    // clearSentence says what Clear Index deletes and what it keeps, in its dialog and on the
    // Privacy tab.
    static let clearSentence = "This deletes everything WhoToAsk has indexed on this Mac, with your pins, "
        + "saved asks, pages, and history. Your tokens and picked folders stay, so Index Now can build it again. "
        + "People removed from the index stay out."
    // resetSentence says what Reset WhoToAsk deletes in its dialog, naming how many custom themes
    // go with it when there are any.
    static func resetSentence(customThemes: Int) -> String {
        let sentence = "This deletes the index, every token and site address, and every picked folder and file "
            + "from this Mac. WhoToAsk goes back to the way it was when first installed. "
            + "The list of people kept out goes too."
        switch customThemes {
        case ...0: return sentence
        case 1: return sentence + " Your 1 custom theme is deleted too."
        default: return sentence + " Your \(customThemes) custom themes are deleted too."
        }
    }
    // confirmingClear shows the Clear Index confirmation.
    @State private var confirmingClear = false
    // confirmingReset shows the Reset WhoToAsk confirmation.
    @State private var confirmingReset = false
    // unsaved holds what is typed and not yet saved in the fields that are not secure, such as a
    // site address, by secret name, so switching cards keeps it.
    @State private var unsaved: [String: String] = [:]
    // teamsSignIn shows Microsoft's sign-in page for the Microsoft Teams card.
    @State private var teamsSignIn = TeamsSignIn()
    // teamsTyped holds exactly what is typed in the Teams card's two ID fields, by secret name,
    // while the model stores each one trimmed as it is typed.
    @State private var teamsTyped: [String: String] = [:]
    // copied names the copy button pressed in the last two seconds, which reads Copied.
    @State private var copied: String?

    // init shows model and themes on tab, General unless another is given.
    init(model: SettingsModel, themes: ThemeStore, shortcut: ShortcutModel? = nil, tab: SettingsTab = .general) {
        _model = ObservedObject(wrappedValue: model)
        self.themes = themes
        self.shortcut = shortcut
        _tab = State(initialValue: tab)
    }

    // resetMessage is the Reset WhoToAsk dialog's message as the window builds it, with the count
    // of custom themes Reset would delete.
    var resetMessage: String {
        Self.resetSentence(customThemes: model.customThemeCount)
    }

    // body lays the tabs out above the activity strip every tab shares.
    var body: some View {
        VStack(spacing: 0) {
            TabView(selection: $tab) {
                ForEach(SettingsTab.allCases) { item in
                    content(item).tabItem { Label(item.title, systemImage: item.symbol) }.tag(item)
                }
            }
            .padding([.top, .horizontal])
            activity
        }
        .frame(width: 640, height: 600)
        .background(WindowReader())
        .task { await model.loadStatus() }
        .confirmationDialog("Clear the index?", isPresented: $confirmingClear) {
            Button("Clear Index", role: .destructive) { Task { await model.clearIndex() } }
        } message: {
            Text(Self.clearSentence)
        }
        .confirmationDialog("Reset WhoToAsk?", isPresented: $confirmingReset) {
            Button("Reset", role: .destructive) { Task { await model.reset() } }
        } message: {
            Text(resetMessage)
        }
    }

    // content is the body of tab.
    @ViewBuilder
    private func content(_ tab: SettingsTab) -> some View {
        switch tab {
        case .general: general
        case .appearance: AppearanceTab(store: themes)
        case .sources: sources
        case .index: index
        case .privacy: privacy
        }
    }

    // general holds the shortcut, opening at login, the version, and About.
    private var general: some View {
        Form {
            if let shortcut {
                ShortcutSection(model: shortcut)
            }
            if model.login != nil || model.loginNote != nil {
                Section {
                    if let login = model.login {
                        Toggle("Open at login", isOn: Binding(
                            get: { login != .off },
                            set: { model.setOpensAtLogin($0) }
                        ))
                    }
                    if let note = model.loginNote {
                        HStack {
                            Text(note).font(.caption).foregroundStyle(.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                            Spacer()
                            Button("Open System Settings") { SystemLoginItem.openSettings() }.controlSize(.small)
                        }
                    }
                }
            }
            Section {
                HStack {
                    Text(version).foregroundStyle(.secondary)
                    Spacer()
                    Button("About WhoToAsk") { showAbout() }
                }
            }
        }
        .formStyle(.grouped)
    }

    // sources shows the list of sources down the left, each with whether it is set up, and beside
    // it the picked source's card, its rows over a footer saying what the source reads. The list
    // and the card share their top edge, and the card's edges stay put for every source and state.
    private var sources: some View {
        let card = SourceCard.pick(model.source)
        return HStack(alignment: .top, spacing: 0) {
            SourceList(picked: $model.source, states: SourceCard.all.map(model.state(of:)))
                .frame(width: SourcesGrid.list)
                .padding([.leading, .top], SourcesGrid.inset)
            Form {
                Section {
                    Group { fields(card) }.frame(minHeight: SourcesGrid.row)
                } footer: {
                    VStack(alignment: .leading, spacing: 6) {
                        Text(card.reads)
                        if let note = footer(card) {
                            Text(note)
                        }
                    }
                    .font(.callout).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                }
                .id(card.id)
            }
            .formStyle(.grouped)
        }
    }

    // footer is the second line under card's rows, nil when it needs none. The Teams card says
    // its IDs are no secret until a sign-in is stored, and then how the sign-in lasts. The places
    // card says why its Pick buttons are off under the sample company.
    private func footer(_ card: SourceCard) -> String? {
        if !card.slots.isEmpty { return model.sampleBlocksPicks }
        guard card.source == "teams" else { return nil }
        return model.teamsSignedIn
            ? "WhoToAsk renews the sign-in each time it reads Teams. After 90 days without a read, sign in again."
            : "Neither ID is a secret."
    }

    // kept is where a field that is not secure keeps what is typed in it, nil for a secure field,
    // which keeps a typed token only while it shows. With nothing typed the field shows the stored
    // site address, and an emptied field stays empty until it is saved.
    private func kept(_ name: String, secure: Bool) -> Binding<String>? {
        guard !secure else { return nil }
        let stored = { model.addresses[name] ?? "" }
        return Binding(get: { unsaved[name] ?? stored() }, set: { unsaved[name] = $0 == stored() ? nil : $0 })
    }

    // fields are the rows of card: its places, its secrets, what its source reads, then how to get
    // its token. The Teams card draws its own rows.
    @ViewBuilder
    private func fields(_ card: SourceCard) -> some View {
        ForEach(card.slots, id: \.self) { slot in
            PlaceRow(label: placeLabel(slot), slot: slot, model: model)
        }
        if card.source == "teams" {
            teamsRows
        } else {
            ForEach(card.fields(in: model.scopes), id: \.self) { name in
                let (label, secure) = secretLabel(name)
                SecretRow(label: label, name: name, model: model, secure: secure,
                          server: model.scopes.server(card.source),
                          note: name == SecretName.slackToken && model.needsSlackInvite
                              ? SettingsModel.slackInvite : nil,
                          kept: kept(name, secure: secure))
            }
        }
        switch card.source {
        case "github":
            TextField("Repositories", text: $model.scopes.githubRepos, prompt: prompt("owner/name, owner/name"))
                .help("The repositories to read, as owner/name, separated by commas")
            TextField("Organization", text: $model.scopes.githubOrg, prompt: prompt("Every repository in it"))
                .help("A GitHub organization whose every repository is read")
        case "jira":
            TextField("Projects", text: $model.scopes.jiraProjects, prompt: prompt("KEY, KEY"))
                .help("The Jira project keys to read, separated by commas")
            Toggle("Server or Data Center", isOn: $model.scopes.jiraServer)
                .help("Turn on for a Jira site your company runs itself rather than Jira Cloud")
        case "confluence":
            TextField("Spaces", text: $model.scopes.confluenceSpaces, prompt: prompt("KEY, KEY"))
                .help("The Confluence space keys to read, separated by commas")
            Toggle("Server or Data Center", isOn: $model.scopes.confluenceServer)
                .help("Turn on for a Confluence site your company runs itself rather than Confluence Cloud")
        default:
            EmptyView()
        }
        if let token = card.token, let help = TokenHelp.of(card.source, server: model.scopes.server(card.source)) {
            TokenHelpBlock(help: help, stored: model.has(token), sameToken: model.sameTokenWorks(on: card),
                           copied: copied == "scopes") { copy($0, as: "scopes") }
        }
    }

    // teamsRows are the Microsoft Teams card's rows, each one line but for a field's shape hint
    // and the note. Until a sign-in is stored they read in the order a person acts: ask the admin,
    // the two IDs, which save as typed and hold still while a sign-in runs, and Sign In. Once
    // signed in the IDs are read-only text and the account row holds Sign Out, with Sign In Again
    // beside it after Microsoft refused the stored sign-in. A note on the last sign-in that did not
    // go through follows. No button is the default, so Return never opens Microsoft's page.
    @ViewBuilder
    private var teamsRows: some View {
        let signedIn = model.teamsSignedIn
        let refused = model.teamsSignInRefused
        if !signedIn {
            LabeledContent("Ask your admin for the two IDs") {
                CopyButton(title: "Copy Request", copied: copied == "request") {
                    copy(TeamsSetup.request(redirect: Core.teamsRedirect.absoluteString), as: "request")
                }
                .help("Copy a note for your Microsoft admin that says what to register and which two IDs to send back")
            }
        }
        ForEach(SettingsModel.teamsIDNames, id: \.self) { name in
            let label = secretLabel(name).0
            let entra = name == SecretName.teamsTenant ? TeamsSetup.tenantLabel : TeamsSetup.clientLabel
            if signedIn {
                LabeledContent(label) {
                    Text(model.teamsIDs[name] ?? "")
                        .foregroundStyle(.secondary)
                        .lineLimit(1).truncationMode(.middle)
                        .textSelection(.enabled)
                }
                .help("The \(entra) of your organization's WhoToAsk registration in Microsoft Entra. Sign out to change it.")
            } else {
                VStack(alignment: .leading, spacing: 4) {
                    TextField(label, text: teamsField(name), prompt: prompt(entra))
                    if let hint = TeamsSetup.hint(name, teamsText(name)) {
                        Text(hint).font(.callout).foregroundStyle(.secondary)
                    }
                }
                .disabled(model.signingInToTeams)
                .help("The \(entra) of your organization's WhoToAsk registration in Microsoft Entra")
            }
        }
        LabeledContent("Microsoft account") {
            HStack {
                if signedIn {
                    if refused {
                        Button("Sign In Again…") { signInToTeams() }
                            .disabled(model.busy != nil)
                            .help("Sign in again with the same two IDs, since Microsoft refused the stored sign-in")
                    }
                    Button("Sign Out") { Task { await model.signOutOfTeams() } }
                        .disabled(model.busy != nil)
                        .help("Delete the Microsoft Teams sign-in from this Mac. The two IDs and what is already indexed stay.")
                } else {
                    let ready = model.canSignInToTeams(typed: teamsTyped)
                    Button("Sign In…") { signInToTeams() }
                        .disabled(!ready || model.busy != nil)
                        .help(ready ? "Sign in with your work account on Microsoft's sign-in page" : "Add both IDs first")
                }
            }
        }
        if !signedIn || refused, let trouble = model.teamsTrouble {
            teamsNote(trouble)
        }
    }

    // teamsNote says why the last Teams sign-in did not go through and what to do. Its title starts
    // on the rows' text edge with a glyph in the theme's needs color after it, and the color is in
    // the glyph only. A
    // closed sign-in gets no glyph, since closing it may have been the person's own choice. Copy
    // Details sits on the title line when the admin can help, and the detail runs the card's width
    // under it.
    private func teamsNote(_ trouble: TeamsTrouble) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text(trouble.title)
                if trouble.warns {
                    Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Palette.needs.swiftUI)
                }
                if trouble.forAdmin {
                    Spacer(minLength: 16)
                    CopyButton(title: "Copy Details", copied: copied == "details") {
                        copy(TeamsSetup.details(
                            trouble, tenant: teamsText(SecretName.teamsTenant),
                            clientID: teamsText(SecretName.teamsClientID),
                            redirect: Core.teamsRedirect.absoluteString
                        ), as: "details")
                    }
                    .help("Copy what happened, both IDs, and the likely fix, to send to your admin")
                }
            }
            Text(trouble.detail)
                .font(.callout).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
                .textSelection(.enabled)
        }
    }

    // teamsText is what the Teams field for name shows: what is typed, else what is stored.
    private func teamsText(_ name: String) -> String {
        teamsTyped[name] ?? model.teamsIDs[name] ?? ""
    }

    // teamsField is the Teams ID field for name. It shows what is typed and stores it as typed.
    private func teamsField(_ name: String) -> Binding<String> {
        Binding(get: { teamsText(name) }, set: { value in
            teamsTyped[name] = value
            model.setTeamsID(name, value)
        })
    }

    // signInToTeams signs in with the two IDs the Teams card shows and, once this sign-in is
    // stored, lets the fields fall back to what is stored. Cancel in the outcome strip closes the
    // sign-in page.
    private func signInToTeams() {
        guard model.canSignInToTeams(typed: teamsTyped), model.busy == nil else { return }
        let tenant = teamsText(SecretName.teamsTenant)
        let clientID = teamsText(SecretName.teamsClientID)
        let page = teamsSignIn
        Task {
            if await model.signInToTeams(tenant: tenant, clientID: clientID, authenticate: page.authenticate,
                                         stop: page.cancel) {
                teamsTyped = [:]
            }
        }
    }

    // prompt is a field's prompt, drawn fainter than a value so an empty field never reads as filled.
    private func prompt(_ text: String) -> Text {
        Text(text).foregroundStyle(.tertiary)
    }

    // copy puts text on the pasteboard and has the button named what read Copied for two seconds.
    private func copy(_ text: String, as what: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
        copied = what
        Task {
            try? await Task.sleep(for: .seconds(2))
            if copied == what { copied = nil }
        }
    }

    // placeLabel names slot.
    private func placeLabel(_ slot: BookmarkSlot) -> String {
        switch slot {
        case .git: "Git repository"
        case .csv: "Org chart CSV"
        case .codeowners: "CODEOWNERS"
        }
    }

    // secretLabel names the field for secret name and reports whether what is typed stays hidden.
    private func secretLabel(_ name: String) -> (String, Bool) {
        switch name {
        case SecretName.jiraURL, SecretName.confluenceURL: ("Site URL", false)
        case SecretName.jiraEmail, SecretName.confluenceEmail: ("Email", false)
        case SecretName.teamsTenant: ("Tenant ID", false)
        case SecretName.teamsClientID: ("Client ID", false)
        default: ("Token", true)
        }
    }

    // index shows what the index holds, how fresh each source is, and the actions that build it.
    private var index: some View {
        Form {
            Section {
                Text(model.summary).fixedSize(horizontal: false, vertical: true)
                ForEach(model.sourceAges) { row in
                    VStack(alignment: .leading, spacing: 4) {
                        HStack(alignment: .firstTextBaseline) {
                            Text(row.label)
                            Spacer()
                            Text(row.detail)
                                .foregroundStyle(.secondary)
                                .multilineTextAlignment(.trailing)
                                .lineLimit(3)
                                .textSelection(.enabled)
                        }
                        if let note = row.note {
                            Text(note)
                                .foregroundStyle(.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    .font(.caption)
                }
            }
            Section {
                HStack {
                    Group {
                        Button("Index Now") { Task { await model.indexAll() } }
                        Button("Refresh Now") { Task { await model.refresh() } }
                    }
                    .disabled(model.status?.sample == true)
                    Spacer()
                    if model.canLoadSample {
                        Button("Load Sample Company") { Task { await model.loadSample() } }
                    }
                }
                .disabled(model.busy != nil)
                Text(model.refreshNote)
                    .font(.caption).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .formStyle(.grouped)
    }

    // fact is a sentence beside its symbol, the symbols in one width so every sentence starts on
    // the same edge.
    private func fact(_ text: String, symbol: String) -> some View {
        Label {
            Text(text)
        } icon: {
            Image(systemName: symbol).frame(width: 22)
        }
        .fixedSize(horizontal: false, vertical: true)
    }

    // privacy says how the index is kept and holds the actions that remove what WhoToAsk keeps.
    private var privacy: some View {
        Form {
            Section {
                fact(model.privacy, symbol: model.status?.sealed == true ? "lock.fill" : "lock.open")
                fact(SettingsModel.conversations, symbol: "bubble.left.and.bubble.right")
            }
            Section {
                HStack {
                    Text(Self.clearSentence)
                        .fixedSize(horizontal: false, vertical: true)
                    Spacer()
                    Button("Clear Index…", role: .destructive) { confirmingClear = true }
                }
                HStack {
                    Text("Reset WhoToAsk deletes the index, every token and site address, "
                        + "and every picked folder and file. Nothing is kept.")
                        .fixedSize(horizontal: false, vertical: true)
                    Spacer()
                    Button("Reset WhoToAsk…", role: .destructive) { confirmingReset = true }
                }
            }
            .disabled(model.busy != nil)
        }
        .formStyle(.grouped)
    }

    // activity shows the action running with its progress and Cancel, then the last outcome.
    @ViewBuilder
    private var activity: some View {
        if model.busy != nil || !model.lines.isEmpty {
            Divider()
            VStack(alignment: .leading, spacing: 4) {
                if let busy = model.busy {
                    HStack {
                        ProgressView().controlSize(.small)
                        Text("\(busy)…")
                        Spacer()
                        if model.canCancel {
                            Button("Cancel") { model.cancel() }.controlSize(.small)
                        }
                    }
                    if let progress = model.progress {
                        Text(progress).foregroundStyle(.secondary)
                            .lineLimit(1).truncationMode(.middle)
                    }
                }
                ForEach(model.lines, id: \.self) { line in
                    Text(line).textSelection(.enabled)
                }
            }
            .font(.callout)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, SourcesGrid.edge)
            .padding(.vertical)
        }
    }

    // version is the version the build stamped into the bundle.
    private var version: String {
        let info = Bundle.main.infoDictionary
        let short = info?["CFBundleShortVersionString"] as? String ?? "unknown"
        let build = info?["CFBundleVersion"] as? String ?? "unknown"
        return "Version \(short) (\(build))"
    }

    // showAbout opens the standard panel, which reads the version and copyright from the bundle.
    // The app has no menu bar of its own to hold it.
    private func showAbout() {
        let credits = NSAttributedString(string: "whotoask.app", attributes: [
            .link: URL(string: "https://whotoask.app") as Any,
            .font: NSFont.systemFont(ofSize: NSFont.smallSystemFontSize),
        ])
        NSApp.activate(ignoringOtherApps: true)
        NSApp.orderFrontStandardAboutPanel(options: [.applicationName: "WhoToAsk", .credits: credits])
    }

}

// PlaceRow shows one picked folder or file with buttons to pick or forget it.
struct PlaceRow: View {
    // label names the place.
    let label: String
    // slot is where the place is kept.
    let slot: BookmarkSlot
    // model keeps and indexes the place.
    @ObservedObject var model: SettingsModel

    // body shows the label, the picked name, and the buttons.
    var body: some View {
        HStack {
            Text(label)
            Spacer()
            Text(model.placeNames[slot] ?? "None").foregroundStyle(.secondary)
            Button("Pick…") { pick() }.disabled(model.busy != nil || model.status?.sample == true)
                .help("Pick the \(label) WhoToAsk reads and index it now")
            if model.placeNames[slot] != nil {
                Button("Forget") { Task { await model.forgetPlace(slot) } }
                    .help("Stop reading this \(label). What is already indexed stays.")
            }
        }
    }

    // pick shows an open panel and indexes what the user chose.
    private func pick() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = slot == .git
        panel.canChooseFiles = slot != .git
        panel.allowsMultipleSelection = false
        panel.message = slot == .git ? BookmarkSlot.gitMessage : "Pick the \(label) file."
        NSApp.activate(ignoringOtherApps: true)
        guard panel.runModal() == .OK, let url = panel.url else { return }
        Task { await model.pick(url, as: slot) }
    }
}

// SecretRow is one token or site field. A stored token or email never shows and the field only
// replaces it, while a stored site address shows as it was saved.
struct SecretRow: View {
    // label names the field.
    let label: String
    // name is the secret's name in the store.
    let name: String
    // model stores the value.
    @ObservedObject var model: SettingsModel
    // secure hides what is typed.
    var secure = true
    // server is whether the card is set to a site the company runs itself.
    var server = false
    // note is a line under the field, nil when it needs none.
    var note: String?
    // kept holds what the field shows when it must keep it past a switch to another card, nil when
    // the row keeps it itself.
    var kept: Binding<String>?
    // typed is what is typed and not yet saved when kept is nil.
    @State private var typed = ""

    // text is what the field shows, in kept when given and in typed otherwise.
    private var text: Binding<String> { kept ?? $typed }

    // stored is what the field shows with nothing typed: a saved site address, else nothing.
    private var stored: String { model.addresses[name] ?? "" }

    // slip is the clear mistake in what the field shows, nil when there is none.
    private var slip: TokenField.Slip? { TokenField.slip(name, text.wrappedValue, server: server) }

    // canSave is whether the field holds a change that can be saved.
    private var canSave: Bool { text.wrappedValue != stored && slip?.blocks != true }

    // body shows the field with Save and Forget, over a line on a slip or what to do next.
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Group {
                    let prompt = model.has(name) && stored.isEmpty
                        ? Text("Saved").foregroundStyle(.secondary)
                        : Text(TokenField.placeholder(name, server: server)).foregroundStyle(.tertiary)
                    if secure {
                        SecureField(label, text: text, prompt: prompt)
                    } else {
                        TextField(label, text: text, prompt: prompt)
                    }
                }
                .onSubmit(save)
                Button("Save", action: save).disabled(!canSave)
                    .help("Keep the \(label) in the Keychain on this Mac")
                if model.has(name) {
                    Button("Forget") { Task { await model.forgetSecret(name) } }
                        .help("Delete the \(label) from this Mac. What is already indexed stays.")
                }
            }
            if let line = slip?.line ?? note {
                Text(line).font(.callout).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    // save stores the typed value and puts the field back to showing what is stored. An emptied
    // field, or one of only spaces, forgets the secret the way the Forget button does, so its source
    // stops refreshing too.
    private func save() {
        guard canSave else { return }
        let value = text.wrappedValue
        if value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            if model.has(name) {
                Task { await model.forgetSecret(name) }
            }
        } else {
            model.saveSecret(name, value)
        }
        text.wrappedValue = stored
    }
}

// TokenHelpBlock says how to make the token a card asks for. It is plain while no token is stored
// and folds to one line once one is.
struct TokenHelpBlock: View {
    // help is what to say.
    let help: TokenHelp
    // stored is whether the card's token is stored.
    let stored: Bool
    // sameToken is whether the token on the other Atlassian card works here too.
    let sameToken: Bool
    // copied is true for the moment after the scopes are copied.
    let copied: Bool
    // copy copies the scopes it is given, one per line.
    let copy: (String) -> Void
    // open is whether the folded block shows its words.
    @State var open = false
    // openURL opens the token page in the person's browser.
    @Environment(\.openURL) private var openURL

    // body shows the words, under a line that opens them once a token is stored.
    var body: some View {
        if stored {
            VStack(alignment: .leading, spacing: 8) {
                fold
                if open { words }
            }
        } else {
            words
        }
    }

    // fold is the line that shows and hides the words. It is a button over the whole line rather
    // than a DisclosureGroup, whose line in a grouped form offers VoiceOver nothing to press.
    private var fold: some View {
        Button { open.toggle() } label: {
            HStack(spacing: 6) {
                Image(systemName: "chevron.right").font(.caption.weight(.semibold))
                    .foregroundStyle(.secondary).rotationEffect(.degrees(open ? 90 : 0))
                    .accessibilityHidden(true)
                Text("How to get a token")
                Spacer(minLength: 0)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("How to get a token")
        .accessibilityValue(open ? "Expanded" : "Collapsed")
        .help(open ? "Hide the steps" : "Show the steps for making a new token")
    }

    // words are the lead, the numbered steps, the note, the link, and where the token is kept.
    private var words: some View {
        VStack(alignment: .leading, spacing: 8) {
            line(help.lead)
            if sameToken { line(TokenHelp.sameToken) }
            VStack(alignment: .leading, spacing: 6) {
                ForEach(Array(help.steps.enumerated()), id: \.offset) { i, step in
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text("\(i + 1).").monospacedDigit().foregroundStyle(.secondary)
                            .accessibilityHidden(true)
                        line(step.text).accessibilityLabel("Step \(i + 1). \(step.text)")
                            .frame(maxWidth: .infinity, alignment: .leading)
                        if let scopes = step.scopes {
                            CopyButton(title: "Copy Scopes", copied: copied) {
                                copy(scopes.joined(separator: "\n"))
                            }
                            .controlSize(.small)
                            .help("Copy the \(scopes.count) scope names, one per line")
                        }
                    }
                }
            }
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Steps")
            if let note = help.note { line(note).foregroundStyle(.secondary) }
            if let label = help.linkLabel, let page = help.page {
                Button(label) { openURL(page) }
                    .help("Opens \(page.absoluteString) in your browser")
            }
            line(TokenHelp.kept).foregroundStyle(.secondary)
        }
        .font(.callout)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.vertical, 2)
    }

    // line is text that wraps rather than cutting off.
    private func line(_ text: String) -> some View {
        Text(text).fixedSize(horizontal: false, vertical: true)
    }
}

// SourcesGrid holds the measures the Sources tab lines up on.
enum SourcesGrid {
    // list is the width of the source list.
    static let list: CGFloat = 176
    // inset is the space a grouped form keeps around its cards, which the source list keeps too,
    // so its left and top edges sit where a card's would.
    static let inset: CGFloat = 20
    // edge is how far in from the window the cards of every tab start, where the outcome strip
    // starts too.
    static let edge: CGFloat = 36
    // row is the least height of what a card's row holds, the height of a button, so a row of
    // text, a field, or a switch is as tall as one with a button.
    static let row: CGFloat = 24
    // cardFill is the fill a grouped form draws its card with, which the source list's box is
    // drawn with too. No system color gives it, so it is the form's own gray in each appearance,
    // and a test checks it against the form's card in both.
    static let cardFill = Color(nsColor: NSColor(name: nil) { appearance in
        let dark = appearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua
        return NSColor(srgbRed: dark ? 37 / 255 : 247 / 255, green: dark ? 37 / 255 : 247 / 255,
                       blue: dark ? 37 / 255 : 247 / 255, alpha: 1)
    })
    // card is the shape of a grouped form's card, which the source list's box takes too.
    static let card = RoundedRectangle(cornerRadius: 12, style: .continuous)
}

// CopyButton is a button that copies, reading Copied for a moment after a press and keeping its
// width while it does.
struct CopyButton: View {
    // title is what the button says before a press.
    let title: String
    // copied is true for the moment after a press.
    let copied: Bool
    // action copies.
    let action: () -> Void

    // body lays both words over each other so the wider one sets the width, and shows one.
    var body: some View {
        Button(action: action) {
            ZStack {
                Text(title).opacity(copied ? 0 : 1)
                Text("Copied").opacity(copied ? 1 : 0)
            }
        }
        .accessibilityLabel(copied ? "Copied" : title)
    }
}

// SourceList is the list of sources: one row each, the picked one filled, in a box drawn like a
// card of a grouped form. It takes the keyboard focus as it shows, as a settings sidebar does, so
// Up and Down move the pick at once. The picked row is filled with the accent color while the
// list has the focus and gray otherwise, which shows the focus, so no ring is drawn.
struct SourceList: View {
    // picked is the title of the source showing.
    @Binding var picked: String
    // states says whether each source holds what it needs, in the order of SourceCard.all. They
    // come in as values, not a function, so SwiftUI sees them change and redraws the rows.
    let states: [CardState]
    // focused is whether the list holds the keyboard focus.
    @FocusState private var focused: Bool

    // body stacks the rows and moves the pick with the Up and Down arrow keys.
    var body: some View {
        VStack(spacing: 2) {
            ForEach(Array(zip(SourceCard.all, states)), id: \.0.id) { card, state in
                SourceRow(card: card, state: state, picked: card.title == picked, focused: focused) {
                    picked = card.title
                }
            }
        }
        .padding(6)
        .background(SourcesGrid.cardFill, in: SourcesGrid.card)
        .focusable()
        .focusEffectDisabled()
        .focused($focused)
        .onAppear { focused = true }
        .onMoveCommand { direction in
            let titles = SourceCard.all.map(\.title)
            guard let at = titles.firstIndex(of: picked) else { return }
            switch direction {
            case .up where at > 0: picked = titles[at - 1]
            case .down where at < titles.count - 1: picked = titles[at + 1]
            default: break
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Sources")
        .help("The sources WhoToAsk reads. Up and Down move between them.")
    }
}

// SourceRow is one source in the source list: its symbol, its title, and under the title whether
// it is set up, the only place the tab says so.
struct SourceRow: View {
    // card is the source.
    let card: SourceCard
    // state is whether the source holds what it needs.
    let state: CardState
    // picked is true for the source showing.
    let picked: Bool
    // focused is true while the list holds the keyboard focus.
    let focused: Bool
    // pick shows the source.
    let pick: () -> Void

    // active is whether the window is the key window, since a list in a window behind others
    // shows its pick in gray, as every Mac list does.
    @Environment(\.controlActiveState) private var active
    // theme gives the marks their colors, and the picked row its fill and ink when the theme sets
    // its own accent.
    @Environment(\.theme) private var theme

    // lit is true for the picked row while the list holds the focus in the key window, drawn on
    // the accent: white on the system accent, or onSelection on selection for a theme with its
    // own accent.
    private var lit: Bool { picked && focused && active == .key }

    // own is true when the theme sets its own accent.
    private var own: Bool { theme.accent == .theme }

    // ink is the color of the lit row's symbol, title, and mark, at strength amount.
    private func ink(_ amount: Double = 1) -> AnyShapeStyle {
        own ? AnyShapeStyle(Palette.onSelection.swiftUI.opacity(amount)) : AnyShapeStyle(.white.opacity(amount))
    }

    // body shows the symbol beside the title and the state, with the state's mark always taking
    // its slot so every state's words start on one edge.
    var body: some View {
        Button(action: pick) {
            HStack(spacing: 8) {
                Image(systemName: card.symbol)
                    .foregroundStyle(lit ? ink() : AnyShapeStyle(.secondary))
                    .frame(width: 22)
                VStack(alignment: .leading, spacing: 1) {
                    Text(card.title)
                        .foregroundStyle(lit ? ink() : AnyShapeStyle(.primary))
                    HStack(spacing: 3) {
                        Image(systemName: mark).foregroundStyle(lit ? ink() : tint)
                        Text(state.words)
                            .foregroundStyle(lit ? ink(0.85) : AnyShapeStyle(.secondary))
                    }
                    .font(.caption)
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 5)
            .background(fill, in: RoundedRectangle(cornerRadius: 7))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(card.title), \(state.words)")
        .accessibilityAddTraits(picked ? .isSelected : [])
        .help("\(card.title): \(card.reads)")
    }

    // fill is the accent for the picked row while the list has the focus, gray for the picked row
    // otherwise, and nothing for the rest. The accent is the theme's selection when the theme sets
    // its own, and the system's otherwise.
    private var fill: AnyShapeStyle {
        if lit { return own ? AnyShapeStyle(Palette.selection.swiftUI) : AnyShapeStyle(Color.accentColor) }
        return picked ? AnyShapeStyle(.quaternary) : AnyShapeStyle(.clear)
    }

    // mark is the symbol before the state: a check for a set-up source, an exclamation mark for
    // one that needs something, and an empty circle for one not set up.
    private var mark: String {
        switch state {
        case .setUp: "checkmark.circle.fill"
        case .needs: "exclamationmark.circle.fill"
        case .notSetUp: "circle"
        }
    }

    // tint is the theme's setUp mark for a set-up source, its needs mark for one that needs
    // something, and the system's gray otherwise.
    private var tint: AnyShapeStyle {
        switch state {
        case .setUp: AnyShapeStyle(Palette.setUp.swiftUI)
        case .needs: AnyShapeStyle(Palette.needs.swiftUI)
        case .notSetUp: AnyShapeStyle(.secondary)
        }
    }
}

// ShortcutSection is the General tab's switch for the shortcut that opens the owl from any app,
// with the shortcut and a button that records a new one from the next key pressed.
struct ShortcutSection: View {
    // model holds the shortcut.
    @ObservedObject var model: ShortcutModel
    // recording says the next key pressed becomes the shortcut.
    @State private var recording = false
    // monitor hears key presses while recording.
    @State private var monitor: Any?

    // body shows the switch, the shortcut with Change, and any note.
    var body: some View {
        Section {
            Toggle("Open the owl from any app", isOn: Binding(
                get: { model.enabled },
                set: { model.setEnabled($0) }
            ))
            HStack {
                Text("Shortcut")
                Spacer()
                Text(recording ? "Press the new shortcut" : model.combo.display)
                    .foregroundStyle(recording ? .secondary : .primary)
                    .monospacedDigit()
                Button(recording ? "Cancel" : "Change…") { recording ? stop(resume: true) : start() }
                    .controlSize(.small)
            }
            .disabled(!model.enabled)
            if let note = model.note {
                Text(note).font(.caption).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        } footer: {
            Text("Press it anywhere to open the owl's panel and ask. Escape cancels a change.")
                .font(.caption).foregroundStyle(.secondary)
        }
        .onDisappear { if recording { stop(resume: true) } }
    }

    // start frees the old shortcut and hears the next key pressed.
    private func start() {
        model.pause()
        recording = true
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
            guard let picked = KeyCombo(keyCode: event.keyCode, flags: event.modifierFlags,
                                        characters: event.charactersIgnoringModifiers) else {
                stop(resume: true)
                return nil
            }
            // set takes the shortcut back either way: the new one, or the old one with a note.
            model.set(picked)
            stop(resume: false)
            return nil
        }
    }

    // stop ends recording, taking the shortcut again when resume is set.
    private func stop(resume: Bool) {
        if let monitor { NSEvent.removeMonitor(monitor) }
        monitor = nil
        recording = false
        if resume { model.resume() }
    }
}
