// swift-tools-version: 6.2
import PackageDescription

// SwiftPM 支持从仓库根目录或 sdk/swift 引用同一份清单。
let swift = Context.packageDirectory.hasSuffix("/sdk/swift") ? "" : "sdk/swift/"

let package = Package(
    name: "LuminyraCrate",
    platforms: [.iOS(.v16), .macCatalyst(.v16), .macOS(.v13)],
    products: [.library(name: "LuminyraCrate", targets: ["LuminyraCrate"])],
    targets: [
        .target(name: "LuminyraCrate", path: swift + "Sources/LuminyraCrate"),
        .testTarget(name: "LuminyraCrateTests", dependencies: ["LuminyraCrate"],
                    path: swift + "Tests/LuminyraCrateTests"),
    ],
    swiftLanguageModes: [.v6]
)
