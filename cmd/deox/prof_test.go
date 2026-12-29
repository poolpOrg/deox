// The profiler and the task dump are driven by signals (SIGPROF,
// SIGQUIT, SIGUSR1), which Windows has not: these tests are for the
// systems that have them.

//go:build unix

package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/prof"
)

// profBuild is testdata/prof.dx built one way.
type profBuild struct {
	name string
	bin  string
	// frames says the build keeps frame pointers, so a sample holds the
	// whole stack; otherwise only the innermost function and the task's
	// entry are known.
	frames bool
	// llvm says the functions are the LLVM backend's: named as the C
	// backend names them, and inlined into their callers more often
	// than not.
	llvm bool
	// inlined says a function of the main package called from one
	// place may have been inlined there, and its time or its bytes
	// are under its caller: a release build of either backend. A
	// -profile or -g build keeps every function a frame of its own.
	inlined bool
}

var (
	profOnce   sync.Once
	profBuilds []profBuild
	profErr    string
)

// buildProf builds testdata/prof.dx under both backends, release,
// profile-capable and debug, once for all the tests.
func buildProf(t *testing.T) []profBuild {
	t.Helper()
	drv, cache := driver(t), sharedCache(t)
	profOnce.Do(func() {
		src, err := filepath.Abs("testdata/prof.dx")
		if err != nil {
			profErr = err.Error()
			return
		}
		std, err := filepath.Abs("../../std")
		if err != nil {
			profErr = err.Error()
			return
		}
		dir, err := os.MkdirTemp("", "deox-prof-")
		if err != nil {
			profErr = err.Error()
			return
		}
		builds := []struct {
			profBuild
			flags []string
		}{
			{profBuild{name: "release", inlined: true}, nil},
			{profBuild{name: "profile", frames: true}, []string{"-profile"}},
			{profBuild{name: "debug", frames: true}, []string{"-g"}},
		}
		if _, err := llvmClang(); err == nil || os.Getenv("DEOX_CLANG") != "" {
			builds = append(builds, struct {
				profBuild
				flags []string
			}{profBuild{name: "llvm", llvm: true, inlined: true}, []string{"-backend=llvm"}}, struct {
				profBuild
				flags []string
			}{profBuild{name: "llvm-profile", llvm: true, inlined: true, frames: true}, []string{"-backend=llvm", "-profile"}})
		}
		for _, b := range builds {
			b.bin = filepath.Join(dir, b.name)
			// -O: what the profiles are checked against is the
			// optimised program's inlining, whatever $DEOX_MODE is.
			args := append([]string{"build", "-O"}, b.flags...)
			args = append(args, "-o", b.bin, src)
			cmd := exec.Command(drv, args...)
			cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std)
			if out, err := cmd.CombinedOutput(); err != nil {
				profErr = fmt.Sprintf("deox %s: %v\n%s", strings.Join(args, " "), err, out)
				return
			}
			profBuilds = append(profBuilds, b.profBuild)
		}
	})
	if profErr != "" {
		t.Fatal(profErr)
	}
	return profBuilds
}

// fn is the name a function of prof.dx has in a profile of the build:
// the same under both backends.
func (b profBuild) fn(name string) string {
	return "main." + name
}

// profEnv is the environment of a profiled run: none of the profiler's
// variables but those given, whatever the test itself was run with.
func profEnv(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "DEOX_CPUPROFILE") && !strings.HasPrefix(kv, "DEOX_MEMPROFILE") && !strings.HasPrefix(kv, "DEOX_TASKDUMP") {
			env = append(env, kv)
		}
	}
	return append(env, extra...)
}

// runProf runs the program and returns what it printed.
func runProf(t *testing.T, b profBuild, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command(b.bin, args...)
	cmd.Env = profEnv(env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s %v: %v\n%s", b.name, args, err, errb.String())
	}
	if errb.Len() > 0 {
		t.Fatalf("%s %v wrote to stderr:\n%s", b.name, args, errb.String())
	}
	return out.String()
}

// cpuProfile runs the program under DEOX_CPUPROFILE and returns the
// profile. A run that used CPU time and got no sample at all skips the
// test: the system does not deliver profiling timers (some sandboxes
// and emulators do not).
func cpuProfile(t *testing.T, b profBuild, env []string, args ...string) (*prof.Profile, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cpu.prof")
	runProf(t, b, append([]string{"DEOX_CPUPROFILE=" + path, "DEOX_CPUPROFILE_HZ=250"}, env...), args...)
	p, err := prof.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v", b.name, err)
	}
	if len(p.SampleTypes) != 2 || p.SampleTypes[1] != (prof.ValueType{Type: "cpu", Unit: "nanoseconds"}) {
		t.Fatalf("%s: sample types %v, want samples/count and cpu/nanoseconds", b.name, p.SampleTypes)
	}
	return p, path
}

// cum is the cumulative value of a function, zero when it is not in
// the profile.
func cum(p *prof.Profile, index int, name string) int64 {
	for _, e := range p.Top(index) {
		if e.Func == name {
			return e.Cum
		}
	}
	return 0
}

