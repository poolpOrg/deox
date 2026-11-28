package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	vgErrors = regexp.MustCompile(`ERROR SUMMARY: (\d+) errors`)
	vgLost   = regexp.MustCompile(`definitely lost: ([\d,]+) bytes`)
)

// TestValgrindClean runs small programs under valgrind and requires a
// clean report of each: no error and nothing definitely lost. Without
// the runtime telling valgrind where the task stacks are, every one of
// them reports invalid reads and writes by the thousand; without the
// runtime's threads being joined at exit, each thread is reported lost.
// What is left to find is then the program's own.
func TestValgrindClean(t *testing.T) {
	slow(t, "runs eight programs under valgrind")
	if _, err := exec.LookPath("valgrind"); err != nil {
		t.Skip("no valgrind")
	}
	cache := sharedCache(t)
	build := func(src string) string {
		t.Helper()
		bin := filepath.Join(t.TempDir(), "prog")
		if out, err := deox(t, cache, nil, "build", "-o", bin, src); err != nil {
			t.Fatalf("build %s: %v\n%s", src, err, out)
		}
		return bin
	}
	tasks := build("testdata/tasks.dx")
	prof := build("testdata/prof.dx")
	profDir := t.TempDir()
	cases := []struct {
		name     string
		bin      string
		args     []string
		env      []string
		flags    []string
		wantOut  string
		wantErr  string // a line of the program's own stderr
		wantExit int    // -1: killed by a signal
	}{
		// Tasks, channels, select, the timer and the poller; main returns.
		{name: "tasks", bin: tasks, wantOut: "22140 391\ntimer\necho hi\n"},
		// The same, ended by os.exit with a task still parked.
		{name: "exit", bin: tasks, args: []string{"exit"}, wantOut: "22140 391\ntimer\necho hi\n", wantExit: 3},
		// The profilers at work: a signal on every thread 250 times a
		// second while tasks run, each allocation looked at, and both
		// profiles written at the end, after the threads are joined.
		{name: "cpu profile", bin: prof, args: []string{"tasks", "2"},
			env: []string{"DEOX_CPUPROFILE=" + filepath.Join(profDir, "cpu.pb"), "DEOX_CPUPROFILE_HZ=250", "DEOX_WORKERS=4"}},
		{name: "heap profile", bin: prof, args: []string{"heap", filepath.Join(profDir, "snap.pb")},
			env: []string{"DEOX_MEMPROFILE=" + filepath.Join(profDir, "mem.pb"), "DEOX_MEMPROFILE_RATE=8192"}},
		// A task dump of a release build reads the parked stacks for
		// what looks like return addresses, written or not.
		{name: "task dump", bin: prof, args: []string{"deadlock", "dump"}, wantErr: "task dump: 5 tasks"},
		// C calls back into the program: the switches between a task's
		// stack and its worker's own.
		{name: "callback", bin: build("../../examples/callbacks.dx"), wantOut: ""},
		// A panic in a spawned task. abort gives the C library no chance
		// to free the stacks it keeps for threads that ended, which are
		// then "possibly lost": only what is definitely lost counts.
		{name: "panic", bin: build("testdata/debug.dx"), args: []string{"task"}, flags: []string{"--errors-for-leak-kinds=definite"},
			wantOut: "first 6\n", wantErr: "panic: boom n=8", wantExit: -1},
		// An arena's values own strings, lists and boxes: its drop list,
		// run by each reset and by the release, frees them all.
		{name: "arena", bin: build("testdata/arena.dx"), wantOut: "7000\n7000\n7000\n29\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--error-exitcode=99", "--leak-check=full"}, tc.flags...)
			args = append(append(args, tc.bin), tc.args...)
			cmd := exec.Command("valgrind", args...)
			cmd.Env = append(os.Environ(), tc.env...)
			var stdout, stderr strings.Builder
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			report := stderr.String()
			exit := 0
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				exit = ee.ExitCode()
			} else if err != nil {
				t.Fatalf("valgrind: %v", err)
			}
			if exit != tc.wantExit {
				t.Errorf("exit %d, want %d", exit, tc.wantExit)
			}
			if tc.wantOut != "" && stdout.String() != tc.wantOut {
				t.Errorf("stdout:\n%s\nwant:\n%s", stdout.String(), tc.wantOut)
			}
			if tc.wantErr != "" && !strings.Contains(report, tc.wantErr) {
				t.Errorf("stderr lacks %q", tc.wantErr)
			}
			if m := vgErrors.FindStringSubmatch(report); m == nil || m[1] != "0" {
				t.Errorf("valgrind reports errors, or no summary")
			}
			// Nothing in use at exit and there is no leak summary at all.
			if m := vgLost.FindStringSubmatch(report); m != nil && m[1] != "0" {
				t.Errorf("valgrind reports %s bytes definitely lost", m[1])
			}
			if t.Failed() {
				t.Logf("valgrind's report:\n%s", report)
			}
		})
	}
}
