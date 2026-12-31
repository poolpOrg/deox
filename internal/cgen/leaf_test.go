package cgen

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestLeafFrames holds the frame bound of every function emitted
// without a stack check to what the C compiler really allocates where
// frames are largest, at -O0 with debug information: the bound taken
// from the source must be at least twice the frame gcc reports with
// -fstack-usage, and the whole chain an unchecked function may run
// must fit the budget. The programs are a test of leaves written for
// it and the hashes, whose inner functions are what the rule is for.
func TestLeafFrames(t *testing.T) {
	needCC(t)
	if out, err := exec.Command(target.HostCCEnv(target.OnPath), "--version").Output(); err != nil || !strings.Contains(string(out), "Free Software Foundation") {
		t.Skip("-fstack-usage is gcc's")
	}
	for _, file := range []string{"../checker/testdata/ok/leafstack.dx", "testdata/hashes.dx", "testdata/pubkey.dx"} {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, file, src)
		if len(errs) > 0 {
			t.Fatalf("%s: %v", file, errs[0])
		}
		needs := map[string]int{}
		leafSink = func(name string, need int) { needs[name] = need }
		c, err := Generate(info)
		leafSink = nil
		if err != nil {
			t.Fatal(err)
		}
		if len(needs) == 0 {
			t.Errorf("%s: no function goes without a stack check", file)
			continue
		}
		dir := t.TempDir()
		h, _ := Runtime()
		for fname, content := range map[string]string{"deox.h": h, "prog.c": c} {
			if err := os.WriteFile(filepath.Join(dir, fname), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		args := append([]string{"-std=gnu11", "-O0", "-g", "-fstack-usage", "-Wno-unused", "-Wno-parentheses-equality", "-I", dir}, AsmFlags(info.Target, c)...)
		cmd := exec.Command(target.HostCCEnv(target.OnPath), append(args, "-c", "prog.c", "-o", "prog.o")...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: cc: %v\n%s", file, err, out)
		}
		su, err := os.ReadFile(filepath.Join(dir, "prog.su"))
		if err != nil {
			t.Fatal(err)
		}
		seen := 0
		for _, line := range strings.Split(string(su), "\n") {
			// file:line:col:function<TAB>bytes<TAB>kind
			fields := strings.Split(line, "\t")
			if len(fields) < 2 {
				continue
			}
			name := fields[0][strings.LastIndexByte(fields[0], ':')+1:]
			need, ok := needs[name]
			if !ok {
				continue
			}
			seen++
			frame, _ := strconv.Atoi(fields[1])
			if need > leafBudget {
				t.Errorf("%s: %s may use %d bytes, over the budget of %d", file, name, need, leafBudget)
			}
			if 2*frame > need {
				t.Errorf("%s: %s has a frame of %d bytes at -O0 and a bound of %d: the bound must be twice the frame", file, name, frame, need)
			}
		}
		if seen == 0 {
			t.Errorf("%s: none of the %d unchecked functions is in the stack usage file", file, len(needs))
		}
		t.Logf("%s: %d functions without a stack check", file, seen)
	}
}

// TestLeafFramesCompilers holds TestLeafFrames' rule, a leaf's bound at
// least twice its real frame, wherever the leaf budget is used, which
// TestLeafFrames' host gcc at -O0 alone did not show: host gcc and
// clang at -O0 and -O2, and the none targets' builds (none/arm,
// none/riscv32) with clang, on both backends. The C unit's frames are
// -fstack-usage's, the IR's clang's own; the bound is cgen's
// (leafSink), and an IR function that checks once its frame is known
// is not a leaf. A function's frame is the largest of its copies with
// the pieces split out of it added, as framesplit.MeasuredNeeds counts
// it. testdata/leafnone.dx is std's ciphers and hashes on a
// none target, the other programs needing tasks or a system there. A
// leaf inlined whole has no frame of its own and is not read: its
// frame is its caller's. When written, the largest frame was 0.32 of
// its bound on the host (gcc -O0, sha512's start) and 0.28 on none
// (arm's LLVM at -O0, chacha's wide); blake2's start_b, of bound
// 8,176, a leaf on the host alone since a none target's budget is
// 7,936 (#2457), 0.19 at -O0 and 0.04 at -O2 there (the leader's box on
// #2418). Without the compiler, or a clang that builds for the target,
// a row skips.
func TestLeafFramesCompilers(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles three programs per compiler, level and target")
	}
	for _, tc := range []struct{ name, cc, tg string }{
		{"host-gcc", "gcc", ""}, {"host-clang", "clang", ""},
		{"none-arm", "clang", "none/arm"}, {"none-riscv32", "clang", "none/riscv32"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cc, err := exec.LookPath(tc.cc)
			if err != nil {
				t.Skipf("no %s", tc.cc)
			}
			if tc.cc == "gcc" {
				if out, err := exec.Command(cc, "--version").Output(); err != nil || !strings.Contains(string(out), "Free Software Foundation") {
					t.Skip("gcc is not gcc")
				}
			}
			var tg target.Target
			var cross []string
			if tc.tg != "" {
				if tg, err = target.Parse(tc.tg); err != nil {
					t.Fatal(err)
				}
				cross = []string{"--target=" + tg.Triple()}
				probe := exec.Command(cc, append(append([]string{}, cross...), "-ffreestanding", "-c", "-o", os.DevNull, "-x", "c", "-")...)
				probe.Stdin = strings.NewReader("int x;\n")
				if probe.Run() != nil {
					t.Skipf("no %s that builds for %s", tc.cc, tg.Triple())
				}
			}
			checked := 0
			for _, file := range []string{"../checker/testdata/ok/leafstack.dx", "testdata/hashes.dx", "testdata/pubkey.dx", "testdata/leafnone.dx"} {
				src, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: tg}, file, src)
				if len(errs) > 0 && tc.tg != "" {
					// leafstack.dx starts tasks, which a none target has not.
					t.Logf("%s: not for %s: %v", file, tc.tg, errs[0])
					continue
				}
				if len(errs) > 0 {
					t.Fatalf("%s: %v", file, errs[0])
				}
				checked++
				needs := map[string]int{}
				leafSink = func(name string, need int) { needs[name] = need }
				c, err := Generate(info)
				leafSink = nil
				if err != nil {
					t.Fatal(err)
				}
				units := map[string]string{"prog.c": c}
				if tc.cc == "clang" {
					if _, ll, err := GenerateLLVM(info); err == nil {
						units["prog.ll"] = ll
					} else {
						t.Fatalf("%s: the LLVM backend: %v", file, err)
					}
				}
				dir := t.TempDir()
				h, _ := RuntimeFor(tg)
				os.WriteFile(filepath.Join(dir, "deox.h"), []byte(h), 0o644)
				for _, level := range []string{"-O0", "-O2"} {
					for unit, text := range units {
						os.WriteFile(filepath.Join(dir, unit), []byte(text), 0o644)
						args := append(append([]string{}, cross...), level, "-fstack-usage", "-c", unit, "-o", "prog.o")
						if strings.HasSuffix(unit, ".c") {
							args = append(append(args, "-std=gnu11", "-g", "-Wno-unused", "-Wno-parentheses-equality", "-Wno-unknown-warning-option", "-I", dir), append(tg.CFlags(), AsmFlags(tg, c)...)...)
						} else {
							args = append(args, tg.ArchFlags()...)
						}
						cmd := exec.Command(cc, args...)
						cmd.Dir = dir
						if out, err := cmd.CombinedOutput(); err != nil {
							t.Fatalf("%s %s %s: %v\n%s", file, unit, level, err, out)
						}
						su, err := os.ReadFile(filepath.Join(dir, "prog.su"))
						if err != nil {
							t.Fatal(err)
						}
						// A function's frame: the largest of its copies (its
						// name, a .constprop, an .isra), and the pieces split
						// out of it (.part, .cold), which run under its frame,
						// added, as framesplit.MeasuredNeeds counts them
						// (syntax's review).
						copies, parts := map[string]int{}, map[string]int{}
						for _, line := range strings.Split(string(su), "\n") {
							fields := strings.Split(line, "\t")
							if len(fields) < 2 {
								continue
							}
							full := fields[0][strings.LastIndexByte(fields[0], ':')+1:]
							name, rest, _ := strings.Cut(full, ".")
							frame, _ := strconv.Atoi(fields[1])
							if strings.Contains("."+rest, ".part") || strings.Contains("."+rest, ".cold") {
								parts[name] += frame
							} else {
								copies[name] = max(copies[name], frame)
							}
						}
						for name, n := range parts {
							copies[name] += n
						}
						worst, worstName, seen := 0.0, "", 0
						for name, frame := range copies {
							ir := strings.HasPrefix(name, "ll_")
							need, ok := needs[strings.TrimPrefix(name, "ll_")]
							if !ok || (ir && irChecks(text, name)) {
								continue
							}
							seen++
							if r := float64(frame) / float64(need); r > worst {
								worst, worstName = r, fmt.Sprintf("%s %d/%d", name, frame, need)
							}
							if 2*frame > need {
								t.Errorf("%s %s %s: %s has a frame of %d bytes and a bound of %d: the bound must be twice the frame", file, unit, level, name, frame, need)
							}
						}
						switch {
						case seen == 0:
							// Not a pass on substance: no frame to hold.
							t.Logf("%s %s %s: no leaf has a frame of its own: every one was inlined into its callers", filepath.Base(file), unit, level)
						case worstName == "":
							t.Logf("%s %s %s: %d leaves, each with a frame of 0 bytes", filepath.Base(file), unit, level, seen)
						default:
							t.Logf("%s %s %s: %d leaves, the largest frame of its bound %.2f (%s)", filepath.Base(file), unit, level, seen, worst, worstName)
						}
					}
				}
			}
			if checked == 0 {
				t.Errorf("no program checks for %s", tc.tg)
			}
		})
	}
}

// irChecks reports whether the IR definition of name in ll checks the
// stack, which a leaf the C unit leaves unchecked may still do in IR
// once its frame is known.
func irChecks(ll, name string) bool {
	i := strings.Index(ll, " @"+name+"(")
	if i < 0 {
		return false
	}
	end := strings.Index(ll[i:], "\n}\n")
	if end < 0 {
		return false
	}
	return strings.Contains(ll[i:i+end], "stack.over")
}
