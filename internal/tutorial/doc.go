// Package tutorial holds no code: its test keeps the Markdown under
// docs/ honest. Every fenced block there that shows a program, a
// compiler error or a program's output is tied to a real file under a
// code/ directory beside the page, and the test compiles, runs and
// compares them.
//
// A block is tied by the words after the language on its opening fence,
// with paths relative to the page:
//
//	```dx file=code/01_hello.dx        the whole file, byte for byte; it must check
//	```dx part=code/14_urlcheck.dx     a run of whole lines of the file
//	```dx fails=code/07_moved.dx       the whole file; it must not check, and the
//	                                   next block, ```text error, is what the
//	                                   compiler prints for it
//	```dx exercise=code/01_greet       an exercise of the course: the block is
//	                                   its starter file, byte for byte
//	```dx fragment                     a sketch that is not compiled
//	```text output=code/05_control.dx  what the built program prints (args=... are
//	                                   its arguments)
//	```text stderr=code/04_overflow.dx what a program that fails prints on standard error
//	```text test=code/12_modules/textkit/slug   what deox test prints, times aside
//	```text git=deox.sum             a file deox get writes for the git example
//
// A file that sits in a package directory of its own, below a code/
// directory's top level, is checked as that directory. A `dx` block
// with none of these words fails the test, as does a file under code/
// that no page shows.
//
// An exercise is a package directory under a code/ directory that
// holds a solution/ directory: one starter file, the _test.dx files that
// grade it, and in solution/ an answer under the starter's name. Under
// each backend, the solution passes every test, the starter checks and
// fails every test, and a page shows the exercise (TestExercises).
//
// A page of the form docs/from-*.md names a companion file in a comment,
// `<!-- snippets: tutorial/code/from_go.dx -->`; every code span in the
// last column of its tables must occur in that file, which must check.
package tutorial
