package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestCmdLiteralArguments runs cmd"printf ... {x}" with arguments that
// a shell would split, expand or run: each reaches printf as one
// argument, as it is, under both backends.
func TestCmdLiteralArguments(t *testing.T) {
	t.Parallel()
	backends := [][]string{nil}
	if _, err := exec.LookPath("clang"); err == nil {
		backends = append(backends, []string{"-backend=llvm"})
	}
	hostile := []string{"a b; rm -rf / && echo pwned", "-n", `it's "q" \ $HOME`, "", "*", "$(id) `id` | x > y"}
	want := strings.Join([]string{
		"<a b; rm -rf / && echo pwned>",
		"<--opt=a b; rm -rf / && echo pwned>",
		"<-n>", `<it's "q" \ $HOME>`, "<>", "<*>", "<$(id) `id` | x > y>",
		"[A B; RM -RF / && ECHO PWNED]",
		"a b; rm -rf / && echo pwned",
		"sh exited with status 3",
		"sh exited with status 3: nope",
		"",
	}, "\n")
	for _, flags := range backends {
		bin := buildFile(t, sharedCache(t), "cmdlit.dx", nil, flags...)
		cmd := exec.Command(bin, hostile...)
		cmd.Env = append(os.Environ(), "TMPDIR="+t.TempDir())
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("%v %v: %v\n%s%s", flags, hostile, err, stdout.String(), stderr.String())
		}
		if stdout.String() != want {
			t.Errorf("%v: stdout\n%s\nwant\n%s", flags, stdout.String(), want)
		}
		// The standard error of a stage not redirected reaches this
		// program's own, and its end is kept for the error.
		if stderr.String() != "nope\n" {
			t.Errorf("%v: stderr %q, want %q", flags, stderr.String(), "nope\n")
		}
	}
}
