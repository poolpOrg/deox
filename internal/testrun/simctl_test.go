package testrun

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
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
// simulated program as $TMPDIR, passes its own standard input on, and
// exits with the program's status. Its EXIT trap never ran while the
// script ended in exec, so every example left a directory behind; and
// as the program runs as the script's child, a TERM or an INT to the
// script (selftests.sh's timeout) must still end the program, which
// would otherwise run on in the simulator, and the script then exits
// 128 and the signal's number, its directory removed. Through a
// stand-in simctl, named by $DEOX_SIMCTL as scripts/test.sh names the
// real one, and a stand-in xcrun on PATH for a run without it; on any
// POSIX host.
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
	// The stand-in reads a line of its input, writes the directory it
	// was given, what it was called with and the line, and leaves a file
	// in the directory. With $STUB_HOLD it then waits, and a TERM ends
	// it, said in the log; else it fails with 3.
	stub := strings.ReplaceAll(`#!/bin/sh
trap 'kill $s 2>/dev/null; echo term >> LOG; exit 143' TERM
IFS= read -r line || line=
printf '%s|%s|%s\n' "$SIMCTL_CHILD_TMPDIR" "$*" "$line" >> LOG
: > "$SIMCTL_CHILD_TMPDIR/left"
if [ -n "${STUB_HOLD:-}" ]; then sleep 30 & s=$!; wait $s; fi
exit 3
`, "LOG", log)
	for _, name := range []string{"simctl", "xcrun"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A mktemp that, given no template, makes its directory somewhere
	// else than $TMPDIR, as macOS's did on the apple job (#2383: in the
	// user's own temporary directory, whatever TMPDIR the test set), and
	// that makes a template's as the host's mktemp does. The script must
	// name its directory under $TMPDIR itself, on every host.
	realMktemp, err := exec.LookPath("mktemp")
	if err != nil {
		t.Skip("no mktemp")
	}
	elsewhere := t.TempDir()
	mktemp := strings.NewReplacer("REAL", realMktemp, "ELSEWHERE", elsewhere).Replace(`#!/bin/sh
for a in "$@"; do
	case $a in
	-*) ;;
	*) exec REAL "$@" ;;
	esac
done
exec REAL -d ELSEWHERE/tmp.XXXXXXXXXX
`)
	if err := os.WriteFile(filepath.Join(bin, "mktemp"), []byte(mktemp), 0o755); err != nil {
		t.Fatal(err)
	}
	env := func(simctl string, extra ...string) []string {
		return append(append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "TMPDIR="+tmp, "DEOX_SIMCTL="+simctl, "DEOX_SIMULATOR="+simctlUDID), extra...)
	}
	// called reads the stand-in's line: the directory, the arguments and
	// the line of input it read.
	called := func(t *testing.T) (dir, args, line string) {
		t.Helper()
		got, err := os.ReadFile(log)
		if err != nil {
			t.Fatalf("the stand-in did not run: %v", err)
		}
		first, _, _ := strings.Cut(string(got), "\n")
		parts := strings.SplitN(first, "|", 3)
		for len(parts) < 3 {
			parts = append(parts, "")
		}
		return parts[0], parts[1], parts[2]
	}
	gone := func(t *testing.T, dir string) {
		t.Helper()
		if dir == "" || !strings.HasPrefix(dir, tmp) {
			t.Errorf("the program's TMPDIR %q is not a directory under %s", dir, tmp)
		} else if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("simctl-run.sh left %s behind (%v)", dir, err)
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
			cmd.Env = env(c.simctl)
			cmd.Stdin = strings.NewReader("typed in\n")
			out, err := cmd.CombinedOutput()
			if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 3 {
				t.Errorf("simctl-run.sh: %v, want the program's exit status 3\n%s", err, out)
			}
			dir, args, line := called(t)
			if args != c.want {
				t.Errorf("the stand-in ran with %q, want %q", args, c.want)
			}
			if line != "typed in" {
				t.Errorf("the stand-in read %q from its input, want the script's %q", line, "typed in")
			}
			gone(t, dir)
		})
	}
	for _, c := range []struct {
		name string
		sig  syscall.Signal
	}{{"TERM", syscall.SIGTERM}, {"INT", syscall.SIGINT}} {
		t.Run(c.name, func(t *testing.T) {
			os.Remove(log)
			cmd := exec.Command("bash", script, "prog")
			cmd.Env = env(filepath.Join(bin, "simctl"), "STUB_HOLD=1")
			cmd.Stdin = strings.NewReader("\n")
			var out strings.Builder
			cmd.Stdout, cmd.Stderr = &out, &out
			// A stand-in left running holds the output open: not for long.
			cmd.WaitDelay = 2 * time.Second
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			// The stand-in has made its file once its line is written.
			deadline := time.Now().Add(10 * time.Second)
			for {
				if got, _ := os.ReadFile(log); strings.Contains(string(got), "|") {
					break
				}
				if time.Now().After(deadline) {
					cmd.Process.Kill()
					cmd.Wait()
					t.Fatalf("the stand-in never started:\n%s", out.String())
				}
				time.Sleep(10 * time.Millisecond)
			}
			start := time.Now()
			if err := cmd.Process.Signal(c.sig); err != nil {
				t.Fatal(err)
			}
			err := cmd.Wait()
			if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 128+int(c.sig) {
				t.Errorf("simctl-run.sh after a %s: %v, want exit status %d\n%s", c.name, err, 128+int(c.sig), out.String())
			}
			if took := time.Since(start); took > 10*time.Second {
				t.Errorf("simctl-run.sh took %v to end after a %s", took, c.name)
			}
			got, _ := os.ReadFile(log)
			if !strings.Contains(string(got), "term\n") {
				t.Errorf("the stand-in was not ended by the %s to the script:\n%s", c.name, got)
			}
			dir, _, _ := called(t)
			gone(t, dir)
		})
	}
}
