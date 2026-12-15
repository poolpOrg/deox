package cgen

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// pyBlake3 runs the Rust BLAKE3 library through its Python binding over
// a file: MODE LEN FILE [KEYHEX|CONTEXT], printing LEN bytes in hex.
const pyBlake3 = `import sys, blake3
mode, n, path = sys.argv[1], int(sys.argv[2]), sys.argv[3]
data = open(path, "rb").read()
if mode == "hash":
    h = blake3.blake3(data)
elif mode == "keyed":
    h = blake3.blake3(data, key=bytes.fromhex(sys.argv[4]))
else:
    h = blake3.blake3(data, derive_key_context=sys.argv[4])
print(h.hexdigest(n))
`

// TestBlake3Interop checks std/crypto/blake3 against b3sum and against the
// Rust library through Python's blake3 module, whichever is installed:
// files of the sizes where the tree changes shape and a few megabytes of
// noise, in the three modes, with the default output and a long one.
func TestBlake3Interop(t *testing.T) {
	slow(t, "compares BLAKE3 with b3sum and python")
	t.Parallel()
	needCC(t)
	b3sumPath, _ := exec.LookPath("b3sum")
	pythonPath, _ := exec.LookPath("python3")
	if pythonPath != "" {
		if err := exec.Command(pythonPath, "-I", "-c", "import blake3").Run(); err != nil {
			pythonPath = ""
		}
	}
	if b3sumPath == "" && pythonPath == "" {
		t.Skip("neither b3sum nor python3 with the blake3 module is installed")
	}
	src, err := os.ReadFile("testdata/b3.dx")
	if err != nil {
		t.Fatal(err)
	}
	bins := map[string]string{"c": compile(t, "b3.dx", src)}
	if _, err := exec.LookPath(clangPath()); err == nil {
		info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "b3.dx", src)
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		c, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		bins["llvm"] = compileLLVM(t, c, ll, Links(info)...)
	}
	dir := t.TempDir()

	rng := rand.New(rand.NewSource(2026))
	key := make([]byte, 32)
	rng.Read(key)
	keyHex := hex.EncodeToString(key)
	const context = "deox 2026-11-19 interop test"
	modes := []struct {
		name string
		arg  string // what b3 and the Python script take after the file
	}{
		{name: "hash"},
		{name: "keyed", arg: keyHex},
		{name: "derive", arg: context},
	}
	// output runs a reference tool and returns the hex it printed.
	output := func(stdin []byte, name string, args ...string) (string, error) {
		cmd := exec.Command(name, args...)
		cmd.Stdin = bytes.NewReader(stdin)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("%s %s: %w\n%s", filepath.Base(name), strings.Join(args, " "), err, stderr.String())
		}
		return strings.TrimSpace(string(out)), nil
	}
	for backend, bin := range bins {
		t.Run(backend, func(t *testing.T) {
			for _, size := range []int{0, 1, 63, 64, 65, 1023, 1024, 1025, 2048, 65536, 65537, 3<<20 + 17} {
				t.Run(fmt.Sprint(size), func(t *testing.T) {
					data := make([]byte, size)
					rng.Read(data)
					in := filepath.Join(dir, fmt.Sprintf("%d.in", size))
					if err := os.WriteFile(in, data, 0o644); err != nil {
						t.Fatal(err)
					}
					for _, mode := range modes {
						for _, length := range []string{"32", "1000"} {
							what := mode.name + " with " + length + " bytes of output"
							args := []string{mode.name, length, in}
							if mode.arg != "" {
								args = append(args, mode.arg)
							}
							got, err := output(nil, bin, args...)
							if err != nil {
								t.Errorf("%s: %v", what, err)
								continue
							}
							if b3sumPath != "" {
								// b3sum reads the key from standard input.
								var stdin []byte
								refArgs := []string{"--no-names", "--length", length}
								switch mode.name {
								case "keyed":
									refArgs = append(refArgs, "--keyed")
									stdin = key
								case "derive":
									refArgs = append(refArgs, "--derive-key", context)
								}
								want, err := output(stdin, b3sumPath, append(refArgs, in)...)
								if err != nil {
									t.Errorf("%s: %v", what, err)
								} else if got != want {
									t.Errorf("%s: got %s, b3sum says %s", what, got, want)
								}
							}
							if pythonPath != "" {
								want, err := output(nil, pythonPath, append([]string{"-I", "-c", pyBlake3}, args...)...)
								if err != nil {
									t.Errorf("%s: %v", what, err)
								} else if got != want {
									t.Errorf("%s: got %s, Python's blake3 says %s", what, got, want)
								}
							}
						}
					}
				})
			}

		})
	}
}
