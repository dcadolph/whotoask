import AppKit
import SwiftUI
import WhoToAskKit

// WindowCheck holds the stand-in content of the bare-window check in section 1.3 of the window's
// design note. The pages replace it as W7 builds them.
enum WindowCheck {
    // rows is thirty list pane labels with no data in them.
    static let rows = (1...30).map { String(format: "List row %02d", $0) }
    // title is the longest handle in the sample company, so a narrow window wraps it.
    static let title = "@simcorp/developer-experience-squad"
    // symbols is every SF Symbol the note names.
    static let symbols = SidebarItem.allCases.map(\.symbol) + [
        "doc.text", "chevron.left", "chevron.right", "doc.on.doc", "bookmark", "bookmark.fill", "pin",
        "pin.fill", "rectangle.stack.badge.plus", "clock.badge.exclamationmark", "plus", "pencil",
        "trash", "arrow.clockwise", "gearshape", "sidebar.left", "line.3.horizontal.decrease",
        "exclamationmark.triangle.fill", "exclamationmark.circle", "ellipsis.circle", "xmark", "folder",
    ]
}

// Probe prints what the check measures to standard error, once per change, when the app runs
// with WHOTOASK_WINDOW_CHECK set.
@MainActor
enum Probe {
    // on says the check is running.
    static let on = ProcessInfo.processInfo.environment["WHOTOASK_WINDOW_CHECK"] != nil
    // last is the value each key last printed.
    private static var last: [String: String] = [:]

    // note prints key and value when the value differs from the last one printed for key.
    static func note(_ key: String, _ value: String) {
        guard on, last[key] != value else { return }
        last[key] = value
        FileHandle.standardError.write(Data("check: \(key): \(value)\n".utf8))
    }

    // fonts and symbols reads the serif's name and any symbol this Mac lacks.
    static func noteOnce() {
        let base = NSFont.systemFont(ofSize: 26, weight: .bold)
        let serif = base.fontDescriptor.withDesign(.serif).flatMap { NSFont(descriptor: $0, size: 26) }
        note("B13 serif", serif?.fontName ?? "none")
        let missing = WindowCheck.symbols.filter { NSImage(systemSymbolName: $0, accessibilityDescription: nil) == nil }
        note("B13 missing symbols", missing.isEmpty ? "none" : missing.joined(separator: ", "))
    }
}

// CheckPage is the stand-in page: a serif title and twelve ruled rows under a pinned column head.
struct CheckPage: View {
    // title is the page title.
    let title: String

    // body lays out the title and rows inside the 900-point content block and reports where the
    // page column sits.
    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                titleText
                    .background(measure("B13 title height at width"))
                    .background(
                        titleText.frame(width: 456, alignment: .leading).hidden()
                            .background(measure("B13 title height at 456"))
                    )
                LazyVStack(alignment: .leading, spacing: 0, pinnedViews: [.sectionHeaders]) {
                    Section {
                        ForEach(1...12, id: \.self) { i in
                            Text("Ruled row \(i)")
                                .font(.system(size: 13))
                                .foregroundStyle(Palette.text.swiftUI)
                                .frame(maxWidth: .infinity, minHeight: 16, alignment: .leading)
                                .padding(.vertical, 6)
                                .overlay(alignment: .bottom) { Palette.rowRule.swiftUI.frame(height: 1) }
                                .padding(.bottom, 1)
                        }
                    } header: {
                        Text("COLUMN HEAD")
                            .font(.system(size: 11, weight: .semibold))
                            .foregroundStyle(Palette.secondText.swiftUI)
                            .frame(maxWidth: .infinity, minHeight: 13, alignment: .leading)
                            .padding(.top, 8)
                            .padding(.bottom, 7)
                            .background(Palette.page.swiftUI)
                            .overlay(alignment: .bottom) { Palette.controlEdge.swiftUI.frame(height: 1) }
                            .background(GeometryReader { geo in
                                Color.clear.onChange(of: geo.frame(in: .global).minY, initial: true) { _, y in
                                    Probe.note("B9 head top", "\(Int(y))")
                                }
                            })
                    }
                }
                .padding(.top, 24)
            }
            .padding(.horizontal, 24)
            .padding(.top, 16)
            .padding(.bottom, 24)
            .frame(maxWidth: 900, alignment: .leading)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .background(Palette.page.swiftUI)
        .overlay(alignment: .leading) { Palette.rowRule.swiftUI.frame(width: 1).ignoresSafeArea() }
        .background(GeometryReader { geo in
            Color.clear.onChange(of: "\(geo.frame(in: .global)) \(geo.safeAreaInsets)", initial: true) { _, _ in
                let f = geo.frame(in: .global)
                Probe.note("B1 page column", "x \(Int(f.minX)), y \(Int(f.minY)), width \(Int(f.width)), height \(Int(f.height)), top inset \(Int(geo.safeAreaInsets.top))")
            }
        })
        .onAppear { Probe.noteOnce() }
    }

    // titleText is the serif title at 26 bold with its 32-point line.
    private var titleText: some View {
        Text(title)
            .font(.system(size: 26, weight: .bold, design: .serif))
            .tracking(-0.3)
            .lineHeight(.exact(points: 32))
            .foregroundStyle(Palette.text.swiftUI)
            .fixedSize(horizontal: false, vertical: true)
    }

    // measure reports the height of the view it sits behind under key.
    private func measure(_ key: String) -> some View {
        GeometryReader { geo in
            Color.clear.onChange(of: geo.size, initial: true) { _, size in
                Probe.note(key, "\(Int(size.width)) wide, \(Int(size.height)) tall")
            }
        }
    }
}

// CheckWindowReader reports the window's frame, its toolbar's height, and the sidebar's rows as the
// window lays out.
struct CheckWindowReader: NSViewRepresentable {
    // makeNSView returns a view that reports on each layout of its window.
    func makeNSView(context: Context) -> NSView { ReaderView() }

    // updateNSView has nothing to update.
    func updateNSView(_ view: NSView, context: Context) {}

    // ReaderView watches its window's resizes.
    final class ReaderView: NSView {
        // viewDidMoveToWindow starts watching the new window.
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            guard let window else { return }
            NotificationCenter.default.addObserver(
                forName: NSWindow.didResizeNotification, object: window, queue: .main
            ) { [weak self] _ in MainActor.assumeIsolated { self?.report() } }
            DispatchQueue.main.asyncAfter(deadline: .now() + 1) { [weak self] in self?.report() }
        }

        // report prints the window's sizes and the sidebar's row heights.
        func report() {
            guard let window else { return }
            let frame = window.frame
            let layout = window.contentLayoutRect
            Probe.note("B2 window", "\(Int(frame.width)) by \(Int(frame.height)), content layout \(Int(layout.width)) by \(Int(layout.height)), toolbar T \(Int(frame.height - layout.height))")
            let tables = Self.tables(in: window.contentView)
            for (n, table) in tables.enumerated() {
                let origin = table.convert(NSPoint.zero, to: nil)
                let heights = (0..<table.numberOfRows).map { Int(table.rect(ofRow: $0).height) }
                Probe.note("B4 table \(n)", "x \(Int(origin.x)), width \(Int(table.frame.width)), rows \(heights), content height \(Int(table.frame.height)), visible \(Int(table.visibleRect.height)), style \(table.style.rawValue)")
            }
        }

        // tables finds every table view under view.
        static func tables(in view: NSView?) -> [NSTableView] {
            guard let view else { return [] }
            if let table = view as? NSTableView { return [table] }
            return view.subviews.flatMap { tables(in: $0) }
        }
    }
}
