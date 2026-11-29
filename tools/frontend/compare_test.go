// The front end in deox checked against the Go one
// (docs/front-end-in-deox.md): over every .dx file of the repository,
// dxfront's tree and errors are the Go parser's, byte for byte, and so
// are the errors and their fixes on each file that has some, the parser's
// error cases in internal/parser/testdata/errors among them.
package frontend_test

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/parser"
)

var (
	buildOnce sync.Once
	dxfront   string
	buildErr  error
)

// The repository's root, from this package's directory.
const root = "../.."

// build makes the driver from the tree, and dxfront with it, once.
func build(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler to build dxfront with")
	}
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "deox-frontend-")
		if err != nil {
			buildErr = err
			return
		}
		driver := filepath.Join(dir, "deox")
		if out, err := exec.Command("go", "build", "-o", driver, filepath.Join(root, "cmd/deox")).CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("building the driver: %v\n%s", err, out)
			return
		}
		dxfront = filepath.Join(dir, "dxfront")
		cmd := exec.Command(driver, "build", "-o", dxfront, "./tools/frontend/cmd/dxfront")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("building dxfront: %v\n%s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return dxfront
}

// Every .dx file of the repository, by its path from the root: the
// directories that begin with a dot (.git, editors' and agents' own)
// left out.
func sources(t *testing.T) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != root && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(path, ".dx") {
			rel, _ := filepath.Rel(root, path)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 1000 {
		t.Fatalf("only %d .dx files found under %s", len(files), root)
	}
	return files
}

// What deox parse prints for the file: the tree, and the errors.
func goDump(name string, src []byte) (string, string) {
	f, err := parser.ParseFile(name, src)
	var errs strings.Builder
	if err != nil {
		for _, e := range err.(parser.ErrorList) {
			fmt.Fprintln(&errs, e)
		}
	}
	return ast.Sprint(f), errs.String()
}

// The errors with their fixes, as dxfront errors prints them.
func goErrors(name string, src []byte) string {
	_, err := parser.ParseFile(name, src)
	var b strings.Builder
	if err == nil {
		return ""
	}
	for _, e := range err.(parser.ErrorList) {
		fmt.Fprintln(&b, e)
		if e.Fix != nil {
			for _, ed := range e.Fix.Edits {
				fmt.Fprintf(&b, "\tfix %q: [%d, %d) %q\n", e.Fix.Title, ed.Off, ed.End, ed.New)
			}
		}
	}
	return b.String()
}

func run(t *testing.T, bin string, args ...string) (string, string) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = root
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		if _, ok := err.(*exec.ExitError); !ok {
			t.Fatalf("running dxfront: %v", err)
		}
	}
	return out.String(), errs.String()
}

// The first line on which two texts differ, for a message.
func firstDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < len(w) || i < len(g); i++ {
		var a, b string
		if i < len(w) {
			a = w[i]
		}
		if i < len(g) {
			b = g[i]
		}
		if a != b {
			return fmt.Sprintf("line %d: Go %q, deox %q", i+1, a, b)
		}
	}
	return "the same lines"
}

// Each file's tree and errors are the Go parser's.
func TestTreesMatchTheGoParser(t *testing.T) {
	bin := build(t)
	for _, name := range sources(t) {
		name := name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src, err := os.ReadFile(filepath.Join(root, name))
			if err != nil {
				t.Fatal(err)
			}
			wantTree, wantErrs := goDump(name, src)
			gotTree, gotErrs := run(t, bin, "dump", name)
			if gotTree != wantTree {
				t.Errorf("the tree differs, at %s", firstDiff(wantTree, gotTree))
			}
			if gotErrs != wantErrs {
				t.Errorf("the errors differ: Go\n%s\ndeox\n%s", wantErrs, gotErrs)
			}
		})
	}
}

// Each file that has errors has the Go parser's, with its fixes.
func TestErrorsMatchTheGoParser(t *testing.T) {
	bin := build(t)
	n := 0
	for _, name := range sources(t) {
		src, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		want := goErrors(name, src)
		if want == "" {
			continue
		}
		n++
		name := name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, _ := run(t, bin, "errors", name)
			if got != want {
				t.Errorf("the errors differ: Go\n%s\ndeox\n%s", want, got)
			}
		})
	}
	if n < 20 {
		t.Errorf("only %d files with errors; the parser's error cases are in internal/parser/testdata/errors", n)
	}
}
