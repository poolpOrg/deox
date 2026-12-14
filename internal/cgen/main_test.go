package cgen

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// What the tests of this package share.
//
// Almost every test here compiles a program and runs it, and a program
// is a generated unit and the runtime. Compiled each time, the runtime
// was two thirds of the C compiler's work in a run of the package: it
// is compiled once per compiler and flags (sharedRuntime) and linked
// from there. And a program two tests build (TestLLVMBackend compares
// with the C backend's build of nearly every program TestPrograms has
// already built) is built once (sharedBuild): the key is the generated
// text, so the same text is the same executable.
//
// Everything is kept in a directory of the run, removed when it ends.
// Compiled runtimes alone go to $DEOX_CACHE when that is set, under
// the name internal/testrun keeps them by, so a run can start with
// them.
//
// Which tests run side by side. The programs of a table (TestPrograms,
// TestLLVMBackend) are independent of one another and run as parallel
// subtests; the tests that compare the library with a tool call
// t.Parallel() themselves, and go test runs those together once every
// test that does not call it has run. The ones that do not are the ones
// that must not have neighbours: a test that starts a server on a port
// it was given a moment before (TestWebInterop),
// one that kills a writer at chosen moments (TestFiles), one that holds
// the C compiler to a time (TestStaticTableCompiles), valgrind
// (TestSqliteProgram), a terminal (TestPtyProgram), and the archives
// of a hundred mebibytes (TestArchiveBombs).

var (
	sharedOnce sync.Once
	sharedPath string
	sharedErr  error

	runtimeMu   sync.Mutex
	runtimeObjs = map[string]*sharedEntry{}

	buildMu sync.Mutex
	builds  = map[string]*sharedEntry{}
)

// sharedEntry is one thing made once: the first caller makes it, the
// others wait for it.
type sharedEntry struct {
	once sync.Once
	path string
	fail string // why it could not be made: the compiler's words
}

// TestMain keeps the programs the tests run from writing core files
// (noCoreDumps), says which C compiler the tests build with, by its
// --version line, at the top of the log, so that a figure a secret
// frame test logs can be checked against the compiler that made it
// (#1708), and removes what the tests shared.
func TestMain(m *testing.M) {
	noCoreDumps()
	fmt.Printf("cc is %s (%s)\n", target.HostCCEnv(target.OnPath), ccVersion(target.HostCCEnv(target.OnPath)))
	code := m.Run()
	if sharedPath != "" {
		os.RemoveAll(sharedPath)
	}
	os.Exit(code)
}

// slow skips a test under `go test -short`, saying what it is: the
// groups that a quick run on a desk leaves to the full run. CI never
// passes -short.
func slow(t *testing.T, what string) {
	t.Helper()
	if testing.Short() {
		t.Skipf("skipped with -short: %s", what)
	}
}

// slowPrograms are the programs of TestPrograms and TestLLVMBackend that
// take two seconds or more each to build and run: fourteen of some 190,
// and nearly half of the tables' time. `go test -short` leaves them
// out; a program added to a table is in the quick run unless it is
// named here.
var slowPrograms = map[string]bool{
	"archives.dx": true, "cancels.dx": true, "crypto.dx": true, "curves.dx": true, "digests.dx": true,
	"fetch.dx": true, "gz.dx": true, "http.dx": true, "mk.dx": true,
	"packers.dx": true, "passwords.dx": true, "pubkeys.dx": true, "tar.dx": true,
	"tartrunc.dx": true, "webstack.dx": true,
}

// slowProgram skips an entry of a table under -short when its program
// is one of the slow ones.
func slowProgram(t *testing.T, file string) {
	t.Helper()
	if testing.Short() && slowPrograms[filepath.Base(file)] {
		t.Skip("skipped with -short: one of the slow programs of the table (slowPrograms)")
	}
}

// sharedDir is the directory of this run.
func sharedDir() (string, error) {
	sharedOnce.Do(func() {
		sharedPath, sharedErr = os.MkdirTemp("", "deox-cgen-test-")
		if sharedErr != nil {
			return
		}
		h, rt := Runtime()
		for name, content := range map[string]string{"deox.h": h, "deox.c": rt} {
			if sharedErr = os.WriteFile(filepath.Join(sharedPath, name), []byte(content), 0o644); sharedErr != nil {
				return
			}
		}
	})
	return sharedPath, sharedErr
}

