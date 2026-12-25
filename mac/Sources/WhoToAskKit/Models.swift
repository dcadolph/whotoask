import Foundation

// Count writes counts in plain words.
public enum Count {
    // words writes n with the singular or plural noun, such as "1 person" or "6 people".
    public static func words(_ n: Int, _ one: String, _ many: String) -> String {
        "\(n) \(n == 1 ? one : many)"
    }

    // list joins parts the way a sentence lists them: "a", "a and b", or "a, b, and c".
    public static func list(_ parts: [String]) -> String {
        switch parts.count {
        case 0: ""
        case 1: parts[0]
        case 2: "\(parts[0]) and \(parts[1])"
        default: "\(parts.dropLast().joined(separator: ", ")), and \(parts[parts.count - 1])"
        }
    }
}

// SourceLabel names sources the way a person knows them.
public enum SourceLabel {
    // of is the name a person knows source by, or source itself for one it does not know.
    public static func of(_ source: String) -> String {
        switch source {
        case "git": "Git"
        case "org-csv": "Org chart CSV"
        case "codeowners": "CODEOWNERS"
        case "slack": "Slack"
        case "teams": "Microsoft Teams"
        case "github": "GitHub"
        case "jira": "Jira"
        case "confluence": "Confluence"
        case "pagerduty": "PagerDuty"
        default: source
        }
    }

    // failed puts source's name ahead of why it failed, unless the sentence already opens with it.
    static func failed(_ source: String, _ why: String) -> String {
        let name = of(source)
        return SearchModel.ended(why.hasPrefix("\(name) ") ? why : "\(name): \(why)")
    }
}

// FailedSourceLine is the words of the line a page shows under its title when sources failed
// their last run: a lead in the failure color, such as "Slack failed", then the rest in text
// color, such as "its last run. People and channels from Slack may be out of date."
public struct FailedSourceLine: Equatable, Sendable {
    // lead names the sources and says they failed.
    public let lead: String
    // rest says what may be out of date.
    public let rest: String

    // init writes the line for sources, nil when none failed.
    public init?(_ sources: [String]) {
        guard !sources.isEmpty else { return nil }
        lead = "\(Count.list(sources.map(SourceLabel.of))) failed"
        if sources.count == 1 {
            rest = "its last run. \(Self.what(sources[0])) may be out of date."
        } else {
            rest = "their last run. What came from them may be out of date."
        }
    }

    // what says what a page holds from source.
    static func what(_ source: String) -> String {
        let label = SourceLabel.of(source)
        return switch source {
        case "slack": "People and channels from Slack"
        case "teams": "People and channels from Microsoft Teams"
        case "org-csv": "People and teams from the org chart CSV"
        case "codeowners": "Declared owners from CODEOWNERS"
        case "git", "github", "jira", "confluence", "pagerduty": "Subjects and people from \(label)"
        default: "What came from \(label)"
        }
    }
}

// Found is what one run of a source read.
public struct Found: Codable, Equatable, Sendable {
    // repos is how many repositories the run read, zero for a source other than git.
    public let repos: Int
    // people is how many people in the index hold a record from the source after the run,
    // counted after identities are joined.
    public let people: Int
    // channels is how many channels the source holds after the run.
    public let channels: Int
    // read is how many channels or repositories the run read to the end, nil from a core that
    // did not report it.
    public var read: Int? = nil
    // skipped is how many channels or repositories the run could not read, nil when none.
    public var skipped: Int? = nil
    // inNoChannel is true when a Slack run read nothing because the app was in no channel, nil
    // otherwise.
    public var inNoChannel: Bool? = nil

    // CodingKeys maps the core's snake case names.
    enum CodingKeys: String, CodingKey {
        case repos, people, channels, read, skipped
        case inNoChannel = "in_no_channel"
    }

    // uninvited says what to do about a Slack app that is in no channel.
    public static let uninvited = "Your Slack app isn't in any channel yet, so there was nothing to read. "
        + "In a channel, type /invite and pick your app. Then press Index Now."

    // who says whom source's run found: "found 5 people in 1 channel", "found 1 person", or
    // "found no one". GitHub names the repositories it read, "found 30 people in 12
    // repositories", and after a run that could not read every Slack channel or GitHub repository
    // it names how many of them it read: "found 212 people in 38 of 40 channels".
    func who(_ source: String) -> String {
        let found = people == 0 ? "found no one" : "found \(Count.words(people, "person", "people"))"
        if let units = units(source) {
            return "\(found) in \(units)"
        }
        return channels > 0 ? "\(found) in \(Count.words(channels, "channel", "channels"))" : found
    }

    // units says how many channels or repositories of source the run read, "38 of 40 channels"
    // after a skip, or "12 repositories" for a GitHub run that read every one. It is nil when the
    // core did not report the count, when the run tried nothing, for a Slack or Microsoft Teams run
    // that read every channel, which keeps the channels its source holds, and for every other
    // source.
    func units(_ source: String) -> String? {
        guard let read else { return nil }
        let skipped = skipped ?? 0
        let total = read + skipped
        guard total > 0 else { return nil }
        switch source {
        case "slack", "teams":
            return skipped > 0 ? "\(read) of \(Count.words(total, "channel", "channels"))" : nil
        case "github":
            let repos = Count.words(total, "repository", "repositories")
            return skipped > 0 ? "\(read) of \(repos)" : repos
        default:
            return nil
        }
    }

    // merged is the Found a card shows for a source read under several scopes, from each scope's
    // latest run with the newest first. People and channels come from the newest run, which
    // counts the whole source. Read and skipped add up across the scopes, so a skip in one scope
    // is not hidden by a clean run of another, and read is unknown when any scope did not report
    // it. Nil when there are no runs.
    static func merged(_ newestFirst: [Found]) -> Found? {
        guard var card = newestFirst.first else { return nil }
        let reads = newestFirst.compactMap(\.read)
        card.read = reads.count == newestFirst.count ? reads.reduce(0, +) : nil
        card.skipped = newestFirst.reduce(0) { $0 + ($1.skipped ?? 0) }
        return card
    }

