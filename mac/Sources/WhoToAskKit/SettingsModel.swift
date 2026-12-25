import Foundation
import os

// Scopes holds what each token source reads, which the user types once and refresh replays.
public struct Scopes: Equatable, Sendable, Codable {
    // githubRepos are owner/name repositories, comma separated.
    public var githubRepos = ""
    // githubOrg is an org to read every repository of, used when githubRepos is empty.
    public var githubOrg = ""
    // jiraProjects are project keys, comma separated.
    public var jiraProjects = ""
    // jiraServer selects Jira Server or Data Center over Cloud.
    public var jiraServer = false
    // confluenceSpaces are space keys, comma separated.
    public var confluenceSpaces = ""
    // confluenceServer selects Confluence Server or Data Center over Cloud.
    public var confluenceServer = false

    // init makes empty scopes.
    public init() {}

    // read returns the scopes saved in secrets. Nothing saved, or a saved value that does not
    // decode, is empty scopes. It throws when the store refuses, so a refusal is never taken for
    // nothing saved.
    public static func read(_ secrets: SecretStore) throws -> Scopes {
        guard let text = try secrets.read(SecretName.scopes),
              let scopes = try? JSONDecoder().decode(Scopes.self, from: Data(text.utf8)) else { return Scopes() }
        return scopes
    }

    // load reads the scopes saved in secrets. Nothing saved, or nothing readable, is empty scopes.
    public static func load(_ secrets: SecretStore) -> Scopes {
        (try? read(secrets)) ?? Scopes()
    }

    // save writes the scopes to secrets. They name the repositories, projects, and spaces a person
    // reads, so they stay out of the plain preferences file beside the sealed index.
    public func save(_ secrets: SecretStore) throws {
        try secrets.set(SecretName.scopes, String(decoding: try JSONEncoder().encode(self), as: UTF8.self))
    }

    // server reports whether source reads a site the company runs itself, false for a source with
    // one kind of site.
    public func server(_ source: String) -> Bool {
        switch source {
        case "jira": jiraServer
        case "confluence": confluenceServer
        default: false
        }
    }

    // need says what source still needs typed in before Index Now reads it, nil when its scope is
    // filled in or the source takes no scope.
    public func need(_ source: String) -> ScopeNeed? {
        let noOrg = githubOrg.trimmingCharacters(in: .whitespaces).isEmpty
        switch source {
        case "github" where IndexJob.list(githubRepos).isEmpty && noOrg:
            return ScopeNeed(badge: "Needs a repository", line: "GitHub: add a repository or org to read.")
        case "jira" where IndexJob.list(jiraProjects).isEmpty:
            return ScopeNeed(badge: "Needs a project", line: "Jira: add a project key to read.")
        case "confluence" where IndexJob.list(confluenceSpaces).isEmpty:
            return ScopeNeed(badge: "Needs a space", line: "Confluence: add a space key to read.")
        default:
            return nil
        }
    }
}

// ScopeNeed is what a token source with its secrets saved still needs before Index Now reads it.
public struct ScopeNeed: Equatable, Sendable {
    // badge is the card's state beside its title, such as "Needs a repository".
    public let badge: String
    // line is what Index Now says when it skips the source, such as "Jira: add a project key to read.".
    public let line: String
}

// IndexJob is one core Index call: a source and the command line flags it runs with.
public struct IndexJob: Equatable, Sendable {
    // source is the source name the core reads.
    public let source: String
    // flags are the index flags, one argument per element.
    public let flags: [String]

    // fromStart is the job reading everything again rather than what changed since its last run.
    // The core leaves the flag out of what a refresh replays.
    public var fromStart: IndexJob { IndexJob(source: source, flags: flags + ["--full"]) }

    // forPlace is the job that reads a picked place.
    public static func forPlace(_ slot: BookmarkSlot, _ url: URL) -> IndexJob {
        switch slot {
        case .git:
            return IndexJob(source: slot.source, flags: ["--repo-path", url.path])
        case .csv:
            return IndexJob(source: slot.source, flags: ["--file", url.path])
        case .codeowners:
            return IndexJob(source: slot.source, flags: ["--file", url.path])
        }
    }

    // scopeKey is the scope the core records for a read of the place url in slot, such as
    // repo:/path for git and file:/path for a file source.
    static func scopeKey(_ slot: BookmarkSlot, _ url: URL) -> String {
        switch slot {
        case .git:
            return "repo:" + url.path
        case .csv, .codeowners:
            return "file:" + url.path
        }
    }

    // forTokens lists the jobs for every token source whose secrets are stored and whose scope
    // is filled in. has reports whether a secret is stored under a name. Slack records its
    // conversations, since that is the read that credits the people who answer in threads.
    public static func forTokens(_ scopes: Scopes, has: (String) -> Bool) -> [IndexJob] {
        var jobs: [IndexJob] = []
        if has(SecretName.slackToken) {
            jobs.append(IndexJob(source: "slack", flags: ["--episodes"]))
        }
        if SecretName.required(by: "teams", in: scopes).allSatisfy(has) {
            jobs.append(IndexJob(source: "teams", flags: []))
        }
        if has(SecretName.githubToken) {
            let repos = list(scopes.githubRepos)
            let org = scopes.githubOrg.trimmingCharacters(in: .whitespaces)
            if !repos.isEmpty {
                jobs.append(IndexJob(source: "github", flags: repos.flatMap { ["--repo", $0] }))
            } else if !org.isEmpty {
                jobs.append(IndexJob(source: "github", flags: ["--github-org", org]))
            }
        }
        let projects = list(scopes.jiraProjects)
        if SecretName.required(by: "jira", in: scopes).allSatisfy(has), !projects.isEmpty {
            let server = scopes.jiraServer ? ["--jira-server"] : []
            jobs.append(IndexJob(source: "jira", flags: server + projects.flatMap { ["--jira-project", $0] }))
        }
        let spaces = list(scopes.confluenceSpaces)
        if SecretName.required(by: "confluence", in: scopes).allSatisfy(has), !spaces.isEmpty {
            let server = scopes.confluenceServer ? ["--confluence-server"] : []
            jobs.append(IndexJob(source: "confluence", flags: server + spaces.flatMap { ["--confluence-space", $0] }))
        }
        if has(SecretName.pagerdutyToken) {
            jobs.append(IndexJob(source: "pagerduty", flags: []))
        }
        return jobs
    }

    // list splits a comma separated field into its trimmed, non-empty parts.
    static func list(_ field: String) -> [String] {
        field.split(separator: ",").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
    }
}

// Age says how long ago something happened in plain words.
public enum Age {
    // words turns seconds into "just now", "5 minutes ago", "1 hour ago", or "3 days ago".
    public static func words(_ seconds: Int64) -> String {
        switch seconds {
        case ..<60:
            return "just now"
        case ..<3600:
            return count(seconds / 60, "minute")
        case ..<86400:
            return count(seconds / 3600, "hour")
        default:
            return count(seconds / 86400, "day")
        }
    }

    // count is n of unit, made plural past one, followed by ago.
    static func count(_ n: Int64, _ unit: String) -> String {
        "\(n) \(unit)\(n == 1 ? "" : "s") ago"
    }
}

// SourceAge says how fresh one source is, for the settings window.
public struct SourceAge: Equatable, Sendable, Identifiable {
    // source is the source name.
    public let source: String
    // detail is when the source last worked and, if its last try failed, why.
    public let detail: String
    // note says what the source's runs leave out that Index Now would add, nil when nothing.
    public var note: String?

    // noThreads is the note on Slack when a recorded run leaves thread replies out.
    public static let noThreads = "Thread replies aren't included yet. Index Now adds them and stores who took "
        + "part in each conversation."

    // id is the source name, since rows hold one source each.
    public var id: String { source }

    // label is the name a person knows the source by.
    public var label: String { SourceLabel.of(source) }

