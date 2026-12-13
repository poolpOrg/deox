package wasmbuild

import (
	"bytes"
	"testing"
)

// custom is a custom section named name holding body.
func custom(name string, body []byte) []byte {
	content := append([]byte{byte(len(name))}, name...)
	content = append(content, body...)
	return append([]byte{0, byte(len(content))}, content...)
}

// TestStripNames: the name section goes, every other section stays as
// it was, in its place, a custom one included; a module cut short is
// refused, not written.
func TestStripNames(t *testing.T) {
	head := []byte("\x00asm\x01\x00\x00\x00")
	types := []byte{1, 4, 1, 0x60, 0, 0} // one type, () -> ()
	other := custom("producers", []byte{0})
	var mod []byte
	mod = append(mod, head...)
	mod = append(mod, types...)
	mod = append(mod, custom("name", []byte{1, 2, 3})...)
	mod = append(mod, other...)
	got, err := stripNames(mod)
	if err != nil {
		t.Fatal(err)
	}
	want := append(append(append([]byte{}, head...), types...), other...)
	if !bytes.Equal(got, want) {
		t.Errorf("stripNames gave % x, want % x", got, want)
	}
	// Without a name section the module is the same.
	again, err := stripNames(want)
	if err != nil || !bytes.Equal(again, want) {
		t.Errorf("a module without names changed: % x, %v", again, err)
	}
	for _, bad := range [][]byte{mod[:4], mod[:len(mod)-1], append(append([]byte{}, head...), 0, 9, 4, 'n')} {
		if _, err := stripNames(bad); err == nil {
			t.Errorf("% x was read as a module", bad)
		}
	}
}