func skipUnsampled(t *testing.T, p *prof.Profile) {
	t.Helper()
	if p.Total(1) == 0 {
		t.Skip("a CPU-bound run got no profiling signal: this system does not deliver the timers (timer_create with SIGEV_THREAD_ID, setitimer) a sampling profiler needs")
	}
}

// goPprof runs `go tool pprof` on a profile, or returns false when the
// tool cannot be run here.
func goPprof(t *testing.T, args ...string) (string, bool) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		return "", false
	}
	cmd := exec.Command("go", append([]string{"tool", "pprof"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "no such tool") {
			return "", false
		}
		t.Fatalf("go tool pprof %v: %v\n%s", args, err, out)
	}
	return string(out), true
}

// TestCPUProfileHotFunction profiles a program that spends its time in
// one function and checks that the profile says so: spin is the top
// entry with most of the samples, under every build; with frame
// pointers the callers are there too; and `go tool pprof` reads the
// file and finds the same name.
func TestCPUProfileHotFunction(t *testing.T) {
	slow(t, "samples a busy program under every build")
	for _, b := range buildProf(t) {
		t.Run(b.name, func(t *testing.T) {
			p, path := cpuProfile(t, b, nil, "hot", "40")
			skipUnsampled(t, p)
			total := p.Total(1)
			top := p.Top(1)
			hot := b.fn("spin")
			if b.name != "debug" && top[0].Func == b.fn("work") {
				// spin is a leaf without a stack check, and either C
				// compiler inlines it into its only caller.
				hot = b.fn("work")
			}
			if b.inlined && top[0].Func == b.fn("main") {
				// And work into main, its only caller, in a release build.
				hot = b.fn("main")
			}
			if b.name == "debug" {
				// Unoptimised, the arithmetic of spin is calls to the
				// runtime's checked operations: the time is under spin,
				// not in it.
				if c := cum(p, 1, hot); c*10 < total*8 {
					t.Fatalf("%s has %d of %d ns cumulative, want at least 80%%", hot, c, total)
				}
			} else if top[0].Func != hot || top[0].Flat*10 < total*8 {
				var s strings.Builder
				p.WriteTop(&s, 1, 10)
				t.Fatalf("the top entry is %s with %d of %d ns, want %s with at least 80%%:\n%s", top[0].Func, top[0].Flat, total, hot, s.String())
			}
			if b.frames {
				for _, caller := range []string{b.fn("work"), b.fn("main"), "dx_task_entry"} {
					if c := cum(p, 1, caller); c*10 < total*8 {
						var s strings.Builder
						p.WriteTree(&s, 1, 0)
						t.Errorf("%s has %d of %d ns cumulative, want at least 80%%: the stack was not walked\n%s", caller, c, total, s.String())
					}
				}
			}
			if p.Period != 4000000 || p.PeriodType.Type != "cpu" {
				t.Errorf("period %d %v, want 4ms of cpu at 250 Hz", p.Period, p.PeriodType)
			}
			if out, ok := goPprof(t, "-top", path); ok {
				if !strings.Contains(out, hot) || !strings.Contains(out, "Type: cpu") {
					t.Errorf("go tool pprof -top does not show %s:\n%s", hot, out)
				}
				raw, _ := goPprof(t, "-raw", path)
				if !strings.Contains(raw, "samples/count cpu/nanoseconds") || !strings.Contains(raw, hot) {
					t.Errorf("go tool pprof -raw does not show the sample types and %s:\n%s", hot, raw)
				}
			}
		})
	}
}

// TestCPUProfileDebugLines checks that a profile of a debug build
// carries files and lines: the hot function's frames are in prof.dx.
func TestCPUProfileDebugLines(t *testing.T) {
	slow(t, "samples a busy program")
	for _, b := range buildProf(t) {
		if b.name != "debug" {
			continue
		}
		p, _ := cpuProfile(t, b, nil, "hot", "20")
		skipUnsampled(t, p)
		found := false
		for _, s := range p.Samples {
			for _, f := range s.Stack {
				if f.Func == "main.spin" && strings.HasSuffix(f.File, "prof.dx") && f.Line >= 12 && f.Line <= 18 {
					found = true
				}
			}
		}
		if !found {
			t.Error("no frame of main.spin names prof.dx and a line of the function")
		}
	}
}

