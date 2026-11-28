package cgen

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// acvpDir is the directory TestACVP reads: $DEOX_ACVP, or
// testdata/acvp. It is gen-val/json-files of
// github.com/usnistgov/ACVP-Server, of which the test reads each
// directory's internalProjection.json, the cases with their answers.
func acvpDir() string {
	if dir := os.Getenv("DEOX_ACVP"); dir != "" {
		return dir
	}
	return "testdata/acvp"
}

// acvpFiles are the directories TestACVP runs: how their cases are
// read, and the algorithm as the drivers name it.
var acvpFiles = []struct{ dir, kind, alg string }{
	{"SHA2-224-1.0", "sha", "sha224"},
	{"SHA2-256-1.0", "sha", "sha256"},
	{"SHA2-384-1.0", "sha", "sha384"},
	{"SHA2-512-1.0", "sha", "sha512"},
	{"SHA2-512-224-1.0", "sha", "sha512-224"},
	{"SHA2-512-256-1.0", "sha", "sha512-256"},
	{"SHA3-224-2.0", "sha", "sha3-224"},
	{"SHA3-256-2.0", "sha", "sha3-256"},
	{"SHA3-384-2.0", "sha", "sha3-384"},
	{"SHA3-512-2.0", "sha", "sha3-512"},
	{"SHAKE-128-1.0", "shake", "shake128"},
	{"SHAKE-128-FIPS202", "shake", "shake128"},
	{"SHAKE-256-1.0", "shake", "shake256"},
	{"SHAKE-256-FIPS202", "shake", "shake256"},
	{"HMAC-SHA-1-1.0", "hmac", "sha1"},
	{"HMAC-SHA-1-2.0", "hmac", "sha1"},
	{"HMAC-SHA2-224-1.0", "hmac", "sha224"},
	{"HMAC-SHA2-224-2.0", "hmac", "sha224"},
	{"HMAC-SHA2-256-1.0", "hmac", "sha256"},
	{"HMAC-SHA2-256-2.0", "hmac", "sha256"},
	{"HMAC-SHA2-384-1.0", "hmac", "sha384"},
	{"HMAC-SHA2-384-2.0", "hmac", "sha384"},
	{"HMAC-SHA2-512-1.0", "hmac", "sha512"},
	{"HMAC-SHA2-512-2.0", "hmac", "sha512"},
	{"HMAC-SHA2-512-224-1.0", "hmac", "sha512-224"},
	{"HMAC-SHA2-512-224-2.0", "hmac", "sha512-224"},
	{"HMAC-SHA2-512-256-1.0", "hmac", "sha512-256"},
	{"HMAC-SHA2-512-256-2.0", "hmac", "sha512-256"},
	{"HMAC-SHA3-224-1.0", "hmac", "sha3-224"},
	{"HMAC-SHA3-224-2.0", "hmac", "sha3-224"},
	{"HMAC-SHA3-256-1.0", "hmac", "sha3-256"},
	{"HMAC-SHA3-256-2.0", "hmac", "sha3-256"},
	{"HMAC-SHA3-384-1.0", "hmac", "sha3-384"},
	{"HMAC-SHA3-384-2.0", "hmac", "sha3-384"},
	{"HMAC-SHA3-512-1.0", "hmac", "sha3-512"},
	{"HMAC-SHA3-512-2.0", "hmac", "sha3-512"},
	{"KMAC-128-1.0", "kmac", "kmac128"},
	{"KMAC-256-1.0", "kmac", "kmac256"},
	{"ACVP-AES-ECB-1.0", "aes", "ecb"},
	{"ACVP-AES-CBC-1.0", "aes", "cbc"},
	{"ACVP-AES-CTR-1.0", "aes-ctr", ""},
	{"ACVP-AES-GCM-1.0", "aes-gcm", ""},
	{"KDA-HKDF-Sp800-56Cr1", "kda", ""},
	{"KDA-HKDF-Sp800-56Cr2", "kda", ""},
	{"PBKDF-1.0", "pbkdf", ""},
	{"EDDSA-KeyGen-1.0", "eddsa", "keygen"},
	{"EDDSA-SigGen-1.0", "eddsa", "sign"},
	{"EDDSA-SigVer-1.0", "eddsa", "verify"},
}

