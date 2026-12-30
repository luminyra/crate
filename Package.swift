// swift-tools-version: 6.2
import PackageDescription

// SwiftPM 支持从仓库根目录或 clients/apple 引用同一份清单。
let apple = Context.packageDirectory.hasSuffix("/clients/apple") ? "" : "clients/apple/"

let package = Package(
    name: "LuminyraCrate",
    platforms: [.iOS(.v16), .macCatalyst(.v16), .macOS(.v13)],
    products: [.library(name: "LuminyraCrate", targets: ["LuminyraCrate"])],
    targets: [
        .target(name: "LuminyraCrate", path: apple + "Sources/LuminyraCrate"),
        .testTarget(name: "LuminyraCrateTests", dependencies: ["LuminyraCrate"],
                    path: apple + "Tests/LuminyraCrateTests"),
    ],
    swiftLanguageModes: [.v6]
)
