import AppKit
import Carbon.HIToolbox
import Foundation

// KeyCombo is a key and the modifier keys held with it, the shortcut that opens the owl from any
// app.
public struct KeyCombo: Equatable, Sendable {
    // Modifiers are the modifier keys a shortcut holds.
    public struct Modifiers: OptionSet, Equatable, Sendable {
        public let rawValue: Int
        public init(rawValue: Int) { self.rawValue = rawValue }
        public static let control = Modifiers(rawValue: 1 << 0)
        public static let option = Modifiers(rawValue: 1 << 1)
        public static let shift = Modifiers(rawValue: 1 << 2)
        public static let command = Modifiers(rawValue: 1 << 3)
    }

    // keyCode is the virtual key code of the key, as the keyboard reports it.
    public let keyCode: UInt32
    // modifiers are the modifier keys held with it.
    public let modifiers: Modifiers
    // key is the key's name as the shortcut shows it, such as Space or K.
    public let key: String

    // init makes the shortcut keyCode with modifiers, named key.
    public init(keyCode: UInt32, modifiers: Modifiers, key: String) {
        self.keyCode = keyCode
        self.modifiers = modifiers
        self.key = key
    }

    // standard is the shortcut a new install uses: Control Option Space.
    public static let standard = KeyCombo(keyCode: UInt32(kVK_Space), modifiers: [.control, .option], key: "Space")

    // allowed says whether the shortcut can be taken from every app. It needs Control, Option, or
    // Command, since a plain key or Shift and a key would take typing away from other apps.
    public var allowed: Bool {
        !modifiers.intersection([.control, .option, .command]).isEmpty
    }

    // display is the shortcut in the order the menus write it, such as ⌃⌥Space.
    public var display: String {
        var text = ""
        if modifiers.contains(.control) { text += "⌃" }
        if modifiers.contains(.option) { text += "⌥" }
        if modifiers.contains(.shift) { text += "⇧" }
        if modifiers.contains(.command) { text += "⌘" }
        return text + key
    }

    // carbonModifiers are the modifiers as the Carbon hot key call takes them.
    var carbonModifiers: UInt32 {
        var flags = 0
        if modifiers.contains(.control) { flags |= controlKey }
        if modifiers.contains(.option) { flags |= optionKey }
        if modifiers.contains(.shift) { flags |= shiftKey }
        if modifiers.contains(.command) { flags |= cmdKey }
        return UInt32(flags)
    }

    // names are the keys whose typed text is not their name.
    private static let names: [Int: String] = [
        kVK_Space: "Space", kVK_Return: "Return", kVK_Tab: "Tab", kVK_Delete: "Delete",
        kVK_ForwardDelete: "Forward Delete", kVK_Home: "Home", kVK_End: "End", kVK_PageUp: "Page Up",
        kVK_PageDown: "Page Down", kVK_LeftArrow: "←", kVK_RightArrow: "→", kVK_UpArrow: "↑",
        kVK_DownArrow: "↓", kVK_F1: "F1", kVK_F2: "F2", kVK_F3: "F3", kVK_F4: "F4", kVK_F5: "F5",
        kVK_F6: "F6", kVK_F7: "F7", kVK_F8: "F8", kVK_F9: "F9", kVK_F10: "F10", kVK_F11: "F11",
        kVK_F12: "F12",
    ]

    // init reads the shortcut a key press makes, nil for Escape, which cancels, and for a
    // press with no key name.
    public init?(keyCode: UInt16, flags: NSEvent.ModifierFlags, characters: String?) {
        if Int(keyCode) == kVK_Escape { return nil }
        var modifiers: Modifiers = []
        if flags.contains(.control) { modifiers.insert(.control) }
        if flags.contains(.option) { modifiers.insert(.option) }
        if flags.contains(.shift) { modifiers.insert(.shift) }
        if flags.contains(.command) { modifiers.insert(.command) }
        let typed = (characters ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        guard let key = Self.names[Int(keyCode)] ?? (typed.isEmpty ? nil : typed) else { return nil }
        self.init(keyCode: UInt32(keyCode), modifiers: modifiers, key: key)
    }
}

// HotKeyRegistrar takes one shortcut from every app and runs an action when it is pressed.
@MainActor
public protocol HotKeyRegistrar: AnyObject {
    // register takes combo and runs action on each press, replacing any shortcut taken before. It
    // says whether the system gave the shortcut.
    func register(_ combo: KeyCombo, action: @escaping @MainActor () -> Void) -> Bool
    // unregister gives the shortcut back.
    func unregister()
}

// CarbonHotKey takes the shortcut through the Carbon hot key call, which works in the sandbox with
// no permission prompt and no entitlement.
@MainActor
public final class CarbonHotKey: HotKeyRegistrar {
    // ref is the shortcut taken, nil when none is.
    private var ref: EventHotKeyRef?
    // handler is the press handler, installed once.
    private var handler: EventHandlerRef?
    // action runs on each press.
    private var action: (@MainActor () -> Void)?

