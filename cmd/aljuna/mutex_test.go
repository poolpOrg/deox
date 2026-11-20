package main

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestMutexBarges: a Mutex that is released is free, not handed to the
// task that waits for it. With one worker the releasing task runs on
// and takes the lock again before the waiter it woke has run; under a
// lock that is handed over it would park behind that waiter, and with
// it everyone else who wants the lock (SPEC §6.3).
func TestMutexBarges(t *testing.T) {
	bin := buildFile(t, sharedCache(t), "barge.aj", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = append(os.Environ(), "ALJUNA_WORKERS=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got, want := string(out), "first, first again, second\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
