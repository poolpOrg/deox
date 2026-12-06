package org.deox.greet

import android.Manifest
import android.content.pm.PackageManager
import android.os.ParcelFileDescriptor
import androidx.test.core.app.ActivityScenario
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import java.util.concurrent.atomic.AtomicInteger
import kotlin.concurrent.thread

// The app's tests, run in the emulator by examples/mobile/android/build.sh:
// the library's exports as the app calls them, from the test's thread,
// from the main thread through the activity, and from threads of the
// test's own. A JNIEnv used on another thread than its own aborts the
// process under CheckJNI, on in a debuggable app. And std/audio's input
// on AAudio, which needs RECORD_AUDIO: the shell cannot record, and the
// app, granted the permission, can (docs/audio.md, step 6).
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

    @Test
    fun recordsWithThePermission() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        // The shell grants the app the permission its manifest declares,
        // as a user would, and is done once its output ends; the
        // activity is in front, so that the system does not silence a
        // recording from the background.
        val grant = instrumentation.uiAutomation
            .executeShellCommand("pm grant org.deox.greet android.permission.RECORD_AUDIO")
        val said = ParcelFileDescriptor.AutoCloseInputStream(grant).use { it.readBytes().decodeToString() }
        // A grant that did not take reads as that, and not as no audio.
        assertEquals(
            "pm grant: $said",
            PackageManager.PERMISSION_GRANTED,
            instrumentation.targetContext.checkSelfPermission(Manifest.permission.RECORD_AUDIO),
        )
        ActivityScenario.launch(MainActivity::class.java).use {
            val blocks = Greet.record(4)
            assertTrue("$blocks blocks captured", blocks >= 4)
        }
    }
}
