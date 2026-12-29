package checker

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestModuleResolution checks a two-module layout: an app importing its
// own packages, an internal package, and a dependency's package, with
// platform and test file suffixes selecting files.
func TestModuleResolution(t *testing.T) {
	info, errs := CheckDir(Config{StdRoot: stdRoot}, "testdata/modules/app/cmd/app")
	for _, e := range errs {
		t.Errorf("%v", e)
	}
	if len(errs) > 0 {
		return
	}
	var paths []string
	for _, p := range info.Packages {
		paths = append(paths, p.Path)
	}
	joined := strings.Join(paths, " ")
	for _, want := range []string{"example.com/lib/util", "example.com/app/greet", "example.com/app/internal/secret", "example.com/app/cmd/app"} {
		if !strings.Contains(joined, want) {
			t.Errorf("package %s not loaded; got %s", want, joined)
		}
	}
	// Exactly one platform file and no test file were selected.
	var mainPkg string
	for _, p := range info.Packages {
		if p.IsMain {
			mainPkg = p.Path
			decls := info.Decls[p]
			names := map[string]int{}
			for _, d := range decls {
				if d.Func != nil {
					names[d.Func.Name()]++
				}
			}
			if names["platform"] != 1 || names["helper"] != 1 {
				t.Errorf("file selection wrong: %v", names)
			}
		}
	}
	if mainPkg != "example.com/app/cmd/app" {
		t.Errorf("entry package path %q", mainPkg)
	}
}

// TestModuleErrors checks the internal rule and an unresolvable import.
func TestModuleErrors(t *testing.T) {
	_, errs := CheckDir(Config{StdRoot: stdRoot}, "testdata/modules/intruder")
	var msgs []string
	for _, e := range errs {
		msgs = append(msgs, e.Msg)
	}
	all := strings.Join(msgs, "\n")
	if !strings.Contains(all, "importable only from \"example.com/app\"") {
		t.Errorf("expected the internal rule to fire:\n%s", all)
	}
	if !strings.Contains(all, "no module prefix matches; the manifest knows example.com/app, example.com/intruder") {
		t.Errorf("expected an unresolved import error:\n%s", all)
	}
}

// TestKeptAcrossPackages checks that a mode read from a body reaches
// the packages that import it, with no export data but the checked
// package itself (SPEC §8.7), and that a use after the move names the
// call the value moved into and the line of the callee that keeps it:
// in another package's file, in this one, and for a receiver.
func TestKeptAcrossPackages(t *testing.T) {
	info, errs := CheckDir(Config{StdRoot: stdRoot}, "testdata/modules/keeps")
	var msgs []string
	for _, e := range errs {
		msgs = append(msgs, fmt.Sprintf("%d: %s", e.Pos.Line, e.Msg))
	}
	all := strings.Join(msgs, "\n")
	for _, want := range []string{
		"12: a was moved into serve at line 10 (store.dx:20 keeps it) and cannot be used again; serve keeps what it is given and store.Conn cannot be copied, so a can be used once: use it before the call, or make the call its last use",
		"13: b was moved into keep at line 11 (line 3 keeps it) and cannot be used again",
		"15: s was moved into stop at line 14 (store.dx:30 keeps it) and cannot be used again",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("no error %q in:\n%s", want, all)
		}
	}
	if len(errs) != 3 {
		t.Errorf("%d errors, want 3:\n%s", len(errs), all)
	}
	// What each function of the module keeps, as deox doc and a hover
	// say it; std's own are std's tests'.
	kept := map[string]string{}
	for fn := range info.Caps.Funcs {
		if fn.Pkg == nil || !(fn.Pkg.Path == "main" || strings.HasPrefix(fn.Pkg.Path, "example.com/keeps")) {
			continue
		}
		for _, k := range info.Keeps(fn) {
			kept[fn.Name()] += fmt.Sprintf("%s:%d:%v ", k.Name, k.Line, k.Recv)
		}
	}
	want := map[string]string{"serve": "c:20:false ", "keep": "c:3:false ", "stop": "s:30:true "}
	if !reflect.DeepEqual(kept, want) {
		t.Errorf("kept: %v, want %v", kept, want)
	}
}

