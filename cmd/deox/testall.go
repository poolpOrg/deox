package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/poolpOrg/deox/internal/cover"
	"github.com/poolpOrg/deox/internal/target"
)

// treePattern reports whether a test argument names a tree, `DIR/...` or
// `...`, and its root.
func treePattern(arg string) (string, bool) {
	switch {
	case arg == "...":
		return ".", true
	case strings.HasSuffix(arg, "/..."):
		root := strings.TrimSuffix(arg, "/...")
		if root == "" {
			root = "/"
		}
		return root, true
	}
	return "", false
}

// packageDirs lists the directories under root that hold a package: at
// least one .dx file. Directories named testdata or vendor, and those
// whose name starts with a dot or an underscore, are not looked into,
// as nothing in them is a package of the tree.
func packageDirs(root string) ([]string, error) {
	var dirs []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if name := d.Name(); path != root && (name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
			return filepath.SkipDir
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".dx") {
				dirs = append(dirs, path)
				break
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("looking for packages under %s: %w", root, err)
	}
	sort.Strings(dirs)
	return dirs, nil
}

// treeTargetArgs are the flags that give each package's run of a tree
// the target the command was given (#1566): -target for any but this
// machine, which a run without one tests for, and -sysroot when there is
// one. Every target deox test accepts is one a package's run accepts;
// before, only wasm's were passed on, and a tree for android or
// iossimulator ran each package's tests on this machine.
func treeTargetArgs(t target.Target, sysroot string) []string {
	var args []string
	if !t.IsHost() {
		args = append(args, "-target", t.String())
	}
	if sysroot != "" {
		args = append(args, "-sysroot", sysroot)
	}
	return args
}

// treeResult is what the tests of one package of a tree came to.
type treeResult struct {
	dir      string
	output   []byte
	status   int
	passed   int
	failed   int
	noTests  bool
	skipped  string // why a package of a target without the system was not tested
	coverage string // "coverage: 96.5% of statements", "" without -cover
	profile  string // where its coverage profile was written
}

var (
	treeSummary = regexp.MustCompile(`(?m)^(?:ok|FAIL): (?:([0-9]+) passed)?(?:, )?(?:([0-9]+) failed)?(?:, (coverage: .*))?$`)
	treeNoTests = regexp.MustCompile(`(?m)^no tests in `)
	treeNoFiles = regexp.MustCompile(`(?m)^no files for (\S+) in `)
	treeJSHost  = regexp.MustCompile(`(?m)^needs a JavaScript host for (\S+) in `)
)

// rerunLines is what -ctrerun said of a package's passing timing
// tests: each test line that has rerun lines under it, and those, one
// for each class the rerun judged.
func rerunLines(output []byte) []string {
	var lines []string
	test, shown := "", false
	for _, line := range strings.Split(string(output), "\n") {
		switch {
		case strings.HasPrefix(line, "ok   ct ") || strings.HasPrefix(line, "FAIL ct "):
			test, shown = line, false
		case strings.HasPrefix(line, "     rerun ") && test != "":
			if !shown {
				lines, shown = append(lines, test), true
			}
			lines = append(lines, line)
		}
	}
	return lines
}

// timing is -ct, -cttime and -ctrerun, which each package's run is
// given.
type timing struct {
	on    bool
	time  time.Duration
	rerun bool
}

