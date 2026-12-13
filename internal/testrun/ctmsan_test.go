package testrun

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

// msanFlags build a test binary for TestCtMsan: MemorySanitizer, with
// std/internal/ct's marks compiled in as its own (DX_CT_MSAN).
//
//   - -fno-sanitize-memory-param-retval: clang's default since 16
//     reports a marked value where it is passed to a function; a report
//     is wanted where a secret is branched on or makes an address, as
//     Memcheck makes it.
//   - -fsanitize-recover=memory: every report, not only the first.
//   - -sanitizer-early-opt-ep: the instrumentation is put in at the
//     start of clang's optimisation passes rather than at their end. At
//     the end, at -O2, it met a freeze where clang had merged two 32-bit
//     loads of the AES key schedule into one vector load, and
//     MemorySanitizer takes a frozen value to be defined: the round keys
//     of aesgcm_hw lost their secrecy, and a leak indexed by one was not
//     reported.
var msanFlags = []string{
	"-fsanitize=memory", "-fno-sanitize-memory-param-retval", "-fsanitize-recover=memory",
	"-mllvm", "-sanitizer-early-opt-ep", "-g", "-DDX_CT_MSAN",
}

var msanFrame = regexp.MustCompile(`#\d+ 0x[0-9a-f]+ in \S+ (\S+\.dx):(\d+)`)

// ctMsan runs the tests of the package at dir whose names match run,
// built with clang under MemorySanitizer at the release level, with
// lines. It returns, for each test, the place in deox source of
// each report (the innermost frame that is one, or "" when none is),
// and the tests that failed.
func ctMsan(t *testing.T, std, dir, run string) (map[string][]string, []string) {
	t.Helper()
	var out strings.Builder
	opts := Options{
		StdRoot: std,
		CC:      "clang",
		Mode:    "release",
		CFlags:  msanFlags,
		Lines:   true,
		Run:     regexp.MustCompile(run),
		Verbose: true,
		Timeout: 10 * time.Minute,
	}
	res, err := Run(opts, dir, &out)
	if err != nil {
		t.Fatalf("%s: %v\n%s", dir, err, out.String())
	}
	reports := map[string][]string{}
	var failed []string
	test, open := "", false
	for _, line := range strings.Split(out.String(), "\n") {
		if m := vgTestLine.FindStringSubmatch(line); m != nil {
			test, open = m[1], false
			if strings.HasPrefix(line, "FAIL") {
				failed = append(failed, test)
			}
			continue
		}
		switch {
		case strings.Contains(line, "WARNING: MemorySanitizer:"):
			reports[test] = append(reports[test], "")
			open = true
		case strings.Contains(line, "SUMMARY: MemorySanitizer"):
			open = false
		case open:
			if m := msanFrame.FindStringSubmatch(line); m != nil {
				rs := reports[test]
				if rs[len(rs)-1] == "" {
					rs[len(rs)-1] = m[1] + ":" + m[2]
				}
			}
		}
	}
	if res.Passed+res.Failed == 0 {
		t.Fatalf("%s: no test matches %s", dir, run)
	}
	return reports, failed
}

