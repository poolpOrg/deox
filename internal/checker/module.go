package checker

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/token"
)

// Module is a directory tree with a manifest (SPEC §8.1). The manifest,
// deox.mod, is line based:
//
//	module example.com/app
//	require example.com/lib ../lib
//	require example.com/net https://host/net.git v1.2.0
//	allow example.com/net net
//
// A require names a dependency's import prefix and its location: a
// directory relative to the manifest, or a git URL and a version (a tag,
// a branch, or a commit). Git dependencies are fetched by `deox get`
// into the module cache and pinned by the lockfile (SPEC §8.3); the
// compiler only reads the lockfile. An allow line grants the packages
// under a prefix capabilities (docs/capabilities.md, grants.go).
type Module struct {
	Root    string
	Prefix  string
	Deps    map[string]string      // import prefix -> absolute directory, after Expand
	Local   map[string]string      // local requires of this manifest
	Git     map[string]*GitRequire // git requires of this manifest
	Lock    map[string]*LockEntry  // the root's lockfile, by prefix
	LockErr error                  // why the lockfile could not be read
	Sum     Sum                    // the root's deox.sum
	SumErr  error                  // why it could not be read
	// Requesters records, per prefix, which module required it; for
	// conflict messages.
	Requesters map[string]string
	// Vendor is what vendor/deox.vendor lists, prefix to commit; nil
	// when the module vendors nothing.
	Vendor    map[string]string
	VendorErr error // why the list could not be read
	// Allow are the manifest's allow lines, in order; none means that
	// nothing is checked. Only the root's count.
	Allow []*Allow
}

// GitRequire is `require PREFIX URL VERSION`.
type GitRequire struct {
	URL     string
	Version string
}

// LockEntry is one line of deox.lock: a git require resolved to a
// commit.
type LockEntry struct {
	Prefix  string
	URL     string
	Version string
	Commit  string
}

// SumName is the file of hashes next to the manifest, as go.sum is
// next to go.mod: for each git dependency at its pinned commit, the
// hash of its tree and the hash of its manifest.
const SumName = "deox.sum"

// Sum maps "PREFIX COMMIT" and "PREFIX COMMIT/deox.mod" to an h1 hash.
type Sum map[string]string

// SumKey is the key of a module's tree hash in a Sum; the manifest's is
// the same with "/deox.mod" appended.
func SumKey(prefix, commit string) string { return prefix + " " + commit }

// ManifestName is the file that marks a module root.
const ManifestName = "deox.mod"

// LockName is the lockfile next to the manifest.
const LockName = "deox.lock"

// VendorDir is the directory at a module's root that `deox mod
// vendor` copies the git dependencies into, each as PREFIX@COMMIT, and
// VendorName the list of them there. A module that has the list is
// built from that directory and not from the module cache.
const (
	VendorDir  = "vendor"
	VendorName = "deox.vendor"
)

// VendoredDir is where a module's vendor directory keeps a dependency.
func VendoredDir(root, prefix, commit string) string {
	return filepath.Join(root, VendorDir, filepath.FromSlash(prefix)+"@"+commit)
}

