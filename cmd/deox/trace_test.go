package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/target"
)

// TestNeedsFramePointers: release code keeps frame pointers exactly
// where the runtime has nothing else to find a panic's frames with.
func TestNeedsFramePointers(t *testing.T) {
	cases := []struct {
		target string
		want   bool
	}{
		{"linux-musl/amd64", true},
		{"openbsd/amd64", true},
		{"freebsd/amd64", true},
		{"netbsd/amd64", true},
		{"darwin/amd64", false}, // macOS keeps them itself
		{"darwin/arm64", false},
		{"linux/arm64", false}, // so does arm64
		{"linux-musl/arm64", false},
		{"openbsd/arm64", false},
		{"linux/riscv64", true}, // the runtime walks the frame records
		{"linux/arm", true},
	}
	for _, tc := range cases {
		tg, err := target.Parse(tc.target)
		if err != nil {
			t.Fatal(err)
		}
		if tg.IsHost() {
			continue // asks the compiler, below
		}
		got := toolchain{target: tg.Resolve(), cross: true, cc: []string{"cc"}}.needsFramePointers()
		if got != tc.want {
			t.Errorf("%s: frame pointers %v, want %v", tc.target, got, tc.want)
		}
	}
	// A cross build for glibc has had its headers checked.
	if (toolchain{target: target.Target{OS: "linux", Arch: "amd64"}, cross: true, cc: []string{"cc"}}).needsFramePointers() {
		t.Error("linux/amd64, cross: frame pointers though glibc has an unwinder")
	}
	// This machine: the compiler says which C library it has.
	if h := target.Host(); h.OS == "linux" && h.Arch == "amd64" {
		if _, err := exec.LookPath("cc"); err == nil {
			got := toolchain{target: h, cc: []string{"cc"}}.needsFramePointers()
			if want := isMusl(t); got != want {
				t.Errorf("this machine: frame pointers %v, but its C library is musl: %v", got, want)
			}
		}
		if _, err := exec.LookPath("musl-gcc"); err == nil {
			if !(toolchain{target: h, cc: []string{"musl-gcc"}}).needsFramePointers() {
				t.Error("CC=musl-gcc for this machine: no frame pointers, and musl has no unwinder")
			}
		}
	}
}

