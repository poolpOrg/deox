package modget

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/checker"
)

// TestFetchIgnoresLineEndConversion: Git for Windows converts line ends
// to CRLF on checkout unless told not to, and a tree checked out so
// hashes differently from the commit it is. The fetcher says no, over
// whatever the user's configuration says: here the configuration asks
// for the conversion, as a Windows machine's does, and the fetched
// file has the bytes that were committed.
func TestFetchIgnoresLineEndConversion(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	url, commit := repo(t, root, "lib", map[string]string{"aljuna.mod": "module example.com/lib\n", "lib.aj": "pub fn one() -> int {\n    return 1\n}\n"})
	plain := filepath.Join(root, "plain")
	if err := fetch(url, commit, plain); err != nil {
		t.Fatal(err)
	}
	want, err := checker.TreeHash(plain)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_COUNT", "2")
	t.Setenv("GIT_CONFIG_KEY_0", "core.autocrlf")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
	t.Setenv("GIT_CONFIG_KEY_1", "core.eol")
	t.Setenv("GIT_CONFIG_VALUE_1", "crlf")
	converted := filepath.Join(root, "converted")
	if err := fetch(url, commit, converted); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(converted, "lib.aj"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "\r") {
		t.Errorf("the fetched file has carriage returns: %q", data)
	}
	if got, err := checker.TreeHash(converted); err != nil || got != want {
		t.Errorf("the tree hashes as %s (%v) under a configuration that converts line ends, and as %s without", got, err, want)
	}
}

// TestLinkWrittenAsFile: where git cannot make symbolic links it writes
// each as a file holding the target. Such a checkout is refused, with
// the link's name and what to do, instead of being hashed as a tree it
// is not. The checkout is made here by telling git not to make links,
// which is what it does by itself on a Windows that will not let it.
func TestLinkWrittenAsFile(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	work := filepath.Join(root, "work")
	write(t, filepath.Join(work, "data", "real.txt"), "contents\n")
	if err := os.Symlink(filepath.FromSlash("data/real.txt"), filepath.Join(work, "alias.txt")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "init.defaultBranch=main"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	run(work, "init", "-q")
	run(work, "add", ".")
	run(work, "commit", "-q", "-m", "a link")

	links := filepath.Join(root, "links")
	run(root, "clone", "-q", work, links)
	if err := checkLinks(links); err != nil {
		t.Errorf("a checkout with its link as a link is refused: %v", err)
	}
	withLink, err := checker.TreeHash(links)
	if err != nil {
		// .git is in the way of nothing: it holds only files.
		t.Fatal(err)
	}

	flat := filepath.Join(root, "flat")
	run(root, "-c", "core.symlinks=false", "clone", "-q", work, flat)
	if st, err := os.Lstat(filepath.Join(flat, "alias.txt")); err != nil || st.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("git made a link though told not to (%v): the test cannot stand in for a system without links", err)
	}
	err = checkLinks(flat)
	if err == nil || !strings.Contains(err.Error(), "alias.txt") || !strings.Contains(err.Error(), "Developer Mode") {
		t.Errorf("a checkout with its link written as a file: %v; want a refusal that names alias.txt and says what to turn on", err)
	}
	// What the refusal prevents: the two trees are one commit and
	// would be recorded under two hashes.
	if flatHash, err := checker.TreeHash(flat); err == nil && flatHash == withLink {
		t.Errorf("the two checkouts hash alike; the refusal protects nothing")
	}
}
