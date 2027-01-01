package framesplit

import (
	"crypto/sha256"
	"debug/elf"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/target"
)

// TestParse reads both compilers' lines: gcc's file:line:col:name and
// clang's file:line:name, with their qualifiers.
func TestParse(t *testing.T) {
	data := "prog.c:12:5:dxe_main_f_big\t131088\tstatic\n" +
		"prog.c:20:dxe_main_f_small\t48\tstatic\n" +
		"deox.c:3:dx_rt_stat\t320\tdynamic,bounded\n" +
		"prog.c:40:7:dxh_drop_crypto_aes_Cipher\t64\tdynamic\n"
	got, err := Parse([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	want := []Frame{
		{Func: "dxe_main_f_big", Where: "prog.c:12:5", Bytes: 131088},
		{Func: "dxe_main_f_small", Where: "prog.c:20", Bytes: 48},
		{Func: "dx_rt_stat", Where: "deox.c:3", Bytes: 320, Dynamic: true, Bounded: true},
		{Func: "dxh_drop_crypto_aes_Cipher", Where: "prog.c:40:7", Bytes: 64, Dynamic: true},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d frames, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("frame %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
	if _, err := Parse([]byte("no tabs here\n")); err == nil {
		t.Error("a line without three fields was read")
	}
}

// TestCheck: a function that is not split is held to the threshold, a
// split body to its frame and the margin, a scrub entry's frame counts
// its pad, and dx_scrub_below is exempt.
func TestCheck(t *testing.T) {
	frames := []Frame{
		{Func: "small", Bytes: 1000},
		{Func: "big", Bytes: 40000},
		{Func: "big" + BodySuffix, Bytes: 140000},
		{Func: "grew" + BodySuffix, Bytes: 300000},
		{Func: "entry", Bytes: 32500, Dynamic: true},
		{Func: "dx_scrub_below", Bytes: 64, Dynamic: true},
		// Wrappers: a few words, or a frame of copies (over WrapperMax).
		{Func: "lean", Bytes: 24},
		{Func: "copying", Bytes: 131080},
		// An inline copy's standalone definition is not checked (Inlined
		// shows that nothing calls it).
		{Func: "big" + InlineSuffix, Bytes: 140000},
	}
	bodies := map[string]int64{"big" + BodySuffix: 131072, "grew" + BodySuffix: 131072, "lean" + BodySuffix: 131072, "copying" + BodySuffix: 131072}
	over := Check(frames, 32768, 65536, bodies)
	var names []string
	for _, o := range over {
		names = append(names, o.Func)
	}
	if got, want := strings.Join(names, " "), "big copying entry grew"+BodySuffix; got != want {
		t.Errorf("over: %q, want %q", got, want)
	}
}

// TestSanitizedWrappers: under AddressSanitizer a wrapper may take as
// much as a function that is not split, the threshold, since ASan copies
// the parameters its body takes by address into its frame (#2439,
// std/net/quic's client_machine: 832 bytes against 592); without it,
// or with ASan taken out again, the allowance stays. A body's limit
// does not move, and a wrapper over the threshold is still refused.
func TestSanitizedWrappers(t *testing.T) {
	frames := []Frame{
		{Func: "quic", Bytes: 832},
		{Func: "quic" + BodySuffix, Bytes: 40000},
		{Func: "huge", Bytes: 40000},
		{Func: "grew" + BodySuffix, Bytes: 300000},
	}
	bodies := map[string]int64{
		"quic" + BodySuffix: 36912, "quic" + allowanceKey: WrapperAllowance(5),
		"huge" + BodySuffix: 36912, "grew" + BodySuffix: 131072,
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, "grew" + BodySuffix + " huge quic"},
		{[]string{"-O0", "-fsanitize=undefined"}, "grew" + BodySuffix + " huge quic"},
		{[]string{"-fsanitize=address"}, "grew" + BodySuffix + " huge"},
		{[]string{"-fsanitize=address,undefined", "-g"}, "grew" + BodySuffix + " huge"},
		{[]string{"-fsanitize=hwaddress"}, "grew" + BodySuffix + " huge"},
		{[]string{"-fsanitize=address", "-fno-sanitize=address"}, "grew" + BodySuffix + " huge quic"},
		{[]string{"-fsanitize=address", "-fno-sanitize=all"}, "grew" + BodySuffix + " huge quic"},
		{[]string{"-fsanitize-coverage=trace-pc"}, "grew" + BodySuffix + " huge quic"},
	} {
		var names []string
		for _, o := range Check(frames, 32768, 65536, SanitizedWrappers(bodies, c.args, 32768)) {
			names = append(names, o.Func)
		}
		if got := strings.Join(names, " "); got != c.want {
			t.Errorf("%q: over %q, want %q", c.args, got, c.want)
		}
	}
	if bodies["quic"+allowanceKey] != WrapperAllowance(5) {
		t.Errorf("SanitizedWrappers changed the split's own map")
	}
}

const unit = `#include <stdint.h>
typedef int64_t dx_int;
typedef struct { dx_int a[4096]; } dxt_arr4096_int;
static dx_int dxe_main_f_big(dx_int p_k, dxt_arr4096_int *restrict p_x);
static void dxe_main_f_fill(dx_int p_k);
static dx_int dxe_main_f_byval(dxt_arr4096_int p_a, dx_int p_k);
struct dxfr_byval { dx_int p_a; };

static dx_int dxe_main_f_big(dx_int p_k, dxt_arr4096_int *restrict p_x) {
	DX_STACK_CHECK();
	dxt_arr4096_int a_1 = *p_x;
	a_1.a[p_k & 4095] = p_k;
	return a_1.a[(p_k + 1) & 4095];
}

static void dxe_main_f_fill(dx_int p_k) {
	DX_STACK_CHECK();
	volatile dxt_arr4096_int a_1;
	a_1.a[p_k & 4095] = p_k;
	(void)a_1.a[0];
}

static dx_int dxe_main_f_byval(dxt_arr4096_int p_a, dx_int p_k) {
	DX_STACK_CHECK();
	dxe_main_f_fill(p_k);
	/* the parameter's name in a comment: p_a, isn't renamed */
	struct dxfr_byval f_ = { .p_a = p_k };
	f_.p_a += (dx_int)sizeof("p_a");
	p_a.a[p_k & 4095] = p_k;
	return p_a.a[(p_k + 3) & 4095] + f_.p_a;
}

dx_int use(dx_int k, dxt_arr4096_int *x) { dxe_main_f_fill(k); return dxe_main_f_big(k, x) + dxe_main_f_byval(*x, k); }
void dxb_1_first(dxt_arr4096_int *out, dxt_arr4096_int const *a0) { if (a0->a[0]) { *out = *a0; } }
void dxc_c3(dx_int a0) { dxe_main_f_fill(a0); }
`

// TestSplitC splits a function that returns a value and one that does
// not: the wrapper keeps the name and signature and calls the body
// through its parameters; the body is new, and the output compiles.
func TestSplitC(t *testing.T) {
	got, bodies, err := SplitC(unit, map[string]int64{"dxe_main_f_big": 32800, "dxe_main_f_fill": 32800, "dxb_1_first": 32800, "dxc_c3": 32800, "dxe_main_f_byval": 32800})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"static DX_FRAME_BODY dx_int dxe_main_f_big" + BodySuffix + "(dx_int p_k, dxt_arr4096_int *restrict p_x) {\n\tDX_STACK_CHECK();",
		"static dx_int dxe_main_f_big(dx_int p_k, dxt_arr4096_int *restrict p_x) {\n\tDX_FRAME_NEED(32800);\n\treturn dxe_main_f_big" + BodySuffix + "(p_k, p_x);\n}\n",
		"static void dxe_main_f_fill(dx_int p_k) {\n\tDX_FRAME_NEED(32800);\n\tdxe_main_f_fill" + BodySuffix + "(p_k);\n}\n",
		// The one-line definitions of the LLVM backend's bridges and
		// thunks; the call of dxe_main_f_fill in dxc_c3 is not its header.
		"static DX_FRAME_BODY void dxb_1_first" + BodySuffix + "(dxt_arr4096_int *out, dxt_arr4096_int const *a0) { if (a0->a[0]) { *out = *a0; } }\n",
		"void dxb_1_first(dxt_arr4096_int *out, dxt_arr4096_int const *a0) {\n\tDX_FRAME_NEED(32800);\n\tdxb_1_first" + BodySuffix + "(out, a0);\n}\n",
		// dxc_c3's body calls dxe_main_f_fill's inline copy, declared
		// before it: the fill's frame merges into the body's, as it did
		// before the split, and the body's wrapper checks the whole.
		"DX_FRAME_COPY void dxe_main_f_fill" + InlineSuffix + "(dx_int p_k);\nstatic DX_FRAME_BODY void dxc_c3" + BodySuffix + "(dx_int a0) { dxe_main_f_fill" + InlineSuffix + "(a0); }\n",
		"DX_FRAME_COPY void dxe_main_f_fill" + InlineSuffix + "(dx_int p_k) {\n\tDX_STACK_CHECK();",
		// A structure passed by value reaches the body by its address,
		// under its own name, which stands for it there; the copy's
		// prototype comes before that name is defined.
		// Its uses are rewritten, a field of the frame's structure, which
		// cgen declares outside the function, a comment and a string of
		// the same name are not (net/quic's f_.p_setup).
		"DX_FRAME_COPY void dxe_main_f_fill" + InlineSuffix + "(dx_int p_k);\nstatic DX_FRAME_BODY dx_int dxe_main_f_byval" + BodySuffix + "(dxt_arr4096_int *restrict " + ParamPrefix + "p_a, dx_int p_k) {\n\tDX_STACK_CHECK();\n\tdxe_main_f_fill" + InlineSuffix + "(p_k);\n\t/* the parameter's name in a comment: p_a, isn't renamed */\n\tstruct dxfr_byval f_ = { .p_a = p_k };\n\tf_.p_a += (dx_int)sizeof(\"p_a\");\n\t(*" + ParamPrefix + "p_a).a[p_k & 4095] = p_k;\n\treturn (*" + ParamPrefix + "p_a).a[(p_k + 3) & 4095] + f_.p_a;\n}\n",
		"static dx_int dxe_main_f_byval(dxt_arr4096_int p_a, dx_int p_k) {\n\tDX_FRAME_NEED(32800);\n\treturn dxe_main_f_byval" + BodySuffix + "(&p_a, p_k);\n}\n",
		// use, which is not split, still calls the wrappers.
		"dx_int use(dx_int k, dxt_arr4096_int *x) { dxe_main_f_fill(k); return dxe_main_f_big(k, x) + dxe_main_f_byval(*x, k); }\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the split unit lacks\n%s\nin\n%s", want, got)
		}
	}
	if countBodies(bodies) != 5 || bodies["dxe_main_f_big"+BodySuffix] != 32800 {
		t.Errorf("bodies: %v", bodies)
	}
	if _, _, err := SplitC(unit, map[string]int64{"dxe_main_f_missing": 1}); err == nil {
		t.Error("a function the unit does not define was split")
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no cc to compile the split unit")
	}
	src := filepath.Join(t.TempDir(), "u.c")
	defs := "#define DX_STACK_CHECK() ((void)0)\n#define DX_FRAME_NEED(n) ((void)(n))\n#define DX_FRAME_BODY __attribute__((noinline))\n#define DX_FRAME_COPY static inline __attribute__((always_inline))\n"
	if err := os.WriteFile(src, []byte(defs+got), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-std=c11", "-Wall", "-Werror", "-c", "-o", src+".o", src).CombinedOutput(); err != nil {
		t.Errorf("the split unit does not compile: %v\n%s", err, out)
	}
}