// TestEarlyProbe checks a package whose test file holds a claimed
// method that calls a function that hands its parameter to a pub
// method keeping its receiver (#608 step 10): the claim has the
// method's body checked while the package's declarations are being
// resolved, when the pub method's body cannot be read. That check is a
// probe and is undone (probe.go), and the function is checked again
// with every mode known: it keeps conn, at the line of close's call.
func TestEarlyProbe(t *testing.T) {
	info, errs := CheckDir(Config{StdRoot: stdRoot, Test: true}, "testdata/modules/earlyprobe")
	for _, e := range errs {
		t.Errorf("%s:%d: %s", filepath.Base(e.File), e.Pos.Line, e.Msg)
	}
	found := false
	for fn := range info.Caps.Funcs {
		if fn.Name() != "name" || fn.Recv != nil {
			continue
		}
		found = true
		keeps := info.Keeps(fn)
		if len(keeps) != 1 || keeps[0].Name != "conn" || keeps[0].Line != 15 {
			t.Errorf("name keeps %v, want conn at line 15", keeps)
		}
	}
	if !found {
		t.Errorf("no function name")
	}
}

// TestNonexhaustive checks that another package's @nonexhaustive enum
// needs a wildcard arm wherever it is matched, also inside a payload,
// and that the declaring package does not; and that only the declaring
// package uses its ordinals.
func TestNonexhaustive(t *testing.T) {
	_, errs := CheckDir(Config{StdRoot: stdRoot}, "testdata/modules/app/cmd/levels")
	want := map[int]string{
		11: "util.Level is @nonexhaustive; add a wildcard arm",
		18: "Some(_) not covered; util.Level is @nonexhaustive",
		38: "util.Level is @nonexhaustive and its ordinals belong to its package",
		39: "util.Level is @nonexhaustive and its ordinals belong to its package",
		40: "util.Level is @nonexhaustive and its ordinals belong to its package",
	}
	for _, e := range errs {
		sub, ok := want[e.Pos.Line]
		if !ok || filepath.Base(e.File) != "main.dx" || !strings.Contains(e.Msg, sub) {
			t.Errorf("unexpected error: %v", e)
			continue
		}
		delete(want, e.Pos.Line)
	}
	for line, sub := range want {
		t.Errorf("line %d: expected an error containing %q", line, sub)
	}
}

func TestFileSelection(t *testing.T) {
	cases := map[string]bool{
		"a.dx": true, "a_test.dx": false, "a_" + runtime.GOOS + ".dx": true,
		"a_" + runtime.GOARCH + ".dx": true, "a_" + runtime.GOOS + "_" + runtime.GOARCH + ".dx": true,
		"snake_case.dx": true,
	}
	// Not an OS deox builds for, so a plain name; set apart from the
	// literal, where on a plan9 host it is a_GOOS's key twice.
	cases["a_plan9.dx"] = true
	for _, os_ := range target.OSNames() {
		if os_ != runtime.GOOS {
			cases["a_"+os_+".dx"] = false
			cases["a_"+os_+"_"+runtime.GOARCH+".dx"] = false
		}
	}
	for name, want := range cases {
		if got := FileSelected(name); got != want {
			t.Errorf("%s: selected=%v want %v", name, got, want)
		}
	}
	_ = os.PathSeparator
	_ = filepath.Base
}

