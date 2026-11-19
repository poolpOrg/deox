package modget

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/checker"
	"github.com/poolpOrg/aljunalang/internal/parser"
)

// maxSource bounds a source file read for its imports.
const maxSource = 16 << 20

// root finds the module above dir and reads its lockfile and hashes,
// without resolving anything: what the commands that work from the
// lockfile start from.
func root(dir string) (*checker.Module, error) {
	m, err := checker.FindModule(dir)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, fmt.Errorf("no module manifest (%s) above %s", checker.ManifestName, dir)
	}
	m.Lock, m.LockErr = checker.ReadLock(filepath.Join(m.Root, checker.LockName))
	m.Sum, m.SumErr = checker.ReadSum(filepath.Join(m.Root, checker.SumName))
	return m, nil
}

// pinned lists the lockfile's entries in order, or says why there is
// nothing to work from: a module with git requires and no lockfile has
// not been through aljuna get.
func pinned(m *checker.Module) ([]*checker.LockEntry, error) {
	if m.LockErr != nil {
		_, err := os.Stat(filepath.Join(m.Root, checker.LockName))
		if len(m.Git) == 0 && errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: run aljuna get, which resolves the versions and writes it", m.LockErr)
	}
	if m.SumErr != nil && len(m.Lock) > 0 {
		return nil, fmt.Errorf("%w: run aljuna get, which writes it", m.SumErr)
	}
	var out []*checker.LockEntry
	for _, e := range m.Lock {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Prefix < out[j].Prefix })
	return out, nil
}

// Download fetches into the module cache what aljuna.lock pins and is
// not there yet, and checks every pinned module against aljuna.sum. It
// resolves no version and writes neither file: it is `aljuna get` for a
// machine that must build exactly what was committed, a CI runner or
// one about to go offline. Nothing is built.
func Download(dir string, out io.Writer) error {
	m, err := root(dir)
	if err != nil {
		return err
	}
	entries, err := pinned(m)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		fmt.Fprintf(out, "no git dependencies\n")
		return nil
	}
	for _, e := range entries {
		want := m.Sum[checker.SumKey(e.Prefix, e.Commit)]
		if want == "" {
			return fmt.Errorf("%s has no hash for %s at commit %s: run aljuna get", checker.SumName, e.Prefix, e.Commit)
		}
		cache := checker.CacheDir(e.Prefix, e.Commit)
		state := "cached"
		if st, err := os.Stat(cache); err != nil || !st.IsDir() {
			state = "fetched"
			if err := fetch(e.URL, e.Commit, cache); err != nil {
				return fmt.Errorf("%s at %s %s: %w", e.Prefix, e.URL, e.Version, err)
			}
		}
		hash, err := checker.TreeHash(cache)
		if err != nil {
			return err
		}
		if hash != want {
			return fmt.Errorf("%s at commit %s hashes to %s, but %s records %s: the repository or the module cache (%s) does not hold what was fetched before; do not build until the two agree", e.Prefix, e.Commit[:12], hash, checker.SumName, want, cache)
		}
		fmt.Fprintf(out, "%s %s %s (%s)\n", state, e.Prefix, e.Version, e.Commit[:12])
	}
	return nil
}

// Graph prints the module requirement graph, an edge a line: the module
// that requires, the module required, and where it comes from: a git
// URL with the version asked for and the commit pinned, or a directory.
// The root's edges come first, then each dependency's in order.
func Graph(dir string, out io.Writer) error {
	m, err := checker.LoadModule(dir)
	if err != nil {
		return err
	}
	if m == nil {
		return fmt.Errorf("no module manifest (%s) above %s", checker.ManifestName, dir)
	}
	edges := func(mod *checker.Module) {
		var prefixes []string
		for p := range mod.Local {
			prefixes = append(prefixes, p)
		}
		for p := range mod.Git {
			prefixes = append(prefixes, p)
		}
		sort.Strings(prefixes)
		for _, p := range prefixes {
			if d, ok := mod.Local[p]; ok {
				fmt.Fprintf(out, "%s %s %s\n", mod.Prefix, p, d)
				continue
			}
			r := mod.Git[p]
			commit := ""
			if e := m.Lock[p]; e != nil && len(e.Commit) >= 12 {
				commit = " " + e.Commit[:12]
			}
			fmt.Fprintf(out, "%s %s %s %s%s\n", mod.Prefix, p, r.URL, r.Version, commit)
		}
	}
	edges(m)
	var deps []string
	for p := range m.Deps {
		deps = append(deps, p)
	}
	sort.Strings(deps)
	for _, p := range deps {
		manifest := filepath.Join(m.Deps[p], checker.ManifestName)
		if st, err := os.Stat(manifest); err != nil || st.IsDir() {
			continue // a dependency without a manifest requires nothing
		}
		dm, err := checker.ParseManifest(manifest)
		if err != nil {
			return err
		}
		edges(dm)
	}
	return nil
}

