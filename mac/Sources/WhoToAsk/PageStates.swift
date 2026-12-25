import SwiftUI
import WhoToAskKit

// EmptySection is a section's page when the index holds none of what it lists, by section 11.2
// of the window's design note: the section's symbol, one sentence, and a link, 40 under the top
// of the page and on the grid's leading edge. Nothing is centered. It asks for no height of its
// own, as every page on the grid does, so it never pushes the sidebar out of the window.
struct EmptySection: View {
    // symbol is the section's SF Symbol.
    let symbol: String
    // sentence says what is missing and where it comes from.
    let sentence: String
    // link names where to go.
    let link: String
    // plain draws the link as a plain button, as the Pages section's New Page… is.
    var plain = false
    // action opens where the link goes.
    let action: () -> Void

    // body stacks the symbol, the sentence, and the link.
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Image(systemName: symbol)
                .font(.system(size: 28))
                .foregroundStyle(Palette.secondText.swiftUI)
                .accessibilityHidden(true)
            Text(sentence)
                .font(.system(size: 13))
                .foregroundStyle(Palette.text.swiftUI)
                .fixedSize(horizontal: false, vertical: true)
                .measured()
                .padding(.top, 12)
            if plain {
                Button(link, action: action)
                    .buttonStyle(PlainFaceButton())
                    .padding(.top, 12)
            } else {
                Button(link, action: action)
                    .buttonStyle(.plain)
                    .font(.system(size: 13))
                    .foregroundStyle(Palette.link.swiftUI)
                    .underline()
                    .pointerStyle(.link)
                    .padding(.top, 4)
            }
        }
        .padding(.horizontal, 24)
        .padding(.top, 40)
        .frame(maxWidth: .infinity, minHeight: 0, maxHeight: .infinity, alignment: .topLeading)
        .background(Palette.page.swiftUI)
    }
}

// FailedLines are the lines of section 11.4 that stand where a page's content would be when a
// call to the core failed: the failure symbol and words in crimson, the error under them, and a
// small Retry.
struct FailedLines: View {
    // error is the core's error as a sentence.
    let error: String
    // retry reads again.
    let retry: () -> Void

    // body stacks the failure line, the error, and Retry.
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 4) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.system(size: 12))
                    .accessibilityHidden(true)
                Text("Reading the index failed.").font(.system(size: 13, weight: .semibold))
            }
            .foregroundStyle(Palette.failure.swiftUI)
            Text(error)
                .font(.system(size: 12))
                .foregroundStyle(Palette.secondText.swiftUI)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
                .measured()
            Button("Retry", action: retry)
                .controlSize(.small)
                .padding(.top, 8)
        }
    }
}

// ClosedMark sets a role line for one row by section 11.5 of the design note: a closed account's
// line leads with "Account closed" in semibold text color and the rest in second text. The name
// above it keeps full strength, with no strikethrough, fade, or orange.
enum ClosedMark {
    // words sets line at size in theme's colors, with the mark apart when closed.
    static func words(_ line: String, closed: Bool, size: CGFloat, theme: Theme = .socrates) -> AttributedString {
        let parts = Role.split(line, deactivated: closed)
        var rest = AttributedString(parts.rest)
        rest.font = .system(size: size)
        rest.foregroundColor = theme.dynamic(Palette.secondText)
        guard let mark = parts.mark else { return rest }
        var lead = AttributedString(mark)
        lead.font = .system(size: size, weight: .semibold)
        lead.foregroundColor = theme.dynamic(Palette.text)
        return lead + rest
    }
}

// FailedSourceNote is the line of section 11.3 under a page's sub line when sources failed their
// last run: the failure symbol and the sources' names with "failed" in crimson, then what may be
// out of date in text color, and a link to Sources and data, where each failure says why. It shows
// nothing when none failed.
struct FailedSourceNote: View {
    // sources are the sources that failed, as the core names them.
    let sources: [String]
    // open opens Sources and data.
    let open: () -> Void
    // theme colors the line's words.
    @Environment(\.theme) private var theme

