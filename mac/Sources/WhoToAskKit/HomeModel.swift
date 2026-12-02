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