// ReadVendor reads the list of vendored modules of the module at root:
// `PREFIX COMMIT` a line, prefix to commit. It is nil without an error
// when the module vendors nothing.
func ReadVendor(root string) (map[string]string, error) {
	path := filepath.Join(root, VendorDir, VendorName)
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		f := strings.Fields(text)
		if len(f) != 2 {
			return nil, fmt.Errorf("%s:%d: expected `PREFIX COMMIT`; run deox mod vendor to write it again", path, line)
		}
		out[f[0]] = f[1]
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

// FindModule walks up from dir looking for a manifest. It returns nil
// without error when there is none: a lone package outside any module.
// The result holds only the root's own requires; LoadModule resolves
// them.
func FindModule(dir string) (*Module, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	for {
		m := filepath.Join(dir, ManifestName)
		if st, err := os.Stat(m); err == nil && !st.IsDir() {
			return ParseManifest(m)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, nil
		}
		dir = parent
	}
}

// LoadModule finds the module above dir and resolves every dependency
// it can reach: local requires through their manifests, git requires
// through the lockfile and the module cache. It is what the compiler
// uses; it fetches nothing.
func LoadModule(dir string) (*Module, error) {
	m, err := FindModule(dir)
	if m == nil || err != nil {
		return m, err
	}
	m.Lock, m.LockErr = ReadLock(filepath.Join(m.Root, LockName))
	m.Sum, m.SumErr = ReadSum(filepath.Join(m.Root, SumName))
	m.Vendor, m.VendorErr = ReadVendor(m.Root)
	err = m.Expand(func(prefix string, r *GitRequire, requester string) (string, error) {
		return m.cachedDir(prefix, r, requester)
	})
	return m, err
}

// cachedDir resolves a git require through the lockfile and the cache.
func (m *Module) cachedDir(prefix string, r *GitRequire, requester string) (string, error) {
	if m.LockErr != nil {
		return "", fmt.Errorf("%s requires %s from git, but %s: run deox get", requester, prefix, m.LockErr)
	}
	e := m.Lock[prefix]
	if e == nil {
		return "", fmt.Errorf("%s requires %s from git, but %s has no entry for it: run deox get", requester, prefix, LockName)
	}
	if e.URL != r.URL || e.Version != r.Version {
		return "", fmt.Errorf("%s requires %s at %s %s, but %s pins %s %s: run deox get", requester, prefix, r.URL, r.Version, LockName, e.URL, e.Version)
	}
	if m.SumErr != nil {
		return "", fmt.Errorf("%s requires %s from git, but %s: run deox get", requester, prefix, m.SumErr)
	}
	if m.Sum[SumKey(prefix, e.Commit)] == "" {
		return "", fmt.Errorf("%s has no hash for %s at commit %s: run deox get", SumName, prefix, e.Commit)
	}
	// A module that vendors its dependencies is built from them alone:
	// the cache is not a fallback, or a build would depend on which
	// machine it runs on.
	if m.VendorErr != nil {
		return "", fmt.Errorf("%s requires %s from git, but %w", requester, prefix, m.VendorErr)
	}
	if m.Vendor != nil {
		dir := VendoredDir(m.Root, prefix, e.Commit)
		switch commit, ok := m.Vendor[prefix]; {
		case !ok:
			return "", fmt.Errorf("%s requires %s from git, and %s/%s does not list it: run deox mod vendor, or remove %s to build from the module cache", requester, prefix, VendorDir, VendorName, VendorDir)
		case commit != e.Commit:
			return "", fmt.Errorf("%s holds %s at commit %s, but %s pins %s: run deox mod vendor", VendorDir, prefix, commit, LockName, e.Commit)
		}
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return "", fmt.Errorf("%s lists %s at commit %s, but %s is not there: run deox mod vendor", VendorName, prefix, e.Commit, dir)
		}
		return dir, nil
	}
	dir := CacheDir(prefix, e.Commit)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", fmt.Errorf("%s at commit %s is not in the module cache (%s): run deox get", prefix, e.Commit, dir)
	}
	return dir, nil
}

// Expand walks the dependency graph from the root manifest: each local
// require is a directory whose own manifest is followed, each git require
// is turned into a directory by resolveGit (the lockfile and cache for
// the compiler, a fetch for deox get) and followed likewise. One
// location per prefix: a prefix required at two locations is an error
// naming both requesters (SPEC §8.3).
func (m *Module) Expand(resolveGit func(prefix string, r *GitRequire, requester string) (string, error)) error {
	m.Deps = map[string]string{}
	m.Requesters = map[string]string{}
	type pending struct {
		mod       *Module
		requester string
	}
	queue := []pending{{m, m.Prefix}}
	where := map[string]string{} // prefix -> how it was required, for messages
	where[m.Prefix] = "the root module"
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		var prefixes []string
		for p := range cur.mod.Local {
			prefixes = append(prefixes, p)
		}
		for p := range cur.mod.Git {
			prefixes = append(prefixes, p)
		}
		sort.Strings(prefixes)
		for _, prefix := range prefixes {
			var dir, desc string
			if d, ok := cur.mod.Local[prefix]; ok {
				dir, desc = d, "directory "+d
			} else {
				r := cur.mod.Git[prefix]
				desc = r.URL + " " + r.Version
				d, err := resolveGit(prefix, r, cur.mod.Prefix)
				if err != nil {
					return err
				}
				dir = d
			}
			if prefix == m.Prefix {
				return fmt.Errorf("%s requires %s, which is the root module itself", cur.mod.Prefix, prefix)
			}
			if _, ok := m.Deps[prefix]; ok {
				// The same prefix again: it must be asked for the same way.
				// Two versions that happen to share a commit still count as
				// two versions, so the manifests disagree in the open.
				if where[prefix] != desc {
					return fmt.Errorf("%s is required at %s by %s and at %s by %s: one version of a module per build (SPEC §8.3); the root manifest decides", prefix, where[prefix], m.Requesters[prefix], desc, cur.mod.Prefix)
				}
				continue
			}
			m.Deps[prefix] = dir
			m.Requesters[prefix] = cur.mod.Prefix
			where[prefix] = desc
			manifest := filepath.Join(dir, ManifestName)
			if st, err := os.Stat(manifest); err == nil && !st.IsDir() {
				dm, err := ParseManifest(manifest)
				if err != nil {
					return err
				}
				if dm.Prefix != prefix {
					return fmt.Errorf("%s requires %s at %s, but the manifest there declares module %s", cur.mod.Prefix, prefix, desc, dm.Prefix)
				}
				queue = append(queue, pending{dm, prefix})
			}
		}
	}
	return nil
}

