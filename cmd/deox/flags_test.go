package main

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// flagSample turns a flag as the command table lists it into what a
// user types: a flag that takes a value gets one.
func flagSample(t *testing.T, name string) []string {
	t.Helper()
	switch name {
	case "-o":
		return []string{"-o", "out.bin"}
	case "-p":
		return []string{"-p", "2"}
	case "-j":
		return []string{"-j", "3"}
	case "-target":
		return []string{"-target", "linux/arm64"}
	case "-sysroot":
		return []string{"-sysroot", "/sys/root"}
	case "-with":
		return []string{"-with", "blas"}
	case "-cpu":
		return []string{"-cpu", "x86-64-v3"}
	case "-buildmode":
		// deox check's: exe, c-archive or c-shared (#2391).
		return []string{"-buildmode", "c-archive"}
	case "-coverpkg=":
		return []string{"-coverpkg=./..."}
	case "-coverprofile=":
		return []string{"-coverprofile=c.out"}
	case "-fuzz=":
		return []string{"-fuzz=parse_never_panics"}
	case "-fuzztime=":
		return []string{"-fuzztime=30s"}
	case "-cttime=":
		return []string{"-cttime=10s"}
	case "-sched=":
		return []string{"-sched=seeds:20"}
	}
	if strings.HasSuffix(name, "=") {
		t.Fatalf("the command table lists %s, which this test has no value for", name)
	}
	return []string{name}
}

// The flags of a command are accepted in any order. The commands and
// their flags are those of the command table, so a flag added there is
// held to this without another line here.
func TestFlagOrder(t *testing.T) {
	seen := 0
	for _, c := range commands {
		switch c.name {
		case "check", "emit", "build", "test":
		default:
			continue
		}
		if len(c.flags) == 0 {
			continue
		}
		seen++
		// One of each flag; of the alternatives of one flag, the last
		// listed (-backend=llvm, -covermode=count, -release of the
		// modes, which exclude each other).
		var groups [][]string
		at := map[string]int{}
		for _, f := range c.flags {
			key, _, _ := strings.Cut(f, "=")
			if f == "-fast" || f == "-O" || f == "-release" {
				key = "mode"
			}
			if i, ok := at[key]; ok {
				groups[i] = flagSample(t, f)
				continue
			}
			at[key] = len(groups)
			groups = append(groups, flagSample(t, f))
		}
		parse := func(order []int) (buildFlags, []string, error) {
			var args []string
			for _, i := range order {
				args = append(args, groups[i]...)
			}
			args = append(args, "some/path")
			f := buildFlags{backend: "c", target: target.Host()}
			rest, err := parseBuildFlags(c.name, args, &f)
			return f, rest, err
		}
		n := len(groups)
		forward := make([]int, n)
		for i := range forward {
			forward[i] = i
		}
		want, rest, err := parse(forward)
		if err != nil || len(rest) != 1 || rest[0] != "some/path" {
			t.Errorf("deox %s with its flags as listed: rest %v, error %v; want every flag read and the path left", c.name, rest, err)
			continue
		}
		// Every rotation, each also reversed, puts every flag first and
		// last and every pair of flags in both orders.
		for r := 0; r < n; r++ {
			for _, reversed := range []bool{false, true} {
				order := make([]int, n)
				for i := range order {
					order[i] = (i + r) % n
					if reversed {
						order[i] = (n - 1 - i + r) % n
					}
				}
				got, rest, err := parse(order)
				var typed []string
				for _, i := range order {
					typed = append(typed, groups[i]...)
				}
				name := fmt.Sprintf("deox %s %s some/path", c.name, strings.Join(typed, " "))
				if err != nil || len(rest) != 1 || rest[0] != "some/path" {
					t.Errorf("%s: rest %v, error %v; want every flag read and the path left", name, rest, err)
				} else if !reflect.DeepEqual(got, want) {
					t.Errorf("%s:\n got %+v\nwant %+v, what the flags mean in the order listed", name, got, want)
				}
			}
		}
	}
	if seen != 4 {
		t.Errorf("%d of check, emit, build and test list flags in the command table; want 4", seen)
	}

	// The case that was refused: -p before -backend.
	f := buildFlags{backend: "c", target: target.Host()}
	rest, err := parseBuildFlags("test", []string{"-p", "2", "-backend=llvm", "std/..."}, &f)
	if err != nil || len(rest) != 1 || f.jobs != 2 || f.backend != "llvm" {
		t.Errorf("test -p 2 -backend=llvm std/...: flags %+v rest %v error %v", f, rest, err)
	}
	// A flag of another command is not read: it is left where the path
	// is wanted, and the usage follows.
	for _, tc := range []struct {
		cmd  string
		args []string
	}{
		{"check", []string{"-g", "x"}},
		{"emit", []string{"-o", "out", "x"}},
		{"build", []string{"-v", "x"}},
		{"test", []string{"-trimpath", "x"}},
	} {
		f := buildFlags{backend: "c", target: target.Host()}
		rest, err := parseBuildFlags(tc.cmd, tc.args, &f)
		if err != nil || len(rest) != len(tc.args) {
			t.Errorf("deox %s %v: rest %v error %v; want the flag left unread", tc.cmd, tc.args, rest, err)
		}
	}
	for _, tc := range []struct {
		cmd  string
		args []string
		want string
	}{
		{"test", []string{"-p", "0", "x"}, "-p takes the number of packages"},
		{"build", []string{"-backend=wasm", "x"}, "unknown backend"},
		{"build", []string{"-o", "a", "-g", "-o", "b", "x"}, "-o is given twice"},
		{"test", []string{"-v", "-covermode=fast", "x"}, "unknown -covermode"},
		{"check", []string{"-target", "plan9/z80", "x"}, "plan9"},
		// #2220: what -ct does more of is refused without it, a tree too.
		{"test", []string{"-ctrerun", "x"}, "-ctrerun times again what -ct timed: give -ct with it"},
		{"test", []string{"-cttime=5s", "x"}, "-cttime is how long -ct times each test: give -ct with it"},
		{"test", []string{"-ctrerun", "./..."}, "-ctrerun times again what -ct timed: give -ct with it"},
		{"test", []string{"-cttime=5s", "-ctrerun", "x"}, "give -ct with them"},
	} {
		f := buildFlags{backend: "c", target: target.Host()}
		if _, err := parseBuildFlags(tc.cmd, tc.args, &f); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("deox %s %v: error %v, want one containing %q", tc.cmd, tc.args, err, tc.want)
		}
	}
}

// TestWithFlag: -with takes a name or names joined by commas, given
// once or more, and keeps them sorted and each once; a name that is not
// one is refused with the form it takes.
func TestWithFlag(t *testing.T) {
	f := buildFlags{backend: "c", target: target.Host()}
	rest, err := parseBuildFlags("build", []string{"-with", "mkl,blas", "-with=blas", "-with", "cuda", "p.dx"}, &f)
	if err != nil || len(rest) != 1 {
		t.Fatalf("rest %v, error %v", rest, err)
	}
	if got := strings.Join(f.with, ","); got != "blas,cuda,mkl" {
		t.Errorf("-with gave %q, want blas,cuda,mkl", got)
	}
	for _, bad := range []string{"BLAS", "", "a,,b", "1x", "a b"} {
		f := buildFlags{backend: "c", target: target.Host()}
		if _, err := parseBuildFlags("build", []string{"-with", bad, "p.dx"}, &f); err == nil || !strings.Contains(err.Error(), "-with takes a name") {
			t.Errorf("-with %q: error %v", bad, err)
		}
	}
}