    // init takes nothing until register.
    public init() {}

    public func register(_ combo: KeyCombo, action: @escaping @MainActor () -> Void) -> Bool {
        unregister()
        self.action = action
        installHandler()
        let id = EventHotKeyID(signature: OSType(0x5754_4F41), id: 1)
        var taken: EventHotKeyRef?
        let status = RegisterEventHotKey(combo.keyCode, combo.carbonModifiers, id, GetApplicationEventTarget(), 0, &taken)
        guard status == noErr, let taken else { return false }
        ref = taken
        return true
    }

    public func unregister() {
        if let ref { UnregisterEventHotKey(ref) }
        ref = nil
    }

    // installHandler hears presses of every shortcut the app takes.
    private func installHandler() {
        guard handler == nil else { return }
        var spec = EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyPressed))
        let me = Unmanaged.passUnretained(self).toOpaque()
        InstallEventHandler(GetApplicationEventTarget(), { _, _, data in
            guard let data else { return noErr }
            let hotKey = Unmanaged<CarbonHotKey>.fromOpaque(data).takeUnretainedValue()
            MainActor.assumeIsolated { hotKey.action?() }
            return noErr
        }, 1, &spec, me, &handler)
    }
}

// ShortcutModel holds the shortcut that opens the owl from any app: whether it is on, which keys
// it is, and whether the system gave it. Both live in UserDefaults.
@MainActor
public final class ShortcutModel: ObservableObject {
    // enabledKey is the UserDefaults key for the switch. A new install has it on.
    public static let enabledKey = "WhoToAskShortcutOn"
    // comboKey is the UserDefaults key for the keys, a dictionary of code, modifiers, and name.
    public static let comboKey = "WhoToAskShortcut"

    // enabled says whether the shortcut is taken from every app.
    @Published public private(set) var enabled: Bool
    // combo is the shortcut.
    @Published public private(set) var combo: KeyCombo
    // note says why the shortcut is not working or a pick was refused, nil when nothing.
    @Published public private(set) var note: String?

    // defaults keeps the switch and the keys.
    private let defaults: UserDefaults
    // registrar takes the shortcut from the system.
    private let registrar: HotKeyRegistrar
    // action runs on each press.
    private let action: @MainActor () -> Void

    // init reads the switch and the keys from defaults. Nothing is taken until start.
    public init(defaults: UserDefaults = .standard, registrar: HotKeyRegistrar, action: @escaping @MainActor () -> Void) {
        self.defaults = defaults
        self.registrar = registrar
        self.action = action
        enabled = defaults.object(forKey: Self.enabledKey) as? Bool ?? true
        combo = Self.read(defaults) ?? .standard
    }

    // start takes the shortcut when the switch is on.
    public func start() { apply() }

    // reread reads the switch and the keys from defaults again, such as after a Reset removed them,
    // and takes or gives back the shortcut to match.
    public func reread() {
        enabled = defaults.object(forKey: Self.enabledKey) as? Bool ?? true
        combo = Self.read(defaults) ?? .standard
        apply()
    }

    // setEnabled turns the shortcut on or off and keeps the choice.
    public func setEnabled(_ on: Bool) {
        enabled = on
        defaults.set(on, forKey: Self.enabledKey)
        apply()
    }

    // set makes picked the shortcut and keeps it. A shortcut with no Control, Option, or Command is
    // refused with a note, and the old one stays.
    @discardableResult
    public func set(_ picked: KeyCombo) -> Bool {
        guard picked.allowed else {
            note = "Use Control, Option, or Command with the key, so typing in other apps still works."
            apply(keepNote: true)
            return false
        }
        combo = picked
        defaults.set(["code": Int(picked.keyCode), "modifiers": picked.modifiers.rawValue, "key": picked.key],
                     forKey: Self.comboKey)
        apply()
        return true
    }

    // pause gives the shortcut back while a new one is picked, so pressing the old one is heard by
    // the picker instead of opening the owl.
    public func pause() { registrar.unregister() }

    // resume takes the shortcut again after a pick was canceled.
    public func resume() { apply() }

    // apply takes or gives back the shortcut to match the switch.
    private func apply(keepNote: Bool = false) {
        if !keepNote { note = nil }
        guard enabled else {
            registrar.unregister()
            return
        }
        if !registrar.register(combo, action: action), !keepNote {
            note = "Another app is using \(combo.display). Pick another shortcut."
        }
    }

    // read is the shortcut kept in defaults, nil when none is kept or it cannot be read.
    static func read(_ defaults: UserDefaults) -> KeyCombo? {
        guard let kept = defaults.dictionary(forKey: comboKey),
              let code = kept["code"] as? Int, let raw = kept["modifiers"] as? Int,
              let key = kept["key"] as? String, !key.isEmpty, code >= 0 else { return nil }
        let combo = KeyCombo(keyCode: UInt32(code), modifiers: KeyCombo.Modifiers(rawValue: raw), key: key)
        return combo.allowed ? combo : nil
    }
}
