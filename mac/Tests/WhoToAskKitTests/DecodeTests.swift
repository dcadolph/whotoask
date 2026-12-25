import Foundation
import Testing

@testable import WhoToAskKit

// fixture reads one core answer the Go test TestSwiftFixtures wrote under core/testdata/swift.
func fixture(_ name: String) throws -> String {
    let url = repoRoot.appendingPathComponent("core/testdata/swift/\(name).json")
    return try String(contentsOf: url, encoding: .utf8)
}

// DecodeTests decode every core answer the app reads, so a field the core renames fails here.
struct DecodeTests {
    // ask decodes people and channels with their scores.
    @Test func ask() throws {
        let got: AskAnswer = try Core.decode(fixture("ask"))
        #expect(got.query == "terraform")
        #expect(got.people?.first?.name == "Carol Lee")
        #expect(got.people?.first?.strength == 1)
        #expect(got.channels?.first?.members?.isEmpty == false)
        #expect(got.teams == nil)
    }

    // askTeams decodes the teams of record apart from the people.
    @Test func askTeams() throws {
        let got: AskAnswer = try Core.decode(fixture("ask_teams"))
        #expect(got.people?.map(\.name) == ["Carla Counsel"])
        #expect(got.teams?.map(\.id) == ["codeowners:acme/legal-squad"])
        #expect(got.teams?.first?.name == "@acme/legal-squad")
        #expect(got.teams?.first?.team == nil)
        #expect(got.teams?.first?.strength == 1)
        #expect(got.teams?.first?.reasons?.isEmpty == false)
    }

    // askDeparted decodes the deactivated people apart from the people, each marked, and an
    // active person carries no mark.
    @Test func askDeparted() throws {
        let got: AskAnswer = try Core.decode(fixture("ask_departed"))
        #expect(got.people?.map(\.name) == ["Nora Here"])
        #expect(got.people?.first?.isDeactivated == false)
        #expect(got.departed?.map(\.name) == ["Lena Gone"])
        #expect(got.departed?.first?.isDeactivated == true)
        #expect(got.departed?.first?.role.hasPrefix("Account closed, ") == true)
        #expect(got.people?.first?.role.contains("Account closed") == false)
        let plain: AskAnswer = try Core.decode(fixture("ask"))
        #expect(plain.departed == nil)
        #expect(plain.people?.contains { $0.isDeactivated } == false)
    }

    // askReachable decodes the reachable mark, true for a person with a Slack link and false
    // when the key is absent, as it is for a deactivated person whose only link is Slack.
    @Test func askReachable() throws {
        let got: AskAnswer = try Core.decode(fixture("ask_departed"))
        #expect(got.people?.first?.reachable == true)
        #expect(got.people?.first?.isReachable == true)
        #expect(got.departed?.first?.reachable == nil)
        #expect(got.departed?.first?.isReachable == false)
        let plain: AskAnswer = try Core.decode(fixture("ask"))
        #expect(plain.people?.first?.isReachable == true)
    }

    // personDeparted decodes the deactivated mark on a person and keeps their Slack link out of
    // the contact buttons, while an active person keeps theirs.
    @Test @MainActor func personDeparted() throws {
        let got: PersonDetail = try Core.decode(fixture("person_departed"))
        #expect(got.isDeactivated)
        #expect(got.role.hasPrefix("Account closed, "))
        #expect(got.links?.contains { $0.hasPrefix("slack:") } == true)
        #expect(SearchModel.contactLinks(got.links ?? [], deactivated: got.isDeactivated).isEmpty)
        #expect(SearchModel.contactLinks(got.links ?? [], deactivated: false) == got.links)
        let plain: PersonDetail = try Core.decode(fixture("person"))
        #expect(!plain.isDeactivated)
    }

    // departure decodes both lists in the core's order, heaviest first, and everyone else on
    // record for each subject the person leads, with the deactivated mark.
    @Test func departure() throws {
        let got: DepartureAnswer = try Core.decode(fixture("departure"))
        #expect(got.person == "rosa@example.com")
        #expect(got.name == "Rosa Lead")
        #expect(got.sole == ["zebra-ledger", "alpha-queue"])
        #expect(got.top == ["vault-rotation", "audit-trail"])
        #expect(got.alsoOnRecord?.map(\.subject) == ["vault-rotation", "audit-trail"])
        let audit = try #require(got.alsoOnRecord?.last?.alsoOnRecord)
        #expect(audit.map(\.name) == ["Lena Gone", "Mia Other"])
        #expect(audit.map(\.isDeactivated) == [true, false])
        #expect(got.alsoOnRecord?.contains { $0.alsoOnRecord?.contains { $0.id.contains("codeowners") } == true } == false)
    }

