import Foundation
import FileProvider
import AppKit

struct DomainInfo: Encodable {
    let id: String
    let displayName: String
    let userEnabled: Bool
    let isDisconnected: Bool
    let url: String?

    enum CodingKeys: String, CodingKey {
        case id
        case displayName = "display_name"
        case userEnabled = "user_enabled"
        case isDisconnected = "is_disconnected"
        case url
    }
}

struct CommandResult: Encodable {
    let ok: Bool
    let error: String?
    let domain: DomainInfo?
    let domains: [DomainInfo]?
}

func emitJSON(_ result: CommandResult) {
    let enc = JSONEncoder()
    enc.outputFormatting = [.sortedKeys]
    if let data = try? enc.encode(result), let text = String(data: data, encoding: .utf8) {
        print(text)
    } else {
        print("{\"ok\":false,\"error\":\"json_encode_failed\"}")
    }
}

func fetchDomainsSync() -> ([NSFileProviderDomain], Error?) {
    let sem = DispatchSemaphore(value: 0)
    var outDomains: [NSFileProviderDomain] = []
    var outErr: Error?
    NSFileProviderManager.getDomainsWithCompletionHandler { domains, err in
        outDomains = domains
        outErr = err
        sem.signal()
    }
    sem.wait()
    return (outDomains, outErr)
}

func resolveRootURLSync(domain: NSFileProviderDomain) -> String? {
    guard let mgr = NSFileProviderManager(for: domain) else { return nil }
    let sem = DispatchSemaphore(value: 0)
    var resolved: String?
    mgr.getUserVisibleURL(for: .rootContainer) { url, _ in
        resolved = url?.path
        sem.signal()
    }
    _ = sem.wait(timeout: .now() + 5.0)
    return resolved
}

func buildDomainInfo(_ domain: NSFileProviderDomain) -> DomainInfo {
    DomainInfo(
        id: domain.identifier.rawValue,
        displayName: domain.displayName,
        userEnabled: domain.userEnabled,
        isDisconnected: domain.isDisconnected,
        url: resolveRootURLSync(domain: domain)
    )
}

func runAdd(id: String, displayName: String) -> Int32 {
    let domain = NSFileProviderDomain(
        identifier: NSFileProviderDomainIdentifier(id),
        displayName: displayName
    )
    let sem = DispatchSemaphore(value: 0)
    var addErr: Error?
    NSFileProviderManager.add(domain) { err in
        addErr = err
        sem.signal()
    }
    sem.wait()
    if let err = addErr {
        emitJSON(CommandResult(ok: false, error: err.localizedDescription, domain: nil, domains: nil))
        return 1
    }

    // Re-read registered domain metadata to capture live userEnabled & user-visible URL.
    let (all, _) = fetchDomainsSync()
    let registered = all.first(where: { $0.identifier.rawValue == id }) ?? domain
    let info = buildDomainInfo(registered)
    emitJSON(CommandResult(ok: true, error: nil, domain: info, domains: nil))
    return 0
}

func runRemove(id: String) -> Int32 {
    let (all, _) = fetchDomainsSync()
    let domain = all.first(where: { $0.identifier.rawValue == id }) ??
        NSFileProviderDomain(identifier: NSFileProviderDomainIdentifier(id), displayName: id)
    let sem = DispatchSemaphore(value: 0)
    var remErr: Error?
    NSFileProviderManager.remove(domain) { err in
        remErr = err
        sem.signal()
    }
    sem.wait()
    if let err = remErr {
        let nsErr = err as NSError
        // Ignore "not found" errors so remove is idempotent.
        if nsErr.domain == NSFileProviderErrorDomain && nsErr.code == NSFileProviderError.noSuchItem.rawValue {
            emitJSON(CommandResult(ok: true, error: nil, domain: nil, domains: nil))
            return 0
        }
        emitJSON(CommandResult(ok: false, error: err.localizedDescription, domain: nil, domains: nil))
        return 1
    }
    emitJSON(CommandResult(ok: true, error: nil, domain: nil, domains: nil))
    return 0
}

func runSignal(id: String) -> Int32 {
    let (all, _) = fetchDomainsSync()
    let targets: [NSFileProviderDomain]
    if id == "--all" || id.isEmpty {
        targets = all
    } else if let match = all.first(where: { $0.identifier.rawValue == id }) {
        targets = [match]
    } else {
        targets = [NSFileProviderDomain(identifier: NSFileProviderDomainIdentifier(id), displayName: id)]
    }

    var firstErr: Error?
    for domain in targets {
        guard let mgr = NSFileProviderManager(for: domain) else { continue }
        let sem = DispatchSemaphore(value: 0)
        mgr.signalEnumerator(for: .workingSet) { err in
            if firstErr == nil { firstErr = err }
            sem.signal()
        }
        _ = sem.wait(timeout: .now() + 5.0)
    }

    if let err = firstErr {
        emitJSON(CommandResult(ok: false, error: err.localizedDescription, domain: nil, domains: nil))
        return 1
    }
    emitJSON(CommandResult(ok: true, error: nil, domain: nil, domains: nil))
    return 0
}

func runList() -> Int32 {
    let (all, err) = fetchDomainsSync()
    if let err = err {
        emitJSON(CommandResult(ok: false, error: err.localizedDescription, domain: nil, domains: nil))
        return 1
    }
    let infos = all.map(buildDomainInfo)
    emitJSON(CommandResult(ok: true, error: nil, domain: nil, domains: infos))
    return 0
}

func openCloudStorageInFinder() {
    let (all, _) = fetchDomainsSync()
    for d in all {
        if let path = resolveRootURLSync(domain: d), FileManager.default.fileExists(atPath: path) {
            NSWorkspace.shared.open(URL(fileURLWithPath: path))
            return
        }
    }
    let fallback = FileManager.default.homeDirectoryForCurrentUser
        .appendingPathComponent("Library/CloudStorage")
    NSWorkspace.shared.open(fallback)
}

let args = Array(CommandLine.arguments.dropFirst())
if args.isEmpty {
    openCloudStorageInFinder()
    exit(0)
}

switch args[0] {
case "--add":
    guard args.count >= 2 else {
        emitJSON(CommandResult(ok: false, error: "usage: AgentDrive --add <id> [display-name]", domain: nil, domains: nil))
        exit(2)
    }
    let id = args[1]
    let display = args.count >= 3 ? args[2] : id
    exit(runAdd(id: id, displayName: display))
case "--remove":
    guard args.count >= 2 else {
        emitJSON(CommandResult(ok: false, error: "usage: AgentDrive --remove <id>", domain: nil, domains: nil))
        exit(2)
    }
    exit(runRemove(id: args[1]))
case "--signal":
    let id = args.count >= 2 ? args[1] : "--all"
    exit(runSignal(id: id))
case "--list":
    exit(runList())
default:
    // Ignore Finder/LaunchServices flags such as -psn_... when launched interactively.
    if args[0].hasPrefix("-psn_") {
        openCloudStorageInFinder()
        exit(0)
    }
    emitJSON(CommandResult(ok: false, error: "unknown flag: \(args[0])", domain: nil, domains: nil))
    exit(2)
}
