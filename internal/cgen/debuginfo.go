package cgen

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/types"
)

// A debug build (deox build -g) says, beside the debug information the
// C compiler writes, what that information cannot: which source type a C
// type is, the variants a tag stands for and the names of their fields,
// the source name of each function, and the type behind each method
// table. It is a JSON text per unit in a section of its own
// (DebugSection), which the debugger scripts of internal/debugger read
// from the executable. Nothing reads it at run time and a release build
// has none.

// DebugSection is the ELF section the description goes in; DebugSegment
// is its Mach-O spelling.
const (
	DebugSection = ".deox_debug"
	DebugSegment = "__DATA,__deox_dbg"
)

// debugBegin and debugEnd are the lines around what debugData writes.
const (
	debugBegin = "/* what a debugger is told about this unit (internal/debugger) */"
	debugEnd   = "/* end of what a debugger is told */"
)

// debugType describes one C type name.
type debugType struct {
	// Name is the type as the source writes it: Option[string], time.Date.
	Name string `json:"n"`
	// Kind is struct, enum, tuple, array, slice, fn, iface, opaque (a
	// builtin with a layout of the runtime's: List, Map, strbuf), named (a
	// name for another type's layout), niche (an Option that is the
	// nullable handle) or unit (a number with a unit, Elem the number).
	Kind string `json:"k"`
	// Fields are a struct's, as C name and source name.
	Fields [][2]string `json:"f,omitempty"`
	// Variants are an enum's, in tag order.
	Variants []debugVariant `json:"v,omitempty"`
	// Elem is what a named or niche type stands for, when that is not a
	// C type with a description of its own: "ref mut Node".
	Elem string `json:"e,omitempty"`
}

// debugVariant is one variant: its name and its payload's fields, as C
// name and source name, the latter empty for a positional one.
type debugVariant struct {
	Name   string      `json:"n"`
	Fields [][2]string `json:"f,omitempty"`
}

// debugVtable says what a method table is of.
type debugVtable struct {
	Iface string `json:"i"`
	Type  string `json:"t"`
	// Box is the C struct of the box the interface value points at.
	Box string `json:"b"`
}

// debugFunc is a function's source name and its receiver's, when it has
// one: C calls every receiver self.
type debugFunc struct {
	Name string `json:"n"`
	Recv string `json:"r,omitempty"`
}

// debugUnit is the description of one translation unit.
type debugUnit struct {
	Types   map[string]debugType   `json:"types"`
	Funcs   map[string]debugFunc   `json:"funcs"`
	Vtables map[string]debugVtable `json:"vtables,omitempty"`
}

// debugState is what a debug build collects while it generates.
type debugState struct {
	types   map[string]types.Type // by C name
	vtables map[string]debugVtable
}

// debugNote records that C type name stands for t.
func (g *Gen) debugNote(name string, t types.Type) {
	if !g.debug {
		return
	}
	if g.dbg == nil {
		g.dbg = &debugState{types: map[string]types.Type{}, vtables: map[string]debugVtable{}}
	}
	g.dbg.types[name] = t
}

// unitTypedef is the C name of a number with a unit in a debug build: a
// typedef of the number, dxu_f64_m_per_s, which the description names
// f64[m/s] so that a debugger shows the unit (docs/units.md). It is the
// number to C, and a build without -g spells it dx_f64: units are
// erased from the code either way.
func (g *Gen) unitTypedef(b *types.Basic) string {
	name := "dxu_" + b.Name + "_" + unitC(b.Unit.String())
	if g.dbg == nil || g.dbg.types[name] == nil {
		fmt.Fprintf(&g.pre, "typedef dx_%s %s;\n", b.Name, name)
		g.debugNote(name, b)
	}
	return name
}

// unitC spells a unit's text as part of a C identifier: kg*m/s**2 is
// kg_m_per_s_2 and si.m is si_m.
func unitC(u string) string {
	return strings.NewReplacer("**", "_", "*", "_", "/", "_per_", ".", "_", "-", "neg").Replace(u)
}

// debugVtable records the method table of concrete for iface.
func (g *Gen) debugVtable(name string, iface *types.Named, concrete types.Type, box string) {
	if !g.debug {
		return
	}
	if g.dbg == nil {
		g.dbg = &debugState{types: map[string]types.Type{}, vtables: map[string]debugVtable{}}
	}
	g.dbg.vtables[name] = debugVtable{Iface: types.LongString(iface), Type: types.LongString(concrete), Box: box}
}

// debugScope marks, in the C block where a frame local is declared, that
// it is in scope there: the local itself is a field of the function's
// frame struct, which has no scopes. The marker is an empty array, so it
// takes no room; its name is the local's with _in_ after it.
func (g *Gen) debugScope(base string) {
	if g.debug {
		g.w("char %s_in_[0];", base)
	}
}

// debugSourceName is a function's name as the source and a panic trace
// say it: package.name or package.Type.name, with the type arguments of
// an instance of a generic one.
func debugSourceName(inst *fnInst) string {
	fn := inst.fn
	s := "main"
	if fn.Pkg != nil && !fn.Pkg.IsMain {
		s = fn.Pkg.Path
	}
	switch {
	case fn.Recv != nil:
		s += "." + fn.Recv.Obj.Name()
	case fn.Sig != nil && fn.Sig.Recv != nil:
		s += "." + types.LongString(fn.Sig.Recv.Type)
	}
	s += "." + fn.Name()
	if len(inst.binds) > 0 {
		var keys []*types.TypeParam
		for tp := range inst.binds {
			keys = append(keys, tp)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].Index != keys[j].Index {
				return keys[i].Index < keys[j].Index
			}
			if keys[i].Name != keys[j].Name {
				return keys[i].Name < keys[j].Name
			}
			// Tied, as a method's T and its receiver's: by the binding.
			return types.LongString(inst.binds[keys[i]]) < types.LongString(inst.binds[keys[j]])
		})
		var parts []string
		for _, tp := range keys {
			parts = append(parts, types.LongString(inst.binds[tp]))
		}
		s += "[" + strings.Join(parts, ", ") + "]"
	}
	return s
}

