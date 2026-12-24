import Foundation
import Network

// NetworkPath says whether the Mac has a network. Tests use one they switch.
@MainActor
public protocol NetworkPath: AnyObject {
    // online reports whether there is a network now.
    func online() async -> Bool
    // onReturn hears the network come back after it was gone.
    var onReturn: (@MainActor () -> Void)? { get set }
}

// SystemNetworkPath reads the system's own network path, which sends nothing.
@MainActor
public final class SystemNetworkPath: NetworkPath {
    // onReturn hears the network come back after it was gone.
    public var onReturn: (@MainActor () -> Void)?
    // monitor hears each change of the path.
    private let monitor = NWPathMonitor()
    // up is the last state heard, nil before the first.
    private var up: Bool?

    // init starts listening for changes.
    public init() {
        monitor.pathUpdateHandler = { [weak self] path in
            let up = Self.usable(path)
            Task { @MainActor in self?.heard(up) }
        }
        monitor.start(queue: DispatchQueue(label: "com.dcadolph.whotoask.network"))
    }

    // deinit stops listening.
    deinit {
        monitor.cancel()
    }

    // online asks a fresh monitor, whose first answer is the path as it is now. The one listening
    // for changes may still hold the path from before the Mac slept.
    public func online() async -> Bool {
        for await path in NWPathMonitor() {
            return Self.usable(path)
        }
        return true
    }

    // heard keeps the newest state and tells onReturn when the network came back.
    private func heard(_ now: Bool) {
        let returned = up == false && now
        up = now
        if returned { onReturn?() }
    }

    // usable reports whether path leads anywhere. A path that comes up on demand counts.
    nonisolated private static func usable(_ path: NWPath) -> Bool {
        path.status != .unsatisfied
    }
}