// irModule is a module as the LLVM backend writes one: a function with a
// large frame, taking and returning values with attributes, and a void
// one, both called by a third.
const irModule = `target triple = "x86_64-unknown-linux-gnu"

define internal fastcc noundef i64 @big(ptr noundef %p, i64 %n) #0 {
entry:
  %a = alloca [40000 x i8], align 16
  call void @llvm.memset.p0.i64(ptr %a, i8 1, i64 40000, i1 false)
  call void @sink(ptr %a)
  %q = getelementptr i8, ptr %a, i64 %n
  %v = load i8, ptr %q
  store i8 %v, ptr %p
  %r = zext i8 %v to i64
  ret i64 %r
}

define void @bigvoid() #0 {
entry:
  %a = alloca [40000 x i8], align 16
  call void @llvm.memset.p0.i64(ptr %a, i8 2, i64 40000, i1 false)
  call void @sink(ptr %a)
  ret void
}

define i64 @caller(ptr %p) {
entry:
  %r = call fastcc i64 @big(ptr %p, i64 3)
  call void @bigvoid()
  ret i64 %r
}

declare void @sink(ptr)
declare void @llvm.memset.p0.i64(ptr, i8, i64, i1)

attributes #0 = { nounwind }
`

// TestSplitIR splits two functions of an IR module, in the hosted and
// the freestanding forms: each keeps its name, linkage and signature as
// the wrapper, its body is internal and noinline, and clang compiles the
// module, where it is on the path.
func TestSplitIR(t *testing.T) {
	for _, free := range []bool{false, true} {
		out, bodies, err := SplitIR(irModule, map[string]int64{"big": 40016, "bigvoid": 40016}, "i64", 64*1024, free)
		if err != nil {
			t.Fatalf("free=%v: %v", free, err)
		}
		if countBodies(bodies) != 2 || bodies["big"+BodySuffix] != 40016 || bodies["bigvoid"+BodySuffix] != 40016 {
			t.Errorf("free=%v: bodies %v", free, bodies)
		}
		for _, want := range []string{
			"define internal fastcc noundef i64 @big(ptr noundef %p, i64 %n) #0 {",
			"define internal noundef i64 @big__dxbody(ptr noundef %p, i64 %n) #0 noinline {",
			"call noundef i64 @big__dxbody(ptr noundef %p, i64 %n)",
			"ret i64 %fs.r",
			"define void @bigvoid() #0 {",
			"define internal void @bigvoid__dxbody() #0 noinline {",
			"call void @bigvoid__dxbody()\n\tret void",
			"call void @dx_stack_overflow()",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("free=%v: no %q in\n%s", free, want, out)
			}
		}
		hosted := []string{"sub i64 %fs.spi, 40016", "@dx_stack_mask = external hidden global i64", "declare i32 @dx_stack_need_strip(i64)", "icmp slt i64 %fs.d, 65536"}
		freeOnly := []string{"icmp ult i64 %fs.room, 40016", "@dx_stack_limit = external hidden global i64", "@dx_stack_margin = external hidden constant i64", "icmp ne i64 %fs.lim, 0"}
		has, hasNot := hosted, freeOnly
		if free {
			has, hasNot = freeOnly, hosted
		}
		for _, s := range has {
			if !strings.Contains(out, s) {
				t.Errorf("free=%v: no %q", free, s)
			}
		}
		for _, s := range hasNot {
			if strings.Contains(out, s) {
				t.Errorf("free=%v: %q, of the other form", free, s)
			}
		}
		clang, err := exec.LookPath("clang")
		if err != nil {
			continue
		}
		dir := t.TempDir()
		src := filepath.Join(dir, "m.ll")
		if err := os.WriteFile(src, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
		if msg, err := exec.Command(clang, "-O2", "-c", "-Wno-override-module", "-fstack-usage", "-o", filepath.Join(dir, "m.o"), src).CombinedOutput(); err != nil {
			t.Fatalf("free=%v: clang refuses the split module: %v\n%s\n%s", free, err, msg, out)
		}
		data, err := os.ReadFile(filepath.Join(dir, "m.su"))
		if err != nil {
			t.Fatal(err)
		}
		frames, err := Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		// The wrappers' frames are small, the bodies' are what was split
		// for: neither body was inlined into its wrapper or the caller.
		got := map[string]int64{}
		for _, f := range frames {
			got[f.Func] = f.Bytes
		}
		for _, w := range []string{"big", "bigvoid", "caller"} {
			if b, ok := got[w]; ok && b > 32*1024 {
				t.Errorf("free=%v: %s has a frame of %d bytes after the split", free, w, b)
			}
		}
		for _, b := range []string{"big" + BodySuffix, "bigvoid" + BodySuffix} {
			if got[b] < 40000 {
				t.Errorf("free=%v: %s's frame is %d bytes, or it is not there (%v)", free, b, got[b], got)
			}
		}
	}
}

