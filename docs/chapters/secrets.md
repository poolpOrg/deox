# Secrets and constant time

A chapter of the reference (docs/reference.md): what `Secret[T]` is
for, its rules, and the errors it raises. Why it is built this way,
and how, is in its design sketch, docs/secrets.md.

## What it is for

Cryptographic code must not let a key reach the time the program
takes: a branch, an early exit from a comparison or a table entry
chosen by a secret all show in the timing, and timing is how keys
leak. `Secret[T]` marks the values that must not, and the checker
refuses every operation whose time could depend on them. Only crypto
code needs it; std/crypto is written with it.

## The rules

- **`Secret[T]`**, for `T` an integer type, has `T`'s representation.
  Arrays and structs of secrets are ordinary arrays and structs:
  `[32]Secret[u8]`.
- **A public value becomes secret** wherever a secret is wanted, with
  nothing written. **A secret becomes public only through
  `declassify(s)`**, so `grep declassify` lists every place a package
  lets one out.
- **Allowed**, as straight-line code: `& | ^ ~`, shifts by a public
  amount, and the wrapping forms, `u64.wrapping_add(a, b)` and the
  rest.
- **Refused**: the trapping `+ - *` (the overflow check is a branch;
  the error gives the wrapping form), division and remainder, a shift
  by a secret amount, a branch on a secret (`if`, `while`, `match`,
  `&&`, `?`...), indexing by a secret, `==` on arrays of secrets, and
  formatting one.
- **A comparison of secrets gives a mask**, a secret that is all ones
  when true and zero when false, not a `bool`. A mask is what `&`,
  `subtle.choose_secret(m, a, b)` and `subtle.equal_secrets(a, b)`
  work with.
- **Wiping**: a local array or struct that holds a secret is overwritten
  with zeros at the end of its scope, and a `List[Secret[T]]` when it
  is dropped or grows. A `string` cannot hold a secret.
- `deox test -ct` times a `@ct_test` function on zeros, a fixed
  pattern and random bytes, and fails it when its time on zeros or on
  the pattern differs from its time on random bytes, naming which.

## An example

A toy tag computed with only straight-line operations, two tags
compared in constant time, and a swap chosen by a mask instead of a
branch:

```dx file=code/secrets_tag.dx
import "crypto/subtle"

// A toy tag: the wrapping sum of the key's words, rotated, so that every
// step is straight-line code on secrets.
fn tag(key: [4]Secret[u64], msg: []u64) -> [4]Secret[u64] {
    let mut out = key
    for i in 0..msg.len() {
        let w = i % 4
        out[w] = u64.wrapping_add(out[w], msg[i])
        out[w] = (out[w] << 7) | (out[w] >> 57)
    }
    return out
}

// Swaps a and b when swap is all ones, and leaves them when it is zero,
// without a branch.
fn cswap(a: mut Secret[u64], b: mut Secret[u64], swap: Secret[u64]) {
    let t = swap & (a ^ b)
    a = a ^ t
    b = b ^ t
}

fn main() {
    let key: [4]Secret[u64] = [1, 2, 3, 4]
    let msg: [3]u64 = [10, 20, 30]
    let mine = tag(key, msg[..])
    let theirs = tag(key, msg[..])
    let same = subtle.equal_secrets(mine[..], theirs[..])
    println(f"tags match: {declassify(same) != 0}")

    let mut a: Secret[u64] = 5
    let mut b: Secret[u64] = 9
    cswap(&a, &b, 0xFFFF_FFFF_FFFF_FFFF)
    println(f"{declassify(a)} {declassify(b)}")
}
```

```text output=code/secrets_tag.dx
tags match: true
9 5
```

## Errors

A branch on a comparison of secrets:

```dx fails=code/secrets_branch.dx
fn pick(a: Secret[u64], b: Secret[u64]) -> Secret[u64] {
    if a == b {
        return a
    }
    return b
}

fn main() => println(f"{declassify(pick(1, 2))}")
```

```text error
code/secrets_branch.dx:2:10: if takes a bool, and a == b is a Secret[u64]: a branch on a secret shows in the time taken. Keep both results and pick one with subtle.choose_secret(m, a, b), where m is the comparison itself; or declassify(a == b) != 0, where the outcome is public; see docs/chapters/secrets.md
1 error(s)
```

A trapping addition of secrets:

```dx fails=code/secrets_add.dx
fn sum(a: Secret[u64], b: Secret[u64]) -> Secret[u64] => a + b

fn main() => println(f"{declassify(sum(1, 2))}")
```

```text error
code/secrets_add.dx:1:60: a + b traps on overflow, and the trap is a branch on secrets; write u64.wrapping_add(a, b); see docs/chapters/secrets.md
1 error(s)
```

A table indexed by a secret:

```dx fails=code/secrets_index.dx
fn lookup(table: [16]u8, i: Secret[int]) -> u8 => table[i]

fn main() {
    let t: [16]u8 = [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15]
    println(f"{lookup(t, 3)}")
}
```

```text error
code/secrets_index.dx:1:57: table[i] is indexed by a secret, and which entry is read shows in the cache; read every entry and keep one with a mask, as subtle.lookup(table, width, i, &out) does; see docs/chapters/secrets.md
1 error(s)
```