    // personRisk puts both lists and every name in alphabetical order, whatever order the core
    // gave, so nothing about a person decides where they show, and writes no percent and no
    // number beside a name.
    @Test func personRisk() throws {
        let got = PersonRisk(try Core.decode(fixture("departure")))
        #expect(got.sole == ["alpha-queue", "zebra-ledger"])
        #expect(got.led.map(\.subject) == ["audit-trail", "vault-rotation"])
        #expect(got.led.map { $0.others.map(\.name) } == [["Lena Gone", "Mia Other"], ["abe Other", "Mia Other"]])
        #expect(got.led.map(\.names) == ["Lena Gone (account closed), Mia Other", "abe Other, Mia Other"])
        #expect(!got.isEmpty)
        let shown = got.sole + got.led.map(\.subject) + got.led.map(\.names)
        #expect(shown.allSatisfy { !$0.contains("%") })
        #expect(got.led.map(\.names).allSatisfy { $0.rangeOfCharacter(from: .decimalDigits) == nil })
    }

    // personRiskEmpty says a person who leads nothing leads nothing.
    @Test func personRiskEmpty() {
        let got = PersonRisk(DepartureAnswer(person: "a@example.com", name: "A", sole: nil, top: nil, alsoOnRecord: nil))
        #expect(got.isEmpty)
        #expect(got.sole.isEmpty && got.led.isEmpty && got.also.isEmpty)
        #expect(got.subjects.isEmpty)
    }

    // personReports decodes the team's id and the direct reports by name, and an empty list for
    // a person with none.
    @Test func personReports() throws {
        let got: PersonDetail = try Core.decode(fixture("person"))
        #expect(got.teamId == "payments")
        #expect(got.reports?.map(\.name) == ["Kevin Novak"])
        #expect(got.reports?.map(\.id) == ["kevin@example.com"])
        #expect(got.reports?.first?.isDeactivated == false)
        let gone: PersonDetail = try Core.decode(fixture("person_departed"))
        #expect(gone.reports?.isEmpty == true)
        #expect(gone.teamId == nil)
    }

    // departureAlso decodes the subjects a person is on record for without leading them, and
    // PersonRisk groups them by name, counts them in isEmpty, and lists every subject once.
    @Test func departureAlso() throws {
        let answer: DepartureAnswer = try Core.decode(fixture("departure_also"))
        #expect((answer.sole ?? []).isEmpty && (answer.top ?? []).isEmpty)
        #expect(answer.also?.map(\.subject) == ["audit-trail", "vault-rotation"])
        let got = PersonRisk(answer)
        #expect(got.sole.isEmpty && got.led.isEmpty)
        #expect(got.also.map(\.subject) == ["audit-trail", "vault-rotation"])
        #expect(got.also.map(\.names) == ["Lena Gone (account closed), Rosa Lead", "abe Other, Rosa Lead"])
        #expect(!got.isEmpty)
        #expect(got.subjects == ["audit-trail", "vault-rotation"])
        #expect(PersonRisk.alsoHeading == "On record, not the lead")

        let lead = PersonRisk(try Core.decode(fixture("departure")))
        #expect(lead.also.isEmpty)
        #expect(lead.subjects == ["alpha-queue", "audit-trail", "vault-rotation", "zebra-ledger"])
    }

    // peopleOnRecord decodes the on-record mark, which reads false when the core leaves it out.
    @Test func peopleOnRecord() throws {
        let got: PeopleList = try Core.decode(fixture("people"))
        #expect(got.people.allSatisfy { $0.isOnRecord })
        let gone: PeopleList = try Core.decode(fixture("people_departed"))
        #expect(gone.people.map(\.isOnRecord) == [true, true])
        let bare = ListedPerson(id: "bo@x.com", name: "Bo", title: "", team: "", links: [])
        #expect(!bare.isOnRecord)
    }

