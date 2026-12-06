# 7. Ownership, told by the compiler

There is no garbage collector. Every value has one owner, and it is
freed when its owner goes out of scope. The compiler keeps track, and
when it objects, the message says what to change. This chapter is those
messages. Each program below is wrong in one way, and what follows it
is what `deox check` prints.

If you know Rust, the model is the same with two differences: there are
no lifetime annotations, because a borrow never outlives the block it
was made in, and a value such as a string, a list or a struct of them
is copied wherever it is taken, so only a resource moves.

## A resource moves once

A value is copied where it is taken: `let b = a`, a field of a
literal, an `own` argument. For a string, a list or a map the copy
costs a count increment, and `a` stays usable. A resource is a type
with a destructor, such as a connection that is closed when its owner
ends, or a type that holds one. It is never copied behind your back:
a parameter marked `own` takes it, and after the call the caller no
longer has it.

```dx fails=code/07_moved.dx
struct Conn {
    name: string
}

fn (c: own Conn) drop() {
    print(f"closed {c.name}")
}

fn finish(c: own Conn) {
    print(f"closing {c.name}")
}

fn main() {
    let c = Conn{ name: "db" }
    finish(c)
    print(c.name)
}
```

```text error
code/07_moved.dx:16:11: c was moved at line 15 and cannot be used again; Conn cannot be copied, so c can be used once: borrow it at line 15 instead (pass it without own), or restructure so that the move is its last use
1 error(s)
```

The fix is in the message: use `c` before giving it away, or let
`finish` borrow it. A plain `let b = a` moves a resource as well.
Without the `drop` method, `Conn` would be a value, and `finish(c)`
would take a copy.

## Parameters borrow unless they say otherwise

A parameter with no keyword is a read-only borrow: the function looks,
the caller keeps the value and nothing is copied. A function that
changes its argument declares it `mut`, and the call marks the
argument with `&` so that the change is visible where it happens.

```dx fails=code/07_mut.dx
fn add_header(buf: mut strbuf, key: string, value: string) {
    buf.push(f"{key}: {value}\n")
}

fn main() {
    let mut buf = strbuf()
    add_header(buf, "Host", "example.org")
    print(buf.into_string())
}
```

```text error
code/07_mut.dx:7:16: parameter buf of add_header is mut; pass it as &buf
1 error(s)
```

## Arguments left out, and any number of them

A parameter may have a default, and the last one may take any number
of arguments.

```dx file=code/07_defaults.dx
import "path"

fn banner(text: string, width: size = 20, fill: string = "-") -> string {
    let mut sb = strbuf()
    sb.push(text)
    sb.push(" ")
    while sb.len() < width { sb.push(fill) }
    return sb.into_string()
}

fn longest(first: string, rest: ..string) -> size {
    let mut best = first.len()
    for s in rest {
        if s.len() > best { best = s.len() }
    }
    return best
}

fn main() {
    print(banner("defaults"))
    print(banner("narrow", 10))
    print(banner("named", fill: "="))

    let home = "/home/ada"
    let project = "notes"
    print(path.join(home, project, "todo.txt"))
    print(f"{home} and {project} are still here")

    let words = ["a", "list", "spread"]
    print(f"{longest("one")} {longest("one", "three")} {longest("", ..words)}")
}
```

```text output=code/07_defaults.dx
defaults -----------
narrow ---
named ==============
/home/ada/notes/todo.txt
/home/ada and notes are still here
3 5 6
```

`width: size = 20` gives the parameter a default: a call that leaves
the argument out gets it, and `fill: "="` passes a later one by name
without writing the ones before. The default is an expression, run
for each call that needs it; it can call a function, and it sees the
package's names, not the other parameters.

`rest: ..string` is a variadic parameter. Inside, `rest` is a slice,
`[]string`. A call passes its elements one after the other, or none,
or spreads a list with `..words`. The elements are borrowed like any
other argument: `path.join(home, project, "todo.txt")` leaves `home`
and `project` with their owner, which is why the next line can still
print them.

Both are for borrowed parameters. A `mut` or `own` argument is
always written: the call is where a reader sees what may change and
what is given away.

## let is not mut

```dx fails=code/07_assign.dx
fn main() {
    let total = 0
    for i in 0..10 {
        total += i
    }
    print(f"{total}")
}
```

```text error
code/07_assign.dx:4:9: cannot assign to total: it was declared with let; declare it with let mut
1 error(s)
```

## A borrow that is kept becomes a copy

Inside `for w in words`, `w` borrows an element of the list, which
costs nothing. Storing it in a variable that outlives the loop body
would keep that borrow alive, so the string is copied there instead:

