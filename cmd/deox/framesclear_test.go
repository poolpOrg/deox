package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestFramesClearProvesRoom: std/internal/frames's clear writes the
// stack under it a word at a time, which nothing checks, and a task's
// stack has no guard between it and the next of its slab (SPEC §6.1),
// so clear proves the room first with frames whose prologues check it
// (#2436, asm's and rename's reviews). On a task's stack of 64 KiB,
// where the 68 KiB would reach into another's, clear_on_a_task panics
// "stack overflow" in those frames, before the first word is written,
// as the one 64 KiB frame clear had did, and the tests that run on the
// main thread's stack pass.
func TestFramesClearProvesRoom(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("builds and runs std/internal/frames's tests")
	}
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skipf("no %s", "cc")
	}
	for _, f := range strings.Fields(os.Getenv("DEOX_CFLAGS")) {
		if strings.HasPrefix(f, "-fsanitize=address") {
			t.Skip("the frames tests return early under ASan")
		}
	}
	std, _ := filepath.Abs("../../std")
	cmd := exec.Command(driver(t), "test", filepath.Join(std, "internal", "frames"))
	cmd.Env = append(os.Environ(), "DEOX_STACK=65536", "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("std/internal/frames passed on 64 KiB task stacks; clear_on_a_task should have run out:\n%s", out)
	}
	s := string(out)
	// The panic is raised in room_below, before clear_deep's first word:
	// nothing under the task's stack was written.
	if !regexp.MustCompile(`FAIL clear_on_a_task[^\n]*\n\s*panic: stack overflow\n\s*at main\.room_below\n`).MatchString(s) {
		t.Errorf("clear_on_a_task did not panic with a stack overflow in room_below, before any write, on a 64 KiB task stack:\n%s", s)
	}
	if !strings.Contains(s, "ok   clear_zeroes_what_the_read_covers") {
		t.Errorf("clear on the main thread's stack failed with small task stacks:\n%s", s)
	}
}
