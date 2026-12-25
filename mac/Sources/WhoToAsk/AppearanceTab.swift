import AppKit
import SwiftUI
import UniformTypeIdentifiers
import WhoToAskKit

// AppearanceTab is the settings window's Appearance tab, on the Sources tab's grid: the theme list
// down the left with Add and Delete under it, and beside it a preview of the theme in use over
// its colors. Picking a row puts that theme in use in the whole app at once. A custom theme's
// rows are its editor, whose changes save and apply as they are made while they pass the contrast
// guard. A change that fails is held as a draft the preview and the rows show, and the line under
// the list names each failing pair beside Revert.
struct AppearanceTab: View {
    // store holds the theme in use and the custom themes.
    @ObservedObject var store: ThemeStore
    // line is the outcome of the last action, shown under the list, nil when there is none.
    @State private var line: String?
    // confirmingDelete shows the Delete confirmation.
    @State private var confirmingDelete = false
    // resets counts Reset Colors, so each one starts the color rows clean.
    @State private var resets = 0
    // copied is true for two seconds after Copy as JSON, while its button reads Copied.
    @State private var copied = false

    // deleteSentence says what Delete does in its dialog. The theme deleted is always the theme
    // in use, since picking a theme puts it in use.
    static let deleteSentence = "The theme is deleted from this Mac, and WhoToAsk goes back to Socrates."

    // body lays the list beside the preview and the theme's colors.
    var body: some View {
        let theme = store.current
        let shown = store.shown
        return HStack(alignment: .top, spacing: 0) {
            VStack(alignment: .leading, spacing: 10) {
                ThemeList(builtIns: Theme.builtIns, custom: store.custom.map(\.theme), picked: theme.id, pick: pick)
                HStack {
                    Menu("Add") {
                        Button("Duplicate \(theme.name)") { duplicate() }
                        Divider()
                        Button("Import…") { importTheme() }
                        Button("Paste JSON") { line = Self.paste(from: .general, into: store) }
                    }
                    .fixedSize()
                    .help("Add a theme")
                    Spacer()
                    Button("Delete…") { confirmingDelete = true }
                        .disabled(!Self.deletable(theme))
                        .help(Self.deletable(theme) ? "Delete \(theme.name) from this Mac"
                            : "A built-in theme cannot be deleted")
                }
                outcome
            }
            .frame(width: SourcesGrid.list)
            .padding([.leading, .top], SourcesGrid.inset)
            VStack(spacing: 0) {
                ThemePreview(theme: shown)
                    .padding([.horizontal, .top], SourcesGrid.inset)
                Form { rows(shown) }
                    .formStyle(.grouped)
            }
        }
        .confirmationDialog("Delete \(theme.name)?", isPresented: $confirmingDelete) {
            Button("Delete", role: .destructive) { delete() }
        } message: {
            Text(Self.deleteSentence)
        }
    }

    // deletable reports whether theme is a custom theme, since a built-in is read-only.
    static func deletable(_ theme: Theme) -> Bool {
        !Theme.builtIns.contains { $0.id == theme.id }
    }

    // failureText is the line a failing draft shows: what to do, then each failing pair on a line
    // of its own.
    static func failureText(_ failures: [ThemeGuard.Result]) -> String {
        ([ThemeGuard.editorHeading] + ThemeGuard.advice(failures)).joined(separator: "\n")
    }

    // outcome is the line under the list: the failing pairs of a draft with Revert, else the
    // outcome of the last action.
    @ViewBuilder
    private var outcome: some View {
        if store.draft != nil {
            VStack(alignment: .leading, spacing: 6) {
                Text(Self.failureText(store.draftFailures))
                    .font(.callout)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
                Button("Revert") { store.revert() }
                    .help("Drop the changes that were not saved and show the colors in use")
            }
        } else if let line {
            Text(line)
                .font(.callout).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
        }
    }

