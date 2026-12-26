import Foundation

// SearchModel drives the menu bar search: typing asks who to talk to, a row shows that person,
// the arrow keys mark a row, and Enter opens a conversation with the marked person in their own
// app.
@MainActor
public final class SearchModel: ObservableObject {
    // query is the text in the search field.
    @Published public var query = ""
    // people are the people the last answered query suggests, best first, with the deactivated
    // ones last.
    @Published public private(set) var people: [AskPerson] = []
    // channels are the channels the last answered query suggests, best first.
    @Published public private(set) var channels: [AskChannel] = []
    // teams are the owners of record the last answered query names. They are shown, never opened.
    @Published public private(set) var teams: [AskTeam] = []
    // closest are the people whose name or details hold the question, shown under "Closest by
    // name" when the answer names no one, such as a colleague asked for by first name alone.
    @Published public private(set) var closest: [SearchResult] = []
    // detail is the person shown in place of the results, nil while the results show.
    @Published public private(set) var detail: PersonDetail?
    // risk is what the record shows resting on the person shown, nil while it is read, when no
    // person shows, or when it could not be read.
    @Published public private(set) var risk: PersonRisk?
    // selected is the index into people of the row the arrow keys mark, nil when there is no one.
    // A new answer marks the first row.
    @Published public private(set) var selected: Int?
    // channelMark is the channel row Return acts on, nil when a person or nothing is marked. At
    // most one of selected and channelMark is set.
    @Published public private(set) var channelMark: Int?
    // rest is the pins and saved asks the owl shows while its field is empty. A new list clears
    // the mark on it.
    @Published public var rest: [OwlRestRow] = [] {
        didSet { restMark = nil }
    }
    // restMark is the resting row Return acts on, nil before Down marks one.
    @Published public private(set) var restMark: Int?
    // message says why there is nothing to show, such as an index not built yet.
    @Published public private(set) var message: String?
    // changes say who and what joined or left since the menu last closed.
    @Published public private(set) var changes: [String] = []
    // sample says the index holds the sample company, so the window can say so.
    @Published public var sample = false
    // offersExamples says Search shows the example questions: the sample company is loaded and the
    // field holds nothing.
    public var offersExamples: Bool { sample && query.isEmpty }
    // empty says the open index holds no one yet, so the window can point to Settings.
    @Published public var empty = false
    // failedSources names the sources that failed their last refresh, empty when none did.
    @Published public var failedSources: [String] = []
    // me says which record in the index is the user's own, nil until loadMe reads it or when it
    // could not be read.
    @Published public private(set) var me: MyRecord?
    // asking says a question is being answered, so the window can show its late spinner.
    @Published public private(set) var asking = false
    // failure says why the last question could not be read from the index, nil when it was. An
    // index not built yet is not a failure and shows as message.
    @Published public private(set) var failure: String?

    // asks counts questions asked, so only the newest one ends asking.
    private var asks = 0
    // core answers the questions, nil when the data directory did not open.
    private var core: Core?
    // opener opens a link in its own app and reports whether it did.
    private let opener: (URL) -> Bool
    // delay is how long typing must pause before a question is asked.
    private let delay: Duration
    // look keeps the last look across launches.
    private let look: LastLook
    // pending is the debounced question waiting for typing to pause.
    private var pending: Task<Void, Never>?
    // Flight is a question on its way to an answer.
    private struct Flight {
        // text is the question as the field held it.
        let text: String
        // generation is the step the question was asked in. A later step leaves its answer out.
        let generation: Int
        // task ends once the answer has landed or been left out.
        let task: Task<Void, Never>
    }

    // flight is the last question asked, nil before the first.
    private var flight: Flight?
    // answered is the query the shown results answer.
    public private(set) var answered = ""
    // generation counts questions asked and people looked up, so an older answer never replaces
    // what the window moved on to.
    private var generation = 0
    // lookedRead reports whether the last open read the changes, so a close never moves the last
    // look past changes nobody saw.
    private var lookedRead = false
    // committed says the answer shown has been handed to onCommit, so it is handed over once.
    private var committed = false
    // onCommit hears the answered question once per answer, at the points a person acts on it.
    public var onCommit: ((String) -> Void)?
    // answering asks the core a question. Tests replace it to hold an answer on its way.
    var answering: (Core, String) async throws -> AskAnswer = { try await $0.ask($1, limit: 5) }
    // reading reads the person with an id. Tests replace it to hold a read on its way.
    var reading: (Core, String) async throws -> PersonDetail = { try await $0.person($1) }
    // openPin opens the window on a pin Return acts on while the field is empty.
    public var openPin: ((SavedPin) -> Void)?

