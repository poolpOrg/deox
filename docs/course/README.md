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

## The chapters

1. [Values, functions and printing](01-values-and-functions.md)
2. [Conditions and loops](02-conditions-and-loops.md)
3. [Strings and text](03-strings-and-text.md)
4. [Lists and maps](04-lists-and-maps.md)

The plan has twelve chapters, ending with an expression calculator;
the rest come in later steps of docs/course.md.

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

fn main() => print(f"{double(21)}")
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
    print(f"{count}")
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
    if word[0] == "h" { print("it starts with an h") }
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
    print(f"{scores.len()}")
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
