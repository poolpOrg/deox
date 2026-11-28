package main

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// TestRandAcrossFork: std/crypto/rand serves small requests from a page of
// the kernel's bytes kept by each thread, and a child of fork must not
// find its parent's bytes there: the two would draw the same keys. The
// kernel empties the page in the child (MADV_WIPEONFORK).
func TestRandAcrossFork(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the page is Linux's; elsewhere arc4random_buf keeps its own")
	}
	bin := buildFile(t, sharedCache(t), "forkrand.dx", nil)
	for i := 0; i < 5; i++ {
		cmd := exec.Command(bin)
		cmd.Env = append(os.Environ(), "DEOX_WORKERS=1")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) != 3 || !strings.HasPrefix(lines[0], "child ") || !strings.HasPrefix(lines[1], "parent ") || lines[2] != "before 16" {
			t.Fatalf("got:\n%s", out)
		}
		child, parent := strings.TrimPrefix(lines[0], "child "), strings.TrimPrefix(lines[1], "parent ")
		if len(child) != 32 || len(parent) != 32 {
			t.Fatalf("got:\n%s", out)
		}
		if child == parent {
			t.Fatalf("parent and child drew the same bytes: %s", child)
		}
	}
}
