import AppKit
import SwiftUI
import Testing

@testable import WhoToAsk
@testable import WhoToAskKit

// emptyPage returns a page with no note and nothing on it.
func emptyPage() throws -> PageAnswer {
    try Core.decode(#"{"id":"0123456789abcdef","name":"Empty page","note":"","subjects":[],"channels":[],"asks":[]}"#)
}

extension ViewTests {
    // PagesTests check the Pages section: its order, its page, its states, its sheets, and the
    // mount slot that stays empty in a free build.
    @MainActor
    @Suite
    struct PagesTests {
        // drawn hosts view at width and height and returns the lines it draws.
        func drawn<V: View>(_ view: V, width: CGFloat = PageGrid.Kind.listPane.standard,
                            height: CGFloat = 900) async throws -> [String] {
            let hosted = host(view, size: NSSize(width: width, height: height))
            defer { hosted.window.close() }
            await hosted.steady()
            let rep = try hosted.render()
            hosted.expectUntouched()
            return try lines(rep)
        }

        // Test 0: Pages list by name ignoring case whatever order they were made in, a tie goes
        // by id, and the filter finds a page by any part of its name.
        @Test func listAlphabetical() async throws {
            let (core, dir) = try RecordModelTests.open()
            defer { try? FileManager.default.removeItem(at: dir) }
            let saved = SavedModel(core: core)
            await saved.load()
            for name in ["platform on call", "Billing", "alpha notes"] {
                #expect(await saved.createPage(name: name, note: "") != nil, "\(name)")
            }
            let pages = PagesList.sorted(try #require(saved.saved).pages)
            #expect(pages.map(\.name) == ["alpha notes", "Billing", "platform on call"])
            let item = AddToPageItem.make(SavedTarget(kind: .subject, key: "infra"), saved: saved) { _ in }
            #expect(item.entries.compactMap { if case .page(_, let name, _) = $0 { name } else { nil } }
                == pages.map(\.name))
            let tied = [PageRef(id: "b", name: "Same"), PageRef(id: "a", name: "same")]
            #expect(PagesList.sorted(tied).map(\.id) == ["a", "b"])
            #expect(ListPane.matches(["platform on call"], "CALL"))
            #expect(!ListPane.matches(["Billing"], "call"))
        }

        // Test 1: A page draws its name, note, heads, a present and a lost subject and channel,
        // and its question, with a lost item saying so, and an empty page draws its empty lines.
        @Test func pageRenders() async throws {
            let page: PageAnswer = try Core.decode(fixture("page"))
            #expect(PageDetail.second(page.subjects[0]) == Heading.two.words)
            #expect(PageDetail.second(page.subjects[1]) == "Not in the index now.")
            #expect(PageDetail.second(page.channels[0]) == "kubernetes deploys and oncall")
            #expect(PageDetail.second(page.channels[1]) == "Not in the index now.")
            #expect(PageItemRow<EmptyView>.removeHelp == "Take this off the page")
            #expect(PageItemRow<EmptyView>.removeLabel("infra") == "Remove infra from this page")
            #expect(NSImage(systemSymbolName: "xmark", accessibilityDescription: nil) != nil)
            let detail = PageDetail(page: page, openSubject: { _ in }, openChannel: { _ in }, ask: { _ in },
                                    remove: { _, _ in })
            let got = try await drawn(detail)
            for text in ["Platform on call", "What to read first.", "Subjects", "On record", "Channels", "Topic",
                         "Saved asks", "retired-subject", "retired-channel", "kubernetes deploys and oncall",
                         "who runs terraform"] {
                #expect(count(text, in: got) >= 1, "\(text) in \(got)")
            }
            #expect(count("Not in the index now.", in: got) == 2, "\(got)")

            #expect(PageDetail.noSubjects == "No subjects on this page. Use Add to Page on a subject.")
            #expect(PageDetail.noChannels == "No channels on this page. Use Add to Page on a channel.")
            #expect(PageDetail.noAsks == "No saved asks on this page. Use Add to Page on Search.")
            let empty = PageDetail(page: try emptyPage(), openSubject: { _ in }, openChannel: { _ in },
                                   ask: { _ in }, remove: { _, _ in })
            let none = try await drawn(empty)
            for text in ["No note.", "No subjects on this page", "No channels on this page",
                         "No saved asks on this page"] {
                #expect(count(text, in: none) == 1, "\(text) in \(none)")
            }
        }

        // Test 2: A fresh index has no pages, so Pages shows its empty state with the sentence and
        // New Page, and deleting the last page leads there while any other delete selects the row
        // at the same place or the one before.
        @Test func noPagesState() async throws {
            let (core, dir) = try RecordModelTests.open()
            defer { try? FileManager.default.removeItem(at: dir) }
            let saved = SavedModel(core: core)
            await saved.load()
            #expect(PagesState.pick(read: saved.read, error: saved.error, pages: saved.saved?.pages.count ?? 0,
                                    missing: false, pageError: nil, shown: false) == .none)
            #expect(PagesState.pick(read: false, error: nil, pages: 0, missing: false, pageError: nil, shown: false)
                == .loading)
            #expect(PagesState.pick(read: true, error: "broke", pages: 0, missing: false, pageError: nil, shown: false)
                == .failed("broke"))
            #expect(PagesState.pick(read: true, error: nil, pages: 2, missing: false, pageError: "gone", shown: false)
                == .pageFailed("gone"))
            #expect(PagesState.pick(read: true, error: nil, pages: 2, missing: false, pageError: nil, shown: false)
                == .loading)
            #expect(PagesState.pick(read: true, error: nil, pages: 2, missing: false, pageError: nil, shown: true)
                == .page)
            #expect(PagesList.after(deleting: 0, of: 1) == nil)
            #expect(PagesList.after(deleting: 0, of: 3) == 0)
            #expect(PagesList.after(deleting: 1, of: 3) == 1)
            #expect(PagesList.after(deleting: 2, of: 3) == 1)
            #expect(PagesList.noPages == "No pages yet. A page keeps subjects, channels, and saved asks together.")
            let section = EmptySection(symbol: SidebarItem.pages.symbol, sentence: PagesList.noPages,
                                       link: AddToPageItem.newPage, plain: true) {}
            let got = try await drawn(section, height: 400)
            #expect(count("No pages yet.", in: got) == 1, "\(got)")
            #expect(count("New Page", in: got) == 1, "\(got)")
        }

        // Test 3: An id the Mac does not hold shows the missing page once the list is read, a
        // failed list still comes first, and the page says where a page lives.
        @Test func missingPage() async throws {
            #expect(PagesState.pick(read: true, error: nil, pages: 3, missing: true, pageError: nil, shown: false)
                == .missing)
            #expect(PagesState.pick(read: true, error: nil, pages: 0, missing: true, pageError: nil, shown: false)
                == .missing)
            #expect(PagesState.pick(read: false, error: nil, pages: 0, missing: true, pageError: nil, shown: false)
                == .loading)
            #expect(PagesState.pick(read: true, error: "broke", pages: 3, missing: true, pageError: nil, shown: false)
                == .failed("broke"))
            #expect(MissingPage.title == "Page not found")
            #expect(MissingPage.line == "No page on this Mac has that link. A page stays on the Mac that made it.")
            let got = try await drawn(MissingPage(), height: 400)
            #expect(count("Page not found", in: got) == 1, "\(got)")
            #expect(count("No page on this Mac", in: got) == 1, "\(got)")
        }

        // Test 4: Each sheet has its title, main button, width, and fields, Edit starts from the
        // page, a blank name keeps the main button off, and the Pages items and the delete words
        // are the design note's.
        @Test func sheetRules() async throws {
            let pin = SavedPin(kind: .subject, key: "infra", name: "infra", present: true)
            let add = SavedTarget(kind: .subject, key: "infra")
            let sheets: [SavedSheet] = [.newPage(adding: add),
                                        .editPage(id: "0123456789abcdef", name: "Ops", note: "Read first."),
                                        .newGroup(pin), .renameGroup("Platform")]
            #expect(sheets.map(\.title) == ["New Page", "Edit Page", "New Group", "Rename Group"])
            #expect(sheets.map(\.action) == ["Create", "Save", "Move", "Rename"])
            #expect(sheets.map(\.width) == [420, 420, 360, 360])
            #expect(sheets.map(\.withNote) == [true, true, false, false])
            #expect(sheets.map(\.name) == ["", "Ops", "", "Platform"])
            #expect(sheets.map(\.note) == ["", "Read first.", "", ""])
            #expect(!SavedSheet.canSubmit(""))
            #expect(!SavedSheet.canSubmit("   "))
            #expect(!SavedSheet.canSubmit(" \n\t"))
            #expect(SavedSheet.canSubmit(" Ops "))
            #expect(PageItems.newName == "New Page" && PageItems.newKey == "n")
            #expect(PageItems.newHelp == "Start a new page (⌘N)")
            #expect(PageItems.editHelp == "Rename this page or change its note")
            #expect(PageItems.deleteHelp == "Delete this page. Asks first")
            for symbol in ["plus", "pencil", "trash"] {
                #expect(NSImage(systemSymbolName: symbol, accessibilityDescription: nil) != nil, "\(symbol)")
            }
            #expect(PagesList.deleteTitle("Platform on call") == "Delete the page “Platform on call”?")
            #expect(PagesList.deleteMessage
                == "The subjects, channels, and asks stay in WhoToAsk. Only this page goes.")
            let edit = SavedSheetView(sheet: sheets[1], saved: SavedModel(core: nil))
            let got = try await drawn(edit.background(Color.white), width: 420, height: 400)
            for text in ["Edit Page", "Ops", "Read first.", "Cancel", "Save"] {
                #expect(count(text, in: got) >= 1, "\(text) in \(got)")
            }
        }

        // Test 5: The mount slot takes no space and draws nothing when empty, the window passes
        // it nothing, and a drawn page holds no word about a paid tier.
        @Test func mountEmptyInFreeBuild() async throws {
            let page: PageAnswer = try Core.decode(fixture("page"))
            let detail = PageDetail(page: page, openSubject: { _ in }, openChannel: { _ in }, ask: { _ in },
                                    remove: { _, _ in })
            #expect(detail.actions == nil)
            func height(_ view: PageHeader) async -> CGFloat {
                let hosted = host(view, size: NSSize(width: 600, height: 300))
                defer { hosted.window.close() }
                await hosted.steady()
                return hosted.view.fittingSize.height
            }
            let bare = await height(PageHeader(page: page))
            let filled = await height(PageHeader(page: page, actions: AnyView(Color.clear.frame(height: 40))))
            #expect(abs(filled - bare - 56) < 0.5, "bare \(bare), filled \(filled)")
            let file = repoRoot.appendingPathComponent("mac/Sources/WhoToAsk/MainWindow.swift")
            let source = try String(contentsOf: file, encoding: .utf8)
            #expect(source.contains("PageDetail(page: page, actions: nil,"))
            let got = try await drawn(detail)
            let banned: Set<String> = ["pro", "team", "upgrade", "paid", "unlock", "license", "export", "tier",
                                       "plan", "subscribe", "subscription", "purchase", "buy", "price", "locked"]
            let words = got.flatMap { $0.lowercased().split { !$0.isLetter }.map(String.init) }
            #expect(!words.isEmpty)
            #expect(Set(words).isDisjoint(with: banned), "\(got)")
        }
    }
}
