import Foundation
import FileProvider
import UniformTypeIdentifiers

// MARK: - Bridge Configuration & DTOs

private struct BridgeConfig: Decodable {
    let endpoint: String
    let token: String
}

private struct FPItemDTO: Decodable {
    let id: String
    let parentID: String
    let name: String
    let mimeType: String
    let isFolder: Bool
    let isExport: Bool?
    let isSyntheticURL: Bool?
    let size: Int64?
    let childCount: Int?
    let modifiedTime: String
    let contentVersion: String
    let metadataVersion: String
    let writable: Bool
    let renamable: Bool
    let reparentable: Bool
    let deletable: Bool

    enum CodingKeys: String, CodingKey {
        case id
        case parentID = "parent_id"
        case name
        case mimeType = "mime_type"
        case isFolder = "is_folder"
        case isExport = "is_export"
        case isSyntheticURL = "is_synthetic_url"
        case size
        case childCount = "child_count"
        case modifiedTime = "modified_time"
        case contentVersion = "content_version"
        case metadataVersion = "metadata_version"
        case writable
        case renamable
        case reparentable
        case deletable
    }
}

private struct FPListDTO: Decodable {
    let items: [FPItemDTO]
    let nextCursor: String?
    let syncAnchor: String?

    enum CodingKeys: String, CodingKey {
        case items
        case nextCursor = "next_cursor"
        case syncAnchor = "sync_anchor"
    }
}

private struct FPChangesDTO: Decodable {
    let updated: [FPItemDTO]
    let deleted: [String]
    let syncAnchor: String
    let moreComing: Bool

    enum CodingKeys: String, CodingKey {
        case updated
        case deleted
        case syncAnchor = "sync_anchor"
        case moreComing = "more_coming"
    }
}

private struct FPAnchorDTO: Decodable {
    let syncAnchor: String

    enum CodingKeys: String, CodingKey {
        case syncAnchor = "sync_anchor"
    }
}

private struct FPErrorDTO: Decodable {
    let error: String
    let message: String?
    let item: FPItemDTO?
}

// MARK: - ISO8601 Thread-Safe Date Parsing

private final class DateParser {
    private static let lock = NSLock()
    private static let fractional: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()
    private static let basic: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        return f
    }()

    static func parse(_ raw: String) -> Date? {
        guard !raw.isEmpty else { return nil }
        lock.lock()
        defer { lock.unlock() }
        return fractional.date(from: raw) ?? basic.date(from: raw)
    }
}

// MARK: - NSFileProviderItem Wrapper

private final class AgentDriveItem: NSObject, NSFileProviderItem {
    let dto: FPItemDTO
    private let parsedModDate: Date?
    private let resolvedType: UTType

    init(dto: FPItemDTO) {
        self.dto = dto
        self.parsedModDate = DateParser.parse(dto.modifiedTime)
        self.resolvedType = AgentDriveItem.resolveUTType(
            filename: dto.name,
            mimeType: dto.mimeType,
            isFolder: dto.isFolder
        )
        super.init()
    }

    private static func resolveUTType(filename: String, mimeType: String, isFolder: Bool) -> UTType {
        if isFolder {
            return .folder
        }
        let ext = (filename as NSString).pathExtension
        if !ext.isEmpty, let t = UTType(filenameExtension: ext), t.conforms(to: .item) {
            return t
        }
        let cleanMime = mimeType.split(separator: ";").first.map(String.init)?.trimmingCharacters(in: .whitespaces) ?? ""
        if !cleanMime.isEmpty, let t = UTType(mimeType: cleanMime), t.conforms(to: .item) {
            return t
        }
        return .data
    }

    var itemIdentifier: NSFileProviderItemIdentifier {
        if dto.id == NSFileProviderItemIdentifier.rootContainer.rawValue {
            return .rootContainer
        }
        return NSFileProviderItemIdentifier(dto.id)
    }

    var parentItemIdentifier: NSFileProviderItemIdentifier {
        if dto.parentID == NSFileProviderItemIdentifier.rootContainer.rawValue {
            return .rootContainer
        }
        return NSFileProviderItemIdentifier(dto.parentID)
    }

    var filename: String {
        dto.name.isEmpty ? "AgentDrive" : dto.name
    }

    var contentType: UTType {
        resolvedType
    }

