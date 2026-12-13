package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// cKeywords are C's, with the spellings compilers add.
var cKeywords = strings.Fields(`auto break case char const continue default do double else enum extern
	float for goto if inline int long register restrict return short signed sizeof static
	struct switch typedef union unsigned void volatile while _Alignas _Alignof _Atomic _Bool
	_Complex _Generic _Imaginary _Noreturn _Static_assert _Thread_local asm typeof`)

// cMacros are names that one C library or another defines as a macro
// in a header the runtime includes (unix and linux by the compiler
// itself), and the two shapes of identifier C reserves.
var cMacros = strings.Fields(`errno EOF NULL unix linux stdin stdout stderr assert min max bool true false
	signal major minor makedev I complex near far interface small
	EINVAL ENOENT EMFILE SIGINT BUFSIZ RAND_MAX INT_MAX SIZE_MAX M_PI M_PI_2 st_atime st_mtime
	sa_handler si_pid s6_addr h_addr d_fileno alloca offsetof va_start va_arg sun i386 __x _X
	__func__ __LINE__ __FILE__ NAN INFINITY isnan fd_set FD_SET timeradd WNOHANG
	S_ISDIR O_RDONLY PATH_MAX CHAR_BIT TRUE FALSE environ main link borrow`)

// dxKeywords cannot be names in deox at all. link, borrow and default
// are keywords only where the grammar expects them, so they are names
// here: default is C's too, and the others join the lists.
var dxKeywords = strings.Fields(`fn let var pub struct enum interface type import if else for while loop
	match return break continue select chan onexit onerror unsafe asm extern
	own mut ref mut weak discard or in as with where true false nil`)

// cWordsProgram writes a program in which every name of the two lists
// that the language allows is a struct field, an enum variant, a named
// payload field, a parameter, a local (a plain one, and one that owns a
// string and so lives in the frame struct), a loop label, a function, a
// method and an interface method. Each section adds 1 to n under its
// names; want is what the program prints.
func cWordsProgram() (src, want string) {
	taken := map[string]bool{}
	for _, k := range dxKeywords {
		taken[k] = true
	}
	var names []string
	for _, n := range append(append([]string{}, cKeywords...), cMacros...) {
		if !taken[n] {
			taken[n] = true
			names = append(names, n)
		}
	}
	// A function called int or bool would hide the type from the
	// program's own declarations, and main is the entry.
	var funcs []string
	for _, n := range names {
		if n != "int" && n != "bool" && n != "main" {
			funcs = append(funcs, n)
		}
	}
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	tri := func(n int) int { return n * (n + 1) / 2 }

	w("struct Fields {")
	for _, n := range names {
		w("    %s: int", n)
	}
	w("}\n\nfn fields() -> int {\n    let f = Fields{")
	for i, n := range names {
		w("        %s: %d,", n, i+1)
	}
	w("    }\n    let mut sum = 0")
	for _, n := range names {
		w("    sum += f.%s", n)
	}
	w("    return sum\n}\n\nenum Variants {")
	for _, n := range names {
		w("    %s", n)
	}
	w("}\n\nfn variant(v: Variants) -> int {\n    return match v {")
	for i, n := range names {
		w("        %s => %d", n, i+1)
	}
	w("    }\n}\n\nfn variants() -> int {\n    let mut sum = 0")
	for _, n := range names {
		w("    sum += variant(Variants.%s)", n)
	}
	w("    return sum\n}\n\nenum Payloads {")
	for _, n := range names {
		w("    P_%s(%s: int)", n, n)
	}
	w("}\n\nfn payload(p: Payloads) -> int {\n    return match p {")
	for _, n := range names {
		w("        P_%s(x) => x", n)
	}
	w("    }\n}\n\nfn payloads() -> int {\n    let mut sum = 0")
	for i, n := range names {
		w("    sum += payload(Payloads.P_%s(%s: %d))", n, n, i+1)
	}
	w("    return sum\n}\n")
	for _, n := range names {
		w("fn param_%s(%s: int) -> int { return %s }", n, n, n)
	}
	w("\nfn params() -> int {\n    let mut sum = 0")
	for i, n := range names {
		w("    sum += param_%s(%d)", n, i+1)
	}
	w("    return sum\n}\n\nfn locals() -> int {\n    let mut sum = 0")
	for i, n := range names {
		w("    {\n        let %s = %d\n        sum += %s\n    }", n, i+1, n)
	}
	w("    return sum\n}\n\nfn owned_locals() -> int {\n    let mut sum: int = 0")
	for i, n := range names {
		w("    {\n        let %s = f\"{sum}\"\n        sum += %s.len() - %s.len() + %d\n    }", n, n, n, i+1)
	}
	// The bounds are a parameter: gcc warns of the unrolling it is
	// asked for on a loop of a constant few turns that never turns twice.
	w("    return sum as int\n}\n\nfn labels(n: int) -> int {\n    let mut sum = 0")
	for i, n := range names {
		w("    %s:\n    for i in 0..n {\n        for _ in 0..n {\n            if i == 1 { break %s }\n            continue %s\n        }\n    }\n    sum += %d", n, n, n, i+1)
	}
	w("    return sum\n}\n")
	for i, n := range funcs {
		w("fn %s() -> int { return %d }", n, i+1)
	}
	w("\nfn functions() -> int {\n    let mut sum = 0")
	for _, n := range funcs {
		w("    sum += %s()", n)
	}
	w("    return sum\n}\n\nstruct Methods { k: int }\n")
	for i, n := range names {
		w("fn (m: Methods) %s() -> int { return m.k + %d }", n, i+1)
	}
	w("\nfn methods() -> int {\n    let m = Methods{ k: 0 }\n    let mut sum = 0")
	for _, n := range names {
		w("    sum += m.%s()", n)
	}
	w("    return sum\n}\n\ninterface Slots {")
	for _, n := range names {
		w("    fn %s() -> int", n)
	}
	w("}\n\nstruct Boxed { k: int }\n")
	for i, n := range names {
		w("fn (b: Boxed) %s() -> int { return b.k + %d }", n, i+1)
	}
	w("\nfn slots(s: Slots) -> int {\n    let mut sum = 0")
	for _, n := range names {
		w("    sum += s.%s()", n)
	}
	w("    return sum\n}\n")
	w("fn main() {")
	w("    println(f\"fields {fields()}\")")
	w("    println(f\"variants {variants()}\")")
	w("    println(f\"payloads {payloads()}\")")
	w("    println(f\"params {params()}\")")
	w("    println(f\"locals {locals()} {owned_locals()}\")")
	w("    println(f\"labels {labels(3)}\")")
	w("    println(f\"functions {functions()}\")")
	w("    println(f\"methods {methods()}\")")
	w("    println(f\"slots {slots(Boxed{ k: 0 })}\")")
	w("}")
	all, fn := tri(len(names)), tri(len(funcs))
	want = fmt.Sprintf("fields %d\nvariants %d\npayloads %d\nparams %d\nlocals %d %d\nlabels %d\nfunctions %d\nmethods %d\nslots %d\n",
		all, all, all, all, all, all, all, fn, all, all)
	return b.String(), want
}

