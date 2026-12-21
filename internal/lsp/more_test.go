package lsp

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	platform "github.com/poolpOrg/deox/internal/target"
)

// initializeAt is initialize with workspace folders and options.
func (c *client) initializeAt(roots []string, options any) {
	c.t.Helper()
	var folders []any
	for _, r := range roots {
		folders = append(folders, map[string]any{"uri": uriOf(r), "name": filepath.Base(r)})
	}
	c.must("initialize", map[string]any{"processId": nil, "rootUri": nil, "workspaceFolders": folders,
		"initializationOptions": options, "capabilities": map[string]any{}}, nil)
	c.notify("initialized", map[string]any{})
}

// applyAll applies the edits of one document, last first.
func applyAll(t *testing.T, text string, edits []TextEdit) string {
	t.Helper()
	sort.SliceStable(edits, func(i, j int) bool {
		a, b := edits[i].Range.Start, edits[j].Range.Start
		if a.Line != b.Line {
			return a.Line > b.Line
		}
		return a.Character > b.Character
	})
	for _, e := range edits {
		text = apply(t, text, e)
	}
	return text
}

const (
	modUtil = "/// Twice n.\n///\n///   util.twice(2)   // 4\npub fn twice(n: int) -> int {\n    return n * 2\n}\n\npub struct Timed {\n    pub at: int\n    pub seq: int\n}\n\npub fn stamp(t: Timed) -> int {\n    let Timed{ at, seq: _ } = t\n    return at\n}\n"
	modMain = "import \"example.com/app/util\"\n\nfn main() {\n    let n = util.twice(21)\n    let t = util.Timed{ at: n, seq: 0 }\n    println(f\"{util.twice(n)} {t.at} {util.stamp(t)}\")\n}\n"
	modTest = "import \"example.com/app/util\"\n\n@test fn doubles() {\n    assert(util.twice(2) == 4, \"twice\")\n}\n"
)

// module writes a module of two packages and a test file, and starts a
// session on it.
func module(t *testing.T) (c *client, dir, mainPath, utilPath, testPath string) {
	t.Helper()
	dir = write(t, map[string]string{
		"deox.mod":         "module example.com/app\n",
		"cmd/main.dx":      modMain,
		"cmd/main_test.dx": modTest,
		"util/util.dx":     modUtil,
	})
	mainPath, utilPath, testPath = filepath.Join(dir, "cmd", "main.dx"), filepath.Join(dir, "util", "util.dx"), filepath.Join(dir, "cmd", "main_test.dx")
	c = start(t, stdRoot(t))
	c.initializeAt([]string{dir}, nil)
	c.open(mainPath, modMain)
	if ds := c.diagnostics(mainPath); len(ds) != 0 {
		t.Fatalf("diagnostics %+v, want none", ds)
	}
	return c, dir, mainPath, utilPath, testPath
}

// TestReferencesAcrossPackages asks for the uses of a function from the
// package that declares it: they are in another package of the module,
// which no document is open in.
func TestReferencesAcrossPackages(t *testing.T) {
	c, _, mainPath, utilPath, testPath := module(t)
	c.open(utilPath, modUtil)
	c.diagnostics(utilPath)
	var locs []Location
	p := where(utilPath, at(t, modUtil, "twice(n", 0, 0))
	p["context"] = map[string]any{"includeDeclaration": true}
	c.must("textDocument/references", p, &locs)
	var got []string
	for _, l := range locs {
		got = append(got, fmt.Sprintf("%s:%d:%d", filepath.Base(l.URI), l.Range.Start.Line, l.Range.Start.Character))
	}
	want := []string{
		fmt.Sprintf("main.dx:%d:%d", at(t, modMain, "twice", 0, 0).Line, at(t, modMain, "twice", 0, 0).Character),
		fmt.Sprintf("main.dx:%d:%d", at(t, modMain, "twice", 1, 0).Line, at(t, modMain, "twice", 1, 0).Character),
		fmt.Sprintf("main_test.dx:%d:%d", at(t, modTest, "twice", 0, 0).Line, at(t, modTest, "twice", 0, 0).Character),
		fmt.Sprintf("util.dx:%d:%d", at(t, modUtil, "twice(n", 0, 0).Line, at(t, modUtil, "twice(n", 0, 0).Character),
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("references to util.twice:\n got %v\nwant %v", got, want)
	}
	_, _ = mainPath, testPath
	c.finish()
}

// TestRename renames across packages and checks the result by applying
// it: the renamed program has no diagnostics. Then what it refuses.
func TestRename(t *testing.T) {
	c, _, mainPath, utilPath, testPath := module(t)
	rename := func(path, src, marker, name string) (WorkspaceEdit, *rpcError) {
		p := where(path, at(t, src, marker, 0, 0))
		p["newName"] = name
		var we WorkspaceEdit
		err := c.call("textDocument/rename", p, &we)
		return we, err
	}
	var prep struct {
		Range       Range  `json:"range"`
		Placeholder string `json:"placeholder"`
	}
	c.must("textDocument/prepareRename", where(mainPath, at(t, modMain, "twice", 0, 2)), &prep)
	if prep.Placeholder != "twice" || prep.Range.Start != at(t, modMain, "twice", 0, 0) {
		t.Errorf("prepareRename %+v, want the range of twice", prep)
	}
	we, err := rename(mainPath, modMain, "twice", "double")
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if len(we.Changes[uriOf(mainPath)]) != 2 || len(we.Changes[uriOf(utilPath)]) != 1 || len(we.Changes[uriOf(testPath)]) != 1 {
		t.Fatalf("rename edits %+v, want 2 in main.dx, 1 in util.dx, 1 in main_test.dx", we.Changes)
	}
	newMain := applyAll(t, modMain, we.Changes[uriOf(mainPath)])
	newUtil := applyAll(t, modUtil, we.Changes[uriOf(utilPath)])
	newTest := applyAll(t, modTest, we.Changes[uriOf(testPath)])
	if !strings.Contains(newUtil, "pub fn double(n: int)") || strings.Contains(newMain+newTest, "util.twice(") {
		t.Errorf("after the rename:\n%s\n%s\n%s", newUtil, newMain, newTest)
	}
	// Half of it applied is an error in main.dx; all of it is none.
	c.open(utilPath, newUtil)
	if ds := c.diagnostics(mainPath); len(ds) == 0 {
		t.Errorf("with only util.dx renamed, main.dx has no diagnostics")
	}
	c.open(testPath, newTest)
	c.change(mainPath, 2, newMain)
	for _, path := range []string{mainPath, testPath} {
		// The lists published on the way there come first.
		ds := c.diagnostics(path)
		for tries := 0; len(ds) != 0 && tries < 3; tries++ {
			ds = c.diagnostics(path)
		}
		if len(ds) != 0 {
			t.Errorf("%s after the rename: %+v, want no diagnostics", filepath.Base(path), ds)
		}
	}

	// A field that a pattern names alone: the pattern keeps its local.
	we, err = rename(utilPath, newUtil, "at: int", "when")
	if err != nil {
		t.Fatalf("rename of the field: %v", err)
	}
	renamedUtil := applyAll(t, newUtil, we.Changes[uriOf(utilPath)])
	if !strings.Contains(renamedUtil, "let Timed{ when: at, seq: _ } = t") || !strings.Contains(renamedUtil, "pub when: int") {
		t.Errorf("the field renamed in util.dx:\n%s", renamedUtil)
	}
	renamedMain := applyAll(t, newMain, we.Changes[uriOf(mainPath)])
	if !strings.Contains(renamedMain, "util.Timed{ when: n, seq: 0 }") || !strings.Contains(renamedMain, "{t.when}") {
		t.Errorf("the field renamed in main.dx:\n%s", renamedMain)
	}
	// And the local that such a pattern binds: the field stays.
	we, err = rename(utilPath, newUtil, "at, seq", "moment")
	if err != nil {
		t.Fatalf("rename of the local: %v", err)
	}
	if got := applyAll(t, newUtil, we.Changes[uriOf(utilPath)]); !strings.Contains(got, "let Timed{ at: moment, seq: _ } = t\n    return moment") {
		t.Errorf("the local renamed:\n%s", got)
	}

	// Refusals. Each leaves the files alone and says why.
	refused := func(what string, err *rpcError, code int, words string) {
		t.Helper()
		if err == nil || err.Code != code || !strings.Contains(err.Message, words) {
			t.Errorf("%s: got %v, want code %d mentioning %q", what, err, code, words)
		}
	}
	_, err = rename(mainPath, newMain, "print", "show")
	refused("a function of the prelude", err, codeRequestFailed, "standard library")
	_, err = rename(mainPath, newMain, "double", "match")
	refused("a keyword as the new name", err, codeInvalidParams, "keyword")
	_, err = rename(mainPath, newMain, "double", "not a name")
	refused("two words as the new name", err, codeInvalidParams, "is not a name")
	_, err = rename(mainPath, newMain, "n = util", "t")
	refused("a name that is taken", err, codeRequestFailed, "would not check")
	_, err = rename(mainPath, newMain, "util.double", "tools")
	refused("an import", err, codeRequestFailed, "import")
	c.finish()
}

