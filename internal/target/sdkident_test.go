package target

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// TestCCIdentityHoldsTheSDK: the SDK a compile reads its system headers
// from is chosen apart from the compiler, by $SDKROOT for any clang and,
// for a shim of macOS, by the Xcode it runs from; an Xcode or SDK update
// changes it under the same compiler file. The identity holds each such
// SDK's path, version and settings' time, so that a build after the
// change compiles again rather than take objects of the old SDK
// (#2426). The SDKs are read, not asked for: a compiler that is no shim
// is still never run.
func TestCCIdentityHoldsTheSDK(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in compilers are shell scripts")
	}
	t.Cleanup(ForgetCCIdentities)
	t.Setenv("DEOX_CACHE", t.TempDir())
	t.Setenv("DEVELOPER_DIR", "")
	t.Setenv("TOOLCHAINS", "")
	t.Setenv("SDKROOT", "")
	sdk := func(dir, version string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, "usr", "include"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SDKSettings.json"), []byte(`{"CanonicalName":"macosx","Version":"`+version+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	touch := func(path string, d time.Duration) {
		t.Helper()
		at := time.Now().Add(d)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}

	// $SDKROOT, for a compiler that is no shim: two SDKs, two keys; the
	// same SDK, one; an SDK updated in place, a new one; and the
	// compiler, which logs when it runs, never run.
	plain := t.TempDir()
	ran := filepath.Join(plain, "ran")
	if err := os.WriteFile(filepath.Join(plain, "cc"), []byte("#!/bin/sh\necho ran >> '"+ran+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", plain)
	sdks := t.TempDir()
	a, b := filepath.Join(sdks, "MacOSX15.2.sdk"), filepath.Join(sdks, "MacOSX15.4.sdk")
	sdk(a, "15.2")
	sdk(b, "15.4")
	key := func() string { return RuntimeObjectKey("cc", []string{"-O2"}, "h", "rt") }
	ForgetCCIdentities()
	none := key()
	t.Setenv("SDKROOT", a)
	withA := key()
	if withA == none {
		t.Errorf("$SDKROOT set keeps the key of no SDK")
	}
	if again := key(); again != withA {
		t.Errorf("one SDK has two keys")
	}
	t.Setenv("SDKROOT", b)
	if withB := key(); withB == withA {
		t.Errorf("$SDKROOT naming another SDK keeps the key: objects of the old SDK's headers would be linked")
	}
	// MacOSX.sdk, a link to the versioned SDK, is that SDK.
	link := filepath.Join(sdks, "MacOSX.sdk")
	if err := os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SDKROOT", link)
	if k := key(); k != withA {
		t.Errorf("the SDK's link and the SDK it names have two keys")
	}
	// Updated in place: a new version, or the same one written again.
	t.Setenv("SDKROOT", a)
	settings := filepath.Join(a, "SDKSettings.json")
	st, err := os.Stat(settings)
	if err != nil {
		t.Fatal(err)
	}
	sdk(a, "15.3")
	if err := os.Chtimes(settings, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	if k := key(); k == withA {
		t.Errorf("an SDK updated in place to another version keeps its key")
	}
	v153 := key()
	touch(settings, time.Hour)
	if k := key(); k == v153 {
		t.Errorf("an SDK written again in place keeps its key")
	}
	t.Setenv("SDKROOT", "")
	// On an Apple host a compiler that is no shim, Homebrew's clang, has
	// the Command Line Tools' SDK for its default sysroot: their SDK
	// updated changes its key too. Elsewhere it is not looked for.
	savedApple, savedCLT := appleHost, commandLineTools
	t.Cleanup(func() { appleHost, commandLineTools = savedApple, savedCLT })
	commandLineTools = filepath.Join(t.TempDir(), "CommandLineTools")
	cltSDK := filepath.Join(commandLineTools, "SDKs", "MacOSX15.2.sdk")
	sdk(cltSDK, "15.2")
	appleHost = false
	ForgetCCIdentities()
	notApple := key()
	sdk(cltSDK, "15.4")
	if k := key(); k != notApple {
		t.Errorf("off an Apple host the Command Line Tools' SDK is in a compiler's key")
	}
	appleHost = true
	onApple := key()
	sdk(cltSDK, "15.5")
	if k := key(); k == onApple {
		t.Errorf("on an Apple host the Command Line Tools' SDK updated keeps the key of a compiler that is no shim")
	}
	appleHost = false
	if _, err := os.Stat(ran); err == nil {
		t.Errorf("a compiler that is no shim was run for its key")
	}

	// A shim: the SDKs of the Xcode it runs from, found by xcode-select's
	// link, an Xcode's platforms' and the Command Line Tools' own.
	tools := t.TempDir()
	clang := filepath.Join(tools, "clang")
	if err := os.WriteFile(clang, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	commandLineTools = ""
	savedLink, savedDefaults, savedDir := xcodeSelectLink, xcodeDefaults, shimDir
	t.Cleanup(func() { xcodeSelectLink, xcodeDefaults, shimDir = savedLink, savedDefaults, savedDir })
	xcodes := t.TempDir()
	xcodeSelectLink = filepath.Join(xcodes, "xcode_select_link")
	xcodeDefaults = nil
	shimDir = ""
	xcode := filepath.Join(xcodes, "Xcode.app")
	dev := filepath.Join(xcode, "Contents", "Developer")
	macos := filepath.Join(dev, "Platforms", "MacOSX.platform", "Developer", "SDKs", "MacOSX15.2.sdk")
	sdk(macos, "15.2")
	if err := os.Symlink(macos, filepath.Join(filepath.Dir(macos), "MacOSX.sdk")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(xcode, xcodeSelectLink); err != nil {
		t.Fatal(err)
	}
	shim := t.TempDir()
	fakeXcrun(t, shim, clang)
	t.Setenv("PATH", shim)
	xkey := func() string { return RuntimeObjectKey("xcrun", []string{"--sdk", "iphoneos", "clang"}, "h", "rt") }
	ForgetCCIdentities()
	first := xkey()
	if again := xkey(); again != first {
		t.Errorf("one Xcode's SDKs have two keys")
	}
	sdk(macos, "15.3")
	if k := xkey(); k == first {
		t.Errorf("the Xcode's macOS SDK updated in place keeps the shim's key")
	}
	before := xkey()
	sdk(filepath.Join(dev, "Platforms", "iPhoneOS.platform", "Developer", "SDKs", "iPhoneOS18.2.sdk"), "18.2")
	if k := xkey(); k == before {
		t.Errorf("an iOS platform installed keeps the shim's key")
	}
	// $DEVELOPER_DIR naming the Xcode.app itself is its developer
	// directory, as xcrun takes it.
	withIOS := xkey()
	t.Setenv("DEVELOPER_DIR", xcode)
	ForgetCCIdentities()
	if k := xkey(); k != withIOS {
		t.Errorf("$DEVELOPER_DIR naming the Xcode xcode-select names gives another key")
	}
	t.Setenv("DEVELOPER_DIR", "")
	// The Command Line Tools, selected instead: their SDKs, beside no
	// platform.
	clt := filepath.Join(xcodes, "CommandLineTools")
	sdk(filepath.Join(clt, "SDKs", "MacOSX15.sdk"), "15.2")
	os.Remove(xcodeSelectLink)
	if err := os.Symlink(clt, xcodeSelectLink); err != nil {
		t.Fatal(err)
	}
	ForgetCCIdentities()
	withCLT := xkey()
	sdk(filepath.Join(clt, "SDKs", "MacOSX15.sdk"), "15.4")
	if k := xkey(); k == withCLT {
		t.Errorf("the Command Line Tools' SDK updated keeps the shim's key")
	}
}
