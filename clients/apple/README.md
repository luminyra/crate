# LuminyraCrate

Swift 6.2 用户端 SDK，支持 iOS 16、Mac Catalyst 16 和 macOS 13 起的系统。提供文件上传、下载地址、文件列表和删除能力，运行时仅依赖系统框架。

## Swift Package Manager

在应用的 `Package.swift` 中引用相邻仓库，再把产品加入应用目标的依赖列表。

```swift
// Package.dependencies
.package(path: "../crate")

// Target.dependencies
.product(name: "LuminyraCrate", package: "crate")
```

远程集成使用仓库根地址 `https://github.com/luminyra/crate.git`，选择已包含此客户端的提交或标签。

## 使用

```swift
import Foundation
import LuminyraCrate

func example(baseURL: URL, token: @escaping Crate.AccessToken) async throws {
    let client = try CrateClient(baseURL: baseURL, accessToken: token)
    let result = try await client.listFiles()
    // 在应用中使用 result
    _ = result
}
```

已有 `Data` 时用 `try await client.upload(bytes, purpose: "avatar", contentType: "image/png")`。它按顺序上传、按需补取分片地址，全部成功后才确认完成。文件键为 `app/id` 两段。大文件可自行按 `offset` 和 `size` 切片，依次调用 `createUpload`、`getPartAddresses`、`uploadPart(_:to:)`、`completeUpload`。签名过期时重新获取地址。上传到存储端的 PUT 禁用 Cookie 和用户授权，严禁在自定义传输中追加身份头。

`baseURL` 使用可信 HTTPS 地址，允许路径前缀，只有回环地址允许 HTTP。`accessToken` 在需要认证时读取当前用户的原始访问令牌，不含 `Bearer ` 前缀。不要在应用中嵌入服务密钥。默认传输使用 `URLSession` 并拒绝重定向。测试可注入 `transport`，自定义传输也需拒绝重定向。

`Crate.ClientError` 表示客户端校验或响应格式错误。`Crate.HTTPError` 提供 `status`、`code`、`message`、原始 `details` 和 `retryAfter`。网络错误、取消和解码错误原样抛出。请避免记录完整响应内容。

所有方法见 [API.swift](Sources/LuminyraCrate/API.swift)。

## 维护接口

`clients/rpc.json` 是各端共用的用户接口清单。生成器依据 `api/proto` 的 HTTP 绑定和消息定义生成 Swift 方法、请求和响应类型。按 protobuf JSON 约定，64 位整数使用十进制字符串，时间戳使用 RFC 3339 字符串，字节使用 Base64 字符串。

使用 Node.js 在仓库根目录执行以下操作。只检查差异时保留 `--check`，更新 `API.swift` 时去掉该选项。应用构建无须 Node.js。

```sh
tmp=$(mktemp -d)
npm install --prefix "$tmp" --ignore-scripts protobufjs@8
NODE_PATH="$tmp/node_modules" node clients/apple/Tools/generate.cjs --check
```

在 Luminyra 工作区中，从本仓库根目录通过 `tug dev run -only crate -- swift test -j 2` 验证，远端需已配置 Swift 6.2。测试使用模拟传输，不访问真实用户数据。

### 大文件、断点和进度

```swift
let file = try await client.uploadFile(localURL, sourceID: contentFingerprint, purpose: "avatar",
                                       contentType: "image/png", resuming: saved) { point in
    try await store.save(point)
    await updateProgress(point.sentBytes, point.totalBytes)
}
```

`uploadFile` 每次只读一片。内存数据可用同参数的 `uploadResumable`。首次创建和每片 PUT 成功后回调 `Crate.Checkpoint`，仅含元数据、文件键与进度，不保存签名地址。按账号和文件隔离存储，完成后删除。取消任务或回调抛错会中止后续步骤，恢复时只为剩余分片重新取地址。所有分片已确认时只重试完成请求。

请用不可变内容的指纹作为 `sourceID`，重试前重新计算，上传中勿修改文件。SDK 核对指纹标识、大小与上传参数，不自行计算哈希。服务端多分片会忽略可选 `sha256`。上传会话过期时由应用决定是否重新创建。