// TestRenameOutsideWorkspace refuses to rename what another module
// declares: the edit would reach files the session does not own.
func TestRenameOutsideWorkspace(t *testing.T) {
	lib := "pub fn twice(n: int) -> int {\n    return n * 2\n}\n"
	main := "import \"example.com/lib/util\"\n\nfn main() {\n    println(f\"{util.twice(21)}\")\n}\n"
	dir := write(t, map[string]string{
		"app/deox.mod":     "module example.com/app\nrequire example.com/lib ../lib\n",
		"app/cmd/main.dx":  main,
		"lib/deox.mod":     "module example.com/lib\n",
		"lib/util/util.dx": lib,
	})
	mainPath := filepath.Join(dir, "app", "cmd", "main.dx")
	c := start(t, stdRoot(t))
	c.initializeAt([]string{filepath.Join(dir, "app")}, nil)
	c.open(mainPath, main)
	c.diagnostics(mainPath)
	p := where(mainPath, at(t, main, "twice", 0, 0))
	p["newName"] = "double"
	err := c.call("textDocument/rename", p, nil)
	if err == nil || err.Code != codeRequestFailed || !strings.Contains(err.Message, "outside this workspace") {
		t.Errorf("renaming a dependency's function: got %v, want a refusal naming the workspace", err)
	}
	if err := c.call("textDocument/prepareRename", where(mainPath, at(t, main, "twice", 0, 0)), nil); err == nil {
		t.Errorf("prepareRename on a dependency's function succeeded")
	}
	c.finish()
}

func TestWorkspaceSymbols(t *testing.T) {
	c, _, _, utilPath, _ := module(t)
	var syms []SymbolInformation
	c.must("workspace/symbol", map[string]any{"query": "TIM"}, &syms)
	if len(syms) != 1 || syms[0].Name != "Timed" || syms[0].Kind != symStruct || syms[0].Location.URI != uriOf(utilPath) ||
		syms[0].Location.Range.Start != at(t, modUtil, "Timed", 0, 0) || syms[0].ContainerName != "util" {
		t.Errorf("workspace/symbol TIM: %+v, want the struct Timed of util", syms)
	}
	c.must("workspace/symbol", map[string]any{"query": ""}, &syms)
	var names []string
	for _, s := range syms {
		names = append(names, s.Name)
	}
	sort.Strings(names)
	if got := strings.Join(names, " "); got != "Timed doubles main stamp twice" {
		t.Errorf("every symbol of the workspace: %s", got)
	}
	c.finish()
}

