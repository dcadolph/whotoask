import WhoToAskKit
import SwiftUI

// PersonView shows everything the index has on record for one person, with a way back to the results.
struct PersonView: View {
    // person is the person shown.
    let person: PersonDetail
    // model opens links, goes back, and says when a link would not open.
    @ObservedObject var model: SearchModel
    // backTitle names where the back button goes.
    var backTitle = "Results"

    // body lays out the name, role, manager, topics, links, and what the record shows resting on
    // the person. The channels the person has posted in show on the user's own record only.
    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button { model.back() } label: { Label(backTitle, systemImage: "chevron.left") }
                .buttonStyle(.link)
            NameText(name: person.name, deactivated: person.isDeactivated).font(.title3.weight(.semibold))
            if !person.role.isEmpty {
                RoleText(line: person.role, deactivated: person.isDeactivated)
            }
            if let email = person.email {
                Text(email).font(.caption).textSelection(.enabled)
            }
            if let manager = person.manager {
                Field(label: "Manager", value: manager.name)
            }
            if let topics = person.topics, !topics.isEmpty {
                Field(label: "On record for", value: topics.prefix(8).joined(separator: ", "))
            }
            let channels = model.ownChannels(person)
            if !channels.isEmpty {
                Field(label: "You have posted in", value: channels.map { "#\($0)" }.joined(separator: ", "))
            }
            ForEach(SearchModel.contactLinks(person.links ?? [], deactivated: person.isDeactivated),
                    id: \.self) { link in
                Button(Self.title(link)) { model.openLink(link) }
            }
            if let risk = model.risk {
                RiskSection(risk: risk)
            }
            if let message = model.message {
                Text(message).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    // title names the app a link opens.
    static func title(_ link: String) -> String {
        link.hasPrefix("slack:") ? "Message in Slack" : "Open \(URL(string: link)?.scheme ?? "link")"
    }
}

// RiskSection shows what `whotoask risk PERSON` prints: the subjects resting on the person alone,
// the subjects they lead with who else is on record for each, and the use notice under them.
// Subjects and names are alphabetical, and nothing stands beside a name.
struct RiskSection: View {
    // risk is what the record shows resting on the person.
    let risk: PersonRisk

    // body draws the risk view's lines under a divider.
    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Divider().padding(.bottom, 4)
            ForEach(Array(risk.lines.enumerated()), id: \.offset) { _, line in
                Self.text(line).fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    // text sets line: a heading as a field label is set, an entry as a field value, and the
    // notice small and gray with room above it.
    static func text(_ line: PersonRisk.Line) -> some View {
        switch line.kind {
        case .heading:
            Text(line.text).font(.caption).foregroundStyle(.secondary).padding(.top, 4)
        case .entry:
            Text(line.text).font(.callout).foregroundStyle(.primary).padding(.top, 0)
        case .notice:
            Text(line.text).font(.caption).foregroundStyle(.secondary).padding(.top, 6)
        }
    }
}

// Field is one labeled line of a person's detail.
struct Field: View {
    // label names the line.
    let label: String
    // value is the line's text.
    let value: String

    // body shows the label above the value.
    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(label).font(.caption).foregroundStyle(.secondary)
            Text(value).font(.callout).fixedSize(horizontal: false, vertical: true)
        }
    }
}
