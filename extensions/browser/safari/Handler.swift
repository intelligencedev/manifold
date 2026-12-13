import SafariServices

@objc(ManifoldProbeHandler)
final class Handler: NSObject, NSExtensionRequestHandling {
    func beginRequest(with context: NSExtensionContext) {
        let info = (context.inputItems.first as? NSExtensionItem)?.userInfo
        var reply = [String:String]()
        var status = "needs_connection"
        if let message = info?[SFExtensionMessageKey] as? [String: Any],
           let type = message["type"] as? String,
           let raw = message["id"] as? String, let id = UUID(uuidString: raw),
           message["private"] as? Bool == false {
            if let profile = info?[SFExtensionProfileKey] as? UUID {
                do {
                    let box = try Mailbox.shared()
                    switch type {
                    case "health", "pulled":
                        if let action = try box.operation(id, profile: profile) {
                            reply["operation"] = action
                            status = "command"
                            break
                        }
                        try box.acknowledge(id, profile: profile, isPrivate: false, pulled: type == "pulled")
                        status = "ok"
                    case "count":
                        guard let count = message["count"] as? Int else { break }
                        try box.acknowledge(id, profile: profile, isPrivate: false, count: count)
                        status = "ok"
                    case "pending":
                        status = try box.profileStatus(profile)
                        if let pending = try box.pending(for: profile) { reply["challenge"] = pending.uuidString }
                    case "profile":
                        status = try box.profileStatus(profile)
                    case "pair":
                        if let code = message["code"] as? String,
                           try box.accept(code, profile: profile, isPrivate: false) {
                            status = "paired"
                        } else { status = "refused" }
                    default: break
                    }
                } catch { if type != "health" { status = "group_unavailable" } }
            } else if type != "health" { status = "missing_profile" }
        }
        let response = NSExtensionItem()
        reply["status"] = status
        response.userInfo = [SFExtensionMessageKey: reply]
        context.completeRequest(returningItems: [response])
    }
}
