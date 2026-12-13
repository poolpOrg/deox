package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestCmdLiteralArguments runs process.command("printf ... {x}") with arguments that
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
		`sh: echo {x} 'y' \ "z"`,
		"sh: select {a b}",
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

// TestCmdShellWarning: deox check and deox run print the warning of an
// interpolation into sh -c as FILE:LINE:COL: warning: ..., and neither
// fails for it.
func TestCmdShellWarning(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := "import \"os/process\"\n\nfn main() -> Result[(), Error] {\n    let x = \"true\"\n    process.command(\"sh -c {x}\").run()?\n    return Ok\n}\n"
	if err := os.WriteFile(dir+"/lint.dx", []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	const want = "lint.dx:5:28: warning: {x}: sh -c runs this argument as a script"
	for _, args := range [][]string{{"check", "lint.dx"}, {"run", "lint.dx"}} {
		out, errs, code := cli(t, cache, dir, "", args...)
		if code != 0 || !strings.Contains(errs, want) {
			t.Errorf("deox %v: exit %d\n%s%s", args, code, out, errs)
		}
	}
}
