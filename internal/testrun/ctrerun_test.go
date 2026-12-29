package testrun

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestCtRerunJudge holds -ctrerun's verdict to its rules (#1896, box
// 3), on readings made up for the purpose: no timing. The short run
// crossed the level in one class with the signed t short; the rerun,
// six times as long, read long in that class. g is long over √6 times
// short. A rerun past 10 fails; a cut that took the classes more than
// 0.01 apart in either run is unclear; g under half is no growth, a
// flipped sign included; growth under |t| 7, the largest null on
// record at 60 s being window 22's 6.2, is unclear; the rest grew.
func TestCtRerunJudge(t *testing.T) {
	even := []float64{0.10, 0.10, 0.10}
	for _, tc := range []struct {
		name        string
		short, long float64
		shortCut    []float64
		longCut     []float64
		longFailed  bool
		want        string
	}{
		// #1892's bounded under LLVM: 3.7 at 10 s, then 6.3 and 7.1 at 60 s.
		{name: "1892 at 6.3", short: 3.7, long: 6.3, shortCut: even, longCut: even, want: ctUnclearFloor},
		{name: "1892 at 7.1", short: 3.7, long: 7.1, shortCut: even, longCut: even, want: ctGrew},
		{name: "noise", short: 3.0, long: 1.0, shortCut: even, longCut: even, want: ctNoGrowth},
		{name: "sign flipped", short: 3.5, long: -4.0, shortCut: even, longCut: even, want: ctNoGrowth},
		{name: "negative, grew", short: -3.2, long: -8.0, shortCut: even, longCut: even, want: ctGrew},
		{name: "at the floor", short: 3.0, long: 7.0, shortCut: even, longCut: even, want: ctGrew},
		{name: "half the growth, under the floor", short: 4.0, long: 4.9, shortCut: even, longCut: even, want: ctUnclearFloor},
		{name: "under half", short: 4.0, long: 4.8, shortCut: even, longCut: even, want: ctNoGrowth},
		// Window 29's chain: the cut-off moved and took a quarter of zeros.
		{name: "the cut moved", short: 4.0, long: 9.0, shortCut: even, longCut: []float64{0.25, 0.003, 0.004}, want: ctUnclearCut},
		{name: "the short run's cut", short: 4.0, long: 9.0, shortCut: []float64{0.10, 0.10, 0.12}, longCut: even, want: ctUnclearCut},
		{name: "within the guard", short: 4.0, long: 9.0, shortCut: []float64{0.100, 0.105, 0.109}, longCut: even, want: ctGrew},
		{name: "short fractions unknown", short: 4.0, long: 9.0, longCut: even, want: ctGrew},
		{name: "rerun past 10", short: 4.0, long: 12.0, shortCut: even, longCut: even, longFailed: true, want: ctRerunFailed},
		{name: "rerun past 10, cut moved", short: 4.0, long: 12.0, shortCut: even, longCut: []float64{0.25, 0.003, 0.004}, longFailed: true, want: ctRerunFailed},
	} {
		got, _ := ctRerunJudge(tc.short, tc.long, tc.shortCut, tc.longCut, tc.longFailed)
		if got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	if _, g := ctRerunJudge(3.7, 7.1, even, even, false); g < 0.78 || g > 0.79 {
		t.Errorf("g of 3.7 then 7.1 is %.3f, want 0.78", g)
	}
}

// TestCtRerunClass checks which class a pass reruns: the one whose |t|
// reached the level, the larger when both did, none below it.
func TestCtRerunClass(t *testing.T) {
	for _, tc := range []struct {
		tz, tf float64
		want   int
	}{
		{3.2, 1.0, ctZeros},
		{1.0, -3.4, ctFixed},
		{3.0, 0.0, ctZeros},
		{-4.0, 3.5, ctZeros},
		{3.5, -4.0, ctFixed},
		{2.9, -2.9, -1},
	} {
		if got := ctRerunClass(tc.tz, tc.tf, 3); got != tc.want {
			t.Errorf("zeros %g, fixed %g: class %d, want %d", tc.tz, tc.tf, got, tc.want)
		}
	}
}

// fakeCtBinary writes a stand-in for a test binary that prints made-up
// readings, as a timing test's binary prints them, and logs each run's
// name and seconds to log: the short runs at 1 s, the reruns at 6.
func fakeCtBinary(t *testing.T, log string) string {
	t.Helper()
	even := "class zeros 1000 100.0 5.0 0.100\nclass fixed 1000 100.0 5.0 0.100\nclass random 1000 100.0 5.0 0.100\n"
	moved := "class zeros 1000 100.0 5.0 0.250\nclass fixed 1000 100.0 5.0 0.003\nclass random 1000 100.0 5.0 0.004\n"
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = --list-ct ]; then echo grows stays low fails moved; exit 0; fi\n" +
		"echo \"$2 $3\" >> '" + log + "'\n" +
		"case \"$2:$3\" in\n" +
		"grows:1) printf 'grows 3.7 1000 -3.7 0.4\\n" + even + "' ;;\n" +
		"grows:6) printf 'grows 9.1 6000 -9.1 0.2\\n" + even + "' ;;\n" +
		"stays:1) printf 'stays 3.1 1000 0.5 3.1\\n" + even + "' ;;\n" +
		"stays:6) printf 'stays 1.2 6000 0.3 1.2\\n" + even + "' ;;\n" +
		"low:*) printf 'low 1.5 1000 1.5 0.2\\n" + even + "' ;;\n" +
		"fails:1) printf 'fails 4.2 1000 4.2 1.0\\n" + even + "' ;;\n" +
		"fails:6) printf 'fails 10.4 3000 10.4 1.0\\n" + even + "'; exit 1 ;;\n" +
		"moved:1) printf 'moved 4.0 1000 4.0 0.1\\n" + even + "' ;;\n" +
		"moved:6) printf 'moved 9.0 6000 9.0 0.1\\n" + moved + "' ;;\n" +
		"esac\n"
	bin := filepath.Join(t.TempDir(), "fake-ct")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// TestCtRerunLines runs runCtTests over the stand-in binary: with
// -ctrerun each pass at |t| 3 or more is run again for six times the
// budget, and its line under the test's says how the class grew; the
// one past 10 fails; a pass under the level and every run without the
// mode run once.
func TestCtRerunLines(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in binary is a shell script")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "runs")
	bin := fakeCtBinary(t, log)

	var out strings.Builder
	res := &Result{}
	if err := runCtTests(bin, dir, time.Second, true, 10*time.Second, res, &out); err != nil {
		t.Fatal(err)
	}
	if res.Passed != 4 || res.Failed != 1 {
		t.Errorf("want 4 passed, 1 failed; got %d, %d:\n%s", res.Passed, res.Failed, out.String())
	}
	blocks, err := ctBlocks(out.String(), 5)
	if err != nil {
		t.Fatalf("%v:\n%s", err, out.String())
	}
	for name, want := range map[string][]string{
		"grows": {"ok   ct grows (", "     rerun 6s: zeros |t| 9.1 (was 3.7), 1.00 of the √6 growth: grew\n"},
		"stays": {"ok   ct stays (", "     rerun 6s: fixed |t| 1.2 (was 3.1), 0.16 of the √6 growth: did not grow\n"},
		"moved": {"ok   ct moved (", "     rerun 6s: zeros |t| 9.0 (was 4.0), 0.92 of the √6 growth: unclear, the cut took the classes 0.247 apart\n"},
		"fails": {"FAIL ct fails (", "rerun 6s: |t| = 10.4 over 3000 calls: the time depends on the input: zeros against random)\n"},
	} {
		for _, w := range want {
			if !strings.Contains(blocks[name], w) {
				t.Errorf("%s: no %q in:\n%s", name, w, blocks[name])
			}
		}
	}
	if strings.Contains(blocks["low"], "rerun") {
		t.Errorf("low, at |t| 1.5, was rerun:\n%s", blocks["low"])
	}
	runs, _ := os.ReadFile(log)
	if got, want := string(runs), "grows 1\ngrows 6\nstays 1\nstays 6\nlow 1\nfails 1\nfails 6\nmoved 1\nmoved 6\n"; got != want {
		t.Errorf("runs:\n%s\nwant:\n%s", got, want)
	}

	// Without the mode, each test runs once, as before.
	os.Remove(log)
	out.Reset()
	res = &Result{}
	if err := runCtTests(bin, dir, time.Second, false, 10*time.Second, res, &out); err != nil {
		t.Fatal(err)
	}
	if res.Passed != 5 || res.Failed != 0 || strings.Contains(out.String(), "rerun") {
		t.Errorf("without -ctrerun: want 5 passed and no rerun; got %d, %d:\n%s", res.Passed, res.Failed, out.String())
	}
	runs, _ = os.ReadFile(log)
	if got, want := string(runs), "grows 1\nstays 1\nlow 1\nfails 1\nmoved 1\n"; got != want {
		t.Errorf("runs without -ctrerun:\n%s\nwant:\n%s", got, want)
	}
}