func TestSignatureHelp(t *testing.T) {
	src := "/// The sum of the three.\nfn add3(a: int, b: string, c: f64) -> int {\n    return a\n}\n\nfn main() {\n    let x = add3(1, \"two\", 3.0)\n    let y = add3(c: 1.0, a: 2, b: \"s\")\n}\n"
	path := filepath.Join(write(t, map[string]string{"main.dx": src}), "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	c.diagnostics(path)
	ask := func(text string, pos Position) *SignatureHelp {
		t.Helper()
		var sh *SignatureHelp
		c.must("textDocument/signatureHelp", where(path, pos), &sh)
		return sh
	}
	sh := ask(src, at(t, src, "\"two\"", 0, 1))
	if sh == nil || len(sh.Signatures) != 1 {
		t.Fatalf("signature help in a call: %+v", sh)
	}
	sig := sh.Signatures[0]
	if sig.Label != "fn add3(a: int, b: string, c: f64) -> int" || sh.ActiveParameter != 1 || len(sig.Parameters) != 3 {
		t.Errorf("signature %+v active %d, want add3's with the second parameter active", sig, sh.ActiveParameter)
	}
	if got := sig.Label[sig.Parameters[1].Label[0]:sig.Parameters[1].Label[1]]; got != "b: string" {
		t.Errorf("the second parameter's text is %q", got)
	}
	if sig.Documentation == nil || !strings.Contains(sig.Documentation.Value, "The sum of the three.") {
		t.Errorf("the signature's documentation: %+v", sig.Documentation)
	}
	// An argument passed by name selects its parameter, wherever it stands.
	if sh := ask(src, at(t, src, "c: 1.0", 0, 4)); sh == nil || sh.ActiveParameter != 2 {
		t.Errorf("at a named argument: %+v, want the third parameter", sh)
	}
	// A call being typed: no closing parenthesis, the statement does not parse.
	typing := strings.Replace(src, "    let y = add3(c: 1.0, a: 2, b: \"s\")\n", "    let y = add3(1, \n", 1)
	c.change(path, 2, typing)
	if sh := ask(typing, at(t, typing, "add3(1, ", 0, 8)); sh == nil || len(sh.Signatures) != 1 || sh.ActiveParameter != 1 {
		t.Errorf("in a call being typed: %+v, want add3 with the second parameter active", sh)
	}
	// Outside any call there is nothing to say.
	if sh := ask(typing, at(t, typing, "return a", 0, 0)); sh != nil {
		t.Errorf("outside a call: %+v, want null", sh)
	}
	// A default and a variadic part are shown as they are declared, and
	// every element of the variadic part is its parameter's.
	opts := "fn dial(addr: string, timeout: int = 30 * 1000, retries: int = limit()) -> int {\n    return timeout\n}\n\nfn limit() -> int {\n    return 3\n}\n\nfn join(sep: string, parts: ..string) -> int {\n    return parts.len()\n}\n\nfn main() {\n    let a = dial(\"h\", 5)\n    let b = join(\", \", \"x\", \"y\", \"z\")\n}\n"
	c.change(path, 3, opts)
	if sh := ask(opts, at(t, opts, "\"h\", 5", 0, 5)); sh == nil || len(sh.Signatures) != 1 ||
		sh.Signatures[0].Label != "fn dial(addr: string, timeout: int = 30 * 1000, retries: int = limit()) -> int" || sh.ActiveParameter != 1 {
		t.Errorf("a signature with defaults: %+v", sh)
	} else if p := sh.Signatures[0].Parameters[1].Label; sh.Signatures[0].Label[p[0]:p[1]] != "timeout: int = 30 * 1000" {
		t.Errorf("the parameter with a default covers %q", sh.Signatures[0].Label[p[0]:p[1]])
	}
	if sh := ask(opts, at(t, opts, "\"z\"", 0, 1)); sh == nil || len(sh.Signatures) != 1 ||
		sh.Signatures[0].Label != "fn join(sep: string, parts: ..string) -> int" || sh.ActiveParameter != 1 {
		t.Errorf("a signature with a variadic part: %+v", sh)
	}
	// println and its three kin take any number of things to print, and
	// the first two a destination: each unnamed argument is the first
	// parameter's, and to: selects the second. A function of the
	// program's that has one of their names keeps its own signature.
	prints := "import \"os\"\n\nfn main() {\n    let x = 3\n    println(\"x =\", x, \"y =\", 4.5)\n    print(\"cannot bind\", x, to: os.stderr())\n    eprintln(\"gone\", x)\n}\n"
	c.change(path, 4, prints)
	if sh := ask(prints, at(t, prints, "4.5", 0, 1)); sh == nil || len(sh.Signatures) != 1 ||
		sh.Signatures[0].Label != "fn println(values..., to: writer)" || sh.ActiveParameter != 0 || len(sh.Signatures[0].Parameters) != 2 {
		t.Errorf("println's fourth argument: %+v, want values... active", sh)
	} else {
		sig := sh.Signatures[0]
		if got := sig.Label[sig.Parameters[0].Label[0]:sig.Parameters[0].Label[1]]; got != "values..." {
			t.Errorf("println's first parameter covers %q", got)
		}
		if sig.Documentation == nil || !strings.Contains(sig.Documentation.Value, "joined by one space") {
			t.Errorf("println's documentation: %+v", sig.Documentation)
		}
	}
	if sh := ask(prints, at(t, prints, "os.stderr", 0, 2)); sh == nil || len(sh.Signatures) != 1 ||
		sh.Signatures[0].Label != "fn print(values..., to: writer)" || sh.ActiveParameter != 1 {
		t.Errorf("print's destination: %+v, want to: active", sh)
	} else if p := sh.Signatures[0].Parameters[1].Label; sh.Signatures[0].Label[p[0]:p[1]] != "to: writer" {
		t.Errorf("print's second parameter covers %q", sh.Signatures[0].Label[p[0]:p[1]])
	}
	if sh := ask(prints, at(t, prints, "\"gone\", x", 0, 8)); sh == nil || len(sh.Signatures) != 1 ||
		sh.Signatures[0].Label != "fn eprintln(values...)" || sh.ActiveParameter != 0 || len(sh.Signatures[0].Parameters) != 1 {
		t.Errorf("eprintln's second argument: %+v, want its one parameter", sh)
	}
	own := "fn print(a: int, b: int) -> int {\n    return a + b\n}\n\nfn main() {\n    let n = print(1, 2)\n}\n"
	c.change(path, 5, own)
	if sh := ask(own, at(t, own, "print(1, 2", 0, 9)); sh == nil || len(sh.Signatures) != 1 ||
		sh.Signatures[0].Label != "fn print(a: int, b: int) -> int" || sh.ActiveParameter != 1 {
		t.Errorf("a function named print: %+v, want its own signature", sh)
	}
	c.finish()
}

func TestCompletionOfWords(t *testing.T) {
	dir := write(t, map[string]string{
		"deox.mod":     "module example.com/app\n",
		"cmd/main.dx":  "",
		"util/util.dx": "pub fn one() -> int {\n    return 1\n}\n",
	})
	path := filepath.Join(dir, "cmd", "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	complete := func(src, marker string, delta int) map[string]CompletionItem {
		t.Helper()
		c.change(path, 2, src)
		var list CompletionList
		c.must("textDocument/completion", where(path, at(t, src, marker, 0, delta)), &list)
		out := map[string]CompletionItem{}
		for _, it := range list.Items {
			out[it.Label] = it
		}
		return out
	}
	c.open(path, "")
	// After @ on a line of its own: the attributes, and only them.
	src := "@\nfn main() {\n}\n"
	items := complete(src, "@", 1)
	if _, ok := items["noinline"]; !ok || len(items) != len(attributes) {
		t.Errorf("after @: %v, want the %d attributes", labels(items), len(attributes))
	}
	// In an import's string: the standard packages and the module's own.
	src = "import \"\"\n\nfn main() {\n}\n"
	items = complete(src, "\"", 1)
	for _, want := range []string{"strings", "encoding/hex", "example.com/app/util"} {
		if it, ok := items[want]; !ok || it.TextEdit == nil || it.TextEdit.NewText != want {
			t.Errorf("in an import: %q is missing or has no edit; got %d items", want, len(items))
		}
	}
	if _, ok := items["example.com/app/cmd"]; ok {
		t.Errorf("in an import: the package offers itself")
	}
	if _, ok := items["prelude"]; ok {
		t.Errorf("in an import: the prelude is offered, and it is never imported")
	}
	// Where a statement starts: keywords beside the names in scope.
	src = "fn main() {\n    let total = 1\n    \n}\n"
	items = complete(src, "    \n", 4)
	for _, want := range []string{"while", "match", "onexit", "with", "total", "print"} {
		if _, ok := items[want]; !ok {
			t.Errorf("at a statement: %q is missing", want)
		}
	}
	if items["while"].Kind != itemKeyword {
		t.Errorf("while is proposed as kind %d, want a keyword", items["while"].Kind)
	}
	c.finish()
}

// TestCodeActions applies each fix the server offers and checks that
// the error it was offered for is gone.
func TestCodeActions(t *testing.T) {
	cases := []struct {
		name, src, marker, title, want string
	}{
		{"a mut argument",
			"fn bump(n: mut int) {\n    n += 1\n}\n\nfn main() {\n    let mut x = 1\n    bump(x)\n    println(f\"{x}\")\n}\n",
			"bump(x)", "add &", "bump(&x)"},
		// A ref is copied only by .copy() (a string would be a value,
		// copied where it is returned). A function that returns a copy
		// on one path lends on none (#608 step 11, part 5).
		{"a borrow that must be owned",
			"struct Box {\n    name: ref string\n}\n\nfn keep(a: Box, b: Box, left: bool) -> ref string {\n    if left { return a.name.copy() }\n    return b.name\n}\n\nfn main() {\n    let r = keep(Box{ name: ref \"a\" }, Box{ name: ref \"b\" }, false)\n    println(\"kept\")\n}\n",
			"return b.name", ".copy()", "return b.name.copy()"},
		{"a match that lacks arms",
			"enum Light {\n    Red\n    Amber\n    Green\n}\n\nfn go(l: Light) -> bool {\n    return match l {\n        Red => false\n    }\n}\n\nfn main() {\n    println(f\"{go(Light.Green)}\")\n}\n",
			"match l", "missing arms", "        Amber => panic(\"TODO: Amber\")\n        Green => panic(\"TODO: Green\")\n    }"},
		{"a package used and not imported",
			"/// Doc.\nfn main() {\n    println(strings.to_upper(\"a\"))\n}\n",
			"strings", "Import \"strings\"", "import \"strings\"\n\n/// Doc.\nfn main()"},
		{"an import nothing uses",
			"import \"strings\"\nimport \"encoding/hex\"\n\nfn main() {\n    println(hex.encode(\"a\"))\n}\n",
			"import \"strings\"", "unused import \"strings\"", "import \"encoding/hex\"\n\nfn main()"},
		{"var for mut",
			"fn main() {\n    var x = 1\n    x += 1\n    println(f\"{x}\")\n}\n",
			"var x", "mut for var", "    let mut x = 1\n"},
		{"a let that is changed",
			"fn main() {\n    let x = 1\n    x = 2\n    println(f\"{x}\")\n}\n",
			"x = 2", "Declare x with let mut", "    let mut x = 1\n    x = 2\n"},
		// A pub function states its bounds: the checker's fix writes
		// the one its body asks in its brackets (#608 step 14, #1993).
		{"a pub function's missing bound",
			"pub fn twice[T](x: T) -> (T, T) => (x, x)\n\nfn main() {\n    println(f\"{twice(2).0}\")\n}\n",
			"(x, x)", "Bound it: T: copyable", "pub fn twice[T: copyable](x: T)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(write(t, map[string]string{"main.dx": tc.src}), "main.dx")
			c := start(t, stdRoot(t))
			c.initialize()
			c.open(path, tc.src)
			before := c.diagnostics(path)
			pos := at(t, tc.src, tc.marker, 0, 0)
			var actions []CodeAction
			c.must("textDocument/codeAction", map[string]any{
				"textDocument": map[string]any{"uri": uriOf(path)},
				"range":        Range{Start: pos, End: pos},
				"context":      map[string]any{"diagnostics": before},
			}, &actions)
			var chosen *CodeAction
			for i := range actions {
				if strings.Contains(actions[i].Title, tc.title) && actions[i].Kind == "quickfix" {
					chosen = &actions[i]
				}
			}
			if chosen == nil {
				t.Fatalf("no action titled like %q among %+v (diagnostics %+v)", tc.title, actions, before)
			}
			fixed := applyAll(t, tc.src, chosen.Edit.Changes[uriOf(path)])
			if !strings.Contains(fixed, tc.want) {
				t.Errorf("after %q the file is:\n%s\nwant it to contain:\n%s", chosen.Title, fixed, tc.want)
			}
			c.change(path, 2, fixed)
			// An unused import is no error, so nothing is published
			// for its removal; the others each cure an error.
			if len(before) != 0 {
				if ds := c.diagnostics(path); len(ds) != 0 {
					t.Errorf("after %q: %+v, want no diagnostics\n%s", chosen.Title, ds, fixed)
				}
			}
			c.finish()
		})
	}
}