```dx file=code/07_keep.dx
fn longest(words: List[string]) -> string {
    let mut best = ""
    for w in words {
        if w.len() > best.len() {
            best = w
        }
    }
    return best
}

fn main() {
    let mut words = List[string]()
    words.push("borrow")
    words.push("own")
    print(longest(words))
}
```

A borrow that cannot be copied stays one, and cannot be kept. A
struct owns what it holds, so it cannot hold a slice, which is a
borrow of someone else's storage.

```dx fails=code/07_field.dx
struct View {
    window: []u8
}

fn main() {
    let data: [4]u8 = [1, 2, 3, 4]
    let v = View{ window: data[1..3] }
    print(f"{v.window.len()}")
}
```

```text error
code/07_field.dx:2:13: field window is a slice, which is a borrow; a struct cannot hold a borrow (SPEC §2.2). Store a List or an owned array instead
code/07_field.dx:7:31: a slice is a borrow of the storage it views and cannot be kept in a struct (SPEC §2.2); keep a List or an array, or the bounds, and slice where the view is used
2 error(s)
```

## A loop walks what it began with

`for n in names` walks `names` as it was when the loop began. While
the body only reads, `n` borrows each element for free. When the body
changes `names`, the loop walks a copy instead, taken when it began:
the `push` is not walked, and it is seen after the loop.

```dx file=code/07_loop.dx
fn main() {
    let mut names = List[string]()
    names.push("ada")
    names.push("grace")
    for n in names {
        if n == "ada" {
            names.push("ada again")
        }
    }
    print(f"{names.len()}")
}
```

```text output=code/07_loop.dx
3
```

What cannot be copied stays borrowed, and is read-only while the
borrow lasts: a list of resources, a slice, an array. The same rule
covers one call: a value cannot be passed both to change and to read.

```dx fails=code/07_alias.dx
fn append_all(dst: mut List[int], src: List[int]) {
    for x in src {
        dst.push(x)
    }
}

fn main() {
    let mut xs = List[int]()
    xs.push(1)
    append_all(&xs, xs)
    print(f"{xs.len()}")
}
```

```text error
code/07_alias.dx:10:21: xs is borrowed mutably and used again in the same call; evaluate the other use into a variable first
1 error(s)
```

## A result is not ignored

Not ownership, but the same compiler: a `Result` must be used.

```dx fails=code/07_discard.dx
import "os"

fn main() {
    os.remove("/tmp/scratch.txt")
    print("done")
}
```

```text error
code/07_discard.dx:4:14: this Result is unused; propagate it with ?, match on it, use or, or write discard in front of it
1 error(s)
```

## The three modes together

```dx file=code/07_modes.dx
struct Conn {
    name: string
    sent: int
}

// Borrow, the default: the function reads and the caller keeps the value.
fn label(c: Conn) -> string { return f"{c.name} ({c.sent} sent)" }

// mut: the function changes the caller's value. The call says so with &.
fn send(c: mut Conn, msg: string) {
    c.sent += msg.len() as int
}

// own: the function takes the value. The caller cannot use it afterwards.
fn finish(c: own Conn) {
    print(f"closing {c.name}")
}

// A result that is a borrow says so; it borrows from the one parameter.
fn longest(words: List[string]) -> borrow string {
    let mut best: size = 0
    for i in 0..words.len() {
        if words[i].len() > words[best].len() { best = i }
    }
    return words[best]
}

fn main() {
    let mut c = Conn{ name: "db", sent: 0 }
    send(&c, "hello")
    print(label(c))

    let spare = c.copy()  // an explicit copy: two values now
    finish(c)             // c is gone
    print(label(spare))   // spare is not

    let mut words = List[string]()
    words.push("borrow")
    words.push("own")
    {
        let w = longest(words)  // a borrow of words, until the block ends
        print(w)
    }
    let kept = longest(words).copy()  // an owned string
    words.push("mut")                 // fine: nothing borrows words any more
    print(f"{kept} is still here; {words.len()} words")
}
```

```text output=code/07_modes.dx
db (5 sent)
closing db
db (5 sent)
borrow
borrow is still here; 3 words
```

A function that returns a borrow says `-> borrow T`. The caller's
borrow lasts until the end of the block it was made in, which is why
`w` sits in a block of its own here: once that block ends, `words` may
change again. `longest(words).copy()` is the other way out.

The rules in one place:

- A value has one owner. Passing it to an `own` parameter, assigning it
  to another name, or returning it moves it.
- A parameter borrows by default, changes with `mut` (and `&` at the
  call), takes with `own`.
- A borrow lasts until the end of its block. While it lasts, what it
  borrows from is read-only.
- A struct, a list or a channel holds owned values, never borrows.
- `.copy()` is the only thing that copies, and you always see it.

When data really has several owners, or points back at its parent, you
want a handle: [chapter 10](10-handles.md).

Next: [collections, strings and slices](08-collections.md).
