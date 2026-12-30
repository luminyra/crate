import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
import Testing
import LuminyraCrate

private let base = URL(string: "https://gateway.test/api/")!

@Test func requestBinding() async throws {
    let client = try CrateClient(baseURL: base, accessToken: { "user" }, transport: { request in
        #expect(request.httpMethod == "POST")
        #expect(request.url?.absoluteString == base.absoluteString + "v1/files/app/id:partAddresses")
        #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer user")
        let sent = try #require(request.httpBody)
        let object = try JSONSerialization.jsonObject(with: sent) as? NSDictionary
        let expected = try JSONSerialization.jsonObject(with: Data(#"{"numbers":[1]}"#.utf8)) as? NSDictionary
        #expect(object == expected)
        return (Data(#"{}"#.utf8), HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    _ = try await client.getPartAddresses(.init(key: "app/id", numbers: [1]))
}

@Test func rejectsUnsafeCredentials() async throws {
    #expect(throws: Crate.ClientError.self) {
        _ = try CrateClient(baseURL: URL(string: "http://example.test/")!, accessToken: { nil })
    }
    for token in ["", "sk_x", "till_sk_x", "ward_sk_x", "parley_sk_x", "berth_enroll_x", "my-app_enroll_x", "Bearer bad", "x\r\ny"] {
        let client = try CrateClient(baseURL: base, accessToken: { token }, transport: { _ in
            Issue.record("Unexpected network call")
            throw CancellationError()
        })
        await #expect(throws: Crate.ClientError.self) {
            _ = try await client.getPartAddresses(.init(key: "app/id", numbers: [1]))
        }
    }
}

@Test func errorDetails() async throws {
    let client = try CrateClient(baseURL: base, accessToken: { "user" }, transport: { _ in
        let response = HTTPURLResponse(url: base, statusCode: 429, httpVersion: nil, headerFields: ["Retry-After": "7"])!
        return (Data(#"{"details":[{"reason":"RATE_LIMITED"}]}"#.utf8), response)
    })
    do {
        _ = try await client.getPartAddresses(.init(key: "app/id", numbers: [1]))
        Issue.record("Expected HTTP error")
    } catch let error as Crate.HTTPError {
        #expect(error.code == "RATE_LIMITED")
        #expect(error.status == 429)
        #expect(error.retryAfter == "7")
    }
}

private actor UploadHistory {
    var paths: [String] = []
    func add(_ path: String) { paths.append(path) }
}

@Test func uploadsMissingPartsAndFinalizes() async throws {
    let history = UploadHistory()
    let client = try CrateClient(baseURL: base, accessToken: { "user" }, transport: { request in
        let url = try #require(request.url)
        await history.add(url.path)
        let result: String
        if url.host == "storage.test" {
            #expect(request.httpMethod == "PUT")
            #expect(request.value(forHTTPHeaderField: "Authorization") == nil)
            #expect(request.value(forHTTPHeaderField: "Cookie") == nil)
            #expect(!request.httpShouldHandleCookies)
            #expect(request.httpBody == (url.path == "/1" ? Data([1, 2]) : Data([3])))
            result = ""
        } else {
            #expect(request.httpMethod == "POST")
            #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer user")
            switch url.path {
            case "/api/v1/files/uploads":
                result = #"{"file":{"key":"app/id"},"partCount":2,"parts":[{"number":1,"size":"2","method":"PUT","url":"https://storage.test/1"}]}"#
            case "/api/v1/files/app/id:partAddresses":
                result = #"{"parts":[{"number":2,"offset":"2","size":"1","method":"PUT","url":"https://storage.test/2"}]}"#
            case "/api/v1/files/app/id:complete":
                result = #"{"key":"app/id"}"#
            default:
                Issue.record("Unexpected path")
                throw CancellationError()
            }
        }
        return (Data(result.utf8), HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    let file = try await client.upload(Data([1, 2, 3]), purpose: "avatar", contentType: "image/png")
    #expect(file.key == "app/id")
    let paths = await history.paths
    #expect(paths == ["/api/v1/files/uploads", "/1", "/api/v1/files/app/id:partAddresses",
                      "/2", "/api/v1/files/app/id:complete"])
}

@Test func rejectsUnsafePartAndFileKey() async throws {
    let client = try CrateClient(baseURL: base, accessToken: { "user" }, transport: { _ in
        Issue.record("Unexpected network call")
        throw CancellationError()
    })
    await #expect(throws: Crate.ClientError.self) {
        try await client.uploadPart(Data([1]), to: .init(size: "1", method: "PUT", url: "https://storage.test/1",
                                                        headers: ["authorization": "sensitive"]))
    }
    await #expect(throws: Crate.ClientError.self) {
        _ = try await client.deleteFile(.init(key: "../x"))
    }
}

private actor SavePoint {
    var checkpoint: Crate.Checkpoint?
    func save(_ value: Crate.Checkpoint) { checkpoint = value }
}

@Test func resumesFileWithoutPersistingSignedAddress() async throws {
    let checkpoint = SavePoint()
    let source = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    try Data([1, 2, 3]).write(to: source)
    defer { try? FileManager.default.removeItem(at: source) }
    let history = UploadHistory()
    let client = try CrateClient(baseURL: base, accessToken: { "user" }, transport: { request in
        let url = try #require(request.url)
        await history.add(url.path)
        let result: String
        switch url.path {
        case "/api/v1/files/uploads":
            result = #"{"file":{"key":"app/id"},"partCount":2,"parts":[{"number":1,"size":"2","method":"PUT","url":"https://storage.test/1?signature=x"}]}"#
        case "/api/v1/files/app/id:partAddresses":
            let body = try JSONDecoder().decode([String: [Int32]].self, from: request.httpBody!)
            #expect(body["numbers"] == [2])
            result = #"{"parts":[{"number":2,"offset":"2","size":"1","method":"PUT","url":"https://storage.test/2"}]}"#
        case "/api/v1/files/app/id:complete": result = #"{"key":"app/id"}"#
        default:
            #expect(request.httpBody == (url.path == "/1" ? Data([1, 2]) : Data([3])))
            result = ""
        }
        return (Data(result.utf8), HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    await #expect(throws: CancellationError.self) {
        _ = try await client.uploadFile(source, sourceID: "v1", purpose: "avatar", contentType: "image/png") { value in
            await checkpoint.save(value)
            if value.sentBytes == 2 { throw CancellationError() }
        }
    }
    let stored = try #require(await checkpoint.checkpoint)
    let encoded = try JSONEncoder().encode(stored)
    #expect(!String(decoding: encoded, as: UTF8.self).contains("signature"))
    let saved = try JSONDecoder().decode(Crate.Checkpoint.self, from: encoded)
    await #expect(throws: Crate.ClientError.self) {
        _ = try await client.uploadFile(source, sourceID: "v2", purpose: "avatar", contentType: "image/png", resuming: saved)
    }
    _ = try await client.uploadFile(source, sourceID: "v1", purpose: "avatar", contentType: "image/png", resuming: saved)
    let paths = await history.paths
    #expect(paths == ["/api/v1/files/uploads", "/1", "/api/v1/files/app/id:partAddresses",
                      "/2", "/api/v1/files/app/id:complete"])
}
