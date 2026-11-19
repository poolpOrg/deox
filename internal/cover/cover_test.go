package cover

import (
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustParse(t *testing.T, text string) *Profile {
	t.Helper()
	p, err := Parse(strings.NewReader(text))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return p
}

func TestParse(t *testing.T) {
	p := mustParse(t, "mode: set\nb.aj:3.1,4.2 2 0\na dir/a:b.aj:10.5,10.9 1 1\na dir/a:b.aj:2.5,2.9 1 0\n")
	if p.Mode != "set" || len(p.Blocks) != 3 {
		t.Fatalf("got %+v", p)
	}
	// Sorted by file, then position; a name may hold spaces and colons.
	want := Block{File: "a dir/a:b.aj", StartLine: 2, StartCol: 5, EndLine: 2, EndCol: 9, Stmts: 1}
	if p.Blocks[0] != want {
		t.Errorf("first block %+v, want %+v", p.Blocks[0], want)
	}
	if c, n := p.Statements(); c != 1 || n != 4 {
		t.Errorf("%d of %d statements, want 1 of 4", c, n)
	}
	var out strings.Builder
	if err := p.Write(&out); err != nil {
		t.Fatal(err)
	}
	if again := mustParse(t, out.String()); len(again.Blocks) != 3 || again.Blocks[2] != p.Blocks[2] {
		t.Errorf("a profile does not survive being written and read:\n%s", out.String())
	}
	for _, bad := range []string{"", "a.aj:1.1,1.2 1 1\n", "mode: fast\n", "mode: set\na.aj 1 1\n", "mode: set\na.aj:1.1,1.2 x 1\n",
		"mode: set\na.aj:1,1.2 1 1\n", "mode: set\na.aj:0.1,1.2 1 1\n", "mode: set\na.aj:1.1,1.2 1\n", "mode: set\n" + strings.Repeat("x", maxLine+1) + "\n"} {
		if _, err := Parse(strings.NewReader(bad)); err == nil {
			t.Errorf("no error for %.40q", bad)
		}
	}
}

func TestMerge(t *testing.T) {
	a := mustParse(t, "mode: set\nf.aj:1.1,1.5 2 0\nf.aj:2.1,2.5 1 1\n")
	b := mustParse(t, "mode: set\nf.aj:1.1,1.5 2 1\nf.aj:2.1,2.5 1 1\ng.aj:1.1,1.5 3 0\n")
	m, err := Merge(a, b)
	if err != nil {
		t.Fatal(err)
	}
	// A block that ran anywhere ran, and stays a 1.
	var got strings.Builder
	m.Write(&got)
	if want := "mode: set\nf.aj:1.1,1.5 2 1\nf.aj:2.1,2.5 1 1\ng.aj:1.1,1.5 3 0\n"; got.String() != want {
		t.Errorf("merged set profiles:\n%swant\n%s", got.String(), want)
	}
	c := mustParse(t, "mode: count\nf.aj:1.1,1.5 2 3\n")
	d := mustParse(t, "mode: atomic\nf.aj:1.1,1.5 2 4\n")
	m, err = Merge(c, d)
	if err != nil || m.Blocks[0].Count != 7 {
		t.Errorf("merged counts: %+v, %v; want 7", m, err)
	}
	if _, err := Merge(a, c); err == nil {
		t.Error("a set profile merged with a count profile")
	}
	if _, err := Merge(a, mustParse(t, "mode: set\nf.aj:1.1,1.5 9 0\n")); err == nil {
		t.Error("profiles of different sources merged")
	}
	if Percent(0, 0) != 0 || Percent(1, 4) != 25 {
		t.Error("Percent")
	}
}

func TestReadPath(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "cov.1.txt"), []byte("mode: set\nf.aj:1.1,1.5 2 0\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "cov.2.txt"), []byte("mode: set\nf.aj:1.1,1.5 2 1\n"), 0o644)
	p, err := ReadPath(dir)
	if err != nil || len(p.Blocks) != 1 || p.Blocks[0].Count != 1 {
		t.Errorf("a directory of profiles: %+v, %v", p, err)
	}
	if p, err := ReadPath(filepath.Join(dir, "cov.1.txt")); err != nil || p.Blocks[0].Count != 0 {
		t.Errorf("one profile: %+v, %v", p, err)
	}
	if _, err := ReadPath(t.TempDir()); err == nil {
		t.Error("no error for a directory without profiles")
	}
	if _, err := ReadPath(filepath.Join(dir, "none")); err == nil {
		t.Error("no error for a missing profile")
	}
}

func TestFileNamer(t *testing.T) {
	root := t.TempDir()
	std := filepath.Join(root, "std")
	mod := filepath.Join(root, "mod")
	lone := filepath.Join(root, "lone")
	for _, d := range []string{filepath.Join(std, "hex"), filepath.Join(mod, "a", "b"), lone} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(mod, "aljuna.mod"), []byte("module example.com/m\n"), 0o644)
	name := FileNamer(std)
	for path, want := range map[string]string{
		filepath.Join(mod, "a", "b", "c.aj"): "a/b/c.aj",
		filepath.Join(mod, "top.aj"):         "top.aj",
		filepath.Join(std, "hex", "hex.aj"):  filepath.Join(std, "hex", "hex.aj"),
		filepath.Join(lone, "x.aj"):          filepath.Join(lone, "x.aj"),
	} {
		if got := name(path); got != want {
			t.Errorf("%s is named %s, want %s", path, got, want)
		}
	}
}

