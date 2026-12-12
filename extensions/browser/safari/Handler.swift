import SafariServices

@objc(ManifoldProbeHandler)
final class Handler: NSObject, NSExtensionRequestHandling {
    func beginRequest(with context: NSExtensionContext) {
        let info = (context.inputItems.first as? NSExtensionItem)?.userInfo
        var status = "needs_connection"
        if let message = info?[SFExtensionMessageKey] as? [String: Any],
           message["type"] as? String == "health",
           let raw = message["id"] as? String, let id = UUID(uuidString: raw),
           let profile = info?[SFExtensionProfileKey] as? UUID {
            do {
                try Mailbox.shared().acknowledge(id, profile: profile, isPrivate: message["private"] as? Bool)
                status = "ok"
            } catch { /* Never accept an unbound or repeated wake. */ }
        }
        let response = NSExtensionItem()
        response.userInfo = [SFExtensionMessageKey: ["status": status]]
        context.completeRequest(returningItems: [response])
    }
}
