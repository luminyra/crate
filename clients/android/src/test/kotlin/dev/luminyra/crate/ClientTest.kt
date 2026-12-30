package dev.luminyra.crate

import kotlin.test.*
import kotlinx.coroutines.runBlocking
import okhttp3.*
import okhttp3.ResponseBody.Companion.toResponseBody
import okio.Buffer

class ClientTest {
    private val base = "https://api.test/gateway"
    private fun mock(handler: (Request) -> Response) = OkHttpClient.Builder()
        .addInterceptor { handler(it.request()) }.build()

    private fun Request.reply(json: String = "{}", status: Int = 200) = Response.Builder()
        .request(this).protocol(Protocol.HTTP_1_1).code(status).message("test")
        .body(json.toResponseBody()).build()

    private fun Request.text() = Buffer().also { body!!.writeTo(it) }.readUtf8()

    @Test fun rejectServiceCredentialsBeforeTransport() = runBlocking {
        val client = mock { error("Unexpected transport call") }
        for (token in listOf("sk_test", "ward_sk_test", "till_sk_test", "parley_sk_test", "berth_enroll_x", "my-app_enroll_x", "mk_bad", "a b")) {
            val http = ServiceHttp(base, { token }, client)
            assertFailsWith<IllegalArgumentException> { http.request<Unit>("GET", "/test") }
        }
    }

    @Test fun readErrorDetailsAndBackoff() = runBlocking {
        val client = mock {
            it.reply("""{"message":"slow","details":[{"reason":"LIMIT"}]}""", 429)
                .newBuilder().header("Retry-After", "10").build()
        }
        val http = ServiceHttp(base, { "user" }, client)
        val error = assertFailsWith<HttpError> { http.request<Unit>("GET", "/test") }
        assertEquals(429, error.status)
        assertEquals("LIMIT", error.code)
        assertEquals("10", error.retryAfter)
    }

    @Test fun multipartStorageDoesNotInheritApiCredentials() = runBlocking {
        val api = mutableListOf<Request>()
        val storage = mutableListOf<Request>()
        val client = CrateClient(base, { "user" }, mock {
            api += it
            when (api.size) {
                1 -> it.reply("""{"file":{"key":"u/f"},"partCount":2,"partSize":"2","parts":[
                    {"number":1,"size":"2","method":"PUT","url":"https://bucket.test/1","headers":{"X-Part":"1"}}]}""")
                2 -> it.reply("""{"parts":[{"number":2,"offset":"2","size":"1","method":"PUT","url":"https://bucket.test/2"}]}""")
                else -> it.reply("""{"key":"u/f","status":"FILE_STATUS_READY"}""")
            }
        })
        val file = client.upload(CreateUploadRequest(purpose = "docs"), "abc".encodeToByteArray(),
            mock { storage += it; it.reply("") })
        assertEquals(FileStatus.FILE_STATUS_READY, file.status)
        assertTrue(api.all { it.header("Authorization") == "Bearer user" })
        assertTrue(storage.all { it.header("Authorization") == null && it.header("Cookie") == null })
        assertEquals("1", storage.first().header("X-Part"))
        assertEquals(listOf("ab", "c"), storage.map { it.text() })
        assertEquals("/gateway/v1/files/u/f:complete", api.last().url.encodedPath)
        assertEquals("""{"numbers":[2]}""", api[1].text())
    }

    @Test fun resumeOnlyTheMissingPartsAndIsolateSources() = runBlocking {
        val api = mutableListOf<Request>()
        val client = CrateClient(base, { "user" }, mock {
            api += it
            when (api.size) {
                1 -> it.reply("""{"file":{"key":"u/a"},"partCount":2,"partSize":"2","parts":[
                    {"number":1,"size":"2","method":"PUT","url":"https://bucket.test/1"},
                    {"number":2,"size":"1","offset":"2","method":"PUT","url":"https://bucket.test/old"}]}""")
                2 -> it.reply("""{"parts":[{"number":2,"offset":"2","size":"1","method":"PUT","url":"https://bucket.test/fresh"}]}""")
                else -> it.reply("""{"key":"u/a"}""")
            }
        })
        val puts = mutableListOf<String>()
        val bucket = mock {
            puts += it.url.encodedPath
            it.reply("", if (it.url.encodedPath == "/old") 503 else 200)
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
        assertEquals("""{"numbers":[2]}""", api[1].text())
    }

    @Test fun completedPartsAreKeptIfCompletionResponseIsLost() = runBlocking {
        val input = CreateUploadRequest(size = "2")
        var saved: UploadCheckpoint? = UploadCheckpoint("p", "s", input, "u/a", 1, 2, 2)
        val requests = mutableListOf<String>()
        val client = CrateClient(base, { "user" }, mock {
            requests += it.url.encodedPath
            it.reply("{}", 503)
        })
        assertFailsWith<HttpError> {
            client.uploadResumable(input, "p", "s", saved, save = { saved = it }) { _, _ -> error("No read") }
        }
        assertEquals(2L, saved?.bytesSent)
        assertEquals(listOf("/gateway/v1/files/u/a:complete"), requests)
    }

    @Test fun expiredSinglePartResignsOnceWithoutRereading() = runBlocking {
        val requests = mutableListOf<Request>()
        val client = CrateClient(base, { "user" }, mock {
            requests += it
            when (requests.size) {
                1 -> it.reply("""{"file":{"key":"u/a"},"partCount":1,"partSize":"1","parts":[
                    {"number":1,"size":"1","method":"PUT","url":"https://bucket.test/old"}]}""")
                2 -> it.reply("""{"parts":[{"number":1,"size":"1","method":"PUT","url":"https://bucket.test/new"}]}""")
                else -> it.reply("""{"key":"u/a"}""")
            }
        })
        var reads = 0
        val progress = mutableListOf<Long>()
        val storage = mock { it.reply("", if (it.url.encodedPath == "/old") 403 else 200) }
        client.uploadResumable(CreateUploadRequest(size = "1"), "p", "s", storageClient = storage,
            save = {}, onProgress = { sent, _ -> progress += sent }) { _, length ->
            reads++
            ByteArray(length)
        }
        assertEquals(1, reads)
        assertEquals(listOf(1L), progress)
        assertEquals("""{"numbers":[1]}""", requests[1].text())
        assertEquals(3, requests.size)
    }
}
