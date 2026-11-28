package cgen

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

const layoutNetWant = `ipv4 192.168.1.10 > 93.184.216.34 len 72 id 48879 ttl 64 proto 6 df true mf false off 0
ip checksum 33843 ok true
tcp 51234 > 80 seq 439041101 ack 1584361601 win 64240 hdr 36 syn false ack true psh true fin false
tcp checksum 39620 ok true
payload 16 bytes
pushed 72 bytes, same true
put same true
moved 8080 fin true true short true true true
`

// TestWireLayout: the functions derived for @wire structs
// (docs/layout.md) under both backends. testdata/layout_net.dx decodes
// an IPv4 and TCP packet, verifies both checksums, and writes the
// packet back byte for byte with push and put; with an argument, a put
// that does not fit panics. The C of Ipv4Header.get checks its length
// once, and every load after it is unchecked.
func TestWireLayout(t *testing.T) {
	t.Parallel()
	needCC(t)
	src, err := os.ReadFile("testdata/layout_net.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "layout_net.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	get := ""
	for _, part := range strings.Split(c, "\n\n") {
		if strings.Contains(part, "dxf_Ipv4Header_get(") && strings.HasSuffix(part, "}") {
			get = part
		}
	}
	switch {
	case get == "":
		t.Errorf("no definition of Ipv4Header.get in the C")
	case strings.Count(get, "p_xs.len") != 2 || strings.Count(get, "p_at >") != 1:
		t.Errorf("Ipv4Header.get does not check its length once:\n%s", get)
	case strings.Contains(get, "bounds") || strings.Count(get, "dx_load_u16_be(") != 4:
		t.Errorf("Ipv4Header.get loads through a check, or not a word at a time:\n%s", get)
	}
	run := func(backend, bin string) {
		if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != layoutNetWant {
			t.Errorf("%s backend: got %q, %v, want %q", backend, out, err, layoutNetWant)
		}
		out, err := exec.Command(bin, "short").CombinedOutput()
		if err == nil || !strings.Contains(string(out), "index out of range") {
			t.Errorf("%s backend: a put into 19 bytes: got %q, %v, want a panic", backend, out, err)
		}
	}
	run("C", compileC(t, c))
	if _, err := exec.LookPath(clangPath()); err != nil {
		t.Log("no clang: the LLVM backend is not run")
		return
	}
	bc, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatalf("the LLVM backend: %v", err)
	}
	run("LLVM", compileLLVM(t, bc, ll))
}