// TestCWords builds and runs a program named, everywhere a program
// chooses a name, after C's keywords and the C library's macros
// (cWordsProgram): with gcc and with clang, under both backends, and
// against musl where musl-gcc is installed, since each compiler and
// each library has macros of its own. A name that reached the C as it
// was written is a C error on one of them. Every build must also be
// free of warnings.
func TestCWords(t *testing.T) {
	t.Parallel()
	src, want := cWordsProgram()
	file := filepath.Join(t.TempDir(), "cwords.dx")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	type build struct {
		name  string
		env   []string
		flags []string
	}
	var builds []build
	for _, cc := range []string{"gcc", "clang"} {
		if _, err := exec.LookPath(cc); err == nil {
			builds = append(builds, build{name: cc, env: []string{"CC=" + cc}})
		}
	}
	if len(builds) == 0 {
		builds = append(builds, build{name: "cc"})
	}
	if h := target.Host(); h.OS == "linux" && !isMusl(t) {
		if _, err := exec.LookPath("musl-gcc"); err == nil {
			builds = append(builds, build{name: "musl", env: []string{"CC=musl-gcc"}, flags: []string{"-target", "linux-musl/" + h.Arch}})
		} else {
			t.Log("musl-gcc is not installed: the musl build is not tested")
		}
	}
	_, clangErr := llvmClang()
	cache := sharedCache(t)
	for _, bd := range builds {
		for _, backend := range []string{"c", "llvm"} {
			if backend == "llvm" && clangErr != nil {
				continue
			}
			bin := filepath.Join(t.TempDir(), "cwords")
			args := append([]string{"build", "-backend=" + backend}, bd.flags...)
			args = append(args, "-o", bin, file)
			out, err := deox(t, cache, bd.env, args...)
			if err != nil {
				t.Errorf("%s, %s backend: %v\n%s", bd.name, backend, err, firstLines(out, 30))
				continue
			}
			if strings.Contains(out, "warning") {
				t.Errorf("%s, %s backend: the build warns:\n%s", bd.name, backend, firstLines(out, 30))
			}
			got, err := exec.Command(bin).CombinedOutput()
			if err != nil || string(got) != want {
				t.Errorf("%s, %s backend: %v\ngot  %q\nwant %q", bd.name, backend, err, got, want)
			}
		}
	}
}