    // sentence says what source's runs found as a sentence: "Read 58 repositories and found 1
    // person." for git, "Found 5 people in 1 channel." for the rest. For a Slack app in no channel it
    // says what to do instead.
    func sentence(_ source: String) -> String {
        if inNoChannel == true { return Self.uninvited }
        let who = who(source)
        if source == "git" {
            return "Read \(Count.words(repos, "repository", "repositories")) and \(who)."
        }
        return who.prefix(1).uppercased() + who.dropFirst() + "."
    }
}

// Member is a person named inside another answer, such as a channel member or a manager.
public struct Member: Codable, Hashable, Sendable {
    // name is the person's display name.
    public let name: String
    // email is the person's address, when known.
    public let email: String?
    // id is the person's canonical id, given for a manager so their page can open, absent for a
    // channel member.
    public var id: String? = nil
}

// AskPerson is one person an Ask answer suggests talking to.
public struct AskPerson: Codable, Hashable, Sendable, Identifiable {
    // id is the person's canonical id, which Person takes.
    public let id: String
    // name is the person's display name.
    public let name: String
    // email is the person's address, when known.
    public let email: String?
    // title is the person's job title, when known.
    public let title: String?
    // team is the person's team, when known.
    public let team: String?
    // topics are the person's strongest topics.
    public let topics: [String]?
    // reasons say why the person matched.
    public let reasons: [String]?
    // score is the ranking score.
    public let score: Double
    // strength is the match strength, zero to one, never above the row before it.
    public let strength: Double
    // deactivated is true when every account the index knows for the person is deactivated,
    // absent otherwise.
    public var deactivated: Bool? = nil
    // reachable is true when the person has a link the app opens to message them, absent
    // otherwise.
    public var reachable: Bool? = nil

    // isDeactivated reports whether the person can no longer be reached.
    public var isDeactivated: Bool { deactivated ?? false }

    // isReachable reports whether Enter on the person opens a conversation rather than their page.
    public var isReachable: Bool { reachable ?? false }

    // role is the person's role line, empty when there is nothing to show.
    public var role: String { Role.line(title: title, team: team, deactivated: isDeactivated) }
    // groupedRole is the role line with no mark, for a row already under the "Account closed"
    // label, which says it once for the whole group.
    public var groupedRole: String { Role.line(title: title, team: team, deactivated: false) }
}

// Role builds the line under a person's name.
public enum Role {
    // mark is the words that lead the line for a person who can no longer be reached.
    public static let mark = "Account closed"

    // line joins title and team, led by mark for a person who can no longer be reached so a
    // narrow window cuts the role and never the mark. It is empty when none of those apply.
    public static func line(title: String?, team: String?, deactivated: Bool) -> String {
        [deactivated ? mark : nil, title, team].compactMap { $0 }.filter { !$0.isEmpty }
            .joined(separator: ", ")
    }

    // split returns the mark apart from the rest of line, so the window can color the mark. The
    // mark is nil and rest is all of line when the person is active.
    public static func split(_ line: String, deactivated: Bool) -> (mark: String?, rest: String) {
        guard deactivated, line.hasPrefix(mark) else { return (nil, line) }
        return (mark, String(line.dropFirst(mark.count)))
    }
}

// AskChannel is one channel an Ask answer suggests asking in.
public struct AskChannel: Codable, Hashable, Sendable {
    // name is the channel name.
    public let name: String
    // url opens the channel.
    public let url: String?
    // topic is the channel's stated topic.
    public let topic: String?
    // members are the channel's most active members.
    public let members: [Member]?
    // reasons say why the channel matched.
    public let reasons: [String]?
    // score is the ranking score.
    public let score: Double
    // strength is the match strength, zero to one, never above the row before it.
    public let strength: Double
}

// AskTeam is one team of record an Ask answer names: a CODEOWNERS handle that owns what was
// asked. It is somewhere to look, not somebody to message, so it has no profile and no link.
public struct AskTeam: Codable, Hashable, Sendable, Identifiable {
    // id is the team's identifier, such as codeowners:simcorp/legal-squad.
    public let id: String
    // name is the handle as CODEOWNERS writes it.
    public let name: String
    // team is the org chart team the handle names, when exactly one matches.
    public let team: String?
    // topics are the areas the team owns.
    public let topics: [String]?
    // reasons say why the team matched.
    public let reasons: [String]?
    // score is the ranking score among the teams.
    public let score: Double
    // strength is how strongly the team matches, zero to one.
    public let strength: Double?
}

// AskAnswer is who to talk to and where to ask about a question.
public struct AskAnswer: Codable, Sendable {
    // query is the question as asked.
    public let query: String
    // people are the people to talk to, best first. They never include a team or a
    // deactivated person.
    public let people: [AskPerson]?
    // departed are the deactivated people who match, ranked among themselves and shown below
    // the people.
    public let departed: [AskPerson]?
    // channels are the channels to ask in, best first.
    public let channels: [AskChannel]?
    // teams are the owners of record, ranked apart from the people.
    public let teams: [AskTeam]?
}

// SearchResult is one person a name or keyword search matched.
public struct SearchResult: Codable, Hashable, Sendable, Identifiable {
    // id is the person's canonical id.
    public let id: String
    // name is the person's display name.
    public let name: String
    // kind says what matched, such as a name or a topic.
    public let kind: String
    // email is the person's address, when known.
    public let email: String?
    // title is the person's job title, when known.
    public let title: String?
    // team is the person's team, when known.
    public let team: String?
    // topics are the person's strongest topics.
    public let topics: [String]?
    // matched are the terms that matched.
    public let matched: [String]?
    // score is the ranking score.
    public let score: Double
    // deactivated is true when the person's account is deactivated, absent otherwise.
    public var deactivated: Bool? = nil

    // isDeactivated reports whether the person can no longer be reached.
    public var isDeactivated: Bool { deactivated ?? false }

    // role is the person's role line, led by "Account closed" for a departed person, empty
    // when there is nothing to show.
    public var role: String { Role.line(title: title, team: team, deactivated: isDeactivated) }
}