// countBodies is how many bodies a split made: its map holds the
// wrappers' allowances too.
func countBodies(bodies map[string]int64) int {
	n := 0
	for k := range bodies {
		if strings.HasSuffix(k, BodySuffix) {
			n++
		}
	}
	return n
}

// measurePrelude stands in for the runtime's macros: the wrapper's check
// is a call the frame report counts, and a body is never inlined.
const measurePrelude = `#define DX_STACK_CHECK() ((void)0)
#define DX_FRAME_NEED(n) do { extern void need(long); need(n); } while (0)
#define DX_FRAME_BODY __attribute__((noinline, noclone))
#define DX_FRAME_COPY static inline __attribute__((always_inline))
extern void use(char *);
`

// measureUnit runs Measure on a unit with gcc at opt, and returns the
// split unit, its frames by name, and the error.
func measureUnit(t *testing.T, c, opt string, margin int64) (string, map[string]int64, error) {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "u.c")
	obj, out, err := Measure(func(text string) string {
		// By the text, as the driver's cache is: a split again with a
		// larger need is the same length.
		return filepath.Join(dir, fmt.Sprintf("u%x.o", sha256.Sum256([]byte(text))))
	}, WriteTo(src), measurePrelude+c, margin, Compiler{CC: "gcc", Args: append(strings.Fields(opt), "-c", "-fstack-usage")}, func(tmp, src string) (string, error) {
		o, e := exec.Command("gcc", append(strings.Fields(opt), "-c", "-fstack-usage", "-o", tmp, src)...).CombinedOutput()
		return string(o), e
	}, SplitC)
	if err != nil {
		return "", nil, fmt.Errorf("%v\n%s", err, out)
	}
	data, err := os.ReadFile(SU(obj))
	if err != nil {
		t.Fatal(err)
	}
	frames, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, f := range frames {
		got[Source(f.Func)] = f.Bytes
	}
	unit, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	return string(unit), got, nil
}

