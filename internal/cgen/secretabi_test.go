package cgen

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// secretABISource passes an owned value that holds a secret (480 bytes
// of @secret words beside a name, a resource with a drop) through every
// kind of call the generator emits, each of which must agree with the
// callee on how it arrives (#1509: an owned parameter whose type holds
// a secret is passed by address, conv.go's byPtr): a direct call, an
// own receiver, a method's own parameter, the drop method, an interface
// method's table, a converted interface's forwarding box, a function
// value, a closure, a generic function at that type and at a plain one,
// a generic type that holds the secret only through its parameter, two
// own parameters given copies of one copyable value, and a callee that
// keeps the value in a place that outlives the call. Each call checks
// what arrived and prints it; an ABI split between a caller and its
// callee reads garbage or crashes.
const secretABISource = `import "sync"

struct Keys {
    @secret k: [60]u64
}

struct Cipher {
    keys: Keys
    name: string
}

fn (c: own Cipher) drop() {
    if c.name == "" { println("never") }
}

fn mk(b: u64, name: string) -> Cipher {
    let mut c = Cipher{ keys: Keys{ k: [60]u64{} }, name: name }
    for i in 0..60 { c.keys.k[i] = b | (i as u64) }
    return c
}

fn ok(c: Cipher, b: u64) -> bool {
    for i in 0..60 { if c.keys.k[i] != (b | (i as u64)) { return false } }
    return true
}

// A copyable value that holds a secret: owned parameters of it are
// copies, each in a temporary of its own.
struct Pair {
    keys: Keys
    tag: string
}

fn take(c: Cipher, b: u64) -> string {
    let r = f"{ok(c, b)} {c.name}"
    drop(c)
    return r
}

fn (c: Cipher) consume(b: u64) -> string {
    let r = f"{ok(c, b)} {c.name}"
    drop(c)
    return r
}

struct Holder {
    c: Cipher?
}

fn keep(h: mut Holder, c: Cipher) {
    h.c = Some(c)
}

fn both(x: Pair, y: Pair) -> bool {
    return x.keys.k[5] == y.keys.k[5] && x.tag == y.tag
}

interface Sink {
    fn put(c: own Cipher, b: u64) -> string
}

interface Drain {
    fn put(c: own Cipher, b: u64) -> string
}

struct Counter {
    n: int
}

fn (s: Counter) put(c: Cipher, b: u64) -> string {
    let r = f"{ok(c, b)} {c.name}"
    drop(c)
    return r
}

fn pass[T](x: T) -> T => x

// A builtin's owned parameter in a generic function, instantiated at a
// type that holds a secret, taken by address (#1509 step 3), and at a
// plain one, by value.
fn pushed[T](x: T) -> int {
    let mut l: List[T] = []
    l.push(x)
    return l.len()
}

struct Wrap[T] {
    v: T
}

fn unwrap[T](w: Wrap[T]) -> T {
    let Wrap{ v } = w
    return v
}

fn main() {
    let b = 0xC0FFEE5E5EC00000 as u64
    println(f"direct {take(mk(b, "a"), b)}")
    println(f"receiver {mk(b, "b").consume(b)}")
    let c = mk(b, "c")
    drop(c)
    println("drop ran")
    let s: Sink = Counter{ n: 1 }
    println(f"table {s.put(mk(b, "d"), b)}")
    let d: Drain = s
    println(f"forwarded {d.put(mk(b, "e"), b)}")
    let f = take
    println(f"fn value {f(mk(b, "f"), b)}")
    let g = fn(x: Cipher) -> string => take(x, b)
    println(f"closure {g(mk(b, "g"))}")
    let p = pass(mk(b, "h"))
    println(f"generic {ok(p, b)} {p.name}")
    drop(p)
    println(f"generic plain {pass(41) + 1}")
    let w = unwrap(Wrap{ v: mk(b, "i") })
    println(f"generic field {ok(w, b)} {w.name}")
    drop(w)
    let mut pr = Pair{ keys: Keys{ k: [60]u64{} }, tag: "pair" }
    pr.keys.k[5] = 55
    println(f"two copies {both(pr, pr)}")
    let mut h = Holder{ c: None }
    keep(&h, mk(b, "j"))
    if let Some(k) = h.c { println(f"kept {ok(k, b)} {k.name}") }
    // The builtins whose owned parameter is taken by address (#1509
    // step 3).
    let mut l: List[Cipher] = []
    l.push(mk(b, "k"))
    if let Some(k) = l.get(0) { println(f"push {ok(k, b)} {k.name}") }
    let fz = sync.frozen(mk(b, "l"))
    println(f"frozen {ok(fz.get(), b)} {fz.get().name}")
    let m = sync.mutex(mk(b, "m"))
    let old = m.swap(mk(b, "n"))
    let now = m.get(fn(x: mut Cipher) -> string => f"{ok(x, b)} {x.name}")
    println(f"swap {ok(old, b)} {old.name} {now}")
    drop(old)
    println(f"generic push {pushed(mk(b, "o"))} {pushed(7)}")
    let mut mp = [string, Cipher]{}
    mp.insert("p", mk(b, "p"))
    if let Some(k) = mp.get("p") { println(f"map {ok(k, b)} {k.name}") }
    println("end")
}
`

const secretABIWant = "direct true a\n" +
	"receiver true b\n" +
	"drop ran\n" +
	"table true d\n" +
	"forwarded true e\n" +
	"fn value true f\n" +
	"closure true g\n" +
	"generic true h\n" +
	"generic plain 42\n" +
	"generic field true i\n" +
	"two copies true\n" +
	"kept true j\n" +
	"push true k\n" +
	"frozen true l\n" +
	"swap true m true n\n" +
	"generic push 1 1\n" +
	"map true p\n" +
	"end\n"

// TestSecretOwnABI holds every kind of call to agreeing with its callee
// on an owned parameter that holds a secret (#1509): the program's
// output, on both backends, and under AddressSanitizer and UBSan when
// the test run is (a split ABI reads garbage or out of bounds).
func TestSecretOwnABI(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "secretabi.dx", []byte(secretABISource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c, "dxt_Cipher *restrict p_c") {
		t.Errorf("no owned Cipher parameter is taken by address in the C")
	}
	run := func(t *testing.T, bin string) {
		t.Helper()
		got, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, got)
		}
		if string(got) != secretABIWant {
			t.Errorf("got:\n%s\nwant:\n%s", got, secretABIWant)
		}
	}
	extra := []string{"-O2"}
	if f := os.Getenv("DEOX_CFLAGS"); f != "" {
		extra = append(extra, strings.Fields(f)...)
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		run(t, compileCAt(t, extra, c))
	})
	t.Run("llvm", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath(clangPath()); err != nil {
			t.Skip("no clang")
		}
		c2, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		run(t, compileLLVMAt(t, "-O2", nil, c2, ll))
	})
}
