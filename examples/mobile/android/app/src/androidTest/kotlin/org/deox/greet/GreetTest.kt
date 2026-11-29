package org.deox.greet

import androidx.test.core.app.ActivityScenario
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Test
import org.junit.runner.RunWith
import java.util.concurrent.atomic.AtomicInteger
import kotlin.concurrent.thread

// The app's tests, run in the emulator by examples/mobile/android/build.sh:
// the library's exports as the app calls them, from the test's thread,
// from the main thread through the activity, and from threads of the
// test's own. A JNIEnv used on another thread than its own aborts the
// process under CheckJNI, on in a debuggable app.
@RunWith(AndroidJUnit4::class)
class GreetTest {
    @Test
    fun add() {
        assertEquals(5, Greet.add(2, 3))
    }

    @Test
    fun sumParksInTheLibrary() {
        assertEquals(4950L, Greet.sum(100))
    }

    @Test
    fun hello() {
        assertEquals("hello, Kotlin", Greet.hello("Kotlin"))
        assertEquals("hello, world", Greet.hello("  "))
        assertEquals("hello, Zoë", Greet.hello("Zoë"))
    }

    @Test
    fun fromManyThreads() {
        val agreed = AtomicInteger()
        val threads = (0 until 8).map { i ->
            thread {
                if (Greet.sum(100L * i) == 100L * i * (100L * i - 1) / 2 && Greet.hello("$i") == "hello, $i") {
                    agreed.incrementAndGet()
                }
            }
        }
        threads.forEach { it.join() }
        assertEquals(8, agreed.get())
    }

    @Test
    fun theActivityShowsTheGreeting() {
        ActivityScenario.launch(MainActivity::class.java).use { scenario ->
            scenario.onActivity { activity ->
                assertEquals("hello, world", activity.greeting.text.toString())
            }
        }
    }
}
