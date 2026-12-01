import SwiftUI
import WhoToAskKit

// EmptySection is a section's page when the index holds none of what it lists, by section 11.2
// of the window's design note: the section's symbol, one sentence, and a link, 40 under the top
// of the page and on the grid's leading edge. Nothing is centered.
struct EmptySection: View {
    // symbol is the section's SF Symbol.
    let symbol: String
    // sentence says what is missing and where it comes from.
    let sentence: String
    // link names where to go.
    let link: String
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
                .padding(.top, 12)
            Button(link, action: action)
                .buttonStyle(.plain)
                .font(.system(size: 13))
                .foregroundStyle(Palette.link.swiftUI)
                .underline()
                .pointerStyle(.link)
                .padding(.top, 4)
        }
        .padding(.horizontal, 24)
        .padding(.top, 40)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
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
            Button("Retry", action: retry)
                .controlSize(.small)
                .padding(.top, 8)
        }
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
        .frame(maxWidth: 900, alignment: .leading)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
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
