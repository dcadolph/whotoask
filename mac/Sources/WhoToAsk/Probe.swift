import Foundation

// Probe prints what a check on the owner's Mac measures to standard error, once per change, when
// the app runs with WHOTOASK_WINDOW_CHECK set. It prints nothing otherwise.
@MainActor
enum Probe {
    // on says a check is running.
    static let on = ProcessInfo.processInfo.environment["WHOTOASK_WINDOW_CHECK"] != nil
    // last is the value each key last printed.
    private static var last: [String: String] = [:]

    // note prints key and value when the value differs from the last one printed for key.
    static func note(_ key: String, _ value: String) {
        guard on, last[key] != value else { return }
        last[key] = value
        FileHandle.standardError.write(Data("check: \(key): \(value)\n".utf8))
    }
}
