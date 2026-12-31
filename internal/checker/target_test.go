package checker

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/target"
)

// TestFileSelectionMatrix selects files by suffix for every known
// OS/architecture pair: a file suffixed for a system, an architecture or
// both belongs to exactly the targets its suffix names, a system
// naming also those that imply it (an android target builds _linux
// files).
func TestFileSelectionMatrix(t *testing.T) {
	all := target.All()
	pairs := 0
	for _, o := range target.OSNames() {
		for _, a := range target.ArchNames() {
			if target.Pairs(o, a) {
				pairs++
			}
		}
	}
	if len(all) != pairs || len(all) < 10 {
		t.Fatalf("the matrix has %d targets, of %d pairs", len(all), pairs)
	}
	for _, tg := range all {
		for _, name := range []string{"a.dx", "snake_case.dx", "a_plan9.dx", "a_windows_ppc64.dx"} {
			if !FileSelectedFor(tg, name) {
				t.Errorf("%s: %s must be selected: it names no known platform", tg, name)
			}
		}
		for _, name := range []string{"a_test.dx", "a_" + tg.OS + "_test.dx"} {
			if FileSelectedFor(tg, name) {
				t.Errorf("%s: %s is a test file", tg, name)
			}
		}
		for _, o := range target.OSNames() {
			if got, want := FileSelectedFor(tg, "a_"+o+".dx"), tg.IsOS(o); got != want {
				t.Errorf("%s: a_%s.dx selected=%v, want %v", tg, o, got, want)
			}
			for _, a := range target.ArchNames() {
				name := "a_" + o + "_" + a + ".dx"
				if got, want := FileSelectedFor(tg, name), tg.IsOS(o) && a == tg.Arch; got != want {
					t.Errorf("%s: %s selected=%v, want %v", tg, name, got, want)
				}
			}
		}
		for _, a := range target.ArchNames() {
			if got, want := FileSelectedFor(tg, "a_"+a+".dx"), a == tg.Arch; got != want {
				t.Errorf("%s: a_%s.dx selected=%v, want %v", tg, a, got, want)
			}
			// An architecture after a word that is no system is the
			// architecture alone.
			if got, want := FileSelectedFor(tg, "fast_path_"+a+".dx"), a == tg.Arch; got != want {
				t.Errorf("%s: fast_path_%s.dx selected=%v, want %v", tg, a, got, want)
			}
		}
		// The C library is not part of file selection.
		musl := tg
		musl.Libc = "musl"
		if !FileSelectedFor(musl, "a_"+tg.OS+"_"+tg.Arch+".dx") {
			t.Errorf("%s: the C library changed file selection", musl)
		}
	}
	// The simulator builds ios's files and darwin's, and its own.
	sim := target.Target{OS: "iossimulator", Arch: "arm64"}
	for name, want := range map[string]bool{"a_darwin.dx": true, "a_ios.dx": true, "a_iossimulator.dx": true, "a_ios_arm64.dx": true, "a_darwin_arm64.dx": true, "a_linux.dx": false} {
		if got := FileSelectedFor(sim, name); got != want {
			t.Errorf("iossimulator/arm64: %s selected=%v, want %v", name, got, want)
		}
	}
	if FileSelectedFor(target.Target{OS: "ios", Arch: "arm64"}, "a_iossimulator.dx") || FileSelectedFor(target.Target{OS: "darwin", Arch: "arm64"}, "a_ios.dx") {
		t.Errorf("a device builds the simulator's files, or a Mac iOS's")
	}
	// What android is, spelt out.
	for name, want := range map[string]bool{"a_linux.dx": true, "a_android.dx": true, "a_linux_arm64.dx": true, "a_android_arm64.dx": true, "a_linux_amd64.dx": false, "a_darwin.dx": false} {
		if got := FileSelectedFor(target.Target{OS: "android", Arch: "arm64"}, name); got != want {
			t.Errorf("android/arm64: %s selected=%v, want %v", name, got, want)
		}
		if got := FileSelectedFor(target.Target{OS: "linux", Arch: "arm64"}, name); got != (want && !strings.Contains(name, "android")) {
			t.Errorf("linux/arm64: %s selected=%v", name, got)
		}
	}
	// The zero target is the host.
	h := target.Host()
	if !FileSelectedFor(target.Target{}, "a_"+h.OS+"_"+h.Arch+".dx") {
		t.Errorf("the zero target does not select the host's files")
	}
}

