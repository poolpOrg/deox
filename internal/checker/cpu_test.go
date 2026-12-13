package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/target"
)

// cpuOverlay checks std/internal/cpu for t with the file testdata/cpu/
// name among its own, where the intrinsics are in scope, and returns
// the file's name in the check and its source.
func cpuOverlay(t *testing.T, name string, tg target.Target, test bool) (*Info, []*Error, string, string) {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("testdata/cpu", name))
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.Abs(filepath.Join(stdRoot, "internal/cpu"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "zz_"+name)
	info, errs := CheckDir(Config{StdRoot: stdRoot, Target: tg, Test: test, Overlay: map[string][]byte{path: src}}, dir)
	return info, errs, path, string(src)
}

// TestCpuErrors holds @cpu's errors (docs/hwcrypto.md), each as the
// file of testdata/cpu says, for the architecture it is named after.
func TestCpuErrors(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			_, errs, path, src := cpuOverlay(t, "err_"+arch+".dx", target.Target{OS: "linux", Arch: arch}, false)
			matchErrors(t, path, src, errs)
		})
	}
}

// TestCpuTests checks which calls of a @cpu function test the CPU: one
// from a function without the features, and none from a function that
// has them, nor under if cpu.X() for each it lacks, nor in a closure
// there.
func TestCpuTests(t *testing.T) {
	info, errs, path, _ := cpuOverlay(t, "calls_arm64_test.dx", target.Target{OS: "linux", Arch: "arm64"}, true)
	for _, e := range errs {
		t.Errorf("%v", e)
	}
	if info == nil {
		return
	}
	want := map[string]uint64{"direct": 1, "half": 8, "other": 1}
	got := map[string]uint64{}
	for fd, fo := range info.Funcs {
		if fd.Body == nil {
			continue
		}
		walkChildren(fd.Body, func(n any) bool {
			if call, ok := n.(*ast.CallExpr); ok && info.CpuTests[call] != 0 {
				if fo.Pkg != nil && strings.HasSuffix(path, "calls_arm64_test.dx") {
					got[fd.Name] |= info.CpuTests[call]
				}
			}
			return true
		})
	}
	for name, m := range want {
		if got[name] != m {
			t.Errorf("%s tests %b, want %b", name, got[name], m)
		}
	}
	for name, m := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("%s tests %b, and should test nothing", name, m)
		}
	}
}

// TestFileOneArch checks which files build for one architecture alone,
// which @cpu asks of its function's.
func TestFileOneArch(t *testing.T) {
	tg := target.Target{OS: "linux", Arch: "arm64"}
	for _, c := range []struct {
		name, src, want string
	}{
		{"k_arm64.dx", "fn f() { }\n", "arm64"},
		{"k_linux_arm64_test.dx", "fn f() { }\n", "arm64"},
		{"k.dx", "fn f() { }\n", ""},
		{"k.dx", "@build(arch == \"arm64\")\n\nfn f() { }\n", "arm64"},
		{"k.dx", "@build(arch == \"arm64\" && os == \"linux\")\n\nfn f() { }\n", "arm64"},
		{"k.dx", "@build(arch == \"arm64\" || arch == \"amd64\")\n\nfn f() { }\n", ""},
		{"k.dx", "@build(arch != \"amd64\")\n\nfn f() { }\n", ""},
		{"k.dx", "@build(os == \"linux\")\n\nfn f() { }\n", ""},
	} {
		f, err := parser.ParseFile(c.name, []byte(c.src))
		if f == nil {
			t.Fatalf("%s: %v", c.src, err)
		}
		if got := fileOneArch(f, tg, nil); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.name, c.src, got, c.want)
		}
	}
}
