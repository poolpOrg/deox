package cgen

import (
	"regexp"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestLLVMTagStore: the LLVM backend writes an enum's tag with the
// padding after it as 64-bit words where the union starts 8 or 16
// bytes in, since a copy of the value reads its first 8 bytes as one
// load and no 4-byte store forwards to that. An enum whose union starts
// at 4 keeps the 4-byte store. A tag the program computes (the Option
// of a checked add) is widened first. Where the union starts depends on
// the target: an int is aligned to 8 on amd64 and wasm32, to 4 on i386.
func TestLLVMTagStore(t *testing.T) {
	src := []byte(`enum Wide { Small(u8), Big(u128) }

enum Narrow { A(u32), B(u16) }

fn ok(n: int) -> Result[int, string] => Ok(n)

fn wide(n: int) -> Wide => Big(n as u128)

fn narrow(n: int) -> Narrow => A(n as u32)

fn sum(a: int, b: int) -> Option[int] => int.checked_add(a, b)

fn main() {
    match ok(1) { Ok(v) => println(f"{v}"), Err(e) => println(e) }
    match wide(2) { Big(v) => println(f"{v}"), Small(_) => println("small") }
    match narrow(3) { A(v) => println(f"{v}"), B(_) => println("b") }
    match sum(4, 5) { Some(v) => println(f"{v}"), None => println("over") }
}
`)
	i64 := []string{`store i64 0, ptr %\S+, align 8`}
	i64v := []string{`zext i32 %\S+ to i64`, `store i64 %\S+, ptr %\S+, align 8`}
	wide := []string{`store i64 1, ptr %\S+, align 8`, `store i64 0, ptr %\S+, align 8`}
	for _, c := range []struct {
		target string
		ok     []string // ok's tag store: the union at 8, or at 4 on i386
		sum    []string // the computed tag of sum's Option[int]
		okNone string
	}{
		{"linux/amd64", i64, i64v, `store i32 0, ptr`},
		{"wasi/wasm32", i64, i64v, `store i32 0, ptr`},
		{"linux/386", []string{`store i32 0, ptr`}, []string{`store i32 %\S+, ptr`}, `store i64 0, ptr`},
	} {
		tg, err := target.Parse(c.target)
		if err != nil {
			t.Fatal(err)
		}
		info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: tg}, "tags.dx", src)
		if len(errs) > 0 {
			t.Fatalf("%s: check: %v", c.target, errs[0])
		}
		_, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatalf("%s: %v", c.target, err)
		}
		body := func(name string) string {
			m := regexp.MustCompile(`(?s)define [^\n]*@ll_dxe_main_f_` + name + `\(.*?\n}\n`).FindString(ll)
			if m == "" {
				t.Fatalf("%s: no function %s in the IR", c.target, name)
			}
			return m
		}
		check := func(fn string, want []string, none string) {
			b := body(fn)
			for _, w := range want {
				if !regexp.MustCompile(w).MatchString(b) {
					t.Errorf("%s %s: no %s in\n%s", c.target, fn, w, b)
				}
			}
			if none != "" && regexp.MustCompile(regexp.QuoteMeta(none)).MatchString(b) {
				t.Errorf("%s %s: %s in\n%s", c.target, fn, none, b)
			}
		}
		check("ok", c.ok, c.okNone)
		// A u128 payload: the union at 16, the tag and 12 bytes after it.
		check("wide", wide, `store i32 1, ptr`)
		// All payloads 4-aligned: the union at 4, the tag alone.
		check("narrow", []string{`store i32 0, ptr`}, `store i64 0, ptr`)
		check("sum", c.sum, "")
	}
}

// TestLLVMTagLittleEndian: storeTagV writes a tag and its padding as
// one little-endian word, and the tag is read back as an i32 at offset
// 0; every architecture the targets know is little-endian, and a new
// one must be added to littleEndianArch, deciding that, before the
// backend builds for it.
func TestLLVMTagLittleEndian(t *testing.T) {
	for _, a := range target.ArchNames() {
		if !littleEndianArch[a] {
			t.Errorf("architecture %s is not in littleEndianArch: the LLVM backend's tag stores assume little-endian", a)
		}
	}
}