// TestCPUProfileTasks profiles two tasks burning CPU on two workers
// beside four tasks waiting on a channel and one asleep: each burner
// has a fair share, and the waiting ones none to speak of.
func TestCPUProfileTasks(t *testing.T) {
	slow(t, "samples busy tasks under every build")
	for _, b := range buildProf(t) {
		t.Run(b.name, func(t *testing.T) {
			n := "40000000"
			if b.name == "debug" {
				n = "10000000"
			}
			for _, timer := range []string{"thread", "process"} {
				p, _ := cpuProfile(t, b, []string{"DEOX_WORKERS=4", "DEOX_CPUPROFILE_TIMER=" + timer}, "tasks", n)
				skipUnsampled(t, p)
				total := p.Total(1)
				var s strings.Builder
				p.WriteTop(&s, 1, 12)
				for _, pair := range [][2]string{{"burn_a", "run_a"}, {"burn_b", "run_b"}} {
					c := cum(p, 1, b.fn(pair[0]))
					if c == 0 {
						c = cum(p, 1, b.fn(pair[1])) // inlined into its caller
					}
					// Two tasks on two workers share the time evenly on an
					// idle machine; a shared runner has run one of them
					// for 93% of the window. That both were sampled is
					// what the profile owes; how the machine split its
					// time between them is not the profiler's.
					if c == 0 {
						t.Errorf("%s timer: %s has none of the %d ns sampled (%d):\n%s", timer, pair[0], total, c, s.String())
					}
				}
				// A waiting task used CPU only on its way to waiting: one
				// sample could catch that, more could not.
				for _, name := range []string{"waiter", "napper"} {
					if c := cum(p, 1, b.fn(name)); c > 2*p.Period {
						t.Errorf("%s timer: the blocked task %s has %d ns of samples:\n%s", timer, name, c, s.String())
					}
				}
			}
		})
	}
}

// TestCPUProfileBlocked profiles a program that only waits, on channels
// and on the clock, for 400 ms: next to no samples, and none in the
// tasks that waited.
func TestCPUProfileBlocked(t *testing.T) {
	for _, b := range buildProf(t) {
		t.Run(b.name, func(t *testing.T) {
			p, _ := cpuProfile(t, b, nil, "blocked")
			if p.DurationNanos < 300e6 {
				t.Errorf("duration %d ns, want the 400 ms the program slept", p.DurationNanos)
			}
			if total := p.Total(1); total > 100e6 {
				var s strings.Builder
				p.WriteTop(&s, 1, 12)
				t.Errorf("%d ns of samples in a program that waits:\n%s", total, s.String())
			}
			for _, name := range []string{"waiter", "napper"} {
				if c := cum(p, 1, b.fn(name)); c > 2*p.Period {
					t.Errorf("the blocked task %s has %d ns of samples", name, c)
				}
			}
		})
	}
}

// TestCPUProfileForeign profiles libc's qsort calling back into the
// program: the time is under the function that called qsort, in a
// frame that says it was foreign code, with the callback in it.
func TestCPUProfileForeign(t *testing.T) {
	slow(t, "samples a sort in libc under every build")
	for _, b := range buildProf(t) {
		t.Run(b.name, func(t *testing.T) {
			p, _ := cpuProfile(t, b, nil, "foreign", "1500")
			skipUnsampled(t, p)
			total := p.Total(1)
			var s strings.Builder
			p.WriteTree(&s, 1, 0)
			if c := cum(p, 1, "runtime.foreign"); c*10 < total*3 {
				t.Errorf("runtime.foreign has %d of %d ns, want most of a program that sorts in libc:\n%s", c, total, s.String())
			}
			callback := cum(p, 1, "<callback by_value>") + cum(p, 1, b.fn("by_value"))
			if callback == 0 {
				t.Errorf("the callback by_value is not in the profile:\n%s", s.String())
			}
			if b.frames {
				if c := cum(p, 1, b.fn("sort_rounds")); c*10 < total*8 {
					t.Errorf("sort_rounds has %d of %d ns cumulative: the foreign frames are not under their caller\n%s", c, total, s.String())
				}
			}
		})
	}
}

// TestCPUProfileWindow checks runtime.start_cpu_profile and
// stop_cpu_profile: the profile covers what ran between them and not
// what ran after, and a second start while one runs is an error.
func TestCPUProfileWindow(t *testing.T) {
	slow(t, "samples a busy program")
	for _, b := range buildProf(t) {
		if b.name != "release" && b.name != "llvm-profile" {
			continue
		}
		t.Run(b.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "window.prof")
			out := runProf(t, b, nil, "window", "40", path)
			if out != "second start refused true true\n" {
				t.Fatalf("printed %q", out)
			}
			p, err := prof.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			skipUnsampled(t, p)
			total := p.Total(1)
			inside := cum(p, 1, b.fn("spin")) + cum(p, 1, b.fn("work"))
			if b.inlined && inside == 0 {
				inside = cum(p, 1, b.fn("window")) // all of it inlined
			}
			if inside*10 < total*8 {
				t.Errorf("spin and work have %d of %d ns, want nearly all", inside, total)
			}
			if c := cum(p, 1, b.fn("after")); c > 2*p.Period {
				t.Errorf("after, which ran once the profile was stopped, has %d ns", c)
			}
		})
	}
}

