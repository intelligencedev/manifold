import AppKit
import SafariServices

@main
@MainActor
struct Companion {
    static let extensionID = "dev.manifold.browserprobe.extension"

    static func main() {
        let args = CommandLine.arguments.filter { !$0.hasPrefix("-psn_") }
        if args.count == 1 {
            let app = NSApplication.shared
            let ui = PairingWindow()
            app.setActivationPolicy(.regular)
            app.delegate = ui
            withExtendedLifetime(ui) { app.run() }
            return
        }
        Task {
            if args == [args[0], "--session"] {
                guard let line = readLine(), line.utf8.count <= 128 else { exit(1) }
                let parts = line.components(separatedBy: " ")
                guard parts.count == 3, parts[1].range(of: #"^[a-f0-9]{64}$"#, options: .regularExpression) != nil,
                      let box = try? Mailbox.shared() else { exit(1) }
                if parts[0] == "grant" {
                    guard (try? box.grantCounts(code: parts[2], token: parts[1])) == true else { exit(1) }
                    print("granted")
                } else {
                    guard let seq = Int(parts[2]),
                          let request = try? box.countRequest(parts[0], token: parts[1], sequence: seq) else { exit(1) }
                    defer { box.clear(request.id) }
                    let value = await test(command: request)
                    guard value.hasPrefix("count ") else { box.clear(request.id); exit(1) }
                    print(value)
                }
                exit(0)
            }
            let profile = args.count == 3 && args[1] == "--lab-health" ? UUID(uuidString: args[2]) : nil
            guard profile != nil || (args.count == 2 && ["--status","--test-pairing"].contains(args[1]))
                else { print("invalid_arguments"); exit(2) }
            let result = await test(statusOnly: args[1] == "--status", profile: profile)
            print(result)
            exit(result == "ok" || result == "ok_pull" || result == "extension_enabled group_available" ? 0 : 1)
        }
        RunLoop.main.run()
    }

    static func test(statusOnly: Bool = false, profile: UUID? = nil, command: Mailbox.Envelope? = nil) async -> String {
        guard !NSRunningApplication.runningApplications(withBundleIdentifier: "com.apple.Safari").isEmpty
        else { return "needs_connection browser_closed" }
        guard let box = try? Mailbox.shared() else { return "needs_connection group_unavailable" }
        do {
            let state = try await SFSafariExtensionManager.stateOfSafariExtension(withIdentifier: extensionID)
            guard state.isEnabled else { return "needs_connection extension_disabled" }
        } catch { return "needs_connection extension_unavailable" }
        if statusOnly { return "extension_enabled group_available" }

        try? box.prune()
        guard let request = command ?? (try? box.pairedRequest(for: profile)) else { return "needs_connection unpaired_or_wrong_profile" }
        defer { box.clear(request.id) }
        var failure: String?
        let dispatch = Task { @MainActor in
            do { try await SFSafariApplication.dispatchMessage(withName: "health",
                toExtensionWithIdentifier: extensionID, userInfo: ["id": request.id.uuidString])
            } catch { failure = "dispatch failed (\((error as NSError).code))" }
        }
        defer { dispatch.cancel() }
        for _ in 0..<50 {
            if box.received(request) {
                if command != nil {
                    guard let count = try? box.result(request) else { return "denied" }
                    return "count \(count)"
                }
                return box.usedPull(request) ? "ok_pull" : "ok"
            }
            try? await Task.sleep(nanoseconds: 100_000_000)
        }
        return failure ?? "No reply. Open the paired popup and retry."
    }
}

@MainActor
final class PairingWindow: NSObject, NSApplicationDelegate {
    private let window = NSWindow(contentRect: NSRect(x:0,y:0,width:580,height:320),
        styleMask:[.titled,.closable,.miniaturizable], backing:.buffered, defer:false)
    private let headline = NSTextField(labelWithString:"Safari profile pairing")
    private let detail = NSTextField(wrappingLabelWithString:"")
    private let result = NSTextField(labelWithString:"")
    private lazy var issue = NSButton(title:"New code",target:self,action:#selector(invite))
    private lazy var check = NSButton(title:"Test connection",target:self,action:#selector(test))
    private lazy var permit = NSButton(title:"Share counts…",target:self,action:#selector(share))
    private var permissionUntil = Date.distantPast
    private lazy var revoke = NSButton(title:"Revoke",target:self,action:#selector(forget))
    private let box = try? Mailbox.shared()
    private var until = Date.distantPast
    private var generation: UUID?
    private var testing = false

    func applicationDidFinishLaunching(_ notification: Notification) {
        window.title = "ManifoldProbe • Safari"
        window.isReleasedWhenClosed = false
        headline.font = .monospacedSystemFont(ofSize:24,weight:.semibold)
        detail.alignment = .center
        result.alignment = .center
        let buttons = NSStackView(views:[issue,check,permit,revoke])
        let stack = NSStackView(views:[headline,detail,buttons,result])
        stack.orientation = .vertical
        stack.spacing = 18
        stack.translatesAutoresizingMaskIntoConstraints = false
        let view = window.contentView!
        view.addSubview(stack)
        NSLayoutConstraint.activate([stack.centerXAnchor.constraint(equalTo:view.centerXAnchor),
            stack.centerYAnchor.constraint(equalTo:view.centerYAnchor),detail.widthAnchor.constraint(equalToConstant:415)])
        window.center()
        window.makeKeyAndOrderFront(nil)
        NSApp.activate()
        refresh()
        Timer.scheduledTimer(withTimeInterval:0.5,repeats:true) { _ in
            Task { @MainActor in self.refresh() }
        }
    }
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }
    func refresh() {
        do {
            guard let box else { throw Mailbox.Failure.refused }
            let current = try box.binding()
            if current?.generation != generation {
                generation = current?.generation
                permissionUntil = .distantPast
                until = .distantPast
                result.stringValue = ""
            }
            issue.isEnabled = current == nil
            permit.isEnabled = current != nil && !testing
            check.isEnabled = current != nil && !testing && permissionUntil <= Date()
            revoke.isEnabled = current != nil || until > Date()
            if current != nil && permissionUntil > Date() {
                detail.stringValue = "Enter this code in the intended Manifold chat within 90 seconds. Share only normal tab and window counts for one run, up to five minutes. Revoke ends access."
            } else if current != nil {
                headline.stringValue = "Profile paired"
                detail.stringValue = "Test sends a five-second challenge. Only the paired Safari profile can acknowledge it."
            } else if until > Date() {
                detail.stringValue = "Enter this code in the Manifold Safari popup in one normal profile. Expires in \(Int(ceil(until.timeIntervalSinceNow))) seconds."
            } else {
                headline.stringValue = "No profile paired"
                detail.stringValue = "Enable the Manifold Safari probe in a named profile. Request a code to pair. No website access."
            }
        } catch {
            headline.stringValue = "App Group unavailable"
            detail.stringValue = "Check the signature and App Group on both bundles."
            for button in [issue,check,permit,revoke] { button.isEnabled = false }
        }
    }
    @objc func share() {
        guard let code = try? box?.inviteCounts() else { result.stringValue = "Could not issue access"; return }
        permissionUntil = Date().addingTimeInterval(90)
        headline.stringValue = code
        result.stringValue = ""
        refresh()
    }
    @objc func invite() {
        guard let code = try? box?.invite() else { result.stringValue = "Could not issue code"; return }
        headline.stringValue = code
        until = Date().addingTimeInterval(180)
        result.stringValue = ""
        refresh()
    }
    @objc func forget() {
        do {
            try box?.revoke()
            until = .distantPast
            refresh()
            result.stringValue = "Pairing and code revoked"
        } catch { result.stringValue = "Revocation failed" }
    }
    @objc func test() {
        testing = true
        let original = generation
        result.stringValue = "Waiting for Safari…"
        refresh()
        Task {
            let status = await Companion.test()
            testing = false
            refresh()
            if original == generation {
                result.stringValue = status == "ok" ? "Verified • native push" : status == "ok_pull" ? "Verified • profile pull" : status
            }
        }
    }
}
