package testrun

import (
	"fmt"
	"strings"
	"testing"
)

// ctBlocks is a CT run's output by timing test, each test's line and
// the lines under it by the test's name, and an error unless it holds
// exactly want tests: a run that timed none, or lost one, or whose
// lines no longer read "ok ct NAME" or "FAIL ct NAME", is not to pass a
// check of what each test says (TestCtCycles, #1965).
func ctBlocks(out string, want int) (map[string]string, error) {
	blocks := map[string]string{}
	name := ""
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 && (f[0] == "ok" || f[0] == "FAIL") && f[1] == "ct" {
			name = f[2]
		}
		if name != "" {
			blocks[name] += line + "\n"
		}
	}
	if len(blocks) != want {
		return blocks, fmt.Errorf("%d timing tests, want %d", len(blocks), want)
	}
	return blocks, nil
}

// TestCtBlocks holds ctBlocks to its count: an output that times no test,
// one whose lines changed their form, and one that lost a test are
// errors; four tests each with the line under it are four blocks.
func TestCtBlocks(t *testing.T) {
	four := "ok   ct a (|t| = 1.0)\n     cycles: unavailable: x\nok   ct b (|t| = 1.0)\n     cycles: unavailable: x\nFAIL ct c (|t| = 20.0)\n     cycles: unavailable: x\nFAIL ct d (|t| = 20.0)\n     cycles: unavailable: x\n"
	for _, c := range []struct {
		name, out string
		ok        bool
	}{
		{"no test parsed", "ok: 4 passed\n", false},
		{"nothing printed", "", false},
		{"the line's form changed", strings.ReplaceAll(four, " ct ", " timing "), false},
		{"a test lost", strings.Replace(four, "ok   ct b (|t| = 1.0)\n     cycles: unavailable: x\n", "", 1), false},
		{"four", four, true},
	} {
		blocks, err := ctBlocks(c.out, 4)
		if (err == nil) != c.ok {
			t.Errorf("%s: err %v, want ok %v", c.name, err, c.ok)
		}
		if c.ok && !strings.Contains(blocks["c"], "cycles: unavailable: x\n") {
			t.Errorf("%s: c's block lacks the line under it: %q", c.name, blocks["c"])
		}
	}
}
