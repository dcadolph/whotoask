import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// savedWith returns kept items holding pins present pinned subjects and asks saved questions.
func savedWith(pins: Int, asks: Int) throws -> SavedAnswer {
    let pinned = (0..<pins).map { #"{"kind":"subject","key":"s\#($0)","name":"s\#($0)","present":true}"# }
    let questions = (0..<asks).map { #""who runs q\#($0)""# }
    let raw = #"{"groups":[{"name":"Pinned","pins":["# + pinned.joined(separator: ",") + #"]}],"asks":["#
        + questions.joined(separator: ",") + #"],"pages":[]}"#
    return try Core.decode(raw)
}

extension ViewTests {
    // OwlRestTests check the owl at rest with pins and saved asks, the channel mark, Tab, the
    // hints that follow the mark, and the links to Home.
    @MainActor
    @Suite
    struct OwlRestTests {
        // infra is the pinned subject the saved fixture holds.
        let infra = SavedPin(kind: .subject, key: "infra", name: "infra", present: true)
        // infraChannel is the pinned channel the saved fixture holds.
        let infraChannel = SavedPin(kind: .channel, key: "infra", name: "infra", present: true)
        // question is the saved ask the saved fixture holds.
        let question = "who runs terraform"

        // model returns a search over a fresh demo index, its opener, and the index's directory.
        func model() throws -> (SearchModel, Opened, URL) {
            let (core, dir) = try RecordModelTests.open()
            let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
            let opened = Opened()
            return (SearchModel(core: core, delay: .milliseconds(1), defaults: defaults, opener: opened.open),
                    opened, dir)
        }

        // Test 0: The rows are the present pins in group order, then the saved asks, with a lost pin
        // left out, at most the limit of each with more said, and the owl draws them under their
        // labels in place of the empty line.
        @Test func rowsFromSaved() async throws {
            let saved: SavedAnswer = try Core.decode(fixture("saved"))
            let got = OwlRest.rows(saved)
            #expect(got.rows == [.pin(infra), .pin(infraChannel), .ask(question)])
            #expect(!got.more)
            #expect(got.rows.map(\.words) == ["infra", "#infra", question])
            #expect(OwlRest.rows(nil).rows.isEmpty && !OwlRest.rows(nil).more)
            #expect(OwlRest.limit == 10)
            let many = OwlRest.rows(try savedWith(pins: 12, asks: 3))
            #expect(many.rows.count == 13 && many.more)
            #expect(many.rows.prefix(10).allSatisfy { if case .pin = $0 { true } else { false } })
            let asks = OwlRest.rows(try savedWith(pins: 2, asks: 11))
            #expect(asks.rows.count == 12 && asks.more)
            #expect(!OwlRest.rows(try savedWith(pins: 10, asks: 10)).more)

            let (core, dir) = try RecordModelTests.open()
            defer { try? FileManager.default.removeItem(at: dir) }
            let kept = SavedModel(core: core)
            await kept.load()
            #expect(await kept.togglePin(.subject, key: "infra"))
            #expect(await kept.toggleAsk(question))
            let search = SearchModel(core: core, delay: .milliseconds(1), opener: Opened().open)
            let hosted = host(SearchView(model: search, request: WindowRequest(), saved: kept),
                              size: NSSize(width: SearchView.width, height: 500))
            defer { hosted.window.close() }
            await hosted.steady()
            #expect(search.resting)
            let drawn = try lines(hosted.render())
            for text in ["Pins", "infra", "Saved asks", question] {
                #expect(count(text, in: drawn) >= 1, "\(text) in \(drawn)")
            }
            #expect(count("Type a question", in: drawn) == 0, "\(drawn)")
            hosted.expectUntouched()
        }

        // Test 1: At rest Down marks the first row and then each next one, Up goes back, each
        // move returns the row's words, and typing, a new list, or a new core clears the mark.
        @Test func restMarkMoves() async throws {
            let (model, _, dir) = try model()
            defer { try? FileManager.default.removeItem(at: dir) }
            model.rest = OwlRest.rows(try Core.decode(fixture("saved"))).rows
            #expect(model.resting && model.restMark == nil)
            #expect(model.moveUp() == nil)
            #expect(model.moveDown() == "infra")
            #expect(model.restMark == 0 && model.restRow == .pin(infra))
            #expect(model.moveDown() == "#infra")
            #expect(model.moveDown() == question)
            #expect(model.moveDown() == nil)
            #expect(model.moveUp() == "#infra")
            model.typed("")
            #expect(model.restMark == nil)
            try await Task.sleep(for: .milliseconds(50))
            #expect(model.moveDown() == "infra")
            model.rest = model.rest
            #expect(model.restMark == nil)
            model.query = "who"
            #expect(!model.resting)
            model.query = ""
            model.empty = true
            #expect(!model.resting)
            model.empty = false
            #expect(model.resting)
            #expect(model.moveDown() == "infra")
            model.use(nil)
            #expect(model.restMark == nil)
            #expect(!model.resting)
            model.rest = []
            #expect(model.moveDown() == nil)
        }

        // Test 2: Return at rest does nothing with no mark, opens a marked pin in the window, and
        // asks a marked saved question here without keeping it in History.
        @Test func returnOnRest() async throws {
            let (model, opened, dir) = try model()
            defer { try? FileManager.default.removeItem(at: dir) }
            var pins: [SavedPin] = []
            var kept: [String] = []
            model.openPin = { pins.append($0) }
            model.onCommit = { kept.append($0) }
            model.rest = OwlRest.rows(try Core.decode(fixture("saved"))).rows
            await model.submit()
            #expect(pins.isEmpty && model.query.isEmpty && opened.urls.isEmpty)
            model.moveDown()
            await model.submit()
            #expect(pins == [infra])
            model.moveDown()
            model.moveDown()
            #expect(model.restRow == .ask(question))
            await model.submit()
            #expect(model.query == question && model.answered == question)
            #expect(!model.people.isEmpty)
            #expect(kept.isEmpty)
            #expect(pins == [infra])
            #expect(SearchView.target(infra) == .subject("infra"))
            #expect(SearchView.target(infraChannel) == .channel("infra"))
        }

        // Test 3: Down past the last person marks the first channel and clears the person mark,
        // Up from the first channel marks the last person, Return on a marked channel opens its
        // link and keeps the question, and the hint says so.
        @Test func channelsByArrow() async throws {
            let (model, opened, dir) = try model()
            defer { try? FileManager.default.removeItem(at: dir) }
            var kept: [String] = []
            model.onCommit = { kept.append($0) }
            model.query = "billing kafka"
            await model.ask(model.query)
            try #require(model.people.count == 4)
            let channel = try #require(model.channels.first)
            let url = try #require(channel.url)
            #expect(model.selected == 0 && model.channelMark == nil)
            for _ in 0..<3 { model.moveDown() }
            #expect(model.selected == 3)
            #expect(model.moveDown() == "#\(channel.name)")
            #expect(model.channelMark == 0 && model.selected == nil && model.marked == nil)
            #expect(model.markedChannel?.name == channel.name)
            #expect(model.enterHint == "Enter opens #\(channel.name) in \(ChatApp.name(for: url)).")
            while model.moveDown() != nil {}
            #expect(model.channelMark == model.channels.count - 1)
            while model.channelMark != 0 { model.moveUp() }
            #expect(model.moveUp() == model.people[3].name)
            #expect(model.selected == 3 && model.channelMark == nil)
            model.moveDown()
            await model.submit()
            #expect(opened.urls.map(\.absoluteString) == [url])
            #expect(model.detail == nil)
            #expect(kept == ["billing kafka"])
        }

        // Test 4: Tab marks the first channel and Shift Tab the first person, each once, in the
        // model and through the owl's field, where each move is spoken.
        @Test func tabToChannels() async throws {
            let (model, _, dir) = try model()
            defer { try? FileManager.default.removeItem(at: dir) }
            #expect(model.toChannels() == nil && model.toPeople() == nil)
            model.query = "billing kafka"
            await model.ask(model.query)
            let channel = try #require(model.channels.first)
            #expect(model.toChannels() == "#\(channel.name)")
            #expect(model.toChannels() == nil)
            #expect(model.toPeople() == model.people[0].name)
            #expect(model.toPeople() == nil)

            let search = try SearchWindow.open()
            defer { search.close() }
            #expect(await search.ask("billing kafka", people: 4))
            search.hosted.press(Key(characters: "\t", code: 48, modifiers: []))
            #expect(search.model.channelMark == 0 && search.model.selected == nil)
            search.hosted.press(Key(characters: "\u{19}", code: 48, modifiers: .shift))
            #expect(search.model.selected == 0 && search.model.channelMark == nil)
            #expect(search.spoken.names == ["#\(channel.name)", search.model.people[0].name])
            #expect(search.model.query == "billing kafka")
            search.hosted.expectUntouched()
        }

        // Test 5: The hints follow the mark: Window alone at rest with no mark, Open for a pin,
        // Ask for a saved question, Channels beside a marked person, and Open and People for a
        // marked channel.
        @Test func hintsFollowMark() async throws {
            let (model, _, dir) = try model()
            defer { try? FileManager.default.removeItem(at: dir) }
            func keys() -> [String] { KeyHints.owl(model).map { "\($0.key) \($0.word)" } }
            #expect(keys() == ["⌘O Window"])
            model.rest = OwlRest.rows(try Core.decode(fixture("saved"))).rows
            #expect(keys() == ["⌘O Window"])
            model.moveDown()
            #expect(keys() == ["↩ Open", "⌘O Window"])
            #expect(KeyHints.owl(model).first?.help == "Open the marked pin in the window")
            model.moveDown()
            model.moveDown()
            #expect(keys() == ["↩ Ask", "⌘O Window"])
            #expect(KeyHints.owl(model).first?.help == "Ask the marked question here")
            model.query = "billing kafka"
            await model.ask(model.query)
            #expect(keys() == ["↩ Message", "⌘↩ Person", "⇥ Channels", "⌘O Window"])
            #expect(KeyHints.owl(model)[2].help == "Mark the first channel to ask in")
            model.toChannels()
            #expect(keys() == ["↩ Open", "⇧⇥ People", "⌘O Window"])
            let url = try #require(model.markedChannel?.url)
            #expect(KeyHints.owl(model)[0].help == "Open the marked channel in \(ChatApp.name(for: url))")
            #expect(KeyHints.owl(model)[1].help == "Mark the first person again")
            #expect(KeyHint.spoken("⇧⇥") == "Shift Tab")
        }

        // Test 6: The changes line ends with See Home and More on Home reads as the note says, both
        // open the window on Home, and the window takes that as Home with no row.
        @Test func changesLineLinksHome() async throws {
            #expect(ChangesLine.sentence == "The index changed since you last looked.")
            #expect(ChangesLine.link == "See Home")
            #expect(OwlRestList.moreLink == "More on Home")
            #expect(SearchView.homeTarget == .section(.home))
            #expect(MainWindowView.place(.home) == Place(section: .home, item: nil))
            let request = WindowRequest()
            request.pending = WindowRequest.Ask(target: SearchView.homeTarget)
            #expect(request.take() == .section(.home))
            #expect(request.pending == nil)
            let hosted = host(ChangesLine {}.background(Palette.page.swiftUI),
                              size: NSSize(width: SearchView.width, height: 60))
            defer { hosted.window.close() }
            await hosted.steady()
            let drawn = try lines(hosted.render())
            #expect(count("The index changed since you last looked.", in: drawn) == 1, "\(drawn)")
            #expect(count("See Home", in: drawn) == 1, "\(drawn)")
            hosted.expectUntouched()
        }
    }
}
