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
        try pairing(Mailbox(root: root))
        print("PASS single use, profile, private, unknown, stale, copied ack, timeout and cleanup")
    }

    static func pairing(_ input: Mailbox) throws {
        var box = input
        let a = UUID(), b = UUID()
        let code = try box.invite()
        func expect(_ condition: @autoclosure () throws -> Bool, line: UInt = #line) throws {
            precondition((try? condition()) == true, line: line)
        }
        try expect(!box.accept(code, profile: nil, isPrivate: false))
        try expect(!box.accept(code, profile: a, isPrivate: nil))
        try expect(!box.accept(code, profile: a, isPrivate: true))
        try expect(box.accept(code, profile: a, isPrivate: false))
        try expect(!box.accept(code, profile: b, isPrivate: false))
        try expect(box.profileStatus(a) == "paired")
        let token = String(repeating:"a",count:64)
        let access = try box.inviteCounts()
        try expect(!box.grantCounts(code:"00000000",token:token))
        try expect(box.grantCounts(code:access,token:token))
        try expect(!box.grantCounts(code:access,token:token))
        let action = "safari_count_tabs"
        try expect((try? box.countRequest("open",token:token,sequence:1)) == nil)
        try expect((try? box.countRequest(action,token:"wrong",sequence:1)) == nil)
        let tabs = try box.countRequest(action,token:token,sequence:1)
        defer { box.clear(tabs.id) }
        try expect((try? box.countRequest(action,token:token,sequence:1)) == nil)
        try expect((try? box.operation(tabs.id,profile:b)) == nil)
        try expect(box.operation(tabs.id,profile:a) == action)
        try expect((try? box.acknowledge(tabs.id,profile:a,isPrivate:false)) == nil)
        try expect((try? box.acknowledge(tabs.id,profile:a,isPrivate:true,count:1)) == nil)
        try box.acknowledge(tabs.id,profile:a,isPrivate:false,count:2)
        try expect(box.result(tabs) == 2)
        _ = try box.inviteCounts()
        try expect(!box.received(tabs))
        try expect((try? box.countRequest(action,token:token,sequence:2)) == nil)
        box.clear(tabs.id)
        let freshCounts = try box.inviteCounts()
        try expect(box.grantCounts(code:freshCounts,token:token))
        let start = Date()
        box.now = { start.addingTimeInterval(301) }
        try expect((try? box.countRequest(action,token:token,sequence:2)) == nil)
        box.now = Date.init
        print("PASS count code, scope, sequence, private, invalidation and expiry")
        try expect(box.profileStatus(b) == "other_profile")
        try expect((try? box.invite()) == nil)
        try expect((try? box.pairedRequest(for: b)) == nil)
        let instant = Date()
        box.now = { instant }
        let fallback = try box.pairedRequest()
        try expect(box.pending(for: a) == nil)
        box.now = { instant.addingTimeInterval(2) }
        try expect(box.pending(for: a) == fallback.id)
        try expect(box.pending(for: b) == nil)
        try box.acknowledge(fallback.id, profile: a, isPrivate: false, pulled: true)
        try expect(box.received(fallback) && box.usedPull(fallback))
        try expect(box.pending(for: a) == nil)
        box.clear(fallback.id)
        let request = try box.pairedRequest()
        defer { box.clear(request.id) }
        try expect((try? box.acknowledge(request.id, profile: b, isPrivate: false)) == nil)
        try box.acknowledge(request.id, profile: a, isPrivate: false)
        try expect(box.received(request))
        let pending = try box.pairedRequest()
        defer { box.clear(pending.id) }
        try box.revoke()
        try expect(!box.received(request))
        try expect(!box.accept(code, profile: a, isPrivate: false))
        let replacement = try box.invite()
        try expect(box.accept(replacement, profile: a, isPrivate: false))
        try expect((try? box.acknowledge(pending.id, profile: a, isPrivate: false)) == nil)
        try box.revoke()
        let locked = try box.invite()
        for _ in 0..<5 { try expect(!box.accept("00000000", profile: b, isPrivate: false)) }
        try expect(!box.accept(locked, profile: b, isPrivate: false))
        let expired = try box.invite()
        let future = box.now().addingTimeInterval(181)
        box.now = { future }
        try expect(!box.accept(expired, profile: b, isPrivate: false))
        let fresh = try box.invite()
        try expect(box.accept(fresh, profile: b, isPrivate: false))
        try expect(box.profileStatus(a) == "other_profile")
        try box.revoke()
        print("PASS pair, profile isolation, revocation, stale generation, rate limit, expiry and re-pair")
    }
}
