package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// TestParallelUnits checks that compiling the units side by side
// changes nothing a build gives: the same executable with one compiler
// at a time and with many, and, when every unit fails, the same report,
// of the first unit, whichever compiler finished first. The compiler
// that fails takes longer the earlier its unit, so that with many at a
// time the last unit fails first.
func TestParallelUnits(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the failing compiler is a shell script")
	}
	t.Parallel()
	dir := t.TempDir()
	src, _ := filepath.Abs("../../examples/mk.aj")
	std, _ := filepath.Abs("../../std")
	run := func(cc string, jobs string) (string, []byte, error) {
		t.Helper()
		out := filepath.Join(dir, "mk-"+jobs)
		cmd := exec.Command(driver(t), "build", "-j", jobs, "-o", out, src)
		cmd.Env = append(os.Environ(), "ALJUNA_CACHE="+filepath.Join(dir, "cache-"+jobs), "ALJUNA_STD="+std, "TMPDIR="+filepath.Join(dir, "tmp-"+jobs))
		if cc != "" {
			cmd.Env = append(cmd.Env, "CC="+cc)
		}
		os.MkdirAll(filepath.Join(dir, "tmp-"+jobs), 0o755)
		msg, err := cmd.CombinedOutput()
		bin, _ := os.ReadFile(out)
		return string(msg), bin, err
	}
	_, one, err := run("", "1")
	if err != nil {
		t.Fatal(err)
	}
	_, many, err := run("", "16")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(one, many) {
		t.Error("-j 1 and -j 16 built different executables")
	}

	failing := filepath.Join(dir, "cc")
	script := `#!/bin/sh
for a in "$@"; do
	case $a in
	*/u[0-9]*.c)
		n=${a##*/u}; n=${n%.c}
		sleep $(( n < 10 ? 10 - n : 0 ))e-1 2>/dev/null || sleep 1
		echo "$a: error: unit $n refused" >&2
		exit 1 ;;
	esac
done
exec cc "$@"
`
	if err := os.WriteFile(failing, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	paths := regexp.MustCompile(`/[^ :]*/`)
	var reports []string
	for _, jobs := range []string{"1", "16"} {
		msg, _, err := run(failing, jobs)
		if err == nil {
			t.Fatalf("-j %s: the build succeeded with a compiler that fails", jobs)
		}
		reports = append(reports, paths.ReplaceAllString(msg, "/…/"))
		kept, err := os.ReadFile(filepath.Join(dir, "tmp-"+jobs, "aljuna-last-build.c"))
		if err != nil {
			t.Fatalf("-j %s: the generated C was not kept: %v", jobs, err)
		}
		if len(kept) == 0 {
			t.Errorf("-j %s: the kept C is empty", jobs)
		}
	}
	if reports[0] != reports[1] {
		t.Errorf("-j 1 and -j 16 report different failures:\n%s\n---\n%s", reports[0], reports[1])
	}
	if strings.Count(reports[1], "refused") != 1 || !strings.Contains(reports[1], "unit 0 refused") {
		t.Errorf("the report is not of the first unit alone:\n%s", reports[1])
	}
}
