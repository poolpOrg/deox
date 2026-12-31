// Package bind writes the deox declarations of a C header: what
// `deox bind` prints. clang reads the header (-ast-dump=json for the
// declarations, -E -dD for the macros) and this package turns what the
// header declares into extern "c" functions, @c structs, named types
// and constants over the ffi package's types (SPEC §9).
//
// What is bound is what the header declares, and the headers under a
// directory named after it (foo/ for foo.h), and what those
// declarations need from elsewhere. A union is bound as its bytes and a
// run of bit-fields as a @bits struct; what cannot be said in deox
// (a long double, a function-like macro) is left out with a comment
// that says so, never guessed.
package bind

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/token"
)

// Options says what to bind.
type Options struct {
	Header string   // the header to bind
	Clang  string   // the compiler that reads it; clang when empty
	Flags  []string // for it: -I, -D, --target
	Link   string   // a library to link, written as link "NAME"
	Prefix string   // when set, only the names that start with it are bound
	All    bool     // bind what every header declares, the system's too
	// Export writes everything pub, functions, structs and their
	// fields, for a package that is the header: `import "zlib.h"`
	// binds it when the program is built (SPEC §9).
	Export bool
	// Dir, when set, is a directory whose headers are the binding's
	// own as the header's are: SDL3/ for SDL3/SDL.h, which declares
	// nothing itself and includes its siblings.
	Dir string
	// Effects leaves a place for the checked effects above each
	// function (docs/effects.md): a comment naming the four, for the
	// author to keep, uncommented, those the C function's
	// documentation promises. A C function keeps no effect unless it
	// is declared with it.
	Effects bool
	// Deps, when set, is given the files clang read for the binding,
	// absolute and sorted: the header and every one it includes, the
	// system's too (its -MD list). They are the declarations' and the
	// macros' sources; the layout probes compile a unit that includes
	// the header under the same flags, so they read no other file the
	// binding's text comes from. A process that keeps a binding keys
	// it by them (internal/checker's boundHeader, #2426).
	Deps *[]string
}

// node is a JSON object with its keys in the order clang wrote them,
// which carries meaning: a location names its file only when it
// differs from the location written before it.
type node struct {
	keys []string
	vals []any
}

func (n *node) get(k string) any {
	for i, key := range n.keys {
		if key == k {
			return n.vals[i]
		}
	}
	return nil
}

func (n *node) str(k string) string {
	s, _ := n.get(k).(string)
	return s
}

func (n *node) obj(k string) *node {
	o, _ := n.get(k).(*node)
	return o
}

func (n *node) inner() []*node {
	list, _ := n.get("inner").([]any)
	var out []*node
	for _, v := range list {
		if o, ok := v.(*node); ok {
			out = append(out, o)
		}
	}
	return out
}

// enumValue is the value clang gives an enum constant's initializer.
// The ConstantExpr that holds it is a child of the constant, or under
// the implicit conversions to the enum's type: an enum of no negative
// values is unsigned, so each initializer is converted to it.
func enumValue(c *node) (int64, bool) {
	for _, x := range c.inner() {
		for x != nil {
			if s := x.str("value"); s != "" {
				n, err := strconv.ParseInt(s, 10, 64)
				return n, err == nil
			}
			if x.str("kind") != "ImplicitCastExpr" || len(x.inner()) != 1 {
				break
			}
			x = x.inner()[0]
		}
	}
	return 0, false
}

func decodeOrdered(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			n := &node{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, _ := kt.(string)
				v, err := decodeOrdered(dec)
				if err != nil {
					return nil, err
				}
				n.keys = append(n.keys, k)
				n.vals = append(n.vals, v)
			}
			_, err := dec.Token()
			return n, err
		case '[':
			var list []any
			for dec.More() {
				v, err := decodeOrdered(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			_, err := dec.Token()
			return list, err
		}
	}
	return tok, nil
}

// files walks v in the order clang wrote it and gives each top-level
// declaration of root the file its location is in, and each file the
// file that first included it.
func files(root *node) (map[*node]string, map[string]string) {
	out := map[*node]string{}
	from := map[string]string{}
	cur := ""
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case *node:
			for i, k := range v.keys {
				if k == "includedFrom" {
					// The file that included this one, not where it is.
					continue
				}
				if k == "file" {
					if s, ok := v.vals[i].(string); ok {
						cur = s
						if inc := v.obj("includedFrom"); inc != nil && from[s] == "" {
							from[s] = inc.str("file")
						}
					}
					continue
				}
				walk(v.vals[i])
			}
		case []any:
			for _, e := range v {
				walk(e)
			}
		}
	}
	for _, d := range root.inner() {
		// Its own location first: what it is declared in.
		for i, k := range d.keys {
			walk(d.vals[i])
			if k == "loc" {
				out[d] = cur
			}
		}
	}
	return out, from
}

type record struct {
	name     string
	tag      string // struct or union
	complete bool
	fields   []field
	why      string // when it cannot be laid out in deox
	// packed names what asks C for a layout other than the natural
	// one deox writes: __attribute__((packed)), #pragma pack or an
	// alignment; checkLayouts asks clang whether it does.
	packed string
	// asPacked is set when C lays it out as a @c @packed struct, every
	// field at the next byte (checkLayouts).
	asPacked bool
	byName   bool // anonymous, spelled by the typedef that names it
	// spell is the type in C: "struct x", a typedef's name, or the
	// __typeof__ of the field an anonymous union is the type of.
	spell string
	// align is the alignment clang reports: a union's bytes are given
	// it, and a struct's @bits units are no wider.
	align int64
	file  string
	order int
	// size and offsets are the struct's layout as clang reports it
	// (readLayouts), written as @size and @offset so that the checker
	// holds the binding to it; known says they were read.
	size    int64
	offsets []int64
	known   bool
	// places is where clang puts each field, bit-fields included
	// (readLayouts); units are the @bits structs the bit-fields are
	// written as, unitOf each field's unit or -1 (bitUnits), and raise
	// says the struct is written @align(align), its units alone being
	// less aligned than C's struct.
	places []place
	units  []*unit
	unitOf []int
	raise  bool

	checking, laidOut bool // layout's progress
}

