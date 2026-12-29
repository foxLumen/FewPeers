import Foundation

typealias Packet = [String: Any]

// All writes run in order. Reading is separate so a long preview or a large
// attachment cannot deadlock the user interface when the helper emits data.
final class CorePipe {
    private let helper = Process()
    private let input = Pipe()
    private let output = Pipe()
    private let sendQueue = DispatchQueue(label: "app.fewpeers.helper.send")
    private let readQueue = DispatchQueue(label: "app.fewpeers.helper.read")
    private var closed = false
    private var failed = false
    var received: ((Packet) -> Void)?

    func start() throws {
        let env = ProcessInfo.processInfo.environment
        guard let path = env["FEWPEERS_TEST_DIR"], !path.isEmpty,
              let home = env["HOME"], !home.isEmpty,
              let executable = Bundle.main.executableURL?.deletingLastPathComponent()
                .appendingPathComponent("PipeTests") else { throw CocoaError(.fileNoSuchFile) }
        helper.executableURL = executable
        helper.currentDirectoryURL = URL(fileURLWithPath: path, isDirectory: true)
        helper.environment = ["HOME": home, "CFFIXED_USER_HOME": home, "TMPDIR": home,
                              "FEWPEERS_TEST_DIR": path, "FEWPEERS_TEST_SQLITE": "1",
                              "LANG": "en_US.UTF-8", "PATH": "/usr/bin:/bin"]
        helper.arguments = ["-test.run=^TestDesktopFixture$"]
        helper.standardInput = input
        helper.standardOutput = output
        helper.standardError = FileHandle.nullDevice
        try helper.run()
        input.fileHandleForReading.closeFile()
        output.fileHandleForWriting.closeFile()
        readQueue.async { [weak self] in self?.read() }
    }

    func send(_ packet: Packet) {
        guard !closed && !failed else { return }
        sendQueue.async { [weak self] in
            guard let self else { return }
            do {
                var data = try JSONSerialization.data(withJSONObject: packet)
                if data.count > 3_900_000 {
                    let message = ["id": packet["id"] as? String ?? "", "error": "资料过长，请精简后再试。"]
                    DispatchQueue.main.async { self.received?(message) }
                    return
                }
                data.append(10)
                try self.input.fileHandleForWriting.write(contentsOf: data)
            } catch {
                self.disconnect()
            }
        }
    }

    private func read() {
        var remainder = Data()
        while true {
            let bytes = output.fileHandleForReading.availableData
            if bytes.isEmpty { break }
            var start = bytes.startIndex
            for index in bytes.indices where bytes[index] == 10 {
                remainder.append(bytes[start..<index])
                if !remainder.isEmpty, let value = try? JSONSerialization.jsonObject(with: remainder) as? Packet {
                    DispatchQueue.main.async { [weak self] in
                        guard let self, !self.closed else { return }
                        if let event = value["event"] as? Packet, event["kind"] as? String == "fatal" {
                            self.failed = true
                        }
                        self.received?(value)
                    }
                }
                remainder.removeAll(keepingCapacity: false)
                start = index + 1
            }
            remainder.append(bytes[start...])
        }
        disconnect()
    }

    private func disconnect() {
        DispatchQueue.main.async { [weak self] in
            guard let self, !self.closed, !self.failed else { return }
            self.failed = true
            self.received?(["event": ["kind": "fatal", "error": "本地引擎已关闭，请重新打开 FewPeers。"]])
        }
    }

    func finish() {
        guard !closed else { return }
        closed = true
        sendQueue.sync { try? input.fileHandleForWriting.close() }
        let until = Date().addingTimeInterval(2.0)
        while helper.isRunning && Date() < until { Thread.sleep(forTimeInterval: 0.02) }
        if helper.isRunning { helper.terminate() }
    }
}
