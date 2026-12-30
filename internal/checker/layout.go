package checker

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Layout and placement (docs/freestanding.md, step 4): @packed and
// @align(n) on a @c struct, @align(n) on a package-level value, and
// @section("name") and @export("name") on a function or a
// package-level value. What a page table, a descriptor table or a
// boot entry needs, and what a host's link script or C code names.

// maxAlign bounds @align: a 64 KiB translation granule is the largest
// alignment a table needs, and anything larger belongs in a link
// script.
const maxAlign = 64 << 10

// AttrString is the string literal an attribute takes, @section(".x")
// or @export("name"), and whether there is one.
func AttrString(attrs []*ast.Attr, name string) (string, bool) {
	for _, a := range attrs {
		if a.Name != name || len(a.Args) != 1 {
			continue
		}
		if lit, ok := a.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if s, err := strconv.Unquote(lit.Lit); err == nil {
				return s, true
			}
			return lit.Lit, true
		}
	}
	return "", false
}

// AttrAlign is the n of @align(n), or 0.
func AttrAlign(attrs []*ast.Attr) int64 {
	for _, a := range attrs {
		if a.Name != "align" || len(a.Args) != 1 {
			continue
		}
		if lit, ok := a.Args[0].(*ast.BasicLit); ok && lit.Kind == token.INT {
			if n, err := strconv.ParseInt(stripUnderscores(lit.Lit), 0, 64); err == nil {
				return n
			}
		}
	}
	return 0
}

func stripUnderscores(s string) string {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '_' {
			b = append(b, s[i])
		}
	}
	return string(b)
}

func attrOf(attrs []*ast.Attr, name string) *ast.Attr {
	for _, a := range attrs {
		if a.Name == name {
			return a
		}
	}
	return nil
}

// checkAlignArg checks the n of @align(n): a power of two written as
// an integer literal, at most maxAlign.
func (c *Checker) checkAlignArg(a *ast.Attr) int64 {
	n := AttrAlign([]*ast.Attr{a})
	if n == 0 {
		c.chapterf(chapterLayout, a.At, "@align takes an alignment in bytes, an integer literal: @align(4096)")
		return 0
	}
	if n&(n-1) != 0 || n > maxAlign {
		c.chapterf(chapterLayout, a.At, "@align(%d) is not an alignment: write a power of two from 1 to %d", n, maxAlign)
		return 0
	}
	return n
}

// checkNameArg checks the string of @section or @export: what an
// assembler takes for a name.
func (c *Checker) checkNameArg(a *ast.Attr, ident bool) (string, bool) {
	s, ok := AttrString([]*ast.Attr{a}, a.Name)
	if !ok {
		c.chapterf(chapterLayout, a.At, "@%s takes a name, as a string literal: @%s(%q)", a.Name, a.Name, map[bool]string{true: "kernel_main", false: ".text.boot"}[ident])
		return "", false
	}
	valid := s != ""
	for i := 0; i < len(s) && valid; i++ {
		b := s[i]
		switch {
		case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b == '_':
		case b >= '0' && b <= '9':
			valid = i > 0 || !ident
		case b == '.' || b == '$' || b == '-':
			valid = !ident
		default:
			valid = false
		}
	}
	if !valid {
		if ident {
			c.chapterf(chapterLayout, a.At, "@export(%q) is not a C name: write letters, digits and _, not starting with a digit", s)
		} else {
			c.chapterf(chapterLayout, a.At, "@section(%q) is not a section name: write letters, digits, '.', '_', '$' and '-'", s)
		}
		return "", false
	}
	if ident && (len(s) >= 2 && s[:2] == "dx" || s == "main") {
		c.chapterf(chapterLayout, a.At, "@export(%q) would take a name the runtime defines: names starting with dx and main are its own; choose another", s)
		return "", false
	}
	if ident && cKeywords[s] {
		// C's own words: the export's C face is no declaration at all
		// (int int(void)), and the C compiler's words would blame a
		// header (#2331).
		c.chapterf(chapterLayout, a.At, "@export(%q) would take a C keyword: %s names %s in C, and no symbol can be called so; choose another name (SPEC §9)", s, s, cKeywordWhat(s))
		return "", false
	}
	if ident && runtimeMacros[s] {
		// deox_core.h defines these as macros over the runtime's own
		// allocator, so the export's C face would not compile; and a
		// symbol of the name would be C's allocator for the program.
		c.chapterf(chapterLayout, a.At, "@export(%q) would take a name the runtime's headers define: the runtime's allocator, malloc, calloc, realloc and free, is C's for the whole program; choose another", s)
		return "", false
	}
	return s, true
}

