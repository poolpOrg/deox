package bind_test

// The tests that check what is bound, with the checker, which imports
// this package to bind the headers a program imports: so they are a
// package of their own.

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/bind"
	"github.com/poolpOrg/deox/internal/checker"
)

func clang(t *testing.T) string {
	for _, c := range []string{os.Getenv("DEOX_CLANG"), "clang"} {
		if c == "" {
			continue
		}
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	t.Skip("no clang")
	return ""
}

// TestBind binds testdata/demo.h and checks what it writes: each kind
// of declaration, what is left out and why, and that the whole checks.
func TestBind(t *testing.T) {
	var out bytes.Buffer
	if err := bind.Bind(bind.Options{Header: "testdata/demo.h", Clang: clang(t), Link: "demo"}, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		`link "demo"`,
		"pub let DEMO_VERSION = 3",
		`pub let DEMO_NAME = "demo"`,
		"@c struct demo_ctx { }",
		"pub let DEMO_ERR: ffi.c_int = -1",
		"pub let DEMO_BIG: ffi.c_int = 16",
		"pub let DEMO_ARGB: ffi.c_int = 372645892",
		"pub let DEMO_NEXT: ffi.c_int = 372645893",
		"@c @size(24) struct demo_point {\n    @offset(0) x: ffi.c_int\n    @offset(4) y: ffi.c_int\n    @offset(8) weight: ffi.c_double\n    @offset(16) tag: [4]ffi.c_uchar\n}",
		"extern \"c\" fn demo_open(path: *ffi.c_char, flags: ffi.c_int) -> *mut demo_ctx",
		"extern \"c\" fn demo_read(c: *mut demo_ctx, buf: *mut ffi.c_void, n: ffi.c_size_t, got: *mut ffi.c_size_t) -> ffi.c_int",
		"extern \"c\" fn demo_log(c: *mut demo_ctx, fmt: *ffi.c_char, ...) -> ffi.c_int",
		"extern \"c\" fn demo_each(c: *mut demo_ctx, cb: extern \"c\" fn(*mut ffi.c_void, *ffi.c_char) -> ffi.c_int, user: *mut ffi.c_void)",
		"extern \"c\" fn demo_center(pts: *demo_point, n: u32) -> demo_point",
		"extern \"c\" fn demo_measure(h: *demo_holder, v: *mut demo_value, f: *mut demo_flags) -> ffi.c_ulong",
		"// A union of C's: read a member through a pointer to it.\n@c @align(8) @size(8) struct demo_value {\n    @offset(0) bytes: [8]u8\n}",
		"@bits(u32) struct demo_flags_bits0 {\n    a: u1\n    b: u3\n    _: u28\n}\n\n@c @size(4) struct demo_flags {\n    @offset(0) bits0: demo_flags_bits0\n}",
		"// demo_precise is not bound: C's long double has no deox type",
		"extern \"c\" fn demo_type_names(type: ffi.c_int, fn_: ffi.c_int, a2: *mut ffi.c_char) -> ffi.c_int",
		"@c @size(16) struct demo_holder {\n    @offset(0) v: demo_value\n    @offset(8) n: ffi.c_int\n}",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	for _, not := range []string{"demo_inline", "__clang__", "uintmax_t", "pub type demo_size"} {
		if strings.Contains(text, not) {
			t.Errorf("%q is bound:\n%s", not, text)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "demo.dx"), []byte(strings.Replace(text, `link "demo"`, "", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte("fn main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	std, _ := filepath.Abs("../../std")
	if _, errs := checker.CheckDir(checker.Config{StdRoot: std}, dir); len(errs) > 0 {
		t.Errorf("the bindings do not check: %v\n%s", errs, text)
	}
}

// TestBindUmbrella binds testdata/umbrella/game/game.h, laid out as
// SDL3's headers are: an umbrella that declares nothing, whose
// directory is bound with it; an event that is a union, held by value
// in a struct, and an anonymous union member, each bound as its bytes;
// flags under a function-like macro, a cast and |, read as the
// preprocessor expands them or as a constant expression; and that the
// whole checks.
func TestBindUmbrella(t *testing.T) {
	alone := func(opts bind.Options) string {
		var out bytes.Buffer
		opts.Header, opts.Clang = "testdata/umbrella/game/game.h", clang(t)
		if err := bind.Bind(opts, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	// Without the directory, the umbrella binds what it declares itself:
	// nothing, and not what its siblings declare.
	if text := alone(bind.Options{}); strings.Contains(text, "Game_") {
		t.Errorf("the umbrella alone binds its siblings:\n%s", text)
	}
	text := alone(bind.Options{Dir: "testdata/umbrella/game"})
	for _, want := range []string{
		"pub let GAME_INIT_VIDEO = 0x00000020",
		"pub let GAME_INIT_AUDIO = 0x10",
		"pub let GAME_INIT_ALL = (GAME_INIT_VIDEO | GAME_INIT_AUDIO)",
		"pub let GAME_WINDOW_RESIZABLE = 0x0000000000000020",
		"pub let GAME_WINDOW_HIGH = (1 << 40)",
		"pub let GAME_EVENT_KEY = 0x300",
		"pub let GAME_MAX_UINT64: u64 = 0xFFFFFFFFFFFFFFFF",
		"pub let GAME_SIZE_MAX: u64 = 18446744073709551615",
		"// A union of C's: read a member through a pointer to it.\n@c @align(8) @size(64) struct Game_Event {\n    @offset(0) bytes: [64]u8\n}",
		"@c @size(72) struct Game_Queued {\n    @offset(0) n: ffi.c_int\n    @offset(8) ev: Game_Event\n}",
		"@c @size(12) struct Game_Binding {\n    @offset(0) kind: ffi.c_int\n    @offset(4) input: Game_Binding_input\n}",
		"@c @align(4) @size(8) struct Game_Binding_input {\n    @offset(0) bytes: [8]u8\n}",
		"@c @size(24) struct Game_KeyEvent {",
		"extern \"c\" fn Game_PollEvent(ev: *mut Game_Event) -> ffi.c_int",
		"extern \"c\" fn Game_Echo(ev: Game_Event) -> Game_Event",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "GAME_NOT_A_NUMBER") || strings.Contains(text, "GAME_UINT64_C") {
		t.Errorf("a macro that is not a constant is bound:\n%s", text)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "game.dx"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte("fn main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	std, _ := filepath.Abs("../../std")
	if _, errs := checker.CheckDir(checker.Config{StdRoot: std}, dir); len(errs) > 0 {
		t.Errorf("the bindings do not check: %v\n%s", errs, text)
	}
}

// TestBindParts binds testdata/parts/split.h, which declares in the
// pieces it includes as glibc's math.h (bits/mathcalls.h) and Apple's
// stdlib.h (_stdlib.h) do: those are bound with it, and neither another
// header it includes nor what a piece includes is.
func TestBindParts(t *testing.T) {
	var out bytes.Buffer
	if err := bind.Bind(bind.Options{Header: "testdata/parts/split.h", Clang: clang(t)}, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"fn split_own()", "fn split_glibc(", "fn split_apple("} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	for _, not := range []string{"split_other"} {
		if strings.Contains(text, not) {
			t.Errorf("%q is bound:\n%s", not, text)
		}
	}
}

// TestBindPacked binds testdata/packed.h: a struct whose layout C was
// asked to change, packed or under #pragma pack, is @c @packed when C
// places every field at the next byte and each field may lie at any
// address, bound as any other when its layout is the natural one, and
// opaque otherwise; the bindings check.
func TestBindPacked(t *testing.T) {
	var out bytes.Buffer
	if err := bind.Bind(bind.Options{Header: "testdata/packed.h", Clang: clang(t)}, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"@c @packed @size(5) struct pk_attr {\n    @offset(0) a: ffi.c_char\n    @offset(1) b: ffi.c_int\n}",
		"@c @packed @size(5) struct pk_pragma {\n    @offset(0) a: ffi.c_char\n    @offset(1) b: ffi.c_int\n}",
		"@c @size(8) struct pk_plain {\n    @offset(0) a: ffi.c_char\n    @offset(4) b: ffi.c_int\n}",
		"@c @size(8) struct pk_loose {\n    @offset(0) a: ffi.c_char\n    @offset(4) b: ffi.c_int\n}",
		"@c @size(2) struct pk_bytes {\n    @offset(0) a: ffi.c_char\n    @offset(1) b: ffi.c_char\n}",
		"@c @size(9) struct pk_nested {\n    @offset(0) tag: ffi.c_char\n    @offset(1) inner: pk_attr\n    @offset(6) pad: [3]ffi.c_uchar\n}",
		"// Opaque here: it is under #pragma pack, so C does not lay it out as a @c struct is laid out. Use it through pointers.\n@c struct pk_two { }",
		"// Opaque here: it has an alignment of its own, so C does not lay it out as a @c struct is laid out. Use it through pointers.\n@c struct pk_wide { }",
		"// Opaque here: it is packed, and field p is struct pk_plain, which a @packed struct holds only at an address of its own alignment. Use it through pointers.\n@c struct pk_holds { }",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "packed.dx"), out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	std, _ := filepath.Abs("../../std")
	if _, errs := checker.CheckDir(checker.Config{StdRoot: std}, dir); len(errs) > 0 {
		t.Errorf("the bindings do not check: %v\n%s", errs, text)
	}
}

// TestBindBits binds testdata/bits.h: each run of bit-fields clang
// places in one unit is a @bits struct of that unit's width at its
// offset, between other fields, with signed widths, a bool, unnamed
// padding and a zero width ending a unit; a struct whose units are less
// aligned than C's is raised with @align; what a @bits struct cannot
// hold is opaque with its reason; and the bindings check.
func TestBindBits(t *testing.T) {
	var out bytes.Buffer
	if err := bind.Bind(bind.Options{Header: "testdata/bits.h", Clang: clang(t)}, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	wants := []string{
		"@bits(u32) struct bf_word_bits0 {\n    a: u1\n    b: u3\n    _: u4\n    c: u24\n}\n\n@c @size(4) struct bf_word {\n    @offset(0) bits0: bf_word_bits0\n}",
		"@bits(u16) struct bf_short_bits0 {\n    kind: u4\n    len: u12\n}\n\n@c @size(4) struct bf_short {\n    @offset(0) bits0: bf_short_bits0\n    @offset(2) t: u8\n}",
		"// Opaque here: field neg is a signed bit-field of one bit, which a @bits struct cannot hold (i2 is the narrowest). Use it through pointers.\n@c struct bf_one { }",
		"// Opaque here: field k is a bit-field of char, which is signed or not as the target says. Use it through pointers.\n@c struct bf_char { }",
		"// Opaque here: it is packed, and has bit-fields, which a @packed struct does not hold. Use it through pointers.\n@c struct bf_packed { }",
	}
	// Where clang puts the rest is the ABI's: these are the System V
	// and AAPCS64 layouts, which put a bit-field in the bytes after a
	// char and MSVC does not.
	if !strings.Contains(runtime.GOOS, "windows") {
		wants = append(wants,
			"@bits(u8) struct bf_mixed_bits2 {\n    s: i5\n    on: bool\n    _: u2\n}",
			"@bits(u32) struct bf_mixed_bits3 {\n    z: u2\n    _: u30\n}",
			"@bits(u64) struct bf_mixed_bits4 {\n    big: u40\n    _: u24\n}",
			"@c @size(24) struct bf_mixed {\n    @offset(0) tag: ffi.c_char\n    @offset(1) bits0: bf_mixed_bits0\n    @offset(4) bits1: bf_mixed_bits1\n    @offset(8) x: u8\n    @offset(9) bits2: bf_mixed_bits2\n    @offset(12) bits3: bf_mixed_bits3\n    @offset(16) bits4: bf_mixed_bits4\n}",
			"@bits(u8) struct bf_raise_bits0 {\n    f: u3\n    _: u5\n}\n\n@c @align(4) @size(4) struct bf_raise {\n    @offset(0) bits0: bf_raise_bits0\n    @offset(1) c: ffi.c_char\n}",
			"// Opaque here: its bit-field a lies across bytes that no @bits unit can hold at a multiple of its own size. Use it through pointers.\n@c struct bf_across { }",
		)
	}
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bits.dx"), out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	std, _ := filepath.Abs("../../std")
	if _, errs := checker.CheckDir(checker.Config{StdRoot: std}, dir); len(errs) > 0 {
		t.Errorf("the bindings do not check: %v\n%s", errs, text)
	}
}

// TestBindEffects binds demo.h with -effects: each function has the four
// checked effects above it, commented, for its author to keep those the
// library promises; without the flag there are none, and the result
// checks either way.
func TestBindEffects(t *testing.T) {
	bindWith := func(effects bool) string {
		var out bytes.Buffer
		if err := bind.Bind(bind.Options{Header: "testdata/demo.h", Clang: clang(t), Effects: effects}, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	text := bindWith(true)
	for _, want := range []string{
		"// Above each function are the effects it may be declared with",
		"// @noalloc @nopanic @noblock @realtime\nextern \"c\" fn demo_open(",
		"// @noalloc @nopanic @noblock @realtime\nextern \"c\" fn demo_center(",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	if n, fns := strings.Count(text, "// @noalloc @nopanic @noblock @realtime\n"), strings.Count(text, "extern \"c\" fn demo_"); n != fns {
		t.Errorf("%d places for effects, for %d functions:\n%s", n, fns, text)
	}
	if strings.Contains(bindWith(false), "@noalloc") {
		t.Error("the effects are written without -effects")
	}
}

// TestBindHalf binds testdata/half.h: _Float16 and __bf16 by value and
// in memory, ARM's __fp16 as an f16 in memory, and a struct of them by
// value left out with the reason, since C passes it in vector
// registers (docs/f16.md, step 4); and the whole checks.
func TestBindHalf(t *testing.T) {
	var out bytes.Buffer
	if err := bind.Bind(bind.Options{Header: "testdata/half.h", Clang: clang(t)}, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"extern \"c\" fn half_scale(x: f16, k: ffi.c_float) -> f16",
		"extern \"c\" fn half_mix(a: bf16, b: f16) -> bf16",
		"extern \"c\" fn half_fill(p: *mut half_pixel, out: *mut f16, n: ffi.c_int)",
		"@offset(0) r: f16\n    @offset(2) g: f16\n    @offset(4) w: bf16\n    @offset(6) store: [2]f16\n}",
		"// half_make is not bound: its result is struct half_pixel, a struct with a 16-bit float in it, by value",
		"// half_sum is not bound: parameter 1 is struct half_pixel, a struct with a 16-bit float in it, by value",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "half.dx"), out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	std, _ := filepath.Abs("../../std")
	if _, errs := checker.CheckDir(checker.Config{StdRoot: std}, dir); len(errs) > 0 {
		t.Errorf("the bindings do not check: %v\n%s", errs, text)
	}
}

// checkBound writes text as a package beside a main and checks it.
func checkBound(t *testing.T, text string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bound.dx"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte("fn main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	std, _ := filepath.Abs("../../std")
	if _, errs := checker.CheckDir(checker.Config{StdRoot: std}, dir); len(errs) > 0 {
		t.Errorf("the bindings do not check: %v\n%s", errs, text)
	}
}

// TestBindOnce binds testdata/once/once/once.h, an umbrella as GTK's
// gtk.h is: #pragma once, a macro its parts check for, and a part that
// includes it again. Read as clang's main file, where #pragma once does
// nothing, the second copy would undefine the macro before the part
// that checks it (docs/gui.md, step 5).
func TestBindOnce(t *testing.T) {
	var out bytes.Buffer
	opts := bind.Options{Header: "testdata/once/once/once.h", Dir: "testdata/once/once", Clang: clang(t)}
	if err := bind.Bind(opts, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"extern \"c\" fn once_a() -> ffi.c_int", "extern \"c\" fn once_b() -> ffi.c_int"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	checkBound(t, text)
}

// TestBindVectors binds testdata/vectors.h: a SIMD vector field is its
// elements at C's offset, in a struct as aligned as C's, and a function
// that passes one by value is left out, since C passes it in a vector
// register (graphene's types, which GTK's header holds).
func TestBindVectors(t *testing.T) {
	var out bytes.Buffer
	if err := bind.Bind(bind.Options{Header: "testdata/vectors.h", Clang: clang(t)}, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"@c @align(16) @size(32) struct with_vec {\n    @offset(0) a: [4]ffi.c_float\n    @offset(16) b: ffi.c_float\n}",
		"@c @align(16) @size(16) struct with_ivec {\n    @offset(0) lanes: [4]ffi.c_int\n}",
		"extern \"c\" fn vec_first(p: *with_vec) -> ffi.c_float",
		"// vec_add is not bound: a SIMD vector of 4 elements is passed in a vector register, which deox has no type for",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	checkBound(t, text)
}

// TestBindBuiltins binds testdata/builtins.h, functions clang knows as
// builtins and parameters marked _Nonnull and _Nullable (#2276). The
// parameters bind as written with any clang. A builtin's result is
// what the host's clang writes for it: clang 23 spells it __size_t,
// bound as ffi.c_size_t; CI's clang 18 and 20 write the type size_t
// stands for, unsigned long on these hosts, bound as ffi.c_ulong, as
// on main. So the test asks clang for the spelling (builtinResult) and
// wants what the binder makes of it, rather than one clang's answer.
func TestBindBuiltins(t *testing.T) {
	cc := clang(t)
	var out bytes.Buffer
	if err := bind.Bind(bind.Options{Header: "testdata/builtins.h", Clang: cc}, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"fn strlen(s: *ffi.c_char) -> " + builtinResult(t, cc, "testdata/builtins.h", "strlen"),
		"fn strspn(s: *ffi.c_char, accept: *ffi.c_char) -> " + builtinResult(t, cc, "testdata/builtins.h", "strspn"),
		"fn printf(format: *ffi.c_char, ...) -> ffi.c_int",
		"fn snprintf(s: *mut ffi.c_char, n: ffi.c_size_t, format: *ffi.c_char, ...) -> ffi.c_int",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, "is not bound") {
		t.Errorf("something is left out:\n%s", text)
	}
}

// builtinResult is the deox type the binder gives the result of the
// header's own declaration of name, as cc spells it in its AST:
// clang's __size_t, or the type size_t stands for on the host.
func builtinResult(t *testing.T, cc, header, name string) string {
	t.Helper()
	out, err := exec.Command(cc, "-x", "c", "-fsyntax-only", "-Xclang", "-ast-dump=json", header).Output()
	if err != nil {
		t.Fatalf("%s's AST of %s: %v", cc, header, err)
	}
	var root struct {
		Inner []struct {
			Kind       string `json:"kind"`
			Name       string `json:"name"`
			IsImplicit bool   `json:"isImplicit"`
			Type       struct {
				QualType string `json:"qualType"`
			} `json:"type"`
		} `json:"inner"`
	}
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatal(err)
	}
	for _, d := range root.Inner {
		if d.Kind != "FunctionDecl" || d.Name != name || d.IsImplicit {
			continue
		}
		result, _, _ := strings.Cut(d.Type.QualType, " (")
		if deox, ok := map[string]string{
			"__size_t": "ffi.c_size_t", "size_t": "ffi.c_size_t",
			"unsigned long": "ffi.c_ulong", "unsigned long long": "ffi.c_ulonglong", "unsigned int": "ffi.c_uint",
		}[result]; ok {
			if !strings.Contains(result, "size_t") {
				sizeOfSizeT(t, cc, result)
			}
			return deox
		}
		t.Fatalf("%s spells %s's result %q, which this test does not know", cc, name, result)
	}
	t.Fatalf("no declaration of %s in %s's AST of %s", name, cc, header)
	return ""
}

// sizeOfSizeT fails the test unless the C type ctype, which cc wrote
// for a builtin's size_t result, is as wide as size_t on the host: the
// binding names it by the type clang wrote, and is right only when that
// type is size_t's width, which it is on an LP64 host and is not on an
// LLP64 one, where unsigned long is narrower (syntax's review of #2280).
func sizeOfSizeT(t *testing.T, cc, ctype string) {
	t.Helper()
	src := "#include <stddef.h>\n_Static_assert(sizeof(" + ctype + ") == sizeof(size_t), \"width\");\n"
	cmd := exec.Command(cc, "-x", "c", "-fsyntax-only", "-")
	cmd.Stdin = strings.NewReader(src)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%s writes a builtin's size_t result as %s, which is not size_t's width here: %v\n%s", cc, ctype, err, out)
	}
}
