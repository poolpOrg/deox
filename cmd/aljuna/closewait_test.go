package main

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestCloseWakesWaiter: a descriptor closed while a task waits on it
// wakes the task with an error, where the kernel would forget the
// descriptor without a word and leave the task parked for ever; and
// the next descriptor to get the number is waited on for its own
// events only.
func TestCloseWakesWaiter(t *testing.T) {
	bin := buildFile(t, sharedCache(t), "closewait.aj", nil)
	const want = "first: error: Bad file descriptor\nsecond: waits\nsecond: read \"y\"\n"
	for _, workers := range []string{"1", "4"} {
		t.Run(workers, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin)
			cmd.Env = append(os.Environ(), "ALJUNA_WORKERS="+workers)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if string(out) != want {
				t.Errorf("got:\n%swant:\n%s", out, want)
			}
		})
	}
}
