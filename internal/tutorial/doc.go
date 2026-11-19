// Package tutorial holds no code: its test keeps the Markdown under
// docs/ honest. Every fenced block there that shows a program, a
// compiler error or a program's output is tied to a real file under a
// code/ directory beside the page, and the test compiles, runs and
// compares them.
//
// A block is tied by the words after the language on its opening fence,
// with paths relative to the page:
//
//	```aj file=code/01_hello.aj        the whole file, byte for byte; it must check
//	```aj part=code/11_urlcheck.aj     a run of whole lines of the file
//	```aj fails=code/04_moved.aj       the whole file; it must not check, and the
//	                                   next block, ```text error, is what the
//	                                   compiler prints for it
//	```aj fragment                     a sketch that is not compiled
//	```text output=code/02_values.aj   what the built program prints (args=... are
//	                                   its arguments)
//	```text stderr=code/02_overflow.aj what a program that fails prints on standard error
//	```text test=code/09_modules/textkit/slug   what aljuna test prints, times aside
//	```text git=aljuna.sum             a file aljuna get writes for the git example
//
// A file that sits in a package directory of its own, below a code/
// directory's top level, is checked as that directory. An `aj` block
// with none of these words fails the test, as does a file under code/
// that no page shows.
//
// A page of the form docs/from-*.md names a companion file in a comment,
// `<!-- snippets: tutorial/code/from_go.aj -->`; every code span in the
// last column of its tables must occur in that file, which must check.
package tutorial