    // peopleStart opens on the first person on record, and on the first row when nobody is or
    // the list is empty. Returning 0 always fails the first check.
    @Test func peopleStart() {
        let person = { (name: String, on: Bool) in
            ListedPerson(id: "\(name)@x.com", name: name, title: "", team: "", links: [], onRecord: on ? true : nil)
        }
        #expect(PeopleStart.row([person("Ann", false), person("Bo", true), person("Cy", true)]) == 1)
        #expect(PeopleStart.row([person("Ann", false), person("Bo", false)]) == 0)
        #expect(PeopleStart.row([]) == 0)
    }

    // RoleCase is one role line built from a title, a team, and the deactivated mark.
    struct RoleCase: Sendable {
        // Title is the job title, nil when not known.
        let Title: String?
        // Team is the team, nil when not known.
        let Team: String?
        // Deactivated marks a person who can no longer be reached.
        let Deactivated: Bool
        // WantRole is the expected line.
        let WantRole: String
    }

    // roleLine leads with Account closed so a narrow window never cuts the mark, and skips what
    // is missing or empty.
    @Test(arguments: [
        // Test 0: Active with title and team.
        RoleCase(Title: "Staff Engineer", Team: "Payments", Deactivated: false, WantRole: "Staff Engineer, Payments"),
        // Test 1: Account closed leads.
        RoleCase(Title: "Senior Software Engineer", Team: "Data", Deactivated: true,
                 WantRole: "Account closed, Senior Software Engineer, Data"),
        // Test 2: A closed account with nothing else known.
        RoleCase(Title: nil, Team: "", Deactivated: true, WantRole: "Account closed"),
        // Test 3: Empty title skipped.
        RoleCase(Title: "", Team: "Payments", Deactivated: false, WantRole: "Payments"),
        // Test 4: Nothing to show.
        RoleCase(Title: nil, Team: nil, Deactivated: false, WantRole: ""),
    ])
    func roleLine(test: RoleCase) {
        #expect(Role.line(title: test.Title, team: test.Team, deactivated: test.Deactivated) == test.WantRole)
    }

    // roleSplit hands back the mark apart from the rest, so only the mark is set in semibold.
    @Test func roleSplit() {
        // Test 0: A closed account with a role.
        #expect(Role.split("Account closed, Staff Engineer, Data", deactivated: true) == ("Account closed", ", Staff Engineer, Data"))
        // Test 1: A closed account with nothing else known.
        #expect(Role.split("Account closed", deactivated: true) == ("Account closed", ""))
        // Test 2: Active keeps the whole line, even one that starts with the same word.
        #expect(Role.split("Account closed Systems Lead", deactivated: false) == (nil, "Account closed Systems Lead"))
        // Test 3: Active with nothing to show.
        #expect(Role.split("", deactivated: false) == (nil, ""))
    }

    // peopleDeparted decodes the mark on the People list and writes it into the role line.
    @Test func peopleDeparted() throws {
        let got: PeopleList = try Core.decode(fixture("people_departed"))
        let lena = try #require(got.people.first { $0.name == "Lena Gone" })
        let nora = try #require(got.people.first { $0.name == "Nora Here" })
        #expect(lena.isDeactivated && lena.role.hasPrefix("Account closed, "))
        #expect(!nora.isDeactivated && !nora.role.contains("Account closed"))
    }

    // statusDeparted decodes the deactivated count, absent when nobody is.
    @Test func statusDeparted() throws {
        let got: IndexStatus = try Core.decode(fixture("status_departed"))
        #expect(got.people == 2)
        #expect(got.deactivated == 1)
        let plain: IndexStatus = try Core.decode(fixture("status"))
        #expect(plain.deactivated == nil)
    }

    // search decodes matches with their kind.
    @Test func search() throws {
        let got: SearchAnswer = try Core.decode(fixture("search"))
        #expect(got.results?.first?.id == "angela@example.com")
        #expect(got.results?.first?.kind.isEmpty == false)
    }

    // person decodes the manager with the id that opens their page, and the Slack link.
    @Test func person() throws {
        let got: PersonDetail = try Core.decode(fixture("person"))
        #expect(got.name == "Angela Malone")
        #expect(got.manager?.name.isEmpty == false)
        #expect(got.manager?.id == "oscar@example.com")
        #expect(got.links?.first?.hasPrefix("slack://user?") == true)
    }

    // recall decodes episodes and the store's scope.
    @Test func recall() throws {
        let got: RecallAnswer = try Core.decode(fixture("recall"))
        #expect(got.person == "angela@example.com")
        #expect(got.episodes?.isEmpty == false)
        #expect(got.scope.episodes > 0)
    }

