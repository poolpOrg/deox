package cgen

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/checker"
)

// haveLibrary reports whether the C compiler can link the library, by
// linking an empty program against it.
func haveLibrary(t *testing.T, lib string) bool {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "probe.c")
	if err := os.WriteFile(src, []byte("int main(void) { return 0; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return exec.Command("cc", "-o", filepath.Join(dir, "probe"), src, "-l"+lib).Run() == nil
}

const sqliteDemoWant = `inserted 1 and 2, 1 row each
the same name again: constraint 2067: UNIQUE constraint failed: item.name
two statements: arguments 0: the query holds more than one statement; run them one at a time
too few arguments: arguments 0: the statement takes 1 parameters and 0 were given
1 lamp at 19.99, three for 59.97, stock 3, photo 6 bytes
2 désk; drop table item; -- at 250, three for 750, stock none, photo 0 bytes
a savepoint that fails: constraint 2067: UNIQUE constraint failed: item.name
the transaction around it: ok
a transaction that fails: norows 0: the query returned no row
2 items, 1 in stock
a statement past its deadline: cancelled
after close, a Rows in hand still reads: lamp
`

var sqliteValgrindSummary = regexp.MustCompile(`ERROR SUMMARY: (\d+) errors`)

// TestSqliteProgram builds testdata/sqlite.aj, which uses std/sql
// over std/sqlite, with both backends and checks what it prints: the
// types both ways, the errors with SQLite's codes, transactions and
// savepoints, a statement stopped at its deadline, a Rows read after
// its connection was closed. Then that a panic inside a transaction
// rolls it back on the way out, where leaving the process does not;
// and, under valgrind, that nothing leaks and nothing is used after
// it was freed.
func TestSqliteProgram(t *testing.T) {
	needCC(t)
	if !haveLibrary(t, "sqlite3") {
		t.Skip("std/sqlite binds SQLite and this machine has no libsqlite3 to link (apt-get install libsqlite3-dev)")
	}
	src, err := os.ReadFile("testdata/sqlite.aj")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "sqlite.aj", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	bins := map[string]string{"c": compileC(t, c, Links(info)...)}
	if _, err := exec.LookPath(clangPath()); err == nil {
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatalf("the LLVM backend refuses the program: %v", err)
		}
		bins["llvm"] = compileLLVMWith(t, bc, ll, Links(info)...)
	}
	for backend, bin := range bins {
		t.Run(backend, func(t *testing.T) {
			db := filepath.Join(t.TempDir(), "demo.db")
			out, err := exec.Command(bin, "demo", db).CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if string(out) != sqliteDemoWant {
				t.Errorf("got:\n%s\nwant:\n%s", out, sqliteDemoWant)
			}
		})
	}

	bin := bins["c"]
	t.Run("panic rolls back", func(t *testing.T) {
		dir := t.TempDir()
		// SQLite keeps what a transaction changed in a journal beside
		// the file, and removes it when the transaction ends. A
		// ROLLBACK run by the Tx's destructor removes it; a process
		// that just stops leaves it.
		for _, tc := range []struct {
			mode        string
			wantJournal bool
		}{{"panic", false}, {"exit", true}} {
			db := filepath.Join(dir, tc.mode+".db")
			out, err := exec.Command(bin, tc.mode, db).CombinedOutput()
			if err == nil || !strings.Contains(string(out), "inserted") {
				t.Fatalf("%s: the program should insert and then fail: %v\n%s", tc.mode, err, out)
			}
			_, statErr := os.Stat(db + "-journal")
			if got := statErr == nil; got != tc.wantJournal {
				t.Errorf("%s: a journal left behind: %v, want %v", tc.mode, got, tc.wantJournal)
			}
			out, err = exec.Command(bin, "count", db).CombinedOutput()
			if err != nil || string(out) != "0 rows\n" {
				t.Errorf("%s: afterwards the table holds %q (%v), want 0 rows", tc.mode, out, err)
			}
		}
	})

	t.Run("valgrind", func(t *testing.T) {
		if _, err := exec.LookPath("valgrind"); err != nil {
			t.Skip("no valgrind")
		}
		db := filepath.Join(t.TempDir(), "demo.db")
		cmd := exec.Command("valgrind", "--error-exitcode=99", "--leak-check=full", "--show-leak-kinds=definite,indirect",
			"--errors-for-leak-kinds=definite,indirect", bin, "demo", db)
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			t.Errorf("exit %d under valgrind:\n%s", ee.ExitCode(), stderr.String())
		} else if err != nil {
			t.Fatalf("valgrind: %v", err)
		}
		if stdout.String() != sqliteDemoWant {
			t.Errorf("got:\n%s\nwant:\n%s", stdout.String(), sqliteDemoWant)
		}
		if m := sqliteValgrindSummary.FindStringSubmatch(stderr.String()); m == nil || m[1] != "0" {
			t.Errorf("valgrind reports errors, or no summary:\n%s", stderr.String())
		}
	})
}

// compileLLVMWith is compileLLVM for a program that links libraries.
func compileLLVMWith(t *testing.T, c, ll string, libs ...string) string {
	t.Helper()
	dir := t.TempDir()
	h, rt := Runtime()
	for fname, content := range map[string]string{"aj.h": h, "aj.c": rt, "prog.c": c, "prog.ll": ll} {
		if err := os.WriteFile(filepath.Join(dir, fname), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	obj := filepath.Join(dir, "prog.ll.o")
	if out, err := exec.Command(clangPath(), "-O2", "-c", "-Wno-override-module", "-o", obj, filepath.Join(dir, "prog.ll")).CombinedOutput(); err != nil {
		t.Fatalf("clang: %v\n%s", err, out)
	}
	bin := filepath.Join(dir, "prog")
	args := []string{"-std=gnu11", "-O1", "-pthread", "-Wno-unused", "-Wno-parentheses-equality", "-o", bin,
		filepath.Join(dir, "prog.c"), filepath.Join(dir, "aj.c"), obj, "-I", dir, "-lm"}
	for _, l := range libs {
		args = append(args, "-l"+l)
	}
	if out, err := exec.Command("cc", args...).CombinedOutput(); err != nil {
		t.Fatalf("cc: %v\n%s", err, out)
	}
	return bin
}
