import Foundation
import Testing

@testable import WhoToAskKit

// ThemeFileTests hold the theme file to section 6 of the themes design note: what survives a
// trip through the format, what is ignored, and one refused file for each rule.
struct ThemeFileTests {
    // example is Socrates in the format, as section 6 prints it with bandPrompt added after
    // bandText.
    static let example = #"""
        {
          "format": "whotoask-theme",
          "version": 1,
          "name": "Socrates",
          "accent": "system",
          "colors": {
            "page":         { "light": "#FFFDF9", "dark": "#17100B", "lightHigh": "#FFFFFF", "darkHigh": "#120C08" },
            "pane":         { "light": "#F6ECDC", "dark": "#2A1D14", "lightHigh": "#F6ECDC", "darkHigh": "#2A1D14" },
            "backdrop":     { "light": "#EBDDC8", "dark": "#3A2A1D", "lightHigh": "#EBDDC8", "darkHigh": "#3A2A1D" },
            "field":        { "light": "#FFFFFF", "dark": "#120C08", "lightHigh": "#FFFFFF", "darkHigh": "#120C08" },
            "button":       { "light": "#FFFFFF", "dark": "#2E1C12", "lightHigh": "#FFFFFF", "darkHigh": "#2E1C12" },
            "muted":        { "light": "#D9C3A8", "dark": "#5C4330", "lightHigh": "#D9C3A8", "darkHigh": "#5C4330" },
            "text":         { "light": "#2B1A10", "dark": "#F3E9DC", "lightHigh": "#1A0F08", "darkHigh": "#FFFFFF" },
            "secondText":   { "light": "#574333", "dark": "#C2B09C", "lightHigh": "#3A2316", "darkHigh": "#EBDDC8" },
            "rule":         { "light": "#D9C3A8", "dark": "#5C4330", "lightHigh": "#8F745A", "darkHigh": "#8A7662" },
            "edge":         { "light": "#8F745A", "dark": "#8A7662", "lightHigh": "#574333", "darkHigh": "#C2B09C" },
            "link":         { "light": "#B04E18", "dark": "#F08A3C", "lightHigh": "#7A3F1D", "darkHigh": "#FFD2A6" },
            "selection":    { "light": "#B04E18", "dark": "#B04E18", "lightHigh": "#7A3F1D", "darkHigh": "#7A3F1D" },
            "onSelection":  { "light": "#FFFDF9", "dark": "#FFFDF9", "lightHigh": "#FFFFFF", "darkHigh": "#FFFFFF" },
            "main":         { "light": "#E8742A", "dark": "#E8742A", "lightHigh": "#F08A3C", "darkHigh": "#F08A3C" },
            "onMain":       { "light": "#24150C", "dark": "#24150C", "lightHigh": "#120C08", "darkHigh": "#120C08" },
            "failure":      { "light": "#9C1027", "dark": "#FF8E8E", "lightHigh": "#7A0A1C", "darkHigh": "#FFB3B3" },
            "band":         { "light": "#3A2316", "dark": "#2E1C12", "lightHigh": "#24150C", "darkHigh": "#120C08" },
            "bandText":     { "light": "#F6ECDC", "dark": "#F6ECDC", "lightHigh": "#FFFFFF", "darkHigh": "#FFFFFF" },
            "bandPrompt":   { "light": "#D9C3A8", "dark": "#D9C3A8", "lightHigh": "#EBDDC8", "darkHigh": "#EBDDC8" },
            "setUp":        { "light": "#248A3D", "dark": "#30D158" },
            "needs":        { "light": "#C25A00", "dark": "#FF9230" }
          }
        }
        """#

    // fixture is Socrates' file with one change made to its parsed object.
    static func fixture(_ change: (inout [String: Any]) -> Void) throws -> Data {
        var top = try #require(try JSONSerialization.jsonObject(with: ThemeFile.encode(Theme.socrates)) as? [String: Any])
        change(&top)
        return try JSONSerialization.data(withJSONObject: top)
    }

    // color sets or removes one key of one token in a parsed file.
    static func color(_ top: inout [String: Any], _ token: String, _ key: String?, _ value: Any?) {
        var colors = top["colors"] as? [String: Any] ?? [:]
        if let key {
            var entry = colors[token] as? [String: Any] ?? [:]
            entry[key] = value
            colors[token] = entry
        } else {
            colors[token] = value
        }
        top["colors"] = colors
    }

    // refusal decodes a file and returns the refusal it throws, or nil when it is read.
    static func refusal(_ data: Data) -> ThemeFile.Refusal? {
        do {
            _ = try ThemeFile.decode(data, id: "x")
            return nil
        } catch {
            return error as? ThemeFile.Refusal
        }
    }

    // Test 0: Socrates and Moss survive encode then decode unchanged, with nothing ignored and
    // Socrates as the base.
    @Test func roundTrip() throws {
        for theme in [Theme.socrates, Theme.moss] {
            let decoded = try ThemeFile.decode(ThemeFile.encode(theme), id: theme.id)
            #expect(decoded.theme == theme, "\(theme.id)")
            #expect(decoded.ignored == [], "\(theme.id)")
            #expect(decoded.base == "socrates", "\(theme.id)")
        }
    }

    // Test 1: Socrates encodes to the text section 6 prints, key for key and space for space, and
    // that text decodes to Socrates.
    @Test func example() throws {
        #expect(String(decoding: ThemeFile.encode(Theme.socrates), as: UTF8.self) == Self.example + "\n")
        #expect(try ThemeFile.decode(Data(Self.example.utf8), id: "socrates").theme == Theme.socrates)
    }

    // Test 2: An unknown key at any level is ignored and reported by its path, and the import
    // line names it.
    @Test func unknownKeys() throws {
        let data = try Self.fixture { top in
            top["glow"] = true
            Self.color(&top, "page", "shine", "#000000")
            Self.color(&top, "sparkle", nil, ["light": "#000000"])
        }
        let decoded = try ThemeFile.decode(data, id: "socrates")
        #expect(decoded.theme == Theme.socrates)
        #expect(decoded.ignored == ["colors.page.shine", "colors.sparkle", "glow"])
        #expect(ThemeFile.importLine(name: "Moss", ignored: ["glow"]) == "Imported Moss. Ignored 1 unknown key: glow.")
        #expect(ThemeFile.importLine(name: "Moss 2", ignored: []) == "Imported Moss 2.")
        #expect(ThemeFile.importLine(name: "Tide", ignored: ["a", "b"]) == "Imported Tide. Ignored 2 unknown keys: a, b.")
    }

    // Test 3: Hex reads in either case, the name is trimmed, and base names a built-in or falls
    // back to Socrates. Encode writes a base only when given one.
    @Test func lenient() throws {
        let data = try Self.fixture { top in
            top["name"] = "  Socrates  "
            top["base"] = "moss"
            Self.color(&top, "page", "light", "#fffdf9")
        }
        let decoded = try ThemeFile.decode(data, id: "socrates")
        #expect(decoded.theme == Theme.socrates)
        #expect(decoded.base == "moss")
        let unknown = try Self.fixture { $0["base"] = "nowhere" }
        #expect(try ThemeFile.decode(unknown, id: "x").base == "socrates")
        let based = ThemeFile.encode(Theme.moss, base: "moss")
        #expect(try ThemeFile.decode(based, id: "moss").base == "moss")
        #expect(!String(decoding: ThemeFile.encode(Theme.moss), as: UTF8.self).contains("base"))
    }

    // Test 4: A file with the wrong format, or with no format, is refused by naming format.
    @Test func wrongFormat() throws {
        #expect(Self.refusal(try Self.fixture { $0["format"] = "other-theme" }) == .invalid("format", "must be whotoask-theme"))
        #expect(Self.refusal(try Self.fixture { $0["format"] = nil }) == .missing(["format"]))
        #expect(Self.refusal(Data("[1]".utf8)) == .notObject)
        #expect(Self.refusal(Data([0xFF, 0xFE, 0x7B, 0x7D])) == .notObject)
    }

    // Test 5: Version 2 is refused with the sentence the note gives, and version 0 by naming
    // version.
    @Test func newerVersion() throws {
        let refusal = Self.refusal(try Self.fixture { $0["version"] = 2 })
        #expect(refusal == .newer)
        #expect(refusal?.message == "This theme needs a newer WhoToAsk.")
        #expect(Self.refusal(try Self.fixture { $0["version"] = 0 }) == .invalid("version", "must be 1"))
    }

    // Test 6: A missing token is refused by name, every missing token at once.
    @Test func missingToken() throws {
        let refusal = Self.refusal(try Self.fixture { top in
            Self.color(&top, "needs", nil, nil)
            Self.color(&top, "page", nil, nil)
        })
        #expect(refusal == .missing(["colors.page", "colors.needs"]))
        #expect(refusal?.message == "This theme is missing colors.page, colors.needs.")
        #expect(Self.refusal(try Self.fixture { Self.color(&$0, "page", "dark", nil) }) == .missing(["colors.page.dark"]))
    }

    // Test 7: A color that is not # and six hex digits is refused by naming its key: short form,
    // alpha, a color name, no hash, and a sign.
    @Test func badHex() throws {
        for bad in ["#FFF", "#FFFDF9FF", "red", "FFFDF9", "#+FFDF9", "#FFFDFG"] {
            let refusal = Self.refusal(try Self.fixture { Self.color(&$0, "page", "lightHigh", bad) })
            #expect(refusal == .invalid("colors.page.lightHigh", "must be # and six hex digits"), "\(bad)")
        }
    }

    // Test 8: A value of the wrong type is refused by naming its key, and nothing is coerced.
    @Test func wrongType() throws {
        #expect(Self.refusal(try Self.fixture { $0["version"] = "1" }) == .wrongType("version"))
        #expect(Self.refusal(try Self.fixture { $0["version"] = true }) == .wrongType("version"))
        #expect(Self.refusal(try Self.fixture { $0["version"] = 1.5 }) == .wrongType("version"))
        #expect(Self.refusal(try Self.fixture { $0["accent"] = true }) == .wrongType("accent"))
        #expect(Self.refusal(try Self.fixture { $0["base"] = 3 }) == .wrongType("base"))
        #expect(Self.refusal(try Self.fixture { $0["colors"] = [1] }) == .wrongType("colors"))
        #expect(Self.refusal(try Self.fixture { Self.color(&$0, "text", nil, "#FFFFFF") }) == .wrongType("colors.text"))
        #expect(Self.refusal(try Self.fixture { Self.color(&$0, "text", "dark", 0xFFFFFF) }) == .wrongType("colors.text.dark"))
        #expect(Self.refusal(try Self.fixture { Self.color(&$0, "text", "darkHigh", NSNull()) }) == .wrongType("colors.text.darkHigh"))
        let decimal = Data(String(decoding: ThemeFile.encode(Theme.socrates), as: UTF8.self)
            .replacingOccurrences(of: "\"version\": 1,", with: "\"version\": 1.0,").utf8)
        #expect(Self.refusal(decimal) == .wrongType("version"))
    }

    // Test 9: The name and accent are refused by naming them when out of form.
    @Test func nameAndAccent() throws {
        let rule = "must be 1 to 40 characters with no line breaks"
        #expect(Self.refusal(try Self.fixture { $0["name"] = "   " }) == .invalid("name", rule))
        #expect(Self.refusal(try Self.fixture { $0["name"] = String(repeating: "a", count: 41) }) == .invalid("name", rule))
        #expect(Self.refusal(try Self.fixture { $0["name"] = "Two\nLines" }) == .invalid("name", rule))
        #expect(Self.refusal(try Self.fixture { $0["name"] = "Bell\u{7}" }) == .invalid("name", rule))
        #expect(try ThemeFile.decode(try Self.fixture { $0["name"] = String(repeating: "a", count: 40) }, id: "x").theme.name.count == 40)
        #expect(Self.refusal(try Self.fixture { $0["accent"] = "both" }) == .invalid("accent", "must be system or theme"))
    }

    // Test 10: A file over 65,536 bytes is refused before it is parsed, and one at the limit is
    // read.
    @Test func oversize() throws {
        let text = String(decoding: ThemeFile.encode(Theme.socrates), as: UTF8.self)
        let pad = { (count: Int) in Data(text.replacingOccurrences(of: "{\n", with: "{\n" + String(repeating: " ", count: count), options: .anchored).utf8) }
        let base = Data(text.utf8).count
        // The limit is written out here, not read from ThemeFile, so a changed limit fails.
        let most = 65_536
        let over = pad(most - base + 1)
        #expect(over.count == most + 1)
        #expect(Self.refusal(over) == .tooLarge)
        let limit = pad(most - base)
        #expect(limit.count == most)
        #expect(Self.refusal(limit) == nil)
    }

    // Test 11: A file that fails a pair is refused by naming the pair, its ratio, and its floor, in
    // the editor's plain words, pasted or imported alike.
    @Test func failingPair() throws {
        let refusal = try #require(Self.refusal(try Self.fixture { Self.color(&$0, "link", "light", "#E8742A") }))
        guard case .failing(let results) = refusal else {
            Issue.record("\(refusal)")
            return
        }
        #expect(results.map(\.name) == ["link on page, light", "link on field, light"])
        #expect(refusal.message == "This theme fails the contrast check. Link on Page in light: 2.97 to 1, needs 4.5. "
            + "Link on Field in light: 3.02 to 1, needs 4.5.")
        #expect(refusal.pastedMessage == refusal.message)
    }

    // Test 12: A refusal names five failing pairs in the editor's words and counts the rest, and a
    // failing ratio is never printed at its floor.
    @Test func refusalCount() {
        var theme = Theme.socrates
        theme[.text] = theme[.page]
        let failures = ThemeGuard.failures(theme)
        let message = ThemeFile.Refusal.failing(failures).message
        #expect(failures.count == 24)
        #expect(message.hasPrefix("This theme fails the contrast check. Text on Page in light: 1.00 to 1, needs 4.5. "))
        #expect(message.hasSuffix(" And 19 more."))
        #expect(ThemeFile.ratioText(4.497, limit: 4.5) == "4.49")
        #expect(ThemeFile.ratioText(2.996, limit: 3.0) == "2.99")
        #expect(ThemeFile.ratioText(4.497, limit: 3.0) == "4.50")
        #expect(ThemeFile.ratioText(5.234, limit: 4.5) == "5.23")
    }

    // Test 13: A typed color is six hex digits, either case, with or without a # before them and
    // with spaces around them ignored. Anything else is no color.
    @Test func typedHex() {
        #expect(ThemeFile.typedHex("#1A7A96") == 0x1A7A96)
        #expect(ThemeFile.typedHex("1a7a96") == 0x1A7A96)
        #expect(ThemeFile.typedHex(" #e0fcf6 ") == 0xE0FCF6)
        #expect(ThemeFile.typedHex("ffffff") == 0xFFFFFF)
        for bad in ["", "#", "#1A7A9", "1A7A9", "#1A7A96F", "#1A7A96FF", "##1A7A96", "0x1A7A96", "#GG7A96", "1A 7A96",
                    "#１A7A96"] {
            #expect(ThemeFile.typedHex(bad) == nil, "\(bad)")
        }
    }

    // Test 14: The Socrates example under Themes in docs/APPS.md decodes to Socrates as it ships,
    // all 21 colors and every Increase Contrast value, with no unknown key.
    @Test func docExample() throws {
        let file = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent().deletingLastPathComponent().appendingPathComponent("docs/APPS.md")
        let doc = try String(contentsOf: file, encoding: .utf8)
        let section = try #require(doc.range(of: "### Themes"))
        let open = try #require(doc.range(of: "```json\n", range: section.upperBound..<doc.endIndex))
        let close = try #require(doc.range(of: "```", range: open.upperBound..<doc.endIndex))
        let example = String(doc[open.upperBound..<close.lowerBound])
        #expect(example.contains("\"bandPrompt\""))
        let decoded = try ThemeFile.decode(Data(example.utf8), id: "socrates")
        #expect(decoded.theme == Theme.socrates)
        #expect(decoded.base == "socrates")
        #expect(decoded.ignored == [])
    }
}
