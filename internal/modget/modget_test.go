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
		if !strings.Contains(string(lock), want+" h1:") {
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
	write(t, filepath.Join(root, checker.LockName), "example.com/lib file:///nowhere/lib.git v0.9.0 0123456789abcdef0123456789abcdef01234567 h1:0000000000000000000000000000000000000000000000000000000000000000\n")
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

// The lockfile pins the tree as well as the commit: a cache that no
// longer holds what was fetched is refused, and so is a lockfile from
// before there was a hash.
func TestLockHash(t *testing.T) {
	pkg, _, libCommit, _, _ := setup(t)
	root := filepath.Dir(filepath.Dir(pkg))
	var out strings.Builder
	if err := Get(pkg, &out); err != nil {
		t.Fatalf("get: %v\n%s", err, out.String())
	}
	lockPath := filepath.Join(root, checker.LockName)
	lock, err := checker.ReadLock(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	e := lock["example.com/lib"]
	if e == nil || len(e.Hash) != len("h1:")+64 {
		t.Fatalf("no tree hash for example.com/lib: %+v", e)
	}
	dir := checker.CacheDir("example.com/lib", libCommit)
	again, err := checker.TreeHash(dir)
	if err != nil || again != e.Hash {
		t.Fatalf("the cached tree hashes to %s (%v), the lock says %s", again, err, e.Hash)
	}
	// One byte changes in the cache.
	write(t, filepath.Join(dir, "greet", "greet.aj"), "pub fn hello(n: int) -> string { return \"tampered\" }\n")
	err = Get(pkg, &out)
	if err == nil || !strings.Contains(err.Error(), "hashes to") {
		t.Errorf("get accepted a changed tree: %v", err)
	}
	// A lockfile without hashes is from an older get.
	data, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	var old []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if f := strings.Fields(line); len(f) == 5 && !strings.HasPrefix(line, "//") {
			line = strings.Join(f[:4], " ")
		}
		old = append(old, line)
	}
	write(t, lockPath, strings.Join(old, "\n")+"\n")
	_, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, pkg)
	if len(errs) == 0 || !strings.Contains(errs[0].Error(), "no content hash") {
		t.Errorf("the compiler accepted a lockfile without hashes: %v", errs)
	}
}

// `require PREFIX @VERSION` takes the repository from the prefix.
func TestShortRequire(t *testing.T) {
	pkg, _, libCommit, _, _ := setup(t)
	root := filepath.Dir(filepath.Dir(pkg))
	// Stand in for the host: https://example.com/ is the test's directory.
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.file://"+filepath.Dir(root)+"/.insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://example.com/")
	write(t, filepath.Join(root, "aljuna.mod"), "module example.com/app\nrequire example.com/lib @v1.0.0\n")
	var out strings.Builder
	if err := Get(pkg, &out); err != nil {
		t.Fatalf("get: %v\n%s", err, out.String())
	}
	lock, err := checker.ReadLock(filepath.Join(root, checker.LockName))
	if err != nil {
		t.Fatal(err)
	}
	if e := lock["example.com/lib"]; e == nil || e.URL != "https://example.com/lib" || e.Commit != libCommit {
		t.Errorf("lock entry: %+v, want https://example.com/lib at %s", e, libCommit)
	}
	if _, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, pkg); len(errs) > 0 {
		t.Errorf("check: %v", errs[0])
	}
	for _, bad := range []string{"require lib @v1.0.0", "require example.com/lib @"} {
		write(t, filepath.Join(root, "aljuna.mod"), "module example.com/app\n"+bad+"\n")
		if _, err := checker.ParseManifest(filepath.Join(root, "aljuna.mod")); err == nil || !strings.Contains(err.Error(), "short form") {
			t.Errorf("%q: got %v, want a short-form error", bad, err)
		}
	}
}
