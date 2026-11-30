import Foundation

public struct Token {
    public let subject: String
    public let expiresAt: Date

    public init(subject: String, expiresAt: Date) {
        self.subject = subject
        self.expiresAt = expiresAt
    }
}

public struct TokenValidator {
    public init() {}

    /// Returns true while the token has not expired.
    public func isValid(_ token: Token) -> Bool {
        Date() < token.expiresAt
    }
}
