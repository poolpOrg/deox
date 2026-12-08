package cgen

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pyPasswords is the other side of testdata/passwords.dx: MODE FILE.
//
//	answer  prints what passwords.dx prints for each request of FILE,
//	        from hashlib, argon2-cffi (the reference implementation)
//	        and the bcrypt package; `error` where the reference refuses
//	        the request, `skip` where its module is not installed
//	make    prints `PASSWORD ENCODED` lines: stored strings made by
//	        argon2-cffi, passlib and bcrypt under random salts
//	check   reads such lines made by password.hash_with and prints `ok`
//	        for each that argon2-cffi and passlib both verify
const pyPasswords = `import base64, hashlib, os, sys, warnings
os.environ["PASSLIB_BUILTIN_BCRYPT"] = "enabled"
warnings.simplefilter("ignore")
mode, path = sys.argv[1], sys.argv[2]

def opt(name):
    try:
        return __import__(name)
    except ImportError:
        return None

argon2 = opt("argon2")
bcrypt = opt("bcrypt")
passlib = opt("passlib")
if argon2:
    from argon2.low_level import Type, ffi, lib, hash_secret, verify_secret
    KINDS = {"d": Type.D, "i": Type.I, "id": Type.ID}

def unhex(s):
    return b"" if s == "-" else bytes.fromhex(s)

B64 = "./ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
def bcrypt64(data):
    bits = "".join(f"{b:08b}" for b in data)
    bits += "0" * (-len(bits) % 6)
    return "".join(B64[int(bits[i:i + 6], 2)] for i in range(0, len(bits), 6))

def argon(kind, t, m, p, n, pw, salt, secret, ad):
    out = ffi.new("uint8_t[]", max(n, 1))
    keep = [ffi.new("uint8_t[]", x) if x else ffi.NULL for x in (pw, salt, secret, ad)]
    ctx = ffi.new("argon2_context *", dict(
        out=out, outlen=n, pwd=keep[0], pwdlen=len(pw), salt=keep[1], saltlen=len(salt),
        secret=keep[2], secretlen=len(secret), ad=keep[3], adlen=len(ad),
        t_cost=t, m_cost=m, lanes=p, threads=p, version=0x13,
        allocate_cbk=ffi.NULL, free_cbk=ffi.NULL, flags=0))
    if lib.argon2_ctx(ctx, KINDS[kind].value) != 0:
        return "error"
    return bytes(ffi.buffer(out, n)).hex()

def answer(f):
    op = f[0]
    if op in ("blake2b", "blake2s"):
        new = hashlib.blake2b if op == "blake2b" else hashlib.blake2s
        try:
            return new(unhex(f[5]), digest_size=int(f[1]), key=unhex(f[2]), salt=unhex(f[3]), person=unhex(f[4])).hexdigest()
        except (ValueError, OverflowError):
            return "error"
    if op == "argon2":
        if not argon2:
            return "skip"
        return argon(f[1], int(f[2]), int(f[3]), int(f[4]), int(f[5]), unhex(f[6]), unhex(f[7]), unhex(f[8]), unhex(f[9]))
    if op == "scrypt":
        n, r, p, size = (int(x) for x in f[1:5])
        try:
            return hashlib.scrypt(unhex(f[5]), salt=unhex(f[6]), n=n, r=r, p=p, dklen=size, maxmem=1 << 30).hex()
        except (ValueError, OverflowError):
            return "error"
    if op == "bcrypt":
        if not bcrypt:
            return "skip"
        try:
            return bcrypt.hashpw(unhex(f[2]), f"$2b${int(f[1]):02}$".encode() + bcrypt64(unhex(f[3])).encode()).decode()
        except ValueError:
            return "error"
    return "skip"

def make():
    pws = [b"", b"pw", "pässwörd ☃".encode(), bytes(range(1, 73)), bytes(range(128, 228)), b"correct horse battery staple"]
    for i, pw in enumerate(pws):
        if argon2:
            for kind in (Type.ID, Type.I, Type.D):
                enc = hash_secret(pw, os.urandom(8 + 4 * i), 1 + i % 3, 8 * (1 + i % 4) * (1 + i), 1 + i % 4, 16 + 8 * i, kind)
                print(pw.hex() or "-", enc.decode())
            ph = argon2.PasswordHasher(time_cost=1, memory_cost=64 * (i + 1), parallelism=1 + i % 2)
            print(pw.hex() or "-", ph.hash(pw))
        if bcrypt:
            short = bytes(b or 1 for b in pw[:72])
            print(short.hex() or "-", bcrypt.hashpw(short, bcrypt.gensalt(4 + i % 2, prefix=b"2a" if i % 3 == 0 else b"2b")).decode())
        if passlib:
            from passlib.hash import argon2 as pa, scrypt, pbkdf2_sha256, pbkdf2_sha512, bcrypt as pb
            print(pw.hex() or "-", scrypt.using(rounds=1 + i, block_size=1 + i, parallelism=1 + i % 2, salt_size=i * 5).hash(pw))
            print(pw.hex() or "-", pbkdf2_sha256.using(rounds=1 + 37 * i, salt_size=i * 5).hash(pw))
            print(pw.hex() or "-", pbkdf2_sha512.using(rounds=1 + 41 * i, salt_size=16).hash(pw))
            if argon2:
                print(pw.hex() or "-", pa.using(rounds=1 + i % 2, memory_cost=32 + 8 * i, parallelism=1 + i % 3, type="ID").hash(pw))
            try:
                pb.set_backend("builtin")
                short = bytes(b or 1 for b in pw[:72])
                print(short.hex() or "-", pb.using(rounds=4, ident="2y" if i % 2 else "2b").hash(short))
            except Exception:
                pass

def check():
    for line in open(path):
        pw, enc = line.split()
        pw = unhex(pw)
        if not argon2:
            print("skip")
            continue
        ok = verify_secret(enc.encode(), pw, Type.ID)
        try:
            verify_secret(enc.encode(), pw + b"x", Type.ID)
            ok = False
        except Exception:
            pass
        if passlib:
            from passlib.hash import argon2 as pa
            ok = ok and pa.verify(pw, enc) and not pa.verify(pw + b"x", enc)
        print("ok" if ok else "bad")

if mode == "answer":
    for line in open(path):
        if line.strip():
            print(answer(line.split()))
elif mode == "make":
    make()
else:
    check()
`