// CacheRoot is where fetched modules live: target.ModuleCacheRoot,
// $DEOX_CACHE, else $XDG_CACHE_HOME/deox, else ~/.cache/deox, when
// that can be trusted (#2215).
func CacheRoot() string { return target.ModuleCacheRoot() }

// CacheDir is the checkout of a module at a commit.
func CacheDir(prefix, commit string) string {
	return filepath.Join(CacheRoot(), "mod", filepath.FromSlash(prefix)+"@"+commit)
}

// isGitLocation tells a git URL from a directory in a require line.
func isGitLocation(loc string) bool {
	return strings.Contains(loc, "://") || strings.HasPrefix(loc, "git@") || strings.HasSuffix(loc, ".git")
}

// ParseManifest reads a manifest file.
func ParseManifest(path string) (*Module, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	m := &Module{Root: filepath.Dir(path), Deps: map[string]string{}, Local: map[string]string{}, Git: map[string]*GitRequire{}}
	sc := bufio.NewScanner(f)
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "//") {
			continue
		}
		fields := strings.Fields(text)
		switch fields[0] {
		case "module":
			if len(fields) != 2 {
				return nil, fmt.Errorf("%s:%d: module takes one import prefix", path, line)
			}
			if m.Prefix != "" {
				return nil, fmt.Errorf("%s:%d: module is declared twice", path, line)
			}
			m.Prefix = fields[1]
		case "require":
			if len(fields) < 3 || len(fields) > 4 {
				return nil, fmt.Errorf("%s:%d: require takes an import prefix and a directory, or an import prefix, a git URL and a version", path, line)
			}
			prefix := fields[1]
			if _, ok := m.Local[prefix]; ok {
				return nil, fmt.Errorf("%s:%d: %s is required twice", path, line, prefix)
			}
			if _, ok := m.Git[prefix]; ok {
				return nil, fmt.Errorf("%s:%d: %s is required twice", path, line, prefix)
			}
			if isGitLocation(fields[2]) {
				if len(fields) != 4 {
					return nil, fmt.Errorf("%s:%d: a git require needs a version after the URL: a tag, a branch, or a commit", path, line)
				}
				m.Git[prefix] = &GitRequire{URL: fields[2], Version: fields[3]}
				continue
			}
			if len(fields) != 3 {
				return nil, fmt.Errorf("%s:%d: a directory require takes no version; a git URL has a scheme or ends in .git", path, line)
			}
			dir := fields[2]
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(m.Root, filepath.FromSlash(dir))
			}
			m.Local[prefix] = filepath.Clean(dir)
		case "allow":
			a, err := parseAllow(fields, line)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %v", path, line, err)
			}
			for _, b := range m.Allow {
				if b.Prefix == a.Prefix {
					return nil, fmt.Errorf("%s:%d: %s is allowed twice, here and on line %d; one line per prefix", path, line, a.Prefix, b.Line)
				}
			}
			m.Allow = append(m.Allow, a)
		default:
			return nil, fmt.Errorf("%s:%d: unknown directive %q; the manifest knows module, require and allow", path, line, fields[0])
		}
	}
	if m.Prefix == "" {
		return nil, fmt.Errorf("%s: no module line", path)
	}
	// Before Expand, the direct local requires are what resolves.
	for p, d := range m.Local {
		m.Deps[p] = d
	}
	return m, nil
}

