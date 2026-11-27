package prof

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// enc builds protobuf messages for the tests.
type enc struct{ bytes.Buffer }

func (e *enc) varint(v uint64) {
	for v >= 0x80 {
		e.WriteByte(byte(v) | 0x80)
		v >>= 7
	}
	e.WriteByte(byte(v))
}

func (e *enc) num(field int, v uint64) {
	e.varint(uint64(field) << 3)
	e.varint(v)
}

func (e *enc) data(field int, b []byte) {
	e.varint(uint64(field)<<3 | 2)
	e.varint(uint64(len(b)))
	e.Write(b)
}

func msgOf(build func(e *enc)) []byte {
	var e enc
	build(&e)
	return e.Bytes()
}

func packed(vs ...uint64) []byte {
	return msgOf(func(e *enc) {
		for _, v := range vs {
			e.varint(v)
		}
	})
}

// sample is a profile of four stacks over five functions:
//
//	main > work > spin   70
//	main > work          10
//	main > work > cold   15
//	main > spin > spin    5  (a recursion)
//
// with a count before each value, strings numbered as listed, and the
// first sample's location ids unpacked, as some writers leave them.
func sample() []byte {
	strs := []string{"", "samples", "count", "cpu", "nanoseconds", "main.main", "main.work", "main.spin", "main.cold", "prog.dx"}
	return msgOf(func(e *enc) {
		e.data(1, msgOf(func(e *enc) { e.num(1, 1); e.num(2, 2) }))
		e.data(1, msgOf(func(e *enc) { e.num(1, 3); e.num(2, 4) }))
		e.data(2, msgOf(func(e *enc) {
			e.num(1, 3)
			e.num(1, 2)
			e.num(1, 1)
			e.data(2, packed(7, 70))
		}))
		e.data(2, msgOf(func(e *enc) { e.data(1, packed(2, 1)); e.data(2, packed(1, 10)) }))
		e.data(2, msgOf(func(e *enc) { e.data(1, packed(4, 2, 1)); e.data(2, packed(2, 15)) }))
		e.data(2, msgOf(func(e *enc) { e.data(1, packed(3, 3, 1)); e.data(2, packed(1, 5)) }))
		for id := uint64(1); id <= 4; id++ {
			e.data(4, msgOf(func(e *enc) {
				e.num(1, id)
				e.num(3, 0x1000*id)
				e.data(4, msgOf(func(e *enc) { e.num(1, id); e.num(2, 10*id) }))
			}))
			e.data(5, msgOf(func(e *enc) { e.num(1, id); e.num(2, 4+id); e.num(4, 9) }))
		}
		for _, s := range strs {
			e.data(6, []byte(s))
		}
		e.num(9, 1700000000e9)
		e.num(10, 2e9)
		e.data(11, msgOf(func(e *enc) { e.num(1, 3); e.num(2, 4) }))
		e.num(12, 10e6)
	})
}

func TestParse(t *testing.T) {
	p, err := Parse(sample())
	if err != nil {
		t.Fatal(err)
	}
	if want := []ValueType{{"samples", "count"}, {"cpu", "nanoseconds"}}; !reflect.DeepEqual(p.SampleTypes, want) {
		t.Errorf("sample types %v, want %v", p.SampleTypes, want)
	}
	if p.Period != 10e6 || p.PeriodType != (ValueType{"cpu", "nanoseconds"}) || p.DurationNanos != 2e9 || p.TimeNanos != 1700000000e9 {
		t.Errorf("period %d %v, duration %d, time %d", p.Period, p.PeriodType, p.DurationNanos, p.TimeNanos)
	}
	want := Sample{
		Stack:  []Frame{{"main.spin", "prog.dx", 30}, {"main.work", "prog.dx", 20}, {"main.main", "prog.dx", 10}},
		Values: []int64{7, 70},
	}
	if len(p.Samples) != 4 || !reflect.DeepEqual(p.Samples[0], want) {
		t.Errorf("first of %d samples is %+v, want %+v", len(p.Samples), p.Samples[0], want)
	}
	if i, err := p.SampleIndex(""); err != nil || i != 1 {
		t.Errorf("default sample index %d, %v; want the last, 1", i, err)
	}
	if i, err := p.SampleIndex("samples"); err != nil || i != 0 {
		t.Errorf("index of samples: %d, %v", i, err)
	}
	if _, err := p.SampleIndex("inuse_space"); err == nil || !strings.Contains(err.Error(), "samples cpu") {
		t.Errorf("an unknown sample type: %v, want an error listing those there are", err)
	}
	if p.Total(1) != 100 || p.Total(0) != 11 {
		t.Errorf("totals %d and %d, want 100 and 11", p.Total(1), p.Total(0))
	}
}

