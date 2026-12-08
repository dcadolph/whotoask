import Foundation

// ThemeToken is one color a theme sets, in the order the themes design note lists them. The raw
// value is the token's key in a theme file.
public enum ThemeToken: String, CaseIterable, Identifiable, Sendable {
    // page is the page column and the owl panel's answer.
    case page
    // pane is the list pane, and the chips in the area field.
    case pane
    // backdrop is the window ground the glass sidebar takes its tone from.
    case backdrop
    // field is the inside of a text field.
    case field
    // button is the face of a plain button and of a key cap.
    case button
    // muted is the current row where the selection color is not used, and the picked row of an
    // inactive window.
    case muted
    // text is the color of names, reasons, and body text.
    case text
    // secondText is the color of roles, labels, and captions.
    case secondText
    // rule is the line that closes a table row.
    case rule
    // edge is the edge of a control and the rule under a column head.
    case edge
    // link is text that opens something.
    case link
    // selection is the picked row of the list pane.
    case selection
    // onSelection is the text on selection.
    case onSelection
    // main is a page's one main button, and the owl's question line and caret.
    case main
    // onMain is the text on main.
    case onMain
    // failure is the symbol and word of a failed source.
    case failure
    // band is the band at the top of the owl panel.
    case band
    // bandText is the text on the band.
    case bandText
    // setUp is the mark of a set-up source in Settings.
    case setUp
    // needs is the mark of a source that needs something, and the note glyph.
    case needs

    // id names the token.
    public var id: String { rawValue }
}

// ThemeAccent says whose accent tints a theme's switches, default buttons, and Settings' picked row.
public enum ThemeAccent: String, Sendable, Equatable {
    // system follows the accent the person picked in System Settings.
    case system
    // theme tints them with the theme's own selection color.
    case theme
}

// Swatch is one token's colors in a theme: a light and a dark value, each with an optional
// Increase Contrast value that falls back to it when absent.
public struct Swatch: Sendable, Equatable {
    // light is the value in the light appearance, as 0xRRGGBB.
    public var light: UInt32
    // dark is the value in the dark appearance.
    public var dark: UInt32
    // lightHigh is the value in the light appearance with Increase Contrast on, if the theme sets one.
    public var lightHigh: UInt32?
    // darkHigh is the value in the dark appearance with Increase Contrast on, if the theme sets one.
    public var darkHigh: UInt32?

    // init takes the two values a swatch needs and the two Increase Contrast values it may carry.
    public init(light: UInt32, dark: UInt32, lightHigh: UInt32? = nil, darkHigh: UInt32? = nil) {
        self.light = light
        self.dark = dark
        self.lightHigh = lightHigh
        self.darkHigh = darkHigh
    }

    // init takes all four values of a palette token.
    public init(_ token: Token) {
        self.init(light: token.light, dark: token.dark, lightHigh: token.lightMore, darkHigh: token.darkMore)
    }

    // value returns the hex for an appearance: dark or light, with or without more contrast. An
    // absent Increase Contrast value gives the normal one.
    public func value(dark isDark: Bool, more: Bool) -> UInt32 {
        switch (isDark, more) {
        case (false, false): light
        case (true, false): dark
        case (false, true): lightHigh ?? light
        case (true, true): darkHigh ?? dark
        }
    }
}

// Theme is a named set of colors, one swatch for every token, and the accent it follows.
public struct Theme: Sendable, Equatable, Identifiable {
    // id is the theme's stable name: a built-in's word, or a custom theme's UUID.
    public var id: String
    // name is the theme's name as the person reads it.
    public var name: String
    // accent says whether the theme follows the system accent or sets its own.
    public var accent: ThemeAccent
    // swatches holds one swatch per token, in the order of ThemeToken.allCases.
    private var swatches: [Swatch]

    // init builds a theme with a swatch for every token, so no theme can lack one.
    public init(id: String, name: String, accent: ThemeAccent, colors: (ThemeToken) -> Swatch) {
        self.id = id
        self.name = name
        self.accent = accent
        swatches = ThemeToken.allCases.map(colors)
    }

    // subscript reads or replaces the swatch of one token.
    public subscript(token: ThemeToken) -> Swatch {
        get { swatches[Self.index(token)] }
        set { swatches[Self.index(token)] = newValue }
    }

    // index is a token's place in swatches.
    private static func index(_ token: ThemeToken) -> Int {
        ThemeToken.allCases.firstIndex(of: token)!
    }

    // socrates is the default theme: Palette as it stands, built from its statics so the two
    // cannot drift. It follows the system accent. Its state marks carry no Increase Contrast
    // values, as the theme file writes them.
    public static let socrates = Theme(id: "socrates", name: "Socrates", accent: .system) { token in
        switch token {
        case .page: Swatch(Palette.page)
        case .pane: Swatch(Palette.listPane)
        case .backdrop: Swatch(Palette.behindSidebar)
        case .field: Swatch(Palette.fieldFace)
        case .button: Swatch(Palette.buttonFace)
        case .muted: Swatch(Palette.mutedFill)
        case .text: Swatch(Palette.text)
        case .secondText: Swatch(Palette.secondText)
        case .rule: Swatch(Palette.rowRule)
        case .edge: Swatch(Palette.controlEdge)
        case .link: Swatch(Palette.link)
        case .selection: Swatch(Palette.selection)
        case .onSelection: Swatch(Palette.onSelection)
        case .main: Swatch(Palette.mainFill)
        case .onMain: Swatch(Palette.mainLabel)
        case .failure: Swatch(Palette.failure)
        case .band: Swatch(Palette.owlBand)
        case .bandText: Swatch(Palette.bandText)
        case .setUp: Swatch(light: Palette.setUp.light, dark: Palette.setUp.dark)
        case .needs: Swatch(light: Palette.needs.light, dark: Palette.needs.dark)
        }
    }
}
