package testrun

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// simctlUDID is the stand-in simulator's.
const simctlUDID = "0F1E2D3C-4B5A-6978-8796-A5B4C3D2E1F0"

// simctlProbe is TestSimctlOnce's child, in a process of its own: two
// packages' simulators are set up, as two packages of one deox test run
// are, and their batch commands printed, or their refusals: a refusal
// is found once too, and the second package is told it again.
func simctlProbe(t *testing.T) {
	for i := 0; i < 2; i++ {
		s := &simulator{}
		if err := s.setup("/bin/true", t.TempDir()); err != nil {
			os.Stdout.WriteString("refused: " + err.Error() + "\n")
			continue
		}
		argv, _, _ := s.batch()
		os.Stdout.WriteString("argv: " + strings.Join(argv[:3], " ") + "\n")
		s.cleanup()
	}
}

// TestSimctlOnce: the simulator runner finds simctl and the booted
// device once a process, not once a package (#2203), and takes both
// from $DEOX_SIMCTL and $DEOX_SIMULATOR when a run found them itself,
// as scripts/test.sh's ios-simulator job does for all its packages.
// Through a stand-in xcrun and simctl that log their calls, on any
// POSIX host: what each case launches for two packages, and what a
// spawn names.
func TestSimctlOnce(t *testing.T) {
	if os.Getenv("DEOX_SIMCTL_PROBE") != "" {
		simctlProbe(t)
		return
	}
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are shell scripts")
	}
	type want struct {
		xcrun, lists int
		device       string
	}
	cases := []struct {
		name          string
		simctl, udid  bool
		booted        bool
		want          want
		setupRefusing string
	}{
		{"found by xcrun", false, false, true, want{xcrun: 1, lists: 1, device: "booted"}, ""},
		{"DEOX_SIMCTL given", true, false, true, want{xcrun: 0, lists: 1, device: "booted"}, ""},
		{"both given", true, true, true, want{xcrun: 0, lists: 0, device: simctlUDID}, ""},
		{"none booted", false, false, false, want{xcrun: 1, lists: 1}, "run in a booted simulator, and none is"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "calls")
			simctl := filepath.Join(dir, "simctl")
			booted := ""
			if c.booted {
				booted = "    iPhone 16 (" + simctlUDID + ") (Booted)"
			}
			write := func(p, script string) {
				if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			write(simctl, "#!/bin/sh\necho \"simctl $*\" >> '"+log+"'\nif [ \"$1\" = list ]; then echo '== Devices =='; echo '"+booted+"'; fi\n")
			write(filepath.Join(dir, "xcrun"), "#!/bin/sh\necho \"xcrun $*\" >> '"+log+"'\nif [ \"$1\" = --find ]; then echo '"+simctl+"'; exit 0; fi\nif [ \"$1\" = simctl ]; then shift; exec '"+simctl+"' \"$@\"; fi\nexit 1\n")
			cmd := exec.Command(os.Args[0], "-test.run=^TestSimctlOnce$")
			env := []string{"DEOX_SIMCTL_PROBE=1", "PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")}
			for _, e := range os.Environ() {
				if !strings.HasPrefix(e, "PATH=") && !strings.HasPrefix(e, "DEOX_SIMCTL=") && !strings.HasPrefix(e, "DEOX_SIMULATOR=") {
					env = append(env, e)
				}
			}
			if c.simctl {
				env = append(env, "DEOX_SIMCTL="+simctl)
			}
			if c.udid {
				env = append(env, "DEOX_SIMULATOR="+simctlUDID)
			}
			cmd.Env = env
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("the probe: %v\n%s", err, out)
			}
			calls, _ := os.ReadFile(log)
			xcruns, lists := 0, 0
			for _, l := range strings.Split(string(calls), "\n") {
				if strings.HasPrefix(l, "xcrun ") {
					xcruns++
				}
				if strings.HasPrefix(l, "simctl list ") {
					lists++
				}
			}
			if xcruns != c.want.xcrun || lists != c.want.lists {
				t.Errorf("two packages launched xcrun %d times and simctl list %d, want %d and %d:\n%s", xcruns, lists, c.want.xcrun, c.want.lists, calls)
			}
			if c.setupRefusing != "" {
				if n := strings.Count(string(out), "refused: "); n != 2 || !strings.Contains(string(out), c.setupRefusing) {
					t.Errorf("both packages' setups should refuse, saying %q, from the one look:\n%s", c.setupRefusing, out)
				}
				return
			}
			wantArgv := "argv: " + simctl + " spawn " + c.want.device
			if n := strings.Count(string(out), wantArgv+"\n"); n != 2 {
				t.Errorf("both batches should start with %q:\n%s", wantArgv, out)
			}
		})
	}
}

// TestSimctlRunCleans: scripts/simctl-run.sh, which the ios job runs
// each example through, removes the temporary directory it gives the
// simulated program as $TMPDIR, and exits with the program's status.
// Its EXIT trap never ran while the script ended in exec, so every
// example left a directory behind. Through a stand-in simctl, named by
// $DEOX_SIMCTL as scripts/test.sh names the real one, and a stand-in
// xcrun on PATH for a run without it; on any POSIX host.
func TestSimctlRunCleans(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script and a stand-in simctl")
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "scripts", "simctl-run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	bin, tmp := t.TempDir(), t.TempDir()
	log := filepath.Join(bin, "log")
	// The stand-in writes what it was called with and the directory it
	// was given, leaves a file in it, and fails with 3.
	stub := "#!/bin/sh\nprintf '%s|%s\\n' \"$SIMCTL_CHILD_TMPDIR\" \"$*\" >> " + log + "\n: > \"$SIMCTL_CHILD_TMPDIR/left\"\nexit 3\n"
	for _, name := range []string{"simctl", "xcrun"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, simctl, want string
	}{
		{"DEOX_SIMCTL", filepath.Join(bin, "simctl"), "spawn " + simctlUDID + " prog a b"},
		{"xcrun", "", "simctl spawn booted prog a b"},
	} {
		t.Run(c.name, func(t *testing.T) {
			os.Remove(log)
			cmd := exec.Command("bash", script, "prog", "a", "b")
			cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "TMPDIR="+tmp, "DEOX_SIMCTL="+c.simctl, "DEOX_SIMULATOR="+simctlUDID)
			out, err := cmd.CombinedOutput()
			if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 3 {
				t.Errorf("simctl-run.sh: %v, want the program's exit status 3\n%s", err, out)
			}
			got, err := os.ReadFile(log)
			if err != nil {
				t.Fatalf("the stand-in did not run: %v\n%s", err, out)
			}
			dir, args, _ := strings.Cut(strings.TrimSpace(string(got)), "|")
			if args != c.want {
				t.Errorf("the stand-in ran with %q, want %q", args, c.want)
			}
			if dir == "" || !strings.HasPrefix(dir, tmp) {
				t.Errorf("the program's TMPDIR %q is not a directory under %s", dir, tmp)
			} else if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Errorf("simctl-run.sh left %s behind (%v)", dir, err)
			}
		})
	}
}
