import AppKit
import Foundation
import PDFKit
import UniformTypeIdentifiers

struct InterfaceError: LocalizedError {
    let message: String
    var errorDescription: String? { message }
    init(_ message: String) { self.message = message }
}

enum Access {
    static func validLink(_ value: String) -> URL? {
        guard value.utf8.count <= 4096, let url = URL(string: value),
              ["http", "https"].contains(url.scheme?.lowercased() ?? ""),
              let host = url.host, !host.isEmpty, url.user == nil, url.password == nil else { return nil }
        return url
    }

    static func validKey(_ key: String) -> Bool {
        !key.isEmpty && key.utf8.count <= 4096 && key.utf8.allSatisfy { $0 >= 33 && $0 <= 126 }
    }
}

enum Documents {
    static let maxPDFBytes = 20 * 1024 * 1024
    static let blocked = CharacterSet.controlCharacters.union(CharacterSet(charactersIn: "/\\:"))
    static let extensions = ["md", "markdown", "txt", "csv", "tsv", "json", "log", "pdf"]
    static var contentTypes: [UTType] {
        var types = extensions.compactMap { UTType(filenameExtension: $0) }
        types.append(.plainText)
        return types
    }

    static func validName(_ name: String) -> Bool {
        let ext = (name as NSString).pathExtension.lowercased()
        return ["md", "txt"].contains(ext)
            && !name.trimmingCharacters(in: .whitespaces).hasPrefix(".")
            && name.unicodeScalars.count <= 120 && name.rangeOfCharacter(from: blocked) == nil
    }

    static func read(_ url: URL) throws -> [String: String] {
        let name = url.lastPathComponent
        let ext = url.pathExtension.lowercased()
        guard url.isFileURL, extensions.contains(ext), name.unicodeScalars.count <= 120,
              !name.hasPrefix("."), name.rangeOfCharacter(from: blocked) == nil else {
            throw InterfaceError("请选择 TXT、Markdown、CSV、TSV、JSON、日志或有文字的 PDF 文件。")
        }
        let values = try url.resourceValues(forKeys: [.isRegularFileKey, .fileSizeKey, .isSymbolicLinkKey])
        let ceiling = ext == "pdf" ? maxPDFBytes : 1024 * 1024
        guard values.isRegularFile == true, values.isSymbolicLink != true,
              let bytes = values.fileSize, bytes > 0, bytes <= ceiling else {
            throw InterfaceError("请选择普通文件。PDF 最多 20 MB，文本文件最多 1 MB。")
        }
        if ext == "pdf" {
            return ["name": name, "text": try pdfText(PDFDocument(url: url))]
        }
        let data = try Data(contentsOf: url)
        var text: String
        if data.starts(with: [0xFF, 0xFE]) || data.starts(with: [0xFE, 0xFF]) {
            text = String(data: data, encoding: .utf16) ?? ""
        } else {
            text = String(data: data, encoding: .utf8) ?? ""
        }
        if text.first == "\u{FEFF}" { text.removeFirst() }
        return ["name": name, "text": try checkedText(text)]
    }

    static func readPDF(_ data: Data) throws -> String {
        guard !data.isEmpty, data.count <= maxPDFBytes else {
            throw InterfaceError("请选择非空 PDF 文件，最多 20 MB。")
        }
        return try pdfText(PDFDocument(data: data))
    }

    private static func pdfText(_ document: PDFDocument?) throws -> String {
        guard let document, !document.isLocked, document.pageCount <= 350 else {
            throw InterfaceError("无法读取此 PDF。请检查密码和页数，最多支持 350 页。")
        }
        var text = ""
        for index in 0..<document.pageCount {
            let pageText = document.page(at: index)?.string ?? ""
            if !pageText.isEmpty {
                if !text.isEmpty { text.append("\n\n") }
                text.append(pageText)
            }
            if text.unicodeScalars.count > 80_000 { break }
        }
        return try checkedText(text)
    }

    private static func checkedText(_ text: String) throws -> String {
        guard !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, !text.contains("\0") else {
            throw InterfaceError("没有可读取的文字。请使用 UTF-8 文本或可复制文字的 PDF。")
        }
        guard text.unicodeScalars.count <= 80_000 else {
            throw InterfaceError("单份资料超过 8 万字，请拆分后再添加。")
        }
        return text
    }

    static func write(_ text: String, to url: URL) throws {
        guard url.isFileURL, validName(url.lastPathComponent), text.utf8.count <= 2_000_000 else {
            throw InterfaceError("只能保存为普通的 .md 或 .txt 文件。")
        }
        if let attrs = try? FileManager.default.attributesOfItem(atPath: url.path),
           attrs[.type] as? FileAttributeType != .typeRegular {
            throw InterfaceError("请选择普通文件，无法覆盖目录或链接。")
        }
        try Data(text.utf8).write(to: url, options: .atomic)
    }
}