func TestParseGzip(t *testing.T) {
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	w.Write(sample())
	w.Close()
	p, err := Parse(z.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if p.Total(1) != 100 {
		t.Errorf("total %d from the compressed profile, want 100", p.Total(1))
	}
}

func TestParseErrors(t *testing.T) {
	good := sample()
	cases := map[string][]byte{
		"empty":          nil,
		"cut short":      good[:len(good)/2],
		"not a profile":  []byte("this is not a profile at all, it is a sentence"),
		"bad gzip":       {0x1f, 0x8b, 1, 2, 3},
		"missing string": msgOf(func(e *enc) { e.data(1, msgOf(func(e *enc) { e.num(1, 5); e.num(2, 6) })); e.data(6, nil) }),
		"missing location": msgOf(func(e *enc) {
			e.data(1, msgOf(func(e *enc) { e.num(1, 0) }))
			e.data(2, msgOf(func(e *enc) { e.data(1, packed(9)); e.data(2, packed(1)) }))
			e.data(6, nil)
		}),
		"values and types disagree": msgOf(func(e *enc) {
			e.data(1, msgOf(func(e *enc) { e.num(1, 0) }))
			e.data(2, msgOf(func(e *enc) { e.data(2, packed(1, 2)) }))
			e.data(6, nil)
		}),
	}
	for name, data := range cases {
		if _, err := Parse(data); err == nil {
			t.Errorf("%s: parsed without an error", name)
		}
	}
}

func TestTop(t *testing.T) {
	p, err := Parse(sample())
	if err != nil {
		t.Fatal(err)
	}
	// spin is on the recursive stack twice and counted once.
	want := []Entry{{"main.spin", 75, 75}, {"main.cold", 15, 15}, {"main.work", 10, 95}, {"main.main", 0, 100}}
	if got := p.Top(1); !reflect.DeepEqual(got, want) {
		t.Errorf("Top:\n got %v\nwant %v", got, want)
	}
	var b strings.Builder
	p.WriteTop(&b, 1, 2)
	out := b.String()
	for _, s := range []string{"Type: cpu (nanoseconds)", "Duration: 2.00s", "75ns   75.00%   75.00%       75ns   75.00%  main.spin", "15ns   15.00%   90.00%       15ns   15.00%  main.cold"} {
		if !strings.Contains(out, s) {
			t.Errorf("the table has no %q:\n%s", s, out)
		}
	}
	if strings.Contains(out, "main.work") {
		t.Errorf("-top 2 printed a third function:\n%s", out)
	}
}

func TestCollapsed(t *testing.T) {
	p, err := Parse(sample())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"main.main;main.spin;main.spin 5",
		"main.main;main.work 10",
		"main.main;main.work;main.cold 15",
		"main.main;main.work;main.spin 70",
	}
	if got := p.Collapsed(1); !reflect.DeepEqual(got, want) {
		t.Errorf("Collapsed:\n got %q\nwant %q", got, want)
	}
	if got := p.Collapsed(0); got[3] != "main.main;main.work;main.spin 7" {
		t.Errorf("Collapsed of the counts: %q", got)
	}
}

func TestTree(t *testing.T) {
	p, err := Parse(sample())
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	p.WriteTree(&b, 1, 0.06)
	got := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")[3:]
	// The recursion's 5 ns is under the cut of 6 %.
	want := []string{
		"     100ns  100.00%  total",
		"     100ns  100.00%    main.main",
		"      95ns   95.00%      main.work (self 10ns)",
		"      70ns   70.00%        main.spin",
		"      15ns   15.00%        main.cold",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tree:\n%s\n got %q\nwant %q", b.String(), got, want)
	}
}

func TestHTML(t *testing.T) {
	p, err := Parse(sample())
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	p.WriteHTML(&b, 1, "a <profile>")
	page := b.String()
	for _, s := range []string{"<title>a &lt;profile&gt;</title>", "left:0.000%;width:100.000%;top:0px", "width:70.000%;top:54px", "left:70.000%;width:15.000%;top:54px", "main.cold&#10;15ns (15.00%)"} {
		if !strings.Contains(page, s) {
			t.Errorf("the page has no %q", s)
		}
	}
	if strings.Contains(page, "<script") || strings.Contains(page, "src=") || strings.Contains(page, "href=") {
		t.Error("the page is not self-contained")
	}
}

func TestFormatValue(t *testing.T) {
	cases := []struct {
		v    int64
		unit string
		want string
	}{
		{1500000000, "nanoseconds", "1.50s"}, {2500000, "nanoseconds", "2.50ms"}, {900, "nanoseconds", "900ns"},
		{3 << 20, "bytes", "3.00MB"}, {1536, "bytes", "1.50kB"}, {12, "bytes", "12B"}, {42, "count", "42"},
	}
	for _, c := range cases {
		if got := FormatValue(c.v, c.unit); got != c.want {
			t.Errorf("FormatValue(%d, %s) = %s, want %s", c.v, c.unit, got, c.want)
		}
	}
}

func TestMain(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "p.prof")
	if err := os.WriteFile(path, sample(), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (int, string, string) {
		var out, errb strings.Builder
		code := Main(args, &out, &errb)
		return code, out.String(), errb.String()
	}
	if code, out, _ := run(path); code != 0 || !strings.Contains(out, "main.spin") {
		t.Errorf("prof FILE: %d\n%s", code, out)
	}
	if code, out, _ := run("-collapsed", "-sample", "samples", path); code != 0 || !strings.Contains(out, "main.main;main.work;main.spin 7\n") {
		t.Errorf("prof -collapsed -sample samples: %d\n%s", code, out)
	}
	if code, out, _ := run("-tree", path); code != 0 || !strings.Contains(out, "    main.work (self 10ns)") {
		t.Errorf("prof -tree: %d\n%s", code, out)
	}
	html := filepath.Join(dir, "f.html")
	if code, _, errs := run("-html", html, path); code != 0 {
		t.Errorf("prof -html: %d %s", code, errs)
	} else if page, err := os.ReadFile(html); err != nil || !bytes.Contains(page, []byte("main.spin")) {
		t.Errorf("the flame graph: %v", err)
	}
	if code, _, errs := run("-sample", "nope", path); code != 1 || !strings.Contains(errs, "no sample type") {
		t.Errorf("an unknown sample type: %d %q", code, errs)
	}
	if code, _, errs := run(filepath.Join(dir, "missing")); code != 1 || errs == "" {
		t.Errorf("a missing file: %d %q", code, errs)
	}
	if code, _, errs := run(); code != 2 || !strings.Contains(errs, "usage") {
		t.Errorf("no arguments: %d %q", code, errs)
	}
	if code, _, _ := run("-top", "x", path); code != 2 {
		t.Errorf("-top x: %d", code)
	}
}