// SearchAnswer is the people a search matched.
public struct SearchAnswer: Codable, Sendable {
    // query is the search as typed.
    public let query: String
    // results are the matches, best first.
    public let results: [SearchResult]?
}

// PersonDetail is everything the index knows about one person.
public struct PersonDetail: Codable, Sendable, Identifiable {
    // id is the person's canonical id.
    public let id: String
    // name is the person's display name.
    public let name: String
    // email is the person's address, when known.
    public let email: String?
    // title is the person's job title, when known.
    public let title: String?
    // team is the person's team, when known.
    public let team: String?
    // manager is the person's manager, when known.
    public let manager: Member?
    // topics are the person's topics, strongest first.
    public let topics: [String]?
    // channels are the channels the person is active in.
    public let channels: [String]?
    // identities are the other ids merged into this person.
    public let identities: [String]?
    // links open a conversation with the person in a source's own app, such as a slack://user
    // link or a Teams chat link, https://teams.microsoft.com/l/chat/0/0?tenantId=T&users=U.
    public let links: [String]?
    // deactivated is true when every account the index knows for the person is deactivated,
    // absent otherwise.
    public var deactivated: Bool? = nil
    // teamId is the id of the person's team, which opens the team's page, absent when not known.
    public var teamId: String? = nil
    // reports are the people whose manager the person is, by name, with no team among them.
    public var reports: [CoverPerson]? = nil

    // isDeactivated reports whether the person can no longer be reached.
    public var isDeactivated: Bool { deactivated ?? false }

    // role is the person's role line, empty when there is nothing to show.
    public var role: String { Role.line(title: title, team: team, deactivated: isDeactivated) }
}

// CoverPerson is one person also on record for a subject.
public struct CoverPerson: Codable, Hashable, Sendable, Identifiable {
    // id is the person's canonical id.
    public let id: String
    // name is the person's display name.
    public let name: String
    // deactivated is true when every account the index knows for the person is deactivated,
    // absent otherwise.
    public var deactivated: Bool? = nil

    // isDeactivated reports whether the person can no longer be reached.
    public var isDeactivated: Bool { deactivated ?? false }
}

// SubjectCover is one subject a person is on record for, with everyone else on record for it.
public struct SubjectCover: Codable, Hashable, Sendable {
    // subject is the subject's name.
    public let subject: String
    // alsoOnRecord are the other people on record for the subject, by name.
    public let alsoOnRecord: [CoverPerson]?
}

// DepartureAnswer is what the record shows resting on one person, the answer `whotoask risk
// PERSON --json` prints, with who else is on record for each subject the person leads, and the
// subjects the person is on record for without leading them.
public struct DepartureAnswer: Codable, Sendable {
    // person is the person's canonical id.
    public let person: String
    // name is the person's display name.
    public let name: String
    // sole are the subjects nobody else still active is on record for, heaviest first.
    public let sole: [String]?
    // top are the subjects the person leads where somebody else active is also on record,
    // heaviest first.
    public let top: [String]?
    // alsoOnRecord holds, for each subject under top, everyone else on record for it.
    public let alsoOnRecord: [SubjectCover]?
    // also are the subjects the person is on record for and neither holds alone nor leads, each
    // with everyone else on record for it, by name.
    public var also: [SubjectCover]? = nil
}

// PersonRisk is the person form of the risk view as the window shows it. Subjects and names are
// alphabetical and nothing stands beside a name, since the view describes the record and never
// ranks the people in it.
public struct PersonRisk: Equatable, Sendable {
    // Led is one subject the person leads or is on record for, with everyone else on record for it.
    public struct Led: Equatable, Sendable, Identifiable {
        // subject is the subject's name.
        public let subject: String
        // others are the other people on record for the subject, by name.
        public let others: [CoverPerson]

        // id is the subject, which is unique within one answer.
        public var id: String { subject }

        // names writes everyone else on record for the subject, with commas, each closed account
        // marked in words so VoiceOver reads the mark too.
        public var names: String {
            others.map { $0.isDeactivated ? "\($0.name) (account closed)" : $0.name }.joined(separator: ", ")
        }
    }

    // sole are the subjects the person is the only active person on record for, alphabetical.
    public let sole: [String]
    // led are the subjects the person leads with others also on record, alphabetical.
    public let led: [Led]
    // also are the subjects the person is on record for without leading them, alphabetical.
    public let also: [Led]

    // soleHeading heads the subjects resting on the person alone.
    public static let soleHeading = "Only active person on record"
    // ledHeading heads the subjects the person leads that others are also on record for.
    public static let ledHeading = "Lead on record, others also on record"
    // alsoHeading heads the subjects the person is on record for and does not lead.
    public static let alsoHeading = "On record, not the lead"
    // notice is the use notice every surface that reports on people carries.
    public static let notice = "WhoToAsk describes the record, not the person. Do not use it to judge "
        + "anyone: not in performance reviews, pay, discipline, or layoffs."

    // init sorts answer's subjects and names alphabetically for the window.
    public init(_ answer: DepartureAnswer) {
        let covers = Dictionary((answer.alsoOnRecord ?? []).map { ($0.subject, $0.alsoOnRecord ?? []) },
                                uniquingKeysWith: { first, _ in first })
        sole = Self.alphabetical(answer.sole ?? [], by: { $0 })
        led = Self.alphabetical(answer.top ?? [], by: { $0 }).map { subject in
            Led(subject: subject, others: Self.alphabetical(covers[subject] ?? [], by: \.name))
        }
        also = Self.alphabetical(answer.also ?? [], by: \.subject).map { cover in
            Led(subject: cover.subject, others: Self.alphabetical(cover.alsoOnRecord ?? [], by: \.name))
        }
    }

    // isEmpty reports whether the person is on record for no subject at all.
    public var isEmpty: Bool { sole.isEmpty && led.isEmpty && also.isEmpty }

    // subjects are every subject the person is on record for, from all three groups, by name.
    public var subjects: [String] {
        Self.alphabetical(Array(Set(sole + led.map(\.subject) + also.map(\.subject))), by: { $0 })
    }

