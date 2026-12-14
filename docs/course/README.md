# A course with graded exercises

A first course in programming, written in deox, for students who have
written a little code or none. Each chapter is a short lesson and a
few exercises. Each exercise comes with tests the student runs with
`deox test`, and the grade is the tests that pass, one point each.
The plan is [docs/course.md](../course.md); its "Open questions"
lists the choices this course makes.

The test suite keeps the course working, as it keeps the tutorial
working (internal/tutorial). Every program a page shows compiles, and
every output it shows is what the program prints. For each exercise,
under both backends:

- the solution passes every test;
- the starter checks, and every one of its tests fails, so no test
  passes on an answer that does nothing;
- a page shows it.

## How an exercise is laid out

```text fragment
code/01_greet/
  greet.dx            the starter: what the student edits
  greet_test.dx       the tests, which grade the answer
  solution/greet.dx   an answer that passes them
```

A page shows the starter with an `exercise=` block and the tests with
a `file=` block. The solution is for the teacher, and no page shows
it.

To grade an answer, put the student's files in place of the starter
and run `deox test` in that directory: the last line gives the tests
that passed and the tests there are.

## Grading a class

Collect the answers in a directory a student, and a directory an
exercise below it. Beside each answer put the exercise's test file,
your copy and not the student's, so that the tests that grade are the
ones you handed out:

```text fragment
answers/
  ada/01_greet/greet.dx          Ada's answer
  ada/01_greet/greet_test.dx     the exercise's tests
  bob/01_greet/greet.dx
  bob/01_greet/greet_test.dx
  carol/01_greet/greet.dx
  carol/01_greet/greet_test.dx
```

`deox test answers/...` runs the tests of every directory below
`answers`, each test in a process of its own, and writes a line a
directory, which is a grade sheet to read:

```text fragment
ok    answers/ada/01_greet    3 passed
FAIL  answers/bob/01_greet    1 passed, 2 failed
FAIL  answers/carol/01_greet  the build failed
FAIL: 2 of 3 packages failed, 4 tests passed, 2 failed
```

Above each `FAIL` line is what the tests of that answer printed, or
the compiler's errors for an answer that does not compile.

For a grade sheet a program keeps, ask for the same run as JSON:

```text fragment
deox test -json answers/...
```

It writes one object a line, and nothing else. There is one for each
test when it has ended, and after a directory's tests one for the
directory itself, with no `Test`:

```text fragment
{"Action":"pass","Package":"answers/ada/01_greet","Test":"greets_a_name","Elapsed":0.001}
{"Action":"pass","Package":"answers/ada/01_greet","Test":"greets_the_world","Elapsed":0.001}
{"Action":"pass","Package":"answers/ada/01_greet","Test":"keeps_the_name_as_written","Elapsed":0.001}
{"Action":"pass","Package":"answers/ada/01_greet","Elapsed":0.412}
{"Action":"pass","Package":"answers/bob/01_greet","Test":"greets_a_name","Elapsed":0.001}
{"Action":"fail","Package":"answers/bob/01_greet","Test":"greets_the_world","Elapsed":0.001,"Output":"panic: world\n  at assert\n  at main.greets_the_world\n"}
```

- `Action` is `pass` or `fail`. A directory's own object fails when
  one of its tests did, or when the answer does not compile; it is
  `skip` for a directory with no tests.
- `Package` is the directory, so the student and the exercise are in
  it.
- `Test` is the test's name. A point a test: a student's grade for an
  exercise is the number of objects with their directory, a `Test`
  and `"Action":"pass"`.
- `Elapsed` is in seconds.
- `Output` is what a failing test printed. In a directory's own
  object it holds the compiler's errors when the answer did not
  compile, which is how to tell that case from an answer that is
  wrong: it has no test objects at all.

The names are those of `go test -json`, so a tool that reads the one
reads the other. The command ends with status 1 when any test failed
or any answer did not compile, and 0 when the whole class passed.

A test that never ends is stopped after a minute and fails, so one
answer with an endless loop does not hold the class.

## The chapters

1. [Values, functions and printing](01-values-and-functions.md)
2. [Conditions and loops](02-conditions-and-loops.md)
3. [Strings and text](03-strings-and-text.md)
4. [Lists and maps](04-lists-and-maps.md)
5. [Structs and methods](05-structs-and-methods.md)
6. [Enums and match](06-enums-and-match.md)
7. [Errors](07-errors.md)
8. [Ownership: who may change what](08-ownership.md)
9. [Interfaces and generics](09-interfaces-and-generics.md)
10. [Tests: writing your own](10-tests.md)
11. [Tasks and channels](11-tasks-and-channels.md)
12. [The project: a calculator](12-a-calculator.md)

Forty-five exercises in all. The last three build one program, an
expression calculator.

## Teacher's notes

### Chapter 1: values, functions and printing

**What it is for.** A function as a value in and a value out, and the
tests as the statement of a problem. One session of about an hour,
with the first half on the worked example.

