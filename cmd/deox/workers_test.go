package main

import (
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// TestWorkersFollowAffinity: a program starts as many workers as it has
// processors to run them on, not as many as the machine has. Held to
// one processor by taskset, as a container's cpuset holds it, it has one
// worker; DEOX_WORKERS still says otherwise.
func TestWorkersFollowAffinity(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the affinity mask is read on Linux")
	}
	taskset, err := exec.LookPath("taskset")
	if err != nil {
		t.Skip("taskset is not installed")
	}
	// A processor this process may run on: the first of its own mask.
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Skip(err)
	}
	m := regexp.MustCompile(`(?m)^Cpus_allowed_list:\s*(\d+)`).FindSubmatch(status)
	if m == nil {
		t.Skip("/proc/self/status has no Cpus_allowed_list")
	}
	cpu := string(m[1])
	bin := buildFile(t, sharedCache(t), "workers.dx", nil)
	workers := regexp.MustCompile(`(?m)^task dump: \d+ tasks?, (\d+) workers?`)
	for _, tc := range []struct{ name, env, want string }{
		{name: "one processor", want: "1"},
		{name: "DEOX_WORKERS", env: "DEOX_WORKERS=3", want: "3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(taskset, "-c", cpu, bin)
			cmd.Env = os.Environ()
			if tc.env != "" {
				cmd.Env = append(cmd.Env, tc.env)
			}
			var stderr strings.Builder
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("%v\n%s", err, stderr.String())
			}
			got := workers.FindStringSubmatch(stderr.String())
			if got == nil || got[1] != tc.want {
				t.Fatalf("held to processor %s, want %s workers, got:\n%s", cpu, tc.want, stderr.String())
			}
		})
	}
}
