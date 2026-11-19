package main

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestExitWithBusyTasks: the runtime stops and joins its threads when
// the program ends, and gives up on those that do not stop: a task
// asleep in C for a minute, or one that never parks, must not hold the
// exit, and os.exit from any task ends the process with its code.
func TestExitWithBusyTasks(t *testing.T) {
	bin := buildFile(t, t.TempDir(), "exits.aj", nil)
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
