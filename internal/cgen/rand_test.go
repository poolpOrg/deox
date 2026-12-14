package cgen

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// randShim stands in for getrandom(2) when the runtime is compiled with
// -Dgetrandom=dx_test_getrandom, one behaviour per DX_SHIM value.
const randShim = `#define _GNU_SOURCE
#include <errno.h>
#include <sys/syscall.h>
#include <sys/types.h>
#include <unistd.h>

ssize_t dx_test_getrandom(void *buf, size_t n, unsigned int flags) {
	static int calls;
	calls++;
#if DX_SHIM == 1
	/* A kernel without the system call. */
	errno = ENOSYS;
	return -1;
#elif DX_SHIM == 2
	/* Interrupted five times, then seven bytes at most per call. */
	if (calls <= 5) { errno = EINTR; return -1; }
	if (calls % 3 == 0) { errno = EINTR; return -1; }
	return syscall(SYS_getrandom, buf, n < 7 ? n : 7, flags);
#else
	/* A source that fails outright. */
	errno = EIO;
	return -1;
#endif
}
`

// TestRandSource builds a program over std/crypto/rand against the operating
// system's generator and against stand-ins for getrandom(2): one that
// is missing, where /dev/urandom must serve; one that is interrupted
// and returns a few bytes at a time, which must be retried until every
// byte is there; and one that fails, where the program must end with
// the reason and print nothing made from weaker bytes.
func TestRandSource(t *testing.T) {
	needCC(t)
	src, err := os.ReadFile("testdata/rnd.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "rnd.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	const want = "32 32 1048576 true 256 true 16 16\n"
	run := func(t *testing.T, bin string) (string, string, error) {
		cmd := exec.Command(bin)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		return stdout.String(), stderr.String(), err
	}
	t.Run("system", func(t *testing.T) {
		out, stderr, err := run(t, compileC(t, c))
		if err != nil || out != want {
			t.Fatalf("got %q, %v, want %q\n%s", out, err, want, stderr)
		}
	})
	if runtime.GOOS != "linux" {
		t.Log("the stand-ins for getrandom(2) are Linux's; macOS and the BSDs use arc4random_buf, which cannot fail")
		return
	}
	// build compiles the program with getrandom replaced by the shim.
	build := func(t *testing.T, mode int) string {
		t.Helper()
		dir := t.TempDir()
		h, rt := Runtime()
		for fname, content := range map[string]string{"deox.h": h, "deox.c": rt, "prog.c": c, "shim.c": randShim} {
			if err := os.WriteFile(filepath.Join(dir, fname), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		bin := filepath.Join(dir, "prog")
		args := []string{"-std=gnu11", "-O1", "-pthread", "-Wno-unused", "-Wno-parentheses-equality",
			"-Dgetrandom=dx_test_getrandom", fmt.Sprintf("-DDX_SHIM=%d", mode), "-o", bin,
			filepath.Join(dir, "prog.c"), filepath.Join(dir, "deox.c"), filepath.Join(dir, "shim.c"), "-I", dir, "-lm"}
		if out, err := exec.Command(target.HostCCEnv(target.OnPath), args...).CombinedOutput(); err != nil {
			t.Fatalf("cc: %v\n%s", err, out)
		}
		return bin
	}
	t.Run("no getrandom, so /dev/urandom", func(t *testing.T) {
		out, stderr, err := run(t, build(t, 1))
		if err != nil || out != want {
			t.Fatalf("got %q, %v, want %q\n%s", out, err, want, stderr)
		}
	})
	t.Run("interrupted and short", func(t *testing.T) {
		out, stderr, err := run(t, build(t, 2))
		if err != nil || out != want {
			t.Fatalf("got %q, %v, want %q\n%s", out, err, want, stderr)
		}
	})
	t.Run("a failing source ends the program", func(t *testing.T) {
		out, stderr, err := run(t, build(t, 3))
		if err == nil {
			t.Fatalf("the program went on without a random source and printed %q", out)
		}
		if out != "" {
			t.Errorf("the program printed %q before it ended", out)
		}
		const reason = "rand: the operating system gave no random bytes: getrandom: Input/output error"
		if !strings.Contains(stderr, reason) {
			t.Errorf("stderr does not say why:\n%s\nwant a line with %q", stderr, reason)
		}
	})
}