// TestMeasureMergedCopy: a split body that inlines another split
// function's copy grows past the frame its wrapper checks, and is split
// again with the frame it has: no body may exceed its wrapper's check by
// more than half the margin, what a function that is not split may have
// (syntax's probe on #2396: at -O0, A's 40 KB body inlined B's 50 KB
// and kept a check of 40 KB, leaving 14 KB of the margin). Hosted and on
// none's 8 KiB margin.
func TestMeasureMergedCopy(t *testing.T) {
	if _, err := exec.LookPath("gcc"); err != nil {
		t.Skip("no gcc")
	}
	unit := `void B(int x) {
	char buf[50000];
	use(buf); buf[x] = 1; use(buf);
}
void A(int x) {
	char buf[40000];
	use(buf);
	B(x);
	use(buf);
}
`
	for _, c := range []struct {
		name   string
		margin int64
		unit   string
	}{
		{"hosted", HostedMargin, unit},
		{"none", 8192, strings.NewReplacer("50000", "7900", "40000", "5000").Replace(unit)},
	} {
		for _, opt := range []string{"-O0", "-O2"} {
			text, frames, err := measureUnit(t, c.unit, opt, c.margin)
			if err != nil {
				t.Errorf("%s %s: %v", c.name, opt, err)
				continue
			}
			need := regexp.MustCompile(`void A\(int x\) \{\n\tDX_FRAME_NEED\((\d+)\)`).FindStringSubmatch(text)
			if need == nil {
				t.Errorf("%s %s: A is not split:\n%s", c.name, opt, text)
				continue
			}
			n, _ := strconv.ParseInt(need[1], 10, 64)
			if body := frames["A"+BodySuffix]; body > n+c.margin/2 {
				t.Errorf("%s %s: A's body has a frame of %d bytes and its wrapper checks %d: more than half the margin (%d) unchecked", c.name, opt, body, n, c.margin/2)
			}
		}
	}
}