type field struct {
	name string
	typ  *cType
	bits bool // a bit-field: placed by clang, written in a @bits unit
}

type enumConst struct {
	name  string
	value int64
}

type enum struct {
	name   string
	consts []enumConst
	file   string
	order  int
}

type typedef struct {
	name  string
	typ   *cType
	file  string
	order int
}

type function struct {
	name   string
	result *cType
	params []field
	dots   bool
	file   string
	order  int
}

type binder struct {
	opts     Options
	header   string
	dir      string             // opts.Dir, absolute and ending in a separator
	parts    map[string]bool    // the files of the header's own declarations (ours)
	records  map[string]*record // by tag name: "struct x" and "union x"
	enums    map[string]*enum   // by tag name, or the typedef's for an anonymous one
	typedefs map[string]*typedef
	funcs    []*function
	macros   []macro

	// What is written, by deox name, and the queue of what the
	// declarations written need.
	want    map[string]bool
	queue   []string
	skipped []string
}

type macro struct {
	name, value string
	def         string // as written, when value is not
	exp         string // as the preprocessor expands it, when value is not
	order       int
}

// Bind reads the header and writes its declarations to w.
func Bind(opts Options, w io.Writer) error {
	clang := opts.Clang
	if clang == "" {
		clang = "clang"
	}
	header, err := filepath.Abs(opts.Header)
	if err != nil {
		return err
	}
	args := append(append([]string{}, opts.Flags...), "-x", "c", "-fsyntax-only", "-Xclang", "-ast-dump=json")
	depfile := ""
	if opts.Deps != nil {
		dir, err := os.MkdirTemp("", "deox-bind-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		depfile = filepath.Join(dir, "bind.d")
		// Read from standard input, the list holds no entry for it.
		args = append(args, "-MD", "-MF", depfile, "-MT", "bind")
	}
	args = append(args, "-")
	cmd := exec.Command(clang, args...)
	cmd.Stdin = including(header)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("%s cannot read %s: %v\n%s", clang, opts.Header, err, stderr.String())
	}
	if opts.Deps != nil {
		rule, err := os.ReadFile(depfile)
		if err != nil {
			return fmt.Errorf("%s wrote no list of what it read for %s: %v", clang, opts.Header, err)
		}
		*opts.Deps = target.RuleFiles(rule, "")
	}
	v, err := decodeOrdered(json.NewDecoder(bytes.NewReader(out)))
	if err != nil {
		return fmt.Errorf("reading what %s says of %s: %v", clang, opts.Header, err)
	}
	root, ok := v.(*node)
	if !ok {
		return fmt.Errorf("%s gave no translation unit for %s", clang, opts.Header)
	}
	b := &binder{opts: opts, header: header, records: map[string]*record{}, enums: map[string]*enum{},
		typedefs: map[string]*typedef{}, want: map[string]bool{}}
	if opts.Dir != "" {
		dir, err := filepath.Abs(opts.Dir)
		if err != nil {
			return err
		}
		b.dir = dir + string(filepath.Separator)
	}
	b.collect(root)
	b.checkLayouts(clang)
	b.readLayouts(clang)
	b.bitUnits(clang)
	b.unionLayouts(clang)
	if err := b.readMacros(clang, header); err != nil {
		return err
	}
	return b.write(w)
}

// holdsVector says whether a field of r is a SIMD vector, named
// through typedefs or not.
func (b *binder) holdsVector(r *record) bool {
	for _, f := range r.fields {
		t := f.typ
		for i := 0; t != nil && t.kind == cTypedef && i < 64; i++ {
			td := b.typedefs[t.name]
			if td == nil {
				break
			}
			t = td.typ
		}
		if t != nil && t.vector {
			return true
		}
	}
	return false
}

// including is a translation unit that includes the header, which
// clang reads in its place: a header is not a main file, where
// #pragma once does nothing, and GTK's gtk.h, included again from
// within, would then undefine what its own headers check for.
func including(header string) io.Reader {
	return strings.NewReader("#include \"" + filepath.ToSlash(header) + "\"\n")
}

// ours says whether a file is one whose declarations are bound: the
// header, the pieces it includes that declare what it does (glibc's
// bits/mathcalls.h for math.h, Apple's _stdlib.h for stdlib.h), the
// headers under a directory named after it, foo/ for
// foo.h, where a library keeps the rest, and those under opts.Dir.
func (b *binder) ours(file string) bool {
	if b.opts.All {
		return true
	}
	if file == "" {
		return false
	}
	if file == b.header || b.parts[file] {
		return true
	}
	sub := strings.TrimSuffix(b.header, filepath.Ext(b.header)) + string(filepath.Separator)
	return strings.HasPrefix(file, sub) || b.dir != "" && strings.HasPrefix(file, b.dir)
}

func (b *binder) named(name string) bool {
	return b.opts.Prefix == "" || strings.HasPrefix(name, b.opts.Prefix)
}

