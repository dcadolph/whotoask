import CoreGraphics

// PageGrid is a page's lattice by the resize rule of the main window's design note: N columns
// with 12-point gaps between 24-point margins. Past the floor width F the columns grow with the
// page and every track keeps its span. Under F the leading tracks hold and the last track gives
// up the width.
public struct PageGrid: Equatable, Sendable {
    // Kind is one kind of page, with its lattice columns, floor width, and default width.
    public enum Kind: Sendable, CaseIterable {
        // listPane is a page beside the list pane, on tracks A and B.
        case listPane
        // search is the Search page.
        case search
        // home is the Home page.
        case home
        // areas is the Areas page.
        case areas
        // myRecord is the My record page.
        case myRecord
        // history is the History page.
        case history
        // sources is the Sources and data page.
        case sources

        // columns is the number of lattice columns.
        public var columns: Int { self == .listPane ? 9 : 12 }

        // floor is the page width under which the leading tracks stop moving.
        public var floor: CGFloat {
            switch self {
            case .listPane: 684
            case .search, .sources: 900
            case .home, .areas, .myRecord, .history: 720
            }
        }

        // standard is the page's width at the window's default size.
        public var standard: CGFloat { self == .listPane ? 684 : 900 }
    }

    // margin is the space on each side of the page.
    public static let margin: CGFloat = 24
    // gap is the space between two tracks.
    public static let gap: CGFloat = 12
    // measure is the widest running text outside a table may run before it wraps.
    public static let measure: CGFloat = 852

    // width is the page's width.
    public let width: CGFloat
    // columns is the number of lattice columns.
    public let columns: Int
    // floor is the page width under which the leading tracks stop moving.
    public let floor: CGFloat

    // init takes the page's width, its lattice columns, and its floor width.
    public init(width: CGFloat, columns: Int, floor: CGFloat) {
        self.width = width
        self.columns = columns
        self.floor = floor
    }

    // init takes the page's kind and width.
    public init(_ kind: Kind, width: CGFloat) {
        self.init(width: width, columns: kind.columns, floor: kind.floor)
    }

    // x returns where column j starts, from the page's leading edge. A half point rounds up.
    public func x(_ j: Int) -> CGFloat {
        let span = max(width, floor) - 2 * Self.margin + Self.gap
        return Self.margin + (CGFloat(j) * span / CGFloat(columns)).rounded(.toNearestOrAwayFromZero)
    }

    // track returns the width of the track that starts on column a and spans k columns. The last
    // track ends at the trailing margin. A page narrower than its tracks gives a width of zero.
    public func track(from a: Int, span k: Int) -> CGFloat {
        let end = a + k >= columns ? width - Self.margin : x(a + k) - Self.gap
        return max(0, end - x(a))
    }
}
