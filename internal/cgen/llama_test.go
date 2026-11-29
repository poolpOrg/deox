package cgen

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

const llamaPrompt = "the cat sat on the mat, and it's 42"

// TestLlama runs examples/llama (docs/tensors.md, step 7) on a tiny
// model whose weights llamaGGUF draws from a fixed seed: its greedy
// tokens, under both backends, are llamaWant and llamaQ8Want; its
// logits are within 1e-4 of testdata/llama_ref.py's, a reference in
// Python's f64 with nothing past its standard library, and its tokens
// the same; and the Q8_0 model's text is llama.cpp's when a llama.cpp
// tool is installed.
func TestLlama(t *testing.T) {
	t.Parallel()
	needCC(t)
	dir := t.TempDir()
	models := map[string]string{"f32": filepath.Join(dir, "tiny.gguf"), "q8": filepath.Join(dir, "tiny-q8.gguf")}
	for kind, path := range models {
		if err := os.WriteFile(path, llamaGGUF(kind == "q8"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, "../../examples/llama")
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	bins := map[string]string{"c": compileC(t, c, Links(info)...)}
	if _, err := exec.LookPath(clangPath()); err == nil {
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatalf("the LLVM backend refuses the program: %v", err)
		}
		bins["llvm"] = compileLLVM(t, bc, ll, Links(info)...)
	}
	run := func(t *testing.T, bin string, args ...string) string {
		t.Helper()
		out, err := exec.Command(bin, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("llama %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	for backend, bin := range bins {
		t.Run(backend, func(t *testing.T) {
			if got := run(t, bin, models["f32"], llamaPrompt); got != llamaWant {
				t.Errorf("F32 model:\n%s\nwant:\n%s", got, llamaWant)
			}
			if got := run(t, bin, models["q8"], llamaPrompt); got != llamaQ8Want {
				t.Errorf("Q8_0 model:\n%s\nwant:\n%s", got, llamaQ8Want)
			}
		})
	}

	t.Run("python", func(t *testing.T) {
		py := have("python3")
		if py == "" {
			t.Skip("python3 is not installed, so the logits are not held to the reference")
		}
		got := llamaLines(t, run(t, bins["c"], models["f32"], llamaPrompt, "-logits"))
		out, err := exec.Command(py, "testdata/llama_ref.py", models["f32"], llamaPrompt, "16").CombinedOutput()
		if err != nil {
			t.Fatalf("llama_ref.py: %v\n%s", err, out)
		}
		want := llamaLines(t, string(out))
		if got.prompt != want.prompt || got.tokens != want.tokens {
			t.Errorf("prompt %q, tokens %q; the reference's %q, %q", got.prompt, got.tokens, want.prompt, want.tokens)
		}
		if len(got.logits) != len(want.logits) {
			t.Fatalf("%d steps of logits, the reference %d", len(got.logits), len(want.logits))
		}
		for s := range got.logits {
			for i := range got.logits[s] {
				if d := math.Abs(got.logits[s][i] - want.logits[s][i]); d > 1e-4 {
					t.Fatalf("step %d, logit %d: %g, the reference %g", s, i, got.logits[s][i], want.logits[s][i])
				}
			}
		}
	})

	t.Run("llama.cpp", func(t *testing.T) {
		var tool string
		for _, name := range []string{"llama-completion", "llama-cli"} {
			if p, err := exec.LookPath(name); err == nil {
				tool = p
				break
			}
		}
		if tool == "" {
			t.Skip("llama.cpp is not installed (no llama-completion or llama-cli), so the Q8_0 tokens are not held to it")
		}
		// On the CPU (-ngl 0) and without flash attention, whose online
		// softmax sums in another order than the example's: on this
		// model a near tie then picks another token at the sixth step.
		cmd := exec.Command(tool, "-m", models["q8"], "-p", llamaPrompt, "-n", "16", "--temp", "0", "-s", "1",
			"-ctk", "f32", "-ctv", "f32", "-t", "1", "-ngl", "0", "-fa", "off",
			"--no-display-prompt", "-no-cnv", "--no-warmup")
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			if strings.Contains(stderr.String(), "invalid argument: -no-cnv") {
				t.Skipf("%s is a llama-cli that only chats; the Q8_0 tokens are held to llama.cpp by llama-completion, which is not on the PATH", tool)
			}
			t.Fatalf("%s: %v\n%s", tool, err, stderr.String())
		}
		text := strings.TrimSuffix(strings.TrimRight(string(out), "\n"), " [end of text]")
		got := llamaLines(t, run(t, bins["c"], models["q8"], llamaPrompt)).text
		if want := llamaEscaped(text); got != want {
			t.Errorf("text %q; llama.cpp's %q", got, want)
		}
	})
}

type llamaRun struct {
	prompt, tokens, text string
	logits               [][]float64
}

func llamaLines(t *testing.T, out string) llamaRun {
	t.Helper()
	var r llamaRun
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		k, v, ok := strings.Cut(line, ": ")
		if !ok {
			t.Fatalf("a line that is not KEY: VALUE: %q", line)
		}
		switch k {
		case "prompt":
			r.prompt = v
		case "tokens":
			r.tokens = v
		case "text":
			r.text = v
		case "logits":
			var xs []float64
			for _, f := range strings.Fields(v) {
				x, err := strconv.ParseFloat(f, 64)
				if err != nil {
					t.Fatal(err)
				}
				xs = append(xs, x)
			}
			r.logits = append(r.logits, xs)
		}
	}
	return r
}

// llamaEscaped is the example's escaped: printable ASCII as it is, and
// the other bytes as \n or \xHH.
func llamaEscaped(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\':
			b.WriteString(`\\`)
		case c >= 32 && c < 127:
			b.WriteByte(c)
		case c == '\n':
			b.WriteString(`\n`)
		default:
			b.WriteString(`\x` + strconv.FormatUint(uint64(c)>>4, 16) + strconv.FormatUint(uint64(c)&15, 16))
		}
	}
	return b.String()
}
