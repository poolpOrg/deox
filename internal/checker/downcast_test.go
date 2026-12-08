package checker

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// TestDowncastSecretModule checks that a type with a @secret field is
// read out of a box in its own package only (SPEC §3.8):
// testdata/modules/secretdown reads a keys.Key in package keys, which
// is let through, and in main, directly, through a generic function's
// instance and through a generic type's method's, which are refused; a
// keys.Plain is read anywhere.
func TestDowncastSecretModule(t *testing.T) {
	_, errs := CheckDir(Config{StdRoot: stdRoot}, "testdata/modules/secretdown")
	want := map[int]string{
		24: "as? keys.Key: keys.Key's field k is @secret; a value with @secret fields is read out of a box only in its own package",
		26: "this instance of first has keys.Key for T, whose as? T at main.dx:5:18 is refused: keys.Key's field k is @secret",
		27: "this instance of peek has keys.Key for T, whose as? T at main.dx:16:18 is refused: keys.Key's field k is @secret",
		// A generic type's instance keeps the field's @secret (types.Subst):
		// read directly, through a generic function, and through
		// errors.find, whose as? is written in package errors.
		29: "as? keys.GKey[int]: keys.GKey[int]'s field k is @secret",
		30: "this instance of first has keys.GKey[int] for T, whose as? T at main.dx:5:18 is refused: keys.GKey[int]'s field k is @secret",
		31: "this instance of find has keys.GKey[int] for T, whose as? T at errors.dx:28:22 is refused: keys.GKey[int]'s field k is @secret",
	}
	for _, e := range errs {
		w, ok := want[e.Pos.Line]
		if !ok || !strings.Contains(e.Msg, w) {
			t.Errorf("unexpected error: %v", e)
			continue
		}
		delete(want, e.Pos.Line)
	}
	for line, w := range want {
		t.Errorf("line %d: expected an error containing %q", line, w)
	}
}

// TestDowncastInstancePositions checks where an instance's refusal is
// reported: in the file that makes the instance, naming the as? by its
// own file. The pass runs after every file is checked, so the file
// being checked then is no guide: before, lib's instance was reported
// in main.dx. testdata/modules/downcastpos has the generic function in
// package lib, and an instance in each package.
func TestDowncastInstancePositions(t *testing.T) {
	_, errs := CheckDir(Config{StdRoot: stdRoot}, "testdata/modules/downcastpos")
	// Each refusal by the file and line of the instance: one made in
	// lib, checked before main, and one made in main.
	want := map[string]string{
		"lib.dx:17":  "this instance of pick has lib.Plain for T, whose as? T at lib.dx:7:18 is refused",
		"main.dx:13": "this instance of pick has Other for T, whose as? T at lib.dx:7:18 is refused",
	}
	for _, e := range errs {
		at := fmt.Sprintf("%s:%d", filepath.Base(e.File), e.Pos.Line)
		w, ok := want[at]
		if !ok || !strings.Contains(e.Msg, w) {
			t.Errorf("unexpected error at %s: %s", at, e.Msg)
			continue
		}
		delete(want, at)
	}
	for at, w := range want {
		t.Errorf("%s: expected an error containing %q", at, w)
	}
}
