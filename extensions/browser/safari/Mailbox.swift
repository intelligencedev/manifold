import Foundation
import CryptoKit
import Security

// Synthetic health receipts only. The App Group (not an agent workspace) is
// the trust boundary. No cookies, site data, or durable pairing credentials.
struct Mailbox {
    let root: URL
    var now: () -> Date = Date.init

    enum Failure: Error { case refused }
    struct Envelope: Codable, Equatable {
        let id: UUID
        let profile: UUID
        let expires: Date
        var sequence: Int
    }

    // macOS verifies the prefix against the signing team. Never try another
    // group's container or a shared temp directory when provisioning is absent.
    static func authorizedGroup(_ groups: [String]) throws -> String {
        guard groups.count == 1, let group = groups.first,
              group.range(of: #"^[A-Z0-9]{10}\.dev\.manifold\.browserprobe$"#,
                          options: .regularExpression) != nil else { throw Failure.refused }
        return group
    }

    static func shared() throws -> Mailbox {
        guard let task = SecTaskCreateFromSelf(nil),
              let groups = SecTaskCopyValueForEntitlement(
                task, "com.apple.security.application-groups" as CFString, nil
              ) as? [String] else { throw Failure.refused }
        let group = try authorizedGroup(groups)
        guard let dir = FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: group)
        else { throw Failure.refused }
        let root = dir.appendingPathComponent("HealthV1", isDirectory: true)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true,
                                               attributes: [.posixPermissions: 0o700])
        return Mailbox(root: root)
    }

    private func directory(_ id: UUID) -> URL { root.appendingPathComponent(id.uuidString) }

    private func save(_ envelope: Envelope, _ key: SymmetricKey, as name: String) throws {
        let sealed = try AES.GCM.seal(JSONEncoder().encode(envelope), using: key)
        guard let data = sealed.combined else { throw Failure.refused }
        let dir = directory(envelope.id)
        let tmp = dir.appendingPathComponent(UUID().uuidString)
        try data.write(to: tmp, options: .withoutOverwriting)
        defer { try? FileManager.default.removeItem(at: tmp) }
        try FileManager.default.moveItem(at: tmp, to: dir.appendingPathComponent(name))
    }

    private func read(_ id: UUID, _ name: String, _ seq: Int) throws -> (Envelope, SymmetricKey) {
        let dir = directory(id)
        let bytes = try Data(contentsOf: dir.appendingPathComponent("key"))
        let data = try Data(contentsOf: dir.appendingPathComponent(name))
        guard bytes.count == 32, data.count <= 1024 else { throw Failure.refused }
        let key = SymmetricKey(data: bytes)
        let clear = try AES.GCM.open(AES.GCM.SealedBox(combined: data), using: key)
        let message = try JSONDecoder().decode(Envelope.self, from: clear)
        guard message.id == id, message.sequence == seq,
              message.expires > now(), message.expires.timeIntervalSince(now()) <= 6
        else { throw Failure.refused }
        return (message, key)
    }

    func start(profile: UUID) throws -> Envelope {
        let message = Envelope(id: UUID(), profile: profile, expires: now().addingTimeInterval(5), sequence: 1)
        let dir = directory(message.id)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: false,
                                               attributes: [.posixPermissions: 0o700])
        do {
            let key = SymmetricKey(size: .bits256)
            try key.withUnsafeBytes { try Data($0).write(to: dir.appendingPathComponent("key"), options: .withoutOverwriting) }
            try save(message, key, as: "request")
            return message
        } catch {
            clear(message.id)
            throw error
        }
    }

    func acknowledge(_ id: UUID, profile: UUID?, isPrivate: Bool?) throws {
        guard let profile, isPrivate == false else { throw Failure.refused }
        let (message, key) = try read(id, "request", 1)
        guard message.profile == profile else { throw Failure.refused }
        let dir = directory(id)
        // Atomic single winner even when two handlers receive the same wake.
        try FileManager.default.createDirectory(at: dir.appendingPathComponent("claimed"),
                                               withIntermediateDirectories: false)
        var ack = message
        ack.sequence = 2
        try save(ack, key, as: "ack")
    }

    func received(_ request: Envelope) -> Bool {
        guard let (answer, _) = try? read(request.id, "ack", 2) else { return false }
        var expected = request
        expected.sequence = 2
        return answer == expected
    }

    func clear(_ id: UUID) { try? FileManager.default.removeItem(at: directory(id)) }

    func prune() throws {
        let dirs = try FileManager.default.contentsOfDirectory(at: root, includingPropertiesForKeys: [.creationDateKey])
        for url in dirs {
            guard let id = UUID(uuidString: url.lastPathComponent),
                  let created = try? url.resourceValues(forKeys: [.creationDateKey]).creationDate,
                  now().timeIntervalSince(created) > 60 else { continue }
            clear(id)
        }
    }
}
