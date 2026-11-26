package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/checker"
	"github.com/poolpOrg/aljunalang/internal/target"
)

// orderPrograms are the programs whose output shows the order their
// operands were evaluated in.
var orderPrograms = []string{
	"evalorder.aj",
	"evalorder2.aj",
	"temporder.aj",
	"opborrows.aj",
	"exittemps.aj",
	"params.aj",
	"ordertraps.aj",
}

// orderCompilers are the C compilers the order is checked under:
// $ALJUNA_TEST_CC, a list separated by spaces, or gcc and clang, those
// of the two that are installed.
func orderCompilers() []string {
	var out []string
	names := strings.Fields(os.Getenv("ALJUNA_TEST_CC"))
	if len(names) == 0 {
		names = []string{"gcc", "clang"}
	}
	for _, cc := range names {
		if _, err := exec.LookPath(cc); err == nil {
			out = append(out, cc)
		}
	}
	return out
}

// TestEvalOrderCompilers builds the order-sensitive programs with
// every C compiler at hand, optimised and not, and holds the builds to
// one output; TestPrograms holds that output to the order the language
// defines (SPEC §2.9). C leaves open the order of a call's arguments and of an
// operator's operands, and compilers choose differently: gcc evaluates
// arguments from the last on x86-64 and arm64, clang from the first.
// An operand the generator left unpinned shows as soon as two of them
// are asked: `n += bump(&n)` was `n = add(n, bump(&n))` in C, right
// under gcc and wrong under clang.
func TestEvalOrderCompilers(t *testing.T) {
	compilers := orderCompilers()
	if len(compilers) < 2 {
		t.Skipf("one C compiler or none (%v): the order is held by TestPrograms alone", compilers)
	}
	h, rt := Runtime()
	host := target.Host()
	for _, name := range orderPrograms {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("..", "checker", "testdata", "ok", name)
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, path, src)
			if len(errs) > 0 {
				t.Fatalf("check: %v", errs[0])
			}
			c, err := Generate(info)
			if err != nil {
				t.Fatalf("generate: %v", err)
			}
			dir := t.TempDir()
			for fname, content := range map[string]string{"aj.h": h, "aj.c": rt, "prog.c": c} {
				if err := os.WriteFile(filepath.Join(dir, fname), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			// The runtime does not depend on the program's order: one
			// object of it per compiler.
			first, firstBy := "", ""
			for _, cc := range compilers {
				rtObj := filepath.Join(dir, "aj."+cc+".o")
				flags := append(append([]string{"-std=gnu11"}, host.ThreadFlags()...), host.CFlags()...)
				flags = append(flags, "-Wno-unused", "-Wno-parentheses-equality", "-I", dir)
				if out, err := exec.Command(cc, append(append([]string{"-O1", "-c", "-o", rtObj}, flags...), filepath.Join(dir, "aj.c"))...).CombinedOutput(); err != nil {
					t.Fatalf("%s: compiling the runtime: %v\n%s", cc, err, out)
				}
				for _, level := range []string{"-O0", "-O2"} {
					bin := filepath.Join(dir, "prog."+cc+level+host.ExeSuffix())
					args := append(append([]string{level, "-o", bin}, flags...), filepath.Join(dir, "prog.c"), rtObj, "-lm")
					args = append(args, host.LDFlags()...)
					if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
						t.Fatalf("%s %s: %v\n%s", cc, level, err, out)
					}
					run := exec.Command(bin)
					run.Dir = dir
					out, _ := run.CombinedOutput()
					if first == "" {
						first, firstBy = string(out), cc+" "+level
						continue
					}
					if string(out) != first {
						t.Errorf("%s %s and %s disagree on %s: the generated C leaves an order open.\n%s:\n%s\n%s %s:\n%s", cc, level, firstBy, name, firstBy, first, cc, level, out)
					}
				}
			}
		})
	}
}
