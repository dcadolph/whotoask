import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

extension ViewTests {
    // RecordPagesTests draw the Subjects, Channels, Teams, and Areas pages over the demo index.
    @MainActor
    @Suite
    struct RecordPagesTests {
        // Test 0: Each page draws its record with nothing reaching the screen, and the subject
        // page lists everyone on record for its subject.
        @Test func pagesDraw() async throws {
            let (core, dir) = try RecordModelTests.open()
            defer { try? FileManager.default.removeItem(at: dir) }
            let record = RecordModel(core: core)
            await record.loadLists()
            let subject = try #require(record.subjects.first { $0.heading != .nobody })
            await record.showSubject(subject.name)
            let answer = try #require(record.subject)
            #expect(!answer.people.isEmpty)
            let team = try #require(record.teams.first)
            await record.showTeam(team.id)
            let shown = try #require(record.team)
            let channel = try #require(record.channels.first)
            let area = AreaModel(core: core)
            await area.loadChoices()
            #expect(await area.add(subject.name))
            let pages: [AnyView] = [
                AnyView(SubjectPage(subject: answer, roles: [:], failed: ["slack"], openSources: {},
                                    openPerson: { _ in }, openSubject: { _ in }, openChannel: { _ in },
                                    openTeam: { _ in })),
                AnyView(ChannelPage(channel: channel, headings: record.headings, chatFailed: [],
                                    openSources: {}, openSubject: { _ in }, openLink: { _ in })),
                AnyView(TeamPage(team: shown, subjects: [], roles: [:], openPerson: { _ in }, openSubject: { _ in })),
                AnyView(AreasPage(model: area, failed: [], openSources: {}, openSubject: { _ in })),
            ]
            for (n, page) in pages.enumerated() {
                let hosted = host(page, size: NSSize(width: 700, height: 600))
                defer { hosted.window.close() }
                await hosted.steady()
                let rep = try hosted.render()
                #expect(rep.pixelsWide > 0 && hosted.view.fittingSize.height > 100,
                        "page \(n) \(rep.pixelsWide) \(hosted.view.fittingSize)")
                hosted.expectUntouched()
            }
        }

        // Test 1: Mark Out of Date keeps its name, fills its symbol and changes its tooltip while
        // the subject is marked, and both symbols load.
        @Test func markItem() {
            let off = MarkItem(marked: false, enabled: true) {}
            let on = MarkItem(marked: true, enabled: true) {}
            #expect(MarkItem.name == "Mark Out of Date")
            #expect(off.symbol == "clock.badge.exclamationmark")
            #expect(on.symbol == "clock.badge.exclamationmark.fill")
            #expect(off.help == "Say this subject's record is out of date. Kept on this Mac")
            #expect(on.help == "You marked this subject out of date. Click to undo. Kept on this Mac")
            for symbol in [off.symbol, on.symbol] {
                #expect(NSImage(systemSymbolName: symbol, accessibilityDescription: nil) != nil, "\(symbol)")
            }
        }

        // Test 2: A marked subject's page draws with its line and nothing reaching the screen.
        @Test func markedPageDraws() async throws {
            let (core, dir) = try RecordModelTests.open()
            defer { try? FileManager.default.removeItem(at: dir) }
            let record = RecordModel(core: core)
            await record.loadLists()
            let subject = try #require(record.subjects.first { $0.heading != .nobody })
            await record.showSubject(subject.name)
            await record.toggleMark()
            let answer = try #require(record.subject)
            #expect(answer.marked != nil)
            let page = SubjectPage(subject: answer, roles: [:], failed: [], openSources: {},
                                   openPerson: { _ in }, openSubject: { _ in }, openChannel: { _ in },
                                   openTeam: { _ in }, undo: {})
            let hosted = host(page, size: NSSize(width: 700, height: 600))
            defer { hosted.window.close() }
            await hosted.steady()
            let rep = try hosted.render()
            #expect(rep.pixelsWide > 0)
            hosted.expectUntouched()
        }

        // Test 3: Down and Up in the Areas field speak the suggestion they mark, and a key that moves
        // nothing says nothing.
        @Test func areaArrowsSpeak() async throws {
            let (core, dir) = try RecordModelTests.open()
            defer { try? FileManager.default.removeItem(at: dir) }
            let area = AreaModel(core: core)
            await area.loadChoices()
            let letter = try #require("aeiorst".map(String.init).first { area.suggestions($0).count > 1 })
            let shown = area.suggestions(letter).map(\.name)
            var spoken: [String] = []
            let page = AreasPage(model: area, failed: [], openSources: {}, openSubject: { _ in },
                                 speak: { spoken.append($0) })
            let hosted = host(page, size: NSSize(width: 700, height: 600))
            defer { hosted.window.close() }
            let field = try #require(views(hosted.view, NSTextField.self).first { $0.isEditable })
            #expect(hosted.window.makeFirstResponder(field))
            await rest(0.2)
            hosted.type(letter)
            await rest(0.2)
            hosted.press(.up)
            #expect(spoken.isEmpty)
            hosted.press(.down)
            #expect(spoken == [shown[1]])
            hosted.press(.up)
            #expect(spoken == [shown[1], shown[0]])
            for _ in 0..<shown.count + 2 { hosted.press(.down) }
            #expect(spoken == [shown[1]] + shown)
            hosted.expectUntouched()
        }
    }
}