func (b *binder) collect(root *node) {
	where, from := files(root)
	b.parts = map[string]bool{}
	own := filepath.Join(filepath.Dir(b.header), "_"+filepath.Base(b.header))
	for file, inc := range from {
		if inc == b.header && (file == own || strings.Contains(filepath.ToSlash(file), "/bits/")) {
			b.parts[file] = true
		}
	}
	anon := map[string]string{} // id of an anonymous tag -> the typedef that names it
	for _, d := range root.inner() {
		if d.str("kind") != "TypedefDecl" {
			continue
		}
		// The tag a typedef declares with it, as ownedTagDecl or as the
		// decl of a type marked isTagOwned, as versions of clang write it.
		var find func(n *node)
		find = func(n *node) {
			if o := n.obj("ownedTagDecl"); o != nil && o.str("name") == "" {
				anon[o.str("id")] = d.str("name")
			}
			if o := n.obj("decl"); o != nil && o.str("name") == "" && n.get("isTagOwned") == true {
				anon[o.str("id")] = d.str("name")
			}
			for _, in := range n.inner() {
				find(in)
			}
		}
		find(d)
	}
	for i, d := range root.inner() {
		if d.get("isImplicit") == true {
			continue
		}
		file := where[d]
		switch d.str("kind") {
		case "RecordDecl":
			b.record(d, anon, file, i)
		case "EnumDecl":
			name := d.str("name")
			if name == "" {
				name = anon[d.str("id")]
			}
			e := &enum{name: name, file: file, order: i}
			next := int64(0)
			for _, c := range d.inner() {
				if c.str("kind") != "EnumConstantDecl" {
					continue
				}
				val := next
				if n, ok := enumValue(c); ok {
					val = n
				}
				e.consts = append(e.consts, enumConst{name: c.str("name"), value: val})
				next = val + 1
			}
			if name != "" {
				b.enums[name] = e
			} else {
				// An enum of constants alone: they are bound by themselves.
				b.enums[fmt.Sprintf("(anonymous %d)", i)] = e
			}
		case "TypedefDecl":
			t, err := parseType(d.obj("type").str("qualType"))
			if err != nil {
				continue
			}
			b.typedefs[d.str("name")] = &typedef{name: d.str("name"), typ: t, file: file, order: i}
		case "FunctionDecl":
			if d.str("storageClass") == "static" || d.get("inline") == true {
				continue // no symbol to link against
			}
			t, err := parseType(d.obj("type").str("qualType"))
			if err != nil || t.kind != cFunc {
				if b.ours(file) && b.named(d.str("name")) {
					b.skipped = append(b.skipped, fmt.Sprintf("%s is not bound: %v", d.str("name"), err))
				}
				continue
			}
			f := &function{name: d.str("name"), result: t.elem, dots: t.dots, file: file, order: i}
			k := 0
			for _, p := range d.inner() {
				if p.str("kind") != "ParmVarDecl" {
					continue
				}
				pt, err := parseType(p.obj("type").str("qualType"))
				if err != nil {
					// What the written type says through a sugar this
					// reader does not know, clang gives desugared too.
					if d := p.obj("type").str("desugaredQualType"); d != "" {
						pt, err = parseType(d)
					}
				}
				if err != nil {
					pt = nil
				}
				f.params = append(f.params, field{name: p.str("name"), typ: pt})
				k++
			}
			if k == 0 {
				for _, pt := range t.params {
					f.params = append(f.params, field{typ: pt})
				}
			}
			// C may declare a function more than once, as glibc's
			// stdlib.h does reallocarray; deox declares it once.
			dup := false
			for _, g := range b.funcs {
				if g.name == f.name {
					dup = true
				}
			}
			if !dup {
				b.funcs = append(b.funcs, f)
			}
		}
	}
}

var defineLine = regexp.MustCompile(`^#define ([A-Za-z_][A-Za-z0-9_]*) (.+)$`)
var lineMarker = regexp.MustCompile(`^# \d+ "([^"]*)"`)

// record registers a struct or union, and the named ones declared
// inside it, which C puts in the file's scope. A union's members are
// not its layout: it is bound as its bytes (unionLayouts).
func (b *binder) record(d *node, anon map[string]string, file string, order int) {
	name := d.str("name")
	if name == "" {
		name = anon[d.str("id")]
	}
	r := &record{name: name, tag: d.str("tagUsed"), complete: d.get("completeDefinition") == true, file: file, order: order, byName: d.str("name") == ""}
	r.spell = r.tag + " " + name
	if r.byName {
		r.spell = name
	}
	if s, ok := anon["spell:"+d.str("id")]; ok {
		r.spell = s
	}
	isUnion := r.tag == "union"
	var unnamed *node // an anonymous record, which the next field may be of
	for _, f := range d.inner() {
		switch f.str("kind") {
		case "PackedAttr":
			r.packed = "it is packed"
		case "MaxFieldAlignmentAttr":
			if r.packed == "" {
				r.packed = "it is under #pragma pack"
			}
		case "AlignedAttr":
			if r.packed == "" {
				r.packed = "it has an alignment of its own"
			}
		case "FieldDecl":
			for _, a := range f.inner() {
				switch a.str("kind") {
				case "PackedAttr":
					r.packed = "field " + f.str("name") + " is packed"
				case "AlignedAttr":
					if r.packed == "" {
						r.packed = "field " + f.str("name") + " has an alignment of its own"
					}
				}
			}
			if isUnion {
				continue
			}
			t, err := parseType(f.obj("type").str("qualType"))
			if err != nil {
				r.why = err.Error()
				continue
			}
			if f.get("isBitfield") == true {
				// Placed by clang (readLayouts), written as @bits units
				// (bitUnits); an unnamed one is kept, as the layout dump
				// lists it.
				unnamed = nil
				r.fields = append(r.fields, field{name: f.str("name"), typ: t, bits: true})
				continue
			}
			if t.kind == cTag && t.tag == "union" && strings.HasPrefix(t.name, "(") && unnamed != nil && name != "" && f.str("name") != "" {
				// union { ... } input: a union of its own, named after
				// the struct and the field.
				gen := name + "_" + f.str("name")
				anon[unnamed.str("id")] = gen
				anon["spell:"+unnamed.str("id")] = fmt.Sprintf("__typeof__(((%s *)0)->%s)", r.spell, f.str("name"))
				b.record(unnamed, anon, file, order)
				t = &cType{kind: cTag, tag: "union", name: gen, isConst: t.isConst}
			}
			unnamed = nil
			r.fields = append(r.fields, field{name: f.str("name"), typ: t})
		case "RecordDecl":
			if f.str("name") == "" && !isUnion {
				unnamed = f
				continue
			}
			b.record(f, anon, file, order)
		}
	}
	if name == "" {
		return
	}
	key := r.tag + " " + name
	if prev := b.records[key]; prev == nil || r.complete && !prev.complete {
		if prev != nil {
			r.order = prev.order
		}
		b.records[key] = r
	}
}

