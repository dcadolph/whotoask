import Foundation

// OwlRestRow is one row the owl shows while its field is empty: a pin or a saved ask. A past
// question is never one.
public enum OwlRestRow: Equatable, Sendable {
    // pin is a pinned subject or channel the index holds now.
    case pin(SavedPin)
    // ask is a saved question.
    case ask(String)

    // words is what VoiceOver reads for the row: the pin's name, "#name" for a channel, or the
    // question.
    public var words: String {
        switch self {
        case .pin(let pin): pin.kind == .channel ? ChatApp.label(pin.name) : pin.name
        case .ask(let question): question
        }
    }
}

// OwlRest picks the owl's resting rows from what is kept.
public enum OwlRest {
    // limit is how many pins and how many saved asks the owl shows at most.
    public static let limit = 10

    // rows returns the pins the index holds now in group order, then the saved asks newest first,
    // at most limit of each, and whether either list had more.
    public static func rows(_ saved: SavedAnswer?, limit: Int = limit) -> (rows: [OwlRestRow], more: Bool) {
        guard let saved else { return ([], false) }
        let pins = saved.groups.flatMap(\.pins).filter(\.present)
        let rows = pins.prefix(limit).map(OwlRestRow.pin) + saved.asks.prefix(limit).map(OwlRestRow.ask)
        return (rows, pins.count > limit || saved.asks.count > limit)
    }
}
