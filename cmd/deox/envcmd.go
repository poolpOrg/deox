package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/poolpOrg/deox/internal/target"
)

// envSetting is one line of `deox env`.
type envSetting struct{ name, value string }

// envSettings resolves what a build would use, from the environment as
// it is: the names are the environment variables that set each where
// there is one.
func envSettings() ([]envSetting, error) {
	t, err := targetFromEnv(os.Getenv)
	if err != nil {
		return nil, err
	}
	sysroot := os.Getenv("DEOX_SYSROOT")
	tc := selectToolchain(t, sysroot, hostEnv())
	std := os.Getenv("DEOX_STD")
	if std == "" {
		// Where the embedded copy is unpacked on first use; asking must
		// not unpack it.
		std = filepath.Join(cacheDir(), "std")
	}
	clang := os.Getenv("DEOX_CLANG")
	if clang == "" {
		clang = "clang"
	}
	return []envSetting{
		// Where the cache is, refused or not (target.CachePlace, #2215).
		{"DEOX_CACHE", target.CachePlace()},
		// The module cache's place too, refused or not, as deox clean
		// -modcache checks it (#2221).
		{"DEOX_MODCACHE", filepath.Join(target.ModuleCachePlace(), "mod")},
		{"DEOX_STD", std},
		{"DEOX_OS", t.OS},
		{"DEOX_ARCH", t.Arch},
		{"DEOX_SYSROOT", sysroot},
		{"DEOX_CFLAGS", os.Getenv("DEOX_CFLAGS")},
		{"DEOX_CLANG", clang},
		{"DEOX_WASM_CLANG", os.Getenv("DEOX_WASM_CLANG")},
		{"TARGET", t.String()},
		{"TRIPLE", t.Resolve().Triple()},
		{"CC", strings.Join(tc.cc, " ")},
		{"DEOX_MODE", os.Getenv("DEOX_MODE")},
		{"DEOX_TCC", target.TCC(os.Getenv, target.OnPath)},
		{"CFLAGS", "-std=gnu11 -O2 -pthread"},
		{"FASTFLAGS", "-std=gnu11 " + target.FastLevel + " -pthread"},
		{"DEBUGFLAGS", strings.Join(debugFlags, " ")},
		{"BACKEND", backend},
	}, nil
}

// envCommand is `deox env [NAME...]`.
func envCommand(args []string, stdout, stderr io.Writer) int {
	settings, err := envSettings()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if len(args) == 0 {
		for _, s := range settings {
			fmt.Fprintf(stdout, "%s=%s\n", s.name, shellQuote(s.value))
		}
		return 0
	}
	for _, a := range args {
		found := false
		for _, s := range settings {
			if s.name == a {
				fmt.Fprintln(stdout, s.value)
				found = true
			}
		}
		if !found {
			fmt.Fprintf(stderr, "deox env: there is no setting %s; `deox env` lists them\n", a)
			return 2
		}
	}
	return 0
}

// shellQuote quotes a value so that the output of `deox env` can be
// read back by a shell.
func shellQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`&|;<>()*?[]#~!{}") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// cleanCommand is `deox clean [-n] [-modcache]`. It removes only the
// directories the driver itself makes in the cache, by name, and only
// from a root deox tagged (target.CacheTag), or one holding nothing but
// those names, which it tags: the cache directory is the user's to
// point anywhere, a project or a home included, and their own bin or
// run is not deox's to remove (#2221).
func cleanCommand(args []string, stdout, stderr io.Writer) int {
	dry, mods := false, false
	for _, a := range args {
		switch a {
		case "-n":
			dry = true
		case "-modcache":
			mods = true
		default:
			fmt.Fprintln(stderr, "usage: deox clean [-n] [-modcache]")
			return 2
		}
	}
	// The cache deox env names, when it is a real directory this user
	// owns: one refused for its mode alone (made 0775 under a umask of
	// 002) is emptied as any; a link, even the user's own, a file or
	// another user's directory is named and left (#2215): emptying
	// through a link would remove what it leads to. One holding anything
	// deox does not make, untagged, is named and left too (#2221).
	status := 0
	cache := target.CachePlace()
	var dirs []string
	if why := target.CleanRefusal(cache); why != "" {
		fmt.Fprintf(stderr, "deox clean: not emptying %s: %s\n", cache, why)
		status = 1
	} else {
		if !dry {
			target.AdoptCache(cache)
		}
		for _, d := range []string{"obj", "bin", "rt", "rt-test", "debug", "deps", "run", "script", "std", "cc", "shim"} {
			dirs = append(dirs, filepath.Join(cache, d))
		}
	}
	if mods {
		// The module cache's root by the same rule, unchecked as it is
		// named: checker.CacheRoot follows a link of the user's own, and
		// would empty what it leads to (#2221). Where it is the build
		// cache's root, a refusal has been said once already.
		root := target.ModuleCachePlace()
		if why := target.CleanRefusal(root); why != "" {
			if root != cache {
				fmt.Fprintf(stderr, "deox clean: not emptying %s: %s\n", root, why)
			}
			status = 1
		} else {
			if !dry && root != cache {
				target.AdoptCache(root)
			}
			dirs = append(dirs, filepath.Join(root, "mod"))
		}
	}
	for _, d := range dirs {
		if _, err := os.Lstat(d); err != nil {
			continue
		}
		if dry {
			fmt.Fprintln(stdout, d)
			continue
		}
		if err := removeTree(d); err != nil {
			fmt.Fprintf(stderr, "deox clean: %v\n", err)
			status = 1
		}
	}
	return status
}

// removeTree removes a directory of the cache. Git checks its objects
// out read-only, so what cannot be removed is made writable and tried
// again.
func removeTree(dir string) error {
	if err := os.RemoveAll(dir); err == nil {
		return nil
	}
	filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err == nil && info.IsDir() {
			os.Chmod(path, 0o755)
		}
		return nil
	})
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("removing %s: %w", dir, err)
	}
	return nil
}
