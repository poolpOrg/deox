package target

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
)

// What a link line names (SPEC §8.6): a library, `link "z"`, or with a
// prefix where the flags come from, `link "pkg-config:gtk4"` and
// `link "framework:Cocoa"`.

// The prefixes a link line may start with.
const (
	PkgConfigPrefix = "pkg-config:"
	FrameworkPrefix = "framework:"
)

// SplitLink returns the prefix of a link line, without its colon, and
// the name after it. A line without one, or whose colon starts it, as
// ld's `-l:libz.a` does, has no prefix.
func SplitLink(lib string) (prefix, name string) {
	i := strings.IndexByte(lib, ':')
	if i <= 0 {
		return "", lib
	}
	for _, r := range lib[:i] {
		if !(r >= 'a' && r <= 'z' || r == '-') {
			return "", lib
		}
	}
	return lib[:i], lib[i+1:]
}

// pkgConfigOut is what pkg-config said of a package, kept for as long
// as the process runs: a language server checks on every edit.
type pkgConfigOut struct {
	cflags, libs []string
	err          error
}

var pkgConfigSeen sync.Map

// PkgConfig asks pkg-config ($PKG_CONFIG, else pkg-config on PATH) for
// a package's compiler and linker flags. A package it does not know is
// an error that holds pkg-config's own message and how to install it.
func PkgConfig(name string) (cflags, libs []string, err error) {
	tool := os.Getenv("PKG_CONFIG")
	if tool == "" {
		tool = "pkg-config"
	}
	key := tool + "\x00" + os.Getenv("PKG_CONFIG_PATH") + "\x00" + os.Getenv("PATH") + "\x00" + name
	if out, ok := pkgConfigSeen.Load(key); ok {
		o := out.(pkgConfigOut)
		return o.cflags, o.libs, o.err
	}
	var o pkgConfigOut
	o.cflags, o.err = runPkgConfig(tool, "--cflags", name)
	if o.err == nil {
		o.libs, o.err = runPkgConfig(tool, "--libs", name)
	}
	pkgConfigSeen.Store(key, o)
	return o.cflags, o.libs, o.err
}

func runPkgConfig(tool, what, name string) ([]string, error) {
	if _, err := exec.LookPath(tool); err != nil {
		return nil, fmt.Errorf("%s is not installed; install it (%s) or set $PKG_CONFIG to another", tool, installHint("pkg-config"))
	}
	cmd := exec.Command(tool, what, name)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("pkg-config does not find %s: %s; install it (%s), or add the directory of its %s.pc to $PKG_CONFIG_PATH", name, msg, installHint(name), name)
	}
	return strings.Fields(stdout.String()), nil
}

// installHint is the command that installs a package on this system,
// for the packages whose name there is not pkg-config's.
func installHint(name string) string {
	type names struct{ apt, brew string }
	known := map[string]names{
		"pkg-config": {"pkg-config", "pkgconf"},
		"gtk4":       {"libgtk-4-dev", "gtk4"},
		"gtk+-3.0":   {"libgtk-3-dev", "gtk+3"},
		"sdl3":       {"libsdl3-dev", "sdl3"},
		"sdl2":       {"libsdl2-dev", "sdl2"},
		"glfw3":      {"libglfw3-dev", "glfw"},
		"libcurl":    {"libcurl4-openssl-dev", "curl"},
		"openssl":    {"libssl-dev", "openssl@3"},
		"zlib":       {"zlib1g-dev", "zlib"},
		"sqlite3":    {"libsqlite3-dev", "sqlite"},
	}
	n, ok := known[name]
	if !ok {
		n = names{"lib" + name + "-dev", name}
	}
	if Host().OS == "darwin" {
		return "brew install " + n.brew
	}
	return "apt install " + n.apt
}

// LinkFlags are the compiler and the linker flags of a program's link
// lines: -l for a library, what pkg-config says for pkg-config:, and
// -framework for framework:. The checker has refused what is wrong in
// them, so an error here is pkg-config's having changed its mind.
func LinkFlags(libs []string) (cflags, ldflags []string, err error) {
	seen := map[string]bool{}
	for _, l := range libs {
		switch prefix, name := SplitLink(l); prefix {
		case "pkg-config":
			c, ls, err := PkgConfig(name)
			if err != nil {
				return nil, nil, err
			}
			// Two packages often share an include directory.
			for _, f := range c {
				if !seen[f] {
					seen[f] = true
					cflags = append(cflags, f)
				}
			}
			ldflags = append(ldflags, ls...)
		case "framework":
			ldflags = append(ldflags, "-framework", name)
		default:
			ldflags = append(ldflags, "-l"+l)
		}
	}
	return cflags, ldflags, nil
}