// TestOrganizeImports removes every unused import as one source action.
func TestOrganizeImports(t *testing.T) {
	src := "import \"strings\"\nimport \"encoding/hex\"\nimport \"os\"\n\nfn main() {\n    println(hex.encode(\"a\"))\n}\n"
	path := filepath.Join(write(t, map[string]string{"main.dx": src}), "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	var actions []CodeAction
	c.must("textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": uriOf(path)},
		"range":        Range{},
		"context":      map[string]any{"diagnostics": []any{}, "only": []string{"source.organizeImports"}},
	}, &actions)
	if len(actions) != 1 || actions[0].Kind != "source.organizeImports" {
		t.Fatalf("actions %+v, want the one source action", actions)
	}
	if got := applyAll(t, src, actions[0].Edit.Changes[uriOf(path)]); got != "import \"encoding/hex\"\n\nfn main() {\n    println(hex.encode(\"a\"))\n}\n" {
		t.Errorf("after organising imports:\n%s", got)
	}
	c.finish()
}

// TestInlayHintsInferred checks the hints for what the checker read
// from bodies (#608 step 15): "own" before the type of a parameter a
// body keeps, ": copyable" after a type parameter a body asks it of,
// "adapter" before a function that lends where a keeping type is
// wanted, and "borrow" before the result type of a function whose
// result is a part of a parameter (step 11), each with deox explain's
// line as its tooltip; nothing for a mode written.
func TestInlayHintsInferred(t *testing.T) {
	src := "struct Conn {\n    id: int\n}\n\nfn (c: own Conn) drop() => println(f\"{c.id}\")\n\nstruct Pool {\n    held: List[Conn]\n}\n\nfn (p: mut Pool) add(c: Conn) {\n    p.held.push(c)\n}\n\nfn twice[T](x: T) -> List[T] {\n    let y = x\n    return [y, y]\n}\n\nfn reads(c: Conn) -> int => c.id\n\nstruct Tag {\n    name: string\n}\n\nfn name_of(t: Tag) -> string => t.name\n\nfn apply(f: fn(own Conn) -> int, c: Conn) -> int => f(c)\n\nfn main() {\n    let mut p = Pool{ held: [] }\n    p.add(Conn{ id: 1 })\n    let n = apply(reads, Conn{ id: 3 })\n    println(f\"{twice(n).len()} {name_of(Tag{ name: \"t\" })}\")\n}\n"
	path := filepath.Join(write(t, map[string]string{"main.dx": src}), "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	if ds := c.diagnostics(path); len(ds) != 0 {
		t.Fatalf("diagnostics %+v", ds)
	}
	var hints []InlayHint
	c.must("textDocument/inlayHint", map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}, "range": Range{End: Position{Line: strings.Count(src, "\n")}}}, &hints)
	got := map[string]string{}
	for _, h := range hints {
		if h.Kind == 0 {
			got[fmt.Sprintf("%d:%d %s", h.Position.Line, h.Position.Character, h.Label)] = h.Tooltip
		}
	}
	p := func(marker string, delta int) string {
		pos := at(t, src, marker, 0, delta)
		return fmt.Sprintf("%d:%d", pos.Line, pos.Character)
	}
	want := map[string]string{
		p("add(c: Conn", 7) + " own":     "keeps c, read from line 12",
		p("twice[T]", 7) + " : copyable": "twice asks T: copyable, read from line",
		p("apply(reads", 6) + " adapter": "reads lends c, a Conn, where fn(own Conn) -> int keeps it",
		p("return [y, y]", 8) + " copy":  "is copied",
		// #608 step 11: a result that is a part of a parameter by its
		// body, hinted where borrow would be written.
		p("string => t.name", 0) + " borrow": "name_of returns a part of t, read from line",
	}
	for k, tip := range want {
		if !strings.Contains(got[k], tip) {
			t.Errorf("hint %q: tooltip %q, want it to say %q; all: %v", k, got[k], tip, got)
		}
	}
	for k := range got {
		if strings.HasPrefix(k, p("own Conn) -> int", 4)) {
			t.Errorf("hint %q for an own written", k)
		}
	}
	c.finish()
}

// TestInlayHintsFirstChange: what a let decides (#608 step 15), as a
// hint where it happens: the first change of a copy that still shares
// its buffer, the source's change that copies it while the copy holds
// it, a struct's field whose buffer a change copies, a shared handle
// that names the same object, a value a call lends.
func TestInlayHintsFirstChange(t *testing.T) {
	src := "struct Folder {\n    kids: List[string]\n}\n\nfn grow() -> int {\n    let a = [1]\n    let mut b = a\n    b.push(2)\n    return a.len() + b.len()\n}\n\nfn same() -> int {\n    let f = shared Folder{ kids: [] }\n    let g = f\n    g.kids.push(\"x\")\n    return f.kids.len()\n}\n\nfn lent(xs: List[Folder]) -> int {\n    let first = xs.get(0) or return 0\n    return first.kids.len()\n}\n\nfn source() -> int {\n    let mut a = [1]\n    let b = a\n    a.push(2)\n    return a.len() + b.len()\n}\n\nstruct Pair {\n    xs: List[int]\n    n: int\n}\n\nfn field(p: Pair) -> int {\n    let mut q = p\n    q.xs.push(1)\n    return q.xs.len() + p.xs.len()\n}\n\nfn main() {\n    println(f\"{grow()} {same()} {lent([])} {source()} {field(Pair{ xs: [], n: 0 })}\")\n}\n"
	path := filepath.Join(write(t, map[string]string{"main.dx": src}), "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	if ds := c.diagnostics(path); len(ds) != 0 {
		t.Fatalf("diagnostics %+v", ds)
	}
	var hints []InlayHint
	c.must("textDocument/inlayHint", map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}, "range": Range{End: Position{Line: strings.Count(src, "\n")}}}, &hints)
	got := map[string]string{}
	for _, h := range hints {
		if h.Kind == 0 {
			got[fmt.Sprintf("%d:%d %s", h.Position.Line, h.Position.Character, h.Label)] = h.Tooltip
		}
	}
	p := func(marker string, delta int) string {
		pos := at(t, src, marker, 0, delta)
		return fmt.Sprintf("%d:%d", pos.Line, pos.Character)
	}
	want := map[string]string{
		p("b.push(2)", 0) + " copies b":    "b's List[int], shared with a since line 7, is copied whole here",
		p("g = f", 0) + " shares f":        "g is a copy of the handle f, an increment: both reach one Folder",
		p("first = xs", 0) + " in xs":      "first is the element of xs where it lies, read through it: no copy is made, and xs does not change while first is used",
		p("a.push(2)", 0) + " copies a":    "a's List[int], shared with b since line 26, is copied whole here, its first change since then, while b still holds it",
		p("q.xs.push", 0) + " copies q.xs": "q.xs's List[int], shared with p.xs since line 37, is copied whole here",
	}
	for k, tip := range want {
		if !strings.Contains(got[k], tip) {
			t.Errorf("hint %q: tooltip %q, want it to say %q; all: %v", k, got[k], tip, got)
		}
	}
	c.finish()
}

