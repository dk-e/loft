// swift-tools-version:5.10
import PackageDescription

let package = Package(
    name: "Loft",
    platforms: [.macOS(.v14)],
    targets: [
        .executableTarget(name: "Loft", path: "Sources/Loft")
    ]
)
