// The library's exports as Swift calls them. CGreet is the module the
// xcframework's module map makes of libgreet.h (build.sh).
import CGreet

enum Greet {
    /// a + b, computed by the library.
    static func add(_ a: Int32, _ b: Int32) -> Int32 {
        greet_add(a, b)
    }

    /// 0 + 1 + ... + (n - 1), summed by four tasks of the library's.
    static func sum(_ n: Int64) -> Int64 {
        greet_sum(n)
    }

    /// The greeting for name. The name crosses as a pointer and a
    /// length, and the greeting comes back in a buffer of ours, called
    /// again with a larger one when it did not fit.
    static func hello(_ name: String) -> String {
        var utf8 = Array(name.utf8)
        var cap = 64
        while true {
            var out = [UInt8](repeating: 0, count: cap)
            let n = Int(utf8.withUnsafeMutableBytes { input in
                out.withUnsafeMutableBytes { output in
                    greet_hello(input.baseAddress, UInt64(input.count), output.baseAddress, UInt64(cap))
                }
            })
            if n <= cap {
                return String(decoding: out[..<n], as: UTF8.self)
            }
            cap = n
        }
    }
}
