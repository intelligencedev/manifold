// Compile only on developer machines. Lab operators start this in a disposable
// macOS session, then select the sentinel editor during the arming delay.
// No screen capture, key taps, UI activation, application names or pasteboard reads.
import AppKit

@main
@MainActor
final class FocusMonitor: NSObject {
    private var interrupted = false
    private var start = ProcessInfo.processInfo.systemUptime

    @objc private func event(_ note: Notification) {
        let space = note.name == NSWorkspace.activeSpaceDidChangeNotification
        fail(space ? "space" : "activation")
    }

    private func fail(_ kind: String) {
        interrupted = true
        let elapsed = Int((ProcessInfo.processInfo.systemUptime - start) * 1000)
        print("event=\(kind) elapsed_ms=\(elapsed)")
    }

    static func main() {
        guard CommandLine.arguments == [CommandLine.arguments[0], "--isolated-lab"],
              ProcessInfo.processInfo.environment["MANIFOLD_DISPOSABLE_SESSION"] == "1" else { exit(2) }
        let monitor = FocusMonitor()
        let workspace = NSWorkspace.shared
        let center = workspace.notificationCenter
        RunLoop.current.run(until: Date(timeIntervalSinceNow: 10))
        monitor.start = ProcessInfo.processInfo.systemUptime
        for name in [NSWorkspace.didActivateApplicationNotification,
                     NSWorkspace.didDeactivateApplicationNotification,
                     NSWorkspace.activeSpaceDidChangeNotification] {
            center.addObserver(monitor, selector: #selector(event(_:)), name: name, object: nil)
        }
        guard let app = workspace.frontmostApplication else { exit(2) }
        let changes = NSPasteboard.general.changeCount
        print("armed=true")
        fflush(stdout)
        while ProcessInfo.processInfo.systemUptime - monitor.start < 90 {
            RunLoop.current.run(until: Date(timeIntervalSinceNow: 0.05))
            if workspace.frontmostApplication != app || NSPasteboard.general.changeCount != changes {
                monitor.fail("frontmost_or_clipboard")
                break
            }
        }
        center.removeObserver(monitor)
        print("interrupted=\(monitor.interrupted)")
        exit(monitor.interrupted ? 1 : 0)
    }
}
