# Crate for Kotlin, Android and iOS

Upload, list, download and delete the current user’s files.

## Local integration

This Kotlin Multiplatform library runs on the JVM, Android 8 (API 26) or newer, and iOS on arm64 devices and simulators. It is built with JDK 17, Kotlin 2.5.0, Ktor 3.6.3 and Android Gradle Plugin 9.5.3, so the build needs the Android SDK, also for a JVM app. Add the build in `settings.gradle.kts`, adjusting the path to your checkout.

```kotlin
includeBuild("../crate/sdk/kotlin") { name = "luminyra-crate" }
```

Keep the name, which tells the SDKs of different services apart. In the module's `build.gradle.kts`, use the local dependency with Google's Maven repository and Maven Central enabled. In a multiplatform module it belongs to `commonMain`.

```kotlin
dependencies {
    implementation("dev.luminyra:luminyra-crate:local")
}
```

An Android app needs compile SDK 37 or newer. If its root project already selects Kotlin 2.5.0, keep that setting. Otherwise, the `apply false` declaration updates the Kotlin compiler used by Android Gradle Plugin 9.5.3 so it can read the SDK's metadata.

```kotlin
plugins {
    id("com.android.application") version "9.5.3"
    kotlin("jvm") version "2.5.0" apply false
}

android {
    compileSdk { version = release(37) { minorApiLevel = 1 } }
    defaultConfig { minSdk = 26 }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}
```

Android apps need `android.permission.INTERNET`. Use the HTTPS endpoint for your deployment. Cleartext is allowed only on loopback. The suspending token provider supplies the current user access token without a Bearer prefix. Never embed service keys in an app.

```kotlin
import dev.luminyra.crate.*

suspend fun example(endpoint: String, token: suspend () -> String?, bytes: ByteArray): File {
    val client = CrateClient(endpoint, token)
    return client.upload(CreateUploadRequest(
        purpose = "docs", name = "note.txt", contentType = "text/plain"
    ), bytes)
}
```

Choose a purpose configured for your app. For large files, supply `size` and a suspending `read(offset, length)` callback to `upload`. Read exactly one part at a time. `onProgress` reports completed bytes.
The helper requests missing addresses and retries an expired PUT once with a new address. A failed transfer triggers best-effort cleanup. A lost completion response requires checking file state before retrying. Uploads use a separate storage client. Keep that client free of authentication interceptors and never log signed URLs.

Coroutine cancellation cancels the underlying HTTP call. Catch `HttpError` for service failures and inspect `status`, `code` and `retryAfter`. Other network failures throw `kotlinx.io.IOException`, which is `java.io.IOException` on the JVM and Android. Avoid logging tokens, response details or request bodies. The SDK disables redirects and automatic connection retries. A request takes at most 30 seconds, plus the wait of a long poll, and file transfers any time. Requests go through OkHttp on the JVM and Android and through URLSession on iOS. You can pass a Ktor `HttpClient` of your own, without the `HttpCookies` and `HttpRedirect` plugins. If it has `HttpTimeout`, its limits apply instead.

## Contract

The generated [CrateClient and models](src/commonMain/kotlin/dev/luminyra/crate/CrateClient.kt) follow ProtoJSON. Pass 64-bit integers as decimal strings. An enumeration keeps a value that this version does not know, so give every `when` an `else` branch. Review user permissions before changing the [RPC list](../../sdk/contract/rpc.json). After editing that list or the [service definitions](../../api/proto/), regenerate from the repository root. One [generator](../typescript/tool/generate.mjs) writes all three clients.

```sh
cd sdk/typescript
npm ci
npm run generate
```

Gradle uses the checked-in sources directly and does not require Node.js.

## Resuming a transfer

```kotlin
val file = client.uploadResumable(
    request, scope = profileScope, sourceId = contentHash,
    checkpoint = loadCheckpoint(), save = { saveCheckpoint(it) },
    onProgress = { sent, total -> reportBytes(sent, total) },
) { offset, length -> readExactly(offset, length) }
```

Use an immutable input and a stable source identity such as a content hash. Scope the checkpoint to the server, app and account. Provide the exact same request and identity when resuming. Only run one transfer per checkpoint. Store the serializable `UploadCheckpoint` atomically in trusted app storage. It contains file metadata and a key, never signed addresses. Each successful PUT advances the checkpoint before reporting progress. A resume reports the already accepted byte count and fetches fresh addresses for remaining parts. Each part must fit a byte array.

`uploadResumable` retains the pending upload on interruption, including cancellation. The server's completion window still applies. A null save clears the checkpoint after confirmed completion. If all bytes were accepted and completion is uncertain, first check the file state. Delete an abandoned pending upload explicitly with `deleteFile`.

## Tests

From the Luminyra workspace root run `tug dev run -C crate/sdk/kotlin -- gradle test`. Tests use a simulated transport and local sockets, and require no credentials. On a Mac, `gradle iosSimulatorArm64Test` runs them on an iOS simulator, and `-Pios.simulator=<name>` on one that has already started.
