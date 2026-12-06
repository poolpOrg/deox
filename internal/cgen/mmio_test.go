package cgen

import (
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

const mmioSrc = `import "volatile"

@bits(u32) struct Flags {
    _: u5
    tx_full: bool
    _: u26
}

@mmio struct Dev {
    @rw dr: u32
    _: [20]u8
    @ro fr: Flags
    @wo bytes: [4]u8
    @rw wide: u64
}

@noinline fn status(d: volatile.Regs[Dev]) -> bool {
    return d.fr.read().tx_full
}

@noinline fn send(d: volatile.Regs[Dev], v: u32) {
    d.dr.write(v)
}

@noinline fn poke(d: volatile.Regs[Dev], i: int, b: u8) {
    d.bytes[i].write(b)
}

@noinline fn twice(d: volatile.Regs[Dev]) -> u64 {
    return d.wide.read() + d.wide.read()
}

fn main() {
    unsafe {
        let d = volatile.at[Dev](0x1000)
        println(f"{status(d)} {twice(d)}")
        send(d, 1)
        poke(d, 2, 3)
    }
}
`

// TestMmioCode reads what both backends make of the registers of an
// @mmio struct (docs/layout.md, step 6): each read() and write(v) is
// exactly one volatile access of the register's width at its offset,
// a @bits register its word, an element of an array of registers
// checked against the array's length first.
func TestMmioCode(t *testing.T) {
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "mmio.dx", []byte(mmioSrc))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	// body is the definition of a function whose name ends in name.
	body := func(text, open, name string) string {
		lines := strings.Split(text, "\n")
		for i, l := range lines {
			if !strings.HasPrefix(l, open) || !strings.Contains(l, "_"+name+"(") || !strings.HasSuffix(l, "{") {
				continue
			}
			for j := i + 1; j < len(lines); j++ {
				if lines[j] == "}" {
					return strings.Join(lines[i:j+1], "\n")
				}
			}
		}
		t.Errorf("no definition of %s", name)
		return ""
	}
	count := func(s, re string) int { return len(regexp.MustCompile(re).FindAllString(s, -1)) }
	for _, k := range []struct {
		name          string
		loads, stores int
		load, store   string
	}{
		{"status", 1, 0, `\(\*\(const volatile uint32_t \*\)\(\(uint8_t \*\)\(\S+\)\.m_base \+ 24\)\)`, ""},
		{"send", 0, 1, "", `volatile uint32_t \*\S+ = \(volatile uint32_t \*\)\(\(uint8_t \*\)\(\S+\)\.m_base \+ 0\);`},
		{"poke", 0, 1, "", `volatile uint8_t \*\S+ = \(volatile uint8_t \*\)\(\(\(uint8_t \*\)\(\S+\)\.m_base \+ 28\) \+ \S+ \* 1\);`},
		{"twice", 2, 0, `\(\*\(const volatile uint64_t \*\)\(\(uint8_t \*\)\(\S+\)\.m_base \+ 32\)\)`, ""},
	} {
		b := body(c, "", k.name)
		if n := count(b, `const volatile`); n != k.loads || (k.load != "" && count(b, k.load) != k.loads) {
			t.Errorf("C: %s has %d volatile loads, want %d like %s:\n%s", k.name, n, k.loads, k.load, b)
		}
		if n := count(b, `\(volatile uint\d+_t \*\)`); n != k.stores || (k.store != "" && count(b, k.store) != k.stores) {
			t.Errorf("C: %s has %d volatile stores, want %d like %s:\n%s", k.name, n, k.stores, k.store, b)
		}
		if k.name == "poke" && !strings.Contains(b, "dx_bounds(") {
			t.Errorf("C: poke does not check its index:\n%s", b)
		}
	}

	_, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []struct {
		name          string
		loads, stores int
		ty            string
	}{
		{"status", 1, 0, "i32"},
		{"send", 0, 1, "i32"},
		{"poke", 0, 1, "i8"},
		{"twice", 2, 0, "i64"},
	} {
		b := body(ll, "define", k.name)
		if n := count(b, `load volatile `+k.ty+`, ptr %\S+, align \d`); n != k.loads || count(b, `load volatile`) != k.loads {
			t.Errorf("IR: %s has %d volatile loads of %s, want %d:\n%s", k.name, n, k.ty, k.loads, b)
		}
		if n := count(b, `store volatile `+k.ty+` \S+, ptr %\S+, align \d`); n != k.stores || count(b, `store volatile`) != k.stores {
			t.Errorf("IR: %s has %d volatile stores of %s, want %d:\n%s", k.name, n, k.ty, k.stores, b)
		}
	}
}
