package modget

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestModAllow runs deox mod allow over a module whose dependency lib
// writes a file and calls util, which dials, and whose own test file
// imports a dependency, quiet, that uses nothing; then grants nothing
// to a module the build does not reach. The lines written are what each
// uses, an existing line is kept, and the build passes once they are
// there.
func TestModAllow(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	files := map[string]string{
		"util/deox.mod":     "module example.com/util\n",
		"util/http/http.dx": "import \"net\"\n\npub fn get(addr: string) -> bool {\n    return match net.dial(addr) {\n        Ok(_) => true\n        Err(_) => false\n    }\n}\n",
		"lib/deox.mod":      "module example.com/lib\nrequire example.com/util ../util\n",
		"lib/lib.dx":        "import \"os\"\nimport \"example.com/util/http\"\n\npub fn sync(path: string) -> bool {\n    return match os.write_file(path, \"x\") {\n        Ok(_) => http.get(path)\n        Err(_) => false\n    }\n}\n",
		"quiet/deox.mod":    "module example.com/quiet\n",
		"quiet/quiet.dx":    "pub fn two() -> int {\n    return 2\n}\n",
		"app/deox.mod":      "module example.com/app\nrequire example.com/lib ../lib\nrequire example.com/quiet ../quiet\n",
		"app/main.dx":       "import \"example.com/lib\"\n\nfn main() {\n    println(f\"{lib.sync(\"out\")}\")\n}\n",
		"app/main_test.dx":  "import \"example.com/quiet\"\n\n@test\nfn two() {\n    assert(quiet.two() == 2)\n}\n",
	}
	for name, src := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	app := filepath.Join(root, "app")
	var out bytes.Buffer
	if err := Allow(app, "../../std", &out); err != nil {
		t.Fatal(err)
	}
	want := "allow example.com/lib fs net\nallow example.com/quiet none\nallow example.com/util net\n"
	if out.String() != want {
		t.Errorf("deox mod allow printed\n%s\nwant\n%s", out.String(), want)
	}
	data, err := os.ReadFile(filepath.Join(app, checker.ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(data), "require example.com/quiet ../quiet\n\n"+want) {
		t.Errorf("deox.mod is\n%s", data)
	}
	if _, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, app); len(errs) > 0 {
		t.Errorf("the build after deox mod allow: %v", errs)
	}
	out.Reset()
	if err := Allow(app, "../../std", &out); err != nil || !strings.Contains(out.String(), "every dependency has an allow line") {
		t.Errorf("deox mod allow again: %v, %s", err, out.String())
	}

	// A narrower line leaves the module without one, which is written.
	manifest := "module example.com/app\nrequire example.com/lib ../lib\nrequire example.com/quiet ../quiet\nallow example.com/quiet none\nallow example.com/util/http net\n"
	if err := os.WriteFile(filepath.Join(app, checker.ManifestName), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := Allow(app, "../../std", &out); err != nil {
		t.Fatal(err)
	}
	if want := "allow example.com/lib fs net\nallow example.com/util net\n"; out.String() != want {
		t.Errorf("deox mod allow with lines printed\n%s\nwant\n%s", out.String(), want)
	}
}