    // link is the link's words.
    static let link = "Open Sources and data"
    // target is the URL the link carries, caught before it leaves the app.
    static let target = URL(string: "whotoask-window:sources")!

    // body is the symbol and one text that wraps, with the link inside it.
    var body: some View {
        if let line = FailedSourceLine(sources) {
            HStack(alignment: .firstTextBaseline, spacing: 4) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.system(size: 12))
                    .foregroundStyle(Palette.failure.swiftUI)
                    .accessibilityHidden(true)
                Text(Self.words(line, theme: theme))
                    .fixedSize(horizontal: false, vertical: true)
                    .environment(\.openURL, OpenURLAction { _ in
                        open()
                        return .handled
                    })
            }
            .measured()
            .padding(.top, 8)
        }
    }

    // words sets the line's parts in theme's colors and their weights, with the link underlined.
    static func words(_ line: FailedSourceLine, theme: Theme = .socrates) -> AttributedString {
        var lead = AttributedString(line.lead)
        lead.font = .system(size: 13, weight: .semibold)
        lead.foregroundColor = theme.dynamic(Palette.failure)
        var rest = AttributedString(" \(line.rest) ")
        rest.font = .system(size: 13)
        rest.foregroundColor = theme.dynamic(Palette.text)
        var link = AttributedString(Self.link)
        link.font = .system(size: 13)
        link.foregroundColor = theme.dynamic(Palette.link)
        link.underlineStyle = .single
        link.link = target
        return lead + rest + link
    }
}

// FailedRead is a whole page that holds only the failed read's lines.
struct FailedRead: View {
    // error is the core's error as a sentence.
    let error: String
    // retry reads again.
    let retry: () -> Void

    // body places the lines at the top of the page.
    var body: some View {
        FailedLines(error: error, retry: retry)
            .padding(.horizontal, 24)
            .padding(.top, 16)
            .frame(maxWidth: .infinity, minHeight: 0, maxHeight: .infinity, alignment: .topLeading)
            .background(Palette.page.swiftUI)
    }
}

// LateSpinner is a small spinner that shows only once 300 ms have passed, so a fast read never
// flashes one, by section 11.1.
struct LateSpinner: View {
    // shown says the wait has passed.
    @State private var shown = false

    // body is the spinner once the wait has passed, and empty space before.
    var body: some View {
        ProgressView()
            .controlSize(.small)
            .opacity(shown ? 1 : 0)
            .accessibilityLabel("Loading")
            .accessibilityHidden(!shown)
            .task {
                try? await Task.sleep(for: .milliseconds(300))
                shown = true
            }
    }
}

// HeldPage keeps the page last read up for a moment after the list moves on, so a quick read never
// flashes, then gives way to the loading page until the new one is in. It takes no click meanwhile,
// and the window drops what its links ask for, so nobody acts on the page before. It is not disabled,
// since that would dim it.
struct HeldPage<Page: View>: View {
    // late says the page shown is not the one asked for.
    let late: Bool
    // shown names what the page shows, so each page is held for its own moment.
    let shown: String
    // hold is how long the page before stays up.
    var hold = Duration.milliseconds(300)
    // page is the page last read.
    @ViewBuilder let page: () -> Page
    // overdue is what the page showed when its moment ran out, nil before it does.
    @State private var overdue: String?

    // body is the page, the page held still, or the loading page.
    var body: some View {
        Group {
            if late && overdue == shown {
                LoadingPage()
            } else {
                page().allowsHitTesting(!late)
            }
        }
        .task(id: late ? shown : nil) {
            overdue = nil
            guard late else { return }
            try? await Task.sleep(for: hold)
            if !Task.isCancelled { overdue = shown }
        }
    }
}

// LoadingPage is a page with nothing to show yet: the page color, and the late spinner where the
// title's first line would start.
struct LoadingPage: View {
    // body places the spinner on the title line.
    var body: some View {
        LateSpinner()
            .frame(height: 32)
            .padding(.horizontal, 24)
            .padding(.top, 16)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(Palette.page.swiftUI)
    }
}