    // init builds a model over core that opens links with opener. A nil core shows openError.
    public init(core: Core?, openError: String? = nil, delay: Duration = .milliseconds(250),
                defaults: UserDefaults = .standard, opener: @escaping (URL) -> Bool) {
        self.core = core
        self.opener = opener
        self.delay = delay
        look = LastLook(defaults: defaults)
        if core == nil {
            message = openError ?? "The index did not open."
        }
    }

    // use swaps in core, such as the fresh one a wipe opens, and clears the field and what the
    // old one answered, so no question shows without its answer.
    public func use(_ core: Core?, openError: String? = nil) {
        self.core = core
        pending?.cancel()
        pending = nil
        generation += 1
        query = ""
        people = []
        channels = []
        teams = []
        closest = []
        detail = nil
        risk = nil
        selected = nil
        channelMark = nil
        restMark = nil
        changes = []
        me = nil
        answered = ""
        committed = false
        asks += 1
        asking = false
        failure = nil
        message = core == nil ? (openError ?? "The index is not open.") : nil
    }

    // loadMe reads which record in the index is the user's own, and says why when it cannot. A
    // message from an earlier read is cleared first, so it never stands for this one.
    public func loadMe() async {
        guard let core else { return }
        message = nil
        do {
            me = try await core.myRecord()
        } catch {
            me = nil
            message = Self.describe(error)
        }
    }

    // showMe shows the user's own record in place of the results, and does nothing when no
    // record is tied.
    public func showMe() async {
        guard let me, me.isTied else { return }
        await select(me.person)
    }

    // ownChannels returns the channels person has posted in only when person is the user's own
    // tied record, and nothing for anyone else.
    public func ownChannels(_ person: PersonDetail) -> [String] {
        guard let me, me.isTied, me.person == person.id else { return [] }
        return person.channels ?? []
    }

    // claimMe picks the person with id as the user's own record, once, and says why when the core
    // refuses, such as when a sign-in already names a record.
    public func claimMe(_ id: String, now: Date = Date()) async {
        guard let core else { return }
        do {
            me = try await core.claimSelf(id, now: now)
            message = nil
        } catch {
            message = Self.describe(error)
        }
    }

    // forgetMe removes the user's own record from the index and everything kept beside it, keeps
    // it out of every later index, goes back from the person page, and reports whether it did.
    @discardableResult
    public func forgetMe() async -> Bool {
        guard let core, let me, me.isTied else { return false }
        do {
            self.me = try await core.forgetPerson(me.person)
            back()
            return true
        } catch {
            message = Self.describe(error)
            return false
        }
    }

    // opened answers the shown question again, since the index may have changed while the window
    // was closed, then shows what changed since the last look. The first open ever starts the
    // clock and shows nothing, since everything would count as new. A read that fails starts
    // nothing and moves nothing, so what changed still shows on the next open.
    public func opened(now: Date = Date()) async {
        lookedRead = false
        guard let core else { return }
        if !answered.isEmpty {
            await reask()
        }
        let last = look.read()
        guard let answer = try? await core.changes(since: last ?? now) else { return }
        lookedRead = true
        look.start(now: now)
        changes = last == nil ? [] : ChangeSummary.lines(answer.changes)
    }

    // closed moves the last look to now, if the open that this close ends read the changes.
    public func closed(now: Date = Date()) {
        guard lookedRead else { return }
        look.move(now: now)
    }

