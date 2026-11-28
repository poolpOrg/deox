package cgen

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pyPack and pyUnpack run Python's zlib over a file: FORMAT LEVEL IN OUT
// and FORMAT IN OUT. wbits selects the container: 31 gzip, 15 zlib, -15
// raw DEFLATE.
const (
	pyBits = `import sys, zlib
bits = {"gzip": 31, "zlib": 15, "deflate": -15}[sys.argv[1]]
`
	pyPack = pyBits + `c = zlib.compressobj(int(sys.argv[2]), zlib.DEFLATED, bits)
data = open(sys.argv[3], "rb").read()
open(sys.argv[4], "wb").write(c.compress(data) + c.flush())
`
	pyUnpack = pyBits + `d = zlib.decompressobj(bits)
data = d.decompress(open(sys.argv[2], "rb").read()) + d.flush()
if not d.eof or d.unused_data:
    sys.exit("the stream is not exactly one whole stream")
open(sys.argv[3], "wb").write(data)
`
)

// compressInputs are the files every direction of the interoperability
// test carries: the edge sizes, text, runs, every byte value, noise from
// a seeded generator, and text several times the 32 KiB window.
func compressInputs(t *testing.T) map[string][]byte {
	t.Helper()
	spec, err := os.ReadFile("../../SPEC.md")
	if err != nil {
		t.Fatalf("reading the text input: %v", err)
	}
	every := make([]byte, 256)
	for i := range every {
		every[i] = byte(i)
	}
	rng := rand.New(rand.NewSource(2026))
	noise := make([]byte, 150000)
	rng.Read(noise)
	// Text with repeats both inside and far outside the window.
	long := bytes.Repeat(append(append([]byte{}, spec...), noise[:5000]...), 5)
	return map[string][]byte{
		"empty":       {},
		"one-byte":    []byte("A"),
		"text":        spec,
		"runs":        bytes.Repeat([]byte("a"), 300000),
		"every-byte":  bytes.Repeat(every, 3),
		"noise":       noise,
		"past-window": long,
	}
}

// TestCompressionInterop checks std/compress/flate, std/compress/gzip and std/compress/zlib against
// the system's gzip and Python's zlib, in both directions: what they
// write must be read here, and what is written here must be read by
// them. Each tool's half is skipped when the tool is absent.
func TestCompressionInterop(t *testing.T) {
	slow(t, "compares the compressors with the system's tools")
	t.Parallel()
	needCC(t)
	src, err := os.ReadFile("testdata/interop.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "interop.dx", src)
	dir := t.TempDir()
	gzipPath, _ := exec.LookPath("gzip")
	pythonPath, _ := exec.LookPath("python3")
	if pythonPath != "" {
		if err := exec.Command(pythonPath, "-I", "-c", "import zlib").Run(); err != nil {
			pythonPath = ""
		}
	}
	if gzipPath == "" && pythonPath == "" {
		t.Skip("neither gzip nor python3 with zlib is installed")
	}
	run := func(t *testing.T, name string, args ...string) error {
		t.Helper()
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s %s: %w\n%s", filepath.Base(name), strings.Join(args, " "), err, out)
		}
		return nil
	}
	same := func(t *testing.T, what, path string, want []byte) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v", what, err)
			return
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s: %d bytes came back, not the %d that went in", what, len(got), len(want))
		}
	}
	for name, data := range compressInputs(t) {
		t.Run(name, func(t *testing.T) {
			in := filepath.Join(dir, name+".in")
			packed := filepath.Join(dir, name+".packed")
			out := filepath.Join(dir, name+".out")
			if err := os.WriteFile(in, data, 0o644); err != nil {
				t.Fatal(err)
			}
			if gzipPath != "" {
				for _, level := range []string{"-1", "-6", "-9"} {
					gz, err := exec.Command(gzipPath, level, "-c", in).Output()
					if err != nil {
						t.Fatalf("gzip %s: %v", level, err)
					}
					if err := os.WriteFile(packed, gz, 0o644); err != nil {
						t.Fatal(err)
					}
					os.Remove(out)
					if err := run(t, bin, "unpack", "gzip", packed, out); err != nil {
						t.Errorf("reading gzip %s: %v", level, err)
						continue
					}
					same(t, "gzip "+level+" read here", out, data)
				}
				for _, level := range []string{"0", "1", "6", "9"} {
					if err := run(t, bin, "pack", "gzip", level, in, packed); err != nil {
						t.Fatal(err)
					}
					got, err := exec.Command(gzipPath, "-dc", packed).Output()
					if err != nil {
						t.Errorf("gzip -d on level %s written here: %v", level, err)
						continue
					}
					if !bytes.Equal(got, data) {
						t.Errorf("gzip -d on level %s written here: %d bytes, not %d", level, len(got), len(data))
					}
				}
			}
			if pythonPath != "" {
				for _, format := range []string{"gzip", "zlib", "deflate"} {
					for _, level := range []string{"0", "1", "6", "9"} {
						what := format + " level " + level
						if err := run(t, pythonPath, "-I", "-c", pyPack, format, level, in, packed); err != nil {
							t.Fatal(err)
						}
						os.Remove(out)
						if err := run(t, bin, "unpack", format, packed, out); err != nil {
							t.Errorf("reading Python's %s: %v", what, err)
						} else {
							same(t, "Python's "+what+" read here", out, data)
						}
						if err := run(t, bin, "pack", format, level, in, packed); err != nil {
							t.Fatal(err)
						}
						os.Remove(out)
						if err := run(t, pythonPath, "-I", "-c", pyUnpack, format, packed, out); err != nil {
							t.Errorf("Python reading %s written here: %v", what, err)
						} else {
							same(t, what+" written here, read by Python", out, data)
						}
					}
				}
			}
		})
	}
}

