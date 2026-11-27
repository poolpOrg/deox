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

// TestLLVMLeavesAndLoops checks the IR's side of the two rules above.
// The loops the C backend unrolls in full carry the same order as loop
// metadata, up to llUnrollMaxTrips: advance's three, and not the 64
// rounds. And the main package's leaves that no C calls are internal
// to the IR unit, as they are static in C: advance is, main is not.
func TestLLVMLeavesAndLoops(t *testing.T) {
	irFunc := func(ll, name string) string {
		t.Helper()
		at := regexp.MustCompile(`(?m)^define [^\n]*@ll_` + regexp.QuoteMeta(name) + `\(`).FindStringIndex(ll)
		if at == nil {
			t.Fatalf("no function %s in the IR", name)
		}
		body := ll[at[0]:]
		if end := strings.Index(body, "\n}\n"); end >= 0 {
			body = body[:end]
		}
		return body
	}
	for _, tc := range []struct {
		file, fn string
		loops    int // -1: not counted
		internal int // 1 or 0, -1: not looked at
	}{
		{"../checker/testdata/ok/unrollnest.aj", "aje_main_f_advance", 3, 1},
		{"../checker/testdata/ok/unrollnest.aj", "aje_main_f_main", -1, 0},
		{"../checker/testdata/ok/roundhelpers.aj", "aje_main_f_rounds", 0, -1},
	} {
		src, err := os.ReadFile(tc.file)
		if err != nil {
			t.Fatal(err)
		}
		info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, tc.file, src)
		if len(errs) > 0 {
			t.Fatalf("check: %v", errs[0])
		}
		c, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		body := irFunc(ll, tc.fn)
		internal := strings.HasPrefix(body, "define internal ")
		if tc.internal >= 0 && internal != (tc.internal == 1) {
			t.Errorf("%s: internal %v, want %v: %s", tc.fn, internal, tc.internal == 1, body[:strings.Index(body, "\n")])
		}
		if internal && strings.Contains(c, "ll_"+tc.fn+"(") {
			t.Errorf("%s: internal to the IR, and still named by the C unit", tc.fn)
		}
		if got := strings.Count(body, ", !llvm.loop !"); tc.loops >= 0 && got != tc.loops {
			t.Errorf("%s: %d loops ordered unrolled, want %d", tc.fn, got, tc.loops)
		}
	}
}
