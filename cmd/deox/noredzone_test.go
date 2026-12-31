package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// TestFreeIRNoRedZone: every function the LLVM backend's IR defines for
// none/amd64 says noredzone (#2479). An interrupt's frame is pushed
// below the stack pointer, where a leaf function without it keeps its
// locals: the C units get -mno-red-zone (target.FreestandingFlags), but
// a flag of clang's does not reach IR, whose functions carry it as an
// attribute. Every IR file clang is given for the build is read, through
// a $DEOX_CLANG that keeps a copy of each: the program's unit, its
// split-frame wrappers and bodies, its functions written in assembly,
// and the frame measure's compiles of them, release and -g. The boot
// kernel is the program, for its assembly, its exports and its split
// frames. amd64 alone: AAPCS64 (aarch64-none-elf) and the RISC-V psABI
// let no function keep data below its stack pointer, so a leaf there
// makes its frame first; only Apple's arm64 ABI has a red zone, and it
// is no none target's (#2479).
func TestFreeIRNoRedZone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the compiler's stand-in is a shell script")
	}
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skipf("no %s", "clang")
	}
	// Another architecture's objects are joined by ld.lld (freecmd.go).
	if runtime.GOARCH != "amd64" {
		if _, err := exec.LookPath("ld.lld"); err != nil {
			t.Skipf("no %s to join the objects for none/amd64", "ld.lld")
		}
	}
	t.Parallel()
	kernel, _ := filepath.Abs("testdata/freestanding/boot/kernel")
	dir := t.TempDir()
	kept := filepath.Join(dir, "ir")
	if err := os.Mkdir(kept, 0o755); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(dir, "clang")
	script := "#!/bin/sh\nn=0\nfor a in \"$@\"; do\n\tcase \"$a\" in\n\t*.ll) n=$((n+1)); cp \"$a\" \"" + kept + "/$$-$n-$(basename \"$a\")\" ;;\n\tesac\ndone\nexec \"" + clang + "\" \"$@\"\n"
	if err := os.WriteFile(shim, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"release", "-g"} {
		args := []string{"build", "-backend=llvm", "-target", "none/amd64", "-o", filepath.Join(dir, "k"+mode+".o"), kernel}
		if mode != "release" {
			args = append([]string{"build", mode}, args[1:]...)
		}
		cmd := exec.Command(driver(t), args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+filepath.Join(dir, "cache"), "DEOX_CLANG="+shim)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("deox %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	files, _ := filepath.Glob(filepath.Join(kept, "*.ll"))
	if len(files) == 0 {
		t.Fatal("clang was given no IR: the build no longer compiles through $DEOX_CLANG, and this test reads nothing")
	}
	group := regexp.MustCompile(`#[0-9]+`)
	defines := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(b), "\n")
		groups := map[string]string{}
		for _, l := range lines {
			if rest, ok := strings.CutPrefix(l, "attributes "); ok {
				if name, body, ok := strings.Cut(rest, " = "); ok {
					groups[name] = body
				}
			}
		}
		for _, l := range lines {
			if !strings.HasPrefix(l, "define ") {
				continue
			}
			defines++
			attrs := l
			for _, g := range group.FindAllString(l, -1) {
				attrs += " " + groups[g]
			}
			if !regexp.MustCompile(`\bnoredzone\b`).MatchString(attrs) {
				t.Errorf("%s: a function without noredzone, whose locals an interrupt's frame may overwrite: %s", filepath.Base(f), l)
			}
		}
	}
	if defines == 0 {
		t.Fatal("the IR clang was given defines no function")
	}
	t.Logf("%d IR files, %d functions defined, every one noredzone", len(files), defines)
}
