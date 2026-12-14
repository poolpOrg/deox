package cgen

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// seedShim stands in for a system with no random source at all:
// getrandom(2) is missing and /dev/urandom cannot be opened. The
// runtime is compiled with -Dgetrandom=dx_test_getrandom
// -Dopen=dx_test_open.
const seedShim = `#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <stdarg.h>
#include <string.h>
#include <sys/types.h>
#include <unistd.h>

ssize_t dx_test_getrandom(void *buf, size_t n, unsigned int flags) {
	(void)buf; (void)n; (void)flags;
	errno = ENOSYS;
	return -1;
}

int dx_test_open(const char *path, int flags, ...) {
	if (strcmp(path, "/dev/urandom") == 0) {
		errno = ENOENT;
		return -1;
	}
	va_list ap;
	va_start(ap, flags);
	int mode = va_arg(ap, int);
	va_end(ap);
	return openat(AT_FDCWD, path, flags, mode);
}
`

// TestHashSeedSource: the keys of the tables' hashes come from the
// system's random source, and a program that cannot get them ends
// with the reason instead of running on keys made of nothing, which
// is what it did: a failed read left them zero. DEOX_HASH_SEED
// fixes the keys and asks the system for nothing.
func TestHashSeedSource(t *testing.T) {
	needCC(t)
	if runtime.GOOS != "linux" {
		t.Skip("the stand-ins are for Linux's random sources; arc4random_buf cannot fail")
	}
	src, err := os.ReadFile("testdata/lists.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "lists.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	dir := t.TempDir()
	h, rt := Runtime()
	for fname, content := range map[string]string{"deox.h": h, "deox.c": rt, "prog.c": c, "shim.c": seedShim} {
		if err := os.WriteFile(filepath.Join(dir, fname), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "prog")
	args := []string{"-std=gnu11", "-O1", "-pthread", "-Wno-unused", "-Wno-parentheses-equality",
		// A fortified C library makes open an inline of its own, which
		// the renaming would not reach.
		"-U_FORTIFY_SOURCE", "-D_FORTIFY_SOURCE=0",
		"-Dgetrandom=dx_test_getrandom", "-Dopen=dx_test_open", "-o", bin,
		filepath.Join(dir, "prog.c"), filepath.Join(dir, "deox.c"), filepath.Join(dir, "shim.c"), "-I", dir, "-lm"}
	if out, err := exec.Command(target.HostCCEnv(target.OnPath), args...).CombinedOutput(); err != nil {
		t.Fatalf("cc: %v\n%s", err, out)
	}
	run := func(env ...string) (string, string, error) {
		cmd := exec.Command(bin)
		cmd.Env = append(os.Environ(), env...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		return stdout.String(), stderr.String(), err
	}
	t.Run("no source ends the program", func(t *testing.T) {
		out, stderr, err := run("DEOX_HASH_SEED=")
		if err == nil {
			t.Fatalf("the program ran without keys for its hashes and printed %q", out)
		}
		if out != "" {
			t.Errorf("the program printed %q before it ended", out)
		}
		for _, want := range []string{"the operating system gave no random bytes: open /dev/urandom: No such file or directory", "DEOX_HASH_SEED"} {
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr does not say %q:\n%s", want, stderr)
			}
		}
	})
	t.Run("a fixed seed asks for none", func(t *testing.T) {
		out, stderr, err := run("DEOX_HASH_SEED=7")
		if err != nil || out != listsWant {
			t.Fatalf("got %q, %v, want %q\n%s", out, err, listsWant, stderr)
		}
	})
}
