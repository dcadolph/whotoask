import Foundation

// PinKind says what a pin holds. There is no person, team, or area pin.
public enum PinKind: String, Codable, Hashable, Sendable {
    // subject is a subject, keyed by its name as the index holds it.
    case subject
    // channel is a channel, keyed by its id.
    case channel
}

// PageItemKind says what an item on a page holds.
public enum PageItemKind: String, Codable, Hashable, Sendable {
    // subject is a subject, keyed by its name as the index holds it.
    case subject
    // channel is a channel, keyed by its id.
    case channel
    // ask is a question, keyed by its text.
    case ask
}

// SavedModel holds the pins, saved asks, and pages the window and the owl share. Every write lands
// the answer the core returns, and a refusal says why in problem and changes nothing.
@MainActor
public final class SavedModel: ObservableObject {
    // saved is everything kept as of the last read or write, nil before the first.
    @Published public private(set) var saved: SavedAnswer?
    // read says saved has been read once, so an empty answer means nothing is kept.
    @Published public private(set) var read = false
    // error says why the last read failed, nil when it did not.
    @Published public private(set) var error: String?
    // problem says why the core refused the last write, for the window's alert. The alert clears it.
    @Published public var problem: String?
    // page is the page the window shows, nil when none shows.
    @Published public private(set) var page: PageAnswer?
    // pageError says why the page could not be read, nil when it was.
    @Published public private(set) var pageError: String?
    // contents holds what is on each page by id, so a menu can mark the pages an item is on.
    @Published public private(set) var contents: [String: PageAnswer] = [:]

    // core is the open index, nil when none is open.
    private var core: Core?
    // epoch counts cores used, so an answer from an old core never lands.
    private var epoch = 0
    // writes counts writes landed, so a read that started before one never replaces it.
    private var writes = 0
    // pageReads counts page reads, so only the newest one lands.
    private var pageReads = 0

    // init reads and writes through core.
    public init(core: Core?) {
        self.core = core
    }

    // use switches to core and forgets everything read through the old one.
    public func use(_ core: Core?) {
        self.core = core
        epoch += 1
        saved = nil
        read = false
        error = nil
        problem = nil
        page = nil
        pageError = nil
        contents = [:]
    }

    // load reads everything kept, then what is on each page.
    public func load() async {
        guard let core else {
            error = "The index is not open."
            read = true
            return
        }
        let (mine, landed) = (epoch, writes)
        do {
            let answer = try await core.saved()
            var found: [String: PageAnswer] = [:]
            for ref in answer.pages {
                found[ref.id] = try await core.page(ref.id)
            }
            guard mine == epoch, landed == writes else { return }
            saved = answer
            contents = found
            error = nil
        } catch {
            guard mine == epoch, landed == writes else { return }
            self.error = SearchModel.describe(error)
        }
        read = true
    }

    // isPinned reports whether the subject or channel key is pinned in any group.
    public func isPinned(_ kind: PinKind, key: String) -> Bool {
        saved?.groups.contains { $0.pins.contains { $0.kind == kind && $0.key == key } } ?? false
    }

    // isSaved reports whether question is a saved ask, ignoring case and spacing.
    public func isSaved(_ question: String) -> Bool {
        saved?.asks.contains { Self.same($0, question) } ?? false
    }

    // pagesHolding returns the ids of the pages the item of kind and key is on.
    public func pagesHolding(kind: PageItemKind, key: String) -> Set<String> {
        Set(contents.values.filter { Self.holds($0, kind: kind, key: key) }.map(\.id))
    }

    // togglePin pins the subject or channel key to Pinned, or unpins it from any group when it is
    // pinned.
    @discardableResult
    public func togglePin(_ kind: PinKind, key: String) async -> Bool {
        if isPinned(kind, key: key) {
            return await unpin(kind, key: key)
        }
        return await write { try await $0.pin(kind, key: key) }
    }

    // unpin takes the pin of kind and key off whatever group holds it.
    @discardableResult
    public func unpin(_ kind: PinKind, key: String) async -> Bool {
        await write { try await $0.unpin(kind, key: key) }
    }

    // movePin moves the pin of kind and key to the end of group, making the group when it is new.
    @discardableResult
    public func movePin(_ kind: PinKind, key: String, to group: String) async -> Bool {
        await write { try await $0.movePin(kind, key: key, group: group) }
    }

    // renameGroup renames the group from to to, merging into a group that exists.
    @discardableResult
    public func renameGroup(_ from: String, to: String) async -> Bool {
        await write { try await $0.renameGroup(from, to: to) }
    }