// cKeywords are C's keywords, C11's and C23's: no C symbol can be
// named one (#2331).
var cKeywords = map[string]bool{}

func init() {
	for _, k := range strings.Fields(`auto break case char const continue default do double else enum extern
		float for goto if inline int long register restrict return short signed sizeof static struct
		switch typedef union unsigned void volatile while _Alignas _Alignof _Atomic _Bool _Complex
		_Generic _Imaginary _Noreturn _Static_assert _Thread_local alignas alignof bool constexpr false
		nullptr static_assert thread_local true typeof typeof_unqual _BitInt _Decimal32 _Decimal64 _Decimal128`) {
		cKeywords[k] = true
	}
}

// cKeywordWhat says what a C keyword is, for the refusal of an export
// so named.
func cKeywordWhat(k string) string {
	switch k {
	case "char", "double", "float", "int", "long", "short", "signed", "unsigned", "void", "bool", "_Bool", "_Complex", "_Imaginary", "_BitInt", "_Decimal32", "_Decimal64", "_Decimal128":
		return "a type"
	case "true", "false", "nullptr":
		return "a constant"
	}
	return "a keyword"
}

// runtimeMacros are the C names the runtime's headers define as
// macros, which the generated C of every unit sees (deox_core.h).
var runtimeMacros = map[string]bool{"malloc": true, "calloc": true, "realloc": true, "free": true}

// cExport is where a C symbol of an @export is written.
type cExport struct {
	file string
	at   token.Pos
}

// recordCExport notes a C symbol an @export defines, for
// checkExportsTakeNoExtern.
func (c *Checker) recordCExport(a *ast.Attr, name string) {
	if c.cExports == nil {
		c.cExports = map[string]cExport{}
	}
	if _, ok := c.cExports[name]; !ok {
		c.cExports[name] = cExport{c.file, a.At}
	}
}

// checkExportsTakeNoExtern refuses an @export whose C name is that of
// an extern "c" function a package of the program declares, std's
// included: the export's symbol would be the one the program's own
// calls reach, in every object linked with it (#2277). Run once every
// package is checked, whatever order they were loaded in.
func (c *Checker) checkExportsTakeNoExtern() {
	if len(c.cExports) == 0 {
		return
	}
	externs := map[string]string{}
	paths := make([]string, 0, len(c.pkgs))
	for path := range c.pkgs {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		p := c.pkgs[path]
		for _, fd := range p.funcs {
			d := fd.decl
			if d == nil || d.Extern != "c" || d.Body != nil || d.Asm != nil || d.Receiver != nil || d.Owner != nil {
				// A function written in assembly is the program's own
				// definition, not a call of C's.
				continue
			}
			if _, ok := externs[d.Name]; !ok {
				externs[d.Name] = p.Path
			}
		}
	}
	names := make([]string, 0, len(c.cExports))
	for name := range c.cExports {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		path, ok := externs[name]
		if !ok {
			continue
		}
		e := c.cExports[name]
		c.file = e.file
		c.chapterf(chapterLayout, e.at, "@export(%q): the program itself declares C's %s, extern in %s, and an export of that name would take it over for the whole program; choose another name (SPEC §9)", name, name, path)
	}
}

// checkExportName records an exported symbol, which the whole program
// shares one namespace for.
func (c *Checker) checkExportName(a *ast.Attr, name string) {
	if c.exports == nil {
		c.exports = map[string]token.Pos{}
	}
	if prev, ok := c.exports[name]; ok {
		c.chapterf(chapterLayout, a.At, "@export(%q) is also written at %s: a C symbol names one thing; rename one", name, prev)
		return
	}
	c.exports[name] = a.At
}