// TestHeapProfile checks the heap profile of a program with one
// dominant site that keeps its memory and one that lets it go: a
// snapshot taken while the memory is held says where the memory in use
// came from and about how much it is; the profile written at exit says
// what was allocated in all, and that nothing is left.
func TestHeapProfile(t *testing.T) {
	for _, b := range buildProf(t) {
		t.Run(b.name, func(t *testing.T) {
			dir := t.TempDir()
			snap, exit := filepath.Join(dir, "snap.prof"), filepath.Join(dir, "exit.prof")
			// One allocation in every 512 bytes is sampled, at random.
			// At one in 8192 the 4000 boxes of forty bytes were counted
			// from some twenty samples, and the count of objects in
			// use, about 8000, came out anywhere from 6000 to 10500
			// (300 runs: standard deviation 850), below the 6000 this
			// test allows once in a hundred runs of a build. At one in
			// 512 it is 7300 to 8650 (deviation 200): the same bounds,
			// nine deviations away instead of two.
			out := runProf(t, b, []string{"DEOX_MEMPROFILE=" + exit, "DEOX_MEMPROFILE_RATE=512"}, "heap", snap)
			if out != "written 4000 8000000\n" {
				t.Fatalf("printed %q", out)
			}
			p, err := prof.ReadFile(snap)
			if err != nil {
				t.Fatal(err)
			}
			if p.DefaultType != "inuse_space" {
				t.Errorf("the snapshot's default sample type is %q, want inuse_space", p.DefaultType)
			}
			inuse, err := p.SampleIndex("inuse_space")
			if err != nil {
				t.Fatal(err)
			}
			keep, churn := b.fn("keep"), b.fn("churn")
			if b.inlined && cum(p, inuse, keep) == 0 {
				keep, churn = b.fn("heap"), b.fn("heap") // both inlined into heap
			}
			total := p.Total(inuse)
			var s strings.Builder
			p.WriteTop(&s, inuse, 12)
			// 4000 strings of 1000 bytes, their headers, and 4000 boxes.
			if total < 3<<20 || total > 6<<20 {
				t.Errorf("%d bytes in use, want about 4.2 MB:\n%s", total, s.String())
			}
			if c := cum(p, inuse, keep); c*10 < total*8 {
				t.Errorf("%s holds %d of %d bytes in use, want at least 80%%:\n%s", keep, c, total, s.String())
			}
			objects, err := p.SampleIndex("inuse_objects")
			if err != nil {
				t.Fatal(err)
			}
			if n := p.Total(objects); n < 6000 || n > 12000 {
				t.Errorf("%d objects in use, want about 8000 (a string and a box for each of 4000 nodes)", n)
			}

			p, err = prof.ReadFile(exit)
			if err != nil {
				t.Fatal(err)
			}
			if p.DefaultType != "alloc_space" {
				t.Errorf("the exit profile's default sample type is %q, want alloc_space", p.DefaultType)
			}
			alloc, _ := p.SampleIndex("alloc_space")
			inuse, _ = p.SampleIndex("inuse_space")
			total = p.Total(alloc)
			s.Reset()
			p.WriteTop(&s, alloc, 12)
			// churn builds 4000 strings of 2000 bytes, each through a
			// buffer that doubles up to 2048: about 24 MB of 35. Called
			// once, it may be inlined into heap where keep is not.
			if b.inlined && cum(p, alloc, churn) == 0 {
				churn = b.fn("heap")
			}
			if c := cum(p, alloc, churn); c*10 < total*5 {
				t.Errorf("%s allocated %d of %d bytes, want more than half:\n%s", churn, c, total, s.String())
			}
			if total < 20<<20 || total > 60<<20 {
				t.Errorf("%d bytes allocated in all, want about 35 MB:\n%s", total, s.String())
			}
			if left := p.Total(inuse); left*20 > total {
				t.Errorf("%d bytes in use at exit of %d allocated: releases are not being seen", left, total)
			}
			if out, ok := goPprof(t, "-top", "-sample_index=alloc_space", exit); ok && !strings.Contains(out, churn) {
				t.Errorf("go tool pprof -top does not show %s:\n%s", churn, out)
			}
		})
	}
}

// TestHeapProfileOff checks that a program run without DEOX_MEMPROFILE
// records nothing: asking for a snapshot is an error and writes no
// file.
func TestHeapProfileOff(t *testing.T) {
	b := buildProf(t)[0]
	snap := filepath.Join(t.TempDir(), "snap.prof")
	if out := runProf(t, b, nil, "heap", snap); out != "heap profiling is off\n" {
		t.Fatalf("printed %q", out)
	}
	if _, err := os.Stat(snap); err == nil {
		t.Error("a heap profile was written with heap profiling off")
	}
}

// stderrOf collects what a running program writes to stderr.
type stderrOf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *stderrOf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *stderrOf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// waitFor polls until cond holds of what the program wrote.
func (s *stderrOf) waitFor(t *testing.T, what string, cond func(string) bool) string {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if out := s.String(); cond(out) {
			return out
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no %s within 20 s; stderr so far:\n%s", what, s.String())
	return ""
}

// caught reports whether the process has a handler for the signal.
func caught(t *testing.T, pid int, sig syscall.Signal) bool {
	t.Helper()
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, "SigCgt:"); ok {
			mask, err := strconv.ParseUint(strings.TrimSpace(rest), 16, 64)
			if err != nil {
				t.Fatal(err)
			}
			return mask&(1<<(uint(sig)-1)) != 0
		}
	}
	t.Fatal("no SigCgt line in /proc/PID/status")
	return false
}