    // rows groups scopes by source in name order. A source is as old as its oldest scope, and is
    // of unknown age when any scope is. A source whose every scope recorded what it found says
    // so, from its newest run with the channels or repositories read added up across its scopes; one with a scope recorded before runs kept that says only
    // when it was indexed, never zeros. A sample source reads as loaded, not indexed. Slack
    // carries a note while any of its scopes records no conversations, and one saying what to do
    // when its app was in no channel, which comes first and stands in for what was found. now is
    // the clock the ages were read at.
    public static func rows(_ scopes: [IndexScope], sample: Bool = false, now: Date) -> [SourceAge] {
        let verb = sample ? "Loaded" : "Indexed"
        return Dictionary(grouping: scopes, by: \.source).sorted { $0.key < $1.key }.map { source, group in
            let known = group.allSatisfy { $0.ranAt != nil }
            let oldest = group.map(\.ageSeconds).max() ?? 0
            let newestFirst = group.sorted { $0.ageSeconds < $1.ageSeconds }
            var detail = known ? "\(verb) \(Age.words(oldest))." : "\(verb), time unknown."
            let uninvited = !sample && newestFirst.first?.found?.inNoChannel == true
            if !sample, !uninvited, group.allSatisfy({ $0.found != nil }),
               let found = Found.merged(newestFirst.compactMap(\.found)) {
                let ago = Age.words(oldest)
                let when = known ? ago.prefix(1).uppercased() + ago.dropFirst() + "." : "Time unknown."
                detail = "\(found.sentence(source)) \(when)"
            }
            if let failure = lastFailure(group, now: now) {
                detail += " \(failure)"
            }
            let lacks = !sample && source == "slack" && group.contains { !$0.conversations }
            return SourceAge(source: source, detail: detail, note: uninvited ? Found.uninvited : lacks ? noThreads : nil)
        }
    }

    // lastFailure says how the newest failed try in group went, nil when none failed. A source that is
    // only waiting to be tried again says that and nothing to fix.
    static func lastFailure(_ group: [IndexScope], now: Date) -> String? {
        let parser = ISO8601DateFormatter()
        let failed = group.compactMap { scope -> (scope: IndexScope, error: String, at: Date?)? in
            scope.error.map { error in
                (scope, SearchModel.ended(SearchModel.reason(error)), scope.attemptedAt.flatMap(parser.date(from:)))
            }
        }
        guard let newest = failed.max(by: { ($0.at ?? .distantPast) < ($1.at ?? .distantPast) }) else {
            return nil
        }
        let ago = newest.at.map { Age.words(Int64(now.timeIntervalSince($0))) }
        if newest.scope.waiting { return newest.scope.waitingText(ago) }
        return "Last try failed\(ago.map { " \($0)" } ?? ""): \(newest.error)"
    }
}

// LastRun is the last index or refresh, who started it, and which sources it could read.
public struct LastRun: Equatable, Sendable {
    // Kind says what ran and who started it.
    public enum Kind: Equatable, Sendable {
        // indexed is Index Now or a pick, started by a person.
        case indexed
        // refreshed is Refresh Now, started by a person.
        case refreshed
        // refreshedOnItsOwn is the refresh the app starts when the index gets old.
        case refreshedOnItsOwn
    }

    // kind is what ran and who started it.
    public let kind: Kind
    // at is when it started.
    public let at: Date
    // read are the sources it read, once each in the order they ran.
    public private(set) var read: [String] = []
    // failed are the sources it could not read, once each in the order they ran.
    public private(set) var failed: [String] = []
    // before is when a source last indexed successfully, set only when this run read none.
    public var before: Date?
    // offline says the Mac had no network when the run started.
    public var offline = false

    // init starts a run of kind at at, with no source tried yet.
    public init(kind: Kind, at: Date) {
        self.kind = kind
        self.at = at
    }

    // tried reports whether any source was read or failed.
    public var tried: Bool { !read.isEmpty || !failed.isEmpty }

    // note records how one try of source went. A source is read when any of its tries worked, so
    // one recorded place failing beside another never says that nothing of the source was read.
    public mutating func note(_ source: String, worked: Bool) {
        if worked {
            failed.removeAll { $0 == source }
            if !read.contains(source) { read.append(source) }
        } else if !read.contains(source), !failed.contains(source) {
            failed.append(source)
        }
    }

    // line says how the run went and when it started: "Indexed at 6:15 PM." when every source
    // was read, "Indexed 3 of 4 sources at 6:15 PM. Couldn't read Slack." when some were, and
    // "Couldn't index at 6:15 PM. Last indexed Dec 21 at 6:02 PM." when none was. With no network
    // it ends with "This Mac isn't online." in place of the online sources it could not read.
    public var line: String { line() }

    // line words the run as line does, with the last time that worked read in calendar.
    func line(calendar: Calendar = .current) -> String {
        let time = IndexFooter.clock(at, calendar: calendar)
        let onItsOwn = kind == .refreshedOnItsOwn ? " on its own" : ""
        guard !failed.isEmpty else {
            return "\(kind == .indexed ? "Indexed" : "Refreshed")\(onItsOwn) at \(time)."
        }
        guard !read.isEmpty else {
            let missed = "Couldn't \(kind == .indexed ? "index" : "refresh")\(onItsOwn) at \(time)."
            let last = before.map { " Last indexed \(IndexFooter.day($0, now: at, calendar: calendar))." } ?? ""
            return missed + last + (cutOff ? " \(Self.notOnline)" : "")
        }
        let share = "\(read.count) of \(read.count + failed.count) sources"
        let named = cutOff ? failed.filter(Self.isLocal) : failed
        return "\(kind == .indexed ? "Indexed" : "Refreshed") \(share)\(onItsOwn) at \(time)."
            + (named.isEmpty ? "" : " Couldn't read \(Self.names(named)).")
            + (cutOff ? " \(Self.notOnline)" : "")
    }

    // notOnline ends the line of a run that failed for want of a network.
    static let notOnline = "This Mac isn't online."

    // cutOff reports a run with no network in which a source that needs one failed.
    private var cutOff: Bool { offline && !failed.allSatisfy(Self.isLocal) }

    // isLocal reports whether source is read from a picked folder or file, with no network.
    static func isLocal(_ source: String) -> Bool {
        BookmarkSlot.allCases.contains { $0.source == source }
    }

    // names lists sources by label: one, both of two, or the first two and how many more.
    static func names(_ sources: [String]) -> String {
        let labels = sources.map(SourceLabel.of)
        guard labels.count > 2 else { return labels.joined(separator: " and ") }
        return "\(labels[0]), \(labels[1]) and \(labels.count - 2) more"
    }
}

// IndexFooter is the sidebar's two lines: which index this Mac holds and when it was last read. It
// never names a failure, which Sources and data shows.
public struct IndexFooter: Equatable, Sendable {
    // name is "Sample company" or "This Mac's index".
    public let name: String
    // age is when a source was last read or the sample loaded, such as "Indexed today at 8:50 AM",
    // or "Nothing has been read".
    public let age: String

    // init words status as read at now in calendar. A nil status is an index not open yet.
    public init(_ status: IndexStatus?, now: Date = Date(), calendar: Calendar = .current) {
        let sample = status?.sample == true
        name = sample ? "Sample company" : "This Mac's index"
        let stamp = sample ? (status?.loadedAt ?? status?.builtAt) : (status?.readAt ?? status?.builtAt)
        guard let stamp, let at = Self.date(stamp) else {
            age = "Nothing has been read"
            return
        }
        age = "\(sample ? "Loaded" : "Indexed") \(Self.when(at, now: now, calendar: calendar))"
    }

    // when words a past time as "today at 8:50 AM", "yesterday at 8:50 AM", or "on Nov 26 at
    // 8:50 AM", adding the year when it is not this year's.
    static func when(_ at: Date, now: Date, calendar: Calendar) -> String {
        let clock = clock(at, calendar: calendar)
        if calendar.isDate(at, inSameDayAs: now) { return "today at \(clock)" }
        if let yesterday = calendar.date(byAdding: .day, value: -1, to: now),
           calendar.isDate(at, inSameDayAs: yesterday) {
            return "yesterday at \(clock)"
        }
        return "on \(day(at, now: now, calendar: calendar))"
    }

