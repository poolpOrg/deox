package testrun

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The simulator (docs/simulation.md): a test written @test(seeds: N),
// or every test under -sched, runs in a binary whose runtime is
// compiled with -DDX_SIM, once per seed, each run a process of its own
// with DEOX_SCHED set to the seed. The same seed gives the same
// schedule, so a seed that fails is a failure that can be had again.

// ParseSched reads the value of deox test's -sched flag: seed:N, the
// one seed N, or seeds:K, the seeds 1 to K, and strict, which makes a
// run's first foreign call a failure, either or both, joined by a
// comma. With strict alone the seeds are nil: each test runs under its
// own, @test(seeds: N), or under the seed 1.
func ParseSched(v string) (seeds []uint64, strict bool, err error) {
	parts := strings.Split(v, ",")
	if len(parts) == 2 && parts[0] == "strict" {
		parts[0], parts[1] = parts[1], parts[0]
	}
	if n := len(parts); n <= 2 && parts[n-1] == "strict" {
		if n == 1 {
			return nil, true, nil
		}
		seeds, err := parseSeeds(parts[0])
		return seeds, err == nil, err
	}
	if len(parts) > 1 {
		return nil, false, fmt.Errorf("-sched takes seed:N or seeds:K, strict, or one of each joined by a comma; got %q", v)
	}
	seeds, err = parseSeeds(v)
	return seeds, false, err
}

func parseSeeds(v string) ([]uint64, error) {
	kind, num, ok := strings.Cut(v, ":")
	n, err := strconv.ParseUint(num, 10, 64)
	switch {
	case ok && kind == "seed" && err == nil:
		return []uint64{n}, nil
	case ok && kind == "seeds" && err == nil && n >= 1 && n <= 1<<20:
		return seedRange(int(n)), nil
	case ok && kind == "seeds":
		return nil, fmt.Errorf("-sched=seeds:K runs each test under the seeds 1 to K, K from 1 to %d; got %q", 1<<20, v)
	}
	return nil, fmt.Errorf("-sched takes seed:N, to run each test under the seed N, or seeds:K, to run it under the seeds 1 to K, and strict; got %q", v)
}

// seedRange is the seeds 1 to k.
func seedRange(k int) []uint64 {
	out := make([]uint64, k)
	for i := range out {
		out[i] = uint64(i + 1)
	}
	return out
}

// testSeeds is the seeds each test of bin runs under: sched for every
// one when it is not nil, else 1 to N for a test written
// @test(seeds: N), which the binary's --list-seeds says, and the seed 1
// for any other under strict; a test missing from the map runs once,
// outside the simulator.
func testSeeds(bin string, sched []uint64, strict bool) (map[string][]uint64, error) {
	list, err := exec.Command(bin, "--list-seeds").Output()
	if err != nil {
		return nil, fmt.Errorf("listing the tests' seeds: %v", err)
	}
	return seedsOf(list, sched, strict)
}

// seedsOf is testSeeds from what --list-seeds printed.
func seedsOf(list []byte, sched []uint64, strict bool) (map[string][]uint64, error) {
	seeds := map[string][]uint64{}
	for _, line := range strings.Split(strings.TrimSpace(string(list)), "\n") {
		name, num, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(num)
		if err != nil {
			return nil, fmt.Errorf("listing the tests' seeds: %q", line)
		}
		switch {
		case sched != nil:
			seeds[name] = sched
		case n > 0:
			seeds[name] = seedRange(n)
		case strict:
			seeds[name] = []uint64{1}
		}
	}
	return seeds, nil
}

// simRun is what one run of a test under one seed came to.
type simRun struct {
	seed     uint64
	output   string
	failed   bool
	timedOut bool
}

