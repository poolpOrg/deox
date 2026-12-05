package testrun

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// cpuNames are std/internal/cpu's features, in its order.
var cpuNames = []string{"aes", "clmul", "sha1", "sha2", "sha512", "sha3"}

// hostCPU is what the system says of the features, read apart from the
// runtime: /proc/cpuinfo's flags on Linux, sysctl on macOS. ok is false
// on a system the test cannot ask.
func hostCPU(t *testing.T) (have map[string]bool, ok bool) {
	t.Helper()
	have = map[string]bool{}
	switch runtime.GOOS {
	case "linux":
		data, err := os.ReadFile("/proc/cpuinfo")
		if err != nil {
			return nil, false
		}
		// amd64's line is flags, arm64's Features. An emulator's
		// /proc/cpuinfo may be another architecture's: Rosetta's under
		// Linux is the arm64 kernel's, and says nothing of its cpuid.
		key := map[string]string{"amd64": "flags", "arm64": "Features"}[runtime.GOARCH]
		var flags map[string]bool
		for _, line := range strings.Split(string(data), "\n") {
			k, v, found := strings.Cut(line, ":")
			if found && strings.TrimSpace(k) == key {
				flags = map[string]bool{}
				for _, f := range strings.Fields(v) {
					flags[f] = true
				}
				break
			}
		}
		if flags == nil {
			return nil, false
		}
		switch runtime.GOARCH {
		case "amd64":
			shuffles := flags["ssse3"] && flags["sse4_1"]
			have["aes"] = flags["aes"]
			have["clmul"] = flags["pclmulqdq"]
			have["sha1"] = flags["sha_ni"] && shuffles
			have["sha2"] = flags["sha_ni"] && shuffles
			// The build's compiler must know SHA512 as well, which
			// gcc 13 does not (deox_core.h); a machine with it is
			// tested with a newer one.
			have["sha512"] = flags["sha512"] && flags["avx2"]
		case "arm64":
			for _, n := range []string{"aes", "sha1", "sha2", "sha512", "sha3"} {
				have[n] = flags[n]
			}
			have["clmul"] = flags["pmull"]
		default:
			return nil, false
		}
	case "darwin":
		sysctl := func(name string) string {
			out, err := exec.Command("sysctl", "-n", name).Output()
			if err != nil {
				return ""
			}
			return strings.TrimSpace(string(out))
		}
		switch runtime.GOARCH {
		case "arm64":
			for n, feat := range map[string]string{"aes": "FEAT_AES", "clmul": "FEAT_PMULL", "sha1": "FEAT_SHA1", "sha2": "FEAT_SHA256", "sha512": "FEAT_SHA512", "sha3": "FEAT_SHA3"} {
				have[n] = sysctl("hw.optional.arm."+feat) == "1"
			}
		case "amd64":
			f := map[string]bool{}
			for _, w := range strings.Fields(sysctl("machdep.cpu.features") + " " + sysctl("machdep.cpu.leaf7_features")) {
				f[w] = true
			}
			have["aes"] = f["AES"]
			have["clmul"] = f["PCLMULQDQ"]
			have["sha1"] = f["SHA"] && f["SSSE3"] && f["SSE4.1"]
			have["sha2"] = have["sha1"]
		default:
			return nil, false
		}
	default:
		return nil, false
	}
	return have, true
}

