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

fn main() {
    print(f"{double(21)}")
}
```

```text error
code/01_returns_nothing.dx:2:7: this value of type int is computed and never used
code/01_returns_nothing.dx:3:1: double must return a int on every path; add a return at the end
2 error(s)
```

**For discussion.** Why do the exercises return a string instead of
printing it?
