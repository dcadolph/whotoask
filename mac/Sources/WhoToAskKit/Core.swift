import Foundation
import WhoToAskCore

// ProgressLines hands the core's progress lines to a closure.
final class ProgressLines: NSObject, CoreProgressProtocol {
    // lineHandler receives each line.
    private let lineHandler: @Sendable (String) -> Void

    // init wraps line.
    init(line: @escaping @Sendable (String) -> Void) {
        lineHandler = line
    }

    // line receives one line from the core.
    func line(_ text: String?) {
        lineHandler(text ?? "")
    }
}

// Core is an opened data directory with typed, async calls off the main thread. Questions run on
// a concurrent queue and Index and Refresh on a serial one, so a refresh never overlaps an index
// and a question never waits behind either: the handle answers from the old index while a
// refresh builds the new one.
public final class Core: @unchecked Sendable {
    // handle is the bound Go handle every call goes through.
    private let handle: CoreHandle
    // reads runs questions, several at once.
    private let reads = DispatchQueue(label: "com.dcadolph.whotoask.core.reads", attributes: .concurrent)
    // writes runs Index and Refresh one at a time.
    private let writes = DispatchQueue(label: "com.dcadolph.whotoask.core.writes")
    // saves runs the writes to pins, saved asks, pages, history, and out-of-date marks one at a
    // time, apart from writes, so none of them waits behind a refresh.
    private let saves = DispatchQueue(label: "com.dcadolph.whotoask.core.saves")

    // init wraps a handle already opened.
    private init(handle: CoreHandle) {
        self.handle = handle
    }

    // open opens the data directory at dir sealed with key, and reads source tokens from secrets.
    public static func open(dir: URL, key: String, secrets: CoreSecretsProtocol) throws -> Core {
        var err: NSError?
        guard let h = CoreOpen(dir.path, key, &err) else {
            throw err ?? CoreError.noHandle
        }
        h.setSecrets(secrets)
        return Core(handle: h)
    }

    // wipe deletes every file the data directory at dir holds.
    public static func wipe(dir: URL) throws -> WipeResult {
        var err: NSError?
        let raw = CoreWipe(dir.path, &err)
        if let err { throw err }
        return try decode(raw)
    }

    // clearIndex deletes what wipe deletes from the data directory at dir, except the list of people
    // removed from the index, which stays sealed under key.
    public static func clearIndex(dir: URL, key: String) throws -> ClearResult {
        var err: NSError?
        let raw = CoreClearIndex(dir.path, key, &err)
        if let err { throw err }
        return try decode(raw)
    }

    // tokenHelp returns how to make the token each typed-token source needs.
    public static func tokenHelp() throws -> [SourceHelp] {
        var err: NSError?
        let raw = CoreTokenHelp(&err)
        if let err { throw err }
        return try decode(raw)
    }

    // siteAddress returns the site address raw the way it is saved.
    public static func siteAddress(_ raw: String) throws -> SiteAddress {
        var err: NSError?
        let out = CoreSiteAddress(raw, &err)
        if let err { throw err }
        return try decode(out)
    }

    // observeProgress hands line each line of an Index or Refresh as it runs, off the main thread.
    public func observeProgress(_ line: @escaping @Sendable (String) -> Void) {
        handle.setProgress(ProgressLines(line: line))
    }

    // cancel stops the Index or Refresh running now. It calls straight through, since the writes
    // queue is busy with the very call it stops.
    public func cancel() {
        handle.cancel()
    }

    // ask answers who to talk to and where to ask about query.
    public func ask(_ query: String, limit: Int = 5) async throws -> AskAnswer {
        try await run { self.handle.ask(query, limit: limit, error: $0) }
    }

    // search finds people by name or keyword.
    public func search(_ query: String, limit: Int = 5) async throws -> SearchAnswer {
        try await run { self.handle.search(query, limit: limit, error: $0) }
    }

    // person returns everything the index knows about the person with id.
    public func person(_ id: String) async throws -> PersonDetail {
        try await run { self.handle.person(id, error: $0) }
    }

    // departure returns what the record shows resting on the person with id, as `whotoask risk
    // PERSON` prints it.
    public func departure(_ id: String) async throws -> DepartureAnswer {
        try await run { self.handle.departure(id, error: $0) }
    }