// checkDump checks a task dump of the deadlocked program: every task
// is there with what it waits on, and the two that wait for each other
// are named by the functions they are stuck in.
func checkDump(t *testing.T, b profBuild, dump string, mainState string) {
	t.Helper()
	if !strings.Contains(dump, "task dump: 5 tasks") {
		t.Errorf("the dump does not count 5 tasks:\n%s", dump)
	}
	blocks := strings.Split(dump, "\ntask ")
	find := func(state string) string {
		for _, blk := range blocks[1:] {
			if strings.Contains(strings.SplitN(blk, "\n", 2)[0], state) {
				return blk
			}
		}
		t.Errorf("no task in state %q:\n%s", state, dump)
		return ""
	}
	var recv []string
	for _, blk := range blocks[1:] {
		if strings.Contains(strings.SplitN(blk, "\n", 2)[0], "[chan receive on 0x") {
			recv = append(recv, blk)
		}
	}
	if len(recv) != 2 {
		t.Fatalf("%d tasks parked on a channel receive, want left and right:\n%s", len(recv), dump)
	}
	both := recv[0] + recv[1]
	in := func(blk, name string) bool { return strings.Contains(blk, "  at "+b.fn(name)) }
	if !(in(recv[0], "left") && in(recv[1], "right")) && !(in(recv[0], "right") && in(recv[1], "left")) {
		t.Errorf("the two tasks parked on a receive are not shown one in left and one in right:\n%s", dump)
	}
	// Each waits on its own channel: the one the other would send on.
	channel := func(blk string) string {
		_, rest, _ := strings.Cut(blk, " on ")
		addr, _, _ := strings.Cut(rest, "]")
		return addr
	}
	if channel(recv[0]) == channel(recv[1]) {
		t.Errorf("left and right are shown waiting on the same channel:\n%s", dump)
	}
	if m := find("(main) [" + mainState); m != "" && !strings.Contains(m, "  at "+b.fn("deadlock")) {
		t.Errorf("the main task is not shown in deadlock:\n%s", dump)
	}
	find("[sleep]")
	if m := find("[mutex lock on 0x"); m != "" && !strings.Contains(m, "  at "+b.fn("locker")) {
		t.Errorf("the task waiting for the mutex is not shown in locker:\n%s", dump)
	}
	if b.name == "debug" && !strings.Contains(both, "prof.dx:") {
		t.Errorf("a debug build's dump has no file and line:\n%s", dump)
	}
}

// TestTaskDump hangs a program on purpose (two tasks each waiting for
// the other, main waiting for both) and sends it SIGQUIT: the dump
// names every task and what it waits on, and the program carries on,
// so a second signal gets a second dump. Before the first, with no
// profile asked for, the program has no SIGPROF handler at all.
func TestTaskDump(t *testing.T) {
	for _, b := range buildProf(t) {
		t.Run(b.name, func(t *testing.T) {
			cmd := exec.Command(b.bin, "deadlock")
			cmd.Env = profEnv()
			errs := &stderrOf{}
			cmd.Stderr = errs
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer cmd.Wait()
			defer cmd.Process.Kill()
			errs.waitFor(t, "sign that the program is waiting", func(s string) bool { return strings.Contains(s, "waiting\n") })
			// The tasks spawned last may still be on their way to parking.
			time.Sleep(100 * time.Millisecond)
			if runtime.GOOS == "linux" {
				if caught(t, cmd.Process.Pid, syscall.SIGPROF) {
					t.Error("a SIGPROF handler is installed in a program that was not asked for a profile")
				}
				if !caught(t, cmd.Process.Pid, syscall.SIGQUIT) {
					t.Error("no SIGQUIT handler: the task dump is not armed")
				}
			}
			for round := 1; round <= 2; round++ {
				if err := cmd.Process.Signal(syscall.SIGQUIT); err != nil {
					t.Fatal(err)
				}
				out := errs.waitFor(t, "task dump", func(s string) bool {
					return strings.Count(s, "task dump:") == round && strings.Count(s, "\ntask 5 ") == round && strings.HasSuffix(s, "\n")
				})
				time.Sleep(50 * time.Millisecond)
				out = errs.String()
				dumps := strings.Split(out, "task dump:")
				checkDump(t, b, "task dump:"+dumps[round], "WaitGroup wait on 0x")
			}
		})
	}
}

