import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// rest lets both the run loop and the tasks waiting on the main actor run for seconds, which settle
// alone does not, so a question waiting for typing to pause is asked.
@MainActor
func rest(_ seconds: TimeInterval) async {
    let end = Date().addingTimeInterval(seconds)
    _ = await waitFor(seconds) { Date() >= end }
}

// Gate stands between a model and its core: it lists the questions asked and holds the answers to
// the ones a test names until the test lets them go.
@MainActor
final class Gate {
    // asked are the questions asked, in order.
    var asked: [String] = []
    // held are the questions whose answers wait.
    var held: Set<String> = []
    // heldCalls are the asks whose answers wait, counted from zero in the order they came.
    var heldCalls: Set<Int> = []

    // stand puts the gate in front of model's core.
    func stand(before model: SearchModel) {
        model.answering = { [weak self] core, question in
            let answer = try await core.ask(question, limit: 5)
            guard let self else { return answer }
            let call = asked.count
            asked.append(question)
            while held.contains(question) || heldCalls.contains(call) { try? await Task.sleep(for: .milliseconds(5)) }
            return answer
        }
    }

    // count returns how many times question was asked.
    func count(_ question: String) -> Int {
        asked.filter { $0 == question }.count
    }
}

// SearchPageBench is the real Search page in a fenced window over the demo index.
@MainActor
final class SearchPageBench {
    // model answers the field.
    let model: SearchModel
    // gate lists and holds the questions asked.
    let gate = Gate()
    // links records the links the page opens.
    let links = Opened()
    // people are the ids of the people the page opened, in order.
    var people: [String] = []
    // kept are the questions handed to History, in order.
    var kept: [String] = []
    // spoken are the words handed to VoiceOver, in order.
    var spoken: [String] = []
    // hosted is the page in its fence.
    private(set) var hosted: Hosted<AnyView>!
    // dir is the demo index directory, removed by close.
    private let dir: URL

    // init hosts the page over a fresh demo index, asking once typing has paused for delay.
    init(delay: Duration = .seconds(60)) throws {
        dir = try demoDir()
        let core = try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(MemorySecrets()))
        let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
        model = SearchModel(core: core, delay: delay, defaults: defaults, opener: links.open)
        gate.stand(before: model)
        model.onCommit = { [weak self] in self?.kept.append($0) }
        let page = SearchPage(model: model, openPerson: { [weak self] in self?.people.append($0) },
                              speak: { [weak self] in self?.spoken.append($0) })
        hosted = host(AnyView(page), size: NSSize(width: 900, height: 700))
    }

    // replace deletes what the field holds and types text, one key at a time.
    func replace(with text: String) {
        for _ in 0..<model.query.count { hosted.press(.delete) }
        hosted.type(text)
    }

    // close takes the window down and removes the demo index.
    func close() {
        hosted.window.close()
        try? FileManager.default.removeItem(at: dir)
    }
}

extension ViewTests {
    // ReturnKeyTests check that Return acts only on the answer to what the field holds, on the
    // Search page and in the owl, and that the field never asks a question twice.
    @MainActor
    @Suite
    struct ReturnKeyTests {
        // Test 0: Return pressed before the answer changes opens the first person for the question
        // in the field, not the one marked for the question before it, and History keeps only the
        // question acted on.
        @Test func returnOpensTheNewQuestionsPerson() async throws {
            let page = try SearchPageBench()
            defer { page.close() }
            await page.model.askSaved("billing")
            try #require(page.model.people.count == 3)
            page.replace(with: "terraform")
            #expect(page.model.answered == "billing")
            page.hosted.press(.enter)
            #expect(await waitFor(3) { !page.people.isEmpty })
            #expect(page.model.people.first?.name == "Carol Lee")
            #expect(page.people == page.model.people.prefix(1).map(\.id))
            #expect(page.kept == ["terraform"])
            page.hosted.expectUntouched()
        }

        // Test 1: Return pressed just before the pause ends asks once and opens the person, even
        // when the answer takes longer than the pause.
        @Test func returnBeatsThePause() async throws {
            let page = try SearchPageBench(delay: .milliseconds(200))
            defer { page.close() }
            page.gate.heldCalls = [0, 1]
            page.hosted.type("terraform")
            page.hosted.press(.enter)
            await rest(0.5)
            page.gate.heldCalls = [1]
            #expect(await waitFor(3) { !page.people.isEmpty })
            #expect(page.people == page.model.people.prefix(1).map(\.id))
            page.gate.heldCalls = []
            #expect(page.gate.count("terraform") == 1)
        }

        // Test 2: Return on a question already on its way waits for that answer and asks nothing
        // more.
        @Test func returnJoinsTheAnswerOnItsWay() async throws {
            let page = try SearchPageBench(delay: .milliseconds(200))
            defer { page.close() }
            page.gate.held = ["terraform"]
            page.hosted.type("terraform")
            #expect(await waitFor(3) { page.gate.count("terraform") == 1 })
            page.hosted.press(.enter)
            await rest(0.1)
            #expect(page.people.isEmpty)
            page.gate.held = []
            #expect(await waitFor(3) { !page.people.isEmpty })
            #expect(page.people == page.model.people.prefix(1).map(\.id))
            #expect(page.gate.count("terraform") == 1)
        }