    // status decodes the counts, the seal, and the age.
    @Test func status() throws {
        let got: IndexStatus = try Core.decode(fixture("status"))
        #expect(got.people > 0)
        #expect(got.builtAt?.isEmpty == false)
        #expect((3599...3600).contains(got.ageSeconds))
        #expect(got.sources["git"] != nil)
        let git = try #require(got.scopes.first)
        #expect(git.source == "git")
        #expect(git.scope == "repo:/src/app")
        #expect(git.ranAt?.isEmpty == false)
        #expect((3599...3600).contains(git.ageSeconds))
        #expect(git.attemptedAt?.isEmpty == false)
        #expect(git.error == "repository not found")
        #expect(git.found == Found(repos: 58, people: 1, channels: 0, read: 0))
        let slack = try #require(got.scopes.last)
        #expect(slack.source == "slack")
        #expect(slack.ranAt == nil)
        #expect(slack.attemptedAt == nil)
        #expect(slack.error == nil)
        #expect(got.hosts.map(\.host) == ["acme.atlassian.net", "api.github.com"])
        let jira = try #require(got.hosts.first)
        #expect(jira.source == "jira")
        #expect(jira.failed)
        #expect(jira.lastAt == got.builtAt)
        let hub = try #require(got.hosts.last)
        #expect(hub.source == "github")
        #expect(!hub.failed)
        #expect(hub.lastAt == got.builtAt)
        #expect(got.excluded == 1)
        #expect(got.policy.mode == "strict")
        #expect(!got.policy.locked)
    }

    // sample decodes the load result and a status that reads as sample data.
    @Test func sample() throws {
        let got: SampleResult = try Core.decode(fixture("import_sample"))
        #expect(got.people > 0)
        #expect(got.loadedAt.isEmpty == false)
        let status: IndexStatus = try Core.decode(fixture("status_sample"))
        #expect(status.sample)
        #expect(status.loadedAt?.isEmpty == false)
        #expect(status.scopes.count == 8)
        #expect(status.scopes.first?.scope == "sample")
        #expect(status.scopes.first?.ageSeconds == 180)
        #expect(status.hosts.isEmpty)
        let real: IndexStatus = try Core.decode(fixture("status"))
        #expect(!real.sample)
        #expect(real.loadedAt == nil)
    }

    // changes decodes the merged changes and when they ran.
    @Test func changes() throws {
        let got: ChangesAnswer = try Core.decode(fixture("changes"))
        #expect(got.entries == 2)
        #expect(got.asOf?.isEmpty == false)
        #expect(got.changes.peopleJoined == ["Ann Lee"])
        #expect(got.changes.teamsRemoved == ["Payments"])
        #expect(!got.changes.isEmpty)
    }

    // index decodes the source and scope a run read.
    @Test func index() throws {
        let got: IndexResult = try Core.decode(fixture("index"))
        #expect(got.source == "git")
        #expect(got.scope.hasPrefix("repo:"))
        #expect(got.repos == 1)
        #expect(got.people == 2)
        #expect(got.found == Found(repos: 1, people: 2, channels: 0, read: 0))
        #expect(got.finishLine == "Git: read 1 repository and found 2 people.")
    }

    // finishLine says what the run found in the source rows' words, and without found says one or
    // many in plain words and names a source other than git.
    @Test func finishLine() {
        let one = IndexResult(source: "git", scope: "repo:/a", repos: 1, people: 1, log: "")
        #expect(one.finishLine == "Git: read 1 repository. The index holds 1 person.")
        let many = IndexResult(source: "git", scope: "repo:/src", repos: 58, people: 3, log: "")
        #expect(many.finishLine == "Git: read 58 repositories. The index holds 3 people.")
        let csv = IndexResult(source: "org-csv", scope: "file:/a.csv", repos: 0, people: 40, log: "")
        #expect(csv.finishLine == "Org chart CSV: indexed. The index holds 40 people.")
        let git = IndexResult(source: "git", scope: "repo:/src", repos: 58, people: 6, log: "",
                              found: Found(repos: 58, people: 1, channels: 0))
        #expect(git.finishLine == "Git: read 58 repositories and found 1 person.")
        let slack = IndexResult(source: "slack", scope: "workspace:T1", repos: 0, people: 6, log: "",
                                found: Found(repos: 0, people: 5, channels: 1))
        #expect(slack.finishLine == "Slack: found 5 people in 1 channel.")
    }