func TestMatcher(t *testing.T) {
	root := t.TempDir()
	mod := filepath.Join(root, "mod")
	std := filepath.Join(root, "std")
	os.MkdirAll(filepath.Join(mod, "app"), 0o755)
	os.MkdirAll(filepath.Join(std, "json"), 0o755)
	os.WriteFile(filepath.Join(mod, "aljuna.mod"), []byte("module example.com/m\n"), 0o644)
	type pkg struct{ path, dir string }
	app := pkg{"example.com/m/app", filepath.Join(mod, "app")}
	lib := pkg{"example.com/m/lib", filepath.Join(mod, "lib")}
	deep := pkg{"example.com/m/lib/deep", filepath.Join(mod, "lib", "deep")}
	json := pkg{"json", filepath.Join(std, "json")}
	all := []pkg{app, lib, deep, json}
	for list, want := range map[string][]pkg{
		".":                          {app},
		"./...":                      {app, lib, deep},
		"...":                        all,
		"json":                       {json},
		"example.com/m/lib":          {lib},
		"example.com/m/lib/...":      {lib, deep},
		"example.com/m/lib/,json, .": {app, lib, json},
	} {
		m, err := NewMatcher(list, app.dir, std)
		if err != nil {
			t.Fatalf("%s: %v", list, err)
		}
		var got []pkg
		for _, p := range all {
			if m.Match(p.path, p.dir) {
				got = append(got, p)
			}
		}
		if len(got) != len(want) {
			t.Errorf("-coverpkg=%s matches %v, want %v", list, got, want)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("-coverpkg=%s matches %v, want %v", list, got, want)
			}
		}
		if un := m.Unmatched(); len(un) != 0 {
			t.Errorf("-coverpkg=%s: unmatched %v", list, un)
		}
	}
	// Under the standard library, ./... is the library.
	m, err := NewMatcher("./...,nothing", json.dir, std)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Match(json.path, json.dir) || m.Match(app.path, app.dir) {
		t.Error("./... from a standard package does not mean the standard library")
	}
	if un := m.Unmatched(); len(un) != 1 || un[0] != "nothing" {
		t.Errorf("unmatched %v, want [nothing]", un)
	}
	if _, err := NewMatcher("a,,b", app.dir, std); err == nil {
		t.Error("no error for an empty pattern")
	}
}

// hostile is source text that would break a page written carelessly.
const hostile = "// </pre><script>alert(1)</script> & \"quotes\" \x01\n" +
	"fn tag(s: string) -> string {\n" +
	"    if s < \"<b>\" && s != \"&amp;\" { return \"<i>\" }\n" +
	"    return s.copy()\n" +
	"}\n" +
	"\n" +
	"let twice = fn(x: int) => x * 2\n"

func TestReports(t *testing.T) {
	src := func(name string) ([]byte, error) {
		if name != "h.aj" {
			return nil, os.ErrNotExist
		}
		return []byte(hostile), nil
	}
	p := mustParse(t, "mode: set\nh.aj:3.5,3.33 1 1\nh.aj:3.36,3.48 1 0\nh.aj:4.5,4.20 1 1\nh.aj:7.27,7.32 1 0\n")
	funcs, err := Funcs(p, src)
	if err != nil {
		t.Fatal(err)
	}
	want := []FuncCoverage{{"h.aj", 2, "tag", 2, 3}, {"h.aj", 7, packageLevel, 0, 1}}
	if len(funcs) != len(want) || funcs[0] != want[0] || funcs[1] != want[1] {
		t.Errorf("functions %+v, want %+v", funcs, want)
	}
	var report strings.Builder
	if err := WriteFuncs(&report, p, src); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(strings.Fields(report.String()), " "), "h.aj:2: tag 66.7% h.aj:7: (package level) 0.0% total: (statements) 50.0%"; got != want {
		t.Errorf("the function report reads\n%s\nwant\n%s", got, want)
	}

	var page strings.Builder
	if err := WriteHTML(&page, p, src); err != nil {
		t.Fatal(err)
	}
	html := page.String()
	if strings.Contains(html, "<script") || strings.Contains(html, "</pre><") || strings.Contains(html, "\x01") {
		t.Errorf("the source reached the page unescaped:\n%s", html)
	}
	for _, want := range []string{
		"&lt;/pre&gt;&lt;script&gt;alert(1)&lt;/script&gt; &amp; &#34;quotes&#34; �",
		`<span class="hit">if s &lt; &#34;&lt;b&gt;&#34; &amp;&amp; s != &#34;&amp;amp;&#34;</span>`,
		`<span class="miss">return &#34;&lt;i&gt;&#34;</span>`,
		`<span class="miss">x * 2</span>`,
		"Coverage: 50.0% of statements",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the page lacks %s\n%s", want, html)
		}
	}
	dec := xml.NewDecoder(strings.NewReader(html))
	dec.Strict = true
	for {
		if _, err := dec.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("the page is not well-formed: %v\n%s", err, html)
		}
	}

	// A profile of other sources is refused, not drawn wrong.
	for _, stale := range []string{"mode: set\nh.aj:40.1,40.5 1 1\n", "mode: set\nh.aj:4.5,4.900 1 1\n", "mode: set\ngone.aj:1.1,1.5 1 1\n"} {
		if err := WriteHTML(io.Discard, mustParse(t, stale), src); err == nil {
			t.Errorf("no error for the stale profile %q", stale)
		}
	}
}

func TestDirSource(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "a"), 0o755)
	os.WriteFile(filepath.Join(root, "a", "x.aj"), []byte("one"), 0o644)
	src := DirSource(root)
	if got, err := src("a/x.aj"); err != nil || string(got) != "one" {
		t.Errorf("a relative name: %q, %v", got, err)
	}
	if got, err := src(filepath.Join(root, "a", "x.aj")); err != nil || string(got) != "one" {
		t.Errorf("an absolute name: %q, %v", got, err)
	}
	if _, err := src("a/none.aj"); err == nil {
		t.Error("no error for a missing source")
	}
}
