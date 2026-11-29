package gpugen

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// kernels checks a program and writes the module of each of its
// kernels.
func kernels(t *testing.T, file string) map[string]*Module {
	t.Helper()
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, file, src)
	if len(errs) > 0 {
		t.Fatalf("%s: %v", file, errs[0])
	}
	out := map[string]*Module{}
	for _, kr := range info.KernelRuns {
		if _, done := out[kr.Kernel.Name()]; done {
			continue
		}
		mod, err := Generate(info, kr.Kernel)
		if err != nil {
			t.Fatalf("%s: %v", kr.Kernel.Name(), err)
		}
		out[kr.Kernel.Name()] = mod
	}
	return out
}

// TestModulesValidate runs spirv-val over the module of every kernel of
// testdata, for Vulkan 1.1, when SPIRV-Tools is installed.
func TestModulesValidate(t *testing.T) {
	val, err := exec.LookPath("spirv-val")
	if err != nil {
		t.Skip("no spirv-val (SPIRV-Tools)")
	}
	files, _ := filepath.Glob("testdata/*.dx")
	for _, file := range files {
		for name, mod := range kernels(t, file) {
			path := filepath.Join(t.TempDir(), name+".spv")
			b := make([]byte, 4*len(mod.Words))
			for i, w := range mod.Words {
				binary.LittleEndian.PutUint32(b[4*i:], w)
			}
			if err := os.WriteFile(path, b, 0o644); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(val, "--target-env", "vulkan1.1", path).CombinedOutput(); err != nil {
				dis, _ := exec.Command("spirv-dis", path).CombinedOutput()
				t.Errorf("%s: %s: %v\n%s\n%s", file, name, err, out, dis)
			}
		}
	}
}
