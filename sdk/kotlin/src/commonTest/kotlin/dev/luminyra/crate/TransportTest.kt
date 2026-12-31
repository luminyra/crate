package dev.luminyra.crate

import io.ktor.network.selector.SelectorManager
import io.ktor.network.sockets.*
import io.ktor.utils.io.*
import kotlin.test.*
import kotlinx.coroutines.*
import kotlinx.coroutines.channels.Channel
import kotlinx.io.IOException

/** The platform's own HTTP client against raw sockets on this machine. */
class TransportTest {
    private class Request(val head: String, val body: String) {
        val path = head.substringAfter(' ').substringBefore(' ')
        fun header(name: String) = head.lines().firstOrNull { it.startsWith("$name:", ignoreCase = true) }?.substringAfter(':')?.trim()
    }

    /** A null answer drops the connection. */
    private fun serve(answer: suspend (Request) -> String?, test: suspend CoroutineScope.(url: String, seen: List<Request>, gone: Channel<Unit>) -> Unit) =
        runBlocking {
            val selector = SelectorManager(Dispatchers.Default)
            val server = aSocket(selector).tcp().bind("127.0.0.1", 0)
            val seen = mutableListOf<Request>()
            val gone = Channel<Unit>(Channel.UNLIMITED)
            val serving = launch(Dispatchers.Default) {
                while (true) {
                    val socket = server.accept()
                    launch {
                        val input = socket.openReadChannel()
                        val output = socket.openWriteChannel()
                        try {
                            while (true) {
                                var line = input.readLine() ?: break
                                val head = buildString {
                                    while (line.isNotEmpty()) {
                                        appendLine(line)
                                        line = input.readLine() ?: ""
                                    }
                                }
                                val length = Request(head, "").header("Content-Length")?.toInt() ?: 0
                                val request = Request(head, input.readByteArray(length).decodeToString())
                                seen += request
                                val watch = launch {
                                    try { input.awaitContent() } catch (_: IOException) {}
                                    if (input.isClosedForRead) gone.send(Unit)
                                }
                                val reply = answer(request) ?: break
                                watch.cancelAndJoin()
                                output.writeStringUtf8(reply)
                                output.flush()
                            }
                        } catch (_: IOException) {
                        } finally {
                            socket.close()
                        }
                    }
                }
            }
            try {
                withTimeout(20_000) { test("http://127.0.0.1:${(server.localAddress as InetSocketAddress).port}", seen, gone) }
            } finally {
                serving.cancel()
                server.close()
                selector.close()
            }
        }

    private fun reply(body: String, status: String = "200 OK", vararg headers: String) =
        (listOf("HTTP/1.1 $status", "Content-Length: ${body.length}") + headers).joinToString("\r\n", postfix = "\r\n\r\n") + body

    @Test fun partsArriveAsSigned() = serve({ reply("") }) { url, seen, _ ->
        val query = "X-Amz-Credential=a%2Fb%2Bc&X-Amz-SignedHeaders=content-length%3Bhost&partNumber=1&X-Amz-Signature=0f"
        val bytes = ByteArray(3 shl 20) { 'x'.code.toByte() }
        putPart(PartAddress(1, size = "${bytes.size}", method = "PUT", url = "$url/u/f%20%2B(1).txt?$query",
            headers = mapOf("Content-Type" to "text/plain", "X-Amz-Checksum-Sha256" to "ab+/=")), bytes)
        val request = seen.single()
        assertEquals("/u/f%20%2B(1).txt?$query", request.path)
        assertEquals("text/plain", request.header("Content-Type"))
        assertEquals("ab+/=", request.header("X-Amz-Checksum-Sha256"))
        assertEquals(bytes.size, request.body.length)
        assertNull(request.header("Authorization"))
        assertNull(request.header("Transfer-Encoding"))
    }

    @Test fun rejectedPartsAreNotRepeated() = serve({ reply("", "403 Forbidden") }) { url, seen, _ ->
        val part = PartAddress(1, size = "1", method = "PUT", url = "$url/a")
        assertEquals(403, assertFailsWith<HttpError> { putPart(part, ByteArray(1)) }.status)
        assertEquals(1, seen.size)
        assertFailsWith<IllegalArgumentException> { putPart(part.copy(url = "http://bucket.test/a"), ByteArray(1)) }
        assertFailsWith<IllegalArgumentException> { putPart(part.copy(headers = mapOf("Cookie" to "a")), ByteArray(1)) }
    }
}