// readMacros finds the object-like macros the header's files define
// whose value is a number or a string: as written, or as the
// preprocessor expands it (expandMacros), or as a constant expression
// over the others.
func (b *binder) readMacros(clang, header string) error {
	args := append(append([]string{}, b.opts.Flags...), "-x", "c", "-E", "-dD", "-")
	cmd := exec.Command(clang, args...)
	cmd.Stdin = including(header)
	out, err := cmd.Output()
	if err != nil {
		return nil // the declarations are what matters
	}
	file := ""
	for i, line := range strings.Split(string(out), "\n") {
		if m := lineMarker.FindStringSubmatch(line); m != nil {
			file = m[1]
			if strings.HasPrefix(file, "<") {
				file = "" // <built-in>, <command line>: the compiler's own
			} else if !filepath.IsAbs(file) {
				file = filepath.Join(filepath.Dir(header), file)
			}
			continue
		}
		m := defineLine.FindStringSubmatch(line)
		if m == nil || !b.ours(file) || !b.named(m[1]) || strings.HasPrefix(m[1], "__") {
			// A name that starts with __ is the C implementation's own.
			continue
		}
		v, ok := macroValue(m[2])
		if !ok {
			// Kept for the second look, with its definition.
			v = ""
		}
		// A macro defined again, as glibc's math.h does between
		// #undefs, is what it was defined to last.
		kept := false
		for j := range b.macros {
			if b.macros[j].name == m[1] {
				b.macros[j].value, b.macros[j].def, kept = v, m[2], true
			}
		}
		if !kept {
			b.macros = append(b.macros, macro{name: m[1], value: v, def: m[2], order: i})
		}
	}
	b.expandMacros(clang)
	// A constant expression of the others, A | B, until none is added.
	for more := true; more; {
		more = false
		known := map[string]bool{}
		for _, m := range b.macros {
			if m.value != "" {
				known[m.name] = true
			}
		}
		for j := range b.macros {
			if b.macros[j].value != "" {
				continue
			}
			for _, text := range []string{b.macros[j].def, b.macros[j].exp} {
				if v, ok := constExpr(text, known); ok && b.macros[j].value == "" {
					b.macros[j].value, more = v, true
				}
			}
		}
	}
	kept := b.macros[:0]
	for _, m := range b.macros {
		if m.value != "" {
			kept = append(kept, m)
		}
	}
	b.macros = kept
	return nil
}

// expandMacros gives each macro not yet read the value of its
// expansion: SDL_UINT64_C(0x20) is read as the 0x20ULL it becomes.
func (b *binder) expandMacros(clang string) {
	var probe strings.Builder
	fmt.Fprintf(&probe, "#include %q\n", b.header)
	n := 0
	for j, m := range b.macros {
		if m.value == "" {
			fmt.Fprintf(&probe, "deox_macro_%d %s\n", j, m.name)
			n++
		}
	}
	if n == 0 {
		return
	}
	dir, err := os.MkdirTemp("", "deox-bind-")
	if err != nil {
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "macros.c")
	if err := os.WriteFile(path, []byte(probe.String()), 0o644); err != nil {
		return
	}
	args := append(append([]string{}, b.opts.Flags...), "-x", "c", "-E", "-P", path)
	out, err := exec.Command(clang, args...).Output()
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(out), "\n") {
		m := expandedLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		j, _ := strconv.Atoi(m[1])
		if j < len(b.macros) && b.macros[j].value == "" {
			if v, ok := macroValue(m[2]); ok {
				b.macros[j].value = v
			} else {
				b.macros[j].exp = m[2]
			}
		}
	}
}

var expandedLine = regexp.MustCompile(`^deox_macro_(\d+) (.+)$`)

var exprToken = regexp.MustCompile(`^\s*(0[xX][0-9a-fA-F]+[uUlL]*|[0-9]+[uUlL]*|[A-Za-z_][A-Za-z0-9_]*|<<|>>|[|&()+*-])`)

// constExpr is a macro's definition or expansion as a deox
// constant expression, when it is integers and the names of macros
// already read, joined by
// | & << >> + - * and parentheses, which mean the same on untyped
// constants in both languages.
func constExpr(def string, known map[string]bool) (string, bool) {
	var out []string
	for rest := strings.TrimSpace(def); rest != ""; rest = strings.TrimSpace(rest) {
		m := exprToken.FindStringSubmatch(rest)
		if m == nil {
			return "", false
		}
		rest = rest[len(m[0]):]
		tok := m[1]
		switch c := tok[0]; {
		case c >= '0' && c <= '9':
			v, ok := macroValue(tok)
			if !ok {
				return "", false
			}
			tok = v
		case c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z':
			if !known[tok] {
				return "", false
			}
			tok = safeName(tok)
		}
		out = append(out, tok)
	}
	if len(out) == 0 {
		return "", false
	}
	var w strings.Builder
	for i, tok := range out {
		if i > 0 && tok != ")" && out[i-1] != "(" {
			w.WriteByte(' ')
		}
		w.WriteString(tok)
	}
	return w.String(), true
}