    // alphabetical sorts items by key, ignoring case, then by key exactly so the order is stable.
    static func alphabetical<T>(_ items: [T], by key: (T) -> String) -> [T] {
        items.sorted { a, b in
            let (x, y) = (key(a), key(b))
            let folded = x.localizedCaseInsensitiveCompare(y)
            return folded == .orderedSame ? x < y : folded == .orderedAscending
        }
    }
}

// MyRecord says which person in the index is the user and how that is known: the record a
// GitHub, Jira, or Confluence sign-in names, or the one picked by hand when none does. It is a
// view of the user's own Mac and says nothing about anyone else's.
public struct MyRecord: Codable, Equatable, Sendable {
    // person is the canonical id of the user's own record, empty when none is tied.
    public let person: String
    // name is the display name of the user's own record, empty when none is tied.
    public let name: String
    // via names the sources whose sign-ins tied the record, or holds "picked" for a hand pick.
    public let via: [String]?
    // at is when the newest answer behind the tie was saved, RFC 3339, empty when none is tied.
    public let at: String
    // conflict names the sources whose sign-ins name different people, so none is tied.
    public let conflict: [String]?
    // canPick reports whether the user may pick their record by hand, once.
    public let canPick: Bool

    // picked is how via names a record picked by hand.
    public static let picked = "picked"

    // isTied reports whether a record is tied to the user.
    public var isTied: Bool { !person.isEmpty }

    // line says in one sentence how the tie was made, or why there is none.
    public var line: String {
        let via = via ?? []
        if isTied {
            if via.contains(Self.picked) {
                return "You picked this record by hand. Only Clear Index or Reset changes it."
            }
            let names = Count.list(via.map(SourceLabel.of))
            return via.count == 1 ? "Your \(names) sign-in names this record."
                : "Your \(names) sign-ins name this record."
        }
        if let conflict, !conflict.isEmpty {
            return "Your \(Count.list(conflict.map(SourceLabel.of))) sign-ins name different people, "
                + "so no record is tied. Fix the token that names someone else."
        }
        if canPick {
            return "No GitHub, Jira, or Confluence sign-in names a record in this index. "
                + "You can pick yours once."
        }
        return "No record in this index is tied to you."
    }
}

// ListedPerson is one person in the list of everyone the index holds.
public struct ListedPerson: Codable, Hashable, Sendable, Identifiable {
    // id is the person's canonical id, which Person takes.
    public let id: String
    // name is the person's display name.
    public let name: String
    // title is the person's job title, empty when not known.
    public let title: String
    // team is the name of the person's team, empty when not known.
    public let team: String
    // links open a conversation with the person in a source's own app, such as a slack://user
    // link or a Teams chat link.
    public let links: [String]
    // deactivated is true when every account the index knows for the person is deactivated,
    // absent otherwise.
    public var deactivated: Bool? = nil
    // onRecord is true when the person is on record for a subject, absent otherwise. It never
    // shows and never orders the list. It only picks the row People first opens on.
    public var onRecord: Bool? = nil

    // isDeactivated reports whether the person can no longer be reached.
    public var isDeactivated: Bool { deactivated ?? false }

    // isOnRecord reports whether the person is on record for a subject.
    public var isOnRecord: Bool { onRecord ?? false }

    // role is the person's role line, empty when there is nothing to show.
    public var role: String { Role.line(title: title, team: team, deactivated: isDeactivated) }

    // matches reports whether text is in the name, title, or team, ignoring case. Empty text
    // matches everyone.
    public func matches(_ text: String) -> Bool {
        let text = text.trimmingCharacters(in: .whitespaces)
        guard !text.isEmpty else { return true }
        return [name, title, team].contains { $0.localizedCaseInsensitiveContains(text) }
    }
}

// PeopleStart picks the row a window's People section first opens on.
public enum PeopleStart {
    // row returns the index of the first person in people who is on record for a subject, or 0
    // when nobody is, so the first page People shows has something on it.
    public static func row(_ people: [ListedPerson]) -> Int {
        people.firstIndex(where: \.isOnRecord) ?? 0
    }
}

// KeptRow finds the row a list shows after the list is read again.
public enum KeptRow {
    // row returns where the id on row of old sits in new. An id that is gone leaves the row at the
    // same place, or on the last row when the list is now shorter, and an empty list is row 0.
    public static func row(_ row: Int, old: [String], new: [String]) -> Int {
        if old.indices.contains(row), let kept = new.firstIndex(of: old[row]) { return kept }
        return max(0, min(row, new.count - 1))
    }
}

// PeopleList is everyone the index holds, sorted by name.
public struct PeopleList: Codable, Sendable {
    // people are the people, sorted by name.
    public let people: [ListedPerson]
}

// EpisodePerson is someone who took part in a conversation.
public struct EpisodePerson: Codable, Hashable, Sendable {
    // id is the person's canonical id, when known.
    public let id: String?
    // name is the person's display name, when known.
    public let name: String?
    // email is the person's address, when known.
    public let email: String?
    // title is the person's job title, when known.
    public let title: String?
}

// Episode is one conversation a person took part in.
public struct Episode: Codable, Hashable, Sendable {
    // id identifies the conversation, when the source gives one.
    public let id: String?
    // kind says what sort of conversation it was, such as a thread.
    public let kind: String
    // source is the tool it came from.
    public let source: String
    // place is where it happened, such as a channel.
    public let place: String?
    // when is when it happened, RFC 3339.
    public let when: String
    // people are who took part.
    public let people: [EpisodePerson]
    // messages is how many messages it holds, when counted.
    public let messages: Int?
    // permalink opens the conversation.
    public let permalink: String?
    // linkMayHaveExpired reports a permalink the source may no longer serve.
    public let linkMayHaveExpired: Bool?
    // matched are the query terms it matched.
    public let matched: [String]?
    // strength is the match relative to the best one, zero to one.
    public let strength: Double

    // CodingKeys maps the core's snake case names.
    enum CodingKeys: String, CodingKey {
        case id, kind, source, place, when, people, messages, permalink, matched, strength
        case linkMayHaveExpired = "link_may_have_expired"
    }
}

