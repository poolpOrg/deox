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
literal, an argument a function keeps. For a string, a list or a map
the copy costs a count increment, and `a` stays usable. A resource is
a type with a destructor, such as a connection that is closed when its
owner ends, or a type that holds one. It is never copied behind your
back: a function that keeps it takes it, and after the call the caller
no longer has it. Nobody writes which parameters a function keeps: the
compiler reads it from the body, which keeps one it stores, returns,
passes to a function that keeps it, or ends with `drop`, and `deox doc`
and the editor show it ("keeps c").

```dx fails=code/07_moved.dx
struct Conn {
    name: string
}

fn (c: own Conn) drop() => println(f"closed {c.name}")

// Keeps c: it stores it in the pool.
fn finish(c: Conn, pool: mut List[Conn]) => pool.push(c)

fn main() {
    let mut pool = [Conn][]
    let c = Conn{ name: "db" }
    finish(c, &pool)
    println(c.name)
}
```

```text error
code/07_moved.dx:14:13: c was moved into finish at line 13 (line 8 keeps it) and cannot be used again; finish keeps what it is given and Conn cannot be copied, so c can be used once: use it before the call, or make the call its last use
1 error(s)
```

The fix is in the message: use `c` before giving it away, or make the
call its last use. A plain `let b = a` moves a resource as well.
Without the `drop` method, `Conn` would be a value, and `finish(c)`
would take a copy.

## drop ends a value early

A resource ends with its scope. `drop(x)` ends it where the call is
written: the connection below is closed in the middle of `main`, and
`cache` is gone from that line on. A function that means to take
something from its caller and finish it says so the same way, with
`drop` as the last thing it does: `finish` only reads `c`, and without
its last line it would borrow it and `db` would live to the end of
`main`.

```dx file=code/07_drop.dx
struct Conn {
    name: string
}

fn (c: own Conn) drop() => println(f"closed {c.name}")

fn finish(c: Conn) {
    println(f"finishing {c.name}")
    drop(c)
}

fn main() {
    let db = Conn{ name: "db" }
    let cache = Conn{ name: "cache" }
    finish(db)
    println("db is finished")
    drop(cache)
    println("end of main")
}
```

```text output=code/07_drop.dx
finishing db
closed db
db is finished
closed cache
end of main
```

Using `db` or `cache` after those lines is the error of the section
above, said as a drop. For a value, a string or a list, `drop` ends
the name, and the memory goes when its last copy does.

## Parameters borrow unless they say otherwise

A parameter with no keyword is a read-only borrow: the function looks,
the caller keeps the value and nothing is copied. A function that
changes its argument declares it `mut`, and the call marks the
argument with `&` so that the change is visible where it happens.

```dx fails=code/07_mut.dx
fn add_header(buf: mut string, key: string, value: string) => buf.push(f"{key}: {value}\n")

fn main() {
    let mut buf = ""
    add_header(buf, "Host", "example.org")
    println(buf)
}
```

```text error
code/07_mut.dx:5:16: parameter buf of add_header is mut; pass it as &buf
1 error(s)
```

## Arguments left out, and any number of them

A parameter may have a default, and the last one may take any number
of arguments.