// checkStructLayout checks @packed and @align(n) on a struct once every
// type has its fields: both lay out a C struct, and a field of a packed
// one may lie at any address, so it is a number, a pointer or a value
// of alignment 1, which code reaches whole and never through a pointer
// (checkPackedAddr). Then @size(n) on the struct and @offset(n) on its
// fields are held to the layout (checkSizeOffset).
func (c *Checker) checkStructLayout(p *pkg, d *ast.StructDecl) {
	packed, align := attrOf(d.Attrs, "packed"), attrOf(d.Attrs, "align")
	n := c.namedOf(p, d.Name)
	if n == nil {
		return
	}
	st, ok := n.Underlying().(*types.Struct)
	if !ok {
		return
	}
	defer c.checkSizeOffset(d, n)
	if n.Wire != nil {
		return // resolveWire refused @packed and @align
	}
	c.checkByteOrderAttrs(d)
	if packed == nil && align == nil {
		return
	}
	if !hasAttr(d.Attrs, "c") {
		a := packed
		if a == nil {
			a = align
		}
		c.chapterf(chapterLayout, a.At, "@%s lays out a C struct: write @c @%s struct %s", a.Name, a.Name, d.Name)
		return
	}
	if packed != nil && len(packed.Args) > 0 {
		c.chapterf(chapterLayout, packed.At, "@packed takes nothing: every field is placed at the next byte; @align(n) raises the struct's own alignment")
	}
	if packed != nil {
		for i, f := range st.Fields {
			if !packedField(f.Type) {
				c.chapterf(chapterLayout, d.Fields[i].Type.Pos(), "field %s of the @packed struct %s is %s, which may lie at any address there and would be reached through a misaligned pointer: a field of a packed struct is a number, a bool, a raw pointer, or a @packed struct or an array of bytes", f.Name, d.Name, f.Type)
			}
		}
	}
	if align == nil {
		return
	}
	want := c.checkAlignArg(align)
	if want == 0 {
		return
	}
	if packed == nil {
		if nat := naturalAlign(n, c.cfg.Target.PointerBits(), c.cfg.Target.MaxScalarAlign()); want < nat {
			c.chapterf(chapterLayout, align.At, "@align(%d) is below the %d bytes %s needs, and @align only raises an alignment: write @align(%d) or more, or @packed to place the fields at any byte", want, nat, d.Name, nat)
			return
		}
	}
	n.Align = want
}

