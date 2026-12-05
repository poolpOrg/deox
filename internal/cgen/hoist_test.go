package cgen

import (
	"regexp"
	"strings"
	"testing"
)

// TestHoistedListTests: a loop that stores into a list, or pushes to it,
// and does nothing else with it tests the list's count once, before the
// loop, and calls the builtins' twins without the test (#608 step 9b).
// A loop that copies the list, passes it to a call or captures it keeps
// the test at each change. cowlists.dx, in TestPrograms and
// TestLLVMBackend, runs both kinds.
func TestHoistedListTests(t *testing.T) {
	src := []byte(`fn keep(xs: List[int]) -> int { return xs.len() as int }

fn main() {
    let mut fill = List[bool]()
    for _ in 0..100 { fill.push(false) }
    let mut j: size = 0
    while j < 100 {
        fill[j] = true
        j += 3
    }
    let mut shared = [int][1, 2]
    let mut n = 0
    for i in 0..shared.len() {
        n += keep(shared)
        shared[i] = n
    }
    print(f"{fill.len()} {n}")
}
`)
	c := generateFile(t, "hoist.dx", "", src)
	body := initBody(t, c, "dxe_main_f_main")
	tests := regexp.MustCompile(`dx_list_unique\(\(f_\.fill_\d+\)\.items\)`).FindAllStringIndex(body, -1)
	if len(tests) != 2 {
		t.Errorf("fill's count is tested %d times in main, want 2, once before each loop:\n%s", len(tests), body)
	}
	if !regexp.MustCompile(`dxf_List_push__bool_u\(&f_\.fill_\d+, false\)`).MatchString(body) {
		t.Errorf("the push in the first loop is not the twin without the test:\n%s", body)
	}
	// shared goes to keep() in its loop: its store keeps its test, in it.
	loop := body[strings.Index(body, "dxe_main_f_keep("):]
	if !regexp.MustCompile(`dx_list_unique\(\(f_\.shared_\d+\)\.items\)`).MatchString(loop) {
		t.Errorf("the store into a list passed to a call in the loop lost its test:\n%s", body)
	}
}