// TreeHash is the content hash recorded in deox.sum for a fetched
// module: SHA-256 over every file under dir in path order, each as its
// slash-separated path, a NUL, its size in decimal, a NUL and its
// bytes. A symbolic link is hashed as its target's text, not followed,
// so nothing outside the tree is read.
//
// The hash is the same on every system for the same tree: the order is
// that of the slash-separated paths, whatever the system separates
// paths with (a backslash sorts after the digits and the capitals, a
// slash before them), and a link's target is hashed with slashes,
// which is how git keeps it and not how Windows stores it.
func TreeHash(dir string) (string, error) {
	var rels []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			rels = append(rels, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("hash %s: %w", dir, err)
	}
	sort.Strings(rels)
	h := sha256.New()
	for _, rel := range rels {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		st, err := os.Lstat(p)
		if err != nil {
			return "", fmt.Errorf("hash %s: %w", dir, err)
		}
		if st.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil {
				return "", fmt.Errorf("hash %s: %w", dir, err)
			}
			fmt.Fprintf(h, "%s\x00link\x00%s\x00", rel, filepath.ToSlash(target))
			continue
		}
		if !st.Mode().IsRegular() {
			return "", fmt.Errorf("hash %s: %s is neither a file nor a link", dir, rel)
		}
		fmt.Fprintf(h, "%s\x00%d\x00", rel, st.Size())
		f, err := os.Open(p)
		if err != nil {
			return "", fmt.Errorf("hash %s: %w", dir, err)
		}
		_, err = io.Copy(h, io.LimitReader(f, st.Size()))
		f.Close()
		if err != nil {
			return "", fmt.Errorf("hash %s: %w", dir, err)
		}
	}
	return "h1:" + hex.EncodeToString(h.Sum(nil)), nil
}

// FileHash is the h1 hash of one file's bytes, for a manifest's line in
// deox.sum.
func FileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("hash %s: %w", path, err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, 1<<20)); err != nil {
		return "", fmt.Errorf("hash %s: %w", path, err)
	}
	return "h1:" + hex.EncodeToString(h.Sum(nil)), nil
}

// ReadSum reads deox.sum: `PREFIX COMMIT h1:HASH` for a module's
// tree and `PREFIX COMMIT/deox.mod h1:HASH` for its manifest. A
// missing file is an empty Sum with the error kept for messages.
func ReadSum(path string) (Sum, error) {
	sum := Sum{}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return sum, fmt.Errorf("there is no %s", SumName)
		}
		return sum, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "//") {
			continue
		}
		fields := strings.Fields(text)
		if len(fields) != 3 || !strings.HasPrefix(fields[2], "h1:") {
			return sum, fmt.Errorf("%s:%d: a line is PREFIX COMMIT h1:HASH or PREFIX COMMIT/%s h1:HASH", path, line, ManifestName)
		}
		key := fields[0] + " " + fields[1]
		if old, ok := sum[key]; ok && old != fields[2] {
			return sum, fmt.Errorf("%s:%d: %s is given two different hashes", path, line, key)
		}
		sum[key] = fields[2]
	}
	return sum, sc.Err()
}

// WriteSum writes deox.sum, sorted.
func WriteSum(path string, sum Sum) error {
	keys := make([]string, 0, len(sum))
	for k := range sum {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&sb, "%s %s\n", k, sum[k])
	}
	return os.WriteFile(path, []byte(sb.String()), 0o644)
}

// ReadLock reads a lockfile: one `PREFIX URL VERSION COMMIT` per line.
// A missing file is an empty lock with the error kept for messages.
func ReadLock(path string) (map[string]*LockEntry, error) {
	lock := map[string]*LockEntry{}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return lock, fmt.Errorf("there is no %s", LockName)
		}
		return lock, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "//") {
			continue
		}
		fields := strings.Fields(text)
		if len(fields) != 4 {
			return lock, fmt.Errorf("%s:%d: a lock line is PREFIX URL VERSION COMMIT", path, line)
		}
		lock[fields[0]] = &LockEntry{Prefix: fields[0], URL: fields[1], Version: fields[2], Commit: fields[3]}
	}
	return lock, nil
}