// haveMsan reports whether clang links a program under MemorySanitizer
// here, with every flag of msanFlags.
func haveMsan(t *testing.T) bool {
	if _, err := exec.LookPath("clang"); err != nil {
		return false
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "probe.c")
	if err := os.WriteFile(src, []byte("#include <sanitizer/msan_interface.h>\nint main(void) { int x = 0; __msan_unpoison(&x, sizeof x); return x; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	args := append(append([]string{}, msanFlags...), "-O2", "-o", filepath.Join(dir, "probe"), src)
	return exec.Command("clang", args...).Run() == nil
}

// cpuFlags is the set of features /proc/cpuinfo lists for this
// machine's first processor; nil where there is no such file.
func cpuFlags() map[string]bool {
	data, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return nil
	}
	for _, line := range strings.Split(string(data), "\n") {
		if name, val, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(name) == "flags" {
			set := map[string]bool{}
			for _, f := range strings.Fields(val) {
				set[f] = true
			}
			return set
		}
	}
	return nil
}

// TestCtMsan is TestCtValgrind on the real CPU (docs/secrets.md, "The
// wide kernels on the real CPU"): the memcheck_ tests of std/crypto,
// built under MemorySanitizer with their marks as its own, report every
// branch and every address that depends on a secret, on the paths the
// tests take, at full speed and on every instruction the machine has.
// Valgrind's CPU has no AVX-512, VAES or VPCLMULQDQ, so this is the run
// that reaches the widest kernels of aesgcm_hw, poly1305 and chacha,
// where the machine has them; what it has is logged.
//
// The instrument is held to its fixtures first, as Memcheck is, and to
// a leak planted by a round key in a wide CTR kernel of aesgcm_hw: a
// copy of std with the leak in ctr512 (AVX-512 and VAES) or in ctr256
// (VAES) must be reported by aes's memcheck_modes, where the machine
// runs that kernel. CI's runners have VAES and no AVX-512: ctr256's
// plant is the one that must be reported there (ci.yml's ct-msan job).
//
// It needs clang with MemorySanitizer's runtime, and runs when
// DEOX_CT_MSAN is set.
func TestCtMsan(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the memcheck_ tests of std/crypto under MemorySanitizer")
	}
	// Asked for: ci.yml's ct-msan job asks, with the clang it knows to
	// run it (scripts/test.sh ci-job ct-msan).
	if os.Getenv("DEOX_CT_MSAN") == "" {
		t.Skip("set DEOX_CT_MSAN=1 to run the memcheck_ tests under MemorySanitizer")
	}
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("MemorySanitizer runs on Linux, amd64 and arm64")
	}
	if !haveMsan(t) {
		t.Skip("no clang that links under MemorySanitizer")
	}
	t.Setenv("MSAN_OPTIONS", "halt_on_error=0")
	flags := cpuFlags()
	var have []string
	for _, f := range []string{"aes", "pclmulqdq", "avx2", "avx512f", "avx512bw", "avx512vl", "vaes", "vpclmulqdq"} {
		if flags[f] {
			have = append(have, f)
		}
	}
	t.Logf("this CPU has: %s", strings.Join(have, " "))
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("fixtures", func(t *testing.T) {
		t.Parallel()
		reports, failed := ctMsan(t, std, filepath.Join(std, "internal/ct"), ".")
		for _, test := range []string{"leaks_by_branch", "leaks_by_index"} {
			found := false
			for _, at := range reports[test] {
				found = found || strings.Contains(at, "internal/ct/ct_test.dx:")
			}
			if !found {
				t.Errorf("%s: nothing reported in ct_test.dx: %v", test, reports[test])
			}
		}
		for _, test := range []string{"marks_change_no_value", "masked_is_quiet", "masked_lanes_are_quiet", "masked_moves_are_quiet"} {
			if len(reports[test]) > 0 {
				t.Errorf("%s: %v, want no report", test, reports[test])
			}
		}
		for _, test := range failed {
			if test != "leaks_by_branch" && test != "leaks_by_index" {
				t.Errorf("%s failed", test)
			}
		}
	})
	// std/internal/strbuf's room poisons the bytes it gives (#1459): a
	// byte committed without having been written is reported where it
	// is read, and bytes written in full are quiet. open512 stores its
	// turns through it, so this is what holds a byte it failed to write.
	t.Run("strbuf", func(t *testing.T) {
		t.Parallel()
		reports, _ := ctMsan(t, std, filepath.Join(std, "internal/strbuf"), "^memcheck_")
		found := false
		for _, at := range reports["memcheck_room_unwritten_is_reported"] {
			found = found || strings.Contains(at, "internal/strbuf/memcheck_test.dx:")
		}
		if !found {
			t.Errorf("memcheck_room_unwritten_is_reported: nothing reported in memcheck_test.dx: %v", reports["memcheck_room_unwritten_is_reported"])
		}
		if r := reports["memcheck_room_written_is_quiet"]; len(r) > 0 {
			t.Errorf("memcheck_room_written_is_quiet: %v, want no report", r)
		}
	})
	// What the kernels see: the CPU's features less what DEOX_CPU takes
	// away (docs/hwcrypto.md), so that DEOX_CPU=-avx512 runs ctr256's
	// plant on a machine that has AVX-512.
	avx512 := flags["avx512f"] && flags["avx512bw"] && flags["avx512vl"]
	vaes := flags["vaes"]
	for _, m := range strings.Split(os.Getenv("DEOX_CPU"), ",") {
		switch strings.TrimSpace(m) {
		case "none":
			avx512, vaes = false, false
		case "-avx512":
			avx512 = false
		case "-vaes":
			vaes = false
		}
	}
	for _, k := range []struct {
		name, fn string
		runs     bool // the CPU runs the kernel: aesgcm_hw.ctr picks it
		why      string
	}{
		{"planted", `@cpu("aes", "vaes", "avx512") fn ctr512(`, avx512 && vaes, "ctr512 runs only where the CPU has AVX-512 and VAES"},
		{"planted256", `@cpu("aes", "vaes") fn ctr256(`, !avx512 && vaes, "ctr256 runs only where the CPU has VAES and not AVX-512"},
	} {
		t.Run(k.name, func(t *testing.T) {
			if runtime.GOARCH != "amd64" || !k.runs {
				t.Skip(k.why)
			}
			t.Parallel()
			planted := plantedStd(t, std, k.fn)
			reports, _ := ctMsan(t, planted, filepath.Join(planted, "crypto/aes"), "^memcheck_modes$")
			found := false
			for _, at := range reports["memcheck_modes"] {
				found = found || strings.HasSuffix(strings.SplitN(at, ":", 2)[0], "aesgcm_hw/hw_amd64.dx")
			}
			if !found {
				t.Errorf("the leak planted in %s is not reported: %v", k.fn, reports["memcheck_modes"])
			}
		})
	}
	files, err := filepath.Glob(filepath.Join(std, "crypto/*/memcheck_test.dx"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no memcheck_test.dx under std/crypto: %v", err)
	}
	sort.Strings(files)
	for _, f := range files {
		dir := filepath.Dir(f)
		pkg := filepath.Base(dir)
		t.Run(pkg, func(t *testing.T) {
			if libs := needsLibrary[pkg]; len(libs) > 0 && !haveLibraries(libs) {
				t.Skipf("std/crypto/%s links lib%s, which this machine does not have", pkg, strings.Join(libs, " and lib"))
			}
			t.Parallel()
			reports, failed := ctMsan(t, std, dir, "^memcheck_")
			if len(failed) > 0 {
				t.Errorf("failed: %v", failed)
			}
			var names []string
			for name := range reports {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				t.Errorf("%s: MemorySanitizer reports a secret reaching a branch or an address at %s", name, strings.Join(reports[name], ", "))
			}
		})
	}
}

