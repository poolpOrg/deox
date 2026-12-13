package tutorial

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

// An exercise is a package directory under a code/ directory that
// holds a solution/ directory (docs/course.md, "Keeping it working").
type exercise struct {
	dir      string   // the package directory
	starters []string // its file that is not a test, which the student edits
	tests    []string // its _test.dx files, which grade the answer
}

// files lists the exercise's .dx files, relative to its directory.
func (ex exercise) files() []string {
	out := append(append([]string{}, ex.starters...), ex.tests...)
	for _, f := range ex.starters {
		out = append(out, filepath.Join("solution", f))
	}
	return out
}

// readExercise reads the exercise at dir and says what is wrong with
// its layout.
func readExercise(dir string) (exercise, error) {
	ex := exercise{dir: dir}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ex, err
	}
	hasSolution := false
	for _, e := range entries {
		switch name := e.Name(); {
		case e.IsDir() && name == "solution":
			hasSolution = true
		case strings.HasSuffix(name, "_test.dx"):
			ex.tests = append(ex.tests, name)
		case strings.HasSuffix(name, ".dx"):
			ex.starters = append(ex.starters, name)
		}
	}
	if !hasSolution {
		return ex, fmt.Errorf("%s is not an exercise: it has no solution/ directory", dir)
	}
	if len(ex.tests) == 0 {
		return ex, fmt.Errorf("%s: no _test.dx file grades the exercise", dir)
	}
	if len(ex.starters) != 1 {
		return ex, fmt.Errorf("%s: an exercise has one starter file, and this one has %d", dir, len(ex.starters))
	}
	solved, err := os.ReadDir(filepath.Join(dir, "solution"))
	if err != nil {
		return ex, err
	}
	var names []string
	for _, e := range solved {
		names = append(names, e.Name())
	}
	if strings.Join(names, " ") != strings.Join(ex.starters, " ") {
		return ex, fmt.Errorf("%s: solution/ holds %v, and must hold the starter's file name alone, %v", dir, names, ex.starters)
	}
	return ex, nil
}

// backends lists the flags of each backend there is a compiler for.
func backends() [][]string {
	out := [][]string{{"-backend=c"}}
	if _, err := exec.LookPath("clang"); err == nil {
		out = append(out, []string{"-backend=llvm"})
	}
	return out
}

// checkExercises checks the exercises under root: each exercise= block
// of a page names one, each one is named by a block, and under each
// backend the starter checks and fails every test while the solution
// passes them all. It reports each problem it finds.
func checkExercises(t *testing.T, root string, flags [][]string, report func(format string, args ...any)) {
	t.Helper()
	named := map[string]bool{}
	var found []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch {
		case !d.IsDir() && strings.HasSuffix(path, ".md"):
			for _, b := range blocks(t, path) {
				if rel := b.attrs["exercise"]; rel != "" {
					named[filepath.Join(b.dir(), rel)] = true
				}
			}
		case d.IsDir() && d.Name() == "solution" && strings.Contains(filepath.ToSlash(path), "/code/"):
			found = append(found, filepath.Dir(path))
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var exercises []exercise
	for _, dir := range found {
		if !named[dir] {
			report("%s: no page shows this exercise with an exercise= block", dir)
		}
	}
	for dir := range named {
		ex, err := readExercise(dir)
		if err != nil {
			report("exercise=%s: %v", dir, err)
			continue
		}
		exercises = append(exercises, ex)
	}
	sort.Slice(exercises, func(i, j int) bool { return exercises[i].dir < exercises[j].dir })
	t.Run("exercise", func(t *testing.T) {
		for _, ex := range exercises {
			t.Run(ex.dir, func(t *testing.T) {
				t.Parallel()
				checkExercise(t, ex, flags, report)
			})
		}
	})
}

// checkExercise runs one exercise's tests on its starter and on its
// solution, under each backend.
func checkExercise(t *testing.T, ex exercise, flags [][]string, report func(format string, args ...any)) {
	if _, stderr, ok := run(t, deox(t, ex.dir, "check", ".")); !ok {
		report("%s: the starter does not check:\n%s", ex.dir, stderr)
		return
	}
	// The solution, in a directory of its own with the tests beside it.
	solved := t.TempDir()
	for _, f := range ex.tests {
		copyFile(t, filepath.Join(ex.dir, f), filepath.Join(solved, f))
	}
	for _, f := range ex.starters {
		copyFile(t, filepath.Join(ex.dir, "solution", f), filepath.Join(solved, f))
	}
	for _, fl := range flags {
		backend := strings.TrimPrefix(fl[0], "-backend=")
		stdout, stderr, ok := run(t, deox(t, ex.dir, append(append([]string{"test"}, fl...), ".")...))
		failed := 0
		for _, line := range strings.Split(stdout, "\n") {
			if name, ok := strings.CutPrefix(line, "ok   "); ok {
				name, _, _ = strings.Cut(name, " ")
				report("%s: %s passes on the starter, so it checks nothing (%s)", ex.dir, name, backend)
			} else if strings.HasPrefix(line, "FAIL ") {
				failed++
			}
		}
		if ok || failed == 0 {
			report("%s: no test fails on the starter (%s):\n%s%s", ex.dir, backend, stdout, stderr)
		}
		if stdout, stderr, ok := run(t, deox(t, solved, append(append([]string{"test"}, fl...), ".")...)); !ok {
			report("%s: the solution fails its tests (%s):\n%s%s", ex.dir, backend, stdout, stderr)
		}
	}
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestExercises checks the course's exercises under both backends.
func TestExercises(t *testing.T) {
	needCC(t)
	n := 0
	err := filepath.WalkDir(docsRoot, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && d.Name() == "solution" {
			n++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 2 {
		t.Fatalf("only %d exercises under %s: the course is missing", n, docsRoot)
	}
	checkExercises(t, docsRoot, backends(), t.Errorf)
}

// TestExerciseChecks runs checkExercises on a course under testdata
// where each exercise but one is wrong in its own way, and expects
// each to be reported, and nothing else.
func TestExerciseChecks(t *testing.T) {
	needCC(t)
	var mu sync.Mutex
	var got []string
	checkExercises(t, "testdata/course", [][]string{{"-backend=c"}}, func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, fmt.Sprintf(format, args...))
	})
	want := map[string]string{
		"broken":  "the starter does not check",
		"passes":  "always_true passes on the starter",
		"wrong":   "the solution fails its tests",
		"unshown": "no page shows this exercise",
		"nofile":  "must hold the starter's file name alone",
	}
	for name, what := range want {
		found := false
		for _, g := range got {
			if strings.Contains(g, filepath.Join("code", name)+":") && strings.Contains(g, what) {
				found = true
			}
		}
		if !found {
			t.Errorf("code/%s: no report says %q", name, what)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d reports, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
}
