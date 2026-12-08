import Foundation

// CustomTheme is a theme a person made, and the built-in its Reset Colors returns to.
public struct CustomTheme: Sendable, Equatable {
    // theme is the theme, with its UUID as its id.
    public var theme: Theme
    // base is the id of the built-in the theme was duplicated from.
    public var base: String
}

// ThemeStore holds the theme in use and the custom themes, and every action on them. Both live
// in UserDefaults: the id of the theme in use, and the custom themes as a JSON array of small
// wrappers, each holding a theme's id beside its theme file. Stored themes pass the file's checks
// and the contrast guard on every load, and one that fails is skipped.
@MainActor
public final class ThemeStore: ObservableObject {
    // themeKey is the UserDefaults key the id of the theme in use is kept under.
    nonisolated public static let themeKey = "WhoToAskTheme"
    // customKey is the UserDefaults key the custom themes are kept under.
    nonisolated public static let customKey = "WhoToAskCustomThemes"
    // maxCustom is the most custom themes the store holds.
    nonisolated public static let maxCustom = 50

    // Refusal says why an action changed nothing.
    public enum Refusal: Error, Sendable, Equatable {
        // full is an add when the store already holds maxCustom custom themes.
        case full
        // builtIn is a change asked of a built-in, which is read-only.
        case builtIn
        // unknown is an id no theme has.
        case unknown
        // badName is a name out of form.
        case badName
        // nameTaken is a name another theme already has, case ignored.
        case nameTaken(String)
        // file is a theme file that was refused.
        case file(ThemeFile.Refusal)
        // failing is a change that would fail the contrast guard.
        case failing([ThemeGuard.Result])

        // message is the refusal as one line the person reads.
        public var message: String {
            switch self {
            case .full: "WhoToAsk holds at most 50 custom themes. Delete one to add another."
            case .builtIn: "A built-in theme cannot be changed. Duplicate it to make one you can edit."
            case .unknown: "That theme is gone."
            case .badName: "A theme's name is 1 to 40 characters with no line breaks."
            case .nameTaken(let name): "Another theme is already named \(name)."
            case .file(let refusal): refusal.message
            case .failing(let results):
                (["Not saved."] + ThemeFile.sentences(results)).joined(separator: " ")
            }
        }
    }

    // custom lists the custom themes in the order they were added.
    @Published public private(set) var custom: [CustomTheme] = []
    // currentID is the id of the theme in use.
    @Published public private(set) var currentID = Theme.socrates.id
    // draft is a change to the theme in use that fails the contrast guard, held for the editor
    // and its preview while the app keeps drawing the last version that passed. It is nil when
    // every change is saved, and dropped when the theme in use changes.
    @Published public private(set) var draft: Theme?

    // defaults holds both keys.
    private let defaults: UserDefaults
    // newID names a new custom theme.
    private let newID: () -> String

    // init reads both keys from defaults. newID names each new custom theme.
    public init(defaults: UserDefaults = .standard, newID: @escaping () -> String = { UUID().uuidString }) {
        self.defaults = defaults
        self.newID = newID
        reread()
    }

    // all lists every theme: the built-ins first, then the custom themes.
    public var all: [Theme] { Theme.builtIns + custom.map(\.theme) }

    // current is the theme in use.
    public var current: Theme { theme(currentID) ?? .socrates }

    // shown is the theme the editor shows: the draft when there is one, else the theme in use.
    public var shown: Theme { draft ?? current }

    // draftFailures lists the pairs the draft fails, empty when there is no draft.
    public var draftFailures: [ThemeGuard.Result] { draft.map(ThemeGuard.failures) ?? [] }

    // theme finds a theme by its id.
    public func theme(_ id: String) -> Theme? {
        all.first { $0.id == id }
    }

    // reread reads both keys again, so a Reset that removed them leaves Socrates in use and no
    // custom theme. An unknown id in themeKey means Socrates.
    public func reread() {
        custom = Self.load(defaults)
        draft = nil
        let id = defaults.string(forKey: Self.themeKey) ?? Theme.socrates.id
        currentID = theme(id) == nil ? Theme.socrates.id : id
    }

    // choose puts a theme in use.
    public func choose(_ id: String) throws {
        guard theme(id) != nil else { throw Refusal.unknown }
        draft = nil
        currentID = id
        defaults.set(id, forKey: Self.themeKey)
    }

    // edit takes a change to the theme in use from the editor. A change that passes the contrast
    // guard is saved and drops the draft. One that fails is held as the draft and changes nothing
    // saved. It returns the failing pairs, empty when the change was saved.
    @discardableResult
    public func edit(_ theme: Theme) throws -> [ThemeGuard.Result] {
        guard theme.id == currentID else { throw Refusal.unknown }
        do {
            try update(theme)
            draft = nil
            return []
        } catch Refusal.failing(let results) {
            draft = theme
            return results
        }
    }

    // revert drops the draft, so the editor shows the last version that passed.
    public func revert() {
        draft = nil
    }

    // duplicate adds a copy of a theme under a new id and a free name, e.g. "Moss 2", and puts it
    // in use, since the person is about to edit it. The copy of a built-in returns to it on Reset
    // Colors, and the copy of a custom theme to that theme's base.
    @discardableResult
    public func duplicate(_ id: String) throws -> Theme {
        guard let source = theme(id) else { throw Refusal.unknown }
        guard custom.count < Self.maxCustom else { throw Refusal.full }
        let base = custom.first { $0.theme.id == id }?.base ?? id
        var copy = source
        copy.id = newID()
        copy.name = freeName(source.name)
        custom.append(CustomTheme(theme: copy, base: base))
        save()
        try choose(copy.id)
        return copy
    }