// runSimulated runs the test name of bin, a binary built for the
// simulator, under each of seeds, as many at a time as there are
// processors, and reports it on out: passed under all of them, or
// failed under the smallest seed that fails, with that run's output and
// the command that reruns it. A seed above one that failed is not run;
// those below it all are, so that which seed is reported does not
// depend on which run ended first. A passing test whose runs called
// foreign code says so, from the run of its last seed. runOne, when it
// is not nil, runs one seed instead of bin itself, as under wasmtime,
// and the failure is not shrunk: only a native run keeps a trace. Nor
// is a panic on a thread of C's own, which no schedule decides.
func runSimulated(bin, dir, name string, seeds []uint64, strict bool, env []string, timeout time.Duration, verbose bool, runOne func(seed uint64) simRun, res *Result, out io.Writer) {
	start := time.Now()
	var (
		mu    sync.Mutex
		next  int
		first *simRun // the failure with the smallest seed so far
		last  simRun  // the run of the largest seed, for -v
	)
	jobs := min(runtime.GOMAXPROCS(0), len(seeds))
	var wg sync.WaitGroup
	for range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				if next == len(seeds) || first != nil && seeds[next] > first.seed {
					mu.Unlock()
					return
				}
				seed := seeds[next]
				next++
				mu.Unlock()
				var r simRun
				if runOne != nil {
					r = runOne(seed)
				} else {
					r = runSeed(bin, dir, name, seed, strict, env, timeout)
				}
				mu.Lock()
				if (r.failed || r.timedOut) && (first == nil || r.seed < first.seed) {
					first = &r
				}
				if r.seed == seeds[len(seeds)-1] {
					last = r
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start).Round(time.Millisecond)
	of := ""
	if len(seeds) > 1 {
		of = fmt.Sprintf(" of %d", len(seeds))
	}
	shown := last
	switch {
	case first != nil && first.timedOut:
		res.Failed++
		fmt.Fprintf(out, "FAIL %s (seed %d%s, timed out after %s)\n", name, first.seed, of, timeout)
		shown = *first
	case first != nil:
		res.Failed++
		fmt.Fprintf(out, "FAIL %s (seed %d%s, %s)\n", name, first.seed, of, elapsed)
		shown = *first
	case len(seeds) == 1:
		res.Passed++
		fmt.Fprintf(out, "ok   %s (seed %d, %s)\n", name, seeds[0], elapsed)
	default:
		res.Passed++
		fmt.Fprintf(out, "ok   %s (%d seeds, %s)\n", name, len(seeds), elapsed)
	}
	for _, line := range strings.Split(strings.TrimRight(shown.output, "\n"), "\n") {
		if line != "" && (first != nil || verbose || strings.HasPrefix(line, foreignLine)) {
			fmt.Fprintf(out, "     %s\n", line)
		}
	}
	if first != nil {
		mode := ""
		if strict {
			mode = ",strict"
		}
		fmt.Fprintf(out, "     rerun: deox test -sched=seed:%d%s %s\n", first.seed, mode, dir)
		if panickedOnCThread(first.output) {
			// What C's thread did is outside the simulation: no trace of
			// its decisions explains it, and each replay is a whole run.
			fmt.Fprintf(out, "     %s\n", notShrunkLine)
		} else if !first.timedOut && runOne == nil {
			if file, sw, faults := shrink(bin, dir, name, first.seed, strict, env, timeout); file != "" {
				rel, err := filepath.Rel(dir, file)
				if err != nil {
					rel = file
				}
				fmt.Fprintf(out, "     shrunk to %d switch%s and %d fault%s: %s\n", sw, plural(sw, "es"), faults, plural(faults, "s"), rel)
			}
		}
	}
}

func plural(n int, suffix string) string {
	if n == 1 {
		return ""
	}
	return suffix
}

// A simulated run that panicked on a thread of C's own ends its report
// with a line of the runtime's own, cThreadPrefix, the seed, ", " and
// cThreadLine (deox.c, dx_sim_report); notShrunkLine is what
// runSimulated says of such a failure instead of shrinking it.
const (
	cThreadPrefix = "simulation: DEOX_SCHED="
	cThreadLine   = "the panic on a thread of C's own, outside the simulation"
	notShrunkLine = "not shrunk: the panic was on a thread of C's own, which no schedule decides"
)

// panickedOnCThread reports whether output has the runtime's line for a
// panic on a thread of C's own, whole: a test that prints the sentence
// itself is still shrunk (TestSimCThreadSentence).
func panickedOnCThread(output string) bool {
	for _, line := range strings.Split(output, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), cThreadPrefix)
		if !ok {
			continue
		}
		seed, tail, ok := strings.Cut(rest, ", ")
		if ok && seed != "" && strings.Trim(seed, "0123456789") == "" && tail == cThreadLine {
			return true
		}
	}
	return false
}

// foreignLine begins what a simulated run prints when it called foreign
// code (docs/simulation.md, step 6).
const foreignLine = "simulation: this run called foreign code ("

// runSeed runs the test name of bin once, under seed, and under strict
// with DEOX_SCHED_STRICT set.
func runSeed(bin, dir, name string, seed uint64, strict bool, env []string, timeout time.Duration) simRun {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--run", name)
	cmd.Dir = dir
	if env == nil {
		env = os.Environ()
	}
	// The last of two values of a variable is the one a process gets.
	cmd.Env = append(append([]string{}, env...), "DEOX_SCHED="+strconv.FormatUint(seed, 10))
	if strict {
		cmd.Env = append(cmd.Env, "DEOX_SCHED_STRICT=1")
	}
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	err := cmd.Run()
	return simRun{seed: seed, output: output.String(), failed: err != nil, timedOut: ctx.Err() == context.DeadlineExceeded}
}