    // subjects lists every subject the organization has, sorted by name, each under its heading.
    public func subjects() async throws -> SubjectList {
        try await run { self.handle.subjects($0) }
    }

    // subject returns what the record holds about the subject called name: its people by name
    // with reasons, where to ask, its declared owners, related subjects, facts, and its heading.
    public func subject(_ name: String) async throws -> SubjectAnswer {
        try await run { self.handle.subject(name, error: $0) }
    }

    // markSubject marks the subject called name out of date on this Mac at now and returns its
    // answer. A subject already marked keeps its first time. The mark is kept on this Mac and no
    // answer but the subject's own reads it.
    public func markSubject(_ name: String, now: Date = Date()) async throws -> SubjectAnswer {
        try await run(on: saves) { self.handle.markSubject(name, nowUnix: Self.unix(now), error: $0) }
    }

    // unmarkSubject takes the out-of-date mark off the subject called name and returns its answer.
    public func unmarkSubject(_ name: String) async throws -> SubjectAnswer {
        try await run(on: saves) { self.handle.unmarkSubject(name, error: $0) }
    }

    // channels lists every channel with its topic, subjects, and link, sorted by name.
    public func channels() async throws -> ChannelList {
        try await run { self.handle.channels($0) }
    }

    // channel returns the channel with id, or with that name.
    public func channel(_ id: String) async throws -> ListedChannel {
        try await run { self.handle.channel(id, error: $0) }
    }

    // teams lists every team of record and CODEOWNERS group, sorted by name.
    public func teams() async throws -> TeamList {
        try await run { self.handle.teams($0) }
    }

    // team returns what the record declares about the team with id.
    public func team(_ id: String) async throws -> TeamAnswer {
        try await run { self.handle.team(id, error: $0) }
    }

    // coverage files every subject the area named by areas covers under its heading, as `whotoask
    // risk --area` does. Each area is a subject or a folder.
    public func coverage(_ areas: [String]) async throws -> CoverageAnswer {
        let json = String(decoding: try JSONEncoder().encode(areas), as: UTF8.self)
        return try await run { self.handle.coverage(json, error: $0) }
    }

    // areaChoices lists every subject and folder that can be picked as an area, sorted by name.
    public func areaChoices() async throws -> AreaChoiceList {
        try await run { self.handle.areaChoices($0) }
    }

    // myRecord says which person in the index is the user and how that is known.
    public func myRecord() async throws -> MyRecord {
        try await run { self.handle.myRecord($0) }
    }

    // claimSelf picks the person with id as the user's own record, once, while no sign-in names
    // anyone.
    public func claimSelf(_ id: String, now: Date = Date()) async throws -> MyRecord {
        try await run(on: writes) { self.handle.claimSelf(id, nowUnix: Self.unix(now), error: $0) }
    }

    // forgetPerson purges the person with id from everything the data directory holds, as
    // `whotoask forget` does, and keeps them out of every later index.
    public func forgetPerson(_ id: String) async throws -> MyRecord {
        try await run(on: writes) { self.handle.forgetPerson(id, error: $0) }
    }

    // people lists everyone the index holds sorted by name, up to limit, every one when limit is
    // zero.
    public func people(limit: Int = 0) async throws -> PeopleList {
        try await run { self.handle.people(limit, error: $0) }
    }

    // recall returns the conversations the user took part in about query, from the record My
    // record ties to them. It takes no person, and it throws when no record is tied.
    public func recall(query: String, limit: Int = 5) async throws -> RecallAnswer {
        try await run { self.handle.recall(query, limit: limit, error: $0) }
    }

    // status reports what the index holds and how old it is at now.
    public func status(now: Date = Date()) async throws -> IndexStatus {
        try await run { self.handle.status(Self.unix(now), error: $0) }
    }

    // changes reports what changed in the index after since.
    public func changes(since: Date) async throws -> ChangesAnswer {
        try await run { self.handle.changes(since: Self.unix(since), error: $0) }
    }