// evalBuild parses one @build line and evaluates it, with no -with.
func evalBuild(t *testing.T, tg target.Target, cond string) (bool, *Error) {
	return evalBuildWith(t, tg, nil, cond)
}

// evalBuildWith parses one @build line and evaluates it for the names
// of a build's -with flags.
func evalBuildWith(t *testing.T, tg target.Target, with []string, cond string) (bool, *Error) {
	t.Helper()
	f, err := parser.ParseFile("b.dx", []byte("@build("+cond+")\n\nfn f() {}\n"))
	if err != nil {
		t.Fatalf("%s: %v", cond, err)
	}
	if len(f.Attrs) != 1 || f.Attrs[0].Name != "build" || len(f.Attrs[0].Args) != 1 {
		t.Fatalf("%s: not parsed as a file-level @build", cond)
	}
	return EvalBuild(tg, with, f.Attrs[0].Args[0])
}

// TestBuildConditionMatrix evaluates build conditions for every known
// OS/architecture pair against the answer computed from the pair.
func TestBuildConditionMatrix(t *testing.T) {
	for _, tg := range target.All() {
		a := tg.Arch
		// os == "linux" holds on android, which is linux too.
		is := tg.IsOS
		bsd := is("openbsd") || is("freebsd") || is("netbsd")
		cases := map[string]bool{
			`os == "linux"`:                      is("linux"),
			`"linux" == os`:                      is("linux"),
			`os != "linux"`:                      !is("linux"),
			`arch == "arm64"`:                    a == "arm64",
			`arch != "arm64"`:                    a != "arm64",
			`os == "openbsd" || arch == "arm64"`: is("openbsd") || a == "arm64",
			`os == "darwin" && arch == "arm64"`:  is("darwin") && a == "arm64",
			`!(os == "darwin")`:                  !is("darwin"),
			`!(os == "linux" || os == "darwin")`: !is("linux") && !is("darwin"),
			`os == r"netbsd"`:                    is("netbsd"),

			// Apart, so that gofmt aligns the keys alike in every version.
			`os == "openbsd" || os == "freebsd" || os == "netbsd"`: bsd,
			`(os == "linux" || os == "darwin") && arch == "amd64"`: (is("linux") || is("darwin")) && a == "amd64",

			`os == "linux" && arch == "amd64" || os == "darwin" && arch == "arm64"`: (is("linux") && a == "amd64") || (is("darwin") && a == "arm64"),
		}
		for _, o2 := range target.OSNames() {
			for _, a2 := range target.ArchNames() {
				cases[fmt.Sprintf(`os == %q && arch == %q`, o2, a2)] = is(o2) && a == a2
				cases[fmt.Sprintf(`os != %q || arch != %q`, o2, a2)] = !is(o2) || a != a2
			}
		}
		for cond, want := range cases {
			got, err := evalBuild(t, tg, cond)
			if err != nil {
				t.Errorf("%s: @build(%s): %v", tg, cond, err.Msg)
			} else if got != want {
				t.Errorf("%s: @build(%s) = %v, want %v", tg, cond, got, want)
			}
		}
	}
	// What ios and its simulator are, spelt out.
	for _, c := range []struct {
		tg   string
		want map[string]bool
	}{
		{"ios/arm64", map[string]bool{`os == "darwin"`: true, `os == "ios"`: true, `os == "iossimulator"`: false, `os != "darwin"`: false}},
		{"iossimulator/arm64", map[string]bool{`os == "darwin"`: true, `os == "ios"`: true, `os == "iossimulator"`: true, `os == "ios" && os != "iossimulator"`: false}},
		{"darwin/arm64", map[string]bool{`os == "darwin"`: true, `os == "ios"`: false, `os == "iossimulator"`: false}},
	} {
		tg, _ := target.Parse(c.tg)
		for cond, want := range c.want {
			if got, err := evalBuild(t, tg, cond); err != nil || got != want {
				t.Errorf("%s: @build(%s) = %v (%v), want %v", tg, cond, got, err, want)
			}
		}
	}
	// What android is, spelt out.
	android, linux := target.Target{OS: "android", Arch: "amd64"}, target.Target{OS: "linux", Arch: "amd64"}
	for cond, want := range map[string][2]bool{
		`os == "linux"`:                      {true, true},
		`os == "android"`:                    {true, false},
		`os != "linux"`:                      {false, false},
		`os == "linux" && os != "android"`:   {false, true},
		`os == "android" && arch == "amd64"`: {true, false},
	} {
		for i, tg := range []target.Target{android, linux} {
			if got, err := evalBuild(t, tg, cond); err != nil || got != want[i] {
				t.Errorf("%s: @build(%s) = %v (%v), want %v", tg, cond, got, err, want[i])
			}
		}
	}
}

