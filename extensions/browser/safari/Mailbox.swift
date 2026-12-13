import Foundation
import Darwin
import CryptoKit
import Security

// Health and aggregate counts only. The App Group (not an agent workspace) is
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
        var binding: UUID?
        var pulled: Bool?
        var operation: String?
        var grant: Data?
        var count: Int?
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

    func start(profile: UUID, binding: UUID? = nil, operation: String? = nil, grant: Data? = nil) throws -> Envelope {
        let message = Envelope(id: UUID(), profile: profile, expires: now().addingTimeInterval(5), sequence: 1, binding: binding, operation: operation, grant: grant)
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

    func acknowledge(_ id: UUID, profile: UUID?, isPrivate: Bool?, pulled: Bool = false, count: Int? = nil) throws {
        guard let profile, isPrivate == false else { throw Failure.refused }
        let (message, key) = try read(id, "request", 1)
        guard message.profile == profile else { throw Failure.refused }
        if let binding = message.binding { try checkBinding(profile, binding) }
        if message.operation != nil {
            guard let count, (0...100000).contains(count), try authorized(message) else { throw Failure.refused }
        } else if count != nil { throw Failure.refused }
        let dir = directory(id)
        // Atomic single winner even when two handlers receive the same wake.
        try FileManager.default.createDirectory(at: dir.appendingPathComponent("claimed"),
                                               withIntermediateDirectories: false)
        var ack = message
        ack.sequence = 2
        ack.count = count
        if pulled { ack.pulled = true }
        try save(ack, key, as: "ack")
    }

    func received(_ request: Envelope) -> Bool {
        guard let (answer, _) = try? read(request.id, "ack", 2) else { return false }
        var expected = request
        expected.sequence = 2
        expected.pulled = answer.pulled
        if request.operation != nil {
            guard let count = answer.count, (0...100000).contains(count),
                  (try? authorized(request)) == true else { return false }
            expected.count = count
        }
        if let binding = request.binding, (try? checkBinding(request.profile, binding)) == nil { return false }
        return answer == expected
    }

    func usedPull(_ request: Envelope) -> Bool {
        (try? read(request.id, "ack", 2).0.pulled) == true
    }

    func pending(for profile: UUID) throws -> UUID? {
        guard let current = try binding(), current.profile == profile else { return nil }
        for file in try FileManager.default.contentsOfDirectory(at: root, includingPropertiesForKeys: nil) {
            guard let id = UUID(uuidString: file.lastPathComponent),
                  let (request, _) = try? read(id, "request", 1),
                  request.binding == current.generation, request.profile == profile,
                  request.expires.timeIntervalSince(now()) <= 4,
                  !FileManager.default.fileExists(atPath: file.appendingPathComponent("claimed").path)
            else { continue }
            return id
        }
        return nil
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

extension Mailbox {
    struct Binding: Codable, Equatable {
        let profile: UUID
        let generation: UUID
    }
    private struct Invitation: Codable {
        let digest: Data
        let expires: Date
        var remaining: Int
    }
    private struct State: Codable {
        var invitation: Invitation?
        var binding: Binding?
        var permission: Invitation?
        var access: Data?
        var until: Date?
        var sequence: Int?
    }

    // Serialize changes across Safari processes and the companion. Never replace a live binding.
    private func transaction<T>(_ body: (inout State) throws -> T) throws -> T {
        let lock = open(root.appendingPathComponent("profile.lock").path,
                        O_RDWR | O_CREAT | O_NOFOLLOW | O_CLOEXEC, 0o600)
        guard lock >= 0 else { throw Failure.refused }
        defer { close(lock) }
        guard flock(lock, LOCK_EX) == 0 else { throw Failure.refused }
        let file = root.appendingPathComponent("profile.json")
        let original: Data?
        do { original = try Data(contentsOf: file) }
        catch CocoaError.fileReadNoSuchFile { original = nil }
        var state = try original.map { try JSONDecoder().decode(State.self, from: $0) } ?? State()
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        let result = try body(&state)
        let updated = try encoder.encode(state)
        if updated != original { try updated.write(to: file, options: .atomic) }
        return result
    }

    func binding() throws -> Binding? { try transaction { $0.binding } }
    func revoke() throws { try transaction { $0 = State() } }

    // One outstanding grant per pairing. A new invitation invalidates earlier runs.
    func inviteCounts() throws -> String {
        try transaction { state in
            guard state.binding != nil else { throw Failure.refused }
            let code = String(Int.random(in: 10000000...99999999))
            state.access = nil
            state.permission = Invitation(digest: digest(code), expires: now().addingTimeInterval(90), remaining: 5)
            return code
        }
    }

    private func digest(_ token: String) -> Data { Data(SHA256.hash(data: Data(token.utf8))) }

    func grantCounts(code: String, token: String) throws -> Bool {
        try transaction { state in
            guard state.binding != nil, token.utf8.count == 64, var invite = state.permission else { return false }
            state.permission = nil
            let ttl = invite.expires.timeIntervalSince(now())
            guard ttl > 0, ttl <= 90 else { return false }
            guard digest(code) == invite.digest else {
                invite.remaining -= 1
                if invite.remaining > 0 { state.permission = invite }
                return false
            }
            state.access = digest(token)
            state.until = now().addingTimeInterval(300)
            state.sequence = 0
            return true
        }
    }

    func countRequest(_ operation: String, token: String, sequence: Int) throws -> Envelope {
        let key = digest(token)
        let binding = try transaction { state -> Binding in
            guard ["safari_count_tabs", "safari_count_windows"].contains(operation),
                  let current = state.binding, state.access == key,
                  let left = state.until?.timeIntervalSince(now()), left > 0, left <= 300,
                  let last = state.sequence, sequence > last, sequence <= 16 else { throw Failure.refused }
            state.sequence = sequence
            return current
        }
        return try start(profile: binding.profile, binding: binding.generation, operation: operation, grant: key)
    }

    private func authorized(_ request: Envelope) throws -> Bool {
        try transaction { state in
            guard let key = request.grant, let until = state.until, let binding = state.binding else { return false }
            return state.access == key && binding.generation == request.binding && binding.profile == request.profile
                && until > now() && until.timeIntervalSince(now()) <= 300
        }
    }

    func operation(_ id: UUID, profile: UUID) throws -> String? {
        let (request, _) = try read(id, "request", 1)
        guard request.operation != nil else { return nil }
        guard request.profile == profile, try authorized(request),
              !FileManager.default.fileExists(atPath: directory(id).appendingPathComponent("claimed").path)
        else { throw Failure.refused }
        return request.operation
    }

    func result(_ request: Envelope) throws -> Int {
        guard let count = try read(request.id, "ack", 2).0.count, received(request) else { throw Failure.refused }
        return count
    }

    func invite() throws -> String {
        try transaction { state in
            guard state.binding == nil else { throw Failure.refused }
            let code = String(Int.random(in: 10000000...99999999))
            state.invitation = Invitation(digest: Data(SHA256.hash(data: Data(code.utf8))),
                                          expires: now().addingTimeInterval(180), remaining: 5)
            return code
        }
    }

    func accept(_ code: String, profile: UUID?, isPrivate: Bool?) throws -> Bool {
        guard let profile, isPrivate == false, code.utf8.count == 8,
              code.utf8.allSatisfy({ (48...57).contains($0) }) else { return false }
        return try transaction { state in
            guard state.binding == nil, var invite = state.invitation else { return false }
            let ttl = invite.expires.timeIntervalSince(now())
            state.invitation = nil
            guard ttl > 0, ttl <= 180 else { return false }
            guard Data(SHA256.hash(data: Data(code.utf8))) == invite.digest else {
                invite.remaining -= 1
                if invite.remaining > 0 { state.invitation = invite }
                return false
            }
            state.binding = Binding(profile: profile, generation: UUID())
            return true
        }
    }

    private func checkBinding(_ profile: UUID, _ generation: UUID) throws {
        guard try binding() == Binding(profile: profile, generation: generation) else { throw Failure.refused }
    }
    func pairedRequest(for profile: UUID? = nil) throws -> Envelope {
        guard let current = try binding(), profile == nil || profile == current.profile else { throw Failure.refused }
        return try start(profile: current.profile, binding: current.generation)
    }
    func profileStatus(_ profile: UUID) throws -> String {
        guard let current = try binding() else { return "unpaired" }
        return current.profile == profile ? "paired" : "other_profile"
    }
}
