package testrun

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A failing seed is shrunk (docs/simulation.md, step 7): its run is a
// stream of decisions, which DEOX_SCHED_TRACE writes and
// DEOX_SCHED_REPLAY reads back, taking the first candidate where the
// file says nothing. The shrinker keeps each change after which the
// test still fails with the same first line: each fault that fell,
// removed; each switch to a task other than the first candidate, the
// one readied longest ago, replaced by the first; and the decisions
// after the failure, which a trace does not hold, since a run ends
// there. The result is written to testdata/sched/NAME/SEED, which every
// later run of the tests replays first, as the fuzz corpus is.

// A decision of a simulated run: its kind (s, c, l, f, a, b), the
// candidate taken and how many there were.
type decision struct {
	kind   byte
	idx, n uint64
}

func readTrace(path string) ([]decision, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []decision
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var d decision
		var k string
		if line := sc.Text(); line == "" || line[0] == '#' {
			continue
		} else if _, err := fmt.Sscanf(line, "%s %d %d", &k, &d.idx, &d.n); err != nil || len(k) != 1 {
			return nil, fmt.Errorf("%s: %q is not a decision", path, line)
		}
		d.kind = k[0]
		out = append(out, d)
	}
	return out, sc.Err()
}

func writeTrace(path string, seed uint64, ds []decision) error {
	var sb strings.Builder
	fmt.Fprintf(&sb, "# the decisions of DEOX_SCHED=%d (docs/simulation.md), shrunk\n", seed)
	for _, d := range ds {
		fmt.Fprintf(&sb, "%c %d %d\n", d.kind, d.idx, d.n)
	}
	return os.WriteFile(path, []byte(sb.String()), 0o644)
}

// failLine is the first line a run printed, which a shrunk run must
// print too for its failure to be the same.
func failLine(output string) string {
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) != "" {
			return line
		}
	}
	return ""
}

// counts is how many switches went to another than the first
// candidate, and how many faults fell.
func counts(ds []decision) (switches, faults int) {
	for _, d := range ds {
		switch {
		case d.kind == 's' && d.idx != 0, d.kind == 'y' && d.idx == 1:
			switches++
		case d.kind == 'f' && d.idx == 1:
			faults++
		}
	}
	return
}

// maxShrinkRuns bounds the runs one shrink makes.
const maxShrinkRuns = 300

// shrink shrinks the failure of test name under seed and writes it to
// dir's testdata/sched/NAME/SEED, unless DEOX_SCHED_SAVE is 0. It
// returns the file, or "" when the failure did not come back under a
// trace, and what it was shrunk to.
func shrink(bin, dir, name string, seed uint64, strict bool, env []string, timeout time.Duration) (file string, switches, faults int) {
	tmp, err := os.MkdirTemp("", "deox-shrink-")
	if err != nil {
		return "", 0, 0
	}
	defer os.RemoveAll(tmp)
	trace, replay := filepath.Join(tmp, "trace"), filepath.Join(tmp, "replay")
	if env == nil {
		env = os.Environ()
	}
	runs := 0
	attempt := func(ds []decision) ([]decision, string, bool) {
		runs++
		e := append(append([]string{}, env...), "DEOX_SCHED_TRACE="+trace)
		if ds != nil {
			if writeTrace(replay, seed, ds) != nil {
				return nil, "", false
			}
			e = append(e, "DEOX_SCHED_REPLAY="+replay)
		}
		r := runSeed(bin, dir, name, seed, strict, e, timeout)
		if !r.failed || r.timedOut {
			return nil, "", false
		}
		got, err := readTrace(trace)
		return got, failLine(r.output), err == nil
	}
	cur, want, ok := attempt(nil)
	if !ok {
		return "", 0, 0
	}
	same := func(ds []decision) bool {
		if runs >= maxShrinkRuns {
			return false
		}
		got, line, ok := attempt(ds)
		if ok && line == want {
			cur = got
			return true
		}
		return false
	}
	// 1. Each fault, removed.
	for i := 0; i < len(cur); i++ {
		if cur[i].kind == 'f' && cur[i].idx == 1 {
			c := append([]decision{}, cur...)
			c[i].idx = 0
			same(c)
		}
	}
	// 2. Each switch to another than the first candidate, to the first.
	// A change moves what follows, so the pass is made until it changes
	// nothing.
	for changed := true; changed; {
		changed = false
		for i := 0; i < len(cur); i++ {
			if cur[i].kind == 's' && cur[i].idx != 0 || cur[i].kind == 'y' && cur[i].idx == 1 {
				c := append([]decision{}, cur...)
				c[i].idx = 0
				if same(c) {
					changed = true
				}
			}
		}
	}
	// 3. What follows the failure is not in the trace: the run ended.
	switches, faults = counts(cur)
	if os.Getenv("DEOX_SCHED_SAVE") == "0" {
		return "", switches, faults
	}
	file = filepath.Join(dir, "testdata", "sched", name, strconv.FormatUint(seed, 10))
	if os.MkdirAll(filepath.Dir(file), 0o755) != nil || writeTrace(file, seed, cur) != nil {
		return "", switches, faults
	}
	return file, switches, faults
}

// schedCorpus is the shrunk runs kept for test name, by seed.
func schedCorpus(dir, name string) []string {
	ents, err := os.ReadDir(filepath.Join(dir, "testdata", "sched", name))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if _, err := strconv.ParseUint(e.Name(), 10, 64); err == nil && !e.IsDir() {
			out = append(out, filepath.Join(dir, "testdata", "sched", name, e.Name()))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := strconv.ParseUint(filepath.Base(out[i]), 10, 64)
		b, _ := strconv.ParseUint(filepath.Base(out[j]), 10, 64)
		return a < b
	})
	return out
}

// replayCorpus replays each shrunk run of test name before the test
// runs as it otherwise would, and reports the first that fails, which
// fails the test. True when all of them passed.
func replayCorpus(bin, dir, name string, files []string, strict bool, env []string, timeout time.Duration, res *Result, out io.Writer) bool {
	if env == nil {
		env = os.Environ()
	}
	for _, f := range files {
		seed, _ := strconv.ParseUint(filepath.Base(f), 10, 64)
		// The binary runs in dir (runSeed), and f is relative to where
		// deox was started, with dir in it: given to it as it is, a
		// package named relative to that place would not find its own
		// file. Absolute, it finds it from any directory.
		abs, err := filepath.Abs(f)
		if err != nil {
			abs = f
		}
		r := runSeed(bin, dir, name, seed, strict, append(append([]string{}, env...), "DEOX_SCHED_REPLAY="+abs), timeout)
		if !r.failed && !r.timedOut {
			continue
		}
		res.Failed++
		rel, err := filepath.Rel(dir, f)
		if err != nil {
			rel = f
		}
		fmt.Fprintf(out, "FAIL %s (replaying %s)\n", name, rel)
		for _, line := range strings.Split(strings.TrimRight(r.output, "\n"), "\n") {
			if line != "" {
				fmt.Fprintf(out, "     %s\n", line)
			}
		}
		fmt.Fprintf(out, "     rerun: deox test %s, which replays it first\n", dir)
		return false
	}
	return true
}