// TestStdInternal checks that a package under the standard library's
// internal directory is imported by the library's own packages and by
// nothing else: a program, or a module's package, is refused.
func TestStdInternal(t *testing.T) {
	std, err := filepath.Abs(stdRoot)
	if err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(std, "internal", "probe", "probe.dx")
	user := filepath.Join(std, "encoding", "hex", "zz_uses_internal.dx")
	overlay := map[string][]byte{
		probe: []byte("pub fn one() -> int {\n    return 1\n}\n"),
		user:  []byte("import \"internal/probe\"\n\npub fn probed() -> int {\n    return probe.one()\n}\n"),
	}
	root := t.TempDir()
	main := filepath.Join(root, "main.dx")
	overlay[main] = []byte("import \"encoding/hex\"\n\nfn main() {\n    println(f\"{hex.probed()}\")\n}\n")
	if _, errs := CheckDir(Config{StdRoot: std, Overlay: overlay}, root); len(errs) != 0 {
		t.Fatalf("a std package importing internal/probe: %v, want no errors", errs)
	}
	overlay[main] = []byte("import \"internal/probe\"\n\nfn main() {\n    println(f\"{probe.one()}\")\n}\n")
	_, errs := CheckDir(Config{StdRoot: std, Overlay: overlay}, root)
	if len(errs) == 0 || !strings.Contains(errs[0].Msg, "packages under internal are importable only from the standard library's own packages") {
		t.Fatalf("a program importing internal/probe: %v, want the internal rule", errs)
	}
	// std/internal/strbuf writes past a string's length (#1459): a
	// program may not import it, or call room and commit itself.
	overlay[main] = []byte("import \"internal/strbuf\"\n\nfn main() {\n    let mut s = \"\"\n    s.reserve(8)\n    let r = strbuf.room(&s, 8)\n    strbuf.commit(&s, r, 8)\n}\n")
	_, errs = CheckDir(Config{StdRoot: std, Overlay: overlay}, root)
	if len(errs) == 0 || !strings.Contains(errs[0].Msg, "packages under internal are importable only from the standard library's own packages") {
		t.Fatalf("a program importing internal/strbuf: %v, want the internal rule", errs)
	}
	// The library named by a relative root, as testrun's tests name it,
	// against its packages' absolute directories: a test file of
	// chacha20poly1305 imports internal/ct.
	if _, errs := CheckDir(Config{StdRoot: stdRoot, Test: true}, filepath.Join(stdRoot, "crypto", "chacha20poly1305")); len(errs) != 0 {
		t.Fatalf("a std test importing internal/ct under a relative root: %v, want no errors", errs)
	}
}

// TestPrivateMethods checks that a method without pub is called only in
// the package that declares it, like a function and a field: on a
// struct, through &, and on an enum; and that a type with a destructor
// is taken apart by a pattern in its own package alone.
func TestPrivateMethods(t *testing.T) {
	_, errs := CheckDir(Config{StdRoot: stdRoot}, "testdata/modules/private")
	want := []string{
		"6:17: method hidden of box.Box is not exported by package box",
		"7:6: method bump of box.Box is not exported by package box",
		"8:26: method code of box.Kind is not exported by package box",
		"9:20: Box.inner is not exported by package box",
		"10:9: box.Guard has a destructor and is taken apart only in package box, which declares it",
	}
	if len(errs) != len(want) {
		t.Errorf("got %d errors, want %d", len(errs), len(want))
	}
	for i, e := range errs {
		got := e.Error()
		if i >= len(want) || !strings.Contains(got, want[i]) {
			t.Errorf("unexpected error: %s", got)
		}
	}
}

// grantTree writes a module app that imports two packages of a
// dependency lib, one of which calls a package of util that dials, and
// a package of its own that reads a file; app's manifest ends with
// allow.
func grantTree(t *testing.T, allow string) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"util/deox.mod":        "module example.com/util\n",
		"util/http/http.dx":    "import \"net\"\n\npub fn get(addr: string) -> bool {\n    return match net.dial(addr) {\n        Ok(_) => true\n        Err(_) => false\n    }\n}\n",
		"lib/deox.mod":         "module example.com/lib\nrequire example.com/util ../util\n",
		"lib/remote/remote.dx": "import \"example.com/util/http\"\n\npub fn fetch(addr: string) -> bool {\n    return http.get(addr)\n}\n",
		"lib/store/store.dx":   "import \"os\"\n\npub fn save(path: string) -> bool {\n    return match os.write_file(path, \"x\") {\n        Ok(_) => true\n        Err(_) => false\n    }\n}\n",
		"app/deox.mod":         "module example.com/app\nrequire example.com/lib ../lib\n" + allow,
		"app/tools/tools.dx":   "import \"os\"\n\npub fn read(path: string) -> string {\n    return match os.read_file(path) {\n        Ok(s) => s\n        Err(_) => \"\"\n    }\n}\n",
		"app/main.dx":          "import \"example.com/lib/remote\"\nimport \"example.com/lib/store\"\nimport \"example.com/app/tools\"\n\nfn main() {\n    println(f\"{remote.fetch(\"localhost:80\")} {store.save(\"out\")} {tools.read(\"in\")}\")\n}\n",
	}
	for name, src := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(root, "app")
}