// TestTaskDumpParked dumps prof.dx's parked mode, a task parked in each
// way a task parks, each in a function whose last statement is the
// park, and checks that every one is named in its task's frames, in
// the state it parks in. An optimised build's compiler turns a call in
// tail position into a jump, and a function ending in time.sleep, a
// WaitGroup's wait or a task group's wait had no frame left on its
// parked task's stack: the dump did not name it, in a release build
// or a -profile one, on either backend (#2182).
func TestTaskDumpParked(t *testing.T) {
	rows := []struct{ fn, state string }{
		{"park_sleep", "[sleep]"},
		{"park_send", "[chan send on 0x"},
		{"park_recv", "[chan receive on 0x"},
		{"park_select", "[select on 2 channel operations]"},
		{"park_wait_group", "[WaitGroup wait on 0x"},
		{"park_once", "[mutex lock on 0x"},
		{"park_lock", "[mutex lock on 0x"},
		{"park_task_wait", "[WaitGroup wait on 0x"},
		// Loops written as tail recursion, parked in their receive:
		// a function that calls itself keeps its jump, and is on the
		// stack once.
		{"serve", "[chan receive on 0x"},
		{"ping", "[chan receive on 0x"},
		{"serve_fv", "[chan receive on 0x"},
		{"park_fnvalue", "[chan receive on 0x"},
		{"park_iface", "[chan receive on 0x"},
	}
	for _, b := range buildProf(t) {
		t.Run(b.name, func(t *testing.T) {
			cmd := exec.Command(b.bin, "parked")
			cmd.Env = profEnv()
			var errb bytes.Buffer
			cmd.Stderr = &errb
			if err := cmd.Run(); err != nil {
				t.Fatalf("%v\n%s", err, errb.String())
			}
			dump := errb.String()
			if !strings.Contains(dump, "task dump: 18 tasks") {
				t.Fatalf("the dump does not count 18 tasks:\n%s", dump)
			}
			blocks := strings.Split(dump, "\ntask ")[1:]
			// A closure is one line: under the LLVM backend its C
			// entry and its body are two frames of the same number,
			// and the dump says it once; the closure that calls
			// itself once before it parks, in a select on four
			// channels, is two (#2191). Checked where the walk is
			// exact: a scan for return addresses may find a stale one
			// of the same closure, as the dump says when it scanned.
			for _, blk := range blocks {
				if !b.frames {
					break
				}
				head, _, _ := strings.Cut(blk, "\n")
				// The frame's name, without a debug build's file and
				// line, which tell the levels of a recursion apart.
				var names []string
				for _, line := range strings.Split(blk, "\n") {
					name, _, _ := strings.Cut(line, " (")
					names = append(names, name)
				}
				repeats := 0
				for i := 1; i < len(names); i++ {
					if strings.HasPrefix(names[i], "  at <closure ") && names[i] == names[i-1] {
						repeats++
					}
				}
				switch want := 0; {
				case strings.Contains(head, "[select on 4 channel operations]"):
					if want = 1; repeats != want || !strings.Contains(blk, "  at "+b.fn("again_closure")) {
						t.Errorf("the closure that calls itself once is not shown as two levels under again_closure:\n%s", dump)
					}
				case repeats != want:
					t.Errorf("a closure is shown twice in a row:\n%s", dump)
				}
			}
			for _, r := range rows {
				t.Run(r.fn, func(t *testing.T) {
					for _, blk := range blocks {
						head, _, _ := strings.Cut(blk, "\n")
						if strings.Contains(head, r.state) && strings.Contains(blk, "  at "+b.fn(r.fn)) {
							// And in the closure that started it,
							// which ends in the call: the LLVM
							// backend's entry of a closure, into which
							// the link folds the body, kept no frame
							// under that call (#2187's review).
							if !strings.Contains(blk, "  at <closure ") {
								t.Errorf("the task parked in %s is not shown in the closure that called it:\n%s", b.fn(r.fn), dump)
							}
							return
						}
					}
					t.Errorf("no task in state %q is shown in %s:\n%s", r.state, b.fn(r.fn), dump)
				})
			}
			// The closure that ends in a park, its select on three
			// channels.
			closures := []struct{ name, state string }{
				{"block closure", "[select on 3 channel operations]"},
			}
			for _, c := range closures {
				t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
					for _, blk := range blocks {
						head, _, _ := strings.Cut(blk, "\n")
						if !strings.Contains(head, c.state) {
							continue
						}
						if !strings.Contains(blk, "  at <closure ") {
							t.Errorf("the %s parked in %q is not named:\n%s", c.name, c.state, dump)
						}
						return
					}
					t.Errorf("no %s parked in %q:\n%s", c.name, c.state, dump)
				})
			}
			// The limit, pinned as it is: drain calls itself, so it
			// keeps its jumps on every path, the one that leaves
			// through g.wait() too. Where the C backend's -O2 makes a
			// jump of that call and the walk is exact (-profile),
			// drain's frame is gone and task.Group.wait, which parks,
			// is named. A release build has no frame pointers, and its
			// scan of the stack for return addresses can find drain's
			// from before the jump: it showed "drain, Group.wait,
			// drain", an inaccuracy of the scan itself (the dump says
			// when it scanned), so drain is not checked there. A debug build makes no jumps and has both. The
			// LLVM backend folds Group.wait into drain, whose call is
			// not made a jump there, on main as here: drain is named.
			t.Run("drain", func(t *testing.T) {
				for _, blk := range blocks {
					head, _, _ := strings.Cut(blk, "\n")
					if !strings.Contains(head, "[WaitGroup wait on 0x") || strings.Contains(blk, "park_") {
						continue
					}
					group, drain := strings.Contains(blk, "  at task.Group.wait"), strings.Contains(blk, "  at "+b.fn("drain"))
					switch {
					case b.llvm:
						if !drain {
							t.Errorf("the LLVM backend's task parked in drain's g.wait() does not name drain:\n%s", dump)
						}
					case !group:
						t.Errorf("the task parked in drain's g.wait() does not name task.Group.wait:\n%s", dump)
					case b.name == "profile" && drain:
						t.Errorf("drain is named, where its tail call is a jump and the walk exact:\n%s", dump)
					case b.name == "debug" && !drain:
						t.Errorf("a debug build, which makes no jumps, does not name drain:\n%s", dump)
					}
					return
				}
				t.Errorf("no task parked in drain's g.wait():\n%s", dump)
			})
		})
	}
}