// acvpHashes are the drivers' names of the hashes ACVP names in
// hmacAlg.
var acvpHashes = map[string]string{
	"SHA-1": "sha1", "SHA2-224": "sha224", "SHA2-256": "sha256",
	"SHA2-384": "sha384", "SHA2-512": "sha512", "SHA2-512/224": "sha512-224",
	"SHA2-512/256": "sha512-256", "SHA3-224": "sha3-224", "SHA3-256": "sha3-256",
	"SHA3-384": "sha3-384", "SHA3-512": "sha3-512",
}

// acvpCase is one case of an ACVP file as a line for a driver, and
// what the answer must be.
type acvpCase struct {
	id, driver, line string
	// size is the length in bytes of a large data test's message, which
	// runs in a process and a subtest of its own; 0 for any other case.
	size int
	want string
	// match is whether the driver's answer is right; nil is an answer
	// of exactly want.
	match func(got string) bool
}

// acvpCases reads ACVP files into cases, and counts the cases it does
// not run by the reason.
type acvpCases struct {
	t       *testing.T
	cases   []acvpCase
	read    int
	skipped map[string]int
}

func (r *acvpCases) skip(why string) { r.skipped[why]++ }

func (r *acvpCases) add(c acvpCase) { r.cases = append(r.cases, c) }

// An object of an ACVP file. Numbers are float64, which holds the
// lengths of these files, the largest 2^36 bits, exactly.
type acvpObj = map[string]any

func aStr(m acvpObj, k string) string { s, _ := m[k].(string); return s }

func aNum(m acvpObj, k string) (int, bool) {
	f, ok := m[k].(float64)
	return int(f), ok
}

func aBool(m acvpObj, k string) bool { b, _ := m[k].(bool); return b }

func aObj(m acvpObj, k string) acvpObj { o, _ := m[k].(map[string]any); return o }

func aList(m acvpObj, k string) []acvpObj {
	var out []acvpObj
	l, _ := m[k].([]any)
	for _, x := range l {
		if o, ok := x.(map[string]any); ok {
			out = append(out, o)
		}
	}
	return out
}

// aBytes is the first bits of a hex field as a field of a driver's
// line, and false when bits is not a whole number of bytes: ACVP gives
// lengths in bits, and std takes bytes. An empty message is written
// "00" with a length of 0.
func aBytes(h string, bits int) (string, bool) {
	if bits%8 != 0 || len(h) < bits/4 {
		return "", false
	}
	return hexField(strings.ToLower(h[:bits/4])), true
}

// aField is a hex field of a line, whole.
func aField(h string) string { return hexField(strings.ToLower(h)) }

// aBits is the length in bits that an object gives under key, or else
// the length of the hex field the length is of.
func aBits(m acvpObj, key, field string) int {
	if n, ok := aNum(m, key); ok {
		return n
	}
	return 4 * len(aStr(m, field))
}

// okWant is the answer of a driver that gives hex: lowercase, and
// "ok" alone for no bytes.
func okWant(h string) string { return strings.TrimSpace("ok " + strings.ToLower(h)) }

// okJoined is the answer of a Monte Carlo test, the results of a key
// of each iteration joined by commas.
func okJoined(results []acvpObj, key string) string {
	var parts []string
	for _, r := range results {
		parts = append(parts, strings.ToLower(aStr(r, key)))
	}
	return "ok " + strings.Join(parts, ",")
}

// passed is the match of a validation case: the driver's answer is
// the file's exactly when the file says the answer is right.
func passed(want string, ok bool) func(string) bool {
	return func(got string) bool { return (got == want) == ok }
}

func (r *acvpCases) file(kind, alg string, groups []acvpObj) {
	for _, g := range groups {
		tt := aStr(g, "testType")
		for _, c := range aList(g, "tests") {
			r.read++
			id, _ := aNum(c, "tcId")
			cs := acvpCase{id: fmt.Sprintf("group %v case %d (%s)", g["tgId"], id, tt)}
			if !r.one(kind, alg, tt, g, c, &cs) {
				continue
			}
			r.add(cs)
		}
	}
}

