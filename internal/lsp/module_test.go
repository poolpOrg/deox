package lsp

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestModule checks a package inside a module (SPEC §8.1): a name from
// a package of a required module is found in that module's directory,
// an unsaved edit there is seen from here, and an import nothing
// resolves is an error on the import.
func TestModule(t *testing.T) {
	util := "/// Twice n.\npub fn twice(n: int) -> int {\n    return n * 2\n}\n"
	main := "import \"example.com/lib/util\"\n\nfn main() {\n    print(f\"{util.twice(21)}\")\n}\n"
	dir := write(t, map[string]string{
		"app/aljuna.mod":   "module example.com/app\nrequire example.com/lib ../lib\n",
		"app/cmd/main.aj":  main,
		"lib/aljuna.mod":   "module example.com/lib\n",
		"lib/util/util.aj": util,
	})
	mainPath, utilPath := filepath.Join(dir, "app", "cmd", "main.aj"), filepath.Join(dir, "lib", "util", "util.aj")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(mainPath, main)
	if ds := c.diagnostics(mainPath); len(ds) != 0 {
		t.Fatalf("diagnostics %+v, want none", ds)
	}
	var loc *Location
	c.must("textDocument/definition", where(mainPath, at(t, main, "twice", 0, 0)), &loc)
	if loc == nil || loc.URI != uriOf(utilPath) || loc.Range.Start != at(t, util, "twice", 0, 0) {
		t.Errorf("definition of util.twice %+v, want its declaration in %s", loc, utilPath)
	}
	var h *Hover
	c.must("textDocument/hover", where(mainPath, at(t, main, "twice", 0, 0)), &h)
	if h == nil || !strings.Contains(h.Contents.Value, "pub fn twice(n: int) -> int") || !strings.Contains(h.Contents.Value, "Twice n.") {
		t.Errorf("hover on util.twice %+v", h)
	}

	// The dependency edited and not saved: its buffer is what main sees.
	c.open(utilPath, util)
	c.diagnostics(utilPath)
	c.change(utilPath, 2, strings.Replace(util, "twice", "thrice", 1))
	ds := c.diagnostics(mainPath)
	if len(ds) != 1 || ds[0].Message != "package util has no exported twice" {
		t.Errorf("diagnostics for main.aj %+v, want util to have lost twice", ds)
	}
	c.change(utilPath, 3, util)
	if ds := c.diagnostics(mainPath); len(ds) != 0 {
		t.Errorf("diagnostics for main.aj %+v after the undo, want none", ds)
	}

	// An import no module answers for.
	bad := strings.Replace(main, "example.com/lib/util", "example.com/nowhere/util", 1)
	c.change(mainPath, 2, bad)
	ds = c.diagnostics(mainPath)
	if len(ds) == 0 || ds[0].Range.Start.Line != 0 || !strings.Contains(ds[0].Message, `cannot import "example.com/nowhere/util"`) {
		t.Errorf("diagnostics %+v, want the import that does not resolve reported on its line", ds)
	}
	c.finish()
}

// TestBrokenManifest checks that an error with no place in a file, here
// a manifest that does not parse, is shown at the top of the document.
func TestBrokenManifest(t *testing.T) {
	src := "fn main() {\n    print(\"hi\")\n}\n"
	dir := write(t, map[string]string{"aljuna.mod": "modul example.com/app\n", "main.aj": src})
	path := filepath.Join(dir, "main.aj")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	ds := c.diagnostics(path)
	if len(ds) != 1 || ds[0].Range != (Range{}) || !strings.Contains(ds[0].Message, "unknown directive") {
		t.Errorf("diagnostics %+v, want the manifest's error at the top of the file", ds)
	}
	c.finish()
}

// TestStdPackage checks a document inside a standard library tree: it
// is checked against that tree, tests included, and names resolve
// within it.
func TestStdPackage(t *testing.T) {
	std := stdRoot(t)
	path := filepath.Join(std, "hex", "hex_test.aj")
	src, ok := readFile(path)
	if !ok {
		t.Fatalf("cannot read %s", path)
	}
	c := start(t, filepath.Join(t.TempDir(), "no-std-here"))
	c.initialize()
	c.open(path, string(src))
	if ds := c.diagnostics(path); len(ds) != 0 {
		t.Fatalf("diagnostics %+v, want none", ds)
	}
	var loc *Location
	c.must("textDocument/definition", where(path, at(t, string(src), "encode(", 0, 0)), &loc)
	if loc == nil || loc.URI != uriOf(filepath.Join(std, "hex", "hex.aj")) {
		t.Errorf("definition of encode from the package's test file: %+v", loc)
	}
	c.finish()
}
