import AppKit
import PDFKit
import Foundation
import Security

private func require(_ condition: Bool, _ message: String) {
    if !condition { fatalError(message) }
}

private func checkAPIAccounts() throws {
    typealias Record = [String: Any]
    let a = String(repeating: "1a", count: 16)
    let b = String(repeating: "2b", count: 16)
    let legacy: Record = ["route": "deepseek", "key": "legacy-test", "remembered": true]
    func params(_ route: String, _ id: Any, _ key: String, _ remember: Bool = true) -> Record {
        ["route": route, "accountID": id, "key": key, "remembered": remember]
    }
    require(APIKeyChange(legacy)?.slot == "deepseek", "legacy item changed")
    require(APIKeyChange(params("deepseek", "", "test"))?.slot == "deepseek", "empty legacy ID")
    for badID: Any in [a.uppercased(), String(a.dropFirst()), a + "1", a + "\n",
                       String(repeating: "z", count: 32), NSNull(), 0, false] as [Any] {
        require(APIKeyChange(params("deepseek", badID, "")) == nil, "bad ID accepted for deletion")
    }
    require(APIKeyChange(params("codex", a, "test")) == nil, "subscription accepted as API")
    require(APIKeyChange(params("deepseek", a, "bad key")) == nil, "invalid credential")
    require(APIKeyChange(legacy.merging(["accountId": a]) { _, v in v }) == nil, "ambiguous account field")
    require(APIKeyChange(legacy.merging(["remembered": 1]) { _, v in v }) == nil, "non-boolean remember")

    // Fake Security calls verify the exact service scope without touching the login keychain.
    let attr = kSecAttrAccount as String
    var items: [String: Data] = [:]
    var reads = Set<String>()
    var denied = Set<String>()
    func scoped(_ query: Record) {
        require(query[kSecClass as String] as? String == kSecClassGenericPassword as String, "key class")
        require(query[kSecAttrService as String] as? String == "app.fewpeers.desktop.apis", "wrong service")
        require(query[kSecAttrSynchronizable as String] as? Bool == false, "cloud keychain")
    }
    let store = Credentials(copy: { query in
        scoped(query)
        if let slot = query[attr] as? String {
            reads.insert(slot)
            if denied.contains(slot) { return (errSecAuthFailed, nil) }
            return (errSecSuccess, items[slot])
        }
        require(query[kSecReturnAttributes as String] as? Bool == true &&
                query[kSecReturnData as String] == nil, "listing must not return secrets")
        let names = Array(items.keys) + ["codex", "deepseek:", "glm:bad", "glm:" + a + ":bad"]
        return (errSecSuccess, names.map { [attr: $0] })
    }, add: { item in
        scoped(item)
        items[item[attr] as! String] = item[kSecValueData as String] as? Data
        return errSecSuccess
    }, update: { query, changes in
        scoped(query)
        let slot = query[attr] as! String
        guard items[slot] != nil else { return errSecItemNotFound }
        items[slot] = changes[kSecValueData as String] as? Data
        return errSecSuccess
    }, delete: { query in
        scoped(query)
        let slot = query[attr] as! String
        if denied.contains(slot) { return errSecAuthFailed }
        items.removeValue(forKey: slot)
        return errSecSuccess
    })
    for packet in [legacy, params("deepseek", a, "first"), params("deepseek", b, "second"),
                   params("gemini", a, "another"), params("deepseek", a, "updated")] {
        try store.apply(APIKeyChange(packet)!)
    }
    var restored: [String: String] = [:]
    try store.restore { change in
        let roundTrip = APIKeyChange(change.params)!
        require(roundTrip.remembered, "forgotten after restart")
        restored[roundTrip.slot] = roundTrip.key
    }
    require(reads == Set(items.keys), "invalid or missing credential read")
    require(restored == ["deepseek": "legacy-test", "deepseek:" + a: "updated",
                         "deepseek:" + b: "second", "gemini:" + a: "another"], "key collision")
    denied.insert("deepseek:" + a)
    restored.removeAll()
    let partial: Void? = try? store.restore { restored[$0.slot] = $0.key }
    require(partial == nil && Set(restored.keys) == ["deepseek", "deepseek:" + b, "gemini:" + a],
            "unreadable slot hid other accounts or failed silently")
    require((try? store.apply(APIKeyChange(params("deepseek", a, ""))!)) == nil && items.count == 4,
            "failed deletion not reported")
    denied.removeAll()
    try store.apply(APIKeyChange(params("deepseek", a, ""))!)
    try store.apply(APIKeyChange(params("deepseek", b, "temporary", false))!)
    require(Set(items.keys) == ["deepseek", "gemini:" + a], "deleted wrong credential")
}