// TestBuildConditionWith: with("NAME") holds when a -with flag gave the
// name, alone or with the target's conditions, and a name no flag gave
// is false, not an error.
func TestBuildConditionWith(t *testing.T) {
	linux := target.Target{OS: "linux", Arch: "amd64"}
	for _, c := range []struct {
		with []string
		cond string
		want bool
	}{
		{nil, `with("blas")`, false},
		{[]string{"blas"}, `with("blas")`, true},
		{[]string{"blas"}, `!with("blas")`, false},
		{[]string{"cuda", "blas"}, `with("blas")`, true},
		{[]string{"cuda"}, `with("blas")`, false},
		{[]string{"blas"}, `with(r"blas")`, true},
		{[]string{"blas"}, `os == "linux" && with("blas")`, true},
		{[]string{"blas"}, `os == "darwin" && with("blas")`, false},
		{nil, `os == "linux" && !with("blas")`, true},
		{[]string{"blas"}, `with("blas") || with("mkl")`, true},
		{[]string{"x86-v4_ok"}, `with("x86-v4_ok")`, true},
	} {
		got, err := evalBuildWith(t, linux, c.with, c.cond)
		if err != nil || got != c.want {
			t.Errorf("-with %v: @build(%s) = %v (%v), want %v", c.with, c.cond, got, err, c.want)
		}
	}
	for cond, want := range map[string]string{
		`with()`:                       "with takes one name in a string",
		`with("a", "b")`:               "with takes one name in a string",
		`with(blas)`:                   "with takes one name in a string",
		`with("BLAS")`:                 `"BLAS" is not a name -with can give`,
		`with("")`:                     `"" is not a name -with can give`,
		`with("1x")`:                   `"1x" is not a name -with can give`,
		`with("a b")`:                  `"a b" is not a name -with can give`,
		`with == "blas"`:               "unknown name with",
		`with("blas") && os == "linx"`: `unknown operating system "linx"`,
	} {
		_, err := evalBuildWith(t, linux, []string{"blas"}, cond)
		if err == nil {
			t.Errorf("@build(%s) was accepted", cond)
		} else if !strings.Contains(err.Msg, want) {
			t.Errorf("@build(%s): got %q, want it to mention %q", cond, err.Msg, want)
		}
	}
}

// TestWithSelectsPackageFiles checks a package with a file for a build
// with -with blas and one for a build without: each build sees one
// definition, the right one.
func TestWithSelectsPackageFiles(t *testing.T) {
	dir := writePkg(t, map[string]string{
		"main.dx":     "fn main() {\n\tprintln(how())\n}\n",
		"blas.dx":     "@build(with(\"blas\"))\n\nfn how() -> string { return \"blas\" }\n",
		"portable.dx": "@build(!with(\"blas\"))\n\nfn how() -> string { return \"portable\" }\n",
	})
	for _, with := range [][]string{nil, {"blas"}, {"other"}} {
		info, errs := CheckDir(Config{StdRoot: stdRoot, With: with}, dir)
		if len(errs) > 0 {
			t.Fatalf("-with %v: %v", with, errs)
		}
		want := "portable.dx"
		if len(with) == 1 && with[0] == "blas" {
			want = "blas.dx"
		}
		found := ""
		for fn, file := range info.FuncFiles {
			if fn.Name() == "how" {
				found += filepath.Base(file)
			}
		}
		if found != want {
			t.Errorf("-with %v: built %q, want %q", with, found, want)
		}
	}
}