// sharedKey names what is made from the parts.
func sharedKey(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}

// sharedRuntime returns the runtime compiled by cc with flags, and the
// directory to pass with -I for deox.h. The flags are those of the unit
// it is linked with, less what names files.
func sharedRuntime(t testing.TB, cc string, flags []string) (obj, include string) {
	t.Helper()
	obj, include, fail := sharedRuntimeObject(cc, flags)
	if fail != "" {
		t.Fatal(fail)
	}
	return obj, include
}

func sharedRuntimeObject(cc string, flags []string) (obj, include, fail string) {
	dir, err := sharedDir()
	if err != nil {
		return "", "", fmt.Sprintf("the directory the tests share: %v", err)
	}
	h, rt := Runtime()
	// The key of internal/testrun's cache of the same objects: by which
	// compiler cc is, so that a run with clang as cc does not link the
	// object gcc as cc left in $DEOX_CACHE.
	key := target.RuntimeObjectKey(cc, flags, h, rt)
	runtimeMu.Lock()
	e := runtimeObjs[key]
	if e == nil {
		e = &sharedEntry{}
		runtimeObjs[key] = e
	}
	runtimeMu.Unlock()
	e.once.Do(func() {
		objDir := filepath.Join(dir, "rt")
		if cache := os.Getenv("DEOX_CACHE"); cache != "" {
			objDir = filepath.Join(cache, "rt-test")
		}
		if err := os.MkdirAll(objDir, 0o755); err != nil {
			e.fail = fmt.Sprintf("the directory of the compiled runtimes: %v", err)
			return
		}
		cached := filepath.Join(objDir, key+".o")
		if st, err := os.Stat(cached); err == nil && st.Size() > 0 {
			e.path = cached
			return
		}
		// Renamed into place: another process may be making the same.
		tmp := fmt.Sprintf("%s.%d.o", cached, os.Getpid())
		args := append(append([]string{}, flags...), "-c", "-I", dir, "-o", tmp, filepath.Join(dir, "deox.c"))
		if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
			os.Remove(tmp)
			e.fail = fmt.Sprintf("%s: compiling the runtime: %v\n%s", cc, err, out)
			return
		}
		if err := os.Rename(tmp, cached); err != nil {
			os.Remove(tmp)
			e.fail = fmt.Sprintf("the compiled runtime: %v", err)
			return
		}
		e.path = cached
	})
	return e.path, dir, e.fail
}

// sharedBuild returns an executable made by build, which is run once
// for a key: build is given an empty directory to work in and the path
// to write the executable to, and returns "" or why it failed. Every
// caller gets the executable under a name of its own, in a temporary
// directory of its test, as when each built it itself.
func sharedBuild(t testing.TB, key string, build func(dir, bin string) string) string {
	t.Helper()
	root, err := sharedDir()
	if err != nil {
		t.Fatalf("the directory the tests share: %v", err)
	}
	buildMu.Lock()
	e := builds[key]
	if e == nil {
		e = &sharedEntry{}
		builds[key] = e
	}
	buildMu.Unlock()
	exe := "prog" + target.Host().ExeSuffix()
	e.once.Do(func() {
		dir := filepath.Join(root, "build", key)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			e.fail = err.Error()
			return
		}
		bin := filepath.Join(dir, exe)
		if e.fail = build(dir, bin); e.fail != "" {
			return
		}
		// The sources are megabytes a program; only the executable is
		// kept for the rest of the run.
		entries, _ := os.ReadDir(dir)
		for _, f := range entries {
			if f.Name() != exe {
				os.Remove(filepath.Join(dir, f.Name()))
			}
		}
		e.path = bin
	})
	if e.fail != "" {
		t.Fatal(e.fail)
	}
	own := filepath.Join(t.TempDir(), exe)
	if err := os.Link(e.path, own); err != nil {
		if err := copyFile(e.path, own); err != nil {
			t.Fatalf("the executable: %v", err)
		}
	}
	return own
}

// copyFile copies an executable where it cannot be linked.
func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return fmt.Errorf("copying %s: %w", from, err)
	}
	return out.Close()
}

// ccVersion is the first line cc --version prints, or why there is none.
func ccVersion(cc string) string {
	out, err := exec.Command(cc, "--version").Output()
	if err != nil {
		return err.Error()
	}
	return strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
}
