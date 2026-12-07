import Foundation

// LastLook is when the owl or Home last read what changed in the index, kept across launches.
public struct LastLook {
    // key is the UserDefaults key the last look is kept under.
    public static let key = "WhoToAskLastLook"

    // defaults keeps the last look.
    private let defaults: UserDefaults

    // init keeps the last look in defaults.
    public init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
    }

    // read returns the last look, nil before the first one.
    public func read() -> Date? {
        defaults.object(forKey: Self.key) as? Date
    }

    // start starts the clock at now when there is no last look yet, and leaves one that exists.
    public func start(now: Date) {
        guard read() == nil else { return }
        defaults.set(now, forKey: Self.key)
    }

    // move sets the last look to now.
    public func move(now: Date) {
        defaults.set(now, forKey: Self.key)
    }
}

// HomeModel reads what changed in the index since the last look, for Home's third column.
@MainActor
public final class HomeModel: ObservableObject {
    // changes are who and what joined or left since the last look, nil before the first read.
    @Published public private(set) var changes: IndexChanges?
    // changesError says why the changes could not be read, nil when they were.
    @Published public private(set) var changesError: String?

    // look is the last look Home and the owl share.
    private let look: LastLook
    // lookedRead reports whether the last load read the changes, so leaving never moves the last
    // look past changes nobody saw.
    private var lookedRead = false

    // init keeps the last look in defaults.
    public init(defaults: UserDefaults = .standard) {
        look = LastLook(defaults: defaults)
    }

    // load reads what changed since the last look, or since now on the first look ever, which
    // starts the clock. A read that fails starts nothing and says why.
    public func load(core: Core?, now: Date = Date()) async {
        lookedRead = false
        guard let core else {
            changesError = "The index is not open."
            return
        }
        let last = look.read()
        do {
            let answer = try await core.changes(since: last ?? now)
            look.start(now: now)
            lookedRead = true
            changes = answer.changes
            changesError = nil
        } catch {
            changesError = SearchModel.describe(error)
        }
    }

    // left moves the last look to now, if the load that Home showed read the changes.
    public func left(now: Date = Date()) {
        guard lookedRead else { return }
        look.move(now: now)
        lookedRead = false
    }
}

// HomeState is what Home shows, from what has been read so far.
public enum HomeState: Equatable, Sendable {
    // failed is a core that did not open or a read that failed, with why.
    case failed(String)
    // loading is the index's status still being read.
    case loading
    // firstRun is an empty index that holds no sample company.
    case firstRun
    // ready is an index with something in it.
    case ready

    // statusFailed says why Home cannot show when the status read finished with nothing.
    public static let statusFailed = "What the index holds could not be read."

    // pick chooses the state. A core that did not open comes first, then a failed read of the
    // saved items or the changes, then the status still loading, then an empty index.
    public static func pick(coreOpen: Bool, status: IndexStatus?, statusRead: Bool, savedError: String?,
                            changesError: String?) -> HomeState {
        guard coreOpen else { return .failed("The index is not open.") }
        if let savedError { return .failed(savedError) }
        if let changesError { return .failed(changesError) }
        guard statusRead else { return .loading }
        guard let status else { return .failed(statusFailed) }
        return status.people == 0 && !status.sample ? .firstRun : .ready
    }
}

// HomeChangeGroup is one group of Home's changes column: its label and its names, as the core
// orders them. It holds no count.
public struct HomeChangeGroup: Equatable, Sendable {
    // label names the group, such as "Joined".
    public let label: String
    // names are the people, teams, or channels in the group, a channel as "#name".
    public let names: [String]
}

// HomeChanges is what Home's changes column shows: one line when everything in the index is new,
// or the groups that changed in order.
public enum HomeChanges: Equatable, Sendable {
    // everythingNew is an index whose every person joined since the last look.
    case everythingNew
    // groups are the groups with names, in order, empty when nothing changed.
    case groups([HomeChangeGroup])

    // everythingNewLine is the column's one line when everything is new.
    public static let everythingNewLine = "Everything in the index is new since you last looked."

    // groups sorts changes into Home's groups, leaving out a group with no names. When the people
    // who joined number at least the people the index holds, and the index holds someone, every
    // name would list, so it gives everythingNew in their place.
    public static func groups(_ changes: IndexChanges, people: Int) -> HomeChanges {
        let joined = changes.peopleJoined ?? []
        if people > 0 && joined.count >= people { return .everythingNew }
        let channel = { (names: [String]?) in (names ?? []).map(ChatApp.label) }
        let all = [
            HomeChangeGroup(label: "Joined", names: joined),
            HomeChangeGroup(label: "No longer in the index", names: changes.peopleLeft ?? []),
            HomeChangeGroup(label: "Teams added", names: changes.teamsAdded ?? []),
            HomeChangeGroup(label: "Teams removed", names: changes.teamsRemoved ?? []),
            HomeChangeGroup(label: "Channels added", names: channel(changes.channelsAdded)),
            HomeChangeGroup(label: "Channels removed", names: channel(changes.channelsRemoved)),
        ]
        return .groups(all.filter { !$0.names.isEmpty })
    }
}