// packageImports lists what the package in dir imports. tests says
// whether its _test.aj files count: they do for the module being
// built, and not for a dependency, whose tests are not.
func packageImports(dir string, tests bool) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".aj") || (!tests && strings.HasSuffix(name, "_test.aj")) {
			continue
		}
		path := filepath.Join(dir, name)
		st, err := e.Info()
		if err != nil {
			return nil, err
		}
		if st.Size() > maxSource {
			return nil, fmt.Errorf("%s is too large to be a source file", path)
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		f, err := parser.ParseFile(path, src)
		if f == nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		for _, decl := range f.Decls {
			if imp, ok := decl.(*ast.ImportDecl); ok && !seen[imp.Path] {
				seen[imp.Path] = true
				out = append(out, imp.Path)
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// Why prints why the module above dir needs pkg, an import path or a
// module's prefix: the shortest chain of imports from a package of the
// module to it, a package a line. When nothing leads there it says so.
func Why(dir, pkg string, out io.Writer) error {
	m, err := checker.LoadModule(dir)
	if err != nil {
		return err
	}
	if m == nil {
		return fmt.Errorf("no module manifest (%s) above %s", checker.ManifestName, dir)
	}
	pkg = strings.TrimSuffix(pkg, "/")
	// Where a package of the build lives: the longest module prefix
	// that is the start of its path.
	locate := func(path string) (string, bool) {
		best, bestDir := "", ""
		consider := func(prefix, d string) {
			if (path == prefix || strings.HasPrefix(path, prefix+"/")) && len(prefix) > len(best) {
				best, bestDir = prefix, d
			}
		}
		consider(m.Prefix, m.Root)
		for p, d := range m.Deps {
			consider(p, d)
		}
		if best == "" {
			return "", false
		}
		return filepath.Join(bestDir, filepath.FromSlash(strings.TrimPrefix(strings.TrimPrefix(path, best), "/"))), true
	}
	// The packages of the module itself are where every chain starts.
	var starts []string
	err = filepath.WalkDir(m.Root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p != m.Root && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" || name == checker.VendorDir) {
				return filepath.SkipDir
			}
			if p != m.Root {
				if st, err := os.Stat(filepath.Join(p, checker.ManifestName)); err == nil && !st.IsDir() {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if strings.HasSuffix(name, ".aj") {
			rel, err := filepath.Rel(m.Root, filepath.Dir(p))
			if err != nil {
				return err
			}
			path := m.Prefix
			if rel != "." {
				path += "/" + filepath.ToSlash(rel)
			}
			if len(starts) == 0 || starts[len(starts)-1] != path {
				starts = append(starts, path)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(starts)
	matches := func(path string) bool { return path == pkg || strings.HasPrefix(path, pkg+"/") }
	parent := map[string]string{}
	seen := map[string]bool{}
	queue := []string{}
	for _, s := range starts {
		if !seen[s] {
			seen[s] = true
			queue = append(queue, s)
		}
	}
	found := ""
	for len(queue) > 0 && found == "" {
		cur := queue[0]
		queue = queue[1:]
		if matches(cur) && !strings.HasPrefix(cur, m.Prefix+"/") && cur != m.Prefix {
			found = cur
			break
		}
		d, ok := locate(cur)
		if !ok {
			continue // a standard package: where a chain ends
		}
		imports, err := packageImports(d, cur == m.Prefix || strings.HasPrefix(cur, m.Prefix+"/"))
		if err != nil {
			return err
		}
		for _, imp := range imports {
			if seen[imp] {
				continue
			}
			seen[imp] = true
			parent[imp] = cur
			if matches(imp) {
				found = imp
				break
			}
			queue = append(queue, imp)
		}
	}
	fmt.Fprintf(out, "# %s\n", pkg)
	if found == "" {
		if matches(m.Prefix) || seen[pkg] {
			fmt.Fprintf(out, "(%s is a package of the module %s itself)\n", pkg, m.Prefix)
			return nil
		}
		fmt.Fprintf(out, "(the module %s does not need %s)\n", m.Prefix, pkg)
		return nil
	}
	var chain []string
	for p := found; p != ""; p = parent[p] {
		chain = append(chain, p)
	}
	for i := len(chain) - 1; i >= 0; i-- {
		fmt.Fprintln(out, chain[i])
	}
	return nil
}

// copyTree copies the files and links of src to dst, which must not
// exist. It is what the cache holds: plain files and symbolic links.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(to, 0o755)
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(target, to)
		case info.Mode().IsRegular():
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			defer in.Close()
			outf, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
			if err != nil {
				return err
			}
			if _, err := io.Copy(outf, io.LimitReader(in, info.Size())); err != nil {
				outf.Close()
				return fmt.Errorf("copying %s: %w", p, err)
			}
			return outf.Close()
		}
		return fmt.Errorf("%s is neither a file nor a link", p)
	})
}

// Vendor copies the module's git dependencies, as aljuna.lock pins them
// and the cache holds them, under vendor/ at the module root, and
// lists them in vendor/aljuna.vendor. A module with that list builds
// from vendor/ and never from the cache, on a machine with neither
// network nor cache. Each tree is checked against aljuna.sum before it
// is copied and after: what is vendored is what was fetched. Local
// requires are directories already and stay where they are.
func Vendor(dir string, out io.Writer) error {
	m, err := root(dir)
	if err != nil {
		return err
	}
	entries, err := pinned(m)
	if err != nil {
		return err
	}
	vendor := filepath.Join(m.Root, checker.VendorDir)
	list := filepath.Join(vendor, checker.VendorName)
	if _, err := os.Lstat(vendor); err == nil {
		// Never replace a directory this command did not write.
		if st, err := os.Stat(list); err != nil || st.IsDir() {
			return fmt.Errorf("%s exists and has no %s: it was not written by aljuna mod vendor, and is left alone; move it away first", vendor, checker.VendorName)
		}
	}
	if len(entries) == 0 {
		if err := os.RemoveAll(vendor); err != nil {
			return err
		}
		fmt.Fprintf(out, "no git dependencies: nothing to vendor\n")
		return nil
	}
	tmp, err := os.MkdirTemp(m.Root, ".vendor-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	var lines []string
	for _, e := range entries {
		want := m.Sum[checker.SumKey(e.Prefix, e.Commit)]
		if want == "" {
			return fmt.Errorf("%s has no hash for %s at commit %s: run aljuna get", checker.SumName, e.Prefix, e.Commit)
		}
		cache := checker.CacheDir(e.Prefix, e.Commit)
		if st, err := os.Stat(cache); err != nil || !st.IsDir() {
			return fmt.Errorf("%s at commit %s is not in the module cache (%s): run aljuna mod download", e.Prefix, e.Commit[:12], cache)
		}
		if hash, err := checker.TreeHash(cache); err != nil {
			return err
		} else if hash != want {
			return fmt.Errorf("%s at commit %s: the cache hashes to %s, %s says %s; it is not vendored", e.Prefix, e.Commit[:12], hash, checker.SumName, want)
		}
		rel := filepath.FromSlash(e.Prefix) + "@" + e.Commit
		to := filepath.Join(tmp, rel)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := copyTree(cache, to); err != nil {
			return fmt.Errorf("vendoring %s: %w", e.Prefix, err)
		}
		if hash, err := checker.TreeHash(to); err != nil {
			return err
		} else if hash != want {
			return fmt.Errorf("%s at commit %s: the copy hashes to %s, %s says %s", e.Prefix, e.Commit[:12], hash, checker.SumName, want)
		}
		lines = append(lines, e.Prefix+" "+e.Commit)
		fmt.Fprintf(out, "vendored %s %s (%s)\n", e.Prefix, e.Version, e.Commit[:12])
	}
	header := "# written by aljuna mod vendor: the git dependencies of this module, each at the commit\n# aljuna.lock pins, in the directory PREFIX@COMMIT beside this file. Do not edit.\n"
	if err := os.WriteFile(filepath.Join(tmp, checker.VendorName), []byte(header+strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	// Put the new tree in place of the old one.
	if err := os.RemoveAll(vendor); err != nil {
		return err
	}
	if err := os.Rename(tmp, vendor); err != nil {
		return err
	}
	if err := os.Chmod(vendor, 0o755); err != nil {
		return err
	}
	fmt.Fprintf(out, "wrote %s with %d module(s); builds of this module now read it instead of the cache\n", checker.VendorDir, len(entries))
	return nil
}

// verifyVendor hashes each vendored tree against aljuna.sum.
func verifyVendor(m *checker.Module, out io.Writer) (bad int, err error) {
	if m.Vendor == nil {
		return 0, nil
	}
	var prefixes []string
	for p := range m.Vendor {
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)
	for _, prefix := range prefixes {
		commit := m.Vendor[prefix]
		d := checker.VendoredDir(m.Root, prefix, commit)
		hash, err := checker.TreeHash(d)
		if err != nil {
			return bad, err
		}
		short := commit
		if len(short) > 12 {
			short = short[:12]
		}
		if want := m.Sum[checker.SumKey(prefix, commit)]; want != hash {
			fmt.Fprintf(out, "%s at %s: %s hashes to %s, %s says %s\n", prefix, short, checker.VendorDir, hash, checker.SumName, want)
			bad++
			continue
		}
		fmt.Fprintf(out, "%s at %s: %s ok\n", prefix, short, checker.VendorDir)
	}
	return bad, nil
}
