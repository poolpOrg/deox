// Package irharden asks a clang which function attributes and module
// flags it writes on C compiled with given flags, for the LLVM backend
// to put the same on its own IR (docs/hardening.md). clang writes them
// into the IR it makes from C, and gives IR it is handed none: a
// canary, a stack probe, an endbr64 or a bti, the signing of return
// addresses, are what the IR says it wants. The answer depends on the
// clang (the keys changed between versions) and on its target (clang
// for OpenBSD turns on IBT, BTI and pac-ret by itself).
//
// The sanitizers are asked the same way (#501): a sanitizer's pass
// instruments only the functions whose attributes ask for it, which
// clang writes on C under -fsanitize= and on IR it is handed never, so
// the IR's own functions would be left out. The undefined-behaviour
// checks are no pass and no attribute: clang writes them into the code
// it makes from C, and IR has none.
//
// cmd/deox's build and internal/testrun's test binaries both use it.
package irharden

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	attrKeys = []string{"ssp", "sspstrong", "sspreq", `"probe-stack"`, `"stack-probe-size"`,
		`"branch-target-enforcement"`, `"sign-return-address"`, `"sign-return-address-key"`,
		`"guarded-control-stack"`, `"branch-protection-pauth-lr"`, `"no-jump-tables"`,
		"sanitize_thread", "sanitize_address", "sanitize_memory", "sanitize_hwaddress"}
	flagKeys = []string{"cf-protection-branch", "cf-protection-return", "branch-target-enforcement",
		"sign-return-address", "sign-return-address-all", "sign-return-address-with-bkey",
		"guarded-control-stack", "branch-protection-pauth-lr",
		// What makes the canary's guard, a global of the C library on
		// arm64 glibc, be read through the GOT in a PIE.
		"PIC Level", "PIE Level"}
	attrToken = regexp.MustCompile(`"[^"]*"(?:="[^"]*")?|[^\s{}]+`)
	flagLine  = regexp.MustCompile(`(?m)^!\d+ = !\{(i32 \d+, !"([^"]+)", i32 \d+)\}$`)
)

// Source is the C the probe compiles.
const Source = "void dx_probe(void) {}\n"

// Args returns the arguments clang is given for the probe: those that
// follow the compiler in cc (its target and the like), the flags among
// flags that change what it writes, and what makes it write IR. A
// caller that caches the answer keys it by them.
func Args(cc []string, flags []string) []string {
	args := append([]string{}, cc[1:]...)
	for i, f := range flags {
		if f == "-Xclang" && i+3 < len(flags) && flags[i+1] == "-stack-protector" && flags[i+2] == "-Xclang" {
			// The protector's level named to clang's compiler
			// (cmd/deox, clangProtector).
			args = append(args, flags[i:i+4]...)
			continue
		}
		for _, p := range []string{"-fstack-protector", "-fno-stack-protector", "-fstack-clash-protection", "-fno-stack-clash-protection", "-fcf-protection", "-mbranch-protection", "-fPIE", "-fPIC", "-fsanitize=", "-fno-sanitize="} {
			if strings.HasPrefix(f, p) {
				args = append(args, f)
			}
		}
	}
	return append(args, "-O2", "-S", "-emit-llvm", "-Wno-unused-command-line-argument")
}

// Probe returns the attributes for every function of the IR and the
// module flags that the clang of cc (the compiler, then its leading
// arguments) writes for C compiled with flags. saved, when not "", is
// the file the probe's IR is kept in and read back from. Nothing when
// clang does not answer.
func Probe(cc []string, flags []string, saved string) (attrs, modFlags []string) {
	args := Args(cc, flags)
	var ll []byte
	var err error
	if saved != "" {
		ll, err = os.ReadFile(saved)
	}
	if saved == "" || err != nil {
		dir, err := os.MkdirTemp("", "deox-probe-")
		if err != nil {
			return nil, nil
		}
		defer os.RemoveAll(dir)
		// From standard input, named "-": a file of the temporary
		// directory would name it in the IR (ModuleID, source_filename),
		// and the IR kept in the cache under one key would differ from
		// one build to the next (#2453; TestDebugObjectsOneContent's llvm
		// rows compare it).
		out := filepath.Join(dir, "probe.ll")
		cmd := exec.Command(cc[0], append(append([]string{}, args...), "-o", out, "-x", "c", "-")...)
		cmd.Stdin = strings.NewReader(Source)
		if cmd.Run() != nil {
			return nil, nil
		}
		if ll, err = os.ReadFile(out); err != nil {
			return nil, nil
		}
		if saved != "" {
			tmp := saved + "." + filepath.Base(dir)
			if os.WriteFile(tmp, ll, 0o644) == nil {
				os.Rename(tmp, saved)
			}
		}
	}
	return Parse(string(ll))
}

