package debugger

import (
	"bytes"
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// coreChecks runs the shared part of the scripts, which imports no
// debugger, under a plain Python: the escapes of a string, a duration
// and a date as the library prints them, the names of locals and of
// functions, and the reading of a description out of an ELF section.
const coreChecks = `
def check(got, want):
    assert got == want, "%r, want %r" % (got, want)

check(aljuna_quote(b'h\xc3\xa9llo\n"q"\\\x00\x01'), '"héllo\\n\\"q\\"\\\\\\0\\x01"')
check(aljuna_quote(b'h\xc3\xa9', None, True), '"h\\u{E9}"')
check(aljuna_quote(b'\xff\xc3'), '"\\xff\\xc3"')
check(aljuna_quote(b'abc', 10), '"abc"... (10 bytes)')
check(aljuna_duration(0), "0s")
check(aljuna_duration(90500000000), "1m30.5s")
check(aljuna_duration(3600 * 10**9), "1h0m0s")
check(aljuna_duration(20000000), "20ms")
check(aljuna_duration(1500), "1.5us")
check(aljuna_duration(-7), "-7ns")
check(aljuna_date(1970, 1, 2, 2, 1, 1, 0, 3600), "1970-01-02T02:01:01+01:00")
check(aljuna_date(2026, 11, 19, 0, 0, 0, 500000000, 0), "2026-11-19T00:00:00.5Z")
check(aljuna_date(2026, 1, 1, 0, 0, 0, 0, -19800), "2026-01-01T00:00:00-05:30")
check(aljuna_source_local("total_1"), "total")
check(aljuna_source_local("l_Total_12"), "Total")
check(aljuna_source_local("p_20"), "p")
check(aljuna_source_local("t12"), None)
check(aljuna_source_local("pad_"), None)
check(aljuna_source_local("p_n_1", True), "n_1")
check(aljuna_source_local("self", True), "self")

info = AljunaInfo()
info.add(b'{"types":{"ajt_P":{"n":"P","k":"struct","f":[["m_x","x"]]}},"funcs":{"aje_main_f_go":{"n":"main.go"},"ajf_first__int":{"n":"main.first[int]"},"ajf_first__string":{"n":"main.first[string]"},"ajfr_go_":{"n":"main.go"}}}\0\0 not json \0')
check(sorted(info.types), ["ajt_P"])
check(aljuna_source_function(info, "aje_main_f_go"), "main.go")
check(aljuna_source_function(info, "ll_aje_main_f_go"), "main.go")
check(aljuna_source_function(info, "ajc_fn3"), "<closure 3>")
check(aljuna_source_function(info, "ajc_fnll3"), "<closure 3>")
check(aljuna_source_function(info, "ajc_c3"), "<closure 3>")
check(aljuna_source_function(info, "ajc_thunkll12"), "<spawn 12>")
check(aljuna_source_function(info, "aj_park"), None)
check(info.c_names("main.go"), ["aje_main_f_go"])
check(info.c_names("main.first"), ["ajf_first__int", "ajf_first__string"])
check(info.c_names("main.nothing"), [])
check(aljuna_is_runtime_function("aj_park", "/x/aj.c"), True)
check(aljuna_is_runtime_function("ajv_Named_Dog_name", "/x/main.aj.c"), True)
check(aljuna_is_runtime_function("epoll_wait", "../sysdeps/epoll_wait.c"), False)

layout = AljunaLayout([2, 32, 0, 1, 2, 3, 0, 1, 2, 3, 4, 5, 6, 7, 8, 0])
assert layout.ok
check(layout.waiting(1, 0x10), "chan send on 0x10")
check(layout.waiting(3, 2), "select on 2 channel operations")
check(layout.waiting(6, 5 << 2 | 2), "descriptor 5, to write")
check(layout.waiting(5, 0), "sleep")
assert not AljunaLayout([3] + [0] * 15).ok

import sys
if len(sys.argv) > 1:
    blob = aljuna_read_elf_section(sys.argv[1], ".debug_gdb_scripts")
    assert blob[:1] == b"\x04" and b"aljuna_gdb.py\n" in blob[:32] and blob.endswith(b"\0"), blob[:64]
    check(aljuna_read_elf_section(sys.argv[1], ".no_such_section"), b"")
check(aljuna_read_elf_section(sys.argv[0]), b"")
print("ok")
`

// TestScripts runs the checks above, and checks that the C which puts
// gdb's script in a program compiles to an object whose section holds
// the script whole, read back both by Go and by the scripts' own reader.
func TestScripts(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	dir := t.TempDir()
	args := []string{filepath.Join(dir, "checks.py")}
	if err := os.WriteFile(args[0], []byte(core+coreChecks), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("cc"); err == nil && runtime.GOOS == "linux" {
		src, obj := filepath.Join(dir, "ajdbg.c"), filepath.Join(dir, "ajdbg.o")
		if err := os.WriteFile(src, []byte(GDBSectionC()), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("cc", "-std=gnu11", "-Wall", "-Werror", "-c", "-o", obj, src).CombinedOutput(); err != nil {
			t.Fatalf("the C that carries gdb's script does not compile: %v\n%s", err, out)
		}
		f, err := elf.Open(obj)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		sec := f.Section(".debug_gdb_scripts")
		if sec == nil {
			t.Fatal("the object has no .debug_gdb_scripts section")
		}
		data, err := sec.Data()
		if err != nil {
			t.Fatal(err)
		}
		if want := "\x04" + GDBName + "\n" + GDBScript() + "\x00"; string(data) != want {
			t.Errorf("the section holds %d bytes that are not the script (%d bytes)", len(data), len(want))
		}
		args = append(args, obj)
	}
	out, err := exec.Command(python, args...).CombinedOutput()
	if err != nil || !bytes.Equal(bytes.TrimSpace(out), []byte("ok")) {
		t.Errorf("the scripts' own checks: %v\n%s", err, out)
	}
}

// TestScriptsAreWhole checks that each script is the shared part and its
// own, that the two parse, and that Install writes one and leaves it
// alone when it is there.
func TestScriptsAreWhole(t *testing.T) {
	for name, text := range map[string]string{GDBName: GDBScript(), LLDBName: LLDBScript()} {
		if !strings.Contains(text, "class AljunaFormatter(") || !strings.Contains(text, "aljuna-tasks") {
			t.Errorf("%s lacks the shared part or the tasks command", name)
		}
		dir := t.TempDir()
		path, err := Install(dir, name, text)
		if err != nil {
			t.Fatal(err)
		}
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if again, err := Install(dir, name, text); err != nil || again != path {
			t.Fatalf("installing twice: %v, %s", err, again)
		}
		if after, _ := os.Stat(path); after == nil || !after.ModTime().Equal(before.ModTime()) {
			t.Errorf("%s was written again though it had not changed", name)
		}
		if python, err := exec.LookPath("python3"); err == nil {
			if out, err := exec.Command(python, "-m", "py_compile", path).CombinedOutput(); err != nil {
				t.Errorf("%s does not parse: %v\n%s", name, err, out)
			}
		}
	}
}
