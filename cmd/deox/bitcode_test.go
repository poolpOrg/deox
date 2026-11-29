package main

import "testing"

// clangLinksBitcode decides whether the LLVM backend links its C unit
// into the IR's module: clang 16 ignores -mlink-bitcode-file for an IR
// file, and the build then compiles the unit on its own.
func TestClangLinksBitcode(t *testing.T) {
	for _, c := range []struct {
		version string
		want    bool
	}{
		{"Debian clang version 16.0.6 (15~deb12u1)\nTarget: riscv64-unknown-linux-gnu", false},
		{"Ubuntu clang version 15.0.7", false},
		{"Ubuntu clang version 17.0.6 (9ubuntu1)", true},
		{"Ubuntu clang version 18.1.3 (1ubuntu1)", true},
		{"clang version 19.1.7", true},
		{"Android (12470979, +pgo, +bolt, +lto, +mlgo, based on r522817c) clang version 18.0.3", true},
		{"Apple clang version 15.0.0 (clang-1500.3.9.4)", false},
		{"Apple clang version 16.0.0 (clang-1600.0.26.6)", true},
		{"Apple clang version 21.0.0 (clang-2100.4.1.1)", true},
		{"something else entirely", true},
	} {
		if got := clangLinksBitcode(c.version); got != c.want {
			t.Errorf("%q: got %v, want %v", c.version, got, c.want)
		}
	}
}
