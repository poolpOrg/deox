package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestLinkSearchDirsUnsaidNotKept: a darwin probe whose linker listed no
// directories of its own is not kept in cache/cc, so the next build asks
// again and reports it again, rather than once and then never; one that
// listed them is kept (the leader's review of #2480). The compiler is a
// stand-in script.
func TestLinkSearchDirsUnsaidNotKept(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the compiler stand-in is a shell script")
	}
	dir := t.TempDir()
	cc := filepath.Join(dir, "cc")
	script := "#!/bin/sh\ncase \" $* \" in\n*\" -print-search-dirs \"*) printf 'libraries: =/cc/lib\\n' ;;\n*\" -Wl,-v \"*) [ -n \"$SAY\" ] && printf 'Library search paths:\\n\\t/sdk/usr/lib\\n' >&2 ;;\nesac\nexit 0\n"
	if err := os.WriteFile(cc, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	kept := func(cache string) int {
		files, _ := filepath.Glob(filepath.Join(cache, "cc", "*.linkdirs"))
		return len(files)
	}
	t.Setenv("SAY", "")
	cache := t.TempDir()
	if _, said := linkSearchDirs([]string{cc}, nil, "darwin", cache); said {
		t.Fatalf("linkerSaid true for a linker that listed nothing")
	}
	if n := kept(cache); n != 0 {
		t.Errorf("an unsaid probe kept %d .linkdirs, want 0: the next build would not report it", n)
	}
	if _, said := linkSearchDirs([]string{cc}, nil, "darwin", cache); said {
		t.Errorf("the second build's linkerSaid is true: the first build's answer was kept")
	}
	t.Setenv("SAY", "1")
	if _, said := linkSearchDirs([]string{cc}, nil, "darwin", cache); !said {
		t.Fatalf("linkerSaid false for a linker that listed its directories")
	}
	if n := kept(cache); n != 1 {
		t.Errorf("a said probe kept %d .linkdirs, want 1", n)
	}
}
