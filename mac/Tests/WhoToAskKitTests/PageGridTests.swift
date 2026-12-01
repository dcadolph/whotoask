import CoreGraphics
import Testing

@testable import WhoToAskKit

// WidthRow is one row of the width table in the design note of 2026-12-01: a page kind, the
// lattice spans of its tracks in order, how the table reads its tracks off the grid, and the
// widths the table gives at windows of 1100, 1950, and 2560 with the sidebar showing.
struct WidthRow: Sendable, CustomTestStringConvertible {
    // kind is the page kind.
    let kind: PageGrid.Kind
    // spans are the lattice spans of the page's tracks, leading first.
    let spans: [Int]
    // read returns the widths the table lists for a grid where they are not the tracks alone,
    // with fixed parts taken out as the table does.
    var read: (@Sendable (PageGrid) -> [CGFloat])? = nil
    // want maps a window width to the widths the table lists for it.
    let want: [CGFloat: [CGFloat]]

    // testDescription names the row in the test report.
    var testDescription: String { "\(kind)" }

    // page returns the page's width in a window of width, with the sidebar showing.
    func page(_ window: CGFloat) -> CGFloat { window - (kind == .listPane ? 416 : 200) }

    // tracks returns every track's width, leading first, in a grid.
    func tracks(_ grid: PageGrid) -> [CGFloat] {
        var start = 0
        return spans.map { span in
            defer { start += span }
            return grid.track(from: start, span: span)
        }
    }

    // listed returns the widths the table lists for grid.
    func listed(_ grid: PageGrid) -> [CGFloat] { read?(grid) ?? tracks(grid) }

    // rows are the seven rows of the table.
    static let rows: [WidthRow] = [
        WidthRow(kind: .listPane, spans: [4, 5],
                want: [1100: [276, 348], 1950: [654, 820], 2560: [925, 1159]]),
        WidthRow(kind: .search, spans: [4, 8],
                want: [1100: [276, 564], 1950: [559, 1131], 2560: [763, 1537]]),
        WidthRow(kind: .home, spans: [4, 4, 4],
                want: [1100: [276, 276, 276], 1950: [559, 560, 559], 2560: [763, 762, 763]]),
        WidthRow(kind: .areas, spans: [3, 3, 3, 3],
                want: [1100: [204, 204, 204, 204], 1950: [417, 416, 417, 416], 2560: [569, 569, 569, 569]]),
        WidthRow(kind: .myRecord, spans: [6, 6],
                read: { [132, $0.track(from: 0, span: 6) - 144, $0.track(from: 6, span: 6)] },
                want: [1100: [132, 276, 420], 1950: [132, 701, 845], 2560: [132, 1006, 1150]]),
        WidthRow(kind: .history, spans: [8, 4],
                want: [1100: [564, 276], 1950: [1131, 559], 2560: [1537, 763]]),
        WidthRow(kind: .sources, spans: [3, 3, 6],
                read: { [$0.track(from: 0, span: 3), $0.track(from: 3, span: 3), $0.track(from: 6, span: 6) - 108, 96] },
                want: [1100: [204, 204, 312, 96], 1950: [417, 416, 737, 96], 2560: [569, 569, 1042, 96]]),
    ]
}

// PageGridTests pin the lattice to the width table and the sums of the design note.
struct PageGridTests {
    // Test 0: Each row of the width table matches at windows of 1100, 1950, and 2560.
    @Test(arguments: WidthRow.rows)
    func widthTable(row: WidthRow) {
        for (window, want) in row.want.sorted(by: { $0.key < $1.key }) {
            let grid = PageGrid(row.kind, width: row.page(window))
            #expect(row.listed(grid) == want, "window \(window)")
        }
    }

    // Test 1: Tracks, gaps, and margins sum to the page's width at every whole width from the
    // floor to 4000, and equal spans differ by one point at most.
    @Test(arguments: WidthRow.rows)
    func sums(row: WidthRow) {
        let equal = Set(row.spans).count == 1
        for width in Int(row.kind.floor)...4000 {
            let grid = PageGrid(row.kind, width: CGFloat(width))
            let tracks = row.tracks(grid)
            let sum = tracks.reduce(0, +) + PageGrid.gap * CGFloat(tracks.count - 1) + 2 * PageGrid.margin
            #expect(sum == CGFloat(width), "width \(width) tracks \(tracks)")
            if equal {
                #expect((tracks.max() ?? 0) - (tracks.min() ?? 0) <= 1, "width \(width) tracks \(tracks)")
            }
        }
    }

    // Test 2: Under the floor every column starts where it does at the floor, and only the last
    // track gives up width, down to the page at the 920-point minimum window.
    @Test(arguments: WidthRow.rows)
    func underFloor(row: WidthRow) {
        let atFloor = PageGrid(row.kind, width: row.kind.floor)
        let lastStart = row.spans.dropLast().reduce(0, +)
        for width in Int(row.page(920))..<Int(row.kind.floor) {
            let grid = PageGrid(row.kind, width: CGFloat(width))
            for j in 0..<row.kind.columns {
                #expect(grid.x(j) == atFloor.x(j), "width \(width) column \(j)")
            }
            #expect(row.tracks(grid).dropLast() == row.tracks(atFloor).dropLast(), "width \(width)")
            #expect(row.tracks(grid).last == CGFloat(width) - PageGrid.margin - grid.x(lastStart), "width \(width)")
        }
    }

    // Test 3: At the 920-point minimum window each page's last track is the floor the window
    // note gives it, and History is the 444 and 216 of the amended note.
    @Test func minimumWindow() {
        let want: [(PageGrid.Kind, [CGFloat])] = [
            (.listPane, [276, 168]), (.search, [276, 384]), (.home, [216, 216, 216]),
            (.areas, [159, 159, 159, 159]), (.myRecord, [330, 330]), (.history, [444, 216]),
            (.sources, [204, 204, 240]),
        ]
        for (kind, tracks) in want {
            guard let row = WidthRow.rows.first(where: { $0.kind == kind }) else {
                Issue.record("no row for \(kind)")
                continue
            }
            #expect(row.tracks(PageGrid(kind, width: row.page(920))) == tracks, "\(kind)")
        }
    }

    // Test 4: A page too narrow for its leading tracks gives its last track no width, never a
    // negative one.
    @Test func narrowPage() {
        let grid = PageGrid(.listPane, width: 0)
        #expect(grid.track(from: 4, span: 5) == 0)
        #expect(grid.track(from: 0, span: 4) == 276)
    }
}
