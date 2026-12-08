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
    // bandPrompt is the empty question's placeholder on the band.
    case bandPrompt
    // setUp is the mark of a set-up source in Settings.
    case setUp
    // needs is the mark of a source that needs something, and the note glyph.
    case needs

    // id names the token.
    public var id: String { rawValue }
}

extension ThemeToken {
    // init names the token a Palette color reads under a theme. The three colors Palette keeps
    // twice read the token they fold into: chipFill as pane, accent as link, and main as main.
    // bandPlaceholder reads bandPrompt. A name Palette does not hold gives nil.
    public init?(palette token: Token) {
        switch token.name {
        case "page": self = .page
        case "listPane", "chipFill": self = .pane
        case "behindSidebar": self = .backdrop
        case "fieldFace": self = .field
        case "buttonFace": self = .button
        case "mutedFill": self = .muted
        case "text": self = .text
        case "secondText": self = .secondText
        case "rowRule": self = .rule
        case "controlEdge": self = .edge
        case "link", "accent": self = .link
        case "selection": self = .selection
        case "onSelection": self = .onSelection
        case "mainFill", "main": self = .main
        case "mainLabel": self = .onMain
        case "failure": self = .failure
        case "owlBand": self = .band
        case "bandText": self = .bandText
        case "bandPlaceholder": self = .bandPrompt
        case "setUp": self = .setUp
        case "needs": self = .needs
        default: return nil
        }
    }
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

    // set changes one token's light or dark value, as the editor does, and drops both of its
    // Increase Contrast values so the change shows with Increase Contrast on too. Every other
    // token keeps its own.
    public mutating func set(_ token: ThemeToken, dark: Bool, to value: UInt32) {
        var swatch = self[token]
        if dark {
            swatch.dark = value
        } else {
            swatch.light = value
        }
        swatch.lightHigh = nil
        swatch.darkHigh = nil
        self[token] = swatch
    }