    var documentSize: NSNumber? {
        if dto.isFolder {
            return nil
        }
        return dto.size.map { NSNumber(value: $0) }
    }

    var childItemCount: NSNumber? {
        guard dto.isFolder, let c = dto.childCount else { return nil }
        return NSNumber(value: c)
    }

    var contentModificationDate: Date? {
        parsedModDate
    }

    var creationDate: Date? {
        parsedModDate
    }

    var itemVersion: NSFileProviderItemVersion {
        let cv = dto.contentVersion.isEmpty ? "v1" : dto.contentVersion
        let mv = dto.metadataVersion.isEmpty ? "m1" : dto.metadataVersion
        return NSFileProviderItemVersion(
            contentVersion: Data(cv.utf8),
            metadataVersion: Data(mv.utf8)
        )
    }

    var capabilities: NSFileProviderItemCapabilities {
        var caps: NSFileProviderItemCapabilities = [.allowsReading]
        if dto.isFolder {
            caps.insert(.allowsContentEnumerating)
            if dto.writable {
                caps.insert(.allowsAddingSubItems)
            }
        } else if dto.writable {
            caps.insert(.allowsWriting)
        }
        if dto.renamable {
            caps.insert(.allowsRenaming)
        }
        if dto.reparentable {
            caps.insert(.allowsReparenting)
        }
        if dto.deletable {
            caps.insert(.allowsDeleting)
        }
        return caps
    }
}

// MARK: - Authenticated Localhost Bridge Client

private final class BridgeClient {
    let account: String
    let baseURL: URL
    let token: String
    let metaSession: URLSession
    let transferSession: URLSession

    init(account: String) {
        self.account = account
        let cfg = BridgeClient.loadConfig()
        self.baseURL = URL(string: cfg.endpoint) ?? URL(string: "http://127.0.0.1:8789")!
        self.token = cfg.token

        let metaCfg = URLSessionConfiguration.ephemeral
        metaCfg.timeoutIntervalForRequest = 30
        metaCfg.timeoutIntervalForResource = 60
        metaCfg.httpMaximumConnectionsPerHost = 12
        self.metaSession = URLSession(configuration: metaCfg)

        let xferCfg = URLSessionConfiguration.ephemeral
        xferCfg.timeoutIntervalForRequest = 120
        xferCfg.timeoutIntervalForResource = 3600
        xferCfg.httpMaximumConnectionsPerHost = 6
        self.transferSession = URLSession(configuration: xferCfg)
    }

    func invalidate() {
        metaSession.invalidateAndCancel()
        transferSession.invalidateAndCancel()
    }

    private static func loadConfig() -> BridgeConfig {
        if let url = Bundle.main.url(forResource: "bridge", withExtension: "json"),
           let data = try? Data(contentsOf: url),
           let cfg = try? JSONDecoder().decode(BridgeConfig.self, from: data) {
            return cfg
        }
        return BridgeConfig(endpoint: "http://127.0.0.1:8789", token: "")
    }

    func accountPath(_ suffix: String) -> String {
        return "/_agentdrive/fp/v1/accounts/\(escapeSegment(account))/\(suffix)"
    }

