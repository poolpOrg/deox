// Command refeval is the eval of the reference for agents
// (docs/agent-reference.md): small tasks, each solved with only
// docs/reference.md as context and graded by a program.
//
// A task is a directory under tasks/:
//
//	task.md      what to write, in a few sentences, naming the files
//	solution/    a solution written by hand, the files the task names
//	grader/      the _test.dx files that grade a solution; the agent
//	             does not see them
//
// A solution is graded by putting its files and the grader's in one
// package and running its tests: it passes when it checks and every
// test passes. Run without arguments, refeval grades the hand-written
// solutions, which is what its Go test does.
package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/poolpOrg/deox/internal/testrun"
)

// Task is one task of the eval.
type Task struct {
	Name   string
	Dir    string
	Prompt string   // task.md
	Files  []string // the names of the solution's files, which the agent writes
	Grader []string // the paths of the grader's _test.dx files
}

// Load reads every task under root, in the order of their names.
func Load(root string) ([]Task, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var tasks []Task
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		t, err := loadTask(filepath.Join(root, e.Name()))
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	return tasks, nil
}

func loadTask(dir string) (Task, error) {
	t := Task{Name: filepath.Base(dir), Dir: dir}
	prompt, err := os.ReadFile(filepath.Join(dir, "task.md"))
	if err != nil {
		return t, err
	}
	t.Prompt = string(prompt)
	sol, err := filepath.Glob(filepath.Join(dir, "solution", "*.dx"))
	if err != nil {
		return t, err
	}
	for _, f := range sol {
		t.Files = append(t.Files, filepath.Base(f))
	}
	if t.Grader, err = filepath.Glob(filepath.Join(dir, "grader", "*_test.dx")); err != nil {
		return t, err
	}
	sort.Strings(t.Files)
	return t, nil
}

// Solution reads the task's hand-written solution, by file name.
func (t Task) Solution() (map[string][]byte, error) {
	files := map[string][]byte{}
	for _, name := range t.Files {
		data, err := os.ReadFile(filepath.Join(t.Dir, "solution", name))
		if err != nil {
			return nil, err
		}
		files[name] = data
	}
	return files, nil
}

// Grade is the outcome of grading one solution.
type Grade struct {
	Checked        bool // the files and the grader checked and built
	Passed, Failed int
	Output         string // what the build or the tests printed
}

// Pass reports whether the solution passes: it built and every test of
// the grader passed.
func (g Grade) Pass() bool { return g.Checked && g.Failed == 0 && g.Passed > 0 }

// Grade builds files, by name, with the task's grader as one package
// and runs the grader's tests. An error is one of the harness's, not
// of the solution's.
func (t Task) Grade(stdRoot string, files map[string][]byte) (Grade, error) {
	tmp, err := os.MkdirTemp("", "refeval-")
	if err != nil {
		return Grade{}, err
	}
	defer os.RemoveAll(tmp)
	dir := filepath.Join(tmp, t.Name)
	if err := os.Mkdir(dir, 0o755); err != nil {
		return Grade{}, err
	}
	for name, data := range files {
		if name != filepath.Base(name) || !strings.HasSuffix(name, ".dx") || strings.HasSuffix(name, "_test.dx") {
			return Grade{Output: fmt.Sprintf("%s: a solution is .dx files of the package, not tests\n", name)}, nil
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return Grade{}, err
		}
	}
	for _, g := range t.Grader {
		data, err := os.ReadFile(g)
		if err != nil {
			return Grade{}, err
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(g)), data, 0o644); err != nil {
			return Grade{}, err
		}
	}
	var out bytes.Buffer
	res, err := testrun.Run(testrun.Options{StdRoot: stdRoot, Timeout: time.Minute}, dir, &out)
	g := Grade{Output: strings.ReplaceAll(out.String(), tmp+string(filepath.Separator), "")}
	if err != nil {
		return g, nil
	}
	g.Checked, g.Passed, g.Failed = true, res.Passed, res.Failed
	return g, nil
}

func run(stdRoot, root string, out io.Writer) error {
	tasks, err := Load(root)
	if err != nil {
		return err
	}
	failed := 0
	for _, t := range tasks {
		files, err := t.Solution()
		if err != nil {
			return err
		}
		g, err := t.Grade(stdRoot, files)
		if err != nil {
			return err
		}
		status := "ok  "
		if !g.Pass() {
			status = "FAIL"
			failed++
		}
		fmt.Fprintf(out, "%s %-20s %d passed, %d failed\n", status, t.Name, g.Passed, g.Failed)
		if !g.Pass() {
			fmt.Fprint(out, g.Output)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d solutions fail their graders", failed, len(tasks))
	}
	return nil
}

func main() {
	dir := filepath.Join("internal", "refeval")
	if err := run("std", filepath.Join(dir, "tasks"), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "refeval:", err)
		os.Exit(1)
	}
}