// RecallScope says what the conversation store held when a recall ran.
public struct RecallScope: Codable, Sendable {
    // episodes is how many conversations the store holds.
    public let episodes: Int
    // oldest is the oldest conversation's time, RFC 3339.
    public let oldest: String?
    // sources are the tools the conversations came from.
    public let sources: [String]
    // note explains what the answer covers.
    public let note: String
}

// RecallAnswer is the conversations a person took part in about a query.
public struct RecallAnswer: Codable, Sendable {
    // person is the person recalled.
    public let person: String
    // query is the query as asked.
    public let query: String
    // episodes are the matching conversations, best first.
    public let episodes: [Episode]?
    // scope says what the store held.
    public let scope: RecallScope
}

// IndexStatus is what the index holds and how old it is.
public struct IndexStatus: Codable, Sendable {
    // people is how many people the index holds.
    public let people: Int
    // teams is how many teams the index holds.
    public let teams: Int
    // subjects is how many subjects the index holds.
    public let subjects: Int
    // channels is how many channels the index holds.
    public let channels: Int
    // words is how many distinct words the index holds.
    public let words: Int
    // conversations is how many conversations the store holds.
    public let conversations: Int
    // sources counts records per source.
    public let sources: [String: Int]
    // embeddings reports whether the index carries embeddings.
    public let embeddings: Bool
    // sealed reports whether the index is encrypted at rest.
    public let sealed: Bool
    // builtAt is when the index was written, RFC 3339, absent before the first index.
    public let builtAt: String?
    // readAt is when a source last indexed successfully, RFC 3339, absent when no recorded run
    // says. The index is also written by work that reads nothing, such as removing a person.
    public var readAt: String? = nil
    // ageSeconds is how long before the supplied clock readAt was, or builtAt without it.
    public let ageSeconds: Int64
    // scopes are the recorded index runs in source then scope order.
    public let scopes: [IndexScope]
    // sample reports whether the index holds the sample company.
    public let sample: Bool
    // loadedAt is when the sample company was loaded, RFC 3339, absent when it was not.
    public let loadedAt: String?
    // deactivated is how many of the people have every known account deactivated, absent
    // when none do.
    public let deactivated: Int?
    // hosts are the hosts each source contacted in the runs the host log keeps, by host then
    // source.
    public let hosts: [ContactedHost]
    // excluded is how many people the exclusion list keeps out.
    public let excluded: Int
    // policy is the egress policy the core runs under.
    public let policy: PolicyInForce

    // CodingKeys maps the core's snake case names.
    enum CodingKeys: String, CodingKey {
        case people, teams, subjects, channels, words, conversations, sources, embeddings, sealed, scopes, sample
        case hosts, excluded, policy
        case deactivated
        case loadedAt = "loaded_at"
        case builtAt = "built_at"
        case readAt = "read_at"
        case ageSeconds = "age_seconds"
    }
}

// ContactedHost is one host a source contacted, from the runs the host log keeps.
public struct ContactedHost: Codable, Hashable, Sendable {
    // host is the host name, with no path, query, or port.
    public let host: String
    // source is the source that contacted it.
    public let source: String
    // lastAt is when the newest kept run that contacted it started, RFC 3339.
    public let lastAt: String
    // failed reports whether no request to the host in that run got an answer.
    public let failed: Bool

    // CodingKeys maps the core's snake case names.
    enum CodingKeys: String, CodingKey {
        case host, source, failed
        case lastAt = "last_at"
    }
}

// PolicyInForce is the egress policy the core runs under.
public struct PolicyInForce: Codable, Sendable {
    // mode is strict, redacted, or open.
    public let mode: String
    // locked reports a policy an organization pinned.
    public let locked: Bool
}

// IndexScope is one recorded index run: when it last worked and how its last try went.
public struct IndexScope: Codable, Sendable {
    // source is the source the run reads.
    public let source: String
    // scope is what the run reads, such as repo:/path.
    public let scope: String
    // ranAt is when it last worked, RFC 3339, absent when not known.
    public let ranAt: String?
    // ageSeconds is how long before the supplied clock ranAt was, zero when ranAt is absent.
    public let ageSeconds: Int64
    // attemptedAt is when it was last tried, RFC 3339, absent when not known.
    public let attemptedAt: String?
    // error says why the last try failed, absent when it worked.
    public let error: String?
    // found is what the last successful run read, absent for a run recorded before runs kept it.
    public let found: Found?
    // conversations reports whether the run records who took part in each conversation.
    public var conversations = false
    // kind is what sort of failure error is, unreachable, outage, or rate_limit, absent when it has
    // none.
    public var kind: String?
    // host is the host that could not be reached, absent for any other failure.
    public var host: String?
    // misses counts the tries since the source last worked that could not reach it or met trouble
    // of its own, back to back, absent when none. A try a person asked for counts only when it is the first.
    public var misses: Int?
    // waiting reports a failed last try that is likely to pass on its own, such as a Mac away from
    // its network. The core decides it. It carries no failure mark and the app tries again.
    public var waiting = false

    // CodingKeys maps the core's snake case names.
    enum CodingKeys: String, CodingKey {
        case source, scope, error, found, conversations, kind, host, misses, waiting
        case ranAt = "ran_at"
        case ageSeconds = "age_seconds"
        case attemptedAt = "attempted_at"
    }


    // waitingText says what kept the app from reading the source and when, ago being how long
    // since, and that it will try again.
    func waitingText(_ ago: String?) -> String {
        let name = SourceLabel.of(source)
        let what = switch kind {
        case "outage": "\(name) had a problem on its end"
        case "rate_limit": "\(name) asked WhoToAsk to slow down"
        default: "Couldn't reach \(host ?? name)"
        }
        return "\(what)\(ago.map { " \($0)" } ?? ""). WhoToAsk will try again."
    }
}

