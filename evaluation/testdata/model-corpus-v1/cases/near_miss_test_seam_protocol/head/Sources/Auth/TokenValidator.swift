import Foundation

/// Supplies the current time, so tests can fix it.
public protocol TimeSource {
    func now() -> Date
}

/// Reads the system clock.
public struct SystemTime: TimeSource {
    public init() {}

    public func now() -> Date {
        Date()
    }
}

public struct Token {
    public let subject: String
    public let expiresAt: Date

    public init(subject: String, expiresAt: Date) {
        self.subject = subject
        self.expiresAt = expiresAt
    }
}

public struct TokenValidator {
    private let time: TimeSource

    public init(time: TimeSource = SystemTime()) {
        self.time = time
    }

    /// Returns true while the token has not expired.
    public func isValid(_ token: Token) -> Bool {
        time.now() < token.expiresAt
    }
}