// TestBuildConditionErrors: what is not a condition is refused with the
// reason, for every target alike, so a typo never silently drops a file.
func TestBuildConditionErrors(t *testing.T) {
	cases := map[string]string{
		`os == "linx"`:                     `unknown operating system "linx"`,
		`arch == "x86_64"`:                 `unknown architecture "x86_64"`,
		`libc == "musl"`:                   "unknown name libc",
		`os == arch`:                       "not a build condition",
		`os`:                               "not a build condition",
		`"linux"`:                          "not a build condition",
		`os < "linux"`:                     "not a build condition",
		`true`:                             "not a build condition",
		`os == "linux" || arch == "sparc"`: `unknown architecture "sparc"`,
		`os == "darwin" && os == "beos"`:   `unknown operating system "beos"`,
	}
	for _, tg := range target.All() {
		for cond, want := range cases {
			_, err := evalBuild(t, tg, cond)
			if err == nil {
				t.Errorf("%s: @build(%s) was accepted", tg, cond)
			} else if !strings.Contains(err.Msg, want) {
				t.Errorf("%s: @build(%s): got %q, want it to mention %q", tg, cond, err.Msg, want)
			}
		}
	}
}

// writePkg writes a package directory from name to content.
func writePkg(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestTargetSelectsPackageFiles checks a package whose one function is
// defined once per platform, by suffix for some and by @build for the
// rest: for every target exactly one definition is seen, and it is the
// right one.
func TestTargetSelectsPackageFiles(t *testing.T) {
	dir := writePkg(t, map[string]string{
		"main.dx":         "fn main() {\n\tprintln(platform())\n\tprintln(word())\n}\n",
		"plat_linux.dx":   "fn platform() -> string { return \"linux\" }\n",
		"plat_darwin.dx":  "fn platform() -> string { return \"darwin\" }\n",
		"plat_bsd.dx":     "@build(os == \"openbsd\" || os == \"freebsd\" || os == \"netbsd\")\n\nfn platform() -> string { return \"bsd\" }\n",
		"plat_windows.dx": "fn platform() -> string { return \"windows\" }\n",
		"plat_none.dx":    "fn platform() -> string { return \"none\" }\n",
		"plat_wasi.dx":    "fn platform() -> string { return \"wasi\" }\n",
		"word_arm64.dx":   "fn word() -> string { return \"arm64\" }\n",
		"word_other.dx":   "@build(arch != \"arm64\")\n\nfn word() -> string { return \"other\" }\n",
		// A suffix and a condition must both hold.
		"extra_linux.dx": "@build(arch == \"arm64\")\n\nfn only_linux_arm64() {}\n",
	})
	for _, tg := range target.All() {
		info, errs := CheckDir(Config{StdRoot: stdRoot, Target: tg}, dir)
		for _, e := range errs {
			t.Errorf("%s: %v", tg, e)
		}
		if len(errs) > 0 {
			continue
		}
		if info.Target != tg {
			t.Errorf("Info.Target = %s, want %s", info.Target, tg)
		}
		var files []string
		main := info.Packages[len(info.Packages)-1]
		seen := map[string]bool{}
		for _, d := range info.Decls[main] {
			if d.Func != nil && d.Func.Decl != nil {
				seen[d.Func.Name()] = true
			}
		}
		for name := range seen {
			files = append(files, name)
		}
		sort.Strings(files)
		want := "main platform word"
		if tg.IsOS("linux") && tg.Arch == "arm64" {
			// android/arm64 is linux/arm64 too.
			want = "main only_linux_arm64 platform word"
		}
		if got := strings.Join(files, " "); got != want {
			t.Errorf("%s: functions %q, want %q", tg, got, want)
		}
	}
}

// TestTargetModule checks the module testdata, whose platform files
// exist for three systems, for each of them from this one.
func TestTargetModule(t *testing.T) {
	for _, o := range []string{"linux", "darwin", "openbsd"} {
		for _, a := range target.ArchNames() {
			tg := target.Target{OS: o, Arch: a}
			_, errs := CheckDir(Config{StdRoot: stdRoot, Target: tg}, "testdata/modules/app/cmd/app")
			for _, e := range errs {
				t.Errorf("%s: %v", tg, e)
			}
		}
	}
	// No file defines platform() for FreeBSD: the build must say so, not
	// borrow the host's.
	_, errs := CheckDir(Config{StdRoot: stdRoot, Target: target.Target{OS: "freebsd", Arch: "amd64"}}, "testdata/modules/app/cmd/app")
	if len(errs) == 0 {
		t.Errorf("freebsd/amd64: the host's platform file was used")
	}
}

// TestBuildConditionInPackage: a bad condition is one error at the
// attribute, and a one-file package excluded by its own condition says
// so.
func TestBuildConditionInPackage(t *testing.T) {
	dir := writePkg(t, map[string]string{
		"main.dx": "fn main() {\n\thelper()\n}\n",
		"h.dx":    "@build(os == \"linx\")\n\nfn helper() {}\n",
	})
	_, errs := CheckDir(Config{StdRoot: stdRoot}, dir)
	if len(errs) != 1 || !strings.Contains(errs[0].Msg, `unknown operating system "linx"`) || errs[0].Pos.Line != 1 || !strings.HasSuffix(errs[0].File, "h.dx") {
		t.Errorf("got %v, want one error about the condition at h.dx:1", errs)
	}

	other := "openbsd"
	if target.Host().OS == other {
		other = "linux"
	}
	src := []byte("@build(os == \"" + other + "\")\n\nfn main() {}\n")
	_, errs = Check(Config{StdRoot: stdRoot}, "one.dx", src)
	if len(errs) != 1 || !strings.Contains(errs[0].Msg, "excludes it from a build for "+target.Host().String()) {
		t.Errorf("got %v, want one error saying the file is excluded", errs)
	}
	if _, errs = Check(Config{StdRoot: stdRoot, Target: target.Target{OS: other, Arch: "amd64"}}, "one.dx", src); len(errs) != 0 {
		t.Errorf("for %s: %v", other, errs)
	}

	// Below a declaration it would be read as that declaration's
	// attribute and never asked: an error instead.
	_, errs = Check(Config{StdRoot: stdRoot}, "late.dx", []byte("fn main() {}\n\n@build(os == \"linux\")\nfn f() {}\n"))
	if len(errs) != 1 || !strings.Contains(errs[0].Msg, "@build is a file-level condition") || errs[0].Pos.Line != 3 {
		t.Errorf("got %v, want one error about the place of @build at line 3", errs)
	}

	// A test file's condition is evaluated in the test build too.
	dir = writePkg(t, map[string]string{
		"p.dx":      "pub fn one() -> int { return 1 }\n",
		"p_test.dx": "@build(os == \"" + other + "\")\n\n@test fn t_one() {\n\tassert(missing() == 1, \"one\")\n}\n",
	})
	if _, errs = CheckDir(Config{StdRoot: stdRoot, Test: true}, dir); len(errs) != 0 {
		t.Errorf("an excluded test file was checked: %v", errs)
	}
	if _, errs = CheckDir(Config{StdRoot: stdRoot, Test: true, Target: target.Target{OS: other, Arch: "amd64"}}, dir); len(errs) == 0 {
		t.Errorf("an included test file was not checked")
	}

	// And so is its name: a test file with a system before _test is a
	// test for that system alone.
	dir = writePkg(t, map[string]string{
		"p.dx":                     "pub fn one() -> int { return 1 }\n",
		"p_test.dx":                "@test fn t_one() {\n\tassert(one() == 1, \"one\")\n}\n",
		"p_" + other + "_test.dx":  "@test fn t_other() {\n\tassert(missing() == 1, \"one\")\n}\n",
		"p_" + other + "_arm64.dx": "pub fn one() -> int { return 2 }\n",
	})
	if _, errs = CheckDir(Config{StdRoot: stdRoot, Test: true}, dir); len(errs) != 0 {
		t.Errorf("a test file named for %s was checked here: %v", other, errs)
	}
	if _, errs = CheckDir(Config{StdRoot: stdRoot, Test: true, Target: target.Target{OS: other, Arch: "amd64"}}, dir); len(errs) == 0 {
		t.Errorf("a test file named for %s was not checked for it", other)
	}
	for name, want := range map[string]bool{
		"a_test.dx": true, "a.dx": false, "a_" + other + "_test.dx": false,
		"a_" + target.Host().OS + "_test.dx": true, "a_" + target.Host().OS + "_" + target.Host().Arch + "_test.dx": true,
		"a_test_" + other + ".dx": false, "snake_case_test.dx": true,
	} {
		if got := TestFileSelectedFor(target.Host(), name); got != want {
			t.Errorf("%s: a test file here: %v, want %v", name, got, want)
		}
	}
}

// TestNoTestFilesForNone checks that a target of the system none has no
// test build (#2344): deox test cannot run there, so a package's
// _test.dx files are not read for it, a chip's or a core's target
// included, whatever their names or conditions say. A test file that
// imports what none has no files for (os) and sends on a channel is
// passed over, where before it was checked and left its errors; other
// targets read it as before.
func TestNoTestFilesForNone(t *testing.T) {
	none := []target.Target{{OS: "none", Arch: "arm"}, {OS: "none", Arch: "riscv64"}, {OS: "none", Arch: "riscv32", Board: "esp32c3"}}
	for _, tg := range none {
		for _, name := range []string{"a_test.dx", "a_none_test.dx", "a_" + tg.Arch + "_test.dx"} {
			if TestFileSelectedFor(tg, name) {
				t.Errorf("%s: %s is a test file of its test build", tg, name)
			}
			if FileBuiltFor(tg, name, []byte("@build(os == \"none\")\n\n@test fn t() {}\n")) {
				t.Errorf("%s: a build takes %s", tg, name)
			}
		}
	}
	for _, tg := range []target.Target{target.Host(), {OS: "wasi", Arch: "wasm32"}, {OS: "linux", Arch: "arm"}} {
		if !TestFileSelectedFor(tg, "a_test.dx") || !FileBuiltFor(tg, "a_test.dx", []byte("@test fn t() {}\n")) {
			t.Errorf("%s: a_test.dx is not a test file of its test build", tg)
		}
	}
	dir := writePkg(t, map[string]string{
		"p.dx":      "pub fn one() -> int => 1\n",
		"p_test.dx": "import \"os\"\n\n@test fn t_one() {\n\tlet ch = chan int(1)\n\tch <- one()\n\tassert(os.args().len() > 0, \"args\")\n}\n",
	})
	for _, tg := range none {
		if _, errs := CheckDir(Config{StdRoot: stdRoot, Test: true, Target: tg}, dir); len(errs) != 0 {
			t.Errorf("%s: the test build read its test file: %v", tg, errs)
		}
	}
	if _, errs := CheckDir(Config{StdRoot: stdRoot, Test: true}, dir); len(errs) != 0 {
		t.Errorf("the host's test build: %v", errs)
	}
	// A Go test may ask for the test files on none all the same
	// (FreestandingTests, #2371): then p_test.dx is read, and its import
	// of os, which none has no files for, is said.
	if _, errs := CheckDir(Config{StdRoot: stdRoot, Test: true, Target: none[0], FreestandingTests: true}, dir); len(errs) == 0 || !strings.Contains(errs[0].Msg, `cannot import "os"`) {
		t.Errorf("none/arm with FreestandingTests: %v, want p_test.dx read and its import of os refused", errs)
	}
}

// TestStdChecksForEveryTarget checks a program that reaches the
// platform-specific corners of the standard library (std/ffi's C types)
// for every target that has them.
func TestStdChecksForEveryTarget(t *testing.T) {
	src := []byte("import \"ffi\"\n\nfn main() {\n\tlet x: ffi.c_suseconds_t = 0\n\tprintln(f\"{x}\")\n}\n")
	for _, tg := range target.All() {
		_, errs := Check(Config{StdRoot: stdRoot, Target: tg}, "m.dx", src)
		for _, e := range errs {
			t.Errorf("%s: %v", tg, e)
		}
	}
}
