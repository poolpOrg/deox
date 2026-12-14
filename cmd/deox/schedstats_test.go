package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// schedStatsSource spawns tasks that answer through a channel, so that
// workers steal, yield, park and are woken.
const schedStatsSource = `import "task"

fn one(out: chan int) => out <- 1

fn main() {
    let out = chan int(64)
    let g = task.group()
    for _ in 0..20000 {
        let o = out
        g.start(fn() { one(o) })
    }
    let mut sum = 0
    for _ in 0..20000 { sum += <-out or 0 }
    g.wait()
    println(f"sum {sum}")
}
`

// TestSchedStats runs a program with DEOX_SCHED_STATS=1 on four workers
// and reads the report it prints at exit (#1689): a line a worker, and
// an "all" line that is their sum; and without the switch, no report.
func TestSchedStats(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "stats.dx")
	if err := os.WriteFile(src, []byte(schedStatsSource), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	t.Setenv("DEOX_WORKERS", "4")
	t.Setenv("DEOX_SCHED_STATS", "")
	out, errs, code := cli(t, cache, dir, "", "run", src)
	if code != 0 || out != "sum 20000\n" {
		t.Fatalf("without the switch: exit %d\n%s%s", code, out, errs)
	}
	if strings.Contains(errs, "DEOX_SCHED_STATS") {
		t.Errorf("a report without the switch:\n%s", errs)
	}
	t.Setenv("DEOX_SCHED_STATS", "1")
	out, errs, code = cli(t, cache, dir, "", "run", src)
	if code != 0 || out != "sum 20000\n" {
		t.Fatalf("with the switch: exit %d\n%s%s", code, out, errs)
	}
	if !strings.Contains(errs, "deox: scheduler, 4 workers (DEOX_SCHED_STATS)\n") {
		t.Fatalf("no report's head:\n%s", errs)
	}
	const fields = `yields (\d+), steal tries (\d+), steals (\d+), parks (\d+), woken (\d+)`
	workers := regexp.MustCompile(`(?m)^  worker (\d): `+fields+`$`).FindAllStringSubmatch(errs, -1)
	if len(workers) != 4 {
		t.Fatalf("%d worker lines, want 4:\n%s", len(workers), errs)
	}
	var sum [5]uint64
	for i, w := range workers {
		if w[1] != strconv.Itoa(i) {
			t.Errorf("worker line %d names worker %s", i, w[1])
		}
		for k := 0; k < 5; k++ {
			v, _ := strconv.ParseUint(w[2+k], 10, 64)
			sum[k] += v
		}
	}
	all := regexp.MustCompile(`(?m)^  all: ` + fields + `, wake signals (\d+)$`).FindStringSubmatch(errs)
	if all == nil {
		t.Fatalf("no all line:\n%s", errs)
	}
	for k := 0; k < 5; k++ {
		if all[1+k] != fmt.Sprint(sum[k]) {
			t.Errorf("all's field %d is %s, the workers' sum %d:\n%s", k, all[1+k], sum[k], errs)
		}
	}
	if sum[2] > sum[1] {
		t.Errorf("more steals (%d) than steal tries (%d)", sum[2], sum[1])
	}

	// A program that ends in a panic, here the deadlock check's, prints
	// the report too: a panic ends in abort(), which runs no atexit
	// handler, so the panic paths print it themselves.
	dead := filepath.Join(dir, "dead.dx")
	const deadSource = `fn main() {
    let c = chan int()
    let v = <-c or 0
    println(f"{v}")
}
`
	if err := os.WriteFile(dead, []byte(deadSource), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errs, code = cli(t, cache, dir, "", "run", dead)
	if code == 0 || !strings.Contains(errs, "a deadlock") {
		t.Fatalf("the deadlock: exit %d\n%s", code, errs)
	}
	if !strings.Contains(errs, "deox: scheduler, 4 workers (DEOX_SCHED_STATS)\n") || !regexp.MustCompile(`(?m)^  all: `).MatchString(errs) {
		t.Errorf("no report after a panic:\n%s", errs)
	}
}

// TestSchedStatsThreadSanitizer runs the same program with the switch
// on under ThreadSanitizer, on each backend: the counters are written by
// each worker and read at exit while workers may still run, and no race
// is reported (#1689).
func TestSchedStatsThreadSanitizer(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "stats.dx")
	if err := os.WriteFile(src, []byte(schedStatsSource), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{"c", "llvm"} {
		t.Run(b, func(t *testing.T) {
			if b == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang")
				}
			}
			bin := filepath.Join(dir, "stats-"+b)
			cmd := exec.Command(driver(t), "build", "-backend="+b, "-o", bin, src)
			cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=thread -g")
			if out, err := cmd.CombinedOutput(); err != nil {
				if strings.Contains(string(out), "tsan") || strings.Contains(string(out), "sanitize") {
					t.Skipf("this C compiler has no ThreadSanitizer to link:\n%s", out)
				}
				t.Fatalf("build: %v\n%s", err, out)
			}
			for i := 0; i < 3; i++ {
				run := exec.Command(bin)
				run.Env = append(os.Environ(), "DEOX_SCHED_STATS=1", "DEOX_WORKERS=4")
				out, err := run.CombinedOutput()
				if err != nil || strings.Contains(string(out), "ThreadSanitizer") || !strings.Contains(string(out), "deox: scheduler, 4 workers") {
					t.Fatalf("run %d: %v\n%s", i+1, err, out)
				}
			}
		})
	}
}