    // rows are the theme's name and accent over its colors, one group to a card. A built-in says
    // it is read-only and offers a copy to edit. A custom theme's rows edit it.
    @ViewBuilder
    private func rows(_ theme: Theme) -> some View {
        let editable = Self.deletable(theme)
        Section {
            if editable {
                NameField(name: theme.name) { rename(theme.id, to: $0) }.id(theme.id)
                Toggle("Follow the system accent", isOn: Binding(
                    get: { theme.accent == .system },
                    set: { setAccent(follow: $0) }
                ))
                .help("Off, WhoToAsk uses the theme's selection color as its accent")
                LabeledContent("Based on \(baseName(theme.id))") {
                    Button("Reset Colors") { resetColors() }
                        .help("Put every color and the accent back to \(baseName(theme.id))'s")
                }
            } else {
                LabeledContent("Name", value: theme.name)
                LabeledContent("Accent", value: theme.accent == .system
                    ? "Follows the system accent" : "Its own selection color")
                LabeledContent("Built-in theme") {
                    Button("Duplicate to Edit") { duplicate() }
                        .help("Add a copy of \(theme.name) you can edit, and use it")
                }
                .help("A built-in theme cannot be changed. Duplicate it to make one you can edit.")
            }
            LabeledContent("Share this theme") {
                CopyButton(title: "Copy as JSON", copied: copied) { copyJSON() }
                    .help("Put \(store.current.name) on the pasteboard as a theme file, to paste into WhoToAsk on any Mac")
            }
        }
        .frame(minHeight: SourcesGrid.row)
        ForEach(ThemeGroup.allCases) { group in
            Section(group.title) {
                if group == ThemeGroup.allCases.first {
                    HStack(spacing: 0) {
                        Spacer()
                        Text("Light").frame(width: SwatchCell.width, alignment: .leading)
                        Text("Dark").frame(width: SwatchCell.width, alignment: .leading)
                    }
                    .font(.caption).foregroundStyle(.secondary)
                }
                ForEach(group.tokens) { token in
                    TokenRow(token: token, swatch: theme[token], edit: editable ? { dark, value in
                        set(token, dark: dark, to: value)
                    } : nil)
                    .id("\(theme.id) \(resets) \(token)")
                }
            }
        }
    }

    // baseName is the name of the built-in a custom theme's Reset Colors returns to.
    private func baseName(_ id: String) -> String {
        let base = store.custom.first { $0.theme.id == id }?.base
        return Theme.builtIns.first { $0.id == base }?.name ?? Theme.socrates.name
    }

    // pick puts the theme with id in use.
    private func pick(_ id: String) {
        act { try store.choose(id) }
    }

    // duplicate adds a copy of the theme in use and puts the copy in use.
    private func duplicate() {
        act {
            let copy = try store.duplicate(store.currentID)
            line = "Added \(copy.name)."
        }
    }

    // delete removes the theme in use, which puts Socrates in use.
    private func delete() {
        let name = store.current.name
        act {
            try store.delete(store.currentID)
            line = "Deleted \(name)."
        }
    }

    // rename gives the theme with id the name typed, once the name field commits it. The field
    // names its own theme, since it may commit as another theme is picked. The name the theme
    // already has changes nothing, and a name that is out of form or taken leaves the stored name
    // and says why.
    private func rename(_ id: String, to name: String) {
        guard let theme = store.theme(id), name != theme.name else { return }
        act { try store.rename(id, to: name) }
    }

    // setAccent has the theme in use follow the system accent or use its own.
    private func setAccent(follow: Bool) {
        var theme = store.shown
        theme.accent = follow ? .system : .theme
        edit(theme)
    }

    // set changes one value of the theme in use, its light or its dark, which drops that
    // token's Increase Contrast values.
    private func set(_ token: ThemeToken, dark: Bool, to value: UInt32) {
        var theme = store.shown
        theme.set(token, dark: dark, to: value)
        edit(theme)
    }

    // edit hands a change to the store, which saves it when it passes and holds it as the draft
    // when it fails.
    private func edit(_ theme: Theme) {
        act { try store.edit(theme) }
    }

    // resetColors puts the theme in use back to its base's colors and accent.
    private func resetColors() {
        let base = baseName(store.currentID)
        act {
            try store.resetColors(store.currentID)
            resets += 1
            line = "Colors reset to \(base)'s."
        }
    }

    // copy puts the theme in use on pasteboard as a theme file. A built-in names itself as the
    // base, so a pasted copy's Reset Colors returns to it, and a custom theme names its own base.
    static func copy(_ store: ThemeStore, to pasteboard: NSPasteboard) {
        let theme = store.current
        let base = store.custom.first { $0.theme.id == theme.id }?.base ?? theme.id
        pasteboard.clearContents()
        pasteboard.setString(String(decoding: ThemeFile.encode(theme, base: base), as: UTF8.self), forType: .string)
    }

