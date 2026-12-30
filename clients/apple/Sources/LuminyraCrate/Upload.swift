import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

func fileKey(_ key: String) throws -> String {
    let parts = key.components(separatedBy: "/")
    guard parts.count == 2 else { throw Crate.ClientError.invalidInput }
    return try parts.map(segment).joined(separator: "/")
}

extension CrateClient {
    /// Send only the specified part to storage. Supply a fresh address if the signature has expired.
    public func uploadPart(_ bytes: Data, to part: Crate.PartAddress) async throws {
        try Task.checkCancellation()
        guard let text = part.url, let target = URL(string: text), part.method == "PUT",
              part.size == String(bytes.count) else { throw Crate.ClientError.invalidInput }
        try validateURL(target)
        var request = URLRequest(url: target)
        request.httpMethod = "PUT"
        request.httpShouldHandleCookies = false
        request.httpBody = bytes
        for (name, value) in part.headers ?? [:] {
            try validateHeader(name)
            try validateHeader(value)
            guard !["cookie", "authorization", "proxy-authorization"].contains(name.lowercased()) else {
                throw Crate.ClientError.invalidInput
            }
            request.setValue(value, forHTTPHeaderField: name)
        }
        let (data, response) = try await transport(request)
        guard (200...299).contains(response.statusCode) else { throw failure(response, data) }
    }

    public func upload(_ bytes: Data, purpose: String, contentType: String, name: String? = nil,
                       sha256: String? = nil) async throws -> Crate.File {
        try await uploadResumable(bytes, sourceID: UUID().uuidString, purpose: purpose,
                                  contentType: contentType, name: name, sha256: sha256)
    }

    public func uploadResumable(
        _ bytes: Data, sourceID: String, purpose: String, contentType: String,
        name: String? = nil, sha256: String? = nil, resuming: Crate.Checkpoint? = nil,
        progress: @Sendable (Crate.Checkpoint) async throws -> Void = { _ in }
    ) async throws -> Crate.File {
        try await transfer(size: bytes.count, sourceID: sourceID, purpose: purpose, contentType: contentType,
                           name: name, sha256: sha256, resuming: resuming, progress: progress) { offset, length in
            let start = bytes.startIndex + offset
            return bytes.subdata(in: start..<(start + length))
        }
    }

    /// Reads one part at a time. Keep the file immutable for the life of this upload.
    public func uploadFile(
        _ url: URL, sourceID: String, purpose: String, contentType: String,
        name: String? = nil, sha256: String? = nil, resuming: Crate.Checkpoint? = nil,
        progress: @Sendable (Crate.Checkpoint) async throws -> Void = { _ in }
    ) async throws -> Crate.File {
        guard url.isFileURL else { throw Crate.ClientError.invalidURL }
        let file = try FileHandle(forReadingFrom: url)
        defer { try? file.close() }
        guard let size = Int(exactly: try file.seekToEnd()) else { throw Crate.ClientError.invalidInput }
        return try await transfer(size: size, sourceID: sourceID, purpose: purpose, contentType: contentType,
                                  name: name, sha256: sha256, resuming: resuming, progress: progress) { offset, length in
            try file.seek(toOffset: UInt64(offset))
            let bytes = try file.read(upToCount: length) ?? Data()
            guard bytes.count == length else { throw Crate.ClientError.invalidInput }
            return bytes
        }
    }

    private func transfer(
        size: Int, sourceID: String, purpose: String, contentType: String,
        name: String?, sha256: String?, resuming: Crate.Checkpoint?,
        progress: @Sendable (Crate.Checkpoint) async throws -> Void,
        read: (Int, Int) throws -> Data
    ) async throws -> Crate.File {
        try Task.checkCancellation()
        guard !sourceID.isEmpty else { throw Crate.ClientError.invalidInput }
        let state: Crate.Checkpoint
        var addresses = [Crate.PartAddress]()
        if let saved = resuming {
            guard saved.sourceID == sourceID, saved.totalBytes == size, saved.purpose == purpose,
                  saved.contentType == contentType, saved.sha256 == sha256, saved.name == name,
                  saved.partCount > 0, (0...Int(saved.partCount)).contains(saved.completedParts),
                  (0...size).contains(saved.sentBytes),
                  saved.completedParts != 0 || saved.sentBytes == 0,
                  saved.completedParts != saved.partCount || saved.sentBytes == size
            else { throw Crate.ClientError.invalidInput }
            _ = try fileKey(saved.key)
            state = saved
        } else {
            let upload = try await createUpload(.init(purpose: purpose, contentType: contentType,
                                                      size: String(size), sha256: sha256, name: name))
            guard let key = upload.file?.key, let count = upload.partCount, count > 0 else {
                throw Crate.ClientError.invalidResponse
            }
            _ = try fileKey(key)
            state = .init(key: key, sourceID: sourceID, totalBytes: size, purpose: purpose,
                          contentType: contentType, name: name, sha256: sha256, partCount: count)
            addresses = (upload.parts ?? []).reversed()
        }
        var checkpoint = state
        try await progress(checkpoint)
        while checkpoint.completedParts < checkpoint.partCount {
            try Task.checkCancellation()
            let number = Int32(checkpoint.completedParts + 1)
            if addresses.isEmpty {
                let last = number + min(checkpoint.partCount - number, 99)
                let more = try await getPartAddresses(.init(key: checkpoint.key, numbers: Array(number...last)))
                addresses = (more.parts ?? []).reversed()
            }
            guard let part = addresses.popLast(), part.number == number,
                  Int(part.offset ?? "0") == checkpoint.sentBytes,
                  let length = Int(part.size ?? ""), length >= 0, length <= size - checkpoint.sentBytes
            else { throw Crate.ClientError.invalidResponse }
            try await uploadPart(read(checkpoint.sentBytes, length), to: part)
            checkpoint.sentBytes += length
            checkpoint.completedParts += 1
            try await progress(checkpoint)
        }
        try Task.checkCancellation()
        guard checkpoint.sentBytes == size else { throw Crate.ClientError.invalidResponse }
        return try await completeUpload(.init(key: checkpoint.key))
    }
}

extension Crate {
    /// Persist only metadata and acknowledged progress. Signed URLs are never cached.
    public struct Checkpoint: Codable, Sendable {
        public let key: String
        public let sourceID: String
        public let totalBytes: Int
        public let purpose: String
        public let contentType: String
        public let name: String?
        public let sha256: String?
        public let partCount: Int32
        public fileprivate(set) var completedParts = 0
        public fileprivate(set) var sentBytes = 0
    }
}
