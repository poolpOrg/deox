package cgen

import (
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
