package cgen

import (
	"regexp"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestLLVMTagStore: the LLVM backend writes an enum's tag with the
// padding after it as 64-bit words where the union starts 8 or 16
// bytes in, since a copy of the value reads its first 8 bytes as one
// load and no 4-byte store forwards to that. An enum whose union starts
// at 4 keeps the 4-byte store.
func TestLLVMTagStore(t *testing.T) {
	src := []byte(`enum Wide { Small(u8), Big(u128) }

enum Narrow { A(u32), B(u16) }

fn ok(n: int) -> Result[int, string] => Ok(n)

fn wide(n: int) -> Wide => Big(n as u128)

fn narrow(n: int) -> Narrow => A(n as u32)

fn main() {
    match ok(1) { Ok(v) => println(f"{v}"), Err(e) => println(e) }
    match wide(2) { Big(v) => println(f"{v}"), Small(_) => println("small") }
    match narrow(3) { A(v) => println(f"{v}"), B(_) => println("b") }
}
`)
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "tags.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	_, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	body := func(name string) string {
		m := regexp.MustCompile(`(?s)define [^\n]*@ll_dxe_main_f_` + name + `\(.*?\n}\n`).FindString(ll)
		if m == "" {
			t.Fatalf("no function %s in the IR", name)
		}
		return m
	}
	for _, c := range []struct {
		fn       string
		want     []string
		wantNone string
	}{
		// Result[int, string]: the union at 8.
		{"ok", []string{`store i64 0, ptr %\S+, align 8`}, `store i32 0, ptr`},
		// A u128 payload: the union at 16, the tag and 12 bytes after it.
		{"wide", []string{`store i64 1, ptr %\S+, align 8`, `store i64 0, ptr %\S+, align 8`}, `store i32 1, ptr`},
		// All payloads 4-aligned: the union at 4, the tag alone.
		{"narrow", []string{`store i32 0, ptr`}, `store i64 0, ptr`},
	} {
		b := body(c.fn)
		for _, w := range c.want {
			if !regexp.MustCompile(w).MatchString(b) {
				t.Errorf("%s: no %s in\n%s", c.fn, w, b)
			}
		}
		if regexp.MustCompile(regexp.QuoteMeta(c.wantNone)).MatchString(b) {
			t.Errorf("%s: %s in\n%s", c.fn, c.wantNone, b)
		}
	}
}
