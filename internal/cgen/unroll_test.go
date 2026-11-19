package cgen

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/checker"
)

// loopMarks returns, for each for loop the function fn of the C text
// opens, in order, whether it is marked to be unrolled in full.
func loopMarks(t *testing.T, c, fn string) []bool {
	t.Helper()
	def := regexp.MustCompile(`(?m)^[^\n;]*\b` + regexp.QuoteMeta(fn) + `\([^\n;]*\) \{$`).FindStringIndex(c)
	if def == nil {
		t.Fatalf("no function %s in the generated C", fn)
	}
	body := c[def[1]:]
	if end := strings.Index(body, "\n}\n"); end >= 0 {
		body = body[:end]
	}
	var marks []bool
	marked := false
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "AJ_UNROLL_FULL":
			marked = true
		case strings.HasPrefix(line, "for ("):
			marks = append(marks, marked)
			marked = false
		}
	}
	return marks
}

// TestUnrollBudget checks which loops the C backend orders unrolled in
// full: a short nest over plain arithmetic at every level, and of a
// nest of four around a call to a generic function only as much as
// stays small. Marked at every level, that nest was 360 copies of the
// callee and took the C compiler tens of seconds.
func TestUnrollBudget(t *testing.T) {
	const file = "../checker/testdata/ok/unrollnest.aj"
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, file, src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	if got := loopMarks(t, c, "aje_main_f_advance"); len(got) != 3 || !got[0] || !got[1] || !got[2] {
		t.Errorf("advance: loops marked %v; want all three of the arithmetic nest unrolled", got)
	}
	got := loopMarks(t, c, "aje_main_f_grid")
	if len(got) != 4 {
		t.Fatalf("grid: %d loops in the generated C; want 4", len(got))
	}
	if got[0] || got[1] {
		t.Errorf("grid: loops marked %v; the outer loops of a nest around a generic call must not be unrolled", got)
	}
	copies := 1
	for i, trips := range []int{6, 3, 4, 5} {
		if got[i] {
			copies *= trips
		}
	}
	if copies > 20 {
		t.Errorf("grid: loops marked %v make %d copies of the call; want at most 20", got, copies)
	}
}

// TestUnrollHelpers checks that a loop of rounds written with
// one-expression helpers is weighed as the same loop with the helpers
// written out: its 64 rounds are unrolled, and the helpers, which are
// leaves, carry no stack check for the C compiler to copy into each
// round.
func TestUnrollHelpers(t *testing.T) {
	const file = "../checker/testdata/ok/roundhelpers.aj"
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, file, src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	if got := loopMarks(t, c, "aje_main_f_rounds"); len(got) != 1 || !got[0] {
		t.Errorf("rounds: loops marked %v; want the loop of 64 rounds unrolled", got)
	}
	for _, helper := range []string{"aje_main_f_add", "aje_main_f_rotr", "aje_main_f_ch", "aje_main_f_maj"} {
		def := regexp.MustCompile(`(?m)^[^\n;]*\b` + helper + `\([^\n;]*\) \{\n[^\n]*`).FindString(c)
		if def == "" || strings.Contains(def, "AJ_STACK_CHECK") {
			t.Errorf("%s: want a definition without a stack check, got %q", helper, def)
		}
	}
}