func TestInlayHints(t *testing.T) {
	// mix is generic, so that its result stays its own (#608 step 11):
	// one that is not would return a part of second with no count.
	src := "struct P {\n    x: int\n}\n\nfn mix[T](first: T, second: string) -> string {\n    return second\n}\n\nfn main() {\n    let a = mix(1, \"s\")\n    let b: string = mix(first: 2, second: \"t\")\n    let second = \"u\"\n    let mut c = mix(3, second)\n    let p = P{ x: 1 }\n    let n = 7\n    println(f\"{a}{b}{c}{p.x}{n}\")\n}\n"
	path := filepath.Join(write(t, map[string]string{"main.dx": src}), "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	if ds := c.diagnostics(path); len(ds) != 0 {
		t.Fatalf("diagnostics %+v", ds)
	}
	var hints []InlayHint
	end := Position{Line: strings.Count(src, "\n"), Character: 0}
	c.must("textDocument/inlayHint", map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}, "range": Range{End: end}}, &hints)
	var got []string
	for _, h := range hints {
		got = append(got, fmt.Sprintf("%d:%d %s", h.Position.Line, h.Position.Character, h.Label))
	}
	p := func(marker string, n, delta int) string {
		pos := at(t, src, marker, n, delta)
		return fmt.Sprintf("%d:%d", pos.Line, pos.Character)
	}
	want := []string{
		p("return second", 0, 7) + " copy", // a borrowed parameter returned: a copy nobody wrote
		p("a = mix", 0, 1) + " : string",   // the inferred type of a
		p("mix(1", 0, 4) + " first:",       // the names of what a call passes by position
		p("\"s\"", 0, 0) + " second:",
		p("c = mix", 0, 1) + " : string",
		p("mix(3", 0, 4) + " first:", // and not second:, which the argument already says
	}
	if strings.Join(got, " | ") != strings.Join(want, " | ") {
		t.Errorf("inlay hints:\n got %v\nwant %v", got, want)
	}
	// A range limits them.
	line := at(t, src, "mut c", 0, 0).Line
	c.must("textDocument/inlayHint", map[string]any{"textDocument": map[string]any{"uri": uriOf(path)},
		"range": Range{Start: Position{Line: line}, End: Position{Line: line + 1}}}, &hints)
	if len(hints) != 2 {
		t.Errorf("hints for one line: %+v, want two", hints)
	}
	// A parameter left to its default has no hint, the variadic part is
	// named at its first element, and a spread says where it goes.
	opts := "fn dial(addr: string, timeout: int = 30, retries: int = 3) -> int {\n    return timeout\n}\n\nfn join(sep: string, parts: ..string) -> int {\n    return parts.len()\n}\n\nfn main() {\n    let a: int = dial(\"h\", 5)\n    let b: int = join(\", \", \"x\", \"y\")\n    let c: int = join(\"-\", ..[\"p\", \"q\"])\n    let d: int = dial(\"k\")\n}\n"
	c.change(path, 2, opts)
	c.must("textDocument/inlayHint", map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}, "range": Range{End: Position{Line: strings.Count(opts, "\n")}}}, &hints)
	got = nil
	for _, h := range hints {
		got = append(got, fmt.Sprintf("%d:%d %s", h.Position.Line, h.Position.Character, h.Label))
	}
	q := func(marker string, delta int) string {
		pos := at(t, opts, marker, 0, delta)
		return fmt.Sprintf("%d:%d", pos.Line, pos.Character)
	}
	want = []string{
		q("\"h\", 5", 0) + " addr:",
		q("\"h\", 5", 5) + " timeout:",
		q("\", \", \"x\"", 0) + " sep:",
		q("\"x\"", 0) + " parts:",
		q("\"-\", ..", 0) + " sep:",
		q("\"k\"", 0) + " addr:",
	}
	if strings.Join(got, " | ") != strings.Join(want, " | ") {
		t.Errorf("inlay hints with defaults and a variadic part:\n got %v\nwant %v", got, want)
	}
	c.finish()
}

func TestSemanticTokens(t *testing.T) {
	src := "import \"strings\"\n\nenum Light {\n    Red\n    Green\n}\n\nstruct Lamp {\n    light: Light\n}\n\nfn (l: Lamp) show(times: int) -> string {\n    let mut out = strings.to_upper(\"x\")\n    return match l.light {\n        Red   => out\n        Green => out\n    }\n}\n"
	path := filepath.Join(write(t, map[string]string{"lamp.dx": src}), "lamp.dx")
	c := start(t, stdRoot(t))
	caps := c.initialize()
	legend := caps["semanticTokensProvider"].(map[string]any)["legend"].(map[string]any)
	var typeNames, modNames []string
	for _, v := range legend["tokenTypes"].([]any) {
		typeNames = append(typeNames, v.(string))
	}
	for _, v := range legend["tokenModifiers"].([]any) {
		modNames = append(modNames, v.(string))
	}
	c.open(path, src)
	if ds := c.diagnostics(path); len(ds) != 0 {
		t.Fatalf("diagnostics %+v", ds)
	}
	decode := func(st SemanticTokens) map[string]string {
		t.Helper()
		if len(st.Data)%5 != 0 {
			t.Fatalf("%d integers, not a multiple of five", len(st.Data))
		}
		lines := strings.Split(src, "\n")
		out := map[string]string{}
		line, char := 0, 0
		for i := 0; i < len(st.Data); i += 5 {
			if st.Data[i] > 0 {
				line, char = line+st.Data[i], st.Data[i+1]
			} else {
				char += st.Data[i+1]
			}
			word := lines[line][char : char+st.Data[i+2]]
			kind := typeNames[st.Data[i+3]]
			for m, name := range modNames {
				if st.Data[i+4]&(1<<m) != 0 {
					kind += "." + name
				}
			}
			out[fmt.Sprintf("%d:%s", line, word)] = kind
		}
		return out
	}
	var st SemanticTokens
	c.must("textDocument/semanticTokens/full", map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}}, &st)
	got := decode(st)
	for where, want := range map[string]string{
		"2:Light":     "enum.declaration",
		"3:Red":       "enumMember.declaration",
		"7:Lamp":      "struct.declaration",
		"8:light":     "property.declaration",
		"8:Light":     "enum",
		"11:l":        "parameter.declaration.readonly",
		"11:show":     "method.declaration",
		"11:times":    "parameter.declaration.readonly",
		"11:string":   "type.defaultLibrary",
		"12:out":      "variable.declaration",
		"12:strings":  "namespace.defaultLibrary",
		"12:to_upper": "function.defaultLibrary",
		"13:light":    "property",
		"14:Red":      "enumMember",
		"14:out":      "variable",
	} {
		if got[where] != want {
			t.Errorf("token %s is %q, want %q", where, got[where], want)
		}
	}
	// A range gives the tokens inside it.
	c.must("textDocument/semanticTokens/range", map[string]any{"textDocument": map[string]any{"uri": uriOf(path)},
		"range": Range{Start: Position{Line: 12}, End: Position{Line: 13}}}, &st)
	if part := decode(st); len(part) != 3 || part["12:out"] != "variable.declaration" {
		t.Errorf("tokens of line 12: %v", part)
	}
	c.finish()
}

func TestFoldingRanges(t *testing.T) {
	src := "// An overview\n// of two lines.\n\nimport \"encoding/hex\"\nimport \"strings\"\n\nfn main() {\n    let xs = [\n        1,\n        2,\n    ]\n    /* a block\n       comment */\n    if true { println(\"one line\") }\n}\n"
	path := filepath.Join(write(t, map[string]string{"main.dx": src}), "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	var ranges []FoldingRange
	c.must("textDocument/foldingRange", map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}}, &ranges)
	var got []string
	for _, r := range ranges {
		got = append(got, fmt.Sprintf("%d-%d%s", r.StartLine, r.EndLine, r.Kind))
	}
	sort.Strings(got)
	if want := "0-1comment 11-12comment 3-4imports 6-13 7-9"; strings.Join(got, " ") != want {
		t.Errorf("folding ranges %v, want %s", got, want)
	}
	// A file that does not parse still folds what its brackets say.
	broken := "fn main() {\n    let x = (\n        1 +\n    \n}\n"
	c.change(path, 2, broken)
	c.must("textDocument/foldingRange", map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}}, &ranges)
	if len(ranges) != 1 || ranges[0].StartLine != 0 || ranges[0].EndLine != 3 {
		t.Errorf("folding ranges of a broken file: %+v, want the body of main", ranges)
	}
	c.finish()
}

func TestHighlightsAndTypeDefinition(t *testing.T) {
	c, mainPath, shapesPath := session(t, stdRoot(t))
	var hs []struct {
		Range Range `json:"range"`
		Kind  int   `json:"kind"`
	}
	c.must("textDocument/documentHighlight", where(mainPath, at(t, prog, "double", 0, 0)), &hs)
	if len(hs) != 1 || hs[0].Range.Start != at(t, prog, "double", 0, 0) || hs[0].Kind != 2 {
		t.Errorf("highlights of double in main.dx: %+v, want its one use there", hs)
	}
	c.open(shapesPath, shapes)
	c.must("textDocument/documentHighlight", where(shapesPath, at(t, shapes, "p: Point", 0, 0)), &hs)
	if len(hs) != 5 || hs[0].Kind != 3 {
		t.Errorf("highlights of the receiver p: %+v, want its declaration, marked as a write, and four uses", hs)
	}
	// The type of a value, from a use of the value.
	var loc *Location
	c.must("textDocument/typeDefinition", where(mainPath, at(t, prog, "p.norm2", 0, 0)), &loc)
	if loc == nil || loc.URI != uriOf(shapesPath) || loc.Range.Start != at(t, shapes, "Point", 0, 0) {
		t.Errorf("type definition of p: %+v, want the struct Point", loc)
	}
	c.finish()
}

func TestHoverRendersDoc(t *testing.T) {
	c, _, mainPath, _, _ := module(t)
	var h *Hover
	c.must("textDocument/hover", where(mainPath, at(t, modMain, "twice", 0, 0)), &h)
	if h == nil || !strings.Contains(h.Contents.Value, "Twice n.\n\n```deox\nutil.twice(2)   // 4\n```") {
		t.Errorf("hover: %+v, want the indented example as a fenced block", h)
	}
	c.finish()
}

