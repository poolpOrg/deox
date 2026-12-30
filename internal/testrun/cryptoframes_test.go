package testrun

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// cryptoFrames are the packages whose frame tests TestCryptoFrames runs
// (#1760): each one's the_stack_below_..._is_scanned, the number of rows
// it prints, and the CPU masks that move it between its kernels on
// amd64. "" is the machine's own widest path and "none" the portable
// code; the masks between take away what each kernel family needs
// (docs/hwcrypto.md).
var cryptoFrames = []struct {
	pkg   string
	rows  int
	masks []string
	// held: every required field must be clean. New probes start as observations;
	// measured residues retain a finding instead of weakening a clean
	// assertion (docs/crypto-frames.md).
	held bool
}{
	{"chacha20poly1305", 8, []string{"", "-avx512", "-avx512,-avx2", "none"}, true},
	{"poly1305", 4, []string{"", "-avx512", "-avx512,-avx2", "none"}, true},
	{"aesgcmsiv", 16, []string{"", "-avx512", "-vaes,-vclmul", "none"}, true},
	{"hmac", 8, []string{"", "-sha2,-sha512", "-sha2,-sha512,-avx2", "none"}, true},
	{"hkdf", 2, []string{"", "-sha2,-sha512", "-sha2,-sha512,-avx2", "none"}, true},
	{"pbkdf2", 2, []string{"", "-sha2,-sha512", "-sha2,-sha512,-avx2", "none"}, true},
	{"x25519", 1, []string{"", "-adx,-bmi2", "none"}, true},
	{"ed25519", 2, []string{"", "-adx,-bmi2", "none"}, true},
	{"argon2", 4, []string{""}, true},
	// Portable code alone: one path (#1794).
	{"blake2", 40, []string{""}, true},
	{"mldsa", 1, []string{"", "none"}, true},
	{"mlkem", 1, []string{"", "none"}, true},
	{"slhdsa", 1, []string{"", "none"}, true},
	{"x448", 1, []string{"", "none"}, true},
	{"ed448", 1, []string{"", "none"}, true},
	{"ecdh", 1, []string{"", "none"}, true},
	{"ecdsa", 1, []string{"", "none"}, true},
	{"rsa", 1, []string{"", "none"}, true},
	{"aes", 1, []string{"", "none"}, true},
	{"aeskw", 1, []string{"", "none"}, true},
	// The public salt is diagnostic (#1840); hold the password clean.
	{"bcrypt", 1, []string{"", "none"}, true},
	{"scrypt", 1, []string{"", "none"}, true},
	// Keyed and derivation state, including owned XOF snapshots (#1839).
	{"blake3", 100, []string{"", "none"}, true},
	{"password", 1, []string{"", "none"}, true},
	{"hpke", 1, []string{"", "none"}, true},
	{"tls", 1, []string{""}, true},
}

// TestCryptoFrames runs the frame tests of the cryptography other than
// AES-GCM (#1760): after each operation, called from a function that
// holds no secret, how many 16-byte pieces of its key, the keyed state
// it derives and its input are left in the 64 KiB of dead stack below,
// and how deep, read by the copy of std/internal/frames, whose
// control must see a plain function's frame, deep and within 512 bytes
// of the caller's frame (frames.check, its blind zone logged). Each package
// in both backends, fast and release, under each CPU mask that moves it
// between kernels. Every row is logged; held rows are asserted clean: a kernel
// that leaves a key, a keyed state or an input in the dead stack below
// the call fails it (#1760). The C
// compiler is $CC, else cc: a cc first on PATH names clang.
func TestCryptoFrames(t *testing.T) {
	if testing.Short() {
		t.Skip("builds crypto frame probes on both backends and CPU paths")
	}
	if (runtime.GOOS != "linux" && runtime.GOOS != "darwin") || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("the read below a call is of Linux or macOS on amd64 or arm64")
	}
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	if version, err := exec.Command(hostCC(), "--version").CombinedOutput(); err == nil {
		t.Logf("%s/%s: %s", runtime.GOOS, runtime.GOARCH, strings.SplitN(strings.TrimSpace(string(version)), "\n", 2)[0])
	}
	t.Setenv("CC", hostCC())
	t.Setenv("DEOX_TCC", "")
	row := regexp.MustCompile(`(?m)^\s*FRAMES (.+?): (.*) reach (-?\d+) deepest (\d+)$`)
	count := regexp.MustCompile(`([a-z]+) (\d+)`)
	control := regexp.MustCompile(`(?m)^\s*CONTROL deep (true|false) blind (-?\d+)$`)
	for _, p := range cryptoFrames {
		masks := p.masks
		if runtime.GOARCH != "amd64" {
			masks = []string{"", "none"}
		}
		for _, mask := range masks {
			for _, backend := range []string{"c", "llvm"} {
				for _, mode := range []string{"fast", "release"} {
					name := fmt.Sprintf("%s/%s/%s/DEOX_CPU=%s", p.pkg, backend, mode, mask)
					t.Run(name, func(t *testing.T) {
						t.Setenv("DEOX_CPU", mask)
						var out strings.Builder
						res, err := Run(Options{StdRoot: std, Timeout: 5 * time.Minute, Verbose: true, Mode: mode, Backend: backend, Run: regexp.MustCompile(`^the_stack_below_[a-z_]+_is_scanned$`)}, filepath.Join(std, "crypto", p.pkg), &out)
						if err != nil {
							t.Fatalf("%v\n%s", err, out.String())
						}
						if res.Failed != 0 || res.Passed == 0 {
							t.Fatalf("%d passed, %d failed:\n%s", res.Passed, res.Failed, out.String())
						}
						rows := row.FindAllStringSubmatch(out.String(), -1)
						if len(rows) != p.rows {
							t.Fatalf("%d rows, want %d:\n%s", len(rows), p.rows, out.String())
						}
						// The read's blind zone in this build, which
						// frames.check holds within 512 bytes.
						if c := control.FindStringSubmatch(out.String()); c != nil {
							t.Logf("control: deep end seen %s, blind to the first %s bytes", c[1], c[2])
						} else {
							t.Errorf("no CONTROL line:\n%s", out.String())
						}
						for _, r := range rows {
							// The read must cover where the helper's own
							// calls began (frames.reach), or the row is
							// an absence of nothing: AES-GCM's was blind
							// under LLVM (#2395). A row read from a task
							// stack has no helper on it.
							reach, _ := strconv.Atoi(r[3])
							if reach < 0 || reach > 32768 {
								if !strings.Contains(r[1], "task stack") || reach >= 0 {
									t.Errorf("the read does not cover the call's own calls (#2395): %s: reach %s", r[1], r[3])
								}
							}
							left, required := 0, 0
							for _, c := range count.FindAllStringSubmatch(r[2], -1) {
								n, _ := strconv.Atoi(c[2])
								left += n
								// Bcrypt salts are public and returned in the encoded hash.
								// Keep their residue visible without dropping the password
								// assertion along with it (#1840).
								if p.pkg != "bcrypt" || c[1] != "salt" {
									required += n
								}
							}
							mark := "clean"
							if left > 0 {
								mark = "LEFT"
								if p.held && required > 0 {
									t.Errorf("left below the call: %s: %s reach %s deepest %s", r[1], r[2], r[3], r[4])
								}
							}
							t.Logf("%s %s: %s reach %s deepest %s", mark, r[1], r[2], r[3], r[4])
						}
					})
				}
			}
		}
	}
}
