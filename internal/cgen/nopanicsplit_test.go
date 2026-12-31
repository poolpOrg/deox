package cgen

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/poolpOrg/deox/internal/framesplit"
	"github.com/poolpOrg/deox/internal/target"
)

// asBuilt is a generated unit as the driver compiles it: measured, and
// every function too large for the prologue check split
// (internal/framesplit, #2358), C or IR. What a test reads of the
// generator's output before the split once saw no wrapper: a @nopanic
// body split, its wrapper's check able to panic, passed TestNopanicStack
// (#2396). The split's own check of the result (framesplit.CheckedReach)
// fails the test as it fails a build.
func asBuilt(t *testing.T, text string, ir bool) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "u.c")
	include := ""
	if ir {
		src = filepath.Join(dir, "u.ll")
	} else {
		var fail string
		if _, include, fail = sharedRuntimeObject(target.HostCCEnv(target.OnPath), []string{"-std=gnu11", "-O1"}); fail != "" {
			t.Fatal(fail)
		}
	}
	var compiled string
	compile := func(tmp, _ string) (string, error) {
		data, err := os.ReadFile(src)
		if err != nil {
			return "", err
		}
		compiled = string(data)
		args := []string{"-O1", "-std=gnu11", "-fstack-usage", "-c", "-I", include, "-o", tmp, src}
		cc := target.HostCCEnv(target.OnPath)
		if ir {
			args, cc = []string{"-O2", "-fstack-usage", "-c", "-Wno-override-module", "-o", tmp, src}, clangPath()
		}
		out, err := exec.Command(cc, args...).CombinedOutput()
		return string(out), err
	}
	tool := framesplit.Compiler{CC: target.HostCCEnv(target.OnPath), Args: []string{"-O1", "-std=gnu11", "-fstack-usage"}}
	if ir {
		tool = framesplit.Compiler{CC: clangPath(), Args: []string{"-O2", "-fstack-usage"}}
	}
	split := framesplit.SplitC
	if ir {
		ip := fmt.Sprintf("i%d", target.Host().PointerBits())
		split = func(c string, fns map[string]int64) (string, map[string]int64, error) {
			return framesplit.SplitIR(c, fns, ip, framesplit.HostedMargin, false)
		}
	}
	_, out, err := framesplit.Measure(func(c string) string {
		sum := sha256.Sum256([]byte(c))
		return filepath.Join(dir, hex.EncodeToString(sum[:8])+".o")
	}, framesplit.WriteTo(src), text, framesplit.HostedMargin, tool, compile, split)
	if err != nil {
		t.Fatalf("the split: %v\n%s", err, out)
	}
	return compiled
}
