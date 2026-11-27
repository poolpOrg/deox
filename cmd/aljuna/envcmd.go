package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/checker"
	"github.com/poolpOrg/aljunalang/internal/target"
)

// envSetting is one line of `aljuna env`.
type envSetting struct{ name, value string }

// envSettings resolves what a build would use, from the environment as
// it is: the names are the environment variables that set each where
// there is one.
func envSettings() ([]envSetting, error) {
	t, err := targetFromEnv(os.Getenv)
	if err != nil {
		return nil, err
	}
	sysroot := os.Getenv("ALJUNA_SYSROOT")
	tc := selectToolchain(t, sysroot, hostEnv())
	std := os.Getenv("ALJUNA_STD")
	if std == "" {
		// Where the embedded copy is unpacked on first use; asking must
		// not unpack it.
		std = filepath.Join(cacheDir(), "std")
	}
	clang := os.Getenv("ALJUNA_CLANG")
	if clang == "" {
		clang = "clang"
	}
	return []envSetting{
		{"ALJUNA_CACHE", cacheDir()},
		{"ALJUNA_MODCACHE", filepath.Join(checker.CacheRoot(), "mod")},
		{"ALJUNA_STD", std},
		{"ALJUNA_OS", t.OS},
		{"ALJUNA_ARCH", t.Arch},
		{"ALJUNA_SYSROOT", sysroot},
		{"ALJUNA_CFLAGS", os.Getenv("ALJUNA_CFLAGS")},
		{"ALJUNA_CLANG", clang},
		{"TARGET", t.String()},
		{"TRIPLE", t.Resolve().Triple()},
		{"CC", strings.Join(tc.cc, " ")},
		{"ALJUNA_MODE", os.Getenv("ALJUNA_MODE")},
		{"ALJUNA_TCC", target.TCC(os.Getenv, target.OnPath)},
		{"CFLAGS", "-std=gnu11 -O2 -pthread"},
		{"FASTFLAGS", "-std=gnu11 " + target.FastLevel + " -pthread"},
		{"DEBUGFLAGS", strings.Join(debugFlags, " ")},
		{"BACKEND", backend},
	}, nil
}

// envCommand is `aljuna env [NAME...]`.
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
			fmt.Fprintf(stderr, "aljuna env: there is no setting %s; `aljuna env` lists them\n", a)
			return 2
		}
	}
	return 0
}

// shellQuote quotes a value so that the output of `aljuna env` can be
// read back by a shell.
func shellQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`&|;<>()*?[]#~!{}") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// cleanCommand is `aljuna clean [-n] [-modcache]`. It removes only the
// directories the driver itself makes in the cache, by name: the cache
// directory is the user's to point anywhere.
func cleanCommand(args []string, stdout, stderr io.Writer) int {
	dry, mods := false, false
	for _, a := range args {
		switch a {
		case "-n":
			dry = true
		case "-modcache":
			mods = true
		default:
			fmt.Fprintln(stderr, "usage: aljuna clean [-n] [-modcache]")
			return 2
		}
	}
	cache := cacheDir()
	var dirs []string
	for _, d := range []string{"obj", "bin", "rt", "debug", "run", "std"} {
		dirs = append(dirs, filepath.Join(cache, d))
	}
	if mods {
		dirs = append(dirs, filepath.Join(checker.CacheRoot(), "mod"))
	}
	status := 0
	for _, d := range dirs {
		if _, err := os.Lstat(d); err != nil {
			continue
		}
		if dry {
			fmt.Fprintln(stdout, d)
			continue
		}
		if err := removeTree(d); err != nil {
			fmt.Fprintf(stderr, "aljuna clean: %v\n", err)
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