    // clock words the time of day alone, such as "8:50 AM".
    static func clock(_ at: Date, calendar: Calendar) -> String {
        var time = Date.FormatStyle(date: .omitted, time: .shortened)
        time.timeZone = calendar.timeZone
        time.locale = calendar.locale ?? .current
        return at.formatted(time)
    }

    // day words a past time by its date, such as "Nov 26 at 8:50 AM", adding the year when it is
    // not this year's.
    static func day(_ at: Date, now: Date, calendar: Calendar) -> String {
        var day = Date.FormatStyle().month(.abbreviated).day()
        if calendar.component(.year, from: at) != calendar.component(.year, from: now) { day = day.year() }
        day.timeZone = calendar.timeZone
        day.locale = calendar.locale ?? .current
        return "\(at.formatted(day)) at \(clock(at, calendar: calendar))"
    }

    // date reads an RFC 3339 time, with or without fractional seconds.
    static func date(_ text: String) -> Date? {
        let plain = ISO8601DateFormatter()
        if let date = plain.date(from: text) { return date }
        let fraction = ISO8601DateFormatter()
        fraction.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return fraction.date(from: text)
    }
}

// SettingsModel drives the settings window: tokens, picked places, what the index holds, and
// the Index, Refresh, Clear Index, and Reset actions. It owns the open core and hands it to the search.
@MainActor
public final class SettingsModel: ObservableObject {
    // status is what the index held when last read, nil before the first read.
    @Published public private(set) var status: IndexStatus?
    // statusAt is the clock status was read at.
    @Published public private(set) var statusAt = Date()
    // busy names the action running, nil when idle.
    @Published public private(set) var busy: String?
    // lines are the outcomes of the last action, one sentence each.
    @Published public private(set) var lines: [String] = []
    // saved are the secret names the store holds.
    @Published public private(set) var saved: Set<String> = []
    // placeNames are the names of the picked places, by slot.
    @Published public private(set) var placeNames: [BookmarkSlot: String] = [:]
    // teamsIDs are the stored Microsoft Teams tenant and client ID, by secret name. Neither is a
    // secret, so the card shows them, and no other name is ever read into it.
    @Published public private(set) var teamsIDs: [String: String] = [:]
    // addresses are the stored Jira and Confluence site addresses, by secret name. Neither is a
    // secret, so the cards show them as they were saved.
    @Published public private(set) var addresses: [String: String] = [:]
    // slackReadsAsApp reports whether the stored Slack token is an app's, which reads only the
    // channels the app is in, rather than a person's.
    @Published public private(set) var slackReadsAsApp = false
    // teamsTrouble is the last Microsoft Teams sign-in that did not go through, nil before any and
    // after one that did.
    @Published public private(set) var teamsTrouble: TeamsTrouble?
    // source is the title of the card the Sources tab shows, kept here so the tab opens again on
    // the source picked last.
    @Published public var source = SourceCard.all[0].title
    // progress is the newest line of the run going now, nil when there is none yet.
    @Published public private(set) var progress: String?
    // canCancel reports whether the run going now can be stopped.
    @Published public private(set) var canCancel = false
    // login says whether the app opens at login, nil when it has no login item.
    @Published public private(set) var login: LoginState?
    // lastRun is the last index or refresh that ran, nil before the first.
    @Published public private(set) var lastRun: LastRun?
    // people are everyone the index holds, as of the last loadPeople.
    @Published public private(set) var people: [ListedPerson] = []
    // peopleError says why the people list did not load, nil when it did.
    @Published public private(set) var peopleError: String?
    // scopes are what the token sources read, saved on every change once a load has succeeded.
    @Published public var scopes: Scopes {
        didSet {
            if !reloadingScopes {
                saveScopes()
            }
        }
    }
    // scopesLoaded reports whether the store has answered a read of the scopes. Until it has,
    // nothing is saved, so an edit never overwrites saved scopes that were never read.
    private var scopesLoaded = false
    // reloadingScopes is set while loadScopes puts what the store holds into scopes, so the reload
    // does not save them back.
    private var reloadingScopes = false
    // core is the open data directory, nil when it did not open.
    public private(set) var core: Core?
    // lastAttempt is when refreshIfStale last started a refresh, so a refresh that keeps failing
    // waits a full interval before it runs again.
    private var lastAttempt: Date?
    // onCore hears every core the model opens, so the search follows a clear.
    public var onCore: ((Core?) -> Void)?
    // onReset hears a Reset that removed the settings in resetKeys, so a model holding one reads
    // it again.
    public var onReset: (() -> Void)?
    // sectionKey is the UserDefaults key the main window keeps the section it showed last under.
    nonisolated public static let sectionKey = "WhoToAskSection"
    // resetKeys are the settings Reset removes with everything else, since it returns the app to
    // a first install. Clear Index keeps them.
    public static let resetKeys = [
        HistoryModel.keepKey, LastLook.key, sectionKey, teamsSignedInKey, ThemeStore.themeKey, ThemeStore.customKey,
        ShortcutModel.enabledKey, ShortcutModel.comboKey,
    ]
    // teamsSignedInKey is the UserDefaults key the time of the last Teams sign-in is kept under,
    // so a read refused before it no longer asks for another.
    nonisolated public static let teamsSignedInKey = "WhoToAskTeamsSignedIn"
    // teamsSigningIn names the sign-in run, so the card can tell it from any other.
    public static let teamsSigningIn = "Signing in to Microsoft Teams"
    // stopSignIn closes the sign-in page of the sign-in running now, nil when none is.
    private var stopSignIn: (@MainActor () -> Void)?
    // onSample hears whether the index holds the sample company after each status read.
    public var onSample: ((Bool) -> Void)?
    // onEmpty hears whether the open index holds no one after each status read.
    public var onEmpty: ((Bool) -> Void)?
    // onFailedSources hears failedSources after each status read.
    public var onFailedSources: (([String]) -> Void)?
    // onIndexChanged hears that a run finished without failing, such as an index, a refresh, or a
    // sample load, so the search answers its question again from what the index now holds.
    public var onIndexChanged: (@MainActor () async -> Void)?

    // dir is the data directory Clear Index removes.
    private let dir: URL
    // open opens dir under its key.
    private let open: () throws -> Core
    // key reads the key the index is sealed under.
    private let key: () throws -> String
    // secrets stores tokens and site addresses.
    private let secrets: SecretStore
    // places stores the picked folders and files.
    private let places: PlaceStore
    // canceled reports that the person stopped the run going now.
    private var canceled = false
    // defaults stores the refresh interval.
    private let defaults: UserDefaults
    // sampleDir is the sample company the app bundles, nil when it has none.
    private let sampleDir: URL?
    // loginItem turns opening at login on and off, nil when the app has none.
    private let loginItem: LoginItem?
    // clock is the time a run starts at.
    private let clock: () -> Date
    // network says whether the Mac is online, nil to take it as online.
    private let network: NetworkPath?
    // networkRest waits out the moments after the network comes back, before a VPN is up.
    private let networkRest: @MainActor () async -> Void
    // networkWait is that wait while it runs, nil when none does. No refresh starts on its own
    // meanwhile.
    private var networkWait: Task<Void, Never>?
    // ran is what the run going now did, nil until it reads a source.
    private var ran: LastRun?
    // logged is the kind of the run whose start was logged, so its end is logged even when the run
    // fails and ran is cleared.
    private var logged: LastRun.Kind?
    // log records when a run starts and ends, with no paths, names, or line text.
    private let log = Logger(subsystem: "com.dcadolph.whotoask", category: "index")