    // teamsCounts names Microsoft Teams and counts its channels as Slack's are counted: read of all
    // tried after a skip, and the channels its source holds after a clean run.
    @Test func teamsCounts() {
        #expect(SourceLabel.of("teams") == "Microsoft Teams")
        #expect(Found(repos: 0, people: 12, channels: 9, read: 7, skipped: 2).sentence("teams")
            == "Found 12 people in 7 of 9 channels.")
        #expect(Found(repos: 0, people: 12, channels: 9, read: 9).sentence("teams") == "Found 12 people in 9 channels.")
        let teams = IndexResult(source: "teams", scope: "", repos: 0, people: 2, log: "",
                                found: Found(repos: 0, people: 2, channels: 1, read: 1))
        #expect(teams.finishLine == "Microsoft Teams: found 2 people in 1 channel.")
    }

    // teamsSignInStatus decodes the status after the app's Microsoft Teams sign-in, which names the
    // sign-in host under teams with nothing indexed yet.
    @Test func teamsSignInStatus() throws {
        let got: IndexStatus = try Core.decode(fixture("status_teams_signin"))
        #expect(got.hosts.map(\.source) == ["teams"])
        #expect(got.hosts.allSatisfy { !$0.failed })
        #expect(got.builtAt == nil)
        #expect(got.scopes.isEmpty)
    }

    // partialRead decodes how many units a run read and skipped, reads an older record without
    // them as unknown, names read of all tried for Slack and GitHub after a skip, and names the
    // repositories a clean GitHub run read.
    @Test func partialRead() throws {
        let raw = #"{"repos":0,"people":212,"channels":40,"read":38,"skipped":2}"#
        let slack: Found = try Core.decode(raw)
        #expect(slack == Found(repos: 0, people: 212, channels: 40, read: 38, skipped: 2))
        #expect(slack.sentence("slack") == "Found 212 people in 38 of 40 channels.")
        let old: Found = try Core.decode(#"{"repos":0,"people":5,"channels":1}"#)
        #expect(old.read == nil)
        #expect(old.skipped == nil)
        #expect(old.sentence("slack") == "Found 5 people in 1 channel.")
        let whole = Found(repos: 0, people: 212, channels: 40, read: 40)
        #expect(whole.sentence("slack") == "Found 212 people in 40 channels.")
        let unknown = Found(repos: 0, people: 212, channels: 40, skipped: 2)
        #expect(unknown.sentence("slack") == "Found 212 people in 40 channels.")
        let github = Found(repos: 0, people: 30, channels: 0, read: 11, skipped: 1)
        #expect(github.sentence("github") == "Found 30 people in 11 of 12 repositories.")
        #expect(Found(repos: 0, people: 30, channels: 0, read: 12).sentence("github")
            == "Found 30 people in 12 repositories.")
        #expect(Found(repos: 0, people: 4, channels: 0, read: 1).sentence("github") == "Found 4 people in 1 repository.")
        #expect(Found(repos: 0, people: 30, channels: 0).sentence("github") == "Found 30 people.")
        #expect(Found(repos: 0, people: 0, channels: 0, read: 0).sentence("github") == "Found no one.")
        let lone: Found = try Core.decode(#"{"repos":0,"people":0,"channels":0,"read":0,"skipped":1}"#)
        #expect(lone.sentence("github") == "Found no one in 0 of 1 repository.")
        #expect(Found(repos: 0, people: 9, channels: 1, read: 0, skipped: 1).sentence("slack")
            == "Found 9 people in 0 of 1 channel.")
        let jira = Found(repos: 0, people: 3, channels: 0, read: 1, skipped: 1)
        #expect(jira.sentence("jira") == "Found 3 people.")
        let git = Found(repos: 58, people: 1, channels: 0, read: 0, skipped: 2)
        #expect(git.sentence("git") == "Read 58 repositories and found 1 person.")
        let index = IndexResult(source: "slack", scope: "workspace:T1", repos: 0, people: 212, log: "",
                                found: slack)
        #expect(index.finishLine == "Slack: found 212 people in 38 of 40 channels.")
        let again = RefreshScope(source: "github", scope: "org:a", ranAt: "", ok: true, error: nil, found: github)
        #expect(again.line == "GitHub: refreshed and found 30 people in 11 of 12 repositories.")
    }

    // refresh decodes each scope's outcome.
    @Test func refresh() throws {
        let got: RefreshResult = try Core.decode(fixture("refresh"))
        #expect(got.ok)
        #expect(got.results.first?.ranAt.isEmpty == false)
        #expect(got.results.first?.found == Found(repos: 1, people: 2, channels: 0, read: 0))
        #expect(got.results.first?.line == "Git: read 1 repository again and found 2 people.")
    }

    // refreshLine says what each source found in plain words, or why it failed.
    @Test func refreshLine() {
        func scope(_ source: String, ok: Bool = true, error: String? = nil, found: Found?) -> RefreshScope {
            RefreshScope(source: source, scope: "s", ranAt: "", ok: ok, error: error, found: found)
        }
        #expect(scope("slack", found: Found(repos: 0, people: 5, channels: 1)).line
            == "Slack: refreshed and found 5 people in 1 channel.")
        #expect(scope("git", found: Found(repos: 58, people: 1, channels: 0)).line
            == "Git: read 58 repositories again and found 1 person.")
        #expect(scope("org-csv", found: Found(repos: 0, people: 0, channels: 0)).line
            == "Org chart CSV: refreshed and found no one.")
        #expect(scope("jira", found: nil).line == "Jira: refreshed.")
        #expect(scope("jira", ok: false, error: "bad token", found: nil).line == "Jira: bad token.")
    }

    // people decodes everyone the index holds with team names and links.
    @Test func people() throws {
        let got: PeopleList = try Core.decode(fixture("people"))
        #expect(got.people.map(\.name) == ["Angela Malone", "Bob Smith", "Carol Lee"])
        let angela = try #require(got.people.first)
        #expect(angela.id == "angela@example.com")
        #expect(angela.team == "Payments")
        #expect(angela.role == "Staff Engineer, Payments")
        #expect(angela.links.first?.hasPrefix("slack://user?") == true)
    }

    // peopleFilter keeps a match on name, title, or team in any case, and drops a miss.
    @Test func peopleFilter() {
        let ann = ListedPerson(id: "ann@x.com", name: "Ann Lee", title: "Staff Engineer", team: "Payments",
                               links: [])
        #expect(ann.matches("payments"))
        #expect(ann.matches("STAFF"))
        #expect(ann.matches("ann"))
        #expect(ann.matches(" "))
        #expect(!ann.matches("billing"))
        let bare = ListedPerson(id: "bo@x.com", name: "Bo", title: "", team: "", links: [])
        #expect(bare.role.isEmpty)
        #expect(!bare.matches("payments"))
    }

    // countList joins parts the way a sentence lists them.
    @Test func countList() {
        #expect(Count.list([]) == "")
        #expect(Count.list(["1 person"]) == "1 person")
        #expect(Count.list(["1 person", "1 channel"]) == "1 person and 1 channel")
        #expect(Count.list(["6 people", "2 teams", "1 channel"]) == "6 people, 2 teams, and 1 channel")
        #expect(Count.words(1, "person", "people") == "1 person")
        #expect(Count.words(0, "person", "people") == "0 people")
    }

    // wipe decodes the files removed.
    @Test func wipe() throws {
        let got: WipeResult = try Core.decode(fixture("wipe"))
        #expect(got.removed?.isEmpty == false)
    }

    // clearIndex decodes the files removed and what became of the list of people kept out.
    @Test func clearIndex() throws {
        let got: ClearResult = try Core.decode(fixture("clear_index"))
        #expect(!got.removed.isEmpty && got.excluded == 0 && !got.listLost)
    }

    // searchDeactivated decodes a departed search hit as deactivated with the mark leading its
    // role, and a hit with no deactivated key as active.
    @Test func searchDeactivated() throws {
        let json = """
            {"query":"lena","results":[
            {"kind":"person","id":"a","name":"Lena Park","title":"SRE","score":2,"deactivated":true},
            {"kind":"person","id":"b","name":"Lena Ortiz","team":"Billing","score":1}]}
            """
        let got: SearchAnswer = try Core.decode(json)
        let hits = try #require(got.results)
        #expect(hits.map(\.isDeactivated) == [true, false])
        #expect(hits.map(\.role) == ["Account closed, SRE", "Billing"])
    }

    // decodesSaved decodes the pins in their groups, a pin gone from the index, the saved asks,
    // and the pages.
    @Test func decodesSaved() throws {
        let got: SavedAnswer = try Core.decode(fixture("saved"))
        #expect(got.groups.map(\.name) == ["Pinned", "Old"])
        #expect(got.groups.first?.pins.map(\.kind) == [.subject, .channel])
        #expect(got.groups.first?.pins.allSatisfy(\.present) == true)
        #expect(got.groups.last?.pins.first?.present == false)
        #expect(got.asks == ["who runs terraform"])
        #expect(got.pages.map(\.name) == ["Platform on call"])
        #expect(got.pages.first?.id.count == 16)
    }

    // decodesPage decodes a page's note and items, with the heading, topic, and link absent on
    // the items the index holds no more.
    @Test func decodesPage() throws {
        let got: PageAnswer = try Core.decode(fixture("page"))
        #expect(got.name == "Platform on call" && got.note == "What to read first.")
        #expect(got.subjects.map(\.heading) == [.two, nil])
        #expect(got.subjects.map(\.present) == [true, false])
        #expect(got.channels.first?.topic == "kubernetes deploys and oncall")
        #expect(got.channels.first?.url?.hasPrefix("https://") == true)
        #expect(got.channels.last?.present == false)
        #expect(got.channels.last?.topic == nil && got.channels.last?.url == nil)
        #expect(got.asks == ["who runs terraform"])
    }

    // decodesHistory decodes the kept questions newest first, each with when it was kept.
    @Test func decodesHistory() throws {
        let got: HistoryAnswer = try Core.decode(fixture("history"))
        #expect(got.entries.map(\.question) == ["who knows billing retries", "who runs terraform"])
        #expect(got.entries.allSatisfy { IndexFooter.date($0.at) != nil })
    }
}

