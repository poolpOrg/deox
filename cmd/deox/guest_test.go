package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestGuestsGoWithTheirThreads holds the runtime to freeing a guest, the
// worker and task a thread of C's own runs deoxlang under (SPEC §9),
// when that thread exits: eight threads call in once each, and
// LeakSanitizer must find nothing left. Before, each left its guest,
// which std/audio's input stream showed under ASan. LeakSanitizer runs
// on Linux; under both backends.
func TestGuestsGoWithTheirThreads(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	if runtime.GOOS != "linux" {
		t.Skip("LeakSanitizer is Linux's")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "guest.dx")
	if err := os.WriteFile(src, []byte(guestThreadsProgram), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang")
				}
			}
			bin := filepath.Join(dir, "guest-"+backend)
			build := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, src)
			build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=address -g")
			if out, err := build.CombinedOutput(); err != nil {
				if strings.Contains(string(out), "asan") || strings.Contains(string(out), "sanitize") {
					t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", out)
				}
				t.Fatalf("build: %v\n%s", err, out)
			}
			out, err := exec.Command(bin).CombinedOutput()
			text := string(out)
			if err != nil || strings.Contains(text, "Sanitizer") || !strings.Contains(text, "joined 8") {
				t.Fatalf("eight threads of C's own called in and exited: %v\n%s", err, text)
			}
		})
	}
}

const guestThreadsProgram = `import "ffi"

extern "c" fn pthread_create(t: *mut u64, attr: *ffi.c_void, f: extern "c" fn(*mut ffi.c_void) -> *mut ffi.c_void, arg: *mut ffi.c_void) -> ffi.c_int
extern "c" fn pthread_join(t: u64, ret: *mut *mut ffi.c_void) -> ffi.c_int

fn on_thread(arg: *mut ffi.c_void) -> *mut ffi.c_void {
    let mut l = List[int]()
    for i in 0..100 { l.push(i) }
    return arg
}

fn main() {
    unsafe {
        for _ in 0..8 {
            let mut t: u64 = 0
            if pthread_create(&t, nil, on_thread, nil) != 0 { panic("pthread_create") }
            discard pthread_join(t, nil)
        }
    }
    print("joined 8")
}
`
