package modget

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/cgen"
	"github.com/poolpOrg/aljunalang/internal/checker"
)

// repo makes a bare git repository at root/name.git whose history is the
// given files, tagged with each tag in turn (every tag on the same
// commit). It returns the file:// URL and the commit hash.
func repo(t *testing.T, root, name string, files map[string]string, tags ...string) (string, string) {
	t.Helper()
	work := filepath.Join(root, name+".work")
	for path, text := range files {
		full := filepath.Join(work, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "init.defaultBranch=main"}, args...)...)
		cmd.Dir = work
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	run("add", ".")
	run("commit", "-q", "-m", "initial")
	for _, tag := range tags {
		run("tag", "-a", tag, "-m", tag)
	}
	commit := run("rev-parse", "HEAD")
	bare := filepath.Join(root, name+".git")
	run("clone", "-q", "--bare", work, bare)
	return "file://" + bare, commit
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// setup builds two libraries, util (required by lib) and lib, and an
// application module requiring lib from git. It returns the app's
// package directory and the commits.
func setup(t *testing.T) (app string, libURL, libCommit, utilURL, utilCommit string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := t.TempDir()
	t.Setenv("ALJUNA_CACHE", filepath.Join(root, "cache"))
	utilURL, utilCommit = repo(t, root, "util", map[string]string{
		"aljuna.mod": "module example.com/util\n",
		"util.aj":    "pub fn twice(n: int) -> int { return n * 2 }\n",
	}, "v0.1.0", "v0.2.0")
	libURL, libCommit = repo(t, root, "lib", map[string]string{
		"aljuna.mod":     "module example.com/lib\nrequire example.com/util " + utilURL + " v0.1.0\n",
		"greet/greet.aj": "import \"example.com/util\"\npub fn hello(n: int) -> string { return f\"hello {util.twice(n)}\" }\n",
	}, "v1.0.0")
	app = filepath.Join(root, "app")
	write(t, filepath.Join(app, "aljuna.mod"), "module example.com/app\nrequire example.com/lib "+libURL+" v1.0.0\n")
	write(t, filepath.Join(app, "cmd", "app", "main.aj"), "import \"example.com/lib/greet\"\nfn main() { print(greet.hello(21)) }\n")
	return filepath.Join(app, "cmd", "app"), libURL, libCommit, utilURL, utilCommit
}

func TestGetAndBuild(t *testing.T) {
	pkg, libURL, libCommit, utilURL, utilCommit := setup(t)
	root := filepath.Dir(filepath.Dir(pkg))
	var out strings.Builder
	if err := Get(pkg, &out); err != nil {
		t.Fatalf("get: %v\n%s", err, out.String())
	}
	lock, err := os.ReadFile(filepath.Join(root, checker.LockName))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"example.com/lib " + libURL + " v1.0.0 " + libCommit,
		"example.com/util " + utilURL + " v0.1.0 " + utilCommit,
	} {
		if !strings.Contains(string(lock), want+"\n") {
			t.Errorf("lockfile lacks %q:\n%s", want, lock)
		}
	}
	for _, c := range []struct{ prefix, commit string }{{"example.com/lib", libCommit}, {"example.com/util", utilCommit}} {
		dir := checker.CacheDir(c.prefix, c.commit)
		if _, err := os.Stat(filepath.Join(dir, checker.ManifestName)); err != nil {
			t.Errorf("%s is not in the cache: %v", c.prefix, err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			t.Errorf("%s keeps its .git in the cache", c.prefix)
		}
	}
	// A second get finds everything cached and rewrites the same lock.
	out.Reset()
	if err := Get(pkg, &out); err != nil {
		t.Fatalf("second get: %v", err)
	}
	if !strings.Contains(out.String(), "cached example.com/lib") {
		t.Errorf("second get fetched again:\n%s", out.String())
	}
	// The compiler resolves through the lockfile and the cache.
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, pkg)
	for _, e := range errs {
		t.Error(e)
	}
	if len(errs) > 0 {
		t.FailNow()
	}
	if _, err := cgen.Generate(info); err != nil {
		t.Fatal(err)
	}
}

func TestMissingLock(t *testing.T) {
	pkg, _, _, _, _ := setup(t)
	_, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, pkg)
	if len(errs) == 0 {
		t.Fatal("a build without a lockfile succeeded")
	}
	msg := errs[0].Error()
	if !strings.Contains(msg, "there is no aljuna.lock") || !strings.Contains(msg, "run aljuna get") {
		t.Errorf("unexpected error: %s", msg)
	}
	// A lock that pins a different version than the manifest asks for.
	root := filepath.Dir(filepath.Dir(pkg))
	write(t, filepath.Join(root, checker.LockName), "example.com/lib file:///nowhere/lib.git v0.9.0 0123456789abcdef0123456789abcdef01234567\n")
	_, errs = checker.CheckDir(checker.Config{StdRoot: "../../std"}, pkg)
	if len(errs) == 0 || !strings.Contains(errs[0].Error(), "pins") {
		t.Errorf("a stale lock was accepted: %v", errs)
	}
}

