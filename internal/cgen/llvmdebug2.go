package cgen

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/types"
)

// The second and third stages of the LLVM backend's debug information:
// variables and their types (stage one, lines, is llvmdebug.go).
//
// A variable is described where the backend creates it (dbgVar), with a
// DILocalVariable and an llvm.dbg.declare on the memory that holds it:
// a plain alloca, a slot of the frame (the frame's alloca and an
// offset), or, for what the function only has a pointer to (a
// parameter passed by address, a capture, a binding into a matched
// value), an alloca the pointer is spilled to, read through. The
// declare is the intrinsic call, which is what LLVM 18 reads; LLVM 19
// and later print debug records (#dbg_declare) and still read the
// intrinsic form, converting it as the module is parsed.
//
// The names are the C backend's: a parameter is p_ and its name, a
// local its name and a number in order of declaration. The debugger
// scripts (internal/debugger) turn those into source names, hide
// temporaries and pick the innermost of two locals with one name; they
// are the same scripts for both backends, unchanged. Variables are
// scoped to lexical blocks, one for each scope of the source that
// declares something, so that the innermost is what a debugger finds.
//
// A type is described by name only. The C unit of an LLVM build
// defines every type the IR lays out, under the same name
// (_Static_assert holds the two layouts together), and the C compiler
// describes it in full; the IR says `typedef dxt_Point` of a `struct
// dxt_Point` that is a declaration, and the debugger completes it from
// the C unit's description. So the fields, the variants and the
// pretty-printers of a type are those of the C backend by
// construction, not by a second description kept in step. The C unit
// names each such type in a function nothing calls (dbgKeepTypes), so
// that its description is written even when no C code uses the type.

// llDebugVars is what a function's debug state adds for its variables.
type llDebugVars struct {
	blocks map[*llScope]int // the DILexicalBlock of each scope that has one
	nparam int              // parameters described so far
	nlocal int              // locals described so far
	nspill int              // pointers spilled so far
}

var (
	llEntryAlloca = regexp.MustCompile(`^alloca `)
	llEntrySlot   = regexp.MustCompile(`^getelementptr inbounds i8, ptr %frame, i64 ([0-9]+)$`)
)

// entryDef is how the entry block defines name: "" when it does not.
func (l *llGen) entryDef(name string) string {
	entry := l.fn.entry.String()
	marker := "\t" + name + " = "
	at := strings.LastIndex(entry, marker)
	if at < 0 {
		return ""
	}
	rest := entry[at+len(marker):]
	if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
		rest = rest[:nl]
	}
	return rest
}

// dbgScope is the debug scope of the innermost source scope: its
// lexical block when it has one, else the nearest enclosing one's, else
// the subprogram.
func (l *llGen) dbgScope(st *llDebugFn) int {
	for i := len(l.fn.scopes) - 1; i >= 1; i-- {
		if id, ok := st.vars.blocks[l.fn.scopes[i]]; ok {
			return id
		}
	}
	return st.sp
}

// dbgBlock gives the innermost source scope a lexical block, for a
// variable declared in it. The function's own scope is the subprogram.
func (l *llGen) dbgBlock(st *llDebugFn) int {
	if len(l.fn.scopes) < 2 {
		return st.sp
	}
	top := l.fn.scopes[len(l.fn.scopes)-1]
	if id, ok := st.vars.blocks[top]; ok {
		return id
	}
	parent := st.sp
	for i := len(l.fn.scopes) - 2; i >= 1; i-- {
		if id, ok := st.vars.blocks[l.fn.scopes[i]]; ok {
			parent = id
			break
		}
	}
	line := st.pos.Line
	if line <= 0 {
		line = st.line
	}
	id := l.dbg.node(fmt.Sprintf("distinct !DILexicalBlock(scope: !%d, file: !%d, line: %d)", parent, l.dbg.file(st.file), line))
	if st.vars.blocks == nil {
		st.vars.blocks = map[*llScope]int{}
	}
	st.vars.blocks[top] = id
	return id
}

