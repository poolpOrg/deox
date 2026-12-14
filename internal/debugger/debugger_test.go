package debugger

import (
	"bytes"
	"debug/elf"
	"github.com/poolpOrg/deox/internal/target"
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

check(deox_quote(b'h\xc3\xa9llo\n"q"\\\x00\x01'), '"héllo\\n\\"q\\"\\\\\\0\\x01"')
check(deox_quote(b'h\xc3\xa9', None, True), '"h\\u{E9}"')
check(deox_quote(b'\xff\xc3'), '"\\xff\\xc3"')
check(deox_quote(b'abc', 10), '"abc"... (10 bytes)')
check(deox_duration(0), "0s")
check(deox_duration(90500000000), "1m30.5s")
check(deox_duration(3600 * 10**9), "1h0m0s")
check(deox_duration(20000000), "20ms")
check(deox_duration(1500), "1.5us")
check(deox_duration(-7), "-7ns")
check(deox_date(1970, 1, 2, 2, 1, 1, 0, 3600), "1970-01-02T02:01:01+01:00")
check(deox_date(2026, 11, 19, 0, 0, 0, 500000000, 0), "2026-11-19T00:00:00.5Z")
check(deox_date(2026, 1, 1, 0, 0, 0, 0, -19800), "2026-01-01T00:00:00-05:30")
check(deox_float_text(deox_half(0x2e66, False)), "0.0999756")
check(deox_float_text(deox_half(0x3dcd, True)), "0.100098")
check(deox_float_text(deox_half(0xfc00, False)), "-inf")
check(deox_float_text(deox_half(0x0001, False)), "5.96046e-08")
check(deox_source_local("total_1"), "total")
check(deox_source_local("l_Total_12"), "Total")
check(deox_source_local("p_20"), "p")
check(deox_source_local("t12"), None)
check(deox_source_local("pad_"), None)
check(deox_source_local("p_n_1", True), "n_1")
check(deox_source_local("self", True), "self")

info = DeoxInfo()
info.add(b'{"types":{"dxt_P":{"n":"P","k":"struct","f":[["m_x","x"]]}},"funcs":{"dxe_main_f_go":{"n":"main.go"},"dxf_first__int":{"n":"main.first[int]"},"dxf_first__string":{"n":"main.first[string]"},"dxfr_go_":{"n":"main.go"}}}\0\0 not json \0')
check(sorted(info.types), ["dxt_P"])
check(deox_source_function(info, "dxe_main_f_go"), "main.go")
check(deox_source_function(info, "ll_dxe_main_f_go"), "main.go")
check(deox_source_function(info, "dxc_fn3"), "<closure 3>")
check(deox_source_function(info, "dxc_fnll3"), "<closure 3>")
check(deox_source_function(info, "dxc_c3"), "<closure 3>")
check(deox_source_function(info, "dx_park"), None)
check(info.c_names("main.go"), ["dxe_main_f_go"])
check(info.c_names("main.first"), ["dxf_first__int", "dxf_first__string"])
check(info.c_names("main.nothing"), [])
check(deox_is_runtime_function("dx_park", "/x/deox.c"), True)
check(deox_is_runtime_function("dxv_Named_Dog_name", "/x/main.dx.c"), True)
check(deox_is_runtime_function("epoll_wait", "../sysdeps/epoll_wait.c"), False)

layout = DeoxLayout([2, 32, 0, 1, 2, 3, 0, 1, 2, 3, 4, 5, 6, 7, 8, 0])
assert layout.ok
check(layout.waiting(1, 0x10), "chan send on 0x10")
check(layout.waiting(3, 2), "select on 2 channel operations")
check(layout.waiting(6, 5 << 2 | 2), "descriptor 5, to write")
check(layout.waiting(5, 0), "sleep")
assert not DeoxLayout([3] + [0] * 15).ok

import sys
if len(sys.argv) > 1:
    blob = deox_read_elf_section(sys.argv[1], ".debug_gdb_scripts")
    assert blob[:1] == b"\x04" and b"deox_gdb.py\n" in blob[:32] and blob.endswith(b"\0"), blob[:64]
    check(deox_read_elf_section(sys.argv[1], ".no_such_section"), b"")
check(deox_read_elf_section(sys.argv[0]), b"")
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
		src, obj := filepath.Join(dir, "dxdbg.c"), filepath.Join(dir, "dxdbg.o")
		if err := os.WriteFile(src, []byte(GDBSectionC()), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(target.HostCCEnv(target.OnPath), "-std=gnu11", "-Wall", "-Werror", "-c", "-o", obj, src).CombinedOutput(); err != nil {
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
		if !strings.Contains(text, "class DeoxFormatter(") || !strings.Contains(text, "deox-tasks") {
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