// testTree is `deox test [flags] DIR/...`: the tests of every package
// under root. Each package is built and run by a process of its own, as
// many at a time as jobs, and reported on one line, in the order of the
// directories; what a package printed is shown when it failed, or with
// -v. With coverage the profiles are merged: the last line has the
// figure of the whole tree, and -coverprofile keeps the merged profile.
// With -ct the packages are timed one at a time unless -p says otherwise.
// With -json each package's run writes its events, and those are what is
// written here, package after package, with nothing between or after.
func testTree(root string, jobs int, verbose, bench, asJSON bool, ct timing, mode, sched string, cov *coverFlags, stdout, stderr io.Writer) int {
	dirs, err := packageDirs(root)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if len(dirs) == 0 {
		fmt.Fprintf(stderr, "no package under %s: no directory there holds a .dx file\n", root)
		return 1
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintf(stderr, "deox test: cannot find this program to run each package's tests: %v\n", err)
		return 1
	}
	tmp, err := os.MkdirTemp("", "deox-test-tree-")
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer os.RemoveAll(tmp)
	args := []string{"test", "-backend=" + backend}
	if len(withNames) > 0 {
		args = append(args, "-with", strings.Join(withNames, ","))
	}
	args = append(args, treeTargetArgs(tgt, sysroot)...)
	if mode == "release" {
		args = append(args, "-O")
	} else {
		args = append(args, "-fast")
	}
	if verbose {
		args = append(args, "-v")
	}
	if bench {
		args = append(args, "-bench")
	}
	if asJSON {
		args = append(args, "-json")
	}
	if sched != "" {
		args = append(args, "-sched="+sched)
	}
	if ct.on {
		args = append(args, "-ct")
		if ct.time > 0 {
			args = append(args, "-cttime="+ct.time.String())
		}
		if ct.rerun {
			args = append(args, "-ctrerun")
		}
		// Timings taken side by side measure each other: one package
		// at a time, unless -p says otherwise.
		if jobs < 1 {
			jobs = 1
		}
	}
	if cov != nil {
		args = append(args, "-cover", "-covermode="+cov.mode)
		if cov.pkgs != "" {
			// Relative patterns are of the directory the command was
			// given in, which every package's run shares.
			args = append(args, "-coverpkg="+cov.pkgs)
		}
	}
	if jobs < 1 {
		jobs = defaultJobs()
	}
	results := make([]*treeResult, len(dirs))
	done := make([]chan struct{}, len(dirs))
	sem := make(chan struct{}, jobs)
	var wg sync.WaitGroup
	for i, dir := range dirs {
		done[i] = make(chan struct{})
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(done[i])
			sem <- struct{}{}
			defer func() { <-sem }()
			r := &treeResult{dir: dir}
			results[i] = r
			run := append([]string{}, args...)
			if cov != nil {
				r.profile = filepath.Join(tmp, strconv.Itoa(i)+".out")
				run = append(run, "-coverprofile="+r.profile)
			}
			cmd := exec.Command(self, append(run, dir)...)
			// Found by the pattern, not named: a package with no file
			// for the target is skipped, not failed (testrun.Options.Matched).
			cmd.Env = append(os.Environ(), "DEOX_TEST_MATCHED=1")
			var out bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &out
			if asJSON {
				// The events alone: what the run says on standard error,
				// the count of a package's errors, is in its last event.
				cmd.Stderr = io.Discard
			}
			if err := cmd.Run(); err != nil {
				r.status = 1
				if _, exited := err.(*exec.ExitError); !exited {
					fmt.Fprintf(&out, "deox test: %v\n", err)
				}
			}
			r.output = out.Bytes()
			if m := treeSummary.FindSubmatch(r.output); m != nil {
				r.passed, _ = strconv.Atoi(string(m[1]))
				r.failed, _ = strconv.Atoi(string(m[2]))
				r.coverage = string(m[3])
			} else if m := treeNoFiles.FindSubmatch(r.output); m != nil {
				r.noTests, r.skipped = true, "not for "+string(m[1])
			} else if treeJSHost.Match(r.output) {
				r.noTests, r.skipped = true, "needs a JavaScript host: run deox web -test"
			} else if treeNoTests.Match(r.output) {
				r.noTests = true
			}
		}()
	}
	width := 0
	for _, d := range dirs {
		width = max(width, len(d))
	}
	failedPkgs, tested, passed, failedTests := 0, 0, 0, 0
	var profiles []*cover.Profile
	for i := range dirs {
		<-done[i]
		r := results[i]
		if asJSON {
			stdout.Write(r.output)
			if r.status != 0 {
				failedPkgs++
			}
			continue
		}
		if r.status != 0 || verbose {
			stdout.Write(r.output)
		} else if ct.rerun {
			// A passing package's reruns are the mode's report: each
			// under its test's line, the rest left out as for any pass.
			for _, line := range rerunLines(r.output) {
				fmt.Fprintln(stdout, line)
			}
		}
		switch {
		case r.status != 0:
			failedPkgs++
			what := "the build failed"
			if r.passed+r.failed > 0 {
				what = fmt.Sprintf("%d passed, %d failed", r.passed, r.failed)
			}
			fmt.Fprintf(stdout, "FAIL  %-*s  %s\n", width, r.dir, what)
		case r.skipped != "":
			fmt.Fprintf(stdout, "-     %-*s  %s\n", width, r.dir, r.skipped)
		case r.noTests:
			fmt.Fprintf(stdout, "-     %-*s  no tests\n", width, r.dir)
		default:
			line := fmt.Sprintf("ok    %-*s  %d passed", width, r.dir, r.passed)
			if r.coverage != "" {
				line += ", " + r.coverage
			}
			fmt.Fprintln(stdout, line)
		}
		if !r.noTests {
			tested++
		}
		passed, failedTests = passed+r.passed, failedTests+r.failed
		if r.profile != "" {
			if p, err := cover.ReadPath(r.profile); err == nil {
				profiles = append(profiles, p)
			}
		}
	}
	wg.Wait()
	figure := ""
	if cov != nil && len(profiles) > 0 {
		merged, err := cover.Merge(profiles...)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		covered, total := merged.Statements()
		figure = fmt.Sprintf(", coverage: %.1f%% of statements", cover.Percent(covered, total))
		if cov.profile != "" {
			if err := writeMerged(cov.profile, merged); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
		}
	}
	if asJSON {
		if failedPkgs > 0 {
			return 1
		}
		return 0
	}
	if failedPkgs > 0 {
		fmt.Fprintf(stdout, "FAIL: %d of %d packages failed, %d tests passed, %d failed%s\n", failedPkgs, tested, passed, failedTests, figure)
		return 1
	}
	fmt.Fprintf(stdout, "ok: %d packages, %d tests passed%s\n", tested, passed, figure)
	return 0
}

// writeMerged writes the merged profile of a tree.
func writeMerged(path string, p *cover.Profile) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("coverage profile: %w", err)
	}
	if err := p.Write(f); err != nil {
		f.Close()
		return fmt.Errorf("coverage profile: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("coverage profile: %w", err)
	}
	return nil
}
