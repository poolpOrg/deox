package cgen

import (
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestLLVMBridgeInline holds the calls of the instances' bridges to
// #1656's rule: a bridge called once in the module is called
// alwaysinline, one called more than once is left to the inliner, and
// no mark of bridgeCall is left in the IR. The map's insert is called
// once here and its get twice.
func TestLLVMBridgeInline(t *testing.T) {
	const src = `fn main() {
    let mut m = [int, int]{}
    for i in 0..10 { m.insert(i, i * 2) }
    let a = m.get(3) or 0
    let b = m.get(4) or 0
    println(f"{a + b}")
}
`
	info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: target.Host()}, "bridges.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	_, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ll, bridgeMark) {
		t.Fatalf("a mark of bridgeCall is left in the IR")
	}
	call := regexp.MustCompile(`(?m)call [^@\n]*@(dxb_[0-9]+_dxf_Map_(insert|get)__int_int)\([^\n]*\)( alwaysinline)?$`)
	calls := map[string][]bool{}
	for _, m := range call.FindAllStringSubmatch(ll, -1) {
		calls[m[2]] = append(calls[m[2]], m[3] != "")
	}
	if got := calls["insert"]; len(got) != 1 || !got[0] {
		t.Errorf("insert, called once: %v, want one call, alwaysinline", got)
	}
	if got := calls["get"]; len(got) != 2 || got[0] || got[1] {
		t.Errorf("get, called twice: %v, want two calls, neither alwaysinline", got)
	}
}
