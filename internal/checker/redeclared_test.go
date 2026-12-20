package checker

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// The files share line numbers: diagnostics must retain each file's name.
func TestRedeclaredGenericStructFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, src := range map[string]string{
		"a.dx": "struct Node[K] { k: K }\nfn make(k: int) -> Node[int] => Node{ k: k }\nfn main() {}\n",
		"b.dx": "struct Node { n: int }\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	_, errs := CheckDir(Config{StdRoot: stdRoot}, dir)
	if len(errs) != 2 {
		t.Fatalf("got %v, want the two declaration errors", errs)
	}
	for i, name := range []string{"a.dx", "b.dx"} {
		if filepath.Base(errs[i].File) != name || errs[i].Pos.Line != 1 || !strings.Contains(errs[i].Msg, "declared") {
			t.Errorf("declaration %s: %v", name, errs[i])
		}
	}
}

// writeDir writes files into a new directory and returns it.
func writeDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A type, a function and a value declared in two files of a package are
// each reported at both declarations, the other named by its file's
// name, not its whole path (#1863).
func TestRedeclaredAcrossFiles(t *testing.T) {
	t.Parallel()
	dir := writeDir(t, map[string]string{
		"a.dx": "struct Node { n: int }\nfn f() -> int => 1\nlet v = 1\nfn main() {}\n",
		"b.dx": "struct Node { n: int }\nfn f() -> int => 2\nlet v = 2\n",
	})
	_, errs := CheckDir(Config{StdRoot: stdRoot}, dir)
	var got []string
	for _, e := range errs {
		got = append(got, filepath.Base(e.File)+":"+e.Pos.String()+": "+e.Msg)
	}
	want := []string{
		"a.dx:1:1: Node is also declared at b.dx:1:1; rename one of them",
		"a.dx:2:1: f is also declared at b.dx:2:1; rename one of them",
		"a.dx:3:1: v is also declared at b.dx:3:1; rename one of them",
		"b.dx:1:1: Node is already declared at a.dx:1:1; rename one of them",
		"b.dx:2:1: f is already declared at a.dx:2:1; rename one of them",
		"b.dx:3:1: v is already declared at a.dx:3:1; rename one of them",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A directory whose files each declare main is a set of programs: one
// error says so, naming the files and the directory as it was given,
// instead of every name the programs share (#1863).
func TestDirOfPrograms(t *testing.T) {
	t.Parallel()
	prog := "struct Node { n: int }\nfn helper() -> int => 1\n\nfn main() {\n    println(f\"{helper()}\")\n}\n"
	for _, tc := range []struct {
		files int
		names string
		cmd   string // the command the user ran, Config.Command
	}{
		{2, "a.dx, b.dx", ""},
		{4, "a.dx, b.dx, c.dx, d.dx", "build"},
		{6, "a.dx, b.dx, c.dx, and 3 more", "run"},
	} {
		files := map[string]string{"lib.dx": "fn common() -> int => 2\n"}
		for i := 0; i < tc.files; i++ {
			files[string(rune('a'+i))+".dx"] = prog
		}
		if tc.files == 6 {
			files["f.dx"] = "#!/usr/bin/env deox\nprintln(\"a script\")\n"
		}
		dir := writeDir(t, files)
		// The directory as the user gives it: relative to where the
		// command runs, here the package's directory.
		wd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		given, err := filepath.Rel(wd, dir)
		if err != nil {
			t.Fatal(err)
		}
		_, errs := CheckDir(Config{StdRoot: stdRoot, Command: tc.cmd}, given)
		cmd := tc.cmd
		if cmd == "" {
			cmd = "check"
		}
		want := fmt.Sprintf("a.dx:4:1: %d files here each declare main (%s), and a package has one: they are separate programs, each checked or built on its own, as in deox %s %s",
			tc.files, tc.names, cmd, filepath.Join(given, "a.dx"))
		if len(errs) != 1 || filepath.Base(errs[0].File)+":"+errs[0].Pos.String()+": "+errs[0].Msg != want {
			t.Errorf("%d files: got %v, want the one error\n%s", tc.files, errs, want)
		}
	}
}

// A main for some targets only, beside another, is the package's main
// declared twice, not a directory of programs: ProgramFiles does not
// count it, and neither does CheckDir.
func TestMainForSomeTargets(t *testing.T) {
	t.Parallel()
	dir := writeDir(t, map[string]string{
		"main.dx":       "fn main() {}\n",
		"tool_linux.dx": "fn main() {}\n",
	})
	_, errs := CheckDir(Config{StdRoot: stdRoot, Target: target.Target{OS: "linux", Arch: "amd64"}}, dir)
	var got []string
	for _, e := range errs {
		got = append(got, filepath.Base(e.File)+":"+e.Pos.String()+": "+e.Msg)
	}
	want := []string{
		"main.dx:1:1: main is also declared at tool_linux.dx:1:1; rename one of them",
		"tool_linux.dx:1:1: main is already declared at main.dx:1:1; rename one of them",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