    // paste imports the text on pasteboard as a theme file and returns the outcome line.
    static func paste(from pasteboard: NSPasteboard, into store: ThemeStore) -> String {
        guard let text = pasteboard.string(forType: .string) else {
            return "The pasteboard holds no text to read as a theme."
        }
        return importing(Data(text.utf8), into: store, pasted: true)
    }

    // importFile imports the theme file at url and returns the outcome line. It reads one byte past
    // the largest theme file and no more, so a large file is refused without being read whole.
    static func importFile(at url: URL, into store: ThemeStore) -> String {
        do {
            let handle = try FileHandle(forReadingFrom: url)
            defer { try? handle.close() }
            return importing(try handle.read(upToCount: ThemeFile.maxBytes + 1) ?? Data(), into: store)
        } catch {
            return "WhoToAsk could not read \(url.lastPathComponent)."
        }
    }

    // importing hands data to the store and returns the import line, or the reason it was refused,
    // in the words for pasted text when pasted is true. A refused theme changes nothing.
    static func importing(_ data: Data, into store: ThemeStore, pasted: Bool = false) -> String {
        do {
            let (theme, ignored) = try store.importFile(data)
            return ThemeFile.importLine(name: theme.name, ignored: ignored)
        } catch ThemeStore.Refusal.file(let refusal) {
            return pasted ? refusal.pastedMessage : refusal.message
        } catch let refusal as ThemeStore.Refusal {
            return refusal.message
        } catch {
            return error.localizedDescription
        }
    }

    // importTheme asks for one theme file with the open panel and imports it. The app reads it
    // once and keeps no bookmark to it.
    private func importTheme() {
        let panel = NSOpenPanel()
        panel.canChooseFiles = true
        panel.canChooseDirectories = false
        panel.allowsMultipleSelection = false
        panel.allowedContentTypes = [.json]
        panel.message = "Pick a theme file to import."
        NSApp.activate(ignoringOtherApps: true)
        guard panel.runModal() == .OK, let url = panel.url else { return }
        line = Self.importFile(at: url, into: store)
    }

    // copyJSON copies the theme in use and has its button read Copied for two seconds.
    private func copyJSON() {
        Self.copy(store, to: .general)
        copied = true
        Task {
            try? await Task.sleep(for: .seconds(2))
            copied = false
        }
    }

    // act clears the outcome line, runs an action, and shows why when the store refuses it.
    private func act(_ action: () throws -> Void) {
        line = nil
        do {
            try action()
        } catch let refusal as ThemeStore.Refusal {
            line = refusal.message
        } catch {
            line = error.localizedDescription
        }
    }
}

// NameField is a custom theme's name. What is typed is stored on Return or when the field is
// left, never half-typed, and a name the store refuses stays in the field beside the reason.
struct NameField: View {
    // rename stores a typed name.
    let rename: (String) -> Void
    // text is what the field shows.
    @State private var text: String
    // focused is whether the field holds the cursor.
    @FocusState private var focused: Bool

    // init shows name.
    init(name: String, rename: @escaping (String) -> Void) {
        self.rename = rename
        _text = State(initialValue: name)
    }

    // body is the field, which stores what is typed on Return and when it loses the cursor.
    var body: some View {
        TextField("Name", text: $text)
            .focused($focused)
            .onSubmit { rename(text) }
            .onChange(of: focused) { _, now in
                if !now { rename(text) }
            }
            .help("1 to 40 characters, unique among all themes. Press Return to rename.")
    }
}

// ThemeList is the list of themes, the built-ins first and then My Themes, in a box drawn like a
// card of a grouped form, as the source list is. It takes the keyboard focus as it shows, so Up
// and Down move the pick at once, and a long list scrolls inside its box.
struct ThemeList: View {
    // builtIns are the themes that ship with the app.
    let builtIns: [Theme]
    // custom are the themes a person made, in the order they were added.
    let custom: [Theme]
    // picked is the id of the theme in use.
    let picked: String
    // pick puts the theme with an id in use.
    let pick: (String) -> Void
    // focused is whether the list holds the keyboard focus.
    @FocusState private var focused: Bool

    // tallest is the most height the list's box takes before it scrolls.
    static let tallest: CGFloat = 340

