package org.deox.greet

// The library's exports as Kotlin calls them. Each is a native method
// of this object, which JNI finds in libgreet.so by its name,
// Java_org_deox_greet_Greet_add and so on (examples/mobile/greet/greet_jni.dx).
object Greet {
    init {
        System.loadLibrary("greet")
    }

    /** a + b, computed by the library. */
    @JvmStatic external fun add(a: Int, b: Int): Int

    /** 0 + 1 + ... + (n - 1), summed by four tasks of the library's. */
    @JvmStatic external fun sum(n: Long): Long

    /** The greeting for name; the strings cross through the JNIEnv. */
    @JvmStatic external fun hello(name: String): String
}