// TestMeasureManyParams: a wrapper passes its arguments on, and at -O0,
// where nothing is a tail call, an area for those on the stack is its
// frame: a function of 64 integer parameters is split without an error
// (syntax's probe on #2396), its wrapper within WrapperAllowance.
func TestMeasureManyParams(t *testing.T) {
	if _, err := exec.LookPath("gcc"); err != nil {
		t.Skip("no gcc")
	}
	var params, sum []string
	for i := 0; i < 64; i++ {
		params = append(params, fmt.Sprintf("long p%d", i))
		sum = append(sum, fmt.Sprintf("p%d", i))
	}
	unit := "void C(" + strings.Join(params, ", ") + ") {\n\tchar buf[40000];\n\tuse(buf); buf[(" + strings.Join(sum, "+") + ") & 1023] = 1; use(buf);\n}\n"
	for _, opt := range []string{"-O0", "-O2"} {
		if _, frames, err := measureUnit(t, unit, opt, HostedMargin); err != nil {
			t.Errorf("%s: %v", opt, err)
		} else if w := frames["C"]; w > WrapperAllowance(64) {
			t.Errorf("%s: the wrapper's frame is %d bytes, over %d", opt, w, WrapperAllowance(64))
		}
	}
}

// TestCopyNeverDefined: a split function's inline copy, written with the
// runtime's DX_FRAME_COPY, never has a definition of its own in the
// object, on gcc and clang, -O0 and -O2: a call of it that was not
// inlined could then only fail the build (gcc's error for an
// always_inline function it did not inline; an undefined symbol at the
// link under clang), never run a copy whose frame nothing checks. The
// object's symbols are read with debug/elf: no tool beyond the compiler.
func TestCopyNeverDefined(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads an ELF object")
	}
	hdr, err := os.ReadFile("../cgen/runtime/deox.h")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)#if defined\(__clang__\)\n#define DX_FRAME_COPY [^\n]*\n#else\n#define DX_FRAME_COPY [^\n]*\n#endif\n`).Find(hdr)
	if m == nil {
		t.Fatal("deox.h defines no DX_FRAME_COPY for clang and the others")
	}
	unit := string(m) + `static int helper(int x) { return x * 3; }
static int counter;
DX_FRAME_COPY int fill` + InlineSuffix + `(int x);
DX_FRAME_COPY int fill` + InlineSuffix + `(int x) { counter++; return helper(x) + 1; }
int body(int x) { return fill` + InlineSuffix + `(x) + fill` + InlineSuffix + `(x + 1) + counter; }
`
	dir := t.TempDir()
	src := filepath.Join(dir, "u.c")
	if err := os.WriteFile(src, []byte(unit), 0o644); err != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, cc := range []string{"gcc", "clang"} {
		if _, err := exec.LookPath(cc); err != nil {
			continue
		}
		for _, opt := range []string{"-O0", "-O2"} {
			obj := filepath.Join(dir, cc+opt+".o")
			if out, err := exec.Command(cc, "-std=gnu11", opt, "-Wall", "-Werror", "-c", "-o", obj, src).CombinedOutput(); err != nil {
				t.Errorf("%s %s: %v\n%s", cc, opt, err, out)
				continue
			}
			f, err := elf.Open(obj)
			if err != nil {
				t.Fatal(err)
			}
			syms, _ := f.Symbols()
			f.Close()
			for _, s := range syms {
				if strings.HasSuffix(s.Name, InlineSuffix) && s.Section != elf.SHN_UNDEF {
					t.Errorf("%s %s: the copy %s is defined in the object", cc, opt, s.Name)
				}
			}
			ran++
		}
	}
	if ran == 0 {
		t.Skip("neither gcc nor clang")
	}
}

// TestCopiesCalled: the relocation reader finds a call of an inline copy
// that was not inlined, and none where it was (the whole-bitcode path's
// check, which reads the object itself), in each format it reads: ELF,
// Mach-O and COFF, which clang writes for another target with no SDK.
func TestCopiesCalled(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang")
	}
	dir := t.TempDir()
	for _, triple := range []string{"x86_64-linux-gnu", "aarch64-linux-gnu", "arm64-apple-macos11", "x86_64-apple-macos11", "x86_64-windows-msvc"} {
		t.Run(triple, func(t *testing.T) { copiesCalledFor(t, dir, triple) })
	}
}

