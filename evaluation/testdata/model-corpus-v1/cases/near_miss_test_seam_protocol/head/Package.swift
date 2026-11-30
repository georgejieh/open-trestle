// swift-tools-version:5.9
import PackageDescription

let package = Package(
    name: "Auth",
    targets: [
        .target(name: "Auth"),
        .testTarget(name: "AuthTests", dependencies: ["Auth"]),
    ]
)
