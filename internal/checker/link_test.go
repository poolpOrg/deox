package checker

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// fakePkgConfig puts a pkg-config on $PKG_CONFIG that knows one
// package, fake, whose --cflags are cflags.
func fakePkgConfig(t *testing.T, cflags string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake pkg-config is a shell script")
	}
	script := "#!/bin/sh\nif [ \"$2\" != fake ]; then echo \"Package $2 was not found in the pkg-config search path.\" >&2; exit 1; fi\ncase \"$1\" in --cflags) echo '" + cflags + "';; --libs) echo '-lfake';; esac\n"
	path := filepath.Join(t.TempDir(), "pkg-config")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PKG_CONFIG", path)
}

// TestLinkErrors: each link line the driver could not follow is one
// error at the line that says what to write instead.
func TestLinkErrors(t *testing.T) {
	fakePkgConfig(t, "")
	linux := target.Target{OS: "linux", Arch: "amd64"}
	for _, tc := range []struct {
		line string
		tg   target.Target
		want string // "" for no error
	}{
		{`link "z"`, linux, ""},
		{`link ":libz.a"`, linux, ""},
		{`link "pkg-config:fake"`, linux, ""},
		{`link "framework:Cocoa"`, target.Target{OS: "darwin", Arch: "arm64"}, ""},
		{`link "pkgconfig:gtk4"`, linux, `no prefix pkgconfig: is known; a link line names a library (link "z"), a package of pkg-config (link "pkg-config:gtk4")`},
		{`link "pkg-config:"`, linux, `names nothing after pkg-config:; write the name, as in link "pkg-config:gtk4"`},
		{`link "framework: "`, target.Target{OS: "darwin", Arch: "arm64"}, `names nothing after framework:`},
		{`link "framework:Cocoa"`, linux, "frameworks are macOS's, and this build is for linux; move the line into a file of the package named with _darwin.dx"},
		{`link "pkg-config:nope"`, linux, "pkg-config does not find nope: Package nope was not found in the pkg-config search path.; install it (apt install libnope-dev"},
		// The driver refuses links there itself.
		{`link "framework:Cocoa"`, target.Target{OS: "wasi", Arch: "wasm32"}, ""},
	} {
		src := []byte(tc.line + "\n\nfn main() {}\n")
		_, errs := Check(Config{StdRoot: stdRoot, Target: tc.tg}, "main.dx", src)
		if tc.want == "" {
			if len(errs) != 0 {
				t.Errorf("%s for %s: %v", tc.line, tc.tg, errs)
			}
			continue
		}
		if target.Host().OS == "darwin" {
			tc.want = strings.Replace(tc.want, "apt install libnope-dev", "brew install nope", 1)
		}
		if len(errs) != 1 || errs[0].Pos.Line != 1 || !strings.Contains(errs[0].Msg, tc.want) {
			t.Errorf("%s for %s: got %v, want one error at line 1 holding %q", tc.line, tc.tg, errs, tc.want)
		}
	}
}

// TestHeaderPkgConfig: a header that only pkg-config's --cflags find
// is imported, and declares what it holds.
func TestHeaderPkgConfig(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang, which reads C headers")
	}
	inc := t.TempDir()
	if err := os.MkdirAll(filepath.Join(inc, "fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inc, "fake", "fake.h"), []byte("#define FAKE_ANSWER 42\nint fake_answer(void);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakePkgConfig(t, "-I"+inc)
	check := func(src string) []*Error {
		path := filepath.Join(t.TempDir(), "main.dx")
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		_, errs := Check(Config{StdRoot: stdRoot}, path, []byte(src))
		return errs
	}
	if errs := check("import \"fake/fake.h\"\n\nlink \"pkg-config:fake\"\n\nfn main() {\n\tprintln(f\"{fake.FAKE_ANSWER}\")\n\tunsafe { discard fake.fake_answer() }\n}\n"); len(errs) != 0 {
		t.Errorf("%v", errs)
	}
	if errs := check("import \"fake/fake.h\"\n\nfn main() {}\n"); len(errs) == 0 {
		t.Errorf("fake/fake.h was found without pkg-config's flags")
	}
}
