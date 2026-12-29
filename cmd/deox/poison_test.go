package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// poisonShapes is what each shape of testdata/poison/poison.dx must
// give (#2105): the first panic, the message a later lock of a mutex it
// poisoned panics with (empty: none is poisoned), and what the program
// prints, its cleanups' lines.
var poisonShapes = []struct {
	shape, first, poisoned, stdout string
}{
	// A program's own message that starts with the head: the mark is
	// the head and then that message, the head twice (checkPoisonRun).
	{"lookalike", poisonHead + "the program's own words", poisonHead + "the program's own words", ""},
	{"control", "main panics after the lock", "", "the unwind's cleanup took the lock\n"},
	{"relock", "f panics holding the lock", "f panics holding the lock", ""},
	{"get", "f panics holding the lock", "f panics holding the lock", ""},
	{"swap", "f panics holding the lock", "f panics holding the lock", ""},
	{"once", "f panics inside Once.run", "f panics inside Once.run", ""},
	{"nestedinner", "f panics holding two locks", "f panics holding two locks", ""},
	{"nestedouter", "f panics holding two locks", "f panics holding two locks", ""},
	{"popped", "f panics holding the outer lock", "f panics holding the outer lock", "the unwind's cleanup took the inner lock\n"},
	{"parked", "f panics holding the lock after a sleep", "f panics holding the lock after a sleep", ""},
	{"contended", "f panics after waiting for the lock", "f panics after waiting for the lock", ""},
	{"waiter", "f panics with a waiter parked", "f panics with a waiter parked", ""},
	{"chain", "f panics with a waiter that holds a lock", "f panics with a waiter that holds a lock", ""},
}

const poisonHead = "poisoned mutex: a function panicked holding its lock: "

// TestMutexPoison runs testdata/poison/poison.dx once per shape, on both
// backends, plain, under AddressSanitizer and under ThreadSanitizer, on
// four workers: a function that panics under Mutex.lock or get poisons
// the mutex with its message and releases it before the frames'
// cleanups run (#2105). A cleanup that locks it again, and a task that
// was parked on it, panic with a message that names the first panic,
// where both waited for ever and the program ended "a deadlock"; the
// same through get, swap, Once.run, a nested lock, and a lock whose f
// parked and went on on another thread before it panicked. A lock that
// returned before the panic is not poisoned (control, popped).
func TestMutexPoison(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under sanitizers")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	src, err := filepath.Abs(filepath.Join("testdata", "poison", "poison.dx"))
	if err != nil {
		t.Fatal(err)
	}
	backends := []string{"c"}
	if _, err := llvmClang(); err == nil {
		backends = append(backends, "llvm")
	}
	modes := map[string]string{"plain": "", "asan": "-fsanitize=address -g", "tsan": "-fsanitize=thread -g"}
	for _, backend := range backends {
		for _, mode := range []string{"plain", "asan", "tsan"} {
			if mode != "plain" && runtime.GOOS != "linux" {
				continue
			}
			t.Run(backend+"/"+mode, func(t *testing.T) {
				bin := filepath.Join(t.TempDir(), "poison")
				build := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, src)
				build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS="+modes[mode])
				if out, err := build.CombinedOutput(); err != nil {
					if mode != "plain" && (strings.Contains(string(out), "san") || strings.Contains(string(out), "sanitize")) {
						t.Skipf("this C compiler has no sanitizer to link:\n%s", out)
					}
					t.Fatalf("build: %v\n%s", err, out)
				}
				for _, c := range poisonShapes {
					// A bound per run: a wait the deadlock report misses
					// fails here, not at the test's -timeout (asm's review).
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					cmd := exec.CommandContext(ctx, bin, c.shape)
					cmd.Env = append(os.Environ(), "DEOX_WORKERS=4", "ASAN_OPTIONS=detect_leaks=0")
					var stdout, stderr strings.Builder
					cmd.Stdout, cmd.Stderr = &stdout, &stderr
					err := cmd.Run()
					if ctx.Err() != nil {
						t.Errorf("%s: still running after 30 s, a wait the deadlock report missed:\n%s", c.shape, stderr.String())
					}
					cancel()
					checkPoisonRun(t, c.shape, err, stdout.String(), stderr.String(), c.first, c.poisoned, c.stdout, true)
				}
			})
		}
	}
}

