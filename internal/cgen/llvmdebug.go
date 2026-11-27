package cgen

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/checker"
	"github.com/poolpOrg/aljunalang/internal/token"
)

// Debug information from the LLVM backend (aljuna build -g
// -backend=llvm, SPEC §10). The IR carries DWARF metadata of its own:
// a compile unit, a file per source file, a subprogram per function
// with the source name for a name (main.parse, <closure 3>) and the IR
// symbol for a linkage name, and a location on every instruction, the
// line of the statement it was emitted for. That is the first stage,
// lines: a debugger stops by file and line or by source name, steps by
// statement and shows source names and lines in backtraces. Variables
// and types are the next two, in llvmdebug2.go. The C the IR bridges to
// (generic instances, thunks, the runtime) is compiled with the C
// backend's debug information as in any debug build.
//
// The hooks in the rest of the backend are few: emit appends the
// location (dbgSuffix), stmt sets it (dbgAt), assemble closes a
// function's subprogram (dbgDefine), unit appends the nodes
// (dbgMetadata), and each place that gives a variable its memory says
// so (dbgVar).

// llDebug is the debug metadata of one IR unit.
type llDebug struct {
	nodes []string       // node i is "!i = ..."
	files map[string]int // DIFile by path
	cu    int
	subTy int
	fns   map[*llFn]*llDebugFn
	locs  map[[2]int]int // DILocation by (subprogram, line)
	// names are the source names of the functions, each with its IR
	// symbol, for the second symbol a debugger finds a function by.
	names [][2]string
	// open is the function being emitted for each instance, until it is
	// assembled: a closure or a spawned call written in it is emitted
	// meanwhile, for the same instance.
	open map[*fnInst]*llDebugFn
	// types are the type descriptions made so far, by C type name;
	// kept the structs the C unit must describe (llvmdebug2.go).
	types    map[string]int
	kept     map[string]bool
	declares bool // llvm.dbg.declare is called
	// unrollFull is the node a loop unrolled in full points to, once
	// there is one (backEdge); node 0 is the compile unit.
	unrollFull int
}

// llDebugFn is the debug state of a function being emitted.
type llDebugFn struct {
	sp   int       // its DISubprogram, filled in by dbgDefine
	pos  token.Pos // the statement being emitted
	line int       // where the subprogram starts
	file string
	vars llDebugVars
	// prologue is set from the function's first instruction to its
	// first statement: the stack check and the parameters taking their
	// places. Those instructions are on line 0, which is no line, so
	// that the first line a debugger finds after the function's entry
	// is past them (dbgEndPrologue) and not in the stack check.
	prologue bool
}

// GenerateLLVMDebug is GenerateLLVM for a debug build: the C unit with
// line directives and the description of debuginfo.go, to be compiled
// from a file named file, and the IR with debug metadata.
func GenerateLLVMDebug(info *checker.Info) (c, ll, file string, err error) {
	return generateLLVMDebug(info, nil)
}

// GenerateLLVMDebugCover is GenerateLLVMDebug for a coverage build.
func GenerateLLVMDebugCover(info *checker.Info, opts CoverOptions) (c, ll, file string, err error) {
	plan, err := newCoverPlan(info, opts)
	if err != nil {
		return "", "", "", err
	}
	return generateLLVMDebug(info, plan)
}

func generateLLVMDebug(info *checker.Info, cov *coverPlan) (c, ll, file string, err error) {
	file = "main.aj.c"
	c, ll, err = generateLLVMWith(info, false, cov, file)
	if err != nil {
		return "", "", "", err
	}
	return resolveLineResets(c, file), ll, file, nil
}

func newLLDebug() *llDebug {
	d := &llDebug{files: map[string]int{}, fns: map[*llFn]*llDebugFn{}, locs: map[[2]int]int{}, open: map[*fnInst]*llDebugFn{},
		types: map[string]int{}, kept: map[string]bool{}}
	d.cu = d.reserve()
	d.subTy = d.node("!DISubroutineType(types: !{null})")
	return d
}