// copiesCalledFor is TestCopiesCalled for one target: a clang built
// without it skips, as a tool missing does (syntax's review of #2396).
func copiesCalledFor(t *testing.T, dir, triple string) {
	probe := exec.Command("clang", "--target="+triple, "-ffreestanding", "-c", "-o", os.DevNull, "-x", "c", "-")
	probe.Stdin = strings.NewReader("int x;\n")
	if probe.Run() != nil {
		t.Skipf("no clang that builds for %s", triple)
	}
	for _, c := range []struct {
		attr string
		want string
	}{
		{"__attribute__((always_inline))", ""},
		{"__attribute__((noinline))", "fill" + InlineSuffix},
	} {
		src := filepath.Join(dir, triple+".c")
		unit := c.attr + " int fill" + InlineSuffix + "(int x) { return x * 3 + 1; }\nint body(int x) { return fill" + InlineSuffix + "(x); }\n"
		if err := os.WriteFile(src, []byte(unit), 0o644); err != nil {
			t.Fatal(err)
		}
		obj := filepath.Join(dir, triple+".o")
		if out, err := exec.Command("clang", "--target="+triple, "-ffreestanding", "-O2", "-c", "-o", obj, src).CombinedOutput(); err != nil {
			t.Errorf("%v\n%s", err, out)
			continue
		}
		got, err := CopiesCalled(obj)
		if err != nil || got != c.want {
			t.Errorf("%s: CopiesCalled = %q, %v; want %q", c.attr, got, err, c.want)
		}
	}
}

// irDebugModule is a module built with -g: big's DISubprogram is
// attached to its definition, and its instructions have locations in it.
const irDebugModule = `define i64 @big(i64 %n) !dbg !5 {
entry:
	%a = alloca [40000 x i8], align 16, !dbg !8
	call void @sink(ptr %a), !dbg !8
	ret i64 %n, !dbg !8
}

declare void @sink(ptr)

!llvm.dbg.cu = !{!0}
!llvm.module.flags = !{!3, !4}
!0 = distinct !DICompileUnit(language: DW_LANG_C99, file: !1, producer: "deox", isOptimized: false, runtimeVersion: 0, emissionKind: FullDebug)
!1 = !DIFile(filename: "m.dx", directory: "/")
!3 = !{i32 2, !"Debug Info Version", i32 3}
!4 = !{i32 7, !"Dwarf Version", i32 5}
!5 = distinct !DISubprogram(name: "main.big", linkageName: "big", scope: !1, file: !1, line: 1, type: !6, scopeLine: 1, spFlags: DISPFlagDefinition, unit: !0)
!6 = !DISubroutineType(types: !7)
!7 = !{}
!8 = !DILocation(line: 2, column: 5, scope: !5)
`

// TestSplitIRDebug splits a function of a module built with -g: its
// DISubprogram stays with the body, which holds its code, after the
// noinline the split adds, and the wrapper has none. Attached to both, as first written, it made the
// module's debug information invalid, and clang dropped all of it,
// every line of an LLVM -g trace (TestStackTrace, #2396).
func TestSplitIRDebug(t *testing.T) {
	out, _, err := SplitIR(irDebugModule, map[string]int64{"big": 40016}, "i64", 64*1024, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "define internal i64 @big__dxbody(i64 %n) noinline !dbg !5 {") || !strings.Contains(out, "define i64 @big(i64 %n) {") {
		t.Errorf("the DISubprogram is not the body's alone:\n%s", out)
	}
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("no clang")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "m.ll")
	if err := os.WriteFile(src, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	msg, err := exec.Command(clang, "-O0", "-c", "-Wno-override-module", "-o", filepath.Join(dir, "m.o"), src).CombinedOutput()
	if err != nil || strings.Contains(string(msg), "debug info") {
		t.Errorf("clang on the split module: %v\n%s\n%s", err, msg, out)
	}
}

// TestMeasureRemembersSplit: a unit measured again in the same process,
// with the same flags, its object in a directory of its own as each of
// a frames test's rows has, starts from the split it made the first
// time, and the unit as generated is not compiled again: the first
// measure compiles twice, every later one once (#2396, the macOS frames
// job, where each row's program compiled twice).
func TestMeasureRemembersSplit(t *testing.T) {
	if _, err := exec.LookPath("gcc"); err != nil {
		t.Skip("no gcc")
	}
	unit := measurePrelude + `void Remembered(int x) {
	char buf[50000];
	use(buf); buf[x] = 1; use(buf);
}
`
	measure := func() (int, string) {
		dir := t.TempDir()
		src := filepath.Join(dir, "u.c")
		compiles := 0
		obj, out, err := Measure(func(text string) string {
			return filepath.Join(dir, fmt.Sprintf("remembered-%x.o", sha256.Sum256([]byte(text))))
		}, WriteTo(src), unit, HostedMargin, Compiler{CC: "gcc", Args: []string{"-O2", "-c", "-fstack-usage"}}, func(tmp, src string) (string, error) {
			compiles++
			o, e := exec.Command("gcc", "-O2", "-c", "-fstack-usage", "-o", tmp, src).CombinedOutput()
			return string(o), e
		}, SplitC)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		data, _ := os.ReadFile(SU(obj))
		return compiles, string(data)
	}
	first, su := measure()
	if first != 2 || !strings.Contains(su, "Remembered"+BodySuffix) {
		t.Fatalf("the first measure compiled %d times, want 2, and split Remembered:\n%s", first, su)
	}
	for range 2 {
		if again, su := measure(); again != 1 || !strings.Contains(su, "Remembered"+BodySuffix) {
			t.Errorf("measured again, it compiled %d times, want 1, and split Remembered:\n%s", again, su)
		}
	}
}

