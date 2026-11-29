package target

import (
	"slices"
	"testing"
)

// TestHardenFlags holds the table of docs/hardening.md.
func TestHardenFlags(t *testing.T) {
	cases := []struct {
		target  string
		opt     bool
		cflags  []string
		ldflags []string
	}{
		{"linux/amd64", true, []string{"-fPIE", "-fstack-protector-strong", "-fcf-protection=branch", "-fstack-clash-protection", "-U_FORTIFY_SOURCE", "-D_FORTIFY_SOURCE=2"}, []string{"-pie", "-Wl,-z,relro,-z,now", "-Wl,-z,noexecstack"}},
		{"linux/arm64", false, []string{"-fPIE", "-fstack-protector-strong", "-mbranch-protection=standard", "-fstack-clash-protection"}, []string{"-pie", "-Wl,-z,relro,-z,now", "-Wl,-z,noexecstack"}},
		{"linux/riscv64", true, []string{"-fPIE", "-fstack-protector-strong", "-U_FORTIFY_SOURCE", "-D_FORTIFY_SOURCE=2"}, []string{"-pie", "-Wl,-z,relro,-z,now", "-Wl,-z,noexecstack"}},
		{"openbsd/amd64", true, []string{"-fPIE", "-fstack-protector-strong", "-fcf-protection=branch"}, []string{"-pie", "-Wl,-z,relro,-z,now", "-Wl,-z,noexecstack"}},
		{"freebsd/arm64", true, []string{"-fPIE", "-fstack-protector-strong", "-mbranch-protection=standard"}, []string{"-pie", "-Wl,-z,relro,-z,now", "-Wl,-z,noexecstack"}},
		{"darwin/arm64", true, []string{"-fstack-protector-strong"}, nil},
		{"windows/amd64", true, nil, []string{"-Wl,--dynamicbase,--high-entropy-va,--nxcompat"}},
		{"wasi/wasm32", true, nil, nil},
		{"none/amd64", true, nil, nil},
	}
	for _, c := range cases {
		tg, err := Parse(c.target)
		if err != nil {
			t.Fatal(err)
		}
		if got := tg.HardenFlags(c.opt); !slices.Equal(got, c.cflags) {
			t.Errorf("%s HardenFlags(%v) = %q, want %q", c.target, c.opt, got, c.cflags)
		}
		if got := tg.HardenLDFlags(); !slices.Equal(got, c.ldflags) {
			t.Errorf("%s HardenLDFlags() = %q, want %q", c.target, got, c.ldflags)
		}
	}
}