var intLit = regexp.MustCompile(`^\(?\s*(-?)\s*(0[xX][0-9a-fA-F]+|0[0-7]*|[1-9][0-9]*)[uUlL]*\s*\)?$`)
var castLit = regexp.MustCompile(`^\(\s*[A-Za-z_][A-Za-z0-9_ ]*\)\s*(\(.*\)|-?\s*[0-9][0-9a-fA-FxXuUlL]*)$`)

// wraps says whether the parenthesis v opens is the one it ends with.
func wraps(v string) bool {
	depth := 0
	for i, c := range v {
		switch c {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 && i != len(v)-1 {
				return false
			}
		}
	}
	return depth == 0
}

var strLit = regexp.MustCompile(`^"(?:[^"\\]|\\.)*"$`)

// macroValue is a macro's value as a deox literal, when it is a
// plain integer or string.
func macroValue(v string) (string, bool) {
	v = strings.TrimSpace(v)
	for {
		// ((Uint32)0x1u): a literal in parentheses, or under a cast.
		if m := castLit.FindStringSubmatch(v); m != nil {
			v = strings.TrimSpace(m[1])
		} else if len(v) > 1 && v[0] == '(' && v[len(v)-1] == ')' && wraps(v) {
			v = strings.TrimSpace(v[1 : len(v)-1])
		} else {
			break
		}
	}
	if m := intLit.FindStringSubmatch(v); m != nil {
		n := m[2]
		if len(n) > 1 && n[0] == '0' && n[1] != 'x' && n[1] != 'X' {
			n = "0o" + n[1:] // C's octal
		}
		return m[1] + n, true
	}
	if strLit.MatchString(v) {
		return v, true
	}
	return "", false
}

// macroType is the type a macro's value is given when int, the type
// of an untyped constant, cannot hold it: u64 for SDL_MAX_UINT64.
func macroType(v string) string {
	if _, err := strconv.ParseInt(v, 0, 64); err == nil {
		return ""
	}
	if _, err := strconv.ParseUint(v, 0, 64); err == nil {
		return ": u64"
	}
	return ""
}

// isKeyword says whether a C name is a deox keyword, which a name
// in a declaration cannot be.
func isKeyword(name string) bool { return token.Lookup(name).IsKeyword() }

func safeName(name string) string {
	if isKeyword(name) || name == "_" {
		return name + "_"
	}
	return name
}

// ffiTypedefs are the C typedefs the ffi package or the language has.
var ffiTypedefs = map[string]string{
	"size_t": "ffi.c_size_t", "ssize_t": "ffi.c_ssize_t",
	"int8_t": "i8", "int16_t": "i16", "int32_t": "i32", "int64_t": "i64",
	"uint8_t": "u8", "uint16_t": "u16", "uint32_t": "u32", "uint64_t": "u64",
	"intptr_t": "int", "uintptr_t": "int", "ptrdiff_t": "int",
	"bool": "bool", "suseconds_t": "ffi.c_suseconds_t",
	// clang's predefined spellings (21 and later): a builtin's
	// redeclaration, strlen in string.h, takes the builtin's own type,
	// which names size_t as __size_t, declared by no header (#2276).
	"__size_t": "ffi.c_size_t", "__signed_size_t": "ffi.c_ssize_t", "__ptrdiff_t": "int",
}

var builtins = map[string]string{
	"_Bool": "bool", "bool": "bool", "char": "ffi.c_char", "signed char": "i8", "unsigned char": "ffi.c_uchar",
	"short": "ffi.c_short", "unsigned short": "ffi.c_ushort", "int": "ffi.c_int", "unsigned int": "ffi.c_uint",
	"long": "ffi.c_long", "unsigned long": "ffi.c_ulong", "long long": "ffi.c_longlong",
	"unsigned long long": "ffi.c_ulonglong", "float": "ffi.c_float", "double": "ffi.c_double",
	// The 16-bit floats (docs/f16.md, step 4). ARM's __fp16 is a
	// storage format, an f16 in memory, which C never passes by value.
	"_Float16": "f16", "__fp16": "f16", "__bf16": "bf16",
}

// holdsHalf reports whether t, by value, is a struct with a 16-bit
// float in it: C passes one in vector registers, and the checker
// refuses it by value in a C signature.
func (b *binder) holdsHalf(t *cType, depth int) bool {
	if t == nil || depth > 16 {
		return false
	}
	switch t.kind {
	case cBuiltin:
		return builtins[t.name] == "f16" || builtins[t.name] == "bf16"
	case cArray:
		return b.holdsHalf(t.elem, depth+1)
	case cTypedef:
		if _, ok := ffiTypedefs[t.name]; ok {
			return false
		}
		if td := b.typedefs[t.name]; td != nil {
			if s := b.structOf(t); s != nil {
				return b.holdsHalf(s, depth+1)
			}
			return b.holdsHalf(td.typ, depth+1)
		}
	case cTag:
		r := b.records[t.tag+" "+t.name]
		if r == nil || t.tag != "struct" {
			return false
		}
		for _, f := range r.fields {
			if b.holdsHalf(f.typ, depth+1) {
				return true
			}
		}
	}
	return false
}

// halfStruct is the error for a struct holding a 16-bit float by value.
func (b *binder) halfStruct(t *cType, what string) error {
	if t == nil || b.structOf(t) == nil || !b.holdsHalf(t, 0) {
		return nil
	}
	return fmt.Errorf("%s is %s, a struct with a 16-bit float in it, by value, which C passes in vector registers and deox does not", what, t)
}