// one makes the case c of the group g, or counts it as skipped and
// returns false.
func (r *acvpCases) one(kind, alg, tt string, g, c acvpObj, cs *acvpCase) bool {
	t := r.t
	unknown := func() bool {
		t.Errorf("%s: a test type the test does not know", cs.id)
		return false
	}
	switch kind {
	case "sha":
		cs.driver = "acvp"
		bits, _ := aNum(c, "len")
		switch tt {
		case "AFT", "MCT":
			msg, ok := aBytes(aStr(c, "msg"), bits)
			if !ok {
				r.skip("a message of bits, not bytes")
				return false
			}
			if tt == "AFT" {
				cs.line, cs.want = strings.Join([]string{"hash", alg, msg}, " "), okWant(aStr(c, "md"))
				return true
			}
			version := aStr(g, "mctVersion")
			if strings.HasPrefix(alg, "sha3-") {
				version = "sha3"
			}
			cs.line = strings.Join([]string{"mct", alg, msg, version}, " ")
			cs.want = okJoined(aList(c, "resultsArray"), "md")
		case "LDT":
			m := aObj(c, "largeMsg")
			content, _ := aNum(m, "contentLength")
			full, _ := aNum(m, "fullLength")
			field, ok := aBytes(aStr(m, "content"), content)
			if aStr(m, "expansionTechnique") != "repeating" || !ok || full%8 != 0 {
				t.Errorf("%s: a large message the test does not know: %v", cs.id, m)
				return false
			}
			cs.line = strings.Join([]string{"ldt", alg, field, fmt.Sprint(full / 8)}, " ")
			cs.want, cs.size = okWant(aStr(c, "md")), full/8
		default:
			return unknown()
		}
	case "shake":
		cs.driver = "acvp"
		bits, _ := aNum(c, "len")
		msg, ok := aBytes(aStr(c, "msg"), bits)
		switch tt {
		case "AFT", "VOT":
			out, _ := aNum(c, "outLen")
			if !ok || out%8 != 0 {
				r.skip("a message or an output of bits, not bytes")
				return false
			}
			cs.line, cs.want = strings.Join([]string{alg, msg, fmt.Sprint(out / 8)}, " "), okWant(aStr(c, "md"))
		case "MCT":
			lo, _ := aNum(g, "minOutLen")
			hi, _ := aNum(g, "maxOutLen")
			if !ok || lo%8 != 0 || hi%8 != 0 {
				r.skip("a message or an output of bits, not bytes")
				return false
			}
			cs.line = strings.Join([]string{alg + "-mct", msg, fmt.Sprint(lo / 8), fmt.Sprint(hi / 8)}, " ")
			cs.want = okJoined(aList(c, "resultsArray"), "md")
		default:
			return unknown()
		}
	case "hmac":
		if tt != "AFT" {
			return unknown()
		}
		key, ok1 := aBytes(aStr(c, "key"), aBits(c, "keyLen", "key"))
		msg, ok2 := aBytes(aStr(c, "msg"), aBits(c, "msgLen", "msg"))
		mac := strings.ToLower(aStr(c, "mac"))
		if !ok1 || !ok2 || aBits(c, "macLen", "mac")%8 != 0 {
			r.skip("a key, a message or a tag of bits, not bytes")
			return false
		}
		cs.driver, cs.line, cs.want = "macs", strings.Join([]string{"hmac", alg, key, msg}, " "), "ok "+mac+"..."
		cs.match = func(got string) bool { return strings.HasPrefix(got, "ok "+mac) }
	case "kmac":
		if tt != "AFT" && tt != "MVT" {
			return unknown()
		}
		key, ok1 := aBytes(aStr(c, "key"), aBits(c, "keyLen", "key"))
		msg, ok2 := aBytes(aStr(c, "msg"), aBits(c, "msgLen", "msg"))
		n := aBits(c, "macLen", "mac")
		if !ok1 || !ok2 || n%8 != 0 {
			r.skip("a key, a message or a tag of bits, not bytes")
			return false
		}
		custom := aStr(c, "customizationHex")
		if !aBool(g, "hexCustomization") {
			custom = hex.EncodeToString([]byte(aStr(c, "customization")))
		}
		f := []string{alg, key, msg, fmt.Sprint(n / 8), aField(custom)}
		if aBool(g, "xof") {
			f = append(f, "xof")
		}
		cs.driver, cs.line, cs.want = "macs", strings.Join(f, " "), okWant(aStr(c, "mac"))
		if tt == "MVT" {
			cs.match = passed(cs.want, aBool(c, "testPassed"))
		}
	case "pbkdf":
		if tt != "AFT" {
			return unknown()
		}
		h := acvpHashes[aStr(g, "hmacAlg")]
		n, _ := aNum(c, "keyLen")
		iterations, _ := aNum(c, "iterationCount")
		if h == "" || n%8 != 0 {
			r.skip("a hash std does not have, or a key of bits, not bytes")
			return false
		}
		cs.driver = "macs"
		cs.line = strings.Join([]string{"pbkdf2", h, textField(aStr(c, "password")), aField(aStr(c, "salt")), fmt.Sprint(iterations), fmt.Sprint(n / 8)}, " ")
		cs.want = okWant(aStr(c, "derivedKey"))
	case "kda":
		if tt != "AFT" && tt != "VAL" {
			return unknown()
		}
		cs.driver = "macs"
		if p := aObj(c, "kdfMultiExpansionParameter"); p != nil {
			h := acvpHashes[aStr(p, "hmacAlg")]
			var infos []string
			n := -1
			for _, it := range aList(p, "iterationParameters") {
				l, _ := aNum(it, "l")
				if n >= 0 && l != n {
					t.Errorf("%s: expansions of different lengths, which hkdf-multi does not take", cs.id)
					return false
				}
				n = l
				infos = append(infos, aField(aStr(it, "fixedInfo")))
			}
			if h == "" || n%8 != 0 {
				r.skip("a hash std does not have, or a key of bits, not bytes")
				return false
			}
			var dkms []string
			for _, d := range c["dkms"].([]any) {
				dkms = append(dkms, strings.ToLower(d.(string)))
			}
			cs.line = strings.Join([]string{"hkdf-multi", h, aField(aStr(p, "z") + aStr(p, "t")), aField(aStr(p, "salt")), fmt.Sprint(n / 8), strings.Join(infos, ",")}, " ")
			cs.want = "ok " + strings.Join(dkms, ",")
		} else {
			p := aObj(c, "kdfParameter")
			h := acvpHashes[aStr(p, "hmacAlg")]
			n, _ := aNum(p, "l")
			if aStr(p, "fixedInfoPattern") != "uPartyInfo||vPartyInfo||l" || aStr(p, "fixedInputEncoding") != "concatenation" {
				t.Errorf("%s: fixed info the test does not know how to build: %s, %s", cs.id, aStr(p, "fixedInfoPattern"), aStr(p, "fixedInputEncoding"))
				return false
			}
			if h == "" || n%8 != 0 {
				r.skip("a hash std does not have, or a key of bits, not bytes")
				return false
			}
			party := func(k string) string { o := aObj(c, k); return aStr(o, "partyId") + aStr(o, "ephemeralData") }
			info := party("fixedInfoPartyU") + party("fixedInfoPartyV") + fmt.Sprintf("%08x", n)
			cs.line = strings.Join([]string{"hkdf", h, aField(aStr(p, "z") + aStr(p, "t")), aField(aStr(p, "salt")), aField(info), fmt.Sprint(n / 8)}, " ")
			cs.want = okWant(aStr(c, "dkm"))
		}
		if tt == "VAL" {
			cs.match = passed(cs.want, aBool(c, "testPassed"))
		}
	case "aes":
		enc := aStr(g, "direction") == "encrypt"
		in, out, dir := "ct", "pt", "decrypt"
		if enc {
			in, out, dir = "pt", "ct", "encrypt"
		}
		f := []string{alg + "-" + dir, aField(aStr(c, "key"))}
		if alg == "cbc" {
			f = append(f, aField(aStr(c, "iv")))
		}
		f = append(f, aField(aStr(c, in)))
		switch tt {
		case "AFT":
			cs.want = okWant(aStr(c, out))
		case "MCT":
			f[0] = alg + "-mct-" + dir
			cs.want = okJoined(aList(c, "resultsArray"), out)
		default:
			return unknown()
		}
		cs.driver, cs.line = "acvp", strings.Join(f, " ")
	case "aes-ctr":
		if tt != "AFT" {
			return unknown()
		}
		in, out := "ct", "pt"
		if aStr(g, "direction") == "encrypt" {
			in, out = "pt", "ct"
		}
		data, ok := aBytes(aStr(c, in), aBits(c, "payloadLen", in))
		if !ok {
			r.skip("a message of bits, not bytes")
			return false
		}
		cs.driver = "crypt"
		cs.line = strings.Join([]string{"aesctr", "xor", aField(aStr(c, "key")), aField(aStr(c, "iv")), "-", data}, " ")
		cs.want = okWant(aStr(c, out))
	case "aes-gcm":
		if tt != "AFT" {
			return unknown()
		}
		iv, _ := aNum(g, "ivLen")
		tag, _ := aNum(g, "tagLen")
		pl, _ := aNum(g, "payloadLen")
		al, _ := aNum(g, "aadLen")
		if iv%8 != 0 || pl%8 != 0 || al%8 != 0 {
			r.skip("a nonce, a message or associated data of bits, not bytes")
			return false
		}
		key, nonce, aad := aField(aStr(c, "key")), aField(aStr(c, "iv")), aField(aStr(c, "aad"))
		ct, tg := strings.ToLower(aStr(c, "ct")), strings.ToLower(aStr(c, "tag"))
		cs.driver = "crypt"
		if aStr(g, "direction") == "encrypt" {
			cs.line = strings.Join([]string{"aesgcm", "seal", key, nonce, aad, aField(aStr(c, "pt"))}, " ")
			cs.want = "ok " + ct + tg
			cs.match = func(got string) bool {
				return strings.HasPrefix(got, cs.want) && len(got) == len("ok ")+len(ct)+32
			}
		} else {
			if tag != 128 {
				r.skip("a tag shorter than 16 bytes, which aesgcm.open does not take")
				return false
			}
			cs.line = strings.Join([]string{"aesgcm", "open", key, nonce, aad, aField(ct + tg)}, " ")
			cs.want = okWant(aStr(c, "pt"))
			if !aBool(c, "testPassed") {
				cs.want = "err ..."
				cs.match = func(got string) bool { return strings.HasPrefix(got, "err ") }
			}
		}
	case "eddsa":
		if tt != "AFT" && tt != "BFT" {
			return unknown()
		}
		if aStr(g, "curve") != "ED-25519" {
			r.skip("Ed448: no package")
			return false
		}
		cs.driver = "acvp"
		context, ok := c["context"].(string)
		if !ok {
			context = aStr(g, "context")
		}
		variant := "pure"
		if aBool(g, "preHash") {
			variant = "ph"
		} else if context != "" {
			variant = "ctx"
		}
		switch alg {
		case "keygen":
			cs.line, cs.want = "ed25519-keygen "+aField(aStr(c, "d")), okWant(aStr(c, "q"))
		case "sign":
			cs.line = strings.Join([]string{"ed25519-sign", aField(aStr(g, "d")), aField(aStr(c, "message")), aField(context), variant}, " ")
			cs.want = okWant(aStr(c, "signature"))
		case "verify":
			cs.line = strings.Join([]string{"ed25519-verify", aField(aStr(c, "q")), aField(aStr(c, "message")), aField(aStr(c, "signature")), aField(context), variant}, " ")
			cs.want = "ok false"
			if aBool(c, "testPassed") {
				cs.want = "ok true"
			}
		}
	}
	return true
}

