package modget

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// fetched is setup after `deox get`: an application whose lockfile
// and hashes are written and whose dependencies are in the cache.
func fetched(t *testing.T) (pkg, root string, libCommit, utilCommit string) {
	t.Helper()
	pkg, _, libCommit, _, utilCommit = setup(t)
	root = filepath.Dir(filepath.Dir(pkg))
	var out strings.Builder
	if err := Get(pkg, &out); err != nil {
		t.Fatalf("get: %v\n%s", err, out.String())
	}
	return pkg, root, libCommit, utilCommit
}

// builds checks the application's package, as the compiler would.
func builds(t *testing.T, pkg string) error {
	t.Helper()
	_, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, pkg)
	if len(errs) > 0 {
		return errs[0]
	}
	return nil
}

func TestGraph(t *testing.T) {
	pkg, _, libCommit, utilCommit := fetched(t)
	var out strings.Builder
	if err := Graph(pkg, &out); err != nil {
		t.Fatalf("graph: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("graph printed %d edges, want 2:\n%s", len(lines), out.String())
	}
	// The root's edge first, then its dependency's own; each with the
	// URL it is written with, the version asked for, the commit pinned.
	for i, want := range [][]string{
		{"example.com/app", "example.com/lib", "v1.0.0", libCommit[:12]},
		{"example.com/lib", "example.com/util", "v0.1.0", utilCommit[:12]},
	} {
		f := strings.Fields(lines[i])
		if len(f) != 5 || f[0] != want[0] || f[1] != want[1] || !strings.HasPrefix(f[2], "file://") || f[3] != want[2] || f[4] != want[3] {
			t.Errorf("edge %d is %q, want %s -> %s from a URL at %s %s", i, lines[i], want[0], want[1], want[2], want[3])
		}
	}
	// A local require is an edge to its directory.
	root := t.TempDir()
	write(t, filepath.Join(root, "app", "deox.mod"), "module example.com/app\nrequire example.com/lib ../lib\n")
	write(t, filepath.Join(root, "app", "main.dx"), "fn main() {}\n")
	write(t, filepath.Join(root, "lib", "deox.mod"), "module example.com/lib\n")
	out.Reset()
	if err := Graph(filepath.Join(root, "app"), &out); err != nil {
		t.Fatalf("graph of a local require: %v", err)
	}
	if f := strings.Fields(out.String()); len(f) != 3 || f[0] != "example.com/app" || f[1] != "example.com/lib" || filepath.Base(f[2]) != "lib" {
		t.Errorf("graph of a local require: %q", out.String())
	}
	// Before deox get there is nothing to walk, and it says what to run.
	pkg2, _, _, _, _ := setup(t)
	if err := Graph(pkg2, &out); err == nil || !strings.Contains(err.Error(), "run deox get") {
		t.Errorf("graph without a lockfile: %v, want it to say to run deox get", err)
	}
}

func TestWhy(t *testing.T) {
	pkg, root, _, _ := fetched(t)
	why := func(what string) string {
		t.Helper()
		var out strings.Builder
		if err := Why(pkg, what, &out); err != nil {
			t.Fatalf("why %s: %v", what, err)
		}
		return out.String()
	}
	// util is reached through lib's greet, which the app imports.
	if got, want := why("example.com/util"), "# example.com/util\nexample.com/app/cmd/app\nexample.com/lib/greet\nexample.com/util\n"; got != want {
		t.Errorf("why example.com/util:\n%swant:\n%s", got, want)
	}
	// A module's prefix stands for the first of its packages reached.
	if got, want := why("example.com/lib"), "# example.com/lib\nexample.com/app/cmd/app\nexample.com/lib/greet\n"; got != want {
		t.Errorf("why example.com/lib:\n%swant:\n%s", got, want)
	}
	if got := why("example.com/nothing"); !strings.Contains(got, "(the module example.com/app does not need example.com/nothing)") {
		t.Errorf("why of what is not needed: %q", got)
	}
	if got := why("example.com/app/cmd/app"); !strings.Contains(got, "is a package of the module example.com/app itself") {
		t.Errorf("why of the module's own package: %q", got)
	}
	// A test file's import counts for the module being built.
	write(t, filepath.Join(root, "cmd", "app", "main_test.dx"), "import \"encoding/hex\"\n@test fn t() { assert(hex.encode(\"a\") == \"61\", \"hex\") }\n")
	if got, want := why("encoding/hex"), "# encoding/hex\nexample.com/app/cmd/app\nencoding/hex\n"; got != want {
		t.Errorf("why encoding/hex:\n%swant:\n%s", got, want)
	}
}

// TestDownload fetches on a machine whose cache is empty exactly what
// the committed lockfile pins, and refuses a repository that no longer
// holds what deox.sum recorded.
func TestDownload(t *testing.T) {
	pkg, root, libCommit, utilCommit := fetched(t)
	lockBefore, _ := os.ReadFile(filepath.Join(root, checker.LockName))
	// Another machine: the same module, an empty cache.
	cache := filepath.Join(t.TempDir(), "cache")
	t.Setenv("DEOX_CACHE", cache)
	if err := builds(t, pkg); err == nil {
		t.Fatal("the module builds with an empty cache")
	}
	var out strings.Builder
	if err := Download(pkg, &out); err != nil {
		t.Fatalf("download: %v\n%s", err, out.String())
	}
	for _, want := range []string{"fetched example.com/lib v1.0.0 (" + libCommit[:12] + ")", "fetched example.com/util v0.1.0 (" + utilCommit[:12] + ")"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("download did not say %q:\n%s", want, out.String())
		}
	}
	if err := builds(t, pkg); err != nil {
		t.Errorf("after download the module does not build: %v", err)
	}
	if lockAfter, _ := os.ReadFile(filepath.Join(root, checker.LockName)); string(lockAfter) != string(lockBefore) {
		t.Errorf("download rewrote the lockfile")
	}
	// Again: nothing to fetch, everything checked.
	out.Reset()
	if err := Download(pkg, &out); err != nil || strings.Contains(out.String(), "fetched") || strings.Count(out.String(), "cached ") != 2 {
		t.Errorf("a second download: %v\n%s", err, out.String())
	}
	// A cache that was changed since is not what was recorded.
	write(t, filepath.Join(checker.CacheDir("example.com/util", utilCommit), "util.dx"), "pub fn twice(n: int) -> int { return n * 3 }\n")
	if err := Download(pkg, &out); err == nil || !strings.Contains(err.Error(), "example.com/util") || !strings.Contains(err.Error(), "do not build") {
		t.Errorf("download over a changed cache: %v", err)
	}
	// Without a lockfile there is nothing pinned to fetch.
	pkg2, _, _, _, _ := setup(t)
	if err := Download(pkg2, &out); err == nil || !strings.Contains(err.Error(), "run deox get") {
		t.Errorf("download without a lockfile: %v, want it to say to run deox get", err)
	}
}

