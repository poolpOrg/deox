package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestReadiedTaskRuns: a task that wakes another and then computes
// without parking does not keep the woken task waiting when another
// worker has nothing to do. The woken task sits in the waking worker's
// next slot (SPEC §6.1), and an idle worker takes it from there once it
// has waited a moment. In testdata/handoff.aj each waking task computes
// for 300 ms; the woken one reports how late it ran.
func TestReadiedTaskRuns(t *testing.T) {
	bin := buildFile(t, t.TempDir(), "handoff.aj", nil)
	for _, workers := range []string{"2", "3", "8"} {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		cmd := exec.CommandContext(ctx, bin)
		cmd.Env = append(os.Environ(), "ALJUNA_WORKERS="+workers)
		out, err := cmd.Output()
		cancel()
		if err != nil {
			t.Fatalf("workers %s: %v\n%s", workers, err, out)
		}
		var send, spawn, wg int
		if _, err := fmt.Sscanf(string(out), "send %d spawn %d wait_group %d", &send, &spawn, &wg); err != nil {
			t.Fatalf("workers %s: output %q: %v", workers, out, err)
		}
		// Far from the 300 ms of a task that waited for the other to
		// park, and loose enough for a machine that is busy.
		for name, late := range map[string]int{"a channel send": send, "a spawn": spawn, "a WaitGroup": wg} {
			if late > 250 {
				t.Errorf("workers %s: the task woken by %s ran %d ms late", workers, name, late)
			}
		}
	}
}

// TestHandoffStress: a million values pass down chains of tasks that
// compute after every send, at several worker counts. A wake-up lost by
// the scheduler leaves a chain parked and the program hanging.
func TestHandoffStress(t *testing.T) {
	bin := buildFile(t, t.TempDir(), "handoff.aj", nil)
	for _, workers := range []string{"1", "2", "3", "8"} {
		for round := 0; round < 3; round++ {
			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
			cmd := exec.CommandContext(ctx, bin, "stress")
			cmd.Env = append(os.Environ(), "ALJUNA_WORKERS="+workers)
			out, err := cmd.Output()
			cancel()
			if err != nil {
				t.Fatalf("workers %s: %v (a hang is a lost wake-up)\n%s", workers, err, out)
			}
			if got, want := strings.TrimSpace(string(out)), "sum 62499500000"; got != want {
				t.Errorf("workers %s: got %q, want %q", workers, got, want)
			}
		}
	}
}
