import Foundation
import Testing

@testable import WhoToAskKit

// RecordModelTests hold the Subjects, Channels, Teams, and Areas models to the demo index.
@MainActor
struct RecordModelTests {
    // open returns a core over a fresh demo index and its directory.
    static func open() throws -> (Core, URL) {
        let dir = try demoDir()
        return (try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(MemorySecrets())), dir)
    }

    // Test 0: The lists load by name, teams of record come before code owner groups, and every
    // subject has a heading to join by name.
    @Test func listsLoad() async throws {
        let (core, dir) = try Self.open()
        defer { try? FileManager.default.removeItem(at: dir) }
        let model = RecordModel(core: core)
        await model.loadLists()
        #expect(model.read && model.listError == nil)
        #expect(!model.subjects.isEmpty && !model.channels.isEmpty && !model.teams.isEmpty)
        let names = model.subjects.map(\.name)
        #expect(names == names.sorted { $0.localizedCaseInsensitiveCompare($1) == .orderedAscending })
        let groupAt = model.teams.firstIndex(where: \.group) ?? model.teams.count
        #expect(model.teams[groupAt...].allSatisfy { $0.group })
        #expect(model.headings.count == model.subjects.count)
    }

    // Test 1: A subject and a team read into the page, and a later read wins over an earlier one.
    @Test func pagesRead() async throws {
        let (core, dir) = try Self.open()
        defer { try? FileManager.default.removeItem(at: dir) }
        let model = RecordModel(core: core)
        await model.loadLists()
        let first = try #require(model.subjects.first)
        await model.showSubject(first.name)
        #expect(model.subject?.subject == first.name)
        #expect(model.subject?.heading == first.heading)
        let team = try #require(model.teams.first)
        await model.showTeam(team.id)
        #expect(model.team?.id == team.id)
        #expect(model.team?.name == team.name)
        await model.showSubject("no-such-subject-anywhere")
        #expect(model.pageError != nil)
    }

    // Test 2: Only a name the index offers joins the area, the counts add up to the subjects
    // filed, each column is by name, and an empty area has no answer.
    @Test func areaCounts() async throws {
        let (core, dir) = try Self.open()
        defer { try? FileManager.default.removeItem(at: dir) }
        let model = AreaModel(core: core)
        await model.loadChoices()
        #expect(!model.choices.isEmpty)
        #expect(await model.add("nothing-by-this-name") == false)
        #expect(model.answer == nil && model.title == "Areas")
        let subject = try #require(model.choices.first { $0.kind == .subject })
        #expect(await model.add(subject.name))
        #expect(await model.add(subject.name) == false)
        let answer = try #require(model.answer)
        let total = Heading.all.map { answer.counts.count($0) }.reduce(0, +)
        #expect(total == answer.subjects.count)
        #expect(Heading.all.map { model.filed($0).count } == Heading.all.map { answer.counts.count($0) })
        for heading in Heading.all {
            let names = model.filed(heading).map(\.subject)
            #expect(names == names.sorted { $0.localizedCaseInsensitiveCompare($1) == .orderedAscending })
        }
        #expect(model.title.hasPrefix("Area of \(answer.subjects.count) subject"))
        await model.remove(subject.name)
        #expect(model.answer == nil)
    }

    // Test 3: Suggestions leave out what is already named, put names that start with the text
    // first, and stop at the limit.
    @Test func suggestions() async throws {
        let (core, dir) = try Self.open()
        defer { try? FileManager.default.removeItem(at: dir) }
        let model = AreaModel(core: core)
        await model.loadChoices()
        let first = try #require(model.choices.first)
        let prefix = String(first.name.prefix(2))
        let found = model.suggestions(prefix, limit: 3)
        #expect(found.count <= 3)
        #expect(found.first?.name.lowercased().hasPrefix(prefix.lowercased()) == true)
        await model.add(first.name)
        #expect(!model.suggestions(first.name).contains { $0.name == first.name })
        #expect(model.suggestions("").isEmpty)
    }

    // Test 4: A fact reads as the command line words it, with its source and day under it, and
    // a fact with no time shows no day.
    @Test func factWords() {
        let dated = SubjectFact(subject: "billing", relation: "owned_by", object: "payments-team",
                                detail: "per the wiki", source: "confluence", time: "2026-03-04T10:11:12Z")
        #expect(dated.statement == "billing owned_by payments-team. per the wiki")
        #expect(dated.origin == "confluence, 2026-03-04")
        let person = SubjectFact(subject: "billing", relation: "owned_by", object: "carol@example.com",
                                 source: "manual")
        #expect(person.statement == "billing owned_by carol@example.com")
        #expect(person.origin == "manual")
    }

    // Test 5: Each heading has its words on a subject page and its label on Areas, and a closed
    // account adds its own line only when there is one.
    @Test func headingWords() {
        #expect(Heading.all.map(\.words) == [
            "Nobody active on record", "One active person on record", "Two active people on record",
            "Three or more active people on record",
        ])
        #expect(Heading.more.label == "Three or more active on record")
        #expect(AreaModel.closedLine(AreaSubject(subject: "a", heading: .one, closed: 1))
            == "Also 1 on record with a closed account")
        #expect(AreaModel.closedLine(AreaSubject(subject: "a", heading: .one)) == nil)
    }
}
