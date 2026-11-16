package checker

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// Module is a directory tree with a manifest (SPEC §8.1). The manifest,
// aljuna.mod, is line based:
//
//	module example.com/app
//	require example.com/lib ../lib
//
// A require names a dependency's import prefix and the directory holding
// it, relative to the manifest (SPEC §8.3: local directories first).
type Module struct {
	Root   string
	Prefix string
	Deps   map[string]string // import prefix -> absolute directory
}

// ManifestName is the file that marks a module root.
const ManifestName = "aljuna.mod"

// FindModule walks up from dir looking for a manifest. It returns nil
// without error when there is none: a lone package outside any module.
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

// ParseManifest reads a manifest file.
func ParseManifest(path string) (*Module, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	m := &Module{Root: filepath.Dir(path), Deps: map[string]string{}}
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
			if len(fields) != 3 {
				return nil, fmt.Errorf("%s:%d: require takes an import prefix and a directory", path, line)
			}
			dir := fields[2]
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(m.Root, filepath.FromSlash(dir))
			}
			if _, ok := m.Deps[fields[1]]; ok {
				return nil, fmt.Errorf("%s:%d: %s is required twice", path, line, fields[1])
			}
			m.Deps[fields[1]] = filepath.Clean(dir)
		default:
			return nil, fmt.Errorf("%s:%d: unknown directive %q; the manifest knows module and require", path, line, fields[0])
		}
	}
	if m.Prefix == "" {
		return nil, fmt.Errorf("%s: no module line", path)
	}
	return m, nil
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
			return "", "no module manifest (aljuna.mod) is in scope to resolve it"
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
// directory may be imported from, or "" when the path has no internal
// element (SPEC §8.4).
func internalRoot(path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if p == "internal" {
			return strings.Join(parts[:i], "/")
		}
	}
	return ""
}

// allowedInternal reports whether importer may import an internal path.
func allowedInternal(path, importer string) bool {
	root := internalRoot(path)
	if root == "" {
		return true
	}
	return importer == root || strings.HasPrefix(importer, root+"/")
}

var knownOS = map[string]bool{"darwin": true, "linux": true, "openbsd": true, "freebsd": true, "netbsd": true}
var knownArch = map[string]bool{"amd64": true, "arm64": true}

// fileSelected applies the file-name suffix rules of SPEC §8.5: _test
// files belong to the test build; _<os>, _<arch>, and _<os>_<arch>
// suffixes select the platform.
func fileSelected(name string) bool {
	base := strings.TrimSuffix(name, ".aj")
	parts := strings.Split(base, "_")
	if len(parts) == 1 {
		return true
	}
	last := parts[len(parts)-1]
	if last == "test" {
		return false
	}
	if knownArch[last] {
		if last != runtime.GOARCH {
			return false
		}
		if len(parts) >= 3 && knownOS[parts[len(parts)-2]] {
			return parts[len(parts)-2] == runtime.GOOS
		}
		return true
	}
	if knownOS[last] {
		return last == runtime.GOOS
	}
	return true
}