// TestTailRecursionRuns runs prof.dx's loops written as tail recursion
// over 1,500,000 values in each optimised build. On the C backend one
// that calls itself, or two that call each other, keep the jump though
// they may park, and run as long as values come (#2182). The one shape
// that does not: a loop that recurses through a fn value is, to the
// generator, a function that may park and does not call itself, so it
// keeps its frame under the call it ends with, and runs out of stack
// where main ran it to the end. The LLVM backend makes a jump of none
// of the three, on main as here: each runs out of stack. The rows pin
// both.
func TestTailRecursionRuns(t *testing.T) {
	const n = "1500000"
	for _, b := range buildProf(t) {
		if b.name == "debug" {
			// -O0 makes no jumps of tail calls, on main as here.
			continue
		}
		t.Run(b.name, func(t *testing.T) {
			for _, kind := range []string{"self", "mutual", "fnvalue"} {
				out, err := exec.Command(b.bin, "recurse", kind, n).CombinedOutput()
				if kind != "fnvalue" && !b.llvm {
					if err != nil || strings.TrimSpace(string(out)) != n {
						t.Errorf("recurse %s %s: %v, want %s:\n%s", kind, n, err, n, out)
					}
				} else if err == nil || !strings.Contains(string(out), "stack overflow") {
					t.Errorf("recurse %s %s: %v, want a stack overflow:\n%s", kind, n, err, out)
				}
			}
		})
	}
}

// TestTaskDumpClangAliases builds prof.dx for a debugger (-g) with
// clang as $CC and dumps the hung program's tasks: every frame of a
// parked task is shown. clang's assembler makes the weak alias a debug
// build gives each function, its name in the source, a function symbol
// of the same address and size, and the dump's lookup took the alias
// for some, which does not demangle, and left those frames out:
// main.deadlock and main.right (#1967).
func TestTaskDumpClangAliases(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the dump reads the executable's ELF symbols on Linux")
	}
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("no clang")
	}
	drv, cache := driver(t), t.TempDir()
	src, _ := filepath.Abs("testdata/prof.dx")
	std, _ := filepath.Abs("../../std")
	bin := filepath.Join(t.TempDir(), "prof")
	build := exec.Command(drv, "build", "-g", "-o", bin, src)
	build.Env = append(os.Environ(), "CC="+clang, "DEOX_CACHE="+cache, "DEOX_STD="+std)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("deox build -g with CC=%s: %v\n%s", clang, err, out)
	}
	cmd := exec.Command(bin, "deadlock")
	cmd.Env = profEnv()
	errs := &stderrOf{}
	cmd.Stderr = errs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	errs.waitFor(t, "sign that the program is waiting", func(s string) bool { return strings.Contains(s, "waiting\n") })
	time.Sleep(100 * time.Millisecond)
	if err := cmd.Process.Signal(syscall.SIGQUIT); err != nil {
		t.Fatal(err)
	}
	dump := errs.waitFor(t, "task dump", func(s string) bool {
		return strings.Contains(s, "task dump:") && strings.Contains(s, "\ntask 5 ") && strings.HasSuffix(s, "\n")
	})
	time.Sleep(50 * time.Millisecond)
	dump = errs.String()
	for _, fn := range []string{"main.deadlock", "main.left", "main.right", "main.sleeper", "main.locker"} {
		if !strings.Contains(dump, "  at "+fn+" ") && !strings.Contains(dump, "  at "+fn+"\n") {
			t.Errorf("the dump of a clang -g build has no frame in %s:\n%s", fn, dump)
		}
	}
}

// TestTaskDumpCall checks runtime.dump_tasks: the same dump, with the
// calling task shown running.
func TestTaskDumpCall(t *testing.T) {
	for _, b := range buildProf(t) {
		t.Run(b.name, func(t *testing.T) {
			cmd := exec.Command(b.bin, "deadlock", "dump")
			cmd.Env = profEnv()
			var errb bytes.Buffer
			cmd.Stderr = &errb
			if err := cmd.Run(); err != nil {
				t.Fatalf("%v\n%s", err, errb.String())
			}
			checkDump(t, b, errb.String(), "running on worker ")
		})
	}
}

