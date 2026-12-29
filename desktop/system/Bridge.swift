import Foundation

/// A single, private request on stdin. Never place an API key in argv, logs,
/// or the renderer. The old service name and record keys are intentionally kept.
@main
struct Bridge {
    static func main() {
        do {
            // The core supplies an already-checked, read-only descriptor. Its
            // contents are never eligible for the JSON command dispatcher.
            if CommandLine.arguments.count > 1 {
                guard CommandLine.arguments.dropFirst() == ["--workspace-pdf"] else {
                    throw InterfaceError("没有此项本机操作。")
                }
                let input = FileHandle.standardInput
                let limit = Documents.maxPDFBytes + 1
                var bytes = try input.read(upToCount: limit) ?? Data()
                while bytes.count < limit, let chunk = try input.read(upToCount: limit - bytes.count), !chunk.isEmpty {
                    bytes.append(chunk)
                }
                result(["text": try Documents.readPDF(bytes)])
                return
            }
            let raw = FileHandle.standardInput.readDataToEndOfFile()
            guard raw.count <= 6_000_000,
                  let request = try JSONSerialization.jsonObject(with: raw) as? [String: Any],
                  let operation = request["method"] as? String else { throw InterfaceError("请求内容不正确") }
            switch operation {
            case "load":
                var items: [[String:Any]] = []
                var partial = false
                do { try Credentials.system.restore { items.append($0.params) } }
                catch { partial = true }
                result(["items":items,"partial":partial])
            case "key":
                guard let params = request["change"] as? [String:Any], let item = APIKeyChange(params)
                else { throw InterfaceError("请检查密钥设置。") }
                try Credentials.system.apply(item)
                result(["ok":true])
            case "read":
                guard let paths = request["paths"] as? [String], paths.count <= 6 else {
                    throw InterfaceError("一次最多添加 6 份文件。")
                }
                let values = try paths.map { path -> [String:String] in
                    let url = URL(fileURLWithPath: path)
                    var value = try Documents.read(url)
                    value["path"] = url.path
                    return value
                }
                result(["files":values])
            case "write":
                guard let path = request["path"] as? String, let text = request["text"] as? String else {
                    throw InterfaceError("请检查文件内容。")
                }
                try Documents.write(text, to: URL(fileURLWithPath:path))
                result(["saved":true])
            default:
                throw InterfaceError("没有此项本机操作。")
            }
        } catch {
            result(["error":(error as? InterfaceError)?.message ?? "无法完成本机操作，请检查文件和授权。"])
        }
    }
    private static func result(_ data: [String:Any]) {
        if let message = try? JSONSerialization.data(withJSONObject:data) {
            FileHandle.standardOutput.write(message)
        }
    }
}