func TestRangeFormatting(t *testing.T) {
	messy := "fn first( ) {\nprintln( \"a\" )\nprintln( \"a\" )\n}\n\nfn second( ) {\nprintln( \"b\" )\n      println(\"c\")\n}\n\nfn third() {\n    println(\"d\")\n    println(\"e\")\n}\n"
	path := filepath.Join(write(t, map[string]string{"main.dx": messy}), "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, messy)
	format := func(r Range) string {
		t.Helper()
		var edits []TextEdit
		c.must("textDocument/rangeFormatting", map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}, "range": r,
			"options": map[string]any{"tabSize": 4, "insertSpaces": true}}, &edits)
		return applyAll(t, messy, edits)
	}
	// The second function only: the first stays as it was written.
	got := format(Range{Start: Position{Line: 5}, End: Position{Line: 9}})
	want := "fn first( ) {\nprintln( \"a\" )\nprintln( \"a\" )\n}\n\nfn second() {\n    println(\"b\")\n    println(\"c\")\n}\n\nfn third() {\n    println(\"d\")\n    println(\"e\")\n}\n"
	if got != want {
		t.Errorf("formatting lines 5 to 8:\n%s\nwant:\n%s", got, want)
	}
	// The whole file as a range is the formatter's output.
	whole := format(Range{End: Position{Line: 100}})
	if strings.Contains(whole, "( )") || strings.Contains(whole, "\nprint") {
		t.Errorf("formatting every line:\n%s", whole)
	}
	// Lines already in style: nothing to do.
	if got := format(Range{Start: Position{Line: 10}, End: Position{Line: 13}}); got != messy {
		t.Errorf("formatting the third function changed the file:\n%s", got)
	}
	c.finish()
}

// TestTarget edits a file that only another platform builds: with the
// host's target it is not part of the package, with the setting it is.
func TestTarget(t *testing.T) {
	win := "fn sep() -> string {\n    return \"\\\\\"\n}\n"
	unix := "@build(os != \"windows\")\n\nfn sep() -> string {\n    return \"/\"\n}\n"
	main := "fn main() {\n    println(sep())\n}\n"
	dir := write(t, map[string]string{"main.dx": main, "sep_windows.dx": win, "sep_unix.dx": unix})
	winPath := filepath.Join(dir, "sep_windows.dx")
	mainPath := filepath.Join(dir, "main.dx")
	definitionOfSep := func(c *client) string {
		t.Helper()
		var loc *Location
		c.must("textDocument/definition", where(mainPath, at(t, main, "sep", 0, 0)), &loc)
		if loc == nil {
			return ""
		}
		return filepath.Base(loc.URI)
	}
	c := start(t, stdRoot(t))
	c.srv.opts.Target, c.srv.target = mustTarget(t, "linux/amd64"), mustTarget(t, "linux/amd64")
	c.initialize()
	c.open(mainPath, main)
	c.open(winPath, win)
	if got := definitionOfSep(c); got != "sep_unix.dx" {
		t.Errorf("for linux, sep is declared in %q, want sep_unix.dx", got)
	}
	var h *Hover
	c.must("textDocument/hover", where(winPath, at(t, win, "sep", 0, 0)), &h)
	if h != nil {
		t.Errorf("for linux, hover in the windows file: %+v, want nothing: the file is not built", h)
	}
	c.notify("workspace/didChangeConfiguration", map[string]any{"settings": map[string]any{"deox": map[string]any{"target": "windows/amd64"}}})
	if got := definitionOfSep(c); got != "sep_windows.dx" {
		t.Errorf("for windows, sep is declared in %q, want sep_windows.dx", got)
	}
	c.must("textDocument/hover", where(winPath, at(t, win, "sep", 0, 0)), &h)
	if h == nil || !strings.Contains(h.Contents.Value, "fn sep() -> string") {
		t.Errorf("for windows, hover in the windows file: %+v", h)
	}
	// A target that is not one is said, and changes nothing.
	c.notify("workspace/didChangeConfiguration", map[string]any{"settings": map[string]any{"target": "plan9/mips"}})
	if got := definitionOfSep(c); got != "sep_windows.dx" {
		t.Errorf("after a bad target, sep is declared in %q, want sep_windows.dx still", got)
	}
	found := false
	for _, r := range c.held {
		found = found || (r.Method == "window/showMessage" && strings.Contains(string(r.Params), "plan9/mips"))
	}
	if !found {
		t.Errorf("a bad target was not reported with window/showMessage")
	}
	// An empty setting is the default again.
	c.notify("workspace/didChangeConfiguration", map[string]any{"settings": map[string]any{"target": ""}})
	if got := definitionOfSep(c); got != "sep_unix.dx" {
		t.Errorf("with the setting cleared, sep is declared in %q, want sep_unix.dx", got)
	}
	c.finish()

	// The same through initializationOptions.
	c = start(t, stdRoot(t))
	c.initializeAt(nil, map[string]any{"target": "windows/arm64"})
	c.open(mainPath, main)
	if got := definitionOfSep(c); got != "sep_windows.dx" {
		t.Errorf("with initializationOptions, sep is declared in %q, want sep_windows.dx", got)
	}
	c.finish()
}

// TestCancel sends a request and its cancellation while the server is
// held on an earlier message: the request is answered as cancelled and
// is not run.
func TestCancel(t *testing.T) {
	src := "fn main() {\n    println(\"hi\")\n}\n"
	path := filepath.Join(write(t, map[string]string{"main.dx": src}), "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	c.diagnostics(path)

	release := make(chan struct{})
	ran := map[string]int{}
	c.srv.mu.Lock()
	c.srv.hook = func(req *request) {
		if req.Method == "textDocument/documentSymbol" {
			<-release
		}
	}
	c.srv.mu.Unlock()
	doc := map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}}
	c.send(map[string]any{"jsonrpc": "2.0", "id": 101, "method": "textDocument/documentSymbol", "params": doc})
	c.send(map[string]any{"jsonrpc": "2.0", "id": 102, "method": "textDocument/hover", "params": where(path, at(t, src, "print", 0, 0))})
	c.notify("$/cancelRequest", map[string]any{"id": 102})
	c.send(map[string]any{"jsonrpc": "2.0", "id": 103, "method": "textDocument/hover", "params": where(path, at(t, src, "print", 0, 0))})
	// The reader runs ahead of the handler: wait until it has seen the
	// cancellation, then let the first request go.
	deadline := time.Now().Add(timeout)
	for {
		c.srv.cancelMu.Lock()
		seen := c.srv.cancelled["102"]
		c.srv.cancelMu.Unlock()
		if seen {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the server did not read the cancellation while a request was running")
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	for i := 0; i < 3; i++ {
		r := c.response()
		ran[string(r.ID)]++
		switch string(r.ID) {
		case "101", "103":
			if r.Error != nil {
				t.Errorf("request %s: %v, want an answer", r.ID, r.Error)
			}
		case "102":
			if r.Error == nil || r.Error.Code != codeRequestCancelled {
				t.Errorf("the cancelled request: error %v result %s, want code %d", r.Error, r.Result, codeRequestCancelled)
			}
		default:
			t.Errorf("an answer to %s, which was not asked", r.ID)
		}
	}
	if len(ran) != 3 {
		t.Errorf("answers %v, want one each for 101, 102 and 103", ran)
	}
	// A cancellation that comes too late is forgotten, not kept.
	c.notify("$/cancelRequest", map[string]any{"id": 103})
	c.must("textDocument/hover", where(path, at(t, src, "print", 0, 0)), nil)
	c.srv.cancelMu.Lock()
	left := len(c.srv.cancelled)
	c.srv.cancelMu.Unlock()
	if left != 0 {
		t.Errorf("%d cancellations are still remembered", left)
	}
	c.finish()
}

// everyRequest asks one of everything at a position and fails on an
// internal error, which is what a panic in a handler is answered with.
func everyRequest(t *testing.T, c *client, path string, pos Position, budget time.Duration, asking *string) {
	t.Helper()
	doc := map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}}
	ranged := map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}, "range": Range{Start: Position{Line: pos.Line}, End: Position{Line: pos.Line + 40}}}
	refs := where(path, pos)
	refs["context"] = map[string]any{"includeDeclaration": true}
	action := map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}, "range": Range{Start: pos, End: pos}, "context": map[string]any{"diagnostics": []any{}}}
	for _, q := range []struct {
		method string
		params any
	}{
		{"textDocument/hover", where(path, pos)},
		{"textDocument/definition", where(path, pos)},
		{"textDocument/typeDefinition", where(path, pos)},
		{"textDocument/documentHighlight", where(path, pos)},
		{"textDocument/completion", where(path, pos)},
		{"textDocument/signatureHelp", where(path, pos)},
		{"textDocument/prepareRename", where(path, pos)},
		{"textDocument/documentSymbol", doc},
		{"textDocument/foldingRange", doc},
		{"textDocument/formatting", doc},
		{"textDocument/semanticTokens/full", doc},
		{"textDocument/rangeFormatting", ranged},
		{"textDocument/inlayHint", ranged},
		{"textDocument/codeAction", action},
	} {
		began := time.Now()
		*asking = fmt.Sprintf("%s at %d:%d", q.method, pos.Line, pos.Character)
		err := c.call(q.method, q.params, nil)
		if took := time.Since(began); took > budget {
			t.Errorf("%s took %v, more than %v", q.method, took, budget)
		}
		// prepareRename refuses by design where there is nothing to rename.
		if err != nil && err.Code != codeRequestFailed {
			t.Errorf("%s at %+v: %v", q.method, pos, err)
		}
	}
}