    // index reads one source with the command line's index flags and merges it into the index.
    // offline says the Mac had no network when the run started, which the core records when it
    // cannot reach a source it read before.
    public func index(_ source: String, flags: [String], now: Date = Date(),
                      offline: Bool = false) async throws -> IndexResult {
        let joined = flags.joined(separator: "\n")
        return try await run(on: writes) {
            self.handle.index(source, flags: joined, nowUnix: Self.unix(now), offline: offline, error: $0)
        }
    }

    // refresh replays every recorded run of sources, or of every source when sources is empty.
    // onItsOwn says no person asked for it, and offline that the Mac had no network when it
    // started. The core records both with each failure.
    public func refresh(_ sources: [String] = [], now: Date = Date(), onItsOwn: Bool = false,
                        offline: Bool = false) async throws -> RefreshResult {
        let joined = sources.joined(separator: ",")
        return try await run(on: writes) { 
            self.handle.refresh(joined, nowUnix: Self.unix(now), onItsOwn: onItsOwn, offline: offline, error: $0)
        }
    }

    // forgetScopes stops a refresh replaying what source recorded, except the scope named keep.
    // An empty keep forgets them all.
    public func forgetScopes(_ source: String, keep: String = "") async throws {
        try await withCheckedThrowingContinuation { (cont: CheckedContinuation<Void, Error>) in
            writes.async {
                cont.resume(with: Result { try self.handle.forgetScopes(source, keep: keep) })
            }
        }
    }

    // teamsRedirect is where Microsoft's sign-in page sends the browser back to. The
    // authentication session catches it by its scheme.
    public static let teamsRedirect = URL(string: CoreTeamsRedirect)!

    // teamsSignInStart begins a Microsoft Teams sign-in for the app registration clientID in
    // tenant and returns the address of Microsoft's sign-in page. Nothing is sent anywhere.
    public func teamsSignInStart(tenant: String, clientID: String) async throws -> URL {
        let raw: String = try await withCheckedThrowingContinuation { cont in
            reads.async {
                var err: NSError?
                let raw = self.handle.teamsSign(inStart: tenant, clientID: clientID, error: &err)
                cont.resume(with: err.map { .failure($0) } ?? .success(raw))
            }
        }
        guard let url = URL(string: raw) else { throw CoreError.noAddress }
        return url
    }

    // teamsSignInFinish checks back, the address Microsoft's page sent the browser back to, trades
    // its code for the sign-in, and stores the tenant, the client id, and the sign-in through the
    // core's Secrets. It runs with Index and Refresh, so neither reads a sign-in half stored.
    public func teamsSignInFinish(_ back: URL, now: Date = Date()) async throws {
        try await withCheckedThrowingContinuation { (cont: CheckedContinuation<Void, Error>) in
            writes.async {
                cont.resume(with: Result { try self.handle.teamsSign(inFinish: back.absoluteString, nowUnix: Self.unix(now)) })
            }
        }
    }

    // importSample loads the sample company bundled at dir into the data directory.
    public func importSample(from dir: URL, now: Date = Date()) async throws -> SampleResult {
        try await run(on: writes) { self.handle.importSample(dir.path, nowUnix: Self.unix(now), error: $0) }
    }

    // saved returns the pins in their groups, the saved asks newest first, and the pages by name.
    public func saved() async throws -> SavedAnswer {
        try await run { self.handle.saved($0) }
    }

    // pin pins the subject or channel key to group, or to Pinned when group is blank.
    public func pin(_ kind: PinKind, key: String, group: String = "") async throws -> SavedAnswer {
        try await run(on: saves) { self.handle.pin(kind.rawValue, key: key, group: group, error: $0) }
    }

    // unpin takes the pin of kind and key off whatever group holds it.
    public func unpin(_ kind: PinKind, key: String) async throws -> SavedAnswer {
        try await run(on: saves) { self.handle.unpin(kind.rawValue, key: key, error: $0) }
    }

    // movePin moves the pin of kind and key to the end of group, making the group when it is new.
    public func movePin(_ kind: PinKind, key: String, group: String) async throws -> SavedAnswer {
        try await run(on: saves) { self.handle.movePin(kind.rawValue, key: key, group: group, error: $0) }
    }

    // renameGroup renames the pin group from to to, merging into a group that exists.
    public func renameGroup(_ from: String, to: String) async throws -> SavedAnswer {
        try await run(on: saves) { self.handle.renameGroup(from, to: to, error: $0) }
    }

