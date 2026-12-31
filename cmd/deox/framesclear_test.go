package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/framesplit"
)

// TestFramesClearProvesRoom: std/internal/frames's clear writes the
// stack under it a word at a time, 68 KiB deep, which nothing checks,
// and a task's stack has no guard between it and the next of its slab
// (SPEC §6.1), so clear proves the room first with a frame whose
// prologue checks it (#2436, asm's and rename's reviews). With
// DEOX_FRAMES_ROOM=1, clear_without_the_room calls clear on a task with
// less than 4 KiB left above the margin, where the words would end
// under the stack's limit, and it must panic "stack overflow" in room,
// before the first word is written; the other tests pass.
func TestFramesClearProvesRoom(t *testing.T) {
	t.Parallel()
	std, _ := filepath.Abs("../../std")
	roomCoversItsWrites(t, std)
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
	cmd := exec.Command(driver(t), "test", filepath.Join(std, "internal", "frames"))
	cmd.Env = append(os.Environ(), "DEOX_FRAMES_ROOM=1", "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std)
	out, err := cmd.CombinedOutput()
	s := string(out)
	if err == nil {
		t.Fatalf("std/internal/frames passed with DEOX_FRAMES_ROOM=1; clear_without_the_room should have run out:\n%s", s)
	}
	if !regexp.MustCompile(`FAIL clear_without_the_room[^\n]*\n\s*panic: stack overflow\n\s*at main\.room\n`).MatchString(s) {
		t.Errorf("clear_without_the_room did not panic with a stack overflow in room, before any write:\n%s", s)
	}
	for _, ok := range []string{"clear_zeroes_what_the_read_covers", "clear_on_a_task"} {
		if !strings.Contains(s, "ok   "+ok+" ") {
			t.Errorf("%s failed beside it:\n%s", ok, s)
		}
	}
}

// roomCoversItsWrites, which TestFramesClearProvesRoom runs first, ties
// clear's proof of room, in the std tree std, to the margin it rests on: room's prologue check proves the hosted margin
// under room's frame, which is at least its array, and that must reach
// past the deepest word clear_deep writes, with 4 KiB for the frames'
// own slots; and room's frame in a fast build, about twice its array,
// must be within half the margin, or the frame is split and its check
// is the wrapper's. A smaller margin, a smaller room or a deeper write
// fails here, not silently in a task's stack (#2449, the leader's
// review).
func roomCoversItsWrites(t *testing.T, std string) {
	t.Helper()
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	find := func(what, text string, re *regexp.Regexp) int {
		m := re.FindStringSubmatch(text)
		if m == nil {
			t.Fatalf("%s: %s not found", what, re)
		}
		n, _ := strconv.Atoi(m[1])
		return n
	}
	frames := read(filepath.Join(std, "internal", "frames", "frames.dx"))
	h := read(filepath.Join(filepath.Dir(std), "internal", "cgen", "runtime", "deox.h"))
	margin := find("deox.h", h, regexp.MustCompile(`(?m)^#define DX_STACK_MARGIN \((\d+) \* 1024\)$`)) * 1024
	if margin != framesplit.HostedMargin {
		t.Fatalf("deox.h's DX_STACK_MARGIN is %d, framesplit.HostedMargin %d", margin, framesplit.HostedMargin)
	}
	room := find("room", frames, regexp.MustCompile(`fn room\(\) \{\s*let mut a = \[(\d+)\]u8\{\}`))
	deep := find("clear_deep", frames, regexp.MustCompile(`let low = at - (\d+)\n`))
	if room+margin < deep+4096 {
		t.Errorf("room proves %d bytes under its frame's top (its %d-byte array and the %d margin), short of clear_deep's %d and 4 KiB", room+margin, room, margin, deep)
	}
	if 2*room+1024 > margin/2 {
		t.Errorf("room's frame in a fast build, some %d bytes, is over half the margin (%d): it would be split", 2*room+1024, margin/2)
	}
}
