package target

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestSplitLink(t *testing.T) {
	for _, tc := range []struct{ in, prefix, name string }{
		{"z", "", "z"},
		{":libz.a", "", ":libz.a"},
		{"pkg-config:gtk4", "pkg-config", "gtk4"},
		{"framework:Cocoa", "framework", "Cocoa"},
		{"Foo:bar", "", "Foo:bar"},
		{"pkg-config:", "pkg-config", ""},
	} {
		if p, n := SplitLink(tc.in); p != tc.prefix || n != tc.name {
			t.Errorf("SplitLink(%q) = %q, %q; want %q, %q", tc.in, p, n, tc.prefix, tc.name)
		}
	}
}

// TestLinkFlags: libraries, a framework and two pkg-config packages
// that share an include directory, which is given once.
func TestLinkFlags(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake pkg-config is a shell script")
	}
	script := "#!/bin/sh\ncase \"$1\" in --cflags) echo \"-I/inc -I/inc/$2\";; --libs) echo \"-L/lib -l$2\";; esac\n"
	path := filepath.Join(t.TempDir(), "pkg-config")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PKG_CONFIG", path)
	cflags, ldflags, err := LinkFlags([]string{"z", "pkg-config:a", "framework:Cocoa", "pkg-config:b"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"-I/inc", "-I/inc/a", "-I/inc/b"}; !slices.Equal(cflags, want) {
		t.Errorf("cflags %q, want %q", cflags, want)
	}
	if want := []string{"-lz", "-L/lib", "-la", "-framework", "Cocoa", "-L/lib", "-lb"}; !slices.Equal(ldflags, want) {
		t.Errorf("ldflags %q, want %q", ldflags, want)
	}
}
