import AppKit
import WhoToAskKit
import SwiftUI

// PeopleView is the People sheet: the user's own record first, then everyone the index holds,
// sorted by name, with a filter and a button per link that opens a conversation in that person's
// app. The own record opens the person page in the sheet, and is everything this Mac says about
// the user, to the user.
struct PeopleView: View {
    // model loads the people.
    @ObservedObject var model: SettingsModel
    // mine reads the user's own record and shows its person page.
    @StateObject private var mine: SearchModel
    // dismiss closes the sheet.
    @Environment(\.dismiss) private var dismiss
    // filter is the text typed in the filter field.
    @State private var filter = ""
    // failed says which link would not open, nil when none failed.
    @State private var failed: String?
    // picking shows a "This is me" button on every row while the user picks their record.
    @State private var picking = false
    // pick is the person waiting for the user to confirm the pick, nil when none is.
    @State private var pick: ListedPerson?
    // removing asks the user to confirm removing their own record.
    @State private var removing = false

    // init reads the user's own record through the core model holds.
    init(model: SettingsModel) {
        self.model = model
        _mine = StateObject(wrappedValue: SearchModel(core: model.core) { NSWorkspace.shared.open($0) })
    }

    // body lays out the title, the own record or its person page, the filter, and one row per
    // person.
    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .firstTextBaseline) {
                Text("People in the index").font(.headline)
                Text(Count.words(model.people.count, "person", "people")).foregroundStyle(.secondary)
                Spacer()
                Button("Done") { dismiss() }.keyboardShortcut(.defaultAction)
            }
            if let person = mine.detail {
                ScrollView {
                    PersonView(person: person, model: mine, backTitle: "People")
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            } else {
                myRecord
                TextField("Filter by name, title, or team", text: $filter)
                    .textFieldStyle(.roundedBorder)
                if let error = model.peopleError {
                    Text(error).foregroundStyle(.secondary)
                }
                List(model.people.filter { $0.matches(filter) }) { person in
                    row(person)
                }
            }
            if let failed {
                Text(failed).font(.caption).foregroundStyle(.secondary)
            }
        }
        .padding()
        .frame(width: 520, height: 520)
        .task {
            await model.loadPeople()
            await mine.loadMe()
        }
        .confirmationDialog("Remove your record from this index?", isPresented: $removing) {
            Button("Remove Me", role: .destructive) { Task { await removeMe() } }
        } message: {
            Text("This removes you from the index, your conversations, facts, and votes on this Mac, "
                + "and keeps you out of every later index. It cannot be undone.")
        }
        .confirmationDialog(pickTitle, isPresented: picked) {
            Button("This Is Me") { Task { await claim() } }
        } message: {
            Text("You can pick your record once. Only Reset changes it.")
        }
    }

    // myRecord is the row that leads the sheet: who the user is here, how that is known, and what
    // they can do about it.
    @ViewBuilder private var myRecord: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text("My record").font(.caption).foregroundStyle(.secondary)
            if let me = mine.me {
                if me.isTied {
                    HStack(alignment: .firstTextBaseline) {
                        Button(me.name.isEmpty ? me.person : me.name) { Task { await mine.showMe() } }
                            .buttonStyle(.link)
                        Spacer()
                        Button("Remove me from this index") { removing = true }.controlSize(.small)
                    }
                }
                Text(me.line).font(.callout).fixedSize(horizontal: false, vertical: true)
                if !me.isTied && me.canPick {
                    Toggle("Pick my record from the list", isOn: $picking).toggleStyle(.checkbox)
                }
            }
            if let message = mine.message {
                Text(message).font(.caption).foregroundStyle(.secondary)
            }
        }
    }

    // row shows one person's name, role, link buttons, and while picking, a button to pick them.
    private func row(_ person: ListedPerson) -> some View {
        HStack(alignment: .firstTextBaseline) {
            VStack(alignment: .leading, spacing: 2) {
                NameText(name: person.name, deactivated: person.isDeactivated)
                if !person.role.isEmpty {
                    RoleText(line: person.role, deactivated: person.isDeactivated).font(.caption)
                }
            }
            Spacer()
            if picking && mine.me?.canPick == true {
                Button("This is me") { pick = person }.controlSize(.small)
            }
            ForEach(SearchModel.contactLinks(person.links, deactivated: person.isDeactivated), id: \.self) { link in
                Button(PersonView.title(link)) { open(link) }.controlSize(.small)
            }
        }
    }

    // pickTitle asks whether the person waiting to be picked is the user.
    private var pickTitle: String {
        "Is \(pick?.name ?? "this person") your own record?"
    }

    // picked is whether the pick confirmation shows, cleared when it closes.
    private var picked: Binding<Bool> {
        Binding(get: { pick != nil }, set: { if !$0 { pick = nil } })
    }

    // claim picks the person waiting for confirmation as the user's own record.
    private func claim() async {
        guard let person = pick else { return }
        pick = nil
        picking = false
        await mine.claimMe(person.id)
    }

    // removeMe removes the user's own record, then reads the people and the index again so the
    // sheet, the settings, and the search follow.
    private func removeMe() async {
        guard await mine.forgetMe() else { return }
        await model.loadPeople()
        await model.loadStatus()
        await model.onIndexChanged?()
    }

    // open opens link in its own app through the same check the search uses, or says it could not.
    private func open(_ link: String) {
        guard let url = SearchModel.openable(link), NSWorkspace.shared.open(url) else {
            failed = "Could not open \(link)."
            return
        }
        failed = nil
    }
}