```dx file=code/07_defaults.dx
import "path"

fn banner(text: string, width: int = 20, fill: string = "-") -> string {
    let mut sb = ""
    sb.push(text)
    sb.push(" ")
    while sb.len() < width { sb.push(fill) }
    return sb
}

fn longest(first: string, rest: ..string) -> int {
    let mut best = first.len()
    for s in rest {
        if s.len() > best { best = s.len() }
    }
    return best
}

fn main() {
    println(banner("defaults"))
    println(banner("narrow", 10))
    println(banner("named", fill: "="))

    let home = "/home/ada"
    let project = "notes"
    println(path.join(home, project, "todo.txt"))
    println(f"{home} and {project} are still here")

    let words = ["a", "list", "spread"]
    println(f"{longest("one")} {longest("one", "three")} {longest("", ..words)}")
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

`width: int = 20` gives the parameter a default: a call that leaves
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

Both are for borrowed parameters. A `mut` argument, or one the
function keeps, is always written: the call is where a reader sees
what may change and what is given away.

## let is not mut

```dx fails=code/07_assign.dx
fn main() {
    let total = 0
    for i in 0..10 {
        total += i
    }
    println(f"{total}")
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
    let mut words = [string][]
    words.push("borrow")
    words.push("own")
    println(longest(words))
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
    println(f"{v.window.len()}")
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
    let mut names = [string][]
    names.push("ada")
    names.push("grace")
    for n in names {
        if n == "ada" {
            names.push("ada again")
        }
    }
    println(f"{names.len()}")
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
    let mut xs = [int][]
    xs.push(1)
    append_all(&xs, xs)
    println(f"{xs.len()}")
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
    println("done")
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

// A destructor makes Conn a resource: it is closed once, by its owner.
fn (c: own Conn) drop() => println(f"closed {c.name}")

// Borrow, the default: the function reads and the caller keeps the value.
fn label(c: Conn) -> string => f"{c.name} ({c.sent} sent)"

// mut: the function changes the caller's value. The call says so with &.
fn send(c: mut Conn, msg: string) => c.sent += msg.len() as int

// Keeps c, as its body says with drop: the function takes the resource.
// The caller cannot use it afterwards.
fn finish(c: Conn) {
    println(f"closing {c.name}")
    drop(c)
}

// A result that is a part of a parameter needs no word: the body says so,
// and a caller that keeps it gets a copy.
fn longest(words: List[string]) -> string {
    let mut best: int = 0
    for i in 0..words.len() {
        if words[i].len() > words[best].len() { best = i }
    }
    return words[best]
}

fn main() {
    let mut c = Conn{ name: "db", sent: 0 }
    send(&c, "hello")
    println(label(c))

    let name = c.name  // a string is a value: name is a copy of its own
    finish(c)          // c is gone, and closed
    println(name)      // name is not

    let mut words = [string][]
    words.push("borrow")
    words.push("own")
    let kept = longest(words)  // reads words where it lies
    println(kept)
    words.push("mut")  // fine: kept is a value, and keeps its own copy
    println(f"{kept} is still here; {words.len()} words")
}
```

```text output=code/07_modes.dx
db (5 sent)
closing db
closed db
db
borrow
borrow is still here; 3 words
```

`Conn` has a destructor, so it is a resource: `finish` keeps it, as its
body's `drop` says, and after the call `c` is gone. Its name is a string, a value:
`let name = c.name` is a copy of its own, and outlives the connection.

A result that is a part of a parameter needs no word: the body says
so, as `longest`'s does. What `longest` returns is a string, so `kept`
reads `words` where it lies until `words` changes, and keeps a copy of
its own from then on. A borrow of
something that is not a value, a resource or a slice, lasts until the
end of the block it was made in, and what it borrows from is read-only
until then.

The rules in one place:

- A value (a number, a string, a list, a map, a struct of them) is
  copied where it is taken: by a `let`, an argument a function keeps,
  a field, a return. Nobody writes the copy; `deox explain PATH` lists
  each one, and says when a change in a loop copies all a value holds
  on every turn.
- A resource has one owner. Passing it to a function that keeps it,
  assigning it to another name, or returning it moves it.
- A parameter borrows unless the function's body keeps it, and changes
  with `mut` (and `&` at the call). The compiler reads which from the
  body, and `deox doc` shows it. `own` is written only where the
  compiler has no body to read, a method of an interface or a function
  type, and on `drop`'s own receiver.
- A borrow of a resource or a slice lasts until the end of its block.
  While it lasts, what it borrows from is read-only.
- A struct, a list or a channel holds owned values, never borrows.

When data really has several owners, or points back at its parent, you
want a handle: [chapter 10](10-handles.md).

Next: [collections, strings and slices](08-collections.md).