    func makeRequest(method: String, path: String, query: [URLQueryItem] = []) -> URLRequest? {
        var comps = URLComponents(url: baseURL, resolvingAgainstBaseURL: false)
        comps?.percentEncodedPath = path
        if !query.isEmpty {
            comps?.queryItems = query
        }
        guard let url = comps?.url else { return nil }
        var req = URLRequest(url: url)
        req.httpMethod = method
        if !token.isEmpty {
            req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        return req
    }

    func escapeSegment(_ seg: String) -> String {
        var allowed = CharacterSet.urlPathAllowed
        allowed.remove(charactersIn: "/")
        return seg.addingPercentEncoding(withAllowedCharacters: allowed) ?? seg
    }

    func mapError(statusCode: Int, data: Data?, transportError: Error?) -> Error {
        if let transportError = transportError {
            let nsErr = transportError as NSError
            if nsErr.domain == NSURLErrorDomain {
                switch nsErr.code {
                case NSURLErrorCancelled:
                    return NSError(domain: NSCocoaErrorDomain, code: NSUserCancelledError)
                case NSURLErrorCannotConnectToHost, NSURLErrorNetworkConnectionLost,
                     NSURLErrorNotConnectedToInternet, NSURLErrorTimedOut, NSURLErrorCannotFindHost:
                    return NSFileProviderError(.serverUnreachable)
                default:
                    return NSFileProviderError(.serverUnreachable)
                }
            }
            return transportError
        }

        let errBody = data.flatMap { try? JSONDecoder().decode(FPErrorDTO.self, from: $0) }

        switch statusCode {
        case 401:
            return NSFileProviderError(.notAuthenticated)
        case 403:
            return NSError(
                domain: NSCocoaErrorDomain,
                code: NSFileWriteNoPermissionError,
                userInfo: [NSLocalizedDescriptionKey: errBody?.message ?? "Operation not permitted"]
            )
        case 404:
            return NSFileProviderError(.noSuchItem)
        case 409:
            if let colliding = errBody?.item {
                return NSError.fileProviderErrorForCollision(with: AgentDriveItem(dto: colliding))
            }
            return NSError(
                domain: NSCocoaErrorDomain,
                code: NSFileWriteFileExistsError,
                userInfo: [NSLocalizedDescriptionKey: errBody?.message ?? "File already exists"]
            )
        case 410:
            return NSFileProviderError(.syncAnchorExpired)
        case 413:
            return NSFileProviderError(.insufficientQuota)
        case 429, 502, 503, 504:
            return NSFileProviderError(.serverUnreachable)
        default:
            return NSError(
                domain: NSCocoaErrorDomain,
                code: NSFileReadUnknownError,
                userInfo: [NSLocalizedDescriptionKey: errBody?.message ?? "Bridge HTTP error \(statusCode)"]
            )
        }
    }

    func performJSON<T: Decodable>(
        _ req: URLRequest,
        as type: T.Type,
        completion: @escaping (T?, Error?) -> Void
    ) -> URLSessionDataTask {
        let task = metaSession.dataTask(with: req) { [weak self] data, response, err in
            guard let self = self else {
                completion(nil, NSError(domain: NSCocoaErrorDomain, code: NSUserCancelledError))
                return
            }
            if let err = err {
                completion(nil, self.mapError(statusCode: 0, data: nil, transportError: err))
                return
            }
            guard let http = response as? HTTPURLResponse else {
                completion(nil, NSFileProviderError(.serverUnreachable))
                return
            }
            guard (200...299).contains(http.statusCode), let data = data else {
                completion(nil, self.mapError(statusCode: http.statusCode, data: data, transportError: nil))
                return
            }
            do {
                let decoded = try JSONDecoder().decode(T.self, from: data)
                completion(decoded, nil)
            } catch {
                completion(nil, error)
            }
        }
        task.resume()
        return task
    }
}

// MARK: - Enumerators

private final class EmptyEnumerator: NSObject, NSFileProviderEnumerator {
    func invalidate() {}
    func enumerateItems(for observer: NSFileProviderEnumerationObserver, startingAt page: NSFileProviderPage) {
        observer.finishEnumerating(upTo: nil)
    }
    func currentSyncAnchor(completionHandler: @escaping (NSFileProviderSyncAnchor?) -> Void) {
        completionHandler(NSFileProviderSyncAnchor(Data("empty".utf8)))
    }
    func enumerateChanges(for observer: NSFileProviderChangeObserver, from anchor: NSFileProviderSyncAnchor) {
        observer.finishEnumeratingChanges(upTo: anchor, moreComing: false)
    }
}

private final class AgentDriveEnumerator: NSObject, NSFileProviderEnumerator {
    private let client: BridgeClient
    private let container: NSFileProviderItemIdentifier
    private let lock = NSLock()
    private var activeTasks: [URLSessionTask] = []

    init(client: BridgeClient, container: NSFileProviderItemIdentifier) {
        self.client = client
        self.container = container
        super.init()
    }

    func invalidate() {
        lock.lock()
        let tasks = activeTasks
        activeTasks.removeAll()
        lock.unlock()
        tasks.forEach { $0.cancel() }
    }

    private func track(_ task: URLSessionTask) {
        lock.lock()
        activeTasks.append(task)
        lock.unlock()
    }

    private static func cursorFromPage(_ page: NSFileProviderPage) -> String? {
        let raw = page.rawValue
        if raw.isEmpty ||
           raw == (NSFileProviderPage.initialPageSortedByDate as Data) ||
           raw == (NSFileProviderPage.initialPageSortedByName as Data) {
            return nil
        }
        return String(data: raw, encoding: .utf8)
    }

