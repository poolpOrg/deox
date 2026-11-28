# Coming from Python

<!-- snippets: tutorial/code/from_python.dx -->

The program is compiled before it runs, and every value has a type the
compiler knows. In exchange you get a native executable, errors found
before the first run, and tasks that use every core. The syntax is
braces rather than indentation, and `deox fmt` does the layout. Every
snippet in the right-hand column is a line of
[`tutorial/code/from_python.dx`](tutorial/code/from_python.dx), which
the test suite compiles.

| In Python | Here |
| --- | --- |
| `x = 42` (never reassigned) | `let x = 42` |
| `total = 0` (reassigned later) | `let mut total = 0` |
| `ok = True and not False` | `let ok = true && !false` |
| `def square(x: int) -> int:` | `fn square(x: int) -> int { return x * x }` |
| `def dial(addr, timeout=30):`, `dial(a, timeout=5)` | `fn dial(addr: string, timeout: int = 30)`, `dial(a, timeout: 5)` |
| `def total(*xs):`, `total(*numbers)` | `fn total(xs: ..int) -> int`, `total(..numbers)` |
| `xs = []` | `let mut xs = List[int]()` |
| `xs.append(3)` | `xs.push(3)` |
| `n = len(xs)` | `let n = xs.len()` |
| `last = xs[-1]` | `let last = xs[n - 1]` |
| `xs[10] if len(xs) > 10 else 0` | `let maybe = xs.get(10) or 0` |
| `xs.sort()` | `xs.sort(fn(a, b) { return a < b })` |
| `squares = [v * v for v in xs]` | `let squares = xs.map(fn(v) => v * v)` |
| `evens = [v for v in range(10) if v % 2 == 0]` | `collect(filter(range(0, 10), fn(v) => v % 2 == 0))` |
| `ages = {}` | `let mut ages = Map[string, int]()` |
| `ages["ada"] = 36` | `ages["ada"] = 36` |
| `age = ages.get("bob", 0)` | `let age = ages.get("bob") or 0` |
| `if "ada" in ages:` | `if ages.contains("ada") {` |
| `for k, v in ages.items():` | `for (k, v) in ages {` |
| `seen = set()` | `let mut seen = Set[string]()` |
| `for i in range(5):` | `for i in 0..5 {` |
| `for v in xs:` | `for v in xs {` |
| `for i, v in enumerate(xs):` | `for (i, v) in enumerate(xs.copy().into_iter()) {` |
| `while total > 100:` | `while total > 100 {` |
| `num, word = pair` | `let (num, word) = pair` |
| `"several" if n > 1 else "one"` | `if n > 1 { "several" } else { "one" }` |
| `match colour:` with `case Colour.RED:` | `let label = match colour {` with `Red   => "stop"` |
| `@dataclass class User:` | `struct User {` |
| `def greeting(self) -> str:` | `fn (u: User) greeting() -> string` |
| a method that changes `self` | `fn (u: mut User) birthday()` |
| `u = User(name="ada", age=36)` | `let mut u = User{ name: "ada", age: 36 }` |
| `class Colour(Enum):` | `enum Colour {` |
| `raise LookupError(name)` | `return Err(NoSuchUser(name: name.copy()))` |
| `found = lookup(users, "ada")` (may raise) | `let found = lookup(users, "ada")?` |
| `try: ... except LookupError as e:` | `match lookup(users, "bob") {` with `Err(e)    => print(e.message())` |
| `f"{name} is {age}, pi is {pi:.2f}"` | `f"{name} is {found.age}, pi is {pi:.2f}"` |
| `"a,b,c".split(",")` | `strings.split("a,b,c", ",")` |
| `"-".join(parts)` | `strings.join(parts, "-")` |
| `name.upper()` | `strings.to_upper(name)` |
| `int("12")` | `strings.parse_int("12") or 0` |
| `"  hi  ".strip()` | `strings.trim_space("  hi  ")` |
| `"d" in name` | `strings.contains(name, "d")` |
| `name[0:2]` | `name[0..2]` |
| `open(path).read()` | `os.read_file("/etc/hostname")` |
| `with open(path) as f:` | `with f = os.open("/etc/hostname")? {` |
| `json.loads(text)` | `json.parse("{\"n\": 1}")?` |
| `assert square(4) == 16, "square"` | `assert(square(4) == 16, "square")` |
| `sys.argv` | `os.args()` |

## Three things that will surprise you

**Assignment moves; it does not alias.** In Python `b = a` gives one
list two names, and a change through `b` shows through `a`. Here a
value has one owner. `let b = a` moves the list to `b`, and using `a`
afterwards is a compile error that tells you to write `a.copy()` if you
want two lists. Passing a value to a function lends it for the call and
you keep it, unless the function's parameter says `own`. Nothing is
freed late and nothing is collected: a value is released when its owner
goes out of scope. [Chapter 7](tutorial/07-ownership.md) walks through
the compiler's messages.

**There is no None and there are no exceptions.** A value that may be
missing has the type `Option[T]` and a function that may fail returns a
`Result[T, E]`. You cannot reach the value without saying what happens
otherwise: `or` gives a default, `?` passes the error to the caller,
`match` handles each case. Forgetting is a compile error, so the
failure you did not think about is found before the program runs
rather than in production. A `panic` exists, for bugs; it ends the
program and is not caught.

**Numbers and strings are what the machine has.** An `int` is 64 bits
and panics when arithmetic overflows; it does not grow. There are
several integer types and they do not mix: `size(i)` and `int(n)`
convert, and `/` on two integers is an integer. A `string` is UTF-8
bytes: `s.len()` counts bytes and `s[0]` is a byte, so `"é".len()` is 2.
`strings.runes(s)` walks the characters when that is what you want.

Smaller differences: a default is evaluated at each call that needs it,
not once when the function is defined, so `items: List[int] = List()`
is a new list every time; there are no keyword-only arguments and no
`**kwargs`; there is no inheritance, an `interface` and an `enum` cover
its uses; a `Map` is walked in no fixed order; and a test is a function
marked `@test` in a `_test.dx` file, run by `deox test DIR`.