    // toggleAsk saves question, or removes it when it is saved.
    @discardableResult
    public func toggleAsk(_ question: String) async -> Bool {
        if isSaved(question) {
            return await write { try await $0.unsaveAsk(question) }
        }
        return await write { try await $0.saveAsk(question) }
    }

    // createPage makes an empty page named name with note and returns it, nil when refused.
    public func createPage(name: String, note: String) async -> PageAnswer? {
        await writePage(nil) { try await $0.createPage(name: name, note: note) }
    }

    // editPage gives the page with id a new name and note and returns it, nil when refused.
    @discardableResult
    public func editPage(_ id: String, name: String, note: String) async -> PageAnswer? {
        await writePage(id) { try await $0.editPage(id, name: name, note: note) }
    }

    // deletePage deletes the page with id, and stops showing it when it shows.
    @discardableResult
    public func deletePage(_ id: String) async -> Bool {
        let done = await write { try await $0.deletePage(id) }
        if done {
            contents[id] = nil
            if page?.id == id {
                page = nil
            }
        }
        return done
    }

    // toggleOnPage adds the item of kind and key to the page with id, or takes it off when it is
    // already there.
    @discardableResult
    public func toggleOnPage(_ id: String, kind: PageItemKind, key: String) async -> Bool {
        if pagesHolding(kind: kind, key: key).contains(id) {
            return await removeFromPage(id, kind: kind, key: key)
        }
        return await writePage(id) { try await $0.addToPage(id, kind: kind, key: key) } != nil
    }

    // removeFromPage takes the item of kind and key off the page with id.
    @discardableResult
    public func removeFromPage(_ id: String, kind: PageItemKind, key: String) async -> Bool {
        await writePage(id) { try await $0.removeFromPage(id, kind: kind, key: key) } != nil
    }

    // showPage reads the page with id into page.
    public func showPage(_ id: String) async {
        guard let core else { return }
        pageReads += 1
        let (mine, ticket, landed) = (epoch, pageReads, writes)
        do {
            let answer = try await core.page(id)
            guard mine == epoch, ticket == pageReads, landed == writes else { return }
            page = answer
            contents[answer.id] = answer
            pageError = nil
        } catch {
            guard mine == epoch, ticket == pageReads else { return }
            page = nil
            pageError = SearchModel.describe(error)
        }
    }

    // write runs body against the core, lands the saved answer it returns, and reports whether it
    // did. A refusal sets problem and changes nothing.
    private func write(_ body: (Core) async throws -> SavedAnswer) async -> Bool {
        guard let core else { return false }
        let mine = epoch
        do {
            let answer = try await body(core)
            guard mine == epoch else { return false }
            writes += 1
            saved = answer
            read = true
            return true
        } catch {
            guard mine == epoch else { return false }
            problem = SearchModel.describe(error)
            return false
        }
    }

    // writePage runs body against the core and lands the page it returns: in contents, in page
    // when it shows, and in the list of pages when a page was made or renamed. shown is the page
    // the write is for, nil for a new one. A refusal sets problem and changes nothing.
    private func writePage(_ shown: String?, _ body: (Core) async throws -> PageAnswer) async -> PageAnswer? {
        guard let core else { return nil }
        let mine = epoch
        do {
            let answer = try await body(core)
            guard mine == epoch else { return nil }
            writes += 1
            let renamed = contents[answer.id]?.name != answer.name
            contents[answer.id] = answer
            if page?.id == answer.id {
                page = answer
            }
            if shown == nil || renamed, let list = try? await core.saved(), mine == epoch {
                saved = list
                read = true
            }
            return answer
        } catch {
            guard mine == epoch else { return nil }
            problem = SearchModel.describe(error)
            return nil
        }
    }

    // holds reports whether page holds the item of kind and key.
    static func holds(_ page: PageAnswer, kind: PageItemKind, key: String) -> Bool {
        switch kind {
        case .subject: page.subjects.contains { $0.name == key }
        case .channel: page.channels.contains { $0.id == key }
        case .ask: page.asks.contains { same($0, key) }
        }
    }

    // same reports whether two questions are the same once spacing is normalized, ignoring case,
    // as the core compares them.
    static func same(_ a: String, _ b: String) -> Bool {
        normal(a).caseInsensitiveCompare(normal(b)) == .orderedSame
    }

    // normal joins question's words with single spaces, as the core normalizes a question.
    static func normal(_ question: String) -> String {
        question.split(whereSeparator: \.isWhitespace).joined(separator: " ")
    }
}