    // typed asks about text once typing pauses, replacing any question still waiting. A question
    // already answered, or already on its way, is not asked again, so the mark stays where it is.
    // Typing back to the answered question leaves out the answer on its way to the one between, and
    // counts as asking it again, so acting on it keeps it again.
    public func typed(_ text: String) {
        if text == answered { committed = false }
        restMark = nil
        pending?.cancel()
        pending = nil
        if onItsWay(text) != nil { return }
        if holds(text) {
            if let flight, flight.generation == generation { drop() }
            return
        }
        pending = Task { [delay] in
            try? await Task.sleep(for: delay)
            guard !Task.isCancelled, !self.holds(text), self.onItsWay(text) == nil else { return }
            await self.ask(text)
        }
    }

    // holds reports whether the answer shown is for text. An empty field has no answer, and a
    // question that could not be read is still to be asked.
    private func holds(_ text: String) -> Bool {
        answered == text && failure == nil && !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    // onItsWay returns the question on its way when it is text and its answer will still land.
    private func onItsWay(_ text: String) -> Flight? {
        guard let flight, flight.generation == generation, flight.text == text else { return nil }
        return flight
    }

    // drop leaves out the answer on its way.
    private func drop() {
        generation += 1
        asks += 1
        asking = false
        flight = nil
    }

    // settled makes the answer shown the one for what the field holds, and reports whether it is.
    // The question waiting for typing to pause is canceled. An answer for other text is replaced by
    // asking now, or by waiting for the same question when it is already on its way. It reports
    // false when the field or the window moved on meanwhile, so the key that asked is dropped.
    private func settled() async -> Bool {
        pending?.cancel()
        pending = nil
        let text = query
        if answered != text {
            if let flight = onItsWay(text) {
                await flight.task.value
            } else {
                await ask(text)
            }
        }
        return query == text && answered == text
    }

    // ask answers text now and shows the result list.
    public func ask(_ text: String) async { await ask(text, again: false) }

    // ask answers text now. again says the app asks it and not a person, so an answer already handed
    // to onCommit is not handed over a second time.
    private func ask(_ text: String, again: Bool) async {
        generation += 1
        let mine = generation
        let task = Task { await self.answer(text, mine, again: again) }
        flight = Flight(text: text, generation: mine, task: task)
        await task.value
        if flight?.generation == mine { flight = nil }
    }

    // answer reads the answer to text and shows it, if step mine is still current.
    private func answer(_ text: String, _ mine: Int, again: Bool) async {
        guard mine == generation else { return }
        let kept = again && text == answered
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        detail = nil
        risk = nil
        guard let core else { return }
        guard !trimmed.isEmpty else {
            show(people: [], channels: [], teams: [], message: nil, for: text, kept: kept)
            return
        }
        asks += 1
        let ticket = asks
        asking = true
        defer { if ticket == asks { asking = false } }
        do {
            let answer = try await answering(core, trimmed)
            guard mine == generation else { return }
            // The departed close the people list, so the order reads as one list with them at
            // the bottom, each marked.
            let people = (answer.people ?? []) + (answer.departed ?? [])
            let channels = answer.channels ?? []
            let teams = answer.teams ?? []
            let empty = people.isEmpty && channels.isEmpty && teams.isEmpty
            var nearest: [SearchResult] = []
            if empty {
                nearest = await nameMatches(trimmed)
                guard mine == generation else { return }
            }
            let none = empty && nearest.isEmpty ? "No one matches \"\(trimmed)\" yet." : nil
            show(people: people, channels: channels, teams: teams, closest: nearest, message: none,
                 for: text, kept: kept)
        } catch {
            guard mine == generation else { return }
            let why = Self.describe(error)
            show(people: [], channels: [], teams: [], message: why, for: text, kept: kept)
            failure = Self.failure(why)
        }
    }

    // failure returns why as a failed read, or nil when it says the index is not built yet,
    // which is a state the page shows and not a failure.
    static func failure(_ why: String) -> String? {
        why == noIndex ? nil : why
    }

    // nameMatches finds up to five people whose name, email, title, team, or topics hold text,
    // best first, through the name search the command line falls back to. It leaves out teams and
    // channels, which have no page to show, and returns none when the search fails, since the
    // window then says no one matches, which is still true of the answer.
    private func nameMatches(_ text: String) async -> [SearchResult] {
        guard let core, let found = try? await core.search(text, limit: 5) else { return [] }
        return (found.results ?? []).filter { $0.kind == "person" }
    }

    // reask answers the field again from the index as it now stands, such as after an index run
    // or a sample load. No person asked, so a question handed to onCommit is not handed over again.
    // It does nothing while a person shows or the field is empty, and a question still waiting for
    // typing to pause is asked now in its place.
    public func reask() async {
        guard detail == nil, !query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return }
        pending?.cancel()
        pending = nil
        await ask(query, again: true)
    }