// TestCompressionRejects feeds damaged and truncated files, made from
// one gzip itself wrote when it is there, to the decompressors: each
// must fail with an error, not a panic (which would exit with a signal)
// and not a wrong answer, and a few thousand random mutations must do
// the same.
func TestCompressionRejects(t *testing.T) {
	t.Parallel()
	needCC(t)
	src, err := os.ReadFile("testdata/interop.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "interop.dx", src)
	dir := t.TempDir()
	spec, err := os.ReadFile("../../SPEC.md")
	if err != nil {
		t.Fatal(err)
	}
	text := spec[:40000]
	in := filepath.Join(dir, "text")
	good := filepath.Join(dir, "good.gz")
	if err := os.WriteFile(in, text, 0o644); err != nil {
		t.Fatal(err)
	}
	if gzipPath, err := exec.LookPath("gzip"); err == nil {
		gz, err := exec.Command(gzipPath, "-6", "-c", in).Output()
		if err != nil {
			t.Fatalf("gzip: %v", err)
		}
		if err := os.WriteFile(good, gz, 0o644); err != nil {
			t.Fatal(err)
		}
	} else if out, err := exec.Command(bin, "pack", "gzip", "6", in, good).CombinedOutput(); err != nil {
		t.Fatalf("pack: %v\n%s", err, out)
	}
	file, err := os.ReadFile(good)
	if err != nil {
		t.Fatal(err)
	}
	flip := func(at int) []byte {
		b := append([]byte{}, file...)
		b[at] ^= 0x20
		return b
	}
	cases := map[string][]byte{
		"empty":               {},
		"header only":         file[:10],
		"cut in the data":     file[:len(file)/2],
		"cut in the trailer":  file[:len(file)-5],
		"one byte short":      file[:len(file)-1],
		"a flipped magic":     flip(0),
		"a flipped method":    flip(2),
		"a flipped data bit":  flip(len(file) / 3),
		"a flipped late bit":  flip(len(file) - 20),
		"a flipped checksum":  flip(len(file) - 7),
		"a flipped length":    flip(len(file) - 2),
		"a byte after":        append(append([]byte{}, file...), 0),
		"not gzip at all":     text[:1000],
		"a second, cut short": append(append([]byte{}, file...), file[:len(file)/2]...),
	}
	bad := filepath.Join(dir, "bad.gz")
	out := filepath.Join(dir, "bad.out")
	for name, data := range cases {
		if err := os.WriteFile(bad, data, 0o644); err != nil {
			t.Fatal(err)
		}
		msg, err := exec.Command(bin, "unpack", "gzip", bad, out).CombinedOutput()
		exit, ok := err.(*exec.ExitError)
		if !ok || exit.ExitCode() != 1 || !strings.HasPrefix(string(msg), "interop: gzip: ") {
			t.Errorf("%s: want exit 1 with a gzip error, got %v: %s", name, err, msg)
		}
	}
	// The mutations: nothing may panic, and nothing accepted may differ.
	msg, err := exec.Command(bin, "fuzz", "20261119", "4000", good).CombinedOutput()
	if err != nil {
		t.Fatalf("fuzz: %v\n%s", err, msg)
	}
	t.Logf("%s", strings.TrimSpace(string(msg)))
	if !strings.HasPrefix(string(msg), "4000 damaged files: ") {
		t.Errorf("fuzz: unexpected report %q", msg)
	}
}