    // init opens dir with open and reads which secrets and places are saved. A store that refuses
    // the scopes read leaves them empty and unsaved until a later load succeeds. clock tells the
    // time a run starts at. key reads the key open opens dir under, empty for a plain index, which Clear
    // Index needs to keep the list of people removed. network says whether the Mac is online, and
    // networkRest is the wait between the network coming back and the check for a stale index.
    public init(dir: URL, open: @escaping () throws -> Core, secrets: SecretStore, places: PlaceStore,
                defaults: UserDefaults = .standard, sampleDir: URL? = nil, loginItem: LoginItem? = nil,
                clock: @escaping () -> Date = Date.init, key: @escaping () throws -> String = { "" },
                network: NetworkPath? = nil,
                networkRest: @escaping @MainActor () async -> Void = { try? await Task.sleep(for: .seconds(10)) }) {
        self.dir = dir
        self.clock = clock
        self.key = key
        self.network = network
        self.networkRest = networkRest
        self.sampleDir = sampleDir
        self.loginItem = loginItem
        login = loginItem?.state
        self.open = open
        self.secrets = secrets
        self.places = places
        self.defaults = defaults
        let stored = try? Scopes.read(secrets)
        scopes = stored ?? Scopes()
        scopesLoaded = stored != nil
        reopen()
        readSaved()
        network?.onReturn = { [weak self] in self?.networkReturned() }
    }

    // networkReturned checks for a stale index once the network has been back a moment. A network
    // that comes back again meanwhile starts the wait over.
    private func networkReturned() {
        networkWait?.cancel()
        networkWait = Task { [weak self, networkRest] in
            await networkRest()
            guard !Task.isCancelled, let self else { return }
            networkWait = nil
            await refreshIfStale(now: clock())
        }
    }

    // setOpensAtLogin asks the system to change the setting, then shows what the system says, so
    // a refusal never reads as done. Turning it on after a person turned it off in System Settings
    // is refused with an approval state, which loginNote explains better than the error does.
    public func setOpensAtLogin(_ on: Bool) {
        guard let loginItem else { return }
        do {
            if on {
                try loginItem.enable()
            } else {
                try loginItem.disable()
            }
        } catch {
            if !on || loginItem.state != .needsApproval {
                lines = ["Could not change opening at login: \(SearchModel.describe(error))"]
            }
        }
        login = loginItem.state
    }

    // loginNote says what a person has to do before the app opens at login, nil when nothing.
    public var loginNote: String? {
        login == .needsApproval ? "Turn WhoToAsk on in System Settings, under General, Login Items." : nil
    }

    // scopesNotSaved says an edit to the scopes was not kept, since the store has not answered a
    // read of them yet.
    private static let scopesNotSaved = "This change is not saved because the Keychain has not answered yet."

    // saveScopes keeps the scopes in the secret store, or says why it could not. Before a load has
    // succeeded it writes nothing, since what the store holds was never read and would be lost.
    private func saveScopes() {
        guard scopesLoaded else {
            lines = [Self.scopesNotSaved]
            return
        }
        do {
            try scopes.save(secrets)
        } catch {
            lines = ["Could not save to the Keychain: \(SearchModel.describe(error))"]
        }
    }