@main
struct NativeChecks {
    static func main() throws {
        let manager = FileManager.default
        let dir = manager.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        try manager.createDirectory(at: dir, withIntermediateDirectories: false)
        defer { try? manager.removeItem(at: dir) }
        let note = dir.appendingPathComponent("日程.txt")
        try "周一\n拜访团队".write(to: note, atomically: true, encoding: .utf8)
        let material = try Documents.read(note)
        require(material["name"] == "日程.txt" && material["text"] == "周一\n拜访团队", "valid text")
        let pdf = dir.appendingPathComponent("日程.pdf")
        let pages = PDFDocument()
        let renderer = NSMutableData()
        var box = CGRect(x: 0,y: 0,width: 300,height: 400)
        let context = CGContext(consumer: CGDataConsumer(data: renderer)!, mediaBox: &box, nil)!
        context.beginPDFPage(nil)
        let line = CTLineCreateWithAttributedString(NSAttributedString(string: "Simple PDF content"))
        context.textPosition = CGPoint(x: 20, y: 30)
        CTLineDraw(line, context)
        context.endPDFPage()
        context.closePDF()
        if let page = PDFDocument(data: renderer as Data)?.page(at: 0) { pages.insert(page, at: 0) }
        require(pages.write(to: pdf), "pdf write")
        let extracted = try Documents.read(pdf)
        require(extracted["text"]?.contains("Simple PDF content") == true, "pdf extraction")
        let fromBytes = try Documents.readPDF(renderer as Data)
        require(fromBytes == extracted["text"], "workspace PDF text differs from attachment")
        require((try? Documents.readPDF(Data("bad".utf8))) == nil, "malformed PDF")
        var oversizedPDF = renderer as Data
        oversizedPDF.count = 20 * 1024 * 1024 + 1
        require((try? Documents.readPDF(oversizedPDF)) == nil, "oversized workspace PDF")
        for count in [1, 351] {
            let bytes = NSMutableData()
            let output = CGContext(consumer: CGDataConsumer(data: bytes)!, mediaBox: &box, nil)!
            for index in 0..<count {
                output.beginPDFPage(nil)
                if count > 1 && index == 0 {
                    output.textPosition = CGPoint(x: 20, y: 30)
                    CTLineDraw(line, output)
                }
                output.endPDFPage()
            }
            output.closePDF()
            require((try? Documents.readPDF(bytes as Data)) == nil, "blank or too many pages")
        }
        let invalid = dir.appendingPathComponent("不可执行.sh")
        try Data([0,1,2,3]).write(to: invalid)
        require((try? Documents.read(invalid)) == nil, "invalid material")
        let oversize = dir.appendingPathComponent("过长.txt")
        try Data(repeating: 65,count: 80001).write(to: oversize)
        require((try? Documents.read(oversize)) == nil, "oversized material")
        for filename in ["", ".private.md", "x.pdf", "../../bad.md", "a/b.txt","x:bad.md","x\\bad.md","a\nbad.txt","x.sh"] {
            require(!Documents.validName(filename), "accepted unsafe save name")
        }
        require(Documents.validName("明日工作.md"), "rejected a good name")
        let saved = dir.appendingPathComponent("纪要.md")
        try Documents.write("新的正文", to: saved)
        let content = try String(contentsOf: saved, encoding: .utf8)
        require(content == "新的正文", "save did not roundtrip")
        let link = dir.appendingPathComponent("跳转.txt")
        try manager.createSymbolicLink(at: link, withDestinationURL: note)
        require((try? Documents.write("overwrite",to: link)) == nil, "symlink write")
        require((try? Documents.write("overwrite",to: invalid)) == nil, "executable output")
        require((try? String(contentsOf: note, encoding: .utf8)) == material["text"], "input changed")
        require(Access.validLink("https://example.org/docs") != nil,"valid link")
        for link in ["javascript:alert(1)", "file:///etc/passwd","http://host@server/test","data:text/html,hi", "https:"]{
            require(Access.validLink(link) == nil,"unsafe link")
        }
        require(Access.validKey("test.key-34") && !Access.validKey("abc\n123"),"key format")
        try checkAPIAccounts()
        print("Native checks passed — files, PDF text, bounds, export, links and isolated API credentials")
    }
}