// dbgVar describes the variable v, which the function keeps at lv.ptr,
// to the debugger. param says it is a parameter of the function.
func (l *llGen) dbgVar(v *types.Var, lv *llVar, param bool) {
	if l.dbg == nil || v == nil || lv == nil || lv.ptr == "" || v.Name() == "" || v.Name() == "_" {
		return
	}
	st := l.dbgState()
	if st == nil {
		return
	}
	d := l.dbg
	line := v.Pos().Line
	if line <= 0 {
		line = st.pos.Line
	}
	if line <= 0 {
		line = st.line
	}
	ty := l.dbgType(lv.t)
	file := d.file(st.file)
	var node int
	if param {
		st.vars.nparam++
		node = d.node(fmt.Sprintf("!DILocalVariable(name: %s, arg: %d, scope: !%d, file: !%d, line: %d, type: !%d)",
			llString("p_"+sanitize(v.Name())), st.vars.nparam, st.sp, file, line, ty))
	} else {
		st.vars.nlocal++
		node = d.node(fmt.Sprintf("!DILocalVariable(name: %s, scope: !%d, file: !%d, line: %d, type: !%d)",
			llString(fmt.Sprintf("%s_%d", sanitize(v.Name()), st.vars.nlocal)), l.dbgBlock(st), file, line, ty))
	}
	// Where it is: the memory itself when the entry block reserved it,
	// else through a spill of the pointer the function holds.
	addr, expr := lv.ptr, "!DIExpression()"
	def := l.entryDef(lv.ptr)
	switch {
	case llEntryAlloca.MatchString(def):
	case llEntrySlot.MatchString(def):
		addr = "%frame"
		expr = fmt.Sprintf("!DIExpression(DW_OP_plus_uconst, %s)", llEntrySlot.FindStringSubmatch(def)[1])
	default:
		st.vars.nspill++
		addr = fmt.Sprintf("%%dbg.%d", st.vars.nspill)
		fmt.Fprintf(&l.fn.entry, "\t%s = alloca ptr, align 8\n", addr)
		fmt.Fprintf(&l.fn.body, "\tstore ptr %s, ptr %s\n", lv.ptr, addr)
		expr = "!DIExpression(DW_OP_deref)"
	}
	d.declares = true
	// The declare carries the location of the statement it is in, in
	// the variable's scope: LLVM asks that both be in one subprogram.
	fmt.Fprintf(&l.fn.body, "\tcall void @llvm.dbg.declare(metadata ptr %s, metadata !%d, metadata %s)%s\n", addr, node, expr, l.dbgSuffix("call"))
}

// dbgNamed is the description of the C type name c: a typedef of that
// name over base.
func (d *llDebug) dbgNamed(c string, base int) int {
	if id, ok := d.types[c]; ok {
		return id
	}
	id := d.node(fmt.Sprintf("!DIDerivedType(tag: DW_TAG_typedef, name: %s, baseType: !%d)", llString(c), base))
	d.types[c] = id
	return id
}

// dbgStruct is the struct c as a declaration: the C unit defines it.
func (d *llDebug) dbgStruct(c string) int {
	key := "struct " + c
	if id, ok := d.types[key]; ok {
		return id
	}
	id := d.node(fmt.Sprintf("!DICompositeType(tag: DW_TAG_structure_type, name: %s, flags: DIFlagFwdDecl)", llString(c)))
	d.types[key] = id
	d.kept[c] = true
	return id
}

func (d *llDebug) dbgPointer(base int, bits int) int {
	key := fmt.Sprintf("ptr %d", base)
	if id, ok := d.types[key]; ok {
		return id
	}
	text := fmt.Sprintf("!DIDerivedType(tag: DW_TAG_pointer_type, baseType: !%d, size: %d)", base, bits)
	if base < 0 {
		text = fmt.Sprintf("!DIDerivedType(tag: DW_TAG_pointer_type, baseType: null, size: %d)", bits)
	}
	id := d.node(text)
	d.types[key] = id
	return id
}

// llBasicDebug is how each basic type is encoded: its size in bits and
// its DWARF encoding, as the C type behind its dx_ name has them.
var llBasicDebug = map[string][2]string{
	"int": {"64", "DW_ATE_signed"}, "i64": {"64", "DW_ATE_signed"}, "offset": {"64", "DW_ATE_signed"},
	"uint": {"64", "DW_ATE_unsigned"}, "u64": {"64", "DW_ATE_unsigned"}, "size": {"64", "DW_ATE_unsigned"},
	"i8": {"8", "DW_ATE_signed_char"}, "i16": {"16", "DW_ATE_signed"}, "i32": {"32", "DW_ATE_signed"}, "i128": {"128", "DW_ATE_signed"},
	"u8": {"8", "DW_ATE_unsigned_char"}, "u16": {"16", "DW_ATE_unsigned"}, "u32": {"32", "DW_ATE_unsigned"}, "u128": {"128", "DW_ATE_unsigned"},
	"f32": {"32", "DW_ATE_float"}, "f64": {"64", "DW_ATE_float"},
	// A 16-bit float is a struct of its bits in C; to a debugger both
	// are the 16-bit float DWARF has, which reads a bf16 as an f16
	// (docs/f16.md, step 4).
	"f16": {"16", "DW_ATE_float"}, "bf16": {"16", "DW_ATE_float"},
	"bool": {"8", "DW_ATE_boolean"}, "rune": {"32", "DW_ATE_unsigned"},
}

