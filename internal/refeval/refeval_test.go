package main

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

const stdRoot = "../../std"

func needCC(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath(target.HostCCEnv(target.OnPath)); err != nil {
		t.Skip("no C compiler")
	}
}

// TestTasks checks the shape of every task: a prompt that names each
// file of the solution, a solution of package files and a grader of
// tests.
func TestTasks(t *testing.T) {
	tasks, err := Load("tasks")
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) < 30 {
		t.Errorf("%d tasks, want at least 30", len(tasks))
	}
	for _, task := range tasks {
		if len(task.Files) == 0 {
			t.Errorf("%s: no .dx file under solution/", task.Name)
		}
		if len(task.Grader) == 0 {
			t.Errorf("%s: no _test.dx file under grader/", task.Name)
		}
		if !strings.HasPrefix(task.Prompt, "# ") {
			t.Errorf("%s: task.md does not start with a # title", task.Name)
		}
		for _, f := range task.Files {
			if strings.HasSuffix(f, "_test.dx") {
				t.Errorf("%s: solution/%s is a test; tests belong to the grader", task.Name, f)
			}
			if !strings.Contains(task.Prompt, "`"+f+"`") {
				t.Errorf("%s: task.md does not name the file `%s` the solution is", task.Name, f)
			}
		}
	}
}

// TestSolutions grades every hand-written solution, with no model: a
// task that cannot be solved, or a grader that drifted from the
// language, fails here.
func TestSolutions(t *testing.T) {
	needCC(t)
	tasks, err := Load("tasks")
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks {
		t.Run(task.Name, func(t *testing.T) {
			t.Parallel()
			files, err := task.Solution()
			if err != nil {
				t.Fatal(err)
			}
			g, err := task.Grade(stdRoot, files)
			if err != nil {
				t.Fatal(err)
			}
			if !g.Pass() {
				t.Errorf("the solution fails its grader: %d passed, %d failed\n%s", g.Passed, g.Failed, g.Output)
			}
		})
	}
}

// TestGraderFails shows the grading failing what it should: a solution
// that is wrong, one that does not check, and files that are not a
// solution.
func TestGraderFails(t *testing.T) {
	needCC(t)
	tasks, err := Load("testdata")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Task{}
	for _, task := range tasks {
		byName[task.Name] = task
	}
	grade := func(name string, files map[string][]byte) Grade {
		t.Helper()
		task, ok := byName[name]
		if !ok {
			t.Fatalf("no task testdata/%s", name)
		}
		if files == nil {
			if files, err = task.Solution(); err != nil {
				t.Fatal(err)
			}
		}
		g, err := task.Grade(stdRoot, files)
		if err != nil {
			t.Fatal(err)
		}
		if g.Pass() {
			t.Errorf("%s passes:\n%s", name, g.Output)
		}
		return g
	}

	g := grade("wrong", nil)
	if !g.Checked || g.Passed != 1 || g.Failed != 1 || !strings.Contains(g.Output, "2 + 3 is -1") {
		t.Errorf("wrong: want it built, 1 passed and 1 failed with its message; got %+v", g)
	}

	g = grade("unchecked", nil)
	if g.Checked || !strings.Contains(g.Output, "unchecked/add.dx:3:7: a binding is declared with let: let s = ..., or let mut s = ... to change it") {
		t.Errorf("unchecked: want the checker's error, by the file's name; got %+v", g)
	}

	for _, name := range []string{"add_test.dx", "../add.dx", "add.go"} {
		g = grade("wrong", map[string][]byte{name: []byte("pub fn add(a: int, b: int) -> int { return a + b }\n")})
		if g.Checked || !strings.Contains(g.Output, "not tests") {
			t.Errorf("a file named %s: want it refused; got %+v", name, g)
		}
	}
}