func TestVersionConflict(t *testing.T) {
	pkg, libURL, _, utilURL, _ := setup(t)
	root := filepath.Dir(filepath.Dir(pkg))
	// The root wants util at v0.2.0 while lib wants v0.1.0.
	write(t, filepath.Join(root, checker.ManifestName), "module example.com/app\nrequire example.com/lib "+libURL+" v1.0.0\nrequire example.com/util "+utilURL+" v0.2.0\n")
	var out strings.Builder
	err := Get(pkg, &out)
	if err == nil {
		t.Fatal("conflicting versions were accepted")
	}
	msg := err.Error()
	for _, want := range []string{"example.com/util is required", "v0.2.0", "v0.1.0", "example.com/app", "example.com/lib"} {
		if !strings.Contains(msg, want) {
			t.Errorf("conflict message lacks %q: %s", want, msg)
		}
	}
}

func TestUnknownVersion(t *testing.T) {
	pkg, libURL, _, _, _ := setup(t)
	root := filepath.Dir(filepath.Dir(pkg))
	write(t, filepath.Join(root, checker.ManifestName), "module example.com/app\nrequire example.com/lib "+libURL+" v9.9.9\n")
	var out strings.Builder
	err := Get(pkg, &out)
	if err == nil || !strings.Contains(err.Error(), "no tag or branch v9.9.9") {
		t.Errorf("unexpected: %v", err)
	}
}

// aljuna.sig records the hash of each fetched tree and of its
// manifest: a cache that no longer holds what was fetched is refused by
// get and reported by verify, and the compiler wants the file.
func TestSig(t *testing.T) {
	pkg, _, libCommit, _, utilCommit := setup(t)
	root := filepath.Dir(filepath.Dir(pkg))
	var out strings.Builder
	if err := Get(pkg, &out); err != nil {
		t.Fatalf("get: %v\n%s", err, out.String())
	}
	sigPath := filepath.Join(root, checker.SigName)
	sig, err := checker.ReadSig(sigPath)
	if err != nil {
		t.Fatal(err)
	}
	dir := checker.CacheDir("example.com/lib", libCommit)
	for _, key := range []string{
		checker.SigKey("example.com/lib", libCommit),
		checker.SigKey("example.com/lib", libCommit) + "/aljuna.mod",
		checker.SigKey("example.com/util", utilCommit),
		checker.SigKey("example.com/util", utilCommit) + "/aljuna.mod",
	} {
		if len(sig[key]) != len("h1:")+64 {
			t.Errorf("no hash for %q in %s: %v", key, checker.SigName, sig)
		}
	}
	if again, err := checker.TreeHash(dir); err != nil || again != sig[checker.SigKey("example.com/lib", libCommit)] {
		t.Fatalf("the cached tree hashes to %s (%v), not what was recorded", again, err)
	}
	out.Reset()
	if err := Verify(pkg, &out); err != nil {
		t.Errorf("verify of an untouched cache: %v\n%s", err, out.String())
	}
	// One file changes in the cache.
	write(t, filepath.Join(dir, "greet", "greet.aj"), "pub fn hello(n: int) -> string { return \"tampered\" }\n")
	out.Reset()
	if err := Verify(pkg, &out); err == nil || !strings.Contains(out.String(), "example.com/lib") {
		t.Errorf("verify accepted a changed tree: %v\n%s", err, out.String())
	}
	if err := Get(pkg, &out); err == nil || !strings.Contains(err.Error(), "hashes to") {
		t.Errorf("get accepted a changed tree: %v", err)
	}
	// Without the file the compiler does not build.
	if err := os.Remove(sigPath); err != nil {
		t.Fatal(err)
	}
	_, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, pkg)
	if len(errs) == 0 || !strings.Contains(errs[0].Error(), "there is no "+checker.SigName) {
		t.Errorf("the compiler built without %s: %v", checker.SigName, errs)
	}
}

// tidy removes a require nothing imports, refuses an import nothing
// provides, and leaves the lockfile and the hashes matching.
func TestTidy(t *testing.T) {
	pkg, libURL, _, utilURL, _ := setup(t)
	root := filepath.Dir(filepath.Dir(pkg))
	manifest := filepath.Join(root, checker.ManifestName)
	// util is required by the root as well, but only lib is imported.
	write(t, manifest, "// the app\nmodule example.com/app\nrequire example.com/lib "+libURL+" v1.0.0\nrequire example.com/util "+utilURL+" v0.1.0\n")
	var out strings.Builder
	if err := Tidy(pkg, &out); err != nil {
		t.Fatalf("tidy: %v\n%s", err, out.String())
	}
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	want := "// the app\nmodule example.com/app\nrequire example.com/lib " + libURL + " v1.0.0\n"
	if string(data) != want {
		t.Errorf("manifest after tidy:\n%s\nwant:\n%s", data, want)
	}
	// lib still brings util in: the lock and the hashes keep it.
	lock, err := checker.ReadLock(filepath.Join(root, checker.LockName))
	if err != nil || lock["example.com/util"] == nil || lock["example.com/lib"] == nil {
		t.Errorf("lock after tidy: %v %v", lock, err)
	}
	if _, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, pkg); len(errs) > 0 {
		t.Errorf("check after tidy: %v", errs[0])
	}
	// A test file's import counts, and one nothing provides is an error.
	write(t, filepath.Join(root, "cmd", "app", "main_test.aj"), "import \"example.com/other/thing\"\n@test fn nothing() { }\n")
	err = Tidy(pkg, &out)
	if err == nil || !strings.Contains(err.Error(), "example.com/other/thing") || !strings.Contains(err.Error(), "cmd/app/main_test.aj") {
		t.Errorf("tidy with an unprovided import: %v", err)
	}
	if data2, _ := os.ReadFile(manifest); string(data2) != want {
		t.Errorf("a failed tidy changed the manifest:\n%s", data2)
	}
}