func (d *llDebug) reserve() int {
	d.nodes = append(d.nodes, "")
	return len(d.nodes) - 1
}

func (d *llDebug) node(text string) int {
	d.nodes = append(d.nodes, text)
	return len(d.nodes) - 1
}

// file is the DIFile of a source file, by its absolute path.
func (d *llDebug) file(path string) int {
	if id, ok := d.files[path]; ok {
		return id
	}
	// The whole path for a name, as the line directives of the C
	// backend have it: a panic trace prints the name.
	id := d.node(fmt.Sprintf("!DIFile(filename: %s, directory: \"\")", llString(path)))
	d.files[path] = id
	return id
}

// llString spells s as a metadata string.
func llString(s string) string {
	var sb strings.Builder
	sb.WriteByte('"')
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c == '"' || c == '\\' || c >= 0x7f {
			fmt.Fprintf(&sb, "\\%02X", c)
		} else {
			sb.WriteByte(c)
		}
	}
	sb.WriteByte('"')
	return sb.String()
}

// dbgState is the debug state of the function being emitted, nil when
// it has none: outside a debug build, in a panic handler, which is
// generated code with no line of its own, and in a function whose
// source file is unknown.
func (l *llGen) dbgState() *llDebugFn {
	if l.dbg == nil || l.fn == nil || l.fn.handler {
		return nil
	}
	if st, ok := l.dbg.fns[l.fn]; ok {
		return st
	}
	var st *llDebugFn
	if inst := l.fn.inst; inst != nil && inst.fn != nil && inst.fn.Decl != nil {
		if file := l.g.fileOf(inst.fn.Decl); file != "" {
			st = &llDebugFn{sp: l.dbg.reserve(), file: file, pos: inst.fn.Decl.Pos()}
			if outer := l.dbg.open[inst]; outer != nil {
				// A closure or a spawned call starts where it is
				// written, which is where its function has got to.
				st.pos = outer.pos
			} else {
				l.dbg.open[inst] = st
				st.prologue = true
			}
			st.line = st.pos.Line
		}
	}
	l.dbg.fns[l.fn] = st
	return st
}

// dbgAt makes the statement at pos the one the next instructions are
// emitted for and returns what puts the previous one back.
func (l *llGen) dbgAt(pos token.Pos) func() {
	st := l.dbgState()
	if st == nil || !pos.IsValid() {
		return func() {}
	}
	if st.prologue {
		l.dbgEndPrologue(st)
	}
	saved := st.pos
	st.pos = pos
	return func() { st.pos = saved }
}

// dbgCall puts a call on its own line when its statement spans several:
// a backtrace through it, and a panic in it, name the line of the call.
func (l *llGen) dbgCall(e ast.Expr) {
	if l.dbg == nil {
		return
	}
	if _, call := e.(*ast.CallExpr); !call {
		return
	}
	if st := l.dbgState(); st != nil {
		if pos := e.Pos(); pos.IsValid() {
			st.pos = pos
		}
	}
}

var llNoDebug = regexp.MustCompile(`^(@[A-Z]+@|[a-zA-Z0-9_.]+:)`)

// dbgSuffix is what follows an instruction in a debug build: its
// location. The placeholders assemble replaces take none.
func (l *llGen) dbgSuffix(format string) string {
	st := l.dbgState()
	if st == nil || llNoDebug.MatchString(format) {
		return ""
	}
	line := st.pos.Line
	if line <= 0 {
		line = st.line
	}
	if st.prologue {
		line = 0
	}
	// The scope is the innermost lexical block a variable was declared
	// in, so that a debugger finds the variables of where it stands.
	scope := l.dbgScope(st)
	key := [2]int{scope, line}
	id, ok := l.dbg.locs[key]
	if !ok {
		id = l.dbg.node(fmt.Sprintf("!DILocation(line: %d, scope: !%d)", line, scope))
		l.dbg.locs[key] = id
	}
	return fmt.Sprintf(", !dbg !%d", id)
}

