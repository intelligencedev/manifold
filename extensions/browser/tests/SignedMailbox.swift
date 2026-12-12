// Signed integration fixture. No Safari launch, real profile IDs or website access.
import SafariServices

private final class SyntheticRequest: NSExtensionContext {
    private let item = NSExtensionItem()
    private(set) var status: String?
    override var inputItems: [Any] { [item] }

    func deliver(id: UUID, profile: UUID?, isPrivate: Bool?) -> String? {
        var message: [String: Any] = ["type": "health", "id": id.uuidString]
        if let isPrivate { message["private"] = isPrivate }
        var info: [String: Any] = [SFExtensionMessageKey: message]
        if let profile { info[SFExtensionProfileKey] = profile }
        item.userInfo = info
        Handler().beginRequest(with: self)
        return status
    }

    override func completeRequest(returningItems items: [Any]?,
                                  completionHandler: (@Sendable (Bool) -> Void)? = nil) {
        let response = items?.first as? NSExtensionItem
        status = (response?.userInfo?[SFExtensionMessageKey] as? [String: String])?["status"]
        completionHandler?(false)
    }
}

@main
struct SignedMailbox {
    static func main() {
        do { try run() } catch {
            print("Signed mailbox check failed")
            exit(1)
        }
    }

    private static func run() throws {
        let args = CommandLine.arguments
        let box = try Mailbox.shared()
        if args.count == 2 && args[1] == "start" {
            let request = try box.start(profile: UUID())
            defer { box.clear(request.id) }
            print(request.id.uuidString, request.profile.uuidString)
            fflush(stdout)
            guard readLine() == "check", box.received(request) else { throw Mailbox.Failure.refused }
            print("PASS signed shared container and matching acknowledgement")
            return
        }
        guard args.count == 4, args[1] == "respond", let id = UUID(uuidString: args[2]),
              let profile = UUID(uuidString: args[3]) else { throw Mailbox.Failure.refused }
        func check(_ candidate: UUID?, _ priv: Bool?, _ expected: String) throws {
            guard SyntheticRequest().deliver(id: id, profile: candidate, isPrivate: priv) == expected
            else { throw Mailbox.Failure.refused }
        }
        try check(nil, false, "needs_connection")
        try check(UUID(), false, "needs_connection")
        try check(profile, true, "needs_connection")
        try check(profile, nil, "needs_connection")
        try check(profile, false, "ok")
        try check(profile, false, "needs_connection")
        print("PASS signed handler accepted matching profile once and rejected missing, wrong, private and replayed requests")
    }
}
