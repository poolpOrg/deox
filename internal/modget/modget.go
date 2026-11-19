// Package modget fetches a module's git dependencies into the module
// cache and writes the lockfile (SPEC §8.3). It is the tool side of
// dependency handling; the compiler only reads what it leaves behind.
package modget

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/checker"
)

var hexRe = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// Get resolves every git require reachable from the module above dir,
// direct or through a dependency's own manifest, fetches each at its
// version into the cache, and writes aljuna.lock at the module root.
// Progress goes to out.
func Get(dir string, out io.Writer) error {
	m, err := checker.FindModule(dir)
	if err != nil {
		return err
	}
	if m == nil {
		return fmt.Errorf("no module manifest (%s) above %s", checker.ManifestName, dir)
	}
	// What the lockfile pinned before, if anything: a commit that was
	// fetched once must hash the same when it is fetched again.
	before, _ := checker.ReadLock(filepath.Join(m.Root, checker.LockName))
	var entries []*checker.LockEntry
	err = m.Expand(func(prefix string, r *checker.GitRequire, requester string) (string, error) {
		commit, err := resolveVersion(r.URL, r.Version)
		if err != nil {
			return "", fmt.Errorf("%s requires %s at %s %s: %v", requester, prefix, r.URL, r.Version, err)
		}
		cache := checker.CacheDir(prefix, commit)
		if st, err := os.Stat(cache); err != nil || !st.IsDir() {
			fmt.Fprintf(out, "fetching %s %s (%s)\n", prefix, r.Version, commit[:12])
			if err := fetch(r.URL, commit, cache); err != nil {
				return "", fmt.Errorf("%s requires %s at %s %s: %v", requester, prefix, r.URL, r.Version, err)
			}
		} else {
			fmt.Fprintf(out, "cached %s %s (%s)\n", prefix, r.Version, commit[:12])
		}
		hash, err := checker.TreeHash(cache)
		if err != nil {
			return "", fmt.Errorf("%s requires %s at %s %s: %w", requester, prefix, r.URL, r.Version, err)
		}
		if old := before[prefix]; old != nil && old.Hash != "" {
			switch {
			case old.Commit == commit && old.Hash != hash:
				return "", fmt.Errorf("%s at commit %s hashes to %s, but %s recorded %s: the module cache (%s) or the repository does not hold what was fetched before; remove that directory and run aljuna get again, and do not build until the two agree", prefix, commit[:12], hash, checker.LockName, old.Hash, cache)
			case old.Commit != commit && old.URL == r.URL && old.Version == r.Version:
				fmt.Fprintf(out, "moved %s %s: %s was pinned, the remote now has %s\n", prefix, r.Version, old.Commit[:12], commit[:12])
			}
		}
		entries = append(entries, &checker.LockEntry{Prefix: prefix, URL: r.URL, Version: r.Version, Commit: commit, Hash: hash})
		return cache, nil
	})
	if err != nil {
		return err
	}
	path := filepath.Join(m.Root, checker.LockName)
	if len(entries) == 0 {
		// Nothing from git: no lockfile, and a stale one goes.
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		fmt.Fprintf(out, "no git dependencies\n")
		return nil
	}
	if err := checker.WriteLock(path, entries); err != nil {
		return err
	}
	fmt.Fprintf(out, "wrote %s with %d module(s)\n", checker.LockName, len(entries))
	return nil
}

// resolveVersion turns a tag, branch, or commit into a full commit hash
// without fetching more than the remote's ref list.
func resolveVersion(url, version string) (string, error) {
	outb, err := git("", "ls-remote", url, "refs/tags/"+version, "refs/tags/"+version+"^{}", "refs/heads/"+version)
	if err != nil {
		return "", err
	}
	refs := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(outb), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 {
			refs[f[1]] = f[0]
		}
	}
	// An annotated tag resolves to the commit it points at.
	if c, ok := refs["refs/tags/"+version+"^{}"]; ok {
		return c, nil
	}
	if c, ok := refs["refs/tags/"+version]; ok {
		return c, nil
	}
	if c, ok := refs["refs/heads/"+version]; ok {
		return c, nil
	}
	if hexRe.MatchString(version) {
		if len(version) == 40 {
			return version, nil
		}
		// A short hash: the clone below finds the full one.
		return expandHash(url, version)
	}
	return "", fmt.Errorf("the remote has no tag or branch %s", version)
}

// expandHash clones to a temporary directory to resolve a short hash.
func expandHash(url, short string) (string, error) {
	tmp, err := os.MkdirTemp("", "aljuna-get-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	if _, err := git("", "clone", "-q", url, tmp); err != nil {
		return "", err
	}
	full, err := git(tmp, "rev-parse", "--verify", short+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("the repository has no commit %s", short)
	}
	return strings.TrimSpace(full), nil
}

// fetch clones url, checks out commit, and moves the tree into place
// without its .git so that the cache holds plain sources.
func fetch(url, commit, cache string) error {
	if err := os.MkdirAll(filepath.Dir(cache), 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(cache), ".fetch-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if _, err := git("", "clone", "-q", url, tmp); err != nil {
		return err
	}
	if _, err := git(tmp, "checkout", "-q", commit); err != nil {
		return fmt.Errorf("the repository has no commit %s", commit)
	}
	if err := os.RemoveAll(filepath.Join(tmp, ".git")); err != nil {
		return err
	}
	return os.Rename(tmp, cache)
}

// git runs a git command in dir ("" for the current directory) and
// returns its standard output; stderr becomes the error text.
func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", args[0], msg)
	}
	return stdout.String(), nil
}
