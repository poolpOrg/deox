package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

const constsWant = "11400714785074694791 3668339987 -9223372036854775808 -7 1048576 2097155\n" +
	"true false 233 97 0.5 -0.25 halt other\n" +
	"42 42 1048576 true true\n" +
	"44bc2cf5ad770999 32d153ff\n"

// assembly compiles one C unit to assembly as a build does.
func assembly(t *testing.T, c string) string {
	t.Helper()
	dir := t.TempDir()
	h, _ := Runtime()
	for fname, content := range map[string]string{"deox.h": h, "unit.c": c} {
		if err := os.WriteFile(filepath.Join(dir, fname), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(dir, "unit.s")
	cmd := exec.Command(target.HostCCEnv(target.OnPath), "-std=gnu11", "-O2", "-pthread", "-Wno-unused", "-Wno-parentheses-equality", "-S", "-I", dir, "-o", out, filepath.Join(dir, "unit.c"))
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("cc -S: %v\n%s", err, msg)
	}
	s, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(s)
}

// TestScalarConstants: a package-level `let` of a number, a bool or a
// rune with a constant initialiser is a constant of the program under
// both backends. The generated code holds its value where it is used
// and never loads it: in the assembly of each unit the constant's
// symbol is at most defined, and the IR does not name it at all. A
// `mut` stays a variable; a `let` computed by a pure function is a
// constant too.
func TestScalarConstants(t *testing.T) {
	needCC(t)
	src, err := os.ReadFile("testdata/consts.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "consts.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if out, err := exec.Command(compileC(t, c)).CombinedOutput(); err != nil || string(out) != constsWant {
		t.Errorf("C backend: got %q, %v, want %q", out, err, constsWant)
	}
	consts := []string{"prime_wide", "prime_narrow", "lowest", "small", "limit", "derived", "on", "off", "letter", "byte_a", "half", "third", "halt", "computed"}
	for _, name := range consts {
		if !regexp.MustCompile(`static const dx_\w+ dxg_` + name + ` = `).MatchString(c) {
			t.Errorf("%s is not defined as a constant in the generated C", name)
		}
		if strings.Contains(c, "\tdxg_"+name+" = ") {
			t.Errorf("%s is assigned at start-up", name)
		}
	}
	for _, name := range []string{"counter"} {
		if !strings.Contains(c, "\tdxg_"+name+" = ") {
			t.Errorf("%s, which is not a constant, is not initialised at start-up", name)
		}
	}
	// One unit: the constants are static, so a compiler that folded
	// every use has nothing left to emit for them.
	asm := assembly(t, c)
	for _, name := range consts {
		if strings.Contains(asm, "dxg_"+name) {
			t.Errorf("the assembly still names the constant %s: a use of it reads memory", name)
		}
	}
	if !strings.Contains(asm, "dxg_counter") {
		t.Error("the assembly does not name the variable counter: the check above proves nothing")
	}
	// One unit per package, as a build makes them: the unit of the
	// package that declares a constant defines its symbol, and no
	// unit refers to it otherwise, the constants of another package
	// (the primes of xxhash, read by its own functions) included.
	units, err := GeneratePackages(info, false)
	if err != nil {
		t.Fatalf("generate packages: %v", err)
	}
	def := regexp.MustCompile(`^\s*(\.globl|\.global|\.type|\.size|\.long|\.quad|\.byte|\.value|\.align|\.p2align|\.section|\.data|\.text)\b|^\w+:`)
	sym := regexp.MustCompile(`\bdxe_g_(main_(` + strings.Join(consts, "|") + `)|xxhash_p(32|64)_\d)\b`)
	seen := 0
	for _, u := range units {
		for _, line := range strings.Split(assembly(t, u.C), "\n") {
			if !sym.MatchString(line) {
				continue
			}
			seen++
			if !def.MatchString(line) {
				t.Errorf("package %s: a constant is read from memory: %s", u.Pkg.Path, strings.TrimSpace(line))
			}
		}
	}
	if seen == 0 {
		t.Error("no unit defines a constant's symbol: the check above proves nothing")
	}
	if _, err := exec.LookPath(clangPath()); err != nil {
		t.Log("no clang: the LLVM backend is not run")
		return
	}
	bc, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatalf("the LLVM backend: %v", err)
	}
	if out, err := exec.Command(compileLLVM(t, bc, ll)).CombinedOutput(); err != nil || string(out) != constsWant {
		t.Errorf("LLVM backend: got %q, %v, want %q", out, err, constsWant)
	}
	for _, name := range consts {
		if strings.Contains(ll, "@dxg_"+name) {
			t.Errorf("the IR names the constant %s: a use of it is a load", name)
		}
	}
	if !strings.Contains(ll, "@dxg_counter") {
		t.Error("the IR does not name the variable counter: the check above proves nothing")
	}
}
