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
		// After a division the line keeps its comments: the / might
		// have been a literal's, and a // after it the literal's text.
		{"a division", "const h = a / 2 / b; // half\n", "const h = a / 2 / b; // half\n"},
		{"a division after a call", "f(x) / g(y) // ratio\nh(); // gone\n", "f(x) / g(y) // ratio\nh();\n"},
		{"a literal read as a division", "x = f(a) /[//]/.test(s); // y\n", "x = f(a) /[//]/.test(s); // y\n"},
		{"a block after a division", "a / b /* c */ + d;\n", "a / b /* c */ + d;\n"},
		// After a postfix ++ a / divides: read as a literal, the template
		// after it would be taken for code, and a // in a later one cut.
		{"a division after ++", "let x = i++ / 2; t = `a/b`; // c\nconst u = `http://x`; // d\n", "let x = i++ / 2; t = `a/b`; // c\nconst u = `http://x`;\n"},
		{"a division after --", "y = j-- / 3 // e\n", "y = j-- / 3 // e\n"},
		{"a prefix ++ before a literal", "f(++i, /a\\/b/) // g\n", "f(++i, /a\\/b/)\n"},
		{"a keyword as a property's name", "y = m.return / 2; t = `a/b`; // c\nu = `http://x`; // d\n", "y = m.return / 2; t = `a/b`; // c\nu = `http://x`;\n"},
		{"after ?.", "y = m?.in / 2 // e\n", "y = m?.in / 2 // e\n"},
		{"a keyword after a spread", "f(...await /a\\/b/) // g\n", "f(...await /a\\/b/)\n"},
		{"the last line", "f(); // end", "f();"},
		{"a literal after an if's condition", "if (x) /[//]/.test(s); // y\n", "if (x) /[//]/.test(s);\n"},
		{"a literal after a while's", "while (f(a)) /a\\/b/.exec(s); // z\n", "while (f(a)) /a\\/b/.exec(s);\n"},
		{"a division after a call's parens", "g(f(a)) / 2 // h\n", "g(f(a)) / 2 // h\n"},
	} {
		if got := Strip(c.in); got != c.want {
			t.Errorf("%s: Strip(%q) is %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

// The files deox web and the playground serve: stripped, each is its
// source's tokens, one for one, without the comments. Node's own
// tokenizer reads both (acorn, which node carries, reached with
// --expose-internals). Without node, a machine's run only checks that
// each file strips to itself a second time and says so; in CI (CI set)
// a run without node fails, since it would check nothing.
func TestStripServedFiles(t *testing.T) {
	root := filepath.Join("..", "..")
	files, err := filepath.Glob(filepath.Join(root, "std", "*", "*_wasi.js"))
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, filepath.Join(root, "internal", "cgen", "runtime", "deox_host.js"), filepath.Join(root, "internal", "cgen", "runtime", "deox_test.js"))
	node, _ := exec.LookPath("node")
	if node == "" && os.Getenv("CI") != "" {
		// CI has node: a run there without it would check nothing.
		t.Fatal("no node in CI: the stripped files cannot be checked against node's tokenizer")
	}
	dir := t.TempDir()
	for _, f := range files {
		srcBytes, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out := Strip(string(srcBytes))
		if again := Strip(out); again != out {
			t.Errorf("%s: stripping twice changes it", f)
		}
		if len(out) >= len(srcBytes) {
			t.Errorf("%s: %d bytes stripped, %d before: no comment found", f, len(out), len(srcBytes))
		}
		if node == "" {
			continue
		}
		src := filepath.Join(dir, filepath.Base(f)+".src.js")
		stripped := filepath.Join(dir, filepath.Base(f)+".js")
		if err := os.WriteFile(src, []byte(string(srcBytes)), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(stripped, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
		o, err := exec.Command(node, "--expose-internals", "-e", tokensJS, src, stripped).CombinedOutput()
		if err != nil {
			t.Errorf("%s: %v\n%s", f, err, o)
		}
	}
	if node == "" {
		t.Log("no node: the stripped files are not checked as JavaScript")
	}
}

// tokensJS compares two files' tokens, as node's acorn reads them as
// modules: the stripped file's must be the source's, one for one. A
// comment is no token, so one the stripper kept, after a division,
// changes nothing here.
const tokensJS = `
const acorn = require("internal/deps/acorn/acorn/dist/acorn");
const fs = require("fs");
function read(p) {
  const comments = [], toks = [];
  for (const t of acorn.tokenizer(fs.readFileSync(p, "utf8"), { ecmaVersion: "latest", sourceType: "module", onComment: comments })) {
    toks.push(t.type.label + " " + JSON.stringify(t.value === undefined ? null : String(t.value)));
  }
  return { comments, toks };
}
const [src, out] = [read(process.argv[1]), read(process.argv[2])];
if (src.comments.length === 0) { console.log("the source has no comment"); process.exit(1); }
for (let i = 0; i < Math.max(src.toks.length, out.toks.length); i++) {
  if (src.toks[i] !== out.toks[i]) { console.log("token " + i + ": " + src.toks[i] + " became " + out.toks[i]); process.exit(1); }
}
`
