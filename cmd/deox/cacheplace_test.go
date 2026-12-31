package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestCacheEntryStaysUnderAnArchiver builds one library twice at once
// into one empty cache, so that both builds miss the runtime's entry and
// both compile it, and has the second put its object into the cache
// while the first build's archiver holds the entry the first put there
// (#2415). Stand-ins order it: the first build's compiler waits for the
// second's to have started on the runtime, and the second's, its object
// written, waits for the first's archiver to have its inputs before the
// driver places it; the first's archiver then waits for the second build
// to end. Every input the archiver was given must be the same file after
// as before. A second object renamed over the first changed the file
// under ar, which opens a member and then takes its size from the name:
// with -g the two differ, by the build directories they name, and a
// shorter second one cut the first one's copy short in an archive ar
// said it had written ("file too short" at the host's link, on main's
// ThreadSanitizer row of TestLibInitCallsBack).
func TestCacheEntryStaysUnderAnArchiver(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are shell scripts")
	}
	realCC, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no cc")
	}
	realAR, err := exec.LookPath("ar")
	if err != nil {
		t.Skip("no ar")
	}
	deox := driver(t)
	std, _ := filepath.Abs("../../std")
	pkg, _ := filepath.Abs("testdata/carchive/greet")
	r := t.TempDir()
	// wait FILE: until FILE is there, for a minute at most, after which
	// the ordering is lost and the check below says so.
	wait := `wait() { n=0; while [ ! -e "$1" ] && [ $n -lt 1200 ]; do sleep 0.05; n=$((n+1)); done; }` + "\n"
	cc := filepath.Join(r, "cc")
	ccText := "#!/bin/sh\n" + wait + `case " $* " in
*"/deox.c "*)
	if [ "$DX_ROLE" = first ]; then
		wait "$DX_R/second-compiles"
	else
		: > "$DX_R/second-compiles"
		"$DX_CC" "$@" || exit
		wait "$DX_R/first-archives"
		exit 0
	fi
	;;
esac
exec "$DX_CC" "$@"
`
	ar := filepath.Join(r, "ar")
	arText := "#!/bin/sh\n" + wait + `for f in "$@"; do case "$f" in *.o) ls -i "$f";; esac; done > "$DX_R/before"
: > "$DX_R/first-archives"
wait "$DX_R/second-done"
for f in "$@"; do case "$f" in *.o) ls -i "$f";; esac; done > "$DX_R/after"
exec "$DX_AR" "$@"
`
	for name, text := range map[string]string{cc: ccText, ar: arText} {
		if err := os.WriteFile(name, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cache := filepath.Join(r, "cache")
	build := func(role string) *exec.Cmd {
		dir := filepath.Join(r, role)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(deox, "build", "-buildmode=c-archive", "-backend=c", "-o", filepath.Join(dir, "libgreet.a"), pkg)
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "CC="+cc, "DX_CC="+realCC, "DX_AR="+realAR, "DX_R="+r, "DX_ROLE="+role, "TMPDIR="+dir)
		if role == "first" {
			cmd.Env = append(cmd.Env, "AR="+ar)
		}
		return cmd
	}
	first, second := build("first"), build("second")
	var firstOut, secondOut strings.Builder
	first.Stdout, first.Stderr = &firstOut, &firstOut
	second.Stdout, second.Stderr = &secondOut, &secondOut
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	secondErr := second.Run()
	os.WriteFile(filepath.Join(r, "second-done"), nil, 0o644)
	firstErr := first.Wait()
	if secondErr != nil || firstErr != nil {
		t.Fatalf("the second build: %v\n%s\nthe first: %v\n%s", secondErr, secondOut.String(), firstErr, firstOut.String())
	}
	for _, mark := range []string{"second-compiles", "first-archives"} {
		if _, err := os.Stat(filepath.Join(r, mark)); err != nil {
			t.Fatalf("the builds did not meet at %s: the runtime was not compiled by both", mark)
		}
	}
	before, _ := os.ReadFile(filepath.Join(r, "before"))
	after, _ := os.ReadFile(filepath.Join(r, "after"))
	if !strings.Contains(string(before), filepath.Join(cache, "rt")) {
		t.Fatalf("the archiver was not given the runtime's cache entry:\n%s", before)
	}
	if string(before) != string(after) {
		t.Errorf("a cache entry was replaced while the archiver held it; before the second build placed its objects:\n%s\nafter:\n%s", before, after)
	}
}