// Parse reads, from the IR of the probe, the attributes of dx_probe
// that are mitigations and the module flags that are.
func Parse(ll string) (attrs, modFlags []string) {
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
		for _, tok := range attrToken.FindAllString(body, -1) {
			key, _, _ := strings.Cut(tok, "=")
			if slices.Contains(attrKeys, key) {
				attrs = append(attrs, tok)
			}
		}
	}
	for _, m := range flagLine.FindAllStringSubmatch(ll, -1) {
		if slices.Contains(flagKeys, m[2]) {
			modFlags = append(modFlags, m[1])
		}
	}
	return attrs, modFlags
}

// passAttr is, for each sanitizer that is an LLVM pass over a module
// (and so instruments what is already instrumented again), the
// function attribute by which clang asks the pass to instrument a
// function. Not undefined, whose checks clang writes as it makes the
// code.
var passAttr = map[string]string{
	"thread":         "sanitize_thread",
	"address":        "sanitize_address",
	"kernel-address": "sanitize_address",
	"hwaddress":      "sanitize_hwaddress",
	"memory":         "sanitize_memory",
}

// PassSanitizers returns the sanitizers that are passes which flags
// leave on, in the order first turned on: each -fsanitize= turns its
// list on, each -fno-sanitize= turns its list off again ("all" every
// one), as clang reads them, left to right.
func PassSanitizers(flags []string) []string {
	var on []string
	for _, f := range flags {
		if v, ok := strings.CutPrefix(f, "-fsanitize="); ok {
			for _, s := range strings.Split(v, ",") {
				if _, pass := passAttr[s]; pass && !slices.Contains(on, s) {
					on = append(on, s)
				}
			}
		} else if v, ok := strings.CutPrefix(f, "-fno-sanitize="); ok {
			for _, s := range strings.Split(v, ",") {
				on = slices.DeleteFunc(on, func(x string) bool { return s == "all" || x == s })
			}
		}
	}
	return on
}

// PassSanitizer reports whether flags leave on a sanitizer that is an
// LLVM pass (PassSanitizers): -fsanitize=address -fno-sanitize=address
// does not.
func PassSanitizer(flags []string) bool { return len(PassSanitizers(flags)) > 0 }

// IRFlags returns the flags among flags that the compile of the IR
// itself takes: a sanitizer's, which runs its pass over the IR and
// instruments the functions Probe's attributes mark for it, those that
// say how the code is placed, and -g, so that a sanitizer's report
// names the IR's functions and lines as it names C's.
func IRFlags(flags []string) []string {
	var out []string
	for _, f := range flags {
		if f == "-fPIE" || f == "-fPIC" || f == "-g" || strings.HasPrefix(f, "-fsanitize=") || strings.HasPrefix(f, "-fno-sanitize=") {
			out = append(out, f)
		}
	}
	return out
}

// Missing returns an error when flags leave on a sanitizer that is a
// pass (PassSanitizers) and attrs, Probe's answer, lacks the sanitize_
// attribute of that sanitizer: the IR's functions would be compiled
// with the flag and instrumented nowhere for it, a run that looks
// sanitized and is not. Each sanitizer asked for needs its own
// attribute: sanitize_address does not answer for thread. A clang that
// did not answer the probe at all is the same. clang is named in the
// error, with the sanitizers it gave nothing for.
func Missing(clang string, flags []string, attrs []string) error {
	var lacking []string
	for _, s := range PassSanitizers(flags) {
		if !slices.Contains(attrs, passAttr[s]) {
			lacking = append(lacking, s)
		}
	}
	if len(lacking) == 0 {
		return nil
	}
	return fmt.Errorf("%s gave no sanitizer attribute for %s, for C compiled with %s: the LLVM backend's IR would run uninstrumented for it (internal/irharden); check that this clang has the sanitizer", clang, strings.Join(lacking, ", "), strings.Join(sanitizerFlags(flags), " "))
}

func sanitizerFlags(flags []string) []string {
	var out []string
	for _, f := range flags {
		if strings.HasPrefix(f, "-fsanitize=") || strings.HasPrefix(f, "-fno-sanitize=") {
			out = append(out, f)
		}
	}
	return out
}
