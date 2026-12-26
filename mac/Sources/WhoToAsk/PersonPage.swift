import SwiftUI
import WhoToAskKit

// PersonPage is the person page of the main window, on tracks A and B: the org chart facts,
// every subject the person is on record for with who else is, and the people who report to
// them. Nothing stands beside a name, and the page never stacks lines saying what is missing.
struct PersonPage: View {
    // person is the person shown.
    let person: PersonDetail
    // theme colors the link in the row for a person on record for nothing.
    @Environment(\.theme) private var theme
    // risk is every subject the person is on record for, nil while it loads.
    let risk: PersonRisk?
    // openLink opens a contact link in its own app.
    let openLink: (String) -> Void
    // deadLink is the link that was pressed and did not open, nil when none is.
    var deadLink: String?
    // roles maps a person's id to their title and team, for the direct reports' rows.
    var roles: [String: String] = [:]
    // openPerson opens another person's page, such as the manager's.
    var openPerson: (String) -> Void = { _ in }
    // openSubject opens a subject's page.
    var openSubject: (String) -> Void = { _ in }
    // openTeam opens the page of the team with an id.
    var openTeam: (String) -> Void = { _ in }
    // failed are the sources that failed their last run.
    var failed: [String] = []
    // openSources opens Sources and data, where a failed source's link goes.
    var openSources: () -> Void = {}
    // openSettings opens Settings, where the empty row's link goes.
    var openSettings: () -> Void = {}

    // worksOnHead and othersHead head the table of what the person works on.
    static let worksOnHead = "Works on"
    static let othersHead = "Also works on it"
    // reportsHead heads the direct reports' names.
    static let reportsHead = "Direct reports, by name"

    // width is the width the page is given.
    @State private var width = PageGrid.Kind.listPane.standard

    // grid is the page's grid at its width.
    private var grid: PageGrid { PageGrid(.listPane, width: width) }

    // reports are the people who report to the person, empty when there are none.
    private var reports: [CoverPerson] { person.reports ?? [] }

    // body stacks the parts from the title down inside the content block, which fills the page.
    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                PageTitle(text: person.name)
                roleLine.padding(.top, 4)
                FailedSourceNote(sources: failed, open: openSources)
                facts.padding(.top, 16)
                ColumnHead(a: Self.worksOnHead, b: Self.othersHead).padding(.top, 16)
                subjects
                if !reports.isEmpty {
                    ColumnHead(a: Self.reportsHead, b: "Role").padding(.top, 24)
                    MemberRows(people: reports, roles: roles, openPerson: openPerson)
                }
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
        // Another person's page opens at its top.
        .id(person.id)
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