// TestRandomEdits is the server under an editor that types nonsense:
// random insertions, deletions and replacements in files of the
// standard library, each followed by every request at a random place.
// Whatever the text has become, no handler panics (the server would
// answer with an internal error and log it) and each answers in
// bounded time.
func TestRandomEdits(t *testing.T) {
	std := stdRoot(t)
	files := []string{"encoding/hex/hex.dx", "strings/strings_test.dx", "encoding/json/json.dx", "path/path.dx"}
	rounds, seed := 40, int64(20261119)
	if testing.Short() {
		files, rounds = files[:2], 8
	}
	// A longer hunt, or another one: DEOX_FUZZ_ROUNDS=2000
	// DEOX_FUZZ_SEED=7 go test ./internal/lsp -run TestRandomEdits
	if n, err := strconv.Atoi(os.Getenv("DEOX_FUZZ_ROUNDS")); err == nil && n > 0 {
		rounds = n
	}
	if n, err := strconv.ParseInt(os.Getenv("DEOX_FUZZ_SEED"), 10, 64); err == nil {
		seed = n
	}
	junk := []string{"(", ")", "{", "}", "[", "]", "\"", "'", "f\"{", "\n", ".", "..", "@", "match ", "fn ", "let ", "=> ", ":", ",", "é", "𝄞", "/*", "//", "\\", " or ", "<-", "if ", "else", "_", "0x", "::"}
	for i, name := range files {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(std, filepath.FromSlash(name))
			orig, ok := readFile(path)
			if !ok {
				t.Fatalf("cannot read %s", path)
			}
			rng := rand.New(rand.NewSource(seed + int64(i)))
			c := start(t, std)
			c.initialize()
			text := string(orig)
			c.open(path, text)
			// A request that never returns ends the test from inside
			// the client: say which it was, and on what text.
			asking := ""
			defer func() {
				if t.Failed() {
					t.Logf("the last request was %s, and the text:\n%s", asking, text)
				}
			}()
			for round := 0; round < rounds; round++ {
				// Restore now and then, so edits land in valid text too.
				if round%12 == 11 {
					text = string(orig)
				}
				off := rng.Intn(len(text) + 1)
				switch rng.Intn(3) {
				case 0:
					text = text[:off] + junk[rng.Intn(len(junk))] + text[off:]
				case 1:
					end := off + rng.Intn(40)
					if end > len(text) {
						end = len(text)
					}
					text = text[:off] + text[end:]
				default:
					end := off + rng.Intn(8)
					if end > len(text) {
						end = len(text)
					}
					text = text[:off] + junk[rng.Intn(len(junk))] + text[end:]
				}
				// An edit may cut a character in two; an editor sends
				// text, so send what such bytes decode to.
				text = strings.ToValidUTF8(text, "�")
				c.change(path, round+2, text)
				lines := strings.Split(text, "\n")
				line := rng.Intn(len(lines))
				pos := Position{Line: line, Character: rng.Intn(len(lines[line]) + 2)}
				everyRequest(t, c, path, pos, 20*time.Second, &asking)
				// The server answers the next request before the log
				// is read: everything it wrote for this round is there.
				if strings.Contains(c.log.String(), "panic") {
					t.Errorf("the server logged a panic:\n%s", firstLines(c.log.String(), 30))
				}
				if t.Failed() {
					t.Fatalf("round %d", round)
				}
			}
			c.finish()
		})
	}
}

// TestLargeFile opens a file of forty thousand lines and asks for what
// an editor asks on opening one.
func TestLargeFile(t *testing.T) {
	var b strings.Builder
	b.WriteString("struct Row {\n    id: int\n    name: string\n}\n\n")
	const funcs = 8000
	for i := 0; i < funcs; i++ {
		fmt.Fprintf(&b, "/// Row number %d.\nfn row%d(n: int) -> Row {\n    let id = n + %d\n    return Row{ id: id, name: \"r%d\" }\n}\n\n", i, i, i, i)
	}
	b.WriteString("fn main() {\n    println(f\"{row7999(1).id}\")\n}\n")
	src := b.String()
	path := filepath.Join(write(t, map[string]string{"main.dx": src}), "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	began := time.Now()
	c.open(path, src)
	if ds := c.diagnostics(path); len(ds) != 0 {
		t.Fatalf("diagnostics %+v, want none", ds[0])
	}
	doc := map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}}
	var syms []DocumentSymbol
	c.must("textDocument/documentSymbol", doc, &syms)
	if len(syms) != funcs+2 {
		t.Errorf("%d symbols, want %d", len(syms), funcs+2)
	}
	var st SemanticTokens
	c.must("textDocument/semanticTokens/full", doc, &st)
	if len(st.Data)/5 < funcs*8 {
		t.Errorf("%d semantic tokens, want at least %d", len(st.Data)/5, funcs*8)
	}
	var folds []FoldingRange
	c.must("textDocument/foldingRange", doc, &folds)
	if len(folds) < funcs {
		t.Errorf("%d folding ranges, want at least %d", len(folds), funcs)
	}
	var loc *Location
	c.must("textDocument/definition", where(path, at(t, src, "row7999(1)", 0, 0)), &loc)
	if loc == nil || loc.Range.Start != at(t, src, "row7999(n", 0, 0) {
		t.Errorf("definition of the last function: %+v", loc)
	}
	// An edit at the end, and the diagnostics that follow it.
	edited := strings.Replace(src, "row7999(1).id", "row7999(1).nope", 1)
	c.change(path, 2, edited)
	if ds := c.diagnostics(path); len(ds) != 1 {
		t.Errorf("after the edit: %d diagnostics, want the one about nope", len(ds))
	}
	if took := time.Since(began); took > 60*time.Second {
		t.Errorf("a file of %d lines took %v to open, query and edit", strings.Count(src, "\n"), took)
	}
	t.Logf("%d lines, %d bytes: opened, queried and edited in %v", strings.Count(src, "\n"), len(src), time.Since(began))
	c.finish()
}

