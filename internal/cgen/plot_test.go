package cgen

import (
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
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

// TestPlotPng decodes std/plot's golden PNG files with Go's image/png
// (docs/plotting.md, step 3): each must read, be the size its SVG
// says, be white at its corner, and hold the colors its chart draws,
// exactly, where a shape covers whole pixels: the first color of the
// palette in every chart, and the axes' ink.
func TestPlotPng(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "std", "plot", "testdata", "*.png"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("std/plot/testdata has no .png file")
	}
	for _, name := range files {
		t.Run(filepath.Base(name), func(t *testing.T) {
			f, err := os.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			img, err := png.Decode(f)
			if err != nil {
				t.Fatalf("not a PNG: %v", err)
			}
			svg, err := os.ReadFile(strings.TrimSuffix(name, ".png") + ".svg")
			if err != nil {
				t.Fatal(err)
			}
			b := img.Bounds()
			if want := fmt.Sprintf(`width="%d" height="%d"`, b.Dx(), b.Dy()); !strings.Contains(string(svg), want) {
				t.Errorf("%dx%d pixels, and the SVG does not say %s", b.Dx(), b.Dy(), want)
			}
			if c := color.RGBAModel.Convert(img.At(0, 0)).(color.RGBA); c != (color.RGBA{255, 255, 255, 255}) {
				t.Errorf("the corner is %v, not white", c)
			}
			for _, want := range []color.RGBA{{0x00, 0x72, 0xb2, 255}, {0x33, 0x33, 0x33, 255}} {
				if !hasColor(img, want) {
					t.Errorf("no pixel is %v", want)
				}
			}
		})
	}
}

func hasColor(img image.Image, want color.RGBA) bool {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if color.RGBAModel.Convert(img.At(x, y)).(color.RGBA) == want {
				return true
			}
		}
	}
	return false
}
