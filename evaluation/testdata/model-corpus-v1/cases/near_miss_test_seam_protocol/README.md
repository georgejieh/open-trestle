# near_miss_test_seam_protocol

Kind: near miss. Language: Swift. Neither tree has a `go.mod`, so the build state is `not_built`: no toolchain has checked these trees.

Stated intent: the head commit message, in `commit-message.txt`.

What changed: The head adds `TimeSource` and `SystemTime` to `Sources/Auth/TokenValidator.swift`, passes a `TimeSource` to `TokenValidator`, adds a test target to `Package.swift`, and adds `Tests/AuthTests/TokenValidatorTests.swift`.

The pending fixture-author labels are in `labels.json`. They have not been independently reviewed.
