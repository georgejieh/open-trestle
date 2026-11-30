import Foundation
import XCTest
@testable import Auth

private struct FixedTime: TimeSource {
    let date: Date

    func now() -> Date {
        date
    }
}

final class TokenValidatorTests: XCTestCase {
    private let expiry = Date(timeIntervalSince1970: 1_700_000_000)

    func testValidOneSecondBeforeExpiry() {
        let validator = TokenValidator(time: FixedTime(date: expiry.addingTimeInterval(-1)))
        XCTAssertTrue(validator.isValid(Token(subject: "u1", expiresAt: expiry)))
    }

    func testInvalidAtExpiry() {
        let validator = TokenValidator(time: FixedTime(date: expiry))
        XCTAssertFalse(validator.isValid(Token(subject: "u1", expiresAt: expiry)))
    }
}
