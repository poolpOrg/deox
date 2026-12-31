package checker

import (
	"strings"
	"testing"
)

const danglingGpuPrelude = `import "ffi"
import "task"
import "time"

extern "c" fn strlen(s: *ffi.c_char) -> ffi.c_size_t

fn show(p: *ffi.c_char) {
    unsafe {
        println(f"{strlen(p)}")
    }
}

enum Src {
    Text(ffi.cstring)
    Nothing
}

struct Box {
    c: Option[ffi.cstring]
}

struct Named {
    c: ffi.cstring
    p: *ffi.c_char
}

`

// danglingGpu are the gpu lane's second-adversary probes of #2345 at
// a7e60d7ba (w-gpu-2345-probes), each a heap-use-after-free under ASan
// on both backends where it is to be refused, and the shapes it found
// refused that are not. The owner returned beside its pointer is
// refused, as on main: its acceptance opened the caller's drop of the
// owner under the pointer (rename's y_beside_drop, gpu's r_ownerswap,
// syntax's s1 on #2345), and was withdrawn, a known false refusal.
var danglingGpu = []struct {
	name, body string
	refused    bool
}{
	{"a block's value, a pointer into the block's own local (g_blockexpr)", "fn run(s: string) {\n    let p = {\n        let c = ffi.to_cstring(s)\n        c.ptr()\n    }\n    show(p)\n}\n", true},
	{"a match arm's block's value (g_matcharm)", "fn run(s: string, k: int) {\n    let p = match k {\n        0 => {\n            let z = ffi.to_cstring(\"zero\")\n            z.ptr()\n        }\n        _ => {\n            let c = ffi.to_cstring(s)\n            c.ptr()\n        }\n    }\n    show(p)\n}\n", true},
	{"a match binding of a local enum's payload (g_enumbind)", "fn get(s: string) -> *ffi.c_char {\n    let e = Src.Text(ffi.to_cstring(s))\n    match e {\n        Text(c) => return c.ptr()\n        Nothing => return ffi.c_strdup(\"none\")\n    }\n}\n", true},
	{"a match binding of a local struct's Option field (g_matchret)", "fn get(s: string) -> *ffi.c_char {\n    let b = Box{ c: Some(ffi.to_cstring(s)) }\n    match b.c {\n        Some(c) => return c.ptr()\n        None => return get(\"none\")\n    }\n}\n", true},
	{"an if let's binding of a local Option (g_iflet)", "fn get(s: string) -> *ffi.c_char {\n    let o = Some(ffi.to_cstring(s))\n    if let Some(c) = o {\n        return c.ptr()\n    }\n    return get(\"fallback\")\n}\n", true},
	{"a while let's binding of a local Option (#2357's while-let)", "fn get(s: string) -> *ffi.c_char {\n    let mut o = Some(ffi.to_cstring(s))\n    while let Some(c) = o {\n        return c.ptr()\n    }\n    return get(\"fallback\")\n}\n", true},
	{"a for loop's binding over a local list, returned (g_forret)", "fn get(xs: List[string]) -> *ffi.c_char {\n    let cs = xs.map(fn(e) => ffi.to_cstring(e))\n    for c in cs {\n        return c.ptr()\n    }\n    return get([\"fallback\"])\n}\n", true},
	{"a for loop's binding over an inner block's list, kept outside it (g_forassign)", "fn run(xs: List[string]) {\n    let keep = ffi.to_cstring(\"kept\")\n    let mut last = keep.ptr()\n    {\n        let cs = xs.map(fn(e) => ffi.to_cstring(e))\n        for c in cs {\n            last = c.ptr()\n        }\n    }\n    show(last)\n}\n", true},
	{"a for loop's bindings pushed into a list that is returned (g_gpunames)", "fn names(exts: List[string]) -> List[*ffi.c_char] {\n    let cs = exts.map(fn(e) => ffi.to_cstring(e))\n    let mut out = [*ffi.c_char][]\n    for c in cs {\n        out.push(c.ptr())\n    }\n    return out\n}\n", true},
	{"a task of a group declared before the cstring, capturing its pointer (g_task)", "fn run(s: string) {\n    let g = task.group()\n    let c = ffi.to_cstring(s)\n    let p = c.ptr()\n    g.start(fn() {\n        time.sleep(50 * time.millisecond)\n        show(p)\n    })\n}\n", true},
	{"a field read of a pointer into the local that holds it (g_fieldread)", "fn named(s: string) -> Named {\n    let c = ffi.to_cstring(s)\n    let p = c.ptr()\n    return Named{ c: c, p: p }\n}\n\nfn get(s: string) -> *ffi.c_char {\n    let n = named(s)\n    return n.p\n}\n", true},
	{"a tuple's pointer into its own cstring, taken apart and the pointer returned (g_tuple)", "fn pair(s: string) -> (ffi.cstring, *ffi.c_char) {\n    let c = ffi.to_cstring(s)\n    let p = c.ptr()\n    return (c, p)\n}\n\nfn get(s: string) -> *ffi.c_char {\n    let (c, p) = pair(s)\n    discard c\n    return p\n}\n", true},
	{"the owner returned beside its pointer, dropped by the caller under it (rename's y_beside_drop)", "fn pair(s: string) -> (ffi.cstring, *ffi.c_char) {\n    let c = ffi.to_cstring(s)\n    let p = c.ptr()\n    return (c, p)\n}\n\nfn main() {\n    let (_, p) = pair(\"x\")\n    show(p)\n}\n", true},
	{"the owner returned beside its pointer, replaced in place under it (gpu's r_ownerswap)", "fn named(s: string) -> Named {\n    let c = ffi.to_cstring(s)\n    let p = c.ptr()\n    return Named{ c: c, p: p }\n}\n\nfn main() {\n    let mut n = named(\"x\")\n    n.c = ffi.to_cstring(\"y\")\n    show(n.p)\n}\n", true},
	{"an owner beside its pointer and a parameter's pointer, all returned (syntax's s1)", "fn mix(p: *ffi.c_char, s: string) -> (ffi.cstring, *ffi.c_char, *ffi.c_char) {\n    let c = ffi.to_cstring(s)\n    return (c, c.ptr(), p)\n}\n\nfn mk(x: string) -> (ffi.cstring, *ffi.c_char, *ffi.c_char) {\n    let c0 = ffi.to_cstring(x)\n    let (cc, a, b) = mix(c0.ptr(), x)\n    return (cc, a, b)\n}\n", true},
	// Known false refusals: the owner goes back whole beside its
	// pointer, which is sound here, but a caller may drop it first.
	{"the cstring returned beside its pointer, in a struct (ok_ownerpair)", "fn named(s: string) -> Named {\n    let c = ffi.to_cstring(s)\n    let p = c.ptr()\n    return Named{ c: c, p: p }\n}\n\nfn main() {\n    let n = named(\"x\")\n    show(n.p)\n}\n", true},
	{"the cstring returned beside its pointer, in a tuple", "fn pair(s: string) -> (ffi.cstring, *ffi.c_char) {\n    let c = ffi.to_cstring(s)\n    let p = c.ptr()\n    return (c, p)\n}\n", true},
	// What is accepted.
	{"a task of a group declared after the cstring (ok_taskorder)", "fn run(s: string) {\n    let c = ffi.to_cstring(s)\n    let p = c.ptr()\n    let g = task.group()\n    g.start(fn() {\n        time.sleep(50 * time.millisecond)\n        show(p)\n    })\n}\n", false},
	{"a for loop's pointers used where they are made (ok_gpulocal)", "fn run(exts: List[string]) {\n    let cs = exts.map(fn(e) => ffi.to_cstring(e))\n    let mut ptrs = [*ffi.c_char][]\n    for c in cs {\n        ptrs.push(c.ptr())\n    }\n    show(ptrs[0])\n}\n", false},
}

// TestDanglingGpu: the gpu lane's probes of #2345, as rows.
func TestDanglingGpu(t *testing.T) {
	refusals := []string{"dropped as it returns", "dropped at the end of the statement", "dropped at the end of the block it is declared in", "is dropped after it"}
	for _, c := range danglingGpu {
		_, errs := Check(Config{StdRoot: stdRoot}, "gpu.dx", []byte(danglingGpuPrelude+c.body))
		refused := false
		var got []string
		for _, e := range errs {
			got = append(got, e.Pos.String()+": "+e.Msg)
			for _, r := range refusals {
				refused = refused || strings.Contains(e.Msg, r)
			}
		}
		if refused != c.refused || (!c.refused && len(errs) != 0) {
			t.Errorf("%s: refused %v, want %v\n%s\n%s", c.name, refused, c.refused, strings.Join(got, "\n"), c.body)
		}
	}
}
