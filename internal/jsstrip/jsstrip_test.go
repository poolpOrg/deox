package jsstrip

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestStrip(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"a line comment", "// what\nlet a = 1;\n", "let a = 1;\n"},
		{"indented", "  // what\n  f();\n", "  f();\n"},
		{"after code", "f(); // why\ng();\n", "f();\ng();\n"},
		{"a blank line stays", "f();\n\ng();\n", "f();\n\ng();\n"},
		{"a block", "/* one */ f();\n", " f();\n"},
		{"a block in a line", "f(a, /* b */ c);\n", "f(a,  c);\n"},
		{"a block over lines", "/*\n * many\n */\nf();\n", "\nf();\n"},
		{"a block between words", "a/**/b", "a b"},
		{"a block ends a statement", "a /*\n*/ b", "a\n b"},
		{"in a string", `const u = "http://x/*y*/";` + "\n", `const u = "http://x/*y*/";` + "\n"},
		{"in a quoted string", `f('//', "\"//");` + "\n", `f('//', "\"//");` + "\n"},
		{"in a template", "const t = `a // b ${c /* d */} e`;\n", "const t = `a // b ${c } e`;\n"},
		{"a template in a template", "`${`//`}` // x\n", "`${`//`}`\n"},
		{"braces in a template's code", "`${ {a: 1}.a } // `\n", "`${ {a: 1}.a } // `\n"},
		{"a regular expression", "s.split(/\\s+/); // x\n", "s.split(/\\s+/);\n"},
		{"a slash in a class", "s.replace(/[/]+$/, \"\");\n", "s.replace(/[/]+$/, \"\");\n"},
		{"an escaped slash", "x = /\\/\\//g; // y\n", "x = /\\/\\//g;\n"},
		{"after return", "return /a\\/b/.test(s); // z\n", "return /a\\/b/.test(s);\n"},
		{"a division", "const h = a / 2 / b; // half\n", "const h = a / 2 / b;\n"},
		{"a division after a call", "f(x) / g(y) // ratio\n", "f(x) / g(y)\n"},
		{"the last line", "f(); // end", "f();"},
		{"a literal after an if's condition", "if (x) /[//]/.test(s); // y\n", "if (x) /[//]/.test(s);\n"},
		{"a literal after a while's", "while (f(a)) /a\\/b/.exec(s); // z\n", "while (f(a)) /a\\/b/.exec(s);\n"},
		{"a division after a call's parens", "g(f(a)) / 2 // h\n", "g(f(a)) / 2\n"},
	} {
		if got := Strip(c.in); got != c.want {
			t.Errorf("%s: Strip(%q) is %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

// The files deox web and the playground serve: stripped, each has no
// comment left (stripping it again changes nothing) and is a module
// node reads as one, as is its source.
func TestStripServedFiles(t *testing.T) {
	root := filepath.Join("..", "..")
	files, err := filepath.Glob(filepath.Join(root, "std", "*", "*_wasi.js"))
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, filepath.Join(root, "internal", "cgen", "runtime", "deox_host.js"), filepath.Join(root, "internal", "cgen", "runtime", "deox_test.js"))
	node, _ := exec.LookPath("node")
	dir := t.TempDir()
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out := Strip(string(src))
		if again := Strip(out); again != out {
			t.Errorf("%s: stripping twice changes it", f)
		}
		if len(out) >= len(src) {
			t.Errorf("%s: %d bytes stripped, %d before: no comment found", f, len(out), len(src))
		}
		if node == "" {
			continue
		}
		// The source and the stripped file, each checked as a module.
		for i, text := range []string{string(src), out} {
			p := filepath.Join(dir, filepath.Base(f)+[]string{".src.mjs", ".mjs"}[i])
			if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			if o, err := exec.Command(node, "--check", p).CombinedOutput(); err != nil {
				t.Errorf("%s: node --check %s: %v\n%s", f, []string{"the source", "stripped"}[i], err, o)
			}
		}
	}
	if node == "" {
		t.Log("no node: the stripped files are not checked as JavaScript")
	}
}