    func enumerateItems(for observer: NSFileProviderEnumerationObserver, startingAt page: NSFileProviderPage) {
        var query = [URLQueryItem(name: "limit", value: "500")]
        if let cursor = AgentDriveEnumerator.cursorFromPage(page), !cursor.isEmpty {
            query.append(URLQueryItem(name: "cursor", value: cursor))
        }

        let path: String
        if container == .workingSet {
            path = client.accountPath("working-set")
        } else {
            path = client.accountPath("items/\(client.escapeSegment(container.rawValue))/children")
        }

        guard let req = client.makeRequest(method: "GET", path: path, query: query) else {
            observer.finishEnumeratingWithError(NSFileProviderError(.serverUnreachable))
            return
        }

        let task = client.performJSON(req, as: FPListDTO.self) { dto, err in
            if let err = err {
                observer.finishEnumeratingWithError(err)
                return
            }
            guard let dto = dto else {
                observer.finishEnumeratingWithError(NSFileProviderError(.serverUnreachable))
                return
            }
            if !dto.items.isEmpty {
                let items = dto.items.map(AgentDriveItem.init)
                observer.didEnumerate(items)
            }
            if let next = dto.nextCursor, !next.isEmpty {
                observer.finishEnumerating(upTo: NSFileProviderPage(Data(next.utf8)))
            } else {
                observer.finishEnumerating(upTo: nil)
            }
        }
        track(task)
    }

    func currentSyncAnchor(completionHandler: @escaping (NSFileProviderSyncAnchor?) -> Void) {
        guard let req = client.makeRequest(method: "GET", path: client.accountPath("anchor")) else {
            completionHandler(nil)
            return
        }
        let task = client.performJSON(req, as: FPAnchorDTO.self) { dto, _ in
            if let anchor = dto?.syncAnchor, !anchor.isEmpty {
                completionHandler(NSFileProviderSyncAnchor(Data(anchor.utf8)))
            } else {
                completionHandler(nil)
            }
        }
        track(task)
    }

    func enumerateChanges(for observer: NSFileProviderChangeObserver, from anchor: NSFileProviderSyncAnchor) {
        guard let anchorStr = String(data: anchor.rawValue, encoding: .utf8), !anchorStr.isEmpty else {
            observer.finishEnumeratingWithError(NSFileProviderError(.syncAnchorExpired))
            return
        }
        guard let req = client.makeRequest(
            method: "GET",
            path: client.accountPath("changes"),
            query: [URLQueryItem(name: "anchor", value: anchorStr)]
        ) else {
            observer.finishEnumeratingWithError(NSFileProviderError(.serverUnreachable))
            return
        }
        let task = client.performJSON(req, as: FPChangesDTO.self) { dto, err in
            if let err = err {
                observer.finishEnumeratingWithError(err)
                return
            }
            guard let dto = dto else {
                observer.finishEnumeratingWithError(NSFileProviderError(.serverUnreachable))
                return
            }
            if !dto.updated.isEmpty {
                observer.didUpdate(dto.updated.map(AgentDriveItem.init))
            }
            if !dto.deleted.isEmpty {
                observer.didDeleteItems(withIdentifiers: dto.deleted.map { NSFileProviderItemIdentifier($0) })
            }
            let nextAnchor = NSFileProviderSyncAnchor(Data(dto.syncAnchor.utf8))
            observer.finishEnumeratingChanges(upTo: nextAnchor, moreComing: dto.moreComing)
        }
        track(task)
    }
}

// MARK: - NSFileProviderReplicatedExtension

@objc(AgentDriveFileProviderExtension)
final class AgentDriveFileProviderExtension: NSObject, NSFileProviderReplicatedExtension {
    private let domain: NSFileProviderDomain
    private let client: BridgeClient

    required init(domain: NSFileProviderDomain) {
        self.domain = domain
        self.client = BridgeClient(account: domain.identifier.rawValue)
        super.init()
    }

    func invalidate() {
        client.invalidate()
    }