// debugDescribe is the description of the C type name of t.
func (g *Gen) debugDescribe(t types.Type) debugType {
	d := debugType{Name: types.LongString(t)}
	if pt, ok := g.optNiche(t); ok {
		d.Kind, d.Elem = "niche", types.LongString(pt)
		return d
	}
	switch x := t.(type) {
	case *types.Basic:
		// A number with a unit: the unit, and the number it is to C.
		d.Kind, d.Elem = "unit", types.LongString(types.WithUnit(x, nil))
	case *types.Tuple:
		d.Kind = "tuple"
	case *types.Signature:
		d.Kind = "fn"
	case *types.Slice:
		d.Kind = "slice"
	case *types.Array:
		d.Kind = "array"
	case *types.Named:
		switch u := x.Underlying().(type) {
		case *types.Struct:
			d.Kind = "struct"
			for _, f := range u.Fields {
				d.Fields = append(d.Fields, [2]string{fieldC(f.Name), f.Name})
			}
		case *types.Enum:
			d.Kind = "enum"
			for _, v := range u.Variants {
				dv := debugVariant{Name: v.Name}
				for i, f := range v.Fields {
					dv.Fields = append(dv.Fields, [2]string{fieldName(f, i), f.Name})
				}
				d.Variants = append(d.Variants, dv)
			}
		case *types.Interface:
			d.Kind = "iface"
		case *types.Opaque:
			d.Kind = "opaque"
			d.Elem = x.Obj.Name()
		default:
			d.Kind = "named"
			if u != nil {
				d.Elem = types.LongString(u)
			}
		}
	default:
		d.Kind = "named"
	}
	return d
}

// debugData is what a debug build adds at the end of a unit, "" outside
// one: the unit's description, as the C that puts it in its section, and
// for every function with external linkage a second symbol that is its
// source name, so that a debugger takes `break main.parse`. The symbol
// is weak because nothing but a debugger looks for it, and it has no
// type, so that what reads the symbol table for functions, the panic
// trace's symboliser first, still finds one name at each address.
func (g *Gen) debugData() string {
	if !g.debug {
		return ""
	}
	u := debugUnit{Types: map[string]debugType{}, Funcs: map[string]debugFunc{}}
	if g.dbg != nil {
		for name, t := range g.dbg.types {
			u.Types[name] = g.debugDescribe(t)
		}
		if len(g.dbg.vtables) > 0 {
			u.Vtables = g.dbg.vtables
		}
	}
	var aliases []string
	for _, inst := range g.fnInsts {
		if inst.fn == nil || inst.fn.Builtin || inst.fn.Extern != "" {
			continue
		}
		df := debugFunc{Name: debugSourceName(inst)}
		if d := inst.fn.Decl; d != nil && d.Receiver != nil {
			if v := g.info.Defs[d.Receiver]; v != nil {
				df.Recv = v.Name()
			}
		}
		u.Funcs[inst.name] = df
		if thunk, ok := g.plainThunks[inst]; ok {
			u.Funcs[thunk] = df
		}
		// A plain function of this unit, external or, in the main
		// package, static under its external name (staticFuncs).
		named := inst.external || g.statics[inst.fn]
		if named && inst.fn.Pkg == g.pkg && inst.fn.Decl != nil && inst.fn.Decl.Body != nil {
			if q := `\"` + df.Name + `\"`; asmName(df.Name) {
				aliases = append(aliases, fmt.Sprintf("__asm__(\".weak %s\\n.set %s, %s\\n.type %s, %%notype\\n\");\n", q, q, inst.name, q))
			}
		}
	}
	sort.Strings(aliases)
	// Maps are written with their keys sorted, so the text is the same
	// for the same program.
	text, err := json.Marshal(u)
	if err != nil {
		g.errorf("internal: debug description: %v", err)
		return ""
	}
	var sb strings.Builder
	sb.WriteString(debugBegin + "\n")
	fmt.Fprintf(&sb, "#if defined(__ELF__)\n__attribute__((section(%s), used))\n#elif defined(__APPLE__)\n__attribute__((section(%s), used))\n#endif\n",
		cString(DebugSection), cString(DebugSegment))
	fmt.Fprintf(&sb, "static const char dx_debug_info_[] = %s;\n", cChunks(string(text)))
	if len(aliases) > 0 {
		sb.WriteString("#if defined(__ELF__)\n")
		for _, a := range aliases {
			sb.WriteString(a)
		}
		sb.WriteString("#endif\n")
	}
	sb.WriteString(debugEnd + "\n")
	return sb.String()
}

// cChunks writes s as adjacent C string literals of a moderate length:
// one literal of a megabyte is more than a compiler has to accept.
func cChunks(s string) string {
	const chunk = 2000
	var sb strings.Builder
	for len(s) > chunk {
		sb.WriteString(cString(s[:chunk]))
		sb.WriteString("\n\t")
		s = s[chunk:]
	}
	sb.WriteString(cString(s))
	return sb.String()
}

// asmName reports whether s can stand between quotes as a symbol name in
// assembly: the letters of a package path and of identifiers.
func asmName(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '/' || c == '-') {
			return false
		}
	}
	return s != ""
}
