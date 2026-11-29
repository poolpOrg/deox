package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The function attributes and module flags of the mitigations
// (docs/hardening.md). clang writes them into the IR it makes from C,
// and gives IR it is handed none of them: a canary, a stack probe, an
// endbr64 or a bti, and the signing of return addresses, are what the
// IR says it wants. So the LLVM backend asks the IR's clang what it
// writes for C compiled with the same flags, by compiling an empty
// function, and puts the same on its own IR. The answer depends on the
// clang (the keys changed between versions) and on its target (clang
// for OpenBSD turns on IBT, BTI and pac-ret by itself).
var (
	probeAttrKeys = []string{"ssp", "sspstrong", "sspreq", `"probe-stack"`, `"stack-probe-size"`,
		`"branch-target-enforcement"`, `"sign-return-address"`, `"sign-return-address-key"`,
		`"guarded-control-stack"`, `"branch-protection-pauth-lr"`, `"no-jump-tables"`}
	probeFlagKeys = []string{"cf-protection-branch", "cf-protection-return", "branch-target-enforcement",
		"sign-return-address", "sign-return-address-all", "sign-return-address-with-bkey",
		"guarded-control-stack", "branch-protection-pauth-lr",
		// What makes the canary's guard, a global of the C library on
		// arm64 glibc, be read through the GOT in a PIE.
		"PIC Level", "PIE Level"}
	probeAttrToken = regexp.MustCompile(`"[^"]*"(?:="[^"]*")?|[^\s{}]+`)
	probeFlagLine  = regexp.MustCompile(`(?m)^!\d+ = !\{(i32 \d+, !"([^"]+)", i32 \d+)\}$`)
)

// irHardening returns the attributes for every function of the IR and
// the module flags, from the flags of the C unit, cached by the clang
// and the flags that matter. Nothing when clang does not answer.
func irHardening(tc toolchain, flags []string, cache string) (attrs, modFlags []string) {
	args := append([]string{}, tc.ir[1:]...)
	for _, f := range flags {
		for _, p := range []string{"-fstack-protector", "-fno-stack-protector", "-fstack-clash-protection", "-fno-stack-clash-protection", "-fcf-protection", "-mbranch-protection", "-fPIE", "-fPIC"} {
			if strings.HasPrefix(f, p) {
				args = append(args, f)
			}
		}
	}
	args = append(args, "-O2", "-S", "-emit-llvm", "-Wno-unused-command-line-argument")
	const probe = "void dx_probe(void) {}\n"
	saved := filepath.Join(cache, "obj", objectKey(tc.target, tc.ir[0], args, "", probe)+".probe.ll")
	ll, err := os.ReadFile(saved)
	if err != nil {
		dir, err := os.MkdirTemp("", "deox-probe-")
		if err != nil {
			return nil, nil
		}
		defer os.RemoveAll(dir)
		src := filepath.Join(dir, "probe.c")
		if os.WriteFile(src, []byte(probe), 0o644) != nil {
			return nil, nil
		}
		out := filepath.Join(dir, "probe.ll")
		if exec.Command(tc.ir[0], append(append([]string{}, args...), "-o", out, src)...).Run() != nil {
			return nil, nil
		}
		if ll, err = os.ReadFile(out); err != nil {
			return nil, nil
		}
		tmp := saved + "." + filepath.Base(dir)
		if os.WriteFile(tmp, ll, 0o644) == nil {
			os.Rename(tmp, saved)
		}
	}
	return parseProbe(string(ll))
}

// parseProbe reads, from the IR of the probe, the attributes of
// dx_probe that are mitigations and the module flags that are.
func parseProbe(ll string) (attrs, modFlags []string) {
	group := ""
	for _, line := range strings.Split(ll, "\n") {
		if strings.HasPrefix(line, "define ") && strings.Contains(line, "@dx_probe(") {
			if i := strings.LastIndex(line, " #"); i >= 0 {
				group = strings.Fields(line[i+1:])[0]
			}
		}
	}
	for _, line := range strings.Split(ll, "\n") {
		body, ok := strings.CutPrefix(line, "attributes "+group+" = {")
		if group == "" || !ok {
			continue
		}
		for _, tok := range probeAttrToken.FindAllString(body, -1) {
			key, _, _ := strings.Cut(tok, "=")
			if slices.Contains(probeAttrKeys, key) {
				attrs = append(attrs, tok)
			}
		}
	}
	for _, m := range probeFlagLine.FindAllStringSubmatch(ll, -1) {
		if slices.Contains(probeFlagKeys, m[2]) {
			modFlags = append(modFlags, m[1])
		}
	}
	return attrs, modFlags
}