// MyRecordDecodeTests decode the own record answers and check the one line My record shows.
struct MyRecordDecodeTests {
    // myRecord decodes a record picked by hand and one with nothing tied.
    @Test func myRecord() throws {
        let tied: MyRecord = try Core.decode(fixture("self"))
        #expect(tied.isTied)
        #expect(tied.person == "rosa@example.com")
        #expect(tied.name == "Rosa Lead")
        #expect(tied.via == [MyRecord.picked])
        #expect(!tied.canPick)
        let none: MyRecord = try Core.decode(fixture("self_none"))
        #expect(!none.isTied)
        #expect(none.canPick)
        #expect(none.conflict?.isEmpty == true)
    }

    // line says how the tie was made, or why there is none, naming sources as people know them.
    @Test(arguments: [
        (MyRecord(person: "a", name: "A", via: ["github"], at: "", conflict: [], canPick: false),
         "Your GitHub sign-in names this record."),
        (MyRecord(person: "a", name: "A", via: ["github", "jira"], at: "", conflict: [], canPick: false),
         "Your GitHub and Jira sign-ins name this record."),
        (MyRecord(person: "", name: "", via: [], at: "", conflict: ["confluence", "github"], canPick: false),
         "Your Confluence and GitHub sign-ins name different people, so no record is tied. "
             + "Fix the token that names someone else."),
        (MyRecord(person: "", name: "", via: [], at: "", conflict: [], canPick: false),
         "No record in this index is tied to you."),
    ])
    func line(record: MyRecord, want: String) {
        #expect(record.line == want)
    }
}

