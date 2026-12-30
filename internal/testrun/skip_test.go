package testrun

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestErrorsAreNotSkips: for a target with the free runtime (wasi/wasm32
// here), a package with no file for the target is skipped and says so
// when a pattern found it (Options.Matched, as `deox test ./...` runs
// it), and fails, naming its files' conditions, when it was named
// (#1565); every other error fails the run: an error in a test file, and an
// import of a package not built for the target. Both used to be
// reported as "no tests run ... they need what it does not have", with
// no failure, which hid std/ui's tests not compiling for wasi/wasm32.
// Each case fails at the check, before anything is built.
func TestErrorsAreNotSkips(t *testing.T) {
	wasi := target.Target{OS: "wasi", Arch: "wasm32"}
	write := func(t *testing.T, files map[string]string) string {
		t.Helper()
		dir := t.TempDir()
		for name, src := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	cases := []struct {
		name    string
		files   map[string]string
		matched bool   // found by a pattern, not named
		skip    bool   // a skip with no error, saying want
		want    string // in the output
		wantErr string // in the error, when not a skip
	}{
		{
			name: "not built for the target",
			files: map[string]string{
				"p.dx":      "@build(os == \"none\")\n\npub fn one() -> int => 1\n",
				"p_test.dx": "@build(os == \"none\")\n\n@test fn one_is_one() { assert(one() == 1, \"one\") }\n",
			},
			matched: true,
			skip:    true,
			want:    "no files for wasi/wasm32 in ",
		},
		{
			name: "named, and not built for the target",
			files: map[string]string{
				"p.dx":      "@build(os == \"none\")\n\npub fn one() -> int => 1\n",
				"p_test.dx": "@build(os == \"none\")\n\n@test fn one_is_one() { assert(one() == 1, \"one\") }\n",
			},
			want:    "\tp.dx: @build(os == \"none\")\n",
			wantErr: "error(s)",
		},
		{
			name: "an error in a test file",
			files: map[string]string{
				"p.dx":      "pub fn one() -> int => 1\n",
				"p_test.dx": "@test fn one_is_one() { assert(one() == \"one\", \"one\") }\n",
			},
			want:    "p_test.dx:1:",
			wantErr: "error(s)",
		},
		{
			name: "a test imports a package not built for the target",
			files: map[string]string{
				"p.dx":      "pub fn one() -> int => 1\n",
				"p_test.dx": "import \"net/https\"\n\n@test fn one_is_one() { assert(one() == 1, \"one\") }\n",
			},
			want:    "net/https",
			wantErr: "error(s)",
		},
		{
			// os/pty, a terminal, which WASI has none of (SPEC §8.2): runtime
			// was the fixture until #2254 built part of it for wasi.
			name: "the package's own file imports a package not built for the target",
			files: map[string]string{
				"p.dx":      "import \"os/pty\"\n\npub fn one() -> int => if pty.open().is_ok() { 1 } else { 1 }\n",
				"p_test.dx": "@test fn one_is_one() { assert(one() == 1, \"one\") }\n",
			},
			want:    "os/pty",
			wantErr: "error(s)",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := write(t, c.files)
			var out strings.Builder
			res, err := Run(Options{StdRoot: "../../std", Target: wasi, Matched: c.matched}, dir, &out)
			if c.skip {
				if err != nil || res == nil || res.Passed != 0 || res.Failed != 0 {
					t.Fatalf("want a skip: %v %+v\n%s", err, res, out.String())
				}
			} else if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("want a failure with %q, got %v %+v:\n%s", c.wantErr, err, res, out.String())
			}
			if !strings.Contains(out.String(), c.want) {
				t.Errorf("the output does not say %q:\n%s", c.want, out.String())
			}
			if strings.Contains(out.String(), "no tests run") {
				t.Errorf("an error was reported as no tests run:\n%s", out.String())
			}
		})
	}
}

// TestNeedsJSHost: a module that cannot start under wasmtime because it
// imports JavaScript's functions (std/js's deox_js) is the one listing
// failure that is reported as needing a page, not as a failure; a
// module missing any other import, or failing another way, is not it.
func TestNeedsJSHost(t *testing.T) {
	exit := func(stderr string) error { return &exec.ExitError{Stderr: []byte(stderr)} }
	for _, c := range []struct {
		err  error
		want bool
	}{
		{exit("Error: failed to run main module\n\nCaused by:\n    1: unknown import: `deox_js::release` has not been defined"), true},
		{exit("Caused by:\n    1: unknown import: `wasi_snapshot_preview1::sock_accept` has not been defined"), false},
		{exit("panic: every task is waiting"), false},
		{errors.New("exec: \"wasmtime\": executable file not found in $PATH"), false},
	} {
		if got := needsJSHost(c.err); got != c.want {
			t.Errorf("needsJSHost(%v) = %v, want %v", c.err, got, c.want)
		}
	}
	if err := listingError(exit("trap: unreachable")); !strings.Contains(err.Error(), "trap: unreachable") {
		t.Errorf("the listing's error drops what the module wrote: %v", err)
	}
}