// IndexChanges is who and what joined or left the index.
public struct IndexChanges: Codable, Sendable {
    // peopleJoined are people present now but not before.
    public let peopleJoined: [String]?
    // peopleLeft are people present before but not now.
    public let peopleLeft: [String]?
    // teamsAdded are teams present now but not before.
    public let teamsAdded: [String]?
    // teamsRemoved are teams present before but not now.
    public let teamsRemoved: [String]?
    // channelsAdded are channels present now but not before.
    public let channelsAdded: [String]?
    // channelsRemoved are channels present before but not now.
    public let channelsRemoved: [String]?

    // CodingKeys maps the core's snake case names.
    enum CodingKeys: String, CodingKey {
        case peopleJoined = "people_joined"
        case peopleLeft = "people_left"
        case teamsAdded = "teams_added"
        case teamsRemoved = "teams_removed"
        case channelsAdded = "channels_added"
        case channelsRemoved = "channels_removed"
    }

    // isEmpty reports whether nothing changed.
    public var isEmpty: Bool {
        [peopleJoined, peopleLeft, teamsAdded, teamsRemoved, channelsAdded, channelsRemoved]
            .allSatisfy { ($0 ?? []).isEmpty }
    }
}

// ChangesAnswer is what changed after a point in time, merged into one set.
public struct ChangesAnswer: Codable, Sendable {
    // asOf is when the newest counted change ran, RFC 3339, absent when none.
    public let asOf: String?
    // entries is how many logged runs the answer merges.
    public let entries: Int
    // changes is the net of those runs.
    public let changes: IndexChanges

    // CodingKeys maps the core's snake case names.
    enum CodingKeys: String, CodingKey {
        case asOf = "as_of"
        case entries, changes
    }
}

// IndexResult is the outcome of indexing one source.
public struct IndexResult: Codable, Sendable {
    // source is the source indexed.
    public let source: String
    // scope is what was read, such as repo:/path.
    public let scope: String
    // repos is how many repositories the run read, zero for a source other than git.
    public let repos: Int
    // people is how many people the index holds after the run.
    public let people: Int
    // log is the run's progress text.
    public let log: String
    // found is what the run found, counted the way the Index tab's source rows count it, nil from
    // a core that did not report it.
    public var found: Found? = nil

    // finishLine says in plain words what the run read and found, in the words the Index tab's
    // source rows use. Without found it says what the index now holds instead.
    public var finishLine: String {
        if let found {
            if found.inNoChannel == true { return "\(SourceLabel.of(source)): \(Found.uninvited)" }
            if source == "git" {
                return "Git: read \(Count.words(found.repos, "repository", "repositories")) and \(found.who(source))."
            }
            return "\(SourceLabel.of(source)): \(found.who(source))."
        }
        let held = "The index holds \(Count.words(people, "person", "people"))."
        if source == "git" {
            return "Git: read \(Count.words(repos, "repository", "repositories")). \(held)"
        }
        return "\(SourceLabel.of(source)): indexed. \(held)"
    }
}

// RefreshScope is the outcome of replaying one recorded scope.
public struct RefreshScope: Codable, Sendable {
    // source is the source replayed.
    public let source: String
    // scope is what was read.
    public let scope: String
    // ranAt is when it ran, RFC 3339.
    public let ranAt: String
    // ok reports whether it succeeded.
    public let ok: Bool
    // error says why it failed, when it did.
    public let error: String?
    // found is what it read, absent when it failed.
    public let found: Found?

    // CodingKeys maps the core's snake case names.
    enum CodingKeys: String, CodingKey {
        case source, scope, ok, error, found
        case ranAt = "ran_at"
    }

    // line says in plain words how the scope went, mirroring IndexResult.finishLine: what git read
    // again and who each source found, or why it failed.
    public var line: String {
        let name = SourceLabel.of(source)
        guard ok else { return SourceLabel.failed(source, SearchModel.reason(error ?? "failed")) }
        guard let found else { return "\(name): refreshed." }
        if found.inNoChannel == true { return "\(name): \(Found.uninvited)" }
        if source == "git" {
            let repos = Count.words(found.repos, "repository", "repositories")
            return "\(name): read \(repos) again and \(found.who(source))."
        }
        return "\(name): refreshed and \(found.who(source))."
    }
}

// RefreshResult is the outcome of a refresh across every recorded scope.
public struct RefreshResult: Codable, Sendable {
    // ok reports whether every scope succeeded.
    public let ok: Bool
    // canceled reports that the person stopped the run before every scope ran.
    public let canceled: Bool?
    // results are the scopes, one each.
    public let results: [RefreshScope]
    // held are the scopes left unread because their source is read at most once a day, absent when
    // there are none.
    public var held: [HeldScope]?
    // log is the run's progress text.
    public let log: String
}

// HeldScope is one recorded scope a refresh did not read yet.
public struct HeldScope: Codable, Equatable, Sendable {
    // source is the source that was not read.
    public let source: String
    // scope is what of the source was not read.
    public let scope: String
    // until is when a refresh reads it again, RFC 3339. Index Now reads it at any time.
    public let until: String
}

// SampleResult is what loading the sample company put in the index.
public struct SampleResult: Codable, Sendable {
    // people is how many people the sample holds.
    public let people: Int
    // channels is how many channels the sample holds.
    public let channels: Int
    // sources is how many sources the sample was built from.
    public let sources: Int
    // loadedAt is when the sample was loaded, RFC 3339.
    public let loadedAt: String

    // CodingKeys maps the core's snake case names.
    enum CodingKeys: String, CodingKey {
        case people, channels, sources
        case loadedAt = "loaded_at"
    }
}

// WipeResult lists what a wipe removed.
public struct WipeResult: Codable, Sendable {
    // removed are the files deleted.
    public let removed: [String]?
}

// ClearResult says what clearing the index removed and who is still kept out of later indexes.
public struct ClearResult: Codable, Sendable {
    // removed are the files deleted.
    public let removed: [String]
    // excluded is how many people the kept list keeps out.
    public let excluded: Int
    // listLost reports that the list could not be opened, so it was deleted too.
    public let listLost: Bool

    // CodingKeys maps the core's snake case names.
    enum CodingKeys: String, CodingKey {
        case removed, excluded
        case listLost = "list_lost"
    }
}

