import Foundation

// ThemeFile reads and writes a theme as the flat JSON object of section 6 of the themes design
// note. A file is data only: it is decoded from bytes already in hand, nothing in it is fetched,
// opened, or run, and only the keys named here are read.
public enum ThemeFile {
    // format is the value every theme file's format key holds.
    public static let format = "whotoask-theme"
    // version is the newest file version this app reads.
    public static let version = 1
    // maxBytes is the largest file the app reads.
    public static let maxBytes = 65_536
    // maxName is the most characters a theme's name may have after trimming.
    public static let maxName = 40
    // shown is the most failing pairs a refusal names before it gives a count.
    static let shown = 5

    // topKeys are the keys a file's top object may hold, in the order export writes them.
    static let topKeys = ["format", "version", "name", "accent", "base", "colors"]
    // swatchKeys are the keys a token's object may hold, in the order export writes them.
    static let swatchKeys = ["light", "dark", "lightHigh", "darkHigh"]

    // Decoded is a file that passed: the theme, the built-in Reset Colors returns it to, and the
    // unknown keys it ignored.
    public struct Decoded: Sendable, Equatable {
        // theme is the theme the file describes, with the id the caller gave.
        public let theme: Theme
        // base is the id of a built-in. An absent or unknown base is Socrates.
        public let base: String
        // ignored names every unknown key, as a path from the top, in sorted order.
        public let ignored: [String]
    }

    // Refusal says why a file was not read. Nothing from a refused file is kept.
    public enum Refusal: Error, Sendable, Equatable {
        // tooLarge is a file over maxBytes.
        case tooLarge
        // notObject is a file that is not one JSON object in UTF-8.
        case notObject
        // missing names the required keys a file lacks.
        case missing([String])
        // wrongType names a key whose value is not the type the format gives it.
        case wrongType(String)
        // invalid names a key whose value has the right type and a wrong form, and says what
        // the form must be.
        case invalid(String, String)
        // newer is a file written for a later version of the format.
        case newer
        // failing lists the pairs that fall under the contrast guard's floors.
        case failing([ThemeGuard.Result])

        // message is the refusal as one line the person reads.
        public var message: String {
            switch self {
            case .tooLarge:
                "This file is too large to be a theme. A theme file holds at most 65,536 bytes."
            case .notObject:
                "This file is not a theme. A theme file is one JSON object in UTF-8."
            case .missing(let keys):
                "This theme is missing \(keys.joined(separator: ", "))."
            case .wrongType(let key):
                "This theme's \(key) has the wrong type."
            case .invalid(let key, let rule):
                "This theme's \(key) \(rule)."
            case .newer:
                "This theme needs a newer WhoToAsk."
            case .failing(let results):
                (["This theme fails the contrast check."] + ThemeFile.sentences(results)).joined(separator: " ")
            }
        }
    }

    // decode reads a file into a theme with the given id, or throws the first Refusal it meets.
    // The contrast guard runs last.
    public static func decode(_ data: Data, id: String) throws -> Decoded {
        guard data.count <= maxBytes else { throw Refusal.tooLarge }
        guard String(data: data, encoding: .utf8) != nil,
              let top = try? JSONSerialization.jsonObject(with: data) as? [String: Any]
        else { throw Refusal.notObject }
        var ignored = top.keys.filter { !topKeys.contains($0) }

        let format = try string(top, "format")
        guard format == Self.format else { throw Refusal.invalid("format", "must be \(Self.format)") }
        let version = try integer(top, "version")
        guard version <= Self.version else { throw Refusal.newer }
        guard version == Self.version else { throw Refusal.invalid("version", "must be \(Self.version)") }

        guard let name = cleanName(try string(top, "name")) else {
            throw Refusal.invalid("name", "must be 1 to \(maxName) characters with no line breaks")
        }
        guard let accent = ThemeAccent(rawValue: try string(top, "accent")) else {
            throw Refusal.invalid("accent", "must be system or theme")
        }
        var base = Theme.socrates.id
        if top["base"] != nil {
            let named = try string(top, "base")
            if Theme.builtIns.contains(where: { $0.id == named }) { base = named }
        }

        guard let rawColors = top["colors"] else { throw Refusal.missing(["colors"]) }
        guard let colors = rawColors as? [String: Any] else { throw Refusal.wrongType("colors") }
        let tokens = ThemeToken.allCases.map(\.rawValue)
        ignored += colors.keys.filter { !tokens.contains($0) }.map { "colors.\($0)" }
        let absent = tokens.filter { colors[$0] == nil }
        guard absent.isEmpty else { throw Refusal.missing(absent.map { "colors.\($0)" }) }
        var swatches: [ThemeToken: Swatch] = [:]
        for token in ThemeToken.allCases {
            let path = "colors.\(token.rawValue)"
            guard let entry = colors[token.rawValue] as? [String: Any] else { throw Refusal.wrongType(path) }
            ignored += entry.keys.filter { !swatchKeys.contains($0) }.map { "\(path).\($0)" }
            swatches[token] = Swatch(
                light: try hex(entry, "light", path),
                dark: try hex(entry, "dark", path),
                lightHigh: try optionalHex(entry, "lightHigh", path),
                darkHigh: try optionalHex(entry, "darkHigh", path)
            )
        }

        let theme = Theme(id: id, name: name, accent: accent) { swatches[$0]! }
        let failures = ThemeGuard.failures(theme)
        guard failures.isEmpty else { throw Refusal.failing(failures) }
        return Decoded(theme: theme, base: base, ignored: ignored.sorted())
    }

