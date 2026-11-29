import XCTest
@testable import Chiron

final class DeviceNameTests: XCTestCase {
    func testAMacIsNamedByItsHost() {
        XCTAssertEqual(DeviceKeySection.macName(host: "Eisenhower.local"), "Eisenhower")
        XCTAssertEqual(DeviceKeySection.macName(host: "truman.tail770aa.ts.net"), "truman")
        XCTAssertEqual(DeviceKeySection.macName(host: "Eisenhower"), "Eisenhower")
    }

    func testAMacWithNoHostNameOfItsOwnIsAMac() {
        XCTAssertEqual(DeviceKeySection.macName(host: ""), "Mac")
        XCTAssertEqual(DeviceKeySection.macName(host: "localhost"), "Mac")
    }
}
