package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSecretsMLDSA holds std/crypto/mldsa to the rules of Secret[T]
// (docs/postquantum.md): the package checks clean, and two mistakes an
// implementation of ML-DSA can make are refused in a copy of it, each
// with the one error that says why. Decompose divides by 2γ2, which
// written as a division on a secret takes a time that depends on it;
// and the decision to keep a candidate signature, taken by a branch on
// the mask of its checks, would not show in a grep for declassify.
func TestSecretsMLDSA(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(stdRoot, "crypto", "mldsa", "mldsa.dx"))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		m    funcMutation
		want string
	}{
		{"as written", funcMutation{}, ""},
		// high_bits's whole body, whatever it is today, becomes a
		// division by 2 γ2: the case needs of it only its parameters.
		{"decompose by division",
			funcMutation{header: "fn high_bits(", new: "    return (u32.wrapping_add(r, gamma2 - 1) / (2 * gamma2)) & 15\n"},
			"u32.wrapping_add(r, gamma2 - 1) / (2 * gamma2) divides a secret, and a division takes a time that depends on its operands on most processors, which is how KyberSlash read keys; a division by a constant power of two is a shift and its remainder a mask, and anything else is computed by multiplication"},
		// Within sign_mu_in alone, the decision to keep a candidate becomes
		// a branch on the mask of its checks.
		{"acceptance by a branch",
			funcMutation{header: "fn (sk: Sk[K, L]) sign_mu_in(", old: "        if accepted(bad == 0) {\n", new: "        if bad == 0 {\n"},
			"if takes a bool, and bad == 0 is a Secret[u32]: a branch on a secret shows in the time taken. Keep both results and pick one with subtle.choose_secret(m, a, b), where m is the comparison itself; or declassify(bad == 0) != 0, where the outcome is public"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text := string(src)
			if tc.m.header != "" {
				text = mutateFunc(t, "mldsa.dx", text, tc.m)
			}
			// The package's directory, with this file in place of
			// mldsa.dx: checked as the standard library's, which may
			// import crypto/internal.
			dir, err := filepath.Abs(filepath.Join(stdRoot, "crypto", "mldsa"))
			if err != nil {
				t.Fatal(err)
			}
			overlay := map[string][]byte{filepath.Join(dir, "mldsa.dx"): []byte(text)}
			_, errs := CheckDir(Config{StdRoot: stdRoot, Overlay: overlay}, dir)
			var msgs []string
			for _, e := range errs {
				msgs = append(msgs, e.Msg)
			}
			if tc.want == "" {
				if len(msgs) > 0 {
					t.Errorf("want no error, got:\n%s", strings.Join(msgs, "\n"))
				}
				return
			}
			if len(msgs) != 1 || msgs[0] != tc.want {
				t.Errorf("want the one error\n%s\ngot:\n%s", tc.want, strings.Join(msgs, "\n"))
			}
		})
	}
}