// typ is t in deox, and queues what it names for writing. param
// says it is a parameter's type, where an array is a pointer.
func (b *binder) typ(t *cType, param bool) (string, error) {
	switch t.kind {
	case cBuiltin:
		if t.name == "void" {
			return "", nil
		}
		if s, ok := builtins[t.name]; ok {
			return s, nil
		}
		return "", fmt.Errorf("C's %s has no deox type", t.name)
	case cTypedef:
		if s, ok := ffiTypedefs[t.name]; ok {
			return s, nil
		}
		td := b.typedefs[t.name]
		if td == nil {
			return "", fmt.Errorf("the type %s is not declared", t.name)
		}
		// A typedef of a tag of the same name, or of an anonymous one, is
		// that tag under the typedef's name.
		if td.typ.kind == cTag && (td.typ.name == t.name || strings.HasPrefix(td.typ.name, "(")) {
			return b.typ(&cType{kind: cTag, tag: td.typ.tag, name: t.name}, param)
		}
		// Any other is another name for the same type, as it is in C: a
		// named type would be a distinct one, and C mixes them freely.
		inner := *td.typ
		inner.isConst = inner.isConst || t.isConst
		return b.typ(&inner, param)
	case cTag:
		if t.tag == "enum" {
			// C's enums are ints, and their constants are bound as such.
			return "ffi.c_int", nil
		}
		if strings.HasPrefix(t.name, "(") {
			return "", fmt.Errorf("an anonymous %s inside a struct has no name to bind it by", t.tag)
		}
		r := b.records[t.tag+" "+t.name]
		if r == nil {
			r = &record{name: t.name, tag: t.tag}
			b.records[t.tag+" "+t.name] = r
		}
		b.need(t.tag + " " + t.name)
		// By value, its layout must be one deox can write.
		if err := b.layout(r); err != nil {
			return "", fmt.Errorf("%s %s cannot be bound by value: %v", t.tag, t.name, err)
		}
		return t.name, nil
	case cPointer:
		e := t.elem
		if e.kind == cFunc {
			return b.funcType(e)
		}
		if e.kind == cBuiltin && e.name == "void" {
			if e.isConst {
				return "*ffi.c_void", nil
			}
			return "*mut ffi.c_void", nil
		}
		var inner string
		var err error
		if tag := b.structOf(e); tag != nil {
			e = tag
		}
		if e.kind == cTag && e.tag != "enum" && !strings.HasPrefix(e.name, "(") {
			// A pointer to a struct is a pointer to it whatever its
			// layout: an opaque one is used through pointers.
			if b.records[e.tag+" "+e.name] == nil {
				b.records[e.tag+" "+e.name] = &record{name: e.name, tag: e.tag}
			}
			b.need(e.tag + " " + e.name)
			inner = e.name
		} else if inner, err = b.typ(e, false); err != nil {
			return "", err
		}
		if e.isConst {
			return "*" + inner, nil
		}
		return "*mut " + inner, nil
	case cArray:
		if t.vector && param {
			// C passes one in a vector register, which no deox
			// type is: in a struct it is its elements, at C's offsets.
			return "", fmt.Errorf("a SIMD vector of %d elements is passed in a vector register, which deox has no type for", t.n)
		}
		if param || t.n < 0 {
			return b.typ(&cType{kind: cPointer, elem: t.elem}, param)
		}
		inner, err := b.typ(t.elem, false)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("[%d]%s", t.n, inner), nil
	case cFunc:
		return b.funcType(t)
	}
	return "", fmt.Errorf("cannot bind %s", t)
}

func (b *binder) funcType(t *cType) (string, error) {
	var ps []string
	for _, p := range t.params {
		s, err := b.typ(p, true)
		if err != nil {
			return "", err
		}
		ps = append(ps, s)
	}
	if t.dots {
		ps = append(ps, "...")
	}
	s := "extern \"c\" fn(" + strings.Join(ps, ", ") + ")"
	r, err := b.typ(t.elem, false)
	if err != nil {
		return "", err
	}
	if r != "" {
		s += " -> " + r
	}
	return s, nil
}

func (b *binder) need(key string) {
	if !b.want[key] {
		b.want[key] = true
		b.queue = append(b.queue, key)
	}
}

type decl struct {
	order int
	text  string
}

func (b *binder) write(w io.Writer) error {
	var decls []decl
	var notes []string
	// The roots: what the header's files declare.
	for _, f := range b.funcs {
		if !b.ours(f.file) || !b.named(f.name) {
			continue
		}
		text, err := b.function(f)
		if err != nil {
			notes = append(notes, fmt.Sprintf("// %s is not bound: %v", f.name, err))
			continue
		}
		if b.opts.Effects {
			text = effectsPlace + "\n" + text
		}
		decls = append(decls, decl{f.order, text})
	}
	for _, e := range sortedEnums(b.enums) {
		if b.ours(e.file) && (b.named(e.name) || anyNamed(b, e)) {
			if text := b.constants(e, "ffi.c_int"); text != "" {
				if e.name != "" {
					text = "// enum " + e.name + "\n" + text
				}
				decls = append(decls, decl{e.order, text})
			}
		}
	}
	for _, td := range sortedTypedefs(b.typedefs) {
		// A typedef of a struct binds the struct; one of anything else is
		// written out wherever it is used.
		if b.ours(td.file) && b.named(td.name) && td.typ.kind == cTag && td.typ.tag != "enum" {
			if _, err := b.typ(&cType{kind: cTypedef, name: td.name}, false); err != nil {
				notes = append(notes, fmt.Sprintf("// %s is not bound: %v", td.name, err))
			}
		}
	}
	for _, r := range sortedRecords(b.records) {
		if b.ours(r.file) && b.named(r.name) && r.why == "" {
			b.need(r.tag + " " + r.name)
		}
	}
	// What they need, until nothing new is named.
	for len(b.queue) > 0 {
		key := b.queue[0]
		b.queue = b.queue[1:]
		text, order, err := b.definition(key)
		if err != nil {
			notes = append(notes, fmt.Sprintf("// %s is not bound: %v", key, err))
			continue
		}
		decls = append(decls, decl{order, text})
	}
	sort.SliceStable(decls, func(i, j int) bool { return decls[i].order < decls[j].order })
	// A macro that names what is declared already, as math.h's
	// #define FP_NAN FP_NAN does its enum constant, is that declaration.
	taken := map[string]bool{}
	for _, d := range decls {
		for _, m := range declName.FindAllStringSubmatch(d.text, -1) {
			taken[m[1]] = true
		}
	}
	var macros []string
	for _, m := range b.macros {
		if taken[safeName(m.name)] {
			continue
		}
		macros = append(macros, fmt.Sprintf("pub let %s%s = %s", safeName(m.name), macroType(m.value), m.value))
	}
	fmt.Fprintf(w, "// Bindings of %s, written by deox bind: the declarations of the\n// header as deox reads them. Edit them as the library needs.\n", filepath.Base(b.opts.Header))
	if b.opts.Effects {
		w.Write([]byte("//\n// Above each function are the effects it may be declared with\n// (docs/effects.md). It keeps none until it is: uncomment those the\n// library's documentation promises, and delete the rest.\n"))
	}
	fmt.Fprintf(w, "\nimport \"ffi\"\n")
	if b.opts.Link != "" {
		fmt.Fprintf(w, "\nlink %q\n", b.opts.Link)
	}
	if len(macros) > 0 {
		fmt.Fprintf(w, "\n%s\n", strings.Join(macros, "\n"))
	}
	for _, d := range decls {
		fmt.Fprintf(w, "\n%s\n", d.text)
	}
	if len(notes) > 0 || len(b.skipped) > 0 {
		fmt.Fprintln(w)
		sort.Strings(notes)
		for _, n := range notes {
			fmt.Fprintln(w, n)
		}
		for _, s := range b.skipped {
			fmt.Fprintf(w, "// %s\n", s)
		}
	}
	return nil
}

