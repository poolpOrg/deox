package cgen

import (
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// ifacePinSource passes a value that holds a secret straight from a
// call to an interface method: a struct with something to drop (Cipher)
// and a trivial one (Words).
const ifacePinSource = `
struct Words {
    @secret k: [60]u64
}

struct Cipher {
    keys: Words
    id: int
}

fn (c: own Cipher) drop() {
    if c.id < 0 { println("never") }
}

@noinline fn words(b: u64) -> Words {
    let mut w = Words{ k: [60]u64{} }
    for i in 0..60 { w.k[i] = b | (i as u64) }
    return w
}

@noinline fn mk(b: u64) -> Cipher => Cipher{ keys: words(b), id: 1 }

interface Check {
    fn check(w: Words, b: u64) -> int
    fn check_cipher(c: Cipher, b: u64) -> int
}

struct Plain {
    n: int
}

fn (p: Plain) check(w: Words, b: u64) -> int => (w.k[1] ^ b) as int
fn (p: Plain) check_cipher(c: Cipher, b: u64) -> int => (c.keys.k[1] ^ b) as int

@noinline fn through_words(b: u64) -> int {
    let c: Check = Plain{ n: 1 }
    return c.check(words(b), b)
}

@noinline fn through_cipher(b: u64) -> int {
    let c: Check = Plain{ n: 1 }
    return c.check_cipher(mk(b), b)
}

fn main() { println(f"{through_words(1)} {through_cipher(1)}") }
`

// TestIfacePinnedArgWiped holds that an interface call's argument that
// holds a secret, pinned in a temporary of the statement's before the
// call (pinNow), is wiped where the statement ends, whether its type has
// something to drop or not (#1725, group 3). The residue test cannot
// hold this one under every compiler: gcc 13 keeps the pinned copy of a
// Cipher at -O2 (CI's TestSecretFlows, cipher_iface), gcc 16 and clang
// 23 do not; so the generated C is read.
func TestIfacePinnedArgWiped(t *testing.T) {
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "ifacepin.dx", []byte(ifacePinSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	for _, m := range []string{"check", "check_cipher"} {
		call := regexp.MustCompile(`->m_` + m + `\([^,]+, (o\d+),`).FindStringSubmatch(c)
		if call == nil {
			t.Errorf("%s: no call through the method table with a pinned argument", m)
			continue
		}
		o := call[1]
		if !strings.Contains(c, "__auto_type "+o+" = ") {
			t.Errorf("%s: the argument %s is not a pinned temporary", m, o)
		}
		if !strings.Contains(c, "dx_ct_wipe(&"+o+", sizeof "+o+");") {
			t.Errorf("%s: the pinned argument %s is not wiped", m, o)
		}
	}
}