    func item(
        for identifier: NSFileProviderItemIdentifier,
        request: NSFileProviderRequest,
        completionHandler: @escaping (NSFileProviderItem?, Error?) -> Void
    ) -> Progress {
        let progress = Progress(totalUnitCount: 1)
        let path = client.accountPath("items/\(client.escapeSegment(identifier.rawValue))")
        guard let req = client.makeRequest(method: "GET", path: path) else {
            completionHandler(nil, NSFileProviderError(.serverUnreachable))
            return progress
        }
        let task = client.performJSON(req, as: FPItemDTO.self) { dto, err in
            progress.completedUnitCount = 1
            if let err = err {
                completionHandler(nil, err)
                return
            }
            guard let dto = dto else {
                completionHandler(nil, NSFileProviderError(.noSuchItem))
                return
            }
            completionHandler(AgentDriveItem(dto: dto), nil)
        }
        progress.cancellationHandler = { task.cancel() }
        return progress
    }

    func fetchContents(
        for itemIdentifier: NSFileProviderItemIdentifier,
        version requestedVersion: NSFileProviderItemVersion?,
        request: NSFileProviderRequest,
        completionHandler: @escaping (URL?, NSFileProviderItem?, Error?) -> Void
    ) -> Progress {
        let progress = Progress(totalUnitCount: 100)
        let contentPath = client.accountPath("items/\(client.escapeSegment(itemIdentifier.rawValue))/content")
        guard let req = client.makeRequest(method: "GET", path: contentPath) else {
            completionHandler(nil, nil, NSFileProviderError(.serverUnreachable))
            return progress
        }

        let dlTask = client.transferSession.downloadTask(with: req) { [weak self] tempURL, response, err in
            guard let self = self else {
                completionHandler(nil, nil, NSError(domain: NSCocoaErrorDomain, code: NSUserCancelledError))
                return
            }
            if let err = err {
                completionHandler(nil, nil, self.client.mapError(statusCode: 0, data: nil, transportError: err))
                return
            }
            guard let http = response as? HTTPURLResponse else {
                completionHandler(nil, nil, NSFileProviderError(.serverUnreachable))
                return
            }
            guard (200...299).contains(http.statusCode), let tempURL = tempURL else {
                let errData = tempURL.flatMap { try? Data(contentsOf: $0) }
                completionHandler(nil, nil, self.client.mapError(statusCode: http.statusCode, data: errData, transportError: nil))
                return
            }

            let destURL = FileManager.default.temporaryDirectory
                .appendingPathComponent("agdfp-\(UUID().uuidString)")
            do {
                try FileManager.default.moveItem(at: tempURL, to: destURL)
            } catch {
                completionHandler(nil, nil, error)
                return
            }

            // Re-fetch item metadata so exported Google Docs report exact cached byte size and version.
            let metaPath = self.client.accountPath("items/\(self.client.escapeSegment(itemIdentifier.rawValue))")
            guard let metaReq = self.client.makeRequest(method: "GET", path: metaPath) else {
                try? FileManager.default.removeItem(at: destURL)
                completionHandler(nil, nil, NSFileProviderError(.serverUnreachable))
                return
            }
            _ = self.client.performJSON(metaReq, as: FPItemDTO.self) { dto, metaErr in
                progress.completedUnitCount = 100
                if let metaErr = metaErr {
                    try? FileManager.default.removeItem(at: destURL)
                    completionHandler(nil, nil, metaErr)
                    return
                }
                guard let dto = dto else {
                    try? FileManager.default.removeItem(at: destURL)
                    completionHandler(nil, nil, NSFileProviderError(.noSuchItem))
                    return
                }
                completionHandler(destURL, AgentDriveItem(dto: dto), nil)
            }
        }
        progress.addChild(dlTask.progress, withPendingUnitCount: 95)
        progress.cancellationHandler = { dlTask.cancel() }
        dlTask.resume()
        return progress
    }

