import AppKit
import SwiftUI
import Testing
import Vision

@testable import WhoToAsk
@testable import WhoToAskKit

// SamplePerson is one sample company person as the window reads them.
@MainActor
struct SamplePerson {
    // detail is the person's profile.
    let detail: PersonDetail
    // risk is every subject the person is on record for.
    let risk: PersonRisk
    // model is the search that read them, which the page opens links through.
    let model: SearchModel
}

// SampleIndex is the sample company imported into a fresh index, the way Load Sample does.
@MainActor
struct SampleIndex {
    // core reads the index.
    let core: Core
    // dir is the index's directory, removed by close.
    let dir: URL
    // people is everyone, by name as the window's list pane shows them.
    let people: [ListedPerson]

    // open imports the sample company into a fresh index and reads everyone in it.
    static func open() async throws -> SampleIndex {
        let dir = tempDir("whotoask-person")
        let core = try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(MemorySecrets()))
        _ = try await core.importSample(from: try sampleCompany.get())
        let people = try await core.people().people
            .sorted { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
        return SampleIndex(core: core, dir: dir, people: people)
    }

    // person reads the person with id and every subject they are on record for.
    func person(_ id: String) async throws -> SamplePerson {
        let model = SearchModel(core: core, opener: { _ in true })
        await model.select(id)
        let detail = try #require(model.detail, "no detail for \(id)")
        let risk = try #require(model.risk, "no risk for \(id)")
        return SamplePerson(detail: detail, risk: risk, model: model)
    }

    // close removes the index.
    func close() {
        try? FileManager.default.removeItem(at: dir)
    }
}

// lines reads the text drawn in rep, one recognized line each, on this Mac with no network.
func lines(_ rep: NSBitmapImageRep) throws -> [String] {
    let image = try #require(rep.cgImage)
    let request = VNRecognizeTextRequest()
    request.recognitionLevel = .accurate
    request.usesLanguageCorrection = false
    try VNImageRequestHandler(cgImage: image).perform([request])
    return (request.results ?? []).compactMap { $0.topCandidates(1).first?.string }
}

// count returns how many recognized lines hold text.
func count(_ text: String, in lines: [String]) -> Int {
    lines.filter { $0.contains(text) }.count
}

extension ViewTests {
    // PersonPageTests render the person page for sample people and read the text it draws.
    @MainActor
    @Suite
    struct PersonPageTests {
        // nothingLead opens the empty row, short enough that wrapping never splits it.
        static let nothingLead = "Nothing in Git"
        // managersLead opens the empty row's reason for someone with reports.
        static let managersLead = "Managers often"

        // render hosts the page for person at the default width and returns the lines it draws.
        func render(_ person: SamplePerson) async throws -> [String] {
            let page = PersonPage(person: person.detail, risk: person.risk, model: person.model,
                                  sources: ["Git", "Slack"])
            let hosted = host(page, size: NSSize(width: PageGrid.Kind.listPane.standard, height: 1600))
            defer { hosted.window.close() }
            await hosted.steady()
            let rep = try hosted.render()
            hosted.expectUntouched()
            return try lines(rep)
        }

        // Test 0: The first sample person by name has reports and no subject. The page draws the
        // empty row once, the reports' head, each report, and no line about leading nothing.
        @Test func reportsNoSubject() async throws {
            let index = try await SampleIndex.open()
            defer { index.close() }
            let first = try #require(index.people.first)
            let person = try await index.person(first.id)
            let reports = try #require(person.detail.reports)
            #expect(!reports.isEmpty)
            #expect(person.risk.isEmpty)
            let got = try await render(person)
            #expect(count(Self.nothingLead, in: got) == 1, "\(got)")
            #expect(count(Self.managersLead, in: got) == 1, "\(got)")
            #expect(count(PersonPage.worksOnHead, in: got) == 1, "\(got)")
            #expect(count(PersonPage.reportsHead, in: got) == 1, "\(got)")
            for report in reports {
                #expect(count(report.name, in: got) >= 1, "\(report.name) in \(got)")
            }
            #expect(count("Not the lead", in: got) == 0, "\(got)")
        }

        // Test 1: A sample person on record with no reports draws no reports head and no empty
        // row, and their email once. Showing the reports table when empty fails here.
        @Test func noReports() async throws {
            let index = try await SampleIndex.open()
            defer { index.close() }
            var shown: SamplePerson?
            for listed in index.people where listed.isOnRecord {
                let person = try await index.person(listed.id)
                if person.detail.reports?.isEmpty ?? true {
                    shown = person
                    break
                }
            }
            let person = try #require(shown, "no sample person on record without reports")
            #expect(!person.risk.isEmpty)
            let got = try await render(person)
            #expect(count(PersonPage.reportsHead, in: got) == 0, "\(got)")
            #expect(count(Self.nothingLead, in: got) == 0, "\(got)")
            let email = try #require(person.detail.email)
            #expect(count(email, in: got) == 1, "\(got)")
        }

        // Test 2: A closed account says so under Contact and draws no email.
        @Test func closedAccount() async throws {
            let index = try await SampleIndex.open()
            defer { index.close() }
            let closed = try #require(index.people.first { $0.isDeactivated })
            let person = try await index.person(closed.id)
            let email = try #require(person.detail.email)
            #expect(!email.isEmpty)
            let got = try await render(person)
            #expect(count("None. The account is closed", in: got) == 1, "\(got)")
            #expect(count("@", in: got) == 0, "\(got)")
        }

        // Test 3: The person page's source no longer holds the "On record for" list.
        @Test func noOnRecordFor() throws {
            let file = repoRoot.appendingPathComponent("mac/Sources/WhoToAsk/PersonPage.swift")
            let text = try String(contentsOf: file, encoding: .utf8)
            #expect(!text.contains("On record for"))
        }
    }
}
