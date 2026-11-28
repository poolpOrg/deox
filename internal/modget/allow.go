package modget

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// Allow writes an allow line into the manifest of the module above dir
// for each dependency that no line covers, granting what its code uses
// today (docs/capabilities.md): every package of the module is checked,
// with its tests, for every hosted target, and a dependency's line is
// the union over its packages. A dependency that uses nothing is
// written `none`. std is the standard library's directory.
func Allow(dir, std string, out io.Writer) error {
	m, err := checker.LoadModule(dir)
	if err != nil {
		return err
	}
	if m == nil {
		return fmt.Errorf("no module manifest (%s) above %s", checker.ManifestName, dir)
	}
	var deps []string
	for p := range m.Deps {
		if a, _ := m.GrantOf(p); a == nil {
			deps = append(deps, p)
		}
	}
	sort.Strings(deps)
	if len(deps) == 0 {
		fmt.Fprintf(out, "every dependency has an allow line in %s\n", checker.ManifestName)
		return nil
	}
	uses, err := depUses(m, std)
	if err != nil {
		return err
	}
	var lines []string
	for _, p := range deps {
		lines = append(lines, fmt.Sprintf("allow %s %s", p, uses[p]))
	}
	manifest := filepath.Join(m.Root, checker.ManifestName)
	data, err := os.ReadFile(manifest)
	if err != nil {
		return err
	}
	text := strings.TrimRight(string(data), "\n") + "\n"
	if len(m.Allow) == 0 {
		text += "\n"
	}
	text += strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(manifest, []byte(text), 0o644); err != nil {
		return err
	}
	for _, l := range lines {
		fmt.Fprintln(out, l)
	}
	return nil
}

// depUses checks every package of the module m, with its tests, for
// every hosted target, and returns what the packages of each dependency
// use, by module. A package that does not check for the host is an
// error; for another target, it is not built there and needs nothing.
func depUses(m *checker.Module, std string) (map[string]checker.Cap, error) {
	pkgs, err := rootPackages(m)
	if err != nil {
		return nil, err
	}
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		first error
		uses  = map[string]checker.Cap{}
		slots = make(chan struct{}, runtime.GOMAXPROCS(0))
	)
	for _, tgt := range target.All() {
		if tgt.IsFreestanding() {
			continue
		}
		for _, p := range pkgs {
			wg.Add(1)
			slots <- struct{}{}
			go func(tgt target.Target, p pkgDir) {
				defer func() { <-slots; wg.Done() }()
				info, errs := checker.CheckDir(checker.Config{StdRoot: std, Target: tgt, Test: true, IgnoreGrants: true}, p.dir)
				mu.Lock()
				defer mu.Unlock()
				if len(errs) > 0 {
					if tgt == target.Host() && first == nil {
						first = fmt.Errorf("%s does not check, so what it uses is not known:\n%v", p.path, errs[0])
					}
					return
				}
				for pk, pc := range info.Caps.Packages {
					if mod := m.ModuleOf(pk.Path); mod != m.Prefix && mod != "" {
						uses[mod] |= pc.Set
					}
				}
			}(tgt, p)
		}
	}
	wg.Wait()
	return uses, first
}

// pkgDir is a package of the root module.
type pkgDir struct{ path, dir string }

// rootPackages lists the packages of the module m, by import path: the
// directories with a .dx file, but for testdata, vendor, those starting
// with a dot or an underscore, and nested modules.
func rootPackages(m *checker.Module) ([]pkgDir, error) {
	var out []pkgDir
	seen := map[string]bool{}
	err := filepath.WalkDir(m.Root, func(p string, d os.DirEntry, err error) error {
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
		if strings.HasSuffix(name, ".dx") {
			dir := filepath.Dir(p)
			rel, err := filepath.Rel(m.Root, dir)
			if err != nil {
				return err
			}
			path := m.Prefix
			if rel != "." {
				path += "/" + filepath.ToSlash(rel)
			}
			if !seen[path] {
				seen[path] = true
				out = append(out, pkgDir{path, dir})
			}
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out, err
}