// TestMeasureMemoByCompile: a memo changes how many compiles a build
// takes, never what it makes (splitsMade). One text, whose frame is
// over half the margin under gcc with -DN=40000 and nowhere else (clang
// sees a small array, and -DN=100 is small), measured in one process
// by gcc and clang in both orders and with both flag sets: each
// measure compiles the text, its wrappers and their reserves, that a
// fresh measure of the same compile makes, the memo emptied. Keyed by
// the object's name, which three callers made of the flags and text
// alone and two of the text alone, a clang measure after gcc's started
// from gcc's split (asm's review of #2396).
func TestMeasureMemoByCompile(t *testing.T) {
	for _, cc := range []string{"gcc", "clang"} {
		if _, err := exec.LookPath(cc); err != nil {
			t.Skipf("no %s", cc)
		}
	}
	unit := measurePrelude + `#ifdef __clang__
#undef N
#define N 100
#endif
void Sized(int x) {
	char a[N];
	use(a); a[x] = 1; use(a);
}
`
	// measure is the text cc compiled last, with -DN=n.
	measure := func(cc, n string) string {
		dir := t.TempDir()
		src := filepath.Join(dir, "u.c")
		args := []string{"-O2", "-DN=" + n, "-c", "-fstack-usage"}
		var compiled string
		_, out, err := Measure(func(text string) string {
			// The same name for every compile of a text, as a caller
			// whose name leaves the compiler and flags out gives.
			return filepath.Join(dir, fmt.Sprintf("u-%x.o", sha256.Sum256([]byte(text))))
		}, WriteTo(src), unit, HostedMargin, Compiler{CC: cc, Args: args}, func(tmp, src string) (string, error) {
			data, _ := os.ReadFile(src)
			compiled = string(data)
			o, e := exec.Command(cc, append(append([]string{}, args...), "-o", tmp, src)...).CombinedOutput()
			return string(o), e
		}, SplitC)
		if err != nil {
			t.Fatalf("%s -DN=%s: %v\n%s", cc, n, err, out)
		}
		return compiled
	}
	forget := func() { splitsMade.Range(func(k, _ any) bool { splitsMade.Delete(k); return true }) }
	type build struct{ cc, n string }
	all := []build{{"gcc", "40000"}, {"clang", "40000"}, {"gcc", "100"}, {"clang", "100"}}
	fresh := map[build]string{}
	for _, b := range all {
		forget()
		fresh[b] = measure(b.cc, b.n)
	}
	if !strings.Contains(fresh[build{"gcc", "40000"}], "Sized"+BodySuffix) || strings.Contains(fresh[build{"clang", "40000"}], "Sized"+BodySuffix) {
		t.Fatalf("want Sized split under gcc with N=40000 alone: the test reads nothing")
	}
	for _, order := range [][]build{
		{{"gcc", "40000"}, {"clang", "40000"}, {"gcc", "100"}, {"clang", "100"}, {"gcc", "40000"}},
		{{"clang", "40000"}, {"gcc", "40000"}, {"clang", "100"}, {"gcc", "100"}, {"clang", "40000"}},
		{{"gcc", "40000"}, {"gcc", "100"}, {"clang", "40000"}, {"gcc", "40000"}},
	} {
		forget()
		for i, b := range order {
			if got := measure(b.cc, b.n); got != fresh[b] {
				t.Errorf("%v, build %d (%s -DN=%s): compiled a text a fresh measure does not:\n%s\nwant\n%s", order, i, b.cc, b.n, got, fresh[b])
			}
		}
	}
	forget()
}