// TestDiagnosticsOnSave checks the other moment diagnostics are due: a
// file written by something else is seen when a document is saved.
func TestDiagnosticsOnSave(t *testing.T) {
	main := "fn main() {\n    println(f\"{helper()}\")\n}\n"
	dir := write(t, map[string]string{"main.dx": main, "util.dx": "fn helper() -> int {\n    return 1\n}\n"})
	mainPath := filepath.Join(dir, "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(mainPath, main)
	if ds := c.diagnostics(mainPath); len(ds) != 0 {
		t.Fatalf("diagnostics %+v, want none", ds)
	}
	if err := os.WriteFile(filepath.Join(dir, "util.dx"), []byte("fn other() -> int {\n    return 1\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.notify("textDocument/didSave", map[string]any{"textDocument": map[string]any{"uri": uriOf(mainPath)}})
	if ds := c.diagnostics(mainPath); len(ds) != 1 || !strings.Contains(ds[0].Message, "helper") {
		t.Errorf("after the save: %+v, want helper to be undefined", ds)
	}
	c.finish()
}

// TestDiffLines checks the line differ against texts it must rebuild.
func TestDiffLines(t *testing.T) {
	split := func(s string) [][]byte {
		var out [][]byte
		for _, l := range strings.SplitAfter(s, "\n") {
			if l != "" {
				out = append(out, []byte(l))
			}
		}
		return out
	}
	rng := rand.New(rand.NewSource(7))
	for round := 0; round < 300; round++ {
		var a, b []string
		for i := 0; i < rng.Intn(30); i++ {
			a = append(a, fmt.Sprintf("line %d\n", rng.Intn(8)))
		}
		b = append(b, a...)
		for i := 0; i < rng.Intn(6); i++ {
			at := rng.Intn(len(b) + 1)
			if rng.Intn(2) == 0 && at < len(b) {
				b = append(b[:at], b[at+1:]...)
			} else {
				b = append(b[:at], append([]string{fmt.Sprintf("new %d\n", rng.Intn(8))}, b[at:]...)...)
			}
		}
		al, bl := split(strings.Join(a, "")), split(strings.Join(b, ""))
		hunks, ok := diffLines(al, bl)
		if !ok {
			t.Fatalf("round %d: no diff for %d and %d lines", round, len(al), len(bl))
		}
		var rebuilt []string
		at := 0
		for _, h := range hunks {
			if h.aLo < at || h.aHi < h.aLo || h.bHi < h.bLo || h.aHi > len(al) || h.bHi > len(bl) {
				t.Fatalf("round %d: hunk %+v out of order or out of range", round, h)
			}
			for _, l := range al[at:h.aLo] {
				rebuilt = append(rebuilt, string(l))
			}
			for _, l := range bl[h.bLo:h.bHi] {
				rebuilt = append(rebuilt, string(l))
			}
			at = h.aHi
		}
		for _, l := range al[at:] {
			rebuilt = append(rebuilt, string(l))
		}
		if strings.Join(rebuilt, "") != strings.Join(b, "") {
			t.Fatalf("round %d: applying %+v to\n%q\ngives\n%q\nwant\n%q", round, hunks, a, rebuilt, b)
		}
	}
}

func mustTarget(t *testing.T, name string) platform.Target {
	t.Helper()
	tg, err := platform.Parse(name)
	if err != nil {
		t.Fatal(err)
	}
	return tg
}

func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = append(lines[:n], "...")
	}
	return strings.Join(lines, "\n")
}

// TestDefinitionOfVariantField goes from the name of an argument in
// Variant(field: value), a variant built with its field named, as the
// compiler takes it, to that field in the enum's declaration, as from
// a named argument of a function to its parameter; and the file's
// every name resolves. The server resolved only a function's: in
// std/web's stub, Io(err: ...) left err without a definition, and
// internal/lsp's TestRepositorySources failed that small file (#1116).
// The enum is declared in another file than the use, and the use is in
// a file with a build condition, as there.
func TestDefinitionOfVariantField(t *testing.T) {
	errs := `pub enum Fault {
    Io(err: string, code: int)
    Gone
}
`
	src := `@build(os != "wasi")

fn fail(why: string) -> Fault => Io(err: why, code: 7)
fn main() { discard fail("no") }
`
	dir := write(t, map[string]string{"fault.dx": errs, "main_other.dx": src})
	path, decl := filepath.Join(dir, "main_other.dx"), filepath.Join(dir, "fault.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	if ds := c.diagnostics(path); len(ds) != 0 {
		t.Fatalf("the test program does not check: %+v", ds)
	}
	for _, f := range []string{"err", "code"} {
		var loc *Location
		c.must("textDocument/definition", where(path, at(t, src, f+": ", 0, 0)), &loc)
		start := at(t, errs, f+": ", 0, 0)
		want := Location{URI: uriOf(decl), Range: Range{Start: start, End: Position{Line: start.Line, Character: start.Character + len(f)}}}
		if loc == nil || *loc != want {
			t.Errorf("definition of %s: %+v, want %+v", f, loc, want)
		}
	}
	c.finish()
}

// TestDefinitionOfPatternParam goes from a use of E, in an arm
// List[E: Show] => of a match type, to the E the arm names, not to the
// start of the arm.
func TestDefinitionOfPatternParam(t *testing.T) {
	src := `interface Show { fn show() -> string }
struct Tag { name: string }
fn (t: Tag) show() -> string { return t.name }
fn count[T: fields[List[E: Show]]](v: T) -> int {
    let mut n = 0
    for f in fields[T] {
        n += match type f.type {
            List[E: Show] => {
                let xs = List[E].with_capacity(1)
                xs.len() as int
            }
        }
    }
    return n
}
struct Good { tags: List[Tag] }
fn main() { discard count(Good{ tags: [Tag][] }) }
`
	path := filepath.Join(write(t, map[string]string{"main.dx": src}), "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	if ds := c.diagnostics(path); len(ds) != 0 {
		t.Fatalf("the test program does not check: %+v", ds)
	}
	var loc *Location
	c.must("textDocument/definition", where(path, at(t, src, "E].with", 0, 0)), &loc)
	start := at(t, src, "E: Show] =>", 0, 0)
	want := Location{URI: uriOf(path), Range: Range{Start: start, End: Position{Line: start.Line, Character: start.Character + 1}}}
	if loc == nil || *loc != want {
		t.Errorf("definition of E: %+v, want %+v", loc, want)
	}
	c.finish()
}

// TestDefinitionOfPatternParamInLiteral goes from E written as the type
// of a collection literal, [E][], in an arm List[E: Show] => of a match
// type, to the E the arm names: a type, not an expression, which the
// index finds through what the checker resolved it to.
func TestDefinitionOfPatternParamInLiteral(t *testing.T) {
	src := `interface Show { fn show() -> string }
struct Tag { name: string }
fn (t: Tag) show() -> string { return t.name }
fn count[T: fields[List[E: Show]]](v: T) -> int {
    let mut n = 0
    for f in fields[T] {
        n += match type f.type {
            List[E: Show] => {
                let xs = [E][]
                xs.len() as int
            }
        }
    }
    return n
}
struct Good { tags: List[Tag] }
fn main() { discard count(Good{ tags: [Tag][] }) }
`
	path := filepath.Join(write(t, map[string]string{"main.dx": src}), "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	if ds := c.diagnostics(path); len(ds) != 0 {
		t.Fatalf("the test program does not check: %+v", ds)
	}
	var loc *Location
	c.must("textDocument/definition", where(path, at(t, src, "E][]", 0, 0)), &loc)
	start := at(t, src, "E: Show] =>", 0, 0)
	want := Location{URI: uriOf(path), Range: Range{Start: start, End: Position{Line: start.Line, Character: start.Character + 1}}}
	if loc == nil || *loc != want {
		t.Errorf("definition of E: %+v, want %+v", loc, want)
	}
	c.finish()
}

// TestDefinitionOfPatternConstant goes from a constant compared in a
// pattern, Self.halt, to its declaration (SPEC §2.9).
func TestDefinitionOfPatternConstant(t *testing.T) {
	src := `let halt: u8 = 3
fn name(op: u8) -> string {
    return match op {
        Self.halt => "halt"
        _         => "other"
    }
}
fn main() { println(name(3)) }
`
	path := filepath.Join(write(t, map[string]string{"main.dx": src}), "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	if ds := c.diagnostics(path); len(ds) != 0 {
		t.Fatalf("the test program does not check: %+v", ds)
	}
	var loc *Location
	c.must("textDocument/definition", where(path, at(t, src, "halt =>", 0, 0)), &loc)
	start := at(t, src, "halt: u8", 0, 0)
	if loc == nil || loc.URI != uriOf(path) || loc.Range.Start != start {
		t.Errorf("definition of Self.halt: %+v, want the let at %+v", loc, start)
	}
	c.finish()
}

// TestDiagnosticChapter checks that an error about a feature with a
// chapter of the reference (docs/core-and-chapters.md) is a diagnostic
// with the chapter as its code and a link to it an editor can show.
func TestDiagnosticChapter(t *testing.T) {
	src := "import \"arena\"\n\n@arena struct Cell {\n    n: int\n}\n\nfn main() {\n    let c = Cell{ n: 1 }\n    println(f\"{c.n}\")\n}\n"
	dir := write(t, map[string]string{"main.dx": src})
	path := filepath.Join(dir, "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	ds := c.diagnostics(path)
	if len(ds) != 1 {
		t.Fatalf("diagnostics %+v, want one", ds)
	}
	d := ds[0]
	if d.Code != "arenas" || d.CodeDescription == nil || !strings.HasSuffix(d.CodeDescription.Href, "/docs/chapters/arenas.md") {
		t.Errorf("diagnostic %+v, want the code arenas and a link to docs/chapters/arenas.md", d)
	}
	if strings.Contains(d.Message, "docs/") {
		t.Errorf("message %q names the page as well as the link", d.Message)
	}
	c.finish()
}