// WriteLock writes the lockfile, sorted by prefix.
func WriteLock(path string, entries []*LockEntry) error {
	sort.Slice(entries, func(i, j int) bool { return entries[i].Prefix < entries[j].Prefix })
	var sb strings.Builder
	sb.WriteString("// Written by deox get: every git dependency of the build, direct or not, pinned to a commit.\n")
	for _, e := range entries {
		fmt.Fprintf(&sb, "%s %s %s %s\n", e.Prefix, e.URL, e.Version, e.Commit)
	}
	return os.WriteFile(path, []byte(sb.String()), 0o644)
}

// isStdPath reports whether an import path is the standard library: its
// first element has no dot (SPEC §8.2).
func isStdPath(path string) bool {
	first := path
	if i := strings.IndexByte(path, '/'); i >= 0 {
		first = path[:i]
	}
	return !strings.Contains(first, ".")
}

// resolveImport maps an import path to a directory (SPEC §8.1): the
// standard library, the current module, or a dependency, by longest
// prefix. It returns "" and a reason when nothing matches.
func (c *Checker) resolveImport(path string) (dir string, reason string) {
	if isStdPath(path) {
		return filepath.Join(c.cfg.StdRoot, filepath.FromSlash(path)), ""
	}
	best, bestDir := "", ""
	try := func(prefix, root string) {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			if len(prefix) > len(best) {
				best, bestDir = prefix, root
			}
		}
	}
	if c.module != nil {
		try(c.module.Prefix, c.module.Root)
		for prefix, root := range c.module.Deps {
			try(prefix, root)
		}
	}
	if best == "" {
		if c.module == nil {
			return "", "no module manifest (deox.mod) is in scope to resolve it"
		}
		var known []string
		known = append(known, c.module.Prefix)
		for prefix := range c.module.Deps {
			known = append(known, prefix)
		}
		sort.Strings(known)
		return "", fmt.Sprintf("no module prefix matches; the manifest knows %s", strings.Join(known, ", "))
	}
	rest := strings.TrimPrefix(path, best)
	return filepath.Join(bestDir, filepath.FromSlash(strings.TrimPrefix(rest, "/"))), ""
}

// internalRoot returns the path prefix a package under an internal
// directory may be imported from, and whether the path has an internal
// element at all (SPEC §8.4). The prefix is "" for a path that starts
// with it, as the standard library's own internal/... does.
func internalRoot(path string) (string, bool) {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if p == "internal" {
			return strings.Join(parts[:i], "/"), true
		}
	}
	return "", false
}

// allowedInternal reports whether the package importer may import an
// internal path. A path of the standard library, internal/x or
// crypto/internal/x, is for the standard library's packages alone:
// the importer must be one of them, and rooted at the parent of the
// internal directory like any other importer.
func (c *Checker) allowedInternal(path, importer string) bool {
	root, internal := internalRoot(path)
	if !internal {
		return true
	}
	if isStdPath(path) && !c.inStd(importer) {
		return false
	}
	return root == "" || importer == root || strings.HasPrefix(importer, root+"/")
}

// inStd reports whether the package with the given path is one of the
// standard library's: its directory lies under the library's root. A
// program's own package may have a path that looks like one.
func (c *Checker) inStd(path string) bool {
	p := c.pkgs[path]
	if p == nil {
		return false
	}
	return c.underStd(p.Dir)
}

// underStd reports whether a file or a directory lies under the
// standard library's root, both read with their symbolic links
// resolved: a library reached through a link (an installed root that
// links to the tree, a build directory) is the library still, and a
// link inside it that leads out is not (asm's review of #1902). Both
// are made absolute first, as Rel cannot relate an absolute path to a
// relative root, which is how a test names the library. A path that
// does not exist on disk, a source given in memory, is resolved as far
// as it exists (realPath).
func (c *Checker) underStd(path string) bool {
	_, ok := c.stdRel(path)
	return ok
}