    // saveSecret stores value under name, or deletes the secret when value is empty. A site address
    // is tidied first, and a value that could never work is refused with why.
    public func saveSecret(_ name: String, _ value: String) {
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            secrets.delete(name)
            readSaved()
            return
        }
        if let slip = TokenField.slip(name, trimmed), slip.blocks {
            lines = [slip.line]
            return
        }
        do {
            try secrets.set(name, Self.addressNames.contains(name) ? SiteAddress.clean(trimmed).url : trimmed)
        } catch {
            lines = ["Could not save to the Keychain: \(SearchModel.describe(error))"]
        }
        readSaved()
    }

    // addressNames are the secret names of the site addresses, which the cards show once saved.
    public static let addressNames = [SecretName.jiraURL, SecretName.confluenceURL]

    // needsSlackInvite reports whether the Slack card says to invite the app to channels: an app's
    // token is stored and no read of Slack has found a channel yet. A read recorded before runs
    // kept what they found counts as one that did. It stays quiet under the sample company, where
    // Index Now is off.
    public var needsSlackInvite: Bool {
        guard slackReadsAsApp, status?.sample != true else { return false }
        return !(status?.scopes ?? []).contains { scope in
            guard scope.source == "slack", scope.ranAt != nil else { return false }
            guard let found = scope.found else { return true }
            return found.channels > 0 && found.inNoChannel != true
        }
    }

    // slackInvite says what to do between saving an app's token and the first Index Now.
    public static let slackInvite = "Next, invite your app to the channels it should read. Then press Index Now."

    // sameTokenWorks reports whether card has no token and the token stored on the other Atlassian
    // card works on it, which holds only between two Cloud sites.
    public func sameTokenWorks(on card: SourceCard) -> Bool {
        let tokens = ["jira": SecretName.jiraToken, "confluence": SecretName.confluenceToken]
        guard let own = tokens[card.source], !has(own), !scopes.jiraServer, !scopes.confluenceServer else { return false }
        return tokens.values.contains(where: has)
    }

    // forgetSecret deletes the secret stored under name and, when a source requires that secret,
    // stops refreshing the source, since it could only fail from then on. A secret no source
    // requires leaves every refresh alone. The secret stays if forgetting the scopes fails, so the
    // person can try again. What the source already put in the index stays until Clear Index.
    public func forgetSecret(_ name: String) async {
        let sources = SourceCard.all.map(\.source).filter { SecretName.required(by: $0, in: scopes).contains(name) }
        await run("Forgetting", cancelable: false) { core in
            for source in sources {
                try await core.forgetScopes(source)
            }
            self.secrets.delete(name)
            self.readSaved()
            return []
        }
    }

    // pick remembers url for slot and indexes it, and stops refreshing the place it replaces once
    // the new one has indexed. A pick whose index fails or is canceled puts back the place slot
    // held before, or forgets slot when it held none, so a picked place is always one that
    // indexed. Nothing is saved while a run is going, while the index is not open, or when the
    // store refuses to say what slot holds, since the place picked before could not be put back.
    public func pick(_ url: URL, as slot: BookmarkSlot) async {
        guard refuseWhileBusy() else { return }
        guard core != nil else {
            lines = ["The index is not open."]
            return
        }
        let old: String?
        do {
            old = try places.kept(slot)
        } catch {
            let why = SearchModel.describe(error)
            lines = ["Could not read the place picked before, so it stays picked: \(why)"]
            return
        }
        do {
            try places.save(url, in: slot)
        } catch {
            let why = SearchModel.describe(error)
            lines = ["Could not keep access to \(url.lastPathComponent): \(why)"]
            return
        }
        readSaved()
        var notPutBack: String?
        await run("Indexing \(url.lastPathComponent)") { core in
            do {
                guard let url = try self.places.resolve(slot) else { return [] }
                defer { self.places.release(url) }
                self.started(.indexed)
                let line = try await self.index(core, IndexJob.forPlace(slot, url))
                self.ran?.note(slot.source, worked: true)
                return [line]
            } catch {
                notPutBack = self.putBack(old, in: slot)
                throw error
            }
        }
        if let notPutBack {
            lines.append(notPutBack)
        }
    }

    // putBack undoes a pick that did not index: it stores old, the text slot's place was kept as
    // before the pick, in slot again, or forgets slot when it held no place. It tries once, and
    // returns a line when the store refuses the write, which leaves slot as the store left it.
    private func putBack(_ old: String?, in slot: BookmarkSlot) -> String? {
        defer { readSaved() }
        guard let old else {
            places.forget(slot)
            return nil
        }
        do {
            try places.restore(old, in: slot)
            return nil
        } catch {
            return "Could not put back the place picked before: \(SearchModel.describe(error))"
        }
    }

    // forgetPlace drops slot's place and stops refreshing it, since it could only fail from then
    // on. The place stays if that fails, so the person can try again. What it already put in the
    // index stays until Clear Index.
    public func forgetPlace(_ slot: BookmarkSlot) async {
        await run("Forgetting", cancelable: false) { core in
            try await core.forgetScopes(slot.source)
            self.places.forget(slot)
            self.readSaved()
            return []
        }
    }

    // teamsSignedIn reports whether a Microsoft Teams sign-in is stored.
    public var teamsSignedIn: Bool {
        has(SecretName.teamsRefreshToken)
    }

    // teamsIDNames are the secret names of the two IDs the Teams card shows and saves as typed.
    public static let teamsIDNames = [SecretName.teamsTenant, SecretName.teamsClientID]

    // setTeamsID stores value, trimmed, as the Teams tenant or client ID name, or deletes it when
    // value is blank, so the card keeps an ID from the moment it is typed and a person who closes
    // Settings while waiting on their admin finds it there. It writes that one name and touches
    // no other secret or place, since the card calls it on every keystroke. Any other name is
    // refused.
    public func setTeamsID(_ name: String, _ value: String) {
        guard Self.teamsIDNames.contains(name) else { return }
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            secrets.delete(name)
        } else {
            do {
                try secrets.set(name, trimmed)
            } catch {
                lines = ["Could not save to the Keychain: \(SearchModel.describe(error))"]
            }
        }
        let kept = secrets.get(name)
        if teamsTrouble?.aboutIDs == true {
            teamsTrouble = nil
        }
        teamsIDs[name] = kept
        if kept != nil {
            saved.insert(name)
        } else {
            saved.remove(name)
        }
    }

    // canSignInToTeams reports whether the Teams card holds a tenant and a client id of the right
    // shape, each typed in typed, by secret name, or stored.
    public func canSignInToTeams(typed: [String: String]) -> Bool {
        Self.teamsIDNames.allSatisfy { name in
            let value = typed[name].flatMap { $0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : $0 }
                ?? teamsIDs[name] ?? ""
            return TeamsSetup.wellFormed(name, value)
        }
    }

    // signingInToTeams reports whether a Teams sign-in is running now.
    public var signingInToTeams: Bool { busy == Self.teamsSigningIn }

    // teamsSignInRefused reports whether a Teams sign-in is stored and Microsoft refused it on the
    // last read of Teams since it was made, as a sign-in that ran out or that the admin revoked.
    public var teamsSignInRefused: Bool {
        guard teamsSignedIn else { return false }
        let at = defaults.object(forKey: Self.teamsSignedInKey) as? Date
        return Self.teamsSignInRefused(status?.scopes ?? [], signedInAt: at)
    }

    // teamsSignInRefused reports whether scopes hold a Teams read refused for its sign-in after
    // signedInAt, or at any time when no sign-in time is known. The engine words a refused
    // sign-in this way whatever Microsoft's code, and tells the person to sign in on this card.
    static func teamsSignInRefused(_ scopes: [IndexScope], signedInAt: Date?) -> Bool {
        scopes.contains { scope in
            guard scope.source == "teams", let error = scope.error,
                  error.contains("Microsoft refused the Teams sign-in") else { return false }
            guard let signedInAt else { return true }
            guard let tried = scope.attemptedAt.flatMap(IndexFooter.date) else { return false }
            return tried > signedInAt
        }
    }

    // state says whether card holds what its source needs, as the source list says it: the
    // card's own state from what is saved, picked, and scoped, except that the Teams card needs a
    // sign-in again once Microsoft refused the stored one, and its two IDs count only when they
    // have the right shape.
    public func state(of card: SourceCard) -> CardState {
        let state = card.state(saved: saved, placed: Set(placeNames.keys), scopes: scopes)
        guard card.source == "teams" else { return state }
        if teamsSignInRefused {
            return .needs("Needs sign-in")
        }
        if state == .needs("Needs sign-in"), !canSignInToTeams(typed: [:]) {
            return .notSetUp
        }
        return state
    }

    // signInToTeams signs in to Microsoft Teams with the tenant and client id typed on the card,
    // or the ones stored when a field is left empty. authenticate shows Microsoft's sign-in page at
    // the address it is given and returns the address the page sent the browser back to, or nil
    // when the sign-in closed first. stop closes the page, and Cancel calls it, which ends the
    // sign-in with no note. The core checks the answer, trades its code for the sign-in under the
    // host log, and stores the tenant, the client id, and the sign-in in the Keychain, with the
    // time it was made. A sign-in that did not go through, a closed page included, is kept in
    // teamsTrouble for the card's note and puts no line in the outcome strip, so it shows once.
    // Nothing runs while another action is going. It reports whether this sign-in was stored.
    @discardableResult
    public func signInToTeams(tenant: String, clientID: String,
                              authenticate: @escaping @MainActor (URL) async throws -> URL?,
                              stop: (@MainActor () -> Void)? = nil) async -> Bool {
        let tenant = typedOrStored(tenant, SecretName.teamsTenant)
        let clientID = typedOrStored(clientID, SecretName.teamsClientID)
        var stored = false
        var trouble: TeamsTrouble?
        await run(Self.teamsSigningIn, cancelable: stop != nil) { core in
            self.teamsTrouble = nil
            self.stopSignIn = stop
            defer { self.stopSignIn = nil }
            do {
                let page = try await core.teamsSignInStart(tenant: tenant, clientID: clientID)
                guard let back = try await authenticate(page) else {
                    trouble = .closed
                    return []
                }
                defer { self.readSaved() }
                try await core.teamsSignInFinish(back, now: self.clock())
                self.defaults.set(self.clock(), forKey: Self.teamsSignedInKey)
                stored = true
                return ["Signed in to Microsoft Teams. Index Now reads it."]
            } catch {
                trouble = TeamsTrouble(describing: SearchModel.describe(error))
                return []
            }
        }
        if let trouble, !canceled {
            teamsTrouble = trouble
        }
        return stored
    }

    // signOutOfTeams deletes the stored Microsoft Teams sign-in and stops refreshing Teams, as
    // forgetting a token does. The tenant and client id stay, so Sign In works again at once.
    public func signOutOfTeams() async {
        await forgetSecret(SecretName.teamsRefreshToken)
    }

    // customThemeCount is how many custom themes Reset would delete.
    public var customThemeCount: Int { ThemeStore.customCount(in: defaults) }

    // typedOrStored is value trimmed, or what the store holds under name when value is blank.
    private func typedOrStored(_ value: String, _ name: String) -> String {
        let typed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return typed.isEmpty ? secrets.get(name) ?? "" : typed
    }

    // reset forgets every token, site address, scope, and picked place, then deletes the data
    // directory and its key and opens a fresh, empty one under a new key, so WhoToAsk is back to
    // the way it was when first installed. While the core is open it stops every refresh through
    // the core first, and stops there when the core refuses. When the index is not open it skips
    // that step, since the delete takes every recorded scope with it, so a lost key or a damaged
    // index never blocks a reset. The key stays when the delete fails, since the files it seals
    // are still there. Nothing is touched while a run is going.
    public func reset() async {
        guard refuseWhileBusy() else { return }
        let core = core
        busy = "Resetting"
        do {
            for card in SourceCard.all where !card.source.isEmpty {
                try await core?.forgetScopes(card.source)
            }
            for slot in BookmarkSlot.allCases {
                try await core?.forgetScopes(slot.source)
                places.forget(slot)
            }
            for name in SourceCard.stored {
                secrets.delete(name)
            }
            scopes = Scopes()
            secrets.delete(SecretName.scopes)
            teamsTrouble = nil
            readSaved()
        } catch {
            lines = [SearchModel.describe(error)]
            busy = nil
            return
        }
        if emptied({ try Core.wipe(dir: dir) }) != nil {
            secrets.delete(SecretName.indexKey)
            Self.resetKeys.forEach(defaults.removeObject)
            onReset?()
            lines = ["Reset. Nothing is kept."]
        }
        reopen()
        if !scopesLoaded {
            reloadSaved()
        }
        busy = nil
        await loadStatus()
    }

    // placeGone says why a picked place that no longer resolves was not read.
    static let placeGone = "The file or folder you picked is gone. Pick it again in Settings."

    // indexAll indexes every picked place and every token source with a scope. It names each place
    // that is gone and each token source skipped for an empty scope, and stops a refresh reading what
    // a skipped source read before.
    public func indexAll() async {
        await run("Indexing") { core in
            let (opened, gone) = self.resolveAll()
            defer { opened.values.forEach(self.places.release) }
            var jobs = BookmarkSlot.allCases.compactMap { slot in opened[slot].map { IndexJob.forPlace(slot, $0) } }
            jobs += IndexJob.forTokens(self.scopes) { self.secrets.get($0) != nil }
            let unscoped = self.unscoped()
            let skipped = unscoped.map(\.line)
            // Scopes the Keychain never handed over only look empty.
            if self.scopesLoaded {
                for (source, _) in unscoped { try await core.forgetScopes(source) }
            }
            guard !jobs.isEmpty || !gone.isEmpty else {
                return skipped.isEmpty ? ["Nothing to index yet. Pick a folder or add a token first."] : skipped
            }
            self.started(.indexed)
            self.ran?.offline = await self.offline()
            var out: [String] = []
            for slot in gone {
                self.ran?.note(slot.source, worked: false)
                out.append(SourceLabel.failed(slot.source, Self.placeGone))
            }
            for job in jobs {
                guard !self.canceled else { break }
                self.busy = "Indexing \(SourceLabel.of(job.source))"
                self.progress = nil
                do {
                    out.append(try await self.index(core, job.fromStart))
                    self.ran?.note(job.source, worked: true)
                } catch {
                    guard !self.canceled else { break }
                    self.ran?.note(job.source, worked: false)
                    out.append(SourceLabel.failed(job.source, SearchModel.plain(error)))
                }
                self.lines = out
            }
            return self.canceled ? out + ["Canceled."] : out + skipped
        }
    }

    // unscoped lists, in card order, the token sources with every secret they need saved and nothing
    // to read, so Index Now skips them, each with the line that says so.
    private func unscoped() -> [(source: String, line: String)] {
        SourceCard.all.compactMap { card in
            guard !card.source.isEmpty,
                  SecretName.required(by: card.source, in: scopes).allSatisfy({ secrets.get($0) != nil }) else { return nil }
            return scopes.need(card.source).map { (card.source, $0.line) }
        }
    }

    // refresh replays every scope indexed before, with access to every picked place held for the
    // call, since a recorded git or file scope reads that place again.
    public func refresh() async {
        await refresh(onItsOwn: false)
    }

    // retry replays every scope source recorded, and no other source, as Retry on Sources and
    // data asks.
    public func retry(_ source: String) async {
        await refresh(onItsOwn: false, only: [source])
    }

    // refresh runs a refresh a person started, or the app on its own when onItsOwn is set, and
    // says which in the busy label and the first line. It reads a picked place that moved from
    // where it is now before the core replays every recorded scope of the sources in only, or of
    // every source when only is empty, and holds access to every place that resolves until the
    // run ends.
    private func refresh(onItsOwn: Bool, only: [String] = [], now: Date = Date()) async {
        await run(onItsOwn ? "Refreshing on its own" : "Refreshing") { core in
            let status = try await core.status()
            if status.builtAt == nil {
                return ["Nothing to refresh yet. Index something first."]
            }
            var opened: [BookmarkSlot: URL] = [:]
            defer { opened.values.forEach(self.places.release) }
            for slot in BookmarkSlot.allCases {
                opened[slot] = self.resolveAlone(slot)
            }
            self.started(onItsOwn ? .refreshedOnItsOwn : .refreshed)
            self.ran?.offline = await self.offline()
            var moved: (lines: [String], canceled: Bool) = ([], false)
            if !status.sample {
                let replayed = status.scopes.filter { only.isEmpty || only.contains($0.source) }
                moved = await self.readMoved(core, opened, replayed)
            }
            if moved.canceled {
                self.ran = nil
                return moved.lines + ["Canceled."]
            }
            let result = try await core.refresh(only, now: now, onItsOwn: onItsOwn, offline: self.ran?.offline == true)
            if result.results.isEmpty, result.canceled != true {
                self.ran = nil
                return moved.lines + Self.unread(result, onItsOwn: onItsOwn)
            }
            for scope in result.results where scope.ok || self.isSetUp(scope.source) {
                self.ran?.note(scope.source, worked: scope.ok)
            }
            let done = moved.lines + result.results.map(\.line)
            return result.canceled == true ? done + ["Canceled."] : done
        }
    }

    // offline reports whether the Mac has no network now.
    private func offline() async -> Bool {
        guard let network else { return false }
        return await !network.online()
    }

    // isSetUp reports whether every secret source needs is saved. A source missing one is skipped
    // on purpose, so a refresh does not count it as one it could not read.
    private func isSetUp(_ source: String) -> Bool {
        SecretName.required(by: source, in: scopes).allSatisfy(saved.contains)
    }

    // resolveAlone starts access to slot's place and returns it, or nil when the slot holds no
    // place or the place no longer resolves. A refresh goes on without such a place, so the replay
    // of what the place recorded fails for want of it and the core records why.
    private func resolveAlone(_ slot: BookmarkSlot) -> URL? {
        do {
            return try places.resolve(slot)
        } catch {
            return nil
        }
    }

    // readMoved indexes each opened place whose source recorded scopes and none of them for the
    // path the place resolves to now, since a bookmark follows a move or a rename and the recorded
    // flags do not. A read that works drops the old scope. A read that fails keeps it, so the
    // replay after it fails and the core records why. It returns a line for each read that failed
    // and whether the person canceled.
    private func readMoved(_ core: Core, _ opened: [BookmarkSlot: URL],
                           _ scopes: [IndexScope]) async -> (lines: [String], canceled: Bool) {
        var out: [String] = []
        for slot in BookmarkSlot.allCases {
            let recorded = scopes.filter { $0.source == slot.source }.map(\.scope)
            guard let url = opened[slot], !recorded.isEmpty,
                  !recorded.contains(IndexJob.scopeKey(slot, url)) else { continue }
            guard !canceled else { return (out, true) }
            let job = IndexJob.forPlace(slot, url)
            do {
                _ = try await index(core, job)
                ran?.note(job.source, worked: true)
            } catch {
                guard !canceled else { return (out, true) }
                out.append(SourceLabel.failed(job.source, SearchModel.plain(error)))
            }
        }
        return (out, false)
    }

    // unread says why a refresh that read nothing did not. A source held back since it was read less
    // than a day ago is named only to a person who asked.
    static func unread(_ result: RefreshResult, onItsOwn: Bool) -> [String] {
        guard let held = result.held, !held.isEmpty else { return [nothingRefreshed] }
        guard !onItsOwn else { return [] }
        return Set(held.map(\.source)).sorted().map {
            "\(SourceLabel.of($0)) was read less than a day ago. Index Now reads it now."
        }
    }

    // nothingRefreshed says a refresh had no recorded scope to run.
    private static let nothingRefreshed = "Nothing to refresh: index a source at least once first."

    // canLoadSample reports whether the sample company can load now: the app bundles one and the
    // index is empty or already holds it, so real data is never in the way.
    public var canLoadSample: Bool {
        guard sampleDir != nil, let status else { return false }
        return status.builtAt == nil || status.sample
    }

    // loadSample loads the bundled sample company.
    public func loadSample() async {
        guard let sampleDir else { return }
        await run("Loading the sample company", cancelable: false) { core in
            let got = try await core.importSample(from: sampleDir)
            return ["Loaded the sample company: \(got.people) people from \(got.sources) sources. Clear Index removes it."]
        }
    }

    // intervalKey is the UserDefaults key for how many seconds old the index may get before
    // refreshIfStale refreshes it.
    public static let intervalKey = "WhoToAskRefreshIntervalSeconds"
    // defaultInterval is six hours.
    public static let defaultInterval: TimeInterval = 6 * 3600

    // refreshInterval is the stored interval, or six hours when none is set.
    public var refreshInterval: TimeInterval {
        let stored = defaults.double(forKey: Self.intervalKey)
        return stored > 0 ? stored : Self.defaultInterval
    }

    // refreshNote says what the two buttons do and how often a refresh runs on its own, or why
    // they are off while the sample company is loaded.
    public var refreshNote: String {
        if status?.sample == true {
            return "Index Now and Refresh Now read your own sources, so they stay off while the "
                + "sample company is loaded. Clear Index on the Privacy tab removes it, then set up "
                + "a source in Sources."
        }
        let minutes = Int(refreshInterval / 60)
        let every = minutes % 60 == 0
            ? Count.words(minutes / 60, "hour", "hours") : Count.words(minutes, "minute", "minutes")
        return "Index Now reads every source from the start. Refresh Now picks up what changed since, "
            + "and runs on its own every \(every)."
    }

    // reopenIfClosed tries the data directory again after an open that failed, such as under a
    // locked Keychain, and once it opens reads the scopes and what is saved again, since a locked
    // Keychain read as nothing saved. The menu opening and the Mac waking call it, and the timer
    // does not, so a Keychain prompt never repeats on its own.
    public func reopenIfClosed() {
        guard core == nil, busy == nil else { return }
        reopen()
        if core != nil {
            lines = []
            reloadSaved()
        }
    }

    // refreshIfStale refreshes when the index at now is older than the interval and no refresh
    // started within the interval, and reports whether it refreshed. In between it tries again
    // only the sources it could not reach or that had trouble of their own, once each is due. It starts nothing that needs a
    // network while the Mac has none, so being offline is never recorded as a source failing. The
    // menu opening, the Mac waking, the network coming back, and the timer all call it.
    @discardableResult
    public func refreshIfStale(now: Date = Date()) async -> Bool {
        guard busy == nil, networkWait == nil, let core,
              let status = try? await core.status(now: now), status.builtAt != nil, !status.sample
        else { return false }
        let interval = refreshInterval
        let rested = lastAttempt.map { now.timeIntervalSince($0) >= interval } ?? true
        let stale = rested && TimeInterval(status.ageSeconds) >= interval
        let due = stale ? [] : Self.retriesDue(status.scopes, now: now, interval: interval)
        guard stale || !due.isEmpty else { return false }
        let reads = stale ? status.scopes.map(\.source) : due
        if !reads.allSatisfy(LastRun.isLocal), await offline() { return false }
        guard busy == nil, networkWait == nil else { return false }
        if stale { lastAttempt = now }
        await refresh(onItsOwn: true, only: due, now: now)
        return true
    }

    // firstRetry is how long after the first miss of a source the app tries it again.
    static let firstRetry: TimeInterval = 15 * 60
    // laterRetry is how long it waits between the tries after that.
    static let laterRetry: TimeInterval = 3600

    // retriesDue names the sources in scopes that could not be reached, or had trouble of their
    // own, and whose next try is due at now: 15 minutes after the first miss, then every hour, or every interval when that is
    // shorter.
    static func retriesDue(_ scopes: [IndexScope], now: Date, interval: TimeInterval) -> [String] {
        let due = scopes.filter { scope in
            guard let misses = scope.misses, misses > 0,
                  let tried = scope.attemptedAt.flatMap(IndexFooter.date) else { return false }
            return now.timeIntervalSince(tried) >= min(misses == 1 ? firstRetry : laterRetry, interval)
        }
        return Set(due.map(\.source)).sorted()
    }

    // listLost says the list of people kept out went with the index.
    static let listLost = "The list of people kept out could not be opened, so it was deleted too. "
        + "Remove them again to keep them out."

    // clearIndex deletes the index and opens a fresh, empty one in its place. The list of people
    // removed from the index stays, and so do the key it is sealed under, the tokens, and the picked
    // places, until reset. With no key to be had it deletes nothing and leaves the index open.
    public func clearIndex() async {
        guard refuseWhileBusy() else { return }
        busy = "Clearing"
        let sealed: String
        do {
            sealed = try key()
        } catch {
            lines = ["Clear Index failed: \(SearchModel.describe(error))"]
            busy = nil
            return
        }
        let cleared = emptied { try Core.clearIndex(dir: dir, key: sealed) }
        if let cleared {
            lines = ["Deleted \(cleared.removed.count) files. The index is empty."]
                + (cleared.listLost ? [Self.listLost] : [])
        }
        reopen()
        if !scopesLoaded {
            reloadSaved()
        }
        busy = nil
        await loadStatus()
    }

    // emptied closes the core and returns what delete did to the data directory. It sets lines to the
    // failure and returns nil when delete fails.
    private func emptied<T>(_ delete: () throws -> T) -> T? {
        core = nil
        onCore?(nil)
        do {
            return try delete()
        } catch {
            lines = ["Clear Index failed: \(SearchModel.describe(error))"]
            return nil
        }
    }

    // loadStatus reads what the index holds at now.
    public func loadStatus(now: Date = Date()) async {
        login = loginItem?.state
        guard let core else {
            status = nil
            onEmpty?(false)
            onFailedSources?([])
            return
        }
        statusAt = now
        do {
            status = try await core.status(now: now)
        } catch {
            status = nil
            lines = [SearchModel.describe(error)]
        }
        onSample?(status?.sample == true)
        onEmpty?(status?.people == 0)
        onFailedSources?(failedSources)
    }

    // refreshFailure says which sources failed their last try, nil when none did. It reads the
    // record the core keeps, so an automatic refresh nobody watched still shows, and a later
    // success clears it.
    public var refreshFailure: String? {
        Self.refreshFailure(status?.scopes ?? [], saved: saved, reading: scopes)
    }

    // failedSources names the sources that failed their last try, once each and in order, by
    // the same rule as refreshFailure.
    public var failedSources: [String] {
        Self.failedSources(status?.scopes ?? [], saved: saved, reading: scopes)
    }

    // refreshFailure says which of scopes failed their last try, by the rule of failedSources.
    static func refreshFailure(_ scopes: [IndexScope], saved: Set<String>, reading: Scopes) -> String? {
        let names = failedSources(scopes, saved: saved, reading: reading).map(SourceLabel.of)
        guard !names.isEmpty else { return nil }
        return "Last refresh failed for \(names.joined(separator: ", ")). Open Settings to see why."
    }

    // failedSources returns the sources in scopes whose last try failed, once each and sorted. A
    // source missing a secret it needs stays out: a person who forgot a token did that on purpose
    // and should not be told about it forever, and saving the token again picks the source back
    // up. A source that is only waiting to be tried again stays out too. reading is what Settings
    // has each source read, which says what secrets it needs.
    static func failedSources(_ scopes: [IndexScope], saved: Set<String>, reading: Scopes) -> [String] {
        let failed = scopes.filter { scope in
            scope.error != nil && !scope.waiting && SecretName.required(by: scope.source, in: reading).allSatisfy(saved.contains)
        }
        return Set(failed.map(\.source)).sorted()
    }

    // summary says how much the index holds and how old it is.
    public var summary: String {
        Self.summary(status, canLoadSample: canLoadSample)
    }

    // summary says in one sentence what s holds, with zero counts left out, and how old it is.
    static func summary(_ status: IndexStatus?, canLoadSample: Bool) -> String {
        guard let s = status else { return "The index is not open." }
        guard s.builtAt != nil else {
            let sample = canLoadSample ? ", or load the sample company to look around." : "."
            return "Nothing indexed yet. Pick a folder or add a token, then Index Now\(sample)"
        }
        var parts = [
            (s.people, "person", "people"), (s.teams, "team", "teams"), (s.channels, "channel", "channels"),
        ].filter { $0.0 > 0 }.map { Count.words($0.0, $0.1, $0.2) }
        // Deactivated people still count, since what they knew is still on record, and the
        // sentence says how many of them there are.
        if let gone = s.deactivated, gone > 0, s.people > 0 {
            parts[0] += " including \(gone) deactivated"
        }
        let counts = parts.isEmpty ? "No people yet." : "\(Count.list(parts))."
        let sealed = s.sealed ? " Encrypted on disk." : ""
        if s.sample {
            return "Sample company, not real people. \(counts) Loaded \(Age.words(s.ageSeconds)).\(sealed)"
        }
        return "\(counts) Indexed \(Age.words(s.ageSeconds)).\(sealed)"
    }

    // loadPeople reads everyone the index holds, for the window's People list.
    public func loadPeople() async {
        guard let core else {
            people = []
            peopleError = "The index is not open."
            return
        }
        do {
            people = try await core.people().people
            peopleError = nil
        } catch {
            people = []
            peopleError = SearchModel.failure(SearchModel.describe(error))
        }
    }

    // privacy says how the index is kept on this Mac.
    public var privacy: String {
        guard let s = status else { return "The index is not open." }
        guard s.sealed else {
            return "The index is not encrypted on disk. Tokens and picked folders stay in your Keychain."
        }
        return "The index is encrypted on disk. Its key, your tokens, and your picked folders stay in your Keychain."
    }

    // conversations says what the app keeps about Slack conversations on this Mac.
    public static let conversations = "For Slack, WhoToAsk stores who took part in each conversation, where and "
        + "when, a link back to it, and words from it so that you can search for it. It doesn't keep the full messages."

    // sampleBlocksPicks says why no folder or file can be picked while the sample company is
    // loaded, nil when one can.
    public var sampleBlocksPicks: String? {
        guard status?.sample == true else { return nil }
        return "Picking is off while the sample company is loaded. Clear Index on the Privacy tab removes it."
    }

    // sourceAges says how fresh each recorded source is, as of the last status read.
    public var sourceAges: [SourceAge] {
        SourceAge.rows(status?.scopes ?? [], sample: status?.sample == true, now: statusAt)
    }

    // has reports whether a secret is stored under name.
    public func has(_ name: String) -> Bool {
        saved.contains(name)
    }

    // refuseWhileBusy reports whether the model is idle, and says what to wait for when it is not.
    // Actions never overlap, so a wipe cannot run under an index that would write its files back.
    private func refuseWhileBusy() -> Bool {
        guard let busy else { return true }
        lines = ["\(busy) is still running. Try again when it finishes."]
        return false
    }

    // run marks the model busy with label, runs body on the open core, shows its lines, reads the
    // status again, and tells onIndexChanged when body did not fail. A cancelable body can be
    // stopped with cancel.
    private func run(_ label: String, cancelable: Bool = true, _ body: (Core) async throws -> [String]) async {
        guard refuseWhileBusy() else { return }
        guard let core else {
            lines = ["The index is not open."]
            return
        }
        busy = label
        canceled = false
        canCancel = cancelable
        ran = nil
        var finished = false
        do {
            let out = try await body(core)
            await settle(core)
            lines = headed(out)
            finished = true
        } catch {
            // A run that failed outright read nothing, so no line names it.
            ran = nil
            lines = [SearchModel.describe(error)]
        }
        if let ran {
            lastRun = ran
        }
        if let logged {
            let (action, starter) = Self.logWords(logged)
            let count = lines.count
            let stopped = canceled
            log.notice("""
                run ended: action=\(action, privacy: .public) by=\(starter, privacy: .public) \
                lines=\(count, privacy: .public) canceled=\(stopped, privacy: .public)
                """)
        }
        ran = nil
        logged = nil
        busy = nil
        progress = nil
        canCancel = false
        await loadStatus()
        if finished {
            await onIndexChanged?()
        }
    }

    // started marks the run going now as kind, from the moment it begins reading a source.
    private func started(_ kind: LastRun.Kind) {
        ran = LastRun(kind: kind, at: clock())
        logged = kind
        let (action, starter) = Self.logWords(kind)
        log.notice("run started: action=\(action, privacy: .public) by=\(starter, privacy: .public)")
    }

    // logWords names the action and who started it for the log, such as ("index", "person").
    private static func logWords(_ kind: LastRun.Kind) -> (action: String, starter: String) {
        switch kind {
        case .indexed: return ("index", "person")
        case .refreshed: return ("refresh", "person")
        case .refreshedOnItsOwn: return ("refresh", "app")
        }
    }

    // settle drops the run going now when it tried no source, since no line should then say one
    // ran, and looks up when a source last indexed when it could read none.
    private func settle(_ core: Core) async {
        guard let ran else { return }
        guard ran.tried else {
            self.ran = nil
            return
        }
        guard ran.read.isEmpty, let status = try? await core.status(now: clock()), !status.sample else { return }
        self.ran?.before = (status.readAt ?? status.builtAt).flatMap(IndexFooter.date)
    }

    // headed puts the line naming the run going now ahead of out, once it has read a source.
    private func headed(_ out: [String]) -> [String] {
        guard let ran, out.first != ran.line else { return out }
        return [ran.line] + out
    }

    // cancel stops the run going now and any job still waiting behind it. Nothing a finished job
    // saved is lost.
    public func cancel() {
        guard canCancel else { return }
        canceled = true
        canCancel = false
        progress = "Canceling"
        stopSignIn?()
        Task { await keepCanceling() }
    }

    // keepCanceling calls the core's cancel until the run ends, since a call landing in the moment
    // before the run registers with the core reaches nothing. A new run clears canceled, so this
    // never reaches a later one.
    private func keepCanceling() async {
        while canceled, busy != nil {
            core?.cancel()
            try? await Task.sleep(for: .milliseconds(100))
        }
    }

    // showProgress shows line from the core as the newest step, with no path into the app's
    // container. Once a run is canceling, the line stays.
    private func showProgress(_ line: String) {
        guard busy != nil, !canceled else { return }
        progress = line.replacingOccurrences(of: dir.path + "/", with: "")
            .replacingOccurrences(of: dir.path, with: "the data folder")
    }

    // follow sends core's progress lines to the main queue, which keeps them in order.
    private func follow(_ core: Core?) {
        core?.observeProgress { [weak self] line in
            DispatchQueue.main.async {
                MainActor.assumeIsolated { self?.showProgress(line) }
            }
        }
    }

    // index runs job, stops refreshing what the source read before if that changed, such as a
    // project taken out of Settings, and says in plain words what it read.
    private func index(_ core: Core, _ job: IndexJob) async throws -> String {
        let result = try await core.index(job.source, flags: job.flags, offline: ran?.offline == true)
        if !result.scope.isEmpty {
            try await core.forgetScopes(job.source, keep: result.scope)
        }
        return result.finishLine
    }

    // resolveAll starts access to every picked place that resolves, keyed by slot, and lists the slots
    // whose place is gone. The caller releases the places.
    private func resolveAll() -> (opened: [BookmarkSlot: URL], gone: [BookmarkSlot]) {
        var opened: [BookmarkSlot: URL] = [:]
        var gone: [BookmarkSlot] = []
        for slot in BookmarkSlot.allCases where places.has(slot) {
            if let url = resolveAlone(slot) { opened[slot] = url } else { gone.append(slot) }
        }
        return (opened, gone)
    }

    // reopen opens the data directory and hands the result to the search.
    private func reopen() {
        do {
            core = try open()
        } catch {
            core = nil
            lines = ["The index did not open: \(SearchModel.describe(error))"]
        }
        follow(core)
        onCore?(core)
    }

    // reloadSaved reads the scopes and which secrets and places are saved again once the core is
    // open. A store that refused at launch read as nothing saved, and it may answer now.
    private func reloadSaved() {
        guard core != nil else { return }
        loadScopes()
        readSaved()
    }

    // loadScopes puts the scopes the store holds into scopes without saving them back, and marks
    // the load as succeeded. A store that refuses the read leaves scopes and the mark as they were.
    private func loadScopes() {
        guard let stored = try? Scopes.read(secrets) else { return }
        reloadingScopes = true
        scopes = stored
        reloadingScopes = false
        scopesLoaded = true
    }

    // readSaved reads which secrets and places the stores hold.
    private func readSaved() {
        saved = Set(SourceCard.stored.filter { secrets.get($0) != nil })
        var ids: [String: String] = [:]
        for name in Self.teamsIDNames {
            ids[name] = secrets.get(name)
        }
        teamsIDs = ids
        var sites: [String: String] = [:]
        for name in Self.addressNames {
            sites[name] = secrets.get(name)
        }
        addresses = sites
        slackReadsAsApp = secrets.get(SecretName.slackToken).map { !$0.lowercased().hasPrefix("xoxp-") } ?? false
        var named: [BookmarkSlot: String] = [:]
        for slot in BookmarkSlot.allCases where places.has(slot) {
            if let url = try? places.resolve(slot) {
                named[slot] = url.lastPathComponent
                places.release(url)
            } else {
                named[slot] = "Needs picking again"
            }
        }
        placeNames = named
    }
}