// TestGrants checks the allow lines of deox.mod (docs/capabilities.md):
// a dependency over its grant is refused with the chain to the root and
// the line to write, one that no line names is granted nothing, a
// longer prefix narrows a line for one package, a line confines a
// package of the root module, and a manifest with no line checks
// nothing.
func TestGrants(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		allow string
		want  [][]string // the lines of each error, in order
	}{
		{name: "no line"},
		{name: "over the grant", allow: "allow example.com/lib fs\n", want: [][]string{
			{
				"lib/remote/remote.dx:4:20: example.com/lib/remote reaches the network, and deox.mod allows it fs only (line 3)",
				"    remote.fetch calls http.get (../lib/remote/remote.dx:4:20)",
				"    http.get calls net.dial (../util/http/http.dx:4:26)",
				"  if example.com/lib may use the network, change line 3 of deox.mod to",
				"    allow example.com/lib fs net",
				"  else use a version of example.com/lib that does not, or remove the import",
			},
			{
				"util/http/http.dx:4:26: example.com/util/http reaches the network, and deox.mod allows it nothing: no allow line names it",
				"    http.get calls net.dial (../util/http/http.dx:4:26)",
				"  if example.com/util may use the network, add to deox.mod",
				"    allow example.com/util net",
			},
		}},
		{name: "a narrower line", allow: "allow example.com/lib net\nallow example.com/lib/store none\nallow example.com/util net\n", want: [][]string{
			{
				"lib/store/store.dx:4:31: example.com/lib/store reaches the file system, and deox.mod allows it nothing (line 4)",
				"    store.save calls os.write_file (../lib/store/store.dx:4:31)",
				"  if example.com/lib/store may use the file system, change line 4 of deox.mod to",
				"    allow example.com/lib/store fs",
			},
		}},
		{name: "every grant", allow: "allow example.com/lib fs net\nallow example.com/util net\n"},
		{name: "a root package", allow: "allow example.com/lib fs net\nallow example.com/util net\nallow example.com/app/tools none\n", want: [][]string{
			{
				"app/tools/tools.dx:4:30: example.com/app/tools reaches the file system, and deox.mod allows it nothing (line 5)",
				"    tools.read calls os.read_file (tools/tools.dx:4:30)",
				"  if example.com/app/tools may use the file system, change line 5 of deox.mod to",
				"    allow example.com/app/tools fs",
				"  else remove the use",
			},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := grantTree(t, c.allow)
			root := filepath.Dir(dir)
			_, errs := CheckDir(Config{StdRoot: stdRoot}, dir)
			if len(errs) != len(c.want) {
				t.Fatalf("%d errors, want %d: %v", len(errs), len(c.want), errs)
			}
			for i, e := range errs {
				got := e.Error()
				if rel, err := filepath.Rel(root, e.File); err == nil {
					got = filepath.ToSlash(rel) + got[len(e.File):]
				}
				for _, line := range c.want[i] {
					if !strings.Contains(got, line) {
						t.Errorf("error %d has no %q:\n%s", i, line, got)
					}
				}
			}
			if _, errs := CheckDir(Config{StdRoot: stdRoot, IgnoreGrants: true}, dir); len(errs) != 0 {
				t.Errorf("IgnoreGrants: %v", errs)
			}
		})
	}
}

// TestAllowLines checks how the manifest's allow lines are read, and
// refused when malformed.
func TestAllowLines(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		lines string
		want  string
	}{
		{"allow example.com/lib fs net\nallow example.com/x/ none\n", ""},
		{"allow example.com/lib\n", "allow takes an import prefix and the capabilities it grants: fs, net, env, process, clock, random, ffi, unsafe, or none"},
		{"allow example.com/lib disk\n", `unknown capability "disk"; allow takes fs, net, env, process, clock, random, ffi, unsafe, or none`},
		{"allow example.com/lib fs none\n", "none grants nothing and stands alone"},
		{"allow example.com/lib fs fs\n", "fs is listed twice"},
		{"allow example.com/lib fs\nallow example.com/lib net\n", "deox.mod:3: example.com/lib is allowed twice, here and on line 2"},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, ManifestName)
		if err := os.WriteFile(path, []byte("module example.com/app\n"+c.lines), 0o644); err != nil {
			t.Fatal(err)
		}
		m, err := ParseManifest(path)
		if c.want == "" {
			if err != nil {
				t.Errorf("%q: %v", c.lines, err)
			} else if len(m.Allow) != 2 || m.Allow[0].Set != CapFS|CapNet || m.Allow[1].Prefix != "example.com/x" || m.Allow[1].Set != 0 || m.Allow[1].Line != 3 {
				t.Errorf("%q: read as %+v %+v", c.lines, m.Allow[0], m.Allow[1])
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v, want %q", c.lines, err, c.want)
		}
	}
}