// dbgType is the description of t, under the name the C unit gives it.
func (l *llGen) dbgType(t types.Type) int {
	d := l.dbg
	bits := l.g.info.Target.Resolve().PointerBits()
	c := l.g.cType(t)
	if id, ok := d.types[c]; ok {
		return id
	}
	switch x := t.(type) {
	case *types.Basic:
		if x.IsUntyped() {
			return l.dbgType(types.Default(x))
		}
		if len(x.Unit) > 0 && c != "dx_"+x.Name {
			// f64[m/s]: the typedef the C unit declares (unitTypedef).
			return d.dbgNamed(c, l.dbgType(types.WithUnit(x, nil)))
		}
		if enc, ok := llBasicDebug[x.Name]; ok && c == "dx_"+x.Name {
			base := d.node(fmt.Sprintf("!DIBasicType(name: %s, size: %s, encoding: %s)", llString(x.Name), enc[0], enc[1]))
			return d.dbgNamed(c, base)
		}
	case *types.Ptr:
		if c == "void *" {
			return d.dbgPointer(-1, bits)
		}
		return d.dbgPointer(l.dbgType(x.Elem), bits)
	case *types.Ref, *types.Weak, *types.Chan:
		// A handle is a pointer to its box, a channel to the runtime's.
		return d.dbgPointer(d.dbgStruct(strings.TrimSuffix(c, " *")), bits)
	case *types.Signature:
		if x.Extern != "" {
			// A C function pointer.
			return d.dbgNamed(c, d.dbgPointer(d.subTy, bits))
		}
	case *types.Named:
		if b, ok := x.Underlying().(*types.Basic); ok {
			return d.dbgNamed(c, l.dbgType(b))
		}
		if u := renamed(x); u != nil {
			return d.dbgNamed(c, l.dbgType(u))
		}
	}
	if strings.HasSuffix(c, " *") {
		return d.dbgPointer(d.dbgStruct(strings.TrimSuffix(c, " *")), bits)
	}
	if !llCIdent.MatchString(c) {
		// Nothing with a name to refer to (void): an untyped byte.
		return d.dbgNamed("dx_u8", d.node(`!DIBasicType(name: "u8", size: 8, encoding: DW_ATE_unsigned_char)`))
	}
	// An Option that is the nullable handle is a name for the handle.
	if pt, ok := l.g.optNiche(t); ok {
		return d.dbgNamed(c, l.dbgType(pt))
	}
	return d.dbgNamed(c, d.dbgStruct(c))
}

var llCIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// dbgKeepTypes is what the C unit of a debug build adds so that the C
// compiler describes every type the IR refers to by name: a function
// nothing calls, with a local of each. A compiler leaves out of the
// debug information a type no code uses, and the IR's declaration of
// it would then have nothing to be completed from.
func (l *llGen) dbgKeepTypes() string {
	if l.dbg == nil || len(l.dbg.kept) == 0 {
		return ""
	}
	var names []string
	for name := range l.dbg.kept {
		// The runtime's own types are described by the runtime's unit.
		if strings.HasPrefix(name, "dxt_") {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	var sb strings.Builder
	sb.WriteString("\n/* the types the IR names in its debug information (llvmdebug2.go) */\n")
	sb.WriteString("__attribute__((used, cold)) static void dx_debug_types_(void) {\n")
	for i, name := range names {
		fmt.Fprintf(&sb, "\t%s t%d; (void)sizeof t%d;\n", name, i, i)
	}
	sb.WriteString("}\n")
	return sb.String()
}

// dbgEndPrologue ends the function's prologue before its first
// statement: one store, on the line of the `fn`, to a byte nothing
// reads. It is the first instruction of the function with a line, so
// it is where a debugger puts a breakpoint on the function: after the
// stack check, and after the parameters are where their descriptions
// say, on the line the C backend stops at too.
func (l *llGen) dbgEndPrologue(st *llDebugFn) {
	st.prologue = false
	saved := st.pos
	st.pos.Line = st.line
	fmt.Fprintf(&l.fn.entry, "\t%%dbg.at = alloca i8, align 1\n")
	fmt.Fprintf(&l.fn.body, "\tstore volatile i8 0, ptr %%dbg.at%s\n", l.dbgSuffix("store"))
	st.pos = saved
}