// TestCpuWord holds std/internal/cpu's answers to what the host says,
// then to what DEOX_CPU leaves of them (docs/hwcrypto.md, step 1). CC is
// set so that the build is not tcc's, which answers none.
func TestCpuWord(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	t.Setenv("CC", hostCC())
	t.Setenv("DEOX_TCC", "")
	host, ok := hostCPU(t)
	if !ok {
		t.Skipf("no way to ask %s/%s for its CPU's features apart from the runtime", runtime.GOOS, runtime.GOARCH)
	}
	want := func(without ...string) string {
		var names []string
		for _, n := range cpuNames {
			if host[n] && !strings.Contains(" "+strings.Join(without, " ")+" ", " "+n+" ") {
				names = append(names, n)
			}
		}
		return strings.Join(names, " ")
	}
	for _, c := range []struct {
		env, want, stderr string
	}{
		{"", want(), ""},
		{"none", "", ""},
		{"-aes", want("aes"), ""},
		{"-aes,-sha2,-sha3", want("aes", "sha2", "sha3"), ""},
		{"-clmul,bogus,+aes", want("clmul"), `DEOX_CPU: "bogus" is not -aes, -clmul, -sha1, -sha2, -sha512, -sha3, -vaes, -vclmul, -avx512, -avx2, -bmi2, -adx or none; it is ignored`},
	} {
		t.Run("DEOX_CPU="+c.env, func(t *testing.T) {
			t.Setenv("DEOX_CPU", c.env) // empty takes nothing away
			t.Setenv("DEOX_CPU_WANT", c.want)
			var out strings.Builder
			res, err := Run(Options{StdRoot: "../../std", Timeout: time.Minute, Verbose: true}, "../../std/internal/cpu", &out)
			if err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			if res.Failed != 0 || res.Passed == 0 {
				t.Errorf("%d passed, %d failed:\n%s", res.Passed, res.Failed, out.String())
			}
			if c.stderr != "" && !strings.Contains(out.String(), c.stderr) {
				t.Errorf("the output lacks %q:\n%s", c.stderr, out.String())
			}
		})
	}
}

// cpuKernels are the packages with kernels on the CPU's instructions,
// and the DEOX_CPU masks their tests run under: as the machine has
// them, and with each feature the package chooses by taken away, so
// that on a machine with the instructions both paths run on the same
// vectors (docs/hwcrypto.md, "Testing both paths").
var cpuKernels = []struct {
	pkg   string
	masks []string
}{
	{"crypto/sha256", []string{"", "-sha2", "none"}},
	{"crypto/sha1", []string{"", "-sha1", "none"}},
	{"crypto/sha512", []string{"", "-sha512", "-bmi2", "-avx2", "none"}},
	{"crypto/sha3", []string{"", "-sha3", "none"}},
	{"crypto/aes", []string{"", "-avx512", "-vaes", "-aes", "none"}},
	{"crypto/internal/polyval", []string{"", "-avx512", "-vclmul", "-clmul", "none"}},
	{"crypto/aesgcmsiv", []string{"", "-avx512", "-vaes,-vclmul", "-clmul", "-aes", "none"}},
	{"crypto/aesgcm", []string{"", "-avx512", "-vaes,-vclmul", "-aes", "-clmul", "-aes,-clmul"}},
	{"crypto/internal/aesgcm_hw", []string{"", "-avx512", "none"}},
	{"crypto/internal/chacha", []string{"", "-avx512", "-avx512,-avx2", "none"}},
	{"crypto/chacha20", []string{"", "-avx512", "-avx512,-avx2"}},
	{"crypto/poly1305", []string{"", "-avx2"}},
	{"crypto/chacha20poly1305", []string{"", "-avx512", "-avx512,-avx2"}},
	{"crypto/curve25519", []string{"", "-adx", "-bmi2", "none"}},
	{"crypto/x25519", []string{"", "-adx", "none"}},
	{"crypto/internal/keccak4", []string{"", "-avx2", "none"}},
	{"crypto/mlkem", []string{"", "-avx2"}},
	{"crypto/mldsa", []string{"", "-avx2"}},
}

// TestCpuKernels runs each package of cpuKernels under each of its
// masks.
func TestCpuKernels(t *testing.T) {
	if testing.Short() {
		t.Skip("the std packages run in the long tests")
	}
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	t.Setenv("CC", hostCC())
	t.Setenv("DEOX_TCC", "")
	for _, k := range cpuKernels {
		for _, mask := range k.masks {
			t.Run(k.pkg+"/DEOX_CPU="+mask, func(t *testing.T) {
				t.Setenv("DEOX_CPU", mask)
				var out strings.Builder
				// Absolute, so that the package is seen to be std's and
				// may import internal/cpu.
				std, err := filepath.Abs("../../std")
				if err != nil {
					t.Fatal(err)
				}
				res, err := Run(Options{StdRoot: std, Timeout: 5 * time.Minute}, filepath.Join(std, k.pkg), &out)
				if err != nil {
					t.Fatalf("%v\n%s", err, out.String())
				}
				if res.Failed != 0 || res.Passed == 0 {
					t.Errorf("%d passed, %d failed:\n%s", res.Passed, res.Failed, out.String())
				}
			})
		}
	}
}