var (
	llClosureName = regexp.MustCompile(`^ajc_fnll([0-9]+)$`)
	llSpawnName   = regexp.MustCompile(`^ajc_thunkll([0-9]+)$`)
)

// dbgDefine closes the subprogram of the function being assembled under
// the IR symbol name and returns what its definition carries: the frame
// pointer every function of a debug build keeps, and the subprogram.
func (l *llGen) dbgDefine(name string) string {
	if l.dbg == nil {
		return ""
	}
	const fp = ` "frame-pointer"="all"`
	st := l.dbgState()
	if st == nil {
		return fp
	}
	source := name
	switch {
	case strings.HasPrefix(name, "ll_") && l.fn.inst != nil:
		source = debugSourceName(l.fn.inst)
		if asmName(source) {
			l.dbg.names = append(l.dbg.names, [2]string{source, name})
		}
	case llClosureName.MatchString(name):
		source = "<closure " + llClosureName.FindStringSubmatch(name)[1] + ">"
	case llSpawnName.MatchString(name):
		source = "<spawn " + llSpawnName.FindStringSubmatch(name)[1] + ">"
	}
	if l.fn.inst != nil && l.dbg.open[l.fn.inst] == st {
		delete(l.dbg.open, l.fn.inst)
	}
	file := l.dbg.file(st.file)
	l.dbg.nodes[st.sp] = fmt.Sprintf("distinct !DISubprogram(name: %s, linkageName: %s, scope: !%d, file: !%d, line: %d, type: !%d, scopeLine: %d, spFlags: DISPFlagDefinition, unit: !%d)",
		llString(source), llString(name), file, file, st.line, l.dbg.subTy, st.line, l.dbg.cu)
	return fp + fmt.Sprintf(" !dbg !%d", st.sp)
}

// dbgMetadata is the unit's debug metadata, "" outside a debug build.
func (l *llGen) dbgMetadata() string {
	d := l.dbg
	if d == nil {
		return ""
	}
	// The unit is named after the entry package's first file: a compile
	// unit needs a file, and the subprograms carry their own.
	main := "main.aj"
	for _, di := range l.g.info.Decls[l.g.main] {
		if di.File != "" {
			main = l.g.absFile(di.File)
			break
		}
	}
	d.nodes[d.cu] = fmt.Sprintf("distinct !DICompileUnit(language: DW_LANG_C11, file: !%d, producer: \"aljuna\", isOptimized: false, runtimeVersion: 0, emissionKind: FullDebug)", d.file(main))
	var sb strings.Builder
	sb.WriteString("\n")
	if d.declares {
		sb.WriteString("declare void @llvm.dbg.declare(metadata, metadata, metadata)\n")
	}
	if os := l.g.info.Target.Resolve().OS; os != "darwin" && os != "windows" {
		// As in the C backend's debug builds (debugData): on ELF, a
		// weak symbol without a type that is the function's source
		// name. gdb looks a dotted name up among the symbols of the
		// object file, not among the names of the debug information.
		for _, n := range d.names {
			q := `\22` + n[0] + `\22`
			fmt.Fprintf(&sb, "module asm \".weak %s\"\nmodule asm \".set %s, %s\"\nmodule asm \".type %s, %%notype\"\n", q, q, n[1], q)
		}
	}
	for i, n := range d.nodes {
		if n == "" {
			// A subprogram reserved for a function that was never
			// assembled: nothing refers to it, and a node must say
			// something.
			n = "!{}"
		}
		fmt.Fprintf(&sb, "!%d = %s\n", i, n)
	}
	flags := d.node("")
	fmt.Fprintf(&sb, "!%d = !{i32 7, !\"Dwarf Version\", i32 4}\n!%d = !{i32 2, !\"Debug Info Version\", i32 3}\n", flags, flags+1)
	fmt.Fprintf(&sb, "!llvm.dbg.cu = !{!%d}\n!llvm.module.flags = !{!%d, !%d}\n", d.cu, flags, flags+1)
	return sb.String()
}