func anyNamed(b *binder, e *enum) bool {
	for _, c := range e.consts {
		if b.named(c.name) {
			return true
		}
	}
	return false
}

// effectsPlace is the comment -effects writes above a function.
const effectsPlace = "// @noalloc @nopanic @noblock @realtime"

func (b *binder) function(f *function) (string, error) {
	if isKeyword(f.name) {
		return "", fmt.Errorf("its name is a deox keyword")
	}
	var ps []string
	used := map[string]bool{}
	for i, p := range f.params {
		if p.typ == nil {
			return "", fmt.Errorf("the type of parameter %d cannot be read", i+1)
		}
		t, err := b.typ(p.typ, true)
		if err != nil {
			return "", err
		}
		if err := b.halfStruct(p.typ, fmt.Sprintf("parameter %d", i+1)); err != nil {
			return "", err
		}
		name := safeName(p.name)
		if p.name == "" || p.name == "_" || used[name] {
			name = fmt.Sprintf("a%d", i)
		}
		used[name] = true
		ps = append(ps, name+": "+t)
	}
	if f.dots {
		ps = append(ps, "...")
	}
	s := fmt.Sprintf("%sextern \"c\" fn %s(%s)", b.pub(), f.name, strings.Join(ps, ", "))
	r, err := b.typ(f.result, false)
	if err != nil {
		return "", err
	}
	if err := b.halfStruct(f.result, "its result"); err != nil {
		return "", err
	}
	if r != "" {
		s += " -> " + r
	}
	return s, nil
}

// structOf is the struct or union t names through its typedefs, under
// the name it is bound by, or nil when t is not one.
func (b *binder) structOf(t *cType) *cType {
	for i := 0; i < 16 && t.kind == cTypedef; i++ {
		if _, ok := ffiTypedefs[t.name]; ok {
			return nil
		}
		td := b.typedefs[t.name]
		if td == nil {
			return nil
		}
		if td.typ.kind == cTag && (td.typ.name == t.name || strings.HasPrefix(td.typ.name, "(")) {
			return &cType{kind: cTag, tag: td.typ.tag, name: t.name, isConst: t.isConst}
		}
		next := *td.typ
		next.isConst = next.isConst || t.isConst
		t = &next
	}
	if t.kind == cTag && t.tag != "enum" {
		return t
	}
	return nil
}

// layout says why a record cannot be written with its fields, or nil
// when it can: it is complete and every field's type binds by value.
func (b *binder) layout(r *record) error {
	if r.why != "" {
		return fmt.Errorf("%s", r.why)
	}
	if !r.complete {
		return fmt.Errorf("it is only declared")
	}
	if r.checking || r.laidOut {
		return nil
	}
	if r.tag == "union" {
		if !r.known {
			return fmt.Errorf("clang did not report its size")
		}
		r.laidOut = true
		return nil
	}
	r.checking = true
	defer func() { r.checking = false }()
	for _, f := range r.fields {
		if f.bits {
			continue // in a @bits unit, checked by bitUnits
		}
		if _, err := b.typ(f.typ, false); err != nil {
			r.why = fmt.Sprintf("field %s: %v", f.name, err)
			return fmt.Errorf("%s", r.why)
		}
		if r.asPacked && !b.packable(f.typ) {
			r.why = fmt.Sprintf("%s, and field %s is %s, which a @packed struct holds only at an address of its own alignment", r.packed, f.name, f.typ)
			return fmt.Errorf("%s", r.why)
		}
	}
	r.laidOut = true
	return nil
}