        // Test 3: Typing while Return's answer is on its way drops the Return: no one opens and
        // History keeps nothing.
        @Test func typingOnDropsTheReturn() async throws {
            let page = try SearchPageBench()
            defer { page.close() }
            page.gate.held = ["terraform"]
            page.hosted.type("terraform")
            page.hosted.press(.enter)
            #expect(await waitFor(3) { page.gate.count("terraform") == 1 })
            page.hosted.type(" x")
            page.gate.held = []
            await rest(0.4)
            #expect(page.model.query != "terraform")
            #expect(page.people.isEmpty)
            #expect(page.kept.isEmpty)
        }

        // Test 4: Return on an unchanged question opens the person Down marked, and on an emptied
        // field it opens no one.
        @Test func returnKeepsTheMarkAndIgnoresEmpty() async throws {
            let page = try SearchPageBench()
            defer { page.close() }
            await page.model.askSaved("billing")
            await rest(0.1)
            page.hosted.press(.down)
            page.hosted.press(.enter)
            #expect(await waitFor(3) { !page.people.isEmpty })
            #expect(page.people == [page.model.people[1].id])
            #expect(page.gate.count("billing") == 1)
            page.replace(with: "")
            page.hosted.press(.enter)
            await rest(0.2)
            #expect(page.people.count == 1)
            #expect(page.kept == ["billing"])
        }

        // Test 5: Return opens a marked channel while the answer is for the field, and never the
        // channel marked for the question before it.
        @Test func returnOnAChannel() async throws {
            let page = try SearchPageBench()
            defer { page.close() }
            await page.model.askSaved("billing kafka")
            await rest(0.1)
            page.model.toChannels()
            let link = try #require(page.model.markedChannel?.url)
            page.hosted.press(.enter)
            #expect(await waitFor(3) { !page.links.urls.isEmpty })
            #expect(page.links.urls.map(\.absoluteString) == [link])
            page.replace(with: "terraform")
            page.hosted.press(.enter)
            #expect(await waitFor(3) { !page.people.isEmpty })
            #expect(page.links.urls.count == 1)
            #expect(page.kept == ["billing kafka", "terraform"])
        }

        // Test 6: With no one in the answer, Return opens the closest person by name, and no one
        // when no name is close either.
        @Test func returnOnClosestOrNobody() async throws {
            let page = try SearchPageBench()
            defer { page.close() }
            page.hosted.type("vance")
            page.hosted.press(.enter)
            #expect(await waitFor(3) { !page.people.isEmpty })
            #expect(page.people == page.model.closest.prefix(1).map(\.id))
            page.replace(with: "zzqx")
            page.hosted.press(.enter)
            #expect(await waitFor(3) { page.model.message != nil })
            await rest(0.1)
            #expect(page.people.count == 1)
            #expect(page.kept == ["vance"])
        }

        // Test 7: The owl drops a Return overtaken by more typing too, for Return and for
        // Command-Return.
        @Test(arguments: [false, true]) func owlDropsAnOvertakenReturn(command: Bool) async throws {
            let search = try SearchWindow.open(delay: .seconds(60))
            defer { search.close() }
            let gate = Gate()
            gate.stand(before: search.model)
            gate.held = ["terraform"]
            search.hosted.type("terraform")
            search.hosted.press(command ? .commandEnter : .enter)
            #expect(await waitFor(3) { gate.count("terraform") == 1 })
            search.hosted.type(" x")
            gate.held = []
            await rest(0.4)
            #expect(search.opened.urls.isEmpty)
            #expect(search.model.detail == nil)
        }

        // Test 8: An example question is asked once, so a mark moved right after the answer stays
        // where it was put.
        @Test func exampleIsAskedOnce() async throws {
            let page = try SearchPageBench(delay: .milliseconds(200))
            defer { page.close() }
            await page.model.askSaved("billing")
            page.hosted.press(.down)
            #expect(page.model.selected == 1)
            await rest(0.4)
            #expect(page.gate.asked == ["billing"])
            #expect(page.model.selected == 1)
            page.hosted.press(.enter)
            #expect(await waitFor(3) { !page.people.isEmpty })
            #expect(page.kept == ["billing"])
        }

        // Test 9: Typing back to the answered question asks nothing, and the answer on its way to
        // the question between never lands. An index that changed is still asked again.
        @Test func typingBackKeepsTheAnswer() async throws {
            let page = try SearchPageBench(delay: .milliseconds(200))
            defer { page.close() }
            await page.model.askSaved("kafka")
            let people = page.model.people.map(\.id)
            await rest(0.3)
            page.gate.held = ["kafka x"]
            page.hosted.type(" x")
            #expect(await waitFor(3) { page.gate.count("kafka x") == 1 })
            page.hosted.press(.delete)
            page.hosted.press(.delete)
            page.gate.held = []
            await rest(0.5)
            #expect(page.model.query == "kafka")
            #expect(page.model.answered == "kafka")
            #expect(page.model.people.map(\.id) == people)
            #expect(!page.model.asking)
            #expect(page.gate.count("kafka") == 1)
            await page.model.reask()
            #expect(page.gate.count("kafka") == 2)
        }

        // Test 10: Down and Up on the Search page speak the name they mark, once each, and a key that
        // moves nothing says nothing.
        @Test func arrowsSpeak() async throws {
            let page = try SearchPageBench()
            defer { page.close() }
            await page.model.askSaved("billing")
            let names = page.model.people.map(\.name)
            try #require(names.count > 1)
            page.hosted.press(.up)
            #expect(page.spoken.isEmpty)
            page.hosted.press(.down)
            #expect(page.spoken == [names[1]])
            page.hosted.press(.up)
            #expect(page.spoken == [names[1], names[0]])
        }
    }
}
