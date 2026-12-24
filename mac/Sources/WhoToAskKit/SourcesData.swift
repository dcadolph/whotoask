import Foundation

// SourcesData is what the Sources and data page shows, read from one status: a row for each
// recorded run of a source, a row for each host a source contacted, and the totals the index
// holds. None of it names a person, and no number in it stands beside a name.
public struct SourcesData: Equatable, Sendable {
    // Result is how a source's last run went.
    public enum Result: Equatable, Sendable {
        // good is a run that worked, said in one sentence.
        case good(String)
        // notRun is a source with no run on record.
        case notRun
        // waiting is a source that is likely to work again soon and will be tried again, in a sentence.
        case waiting(String)
        // failed is a last try that failed, with why and when it was tried, nil when not known.
        case failed(reason: String, tried: String?)
    }

    // SourceRow is one recorded run of a source.
    public struct SourceRow: Equatable, Sendable, Identifiable {
        // id is the row's place in the list.
        public let id: Int
        // source is the source's registry name, which Retry runs again.
        public let source: String
        // label is the name a person knows the source by.
        public let label: String
        // scope is what the run reads, empty when the core recorded none.
        public let scope: String
        // lastRan is the day and time the run last worked, nil when it never has.
        public let lastRan: String?
        // result is how the last run went.
        public let result: Result

        // canRetry reports whether the row's last try failed.
        public var canRetry: Bool {
            switch result {
            case .failed, .waiting: true
            case .good, .notRun: false
            }
        }
    }

    // HostRow is one host a source contacted.
    public struct HostRow: Equatable, Sendable, Identifiable {
        // host is the host name.
        public let host: String
        // what names the source the host was for and when its run started.
        public let what: String
        // failed says no request to the host in that run got an answer.
        public let failed: Bool
        // waiting says the host belongs to a source the app will try again on its own, so failed
        // carries no mark.
        public var waiting = false

        // id is the host and the source it was for, which are one row each.
        public var id: String { "\(host) \(what)" }
    }

    // Held is one total the index holds, by its key.
    public struct Held: Equatable, Sendable, Identifiable {
        // key names the total.
        public let key: String
        // value is the total in words or digits.
        public let value: String

        // id is the key, which is unique on the page.
        public var id: String { key }
    }

    // title is the page's title.
    public static let title = "Sources and data"
    // sub says what the page holds.
    public static let sub = "What this Mac reads and what it holds."
    // sampleLine stands under the sub line while the sample company is loaded.
    public static let sampleLine = "Sample company. Nothing is fetched."
    // sourceHeads are the heads of the source table.
    public static let sourceHeads = ["Source", "Last ran", "Result"]
    // hostHeads are the heads of the host table.
    public static let hostHeads = ["Host contacted", "For"]
    // heldHead is the head of the totals.
    public static let heldHead = "This Mac holds"
    // noSource is the source table with no run in it.
    public static let noSource = "No source has run."
    // noHost is the host table with no host in it.
    public static let noHost = "No host contacted yet."
    // notRun is the result of a source with no run on record.
    public static let notRun = "Not run yet."
    // failedWord leads a failed result.
    public static let failedWord = "Failed."
    // clearSentence says what Clear Index does, beside its button.
    public static let clearSentence = "Clear Index deletes everything WhoToAsk has indexed on this Mac."

    // sample says the index holds the sample company.
    public let sample: Bool
    // rows are the recorded runs, in source then scope order.
    public let rows: [SourceRow]
    // hosts are the hosts contacted, by host then source.
    public let hosts: [HostRow]
    // held are the totals the index holds, in the page's order.
    public let held: [Held]