// TestACVP runs NIST's ACVP files for the hashes, HMAC, KMAC, AES in
// ECB, CBC, CTR and GCM, HKDF as SP 800-56C's KDA has it, PBKDF2 and
// Ed25519 through testdata/acvp.dx, macs.dx and crypt.dx, their Monte
// Carlo and large data tests included. Each case must give the file's
// answer. A validation case gives an answer that may be wrong, which
// the driver's must equal exactly when the file says it is right, and
// a signature or a tag the file says is forged must be refused. A case
// of a length in bits that is not a whole number of bytes, of Ed448, or
// of a tag aesgcm does not take, is counted and logged, not run; so are
// the large data tests but the smallest of each file, unless
// $DEOX_ACVP_LDT is "all". The smallest is a message of 1 GiB, past
// what a 32-bit count of bits holds; the four of a file are 15 GiB.
// The files are read from $DEOX_ACVP, or testdata/acvp, which is
// gen-val/json-files of github.com/usnistgov/ACVP-Server, and the test
// is skipped without them.
func TestACVP(t *testing.T) {
	slow(t, "runs the ACVP vectors")
	t.Parallel()
	needCC(t)
	dir := acvpDir()
	if _, err := os.Stat(filepath.Join(dir, acvpFiles[0].dir, "internalProjection.json")); err != nil {
		t.Skipf("no ACVP test vectors in %s: set DEOX_ACVP to gen-val/json-files of github.com/usnistgov/ACVP-Server", dir)
	}
	drivers := map[string]string{}
	for _, name := range []string{"acvp", "macs", "crypt"} {
		src, err := os.ReadFile("testdata/" + name + ".dx")
		if err != nil {
			t.Fatal(err)
		}
		drivers[name] = compile(t, name+".dx", src)
	}
	for _, file := range acvpFiles {
		t.Run(file.dir, func(t *testing.T) {
			t.Parallel()
			raw, err := os.ReadFile(filepath.Join(dir, file.dir, "internalProjection.json"))
			if err != nil {
				t.Fatal(err)
			}
			var top acvpObj
			if err := json.Unmarshal(raw, &top); err != nil {
				t.Fatal(err)
			}
			r := &acvpCases{t: t, skipped: map[string]int{}}
			r.file(file.kind, file.alg, aList(top, "testGroups"))
			if r.read == 0 {
				t.Fatal("no cases read")
			}
			byDriver := map[string][]acvpCase{}
			var large []acvpCase
			for _, c := range r.cases {
				if c.size > 0 {
					large = append(large, c)
				} else {
					byDriver[c.driver] = append(byDriver[c.driver], c)
				}
			}
			sort.Slice(large, func(i, j int) bool { return large[i].size < large[j].size })
			if os.Getenv("DEOX_ACVP_LDT") != "all" && len(large) > 1 {
				r.skipped["large data tests past the smallest, run with DEOX_ACVP_LDT=all"] += len(large) - 1
				large = large[:1]
			}
			check := func(t *testing.T, cases []acvpCase, got []string) {
				for i, c := range cases {
					g := strings.TrimSpace(got[i])
					if c.match == nil && g == c.want || c.match != nil && c.match(g) {
						continue
					}
					t.Errorf("%s: %s answered %s, not %s, to %s", c.id, c.driver, brief(g), brief(c.want), brief(c.line))
				}
			}
			for name, cases := range byDriver {
				var lines []string
				for _, c := range cases {
					lines = append(lines, c.line)
				}
				got, err := answers(lines, drivers[name])
				if err != nil {
					t.Fatal(err)
				}
				check(t, cases, got)
			}
			for _, c := range large {
				t.Run(fmt.Sprintf("LDT %d", c.size), func(t *testing.T) {
					t.Parallel()
					got, err := answers([]string{c.line}, drivers[c.driver])
					if err != nil {
						t.Fatal(err)
					}
					check(t, []acvpCase{c}, got)
				})
			}
			run := len(large)
			for _, cases := range byDriver {
				run += len(cases)
			}
			var why []string
			skipped := 0
			for reason, n := range r.skipped {
				why = append(why, fmt.Sprintf("%d %s", n, reason))
				skipped += n
			}
			sort.Strings(why)
			if run+skipped != r.read {
				t.Errorf("%d cases read, %d run and %d not", r.read, run, skipped)
			}
			t.Logf("%d cases: %d run (%d of large data), %d not run%s", r.read, run, len(large), skipped, strings.TrimSuffix(" ("+strings.Join(why, "; ")+")", " ()"))
		})
	}
}
