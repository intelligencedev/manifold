import Foundation

@main
struct MailboxTests {
    static func main() throws {
        let expected = "A123456789.dev.manifold.browserprobe"
        let actual = try Mailbox.authorizedGroup([expected])
        precondition(actual == expected)
        for groups in [[], [expected, expected], ["group.dev.manifold.browserprobe"],
                       ["$(DEVELOPMENT_TEAM).dev.manifold.browserprobe"], [expected + ".other"]] {
            precondition((try? Mailbox.authorizedGroup(groups)) == nil)
        }
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: false)
        defer { try? FileManager.default.removeItem(at: root) }
        var box = Mailbox(root: root)
        let profile = UUID()
        let first = try box.start(profile: profile)
        func reject(_ p: UUID?, _ flag: Bool?) {
            do {
                try box.acknowledge(first.id, profile: p, isPrivate: flag)
                fatalError("accepted invalid wake")
            } catch {}
        }
        reject(nil, false)
        reject(UUID(), false)
        reject(profile, true)
        reject(profile, nil)
        precondition(!box.received(first))
        try box.acknowledge(first.id, profile: profile, isPrivate: false)
        precondition(box.received(first))
        reject(profile, false)
        let second = try box.start(profile: profile)
        func path(_ envelope: Mailbox.Envelope, _ name: String) -> URL {
            root.appendingPathComponent(envelope.id.uuidString).appendingPathComponent(name)
        }
        try FileManager.default.copyItem(at: path(first, "ack"), to: path(second, "ack"))
        precondition(!box.received(second))
        box.clear(first.id)
        reject(profile, false)
        let future = Date().addingTimeInterval(120)
        box.now = { future }
        do {
            try box.acknowledge(second.id, profile: profile, isPrivate: false)
            fatalError("accepted expired wake")
        } catch {}
        try box.prune()
        let files = try FileManager.default.contentsOfDirectory(atPath: root.path)
        precondition(files.isEmpty)
        print("PASS single use, profile, private, unknown, stale, copied ack, timeout and cleanup")
    }
}
