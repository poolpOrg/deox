# Two phone apps over one deoxlang library

`greet/` is a deoxlang package built as a library, and `ios/` and
`android/` are an app each over it, whose interfaces are SwiftUI's and
Android's views (docs/mobile.md, step 6). The library computes what the
apps show: a greeting for a name typed in, and a sum that four of its
tasks make, so that a call from the app's main thread is handed to the
library's scheduler and waited for.

| | iOS | Android |
|---|---|---|
| library | `libgreet.a` for `ios/arm64` and `iossimulator/arm64`, in `Greet.xcframework` | `libgreet.so` for `android/arm64` and `android/amd64`, under `jniLibs/` |
| called through | the generated `libgreet.h`, the module `CGreet` | JNI, by the exports' names (`greet/greet_jni.dx`) |
| a string in | a pointer and a length | a `jstring`, read through the `JNIEnv` (`greet/jni`) |
| a string out | into a buffer the caller gives, its length the result | a new `jstring` |
| tests | `GreetTests`, XCTest in the simulator | `GreetTest`, instrumented, in the emulator |

## Building

With the driver built (`go build -o deox ./cmd/deox`), on a Mac with
Xcode and a booted simulator:

```
examples/mobile/ios/build.sh ./deox test
```

and with the NDK at `$ANDROID_NDK_HOME`, the SDK at `$ANDROID_HOME`,
Gradle on the `PATH` and an emulator or a device that adb reaches:

```
examples/mobile/android/build.sh ./deox test
```

Without `test`, each builds the library and the app and runs nothing.
CI runs both, in the `ios` and `android` jobs of `.github/workflows/ci.yml`
(`scripts/test.sh ci-job ios-app` and `ci-job android-app`).

`deox test examples/mobile/greet` runs the library's own tests on the
machine at hand, and `TestMobileLibrary` in `cmd/deox` calls its
exports from C as the apps do, the JNI ones with a `JNIEnv` of its own.
