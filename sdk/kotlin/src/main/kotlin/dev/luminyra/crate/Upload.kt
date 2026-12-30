package dev.luminyra.crate

import kotlinx.serialization.Serializable
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody

// Do not inherit the API client's interceptors or session for a different origin.
private val storage by lazy { OkHttpClient().isolated(transfer = true) }

/** Send a single part. The address grants access and must not be logged. */
suspend fun putPart(part: PartAddress, bytes: ByteArray, storageClient: OkHttpClient? = null) {
    require(part.method == "PUT" && part.size?.toLongOrNull() == bytes.size.toLong())
    val target = endpoint(requireNotNull(part.url))
    val request = Request.Builder().url(target).put(bytes.toRequestBody())
    part.headers.orEmpty().forEach { (name, value) ->
        require(name.lowercase() !in setOf("authorization", "proxy-authorization", "cookie", "host")) {
            "Invalid storage header"
        }
        request.header(name, value)
    }
    val transport = storageClient?.isolated(transfer = true) ?: storage
    transport.execute(request.build()) { response, _ ->
        if (!response.isSuccessful) throw HttpError(response.code, "UPLOAD_FAILED", "Storage rejected part")
    }
}

/** Only one part is held in memory. The reader must return exactly length bytes. */
suspend fun CrateClient.upload(
    input: CreateUploadRequest,
    storageClient: OkHttpClient? = null,
    onProgress: (sent: Long, total: Long) -> Unit = { _, _ -> },
    read: suspend (offset: Long, length: Int) -> ByteArray,
): File {
    require((input.size?.toLongOrNull() ?: 0) > 0)
    val plan = createUpload(input)
    val key = checkNotNull(plan.file?.key)
    try {
        val start = plan.checkpoint(input, key, "temporary", "temporary")
        sendParts(start, plan.parts.orEmpty(), storageClient, {}, onProgress, read)
    } catch (failure: Throwable) {
        withContext(NonCancellable) {
            runCatching { withTimeout(10_000) { deleteFile(DeleteFileRequest(key)) } }
                .exceptionOrNull()?.let { failure.addSuppressed(it) }
        }
        throw failure
    }
    // A lost completion response is ambiguous. Do not delete a possibly completed file.
    return completeUpload(CompleteUploadRequest(key))
}

suspend fun CrateClient.upload(
    input: CreateUploadRequest,
    bytes: ByteArray,
    storageClient: OkHttpClient? = null,
    onProgress: (sent: Long, total: Long) -> Unit = { _, _ -> },
): File = upload(input.copy(size = bytes.size.toString()), storageClient, onProgress) { offset, length ->
    bytes.copyOfRange(offset.toInt(), offset.toInt() + length)
}

/** Store this per user and immutable source. Never store presigned URLs. */
@Serializable
data class UploadCheckpoint(
    val scope: String, val sourceId: String, val input: CreateUploadRequest,
    val key: String, val partCount: Int, val partSize: Long, val nextPart: Int = 1,
) {
    init {
        val size = requireNotNull(input.size?.toLongOrNull())
        require(scope.isNotBlank() && sourceId.isNotBlank() && key.isNotBlank())
        require(size > 0 && partSize in 1..Int.MAX_VALUE.toLong())
        require(partCount in 1..10_000 && partCount.toLong() == (size - 1) / partSize + 1)
        require(nextPart in 1..(partCount + 1))
    }

    val bytesSent: Long get() = minOf((nextPart - 1) * partSize, input.size!!.toLong())
    override fun toString() = "UploadCheckpoint([redacted])"
}

private fun CreateUploadResponse.checkpoint(
    input: CreateUploadRequest, key: String, scope: String, sourceId: String,
) = UploadCheckpoint(scope, sourceId, input, key, checkNotNull(partCount), checkNotNull(partSize?.toLongOrNull()))

/** Persist before sending any bytes and after each accepted part. Clear only after completion. */
suspend fun CrateClient.uploadResumable(
    input: CreateUploadRequest,
    scope: String,
    sourceId: String,
    checkpoint: UploadCheckpoint? = null,
    storageClient: OkHttpClient? = null,
    save: suspend (UploadCheckpoint?) -> Unit,
    onProgress: (sent: Long, total: Long) -> Unit = { _, _ -> },
    read: suspend (offset: Long, length: Int) -> ByteArray,
): File {
    require(scope.isNotBlank() && sourceId.isNotBlank() && (input.size?.toLongOrNull() ?: 0) > 0)
    val parts: List<PartAddress>
    val start: UploadCheckpoint
    if (checkpoint == null) {
        val plan = createUpload(input)
        start = plan.checkpoint(input, checkNotNull(plan.file?.key), scope, sourceId)
        parts = plan.parts.orEmpty()
        save(start)
    } else {
        require(checkpoint.scope == scope && checkpoint.sourceId == sourceId && checkpoint.input == input) {
            "Upload source or scope changed"
        }
        start = checkpoint
        parts = emptyList()
        onProgress(start.bytesSent, input.size!!.toLong())
    }
    sendParts(start, parts, storageClient, save, onProgress, read)
    val file = completeUpload(CompleteUploadRequest(start.key))
    check(file.key == start.key)
    save(null)
    return file
}

private suspend fun CrateClient.sendParts(
    start: UploadCheckpoint,
    addresses: List<PartAddress>,
    storageClient: OkHttpClient?,
    persist: suspend (UploadCheckpoint) -> Unit,
    onProgress: (Long, Long) -> Unit,
    read: suspend (Long, Int) -> ByteArray,
) {
    val (key, count, partSize) = Triple(start.key, start.partCount, start.partSize)
    val size = start.input.size!!.toLong()
    val parts = addresses.associateBy { it.number }.toMutableMap()
    var offset = start.bytesSent
    for (number in start.nextPart..count) {
        if (number !in parts) {
            val numbers = (number..minOf(number + 99, count)).filterNot { it in parts }
            val batch = getPartAddresses(GetPartAddressesRequest(key, numbers))
            batch.parts.orEmpty().forEach { parts[it.number] = it }
        }
        val part = checkNotNull(parts.remove(number))
        val length = minOf(size - offset, partSize)
        check((part.offset ?: "0").toLongOrNull() == offset && part.size?.toLongOrNull() == length)
        val data = read(offset, length.toInt())
        try {
            putPart(part, data, storageClient)
        } catch (error: HttpError) {
            // A previously signed part may have expired while earlier parts were uploading.
            if (error.status != 403) throw error
            val fresh = getPartAddresses(GetPartAddressesRequest(key, listOf(number))).parts.orEmpty().single()
            check(fresh.number == number && (fresh.offset ?: "0").toLongOrNull() == offset)
            putPart(fresh, data, storageClient)
        }
        offset += length
        persist(start.copy(nextPart = number + 1))
        onProgress(offset, size)
    }
}

internal fun fileKey(key: String): String {
    val parts = key.split('/')
    require(parts.size == 2) { "Expected a two-part Crate file key" }
    return parts.joinToString("/") { segment(it) }
}
