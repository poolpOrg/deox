// Package testrun builds a package's test binary and runs each @test
// function in a process of its own, so a panic in one test cannot take
// the others with it (SPEC §8.5).
package testrun

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/poolpOrg/aljunalang/internal/cgen"
	"github.com/poolpOrg/aljunalang/internal/checker"
)

// Options configures a run.
type Options struct {
	StdRoot string
	CC      string        // the C compiler; "cc" when empty
	Timeout time.Duration // per test; 60s when zero
	Verbose bool          // print each test's output even when it passes
	Bench   bool          // run the @bench functions after the tests
}

// Result summarises a run.
type Result struct {
	Passed, Failed int
	Names          []string
	Benches        []BenchResult
}

// BenchResult is one @bench function's measurement.
type BenchResult struct {
	Name    string
	Iters   int64
	NsPerOp int64
}

// Run builds the test binary for the package at dir and runs its tests,
// reporting to out. It returns the summary and any build error.
func Run(opts Options, dir string, out io.Writer) (*Result, error) {
	info, errs := checker.CheckDir(checker.Config{StdRoot: opts.StdRoot, Test: true}, dir)
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintln(out, e)
		}
		return nil, fmt.Errorf("%d error(s)", len(errs))
	}
	if len(info.Tests) == 0 && (!opts.Bench || len(info.Benches) == 0) {
		fmt.Fprintf(out, "no tests in %s\n", dir)
		return &Result{}, nil
	}
	c, err := cgen.GenerateTests(info)
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "aljuna-test-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	h, rt := cgen.Runtime()
	for name, content := range map[string]string{"aj.h": h, "aj.c": rt, "prog.c": c} {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte(content), 0o644); err != nil {
			return nil, err
		}
	}
	bin := filepath.Join(tmp, "test")
	cc := opts.CC
	if cc == "" {
		cc = "cc"
	}
	// The libraries come after the sources: GNU ld resolves a library
	// only for the objects named before it.
	args := []string{"-std=gnu11", "-O1", "-pthread", "-Wno-unused", "-Wno-parentheses-equality", "-o", bin,
		filepath.Join(tmp, "prog.c"), filepath.Join(tmp, "aj.c"), "-I", tmp, "-lm"}
	for _, l := range cgen.Links(info) {
		args = append(args, "-l"+l)
	}
	if ccOut, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("C compilation failed:\n%s", ccOut)
	}
	list, err := exec.Command(bin, "--list").Output()
	if err != nil {
		return nil, fmt.Errorf("listing tests: %v", err)
	}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = 60 * time.Second
	}
	res := &Result{}
	for _, name := range strings.Fields(string(list)) {
		res.Names = append(res.Names, name)
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		cmd := exec.CommandContext(ctx, bin, "--run", name)
		cmd.Dir = dir
		var output bytes.Buffer
		cmd.Stdout = &output
		cmd.Stderr = &output
		runErr := cmd.Run()
		cancel()
		elapsed := time.Since(start).Round(time.Millisecond)
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			res.Failed++
			fmt.Fprintf(out, "FAIL %s (timed out after %s)\n", name, timeout)
		case runErr != nil:
			res.Failed++
			fmt.Fprintf(out, "FAIL %s (%s)\n", name, elapsed)
		default:
			res.Passed++
			fmt.Fprintf(out, "ok   %s (%s)\n", name, elapsed)
		}
		if runErr != nil || opts.Verbose {
			for _, line := range strings.Split(strings.TrimRight(output.String(), "\n"), "\n") {
				if line != "" {
					fmt.Fprintf(out, "     %s\n", line)
				}
			}
		}
	}
	switch {
	case res.Failed > 0:
		fmt.Fprintf(out, "FAIL: %d passed, %d failed\n", res.Passed, res.Failed)
	case res.Passed > 0 || !opts.Bench:
		fmt.Fprintf(out, "ok: %d passed\n", res.Passed)
	}
	if opts.Bench {
		if err := runBenches(bin, dir, res, out); err != nil {
			return res, err
		}
	}
	return res, nil
}

// runBenches runs each @bench function in a process of its own and
// prints its nanoseconds per iteration.
func runBenches(bin, dir string, res *Result, out io.Writer) error {
	list, err := exec.Command(bin, "--list-benches").Output()
	if err != nil {
		return fmt.Errorf("listing benches: %v", err)
	}
	for _, name := range strings.Fields(string(list)) {
		cmd := exec.Command(bin, "--bench", name)
		cmd.Dir = dir
		var output bytes.Buffer
		cmd.Stdout = &output
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(out, "FAIL bench %s (%v)\n", name, err)
			res.Failed++
			continue
		}
		var got string
		var iters, ns int64
		if _, err := fmt.Sscanf(output.String(), "%s %d %d", &got, &iters, &ns); err != nil || got != name {
			fmt.Fprintf(out, "FAIL bench %s (unreadable result %q)\n", name, output.String())
			res.Failed++
			continue
		}
		res.Benches = append(res.Benches, BenchResult{Name: name, Iters: iters, NsPerOp: ns})
		fmt.Fprintf(out, "bench %-30s %12d ns/op  (%d iterations)\n", name, ns, iters)
	}
	return nil
}
