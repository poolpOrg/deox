package cgen

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/checker"
)

// TestLLVMDebugMetadata checks the debug information of the LLVM
// backend's first stage: without -g the IR has none and is what it was;
// with it every function of the program has a subprogram under its
// source name, keeps its frame pointer, every location names a
// subprogram that exists, and the lines are the statements'.
func TestLLVMDebugMetadata(t *testing.T) {
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "/src/prog.aj", []byte(debugProgram))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	_, plain, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, trace := range []string{"!dbg", "DISubprogram", "llvm.dbg.cu", "module asm"} {
		if strings.Contains(plain, trace) {
			t.Errorf("the IR of a build without -g holds %q", trace)
		}
	}
	c, ll, file, err := GenerateLLVMDebug(info)
	if err != nil {
		t.Fatal(err)
	}
	if file != "main.aj.c" || !strings.Contains(c, "#line ") || strings.Contains(c, "@GENERATED@") || !strings.Contains(c, debugBegin) {
		t.Errorf("the C unit of the debug build is not a debug unit named main.aj.c (named %q)", file)
	}
	// Taking the debug information out leaves the plain IR.
	stripped := regexp.MustCompile(`(?m), !dbg ![0-9]+$`).ReplaceAllString(ll, "")
	stripped = regexp.MustCompile(`(?m) "frame-pointer"="all"( !dbg ![0-9]+)? \{$`).ReplaceAllString(stripped, " {")
	stripped = regexp.MustCompile(`(?m)^(module asm .*|![0-9a-z.]+ = .*)\n`).ReplaceAllString(stripped, "")
	if strings.TrimRight(stripped, "\n") != strings.TrimRight(plain, "\n") {
		t.Errorf("the debug IR without its debug information is not the plain IR%s", firstDifference(stripped, plain))
	}
	nodes := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^(![0-9]+) = (.*)$`).FindAllStringSubmatch(ll, -1) {
		nodes[m[1]] = m[2]
	}
	for _, want := range []string{
		`distinct !DISubprogram(name: "main.show", linkageName: "ll_aje_main_f_show", `,
		`distinct !DISubprogram(name: "main.Point.name", linkageName: "ll_aje_main_Point_m_name", `,
		`distinct !DISubprogram(name: "main.main", linkageName: "ll_aje_main_f_main", `,
		`!DIFile(filename: "/src/prog.aj", directory: "")`,
		`distinct !DICompileUnit(language: DW_LANG_C11, `,
		`module asm ".weak \22main.show\22"`,
		`module asm ".set \22main.show\22, ll_aje_main_f_show"`,
	} {
		if !strings.Contains(ll, want) {
			t.Errorf("the debug IR lacks %s", want)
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
		if !strings.HasPrefix(nodes[loc[2]], "distinct !DISubprogram(") {
			t.Errorf("the scope of location %s is not a subprogram: %s", m[1], nodes[loc[2]])
		}
		lines[loc[1]] = true
	}
	// Statements of show and of main, each on its own line.
	for _, stmt := range []string{"let text = n.name()", "return text", "xs.push(1)", "print(show(Point{ x: 1, y: 2 }))", "fn show(n: Named) -> string {"} {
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