    // value is the hex a Palette color draws in under this theme, for an appearance. A color
    // with no token keeps its Palette value.
    public func value(_ token: Token, dark: Bool, more: Bool) -> UInt32 {
        guard let themed = ThemeToken(palette: token) else { return token.value(dark: dark, more: more) }
        return self[themed].value(dark: dark, more: more)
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
        case .bandPrompt: Swatch(Palette.bandPlaceholder)
        case .setUp: Swatch(light: Palette.setUp.light, dark: Palette.setUp.dark)
        case .needs: Swatch(light: Palette.needs.light, dark: Palette.needs.dark)
        }
    }

    // builtIns lists the themes that ship with the app, Socrates first.
    public static let builtIns: [Theme] = [socrates, moss, tide, dusk, heather]

    // moss is the green built-in, a forest floor with raspberry links and buttons. It sets its own accent.
    public static let moss = Theme(id: "moss", name: "Moss", accent: .theme) { token in
        switch token {
        case .page: Swatch(light: 0xF7FBF3, dark: 0x0E1510)
        case .pane: Swatch(light: 0xE8F1E0, dark: 0x192519)
        case .backdrop: Swatch(light: 0xD8E6CD, dark: 0x253525)
        case .field: Swatch(light: 0xFFFFFF, dark: 0x090F0A)
        case .button: Swatch(light: 0xFFFFFF, dark: 0x1D2B1D)
        case .muted: Swatch(light: 0xC0D3B1, dark: 0x3C533D)
        case .text: Swatch(light: 0x18261A, dark: 0xE6F0E0)
        case .secondText: Swatch(light: 0x3D5240, dark: 0xAEC2A8)
        case .rule: Swatch(light: 0xC0D3B1, dark: 0x3C533D)
        case .edge: Swatch(light: 0x6C8A69, dark: 0x789076)
        case .link: Swatch(light: 0xB0285A, dark: 0xFF8FB1)
        case .selection: Swatch(light: 0x38803C, dark: 0x38803C)
        case .onSelection: Swatch(light: 0xF7FBF3, dark: 0xF7FBF3)
        case .main: Swatch(light: 0xF2789A, dark: 0xF2789A)
        case .onMain: Swatch(light: 0x2A0612, dark: 0x2A0612)
        case .band: Swatch(light: 0x1F3322, dark: 0x1A2C1D)
        case .bandText: Swatch(light: 0xE8F1E0, dark: 0xE8F1E0)
        case .bandPrompt: Swatch(light: 0xC0CBBA, dark: 0xBFCAB9)
        case .failure, .setUp, .needs: shared(token)
        }
    }

    // tide is the teal built-in, cool water with coral links and buttons. It sets its own accent.
    public static let tide = Theme(id: "tide", name: "Tide", accent: .theme) { token in
        switch token {
        case .page: Swatch(light: 0xF3FAFC, dark: 0x0B1418)
        case .pane: Swatch(light: 0xE2F0F4, dark: 0x142329)
        case .backdrop: Swatch(light: 0xCFE4EA, dark: 0x1F3138)
        case .field: Swatch(light: 0xFFFFFF, dark: 0x070E11)
        case .button: Swatch(light: 0xFFFFFF, dark: 0x18292F)
        case .muted: Swatch(light: 0xB3D1DA, dark: 0x37525B)
        case .text: Swatch(light: 0x10242B, dark: 0xE0EEF2)
        case .secondText: Swatch(light: 0x36505A, dark: 0xA5BEC6)
        case .rule: Swatch(light: 0xB3D1DA, dark: 0x37525B)
        case .edge: Swatch(light: 0x5F8792, dark: 0x6F8F99)
        case .link: Swatch(light: 0xB23A1A, dark: 0xFF9E80)
        case .selection: Swatch(light: 0x1A7A96, dark: 0x1A7A96)
        case .onSelection: Swatch(light: 0xF3FAFC, dark: 0xF3FAFC)
        case .main: Swatch(light: 0xFF8A65, dark: 0xFF8A65)
        case .onMain: Swatch(light: 0x2A0E05, dark: 0x2A0E05)
        case .band: Swatch(light: 0x12303A, dark: 0x0F262E)
        case .bandText: Swatch(light: 0xE2F0F4, dark: 0xE2F0F4)
        case .bandPrompt: Swatch(light: 0xB8CACF, dark: 0xB8C8CC)
        case .failure, .setUp, .needs: shared(token)
        }
    }

    // dusk is the blue built-in, an evening sky with yellow links and buttons. It sets its own accent.
    public static let dusk = Theme(id: "dusk", name: "Dusk", accent: .theme) { token in
        switch token {
        case .page: Swatch(light: 0xF7F8FE, dark: 0x0D101C)
        case .pane: Swatch(light: 0xE6E9F8, dark: 0x171C30)
        case .backdrop: Swatch(light: 0xD5DAF1, dark: 0x222944)
        case .field: Swatch(light: 0xFFFFFF, dark: 0x080A14)
        case .button: Swatch(light: 0xFFFFFF, dark: 0x1B2138)
        case .muted: Swatch(light: 0xBCC4E6, dark: 0x384066)
        case .text: Swatch(light: 0x161C36, dark: 0xE6E9F8)
        case .secondText: Swatch(light: 0x3D466E, dark: 0xABB3D6)
        case .rule: Swatch(light: 0xBCC4E6, dark: 0x384066)
        case .edge: Swatch(light: 0x6E79AB, dark: 0x7781AE)
        case .link: Swatch(light: 0x7A5C00, dark: 0xFFD966)
        case .selection: Swatch(light: 0x4B6ACB, dark: 0x4B6ACB)
        case .onSelection: Swatch(light: 0xF7F8FE, dark: 0xF7F8FE)
        case .main: Swatch(light: 0xFFD23F, dark: 0xFFD23F)
        case .onMain: Swatch(light: 0x1F1A00, dark: 0x1F1A00)
        case .band: Swatch(light: 0x1B2247, dark: 0x161C3B)
        case .bandText: Swatch(light: 0xE6E9F8, dark: 0xE6E9F8)
        case .bandPrompt: Swatch(light: 0xBDC1D5, dark: 0xBCC0D2)
        case .failure, .setUp, .needs: shared(token)
        }
    }

    // heather is the plum built-in, moorland in bloom with marigold links and buttons. It sets its own accent.
    public static let heather = Theme(id: "heather", name: "Heather", accent: .theme) { token in
        switch token {
        case .page: Swatch(light: 0xFCF6FD, dark: 0x150D18)
        case .pane: Swatch(light: 0xF3E6F6, dark: 0x23172A)
        case .backdrop: Swatch(light: 0xE8D4EE, dark: 0x32233A)
        case .field: Swatch(light: 0xFFFFFF, dark: 0x0E0810)
        case .button: Swatch(light: 0xFFFFFF, dark: 0x291B30)
        case .muted: Swatch(light: 0xD7BCE0, dark: 0x523A5C)
        case .text: Swatch(light: 0x2A1630, dark: 0xF1E6F4)
        case .secondText: Swatch(light: 0x573D60, dark: 0xC4AFCB)
        case .rule: Swatch(light: 0xD7BCE0, dark: 0x523A5C)
        case .edge: Swatch(light: 0x96709F, dark: 0x9A7DA3)
        case .link: Swatch(light: 0x8A4B00, dark: 0xFFB95C)
        case .selection: Swatch(light: 0x9A4FBA, dark: 0x9A4FBA)
        case .onSelection: Swatch(light: 0xFCF6FD, dark: 0xFCF6FD)
        case .main: Swatch(light: 0xFFA62B, dark: 0xFFA62B)
        case .onMain: Swatch(light: 0x2A1500, dark: 0x2A1500)
        case .band: Swatch(light: 0x351B3D, dark: 0x2B1632)
        case .bandText: Swatch(light: 0xF3E6F6, dark: 0xF3E6F6)
        case .bandPrompt: Swatch(light: 0xCDBDD1, dark: 0xCBBCCF)
        case .failure, .setUp, .needs: shared(token)
        }
    }

    // shared is the failure red and the two state marks every built-in holds, so a failed source
    // and a state mark read the same whatever the theme. The alternates ship light and dark values
    // only, so these carry no Increase Contrast values.
    private static func shared(_ token: ThemeToken) -> Swatch {
        switch token {
        case .failure: Swatch(light: Palette.failure.light, dark: Palette.failure.dark)
        default: socrates[token]
        }
    }
}
