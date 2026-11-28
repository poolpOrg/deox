package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// simProgram is fifty tasks over two unbuffered channels, a select
// and a mutex, each printing what it did: ten producers on each
// channel, twenty consumers that select between the two, ten counters
// under one lock. Every line is a decision of the scheduler's.
const simProgram = `import "sync"

fn produce(id: int, out: own chan int, wg: own sync.WaitGroup) {
    for i in 0..3 {
        out <- id * 10 + i
    }
    wg.done()
}

fn consume(id: int, a: own chan int, b: own chan int, wg: own sync.WaitGroup) {
    for _ in 0..3 {
        select {
            case v := <-a: print(f"consumer {id} took {v or -1} from a")
            case v := <-b: print(f"consumer {id} took {v or -1} from b")
        }
    }
    wg.done()
}

fn count(id: int, cell: own sync.Mutex[int], wg: own sync.WaitGroup) {
    for _ in 0..5 {
        cell.lock(fn(n) {
            n += 1
            print(f"counter {id} saw {n}")
        })
    }
    wg.done()
}

fn main() {
    let a = chan int()
    let b = chan int()
    let cell = sync.mutex(0)
    let wg = sync.wait_group()
    wg.add(50)
    for id in 0..10 { spawn produce(id, a.copy(), wg.copy()) }
    for id in 10..20 { spawn produce(id, b.copy(), wg.copy()) }
    for id in 0..20 { spawn consume(id, a.copy(), b.copy(), wg.copy()) }
    for id in 0..10 { spawn count(id, cell.copy(), wg.copy()) }
    wg.wait()
    print(f"total {cell.get(fn(n) => n)}")
}
`

// buildSim builds src with the runtime compiled for simulation
// (DEOX_CFLAGS=-DDX_SIM, docs/simulation.md step 1) and returns the
// binary.
func buildSim(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "prog")
	build := exec.Command(driver(t), "build", "-o", bin, "main.dx")
	build.Dir = dir
	build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=-DDX_SIM")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build with -DDX_SIM: %v\n%s", err, out)
	}
	return bin
}

// TestSimRepeats runs simProgram under the simulated scheduler: the
// interleaving it prints is the same for one seed run twice, and
// differs between two seeds. Address-space randomisation is on for
// every run, and each run is a new process with its own layout, so
// two runs agreeing already shows that no address steers a decision;
// on Linux the third run is started with randomisation off as well,
// through setarch, where it is installed. macOS gives a process no
// supported way to start a child without it (the flag posix_spawn
// takes for that is private), so there the two runs with it on are
// what the test has.
func TestSimRepeats(t *testing.T) {
	bin := buildSim(t, simProgram)
	run := func(seed string, prefix ...string) string {
		t.Helper()
		cmd := exec.Command(bin)
		if len(prefix) > 0 {
			cmd = exec.Command(prefix[0], append(prefix[1:], bin)...)
		}
		cmd.Env = append(os.Environ(), "DEOX_SCHED="+seed)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("DEOX_SCHED=%s %s: %v\n%s", seed, strings.Join(prefix, " "), err, out)
		}
		return string(out)
	}
	seven := run("7")
	if n := strings.Count(seven, "\n"); n != 111 || !strings.HasSuffix(seven, "total 50\n") {
		t.Fatalf("seed 7: %d lines, want 111 ending in the total:\n%s", n, seven)
	}
	if again := run("7"); again != seven {
		t.Errorf("seed 7 run twice gave two interleavings:\n%s\n--- and ---\n%s", seven, again)
	}
	if runtime.GOOS == "linux" {
		if setarch, err := exec.LookPath("setarch"); err == nil {
			if off := run("7", setarch, "-R"); off != seven {
				t.Errorf("seed 7 with address-space randomisation off gave another interleaving:\n%s\n--- and ---\n%s", seven, off)
			}
		} else {
			t.Logf("no setarch: the run with address-space randomisation off is not made")
		}
	}
	if eight := run("8"); eight == seven {
		t.Errorf("seeds 7 and 8 gave the same interleaving:\n%s", seven)
	}
	// A zero is a seed, the one an unset variable means.
	zero := run("0")
	if unset := run(""); unset != zero {
		t.Errorf("DEOX_SCHED unset and DEOX_SCHED=0 differ:\n%s\n--- and ---\n%s", zero, unset)
	}
}

// TestSimRefusesNetwork holds the simulated runtime to refusing the
// network, which it does not simulate yet (docs/simulation.md, step 4),
// with the reason, and to reporting a deadlock, which on one thread
// with nothing outside is every task waiting.
func TestSimRefusesNetwork(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"listen", `import "net"

fn main() -> Result[(), Error] {
    let l = net.listen("127.0.0.1:0")?
    print(f"listening on {l.addr()}")
    return Ok
}
`, "panic: cannot listen under simulation: the network is not simulated yet (docs/simulation.md, step 4); run this test without -DDX_SIM\n"},
		{"deadlock", `fn main() {
    let c = chan int()
    print(f"{<-c or -1}")
}
`, "panic: every task is waiting, and nothing can wake one: a deadlock (DEOX_SCHED=12)\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bin := buildSim(t, c.src)
			cmd := exec.Command(bin)
			cmd.Env = append(os.Environ(), "DEOX_SCHED=12")
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.HasPrefix(string(out), c.want) {
				t.Errorf("under simulation: %v\n%s\nwant it to begin:\n%s", err, out, c.want)
			}
		})
	}
}