// checkPoisonRun checks one run of a shape: it panicked with first,
// then, unless poisoned is empty, with the poisoned message naming it,
// and printed stdout; no deadlock and no sanitizer report. A WebAssembly
// host reports the last panic alone, after the cleanups (firstToo false).
func checkPoisonRun(t *testing.T, shape string, err error, stdout, stderr, first, poisoned, want string, firstToo bool) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: the program did not panic:\n%s", shape, stderr)
		return
	}
	i := strings.Index(stderr, "panic: "+first+"\n")
	if firstToo && i < 0 {
		t.Errorf("%s: want the first panic %q:\n%s", shape, first, stderr)
	}
	if poisoned != "" {
		j := strings.Index(stderr, "panic: "+poisonHead+poisoned+"\n")
		if j < 0 || j < i {
			t.Errorf("%s: want a later lock to panic with %q, after the first panic:\n%s", shape, poisonHead+poisoned, stderr)
		}
	} else {
		// Every panic is the first: nothing is poisoned here, though the
		// first may read like a poisoned lock's (lookalike).
		for _, l := range strings.Split(stderr, "\n") {
			if strings.HasPrefix(l, "panic: ") && l != "panic: "+first {
				t.Errorf("%s: nothing is poisoned here, and %q is another panic:\n%s", shape, l, stderr)
			}
		}
		if !firstToo && !strings.Contains(stderr, "panic: "+first) {
			t.Errorf("%s: want the panic %q:\n%s", shape, first, stderr)
		}
	}
	if shape != "lookalike" && strings.Contains(stderr, "holding its lock: poisoned mutex") {
		t.Errorf("%s: a poisoned lock's message under a second head:\n%s", shape, stderr)
	}
	if strings.Contains(stderr, "deadlock") || strings.Contains(stderr, "cleanup waited") {
		t.Errorf("%s: a cleanup waited for the lock:\n%s", shape, stderr)
	}
	if strings.Contains(stderr, "Sanitizer") {
		t.Errorf("%s: a sanitizer reports:\n%s", shape, stderr)
	}
	if stdout != want {
		t.Errorf("%s: printed %q, want %q", shape, stdout, want)
	}
}

// TestWasmMutexPoison: the same shapes under WebAssembly, whose
// runtime is the freestanding one with its tasks (deox_free.c,
// deox_tasks.c), plain and with -DDX_PANIC_NO_CLEANUP. With the
// cleanups the host is told the last panic, the poisoned lock's, which
// names the first; before, "(and its cleanup waited: every task is
// waiting, and nothing can wake one)". Without them no cleanup runs,
// and the host is told the first panic alone. std/sync is not built
// for none/ARCH (@build(os != "none")), so this is the freestanding
// runtime's mutex.
func TestWasmMutexPoison(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs(filepath.Join("testdata", "poison", "poison.dx"))
	for _, backend := range wasmBackends {
		for _, cflags := range []string{"", "-DDX_PANIC_NO_CLEANUP"} {
			name := backend
			if cflags != "" {
				name += "/no-cleanup"
			}
			t.Run(name, func(t *testing.T) {
				mod := filepath.Join(t.TempDir(), "poison.wasm")
				build := exec.Command(driver(t), "build", "-backend="+backend, "-target", "wasi/wasm32", "-o", mod, src)
				build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS="+cflags)
				if out, err := build.CombinedOutput(); err != nil {
					t.Fatalf("build: %v\n%s", err, out)
				}
				for _, c := range poisonShapes {
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					cmd := exec.CommandContext(ctx, "wasmtime", "run", mod, c.shape)
					var stdout, stderr strings.Builder
					cmd.Stdout, cmd.Stderr = &stdout, &stderr
					err := cmd.Run()
					if ctx.Err() != nil {
						t.Errorf("%s: still running after 30 s, a wait the deadlock report missed:\n%s", c.shape, stderr.String())
					}
					cancel()
					poisoned, want := c.poisoned, c.stdout
					if cflags != "" {
						poisoned, want = "", ""
					}
					checkPoisonRun(t, c.shape, err, stdout.String(), stderr.String(), c.first, poisoned, want, false)
				}
			})
		}
	}
}