// plantedStd copies the standard library at std into a directory of the
// test's, with a leak planted in the aesgcm_hw kernel that starts with
// fn, ctr512 or ctr256: a store whose
// address is a byte of the second round key, once a group, into an
// array that aes's memcheck_modes then reads, so that the store stays.
func plantedStd(t *testing.T, std, fn string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "std")
	err := filepath.WalkDir(std, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(std, path)
		if err != nil {
			return err
		}
		to := filepath.Join(root, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(to, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	kernel := filepath.Join(root, "crypto/internal/aesgcm_hw/hw_amd64.dx")
	src, err := os.ReadFile(kernel)
	if err != nil {
		t.Fatal(err)
	}
	const loop = "    while at < n {\n"
	s := string(src)
	at := strings.Index(s, fn)
	if at < 0 {
		t.Fatalf("no %s in %s", fn, kernel)
	}
	in := strings.Index(s[at:], loop)
	if in < 0 {
		t.Fatalf("no loop in %s of %s", fn, kernel)
	}
	in += at + len(loop)
	s = s[:at] + "let mut PLANTED = [256]u8{}\n\n" + s[at:in] + "        PLANTED[rk[1][5] as int] = 1\n" + s[in:]
	s += "\npub fn planted() -> u64 {\n    let mut n: u64 = 0\n    for i in 0..256 as int { n += PLANTED[i] as u64 }\n    return n\n}\n"
	if err := os.WriteFile(kernel, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	test := filepath.Join(root, "crypto/aes/memcheck_test.dx")
	src, err = os.ReadFile(test)
	if err != nil {
		t.Fatal(err)
	}
	s = strings.Replace(string(src), "import \"internal/ct\"\n", "import \"internal/ct\"\nimport \"crypto/internal/aesgcm_hw\"\n", 1)
	end := strings.LastIndex(s, "}")
	if !strings.Contains(s, "crypto/internal/aesgcm_hw") || end < 0 {
		t.Fatalf("cannot read the planted array from %s", test)
	}
	s = s[:end] + "    println(f\"planted {aesgcm_hw.planted()}\")\n}\n"
	if err := os.WriteFile(test, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}
