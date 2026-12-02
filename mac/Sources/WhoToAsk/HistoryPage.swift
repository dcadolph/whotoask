import SwiftUI
import WhoToAskKit

// HistoryPage is the History section by section 4.5 of the W9 design note: the questions kept on
// this Mac with when each was asked, the switch that keeps them, and Clear History. It lives in
// the window only. The owl never shows a kept question.
struct HistoryPage: View {
    // history holds the kept questions and the switch.
    @ObservedObject var history: HistoryModel
    // ask opens Search and asks a question.
    let ask: (String) -> Void
    // width is the width the page is given.
    @State private var width = PageGrid.Kind.history.standard
    // clearing shows the Clear History confirmation.
    @State private var clearing = false

    // title is the page's title.
    static let title = "History"
    // sub says what the page holds and what it never keeps.
    static let sub = "Questions asked on this Mac. They never leave it, and a question that names a person is not kept."
    // offLine stands under the sub line while the switch is off.
    static let offLine = "History is off. Nothing is being kept."
    // switchName is the switch's label.
    static let switchName = "Keep history"
    // switchHelp is the switch's tooltip.
    static let switchHelp = "When off, no question is kept"
    // clearButton is the words of the button that clears the list.
    static let clearButton = "Clear History…"
    // clearHelp is that button's tooltip.
    static let clearHelp = "Delete every question kept on this Mac. Asks first"
    // clearTitle is the confirmation's title.
    static let clearTitle = "Clear History?"
    // clearMessage is the confirmation's message.
    static let clearMessage = "This deletes every question kept on this Mac. It cannot be undone."
    // clearAction is the confirmation's destructive button.
    static let clearAction = "Clear History"
    // empty is the table with no question in it.
    static let empty = "No questions yet."
    // removeName is a row's context menu item.
    static let removeName = "Remove from History"

    // body lays the title, the lines, and the controls over the table on the History grid.
    var body: some View {
        let grid = PageGrid(.history, width: width)
        let question = grid.track(from: 0, span: 8)
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0, pinnedViews: .sectionHeaders) {
                HStack(alignment: .center, spacing: 8) {
                    PageTitle(text: Self.title)
                    if !history.read { LateSpinner() }
                }
                Text(Self.sub)
                    .font(.system(size: 13))
                    .foregroundStyle(Palette.secondText.swiftUI)
                    .fixedSize(horizontal: false, vertical: true)
                    .measured()
                    .padding(.top, 4)
                if !history.keep {
                    Text(Self.offLine)
                        .font(.system(size: 13))
                        .foregroundStyle(Palette.text.swiftUI)
                        .frame(minHeight: 16)
                        .padding(.top, 4)
                }
                controls(question: question, time: grid.track(from: 8, span: 4))
                if let error = history.error {
                    FailedLines(error: error) { Task { await history.load() } }.padding(.top, 16)
                }
                Section {
                    rows(question: question)
                } header: {
                    HeadLabel {
                        HStack(spacing: PageGrid.gap) {
                            Text("Question").frame(width: question, alignment: .leading)
                                .accessibilityAddTraits(.isHeader)
                            Text("Asked").frame(maxWidth: .infinity, alignment: .leading)
                                .accessibilityAddTraits(.isHeader)
                        }
                    }
                    .padding(.top, 16)
                }
            }
            .padding(.horizontal, 24)
            .padding(.top, 16)
            .padding(.bottom, 24)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .background(Palette.page.swiftUI)
        .grid(grid, width: $width)
        .task { await history.load() }
        .confirmationDialog(Self.clearTitle, isPresented: $clearing) {
            Button(Self.clearAction, role: .destructive) { Task { await history.clear() } }
        } message: {
            Text(Self.clearMessage)
        }
    }

    // canClear says Clear History can act: there is a row to delete.
    static func canClear(_ rows: Int) -> Bool { rows > 0 }

    // controls are the switch on the question track and Clear History at the time track's
    // trailing edge.
    private func controls(question: CGFloat, time: CGFloat) -> some View {
        HStack(spacing: PageGrid.gap) {
            Toggle(Self.switchName, isOn: $history.keep)
                .toggleStyle(.switch)
                .help(Self.switchHelp)
                .frame(width: question, alignment: .leading)
            Button(Self.clearButton) { clearing = true }
                .buttonStyle(PlainFaceButton())
                .disabled(!Self.canClear(history.entries.count))
                .help(Self.clearHelp)
                .frame(width: time, alignment: .trailing)
        }
        .frame(height: 28)
        .padding(.top, 16)
    }

    // rows lists the kept questions newest first, each a link that asks it on Search, with when it
    // was asked, or says there is none.
    @ViewBuilder private func rows(question: CGFloat) -> some View {
        if history.read && history.error == nil && history.entries.isEmpty {
            EmptyRow(text: Self.empty)
        }
        ForEach(history.entries, id: \.question) { entry in
            HStack(alignment: .firstTextBaseline, spacing: PageGrid.gap) {
                TextLink(text: entry.question) { ask(entry.question) }
                    .multilineTextAlignment(.leading)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(width: question, alignment: .leading)
                Text(HistoryModel.when(entry.at))
                    .foregroundStyle(Palette.secondText.swiftUI)
                    .monospacedDigit()
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .font(.system(size: 13))
            .frame(maxWidth: .infinity, minHeight: 16, alignment: .leading)
            .padding(.vertical, 6)
            .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
            .padding(.bottom, 1)
            .contentShape(Rectangle())
            .contextMenu {
                Button(Self.removeName) { Task { await history.remove(entry.question) } }
            }
        }
    }
}
