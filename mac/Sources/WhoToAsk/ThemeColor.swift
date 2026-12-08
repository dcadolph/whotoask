import AppKit
import SwiftUI
import WhoToAskKit

extension EnvironmentValues {
    // theme is the theme every token resolves through. A view that sets none gets Socrates.
    @Entry var theme: Theme = .socrates
}

// ThemeColor is one Palette color as the theme in the environment draws it. It is a ShapeStyle
// and a View, as Color is, so every place that took a token's Color takes it unchanged. It
// resolves at draw time from the environment's theme, color scheme, and contrast setting, so a
// change of theme redraws it with no view rebuilt.
struct ThemeColor: ShapeStyle, View {
    // token is the Palette color drawn.
    let token: Token
    // amount is the strength the color is drawn at, from zero to one.
    var amount: Double = 1

    // resolve picks the token's value for the environment.
    func resolve(in environment: EnvironmentValues) -> Color {
        environment.theme.color(
            token, dark: environment.colorScheme == .dark, more: environment.colorSchemeContrast == .increased
        ).opacity(amount)
    }

    // opacity is the same color drawn at amount of its strength.
    func opacity(_ amount: Double) -> ThemeColor {
        ThemeColor(token: token, amount: self.amount * amount)
    }

    // body fills the space it is given, as a Color does.
    var body: some View {
        Rectangle().fill(self)
    }
}

extension Theme {
    // color is a token's value in this theme for an appearance, as a fixed color.
    func color(_ token: Token, dark: Bool, more: Bool) -> Color {
        Color(nsColor: Palette.color(value(token, dark: dark, more: more)))
    }

    // dynamic is a token's color in this theme that picks its value from the appearance it is
    // drawn in and the system's Increase Contrast setting, for an attributed string, which takes
    // a plain Color.
    func dynamic(_ token: Token) -> Color {
        let theme = self
        return Color(nsColor: NSColor(name: NSColor.Name(token.name)) { appearance in
            let match = appearance.bestMatch(from: [
                .aqua, .darkAqua, .accessibilityHighContrastAqua, .accessibilityHighContrastDarkAqua,
            ])
            let dark = match == .darkAqua || match == .accessibilityHighContrastDarkAqua
            let more = match == .accessibilityHighContrastAqua || match == .accessibilityHighContrastDarkAqua
                || NSWorkspace.shared.accessibilityDisplayShouldIncreaseContrast
            return Palette.color(theme.value(token, dark: dark, more: more))
        })
    }
}

// Themed puts a store's theme in use in the environment of a scene's root, and tints the scene
// with the theme's selection color when the theme sets its own accent.
struct Themed: ViewModifier {
    // store holds the theme in use.
    @ObservedObject var store: ThemeStore

    // body sets the theme and, for a theme with its own accent, the tint.
    func body(content: Content) -> some View {
        content
            .environment(\.theme, store.current)
            .tint(store.current.accent == .theme ? ThemeColor(token: Palette.selection) : nil)
    }
}

extension View {
    // themed draws the view in store's theme in use.
    func themed(_ store: ThemeStore) -> some View {
        modifier(Themed(store: store))
    }
}