// keysAnywhere returns every object key anywhere in a core answer.
func keysAnywhere(_ raw: String) throws -> Set<String> {
    var out = Set<String>()
    func walk(_ v: Any) {
        if let o = v as? [String: Any] {
            for (k, e) in o {
                out.insert(k)
                walk(e)
            }
        } else if let a = v as? [Any] {
            a.forEach(walk)
        }
    }
    walk(try JSONSerialization.jsonObject(with: Data(raw.utf8)))
    return out
}

// byName reports whether names are in the order the core lists names in: ignoring case, then
// exactly.
func byName(_ names: [String]) -> Bool {
    zip(names, names.dropFirst()).allSatisfy { a, b in
        let la = a.lowercased(), lb = b.lowercased()
        return la != lb ? la < lb : a <= b
    }
}

// BrowseDecodeTests decode the subject, channel, team, and area answers the window reads.
struct BrowseDecodeTests {
    // subjects decodes every subject in name order with its heading and nothing beside it.
    @Test func subjects() throws {
        let raw = try fixture("subjects")
        let got: SubjectList = try Core.decode(raw)
        #expect(!got.subjects.isEmpty)
        #expect(byName(got.subjects.map(\.name)))
        #expect(got.subjects.first { $0.name == "billing" }?.heading == .more)
        #expect(try keysAnywhere(raw) == ["subjects", "name", "heading"])
    }