// TestMeasureDeps: under Compiler.Deps a measured object is keyed by
// what its compile read as well as by its text (#2426, part 2): a header
// it includes, edited in place with its size and time kept, is a compile
// again, whose report is the edited frame's; an object compiled while a
// header it read had just changed is linked from the build's own
// directory, its report beside it, and not cached; the next build caches
// it; and the header as it was finds its first object again.
func TestMeasureDeps(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("gcc"); err != nil {
		t.Skip("no gcc")
	}
	root := t.TempDir()
	objs, own, hdr := filepath.Join(root, "obj"), filepath.Join(root, "build"), filepath.Join(root, "h.h")
	for _, d := range []string{objs, own} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var keep time.Time
	header := func(n int) {
		if err := os.WriteFile(hdr, []byte(fmt.Sprintf("#define N %d\n", n)), 0o644); err != nil {
			t.Fatal(err)
		}
		if keep.IsZero() {
			st, err := os.Stat(hdr)
			if err != nil {
				t.Fatal(err)
			}
			keep = st.ModTime()
		}
		if err := os.Chtimes(hdr, keep, keep); err != nil {
			t.Fatal(err)
		}
	}
	unit := "#include \"" + hdr + "\"\nextern void use(char *);\nvoid f(void) { char b[N]; use(b); }\n"
	measure := func() (string, int64) {
		t.Helper()
		src := filepath.Join(own, "u.c")
		tool := Compiler{CC: "gcc", Args: []string{"-O0", "-c", "-fstack-usage"}, Deps: target.NewDepCache(root, own)}
		obj, out, err := Measure(func(text string) string {
			return filepath.Join(objs, fmt.Sprintf("u%x.o", sha256.Sum256([]byte(text))))
		}, WriteTo(src), unit, HostedMargin, tool, func(tmp, src string) (string, error) {
			o, e := exec.Command("gcc", append([]string{"-O0", "-c", "-fstack-usage", "-o", tmp, src}, target.DepFlags(DepFile(tmp))...)...).CombinedOutput()
			return string(o), e
		}, SplitC)
		if err != nil {
			t.Fatalf("Measure: %v\n%s", err, out)
		}
		data, err := os.ReadFile(SU(obj))
		if err != nil {
			t.Fatalf("no report beside %s: %v", obj, err)
		}
		frames, err := Parse(data)
		if err != nil || len(frames) != 1 {
			t.Fatalf("the report of %s: %v %v", obj, frames, err)
		}
		return obj, frames[0].Bytes
	}
	settle := func() { time.Sleep(2500 * time.Millisecond) }
	header(1000)
	settle()
	first, small := measure()
	if filepath.Dir(first) != objs {
		t.Fatalf("the first object is %s, not in the cache's %s", first, objs)
	}
	header(9000)
	edited, large := measure()
	if filepath.Dir(edited) != own || large <= small {
		t.Errorf("with the header just edited, the object is %s (frame %d, before %d), want one in the build's own %s, of the larger frame", edited, large, small, own)
	}
	settle()
	cached, frame := measure()
	if filepath.Dir(cached) != objs || cached == first || frame != large {
		t.Errorf("the next build's object is %s (frame %d), want a new one in %s of frame %d", cached, frame, objs, large)
	}
	header(1000)
	settle()
	if again, frame := measure(); again != first || frame != small {
		t.Errorf("with the header as it was, the object is %s (frame %d), want the first, %s (%d)", again, frame, first, small)
	}
	if left, _ := filepath.Glob(filepath.Join(objs, "*.[0-9]*")); len(left) > 0 {
		t.Errorf("left in the cache's directory: %q", left)
	}
}

// TestPortable: a frame report kept in the cache names its files
// without their directories, as gcc writes them (the whole path) and as
// clang does (a path relative to where it looks from), a Windows path
// with its drive too, so that one key holds one report whatever
// directory the build compiled in (#2453); the functions and frames are
// as they were.
func TestPortable(t *testing.T) {
	su := filepath.Join(t.TempDir(), "u.su")
	in := "/tmp/deox-build-123/u4.c:12:5:dxe_f\t48\tstatic\n" +
		"deox-build-123/u7.c:75:dxe_g\t8\tstatic\n" +
		"C:\\Users\\x\\AppData\\Local\\Temp\\deox-build-9\\u0.c:3:1:dxe_h\t16\tdynamic,bounded\n" +
		"u1.c:9:dxe_k\t24\tstatic\n" +
		"/tmp/deox-build-5/u.ll:ll_dxe_m\t312\tstatic\n"
	want := "u4.c:12:5:dxe_f\t48\tstatic\n" +
		"u7.c:75:dxe_g\t8\tstatic\n" +
		"u0.c:3:1:dxe_h\t16\tdynamic,bounded\n" +
		"u1.c:9:dxe_k\t24\tstatic\n" +
		"u.ll:ll_dxe_m\t312\tstatic\n"
	if err := os.WriteFile(su, []byte(in), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Portable(su); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(su)
	if string(got) != want {
		t.Errorf("Portable gave\n%s\nwant\n%s", got, want)
	}
	before, _ := Parse([]byte(in))
	after, _ := Parse(got)
	for i := range before {
		if before[i].Func != after[i].Func || before[i].Bytes != after[i].Bytes || before[i].Dynamic != after[i].Dynamic || before[i].Bounded != after[i].Bounded {
			t.Errorf("frame %d: %+v, was %+v", i, after[i], before[i])
		}
	}
}
