import SwiftUI
import WhoToAskKit

// PersonPage is the person page of the main window: the name, the role, the facts, and what the
// record shows resting on the person, on tracks A and B of section 9.7 of the window's design
// note. Subjects are text until the Subjects page lands and can open them.
struct PersonPage: View {
    // person is the person shown.
    let person: PersonDetail
    // risk is what the record shows resting on the person, nil while it loads.
    let risk: PersonRisk?
    // model opens the contact link.
    let model: SearchModel
    // openPerson opens another person's page, such as the manager's.
    var openPerson: (String) -> Void = { _ in }
    // failed are the sources that failed their last run.
    var failed: [String] = []
    // openSettings opens where a failed source's link goes.
    var openSettings: () -> Void = {}

    // width is the width the page is given.
    @State private var width = PageGrid.Kind.listPane.standard

    // grid is the page's grid at its width.
    private var grid: PageGrid { PageGrid(.listPane, width: width) }

    // trackA is the width of the first track.
    private var trackA: CGFloat { grid.a }

    // body stacks the parts from the title down inside the content block, which fills the page.
    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                Text(person.name)
                    .font(.system(size: 26, weight: .bold, design: .serif))
                    .tracking(-0.3)
                    .lineHeight(.exact(points: 32))
                    .foregroundStyle(Palette.text.swiftUI)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
                    .accessibilityAddTraits(.isHeader)
                roleLine.padding(.top, 4)
                if let email = person.email, !email.isEmpty {
                    Text(email)
                        .font(.system(size: 13))
                        .foregroundStyle(Palette.secondText.swiftUI)
                        .textSelection(.enabled)
                }
                FailedSourceNote(sources: failed, open: openSettings)
                facts.padding(.top, 16)
                table.padding(.top, 16)
                Text(PersonRisk.notice)
                    .font(.system(size: 11))
                    .foregroundStyle(Palette.secondText.swiftUI)
                    .fixedSize(horizontal: false, vertical: true)
                    .measured()
                    .padding(.top, 16)
            }
            .padding(.horizontal, 24)
            .padding(.top, 16)
            .padding(.bottom, 24)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .background(Palette.page.swiftUI)
        .overlay(alignment: .leading) { Palette.rowRule.swiftUI.frame(width: 1).ignoresSafeArea() }
        .grid(grid, width: $width)
    }

    // roleLine is the title and team in second text, led by "Account closed." for a closed account.
    private var roleLine: some View {
        HStack(spacing: 4) {
            if person.isDeactivated {
                Text("Account closed.").fontWeight(.semibold).foregroundStyle(Palette.text.swiftUI)
            }
            let role = [person.title, person.team].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", ")
            if !role.isEmpty {
                Text(role).foregroundStyle(Palette.secondText.swiftUI)
            }
        }
        .font(.system(size: 13))
    }

    // facts is the row of the manager and contact on A and the subjects on record on B.
    private var facts: some View {
        HStack(alignment: .top, spacing: 12) {
            VStack(alignment: .leading, spacing: 12) {
                pair("Manager") {
                    if let manager = person.manager, let id = manager.id {
                        Button { openPerson(id) } label: {
                            HStack(spacing: 4) {
                                Text(manager.name).foregroundStyle(Palette.text.swiftUI)
                                Image(systemName: "chevron.right").font(.system(size: 10))
                                    .foregroundStyle(Palette.secondText.swiftUI)
                                    .accessibilityHidden(true)
                            }
                        }
                        .buttonStyle(.plain)
                        .pointerStyle(.link)
                        .help("Open \(manager.name)'s page")
                    } else if let manager = person.manager {
                        Text(manager.name).foregroundStyle(Palette.text.swiftUI)
                    } else {
                        Text("None on record").foregroundStyle(Palette.secondText.swiftUI)
                    }
                }
                pair("Contact") { contact }
            }
            .frame(width: trackA, alignment: .leading)
            pair("On record for") {
                let topics = person.topics ?? []
                Text(topics.isEmpty ? "No subject on record" : topics.joined(separator: ", "))
                    .foregroundStyle(topics.isEmpty ? Palette.secondText.swiftUI : Palette.text.swiftUI)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    // contact is the link that opens a conversation, or why there is none.
    @ViewBuilder private var contact: some View {
        let links = SearchModel.contactLinks(person.links ?? [], deactivated: person.isDeactivated)
        if person.isDeactivated {
            Text("None. The account is closed.").foregroundStyle(Palette.text.swiftUI)
        } else if let link = links.first {
            Button(Self.title(link)) { model.openLink(link) }
                .buttonStyle(.plain)
                .foregroundStyle(Palette.link.swiftUI)
                .pointerStyle(.link)
        } else {
            Text("No link on record").foregroundStyle(Palette.secondText.swiftUI)
        }
    }

    // title names the app a link opens.
    static func title(_ link: String) -> String {
        link.hasPrefix("slack:") ? "Message in Slack" : "Open \(URL(string: link)?.scheme ?? "link")"
    }

    // pair is a label in 11 semibold second text over its value in 13.
    private func pair<V: View>(_ label: String, @ViewBuilder _ value: () -> V) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(label)
                .font(.system(size: 11, weight: .semibold))
                .foregroundStyle(Palette.secondText.swiftUI)
                .accessibilityAddTraits(.isHeader)
            value().font(.system(size: 13))
        }
    }

    // table is the column head, then the subjects the person alone holds and the ones they lead
    // with others, or one row saying they lead nothing.
    @ViewBuilder private var table: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 12) {
                head("Subject").frame(width: trackA, alignment: .leading)
                head("Also on record, by name").frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(.top, 8)
            .padding(.bottom, 7)
            .overlay(alignment: .bottom) { Palette.controlEdge.swiftUI.frame(height: 1) }
            if let risk {
                if risk.isEmpty {
                    row(PersonRisk.nothing, nil, second: true)
                } else {
                    if !risk.sole.isEmpty {
                        group(PersonRisk.soleHeading)
                        ForEach(risk.sole, id: \.self) { row($0, "Nobody else", second: false) }
                    }
                    if !risk.led.isEmpty {
                        group(PersonRisk.ledHeading)
                        ForEach(risk.led) { row($0.subject, $0.names, second: false) }
                    }
                }
            } else {
                row("Reading the record…", nil, second: true)
            }
        }
    }

    // head is one column head label.
    private func head(_ text: String) -> some View {
        Text(text)
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(Palette.secondText.swiftUI)
            .accessibilityAddTraits(.isHeader)
    }

    // group is a group label row inside the table.
    private func group(_ text: String) -> some View {
        head(text)
            .frame(maxWidth: .infinity, minHeight: 16, alignment: .leading)
            .padding(.vertical, 6)
            .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
            .padding(.bottom, 1)
    }

    // row is one ruled row: a subject on A and its others on B. "Nobody else" is second text.
    private func row(_ a: String, _ b: String?, second: Bool) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(a)
                .foregroundStyle(second ? Palette.secondText.swiftUI : Palette.text.swiftUI)
                .frame(width: b == nil ? nil : trackA, alignment: .leading)
                .frame(maxWidth: b == nil ? .infinity : nil, alignment: .leading)
            if let b {
                Text(b)
                    .foregroundStyle(b == "Nobody else" ? Palette.secondText.swiftUI : Palette.text.swiftUI)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .font(.system(size: 13))
        .frame(minHeight: 16)
        .padding(.vertical, 6)
        .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
        .padding(.bottom, 1)
    }
}