// TestTaskDumpChain dumps prof.dx's chain mode, a task parked in
// chain_mid under chain_outer, both @noinline: every build names both.
// An LLVM -profile build named chain_mid alone, its IR having given a
// function with attributes no frame record, so that the walk from the
// receive skipped chain_mid's caller.
func TestTaskDumpChain(t *testing.T) {
	for _, b := range buildProf(t) {
		t.Run(b.name, func(t *testing.T) {
			cmd := exec.Command(b.bin, "chain")
			cmd.Env = profEnv()
			var errb bytes.Buffer
			cmd.Stderr = &errb
			if err := cmd.Run(); err != nil {
				t.Fatalf("%v\n%s", err, errb.String())
			}
			for _, blk := range strings.Split(errb.String(), "\ntask ")[1:] {
				head, _, _ := strings.Cut(blk, "\n")
				if !strings.Contains(head, "[chan receive on 0x") {
					continue
				}
				for _, fn := range []string{"chain_mid", "chain_outer"} {
					if !strings.Contains(blk, "  at "+b.fn(fn)) {
						t.Errorf("the task parked in chain_mid is not shown in %s:\n%s", b.fn(fn), errb.String())
					}
				}
				return
			}
			t.Errorf("no task parked on a receive:\n%s", errb.String())
		})
	}
}

// TestTaskDumpSignal checks DEOX_TASKDUMP: another signal dumps, and
// with 0 no signal does, so SIGQUIT ends the program as it would any
// other.
func TestTaskDumpSignal(t *testing.T) {
	b := buildProf(t)[0]
	start := func(env string) (*exec.Cmd, *stderrOf) {
		cmd := exec.Command(b.bin, "deadlock")
		cmd.Env = profEnv(env)
		errs := &stderrOf{}
		cmd.Stderr = errs
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		errs.waitFor(t, "sign that the program is waiting", func(s string) bool { return strings.Contains(s, "waiting\n") })
		time.Sleep(100 * time.Millisecond)
		return cmd, errs
	}
	cmd, errs := start("DEOX_TASKDUMP=USR1")
	if err := cmd.Process.Signal(syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	out := errs.waitFor(t, "task dump", func(s string) bool { return strings.Contains(s, "\ntask 5 ") })
	checkDump(t, b, out[strings.Index(out, "task dump:"):], "WaitGroup wait on 0x")
	cmd.Process.Kill()
	cmd.Wait()

	cmd, errs = start("DEOX_TASKDUMP=0")
	if err := cmd.Process.Signal(syscall.SIGQUIT); err != nil {
		t.Fatal(err)
	}
	err := cmd.Wait()
	ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if err == nil || !ok || !ws.Signaled() || ws.Signal() != syscall.SIGQUIT {
		t.Errorf("with DEOX_TASKDUMP=0 the program ended with %v, want killed by SIGQUIT", err)
	}
	if strings.Contains(errs.String(), "task dump") {
		t.Errorf("with DEOX_TASKDUMP=0 a dump was printed:\n%s", errs.String())
	}
}

// TestProfilingOff checks that a run with none of the variables set
// writes no file anywhere it could.
func TestProfilingOff(t *testing.T) {
	b := buildProf(t)[0]
	dir := t.TempDir()
	cmd := exec.Command(b.bin, "hot", "2")
	cmd.Env = profEnv()
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "true\n" {
		t.Fatalf("%v: %q", err, out)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("an unprofiled run left %d files in its directory", len(entries))
	}
}

// TestProfCommand runs `deox prof` on a real profile in each of its
// forms.
func TestProfCommand(t *testing.T) {
	var b profBuild
	for _, x := range buildProf(t) {
		if x.name == "profile" {
			b = x
		}
	}
	p, path := cpuProfile(t, b, nil, "hot", "40")
	skipUnsampled(t, p)
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(driver(t), append([]string{"prof"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("deox prof %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	// spin is a leaf, which the C compiler may inline into work, its
	// only caller: the hot frame is then work's.
	flat := run(path)
	hot, stack := "main.spin", "dx_task_entry;main.main;main.work;main.spin "
	if !strings.Contains(flat, "main.spin") {
		hot, stack = "main.work", "dx_task_entry;main.main;main.work "
	}
	if !strings.Contains(flat, "flat%") || !strings.Contains(flat, hot) {
		t.Errorf("the flat table does not show %s:\n%s", hot, flat)
	}
	if out := run("-top", "1", path); strings.Count(out, "main.") != 1 {
		t.Errorf("-top 1 shows more or less than one function:\n%s", out)
	}
	tree := run("-tree", path)
	if !(strings.Index(tree, "main.main") < strings.Index(tree, "main.work") && strings.Index(tree, "main.work") <= strings.Index(tree, hot)) {
		t.Errorf("the tree does not put main, work and %s in that order:\n%s", hot, tree)
	}
	if out := run("-collapsed", path); !strings.Contains(out, stack) {
		t.Errorf("the folded stacks have no %s:\n%s", stack, out)
	}
	html := filepath.Join(t.TempDir(), "flame.html")
	run("-html", html, path)
	page, err := os.ReadFile(html)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(page, []byte(hot)) || bytes.Contains(page, []byte("<script")) || bytes.Contains(page, []byte("http")) {
		t.Errorf("the flame graph does not show %s, or is not self-contained", hot)
	}
	out, err := exec.Command(driver(t), "prof", filepath.Join(t.TempDir(), "missing")).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "no such file") {
		t.Errorf("a missing profile: %v, %q", err, out)
	}
}
