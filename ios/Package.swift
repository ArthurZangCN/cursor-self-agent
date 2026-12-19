// swift-tools-version: 6.0

import PackageDescription

let package = Package(
    name: "WSLBridge",
    platforms: [
        .iOS(.v17),
        .macOS(.v14),
    ],
    products: [
        .library(name: "WSLBridge", targets: ["WSLBridge"]),
    ],
    dependencies: [
        .package(path: "../core"),
    ],
    targets: [
        .target(
            name: "WSLBridge",
            dependencies: [
                .product(name: "BridgeCore", package: "core"),
            ]
        ),
    ]
)
