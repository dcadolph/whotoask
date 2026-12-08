import AppKit

// Token is one named color of the main window, with a value for each of the four appearances.
public struct Token: Sendable, Equatable {
    // name is the color's name, as NSColor reports it.
    public let name: String
    // light is the value in the light appearance, as 0xRRGGBB.
    public let light: UInt32
    // dark is the value in the dark appearance.
    public let dark: UInt32
    // lightMore is the value in the light appearance with Increase Contrast on.
    public let lightMore: UInt32
    // darkMore is the value in the dark appearance with Increase Contrast on.
    public let darkMore: UInt32

    // init takes the four values in the order the design note's table lists them.
    public init(_ name: String, _ light: UInt32, _ dark: UInt32, _ lightMore: UInt32, _ darkMore: UInt32) {
        self.name = name
        self.light = light
        self.dark = dark
        self.lightMore = lightMore
        self.darkMore = darkMore
    }

    // value returns the hex for an appearance: dark or light, with or without more contrast.
    public func value(dark isDark: Bool, more: Bool) -> UInt32 {
        switch (isDark, more) {
        case (false, false): light
        case (true, false): dark
        case (false, true): lightMore
        case (true, true): darkMore
        }
    }

    // value returns the hex for an appearance and the system's Increase Contrast setting. An
    // appearance made from a high-contrast name reports the plain name on macOS 27, so the
    // setting is read as well as the name.
    public func value(for appearance: NSAppearance, increaseContrast: Bool) -> UInt32 {
        let match = appearance.bestMatch(from: [
            .aqua, .darkAqua, .accessibilityHighContrastAqua, .accessibilityHighContrastDarkAqua,
        ])
        let isDark = match == .darkAqua || match == .accessibilityHighContrastDarkAqua
        let named = match == .accessibilityHighContrastAqua || match == .accessibilityHighContrastDarkAqua
        return value(dark: isDark, more: named || increaseContrast)
    }

    // color is a dynamic NSColor that picks its value from the appearance it is drawn in and the
    // system's Increase Contrast setting.
    public var color: NSColor {
        let token = self
        return NSColor(name: NSColor.Name(name)) { appearance in
            let more = NSWorkspace.shared.accessibilityDisplayShouldIncreaseContrast
            return Palette.color(token.value(for: appearance, increaseContrast: more))
        }
    }
}

