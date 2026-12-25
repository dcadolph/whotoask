import Foundation

extension Heading {
    // words says the heading on a subject's own page, by section 9.3 of the window's design note.
    public var words: String {
        switch self {
        case .nobody: "Nobody active on record"
        case .one: "One active person on record"
        case .two: "Two active people on record"
        case .more: "Three or more active people on record"
        }
    }

    // label heads the heading's column on Areas, by section 9.4.
    public var label: String {
        switch self {
        case .nobody: "Nobody active on record"
        case .one: "One active person on record"
        case .two: "Two active people on record"
        case .more: "Three or more active on record"
        }
    }

    // all is the four headings in the order Areas lays them out.
    public static let all: [Heading] = [.nobody, .one, .two, .more]
}

extension AreaCounts {
    // count returns how many subjects sit under heading.
    public func count(_ heading: Heading) -> Int {
        switch heading {
        case .nobody: none
        case .one: one
        case .two: two
        case .more: more
        }
    }
}

extension SubjectFact {
    // statement is the fact as the command line words it: subject, relation, object, then the
    // note when there is one.
    public var statement: String {
        let line = "\(subject) \(relation) \(object)"
        guard let detail, !detail.isEmpty else { return line }
        return "\(line). \(detail)"
    }

    // origin is the fact's source and the day it was recorded, either left out when unknown. The
    // core leaves out the time of a fact that names a person, so no day shows for one.
    public var origin: String {
        var parts: [String] = []
        if let source, !source.isEmpty { parts.append(source) }
        if let time, let day = Self.day(time) { parts.append(day) }
        return parts.joined(separator: ", ")
    }

    // day turns an RFC 3339 time into its date, as the command line prints it.
    static func day(_ time: String) -> String? {
        let parse = ISO8601DateFormatter()
        parse.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        let plain = ISO8601DateFormatter()
        guard let date = parse.date(from: time) ?? plain.date(from: time) else { return nil }
        let out = DateFormatter()
        out.locale = Locale(identifier: "en_US_POSIX")
        out.timeZone = TimeZone(identifier: "UTC")
        out.dateFormat = "yyyy-MM-dd"
        return out.string(from: date)
    }
}

// RecordModel reads the lists the window's Subjects, Channels, and Teams sections show, and the
// one subject, channel, or team a page shows. A read a newer one overtook changes nothing.
@MainActor
public final class RecordModel: ObservableObject {
    // subjects is every subject, by name, as of the last read.
    @Published public private(set) var subjects: [ListedSubject] = []
    // channels is every channel, by name.
    @Published public private(set) var channels: [ListedChannel] = []
    // teams is every team of record, then every code owner group, each by name.
    @Published public private(set) var teams: [ListedTeam] = []
    // read says the lists have been read once, so an empty list means an empty index.
    @Published public private(set) var read = false
    // listError says why the lists could not be read, nil when they were.
    @Published public private(set) var listError: String?
    // subject is the subject the page shows.
    @Published public private(set) var subject: SubjectAnswer?
    // team is the team the page shows.
    @Published public private(set) var team: TeamAnswer?
    // subjectError says why the page's subject could not be read, nil when it was.
    @Published public private(set) var subjectError: String?
    // teamError says why the page's team could not be read, nil when it was.
    @Published public private(set) var teamError: String?
    // wantedSubject is the subject last asked for, and landedSubject the one the page answers for.
    @Published private var wantedSubject: String?
    // landedSubject is the subject the last landed read was for, whether it was read or failed.
    @Published private var landedSubject: String?
    // wantedTeam is the id of the team last asked for, and landedTeam the one the page answers for.
    @Published private var wantedTeam: String?
    // landedTeam is the id of the team the last landed read was for, whether it was read or failed.
    @Published private var landedTeam: String?
    // markError says why the last mark or undo failed, nil when it did not. It clears when the
    // page changes.
    @Published public private(set) var markError: String?
    // core is the open index, nil when none is open.
    private var core: Core?
    // subjectReads counts subject reads and marks, so only the newest one lands.
    private var subjectReads = 0
    // teamReads counts team reads, so only the newest one lands.
    private var teamReads = 0
    // readingSubject reads the subject with a name. Tests replace it to hold a read on its way.
    var readingSubject: (Core, String) async throws -> SubjectAnswer = { try await $0.subject($1) }
    // readingTeam reads the team with an id. Tests replace it to hold a read on its way.
    var readingTeam: (Core, String) async throws -> TeamAnswer = { try await $0.team($1) }

