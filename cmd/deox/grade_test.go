package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/testrun"
)

// TestGradeAClass runs the command docs/course/README.md gives a
// teacher, `deox test -json answers/...`, on three answers to the
// course's first exercise: its solution, one that is wrong for two of
// the three tests, and one that does not compile. Each answer sits with
// the exercise's tests, as the page says to lay a class out.
func TestGradeAClass(t *testing.T) {
	driver(t) // skips where there is no C compiler
	const command = "deox test -json answers/..."
	readme, err := os.ReadFile("../../docs/course/README.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readme), command) {
		t.Fatalf("docs/course/README.md no longer gives the command this test runs, %q", command)
	}
	exercise, err := filepath.Abs("../../docs/course/code/01_greet")
	if err != nil {
		t.Fatal(err)
	}
	tests, err := os.ReadFile(filepath.Join(exercise, "greet_test.dx"))
	if err != nil {
		t.Fatal(err)
	}
	solution, err := os.ReadFile(filepath.Join(exercise, "solution", "greet.dx"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for student, answer := range map[string]string{
		"ada":   string(solution),
		"bob":   "fn greet(name: string) -> string {\n    if name == \"Ada\" { return \"hello, Ada\" }\n    return name\n}\n",
		"carol": "fn greet(name: string) -> string => \"hello, \" + nam\n",
	} {
		dir := filepath.Join(root, "answers", student, "01_greet")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "greet.dx"), []byte(answer), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "greet_test.dx"), tests, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, errs, code := cli(t, sharedCache(t), root, "", strings.Fields(command)[1:]...)
	if code != 1 {
		t.Errorf("exit status %d, want 1: two of the three answers fail\n%s", code, errs)
	}
	// Every line is an event, and nothing else is written.
	passed := map[string]int{}
	failed := map[string]int{}
	verdict := map[string]testrun.Event{}
	for _, line := range bytes.Split(bytes.TrimSpace([]byte(out)), []byte("\n")) {
		var ev testrun.Event
		if err := json.Unmarshal(line, &ev); err != nil {
			t.Fatalf("a line that is not an event: %s: %v\nall of it:\n%s", line, err, out)
		}
		student := strings.Split(filepath.ToSlash(ev.Package), "/")
		if len(student) != 3 || student[0] != "answers" || student[2] != "01_greet" {
			t.Fatalf("an event of package %q, want answers/STUDENT/01_greet", ev.Package)
		}
		switch {
		case ev.Test == "":
			verdict[student[1]] = ev
		case ev.Action == "pass":
			passed[student[1]]++
		case ev.Action == "fail":
			failed[student[1]]++
			if ev.Output == "" {
				t.Errorf("%s: %s failed with no output", student[1], ev.Test)
			}
		}
	}
	for _, want := range []struct {
		student        string
		passed, failed int
		verdict        string
	}{{"ada", 3, 0, "pass"}, {"bob", 1, 2, "fail"}, {"carol", 0, 0, "fail"}} {
		if passed[want.student] != want.passed || failed[want.student] != want.failed || verdict[want.student].Action != want.verdict {
			t.Errorf("%s: %d passed, %d failed, the package %q; want %d, %d, %q\n%s", want.student,
				passed[want.student], failed[want.student], verdict[want.student].Action, want.passed, want.failed, want.verdict, out)
		}
	}
	// The answer that does not compile says why, in its package's event.
	if o := verdict["carol"].Output; !strings.Contains(o, "undefined: nam") || !strings.Contains(o, "error(s)") {
		t.Errorf("carol's answer does not compile, and its event says %q", o)
	}

	// The same class without -json: a line a student.
	out, _, code = cli(t, sharedCache(t), root, "", "test", "answers/...")
	if code != 1 {
		t.Errorf("deox test answers/...: exit status %d, want 1", code)
	}
	for _, want := range []string{"3 passed", "1 passed, 2 failed", "the build failed"} {
		if !strings.Contains(out, want) {
			t.Errorf("deox test answers/... lacks %q:\n%s", want, out)
		}
	}
}
