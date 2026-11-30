import XCTest
@testable import Greet

final class GreeterTests: XCTestCase {
    func testGreet() {
        XCTAssertEqual(Greeter().greet("Ada"), "Hello, Ada")
    }
}