    func createItem(
        basedOn itemTemplate: NSFileProviderItem,
        fields: NSFileProviderItemFields,
        contents url: URL?,
        options: NSFileProviderCreateItemOptions = [],
        request: NSFileProviderRequest,
        completionHandler: @escaping (NSFileProviderItem?, NSFileProviderItemFields, Bool, Error?) -> Void
    ) -> Progress {
        let progress = Progress(totalUnitCount: 100)
        let isFolder = itemTemplate.contentType == .folder
        var query = [
            URLQueryItem(name: "parent_id", value: itemTemplate.parentItemIdentifier.rawValue),
            URLQueryItem(name: "name", value: itemTemplate.filename),
            URLQueryItem(name: "is_folder", value: isFolder ? "true" : "false")
        ]
        if let mime = itemTemplate.contentType?.preferredMIMEType, !mime.isEmpty {
            query.append(URLQueryItem(name: "mime_type", value: mime))
        }
        if options.contains(.mayAlreadyExist) {
            query.append(URLQueryItem(name: "allow_overwrite", value: "true"))
        }

        guard var req = client.makeRequest(method: "POST", path: client.accountPath("items"), query: query) else {
            completionHandler(nil, [], false, NSFileProviderError(.serverUnreachable))
            return progress
        }

        let finish: (Data?, URLResponse?, Error?) -> Void = { [weak self] data, response, err in
            progress.completedUnitCount = 100
            guard let self = self else {
                completionHandler(nil, [], false, NSError(domain: NSCocoaErrorDomain, code: NSUserCancelledError))
                return
            }
            if let err = err {
                completionHandler(nil, [], false, self.client.mapError(statusCode: 0, data: nil, transportError: err))
                return
            }
            guard let http = response as? HTTPURLResponse else {
                completionHandler(nil, [], false, NSFileProviderError(.serverUnreachable))
                return
            }
            guard (200...299).contains(http.statusCode), let data = data else {
                completionHandler(nil, [], false, self.client.mapError(statusCode: http.statusCode, data: data, transportError: nil))
                return
            }
            do {
                let dto = try JSONDecoder().decode(FPItemDTO.self, from: data)
                completionHandler(AgentDriveItem(dto: dto), [], false, nil)
            } catch {
                completionHandler(nil, [], false, error)
            }
        }

        if !isFolder, let fileURL = url {
            let task = client.transferSession.uploadTask(with: req, fromFile: fileURL, completionHandler: finish)
            progress.addChild(task.progress, withPendingUnitCount: 95)
            progress.cancellationHandler = { task.cancel() }
            task.resume()
        } else {
            req.httpBody = Data()
            let task = client.metaSession.dataTask(with: req, completionHandler: finish)
            progress.cancellationHandler = { task.cancel() }
            task.resume()
        }
        return progress
    }

