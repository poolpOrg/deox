package cgen

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestLLVMDebugMetadata checks the debug information of the LLVM
// backend: without -g the IR has none and is what it was; with it every
// function of the program has a subprogram under its source name,
// keeps its frame pointer, every location names a scope of a
// subprogram that exists, and the lines are the statements'.
func TestLLVMDebugMetadata(t *testing.T) {
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "/src/prog.dx", []byte(debugProgram))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	_, plain, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, trace := range []string{"!dbg", "DISubprogram", "llvm.dbg.cu", "module asm", "llvm.dbg.declare", "%dbg."} {
		if strings.Contains(plain, trace) {
			t.Errorf("the IR of a build without -g holds %q", trace)
		}
	}
	c, ll, file, err := GenerateLLVMDebug(info)
	if err != nil {
		t.Fatal(err)
	}
	if file != "main.dx.c" || !strings.Contains(c, "#line ") || strings.Contains(c, "@GENERATED@") || !strings.Contains(c, debugBegin) {
		t.Errorf("the C unit of the debug build is not a debug unit named main.dx.c (named %q)", file)
	}
	// Taking the debug information out leaves the plain IR: the
	// locations, the declarations of the variables, and the memory a
	// debug build adds for them (%dbg.N, %dbg.at).
	stripped := regexp.MustCompile(`(?m)^(\tcall void @llvm\.dbg\.declare\(.*|.*%dbg\.[0-9a-z]+\b.*|declare void @llvm\.dbg\.declare\(.*)\n`).ReplaceAllString(ll, "")
	stripped = regexp.MustCompile(`(?m), !dbg ![0-9]+$`).ReplaceAllString(stripped, "")
	stripped = regexp.MustCompile(`(?m) "frame-pointer"="all"( !dbg ![0-9]+)? \{$`).ReplaceAllString(stripped, " {")
	stripped = regexp.MustCompile(`(?m)^(module asm .*|![0-9a-z.]+ = .*)\n`).ReplaceAllString(stripped, "")
	// Less one thing a debug build moves: its stack check comes after
	// the end of the prologue (dbgPrologueInEntry), so both are
	// compared without it and with the block it began joined back.
	// And the plain IR's alias classes (llGen.tbaa), which an
	// unoptimised debug build has no use for.
	plain = regexp.MustCompile(`(?m)^(![0-9]+) = .*\n`).ReplaceAllString(plain, "")
	plain = regexp.MustCompile(`, !tbaa ![0-9]+`).ReplaceAllString(plain, "")
	stripped, plain = withoutStackCheck(stripped), withoutStackCheck(plain)
	if strings.TrimRight(stripped, "\n") != strings.TrimRight(plain, "\n") {
		t.Errorf("the debug IR without its debug information is not the plain IR%s", firstDifference(stripped, plain))
	}
	nodes := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^(![0-9]+) = (.*)$`).FindAllStringSubmatch(ll, -1) {
		nodes[m[1]] = m[2]
	}
	for _, want := range []string{
		`distinct !DISubprogram(name: "main.show", linkageName: "ll_dxe_main_f_show", `,
		`distinct !DISubprogram(name: "main.Point.name", linkageName: "ll_dxe_main_Point_m_name", `,
		`distinct !DISubprogram(name: "main.main", linkageName: "ll_dxe_main_f_main", `,
		`!DIFile(filename: "/src/prog.dx", directory: "")`,
		`distinct !DICompileUnit(language: DW_LANG_C11, `,
	} {
		if !strings.Contains(ll, want) {
			t.Errorf("the debug IR lacks %s", want)
		}
	}
	// The symbol that is a function's source name is an ELF one: the
	// directives that make it are not written for Mach-O or COFF.
	aliases := []string{
		`module asm ".weak \22main.show\22"`,
		`module asm ".set \22main.show\22, ll_dxe_main_f_show"`,
	}
	if os := info.Target.Resolve().OS; os == "darwin" || os == "windows" {
		if strings.Contains(ll, "module asm") {
			t.Errorf("the debug IR for %s holds assembler directives, which are ELF's", os)
		}
	} else {
		for _, want := range aliases {
			if !strings.Contains(ll, want) {
				t.Errorf("the debug IR lacks %s", want)
			}
		}
	}
	defines := 0
	for _, line := range strings.Split(ll, "\n") {
		if strings.HasPrefix(line, "define ") && strings.Contains(line, "@ll_") {
			defines++
			m := regexp.MustCompile(` "frame-pointer"="all" !dbg (![0-9]+) \{$`).FindStringSubmatch(line)
			if m == nil {
				t.Errorf("a function of the program has no subprogram or no frame pointer: %s", line)
			} else if !strings.HasPrefix(nodes[m[1]], "distinct !DISubprogram(") {
				t.Errorf("%s is not a subprogram: %s", m[1], nodes[m[1]])
			}
		}
	}
	if defines < 3 {
		t.Fatalf("%d functions of the program in the IR", defines)
	}
	lines := map[string]bool{}
	for _, m := range regexp.MustCompile(`, !dbg (![0-9]+)\n`).FindAllStringSubmatch(ll, -1) {
		loc := regexp.MustCompile(`^!DILocation\(line: ([0-9]+), scope: (![0-9]+)\)$`).FindStringSubmatch(nodes[m[1]])
		if loc == nil {
			t.Fatalf("%s, the location of an instruction, is %q", m[1], nodes[m[1]])
		}
		// A scope is a subprogram, or a lexical block inside one.
		scope := loc[2]
		for depth := 0; strings.HasPrefix(nodes[scope], "distinct !DILexicalBlock(") && depth < 64; depth++ {
			scope = regexp.MustCompile(`scope: (![0-9]+)`).FindStringSubmatch(nodes[scope])[1]
		}
		if !strings.HasPrefix(nodes[scope], "distinct !DISubprogram(") {
			t.Errorf("the scope of location %s does not lead to a subprogram: %s", m[1], nodes[loc[2]])
		}
		// Line 0 is the prologue: the stack check and the parameters.
		if loc[1] != "0" {
			lines[loc[1]] = true
		}
	}
	// Statements of show and of main, each on its own line.
	for _, stmt := range []string{"let text = n.name()", "return text", "xs.push(1)", "println(show(Point{ x: 1, y: 2 }))", "fn show(n: Named) -> string {"} {
		at := strings.Index(debugProgram, stmt)
		if at < 0 {
			t.Fatalf("the program has no %q", stmt)
		}
		if line := strconv.Itoa(strings.Count(debugProgram[:at], "\n") + 1); !lines[line] {
			t.Errorf("no instruction is on line %s, of %q", line, stmt)
		}
	}
	// And none on a line that holds no code of an IR function: the
	// declarations at the top.
	for line := range lines {
		if n, _ := strconv.Atoi(line); n < 17 {
			t.Errorf("an instruction is on line %s, where no function is", line)
		}
	}
}

// TestLLVMDebugVariables checks the second and third stages: every
// parameter and local of the program is described, under the C
// backend's name for it, in the scope it was declared in, with a
// declaration of where it is kept; a type is a typedef of the C unit's
// name for it over a struct the C unit defines; and the C unit keeps
// those structs in its own debug information.
func TestLLVMDebugVariables(t *testing.T) {
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "/src/prog.dx", []byte(debugProgram))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, ll, _, err := GenerateLLVMDebug(info)
	if err != nil {
		t.Fatal(err)
	}
	nodes := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^(![0-9]+) = (.*)$`).FindAllStringSubmatch(ll, -1) {
		nodes[m[1]] = m[2]
	}
	vars := map[string]string{} // name -> node text
	for _, text := range nodes {
		if m := regexp.MustCompile(`^!DILocalVariable\(name: "([^"]+)"`).FindStringSubmatch(text); m != nil {
			vars[m[1]] = text
		}
	}
	// show(n: Named) has the parameter n and the local text; the
	// receiver of Point.name is a parameter like any other.
	for _, want := range []string{"p_n", "text_1", "p_p", "xs_1"} {
		if _, ok := vars[want]; !ok {
			t.Errorf("no variable named %s is described; there are %v", want, keys(vars))
		}
	}
	if v := vars["p_n"]; !strings.Contains(v, "arg: 1, ") {
		t.Errorf("the parameter n is not described as the first argument: %s", v)
	}
	if v := vars["text_1"]; strings.Contains(v, "arg: ") {
		t.Errorf("the local text is described as an argument: %s", v)
	}
	// Every variable is declared once, at a place: an alloca, the
	// frame and an offset, or a spilled pointer read through.
	declared := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\tcall void @llvm\.dbg\.declare\(metadata ptr (%[A-Za-z0-9_.]+), metadata (![0-9]+), metadata !DIExpression\(([A-Za-z_0-9, ]*)\)\), !dbg ![0-9]+$`).FindAllStringSubmatch(ll, -1) {
		if !strings.HasPrefix(nodes[m[2]], "!DILocalVariable(") {
			t.Errorf("a declare names %s, which is %s", m[2], nodes[m[2]])
		}
		if declared[m[2]] {
			t.Errorf("%s is declared twice", nodes[m[2]])
		}
		declared[m[2]] = true
		switch {
		case m[1] == "%frame":
			if !regexp.MustCompile(`^DW_OP_plus_uconst, [0-9]+$`).MatchString(m[3]) {
				t.Errorf("a variable in the frame has the expression %q", m[3])
			}
		case strings.HasPrefix(m[1], "%dbg."):
			if m[3] != "DW_OP_deref" {
				t.Errorf("a variable behind a spilled pointer has the expression %q", m[3])
			}
		default:
			if m[3] != "" {
				t.Errorf("a variable in its own alloca has the expression %q", m[3])
			}
			if !regexp.MustCompile(`(?m)^\t` + regexp.QuoteMeta(m[1]) + ` = alloca `).MatchString(ll) {
				t.Errorf("%s is declared at %s, which is no alloca", nodes[m[2]], m[1])
			}
		}
	}
	if len(declared) != len(vars) || len(vars) < 4 {
		t.Errorf("%d variables are described and %d declared", len(vars), len(declared))
	}
	if !strings.Contains(ll, "declare void @llvm.dbg.declare(metadata, metadata, metadata)") {
		t.Errorf("llvm.dbg.declare is called and not declared")
	}
	// The type of a variable: a typedef named as C names the type, over
	// a declaration of the struct, or over a basic type.
	typeOf := func(name string) string {
		m := regexp.MustCompile(`type: (![0-9]+)\)`).FindStringSubmatch(vars[name])
		if m == nil {
			t.Fatalf("%s has no type: %s", name, vars[name])
		}
		return nodes[m[1]]
	}
	if ty := typeOf("text_1"); !strings.HasPrefix(ty, `!DIDerivedType(tag: DW_TAG_typedef, name: "dx_string", baseType: `) {
		t.Errorf("the type of text is %s", ty)
	}
	if !strings.Contains(ll, `!DICompositeType(tag: DW_TAG_structure_type, name: "dx_string", flags: DIFlagFwdDecl)`) {
		t.Errorf("dx_string is not a declaration of the runtime's struct")
	}
	point := regexp.MustCompile(`!DICompositeType\(tag: DW_TAG_structure_type, name: "(dxt_[A-Za-z0-9_]*Point)", flags: DIFlagFwdDecl\)`).FindStringSubmatch(ll)
	if point == nil {
		t.Fatalf("no declaration of the struct Point in the IR")
	}
	// What the IR declares, the C unit defines and keeps described.
	keep := regexp.MustCompile(`(?s)static void dx_debug_types_\(void\) \{(.*?)\n\}`).FindStringSubmatch(c)
	if keep == nil {
		t.Fatalf("the C unit has no dx_debug_types_")
	}
	for _, m := range regexp.MustCompile(`!DICompositeType\(tag: DW_TAG_structure_type, name: "(dxt_[A-Za-z0-9_]+)", flags: DIFlagFwdDecl\)`).FindAllStringSubmatch(ll, -1) {
		if !strings.Contains(keep[1], "\t"+m[1]+" t") {
			t.Errorf("the IR declares %s and the C unit does not keep it", m[1])
		}
		if !strings.Contains(c, "struct "+m[1]+" {") {
			t.Errorf("the IR declares %s and the C unit does not define it", m[1])
		}
	}
	// A function's prologue ends at one store on the line of its fn.
	if n := strings.Count(ll, "\tstore volatile i8 0, ptr %dbg.at, !dbg "); n < 3 {
		t.Errorf("%d functions end their prologue with the store a debugger stops at", n)
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// withoutStackCheck takes the prologue's stack check out of the IR of
// every function, checked or a leaf's, and joins the block that
// followed it to the one before.
func withoutStackCheck(ir string) string {
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`(?s)\t%[a-z0-9.]+ = ptrtoint ptr %probe\.[0-9]+ to i64\n.*?stack\.over:\n\tcall void @dx_stack_overflow\(\)\n\tunreachable\n`),
		regexp.MustCompile(`(?s)\t%leaf\.p = ptrtoint ptr %leaf\.probe to i64\n.*?leaf\.over:\n\tcall void @dx_stack_overflow\(\)\n\tunreachable\n`),
		regexp.MustCompile(`(?m)^\tbr label %start(\.after)?\n(start(\.after)?:\n)`),
		regexp.MustCompile(`(?m)^start(\.after)?:\n`),
	} {
		ir = re.ReplaceAllString(ir, "")
	}
	return strings.ReplaceAll(ir, "%start.after", "%start")
}