// attrInt is the n of @name(n), an integer literal, and whether there
// is one.
func attrInt(a *ast.Attr) (int64, bool) {
	if a == nil || len(a.Args) != 1 {
		return 0, false
	}
	lit, ok := a.Args[0].(*ast.BasicLit)
	if !ok || lit.Kind != token.INT {
		return 0, false
	}
	n, err := strconv.ParseInt(stripUnderscores(lit.Lit), 0, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// checkSizeOffset holds @size(n) on a @c struct and @offset(n) on its
// fields to the struct's C layout (docs/layout.md): both are
// assertions, which never move anything, and one that disagrees is an
// error that gives the real figures, so a struct written to match a
// format, a device or a C header is checked where it is declared. On
// any other struct they are refused: a struct without @c is laid out
// as the compiler likes.
func (c *Checker) checkSizeOffset(d *ast.StructDecl, n *types.Named) {
	size := attrOf(d.Attrs, "size")
	var offsets []*ast.Attr
	for _, f := range d.Fields {
		if a := attrOf(f.Attrs, "offset"); a != nil {
			offsets = append(offsets, a)
		}
	}
	if size == nil && len(offsets) == 0 {
		return
	}
	if bl := n.Bits; bl != nil {
		// A @bits struct is its integer.
		for _, a := range offsets {
			c.chapterf(chapterLayout, a.At, "@offset states a byte offset, and a field of a @bits struct is placed at a bit, after the fields before it; remove it")
		}
		bytes := int64(types.BitsBacking(bl.Backing) / 8)
		if want, ok := attrInt(size); size != nil && !ok {
			c.chapterf(chapterLayout, size.At, "@size takes a size in bytes, an integer literal: @size(%d)", bytes)
		} else if size != nil && want != bytes {
			c.chapterf(chapterLayout, size.At, "%s is %d bytes, its @bits(%s), and @size(%d) says %d; correct @size, or @bits", d.Name, bytes, bl.Backing, want, want)
		}
		return
	}
	if wl := n.Wire; wl != nil {
		c.checkWireSizeOffset(d, wl, size)
		return
	}
	if !hasAttr(d.Attrs, "c") {
		a := size
		if a == nil {
			a = offsets[0]
		}
		c.chapterf(chapterLayout, a.At, "@%s states the C layout of a @c struct, and %s has none: write @c @size(n) struct %s, or remove it", a.Name, d.Name, d.Name)
		return
	}
	lo, err := types.LayoutForABI(n, c.cfg.Target.PointerBits(), c.cfg.Target.MaxScalarAlign())
	if err != nil {
		c.chapterf(chapterLayout, d.At, "the layout of %s cannot be computed: %v", d.Name, err)
		return
	}
	figures := func() string {
		var parts []string
		for _, f := range lo.Fields {
			parts = append(parts, fmt.Sprintf("%s %d", strings.TrimPrefix(f.Name, "m_"), f.Off))
		}
		if len(parts) == 0 {
			return "it has no fields"
		}
		return "its fields are at " + strings.Join(parts, ", ")
	}
	if size != nil {
		if want, ok := attrInt(size); !ok {
			c.chapterf(chapterLayout, size.At, "@size takes a size in bytes, an integer literal: @size(%d)", lo.Size)
		} else if want != lo.Size {
			c.chapterf(chapterLayout, size.At, "%s is %d bytes as C lays it out, and @size(%d) says %d; %s: remove the field that does not belong, or correct @size", d.Name, lo.Size, want, want, figures())
		}
	}
	for i, f := range d.Fields {
		a := attrOf(f.Attrs, "offset")
		if a == nil || i >= len(lo.Fields) {
			continue
		}
		if want, ok := attrInt(a); !ok {
			c.chapterf(chapterLayout, a.At, "@offset takes an offset in bytes, an integer literal: @offset(%d)", lo.Fields[i].Off)
		} else if want != lo.Fields[i].Off {
			c.chapterf(chapterLayout, a.At, "field %s of %s is at byte %d as C lays it out, and @offset(%d) says %d; %s: correct @offset, or the fields before it", f.Name, d.Name, lo.Fields[i].Off, want, want, figures())
		}
	}
}

// packedField reports whether a value of type t may lie at any address
// in a packed struct: a scalar, which code reads and writes whole, or a
// value whose own alignment is 1.
func packedField(t types.Type) bool {
	switch x := types.Underlying(t).(type) {
	case *types.Basic:
		return x.IsNumeric() || x.Kind == types.Bool || x.Kind == types.Rune
	case *types.Ptr:
		return true
	case *types.Signature:
		return x.Extern != ""
	}
	return alignOne(t)
}

// alignOne reports whether t has alignment 1: a byte, a bool, a packed
// struct with no @align above 1, or an array of those.
func alignOne(t types.Type) bool {
	switch x := types.Underlying(t).(type) {
	case *types.Basic:
		return x.Kind == types.U8 || x.Kind == types.I8 || x.Kind == types.Bool
	case *types.Array:
		return alignOne(x.Elem)
	case *types.Struct:
		n, ok := t.(*types.Named)
		return ok && n.Origin().Attrs["packed"] && n.Origin().Align <= 1
	}
	return false
}

// naturalAlign is a struct's alignment as C lays it out for a target of
// ptrBits-wide pointers, before its own @align is applied; 1 where the
// layout cannot be computed, which asks nothing of @align.
func naturalAlign(t types.Type, ptrBits int, maxAlign int64) int64 {
	lo, err := types.LayoutForABI(t, ptrBits, maxAlign)
	if err != nil {
		return 1
	}
	return lo.Align
}

// checkSectionArg checks the name of a @section. The name is ELF's, as
// .text.boot: a Mach-O object names a section by its segment as well,
// __TEXT,__text, so a darwin target has none of these names and the
// placement is refused there (SPEC §9).
func (c *Checker) checkSectionArg(a *ast.Attr) {
	s, ok := c.checkNameArg(a, false)
	if ok && c.cfg.Target.Family() == "darwin" {
		c.chapterf(chapterLayout, a.At, "@section(%q) names an ELF section, and %s makes Mach-O objects, which name a section by its segment as well: @section is for ELF targets, so leave darwin out of this file's @build condition", s, c.cfg.Target)
	}
}

// checkFuncPlacement checks @section and @export on a function once its
// signature is known. An exported function is called by C under its
// name, so it is what a callback is: top-level, not generic, with C's
// representation throughout (SPEC §9).
func (c *Checker) checkFuncPlacement(fd *funcDecl) {
	d, f := fd.decl, fd.obj
	if a := attrOf(d.Attrs, "section"); a != nil {
		c.checkSectionArg(a)
	}
	a := attrOf(d.Attrs, "export")
	if a == nil {
		return
	}
	name, ok := c.checkNameArg(a, true)
	if !ok {
		return
	}
	switch {
	case d.Receiver != nil || d.Owner != nil:
		c.chapterf(chapterLayout, a.At, "@export names a top-level function for C, and %s is a method: export a function that calls it", d.Name)
		return
	case len(d.TypeParams) > 0:
		c.chapterf(chapterLayout, a.At, "@export names one function for C, and %s is generic: export a function that calls one instance of it", d.Name)
		return
	case f.Extern != "" || f.Builtin:
		c.chapterf(chapterLayout, a.At, "@export names a function written here, and %s is not: remove it", d.Name)
		return
	case hasAttr(d.Attrs, "test") || hasAttr(d.Attrs, "bench") || hasAttr(d.Attrs, "fuzz") || hasAttr(d.Attrs, "ct_test"):
		c.chapterf(chapterLayout, a.At, "@export names a function for C, and a test is the test runner's: remove it")
		return
	}
	if c.cfg.Target.IsWasm() && f.Sig != nil && jsCrosses(f.Sig) {
		c.checkJSExport(fd, a, name)
		return
	}
	if sig := f.Sig; sig != nil {
		for _, p := range sig.Params {
			if p.Mode == ast.Mut {
				c.chapterf(chapterLayout, a.At, "@export: parameter %s of %s is mut, and C passes by value: take a raw pointer, *mut T", p.Name, d.Name)
				return
			}
			c.refuseHalfInC(a.At, p.Type, "parameter "+p.Name)
			if !types.IsTrivial(p.Type) {
				c.chapterf(chapterLayout, a.At, "@export: parameter %s of %s is %s, which C cannot hold: a parameter has C's representation, a number, a raw pointer or a @c struct%s", p.Name, d.Name, p.Type, recursiveInC(p.Type))
				return
			}
		}
		if sig.Result != nil {
			c.refuseHalfInC(a.At, sig.Result, "the result")
		}
		if sig.Result != nil && (!types.IsTrivial(sig.Result) || sig.ResultBorrow) {
			c.chapterf(chapterLayout, a.At, "@export: %s returns %s, which C cannot hold: return a value with C's representation%s", d.Name, sig.Result, recursiveInC(sig.Result))
			return
		}
		// What a library's header declares: refused here in the
		// build's words, where the build alone refused it (#2391). A
		// program's exports are its own C's or assembly's.
		for _, p := range c.libraryParams(sig) {
			if err := SpeltInC(p.Type); err != nil {
				c.chapterf(chapterLayout, a.At, "@export(%q): parameter %s is %s, %v", name, p.Name, p.Type, err)
				return
			}
		}
		if sig.Result != nil && c.cfg.Library {
			if err := SpeltInC(sig.Result); err != nil {
				c.chapterf(chapterLayout, a.At, "@export(%q): the result is %s, %v", name, sig.Result, err)
				return
			}
		}
		c.exportCrossing(d, sig)
	}
	c.checkExportName(a, name)
	c.recordCExport(a, name)
}

// checkValuePlacement checks @align, @section and @export on a
// package-level value once its type is known. Each makes the value a
// symbol of its own in the object, so it is a value with C's
// representation, and an exported one is what C reads and writes under
// that name.
func (c *Checker) checkValuePlacement(vd *valueDecl) {
	d, v := vd.decl, vd.obj
	if a := attrOf(d.Attrs, "align"); a != nil {
		c.checkAlignArg(a)
	}
	if a := attrOf(d.Attrs, "section"); a != nil {
		c.checkSectionArg(a)
	}
	a := attrOf(d.Attrs, "export")
	if a != nil {
		if name, ok := c.checkNameArg(a, true); ok {
			c.checkExportName(a, name)
			c.recordCExport(a, name)
		}
	}
	if v.Type == nil || hasAttr(d.Attrs, "embed") {
		return
	}
	if a != nil {
		c.exportValueCrossing(a, d.Name, v.Type)
	}
	for _, name := range []string{"align", "section", "export"} {
		if a := attrOf(d.Attrs, name); a != nil && !types.IsTrivial(v.Type) {
			c.chapterf(chapterLayout, a.At, "@%s places %s in the object as C sees it, and %s has no C representation: a number, an array, a raw pointer or a @c struct", name, d.Name, v.Type)
			return
		}
	}
	// An exported value is declared in a library's header: a type it
	// cannot spell is refused here in the build's words (#2391). A
	// @section alone declares nothing, and may place an array, and a
	// program's exported value is its own C's or assembly's.
	if a != nil && c.cfg.Library {
		if name, ok := AttrString(d.Attrs, "export"); ok {
			if err := SpeltInC(v.Type); err != nil {
				c.chapterf(chapterLayout, a.At, "@export(%q) is %s, %v", name, v.Type, err)
			}
		}
	}
}

// libraryParams are sig's parameters whose C spelling a library's check
// asks for: all of them in a library, none in a program.
func (c *Checker) libraryParams(sig *types.Signature) []*types.Param {
	if !c.cfg.Library {
		return nil
	}
	return sig.Params
}

// NotSpeltInC ends the refusal of an export whose type a library's C
// header cannot spell; cgen's LibraryHeader says the same words.
const NotSpeltInC = "which a C header cannot spell: use a number, a bool, a raw pointer, an extern \"c\" fn or a @c struct"

// cSpeltBasics are the basic kinds a C header spells (cgen's basicC).
var cSpeltBasics = map[types.BasicKind]bool{
	types.Bool: true, types.Int: true, types.Uint: true, types.Size: true, types.Offset: true,
	types.I8: true, types.I16: true, types.I32: true, types.I64: true,
	types.U8: true, types.U16: true, types.U32: true, types.U64: true,
	types.F32: true, types.F64: true, types.Float: true, types.Rune: true,
	types.F16: true, types.BF16: true,
}

// cSpeltFFI are ffi's types a C header spells under C's names (cgen's
// cNames).
var cSpeltFFI = map[string]bool{
	"c_char": true, "c_uchar": true, "c_short": true, "c_ushort": true,
	"c_int": true, "c_uint": true, "c_long": true, "c_ulong": true,
	"c_longlong": true, "c_ulonglong": true, "c_float": true, "c_double": true,
	"c_size_t": true, "c_ssize_t": true, "c_void": true,
}

// SpeltInC is nil when a library's C header can spell t, which is what
// cgen's header spells: a number or a bool, ffi's C types, a raw pointer
// to one of those (not an arena's borrow), an extern "c" fn of them, a
// @c struct that is not generic whose fields are (arrays of) them, and
// a named type over a number or an extern "c" fn. Otherwise it is the
// build's words, a @c struct's field named first when it is the field
// that cannot be spelt.
func SpeltInC(t types.Type) error {
	return speltInC(t, map[*types.Named]bool{})
}

func speltInC(t types.Type, seen map[*types.Named]bool) error {
	switch x := t.(type) {
	case *types.Basic:
		if cSpeltBasics[x.Kind] {
			return nil
		}
	case *types.Ptr:
		if !x.Arena {
			return speltInC(x.Elem, seen)
		}
	case *types.Signature:
		if x.Extern == "" {
			break
		}
		if x.Result != nil {
			if err := speltInC(x.Result, seen); err != nil {
				return err
			}
		}
		for _, p := range x.Params {
			if err := speltInC(p.Type, seen); err != nil {
				return err
			}
		}
		return nil
	case *types.Named:
		if x.Obj.Pkg != nil && x.Obj.Pkg.Path == "ffi" && cSpeltFFI[x.Obj.Name()] {
			return nil
		}
		if x.Origin().Attrs["c"] && len(x.Args) == 0 {
			if seen[x] {
				return nil
			}
			seen[x] = true
			st, ok := x.Underlying().(*types.Struct)
			if !ok {
				break
			}
			for _, f := range st.Fields {
				ft := f.Type
				for {
					a, ok := ft.(*types.Array)
					if !ok {
						break
					}
					ft = a.Elem
				}
				if err := speltInC(ft, seen); err != nil {
					return fmt.Errorf("its field %s is %s, %v", f.Name, f.Type, err)
				}
			}
			return nil
		}
		if u, ok := x.Underlying().(*types.Basic); ok {
			return speltInC(u, seen)
		}
		if u, ok := x.Underlying().(*types.Signature); ok && u.Extern != "" {
			return speltInC(u, seen)
		}
	}
	return errors.New(NotSpeltInC)
}

// placedDecl says whether a package-level value is one @export or
// @section places in the object, as its initialiser's value.
func placedDecl(vd *ast.ValueDecl) bool {
	return (hasAttr(vd.Attrs, "export") || hasAttr(vd.Attrs, "section")) && !hasAttr(vd.Attrs, "embed")
}

// checkPlacedConstant refuses a value @export or @section places in the
// object when the evaluator could not compute its initialiser (err): the
// object holds the value before any code runs, so the backends lay it
// out as data, from the evaluator's value (Info.Values) or their own
// reading of a constant, and refused it there alone, after deox check
// had accepted it (#2271). The words are the build's. A trap is refused
// whatever the form, as neither backend holds what traps; another
// failure, a form the evaluator does not hold (a function, an enum
// variant), is refused only where the backends' own reading
// (placedConst) does not take it either.
func (c *Checker) checkPlacedConstant(vd *ast.ValueDecl, v *types.Var, err *EvalError) {
	if v.Type == nil {
		return
	}
	trapped := err != nil && err.Kind == EvalTrap
	if placedHeld(v.Type, true) && !trapped && c.placedConst(vd.Value, map[*types.Var]bool{}) {
		return
	}
	why := ""
	if trapped {
		why = "; its evaluation traps: " + err.Msg
	}
	c.chapterf(chapterLayout, vd.Value.Pos(), "%s is placed for its host with @export or @section, so its value must be in the object before any code runs, and it is not a constant: write a literal, and set the rest from code%s", vd.Name, why)
}

// placedHeld says whether the backends hold a placed value of type t as
// data at all: a number, a bool or a rune, named or not, or an array or
// a struct of them, whose elements and fields may also be C functions.
// An enum or a raw pointer they never hold, nor a C function on its own
// (top): such a value is refused whatever its initialiser, as the build
// refuses it.
func placedHeld(t types.Type, top bool) bool {
	switch u := types.Underlying(t).(type) {
	case *types.Basic:
		return u.Kind != types.String
	case *types.Array:
		return placedHeld(u.Elem, false)
	case *types.Struct:
		for _, f := range u.Fields {
			if !placedHeld(f.Type, false) {
				return false
			}
		}
		return true
	case *types.Signature:
		return !top
	}
	return false
}

// placedConst says whether e is a form the backends hold as data
// without the evaluator: a literal, a constant the checker folded
// (Consts) or converted (Literals), a unary operation, a binary one as
// the backends fold it (integer arithmetic, bitwise, shifts), a
// conversion or a reference to a package-level let of one, an array or
// struct literal of them, a function or an enum variant.
func (c *Checker) placedConst(e ast.Expr, seen map[*types.Var]bool) bool {
	e = unparenExpr(e)
	if c.info.Consts[e] != nil || c.info.Values[e] != nil {
		return true
	}
	if l := c.info.Literals[e]; l != nil {
		return l.Value != nil
	}
	switch x := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.UnaryExpr:
		return c.placedConst(x.X, seen)
	case *ast.BinaryExpr:
		// As the backends' constBinary folds: integer arithmetic, the
		// bitwise operators and the shifts, on at most 64 bits. A
		// comparison, a float operation or a wider integer is data only
		// when the checker folded it (Consts, above) or the evaluator
		// computed it (#2282, gpu's review).
		b, ok := types.Underlying(c.info.Types[x]).(*types.Basic)
		if !ok || !b.IsInteger() || b.Kind == types.I128 || b.Kind == types.U128 {
			return false
		}
		switch x.Op {
		case token.ADD, token.SUB, token.MUL, token.QUO, token.REM, token.AND, token.OR, token.XOR, token.SHL, token.SHR:
		default:
			return false
		}
		return c.placedConst(x.X, seen) && c.placedConst(x.Y, seen)
	case *ast.Ident:
		if c.info.Variants[x] != nil || c.info.FuncRefs[x] != nil {
			return true
		}
		if v, ok := c.info.Uses[x].(*types.Var); ok {
			return c.constLet(v, seen)
		}
	case *ast.SelectorExpr:
		if c.info.Variants[x] != nil || c.info.FuncRefs[x] != nil {
			return true
		}
		if sel := c.info.Selections[x]; sel != nil {
			switch sel.Kind {
			case SelConst:
				return true
			case SelPkgMember:
				if v, ok := sel.Obj.(*types.Var); ok {
					return c.constLet(v, seen)
				}
			}
		}
	case *ast.CallExpr:
		ci := c.info.Calls[x]
		if ci != nil && ci.Kind == CallConversion && len(ci.Args) == 1 {
			return c.placedConst(ci.Args[0], seen)
		}
		if ci != nil && ci.Kind == CallVariant {
			for _, a := range ci.Args {
				if !c.placedConst(a, seen) {
					return false
				}
			}
			return true
		}
	case *ast.ArrayLit:
		for _, el := range x.Elems {
			if !c.placedConst(el, seen) {
				return false
			}
		}
		return true
	case *ast.StructLit:
		if x.Fill != nil {
			return false
		}
		for _, f := range x.Fields {
			if !c.placedConst(f.Value, seen) {
				return false
			}
		}
		return true
	}
	return false
}

// constLet says whether v is a package-level let, not a let mut, whose
// initialiser is a constant (placedConst).
func (c *Checker) constLet(v *types.Var, seen map[*types.Var]bool) bool {
	if v.Mutable || seen[v] || v.Pkg == nil {
		return false
	}
	seen[v] = true
	for _, d := range c.info.Decls[v.Pkg] {
		if vd, ok := d.Decl.(*ast.ValueDecl); ok && d.Var == v {
			return vd.Value != nil && !vd.Mutable && c.placedConst(vd.Value, seen)
		}
	}
	return false
}

// checkPackedAddr refuses &x.f where f is a field of a @packed struct
// whose type needs more than one byte's alignment: the pointer would be
// misaligned, which C and LLVM both take to be undefined.
func (c *Checker) checkPackedAddr(e ast.Expr, at token.Pos) {
	sel, ok := unparenExpr(e).(*ast.SelectorExpr)
	if !ok {
		return
	}
	s := c.info.Selections[sel]
	if s == nil || s.Kind != SelField || s.Field == nil {
		return
	}
	rt := s.Recv
	for {
		switch x := rt.(type) {
		case *types.Ref:
			rt = x.Elem
			continue
		case *types.Ptr:
			rt = x.Elem
			continue
		}
		break
	}
	n, ok := rt.(*types.Named)
	if !ok || !n.Origin().Attrs["packed"] || alignOne(s.Field.Type) {
		return
	}
	c.chapterf(chapterLayout, at, "%s is a field of the @packed struct %s and may lie at any address: a pointer to it would be misaligned. Copy it out, let v = %s, and store it back", exprString(sel), n, exprString(sel))
}