// Palette holds the main window's colors. The values are the table in section 2.1 of the
// window's design note, and the floors its test holds them to are the pairs in section 2.3.
public enum Palette {
    // page is the page column's surface.
    public static let page = Token("page", 0xFFFDF9, 0x17100B, 0xFFFFFF, 0x120C08)
    // listPane is the list pane's surface.
    public static let listPane = Token("listPane", 0xF6ECDC, 0x2A1D14, 0xF6ECDC, 0x2A1D14)
    // behindSidebar is the window background the glass sidebar takes its tone from.
    public static let behindSidebar = Token("behindSidebar", 0xEBDDC8, 0x3A2A1D, 0xEBDDC8, 0x3A2A1D)
    // fieldFace is the inside of a text field.
    public static let fieldFace = Token("fieldFace", 0xFFFFFF, 0x120C08, 0xFFFFFF, 0x120C08)
    // buttonFace is the face of a plain button.
    public static let buttonFace = Token("buttonFace", 0xFFFFFF, 0x2E1C12, 0xFFFFFF, 0x2E1C12)
    // mutedFill marks a current row where rust is not used.
    public static let mutedFill = Token("mutedFill", 0xD9C3A8, 0x5C4330, 0xD9C3A8, 0x5C4330)
    // chipFill is the face of a chip in the area field.
    public static let chipFill = Token("chipFill", 0xF6ECDC, 0x2A1D14, 0xF6ECDC, 0x2A1D14)
    // text is the color of names, reasons, and body text.
    public static let text = Token("text", 0x2B1A10, 0xF3E9DC, 0x1A0F08, 0xFFFFFF)
    // secondText is the color of roles, labels, and captions.
    public static let secondText = Token("secondText", 0x574333, 0xC2B09C, 0x3A2316, 0xEBDDC8)
    // rowRule closes each row of a table.
    public static let rowRule = Token("rowRule", 0xD9C3A8, 0x5C4330, 0x8F745A, 0x8A7662)
    // controlEdge is the edge of a control and the rule under a column head.
    public static let controlEdge = Token("controlEdge", 0x8F745A, 0x8A7662, 0x574333, 0xC2B09C)
    // link is text that opens something.
    public static let link = Token("link", 0xB04E18, 0xF08A3C, 0x7A3F1D, 0xFFD2A6)
    // selection is the list pane row the page shows, in an active window.
    public static let selection = Token("selection", 0xB04E18, 0xB04E18, 0x7A3F1D, 0x7A3F1D)
    // onSelection is the label on the selection fill.
    public static let onSelection = Token("onSelection", 0xFFFDF9, 0xFFFDF9, 0xFFFFFF, 0xFFFFFF)
    // mainFill is the face of a page's one main button.
    public static let mainFill = Token("mainFill", 0xE8742A, 0xE8742A, 0xF08A3C, 0xF08A3C)
    // mainLabel is the label on the main button.
    public static let mainLabel = Token("mainLabel", 0x24150C, 0x24150C, 0x120C08, 0x120C08)
    // failure is the color of a failed source's symbol and word.
    public static let failure = Token("failure", 0x9C1027, 0xFF8E8E, 0x7A0A1C, 0xFFB3B3)
    // owlBand is the band at the top of the owl panel.
    public static let owlBand = Token("owlBand", 0x3A2316, 0x2E1C12, 0x24150C, 0x120C08)
    // bandText is the text on the owl band.
    public static let bandText = Token("bandText", 0xF6ECDC, 0xF6ECDC, 0xFFFFFF, 0xFFFFFF)
    // bandPlaceholder is the placeholder on the owl band.
    public static let bandPlaceholder = Token("bandPlaceholder", 0xD9C3A8, 0xD9C3A8, 0xEBDDC8, 0xEBDDC8)
    // main is the owl's question line and caret.
    public static let main = Token("main", 0xE8742A, 0xE8742A, 0xF08A3C, 0xF08A3C)
    // setUp is the mark of a set-up source in Settings. It has no Increase Contrast values of its
    // own, so those columns repeat the normal ones.
    public static let setUp = Token("setUp", 0x248A3D, 0x30D158, 0x248A3D, 0x30D158)
    // needs is the mark of a source that needs something in Settings, and the note glyph. Like
    // setUp, its Increase Contrast columns repeat the normal ones.
    public static let needs = Token("needs", 0xC25A00, 0xFF9230, 0xC25A00, 0xFF9230)
    // accent is the app's accent color.
    public static let accent = Token("accent", 0xB04E18, 0xF08A3C, 0x7A3F1D, 0xFFD2A6)

    // color turns 0xRRGGBB into an opaque sRGB color.
    public static func color(_ hex: UInt32) -> NSColor {
        NSColor(
            srgbRed: CGFloat((hex >> 16) & 0xFF) / 255,
            green: CGFloat((hex >> 8) & 0xFF) / 255,
            blue: CGFloat(hex & 0xFF) / 255,
            alpha: 1
        )
    }

    // contrast is the WCAG contrast ratio between two opaque colors given as 0xRRGGBB.
    public static func contrast(_ a: UInt32, _ b: UInt32) -> Double {
        let la = luminance(a), lb = luminance(b)
        return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
    }

    // luminance is the WCAG relative luminance of 0xRRGGBB.
    static func luminance(_ hex: UInt32) -> Double {
        func channel(_ shift: UInt32) -> Double {
            let c = Double((hex >> shift) & 0xFF) / 255
            return c <= 0.04045 ? c / 12.92 : pow((c + 0.055) / 1.055, 2.4)
        }
        return 0.2126 * channel(16) + 0.7152 * channel(8) + 0.0722 * channel(0)
    }
}