// TestTrustBoundary checks that a grant of ffi or unsafe is a trust
// boundary (docs/capabilities.md, step 5): a safe wrapper over C granted
// ffi unsafe is used by a package granted nothing; granted ffi unsafe fs
// it charges its callers fs, with the line in the chain; and what a
// line does not grant of the two is still charged to them.
func TestTrustBoundary(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		allow string
		want  [][]string
	}{
		{name: "ffi unsafe", allow: "allow example.com/wrap ffi unsafe\nallow example.com/user none\n"},
		{name: "ffi unsafe fs", allow: "allow example.com/wrap ffi unsafe fs\nallow example.com/user none\n", want: [][]string{
			{
				"user/user.dx:4:21: example.com/user reaches the file system, and deox.mod allows it nothing (line 4)",
				"    user.count calls wrap.clen (../user/user.dx:4:21)",
				"    wrap.clen uses ffi unsafe, and line 3 of deox.mod trusts example.com/wrap with fs ffi unsafe",
				"    allow example.com/user fs",
			},
		}},
		{name: "ffi alone", allow: "allow example.com/wrap ffi\nallow example.com/user none\n", want: [][]string{
			{
				"user/user.dx:4:21: example.com/user reaches unsafe code, and deox.mod allows it nothing (line 4)",
				"    user.count calls wrap.clen (../user/user.dx:4:21)",
				"    wrap.clen has an unsafe block (../wrap/wrap.dx:6:5)",
			},
			{
				"wrap/wrap.dx:6:5: example.com/wrap reaches unsafe code, and deox.mod allows it ffi only (line 3)",
			},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			files := map[string]string{
				"wrap/deox.mod": "module example.com/wrap\n",
				"wrap/wrap.dx":  "import \"ffi\"\n\nextern \"c\" fn strlen(s: *ffi.c_char) -> ffi.c_size_t\n\npub fn clen(s: string) -> int {\n    unsafe {\n        let cs = ffi.to_cstring(s)\n        return strlen(cs.ptr()) as int\n    }\n}\n",
				"user/deox.mod": "module example.com/user\nrequire example.com/wrap ../wrap\n",
				"user/user.dx":  "import \"example.com/wrap\"\n\npub fn count(s: string) -> int {\n    return wrap.clen(s) + 1\n}\n",
				"app/deox.mod":  "module example.com/app\nrequire example.com/user ../user\n" + c.allow,
				"app/main.dx":   "import \"example.com/user\"\n\nfn main() {\n    println(f\"{user.count(\"abc\")}\")\n}\n",
			}
			for name, src := range files {
				p := filepath.Join(root, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			info, errs := CheckDir(Config{StdRoot: stdRoot}, filepath.Join(root, "app"))
			if len(errs) != len(c.want) {
				t.Fatalf("%d errors, want %d: %v", len(errs), len(c.want), errs)
			}
			for i, e := range errs {
				got := e.Error()
				if rel, err := filepath.Rel(root, e.File); err == nil {
					got = filepath.ToSlash(rel) + got[len(e.File):]
				}
				for _, line := range c.want[i] {
					if !strings.Contains(got, line) {
						t.Errorf("error %d has no %q:\n%s", i, line, got)
					}
				}
			}
			if len(errs) == 0 {
				// The root, unchecked, is charged no more than the user.
				for p, pc := range info.Caps.Packages {
					if p.Path == "example.com/app" && pc.Set&(CapFFI|CapUnsafe) != 0 {
						t.Errorf("the root is charged %s", pc.Set)
					}
				}
			}
		})
	}
}