**What students meet.** An expression on the last line of a function
does not return it. The compiler says what to add:

```dx fails=code/01_returns_nothing.dx
fn double(n: int) -> int {
    n * 2
}

fn main() => println(f"{double(21)}")
```

```text error
code/01_returns_nothing.dx:2:7: this value of type int is computed and never used
code/01_returns_nothing.dx:3:1: double must return a int on every path; add a return at the end
2 error(s)
```

**For discussion.** Why do the exercises return a string instead of
printing it?

### Chapter 2: conditions and loops

**What it is for.** A decision and a repetition, and a value that
changes as a loop goes round. Two sessions of about an hour: the
first up to fizzbuzz, the second for the two loops.

**What students meet.** A name bound with `let` does not change. The
compiler says what to write instead:

```dx fails=code/02_not_mut.dx
fn main() {
    let count = 0
    count += 1
    println(f"{count}")
}
```

```text error
code/02_not_mut.dx:3:5: cannot assign to count: it was declared with let; declare it with let mut
1 error(s)
```

They also write fizzbuzz with the test for 3 first, and 15 comes out
as "fizz": the test that fails names the case.

**For discussion.** `steps` ends for every number anyone has tried.
How would you know whether a loop you wrote always ends?

### Chapter 3: strings and text

**What it is for.** Text as something a program measures, reads byte
by byte and builds. One session of about an hour and a half.

**What students meet.** A byte of a string is a number, not a string
of one letter, so it is compared with `'h'` and not with `"h"`:

```dx fails=code/03_byte.dx
fn main() {
    let word = "hello"
    if word[0] == "h" { println("it starts with an h") }
}
```

```text error
code/03_byte.dx:3:16: mismatched types u8 and string; there are no implicit conversions, convert one side explicitly
1 error(s)
```

**For discussion.** `"café".len()` is 5. What does that say about
`is_palindrome` and a word like "été"?

### Chapter 4: lists and maps

**What it is for.** Many values under one name: in order, in a list,
and by key, in a map. An answer that may not be there, `int?`. Two
sessions of about an hour.

**What students meet.** A list bound with `let` cannot grow, for the
reason a number bound with `let` cannot change:

```dx fails=code/04_not_mut.dx
fn main() {
    let scores = [int][]
    scores.push(12)
    println(f"{scores.len()}")
}
```

```text error
code/04_not_mut.dx:3:5: cannot call push on scores: the method takes its receiver by mut and scores is immutable; declare it with let mut
1 error(s)
```

They also read `xs[0]` of an empty list in `largest`, and the test for
the empty list stops with an index out of range: the place to say why
the result is an `int?`.

**For discussion.** `unique` looks through its result for every
number. How long does that take for a list of a million numbers, and
what would a map change?

### Chapter 5: structs and methods

**What it is for.** Values that belong together, and the functions
that belong to them. A method that reads and a method that changes.
Two sessions of about an hour.

**What students meet.** A struct is made whole: a field left out is
refused, so no value has a field nobody set.

```dx fails=code/05_missing_field.dx
struct Point {
    x: int
    y: int
}

fn main() {
    let p = Point{ x: 3 }
    println(f"{p}")
}
```

```text error
code/05_missing_field.dx:7:18: missing field y in Point literal; every field must be given
1 error(s)
```

They also call a `mut` method on a value bound with `let`, and get the
message chapter 4 showed for `push`.

**For discussion.** `moved` returns a new point and `click` changes
its counter. When would you write a method each way?

### Chapter 6: enums and match

**What it is for.** A type that is one of a few cases, and code that
has an answer for each. Two sessions of about an hour.

**What students meet.** A `match` that forgets a case does not
compile, and the message names the case:

```dx fails=code/06_missing_case.dx
enum Light {
    Red
    Amber
    Green
}

fn may_go(l: Light) -> bool {
    return match l {
        Red   => false
        Green => true
    }
}

fn main() => println(f"{may_go(Light.Amber)}")
```

```text error
code/06_missing_case.dx:8:12: match is not exhaustive: Amber not covered; add an arm for it, or a wildcard arm
1 error(s)
```

Have them add a case to `Day` or `Move` and watch which functions the
compiler points at.

**For discussion.** `is_weekend` can end with `_ => false`. What do
you lose when a `match` has a `_`, the day someone adds a case?

### Chapter 7: errors

**What it is for.** A failure as a value the caller has to look at,
and the three ways to look: `match`, `or` and `?`. Two sessions of
about an hour; the second for `sum` and `find`.

**What students meet.** A result nobody looks at is refused, with the
ways to look at it:

```dx fails=code/07_dropped.dx
import "strings"

fn age(text: string) -> Result[int, string] {
    let n = strings.parse_int(text) or return Err("not a number")
    return Ok(n)
}

fn main() {
    age("forty")
    println("done")
}
```

```text error
code/07_dropped.dx:9:8: this Result is unused; propagate it with ?, match on it, use or, or write discard in front of it
1 error(s)
```