    // body draws the rows in their box and moves the pick with the Up and Down arrow keys.
    var body: some View {
        ViewThatFits(in: .vertical) {
            rows
            ScrollView { rows }
        }
        .frame(maxHeight: Self.tallest)
        .fixedSize(horizontal: false, vertical: true)
        .background(SourcesGrid.cardFill, in: SourcesGrid.card)
        .focusable()
        .focusEffectDisabled()
        .focused($focused)
        .onAppear { focused = true }
        .onMoveCommand { direction in
            let ids = (builtIns + custom).map(\.id)
            guard let at = ids.firstIndex(of: picked) else { return }
            switch direction {
            case .up where at > 0: pick(ids[at - 1])
            case .down where at < ids.count - 1: pick(ids[at + 1])
            default: break
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Themes")
        .help("The themes. Up and Down move between them, and the picked one is used at once.")
    }

    // rows stacks the built-ins, then the My Themes heading and the custom themes when there are
    // any.
    private var rows: some View {
        VStack(alignment: .leading, spacing: 2) {
            ForEach(builtIns) { row($0) }
            if !custom.isEmpty {
                Text("My Themes")
                    .font(.caption).foregroundStyle(.secondary)
                    .padding(.horizontal, 8).padding(.top, 8).padding(.bottom, 2)
                ForEach(custom) { row($0) }
            }
        }
        .padding(6)
    }

    // row is one theme's row.
    private func row(_ theme: Theme) -> some View {
        ThemeRow(theme: theme, picked: theme.id == picked, focused: focused) { pick(theme.id) }
    }
}

// ThemeRow is one theme in the theme list: a dot of its selection color and its name, filled as
// the source list fills its picked row.
struct ThemeRow: View {
    // theme is the theme the row names.
    let theme: Theme
    // picked is true for the theme in use.
    let picked: Bool
    // focused is true while the list holds the keyboard focus.
    let focused: Bool
    // pick puts the theme in use.
    let pick: () -> Void

    // active is whether the window is the key window, since a list in a window behind others
    // shows its pick in gray.
    @Environment(\.controlActiveState) private var active
    // inUse is the theme the app draws in, whose accent fills the lit row.
    @Environment(\.theme) private var inUse

    // lit is true for the picked row while the list holds the focus in the key window.
    private var lit: Bool { picked && focused && active == .key }

    // own is true when the theme in use sets its own accent.
    private var own: Bool { inUse.accent == .theme }

    // body shows the dot beside the name.
    var body: some View {
        Button(action: pick) {
            HStack(spacing: 8) {
                Circle()
                    .fill(Color(nsColor: Palette.color(theme[.selection].light)))
                    .overlay(Circle().strokeBorder(Color(nsColor: Palette.color(theme[.page].light)), lineWidth: 1))
                    .frame(width: 12, height: 12)
                    .frame(width: 22)
                Text(theme.name)
                    .lineLimit(1).truncationMode(.tail)
                    .foregroundStyle(lit ? ink : AnyShapeStyle(.primary))
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 5)
            .background(fill, in: RoundedRectangle(cornerRadius: 7))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(theme.name)
        .accessibilityAddTraits(picked ? .isSelected : [])
    }

    // ink is the color of the lit row's name: onSelection on a theme's own accent, white on the
    // system's.
    private var ink: AnyShapeStyle {
        own ? AnyShapeStyle(Palette.onSelection.swiftUI) : AnyShapeStyle(.white)
    }

    // fill is the accent for the picked row while the list has the focus, gray for the picked row
    // otherwise, and nothing for the rest.
    private var fill: AnyShapeStyle {
        if lit { return own ? AnyShapeStyle(Palette.selection.swiftUI) : AnyShapeStyle(Color.accentColor) }
        return picked ? AnyShapeStyle(.quaternary) : AnyShapeStyle(.clear)
    }
}

// TokenRow is one of a theme's colors: its plain name, then its light and dark values. Read-only,
// each value is a swatch with its hex. Editable, each is a color well and a hex field, with a hint
// under the row while a hex field holds something that is not a color.
struct TokenRow: View {
    // token is the color the row shows.
    let token: ThemeToken
    // swatch holds the token's values.
    let swatch: Swatch
    // edit stores a new value, dark or light, nil for a read-only row.
    var edit: ((Bool, UInt32) -> Void)?
    // badLight is true while the light hex field holds something that is not a color.
    @State private var badLight = false
    // badDark is true while the dark hex field holds something that is not a color.
    @State private var badDark = false

    // hint is what the row says under itself while a hex field holds something that is not a
    // color.
    static let hint = "Use six hex digits, like #1A7A96."

    // body shows the name and the two values.
    var body: some View {
        if let edit {
            VStack(alignment: .trailing, spacing: 2) {
                HStack(spacing: 0) {
                    Text(token.title)
                    Spacer(minLength: 8)
                    EditCell(token: token, dark: false, value: swatch.light, bad: $badLight) { edit(false, $0) }
                    EditCell(token: token, dark: true, value: swatch.dark, bad: $badDark) { edit(true, $0) }
                }
                .frame(minHeight: SourcesGrid.row)
                if badLight || badDark {
                    Text(Self.hint).font(.caption).foregroundStyle(.secondary)
                }
            }
        } else {
            HStack(spacing: 0) {
                Text(token.title)
                Spacer(minLength: 8)
                SwatchCell(value: swatch.light).help("\(token.title) in light")
                SwatchCell(value: swatch.dark).help("\(token.title) in dark")
            }
            .frame(minHeight: SourcesGrid.row)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("\(token.title): \(SwatchCell.hex(swatch.light)) in light, \(SwatchCell.hex(swatch.dark)) in dark")
        }
    }
}

// EditCell is one editable value: a color well beside a hex field, as wide as a swatch cell so
// the columns line up.
struct EditCell: View {
    // token is the color the cell edits.
    let token: ThemeToken
    // dark is true for the dark value.
    let dark: Bool
    // value is the value shown, as 0xRRGGBB.
    let value: UInt32
    // bad is true while the hex field holds something that is not a color.
    @Binding var bad: Bool
    // set stores a new value.
    let set: (UInt32) -> Void

    // body draws the well and the field.
    var body: some View {
        HStack(spacing: 6) {
            ColorWell(value: value, set: set)
                .frame(width: ColorWell.size.width, height: ColorWell.size.height)
                .help("Pick \(token.title) in \(dark ? "dark" : "light")")
            HexField(value: value, bad: $bad, set: set)
                .frame(width: SwatchCell.width - ColorWell.size.width - 6)
                .help("\(token.title) in \(dark ? "dark" : "light"), as #RRGGBB")
        }
        .frame(width: SwatchCell.width, alignment: .leading)
    }
}

// HexField is a value typed as hex: #RRGGBB or RRGGBB, either case. A color is stored as soon as
// it is typed in full. Anything else stores nothing, and when the field is left or Return is
// pressed it stays as typed with bad set, so the row shows its hint.
struct HexField: View {
    // value is the stored value, which the field shows when nothing is being typed.
    let value: UInt32
    // bad is true while the field holds something that is not a color.
    @Binding var bad: Bool
    // set stores a new value.
    let set: (UInt32) -> Void
    // typed is what is typed, nil when the field shows value.
    @State private var typed: String?
    // focused is whether the field holds the cursor.
    @FocusState private var focused: Bool

    // body is the field.
    var body: some View {
        TextField("Hex", text: Binding(get: { typed ?? SwatchCell.hex(value) }, set: { text in
            typed = text
            bad = false
            if let color = ThemeFile.typedHex(text) { set(color) }
        }))
        .labelsHidden()
        .textFieldStyle(.roundedBorder)
        .font(.callout.monospaced())
        .focused($focused)
        .onSubmit(finish)
        .onChange(of: focused) { _, now in
            if !now { finish() }
        }
    }

    // finish shows the stored value again when what is typed is a color, and sets bad when it is
    // not.
    private func finish() {
        guard let text = typed else { return }
        if ThemeFile.typedHex(text) != nil {
            typed = nil
        } else {
            bad = true
        }
    }
}

// ColorWell is an AppKit color well for one value. It opens the system color panel with opacity
// off, and a picked color is stored converted to sRGB and rounded to 8 bits a channel.
struct ColorWell: NSViewRepresentable {
    // value is the value the well shows, as 0xRRGGBB.
    let value: UInt32
    // set stores a picked value.
    let set: (UInt32) -> Void

    // size is the well's size, which it keeps whatever its style would ask for.
    static let size = NSSize(width: 26, height: 18)

    // hex converts color to sRGB and rounds each channel to 8 bits, nil for a color that has no
    // sRGB form.
    static func hex(_ color: NSColor) -> UInt32? {
        guard let srgb = color.usingColorSpace(.sRGB) else { return nil }
        let byte = { (v: CGFloat) in UInt32((min(max(v, 0), 1) * 255).rounded()) }
        return byte(srgb.redComponent) << 16 | byte(srgb.greenComponent) << 8 | byte(srgb.blueComponent)
    }

    // makeCoordinator makes the target the well sends its picks to.
    func makeCoordinator() -> Coordinator {
        Coordinator(set: set)
    }

    // makeNSView makes the well, showing value.
    func makeNSView(context: Context) -> NSColorWell {
        let well = OpaqueWell(style: .default)
        well.color = Palette.color(value)
        well.target = context.coordinator
        well.action = #selector(Coordinator.picked(_:))
        return well
    }

    // sizeThatFits keeps the well at its size.
    func sizeThatFits(_ proposal: ProposedViewSize, nsView: NSColorWell, context: Context) -> CGSize? {
        Self.size
    }

    // updateNSView shows value when it differs from what the well shows.
    func updateNSView(_ well: NSColorWell, context: Context) {
        context.coordinator.set = set
        if Self.hex(well.color) != value {
            well.color = Palette.color(value)
        }
    }

    // Coordinator hears the well's picks.
    final class Coordinator: NSObject {
        // set stores a picked value.
        var set: (UInt32) -> Void

        // init takes where picks go.
        init(set: @escaping (UInt32) -> Void) {
            self.set = set
        }

        // picked stores the well's color.
        @MainActor @objc func picked(_ sender: NSColorWell) {
            if let value = ColorWell.hex(sender.color) { set(value) }
        }
    }
}

// OpaqueWell is a color well that turns the color panel's opacity off as it opens it, since a
// theme's colors are opaque.
final class OpaqueWell: NSColorWell {
    // intrinsicContentSize is the well's fixed size, so its style never widens it.
    override var intrinsicContentSize: NSSize { ColorWell.size }

    // activate turns opacity off, then opens the panel.
    override func activate(_ exclusive: Bool) {
        NSColorPanel.shared.showsAlpha = false
        super.activate(exclusive)
    }
}

// SwatchCell is one color value as a small filled square beside its hex.
struct SwatchCell: View {
    // value is the color, as 0xRRGGBB.
    let value: UInt32

    // width is the width of a cell, so the light and dark columns line up from row to row.
    static let width: CGFloat = 98

    // hex writes value as #RRGGBB in capitals.
    static func hex(_ value: UInt32) -> String {
        String(format: "#%06X", value)
    }

    // body draws the square and the hex.
    var body: some View {
        HStack(spacing: 6) {
            RoundedRectangle(cornerRadius: 4)
                .fill(Color(nsColor: Palette.color(value)))
                .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(.separator))
                .frame(width: 16, height: 16)
            Text(Self.hex(value))
                .font(.callout.monospaced()).foregroundStyle(.secondary)
                .textSelection(.enabled)
        }
        .frame(width: Self.width, alignment: .leading)
    }
}

// ThemePreview draws one of everything a theme colors, in light and in dark side by side: the owl
// band with its words and question line, the window's backdrop, a list pane with a picked, a
// muted, and a plain row, a page with a title, a caption, a link, a rule, a field, the main and a
// plain button, and a failure line, and the two state marks on the Settings card's gray.
struct ThemePreview: View {
    // theme is the theme drawn.
    let theme: Theme

    // height is the preview's height, which stays put for every theme.
    static let height: CGFloat = 180

    // body sets each half's appearance and draws both in theme.
    var body: some View {
        HStack(spacing: 0) {
            PreviewHalf().environment(\.colorScheme, .light)
            PreviewHalf().environment(\.colorScheme, .dark)
        }
        .frame(height: Self.height)
        .environment(\.theme, theme)
        .clipShape(SourcesGrid.card)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("A preview of \(theme.name) in light and in dark")
    }
}

// PreviewHalf is the preview in one appearance, which it takes from the environment.
struct PreviewHalf: View {
    // scheme is the appearance the half is drawn in.
    @Environment(\.colorScheme) private var scheme

    // body stacks the band over the window and the Settings card's strip.
    var body: some View {
        VStack(spacing: 0) {
            band.frame(height: 32)
            HStack(spacing: 0) {
                Palette.behindSidebar.swiftUI.frame(width: 12)
                list.frame(width: 58)
                page
            }
            .frame(maxHeight: .infinity)
            marks.frame(height: 26)
        }
        .font(.system(size: 10))
        .frame(maxWidth: .infinity)
    }

    // band is the owl band: a typed word and the empty question's prompt, drawn in the dark
    // scheme as the band draws them, over the question line.
    private var band: some View {
        ZStack(alignment: .bottom) {
            Palette.owlBand.swiftUI
            HStack(spacing: 6) {
                Text("billing").foregroundStyle(Palette.bandText.swiftUI)
                Text("Who knows?").foregroundStyle(Palette.bandPlaceholder.swiftUI)
                Spacer(minLength: 0)
            }
            .font(.system(size: 11))
            .padding(.horizontal, 8)
            .frame(maxHeight: .infinity)
            .environment(\.colorScheme, .dark)
            Palette.main.swiftUI.frame(height: 2).padding(.horizontal, 8).padding(.bottom, 4)
        }
    }

    // list is the list pane with its picked row, a muted row, and a plain row.
    private var list: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text("Ada").foregroundStyle(Palette.onSelection.swiftUI)
                .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 5).padding(.vertical, 3)
                .background(Palette.selection.swiftUI, in: RoundedRectangle(cornerRadius: 4))
            Text("Bo").foregroundStyle(Palette.text.swiftUI)
                .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 5).padding(.vertical, 3)
                .background(Palette.mutedFill.swiftUI, in: RoundedRectangle(cornerRadius: 4))
            Text("Cy").foregroundStyle(Palette.text.swiftUI)
                .padding(.horizontal, 5).padding(.vertical, 3)
            Spacer(minLength: 0)
        }
        .padding(4)
        .frame(maxHeight: .infinity)
        .background(Palette.listPane.swiftUI)
    }

    // page is the page column with one of each thing a page draws.
    private var page: some View {
        VStack(alignment: .leading, spacing: 3) {
            Text("Ada Park").font(.system(size: 11, weight: .semibold)).foregroundStyle(Palette.text.swiftUI)
            Text("Billing lead").foregroundStyle(Palette.secondText.swiftUI)
            Text("Open in Slack").foregroundStyle(Palette.link.swiftUI)
            Palette.rowRule.swiftUI.frame(height: 1)
            Text("Topic").foregroundStyle(Palette.text.swiftUI)
                .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 4).frame(height: 15)
                .background(Palette.fieldFace.swiftUI, in: RoundedRectangle(cornerRadius: 3))
                .overlay(RoundedRectangle(cornerRadius: 3).strokeBorder(Palette.controlEdge.swiftUI))
            HStack(spacing: 4) {
                Text("Ask").foregroundStyle(Palette.mainLabel.swiftUI)
                    .padding(.horizontal, 6).frame(height: 15)
                    .background(Palette.mainFill.swiftUI, in: RoundedRectangle(cornerRadius: 3))
                Text("Copy").foregroundStyle(Palette.text.swiftUI)
                    .padding(.horizontal, 6).frame(height: 15)
                    .background(Palette.buttonFace.swiftUI, in: RoundedRectangle(cornerRadius: 3))
                    .overlay(RoundedRectangle(cornerRadius: 3).strokeBorder(Palette.controlEdge.swiftUI))
            }
            HStack(spacing: 3) {
                Image(systemName: "exclamationmark.triangle.fill")
                Text("Jira failed")
            }
            .foregroundStyle(Palette.failure.swiftUI)
            Spacer(minLength: 0)
        }
        .padding(6)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Palette.page.swiftUI)
    }

    // marks are the two state marks on the Settings card's gray, with their words in the
    // system's gray as the source list draws them.
    private var marks: some View {
        HStack(spacing: 3) {
            Image(systemName: "checkmark.circle.fill").foregroundStyle(Palette.setUp.swiftUI)
            Text("Set up").foregroundStyle(.secondary)
            Image(systemName: "exclamationmark.circle.fill").foregroundStyle(Palette.needs.swiftUI)
                .padding(.leading, 6)
            Text("Needs").foregroundStyle(.secondary)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 8)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Color(nsColor: Palette.color(scheme == .dark ? 0x252525 : 0xF7F7F7)))
    }
}
