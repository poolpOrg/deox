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
}

// Result summarises a run.
type Result struct {
	Passed, Failed int
	Names          []string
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
	if len(info.Tests) == 0 {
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
	if res.Failed > 0 {
		fmt.Fprintf(out, "FAIL: %d passed, %d failed\n", res.Passed, res.Failed)
	} else {
		fmt.Fprintf(out, "ok: %d passed\n", res.Passed)
	}
	return res, nil
}
