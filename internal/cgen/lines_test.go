package cgen

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/checker"
)

// TestDebugLines generates programs with and without line directives
// and checks that the directives are all a debug build adds to the code:
// a build without -g has none, and taking them out of a debug unit,
// with what the unit says to a debugger (debuginfo.go: its description
// and the scope markers of the frame's locals), leaves the release unit
// byte for byte. It also checks each directive: one that
// returns to the generated file gives the next line its real number,
// and no function starts under a source line it did not ask for.
var scopeMarker = regexp.MustCompile(`^\t*char [A-Za-z0-9_]+_in_\[0\];$`)

func TestDebugLines(t *testing.T) {
	directive := regexp.MustCompile(`^\t*#line ([0-9]+) "(.*)"$`)
	for _, path := range []string{"../../examples/kv.aj", "../../examples/lisp.aj", "../../examples/md.aj", "../checker/testdata/ok/panics.aj", "../checker/testdata/ok/statics.aj"} {
		t.Run(path, func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, path, src)
			if len(errs) > 0 {
				t.Fatalf("check: %v", errs[0])
			}
			release, err := GeneratePackages(info, false)
			if err != nil {
				t.Fatalf("generate: %v", err)
			}
			debug, err := GenerateDebug(info)
			if err != nil {
				t.Fatalf("generate with lines: %v", err)
			}
			if len(release) != len(debug) {
				t.Fatalf("%d units, %d with lines", len(release), len(debug))
			}
			sourceLines := 0
			for i, u := range debug {
				if strings.Contains(release[i].C, "#line") {
					t.Errorf("%s: the release unit has a line directive", u.Pkg.Path)
				}
				if strings.Contains(u.C, "@GENERATED@") {
					t.Errorf("%s: an unresolved return to the generated file", u.Pkg.Path)
				}
				var kept []string
				lines := strings.Split(u.C, "\n")
				// Whether the line being read is numbered in a .aj file,
				// and whether the directive saying so is right above it.
				inSource, fresh := false, false
				described := false
				for n, line := range lines {
					switch {
					case line == debugBegin:
						described = true
						continue
					case line == debugEnd:
						described = false
						continue
					case described || scopeMarker.MatchString(line):
						continue
					}
					m := directive.FindStringSubmatch(line)
					if m == nil {
						if strings.Contains(line, "#line") {
							t.Errorf("%s:%d: a malformed directive: %s", u.File, n+1, line)
						}
						if inSource && !fresh && strings.HasSuffix(line, ") {") && !strings.HasPrefix(line, "\t") {
							t.Errorf("%s:%d: a function starts under a stale source line: %s", u.File, n+1, line)
						}
						kept = append(kept, line)
						// The compiler counts on from a directive, so only
						// the line right after one is on the line it names.
						fresh = false
						continue
					}
					num, _ := strconv.Atoi(m[1])
					switch {
					case m[2] == u.File:
						if num != n+2 {
							t.Errorf("%s:%d: returns to line %d of the generated file, want %d", u.File, n+1, num, n+2)
						}
						inSource = false
					case strings.HasSuffix(m[2], ".aj"):
						if !strings.HasPrefix(m[2], "/") {
							t.Errorf("%s:%d: a relative source path: %s", u.File, n+1, m[2])
						}
						inSource, fresh = true, true
						sourceLines++
					default:
						t.Errorf("%s:%d: a directive names neither a source file nor the unit: %s", u.File, n+1, line)
					}
				}
				if got := strings.Join(kept, "\n"); got != release[i].C {
					t.Errorf("%s: the debug unit without its directives is not the release unit (%d bytes, want %d)", u.Pkg.Path, len(got), len(release[i].C))
				}
			}
			if sourceLines == 0 {
				t.Error("no directive names a source line")
			}
		})
	}
}

// TestDebugLineOfStatement checks that each generated line of a
// statement is put on that statement's source line, also when the
// statement takes several lines of C.
func TestDebugLineOfStatement(t *testing.T) {
	src := "fn main() {\n" + // 1
		"    let n = 2\n" + // 2
		"    let s = f\"n={n}\"\n" + // 3: several lines of C
		"    print(s)\n" + // 4
		"}\n"
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "lines.aj", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	units, err := GenerateDebug(info)
	if err != nil {
		t.Fatal(err)
	}
	c := units[len(units)-1].C
	lines := strings.Split(c, "\n")
	on := map[string][]string{} // source line -> the C lines put on it
	for i := 0; i+1 < len(lines); i++ {
		if !strings.HasPrefix(lines[i], "#line ") || !strings.HasSuffix(lines[i], "lines.aj\"") {
			continue
		}
		num := strings.Fields(lines[i])[1]
		on[num] = append(on[num], strings.TrimSpace(lines[i+1]))
	}
	has := func(num, text string) bool {
		for _, l := range on[num] {
			if strings.Contains(l, text) {
				return true
			}
		}
		return false
	}
	for _, want := range []struct{ line, text string }{
		{"1", "aje_main_f_main(void) {"},
		{"1", "AJ_STACK_CHECK();"},
		{"2", "n_1 = "},
		{"3", "aj_sb_new()"},
		{"3", "aj_sb_push_int("},
		{"3", "aj_sb_into_string("},
		{"4", "ajf_print("},
	} {
		if !has(want.line, want.text) {
			t.Errorf("line %s lacks %q; it has %q", want.line, want.text, on[want.line])
		}
	}
	if len(on["3"]) < 3 {
		t.Errorf("the f-string's lines are not each on line 3: %q", on["3"])
	}
}