// TestVendor copies the dependencies under vendor/ and builds from
// them with no cache at all; then what it refuses.
func TestVendor(t *testing.T) {
	pkg, root, libCommit, utilCommit := fetched(t)
	var out strings.Builder
	if err := Vendor(pkg, &out); err != nil {
		t.Fatalf("vendor: %v\n%s", err, out.String())
	}
	libDir := checker.VendoredDir(root, "example.com/lib", libCommit)
	utilDir := checker.VendoredDir(root, "example.com/util", utilCommit)
	for _, f := range []string{filepath.Join(libDir, "greet", "greet.dx"), filepath.Join(utilDir, "util.dx"), filepath.Join(root, checker.VendorDir, checker.VendorName)} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("vendor did not write %s: %v", f, err)
		}
	}
	// The cache goes away: the build reads vendor/.
	t.Setenv("DEOX_CACHE", filepath.Join(t.TempDir(), "empty"))
	if err := builds(t, pkg); err != nil {
		t.Fatalf("the module does not build from vendor/ without a cache: %v", err)
	}
	out.Reset()
	if err := Verify(pkg, &out); err != nil || strings.Count(out.String(), "vendor ok") != 2 {
		t.Errorf("verify of a vendored module: %v\n%s", err, out.String())
	}
	// Tidy reads the module's own sources, not the copies under vendor/:
	// with them it would want a require for what util's sources import.
	out.Reset()
	if _, err := moduleImports(root); err != nil {
		t.Errorf("reading the module's imports with vendor/ present: %v", err)
	}
	imports, _ := moduleImports(root)
	for _, imp := range imports {
		if strings.HasPrefix(imp.file, checker.VendorDir+"/") {
			t.Errorf("the module's imports include %s, a vendored file", imp.file)
		}
	}
	// A vendored file that was edited is not what was fetched.
	edited := filepath.Join(utilDir, "util.dx")
	orig, err := os.ReadFile(edited)
	if err != nil {
		t.Fatal(err)
	}
	write(t, edited, "pub fn twice(n: int) -> int { return n * 3 }\n")
	out.Reset()
	if err := Verify(pkg, &out); err == nil || !strings.Contains(out.String(), "example.com/util") || !strings.Contains(err.Error(), "vendor") {
		t.Errorf("verify over an edited vendor/: %v\n%s", err, out.String())
	}
	write(t, edited, string(orig))
	// A lockfile that moved on: vendor/ is out of date, and the build
	// says so instead of using the old copy or the cache.
	lockPath := filepath.Join(root, checker.LockName)
	lock, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	other := strings.Repeat("0", 40)
	if err := os.WriteFile(lockPath, []byte(strings.Replace(string(lock), utilCommit, other, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	sumPath := filepath.Join(root, checker.SumName)
	sum, err := os.ReadFile(sumPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sumPath, []byte(strings.ReplaceAll(string(sum), utilCommit, other)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := builds(t, pkg); err == nil || !strings.Contains(err.Error(), "run deox mod vendor") {
		t.Errorf("a build with vendor/ behind the lockfile: %v, want it to say to run deox mod vendor", err)
	}
	if err := os.WriteFile(lockPath, lock, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sumPath, sum, 0o644); err != nil {
		t.Fatal(err)
	}
	// Vendoring needs the cache: it copies what was fetched and checked.
	if err := Vendor(pkg, &out); err == nil || !strings.Contains(err.Error(), "run deox mod download") {
		t.Errorf("vendor without a cache: %v, want it to say to run deox mod download", err)
	}
	if err := builds(t, pkg); err != nil {
		t.Errorf("a vendor that failed left the module unbuildable: %v", err)
	}
}

// TestVendorLeavesOthersAlone refuses to replace a vendor directory it
// did not write.
func TestVendorLeavesOthersAlone(t *testing.T) {
	pkg, root, _, _ := fetched(t)
	mine := filepath.Join(root, checker.VendorDir, "notes.txt")
	write(t, mine, "not a module\n")
	var out strings.Builder
	if err := Vendor(pkg, &out); err == nil || !strings.Contains(err.Error(), "was not written by deox mod vendor") {
		t.Fatalf("vendor over a directory of the user's: %v", err)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Errorf("the user's file is gone: %v", err)
	}
	// And the build goes on reading the cache.
	if err := builds(t, pkg); err != nil {
		t.Errorf("the module no longer builds: %v", err)
	}
}
