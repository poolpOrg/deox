package cgen

import (
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPlotSvg reads std/plot's golden files, which its tests compare
// with what plot writes byte for byte (docs/plotting.md, step 2), as
// XML: each must be well formed, have svg as its root in the SVG
// namespace with a width, a height and a viewBox, and name no clip
// path it does not define.
func TestPlotSvg(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "std", "plot", "testdata", "*.svg"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("std/plot/testdata has no .svg file")
	}
	for _, name := range files {
		t.Run(filepath.Base(name), func(t *testing.T) {
			f, err := os.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			d := xml.NewDecoder(f)
			d.Strict = true
			ids := map[string]bool{}
			var refs []string
			root := ""
			for {
				tok, err := d.Token()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatalf("not XML: %v", err)
				}
				se, ok := tok.(xml.StartElement)
				if !ok {
					continue
				}
				if root == "" {
					root = se.Name.Local
					if se.Name.Space != "http://www.w3.org/2000/svg" {
						t.Errorf("root namespace %q", se.Name.Space)
					}
					have := map[string]bool{}
					for _, a := range se.Attr {
						have[a.Name.Local] = true
					}
					for _, a := range []string{"width", "height", "viewBox"} {
						if !have[a] {
							t.Errorf("the root has no %s", a)
						}
					}
				}
				for _, a := range se.Attr {
					if a.Name.Local == "id" {
						ids[a.Value] = true
					}
					if a.Name.Local == "clip-path" {
						refs = append(refs, strings.TrimSuffix(strings.TrimPrefix(a.Value, "url(#"), ")"))
					}
				}
			}
			if root != "svg" {
				t.Errorf("root element %q, want svg", root)
			}
			for _, r := range refs {
				if !ids[r] {
					t.Errorf("clip-path names %q, which is not defined", r)
				}
			}
		})
	}
}
