// Signed test process only. No Safari APIs, shared container or real profile.
import Foundation

@main
struct BrokerFixture {
    static func main() throws {
        let mode = Array(CommandLine.arguments.dropFirst())
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: false)
        defer { try? FileManager.default.removeItem(at: root) }
        let box = Mailbox(root: root)
        let profile = UUID()
        guard try box.accept(box.invite(), profile: profile, isPrivate: false) else { throw Mailbox.Failure.refused }
        if mode == ["--session"] {
            guard let line = readLine() else { exit(2) }
            let parts = line.components(separatedBy:" ")
            guard parts.count == 3, parts[0] == "safari_count_tabs", parts[2] == "1",
                  try box.grantCounts(code: box.inviteCounts(), token: parts[1]) else { exit(2) }
            let request = try box.countRequest(parts[0],token:parts[1],sequence:1)
            guard try box.operation(request.id,profile:profile) == parts[0] else { exit(2) }
            try box.acknowledge(request.id,profile:profile,isPrivate:false,count:3)
            print("count \(try box.result(request))")
            return
        }
        guard mode == ["--test-pairing"] else { exit(2) }
        let request = try box.pairedRequest()
        try box.acknowledge(request.id, profile: profile, isPrivate: false)
        guard box.received(request) else { throw Mailbox.Failure.refused }
        try box.revoke()
        guard !box.received(request) else { throw Mailbox.Failure.refused }
        print("ok")
    }
}