    // facts is the row of the manager over the team on A and the contact on B.
    private var facts: some View {
        HStack(alignment: .top, spacing: PageGrid.gap) {
            VStack(alignment: .leading, spacing: 12) {
                pair("Manager") { manager }
                pair("Team") { team }
            }
            .frame(width: grid.a, alignment: .leading)
            pair("Contact") { contact }
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    // manager is the manager's name in text color with a chevron, which opens their page.
    @ViewBuilder private var manager: some View {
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

    // team is the team's name as a link to its page, or the name alone when the index holds no
    // page for it.
    @ViewBuilder private var team: some View {
        let name = person.team ?? ""
        if name.isEmpty {
            Text("None on record").foregroundStyle(Palette.secondText.swiftUI)
        } else if let id = person.teamId, !id.isEmpty {
            TextLink(text: name, help: "Open \(name)") { openTeam(id) }
        } else {
            Text(name).foregroundStyle(Palette.text.swiftUI)
        }
    }

    // contact is every message link, one per line and Slack first, or the first other link when
    // there is no message link, then the email on its own line. A closed account shows only that
    // it is closed.
    @ViewBuilder private var contact: some View {
        let links = SearchModel.contactLinks(person.links ?? [], deactivated: person.isDeactivated)
        let email = person.email ?? ""
        if person.isDeactivated {
            Text("None. The account is closed.").foregroundStyle(Palette.text.swiftUI)
        } else if links.isEmpty && email.isEmpty {
            Text("None on record").foregroundStyle(Palette.secondText.swiftUI)
        } else {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(Self.shown(links), id: \.self) { link in
                    Button(Self.title(link)) { openLink(link) }
                        .buttonStyle(.plain)
                        .foregroundStyle(Palette.link.swiftUI)
                        .pointerStyle(.link)
                        .frame(minHeight: 16)
                    if deadLink == link { DeadLinkLine(link: link) }
                }
                if !email.isEmpty {
                    EmailLine(email: email).frame(minHeight: 16)
                }
            }
        }
    }

    // shown is the contact links the page lists: every message link, Slack first, or the first
    // other link when there is no message link.
    static func shown(_ links: [String]) -> [String] {
        let messages = MessageLink.messages(links)
        return messages.isEmpty ? Array(links.prefix(1)) : messages
    }

    // title names the app a link opens: "Message in Slack", "Message in Teams", or "Open" and the
    // link's scheme.
    static func title(_ link: String) -> String {
        MessageLink.app(for: link).map { "Message in \($0)" } ?? "Open \(URL(string: link)?.scheme ?? "link")"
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

    // settingsLink is the words of the empty row's link to Settings.
    static let settingsLink = "check the sources in Settings"
    // settingsTarget is the URL that link carries, caught before it leaves the app.
    static let settingsTarget = URL(string: "whotoask-window:settings")!

    // nothingNames is the one row for a person on record for nothing: the likely reason, which
    // for someone with reports is that they manage, and a link to Settings if it seems wrong.
    static func nothingNames(_ name: String, manages: Bool, theme: Theme = .socrates) -> AttributedString {
        let first = name.split(separator: " ").first.map(String.init) ?? name
        let why = manages
            ? "Managers often show up this way, because their team's work carries their reports' names."
            : "New hires often show up this way until their work lands."
        var link = AttributedString(settingsLink)
        link.foregroundColor = theme.dynamic(Palette.link)
        link.underlineStyle = .single
        link.link = settingsTarget
        let lead = "No connected source names \(first) as working on anything. \(why) If that looks wrong, "
        return AttributedString(lead) + link + AttributedString(".")
    }

    // subjects is the three groups of the subjects table, each left out when it holds nothing,
    // or the one row saying the person is on record for none.
    @ViewBuilder private var subjects: some View {
        if let risk {
            if risk.isEmpty {
                EmptyRow(
                    words: Self.nothingNames(person.name, manages: !reports.isEmpty, theme: theme), open: openSettings
                )
            }
            if !risk.sole.isEmpty {
                GroupRow(text: PersonRisk.soleHeading)
                ForEach(risk.sole, id: \.self) { row($0, others: "") }
            }
            if !risk.led.isEmpty {
                GroupRow(text: PersonRisk.ledHeading)
                ForEach(risk.led) { row($0.subject, others: $0.names) }
            }
            if !risk.also.isEmpty {
                GroupRow(text: PersonRisk.alsoHeading)
                ForEach(risk.also) { row($0.subject, others: $0.names) }
            }
        } else {
            EmptyRow(text: "Reading the record…")
        }
    }

    // row is one ruled row: the subject as a link on A, and on B everyone else on record for it,
    // or "Nobody else" in second text when there is nobody.
    private func row(_ subject: String, others: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: PageGrid.gap) {
            TextLink(text: subject, help: "Open \(subject)") { openSubject(subject) }
                .frame(width: grid.a, alignment: .leading)
            Text(others.isEmpty ? "Nobody else" : others)
                .foregroundStyle(others.isEmpty ? Palette.secondText.swiftUI : Palette.text.swiftUI)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .font(.system(size: 13))
        .frame(minHeight: 16)
        .padding(.vertical, 6)
        .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
        .padding(.bottom, 1)
    }
}

// EmailLine is an email, whole and as typed, since people copy it: on one line at 13 points, or at
// 12 or 11 when only that fits, and wrapped at 13 when none does.
struct EmailLine: View {
    // email is the address.
    let email: String

    // sizes are the point sizes tried on one line, largest first.
    static let sizes: [CGFloat] = [13, 12, 11]

    // body is the first size that fits, or the address wrapped.
    var body: some View {
        ViewThatFits(in: .horizontal) {
            ForEach(Self.sizes, id: \.self) { size in
                Text(email).font(.system(size: size)).lineLimit(1)
            }
            Text(email).font(.system(size: Self.sizes[0])).fixedSize(horizontal: false, vertical: true)
        }
        .foregroundStyle(Palette.text.swiftUI)
        .textSelection(.enabled)
    }
}
