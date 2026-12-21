package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSecretsMLKEM holds std/crypto/mlkem to the rules of Secret[T]
// (docs/postquantum.md): the package checks clean, and the two
// mistakes that broke implementations of ML-KEM are refused in a copy
// of it, each with the one error that says why. KyberSlash divided a
// secret by q in compression, and a decapsulation that picks its
// result by a branch on the comparison of ciphertexts shows in the
// time taken which one it picked.
func TestSecretsMLKEM(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(stdRoot, "crypto", "mlkem", "mlkem.dx"))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		m    funcMutation
		want string
	}{
		{"as written", funcMutation{}, ""},
		// compress's whole body, whatever it is today, becomes a
		// division by q: the case needs of compress only its parameters.
		{"compression by division",
			funcMutation{header: "fn compress(", new: "    let dividend = x as u32 << d as u32\n    return u16.truncate((u32.wrapping_add(dividend, 1664) / 3329) & ((1 << d as u32) - 1))\n"},
			"u32.wrapping_add(dividend, 1664) / 3329 divides a secret, and a division takes a time that depends on its operands on most processors, which is how KyberSlash read keys; a division by a constant power of two is a shift and its remainder a mask, and anything else is computed by multiplication"},
		// Within decaps alone, the pick of the result by the mask becomes
		// a branch on the comparison.
		{"selection by a branch",
			funcMutation{header: "fn (dk: Dk[K]) decaps(",
				old: "    for i in 0..32 as int { out[i] = subtle.choose_secret(same, kr[i], rejected[i]) }\n",
				new: "    if same == 0xff {\n        for i in 0..32 as int { out[i] = kr[i] }\n    } else {\n        out = rejected\n    }\n"},
			"if takes a bool, and same == 0xff is a Secret[u8]: a branch on a secret shows in the time taken. Keep both results and pick one with subtle.choose_secret(m, a, b), where m is the comparison itself; or declassify(same == 0xff) != 0, where the outcome is public"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text := string(src)
			if tc.m.header != "" {
				text = mutateFunc(t, "mlkem.dx", text, tc.m)
			}
			// The package's directory, with this file in place of
			// mlkem.dx: checked as the standard library's, which may
			// import crypto/internal.
			dir, err := filepath.Abs(filepath.Join(stdRoot, "crypto", "mlkem"))
			if err != nil {
				t.Fatal(err)
			}
			overlay := map[string][]byte{filepath.Join(dir, "mlkem.dx"): []byte(text)}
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
