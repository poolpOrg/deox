package main

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestMakingReentrant holds what a producer that reaches its own
// response from inside next does (std/net/http's Making, whose lock is
// not re-entrant): its task waits on itself, and where nothing else can
// wake a task the runtime reports the deadlock, as TestDeadlock's do,
// instead of hanging. Under both backends.
func TestMakingReentrant(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("as TestDeadlock")
	}
	t.Parallel()
	backends := []string{"-backend=c"}
	if _, err := exec.LookPath("clang"); err == nil {
		backends = append(backends, "-backend=llvm")
	}
	cache := sharedCache(t)
	for _, backend := range backends {
		t.Run(strings.TrimPrefix(backend, "-backend="), func(t *testing.T) {
			bin := buildFile(t, cache, "making_reentrant.dx", nil, backend)
			cmd := exec.Command(bin)
			done := time.AfterFunc(20*time.Second, func() { cmd.Process.Kill() })
			defer done.Stop()
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), deadlockReport) {
				t.Errorf("a producer that asks its own response for its trailers inside next: not reported as a deadlock: %v\n%s", err, out)
			}
			if strings.Contains(string(out), "not reached") {
				t.Errorf("the producer's call came back:\n%s", out)
			}
		})
	}
}
