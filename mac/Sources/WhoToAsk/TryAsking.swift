import SwiftUI
import WhoToAskKit

// TryAsking is the row of example questions Home and Search show while the sample company is
// loaded. Each is a button that asks it, and one that does not fit starts the next line.
struct TryAsking: View {
    // ask asks a question on Search.
    let ask: (String) -> Void

    // body lays the label and the buttons out in one flow.
    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(SampleAsks.label)
                .font(.system(size: 11, weight: .semibold))
                .foregroundStyle(Palette.secondText.swiftUI)
                .accessibilityAddTraits(.isHeader)
            FlowLayout(spacing: 8, lineSpacing: 8) {
                ForEach(SampleAsks.questions, id: \.self) { question in
                    Button { ask(question) } label: {
                        Text(question)
                            .multilineTextAlignment(.leading)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .accessibilityLabel(SampleAsks.spoken(question))
                }
            }
        }
    }
}
