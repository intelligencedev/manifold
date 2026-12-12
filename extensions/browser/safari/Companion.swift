import AppKit
import SafariServices

@main
struct Companion {
    static let extensionID = "dev.manifold.browserprobe.extension"

    @MainActor static func main() async {
        let args = CommandLine.arguments
        guard args.count > 1 else { return } // LaunchServices registration only
        let statusOnly = args.count == 2 && args[1] == "--status"
        let profile = args.count == 3 && args[1] == "--lab-health" ? UUID(uuidString: args[2]) : nil
        guard statusOnly || profile != nil else { print("invalid_arguments"); return }
        guard !NSRunningApplication.runningApplications(withBundleIdentifier: "com.apple.Safari").isEmpty
        else { print("needs_connection browser_closed"); return }
        guard let box = try? Mailbox.shared() else { print("needs_connection group_unavailable"); return }
        do {
            let state = try await SFSafariExtensionManager.stateOfSafariExtension(withIdentifier: extensionID)
            guard state.isEnabled else { print("needs_connection extension_disabled"); return }
        } catch { print("needs_connection extension_unavailable"); return }
        guard let profile else { print("extension_enabled group_available"); return }

        try? box.prune()
        guard let request = try? box.start(profile: profile) else { print("needs_connection mailbox_write"); return }
        defer { box.clear(request.id) }
        let dispatch = Task { @MainActor in
            do {
                try await SFSafariApplication.dispatchMessage(withName: "health",
                    toExtensionWithIdentifier: extensionID, userInfo: ["id": request.id.uuidString])
            } catch { print("dispatch_failed") }
        }
        defer { dispatch.cancel() }
        for _ in 0..<50 {
            if box.received(request) { print("ok"); return }
            try? await Task.sleep(nanoseconds: 100_000_000)
        }
        print("needs_connection no_matching_ack")
    }
}