// opensslPasswords returns the openssl(1) command that answers one
// request of testdata/passwords.dx, and whether there is one: scrypt
// with a password and a salt, and the two BLAKE2 of the full size with
// no key, salt or personalisation, whose data goes on standard input.
func opensslPasswords(f []string) (args []string, stdin []byte, ok bool) {
	switch f[0] {
	case "blake2b", "blake2s":
		size := map[string]string{"blake2b": "64", "blake2s": "32"}[f[0]]
		if f[1] != size || f[2] != "-" || f[3] != "-" || f[4] != "-" {
			return nil, nil, false
		}
		data, err := hex.DecodeString(strings.TrimPrefix(f[5], "-"))
		if err != nil {
			return nil, nil, false
		}
		return []string{"dgst", "-" + map[string]string{"blake2b": "blake2b512", "blake2s": "blake2s256"}[f[0]], "-r"}, data, true
	case "scrypt":
		if f[5] == "-" || f[6] == "-" {
			return nil, nil, false
		}
		return []string{"kdf", "-keylen", f[4], "-kdfopt", "hexpass:" + f[5], "-kdfopt", "hexsalt:" + f[6],
			"-kdfopt", "n:" + f[1], "-kdfopt", "r:" + f[2], "-kdfopt", "p:" + f[3], "-kdfopt", "maxmem_bytes:1073741824", "SCRYPT"}, nil, true
	}
	return nil, nil, false
}

// hexOr is the hex of b, or the `-` that stands for no bytes in a
// request.
func hexOr(b []byte) string {
	if len(b) == 0 {
		return "-"
	}
	return hex.EncodeToString(b)
}