    // subject decodes people by name with reasons, where to ask, the declared owner apart, and a
    // fact naming a person with no time beside it.
    @Test func subject() throws {
        let raw = try fixture("subject")
        let got: SubjectAnswer = try Core.decode(raw)
        #expect(got.subject == "infra")
        #expect(got.heading == .two)
        #expect(got.people.map(\.name) == ["Carol Lee", "Victor Old"])
        #expect(got.people.allSatisfy { !$0.reasons.isEmpty && !$0.isDeactivated })
        #expect(got.channels.map(\.name) == ["infra"])
        #expect(got.channels.first?.reasons == ["infra (name)"])
        #expect(got.declared.map(\.name) == ["Carol Lee"])
        #expect(got.declared.first?.isGroup == false)
        #expect(got.related == ["terraform"])
        #expect(got.facts.map(\.relation) == ["owned_by", "runs_on"])
        #expect(got.facts.first?.time == nil)
        #expect(got.facts.last?.time != nil)
        let keys = try keysAnywhere(raw)
        #expect(keys.isDisjoint(with: ["score", "strength", "share", "count", "lead"]))
    }

    // channels decodes each channel's topic, subjects, and link, with no members key anywhere.
    @Test func channels() throws {
        let raw = try fixture("channels")
        let got: ChannelList = try Core.decode(raw)
        #expect(byName(got.channels.map(\.name)))
        #expect(got.channels.first { $0.name == "payments" }?.subjects == ["billing"])
        #expect(got.channels.allSatisfy { !$0.url.isEmpty })
        #expect(!(try keysAnywhere(raw)).contains("members"))
        let one = try fixture("channel")
        let channel: ListedChannel = try Core.decode(one)
        #expect(channel.name == "infra")
        #expect(channel.subjects == ["deploys", "infra", "oncall"])
        #expect(!(try keysAnywhere(one)).contains("members"))
    }

    // teams decodes teams of record and CODEOWNERS groups by name with no count and no subjects.
    @Test func teams() throws {
        let raw = try fixture("teams")
        let got: TeamList = try Core.decode(raw)
        #expect(byName(got.teams.map(\.name)))
        #expect(got.teams.filter(\.group).map(\.id) == ["codeowners:acme/docs-crew", "codeowners:acme/vault-squad"])
        #expect(try keysAnywhere(raw) == ["teams", "id", "name", "org", "group"])
    }

    // team decodes members by name and what a group declares the team owns, with no subjects key,
    // heading, or count.
    @Test func team() throws {
        let raw = try fixture("team")
        let got: TeamAnswer = try Core.decode(raw)
        #expect(got.name == "Vault")
        #expect(!got.group)
        #expect(got.members.map(\.name) == ["Lena Gone", "Rosa Lead"])
        #expect(got.members.map(\.isDeactivated) == [true, false])
        #expect(got.declared.map(\.subject) == ["audit-trail", "vault-rotation"])
        #expect(Set(got.declared.map(\.by)) == ["@acme/vault-squad"])
        #expect(try keysAnywhere(raw).isDisjoint(with: ["subjects", "heading", "count", "people"]))
        let group: TeamAnswer = try Core.decode(fixture("team_group"))
        #expect(group.group)
        #expect(group.members.isEmpty)
        #expect(group.declared.map(\.byId) == ["codeowners:acme/docs-crew"])
    }

    // coverage decodes the area answer whose counts equal its rows, names nobody under three or
    // more, and says which name matched nothing.
    @Test func coverage() throws {
        let got: CoverageAnswer = try Core.decode(fixture("coverage"))
        #expect(got.names == ["billing", "infra", "nosuch"])
        #expect(got.unmatched == ["nosuch"])
        let c = got.counts
        #expect(c.none + c.one + c.two + c.more == got.subjects.count)
        #expect(got.subjects.filter { $0.heading == .more }.allSatisfy { $0.active == nil })
        #expect(got.subjects.first { $0.subject == "infra" }?.active?.map(\.name) == ["Carol Lee", "Victor Old"])
    }

    // areaChoices decodes subjects and folders in name order, each marked.
    @Test func areaChoices() throws {
        let got: AreaChoiceList = try Core.decode(fixture("area_choices"))
        #expect(byName(got.choices.map(\.name)))
        #expect(got.choices.contains(AreaChoice(name: "billing", kind: .subject)))
        #expect(got.choices.contains { $0.kind == .folder })
    }
}