    // init reads status as it stood at now in calendar.
    public init(_ status: IndexStatus, now: Date = Date(), calendar: Calendar = .current) {
        sample = status.sample
        let when = { (stamp: String) -> String? in
            IndexFooter.date(stamp).map { IndexFooter.when($0, now: now, calendar: calendar) }
        }
        let ago = { (stamp: String) -> String? in
            IndexFooter.date(stamp).map { Age.words(Int64(now.timeIntervalSince($0))) }
        }
        rows = status.scopes.enumerated().map { i, scope in
            let ran = scope.ranAt.flatMap(when)
            return SourceRow(id: i, source: scope.source, label: SourceLabel.of(scope.source), scope: scope.scope,
                             lastRan: ran.map(Self.capitalized),
                             result: Self.result(scope, ran: ran != nil, sample: status.sample, when: when, ago: ago))
        }
        let waiting = Set(status.scopes.filter(\.waiting).map(\.source))
        hosts = status.hosts.map { host in
            let at = when(host.lastAt).map { ", \($0)" } ?? ""
            return HostRow(host: host.host, what: "\(SourceLabel.of(host.source))\(at)", failed: host.failed,
                           waiting: host.failed && waiting.contains(host.source))
        }
        let policy = Self.capitalized(status.policy.mode)
        held = [
            Held(key: "People", value: status.people.formatted()),
            Held(key: "People kept out", value: status.excluded.formatted()),
            Held(key: "Subjects", value: status.subjects.formatted()),
            Held(key: "Channels", value: status.channels.formatted()),
            Held(key: "Conversations", value: status.conversations.formatted()),
            Held(key: "Policy in force", value: status.policy.locked ? "\(policy), set by your organization" : policy),
            Held(key: "Sealed", value: status.sealed ? "Yes" : "No"),
        ]
    }

    // result says how scope's last run went. A failed try comes first, then a run that worked,
    // then a source with no run on record. A run that worked says what it found, or that the
    // sample loaded or the source was indexed when the record holds no count.
    static func result(_ scope: IndexScope, ran: Bool, sample: Bool, when: (String) -> String?,
                       ago: (String) -> String?) -> Result {
        if scope.waiting {
            return .waiting(scope.waitingText(scope.attemptedAt.flatMap(ago)))
        }
        if let error = scope.error {
            return .failed(reason: SearchModel.reason(error), tried: scope.attemptedAt.flatMap(when))
        }
        guard ran else { return .notRun }
        if sample { return .good("Loaded.") }
        return .good(scope.found.map { $0.sentence(scope.source) } ?? "Indexed.")
    }

    // failedText is a failed result's words after "Failed.": the reason, then when it was tried.
    public static func failedText(reason: String, tried: String?) -> String {
        let why = capitalized(SearchModel.ended(reason))
        guard let tried else { return why }
        return "\(why) Tried \(tried)."
    }

    // capitalized returns text with its first letter in capitals.
    static func capitalized(_ text: String) -> String {
        text.prefix(1).uppercased() + text.dropFirst()
    }

    // text is the page as plain text for Copy as Text: the title and sub lines, each table under
    // its heads with its cells joined by middle dots, and the totals.
    public var text: String {
        var lines = [Self.title, Self.sub]
        if sample { lines.append(Self.sampleLine) }
        lines += ["", Self.sourceHeads.joined(separator: " · ")]
        if rows.isEmpty { lines.append(Self.noSource) }
        for row in rows {
            let name = row.scope.isEmpty ? row.label : "\(row.label), \(row.scope)"
            let result = switch row.result {
            case .good(let sentence), .waiting(let sentence): sentence
            case .notRun: Self.notRun
            case .failed(let reason, let tried): "\(Self.failedWord) \(Self.failedText(reason: reason, tried: tried))"
            }
            lines.append([name, row.lastRan, result].compactMap { $0 }.joined(separator: " · "))
        }
        lines += ["", Self.hostHeads.joined(separator: " · ")]
        if hosts.isEmpty { lines.append(Self.noHost) }
        for host in hosts {
            lines.append("\(host.host) · \(host.failed ? "\(Self.failedWord) " : "")\(host.what)")
        }
        lines += ["", Self.heldHead]
        lines += held.map { "\($0.key) · \($0.value)" }
        return lines.joined(separator: "\n") + "\n"
    }
}

// SourcesState is what the Sources and data page shows from what has been read so far.
public enum SourcesState: Equatable, Sendable {
    // failed is a core that did not open or a status read that failed, with why.
    case failed(String)
    // loading is the status still being read.
    case loading
    // ready is a status to show.
    case ready(IndexStatus)

    // pick chooses the state. A core that did not open comes first, then a read still going, then
    // a read that finished with nothing.
    public static func pick(coreOpen: Bool, status: IndexStatus?, statusRead: Bool) -> SourcesState {
        guard coreOpen else { return .failed("The index is not open.") }
        if let status { return .ready(status) }
        return statusRead ? .failed(HomeState.statusFailed) : .loading
    }

    // == compares states by kind and words, and two ready states as equal.
    public static func == (a: SourcesState, b: SourcesState) -> Bool {
        switch (a, b) {
        case (.failed(let x), .failed(let y)): x == y
        case (.loading, .loading), (.ready, .ready): true
        default: false
        }
    }
}