// stdRel is path relative to the standard library's root, "." for the
// root itself, as underStd reads both, and whether it lies there: one
// decision for a package (inStd), a file (the asm crossing rule), the
// @builtin and capability rules, and the import path of a standard
// package under test (checkEntry).
func (c *Checker) stdRel(path string) (string, bool) {
	if c.cfg.StdRoot == "" || path == "" {
		return "", false
	}
	if c.stdRootReal == "" {
		c.stdRootReal = realPath(c.cfg.StdRoot)
	}
	if c.stdRootReal == "" {
		return "", false
	}
	f := realPath(path)
	if f == "" {
		return "", false
	}
	rel, err := filepath.Rel(c.stdRootReal, f)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

// realPath is path made absolute with its symbolic links resolved: of
// a path that does not exist (a source given in memory), its longest
// part that does, the rest joined as written, so that a file named
// under a linked root is read under the root it links to; "" where it
// cannot be made absolute.
func realPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	rest := ""
	for dir := abs; ; dir = filepath.Dir(dir) {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		if parent := filepath.Dir(dir); parent == dir {
			return abs
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}

// fileSelected applies the file-name suffix rules of SPEC §8.5 for the
// target of this check: _test files belong to the test build; _<os>,
// _<arch>, and _<os>_<arch> suffixes select the platform.
func (c *Checker) fileSelected(name string) bool {
	return FileSelectedFor(c.cfg.Target, name)
}

// FileSelected reports whether the file named name belongs to a build of
// its package on this platform (SPEC §8.5): not a _test file and not one
// suffixed for another system. Tools that read a package without checking
// it, such as the documentation generator, select files with it.
func FileSelected(name string) bool {
	return FileSelectedFor(target.Host(), name)
}

// FileSelectedFor is FileSelected for a build for t.
func FileSelectedFor(t target.Target, name string) bool {
	t = t.Resolve()
	base := strings.TrimSuffix(name, ".dx")
	parts := strings.Split(base, "_")
	if len(parts) == 1 {
		return true
	}
	last := parts[len(parts)-1]
	if last == "test" {
		return false
	}
	if target.KnownArch(last) {
		if last != t.Arch {
			return false
		}
		if len(parts) >= 3 && target.KnownOS(parts[len(parts)-2]) {
			return t.IsOS(parts[len(parts)-2])
		}
		return true
	}
	if target.KnownOS(last) {
		return t.IsOS(last)
	}
	return true
}

// buildSelected evaluates the file-level @build conditions of f (SPEC
// §8.5) for the target of this check. A file with several must satisfy
// them all. A condition that is not one is an error, and the file is
// then kept, so the mistake is reported once and not again as every
// name the file declares going missing.
// TestFileSelectedFor reports whether name is a test file of a test
// build for t: it ends in _test.dx, and what stands before _test
// selects it as it would any other file, so x_windows_test.dx is a
// test for Windows alone. A target of the system none has no test
// build, as deox test cannot run there: no test file is selected for
// it (#2344), and the package's other files are checked alone.
func TestFileSelectedFor(t target.Target, name string) bool {
	return !t.Resolve().IsFreestanding() && testFileNamedFor(t, name)
}

// testFileNamedFor reports whether name is a test file whose name
// selects it for t, whatever t's system: what a test build for a
// freestanding target reads when a Go test asks for one
// (Config.FreestandingTests).
func testFileNamedFor(t target.Target, name string) bool {
	base, ok := strings.CutSuffix(name, "_test.dx")
	return ok && FileSelectedFor(t, base+".dx")
}

func (c *Checker) buildSelected(f *ast.File) bool {
	t := c.cfg.Target.Resolve()
	keep := true
	for _, a := range f.Attrs {
		if a.Name != "build" {
			continue
		}
		if len(a.Args) != 1 {
			c.errors = append(c.errors, &Error{File: f.Name, Pos: a.At, Msg: `@build takes one condition, as in @build(os == "linux" || arch == "arm64")`})
			return true
		}
		ok, err := EvalBuild(t, c.cfg.With, a.Args[0])
		if err != nil {
			c.errors = append(c.errors, &Error{File: f.Name, Pos: err.Pos, Msg: err.Msg})
			return true
		}
		keep = keep && ok
	}
	return keep
}

// EvalBuild evaluates a build condition for t and the names of the
// build's -with flags: comparisons of `os` and `arch` with string
// literals by == and !=, and `with("NAME")`, joined by &&, || and !,
// with parentheses. A name that is not a known system or architecture
// is an error, not false: a misspelt condition would otherwise drop its
// file from every build without a word. A `with` name is the program's
// to choose, so one no build gives is false; a misspelt one is found by
// the build that lacks what it wanted.
func EvalBuild(t target.Target, with []string, e ast.Expr) (bool, *Error) {
	t = t.Resolve()
	switch e := e.(type) {
	case *ast.ParenExpr:
		return EvalBuild(t, with, e.X)
	case *ast.UnaryExpr:
		if e.Op == token.NOT {
			v, err := EvalBuild(t, with, e.X)
			return !v, err
		}
	case *ast.CallExpr:
		if id, ok := e.Fun.(*ast.Ident); ok && id.Name == "with" && !e.As {
			var lit *ast.BasicLit
			if len(e.Args) == 1 && e.Args[0].Name == "" && !e.Args[0].Spread {
				lit, _ = e.Args[0].Value.(*ast.BasicLit)
			}
			if lit == nil || (lit.Kind != token.STRING && lit.Kind != token.RAWSTRING) {
				return false, &Error{Pos: e.At, Msg: `@build: with takes one name in a string, as in @build(with("blas"))`}
			}
			if !ValidWith(lit.Lit) {
				return false, &Error{Pos: lit.At, Msg: fmt.Sprintf("@build: %q is not a name -with can give; a name is lowercase letters, digits, _ and -, starting with a letter", lit.Lit)}
			}
			return slices.Contains(with, lit.Lit), nil
		}
	case *ast.BinaryExpr:
		switch e.Op {
		case token.LAND, token.LOR:
			// Both sides are evaluated: an error on the right must not
			// depend on the target the left was true for.
			x, err := EvalBuild(t, with, e.X)
			if err != nil {
				return false, err
			}
			y, err := EvalBuild(t, with, e.Y)
			if err != nil {
				return false, err
			}
			if e.Op == token.LAND {
				return x && y, nil
			}
			return x || y, nil
		case token.EQL, token.NEQ:
			id, lit := buildOperands(e.X, e.Y)
			if id == nil {
				id, lit = buildOperands(e.Y, e.X)
			}
			if id == nil {
				break
			}
			// The literal's text without its quotes; no known name
			// needs an escape.
			val := lit.Lit
			var have string
			switch id.Name {
			case "os":
				if !target.KnownOS(val) {
					return false, &Error{Pos: lit.At, Msg: fmt.Sprintf("@build: unknown operating system %q; the known ones are %s", val, strings.Join(target.OSNames(), ", "))}
				}
				// android is linux too (target.Implies).
				return t.IsOS(val) == (e.Op == token.EQL), nil
			case "arch":
				if !target.KnownArch(val) {
					return false, &Error{Pos: lit.At, Msg: fmt.Sprintf("@build: unknown architecture %q; the known ones are %s", val, strings.Join(target.ArchNames(), ", "))}
				}
				have = t.Arch
			default:
				return false, &Error{Pos: id.At, Msg: fmt.Sprintf("@build: unknown name %s; a build condition compares os or arch with a string", id.Name)}
			}
			return (have == val) == (e.Op == token.EQL), nil
		}
	}
	return false, &Error{Pos: e.Pos(), Msg: `@build: not a build condition; write comparisons of os and arch with strings, and with("NAME") for a -with flag, joined by &&, || and !, as in @build(os == "linux" && arch != "amd64")`}
}

// ValidWith reports whether name may be given to -with and asked for by
// with(...): lowercase ASCII letters, digits, _ and -, starting with a
// letter, so that it reads the same in a flag, a file and a cache key.
func ValidWith(name string) bool {
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// buildOperands returns a and b when they are a name and a string.
func buildOperands(a, b ast.Expr) (*ast.Ident, *ast.BasicLit) {
	id, ok := a.(*ast.Ident)
	if !ok {
		return nil, nil
	}
	lit, ok := b.(*ast.BasicLit)
	if !ok || (lit.Kind != token.STRING && lit.Kind != token.RAWSTRING) {
		return nil, nil
	}
	return id, lit
}
