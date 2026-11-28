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
	for _, tg := range []target.Target{{OS: "linux", Arch: "amd64"}, {OS: "linux", Arch: "arm64"}, {OS: "none", Arch: "amd64"}, {OS: "darwin", Arch: "arm64"}, {OS: "linux", Arch: "riscv64"}} {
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