    // rename gives a custom theme a new name, trimmed, unique among all themes with case ignored.
    public func rename(_ id: String, to name: String) throws {
        let index = try customIndex(id)
        guard let clean = ThemeFile.cleanName(name) else { throw Refusal.badName }
        if all.contains(where: { $0.id != id && $0.name.lowercased() == clean.lowercased() }) {
            throw Refusal.nameTaken(clean)
        }
        custom[index].theme.name = clean
        draft?.name = clean
        save()
    }

    // update saves a custom theme's colors and accent when they pass the contrast guard. A theme
    // that fails changes nothing, and the refusal names every failing pair.
    public func update(_ theme: Theme) throws {
        let index = try customIndex(theme.id)
        let failures = ThemeGuard.failures(theme)
        guard failures.isEmpty else { throw Refusal.failing(failures) }
        var kept = theme
        kept.name = custom[index].theme.name
        custom[index].theme = kept
        save()
    }

    // resetColors puts every token and the accent of a custom theme back to its base built-in,
    // so the result always passes the guard. The name stays.
    public func resetColors(_ id: String) throws {
        let index = try customIndex(id)
        let base = theme(custom[index].base) ?? .socrates
        var reset = base
        reset.id = id
        reset.name = custom[index].theme.name
        custom[index].theme = reset
        if draft?.id == id { draft = nil }
        save()
    }

    // delete removes a custom theme. Deleting the theme in use puts Socrates in use.
    public func delete(_ id: String) throws {
        let index = try customIndex(id)
        custom.remove(at: index)
        save()
        if currentID == id {
            try choose(Theme.socrates.id)
        }
    }

    // importFile adds the theme a file describes under a new id, with a number on its name when
    // the name is in use, e.g. "Moss 2", and puts it in use. It returns the theme and the unknown
    // keys the file held.
    @discardableResult
    public func importFile(_ data: Data) throws -> (theme: Theme, ignored: [String]) {
        guard custom.count < Self.maxCustom else { throw Refusal.full }
        let decoded: ThemeFile.Decoded
        do {
            decoded = try ThemeFile.decode(data, id: newID())
        } catch let refusal as ThemeFile.Refusal {
            throw Refusal.file(refusal)
        }
        var theme = decoded.theme
        theme.name = freeName(theme.name)
        custom.append(CustomTheme(theme: theme, base: decoded.base))
        save()
        try choose(theme.id)
        return (theme, decoded.ignored)
    }

    // customCount is how many custom themes the stored list in defaults holds that pass on load,
    // the number Reset WhoToAsk says it deletes.
    public static func customCount(in defaults: UserDefaults) -> Int {
        load(defaults).count
    }

    // freeName is name when no theme has it, case ignored. Otherwise a trailing number is taken
    // off, so a copy of "Moss 2" is never "Moss 2 2", and the lowest free number from 2 up goes
    // on, with the name shortened to keep within the name limit.
    private func freeName(_ name: String) -> String {
        let taken = Set(all.map { $0.name.lowercased() })
        guard taken.contains(name.lowercased()) else { return name }
        var name = name
        if let space = name.lastIndex(of: " ") {
            let digits = name[name.index(after: space)...]
            if !digits.isEmpty, digits.allSatisfy({ $0.isASCII && $0.isNumber }) { name = String(name[..<space]) }
        }
        var number = 2
        while true {
            let suffix = " \(number)"
            let stem = String(name.prefix(ThemeFile.maxName - suffix.count)).trimmingCharacters(in: .whitespaces)
            if !taken.contains((stem + suffix).lowercased()) { return stem + suffix }
            number += 1
        }
    }

    // customIndex finds a custom theme by its id. A built-in is refused as read-only.
    private func customIndex(_ id: String) throws -> Int {
        if Theme.builtIns.contains(where: { $0.id == id }) { throw Refusal.builtIn }
        guard let index = custom.firstIndex(where: { $0.theme.id == id }) else { throw Refusal.unknown }
        return index
    }

    // save writes the custom themes, each as its id beside its theme file. With none left the key
    // is removed.
    private func save() {
        let entries: [[String: Any]] = custom.compactMap { entry in
            guard let file = try? JSONSerialization.jsonObject(with: ThemeFile.encode(entry.theme, base: entry.base))
            else { return nil }
            return ["id": entry.theme.id, "file": file]
        }
        if entries.isEmpty {
            defaults.removeObject(forKey: Self.customKey)
        } else if let data = try? JSONSerialization.data(withJSONObject: entries) {
            defaults.set(data, forKey: Self.customKey)
        }
    }

    // load reads the stored custom themes. An entry that is not a wrapper, whose file is refused,
    // whose id is empty, a built-in's, or already read, or that comes after the first maxCustom is
    // skipped.
    private static func load(_ defaults: UserDefaults) -> [CustomTheme] {
        guard let data = defaults.data(forKey: customKey),
              let entries = try? JSONSerialization.jsonObject(with: data) as? [Any]
        else { return [] }
        var found: [CustomTheme] = []
        for item in entries where found.count < maxCustom {
            guard let entry = item as? [String: Any], let id = entry["id"] as? String, !id.isEmpty,
                  !Theme.builtIns.contains(where: { $0.id == id }), !found.contains(where: { $0.theme.id == id }),
                  let file = entry["file"] as? [String: Any],
                  let fileData = try? JSONSerialization.data(withJSONObject: file),
                  let decoded = try? ThemeFile.decode(fileData, id: id)
            else { continue }
            found.append(CustomTheme(theme: decoded.theme, base: decoded.base))
        }
        return found
    }
}