// passwordRequests builds the requests of the test: every algorithm on
// awkward inputs, and requests that both sides must refuse.
func passwordRequests(rng *rand.Rand) []string {
	random := func(n int) []byte {
		b := make([]byte, n)
		rng.Read(b)
		return b
	}
	var reqs []string
	// BLAKE2: digest, key, salt and personalisation lengths at their
	// edges, data around the block.
	for _, v := range []struct {
		name               string
		block, digest, key int
		salt               int
	}{{"blake2b", 128, 64, 64, 16}, {"blake2s", 64, 32, 32, 8}} {
		for i, n := range []int{0, 1, v.block - 1, v.block, v.block + 1, 2 * v.block, 2*v.block + 1, 1000, 70000} {
			data := hexOr(random(n))
			reqs = append(reqs, fmt.Sprintf("%s %d - - - %s", v.name, v.digest, data))
			size := []int{1, v.digest / 2, v.digest - 1, v.digest}[i%4]
			key := []int{0, 1, v.key - 1, v.key}[(i+1)%4]
			salt := []int{0, 1, v.salt}[i%3]
			person := []int{v.salt, 0, 3}[i%3]
			reqs = append(reqs, fmt.Sprintf("%s %d %s %s %s %s", v.name, size, hexOr(random(key)), hexOr(random(salt)), hexOr(random(person)), data))
		}
		reqs = append(reqs, fmt.Sprintf("%s %d - - - 00", v.name, v.digest+1))
		reqs = append(reqs, fmt.Sprintf("%s 0 - - - 00", v.name))
		reqs = append(reqs, fmt.Sprintf("%s %d %s - - 00", v.name, v.digest, hexOr(random(v.key+1))))
		reqs = append(reqs, fmt.Sprintf("%s %d - %s - 00", v.name, v.digest, hexOr(random(v.salt+1))))
		reqs = append(reqs, fmt.Sprintf("%s %d - - %s 00", v.name, v.digest, hexOr(random(v.salt+1))))
	}
	// Argon2: every kind at memories that round, lanes that do not
	// divide them, tags on both sides of the 64 bytes where the long
	// hash starts, with and without a secret and associated data.
	for _, kind := range []string{"d", "i", "id"} {
		for i, c := range []struct{ t, m, p, n int }{
			{1, 8, 1, 4}, {2, 37, 3, 65}, {3, 64, 8, 1000}, {1, 1024, 4, 32}, {2, 1023, 1, 64}, {3, 100, 5, 128}, {1, 4096, 2, 33},
		} {
			pw := random([]int{0, 1, 32, 200}[i%4])
			salt := random([]int{8, 16, 9, 64}[(i+1)%4])
			var secret, ad []byte
			if i%2 == 1 {
				secret, ad = random(1+i*7), random(1+i*11)
			}
			reqs = append(reqs, fmt.Sprintf("argon2 %s %d %d %d %d %s %s %s %s", kind, c.t, c.m, c.p, c.n, hexOr(pw), hexOr(salt), hexOr(secret), hexOr(ad)))
		}
	}
	// One at the size a login uses.
	reqs = append(reqs, fmt.Sprintf("argon2 id 1 65536 4 32 %s %s - -", hexOr(random(12)), hexOr(random(16))))
	salt16 := hexOr(random(16))
	reqs = append(reqs, "argon2 id 0 64 1 32 70 "+salt16+" - -")
	reqs = append(reqs, "argon2 id 1 7 1 32 70 "+salt16+" - -")
	reqs = append(reqs, "argon2 id 1 15 2 32 70 "+salt16+" - -")
	reqs = append(reqs, "argon2 id 1 64 0 32 70 "+salt16+" - -")
	reqs = append(reqs, "argon2 id 1 64 1 3 70 "+salt16+" - -")
	// scrypt.
	for i, c := range []struct{ n, r, p, size int }{
		{2, 1, 1, 1}, {16, 2, 2, 32}, {1024, 8, 1, 65}, {16384, 8, 1, 32}, {1024, 1, 4, 64}, {32768, 1, 1, 16}, {4, 3, 5, 100},
	} {
		pw := random([]int{0, 9, 70, 5}[i%4])
		salt := random([]int{16, 8, 0, 33}[i%4])
		reqs = append(reqs, fmt.Sprintf("scrypt %d %d %d %d %s %s", c.n, c.r, c.p, c.size, hexOr(pw), hexOr(salt)))
	}
	reqs = append(reqs, "scrypt 3 8 1 32 70 "+salt16)
	reqs = append(reqs, "scrypt 1 8 1 32 70 "+salt16)
	reqs = append(reqs, "scrypt 16 0 1 32 70 "+salt16)
	reqs = append(reqs, "scrypt 16 8 0 32 70 "+salt16)
	reqs = append(reqs, "scrypt 65536 1 1 32 70 "+salt16)
	// bcrypt: the lengths around its 72 bytes, bytes above 0x7f, and a
	// zero byte in the middle.
	for i, n := range []int{0, 1, 55, 56, 71, 72} {
		pw := random(n)
		for j := range pw {
			pw[j] |= 0x80
		}
		reqs = append(reqs, fmt.Sprintf("bcrypt %d %s %s", 4+i%3, hexOr(pw), hexOr(random(16))))
	}
	reqs = append(reqs, "bcrypt 4 61626300646566 "+salt16)
	reqs = append(reqs, "bcrypt 5 ffffa3 "+salt16)
	reqs = append(reqs, "bcrypt 3 70 "+salt16)
	reqs = append(reqs, "bcrypt 32 70 "+salt16)
	reqs = append(reqs, fmt.Sprintf("bcrypt 4 %s %s", hexOr(random(73)), salt16))
	return reqs
}