    // init reads through core.
    public init(core: Core?) {
        self.core = core
    }

    // subjectLate says the page still shows an older subject than the one last asked for.
    public var subjectLate: Bool { wantedSubject != landedSubject }

    // teamLate says the page still shows an older team than the one last asked for.
    public var teamLate: Bool { wantedTeam != landedTeam }

    // use switches to core and forgets everything read through the old one.
    public func use(_ core: Core?) {
        self.core = core
        subjects = []
        channels = []
        teams = []
        read = false
        listError = nil
        subject = nil
        team = nil
        subjectError = nil
        teamError = nil
        markError = nil
        (wantedSubject, landedSubject, wantedTeam, landedTeam) = (nil, nil, nil, nil)
        subjectReads += 1
        teamReads += 1
    }

    // headings maps each subject's name to its heading, for the rows that show one beside a
    // subject named elsewhere.
    public var headings: [String: Heading] {
        Dictionary(subjects.map { ($0.name, $0.heading) }, uniquingKeysWith: { first, _ in first })
    }

    // loadLists reads the three lists. Teams come as the core sorts them, and are laid out with
    // teams of record before code owner groups.
    public func loadLists() async {
        guard let core else {
            listError = "The index is not open."
            read = true
            return
        }
        do {
            async let s = core.subjects()
            async let c = core.channels()
            async let t = core.teams()
            let (subjectList, channelList, teamList) = try await (s, c, t)
            subjects = subjectList.subjects
            channels = channelList.channels
            teams = Self.ordered(teamList.teams)
            listError = nil
        } catch {
            listError = SearchModel.failure(SearchModel.describe(error))
            if listError == nil {
                (subjects, channels, teams) = ([], [], [])
            }
        }
        read = true
    }

    // ordered puts teams of record first and code owner groups after, each kept in the order
    // given.
    public static func ordered(_ teams: [ListedTeam]) -> [ListedTeam] {
        teams.filter { !$0.group } + teams.filter(\.group)
    }

    // showSubject reads the subject called name into the page, which is late until it lands.
    public func showSubject(_ name: String) async {
        guard let core else { return }
        subjectReads += 1
        let mine = subjectReads
        wantedSubject = name
        markError = nil
        do {
            let answer = try await readingSubject(core, name)
            guard mine == subjectReads else { return }
            subject = answer
            subjectError = nil
        } catch {
            guard mine == subjectReads else { return }
            subject = nil
            subjectError = SearchModel.describe(error)
        }
        landedSubject = name
    }

    // toggleMark marks the subject the page shows out of date, or takes the mark off when it is
    // marked, and lands the answer the core returns. A failure says why in markError. It does
    // nothing while another subject is on its way.
    public func toggleMark(now: Date = Date()) async {
        guard let core, let shown = subject, !subjectLate else { return }
        subjectReads += 1
        let mine = subjectReads
        do {
            let answer = shown.marked == nil
                ? try await core.markSubject(shown.subject, now: now)
                : try await core.unmarkSubject(shown.subject)
            guard mine == subjectReads else { return }
            subject = answer
            markError = nil
        } catch {
            guard mine == subjectReads else { return }
            markError = SearchModel.describe(error)
        }
    }

    // markLine is the out-of-date line for a subject marked at marked, an RFC 3339 time, with the
    // local day it was marked, such as "You marked this subject out of date on this Mac. Dec 1,
    // 2026." It is nil for a time that does not read.
    public static func markLine(_ marked: String, in zone: TimeZone = .current) -> String? {
        let parse = ISO8601DateFormatter()
        guard let date = parse.date(from: marked) else { return nil }
        var style = Date.FormatStyle().month(.abbreviated).day().year()
        style.timeZone = zone
        style.locale = Locale(identifier: "en_US_POSIX")
        return "You marked this subject out of date on this Mac. \(date.formatted(style))."
    }

    // showTeam reads the team with id into the page, which is late until it lands.
    public func showTeam(_ id: String) async {
        guard let core else { return }
        teamReads += 1
        let mine = teamReads
        wantedTeam = id
        do {
            let answer = try await readingTeam(core, id)
            guard mine == teamReads else { return }
            team = answer
            teamError = nil
        } catch {
            guard mine == teamReads else { return }
            team = nil
            teamError = SearchModel.describe(error)
        }
        landedTeam = id
    }
}