// TestFramePointersAttribute: every definition of an IR unit gets the
// attribute and nothing else changes.
func TestFramePointersAttribute(t *testing.T) {
	in := "declare void @f(i64)\ndefine i64 @ll_dxf_g(i64 %p_n) {\nentry:\n\tret i64 0\n}\n\ndefine internal void @llu_g(ptr %frame) {\nentry:\n\tret void\n}\n"
	want := "declare void @f(i64)\ndefine i64 @ll_dxf_g(i64 %p_n) \"frame-pointer\"=\"all\" {\nentry:\n\tret i64 0\n}\n\ndefine internal void @llu_g(ptr %frame) \"frame-pointer\"=\"all\" {\nentry:\n\tret void\n}\n"
	if got := cgen.FramePointers(in); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestFramePointersWithAttributes: a definition that already has
// attributes (@noinline, @cold, @inline's hint) gets the frame pointer
// too, before a debug location, and one that says already is left as
// it is. Only a bare definition got it: one with attributes kept no
// frame record in a -profile build, and a walk of the chain from a
// function it called skipped its caller (#2182).
func TestFramePointersWithAttributes(t *testing.T) {
	in := "define void @ll_dxf_a() noinline {\n}\n" +
		"define void @ll_dxf_b() cold noinline {\n}\n" +
		"define internal void @ll_dxf_c() inlinehint !dbg !7 {\n}\n" +
		"define void @ll_dxf_d() \"frame-pointer\"=\"all\" {\n}\n"
	want := "define void @ll_dxf_a() noinline \"frame-pointer\"=\"all\" {\n}\n" +
		"define void @ll_dxf_b() cold noinline \"frame-pointer\"=\"all\" {\n}\n" +
		"define void @ll_dxf_c() inlinehint \"frame-pointer\"=\"all\" !dbg !7 {\n}\n" +
		"define void @ll_dxf_d() \"frame-pointer\"=\"all\" {\n}\n"
	if got := cgen.FramePointers(in); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestFrameRecordsAttribute: on arm64 every definition of an IR unit
// keeps a frame record unless it is a leaf, as clang's C does; one that
// says already, and a debug location, are left where they are.
func TestFrameRecordsAttribute(t *testing.T) {
	in := "declare void @f(i64)\ndefine i64 @ll_dxf_g(i64 %p_n) {\nentry:\n\tret i64 0\n}\n\ndefine internal void @llu_g(ptr %frame) \"frame-pointer\"=\"all\" {\n}\n\ndefine void @ll_dxf_h() noinline !dbg !7 {\n}\n"
	want := "declare void @f(i64)\ndefine i64 @ll_dxf_g(i64 %p_n) \"frame-pointer\"=\"non-leaf\" {\nentry:\n\tret i64 0\n}\n\ndefine internal void @llu_g(ptr %frame) \"frame-pointer\"=\"all\" {\n}\n\ndefine void @ll_dxf_h() noinline \"frame-pointer\"=\"non-leaf\" !dbg !7 {\n}\n"
	if got := cgen.FrameRecords(in); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestPanicTraceMusl: a release build against musl, which has no
// backtrace() and whose compiler wrapper cannot link libgcc's unwinder,
// still prints the frames of a panic, in the main task and in a spawned
// one, under both backends. A release build may inline inner, called
// once, into outer, as TestPanicTrace allows; outer and what called it
// are the frames the trace cannot lose.
func TestPanicTraceMusl(t *testing.T) {
	// musl-gcc wraps the host's own gcc: it builds for this machine's
	// architecture, linux-musl/amd64 or linux-musl/arm64.
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("musl-gcc is tested on linux/amd64 and linux/arm64: untested on this host")
	}
	if _, err := exec.LookPath("musl-gcc"); err != nil {
		t.Skip("no musl-gcc")
	}
	backends := []string{"c"}
	if _, err := llvmClang(); err == nil {
		backends = append(backends, "llvm")
	}
	cache := sharedCache(t)
	for _, backend := range backends {
		bin := filepath.Join(t.TempDir(), "prog")
		if out, err := deox(t, cache, []string{"CC=musl-gcc"}, "build", "-backend="+backend, "-target", "linux-musl/"+runtime.GOARCH, "-o", bin, "testdata/debug.dx"); err != nil {
			t.Fatalf("%s backend: %v\n%s", backend, err, out)
		}
		for mode, frames := range map[string][]string{
			"main":    {"outer", "main"},
			"task":    {"outer", "worker"},
			"closure": {"outer"},
		} {
			got := runPanic(t, bin, nil, mode)
			if !strings.HasPrefix(got, "panic: boom") {
				t.Errorf("%s backend, %s: no panic message first in:\n%s", backend, mode, got)
			}
			at := 0
			for _, f := range frames {
				// The C backend's names carry the package; the LLVM
				// backend's do not.
				i := strings.Index(got[at:], f+"\n")
				if i < 0 || !strings.Contains(got[at:at+i], "  at ") {
					t.Errorf("%s backend, %s: no frame of %s, in order, in:\n%s", backend, mode, f, got)
					break
				}
				at += i
			}
		}
	}
}

// TestPanicTraceLLVM: a program built by the LLVM backend names its
// frames as one built by the C backend does, package.function, <closure>
// and <closure>, though it is built as one unit whose functions are
// all static. A profile reads the same names.
func TestPanicTraceLLVM(t *testing.T) {
	if _, err := llvmClang(); err != nil {
		t.Skip("no clang")
	}
	bin, _ := buildProgram(t, sharedCache(t), "-backend=llvm")
	frame := regexp.MustCompile(`^  at (main\.[A-Za-z_.]+|<closure>)$`)
	for mode, msg := range map[string]string{"main": "panic: boom n=6\n", "task": "panic: boom n=8\n", "closure": "panic: boom n=10\n", "apply": "panic: boom n=5\n"} {
		got := runPanic(t, bin, nil, mode)
		if !strings.HasPrefix(got, msg+"  at main.") {
			t.Errorf("%s: the trace does not open with the message and a function of the program:\n%s", mode, got)
			continue
		}
		for _, line := range strings.Split(strings.TrimSuffix(got[len(msg):], "\n"), "\n") {
			if !frame.MatchString(line) {
				t.Errorf("%s: not a frame as the C backend names it: %q", mode, line)
			}
		}
	}
}

// TestPanicTraceInline: in a debug build a panic under an @inline
// function names every function that has a frame once, with its line. The LLVM backend used to lose the frame whose
// source-name alias came first in the symbol table, and to print the C
// entry of main as a frame of its own with no line.
func TestPanicTraceInline(t *testing.T) {
	src, err := filepath.Abs("testdata/inlinetrace.dx")
	if err != nil {
		t.Fatal(err)
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	backends := []string{"c"}
	if _, err := llvmClang(); err == nil {
		backends = append(backends, "llvm")
	}
	for _, backend := range backends {
		bin := filepath.Join(t.TempDir(), "prog")
		cmd := exec.Command(driver(t), "build", "-g", "-backend="+backend, "-o", bin, src)
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: build -g: %v\n%s", backend, err, out)
		}
		got := runPanic(t, bin, nil)
		want := "panic: too many\n" +
			"  at main.limit (" + src + ":4)\n" +
			"  at main.mid (" + src + ":9)\n" +
			"  at main.outer (" + src + ":13)\n" +
			"  at main.main (" + src + ":18)\n"
		if got != want {
			t.Errorf("%s: trace:\n%s\nwant:\n%s", backend, got, want)
		}
	}
}