// TestPasswordsInterop checks std/crypto/blake2, argon2, scrypt, bcrypt and
// password against Python's hashlib, argon2-cffi (the reference
// implementation of Argon2), bcrypt and passlib, and against openssl(1)
// where it computes the same thing: every algorithm on awkward inputs,
// the stored strings of those libraries through password.verify, and
// the strings of password.hash_with through theirs.
func TestPasswordsInterop(t *testing.T) {
	slow(t, "compares the password hashes with python")
	t.Parallel()
	needCC(t)
	pythonPath, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed: BLAKE2, Argon2, scrypt, bcrypt and password are compared with no other implementation here")
	}
	opensslPath, _ := exec.LookPath("openssl")
	if opensslPath == "" {
		t.Log("openssl is not installed: comparing against Python alone")
	}
	have := map[string]bool{}
	for _, mod := range []string{"argon2", "bcrypt", "passlib"} {
		have[mod] = exec.Command(pythonPath, "-I", "-c", "import "+mod).Run() == nil
		if !have[mod] {
			t.Logf("Python's %s module is not installed (pip install %s): what it would confirm is not compared",
				mod, map[string]string{"argon2": "argon2-cffi", "bcrypt": "bcrypt", "passlib": "passlib"}[mod])
		}
	}
	src, err := os.ReadFile("testdata/passwords.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "passwords.dx", src)
	dir := t.TempDir()
	script := filepath.Join(dir, "passwords.py")
	if err := os.WriteFile(script, []byte(pyPasswords), 0o644); err != nil {
		t.Fatal(err)
	}
	output := func(stdin []byte, name string, args ...string) (string, error) {
		cmd := exec.Command(name, args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if stdin != nil {
			cmd.Stdin = bytes.NewReader(stdin)
		}
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("%s %s: %w\n%s", filepath.Base(name), strings.Join(args, " "), err, stderr.String())
		}
		return string(out), nil
	}
	lines := func(out string) []string {
		return strings.Split(strings.TrimRight(out, "\n"), "\n")
	}
	// ask runs the program over requests and returns its answers.
	ask := func(t *testing.T, name string, reqs []string) []string {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(strings.Join(reqs, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := output(nil, bin, file)
		if err != nil {
			t.Fatal(err)
		}
		got := lines(out)
		if len(got) != len(reqs) {
			t.Fatalf("%d answers to %d requests:\n%s", len(got), len(reqs), out)
		}
		return got
	}

	t.Run("algorithms", func(t *testing.T) {
		reqs := passwordRequests(rand.New(rand.NewSource(2026)))
		got := ask(t, "requests", reqs)
		out, err := output(nil, pythonPath, "-I", script, "answer", filepath.Join(dir, "requests"))
		if err != nil {
			t.Fatal(err)
		}
		want := lines(out)
		if len(want) != len(reqs) {
			t.Fatalf("Python gave %d answers to %d requests", len(want), len(reqs))
		}
		confirmed := map[string]int{}
		refused := map[string]int{}
		opensslOff := map[string]bool{}
		for i, req := range reqs {
			f := strings.Fields(req)
			short := req
			if len(short) > 100 {
				short = short[:100] + "..."
			}
			switch {
			case want[i] == "skip":
			case want[i] == "error":
				refused[f[0]]++
				if !strings.HasPrefix(got[i], "error: ") {
					t.Errorf("%s: got %s, and the reference refuses it", short, got[i])
				}
			default:
				confirmed[f[0]]++
				if got[i] != want[i] {
					t.Errorf("%s: got %s, Python says %s", short, got[i], want[i])
				}
			}
			if opensslPath == "" || opensslOff[f[0]] || strings.HasPrefix(got[i], "error: ") {
				continue
			}
			args, stdin, ok := opensslPasswords(f)
			if !ok {
				continue
			}
			o, err := output(stdin, opensslPath, args...)
			if err != nil {
				opensslOff[f[0]] = true
				t.Logf("openssl cannot check %s: %v", f[0], err)
				continue
			}
			confirmed[f[0]+"/openssl"]++
			if w := opensslHex(o); got[i] != w {
				t.Errorf("%s: got %s, openssl says %s", short, got[i], w)
			}
		}
		// A request that nothing answered is not a pass.
		need := []string{"blake2b", "blake2s", "scrypt"}
		if have["argon2"] {
			need = append(need, "argon2")
		}
		if have["bcrypt"] {
			need = append(need, "bcrypt")
		}
		for _, name := range need {
			if confirmed[name] == 0 || refused[name] == 0 {
				t.Errorf("%s: %d answers compared and %d refusals, want some of each", name, confirmed[name], refused[name])
			}
		}
		t.Logf("compared with Python: %v; refused by both: %v", confirmed, refused)
	})

	t.Run("their strings verify here", func(t *testing.T) {
		if !have["argon2"] && !have["bcrypt"] && !have["passlib"] {
			t.Skip("none of argon2-cffi, bcrypt and passlib is installed: no stored string to read")
		}
		out, err := output(nil, pythonPath, "-I", script, "make", "-")
		if err != nil {
			t.Fatal(err)
		}
		made := lines(out)
		var reqs []string
		for _, line := range made {
			pw, enc, ok := strings.Cut(line, " ")
			if !ok {
				t.Fatalf("not a password and a string: %q", line)
			}
			wrong := "78"
			if pw != "-" {
				wrong = pw[:len(pw)-2] + "78"
				if wrong == pw {
					wrong = pw[:len(pw)-2] + "79"
				}
			}
			reqs = append(reqs, "verify "+pw+" "+enc, "verify "+wrong+" "+enc)
		}
		got := ask(t, "stored", reqs)
		schemes := map[string]int{}
		for i, req := range reqs {
			want := "true"
			if i%2 == 1 {
				want = "false"
			}
			if got[i] != want {
				t.Errorf("%s: got %s, want %s", req, got[i], want)
			}
			schemes[strings.Split(strings.Fields(req)[2], "$")[1]]++
		}
		t.Logf("stored strings read, by scheme: %v", schemes)
	})

	t.Run("our strings verify there", func(t *testing.T) {
		if !have["argon2"] {
			t.Skip("argon2-cffi is not installed: nothing else reads an Argon2id string here")
		}
		rng := rand.New(rand.NewSource(1119))
		var reqs, pws []string
		// At hash_with's floor and above (OWASP's rows of equal
		// strength), with lanes that do and do not divide the memory.
		for i, c := range []struct{ m, t, p int }{{7168, 5, 1}, {9216, 4, 3}, {12288, 3, 2}, {19456, 2, 4}, {47104, 1, 1}, {65536, 1, 4}} {
			pw := make([]byte, []int{0, 1, 12, 72, 100, 20}[i])
			rng.Read(pw)
			pws = append(pws, hexOr(pw))
			reqs = append(reqs, fmt.Sprintf("hash %d %d %d %s", c.m, c.t, c.p, hexOr(pw)))
		}
		got := ask(t, "hash", reqs)
		var stored []string
		for i, enc := range got {
			if !strings.HasPrefix(enc, "$argon2id$v=19$") {
				t.Fatalf("%s: %s", reqs[i], enc)
			}
			stored = append(stored, pws[i]+" "+enc)
		}
		file := filepath.Join(dir, "ours")
		if err := os.WriteFile(file, []byte(strings.Join(stored, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := output(nil, pythonPath, "-I", script, "check", file)
		if err != nil {
			t.Fatal(err)
		}
		for i, verdict := range lines(out) {
			if verdict != "ok" {
				t.Errorf("%s: argon2-cffi or passlib says %s", stored[i], verdict)
			}
		}
	})
}