**For discussion.** `port_or` hides which error it was. When is that
the right thing for a program to do, and when is it a bug waiting?

### Chapter 8: ownership

**What it is for.** Reading a call and knowing what it can change. A
borrow, a `mut` parameter with its `&`, and a copy. One session of an
hour and a half. Resources, the values that move and are not copied,
are left to the tutorial's chapter 7.

**What students meet.** A `mut` parameter needs its `&` at the call,
and the compiler writes the call for them:

```dx fails=code/08_no_amp.dx
fn add_bonus(scores: mut List[int], bonus: int) {
    for i in 0..scores.len() { scores[i] += bonus }
}

fn main() {
    let mut scores = [12, 18, 9]
    add_bonus(scores, 2)
    println(f"{scores}")
}
```

```text error
code/08_no_amp.dx:7:15: parameter scores of add_bonus is mut; pass it as &scores
1 error(s)
```

**For discussion.** `add_title` and `titled` do the same work. Which
would you rather call from a program of ten thousand lines, and why?

### Chapter 9: interfaces and generics

**What it is for.** One function for many types: by what a type can
do, an interface, and by leaving the type open, a generic. Two
sessions of about an hour.

**What students meet.** A type that lacks a method of the interface
is refused where it is used as one, and the message names the method:

```dx fails=code/09_not_a_shape.dx
interface Shape {
    fn area() -> int
}

struct Square {
    side: int
}

fn (s: Square) area() -> int => s.side * s.side

struct Circle {
    radius: int
}

fn describe[T: Shape](s: T) -> string => f"area {s.area()}"

fn main() {
    println(describe(Square{ side: 3 }))
    println(describe(Circle{ radius: 2 }))
}
```

```text error
code/09_not_a_shape.dx:19:21: Circle does not satisfy Shape: it has no method area
1 error(s)
```

A student who returns a value of type `T` from a generic function, or
keeps one in a `let mut`, is told to copy it and to ask for
`copyable`, as `largest` does in the worked example.

**For discussion.** `position` needs `==` and `largest_at` needs `<`.
What would a function that sorts a list need, and one that removes its
repeats?

### Chapter 10: tests

**What it is for.** Choosing test cases: the ordinary one, the edge of
each rule, zero and nothing, and the case that tells two mistakes
apart. One session of an hour and a half.

**What students meet.** `assert` wants a condition, a `bool`, and a
value alone is not one:

```dx fails=code/10_not_a_bool.dx
fn double(n: int) -> int => n * 2

@test fn doubles() => assert(double(4), "double(4)")

fn main() => println(f"{double(4)}")
```

```text error
code/10_not_a_bool.dx:3:36: cannot use a value of type int as bool in argument cond of assert
1 error(s)
```

They also write a checker with one comparison and are surprised that
four wrong functions pass it; the names of the failing tests say
which.

**For discussion.** Your checker for `abs` passes the right function
and refuses four wrong ones. Does that prove the function right? What
would?

### Chapter 11: tasks and channels

**What it is for.** Work done at the same time, and values passed
between the workers. Two sessions of about an hour.

**What students meet.** Tasks may not change the same list at once.
The compiler refuses it before the program runs, where another
language would give a wrong answer now and then:

```dx fails=code/11_shared_list.dx
import "task"

fn main() {
    let mut squares = [int][]
    with s = task.scope() {
        for n in 1..=3 {
            s.start(fn() {
                squares.push(n * n)
                return Ok
            })
        }
        s.wait() or panic("a task failed")
    }
    println(f"{squares}")
}
```

```text error
code/11_shared_list.dx:8:17: this task changes squares and is started in a loop, so several would change it at once; collect the parts through handles instead
1 error(s)
```

In this course the way to collect the parts is a channel, as `total`
does. They also forget `close`, and the program waits for ever on a
channel nobody will send on: have them say which loop is waiting.

**For discussion.** Two cooks take from one channel of orders. What
can you say about the order the dishes come out in, and what can you
not?

### Chapter 12: the project

**What it is for.** A program in parts, each tested alone, each built
on the one before; a recursive type; errors that carry their place.
Three sessions, one for each exercise, and the second is the hard one.

**What students meet.** `?` passes an error to the caller, so the
caller's result must be able to hold one:

```dx fails=code/12_question_mark.dx
import "strings"

enum CalcError {
    NotANumber(text: string)
}

fn number(text: string) -> Result[int, CalcError] {
    let n = strings.parse_int(text) or return Err(NotANumber(text: text))
    return Ok(n)
}

fn double(text: string) -> int {
    let n = number(text)?
    return n * 2
}

fn main() => println(f"{double("21")}")
```

```text error
code/12_question_mark.dx:13:25: ? on a Result needs the enclosing function to return a Result; it returns int
1 error(s)
```

In `term` and `expression` they join the new factor on the wrong
side, and `10 - 4 - 3` comes out as 9: the test on grouping from the
left names it.

**For discussion.** The calculator does not read `-3` or `2 ^ 10`.
Which of the three steps would each change, and which tests would you
write first?
