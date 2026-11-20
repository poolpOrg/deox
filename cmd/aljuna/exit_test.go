package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestExitWithBusyTasks: the runtime stops and joins its threads when
// the program ends, and gives up on those that do not stop: a task
// asleep in C for a minute, or one that never parks, must not hold the
// exit, and os.exit from any task ends the process with its code.
func TestExitWithBusyTasks(t *testing.T) {
	bin := buildFile(t, sharedCache(t), "exits.aj", nil)
	cases := []struct {
		mode, workers string
		wantOut       string
		wantExit      int
	}{
		// Three tasks hold a worker each; the fourth runs main.
		{mode: "sleep", workers: "4", wantOut: "main returns\n"},
		{mode: "spin", workers: "4", wantOut: "main returns\n"},
		{mode: "code", wantOut: "leaving\n", wantExit: 7},
		{mode: "code", workers: "1", wantOut: "leaving\n", wantExit: 7},
		{mode: "both", wantExit: 9},
		{mode: "none", wantOut: "main returns\n"},
	}
	for _, tc := range cases {
		t.Run(tc.mode+tc.workers, func(t *testing.T) {
			cmd := exec.Command(bin, tc.mode)
			if tc.workers != "" {
				cmd.Env = append(os.Environ(), "ALJUNA_WORKERS="+tc.workers)
			}
			var out strings.Builder
			cmd.Stdout = &out
			start := time.Now()
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			var err error
			select {
			case err = <-done:
			case <-time.After(20 * time.Second):
				cmd.Process.Kill()
				<-done
				t.Fatalf("still running after 20 s: the exit waits for a task that will not stop")
			}
			exit := 0
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				exit = ee.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if exit != tc.wantExit {
				t.Errorf("exit %d, want %d", exit, tc.wantExit)
			}
			if tc.wantOut != "" && out.String() != tc.wantOut {
				t.Errorf("stdout %q, want %q", out.String(), tc.wantOut)
			}
			// The grace given to the other threads is a tenth of a second.
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("took %s to exit", d)
			}
		})
	}
}

// TestExitWritesProfiles: however a program ends, by the return of
// main or by os.exit from a spawned task, with the runtime's threads
// joined first, its CPU profile, its heap profile and its coverage
// profile are written, each once and whole: aljuna prof and aljuna
// cover read them.
func TestExitWritesProfiles(t *testing.T) {
	cache := sharedCache(t)
	plain := buildFile(t, cache, "exits.aj", nil)
	cover := buildFile(t, cache, "exits.aj", nil, "-cover")
	for _, tc := range []struct {
		mode     string
		wantExit int
	}{{"none", 0}, {"code", 7}} {
		dir := t.TempDir()
		cpu, mem := filepath.Join(dir, "cpu.pb"), filepath.Join(dir, "mem.pb")
		cmd := exec.Command(plain, tc.mode)
		cmd.Env = append(os.Environ(), "ALJUNA_CPUPROFILE="+cpu, "ALJUNA_MEMPROFILE="+mem)
		out, err := cmd.CombinedOutput()
		exit := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exit = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		if exit != tc.wantExit {
			t.Errorf("%s: exit %d, want %d\n%s", tc.mode, exit, tc.wantExit, out)
		}
		for _, file := range []string{cpu, mem} {
			if o, err := aljuna(t, cache, nil, "prof", file); err != nil {
				t.Errorf("%s: aljuna prof %s: %v\n%s", tc.mode, filepath.Base(file), err, o)
			}
		}
		covDir := t.TempDir()
		cmd = exec.Command(cover, tc.mode)
		cmd.Env = append(os.Environ(), "ALJUNA_COVERDIR="+covDir)
		out, _ = cmd.CombinedOutput()
		written, err := os.ReadDir(covDir)
		if err != nil || len(written) != 1 {
			t.Errorf("%s: %d coverage profiles written, want 1\n%s", tc.mode, len(written), out)
			continue
		}
		if o, err := aljuna(t, cache, nil, "cover", "-func="+covDir); err != nil || !strings.Contains(o, "main") {
			t.Errorf("%s: aljuna cover -func: %v\n%s", tc.mode, err, o)
		}
	}
}
