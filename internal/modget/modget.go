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

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/checker"
	"github.com/poolpOrg/aljunalang/internal/parser"
	"sort"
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
	// What was pinned and hashed before, if anything: a commit that
	// was fetched once must hash the same when it is fetched again.
	before, _ := checker.ReadLock(filepath.Join(m.Root, checker.LockName))
	known, _ := checker.ReadSum(filepath.Join(m.Root, checker.SumName))
	sum := checker.Sum{}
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
		key := checker.SumKey(prefix, commit)
		if old := known[key]; old != "" && old != hash {
			return "", fmt.Errorf("%s at commit %s hashes to %s, but %s recorded %s: the module cache (%s) or the repository does not hold what was fetched before; remove that directory and run aljuna get again, and do not build until the two agree", prefix, commit[:12], hash, checker.SumName, old, cache)
		}
		if old := before[prefix]; old != nil && old.Commit != commit && old.URL == r.URL && old.Version == r.Version {
			fmt.Fprintf(out, "moved %s %s: %s was pinned, the remote now has %s\n", prefix, r.Version, old.Commit[:12], commit[:12])
		}
		sum[key] = hash
		manifest := filepath.Join(cache, checker.ManifestName)
		if st, err := os.Stat(manifest); err == nil && !st.IsDir() {
			mh, err := checker.FileHash(manifest)
			if err != nil {
				return "", err
			}
			sum[key+"/"+checker.ManifestName] = mh
		}
		entries = append(entries, &checker.LockEntry{Prefix: prefix, URL: r.URL, Version: r.Version, Commit: commit})
		return cache, nil
	})
	if err != nil {
		return err
	}
	path := filepath.Join(m.Root, checker.LockName)
	sumPath := filepath.Join(m.Root, checker.SumName)
	if len(entries) == 0 {
		// Nothing from git: no lockfile and no hashes, and stale ones go.
		for _, p := range []string{path, sumPath} {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		fmt.Fprintf(out, "no git dependencies\n")
		return nil
	}
	if err := checker.WriteLock(path, entries); err != nil {
		return err
	}
	if err := checker.WriteSum(sumPath, sum); err != nil {
		return err
	}
	fmt.Fprintf(out, "wrote %s and %s with %d module(s)\n", checker.LockName, checker.SumName, len(entries))
	return nil
}

// Verify hashes every git dependency in the module cache again and
// compares it with aljuna.sum: the check the compiler does not make on
// each build. It reports every module that differs and fails if any did.
func Verify(dir string, out io.Writer) error {
	m, err := checker.LoadModule(dir)
	if err != nil {
		return err
	}
	if m == nil {
		return fmt.Errorf("no module manifest (%s) above %s", checker.ManifestName, dir)
	}
	var prefixes []string
	for p := range m.Lock {
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)
	// A module that vendors is built from vendor/: that is what is
	// checked, and the cache need not hold anything.
	bad, err := verifyVendor(m, out)
	if err != nil {
		return err
	}
	for _, prefix := range prefixes {
		if m.Vendor != nil {
			break
		}
		e := m.Lock[prefix]
		cache := checker.CacheDir(prefix, e.Commit)
		hash, err := checker.TreeHash(cache)
		if err != nil {
			return err
		}
		if want := m.Sum[checker.SumKey(prefix, e.Commit)]; want != hash {
			fmt.Fprintf(out, "%s at %s: the cache hashes to %s, %s says %s\n", prefix, e.Commit[:12], hash, checker.SumName, want)
			bad++
			continue
		}
		fmt.Fprintf(out, "%s at %s: ok\n", prefix, e.Commit[:12])
	}
	if bad > 0 {
		where := "the cache"
		if m.Vendor != nil {
			where = checker.VendorDir
		}
		return fmt.Errorf("%d module(s) in %s are not what %s records", bad, where, checker.SumName)
	}
	return nil
}