    // saveAsk keeps question ahead of every other saved ask.
    public func saveAsk(_ question: String) async throws -> SavedAnswer {
        try await run(on: saves) { self.handle.saveAsk(question, error: $0) }
    }

    // unsaveAsk removes the saved ask that is the same question.
    public func unsaveAsk(_ question: String) async throws -> SavedAnswer {
        try await run(on: saves) { self.handle.unsaveAsk(question, error: $0) }
    }

    // page returns the page with id and everything on it.
    public func page(_ id: String) async throws -> PageAnswer {
        try await run { self.handle.page(id, error: $0) }
    }

    // createPage makes an empty page named name with note.
    public func createPage(name: String, note: String) async throws -> PageAnswer {
        try await run(on: saves) { self.handle.createPage(name, note: note, error: $0) }
    }

    // editPage gives the page with id a new name and note.
    public func editPage(_ id: String, name: String, note: String) async throws -> PageAnswer {
        try await run(on: saves) { self.handle.editPage(id, name: name, note: note, error: $0) }
    }

    // deletePage deletes the page with id and leaves what was on it wherever else it is kept.
    public func deletePage(_ id: String) async throws -> SavedAnswer {
        try await run(on: saves) { self.handle.deletePage(id, error: $0) }
    }

    // addToPage adds a subject, a channel, or a question to the end of the page with id.
    public func addToPage(_ id: String, kind: PageItemKind, key: String) async throws -> PageAnswer {
        try await run(on: saves) { self.handle.add(toPage: id, kind: kind.rawValue, key: key, error: $0) }
    }

    // removeFromPage takes the item of kind and key off the page with id.
    public func removeFromPage(_ id: String, kind: PageItemKind, key: String) async throws -> PageAnswer {
        try await run(on: saves) { self.handle.remove(fromPage: id, kind: kind.rawValue, key: key, error: $0) }
    }

    // history returns the questions kept on this Mac, newest first.
    public func history() async throws -> HistoryAnswer {
        try await run { self.handle.history($0) }
    }

    // recordAsk keeps question at the top of history at now, and reports whether it was kept. A
    // question too long or naming a person is not kept and is not an error.
    public func recordAsk(_ question: String, now: Date = Date()) async throws -> RecordedAsk {
        try await run(on: saves) { self.handle.recordAsk(question, nowUnix: Self.unix(now), error: $0) }
    }

    // removeFromHistory drops the kept question that is the same as question.
    public func removeFromHistory(_ question: String) async throws -> HistoryAnswer {
        try await run(on: saves) { self.handle.remove(fromHistory: question, error: $0) }
    }

    // clearHistory deletes every question kept on this Mac.
    public func clearHistory() async throws -> HistoryAnswer {
        try await run(on: saves) { self.handle.clearHistory($0) }
    }

    // run calls body on queue, the read queue unless given, and decodes its JSON answer.
    private func run<T: Decodable>(on queue: DispatchQueue? = nil,
                                   _ body: @escaping (NSErrorPointer) -> String) async throws -> T {
        try await withCheckedThrowingContinuation { cont in
            (queue ?? reads).async {
                var err: NSError?
                let raw = body(&err)
                if let err {
                    cont.resume(throwing: err)
                    return
                }
                cont.resume(with: Result { try Self.decode(raw) })
            }
        }
    }

    // unix is t in whole seconds since the Unix epoch, the clock the core takes.
    static func unix(_ t: Date) -> Int64 {
        Int64(t.timeIntervalSince1970)
    }

    // decode parses a core JSON answer into T.
    public static func decode<T: Decodable>(_ raw: String) throws -> T {
        try JSONDecoder().decode(T.self, from: Data(raw.utf8))
    }
}

// CoreError reports a failure the core gave no error for.
public enum CoreError: Error, CustomStringConvertible {
    // noHandle means Open returned neither a handle nor an error.
    case noHandle
    // noAddress means a sign-in start returned no address a browser can open.
    case noAddress

    // description says what went wrong.
    public var description: String {
        switch self {
        case .noHandle:
            return "core: open returned no handle"
        case .noAddress:
            return "core: the sign-in did not return a page to open"
        }
    }
}