    // submit acts on the person shown, if the field still holds the question that led there, by
    // opening their first contact link, and does nothing when they have none. Otherwise it
    // answers the field if its results are stale, then opens the marked person's first link,
    // showing that person when there is no link. A team is never the target: with no person in
    // the answer, Enter does nothing. Typing on before the answer lands drops the key.
    public func submit() async {
        pending?.cancel()
        if detail == nil, query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            await actOnRest()
            return
        }
        if let detail, answered == query {
            commit()
            let links = Self.contactLinks(detail.links ?? [], deactivated: detail.isDeactivated)
            if let link = MessageLink.preferred(links) {
                openLink(link)
            }
            return
        }
        guard await settled() else { return }
        commit()
        if openMarkedChannel() { return }
        guard let target = marked else { return }
        await open(target.id)
    }

    // openMarkedChannel opens the marked channel's link, when it has one the app opens, and reports
    // whether a channel is marked.
    private func openMarkedChannel() -> Bool {
        guard let channel = markedChannel else { return false }
        if let url = channel.url, Self.openable(url) != nil { openLink(url) }
        return true
    }

    // submitOnPage is Return on the Search page. It settles the answer as submit does, keeps the
    // question, and returns the id of the person whose page to open: the marked one, or the closest
    // by name when the answer has no one. It returns nil when there is no one to open, when it
    // opened the marked channel instead, and for an empty field. A question that could not be read
    // is asked again. A canceled task drops the key, though its answer still lands.
    public func submitOnPage() async -> String? {
        guard !query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return nil }
        if answered == query, failure != nil { await ask(query) }
        guard await settled(), !Task.isCancelled else { return nil }
        commit()
        if openMarkedChannel() { return nil }
        return marked?.id ?? closest.first?.id
    }

    // answerText is the shown answer as plain text, in the order and under the headings the
    // Search page uses, or nil when no answer is shown.
    public var answerText: String? {
        Self.text(question: answered, people: people, channels: channels, teams: teams, closest: closest)
    }

    // text writes an answer as plain text: the question, then each table that has rows. A person
    // is a name, a role, and the reasons, the same as the page, with no number of the app's own.
    // It returns nil when every table is empty.
    static func text(question: String, people: [AskPerson], channels: [AskChannel], teams: [AskTeam],
                     closest: [SearchResult]) -> String? {
        guard !(people.isEmpty && channels.isEmpty && teams.isEmpty && closest.isEmpty) else { return nil }
        var blocks = ["Who to ask: \(question.trimmingCharacters(in: .whitespacesAndNewlines))"]
        if !closest.isEmpty {
            let rows = closest.map { result in
                line(result.name, [result.title, result.team].compactMap { $0 }.filter { !$0.isEmpty }
                    .joined(separator: ", "))
            }
            blocks.append((["Closest by name"] + rows).joined(separator: "\n"))
        }
        let open = people.filter { !$0.isDeactivated }
        let closed = people.filter(\.isDeactivated)
        if !open.isEmpty {
            blocks.append((["People, best match first"] + open.map(personLines)).joined(separator: "\n"))
        }
        if !closed.isEmpty {
            blocks.append((["Account closed"] + closed.map(personLines)).joined(separator: "\n"))
        }
        if !channels.isEmpty {
            let rows = channels.map { channel in
                let head = "\(ChatApp.label(channel.name)) (\(ChatApp.name(for: channel.url)))"
                let topic = channel.topic.map { "\(head): \($0)" } ?? head
                return channel.url.map { "\(topic)\n  \($0)" } ?? topic
            }
            blocks.append((["Ask in"] + rows).joined(separator: "\n"))
        }
        if !teams.isEmpty {
            blocks.append((["Teams of record"] + teams.map { line($0.name, $0.team ?? "") }).joined(separator: "\n"))
        }
        return blocks.joined(separator: "\n\n") + "\n"
    }

    // personLines is a person's name and role on one line and the reasons indented under it. A
    // closed account is already under its group's label, so its role carries no mark.
    private static func personLines(_ person: AskPerson) -> String {
        let head = line(person.name, person.groupedRole)
        let reasons = person.reasons ?? []
        return reasons.isEmpty ? head : "\(head)\n  \(reasons.joined(separator: " · "))"
    }

    // line joins a name and its second text with a comma, or gives the name alone.
    private static func line(_ name: String, _ second: String) -> String {
        second.isEmpty ? name : "\(name), \(second)"
    }

    // marked is the person the marked row shows, nil when there is no one to mark.
    public var marked: AskPerson? {
        guard let selected, people.indices.contains(selected) else { return nil }
        return people[selected]
    }

    // markedChannel is the channel the marked channel row shows, nil when no channel is marked.
    public var markedChannel: AskChannel? {
        guard let channelMark, channels.indices.contains(channelMark) else { return nil }
        return channels[channelMark]
    }

    // resting says the owl shows its pins and saved asks: the field is empty, no person shows, the
    // index is not empty, nothing needs saying, and there is something to show.
    public var resting: Bool {
        query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && detail == nil && !empty
            && message == nil && !rest.isEmpty
    }

    // restRow is the resting row the mark is on, nil when none is marked.
    public var restRow: OwlRestRow? {
        guard let restMark, rest.indices.contains(restMark) else { return nil }
        return rest[restMark]
    }

    // moveDown marks the next row and returns the words VoiceOver speaks for it, nil when the mark
    // did not move. Past the last person it marks the first channel, and while the owl rests the
    // first Down marks its first row.
    @discardableResult
    public func moveDown() -> String? {
        guard detail == nil else { return nil }
        if resting {
            return markRest(restMark.map { min($0 + 1, rest.count - 1) } ?? 0)
        }
        if let selected {
            if selected < people.count - 1 { return markPerson(selected + 1) }
            return channels.isEmpty ? nil : markChannel(0)
        }
        if let channelMark {
            return markChannel(min(channelMark + 1, channels.count - 1))
        }
        return nil
    }

    // moveUp marks the row before and returns the words VoiceOver speaks for it, nil when the mark
    // did not move. Up from the first channel marks the last person.
    @discardableResult
    public func moveUp() -> String? {
        guard detail == nil else { return nil }
        if resting {
            guard let restMark else { return nil }
            return markRest(max(restMark - 1, 0))
        }
        if let selected {
            return markPerson(max(selected - 1, 0))
        }
        if let channelMark {
            if channelMark > 0 { return markChannel(channelMark - 1) }
            return people.isEmpty ? nil : markPerson(people.count - 1)
        }
        return nil
    }

    // toChannels marks the first channel and returns its words, nil when there is none or it is
    // marked already.
    @discardableResult
    public func toChannels() -> String? {
        guard detail == nil, !channels.isEmpty, channelMark != 0 else { return nil }
        return markChannel(0)
    }

    // toPeople marks the first person and returns their name, nil when there is none or they are
    // marked already.
    @discardableResult
    public func toPeople() -> String? {
        guard detail == nil, !people.isEmpty, selected != 0 else { return nil }
        return markPerson(0)
    }

    // markPerson marks the person on row and returns their name, nil when they were marked
    // already.
    private func markPerson(_ row: Int) -> String? {
        guard people.indices.contains(row), row != selected else { return nil }
        selected = row
        channelMark = nil
        return people[row].name
    }

    // markChannel marks the channel on row and returns its label, nil when it was marked already.
    private func markChannel(_ row: Int) -> String? {
        guard channels.indices.contains(row), row != channelMark else { return nil }
        channelMark = row
        selected = nil
        return ChatApp.label(channels[row].name)
    }

    // markRest marks the resting row and returns its words, nil when it was marked already.
    private func markRest(_ row: Int) -> String? {
        guard rest.indices.contains(row), row != restMark else { return nil }
        restMark = row
        return rest[row].words
    }

    // actOnRest acts on the marked resting row: a pin opens in the window, and a saved question is
    // put in the field and asked here. With no mark it does nothing.
    public func actOnRest() async {
        switch restRow {
        case .pin(let pin): openPin?(pin)
        case .ask(let question): await askSaved(question)
        case nil: break
        }
    }

    // askSaved puts a saved question in the field and asks it here. Asking alone keeps nothing in
    // History.
    public func askSaved(_ question: String) async {
        query = question
        await ask(question)
    }

    // showMarked shows the marked person in place of the results, which Command-Return does. As
    // with Enter, a question still waiting for typing to pause is asked first, so the person shown
    // is from the answer to what the field holds.
    public func showMarked() async {
        guard detail == nil, await settled() else { return }
        commit()
        guard let target = marked else { return }
        await select(target.id)
    }

    // commit hands the answered question to onCommit, once per answer, and only when the answer
    // has a row: people, channels, teams, or the closest names. A question asked and left alone
    // is never committed.
    public func commit() {
        let question = answered.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !committed, !question.isEmpty,
              !(people.isEmpty && channels.isEmpty && teams.isEmpty && closest.isEmpty) else { return }
        committed = true
        onCommit?(question)
    }

    // escape goes back from a person to the results and reports whether it did, so the key does
    // whatever it did before everywhere else.
    public func escape() -> Bool {
        guard detail != nil else { return false }
        back()
        return true
    }

    // enterHint says what Enter does in the window as it stands, nil when it does nothing. It
    // promises a message only for a person with a link the app opens, and says Enter shows the
    // person otherwise.
    public var enterHint: String? {
        guard let detail else {
            if answered == query, let channel = markedChannel {
                guard let url = channel.url, Self.openable(url) != nil else { return nil }
                return "Enter opens \(ChatApp.label(channel.name)) in \(ChatApp.name(for: url))."
            }
            let nobody = query.isEmpty || (answered == query && people.isEmpty)
            if nobody {
                return nil
            }
            // Stale results are answered again on Enter, which marks the first row anew, so who
            // that is, and whether they can be messaged, is not known yet.
            guard answered == query, let selected, let target = marked else {
                return "Enter opens the first person."
            }
            let verb = target.isReachable ? "messages" : "shows"
            return "Enter \(verb) \(selected > 0 ? target.name : "the first person")."
        }
        let links = Self.contactLinks(detail.links ?? [], deactivated: detail.isDeactivated)
        return links.isEmpty ? nil : "Enter messages this person."
    }

    // open looks up the person with id and opens their preferred link, Slack before Teams before
    // any other link the app allows, showing them when there is none or it does not open.
    public func open(_ id: String) async {
        let mine = nextGeneration()
        guard let person = await lookUp(id, mine), mine == generation else { return }
        // A deactivated person has no message link to follow, so they are shown instead.
        let links = Self.contactLinks(person.links ?? [], deactivated: person.isDeactivated)
        if let link = MessageLink.preferred(links), let url = Self.openable(link), opener(url) {
            return
        }
        show(person)
        await showRisk(person.id, mine)
    }

    // select shows the person with id in place of the results, and marks their row when they are
    // in the results, so a click moves the mark the way the arrow keys do.
    public func select(_ id: String) async {
        if let row = people.firstIndex(where: { $0.id == id }) {
            selected = row
        }
        commit()
        let mine = nextGeneration()
        guard let person = await lookUp(id, mine), mine == generation else { return }
        show(person)
        await showRisk(person.id, mine)
    }

    // back returns from a person to the results, and a lookup still running stays out of it.
    public func back() {
        generation += 1
        detail = nil
        risk = nil
        message = nil
    }

    // openLink opens one of the shown links, or says it could not, and reports whether it opened.
    @discardableResult
    public func openLink(_ link: String) -> Bool {
        commit()
        guard let url = Self.openable(link), opener(url) else {
            message = Self.notOpened(link)
            return false
        }
        message = nil
        return true
    }

    // notOpened says link did not open.
    nonisolated public static func notOpened(_ link: String) -> String { "Could not open \(link)." }

    // openableSchemes are the only link schemes the app opens, since links come from servers and
    // Enter opens without asking.
    nonisolated private static let openableSchemes: Set<String> = ["https", "http", "slack", "mailto"]

    // openable returns link as a URL when its scheme is one the app opens, and nil otherwise.
    nonisolated public static func openable(_ link: String) -> URL? {
        guard let url = URL(string: link), let scheme = url.scheme?.lowercased(),
              openableSchemes.contains(scheme) else { return nil }
        return url
    }

    // contactLinks returns the links worth a button: the ones the app opens, without any Slack or
    // Teams message link for a deactivated person, since a message there can no longer reach them.
    public static func contactLinks(_ links: [String], deactivated: Bool) -> [String] {
        links.filter { link in
            openable(link) != nil && !(deactivated && MessageLink.app(for: link) != nil)
        }
    }

    // nextGeneration starts a new step in the window and returns its number.
    private func nextGeneration() -> Int {
        generation += 1
        return generation
    }

    // lookUp returns the person with id, or nil after showing why not, if step mine is still current.
    private func lookUp(_ id: String, _ mine: Int) async -> PersonDetail? {
        guard let core else { return nil }
        do {
            return try await reading(core, id)
        } catch {
            if mine == generation {
                message = Self.describe(error)
            }
            return nil
        }
    }

    // show puts person in place of the results and clears any older message, and any risk that is
    // someone else's. The same person read again keeps theirs until the new one is in.
    private func show(_ person: PersonDetail) {
        if detail?.id != person.id { risk = nil }
        detail = person
        message = nil
    }

    // showRisk reads what the record shows resting on the person with id and shows it, if step
    // mine is still current. The person stays shown either way, and a read that fails says why.
    private func showRisk(_ id: String, _ mine: Int) async {
        guard let core else { return }
        do {
            let answer = try await core.departure(id)
            guard mine == generation else { return }
            risk = PersonRisk(answer)
        } catch {
            if mine == generation {
                risk = nil
                message = Self.describe(error)
            }
        }
    }

    // show replaces the result list with the answer to text and clears any older failure. kept says
    // the app asked the question shown again, so whether it was handed to onCommit stands.
    private func show(people: [AskPerson], channels: [AskChannel], teams: [AskTeam],
                      closest: [SearchResult] = [], message: String?, for text: String, kept: Bool) {
        failure = nil
        self.people = people
        self.channels = channels
        self.teams = teams
        self.closest = closest
        self.message = message
        selected = people.isEmpty ? nil : 0
        channelMark = people.isEmpty && !channels.isEmpty ? 0 : nil
        answered = text
        if !kept { committed = false }
    }

    // noIndex says where to go when nothing is indexed yet.
    public static let noIndex = "Nothing is indexed yet. Open Settings to pick a folder, add a token, or load the sample company."

    // describe turns a core error into a sentence for the window: no internal prefix, no path into
    // the app's container, a capital, and an ending. dataDir is where the app keeps its index.
    static func describe(_ error: Error, dataDir: URL = DataDir.url) -> String {
        let text = plain(error, dataDir: dataDir)
        return text.prefix(1).uppercased() + text.dropFirst()
    }

    // plain is describe with the first letter as the core wrote it, for a sentence that follows a
    // source's name.
    static func plain(_ error: Error, dataDir: URL = DataDir.url) -> String {
        var text = (error as NSError).localizedDescription
            .replacingOccurrences(of: dataDir.path + "/", with: "")
            .replacingOccurrences(of: dataDir.path, with: "the data folder")
        if text.hasPrefix("core: no index yet") {
            return noIndex
        }
        if text.hasPrefix("core: ") {
            text.removeFirst("core: ".count)
            text = text.replacing(#/^index [a-z-]+: /#, with: "")
        }
        text = reason(text)
        return text.isEmpty ? "Something went wrong." : ended(text)
    }

    // ended closes text with a full stop unless it already ends a sentence.
    nonisolated static func ended(_ text: String) -> String {
        text.last.map { ".!?".contains($0) } == true ? text : "\(text)."
    }

    // reason is a source's error, as the core words or records it, without the core's own label
    // for a source that said no. The words after it already say which source and what to do.
    nonisolated static func reason(_ error: String) -> String {
        let label = "source rejected the request: "
        return error.hasPrefix(label) ? String(error.dropFirst(label.count)) : error
    }
}
