// The app's tests, run in the simulator by examples/mobile/ios/build.sh:
// the library's exports as the app calls them, from the main thread and
// from threads of the test's own.
import XCTest
@testable import Greet

final class GreetTests: XCTestCase {
    func testAdd() {
        XCTAssertEqual(Greet.add(2, 3), 5)
    }

    func testSumParksInTheLibrary() {
        XCTAssertEqual(Greet.sum(100), 4950)
    }

    func testHello() {
        XCTAssertEqual(Greet.hello("Swift"), "hello, Swift")
        XCTAssertEqual(Greet.hello("  "), "hello, world")
        XCTAssertEqual(Greet.hello("Zoë"), "hello, Zoë")
    }

    func testHelloLongerThanTheFirstBuffer() {
        let name = String(repeating: "x", count: 200)
        XCTAssertEqual(Greet.hello(name), "hello, " + name)
    }

    func testFromManyThreads() {
        let done = expectation(description: "every thread")
        done.expectedFulfillmentCount = 8
        for i in 0..<8 {
            Thread.detachNewThread {
                XCTAssertEqual(Greet.sum(Int64(100 * i)), Int64(100 * i * (100 * i - 1) / 2))
                XCTAssertEqual(Greet.hello("\(i)"), "hello, \(i)")
                done.fulfill()
            }
        }
        wait(for: [done], timeout: 30)
    }
}
