package main

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestServerSurvivesDescriptorExhaustion runs testdata/accept.dx under
// a low descriptor limit. The program dials its own HTTP server until
// accept fails for want of a descriptor. The server must report it and
// keep going: answer once descriptors are free again, and still stop
// when its context is cancelled while it is waiting to try again.
func TestServerSurvivesDescriptorExhaustion(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh to lower the descriptor limit with")
	}
	if runtime.GOOS == "windows" {
		// A shell there has ulimit and it limits nothing: sockets are
		// handles of the system's, not descriptors of the C library.
		t.Skip("Windows has no limit on descriptors that a shell can lower")
	}
	bin := buildFile(t, sharedCache(t), "accept.dx", nil)
	run := func(mode string) (stdout, stderr string) {
		t.Helper()
		// exec, so that the limit is the program's and nothing else's.
		cmd := exec.Command("sh", "-c", `ulimit -n 40 && exec "$0" "$1"`, bin, mode)
		var out, errb strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errb
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("%s: %v\nstdout:\n%s\nstderr:\n%s", mode, err, out.String(), errb.String())
			}
		case <-time.After(60 * time.Second):
			cmd.Process.Kill()
			<-done
			t.Fatalf("%s: still running after a minute\nstdout:\n%s\nstderr:\n%s", mode, out.String(), errb.String())
		}
		return out.String(), errb.String()
	}

	stdout, stderr := run("serve")
	if want := "exhausted: true 2\nserver still up\n200 hello\n\n200 hello\n\n200 hello\n\nserver stopped\n"; stdout != want {
		t.Errorf("serve: stdout:\n%s\nwant:\n%s\nstderr:\n%s", stdout, want, stderr)
	}
	// The first pause is 5 ms; net's own test has the doubling.
	if !strings.Contains(stderr, "http: accept: ") || !strings.Contains(stderr, "trying again in 5ms") {
		t.Errorf("serve: the failed accepts are not reported with their pause:\n%s", stderr)
	}

	stdout, stderr = run("stop")
	if want := "exhausted: true 2\nserver stopped, within two seconds: true\n"; stdout != want {
		t.Errorf("stop: stdout:\n%s\nwant:\n%s\nstderr:\n%s", stdout, want, stderr)
	}
}