    // encode writes a theme in the file format: keys in the order of section 6, tokens in the
    // order of section 1, hex in capitals, one token to a line. A base is written only when given.
    public static func encode(_ theme: Theme, base: String? = nil) -> Data {
        var lines = [
            "{",
            "  \"format\": \(quoted(format)),",
            "  \"version\": \(version),",
            "  \"name\": \(quoted(theme.name)),",
            "  \"accent\": \(quoted(theme.accent.rawValue)),",
        ]
        if let base { lines.append("  \"base\": \(quoted(base)),") }
        lines.append("  \"colors\": {")
        for (i, token) in ThemeToken.allCases.enumerated() {
            let swatch = theme[token]
            var parts = ["\"light\": \(hexText(swatch.light))", "\"dark\": \(hexText(swatch.dark))"]
            if let high = swatch.lightHigh { parts.append("\"lightHigh\": \(hexText(high))") }
            if let high = swatch.darkHigh { parts.append("\"darkHigh\": \(hexText(high))") }
            let key = "\"\(token.rawValue)\":".padding(toLength: 16, withPad: " ", startingAt: 0)
            let comma = i == ThemeToken.allCases.count - 1 ? "" : ","
            lines.append("    \(key){ \(parts.joined(separator: ", ")) }\(comma)")
        }
        lines += ["  }", "}", ""]
        return Data(lines.joined(separator: "\n").utf8)
    }

    // cleanName trims a theme's name and returns it when it has 1 to maxName characters and no
    // line break or control character, and nil when it does not.
    public static func cleanName(_ raw: String) -> String? {
        let name = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        let unsafe = CharacterSet.controlCharacters.union(.newlines)
        guard (1...maxName).contains(name.count), !name.unicodeScalars.contains(where: unsafe.contains) else { return nil }
        return name
    }

    // importLine is the line the Appearance tab shows after an import: the name the theme was
    // stored under, and the unknown keys the file held, by name.
    public static func importLine(name: String, ignored: [String]) -> String {
        guard !ignored.isEmpty else { return "Imported \(name)." }
        let noun = ignored.count == 1 ? "key" : "keys"
        return "Imported \(name). Ignored \(ignored.count) unknown \(noun): \(ignored.joined(separator: ", "))."
    }

    // sentences names up to shown failing pairs, e.g. "Link on page, light: 2.97 to 1. Needs
    // 4.5.", then counts the rest.
    static func sentences(_ results: [ThemeGuard.Result]) -> [String] {
        var lines = results.prefix(shown).map { result in
            let name = result.name.prefix(1).uppercased() + result.name.dropFirst()
            return "\(name): \(ratioText(result.ratio, limit: result.limit)) to 1. Needs \(String(format: "%.1f", result.limit))."
        }
        if results.count > shown { lines.append("And \(results.count - shown) more.") }
        return lines
    }

    // ratioText prints a ratio to two decimals. A ratio under its limit is never printed at or
    // over it, so a rounding that would reach the limit rounds down instead.
    static func ratioText(_ ratio: Double, limit: Double) -> String {
        var shown = (ratio * 100).rounded() / 100
        if ratio < limit && shown >= limit { shown = (ratio * 100).rounded(.down) / 100 }
        return String(format: "%.2f", shown)
    }

    // string reads a required string key.
    private static func string(_ object: [String: Any], _ key: String, _ path: String? = nil) throws -> String {
        let name = path.map { "\($0).\(key)" } ?? key
        guard let value = object[key] else { throw Refusal.missing([name]) }
        guard let text = value as? String else { throw Refusal.wrongType(name) }
        return text
    }

    // integer reads a required whole-number key. A boolean or a number written with a fraction
    // or an exponent is the wrong type, since nothing is coerced.
    private static func integer(_ object: [String: Any], _ key: String) throws -> Int {
        guard let value = object[key] else { throw Refusal.missing([key]) }
        guard let number = value as? NSNumber, !(value is String),
              CFGetTypeID(number) != CFBooleanGetTypeID(), !CFNumberIsFloatType(number)
        else { throw Refusal.wrongType(key) }
        return number.intValue
    }

    // typedHex reads a color typed into the Appearance tab: six hex digits, either case, with or
    // without a # before them, and spaces around them ignored. Anything else gives nil.
    public static func typedHex(_ typed: String) -> UInt32? {
        let text = typed.trimmingCharacters(in: .whitespaces)
        let digits = text.hasPrefix("#") ? text.dropFirst() : Substring(text)
        guard digits.count == 6, digits.allSatisfy({ $0.isASCII && $0.isHexDigit }) else { return nil }
        return UInt32(digits, radix: 16)
    }

    // hex reads a required color key: # and six hex digits, either case.
    private static func hex(_ object: [String: Any], _ key: String, _ path: String) throws -> UInt32 {
        let text = try string(object, key, path)
        let digits = text.dropFirst()
        guard text.first == "#", digits.count == 6, digits.allSatisfy({ $0.isASCII && $0.isHexDigit }),
              let value = UInt32(digits, radix: 16)
        else { throw Refusal.invalid("\(path).\(key)", "must be # and six hex digits") }
        return value
    }

    // optionalHex reads a color key that may be absent. Present, it holds the same form as hex.
    private static func optionalHex(_ object: [String: Any], _ key: String, _ path: String) throws -> UInt32? {
        guard object[key] != nil else { return nil }
        return try hex(object, key, path)
    }

    // hexText writes 0xRRGGBB as a quoted #RRGGBB in capitals.
    private static func hexText(_ value: UInt32) -> String {
        "\"#\(String(format: "%06X", value))\""
    }

    // quoted writes a string as a JSON string, escaped as JSON requires.
    private static func quoted(_ text: String) -> String {
        let data = try? JSONSerialization.data(withJSONObject: text, options: [.fragmentsAllowed, .withoutEscapingSlashes])
        return data.flatMap { String(data: $0, encoding: .utf8) } ?? "\"\""
    }
}
