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
// test passes.
//
// Run, it has a model try every task in two modes, one shot and with
// the compiler, writes a JSON report and compares it with the
// baseline; -solutions grades the hand-written solutions instead,
// which is what its Go test does.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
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

// gradeSolutions grades the hand-written solutions.
func gradeSolutions(stdRoot string, tasks []Task, out io.Writer) error {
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

const usage = `usage: go run ./internal/refeval [flags]

Runs a model at the tasks with docs/reference.md as its only context,
grades what it writes, and compares the run with the baseline. It needs
$ANTHROPIC_API_KEY, and skips, saying so, without it; $ANTHROPIC_BASE_URL
names another server. Run it from the root of the repository.

`

// command is main, given its arguments, environment and outputs; it
// returns the exit status.
func command(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("refeval", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprint(stderr, usage)
		flags.PrintDefaults()
	}
	var (
		root      = flags.String("root", ".", "the root of the repository")
		solutions = flags.Bool("solutions", false, "grade the hand-written solutions instead, with no model")
		model     = flags.String("model", getenv("REFEVAL_MODEL"), "the model to run ($REFEVAL_MODEL)")
		modes     = flags.String("modes", OneShot+","+Compiler, "the modes to run, comma-separated")
		only      = flags.String("tasks", "", "the tasks to run, comma-separated; all when empty")
		tries     = flags.Int("tries", 3, "tries of each task in each mode")
		parallel  = flags.Int("parallel", 4, "tries at once")
		turns     = flags.Int("turns", 20, "calls to the API per try")
		maxTokens = flags.Int("max-tokens", 8192, "output tokens per call")
		out       = flags.String("o", "refeval-report.json", "the JSON report to write")
		baseline  = flags.String("baseline", "internal/refeval/baseline.json", "the report to compare with; none when the file does not exist")
		commit    = flags.String("commit", "", "the commit to record; git rev-parse HEAD when empty")
	)
	if err := flags.Parse(args); err != nil {
		return 2
	}
	stdRoot := filepath.Join(*root, "std")
	tasks, err := Load(filepath.Join(*root, "internal", "refeval", "tasks"))
	if err != nil {
		fmt.Fprintln(stderr, "refeval:", err)
		return 1
	}
	if *only != "" {
		want := map[string]bool{}
		for _, n := range strings.Split(*only, ",") {
			want[n] = true
		}
		var some []Task
		for _, t := range tasks {
			if want[t.Name] {
				some = append(some, t)
				delete(want, t.Name)
			}
		}
		for n := range want {
			fmt.Fprintf(stderr, "refeval: no task %s\n", n)
			return 2
		}
		tasks = some
	}
	if *solutions {
		if err := gradeSolutions(stdRoot, tasks, stdout); err != nil {
			fmt.Fprintln(stderr, "refeval:", err)
			return 1
		}
		return 0
	}

	key := getenv("ANTHROPIC_API_KEY")
	if key == "" {
		fmt.Fprintln(stdout, "refeval: ANTHROPIC_API_KEY is not set: no model run, nothing graded (-solutions grades the hand-written solutions)")
		return 0
	}
	if *model == "" {
		fmt.Fprintln(stderr, "refeval: no model: pass -model or set $REFEVAL_MODEL")
		return 2
	}
	var ms []string
	for _, m := range strings.Split(*modes, ",") {
		if m != OneShot && m != Compiler {
			fmt.Fprintf(stderr, "refeval: no mode %s: the modes are %s and %s\n", m, OneShot, Compiler)
			return 2
		}
		ms = append(ms, m)
	}
	page, err := os.ReadFile(filepath.Join(*root, "docs", "reference.md"))
	if err != nil {
		fmt.Fprintln(stderr, "refeval:", err)
		return 1
	}
	base := getenv("ANTHROPIC_BASE_URL")
	if base == "" {
		base = "https://api.anthropic.com"
	}
	client := &Client{Base: base, Key: key, Model: *model}
	agent := &Agent{Client: client, StdRoot: stdRoot, Page: string(page), MaxTurns: *turns, MaxTokens: *maxTokens}
	r, err := Evaluate(agent, tasks, ms, *tries, *parallel, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "refeval:", err)
		return 1
	}
	if n, err := client.CountTokens(agent.Page, "count"); err == nil {
		r.PageTokens = n
	} else {
		fmt.Fprintln(stderr, "refeval: the page's tokens were not counted:", err)
	}
	r.Commit = *commit
	if r.Commit == "" {
		if head, err := exec.Command("git", "-C", *root, "rev-parse", "HEAD").Output(); err == nil {
			r.Commit = strings.TrimSpace(string(head))
		}
	}
	r.Date = time.Now().UTC().Format(time.RFC3339)
	if err := WriteReport(*out, r); err != nil {
		fmt.Fprintln(stderr, "refeval:", err)
		return 1
	}
	r.Table(stdout)

	b, err := ReadReport(*baseline)
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(stdout, "\nno baseline at %s: nothing to compare; the report is %s\n", *baseline, *out)
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, "refeval:", err)
		return 1
	}
	drops, gains := Compare(b, r)
	for _, g := range gains {
		fmt.Fprintln(stdout, "better:", g)
	}
	for _, d := range drops {
		fmt.Fprintln(stdout, "DROP:", d)
	}
	if len(drops) > 0 {
		return 1
	}
	return 0
}

func main() {
	os.Exit(command(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}
