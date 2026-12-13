package repl

import (
	"debug/elf"
	"runtime"
	"testing"
)

// TestHostBindsNow checks, on Linux, that the session's host binds
// every symbol at start-up, as every executable deox links does: bound
// lazily, the resolver's frame keeps a secret's words below the first
// call into each function of the C library (#1510).
func TestHostBindsNow(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads an ELF executable of this machine")
	}
	slow(t, "builds the session's host")
	exe, err := compiler(t).Host()
	if err != nil {
		t.Fatal(err)
	}
	f, err := elf.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if v, err := f.DynValue(elf.DT_FLAGS); err == nil && len(v) > 0 && v[0]&uint64(elf.DF_BIND_NOW) != 0 {
		return
	}
	if v, err := f.DynValue(elf.DT_FLAGS_1); err == nil && len(v) > 0 && v[0]&uint64(elf.DF_1_NOW) != 0 {
		return
	}
	t.Errorf("the session's host binds lazily: no BIND_NOW in its dynamic section (#1510)")
}
