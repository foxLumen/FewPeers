import Foundation
import Security

// Keep legacy items at the original provider key. A malformed ID must never
// collapse into that slot, including when the operation is a deletion.
struct APIKeyChange {
    let route: String
    let accountID: String
    let key: String
    let remembered: Bool
    var slot: String { accountID.isEmpty ? route : route + ":" + accountID }
    var params: [String: Any] {
        ["route": route, "accountID": accountID, "key": key, "remembered": remembered]
    }

    private static func valid(_ route: String, _ id: String) -> Bool {
        ["deepseek", "glm", "gemini"].contains(route) &&
            (id.isEmpty || (id.utf8.count == 32 && id.utf8.allSatisfy {
                (48...57).contains($0) || (97...102).contains($0)
            }))
    }

    init?(_ params: [String: Any]) {
        guard Set(params.keys).isSubset(of: ["route", "accountID", "key", "remembered"]),
              let provider = params["route"] as? String,
              let id = (params["accountID"] ?? "") as? String, Self.valid(provider, id),
              let value = params["key"] as? String, value.isEmpty || Access.validKey(value),
              let save = params["remembered"] as? NSNumber, CFGetTypeID(save) == CFBooleanGetTypeID() else {
            return nil
        }
        route = provider
        accountID = id
        key = value
        remembered = save.boolValue
    }

    static func storedSlot(_ slot: String) -> (String, String)? {
        let parts = slot.components(separatedBy: ":")
        guard parts.count == 1 || (parts.count == 2 && !parts[1].isEmpty) else { return nil }
        let id = parts.count == 1 ? "" : parts[1]
        return valid(parts[0], id) ? (parts[0], id) : nil
    }
}

struct Credentials {
    typealias Record = [String: Any]
    let copy: (Record) -> (OSStatus, Any?)
    let add: (Record) -> OSStatus
    let update: (Record, Record) -> OSStatus
    let delete: (Record) -> OSStatus

    #if !CHECK_APP
    static let system = Credentials(copy: { query in
        var result: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &result)
        return (status, result)
    }, add: { SecItemAdd($0 as CFDictionary, nil) },
       update: { SecItemUpdate($0 as CFDictionary, $1 as CFDictionary) },
       delete: { SecItemDelete($0 as CFDictionary) })
    #endif

    private var scope: Record {
        [kSecClass as String: kSecClassGenericPassword,
         kSecAttrService as String: "app.fewpeers.desktop.apis",
         kSecAttrSynchronizable as String: false]
    }

    // List metadata only within this app's service. Fetch the value of each
    // recognized API slot separately so one denied item cannot block the rest.
    func restore(_ submit: (APIKeyChange) -> Void) throws {
        var list = scope
        list[kSecReturnAttributes as String] = true
        list[kSecMatchLimit as String] = kSecMatchLimitAll
        let (status, result) = copy(list)
        if status == errSecItemNotFound { return }
        let failure = InterfaceError("有已记住的密钥无法读取，请检查连接设置。")
        guard status == errSecSuccess, let rows = result as? [Record] else { throw failure }
        var failed = false
        for row in rows {
            guard let slot = row[kSecAttrAccount as String] as? String,
                  let (route, id) = APIKeyChange.storedSlot(slot) else { continue }
            var record = scope
            record[kSecAttrAccount as String] = slot
            record[kSecReturnData as String] = true
            record[kSecMatchLimit as String] = kSecMatchLimitOne
            let (readStatus, value) = copy(record)
            guard readStatus == errSecSuccess, let data = value as? Data,
                  let key = String(data: data, encoding: .utf8), !key.isEmpty,
                  let change = APIKeyChange(["route": route, "accountID": id, "key": key, "remembered": true]) else {
                failed = true
                continue
            }
            submit(change)
        }
        if failed { throw failure }
    }

    func apply(_ item: APIKeyChange) throws {
        var record = scope
        record[kSecAttrAccount as String] = item.slot
        let status: OSStatus
        if item.key.isEmpty || !item.remembered {
            status = delete(record)
            guard status == errSecSuccess || status == errSecItemNotFound else {
                throw InterfaceError("原密钥仍在钥匙串中。请允许访问钥匙串后重试。")
            }
        } else {
            let value = Data(item.key.utf8)
            let fields: [String: Any] = [kSecValueData as String: value]
            let change = update(record, fields)
            if change == errSecItemNotFound {
                record[kSecAttrLabel as String] = "FewPeers · " + item.route
                record[kSecValueData as String] = value
                status = add(record)
            } else {
                status = change
            }
            guard status == errSecSuccess else {
                throw InterfaceError("未能存入钥匙串。可以取消勾选后只在本次使用。")
            }
        }
    }
}
