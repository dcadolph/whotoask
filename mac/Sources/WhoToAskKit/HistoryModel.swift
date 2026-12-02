import Foundation

// HistoryModel holds the questions kept on this Mac and the switch that says whether to keep
// them. The switch is a setting of this Mac, not data, so Clear Index never turns it back on.
@MainActor
public final class HistoryModel: ObservableObject {
    // keepKey is the UserDefaults key for the History switch.
    public static let keepKey = "WhoToAskKeepHistory"
    // keepByDefault is whether History keeps questions before the switch is ever touched.
    public static let keepByDefault = true

    // entries are the kept questions, newest first, as of the last read.
    @Published public private(set) var entries: [HistoryEntry] = []
    // read says entries have been read once, so an empty list means nothing is kept.
    @Published public private(set) var read = false
    // error says why the last read or change failed, nil when it did not.
    @Published public private(set) var error: String?
    // keep is the History switch. With it off no question is kept and no core call is made.
    @Published public var keep: Bool {
        didSet { if !rereading { defaults.set(keep, forKey: Self.keepKey) } }
    }

    // core is the open index, nil when none is open.
    private var core: Core?
    // defaults holds the switch.
    private let defaults: UserDefaults
    // epoch counts cores used, so an answer from an old core never lands.
    private var epoch = 0
    // rereading says keep is being read from defaults, so the read writes nothing back.
    private var rereading = false

    // init reads and writes through core and reads the switch from defaults.
    public init(core: Core?, defaults: UserDefaults = .standard) {
        self.core = core
        self.defaults = defaults
        keep = defaults.object(forKey: Self.keepKey) as? Bool ?? Self.keepByDefault
    }

    // reread reads the switch from defaults again without writing it, so a Reset that removed
    // the key leaves it removed and the switch back at its default.
    public func reread() {
        rereading = true
        keep = defaults.object(forKey: Self.keepKey) as? Bool ?? Self.keepByDefault
        rereading = false
    }

    // use switches to core and forgets everything read through the old one. The switch stays.
    public func use(_ core: Core?) {
        self.core = core
        epoch += 1
        entries = []
        read = false
        error = nil
    }

    // load reads the kept questions.
    public func load() async {
        guard let core else {
            error = "The index is not open."
            read = true
            return
        }
        let mine = epoch
        do {
            let answer = try await core.history()
            guard mine == epoch else { return }
            entries = answer.entries
            error = nil
        } catch {
            guard mine == epoch else { return }
            self.error = SearchModel.describe(error)
        }
        read = true
    }

    // record keeps question at now when the switch is on. It returns at once with the switch off
    // or no core. A record that fails changes nothing on screen and is not tried again, and one
    // that kept the question reads the list again once it has been read.
    public func record(_ question: String, now: Date = Date()) async {
        guard keep, let core else { return }
        let mine = epoch
        guard let answer = try? await core.recordAsk(question, now: now), answer.kept,
              mine == epoch, read else { return }
        await load()
    }

    // remove drops question from the kept questions.
    public func remove(_ question: String) async {
        await change { try await $0.removeFromHistory(question) }
    }

    // clear deletes every kept question.
    public func clear() async {
        await change { try await $0.clearHistory() }
    }

    // change runs body against the core and lands the list it returns, or says why it failed.
    private func change(_ body: (Core) async throws -> HistoryAnswer) async {
        guard let core else { return }
        let mine = epoch
        do {
            let answer = try await body(core)
            guard mine == epoch else { return }
            entries = answer.entries
            error = nil
            read = true
        } catch {
            guard mine == epoch else { return }
            self.error = SearchModel.describe(error)
        }
    }

    // when words the RFC 3339 time at as a History row shows it at now, such as "Today at 3:04 PM"
    // or "On Nov 26 at 3:04 PM". A time that does not read is shown as given.
    public static func when(_ at: String, now: Date = Date(), calendar: Calendar = .current) -> String {
        guard let date = IndexFooter.date(at) else { return at }
        let words = IndexFooter.when(date, now: now, calendar: calendar)
        return words.prefix(1).uppercased() + words.dropFirst()
    }
}
