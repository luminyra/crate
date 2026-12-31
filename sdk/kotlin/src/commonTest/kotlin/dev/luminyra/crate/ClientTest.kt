package dev.luminyra.crate

import io.ktor.client.HttpClient
import io.ktor.client.engine.mock.MockEngine
import io.ktor.client.engine.mock.respond
import io.ktor.client.plugins.HttpTimeoutCapability
import io.ktor.client.plugins.HttpTimeoutConfig
import kotlin.test.*
import kotlinx.coroutines.runBlocking

class ClientTest {
    private val base = "https://api.test/gateway"

    @Test fun rejectServiceCredentialsBeforeTransport() = runBlocking {
        val client = mock { error("Unexpected transport call") }
        for (token in listOf("sk_test", "ward_sk_test", "till_sk_test", "parley_sk_test", "berth_enroll_x", "my-app_enroll_x", "mk_bad", "a b")) {
            val http = ServiceHttp(base, { token }, client)
            assertFailsWith<IllegalArgumentException> { http.request<Unit>("GET", "/test") }
        }
    }

    @Test fun readErrorDetailsAndBackoff() = runBlocking {
        val client = mock {
            Reply("""{"message":"slow","details":[{"reason":"LIMIT"}]}""", 429, "Retry-After" to "10")
        }
        val http = ServiceHttp(base, { "user" }, client)
        val error = assertFailsWith<HttpError> { http.request<Unit>("GET", "/test") }
        assertEquals(429, error.status)
        assertEquals("LIMIT", error.code)
        assertEquals("10", error.retryAfter)
    }

    @Test fun multipartStorageDoesNotInheritApiCredentials() = runBlocking {
        val api = mutableListOf<Sent>()
        val storage = mutableListOf<Sent>()
        val client = CrateClient(base, { "user" }, mock {
            api += it
            when (api.size) {
                1 -> Reply("""{"file":{"key":"u/f"},"partCount":2,"partSize":"2","parts":[
                    {"number":1,"size":"2","method":"PUT","url":"https://bucket.test/1","headers":{"X-Part":"1"}}]}""")
                2 -> Reply("""{"parts":[{"number":2,"offset":"2","size":"1","method":"PUT","url":"https://bucket.test/2"}]}""")
                else -> Reply("""{"key":"u/f","status":"FILE_STATUS_READY"}""")
            }
        })
        val file = client.upload(CreateUploadRequest(purpose = "docs"), "abc".encodeToByteArray(),
            mock { storage += it; Reply("") })
        assertEquals(FileStatus.FILE_STATUS_READY, file.status)
        assertTrue(api.all { it.headers["Authorization"] == "Bearer user" })
        assertTrue(storage.all { it.headers["Authorization"] == null && it.headers["Cookie"] == null })
        assertEquals("1", storage.first().headers["X-Part"])
        assertEquals(listOf("ab", "c"), storage.map { it.body })
        assertEquals("/gateway/v1/files/u/f:complete", api.last().url.encodedPath)
        assertEquals("""{"numbers":[2]}""", api[1].body)
    }

