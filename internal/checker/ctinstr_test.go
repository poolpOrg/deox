package checker

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestCtInstr holds the checker to @ct (docs/secrets.md, step 10): an
// intrinsic of std/internal/cpu marked @ct takes secret lanes and gives
// them back when an operand has them, and public lanes when none has;
// an unmarked one takes public lanes only; and @ct is refused anywhere
// but on such an intrinsic. The cases are checked as a package of the
// standard library, which alone may import internal/cpu, in a copy of
// std's sources.
func TestCtInstr(t *testing.T) {
	root := t.TempDir()
	err := filepath.WalkDir(stdRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".dx") {
			return err
		}
		rel, _ := filepath.Rel(stdRoot, path)
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		to := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		return os.WriteFile(to, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	const head = `import "internal/cpu"
@cpu("aes", "sha2") fn f(s: Simd[Secret[u8], 16], p: Simd[u8, 16], w: Simd[Secret[u32], 4], q: Simd[u32, 4]) {
`
	cases := []struct {
		name, body, want string
	}{
		{"secret in, secret out", `let a: Simd[Secret[u8], 16] = cpu.aesenc(s, p)
    let b: Simd[Secret[u8], 16] = cpu.aesenclast(p, s)`, ""},
		{"public in, public out", `let a: Simd[u8, 16] = cpu.aesenc(p, p)`, ""},
		{"secret out is not public", `let a: Simd[u8, 16] = cpu.aesenc(s, p)`,
			"cannot use cpu.aesenc(s, p), which holds secrets, as Simd[u8, 16] in let; a secret becomes public only through declassify"},
		{"unmarked takes no secret", `let a = cpu.sha256msg1(w, q)`,
			"cannot use w, which holds secrets, as Simd[u32, 4] in argument a of sha256msg1; a secret becomes public only through declassify"},
		{"ct elsewhere", "}\n@ct fn g() {",
			"@ct is for an instruction of std/internal/cpu, a @builtin @cpu function, that runs in time that does not depend on its operands; code written in deox is held to that by Secret[T] (docs/secrets.md)"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(root, "cttest", string(rune('a'+i)))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			src := head + "    " + tc.body + "\n}\n"
			if err := os.WriteFile(filepath.Join(dir, "x_amd64.dx"), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
			tgt := target.Host()
			tgt.Arch = "amd64"
			_, errs := CheckDir(Config{StdRoot: root, Target: tgt}, dir)
			var msgs []string
			for _, e := range errs {
				msgs = append(msgs, e.Msg)
			}
			sort.Strings(msgs)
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
