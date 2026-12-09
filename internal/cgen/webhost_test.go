package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/jsstrip"
)

// TestWebHostFor holds the two hosts deox web writes to what each page
// needs (#1463): a page built with -jspi gets the -jspi run loop, and
// any other gets neither it nor any name of JSPI's, but a refusal of a
// -jspi module. Both are JavaScript node can parse.
func TestWebHostFor(t *testing.T) {
	open, close := 0, 0
	for _, line := range strings.Split(WebHost(), "\n") {
		switch strings.TrimSpace(line) {
		case "// jspi {":
			open++
		case "// jspi }":
			close++
		}
	}
	if open == 0 || open != close {
		t.Fatalf("deox_host.js has %d \"// jspi {\" and %d \"// jspi }\": the -jspi parts are not marked in pairs", open, close)
	}
	with, without := WebHostFor(true), WebHostFor(false)
	// What deox web writes: the parts chosen first, then the comments
	// stripped (jsstrip), so the marks are read before they go.
	shipped, shippedWith := jsstrip.Strip(without), jsstrip.Strip(with)
	for _, name := range []string{"Suspending", "promising", "dx_jspi_", "jspiPark"} {
		if strings.Contains(shipped, name) {
			t.Errorf("the stripped host of a page built without -jspi has %q", name)
		}
	}
	if !strings.Contains(shippedWith, "new WebAssembly.Suspending(jspiPark)") || !strings.Contains(shipped, "rebuild the page with deox web -jspi") {
		t.Errorf("stripping lost a part of the hosts")
	}
	for _, host := range []string{with, without} {
		for _, line := range strings.Split(host, "\n") {
			if t := strings.TrimSpace(line); t == "// jspi {" || t == "// jspi }" || t == "// jspi } else {" {
				goto marked
			}
		}
		continue
	marked:
		t.Errorf("a host deox web writes keeps a marking line")
	}
	for _, want := range []string{"new WebAssembly.Suspending(jspiPark)", "WebAssembly.promising(ex.dx_jspi_run)", "ex.dx_jspi_pick()"} {
		if !strings.Contains(with, want) {
			t.Errorf("the -jspi host has no %q", want)
		}
	}
	if strings.Contains(with, "its host without") {
		t.Errorf("the -jspi host refuses a -jspi module")
	}
	for _, name := range []string{"Suspending", "promising", "dx_jspi_", "jspiPark"} {
		if strings.Contains(without, name) {
			t.Errorf("the host of a page built without -jspi has %q", name)
		}
	}
	if !strings.Contains(without, "if (jspi) throw new Error(") || !strings.Contains(without, "rebuild the page with deox web -jspi, or the module without -jspi") {
		t.Errorf("the host of a page built without -jspi does not refuse a -jspi module")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node, to parse the hosts")
	}
	dir := t.TempDir()
	for name, host := range map[string]string{"with.mjs": with, "without.mjs": without, "with-stripped.mjs": shippedWith, "without-stripped.mjs": shipped} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(host), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("node", "--check", path).CombinedOutput(); err != nil {
			t.Errorf("node cannot parse the host %s: %v\n%s", name, err, out)
		}
	}
}