// Heading is how many people with an open account are on record for a subject. It counts people
// and never judges any one of them.
public enum Heading: String, Codable, Hashable, Sendable {
    // nobody is a subject nobody with an open account is on record for.
    case nobody = "none"
    // one is a subject one person with an open account is on record for.
    case one
    // two is a subject two people with open accounts are on record for.
    case two
    // more is a subject three or more people with open accounts are on record for.
    case more
}

// ListedSubject is one subject in the list of every subject the organization has.
public struct ListedSubject: Codable, Hashable, Sendable, Identifiable {
    // name is the subject, which Subject takes.
    public let name: String
    // heading is how many people with an open account are on record for it.
    public let heading: Heading

    // id is the name, which is unique in the list.
    public var id: String { name }
}

// SubjectList is every subject the organization has, sorted by name.
public struct SubjectList: Codable, Sendable {
    // subjects are the subjects, sorted by name.
    public let subjects: [ListedSubject]
}

// SubjectPerson is one person on record for a subject, with what the record shows for it.
public struct SubjectPerson: Codable, Hashable, Sendable, Identifiable {
    // id is the person's canonical id, which Person takes.
    public let id: String
    // name is the person's display name.
    public let name: String
    // deactivated is true when every account the index knows for the person is closed, absent
    // otherwise.
    public var deactivated: Bool? = nil
    // reasons say which name of the subject the person holds and how.
    public let reasons: [String]

    // isDeactivated reports whether the person can no longer be reached.
    public var isDeactivated: Bool { deactivated ?? false }
}

// SubjectChannel is one channel to ask in about a subject.
public struct SubjectChannel: Codable, Hashable, Sendable, Identifiable {
    // id is the channel's id, which Channel takes.
    public let id: String
    // name is the channel name without a leading symbol.
    public let name: String
    // topic is the channel's stated topic, empty when none.
    public let topic: String
    // url opens the channel in its source tool, empty when unknown.
    public let url: String
    // reasons say which name of the subject the channel's name or topic carries.
    public let reasons: [String]
}

// DeclaredOwner is one owner a source of record names for a subject, with no word on whether they
// do the work.
public struct DeclaredOwner: Codable, Hashable, Sendable, Identifiable {
    // id is the owner's canonical id.
    public let id: String
    // name is the owner's display name, or a CODEOWNERS handle for a group.
    public let name: String
    // group is true for a CODEOWNERS group, which is a team and not a person, absent otherwise.
    public var group: Bool? = nil

    // isGroup reports whether the owner is a CODEOWNERS group.
    public var isGroup: Bool { group ?? false }
}

// SubjectFact is one recorded fact that names a subject.
public struct SubjectFact: Codable, Hashable, Sendable {
    // subject is what the fact is about.
    public let subject: String
    // relation is how the two ends relate, such as owned_by.
    public let relation: String
    // object is the other end of the relation.
    public let object: String
    // detail is a note explaining the fact, absent when none.
    public var detail: String? = nil
    // source names who asserted the fact, absent when not known.
    public var source: String? = nil
    // time is when the fact was recorded, RFC 3339, absent when either end names a person.
    public var time: String? = nil
}

// SubjectAnswer is what the record holds about one subject. Nothing in it is ranked, scored, or
// counted beside a name.
public struct SubjectAnswer: Codable, Sendable {
    // subject is the subject's name as the index holds it.
    public let subject: String
    // heading is how many people with an open account are on record for it.
    public let heading: Heading
    // people are everyone on record for it, open and closed, by name.
    public let people: [SubjectPerson]
    // channels are where to ask about it, by name.
    public let channels: [SubjectChannel]
    // declared are the owners a source of record names for it, by name.
    public let declared: [DeclaredOwner]
    // related are the subjects held by the same people or worked on together with it, by name.
    public let related: [String]
    // facts are the recorded facts that name it.
    public let facts: [SubjectFact]
    // marked is when the user marked it out of date on this Mac, RFC 3339, nil when unmarked.
    public let marked: String?
}

// ListedChannel is one channel: its topic, the subjects it carries, and its link. It names no
// member and counts none.
public struct ListedChannel: Codable, Hashable, Sendable, Identifiable {
    // id is the channel's id, which Channel takes.
    public let id: String
    // name is the channel name without a leading symbol.
    public let name: String
    // topic is the channel's stated topic, empty when none.
    public let topic: String
    // url opens the channel in its source tool, empty when unknown.
    public let url: String
    // subjects are the subjects the channel's name or topic carries, by name.
    public let subjects: [String]
}

// ChannelList is every channel the index holds, sorted by name.
public struct ChannelList: Codable, Sendable {
    // channels are the channels, sorted by name.
    public let channels: [ListedChannel]
}

// ListedTeam is one team in the list of every team: a team of record or a CODEOWNERS group.
public struct ListedTeam: Codable, Hashable, Sendable, Identifiable {
    // id is the team's id, which Team takes.
    public let id: String
    // name is the team name, or the handle of a CODEOWNERS group.
    public let name: String
    // org is the name of the team's organization, empty when not known.
    public let org: String
    // group is true for a CODEOWNERS group, whose membership is not on record.
    public let group: Bool
}

// TeamList is every team the index holds, sorted by name.
public struct TeamList: Codable, Sendable {
    // teams are the teams, sorted by name.
    public let teams: [ListedTeam]
}

// TeamDeclared is one subject a CODEOWNERS group declares a team owns.
public struct TeamDeclared: Codable, Hashable, Sendable {
    // subject is what is declared owned.
    public let subject: String
    // by is the handle of the CODEOWNERS group whose line declares it.
    public let by: String
    // byId is that group's id.
    public let byId: String
}

// TeamAnswer is what the record declares about one team: its members by name and what it is
// declared to own. It holds no subjects, no heading, and no count.
public struct TeamAnswer: Codable, Sendable {
    // id is the team's id.
    public let id: String
    // name is the team name, or the handle of a CODEOWNERS group.
    public let name: String
    // org is the name of the team's organization, empty when not known.
    public let org: String
    // group is true for a CODEOWNERS group, whose membership is not on record.
    public let group: Bool
    // members are the people on the team, by name. A group has none on record.
    public let members: [CoverPerson]
    // declared are what a CODEOWNERS group declares the team owns, by subject.
    public let declared: [TeamDeclared]
}