// AreaModel holds the area the Areas page counts: the subjects and folders named, the names the
// index offers, and the coverage of the named area. Only a name the index offers can be added.
@MainActor
public final class AreaModel: ObservableObject {
    // choices is every subject and folder the index offers, by name.
    @Published public private(set) var choices: [AreaChoice] = []
    // names is the area's subjects and folders, in the order added.
    @Published public private(set) var names: [String] = []
    // answer is the coverage of names, nil before anything is named.
    @Published public private(set) var answer: CoverageAnswer?
    // error says why the choices or the coverage could not be read, nil when they were.
    @Published public private(set) var error: String?
    // core is the open index.
    private var core: Core?
    // reads counts coverage reads, so only the newest one lands.
    private var reads = 0

    // init reads through core.
    public init(core: Core?) {
        self.core = core
    }

    // use switches to core and empties the area.
    public func use(_ core: Core?) {
        self.core = core
        choices = []
        names = []
        answer = nil
        error = nil
    }

    // reread reads what can be named and counts the area again, such as after an index run.
    public func reread() async {
        await loadChoices()
        await count()
    }

    // loadChoices reads what can be named.
    public func loadChoices() async {
        guard let core else { return }
        do {
            choices = try await core.areaChoices().choices
            error = nil
        } catch {
            self.error = SearchModel.describe(error)
        }
    }

    // suggestions returns up to limit choices not yet named whose name holds every word of text,
    // ignoring case and accents, names that start with text first.
    public func suggestions(_ text: String, limit: Int = 8) -> [AreaChoice] {
        let words = text.split(separator: " ").map(String.init)
        guard !words.isEmpty else { return [] }
        let open = choices.filter { choice in
            !names.contains(choice.name) && words.allSatisfy {
                choice.name.range(of: $0, options: [.caseInsensitive, .diacriticInsensitive]) != nil
            }
        }
        let leading = open.filter {
            $0.name.range(of: text, options: [.anchored, .caseInsensitive, .diacriticInsensitive]) != nil
        }
        let rest = open.filter { !leading.contains($0) }
        return Array((leading + rest).prefix(limit))
    }

    // add names choice and counts the area again. A name the index does not offer is refused.
    @discardableResult
    public func add(_ name: String) async -> Bool {
        guard choices.contains(where: { $0.name == name }), !names.contains(name) else { return false }
        names.append(name)
        await count()
        return true
    }

    // remove takes name out of the area and counts it again.
    public func remove(_ name: String) async {
        names.removeAll { $0 == name }
        await count()
    }

    // kind says whether name is a subject or a folder, nil when the index does not offer it.
    public func kind(_ name: String) -> AreaKind? {
        choices.first { $0.name == name }?.kind
    }

    // count reads the coverage of the area as named now. An empty area has no answer.
    public func count() async {
        reads += 1
        let mine = reads
        guard let core, !names.isEmpty else {
            answer = nil
            return
        }
        do {
            let found = try await core.coverage(names)
            guard mine == reads else { return }
            answer = found
            error = nil
        } catch {
            guard mine == reads else { return }
            answer = nil
            self.error = SearchModel.describe(error)
        }
    }

    // filed returns the area's subjects under heading, by name.
    public func filed(_ heading: Heading) -> [AreaSubject] {
        (answer?.subjects ?? []).filter { $0.heading == heading }
            .sorted { $0.subject.localizedCaseInsensitiveCompare($1.subject) == .orderedAscending }
    }

    // title is the page title: "Areas" before anything is named, then how many subjects the area
    // holds.
    public var title: String {
        guard let answer else { return "Areas" }
        let n = answer.subjects.count
        return n == 1 ? "Area of 1 subject" : "Area of \(n) subjects"
    }

    // note says which names matched nothing, or that the index has no folder record, nil when
    // neither is so.
    public var note: String? {
        guard let answer else { return nil }
        if let unmatched = answer.unmatched, !unmatched.isEmpty {
            return "Nothing on record matches \(Count.list(unmatched))."
        }
        if answer.noFolderRecord == true {
            return "This index has no folder record. A refresh of the git source takes in subfolders."
        }
        return nil
    }

    // closedLine says how many closed accounts are also on record for subject, nil when none.
    public static func closedLine(_ subject: AreaSubject) -> String? {
        guard let n = subject.closed, n > 0 else { return nil }
        return "Also \(n) on record with a closed account"
    }
}