    @Test fun resumeOnlyTheMissingPartsAndIsolateSources() = runBlocking {
        val api = mutableListOf<Sent>()
        val client = CrateClient(base, { "user" }, mock {
            api += it
            when (api.size) {
                1 -> Reply("""{"file":{"key":"u/a"},"partCount":2,"partSize":"2","parts":[
                    {"number":1,"size":"2","method":"PUT","url":"https://bucket.test/1"},
                    {"number":2,"size":"1","offset":"2","method":"PUT","url":"https://bucket.test/old"}]}""")
                2 -> Reply("""{"parts":[{"number":2,"offset":"2","size":"1","method":"PUT","url":"https://bucket.test/fresh"}]}""")
                else -> Reply("""{"key":"u/a"}""")
            }
        })
        val puts = mutableListOf<String>()
        val bucket = mock {
            puts += it.url.encodedPath
            Reply("", if (it.url.encodedPath == "/old") 503 else 200)
        }
        val input = CreateUploadRequest(size = "3")
        var saved: UploadCheckpoint? = null
        val progress = mutableListOf<Long>()
        suspend fun transfer(scope: String) = client.uploadResumable(input, scope, "source-v1", saved, bucket,
            save = { saved = it }, onProgress = { sent, _ -> progress += sent }) { _, length -> ByteArray(length) }
        assertFailsWith<HttpError> { transfer("profile") }
        val record = codec.encodeToString(UploadCheckpoint.serializer(), assertNotNull(saved))
        assertFalse(record.contains("bucket.test"))
        saved = codec.decodeFromString(UploadCheckpoint.serializer(), record)
        assertEquals(2L, saved?.bytesSent)
        assertFailsWith<IllegalArgumentException> { transfer("other") }
        assertEquals(1, api.size)
        assertEquals("u/a", transfer("profile").key)
        assertNull(saved)
        assertEquals(listOf("/1", "/old", "/fresh"), puts)
        assertEquals(listOf(2L, 2L, 3L), progress)
        assertEquals("""{"numbers":[2]}""", api[1].body)
    }

    @Test fun completedPartsAreKeptIfCompletionResponseIsLost() = runBlocking {
        val input = CreateUploadRequest(size = "2")
        var saved: UploadCheckpoint? = UploadCheckpoint("p", "s", input, "u/a", 1, 2, 2)
        val requests = mutableListOf<String>()
        val client = CrateClient(base, { "user" }, mock {
            requests += it.url.encodedPath
            Reply("{}", 503)
        })
        assertFailsWith<HttpError> {
            client.uploadResumable(input, "p", "s", saved, save = { saved = it }) { _, _ -> error("No read") }
        }
        assertEquals(2L, saved?.bytesSent)
        assertEquals(listOf("/gateway/v1/files/u/a:complete"), requests)
    }

    @Test fun expiredSinglePartResignsOnceWithoutRereading() = runBlocking {
        val requests = mutableListOf<Sent>()
        val client = CrateClient(base, { "user" }, mock {
            requests += it
            when (requests.size) {
                1 -> Reply("""{"file":{"key":"u/a"},"partCount":1,"partSize":"1","parts":[
                    {"number":1,"size":"1","method":"PUT","url":"https://bucket.test/old"}]}""")
                2 -> Reply("""{"parts":[{"number":1,"size":"1","method":"PUT","url":"https://bucket.test/new"}]}""")
                else -> Reply("""{"key":"u/a"}""")
            }
        })
        var reads = 0
        val progress = mutableListOf<Long>()
        val storage = mock { Reply("", if (it.url.encodedPath == "/old") 403 else 200) }
        client.uploadResumable(CreateUploadRequest(size = "1"), "p", "s", storageClient = storage,
            save = {}, onProgress = { sent, _ -> progress += sent }) { _, length ->
            reads++
            ByteArray(length)
        }
        assertEquals(1, reads)
        assertEquals(listOf(1L), progress)
        assertEquals("""{"numbers":[1]}""", requests[1].body)
        assertEquals(3, requests.size)
    }

    @Test fun limitsRequestsButNotTransfers() = runBlocking {
        val limits = mutableListOf<Long?>()
        val client = HttpClient(MockEngine {
            limits += it.getCapabilityOrNull(HttpTimeoutCapability)?.requestTimeoutMillis
            respond("{}")
        })
        val http = ServiceHttp(base, { "user" }, client)
        http.request<Unit>("GET", "/test")
        http.request<Unit>("GET", "/test", waitMs = 60_000)
        http.request<ByteArray>("GET", "/test", transfer = true)
        putPart(PartAddress(1, size = "1", method = "PUT", url = "https://bucket.test/1"), ByteArray(1), client)
        val unlimited = HttpTimeoutConfig.INFINITE_TIMEOUT_MS
        assertEquals(listOf<Long?>(30_000, 90_000, unlimited, unlimited), limits)
    }
}
