package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestVulkan runs testdata/vulkan.dx, which drives a Vulkan device
// through the FFI alone: vulkan.h imported as a package, and a compute
// pipeline over a SPIR-V module written out by hand (docs/gpu.md, step
// 1). CI installs Mesa's lavapipe, a Vulkan device on the processor,
// so the dispatch runs there without a GPU.
func TestVulkan(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang, which reads vulkan.h")
	}
	probe := t.TempDir()
	if exec.Command("clang", "-x", "c", "-fsyntax-only", "-include", "vulkan/vulkan.h", "/dev/null").Run() != nil {
		t.Skip("no vulkan/vulkan.h")
	}
	main := filepath.Join(probe, "main.c")
	if err := os.WriteFile(main, []byte("#include <vulkan/vulkan.h>\nint main(void) { return vkCreateInstance == 0; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("clang", "-o", filepath.Join(probe, "main"), main, "-lvulkan").CombinedOutput(); err != nil {
		t.Skipf("no Vulkan loader to link against: %s", out)
	}
	src, err := filepath.Abs("testdata/vulkan.dx")
	if err != nil {
		t.Fatal(err)
	}
	out, errs, code := cli(t, sharedCache(t), t.TempDir(), "", "run", src)
	if code == 3 && out == "no vulkan device\n" {
		t.Skip("no Vulkan device with a compute queue")
	}
	if want := "1 12 23 34 45 56 67 78\n"; code != 0 || out != want {
		t.Errorf("deox run vulkan.dx: exit %d, want %q\n%s%s", code, want, out, errs)
	}
}

// TestVulkanModule holds the SPIR-V words of testdata/vulkan.dx to the
// assembly its comment shows, and the module to Vulkan's rules, where
// SPIRV-Tools is installed.
func TestVulkanModule(t *testing.T) {
	t.Parallel()
	as, err := exec.LookPath("spirv-as")
	if err != nil {
		t.Skip("no spirv-as, of SPIRV-Tools")
	}
	text, err := os.ReadFile("testdata/vulkan.dx")
	if err != nil {
		t.Fatal(err)
	}
	asm, words := vulkanModule(t, string(text))
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "add.spvasm"), []byte(asm), 0o644); err != nil {
		t.Fatal(err)
	}
	spv := filepath.Join(dir, "add.spv")
	if out, err := exec.Command(as, "--target-env", "vulkan1.1", "-o", spv, filepath.Join(dir, "add.spvasm")).CombinedOutput(); err != nil {
		t.Fatalf("spirv-as: %v\n%s", err, out)
	}
	bin, err := os.ReadFile(spv)
	if err != nil {
		t.Fatal(err)
	}
	var want []uint32
	for i := 0; i+4 <= len(bin); i += 4 {
		want = append(want, binary.LittleEndian.Uint32(bin[i:]))
	}
	if fmt.Sprint(words) != fmt.Sprint(want) {
		t.Errorf("the words of ADD are not what spirv-as makes of the comment's assembly:\n got %08x\nwant %08x", words, want)
	}
	if val, err := exec.LookPath("spirv-val"); err == nil {
		if out, err := exec.Command(val, "--target-env", "vulkan1.1", spv).CombinedOutput(); err != nil {
			t.Errorf("spirv-val: %v\n%s", err, out)
		}
	}
}

// vulkanModule reads the assembly out of vulkan.dx's comment and the
// words out of its ADD array.
func vulkanModule(t *testing.T, text string) (string, []uint32) {
	t.Helper()
	var asm strings.Builder
	in := false
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(line, "// The module is this assembly"):
			in = true
		case in && strings.HasPrefix(line, "//"):
			asm.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "//"), " ") + "\n")
		case in:
			in = false
		}
	}
	start := strings.Index(text, "let ADD")
	end := strings.Index(text[start:], "]\n")
	if asm.Len() == 0 || start < 0 || end < 0 {
		t.Fatal("vulkan.dx has no assembly comment or no ADD array")
	}
	body := text[start : start+end]
	body = body[strings.Index(body, "= [")+3:]
	var words []uint32
	for _, m := range regexp.MustCompile(`0x[0-9a-fA-F]+`).FindAllString(body, -1) {
		w, err := strconv.ParseUint(m[2:], 16, 32)
		if err != nil {
			t.Fatal(err)
		}
		words = append(words, uint32(w))
	}
	return asm.String(), words
}