    func modifyItem(
        _ item: NSFileProviderItem,
        baseVersion version: NSFileProviderItemVersion,
        changedFields: NSFileProviderItemFields,
        contents newContents: URL?,
        options: NSFileProviderModifyItemOptions = [],
        request: NSFileProviderRequest,
        completionHandler: @escaping (NSFileProviderItem?, NSFileProviderItemFields, Bool, Error?) -> Void
    ) -> Progress {
        let progress = Progress(totalUnitCount: 100)
        let idSeg = client.escapeSegment(item.itemIdentifier.rawValue)
        let wantsMeta = changedFields.contains(.filename) || changedFields.contains(.parentItemIdentifier)
        let wantsContent = changedFields.contains(.contents) && newContents != nil

        let runContentUpload: (FPItemDTO?) -> Void = { [weak self] priorDTO in
            guard let self = self else {
                completionHandler(nil, [], false, NSError(domain: NSCocoaErrorDomain, code: NSUserCancelledError))
                return
            }
            guard wantsContent, let fileURL = newContents else {
                if let priorDTO = priorDTO {
                    progress.completedUnitCount = 100
                    completionHandler(AgentDriveItem(dto: priorDTO), [], false, nil)
                    return
                }
                // Unsupported metadata-only change (e.g. mtime/xattr): return current item cleanly.
                let getPath = self.client.accountPath("items/\(idSeg)")
                guard let getReq = self.client.makeRequest(method: "GET", path: getPath) else {
                    completionHandler(nil, [], false, NSFileProviderError(.serverUnreachable))
                    return
                }
                let t = self.client.performJSON(getReq, as: FPItemDTO.self) { dto, err in
                    progress.completedUnitCount = 100
                    if let err = err {
                        completionHandler(nil, [], false, err)
                        return
                    }
                    guard let dto = dto else {
                        completionHandler(nil, [], false, NSFileProviderError(.noSuchItem))
                        return
                    }
                    completionHandler(AgentDriveItem(dto: dto), [], false, nil)
                }
                progress.cancellationHandler = { t.cancel() }
                return
            }

            let putPath = self.client.accountPath("items/\(idSeg)/content")
            guard var putReq = self.client.makeRequest(method: "PUT", path: putPath) else {
                completionHandler(nil, [], false, NSFileProviderError(.serverUnreachable))
                return
            }
            if let mime = item.contentType?.preferredMIMEType, !mime.isEmpty {
                putReq.setValue(mime, forHTTPHeaderField: "Content-Type")
            }
            let upTask = self.client.transferSession.uploadTask(with: putReq, fromFile: fileURL) { data, response, err in
                progress.completedUnitCount = 100
                if let err = err {
                    completionHandler(nil, [], false, self.client.mapError(statusCode: 0, data: nil, transportError: err))
                    return
                }
                guard let http = response as? HTTPURLResponse else {
                    completionHandler(nil, [], false, NSFileProviderError(.serverUnreachable))
                    return
                }
                guard (200...299).contains(http.statusCode), let data = data else {
                    completionHandler(nil, [], false, self.client.mapError(statusCode: http.statusCode, data: data, transportError: nil))
                    return
                }
                do {
                    let dto = try JSONDecoder().decode(FPItemDTO.self, from: data)
                    completionHandler(AgentDriveItem(dto: dto), [], false, nil)
                } catch {
                    completionHandler(nil, [], false, error)
                }
            }
            progress.addChild(upTask.progress, withPendingUnitCount: wantsMeta ? 70 : 95)
            progress.cancellationHandler = { upTask.cancel() }
            upTask.resume()
        }

        if wantsMeta {
            var body: [String: String] = [:]
            if changedFields.contains(.filename) {
                body["name"] = item.filename
            }
            if changedFields.contains(.parentItemIdentifier) {
                body["parent_id"] = item.parentItemIdentifier.rawValue
            }
            let patchPath = client.accountPath("items/\(idSeg)")
            guard var patchReq = client.makeRequest(method: "PATCH", path: patchPath),
                  let encoded = try? JSONSerialization.data(withJSONObject: body) else {
                completionHandler(nil, [], false, NSFileProviderError(.serverUnreachable))
                return progress
            }
            patchReq.setValue("application/json", forHTTPHeaderField: "Content-Type")
            patchReq.httpBody = encoded

            let patchTask = client.performJSON(patchReq, as: FPItemDTO.self) { dto, err in
                if let err = err {
                    completionHandler(nil, [], false, err)
                    return
                }
                progress.completedUnitCount = 25
                runContentUpload(dto)
            }
            progress.cancellationHandler = { patchTask.cancel() }
        } else {
            runContentUpload(nil)
        }

        return progress
    }

    func deleteItem(
        identifier: NSFileProviderItemIdentifier,
        baseVersion version: NSFileProviderItemVersion,
        options: NSFileProviderDeleteItemOptions = [],
        request: NSFileProviderRequest,
        completionHandler: @escaping (Error?) -> Void
    ) -> Progress {
        let progress = Progress(totalUnitCount: 1)
        let delPath = client.accountPath("items/\(client.escapeSegment(identifier.rawValue))")
        guard let req = client.makeRequest(method: "DELETE", path: delPath) else {
            completionHandler(NSFileProviderError(.serverUnreachable))
            return progress
        }
        let task = client.metaSession.dataTask(with: req) { [weak self] data, response, err in
            progress.completedUnitCount = 1
            guard let self = self else {
                completionHandler(NSError(domain: NSCocoaErrorDomain, code: NSUserCancelledError))
                return
            }
            if let err = err {
                completionHandler(self.client.mapError(statusCode: 0, data: nil, transportError: err))
                return
            }
            guard let http = response as? HTTPURLResponse else {
                completionHandler(NSFileProviderError(.serverUnreachable))
                return
            }
            if (200...299).contains(http.statusCode) || http.statusCode == 404 {
                completionHandler(nil)
            } else {
                completionHandler(self.client.mapError(statusCode: http.statusCode, data: data, transportError: nil))
            }
        }
        progress.cancellationHandler = { task.cancel() }
        task.resume()
        return progress
    }

    func enumerator(
        for containerItemIdentifier: NSFileProviderItemIdentifier,
        request: NSFileProviderRequest
    ) throws -> NSFileProviderEnumerator {
        if containerItemIdentifier == .trashContainer {
            return EmptyEnumerator()
        }
        return AgentDriveEnumerator(client: client, container: containerItemIdentifier)
    }
}