// Tidy makes the manifest say what the module's sources import, then
// runs Get. A require no source file imports is removed; an import that
// no require provides is an error naming the line to add, since a
// dependency is always written with the URL it comes from and that
// cannot be guessed. Every `.aj` file under the module root counts,
// test files and files for other platforms included; a directory with
// its own manifest is another module and is not read, nor is one whose
// name starts with a dot or an underscore, nor testdata.
func Tidy(dir string, out io.Writer) error {
	m, err := checker.FindModule(dir)
	if err != nil {
		return err
	}
	if m == nil {
		return fmt.Errorf("no module manifest (%s) above %s", checker.ManifestName, dir)
	}
	imports, err := moduleImports(m.Root)
	if err != nil {
		return err
	}
	var required []string
	for p := range m.Local {
		required = append(required, p)
	}
	for p := range m.Git {
		required = append(required, p)
	}
	used := map[string]bool{}
	var missing []string
	for _, imp := range imports {
		if imp.path == m.Prefix || strings.HasPrefix(imp.path, m.Prefix+"/") {
			continue
		}
		// The longest required prefix provides the import.
		best := ""
		for _, p := range required {
			if (imp.path == p || strings.HasPrefix(imp.path, p+"/")) && len(p) > len(best) {
				best = p
			}
		}
		if best == "" {
			missing = append(missing, fmt.Sprintf("%s imports %q", imp.file, imp.path))
			continue
		}
		used[best] = true
	}
	if len(missing) > 0 {
		return fmt.Errorf("no require provides these imports; add `require PREFIX URL VERSION` (or a directory) to %s for each:\n  %s", checker.ManifestName, strings.Join(missing, "\n  "))
	}
	manifest := filepath.Join(m.Root, checker.ManifestName)
	data, err := os.ReadFile(manifest)
	if err != nil {
		return err
	}
	var kept []string
	removed := 0
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "require" && !used[f[1]] {
			fmt.Fprintf(out, "removed require %s: nothing imports it\n", f[1])
			removed++
			continue
		}
		kept = append(kept, line)
	}
	if removed > 0 {
		if err := os.WriteFile(manifest, []byte(strings.Join(kept, "\n")+"\n"), 0o644); err != nil {
			return err
		}
	}
	return Get(m.Root, out)
}

type sourceImport struct{ file, path string }

// moduleImports lists the imports of every source file of the module
// at root that are not of the standard library.
func moduleImports(root string) ([]sourceImport, error) {
	var out []sourceImport
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p == root {
				return nil
			}
			if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" {
				return filepath.SkipDir
			}
			// The vendored copies of the dependencies are not the
			// module's own sources.
			if name == checker.VendorDir && filepath.Dir(p) == root {
				if st, err := os.Stat(filepath.Join(p, checker.VendorName)); err == nil && !st.IsDir() {
					return filepath.SkipDir
				}
			}
			if st, err := os.Stat(filepath.Join(p, checker.ManifestName)); err == nil && !st.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".aj") {
			return nil
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		if st.Size() > 16<<20 {
			return fmt.Errorf("%s is too large to be a source file", p)
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		f, err := parser.ParseFile(p, src)
		if f == nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		// A file with a syntax error still says what it imports.
		for _, decl := range f.Decls {
			if imp, ok := decl.(*ast.ImportDecl); ok && strings.Contains(strings.SplitN(imp.Path, "/", 2)[0], ".") {
				out = append(out, sourceImport{file: filepath.ToSlash(rel), path: imp.Path})
			}
		}
		return nil
	})
	return out, err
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
	if err := checkLinks(tmp); err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(tmp, ".git")); err != nil {
		return err
	}
	return os.Rename(tmp, cache)
}

// checkLinks refuses a checkout in which git wrote a symbolic link as
// a plain file holding the link's target, which is what it does where
// it cannot make links (Windows without Developer Mode or an
// administrator's rights). Such a tree would hash differently from the
// same commit fetched anywhere else, and aljuna.sum would call it
// tampered with; and a program reading through the link would read the
// target's name instead of its contents.
func checkLinks(dir string) error {
	out, err := git(dir, "ls-files", "-s", "-z")
	if err != nil {
		return err
	}
	for _, entry := range strings.Split(out, "\x00") {
		// "<mode> <object> <stage>\t<path>"
		meta, path, ok := strings.Cut(entry, "\t")
		if !ok || !strings.HasPrefix(meta, "120000 ") {
			continue
		}
		st, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(path)))
		if err != nil || st.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("the repository holds a symbolic link, %s, and git could not make it here, so the tree would not be the one aljuna.sum records. On Windows, turn on Developer Mode (Settings, System, For developers) or run as an administrator, then fetch again", path)
		}
	}
	return nil
}

// git runs a git command in dir ("" for the current directory) and
// returns its standard output; stderr becomes the error text.
//
// Two settings are fixed, whatever the user's configuration says, so
// that a commit checks out as the same bytes on every system: no
// conversion of line ends (Git for Windows converts to CRLF unless
// told not to), and symbolic links as links.
func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "core.autocrlf=false", "-c", "core.symlinks=true"}, args...)...)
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
