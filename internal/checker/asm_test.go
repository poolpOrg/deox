package checker

import (
	"os"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestAsmTargets checks ok/asm.dx for each target with an asm block,
// and that a target without one is refused with what to add.
func TestAsmTargets(t *testing.T) {
	src, err := os.ReadFile("testdata/ok/asm.dx")
	if err != nil {
		t.Fatal(err)
	}
	for _, tg := range []target.Target{{OS: "linux", Arch: "amd64"}, {OS: "linux", Arch: "arm64"}, {OS: "none", Arch: "amd64"}, {OS: "darwin", Arch: "arm64"}, {OS: "linux", Arch: "riscv64"},
		{OS: "linux", Arch: "386"}, {OS: "linux", Arch: "arm"}, {OS: "none", Arch: "arm"}, {OS: "none", Arch: "arm", Board: "cortexm33"}, {OS: "none", Arch: "arm", Board: "cortexm0p"}, {OS: "none", Arch: "riscv32"}} {
		if _, errs := Check(Config{StdRoot: stdRoot, Target: tg}, "asm.dx", src); len(errs) != 0 {
			t.Errorf("%s: %v", tg, errs)
		}
	}

	only := `fn pause() {
    unsafe {
        asm {
            amd64 { "pause" }
        }
    }
}

fn main() { pause() }
`
	for _, c := range []struct {
		tg   target.Target
		want string
	}{
		{target.Target{OS: "linux", Arch: "amd64"}, ""},
		{target.Target{OS: "none", Arch: "amd64"}, ""},
		{target.Target{OS: "linux", Arch: "arm64"}, "3:9: this asm has no block for arm64, which the build targets: add arm64 { ... } to it, or move the function into a file whose name ends in _amd64.dx and give arm64 one of its own (SPEC §8.5)"},
		{target.Target{OS: "linux", Arch: "386"}, "3:9: this asm has no block for 386, which the build targets: add 386 { ... } to it, or move the function into a file whose name ends in _amd64.dx and give 386 one of its own (SPEC §8.5)"},
		{target.Target{OS: "none", Arch: "arm", Board: "cortexm0p"}, "3:9: this asm has no block for arm, which the build targets: add arm { ... } to it, or move the function into a file whose name ends in _amd64.dx and give arm one of its own (SPEC §8.5)"},
		{target.Target{OS: "none", Arch: "riscv32"}, "3:9: this asm has no block for riscv32, which the build targets: add riscv32 { ... } to it, or move the function into a file whose name ends in _amd64.dx and give riscv32 one of its own (SPEC §8.5)"},
		{target.Target{OS: "wasi", Arch: "wasm32"}, "3:9: this asm is built for wasi/wasm32, which has no inline assembly: move the function into a file whose name ends in _amd64.dx or _arm64.dx and give wasi/wasm32 one without asm (SPEC §8.5)"},
	} {
		_, errs := Check(Config{StdRoot: stdRoot, Target: c.tg}, "pause.dx", []byte(only))
		var got []string
		for _, e := range errs {
			got = append(got, e.Pos.String()+": "+e.Msg)
		}
		if strings.Join(got, "\n") != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.tg, got, c.want)
		}
	}
}

// TestAsmIsASite checks that an asm statement is a site of its own in
// Info.Caps, with its architectures, beside the unsafe block around it.
func TestAsmIsASite(t *testing.T) {
	src := `fn pause() {
    unsafe {
        asm {
            amd64 { "pause" }
            arm64 { "yield" }
        }
    }
}

fn main() { pause() }
`
	info, errs := Check(Config{StdRoot: stdRoot}, "pause.dx", []byte(src))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	for fn, fc := range info.Caps.Funcs {
		if fn.Name() != "pause" {
			continue
		}
		var sites []string
		for _, s := range fc.Own {
			sites = append(sites, s.Pos.String()+" "+s.What)
		}
		if got, want := strings.Join(sites, ", "), "2:5 unsafe, 3:9 asm amd64 arm64"; got != want {
			t.Errorf("sites of pause: %s, want %s", got, want)
		}
		if fc.Set&CapUnsafe == 0 {
			t.Errorf("pause does not use unsafe")
		}
		return
	}
	t.Fatal("no caps for pause")
}

// TestAsmArmFloat checks an arm block's float classes and registers
// against the target's core (docs/asm.md, decision 6): linux/arm's
// VFPv3-D16 has sreg and dreg, the M4's and the M33's units sreg alone,
// and the M0+ none. A target that is not an Arm takes both.
func TestAsmArmFloat(t *testing.T) {
	src := `fn add(x: f32, y: f64) -> f64 {
    let mut a: f32 = 0.0
    let mut b: f64 = 0.0
    unsafe {
        asm {
            arm {
                "vadd.f32 {a}, {x}, {x}"
                "vadd.f64 {b}, {y}, {y}"
                x = in(sreg) x
                a = out(sreg) a
                y = in(dreg) y
                b = out(dreg) b
                out("s2") _
                out("d3") _
            }
        }
    }
    return a as f64 + b
}

fn main() { discard add(1.0, 2.0) }
`
	m4 := "the floating-point unit of the Cortex-M4 (none/arm) is single-precision, with no d registers; use sreg for an f32, or pass an f64's bits in two u32 halves"
	m33 := "the floating-point unit of the Cortex-M33 (none-cortexm33/arm) is single-precision, with no d registers; use sreg for an f32, or pass an f64's bits in two u32 halves"
	m0 := "the Cortex-M0+ (none-cortexm0p/arm) has no floating-point unit; pass an f32's bits, x.to_bits(), in reg, or an f64's in two u32 halves"
	for _, c := range []struct {
		tg   target.Target
		want []string
	}{
		{target.Target{OS: "linux", Arch: "arm"}, nil},
		{target.Target{OS: "none", Arch: "arm"}, []string{"11:24: dreg: " + m4, "12:25: dreg: " + m4, `14:21: "d3": ` + m4}},
		{target.Target{OS: "none", Arch: "arm", Board: "cortexm33"}, []string{"11:24: dreg: " + m33, "12:25: dreg: " + m33, `14:21: "d3": ` + m33}},
		{target.Target{OS: "none", Arch: "arm", Board: "cortexm0p"}, []string{"9:24: sreg: " + m0, "10:25: sreg: " + m0, "11:24: dreg: " + m0, "12:25: dreg: " + m0, `13:21: "s2": ` + m0, `14:21: "d3": ` + m0}},
	} {
		_, errs := Check(Config{StdRoot: stdRoot, Target: c.tg}, "vfp.dx", []byte(src))
		var got []string
		for _, e := range errs {
			got = append(got, e.Pos.String()+": "+e.Msg)
		}
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s:\n got %q\nwant %q", c.tg, got, c.want)
		}
	}
}