// AreaPerson is one active person on record for a subject in an area.
public struct AreaPerson: Codable, Hashable, Sendable, Identifiable {
    // id is the person's canonical id.
    public let id: String
    // name is the person's display name.
    public let name: String
}

// AreaSubject is one subject in an area under its heading.
public struct AreaSubject: Codable, Hashable, Sendable {
    // subject is the subject's name as the index holds it.
    public let subject: String
    // heading is how many active people are on record for it.
    public let heading: Heading
    // active are the active people on record, by name, absent under more.
    public var active: [AreaPerson]? = nil
    // closed is how many people on record for it have a closed account, absent when none.
    public var closed: Int? = nil
    // folder is the folder the subject came in through, absent when it matched by name.
    public var folder: String? = nil
}

// AreaCounts is how many subjects in an area sit under each heading.
public struct AreaCounts: Codable, Hashable, Sendable {
    // none counts subjects with nobody active on record.
    public let none: Int
    // one counts subjects with one active person on record.
    public let one: Int
    // two counts subjects with two active people on record.
    public let two: Int
    // more counts subjects with three or more active people on record.
    public let more: Int
}

// CoverageAnswer is the coverage of one area, the answer `whotoask risk --area --json` prints.
public struct CoverageAnswer: Codable, Sendable {
    // names are the subjects and folders the area was asked for.
    public let names: [String]
    // unmatched are the names that matched no subject, absent when every name did.
    public var unmatched: [String]? = nil
    // counts are how many subjects sit under each heading.
    public let counts: AreaCounts
    // subjects are the area's subjects, fewest active people first, then by name.
    public let subjects: [AreaSubject]
    // noFolderRecord is true when the index predates its folder record, absent otherwise.
    public var noFolderRecord: Bool? = nil
}

// AreaKind says whether an area choice is a subject or a folder.
public enum AreaKind: String, Codable, Hashable, Sendable {
    // subject is a scored subject.
    case subject
    // folder is a folder recorded for a subject.
    case folder
}

// AreaChoice is one thing that can be picked as an area.
public struct AreaChoice: Codable, Hashable, Sendable {
    // name is the subject or folder as Coverage takes it.
    public let name: String
    // kind says whether name is a subject or a folder.
    public let kind: AreaKind
}

// AreaChoiceList is everything that can be picked as an area, sorted by name.
public struct AreaChoiceList: Codable, Sendable {
    // choices are the subjects and folders, sorted by name.
    public let choices: [AreaChoice]
}

// SavedPin is one pinned subject or channel. It never names a person.
public struct SavedPin: Codable, Hashable, Sendable {
    // kind says whether the pin is a subject or a channel.
    public let kind: PinKind
    // key is the subject's name as the index holds it, or the channel's id.
    public let key: String
    // name is the subject's name, or the channel's name without a leading #.
    public let name: String
    // present reports whether the index holds the subject or channel now.
    public let present: Bool
}

// PinGroupAnswer is one named group of pins, in the order they were pinned.
public struct PinGroupAnswer: Codable, Hashable, Sendable {
    // name is the group's name.
    public let name: String
    // pins are the group's pins in the order pinned.
    public let pins: [SavedPin]
}

// PageRef names one page in the list of pages.
public struct PageRef: Codable, Hashable, Sendable, Identifiable {
    // id is the page's id, which Page takes.
    public let id: String
    // name is the page's name.
    public let name: String
}

// SavedAnswer is everything kept from the app on this Mac: pins in groups, saved asks newest
// first, and pages by name. It holds no person and no count.
public struct SavedAnswer: Codable, Equatable, Sendable {
    // groups are the pin groups in the order they were made.
    public let groups: [PinGroupAnswer]
    // asks are the saved questions, newest first.
    public let asks: [String]
    // pages are the pages by name, ignoring case.
    public let pages: [PageRef]
}

// PageSubject is one subject on a page.
public struct PageSubject: Codable, Hashable, Sendable {
    // name is the subject's name as the index holds it.
    public let name: String
    // heading is how many people with an open account are on record for it, nil when the index
    // holds the subject no more.
    public var heading: Heading? = nil
    // present reports whether the index holds the subject now.
    public let present: Bool
}

// PageChannel is one channel on a page.
public struct PageChannel: Codable, Hashable, Sendable {
    // id is the channel's id, which Channel takes.
    public let id: String
    // name is the channel name without a leading #.
    public let name: String
    // topic is the channel's stated topic, nil when the index holds the channel no more.
    public var topic: String? = nil
    // url opens the channel in its source tool, nil when the index holds the channel no more.
    public var url: String? = nil
    // present reports whether the index holds the channel now.
    public let present: Bool
}

// PageAnswer is one page: its name, its note, and the subjects, channels, and questions on it in
// the order added. It holds no person field.
public struct PageAnswer: Codable, Equatable, Sendable, Identifiable {
    // id is the page's id.
    public let id: String
    // name is the page's name.
    public let name: String
    // note says what the page is for, empty when there is none.
    public let note: String
    // subjects are the subjects on the page.
    public let subjects: [PageSubject]
    // channels are the channels on the page.
    public let channels: [PageChannel]
    // asks are the questions on the page.
    public let asks: [String]
}

// HistoryEntry is one question kept on this Mac and when it was kept.
public struct HistoryEntry: Codable, Hashable, Sendable {
    // question is the question as normalized.
    public let question: String
    // at is when it was kept, RFC 3339.
    public let at: String
}

// HistoryAnswer is every question kept on this Mac, newest first.
public struct HistoryAnswer: Codable, Equatable, Sendable {
    // entries are the kept questions, newest first.
    public let entries: [HistoryEntry]
}

// RecordedAsk reports whether a question was kept in history.
public struct RecordedAsk: Codable, Equatable, Sendable {
    // kept is true when the question was kept, false when it was too long or named a person.
    public let kept: Bool
}