// packable reports whether a field of type t may lie at any address in
// a @c @packed struct: a number, a pointer, an enum, a packed struct,
// or an array of bytes or of packed structs (SYNTAX §16).
func (b *binder) packable(t *cType) bool {
	byteSized := func(t *cType) bool {
		for i := 0; i < 16 && t.kind == cTypedef; i++ {
			switch t.name {
			case "int8_t", "uint8_t", "bool":
				return true
			}
			td := b.typedefs[t.name]
			if td == nil {
				return false
			}
			t = td.typ
		}
		if t.kind == cBuiltin {
			switch t.name {
			case "char", "signed char", "unsigned char", "_Bool", "bool":
				return true
			}
		}
		if s := b.structOf(t); s != nil {
			r := b.records[s.tag+" "+s.name]
			return r != nil && r.asPacked
		}
		return false
	}
	if s := b.structOf(t); s != nil {
		return byteSized(t)
	}
	for i := 0; i < 16 && t.kind == cTypedef; i++ {
		if _, ok := ffiTypedefs[t.name]; ok {
			return true
		}
		td := b.typedefs[t.name]
		if td == nil {
			return false
		}
		t = td.typ
	}
	switch t.kind {
	case cBuiltin, cPointer:
		return true
	case cTag:
		return t.tag == "enum"
	case cArray:
		return byteSized(t.elem)
	}
	return false
}

// definition writes what a queued name is: a struct, an enum's type and
// constants, or a typedef.
func (b *binder) definition(key string) (string, int, error) {
	if name, ok := strings.CutPrefix(key, "enum "); ok {
		e := b.enums[name]
		return fmt.Sprintf("pub type %s = ffi.c_int\n%s", name, b.constants(e, name)), e.order, nil
	}
	if tag, name, ok := strings.Cut(key, " "); ok && (tag == "struct" || tag == "union") {
		r := b.records[key]
		if r == nil {
			return "", 0, fmt.Errorf("it is not declared")
		}
		if err := b.layout(r); err != nil {
			why := ""
			if r.why != "" {
				why = fmt.Sprintf("// Opaque here: %s. Use it through pointers.\n", r.why)
			}
			return fmt.Sprintf("%s@c %sstruct %s { }", why, b.pub(), name), r.order, nil
		}
		if r.tag == "union" {
			// Its bytes, at its alignment: it can be declared, passed and
			// held, and a member is read through a pointer to it.
			align := ""
			if r.align > 1 {
				align = fmt.Sprintf("@align(%d) ", r.align)
			}
			return fmt.Sprintf("// A union of C's: read a member through a pointer to it.\n@c %s@size(%d) %sstruct %s {\n    @offset(0) %sbytes: [%d]u8\n}", align, r.size, b.pub(), name, b.pub(), r.size), r.order, nil
		}
		var fs, units []string
		for i, f := range r.fields {
			if f.bits {
				// The unit of the bit-fields from this one, as a field
				// of a @bits struct named after the struct and it.
				if u := r.unitOf[i]; u >= 0 && r.units[u].fields[0] == i {
					un := r.units[u]
					typ := name + "_" + un.name
					units = append(units, b.unitDecl(r, un, typ))
					fs = append(fs, fmt.Sprintf("    @offset(%d) %s%s: %s", un.at/8, b.pub(), un.name, typ))
				}
				continue
			}
			t, err := b.typ(f.typ, false)
			if err != nil {
				return "", 0, err
			}
			at := ""
			if r.known {
				at = fmt.Sprintf("@offset(%d) ", r.offsets[i])
			}
			fs = append(fs, fmt.Sprintf("    %s%s%s: %s", at, b.pub(), safeName(f.name), t))
		}
		attrs := "@c "
		if r.asPacked {
			// C places every field at the next byte, as @packed does.
			attrs = "@c @packed "
		}
		if r.raise || r.align > 1 && b.holdsVector(r) {
			// A vector is its elements here, less aligned than C's.
			attrs += fmt.Sprintf("@align(%d) ", r.align)
		}
		if r.known {
			// The layout clang reports, asserted: a struct the compiler
			// would lay out otherwise is an error here, not a mismatch
			// found in the field.
			attrs += fmt.Sprintf("@size(%d) ", r.size)
		}
		if len(fs) == 0 {
			return fmt.Sprintf("%s%sstruct %s { }", attrs, b.pub(), name), r.order, nil
		}
		units = append(units, fmt.Sprintf("%s%sstruct %s {\n%s\n}", attrs, b.pub(), name, strings.Join(fs, "\n")))
		return strings.Join(units, "\n\n"), r.order, nil
	}
	td := b.typedefs[key]
	if td == nil {
		return "", 0, fmt.Errorf("it is not declared")
	}
	t, err := b.typ(td.typ, false)
	if err != nil {
		return "", 0, err
	}
	if t == "" {
		return "", 0, fmt.Errorf("it is void")
	}
	return fmt.Sprintf("pub type %s = %s", key, t), td.order, nil
}

func (b *binder) constants(e *enum, typ string) string {
	var lines []string
	for _, c := range e.consts {
		if !b.named(c.name) && !(e.name != "" && b.opts.Prefix != "" && b.named(e.name)) {
			continue
		}
		lines = append(lines, fmt.Sprintf("pub let %s: %s = %d", safeName(c.name), typ, c.value))
	}
	return strings.Join(lines, "\n")
}

func sortedEnums(m map[string]*enum) []*enum {
	var out []*enum
	for _, e := range m {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].order < out[j].order })
	return out
}

func sortedTypedefs(m map[string]*typedef) []*typedef {
	var out []*typedef
	for _, t := range m {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].order < out[j].order })
	return out
}

func sortedRecords(m map[string]*record) []*record {
	var out []*record
	for _, r := range m {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].order < out[j].order })
	return out
}

// pub is what a declaration is preceded by: "pub " when the binding is a
// package of its own, which its importer reaches through.
func (b *binder) pub() string {
	if b.opts.Export {
		return "pub "
	}
	return ""
}

// declName finds the names a written declaration takes.
var declName = regexp.MustCompile(`(?m)^(?:pub )?(?:let|type|extern "c" fn|@c (?:pub )?struct) ([A-Za-z_][A-Za-z0-9_]*)`)
