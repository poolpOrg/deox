package cgen

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// compile checks and generates src, compiles it with the system C
// compiler, and returns the path of the executable.
func compile(t *testing.T, name string, src []byte) string {
	t.Helper()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, name, src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	return compileC(t, c, Links(info)...)
}

// TestModuleProgram compiles the two-module fixture as a package
// directory and runs it.
func TestModuleProgram(t *testing.T) {
	needCC(t)
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, "../checker/testdata/modules/app/cmd/app")
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	bin := compileC(t, c)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	want := "hello module 42\ns3cret\n8 " + runtime.GOOS + " two files\n"
	if string(out) != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

// compileC builds a generated translation unit with the system C
// compiler, linking the given libraries, and returns the executable.
// The runtime is linked from the one compiled for the run, and a unit
// already built in this run (by another test, or under another name)
// is not built again: see main_test.go.
func compileC(t *testing.T, c string, libs ...string) string {
	t.Helper()
	return compileCAt(t, nil, c, libs...)
}

// compileCAt is compileC with flags of its own after $DEOX_CFLAGS's: an
// optimisation level, a link flag. nil is compileC.
func compileCAt(t *testing.T, extra []string, c string, libs ...string) string {
	t.Helper()
	// What this machine's system asks of a build, as the driver passes
	// it (internal/target): nothing on most, a few flags on Windows.
	host := target.Host()
	cc := target.HostCCEnv(target.OnPath)
	flags := append([]string{"-std=gnu11", "-O1"}, host.ThreadFlags()...)
	flags = append(flags, host.CFlags()...)
	flags = append(flags, "-Wno-unused", "-Wno-parentheses-equality")
	flags = append(flags, envCFlags()...)
	flags = append(flags, extra...)
	key := sharedKey("c", cc, strings.Join(flags, " "), strings.Join(libs, " "), c)
	return sharedBuild(t, key, func(dir, bin string) string {
		rtObj, include, fail := sharedRuntimeObject(cc, flags)
		if fail != "" {
			return fail
		}
		src := filepath.Join(dir, "prog.c")
		if err := os.WriteFile(src, []byte(c), 0o644); err != nil {
			return err.Error()
		}
		args := append(append([]string{}, flags...), AsmFlags(host, c)...)
		args = append(args, "-o", bin, src, rtObj, "-I", include, "-lm")
		args = append(args, target.HostLibraryFlags(libs)...)
		pkgCFlags, linkArgs, err := target.LinkFlags(libs)
		if err != nil {
			return err.Error()
		}
		args = append(args, pkgCFlags...)
		for _, a := range linkArgs {
			if a != "-lm" {
				args = append(args, a)
			}
		}
		args = append(args, host.LDFlags()...)
		if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
			return fmt.Sprintf("cc: %v\n%s\n--- generated C ---\n%s", err, out, c)
		}
		return ""
	})
}

// envCFlags are the flags $DEOX_CFLAGS adds to every C compilation of
// these tests, the runtime's included, as it does to the driver's: a
// run with DEOX_CFLAGS="-fsanitize=address,undefined" puts the programs
// the tests build under the sanitizers.
func envCFlags() []string { return strings.Fields(os.Getenv("DEOX_CFLAGS")) }

// underASan reports whether $DEOX_CFLAGS puts the programs under
// AddressSanitizer, whose runtime keeps the frames of instrumented
// functions on a fake stack by default (detect_stack_use_after_return):
// a test that scans the real stack for what a frame left sees nothing.
func underASan() bool {
	for _, f := range envCFlags() {
		if strings.HasPrefix(f, "-fsanitize=") && strings.Contains(f, "address") {
			return true
		}
	}
	return false
}

func needCC(t *testing.T) {
	if _, err := exec.LookPath(target.HostCCEnv(target.OnPath)); err != nil {
		t.Skip("no C compiler")
	}
}

// TestWordcount runs the word counter on two small files, an empty one,
// and a missing one.
func TestWordcount(t *testing.T) {
	needCC(t)
	src, err := os.ReadFile("../../examples/wordcount.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "wordcount.dx", src)
	dir := t.TempDir()
	a := filepath.Join(dir, "a.txt")
	b := filepath.Join(dir, "b.txt")
	empty := filepath.Join(dir, "empty.txt")
	os.WriteFile(a, []byte("one two three\nfour\n"), 0o644)
	os.WriteFile(b, []byte("  five   six  "), 0o644)
	os.WriteFile(empty, nil, 0o644)
	out, err := exec.Command(bin, a, b, empty, filepath.Join(dir, "missing.txt")).CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	got := string(out)
	for _, want := range []string{a + ": 4", b + ": 2", empty + ": " + empty + ": empty", "missing.txt: not found", "total: 6"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
}

// TestPrograms compiles the checker's clean test programs and compares
// their output with what they must print.
// floatWant is what ok/float.dx prints: what it prints with f64 written
// for float (#608 step 5d).
const floatWant = "4.375 0.666667 -1.5 true true 2.25\n" +
	"1.79769e+308 -1.79769e+308 2.22045e-16\n" +
	"true true\n" +
	"4609434218613702656 1.5 true\n" +
	"4.375 4.375 4 4.375 7 3 1.5 1.5 1 4 255\n" +
	"4.38        4.4| 4.375000e+00\n" +
	"P{x: 1.5, y: 2.25} true\n" +
	"6.75 [1, 2.5, 3.25] 4.5 3.75\n" +
	"false nan inf 6.75 3.375\n" +
	"{\"a\": 1} 2 Some(1.5) (1.5, 2.25)\n" +
	"2 [1, 2, 3]\n" +
	"12.5 12.5 12.5\n" +
	"1500\n" +
	"0.5\n"

func TestPrograms(t *testing.T) {
	needCC(t)
	cases := []struct {
		file      string
		files     map[string]string // fixture files in the working directory
		wantOut   string
		wantExit  int
		wantPanic string   // with wantExit -1: the panic message; default "index out of range"
		workers   int      // DEOX_WORKERS; 0 leaves the default
		env       []string // more of the program's environment, NAME=VALUE
		dir       string   // where the file lives; default ../checker/testdata/ok
		stdin     string   // fed to the program
		wantErr   string   // exact stderr, when set
		args      []string
		libcrypto bool // the program links libcrypto, and is skipped without it
		vulkan    bool // the program imports gpu, which links the Vulkan loader, and is skipped without it
		gtk       bool // the program imports gtk/gtk.h, and is skipped without GTK 4 or a display
	}{
		{
			// println(a, b, c): several things to print, joined by a
			// space, to standard output, standard error and a writer.
			file:    "printmany.dx",
			wantOut: "x = 3 y = 4.5\n1 2 true c ada\n3\nada\n4.5\nPoint{x: 1, y: 2} [1, 2, 3] Some(7) 21\u00b0C\n003 and 4.50\nstep 1\nstep 2\nstep 3\n1 2 3\na   b \n \nto a writer 7\n1 2\n3 writes\nto standard output 3\nthree 3\n1 then 2\n",
			wantErr: "on standard error 3 4.5\n3 ada\n3\n",
		},
		{
			// print(x, to: w): a buffer, a failing writer, a handle,
			// standard output and error, a socket and a file.
			file:    "printto.dx",
			wantOut: "plain\n3 writes: 19 bytes\none\ntwo 2\nreport 3\n\ntried 2 times\nshout: 6 bytes\nto standard output, by name\nthe socket read: over the wire\nand 2 lines\n\nthe file holds: kept\nin a file\n\nthe destination\nthen the text\nin that order\none line of 3\n3 writes: 4 bytes\nabc\nto standard output, without a newline\n3 writes\nfrom a closure\nfrom an arm\n",
			wantErr: "to standard error\na line for standard error\nand two eprints on one\n",
		},
		{
			// A mut method called through a bounded type parameter
			// given a shared handle changes the object behind it
			// (#2012).
			file:    "boundmuthandle.dx",
			wantOut: "1001 1001\n1000 0\n7\n",
		},
		{
			// The same through a borrow that lives: the change panics
			// (#2012).
			file:      "boundmutxl.dx",
			dir:       "testdata",
			wantOut:   "drop 120\n",
			wantExit:  -1,
			wantPanic: "exclusivity violation",
		},
		{
			// A handle boxed into an interface value: its methods reach
			// the object behind it, a mut one changing it for every
			// handle (#2044).
			file:    "ifacefromhandle.dx",
			wantOut: "shared\nref\nshared\n2 2\nspent shared\nshared still\n",
		},
		{
			// A named handle, tuple, array and function type as a
			// struct's field, an enum's payload, a List's element and a
			// Map's value, an Option of each, a generic's argument and an
			// indexed element; and a named channel type (#2147; the LLVM
			// backend's, which panicked the compiler, in TestLLVMBackend).
			file:    "namedkinds.dx",
			wantOut: "field 4, option 4\n1 one 3 42\nnone is none: true\ncell 4\npair 2 two\ntrio 15\nstep 30\nempty\ncells 3 sum 23\nindexed 8 7 false 3\ngeneric 8 five 2 3\nb 2 4\nmap cell 8\nmap pair nine\nmap trio 8\nmap step 36\nmap sizes 2 1 1 1\npipe 11\n",
		},
		{
			// A private type's bounds read from its fields: a Map's key,
			// a chain through another private type, an enum's payload,
			// a type declaration and a tuple key (#608 step 14).
			file:    "privatetypebounds.dx",
			wantOut: "2 1 0 1 0 0\n42 true\n",
		},
		{
			// The operations a named type keeps from what it is declared
			// over, a kind at a time; close() on a named channel and *p
			// through a named pointer were refused (#2150).
			file:    "namedops.dx",
			wantOut: "pipe select Some(2)\npipe 1 7 -1\npointer 7\npointee 7\nhandle 10\ntuple match one\ntuple 1 one 1 one true 7 2\narray 20 12 2 true\nslice 1 2 6\nfn 6 8\nstring 101 el true\nnumber 25 true\ngeneric c b 1\n",
		},
		{
			// The same, changed while a borrow through another handle
			// lives: the change panics (#2044).
			file:      "ifacefromhandlexl.dx",
			dir:       "testdata",
			wantOut:   "drop 120\n",
			wantExit:  -1,
			wantPanic: "exclusivity violation",
		},
		{
			// A method that reads its object, through an interface value
			// over a shared handle, changing it through another handle:
			// the forwarder's borrow traps it (#2044, values' review).
			file:      "ifacelookxl.dx",
			dir:       "testdata",
			wantExit:  -1,
			wantPanic: "exclusivity violation",
		},
		{
			// A read method through an interface value over a shared
			// handle whose closure changes the object through another
			// handle: the forwarder's borrow traps it (#2044, asm's
			// review).
			file:      "ifacewalkxl.dx",
			dir:       "testdata",
			wantExit:  -1,
			wantPanic: "exclusivity violation",
		},
		{
			// A shared handle boxed into an interface that can cycle,
			// read and changed through it, and taken out of a candidate
			// box by the lends path: each cycle collected (#2044 with
			// #2041).
			file:    "ifacehandlecycles.dx",
			dir:     "testdata",
			wantOut: "named read\ndrop holder read\nread: 0 left\nrenamed after after\ndrop holder mut\nmut: 0 left\ntook taken\ndrop holder taken\ntaken: 0 left\nballast 32\n",
		},
		{
			file:    "guards.dx",
			wantOut: "zero\nnegative\ndigit 7\nround 20\neven\nodd\nempty\n!bang-with-a-long-tail\ntext plain\ndrop second\ndrop first\nfirst\ndrop one\ndrop a-long-name\nlong a-long-name\ndrop y\ndrop x\nx+y\nbig\nnum 5\nstop\n42 99 4 0\nnone\ndrop made-1\ngot made-1\ndrop made-2\nanother\nmade-7\n6\nend\ndrop made-7\n",
		},
		{
			file:     "neverend.dx",
			wantOut:  "3 1\n",
			wantExit: 7,
		},
		{
			file:    "variantinst.dx",
			wantOut: "e\n3\nnone\n0.5\n",
		},
		{
			file:    "arrowstmt.dx",
			wantOut: "even 2\neven 4\nfive\neven 6\n1\n3\n4\ngot 7 14\nHEY\nneg zero pos 21 3 big 3 yes 5 16 0\nboth a only none some none\nboth none not a\n",
		},
		{
			file:    "looparrow.dx",
			wantOut: "13 14 23 24 \n0\ngot 1 got 2 \nrow 0 of 3\nrow 1 of 3\n2 4 \n78none\n10 20 \n210\n",
		},
		{
			file:    "looparrowmain.dx",
			wantOut: strings.Repeat("test\n", 10),
		},
		{
			file:    "assocbound.dx",
			wantOut: "home\nerror: no /x\nno /y\nerror: no /z\n",
		},
		{
			file:    "enumerate.dx",
			wantOut: "0 10\n1 20\n2 30\n3 after\na 0 7\na 2 9\n80\nr 0 1\nr 1 2\np\nq\nit 0 10\nit 1 20\nit 2 30\na\n3\ny 0 1\ny 1 2\n3\nb 0 7\ndrop 7\ndrop 8\ndrop 9\nafter break\ndrop 1\ndrop 2\n",
		},
		{
			file:    "ioerrpath.dx",
			wantOut: "open /nope/missing.txt: not found\ncreate /nope/missing.txt: not found\nread /nope/missing.txt: not found\nwrite /nope/missing.txt: not found\nappend /nope/missing.txt: not found\nstat /nope/missing.txt: not found\nlstat /nope/missing.txt: not found\nread_dir /nope: not found\nremove /nope/missing.txt: not found\nmkdir /nope/dir: not found\nrename /nope/missing.txt /nope/b.txt: not found\nread_link /nope/missing.txt: not found\nchmod /nope/missing.txt: not found\nsymlink /nope/missing.txt: not found\nread | /nope/missing.txt | not found\nread \"/nope/a\\nb\\x1b[31m.txt\": not found | 18\n",
		},
		{
			file:    "barebranch.dx",
			wantOut: "A 1\nB\nC hi\nC own\nA 1.5\nB\nA 9\nC n=3\n2 3 4\ndrop 4\ndrop 3\ndrop 2\ndrop 2\ndrop 3\n0 0 4\ndrop 4\n",
		},
		{
			file:    "selfconst.dx",
			wantOut: "halt\nrun 0\nat the limit\nunder or over\n",
		},
		{
			file:    "handover.dx",
			wantOut: "nothing to do\n/todos.json: 3 items\n",
		},
		{
			file:    "infermode.dx",
			wantOut: "1 1\n4\nclose 4\nclose 5\n2 2\n1 2 true 6 9 10\nclose 10\nclose 9\nclose 7\nclose 8\nclose 6\nclose 3\nclose 2\nclose 1\n",
		},
		{
			// A body checked twice, the second time owning what the
			// first borrowed: no mark of the first check is left for
			// the backends, and each Conn is closed once.
			file:    "recheck.dx",
			wantOut: "let 2\nclose 2\nafter let\nfull 4\nclose 4\nafter match\nused 6 6\nclose 6\nafter used\nwalk 8\nclose 8\nafter walk\nend 1 0 1 0 1 0\ntwo had 2\none two again 2 3\n5 4 6 7\n9 8\nclose 9\nclose 8\nclose 6\nclose 7\nclose 5\nclose 4\nclose 2\nclose 3\nclose 1\nclose 7\nclose 5\nclose 3\nclose 1\n",
		},
		{
			// Package-level values checked in a check of a body that
			// is undone are checked again, and a call's defaults are
			// built once.
			file:    "undonevalue.dx",
			wantOut: "conn-1conn-4 x-7\nclose 1\n46 42 3 conn-4\nconn-5conn-4 x-7\nclose 5\n50\n",
		},
		{
			// copyable inferred from an implicit copy of a T: the use is
			// the copy.
			file:    "infercopy.dx",
			wantOut: "1 9 3 k a 6 6 2\nabab 12 3 7 x 34 10 4\n",
		},
		{
			// A tuple that names a variable twice where nothing moves
			// twice: values, a field read, a copied handle.
			file:    "tupletwice.dx",
			wantOut: "6 texttext 3 p text p\n6\n1 one 2 4\ntexts texts\n7\nclose 4 four\nclose 3 three\nclose 2 two!\nclose 1 one\n",
		},
		{
			// drop(x): a resource ends at the call, and a body that
			// drops its parameter takes it from the caller.
			file:    "dropcall.dx",
			wantOut: "1\nclosing 1\nclose 1\nafter close\nclose 2\nafter holder\ntext!\nclose 3\n6\nclose 4\n4\nclose 5\n0\nclose 6\nclose 7\nclose 8\nafter list\nclose 9\n6\nend\nclose 10\n",
		},
		{
			// An interface value and a handle that are stored, returned
			// or captured are kept, by their bodies.
			file:    "inferhandle.dx",
			wantOut: "12\n16\n90\n63\nclose 5\nclose 2\nclose 3\nclose 4\nclose 1\n",
		},
		{
			// Methods' modes, read from their bodies and from the
			// interfaces their types claim.
			file:    "infermethod.dx",
			wantOut: "1 1\nclose 6\ntake 16\nmeasure 7 7\nclose 8\ndrain 18\nclose 9\ndrain 109\nclose 10\nsink 30\nclose 11\ndrain 211\nclose 12\nsink 312\nclose 13\nopen 26\nclose 14\nafter take\ndrain 14\nclose 15\nclose 16\nsink 315 316\n2 3 4 5\nclose 7\nclose 5\nclose 4\nclose 3\nclose 2\nclose 1\n",
		},
		{
			// A generic call's type parameter read from an argument that
			// is a call with a fixed result, its result boxed into the
			// interface wanted (#2073).
			file:    "infercalls.dx",
			wantOut: "circle 1; circle 2; circle 14; circle 5; circle 7; circle 8\n",
		},
		{
			// A literal for a KT[T] that alone says T (#2169).
			file:    "namedinferalone.dx",
			wantOut: "2 7 b\n7\n8 8 8\n",
		},
		{
			// A literal where a parameter of a named type is wanted, in
			// a generic call whose type arguments are inferred: a
			// closure, a string, a bool, a number, a tuple and an array,
			// for a named type without the call's T, and for one with
			// it once another argument says T (#2169).
			file:    "namedinfer.dx",
			wantOut: "2\nhello deox\nhello de2ox\ntrue 8080\n1 one\n6 9\n42\n7 b\n42 7 b 200\n3\n",
		},
		{
			// A closure literal for a KT[T] whose T only the wanted
			// result says (#2169).
			file:    "namedinferwant.dx",
			wantOut: "true true true 7\n",
		},
		{
			// A public value beside a secret in an inferred generic
			// call, in either order, is taken as a secret (#2229).
			file:    "secretinfer.dx",
			wantOut: "9 7 9 7 7 1 16 9\n",
		},
		{
			// Two closures joined by an if or a match: copied with no
			// captures in either, moved with captures in one, its
			// environment freed once (#2249).
			file:    "plainjoin.dx",
			wantOut: "4 4 52 54 6 6 52\n",
		},
		{
			// Type arguments after an expression written as in an
			// annotation: tuples holding a handle, a channel, a pointer
			// or a function type, nested, with ?, and array types (#2151).
			file:    "typeargtypes.dx",
			wantOut: "one two\ntrue true true true true\ntrue true true true true\ntrue true true true 1\ntrue true true\n",
		},
		{
			// A dereference alone between brackets indexes (#2151).
			file:    "derefindex.dx",
			wantOut: "20 30\n",
		},
		{
			// A dereference in a tuple key and a closure called between
			// brackets stay values (#2151).
			file:    "bracketkeys.dx",
			wantOut: "one two two one\none two\n20 30\none two\n",
		},
		{
			// The modes with no resource type to go by: a type
			// parameter's, a function value's, a closure's parameter
			// and capture, and a parameter a let names or takes apart.
			file:    "inferfn.dx",
			wantOut: "1 again again 7 3\nclose 3\nfirst 2\neither 11 12\n3 3 again again again\n7\n12\n22\n12\n6\nserver\n1\n10\nclose 10\nclose 9\nclose 8\nclose 7\nclose 6\nclose 5\nclose 4\nclose 12\nclose 11\nclose 2\nclose 1\n",
		},
		{
			// A task's handle taken twice through a copy: the second
			// take says the result was already taken, not that the
			// task has not ended, and the value is dropped once.
			file:      "taketwice.dx",
			wantOut:   "took r\ndrop r\n",
			wantExit:  -1,
			wantPanic: "take of a task whose result was already taken",
		},
		{
			// The adapter when the method panics: the value an
			// interface keeps and the method borrowed is dropped by
			// the method table entry's handler.
			file:      "adapterpanic.dx",
			args:      []string{"value"},
			wantOut:   "close 1 conn number 1, on the heap\n21\nclose 100 conn number 100, on the heap\n",
			wantExit:  -1,
			wantPanic: "conn 100 is refused",
		},
		{
			// And at the call in a generic instance, where it is
			// still the local the panic drops.
			file:      "adapterpanic.dx",
			args:      []string{"generic"},
			wantOut:   "close 1 conn number 1, on the heap\n21\nclose 200 conn number 200, on the heap\n",
			wantExit:  -1,
			wantPanic: "conn 200 is refused",
		},
		{
			// The adapter for a receiver: an interface gives its
			// value to a method that only borrows it, through an
			// interface value and through a bound; a method that
			// keeps its receiver has it, once.
			file:    "adapterrecv.dx",
			wantOut: "closing 1\nafter the call, in shut\nclose 1 conn number 1, on the heap\n1\nclosing 2\nclose 2 conn number 2, on the heap\n2\nafter the value's call\nclose 3 conn number 3, on the heap\n1\nclose 4 conn number 4, on the heap\nafter the call, in shut\n1\nclose 5 conn number 5, on the heap\nclose 6 conn number 6, on the heap\n11\nclosing 7\nclose 7 conn number 7, on the heap\nclose 8 conn number 8, on the heap\n8\nend\n",
		},
		{
			// When the method panics with the receiver it borrowed:
			// dropped by the method table entry's handler.
			file:      "adapterrecv.dx",
			args:      []string{"value"},
			wantOut:   "closing 1\nafter the call, in shut\nclose 1 conn number 1, on the heap\n1\nclosing 2\nclose 2 conn number 2, on the heap\n2\nafter the value's call\nclose 3 conn number 3, on the heap\n1\nclose 4 conn number 4, on the heap\nafter the call, in shut\n1\nclose 5 conn number 5, on the heap\nclose 6 conn number 6, on the heap\n11\nclosing 7\nclose 7 conn number 7, on the heap\nclose 8 conn number 8, on the heap\n8\nclose 100 conn number 100, on the heap\n",
			wantExit:  -1,
			wantPanic: "conn 100 is refused",
		},
		{
			// And through a bound, where it is the local the panic
			// drops.
			file:      "adapterrecv.dx",
			args:      []string{"generic"},
			wantOut:   "closing 1\nafter the call, in shut\nclose 1 conn number 1, on the heap\n1\nclosing 2\nclose 2 conn number 2, on the heap\n2\nafter the value's call\nclose 3 conn number 3, on the heap\n1\nclose 4 conn number 4, on the heap\nafter the call, in shut\n1\nclose 5 conn number 5, on the heap\nclose 6 conn number 6, on the heap\n11\nclosing 7\nclose 7 conn number 7, on the heap\nclose 8 conn number 8, on the heap\n8\nclose 200 conn number 200, on the heap\n",
			wantExit:  -1,
			wantPanic: "conn 200 is refused",
		},
		{
			// The adapter for a function: one that lends, where a
			// function type keeps, is stood for by a closure whose
			// parameter ends with it.
			file:    "adapterfn.dx",
			wantOut: "reading 1\nclose 1 conn number 1, on the heap\n1\nafter apply\nclose 2 conn number 2, on the heap\n4\nreading 3\nclose 3 conn number 3, on the heap\n3\nclose 4 conn number 4, on the heap\nreading 5\nclose 5 conn number 5, on the heap\nclose 6 conn number 6, on the heap\n31\nreading 7\nclose 7 conn number 7, on the heap\nclose 8 conn number 8, on the heap\nclose 9 conn number 9, on the heap\n44\nclose 10 conn number 10, on the heap\nclose 11 conn number 11, on the heap\n21\nend\n",
		},
		{
			// When the function panics with the value it borrowed.
			file:      "adapterfn.dx",
			args:      []string{"named"},
			wantOut:   "reading 1\nclose 1 conn number 1, on the heap\n1\nafter apply\nclose 2 conn number 2, on the heap\n4\nreading 3\nclose 3 conn number 3, on the heap\n3\nclose 4 conn number 4, on the heap\nreading 5\nclose 5 conn number 5, on the heap\nclose 6 conn number 6, on the heap\n31\nreading 7\nclose 7 conn number 7, on the heap\nclose 8 conn number 8, on the heap\nclose 9 conn number 9, on the heap\n44\nclose 10 conn number 10, on the heap\nclose 11 conn number 11, on the heap\n21\nclose 100 conn number 100, on the heap\n",
			wantExit:  -1,
			wantPanic: "conn 100 is refused",
		},
		{
			// And given for a type parameter's bound.
			file:      "adapterfn.dx",
			args:      []string{"bound"},
			wantOut:   "reading 1\nclose 1 conn number 1, on the heap\n1\nafter apply\nclose 2 conn number 2, on the heap\n4\nreading 3\nclose 3 conn number 3, on the heap\n3\nclose 4 conn number 4, on the heap\nreading 5\nclose 5 conn number 5, on the heap\nclose 6 conn number 6, on the heap\n31\nreading 7\nclose 7 conn number 7, on the heap\nclose 8 conn number 8, on the heap\nclose 9 conn number 9, on the heap\n44\nclose 10 conn number 10, on the heap\nclose 11 conn number 11, on the heap\n21\nclose 200 conn number 200, on the heap\n",
			wantExit:  -1,
			wantPanic: "conn 200 is refused",
		},
		{
			// A body checked early, against a method whose modes
			// were not yet read, is checked again: the Conn is
			// closed once.
			file:    "earlycheck.dx",
			wantOut: "close 2 conn number 1, on the heap\n1\nend\n",
		},
		{
			// X.command("...") in a body checked twice: the call it
			// reads as is made.
			file:    "recheckcmd.dx",
			wantOut: "sent COMMIT\nclose 1: 1 commands\n1 sent\n",
		},
		{
			file:    "shortforms.dx",
			wantOut: "2 12 none 2 7 none 3\ntrue true true 5 2\nerr: not a number\n",
		},
		{
			file:    "errclosure.dx",
			wantOut: "3\nno\nx\nexplicit\ninner\nboxed\n1.5\nzero\n9\nempty\n7\n3\n",
		},
		{
			file:    "closinfer.dx",
			wantOut: "2 <1> 10\n1 is odd\ndone\n6\n",
		},
		{
			file:    "muttemp.dx",
			wantOut: "drop a at 1\ndrop b at 11\ndrop c at 6\n1 11 6 22\ndrop f at 11\ndrop e at 11\n22\ndrop a at 1\ndrop b at 11\ndrop c at 6\n1 11 6 22\ndrop e at 11\nno f\n",
		},
		{
			file:    "labelnames.dx",
			wantOut: "8592\n",
		},
		{
			file:    "zeroarr.dx",
			wantOut: "0 0 0 3 0\n/a/../??/a ??= ??( ??) ??< ??> ??! ??' ??- ???\nwhat??/ 7\n",
		},
		{
			file:    "exittemps.dx",
			wantOut: "drop m!\nerr label-0-with-a-long-tail-so-it-allocates\ndrop i!\nerr label-0-with-a-long-tail-so-it-allocates\nok 120\ndrop m!\nerr 1 is odd, and this message allocates\ndrop i!\nerr 1 is odd, and this message allocates\nerr 1 is odd, and this message allocateslabel-9-with-a-long-tail-so-it-allocates\ndrop m!\nok 44\ndrop i!\nok 43\nok 120\ndrop m!\nok 45\ndrop i!\nerr 3 is odd, and this message allocates\nerr 3 is odd, and this message allocateslabel-9-with-a-long-tail-so-it-allocates\ndrop o!\nok 45\ndrop o!\nerr label-20-with-a-long-tail-so-it-allocates\ndrop l!\ndrop l!\ndrop l!\ndrop l!\ndrop l!\n133\n",
		},
		{
			file:    "matchmut.dx",
			wantOut: "1 2 one first:2\ndrop first with 2\n107 pair second:1 x106\ndrop second with 1\n4 5 text hey!!\n0 empty\none m++:2 2 4 r1234\ndrop m++ with 2\npair p:2 x4 8\nopt has 2\n0 after 3\ntext aa one in-list:1\none replaced:0\ntext stt\ndrop replaced with 0\ndrop in-list with 1\ndrop opt with 2\ndrop p with 2\n",
		},
		{
			file:    "params.dx",
			wantOut: "limit #1\na 30 3\nb 5 3\nlimit #2\nc 30 1\nd 8 9\nevaluated 2\ntag nobody\nhello world from nobody\ndrop nobody\ntag nobody\nhello you from nobody\ndrop nobody\ntag me\nhello world from me\ndrop me\nafter greet\n14 3\n8 4.5 10\n3 5\nexample:80\nexample:8080\nex/ x1\nex/x x1\nex/ x4\ne 1 2\n9\n6 1 4\na1 bb2\n0 1 6 6\n9 6 15 5 0\n9 2.5 c\ntag tmp\ntag other\none tmp one other \ndrop other\ndrop tmp\nafter names\n\ncat tom;dog 3;cat tom;\n2 0\n1 22\n3 bb2\n12\n6 3\n8\n5\n7\nend\ndrop one\n",
		},
		{
			file:    "layout.dx",
			wantOut: "4143 46 258 2 16909060 2 9 8 42 2 5\n",
		},
		{
			file:    "memops.dx",
			wantOut: "65 1 3 0 true 7 1\n",
		},
		{
			file:    "mathsame.dx",
			wantOut: "0 differ\n1.4901161193847656e-08 1.4901161193847656e-08 -1.4901161193847656e-08\n1.4901161249358807e-08 1.4901161249358807e-08\n0 5.5511151231257827e-17\n",
		},
		{
			// Each line twice: computed by the compiler, then at run time.
			file:    "evalsame.dx",
			wantOut: "2 -3 -1 1 4 255 127 -1 -16 52 -128 15 \n2 -3 -1 1 4 255 127 -1 -16 52 -128 15 \n461924429 16 55\n461924429 16 55\n0 75 -4200 3 \n0 75 -4200 3 \n1,-1 11,-2 21,-3 \n1,-1 11,-2 21,-3 \ntrue true true true \ntrue true true true \n907060870 907060870 755167117 755167117\n9 9\nhalt other 128 128\n17134975606245761295 1311768467463790320 16304872122928831454 18282773015276577825 9223372036854775807 0 1 9879256270586670968 228635 18446744073709551615 8589934590 1885667171979196544 \n17134975606245761295 1311768467463790320 16304872122928831454 18282773015276577825 9223372036854775807 0 1 9879256270586670968 228635 18446744073709551615 8589934590 1885667171979196544 \n",
		},
		{
			// Reflection, ? and or, a match through a ref and struct
			// patterns in the evaluator: computed by the compiler, then
			// at run time.
			file:    "evalreflect.dx",
			wantOut: "0:x=1 1:why=2 2:name=p 3:tags=2 items 4:note=- 0Dot 1Line ok 2 err 3 is odd lifted 3 is odd -1 5 fine negative 12 7 seven one=one\n0:x=1 1:why=2 2:name=p 3:tags=2 items 4:note=- 0Dot 1Line ok 2 err 3 is odd lifted 3 is odd -1 5 fine negative 12 7 seven one=one\n",
		},
		{
			// A grammar compiled by a const parses as the same grammar
			// compiled at run time.
			file:    "evalpeg.dx",
			wantOut: "11 nodes, 20\n4 nodes, 7!\npeg: 1:4: expected [ \\t\\n] or [0-9], found the end of the input\npeg: 1:1: expected [ \\t\\n] or [0-9], found the end of the input\n16 nodes, 7!\n4 rules\n",
		},
		{
			// Array lengths named by a const the compiler computes.
			file:    "constlen.dx",
			wantOut: "16 16 3 16 120\n",
		},
		{
			// Strings, lists and a box computed by the compiler, each line
			// next to the same computation at run time.
			file:    "evalheap.dx",
			wantOut: "hello 6 w2 x true\nhello 6 w2 x true\nw0w1w2w3w4end!\nw0=40 w1=41 w2=40 w3=353 w4=1 end!=60 \nw0=40 w1=41 w2=40 w3=353 w4=1 end!=60 \n1 0 4 9 16 25 7 8 7 \n1 0 4 9 16 25 7 8 7 \n7 6 more\n7 seven seven\n",
		},
		{
			// Literals of library types, converted when the program
			// was built and read from static data (docs/literals.md).
			file:    "literalvalues.dx",
			wantOut: "19.99 -2.50 12345678901234567890123456789012345678\n57896044618658097711785492504343953926634992332820282019728792003956564819949\n-2722258935367507707706996859454145691648\n34028236692093846346337460743176821145700\ndeox\n",
		},
		{
			// Literals beside values take their type (docs/literals.md).
			file:    "literaloperands.dx",
			wantOut: "4820814132776970826625886277023487807566608981348378505904129\n3213876088517980551083924184682325205044405987565585670602752\ntrue false true true\n3402823669209384634633746074317682114560\n",
		},
		{
			// What the compiler cannot compute runs at start-up, and
			// traps there.
			file:      "evaltrap.dx",
			wantOut:   "computing 1\n",
			wantExit:  -1,
			wantPanic: "integer overflow in *",
		},
		{
			// ffi.Handle (docs/gui.md): a released handle, one asked
			// for as another type, and one reached from another task.
			file:      "handlereleased.dx",
			wantOut:   "released\n",
			wantExit:  -1,
			wantPanic: "ffi.Handle.get: no handle 1; it was released, or the pointer is not one that Handle.ptr gave",
		},
		{
			file:      "handletype.dx",
			wantOut:   "made\n",
			wantExit:  -1,
			wantPanic: "ffi.Handle.get: handle 1 was made for another type than the one asked for",
		},
		{
			file:      "handletask.dx",
			wantOut:   "made\n",
			wantExit:  -1,
			wantPanic: "ffi.from_raw: the value belongs to the task that made it, and a shared handle never crosses to another (SPEC 6.3): call back into it from that task, as a toolkit does on the main thread",
		},
		{
			file:    "matchmutelem.dx",
			wantOut: "drop two\npair a1x!b2a1x? b2a1x?\nnest y2? x1! t3x1!\nnest new2 y bare\nkept fresh3 one\nnum 42\nround 0\ndrop one\npair a1x!b2a1x?x!b2a1x?a1x!b2a1x?x? b2a1x?a1x!b2a1x?x?\nnest x1!? y2?! t3x1!y2?!\nnest y? new2! barenew2!\nkept fresh3 fresh3\nnum 43\nround 1\npair d2? c1!d2?\nnum 46\nend\ndrop fresh3\ndrop fresh3\n",
		},
		{
			file:    "evalorder2.dx",
			wantOut: "compound assignment: the value, then the target as the value left it\n22\n0\n169\n91648\n91658\n32 34\n94 -60\n32 64\n33615755716\n22\n64\n22\n  value\n  index\n32 6 -31\n  av\n  ai\n22 2 12\n  stored\n  key\n  added\n  key\n7\ntrue\na callee that is computed, a receiver that is made\n  pick double\n  arg\n42\n  pick negate\n  pick double\n  inner\n-8\n  box recv\n  plus\n3\n  box a\n  box b\n  box c\n14\na place passed by & and what stands beside it\n  slot\n  amount\n  add_to 9\n  aslot\n  aamount\n  add_to 2\n  left\n  right\n  hslot\n  hamount\n  add_to 6\n34 15 24 7\nstrings and literals\n  a\n  b\n  c\n<a><b><c>\n  x\n  y\n  z\n  w\nfalse\n  p\n  q\n  r\n  st\ntrue 7\n  field b\n  field a\n  first\n  e0\n  e1\n  third\n1 2 1 3 <third>\n20 50 840\n  l\n  r\n  m\n  d\n  neg\n  pos\n8 3 1\n  c1\ntrue 45\na variadic part and defaults\n  v1\n  v2\n  v3\n123\n4490\n  a\n  default b\n  default c\n  named c\n  named a\n  default b\n178 273\n65 64 32\n",
		},
		{
			file:    "intoinner.dx",
			wantOut: "3\ngot a with 1\ndrop writer third\ndrop sink b with 1\ndrop sink c with 0\nfourth 5\nend\ndrop writer second\ndrop sink a with 2\n",
		},
		{
			file:    "tartrunc.dx",
			wantOut: "4 members\nafter 0: tar: zstd: the data ends early, at byte 73, inside frame 1\n4 members\ngzip: the file ends early, at byte 200, inside member 1\n",
		},
		{
			file:    "noinline.dx",
			wantOut: "111 112 b 1\n",
		},
		{
			file:    "declwords.dx",
			wantOut: "4 4 eth0 hello 7\n9 round imported\n1 square\n5 5 5\n",
		},
		{
			file:    "assocfn.dx",
			wantOut: "1 2\n1 8 0 2 inferred 3 1.5 5 6\nhigh\n1 2 0\ndrop temp\nkept 3 4\n1 4 0 0\ndrop kept\n",
		},
		{
			file:    "limits.dx",
			wantOut: "0 255 -128 127\n65535 -32768 4294967295 -2147483648 2147483647\n18446744073709551615 -9223372036854775808 9223372036854775807\n-9223372036854775808 9223372036854775807 18446744073709551615 9223372036854775807 -9223372036854775808\n340282366920938463463374607431768211455 -170141183460469231731687303715884105728 170141183460469231731687303715884105727\n65535 0 4294967295 -32768 32767\n255 3\n1.79769e+308 -1.79769e+308 2.22045e-16\ntrue true true\ntrue false true\ntrue true\n-3 0 true\n",
		},
		{
			file:    "temporder.dx",
			wantOut: "drop fresh-noisy-value-30\ndrop fresh-noisy-value-31\ndrop fresh-noisy-value-50\ndrop fresh-noisy-value-51\ndrop fresh-noisy-value-10\ndrop fresh-noisy-value-11\n6\nboth fresh-noisy-value-1 fresh-noisy-value-2\ndrop fresh-noisy-value-2\ndrop fresh-noisy-value-1\nboth fresh-noisy-value-1 fresh-noisy-value-3\ndrop fresh-noisy-value-3\ndrop fresh-noisy-value-1\n38 38\nboth fresh-noisy-value-4 fresh-noisy-value-5\ndrop fresh-noisy-value-5\ndrop fresh-noisy-value-4\nboth fresh-noisy-value-4 fresh-noisy-value-6\ndrop fresh-noisy-value-6\ndrop fresh-noisy-value-4\n38 38\nboth fresh-noisy-value-7 fresh-noisy-value-8\ndrop fresh-noisy-value-8\ndrop fresh-noisy-value-7\nboth fresh-noisy-value-7 fresh-noisy-value-9\ndrop fresh-noisy-value-9\ndrop fresh-noisy-value-7\n38 38\ndrop fresh-noisy-value-14\nboth fresh-noisy-value-11 fresh-noisy-value-12\ndrop fresh-noisy-value-12\ndrop fresh-noisy-value-11\n40\ndrop fresh-noisy-value-15\nthen\ndrop fresh-noisy-value-17\nround\ndrop fresh-noisy-value-17\nend\n",
		},
		{
			file:    "mixedints.dx",
			wantOut: "y y y y\ny y n y\ny y n n\ny y y y\ny y\n20 2\n5 2 1 4\n3 20\n20\n-1 y\n",
		},
		{
			file:     "negindex.dx",
			wantExit: -1,
		},
		{
			file:      "negindex.dx",
			args:      []string{"add"},
			wantExit:  -1,
			wantPanic: "integer overflow in +",
		},
		{
			file:      "negindex.dx",
			args:      []string{"sub"},
			wantExit:  -1,
			wantPanic: "integer overflow in -",
		},
		{
			file:      "slicemax.dx",
			wantOut:   "1 3\nell\n",
			wantExit:  -1,
			wantPanic: "integer overflow in +",
		},
		{
			file:    "listgetpop.dx",
			wantOut: "get 0 a\nget 1 b\nget 2 none\ntrue true 2\nref r1\nref past true\nbool true false true\ndot\nline 3 true\nno shape\npopped b\ndrop b\nleft 1\nloop a\ndrop a\npop empty true\nref popped r1\ndrop r1\nref popped r0\ndrop r0\nrefs empty true\nsum 60 0\nend\n",
		},
		{
			file:    "nonetest.dx",
			wantOut: "2 false true true\nfalse true true true false true\nfalse\ndrop made-1\ntrue true\ndrop made-2\ntrue false\nfalse true true\nfalse true\nend\ndrop shared\ndrop made-3\n",
		},
		{
			file:    "ownerror.dx",
			wantOut: "ok 2\na quarter of 6: 3 is odd\n1 is odd\na quarter of -8: negative\n5\n",
		},
		{
			file:    "clayout.dx",
			wantOut: "2 5.5 9 10 3 -4\n",
		},
		{
			file:    "bitstrap.dx",
			wantOut: "7 15 255 65407\n65407\n",
		},
		{
			file:      "bitstrap.dx",
			args:      []string{"unsigned"},
			wantExit:  -1,
			wantPanic: "field small of Fields is 3 bits: value out of range",
		},
		{
			file:      "bitstrap.dx",
			args:      []string{"above"},
			wantExit:  -1,
			wantPanic: "field signed of Fields is 5 bits: value out of range",
		},
		{
			file:      "bitstrap.dx",
			args:      []string{"below"},
			wantExit:  -1,
			wantPanic: "field signed of Fields is 5 bits: value out of range",
		},
		{
			file:      "bitstrap.dx",
			args:      []string{"literal"},
			wantExit:  -1,
			wantPanic: "field small of Fields is 3 bits: value out of range",
		},
		{
			file:    "bits.dx",
			wantOut: "true true 484675 1985228803 true false\n1099511627775 18014398509477888 true\nfalse 2 7079658614226421240 9 -8 137\ntrue false\n13551331278757830149 -1 true\n-8 0\n7 15 127\n-1 7 247\n633825300114114700748351602688 -67108864 true\n67108863 633825300114114700748351602687 201326591\n4660 true\n5 true 2\nroot true true 9223372036854775809\n",
		},
		{
			file:    "mmio.dx",
			wantOut: "true false 65 65 769\n524295 655369 9 0\n",
		},
		{
			file:    "wire.dx",
			wantOut: "65 65\nabfeff010203048877665544332211ffffffffffffffff901f0000c03f000000000000d0bfed090001fe0001000302ffffff020380020103040500000607000008\ntrue -2 -1 8080 1.5 -0.25 493 127 -128 8\ntrue true true true\n3 0 255 255 7\n",
		},
		{
			file:    "units.dx",
			wantOut: "true true 4358.42\n1 2 4\n450.163 451.163 103\n102.5 2.5 10\n2 3 true false\n21 3 21 -7 3\n",
		},
		{
			file:    "rescale.dx",
			wantOut: rescaleWant,
		},
		{
			file:    "unitparams.dx",
			wantOut: "3 1 3\n5 9 3 1.41421\n3 1.41421 0 3 3\n",
		},
		{
			file:    "unittypes.dx",
			wantOut: "3.5 1 4 5 26.5\n1.75 8 0\ndt 1\n",
		},
		{
			file:    "unitc.dx",
			wantOut: "5 4 10 293.5 7\n",
		},
		{
			file:    "orbit.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: orbitWant,
		},
		{
			file:    "ray.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "head on: t 4.000, normal 1.0, outside true\nfrom inside: t 1.000, outside false\npassing above: false\nreflected: 1.0 1.0 0.0\ninto glass: 28.13 degrees\nout of glass: false\nglass head on reflects 0.040\ntree over 480 spheres, 255 nodes: agrees on 2000 of 2000 rays, 982 hits\nrender 32x18: 576 pixels, mean 0.55 0.62 0.67\n",
		},
		{
			file:    "orbit_plain.dx",
			dir:     "testdata",
			args:    []string{"selftest"},
			wantOut: orbitWant,
		},
		{
			file:      "rescale.dx",
			args:      []string{"overflow"},
			wantExit:  -1,
			wantPanic: "integer overflow in *",
		},
		{
			file:    "simd.dx",
			wantOut: simdWant,
		},
		{
			file:    "half.dx",
			wantOut: halfWant,
		},
		{
			file:    "float.dx",
			wantOut: floatWant,
		},
		{
			file:    "sliceas.dx",
			wantOut: "8 6.5\n[3, 5, 8] 16\n[3, 10, 8]\n50 [2, 3, 4, 41]\n0.75 3\n3 8 13\n3 [1, -1, 3]\n",
		},
		{
			// A const holding a default Option, folded to None and
			// emitted as static data.
			file:    "constoption.dx",
			wantOut: "Some(7) 39 None 0 '' None\n",
		},
		{
			// A default holding an Option is None at any depth, and its
			// drop never runs on bytes nobody wrote (SPEC §11.2).
			file:    "optdefault.dx",
			wantOut: "None true 0 '' true None None\ntrue None None 0 true true\n100 of 100\n50 of 50\n4 of 5\na||0\nNone None None\ntrue\ndrop 9\ndrop 7\n",
		},
		{
			file:    "sliceasarm.dx",
			wantOut: "4 4 3 0.75\n[2, 2] [3, 3] [4, 4] [0.5, 1]\n2 3 0\n7 3\n",
		},
		{
			file:    "simdhalf.dx",
			wantOut: simdHalfWant,
		},
		{
			file:    "halfparse.dx",
			wantOut: "3c01 3c00\n3f81 3f800001\ntrue true true inf -0\nsame\n",
		},
		{
			// A call used only for an array's length is made (#1748).
			file:    "lenfold.dx",
			wantOut: "mk 0\nmk 1\nif\nand\nmk 2\nand taken\nor\narr 3\nor taken\nmk 4\nmk 4\nmk 5\narr 6\nheld 7\ndrop h7\nmk 8\nelse\nidx 1\n2 8 4 4 0 3 4\n",
		},
		{
			// A private function keeps a written interface bound, and
			// numeric divides each instance as its own type (#608 step 14).
			file:    "boundswritten.dx",
			wantOut: "rex 3 3.5 3.5 0.25\n",
		},
		{
			// A constant beside a numeric T takes T, in each instance
			// (#608 step 14 Q4b).
			file:    "constbeside.dx",
			wantOut: "6 -8 3\n10 3 3.5\n1.5 true false true\n15 4.5\n42 0.5 205 6\n7 false true 3 3.5\n",
		},
		{
			// An Option of a one-pointer handle is the handle (#1687).
			file:    "optniche.dx",
			wantOut: "kept none\n2 3 -1\n3 -1\ntrue false\ntrue true true true\nkept\nnone\nlisted\nkept 1\ndrop listed\ndrop kept\n",
		},
		{
			// A constant given as an f16 or bf16 T (#1644).
			file:    "halfconst.dx",
			wantOut: "1 1 60000 59904 -2 -2 0.25 0.25\n",
		},
		{
			file:    "floatbits.dx",
			wantOut: "13835058055282163712 4607182418800017408 3217031168 0\n-2 -1.5\n-123.25\n9223372036854775808 3217031168 1\n",
		},
		{
			file:    "operators.dx",
			wantOut: "2 -1 0 -2 3\n-1 -6 0\n1000 1999 998001 15511210043330985984000000\ndrop balance\ndrop deposit\n123 1.5\n200 255 255\nscalars\n2 4 2 4 0.5 1\n  k\n  v\n  v\n  k\n  v\n  k\n3 6 0.5\n3 6\n2997 2997 5994\nindexing\n  i\n  j\n15.5 3 8\n  r\n2 3 6 2\ngrace 3 true\n  k\n  i\n  j\n2 2.5 103 6.5 8.5\n2 8 1\n2 9\nend\ndrop y\ndrop x\n",
		},
		{
			file:    "opborrows.dx",
			wantOut: "drop -b\n10 -4 -7 24\ndrop (((a+b)+a)+t)\ndrop t\ndrop ((a+b)+a)\ndrop (a+b)\ndrop -a\ndrop (a+-b)\ndrop (a+b)\ndrop (a+b)\ndrop -b\ndrop (a+-b)\n16 -6\ndrop ht\ndrop (ht+hp)\ndrop (a+b)\ndrop -hp\ndrop ((ht+hp)+(a+b))\n10 (((ht+hp)+(a+b))+-hp)\ndrop zero\ndrop (zero+x0)\ndrop ((zero+x0)+x1)\ndrop (x0+x1)\n22 ((x0+x1)+((zero+x0)+x1))\n28\ndrop (opt+opt)\n21 42 1 3\nend\ndrop opt\ndrop ((x0+x1)+((zero+x0)+x1))\ndrop x0\ndrop x1\ndrop hp\ndrop (((ht+hp)+(a+b))+-hp)\ndrop b\ndrop a\n",
		},
		{
			file:    "tempfield.dx",
			wantOut: "xxx xxxx ? xxxxxx xxxxxx eeeeeeee ee ee bbbbbbbbb qqqqqqqqq\neee xxx llll generic 42\nxx 3 ee xx tt 200 4 205\ng 1 drop g\n",
		},
		{
			file: "lettemps.dx",
			wantOut: "fresh-noisy-value-11\ndrop fresh-noisy-value-11\ndrop fresh-noisy-value-12\nafter if\n" +
				"fresh-noisy-value-21\ndrop fresh-noisy-value-21\ndrop fresh-noisy-value-22\nafter match\n" +
				"fresh-noisy-value-31\ndrop fresh-noisy-value-31\ndrop fresh-noisy-value-32\nafter while\n" +
				"fresh-noisy-value-41\ndrop fresh-noisy-value-41\ndrop fresh-noisy-value-42\n" +
				"fresh-noisy-value-51\ndrop fresh-noisy-value-51\ndrop fresh-noisy-value-52\n" +
				"fresh-noisy-value-51\ndrop fresh-noisy-value-51\ndrop fresh-noisy-value-52\n" +
				"fresh-noisy-value-60\ndrop fresh-noisy-value-60\n",
		},
		{
			file:    "closuremut.dx",
			wantOut: "41\n80\n1 2 3\n",
		},
		{
			// A stored closure's change through a captured handle, plain
			// or held in a tuple, a struct, a List or an Option, a mut
			// method's among them, is the one object's, which the code
			// outside sees (SPEC §2.9, #2155).
			file:    "closurehandle.dx",
			wantOut: "through a handle 7\nthrough a tuple's handle 8\nthrough a struct's handle 9\nthrough a list's handle 12\nthrough an option's handle 13\nmethod through a handle 2\nmethod through a tuple's handle 2\npush through a handle 3\nthe one object 10\npassed 11\nkept 2 3\n",
		},
		{
			// A named type over an Option of a handle is the nullable
			// pointer the Option is, wherever it stands (#2185).
			file:    "namedoption.dx",
			wantOut: "field other other\nreplaced none true\nlocal r r none\nenum other empty\nlist 3 other none r\nmap 2 other none\nresult ok no\ntuple 7 other array r none\n",
		},
		{
			// A closure without parameter types takes T from a typed one
			// after it among the arguments (#2172).
			file:    "closureinferorder.dx",
			wantOut: "closure order 20 11 5 10 2 5\n",
		},
		{
			// A borrowed parameter of a named fn type under @noalloc and
			// @noblock, called with the closures passed, and an own one
			// handed over (#2153).
			file:    "namedfneffects.dx",
			wantOut: "named fn 6 5 4\n",
		},
		{
			file:      "onexitborrow.dx",
			wantOut:   "work noisy-2-with-a-long-name\ndefer sees noisy-1-with-a-long-name 2\ndefer item item-1-with-a-long-name\ndefer first item-1-with-a-long-name\n0\nwork noisy-1-with-a-long-name\ndefer sees noisy-1-with-a-long-name 1\ndefer item item-1-with-a-long-name\ndefer first item-1-with-a-long-name\n0\nwork noisy-2-with-a-long-name\ndefer sees noisy-1-with-a-long-name 2\ndefer item item-1-with-a-long-name\ndefer first item-1-with-a-long-name\ndrop noisy-2-with-a-long-name\ndrop noisy-1-with-a-long-name\n",
			wantExit:  -1,
			wantPanic: "boom",
		},
		{
			// SPEC §11.14: drops and onexits interleaved, on every exit;
			// an onexit after `let g = task.group()` wakes g's task
			// before g's drop joins it.
			file: "onexitorder.dx",
			wantOut: "body\ndrop c\nexit 2\ndrop b\nexit 1\ndrop a\n--\n" +
				"drop b\nexit 1\ndrop a\n--\n" +
				"body\nexit 2\ndrop b\nexit 1\ndrop a\n--\n" +
				"drop m0\nexit l0\ndrop l0\ndrop m1\nexit l1\ndrop l1\n--\n" +
				"drop qy\nexit q\ndrop qx\ndrop qa\n--\n" +
				"drop qy\nexit q\ndrop qx\nonerror\ndrop qa\n--\n" +
				"serve returns\ndrop after onexit\nclose stop\naccept: cancelled\ndrop before g\nserved\n--\n" +
				"exit p0\ndrop p0\nexit p1\ndrop p1\ndrop outer\n",
			wantExit:  -1,
			wantPanic: "boom",
		},
		{
			file:    "trivarg.dx",
			wantOut: "1101 302\n5301 5003\n401103 1101 1101\n401501 501601 1007\n601 701 103 5 203\n1402 701 701001 701002 701\n201 101 101 201\n",
		},
		{
			file:    "mutslice.dx",
			wantOut: "0 7 7 0\n30\n23 6\n9 7\n10\n",
		},
		{
			file:    "arrayloop.dx",
			wantOut: "1\n2\n23\n9\n1\n2\n3\n9\n1\n7\n7\n7\n",
		},
		{
			file:    "backendsagree.dx",
			wantOut: "250 65530 -6 125 251\n2 1 3 ell 2\n  true|false |  x|y  |\n2 -55340232221128654851 true false 5\n18446744073709551617 36893488147419103234 1\n",
		},
		{
			file:    "names.dx",
			wantOut: "1 2 box <box> 3 42 8\n5 6 <ref>\n[a\"b] [{x}] [a:b] [}] [\\d+\\.\\d]\n2 1 1 1\n   [pad]|  a:b|  1|\n",
		},
		{
			file:    "swapreplace.dx",
			wantOut: "2 1 right left\nright new 2 9\nnoisy-12 noisy-11 buffer-10 0\ntook noisy-10\ndrop noisy-10\ntrue\ntrue\nreplaced noisy-20\nnoisy-32 noisy-30 gone 30 0\nnext was 40\nnoisy-50 noisy-12 noisy-52\ntrue true x true\nend\ndrop noisy-50\ndrop noisy-12\ndrop noisy-51\ndrop noisy-40\ndrop noisy-41\ndrop noisy-42\ndrop noisy-30\ndrop noisy-32\ndrop noisy-31\ndrop noisy-20\ndrop noisy-21\ndrop noisy-52\ndrop noisy-11\n",
		},
		{
			file:      "leafstack.dx",
			wantOut:   "14307947146370603388 432345564227567618 9223372036854775808 42\n",
			wantExit:  -1,
			wantPanic: "stack overflow",
		},
		{
			file:    "byaddress.dx",
			wantOut: "43 43 64570064 129140128 59 193710192 91 99 290565288\n322850364 548845605 161425214\n10761672 1000 14359668672\n116 387420384 124 516560640\n43 255 43 255 43 140\ntrue false true 1 <state-1 1> state-3 1\ndeferred state-3\n59 93 64570064\n64570064\n59 <state-3 4>\n",
		},
		{
			// An index past the length is refused, not appended.
			file:      "listinsert.dx",
			wantOut:   "[0, 1, 2, 3, 4]\n",
			wantExit:  -1,
			wantPanic: "insert: index 6 out of range for length 5",
		},
		{
			file:      "boundsproof.dx",
			wantOut:   "897 39 360 90 360 3 36\n",
			wantExit:  -1,
			wantPanic: "index out of range",
		},
		{
			file:    "roundhelpers.dx",
			wantOut: "c05a447f c4103dd4 bb56dfbf\n",
		},
		{
			file:    "contextual.dx",
			wantOut: "a -> b 7 254 true 4\nempty\n",
		},
		{
			file:    "tuplefield.dx",
			wantOut: "1 two 3.5\n17 b!\n2 3 4 5 1\n7 seven 5\n3 x 1 xz\n5 hi 2 r\n3 two 3:three none\ns 1 5\ntwo\n",
		},
		{
			file:    "emptylit.dx",
			wantOut: "0 0 0 0 3 0 2\n[] [a, b] 0 0\n0\n",
		},
		{
			file:    "openvariant.dx",
			wantOut: "1 -1 1 -1\n- 2 0 1 0\n5 none -1 0.5 2.5\n- 3 1 -2\n7 a 9\n- 0\n",
		},
		{
			file:    "exactconst.dx",
			wantOut: "4 200 3.5 3 true -9223372036854775808 255 170141183460469231731687303715884105733 -1267650600228229401496703205379 18446744073709551615 8 17\n",
		},
		{
			file:    "numlit.dx",
			wantOut: "1 2.5 3.5 2 3.5 3 263 2 1.5\n1 2 true\n",
		},
		{
			file:    "unitclosure.dx",
			wantOut: "unit\n28 28 true\n4 4 3\n",
		},
		{
			file:    "sliceborrow.dx",
			wantOut: "a three 3 2 bb y one x\nbb 7 3 bb y\n1 bb\n",
		},
		{
			file:    "namednum.dx",
			wantOut: "true false false true true true false\nfalse true true true 9\ntrue true false\ntrue false true\ntrue false 7 3\n",
		},
		{
			file:    "arraylit.dx",
			wantOut: "2 7 3 6 3 2 2 18 2\n4 3 0 11\n5\none\n2 8 0\n",
		},
		{
			file:    "arraytypes.dx",
			wantOut: "5 3 6 8 1\n2 3 4 5\n1 3 3 4 3 3 11\n2 1 10\n",
		},
		{
			file:    "armassign.dx",
			wantOut: "4 1 8 empty 1 1 0\n",
		},
		{
			file:    "loopheader.dx",
			wantOut: "5 1 2 0 3 0\n3\n4\n",
		},
		{
			file:    "onceloop.dx",
			wantOut: "21 7 0 -1\n",
		},
		{
			file:    "selectsend.dx",
			wantOut: "sent true, dropped 0\nsent false, dropped 1\nsent false, dropped 2\nreceived 1, dropped 2\nin the end 3\n",
		},
		{
			file:    "noreturn.dx",
			wantOut: "0 4 10\n9 -1 7\n1 2\ndot line square box\n",
		},
		{
			file:    "armvalue.dx",
			wantOut: "n2 small none\n12 4 3 0 -1\n12 0 -1\na!! b! -\n1 2\n",
		},
		{
			file:    "cancels.dx",
			wantOut: "accept: cancelled true\nread: cancelled\nread: got late\ndone /quick\nslow: http: cancelled true\ndone /again\nserver gone\n",
		},
		{
			file: "webstack.dx",
			wantOut: "websocket: subprotocol shout.v1, compressed true\n  text HELLO, WEBSOCKET\n  binary of 90000 bytes ending in cba\n  text A MESSAGE WRITTEN IN PARTS\n  text AFTER A PING, pongs 1\n  websocket: text that is not UTF-8\n  closed\n  websocket: handshake: the server answered 200 OK (status 200)\n" +
				"http2: HTTP/2 POST sum=6\n  12 of 12 concurrent requests answered right\n  404 HTTP/2: no /nowhere\n  a body of 400000 bytes: HTTP/2 POST sum=1400000\n  http2: the server did not process the request\nhttp: HTTP/1.1 POST sum=42\nserver stopped\n",
		},
		{
			file:    "contexts.dx",
			wantOut: "a stopped: context cancelled\nb stopped: context cancelled\nc stopped: context deadline exceeded\nfalse true true\n0 hi\n\ntrue\n",
		},
		{
			file:    "exhaustive.dx",
			wantOut: "done full need input error x\nax ay bx by\non a on b off\n1 2 3 3 4\n1 2 3 4 5 6\nzero a one a b\n",
		},
		{
			file:    "fnvalues.dx",
			wantOut: "a bb ccc\nHI!!\n[x]\nABC\nmixed!mixed!\n3 2 1\nfig,pear,banana\nA!A! c?c?\n",
		},
		{
			file:    "handles.dx",
			wantOut: "moved 1\nfree 2\nconsumed 2\nfree 3\nearly -1\npair 4 5\nfree 4\nfree 5\nfree 6\nfree 8\ntask 8\nfree 9\nend 7\nfree 7\nfree 1\n",
		},
		{
			file:    "hashes.dx",
			wantOut: "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad\na9993e364706816aba3e25717850c26c9cd0d89d\ntrue 32\n5bdcc146bf60754e true false\nWARN job: careful\nERROR job: failed after 3 tries\n1000 true\n",
		},
		{
			// The output is Python's hashlib, hmac and cryptography
			// package and openssl's, not this library's.
			file:    "digests.dx",
			wantOut: "md5 9e107d9d372bb6826bd81d3542a419d6\nsha1 2fd4e1c67a2d28fced849ee1bb76e7391b93eb12\nsha224 730e109bd7a8a32b1cb9d9a09aa2325d2430587ddbc0c38bad911525\nsha256 d7a8fbb307d7809469ca9abcb0082e4f8d5651e46d3cdb762d02d0bf37c9e592\nsha384 ca737f1014a48f4c0b6dd43cb177b0afd9e5169367544c494011e3317dbf9a509cb1e5dc1e85a941bbee3d7f2afbc9b1\nsha512 07e547d9586f6a73f73fbac0435ed76951218fb7d0c8d788a309d785436bbb642e93a252a954f23912547d1e8a3b5ed6e1bfd7097821233fa0538f3db854fee6\nsha512/256 dd9d67b371519c339ed8dbd25af90e976a1eeefd4ad3d889005e532fc5bef04d\nsha3-256 69070dda01975c8c120c3aada1b282394e7f032fa9cf32f4cb2259a0897dfc04\nsha3-512 01dedd5de4ef14642445ba5f5b97c15e47b9ad931326e4b0727cd94cefc44fff23f07bf543139939b49128caf436dc1bdee54fcb24023a08d9403f9b4bf0d450\nblake3 2f1514181aadccd913abd94cfa592701a5686ab23f8df1dff1b74710febc6d4a\nshake128 f4202e3c5852f9182a0430fd8144f0a74b95e741 true\nshake256 2f671343d9b2e1604dc9dcf0753e5fe15c7c64a0\nkmac256 40d0639d441cd8a5dd1b312bb508ed16\nhmac-sha256 f7bc83f430538424b13298e6aa6fb143ef4d59a14946175997479dbc2d1a3cd8\nhmac-sha512 b42af09057bac1e2d41708e48a902e09b5ff7f12ab428a4fe86653c73dd248fb82f948a549f7b791a5b41915ee4d1ec3935357e4e2317250d0372afa2ebeeb3a\nhmac-sha3-256 8c6e0683409427f8931711b10ca92a506eb1fafa48fadd66d76126f47ac2c333\nhmac-sha1 de7c9b85b8b78aa6bc8a7a36f70a90701c9db4d9 true false true\nhkdf-sha256 55e906cde65145a29218620e9e34b7fcdae07a38258f17cc9f16cbe6b2ed5ba635504a5eea960c70c480\nhkdf-sha384 69d339da7f2b3e88515b4cfe3cbed012f0484031eeba210b15dc01682447f327dff295f8a554cc5d287c62ec387ef5554469\nhkdf: 8161 bytes of output asked for, and the hash allows 8160\npbkdf2-sha256 c5e478d59288c841aa530db6845c4c8d962893a001ce4e11a4963873aa98134af7ad98c1b458ce3f\npbkdf2-sha512 fef7276b107040a0a713bcbec9fd3e191cc61532\npbkdf2: the iteration count is zero\ntrue false false\nf00f55 yes\n32 16 0 true true 16\n",
		},
		{
			// What Python's hashlib, argon2-cffi, bcrypt and passlib and
			// openssl compute (scripts/hashgen/mkwant_passwords.py), not
			// what this library printed.
			file:    "passwords.dx",
			wantOut: "blake2b a8add4bdddfd93e4877d2746e62817b116364a1fa7bc148d95090bc7333b3673f82401cf7aa2e4cb1ecd90296e3f14cb5413f8ed77be73045b13914cdcd6a918\nblake2b-256 01718cec35cd3d796dd00020e0bfecb473ad23457d063b75eff29c0ffa2e58a9\nblake2s 606beeec743ccbeff6cbcdf5d5302aa855c256c29b88c8ed331ea1a6bf3c8812\nblake2b-keyed 563c86fd8e37a1b4897b19d2a758680dda474ed5553a6b86\nblake2s-keyed c1f69ee49be45c6154bf15941c8aa8fc\nblake2: a digest of 65 bytes, where 1 to 64 can be asked for\nargon2id 0d640df58d78766c08c037a34a8b53c9d01ef0452d75b65eb52520e96b01e659\nargon2i c814d9d1dc7f37aa13f0d77f2494bda1c8de6b016dd388d29952a4c4672b6ce8\nargon2d 512b391b6f1162975371d30919734294f868e3be3984f3c1a13a4db9fabe4acb\nargon2id 4a50daf03e4147bc5204eed6624561a36037ed2b2ec1d97cca25b720d19f5c29e622cdcd4a592fa0 true\nargon2: 7 KiB of memory for 1 lanes, where 8 KiB per lane to 4294967295 KiB can be asked for\nscrypt 27b418c674c769d12501fbb1f53bac32df6514c0f28d043872b148b348961a79\nscrypt f8704c6373807949c687b195f3a823685a23668a\nscrypt: N = 1000 is not a power of two above 1 and below 2^(16 r), with r = 8\nbcrypt $2b$04$KBCwKxOzLha2MUDgW0PjXehyC7kcbJmICs4eWpZZOlh/QJzfSPPHe true false\nbcrypt: a password of 73 bytes, of which bcrypt would use the first 72\nverify $argon2id$v=19$m=64,t=2,p=2$MDEyMzQ1Njc4OWFiY2RlZg$ZU7BdSwuAT2NJbDWfJmIGFAdzu32uX5r6jw2TuRMaj4 true false true\nverify $argon2i$v=19$m=37,t=1,p=1$MDEyMzQ1Njc$0l6m/1IFHIers8h3rDPsFQ true false true\nverify $argon2d$v=19$m=32,t=3,p=4$MDEyMzQ1Njc4OWFiY2RlZg$w0Sd8wwu3P6i+u12XML+T95UZbLt/pA1 true false true\nverify $scrypt$ln=4,r=8,p=1$MDEyMzQ1Njc4OWFiY2RlZg$0Pz6RuN9WCY6OfE3FYH5Myx0JqvNjul84VbFyWLBf4g true false true\nverify $2a$05$KBCwKxOzLha2MUDgW0PjXeqpiWLd8vAgzynRwMuRLijYkvm7iSsD2 true false true\nverify $2y$04$XkTiW0HfMRe1LhSyKxGvK.IjtY86cmd4gzvs3cO3iWHYh3RomLTRq true false true\nverify $pbkdf2-sha256$29$MDEyMzQ1Njc4OWFiY2RlZg$jDl5jUazUM3O/2b56OMIN3OFwUcyF2eu/6dUEcy/5fQ true false true\nverify $pbkdf2-sha512$7$MDEyMzQ$YF94TkIlwhAWmq01iWIbTPE.YbcT/BY87tC1zZhKTtAtr5XjAZ4YrIJFj9d5KExfVLSZKzvIoK.IcSf3y7yM7Q true false true\npassword: the stored hash asks for 4194304 KiB of memory, and the limit is 1048576\npassword: the stored hash asks for 31 as a bcrypt cost, and the limit is 16\npassword: not a stored hash: the parameters are not m=N,t=N,p=N in decimal\npassword: Argon2 version v=16, where only v=19 is read\npassword: the scheme $1$ is not one this package reads\npassword: not a stored hash: an Argon2 string has five fields after the first $, not 6\n$argon2id$v=19$m=19456,t=2,p=2$ 97 true false false true\nwiped 0 0 0\n",
		},
		{
			// The digests are the Rust library's, not this one's.
			file:    "blake3.dx",
			wantOut: "af1349b9f5f9a1a6a0404dea36dcc9499bcb25c9adc112b7cc9a93cae41f3262\n6437b3ac38465133ffb63b75273a8db548c558465d79db03fd359c6cd5bd9d85\n157f8b4b104070014ab0b3b7aff364f794e010e92b1c976318e892f380b53406\na BLAKE3 key is 32 bytes, not 9\n4c5ac7cc954534135f1b9de80e710ef9d25ab2419d2a4d058166ea6c889d99ca\n5f4d72f40d7a5f82b15ca2b2e44b1de3c2ef86c426c95c1af0b687952256303096de31d71d741034\nbc3e3d41a1146b069abffad3c0d44860cf664390afce4d9661f7902e7943e085 true\ntrue 1099511627776 b451bdc051242a4feea131458ace7c872b50d63cbd1058143a536562615ac9defa0248f365106e94\n",
		},
		{
			// The listings are Python's tarfile, zipfile and hashlib over
			// archives GNU tar and Info-ZIP made; the lines after them
			// are this library reading what it wrote.
			file:    "archives.dx",
			wantOut: "tar dir t\ntar 0640 t/a.txt 16 9569fefd18a9b61820660f2dc9f02a74de7b34ab0d0e4da479d7456174117b1c\ntar dir t/dir\ntar 0644 t/dir/b.bin 256 40aff2e9d2d8922e47afd4648e6967497158785fbd1da870e7110266bf944880\ntar dir t/dir/sub\ntar 0644 t/dir/sub/nnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnn 28 d54e63bc73f8f1195ed48c33d1cdbf65d3a5cdca7d208741ce5b8db11fe4da46\ntar 0644 t/empty 0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855\ntar link t/link -> a.txt\nzip dir t/\nzip dir t/dir/\nzip 0644 t/dir/b.bin 256 40aff2e9d2d8922e47afd4648e6967497158785fbd1da870e7110266bf944880\nzip dir t/dir/sub/\nzip 0644 t/dir/sub/nnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnn 28 d54e63bc73f8f1195ed48c33d1cdbf65d3a5cdca7d208741ce5b8db11fe4da46\nzip 0644 t/empty 0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855\nzip link t/link -> a.txt\nzip 0640 t/a.txt 16 9569fefd18a9b61820660f2dc9f02a74de7b34ab0d0e4da479d7456174117b1c\ntar zip gzip\nwritten and read back: 4 files; tar 7680 bytes in whole blocks: true; zip members: 8\nt/ t/a.txt t/dir/ t/dir/b.bin t/dir/sub/\nok/file: extracted as ok/file\n../escape: refused, a .. element in the name\n/etc/passwd: refused, an absolute name\na/../../b: refused, a .. element in the name\nC:\\x: refused, a name with a drive letter\n",
		},
		{
			// The lengths and digests are what zstd, lz4, xz and bzip2
			// give back themselves; the checksums are the published ones.
			file:    "packers.dx",
			wantOut: "zstd 2003 e932fe9fbc39e010fe92b1a4178b7138424641c9b3566cf1289563eeb4a7ae68\nlz4 2003 e932fe9fbc39e010fe92b1a4178b7138424641c9b3566cf1289563eeb4a7ae68\nxz 2003 e932fe9fbc39e010fe92b1a4178b7138424641c9b3566cf1289563eeb4a7ae68\nlzma 2003 e932fe9fbc39e010fe92b1a4178b7138424641c9b3566cf1289563eeb4a7ae68\nbzip2 2003 e932fe9fbc39e010fe92b1a4178b7138424641c9b3566cf1289563eeb4a7ae68\nround trips: true; text shrinks: true\nzstd: the output passes the limit of 100 bytes\nbzip2: the file ends early, at byte 300, in stream 1 after 0 whole block(s)\nxxh32 e2293b2f xxh64 fbcea83c8a378bf1\ncrc64 995dc9bbdf1939fa crc32 cbf43926\n",
		},
		{
			// x as? T: hit, miss, a type parameter, a kept copy dropped
			// once, a value that cannot be copied read where it is, and
			// a lent value (downcast.go).
			file:    "downcast.dx",
			dir:     "testdata",
			wantOut: "square 2\nradius -1 sq true circle false\npeek -1\ncircle 3 c1\nradius 3 sq false circle true\npeek -1\nother\nradius -1 sq false circle false\npeek 7\nkept 1 c1\nnamed square 5\nnamed circle n2\ncircle 4 lent\nsquare 9\nparse error at 3\nother: reading: bad line 4\ndrop res 7\n",
		},
		{
			// Two operands that may both trap stay in written order: the
			// overflowing add, written first, panics first (pin, codeFree).
			file:      "pinorder1.dx",
			dir:       "testdata",
			wantOut:   "before\n",
			wantExit:  -1,
			wantPanic: "integer overflow",
		},
		{
			// The other way round: the shift by a count of 64 panics first.
			file:      "pinorder2.dx",
			dir:       "testdata",
			wantOut:   "before\n",
			wantExit:  -1,
			wantPanic: "shift count out of range",
		},
		{
			// A call that changes a global, beside a wrapping op and a
			// constant shift that read it: the written order holds; and
			// 128-bit wrapping ops, which stay pinned (codeFree).
			file:    "pinkept.dx",
			dir:     "testdata",
			wantOut: "26 116 111 33\n9 18446744073709551614\n",
		},
		{
			// A capture copied where a closure's body takes it, in each
			// shape: Some(capture) lent, given and kept, returned, read
			// through or, and a captured list returned and walked. The
			// buffered Noisy drops once its channel's last count goes
			// (TestLLVMBackend compares the backends line for line).
			file:    "capturecopy.dx",
			dir:     "testdata",
			wantOut: "lent 1 1\ndrop lent\ngiven 1 1\ndrop given\nbound 1 1\ndrop bound\nreturned 1 1\ndrop returned\nored 1 1\ndrop spare\ndrop ored\nlisted 1 1 1\ndrop listed\nend\n",
		},
		{
			// A let of l.get(i) or a fallback that never comes back reads
			// the element where it lies, and a change through another
			// handle while it lives panics, as with a copy; the drops
			// show each element dropped once (#1776, TestListGetInPlace).
			file:      "listgetinplace.dx",
			dir:       "testdata",
			wantOut:   "walk 263\njumps 1010 returns 4 -1\ndrop 101\nchanged 101150\nvia handle 130\ndefaulted 2 9\ndrop 120\ndrop 121\ndrop 130\ndrop 150\ndrop 102\ndrop 151\n",
			wantExit:  -1,
			wantPanic: "exclusivity violation",
		},
		{
			// A cycle a weak back link once broke: its drops run at
			// runtime.collect_cycles() and when the task ends, not when
			// its last outside handle goes (#608 step 12, part 9c-2).
			file:    "backlinkdrop.dx",
			dir:     "testdata",
			wantOut: "a built\na left, not dropped: 2 live\ndrop a root\ndrop a child\na collected: 0 live\nb built\nb left at the end of main: 2 live\ndrop b root\ndrop b child\n",
		},
		{
			// A let of a trivial aggregate reads its local's place where
			// it lies when nothing changes it while the let lives, and
			// copies otherwise: each line what a copy would print
			// (#1775, TestLetInPlace).
			file:    "letinplace.dx",
			dir:     "testdata",
			wantOut: "loop 357 secret 0\nafter 502\nin loop 33 701\nthrough handle 2702\nlet through handle 1\nchained 9 captured 13\nreturned 21 given 51\n",
		},
		{
			// An array element read through a shared, a ref and a Frozen
			// where it lies, and an index that calls kept as a copy under
			// the handle's hold: a change during it panics (#1632).
			file:      "indexinplace.dx",
			dir:       "testdata",
			wantOut:   "shared 280 30\nouter 50 60\nwritten 1 241\nref 560 70\nfrozen 280 60\nread 20\n",
			wantExit:  -1,
			wantPanic: "exclusivity violation",
		},
		{
			// A million conversions back and forth between interfaces, on
			// a task: no box per conversion, so a call stays shallow, and
			// as? and cause() read through (#1393).
			file:    "ifaceloop.dx",
			dir:     "testdata",
			wantOut: "two-way: shallow, tom\nthree-way: shallow, tom\nas? tom\nerror: loading: bad line 7\ncause line 7\ndrop tom\nend\n",
		},
		{
			// x as? J for an interface J: a hit, a miss, a lent value, a
			// J kept past the value and dropped once, through a
			// forwarding box, a layer that holds a J, and a wrap box,
			// which implements nothing but Error (finderFn).
			file:    "ifacedowncast.dx",
			dir:     "testdata",
			wantOut: "hello tom 3\nstone says nothing\nhello lent 4\nscope ends\nhello kept\nhello both 4\nlayer both hello both\nwrapped: loading: bad line 3 is no Named\nend\n",
		},
		{
			// An interface value given where another interface is wanted
			// (#1345): lent, kept, passed on twice, copied, a method that
			// takes the value, and as? and cause() through the boxes.
			file:    "ifaceconv.dx",
			dir:     "testdata",
			wantOut: "tom\ntom tom\nas? tom\ncopied tom\ndrop door front\nclosed front\ndrop door back\nlooked at back\nnoisy hi noisy\ndrop noisy\nloading: bad line 3\ncause line 3\nend\n",
		},
		{
			// A for over a ref mut T iterates T's next on the object
			// behind the handle (#1372): from a call, a let, a let mut,
			// with a break, and with the body reaching the object
			// between next() calls; each object dropped once.
			file:    "refmutiter.dx",
			dir:     "testdata",
			wantOut: "call 2\ncall 1\ncall 0\ndrop from a call\nlet 0\nlet left 0\ndrop from a let\nlet mut 1\nlet mut 0\ndrop from a let mut\nbroken 4\nbroken 3\nbroken left 2\ndrop broken off\nitself 3 sees 3\nitself 1 sees 1\nitself 0 sees 0\ndrop itself\nsecond 2 sees 2\nsecond 1 sees 1\nsecond 0 sees 0\ndrop second\ncaptured 2 sees 2\ncaptured 1 sees 1\ncaptured 0 sees 0\ndrop captured\nend\n",
		},
		{
			// v = wrap(v) of a type that holds a secret: never a value,
			// so the old key moves and is wiped, and look(v) reads the
			// real key after the loop (#608 step 12, part 5).
			file:    "selfassignsecret.dx",
			dir:     "testdata",
			wantOut: "the key: 12 bytes, first 107\n",
		},
		{
			// x = wrap(x): the copy of x in the value assigned to x is
			// a move (#608 step 12, part 5), in a loop and with an early
			// return through ? right after it.
			file:    "selfassign.dx",
			dir:     "testdata",
			wantOut: "three rounds: depth 3\nsix rounds: returned early at the fifth\n",
		},
		{
			// What a match, an if let and a for bind through a shared T
			// is a copy (#608 step 12, part 3): the bodies change the
			// object through any handle, and nothing traps.
			file:    "sharedbind.dx",
			dir:     "testdata",
			wantOut: "was open a\nnow closed\npeer p, now false\nitem x\nitem y\n4 items\nseen k 1\n2 seen, last 4\nhandle was open b\nhandle now closed\nend\ndrop conn\n",
		},
		{
			// A resource bound through a shared T stays a counted
			// borrow: a change through another handle while it is
			// live traps (#608 step 12, part 3).
			file:      "sharedbindxl.dx",
			dir:       "testdata",
			wantOut:   "before f\n",
			wantExit:  -1,
			wantPanic: "exclusivity violation",
		},
		{
			// Back-pointers as shared T (#608 step 12, part 4): a parent
			// and child, a ring of three, a subject and its observers,
			// each freed by collect_cycles() with one drop each.
			file:    "sharedcycles.dx",
			dir:     "testdata",
			wantOut: "docs is in root, root has 1\nring of three\n2 observers\nalive before the collection: 8\ndrop folder root\ndrop folder docs\ndrop link a\ndrop link c\ndrop link b\ndrop subject s\ndrop observer o0\ndrop observer o1\nalive after: 0\nend\n",
		},
		{
			// A List and a Map of candidate handles and the collector's
			// shallow drop of them are jobs of their own (#2022): the
			// C build ran the shallow one for every drop, leaking the
			// local list's and map's elements and the outside box; the
			// LLVM build's white pass ran the ordinary one and freed the
			// outside box while main held it.
			file:    "listjobs.dx",
			dir:     "testdata",
			wantOut: "drop tree cycle\ncycle: 0 left\ndrop tree local list\nlocal list: 0 left\ndrop tree local map\nlocal map: 0 left\ndrop tree holds outside\noutside, held: 1 left\ndrop tree outside\noutside, dropped: 0 left\ndrop tree map holds outside\noutside map, held: 1 left\ndrop tree outside map\noutside map, dropped: 0 left\nend\n",
		},
		{
			file:    "cellnodes.dx",
			dir:     "testdata",
			wantOut: "kept after\ndrop after\nkept before\ndrop before\nshared_with_a_copy: live 0\nkept contained contained contained\ndrop contained\nin_containers: live 0\ndrop two members\ntwo_members: live 0\ndrop old\nkept written\ndrop written\ncopy_on_write: live 0\ndrop moved in\nkept replaced\ndrop replaced\nreplaced_while_offered: live 0\nthrough_a_cell: live 0\nkept generic\ndrop generic\ngeneric: live 0\ndrop tail\nlong_chain: live 0\nend\n",
		},
		{
			// A cell's release and the collector's shallow one are
			// helpers of their own (#2022, values' review): the shallow
			// drop of Holder released the handle Node.next's cell held,
			// and the collection freed outside while it was held.
			file:    "cellmodes.dx",
			dir:     "testdata",
			wantOut: "outside still outside\ndrop outside\nafter cycle 0\ndrop local\nafter local 0\nend\n",
		},
		{
			// Cycles through an interface value (#2010): the box of a
			// candidate concrete type is a candidate, traced and released
			// through the method table, in a field closed by a store and
			// by a move, in a List, a Map and a tuple, a generic
			// implementation, a copy kept and dropped last, through as?,
			// a copy in an escaping closure's environment, a box offered,
			// taken back and ended by a method that takes its receiver, a
			// boxed field's cell holding such a value shared by a copy
			// with a cycle's member (#2036's fault through an interface),
			// and a cycle through such a cell, which leaks if the cell is
			// counted without the program's map. Before, no
			// edge crossed the interface and every shape stayed. The 32
			// boxes held to the end show an interface value's box, never
			// counted in, counted out at its end; the last shape, a
			// Greeter given as a Named, did not compile while a
			// forwarding box took the candidate layout.
			file:    "ifacecycles.dx",
			dir:     "testdata",
			wantOut: "drop holder store\nstore: 0 left\ndrop holder move\nmove: 0 left\ndrop holder list\nlist: 0 left\ndrop holder map\nmap: 0 left\ndrop holder tuple\ntuple: 0 left\ndrop holder generic\ngeneric: 0 left\ncopy kept, held: 1 left\ndrop holder copy kept\ncopy kept, dropped: 0 left\nas? downcast\ndrop holder downcast\ndowncast: 0 left\nlent forwarded\nas? through forwarded\ndrop holder forwarded\nforwarded: 0 left\ncalled captured\ndrop holder captured\ncaptured: 0 left\ntook taken\ndrop holder taken\ntaken: 0 left\ndrop ring\ncell kept in the cell\ncell shared: 0 left\ndrop ring\ncell cycle: 0 left\nend, ballast 32\n",
		},
		{
			// Cycles through interface values in turn (asm's review of
			// #2010): two interfaces, a List of one inside an Option, and
			// the prelude's Error, collected; an error of such a type
			// wrapped, whose cause's box lacked its descriptor (a SEGV in
			// its drop under ASan); and last a cycle through a forwarding
			// box, now a node of the graph, collected (#2042; 1 left
			// before).
			file:    "ifacechains.dx",
			dir:     "testdata",
			wantOut: "drop a two\ntwo interfaces: 0 left\ndrop b list\noption of list: 0 left\nplain 45\nplain: 0 left\ndrop eh error\nerror: 0 left\nwrapped: context: bad\ndrop eh wrapped\nwrapped: 0 left\ndrop a forwarded\nforwarded: 0 left\nend, ballast 16\n",
		},
		{
			// Every kind of site that gives up a copy of an interface
			// value's box, the last outside handle to its cycle (#2010,
			// values' review): a local, a List's element, a struct's field,
			// the unique helper of a mut call, a conversion back through
			// another interface, and wrap's cause, whose plain decrement
			// left the box out of the root buffer (1 left before).
			file:    "ifacereleases.dx",
			dir:     "testdata",
			wantOut: "drop holder local\nlocal: 0 left\ndrop holder element\nelement: 0 left\ndrop holder field\nfield: 0 left\nbumped unique\ndrop holder unique\nunique: 0 left\ndrop holder converted\nconverted: 0 left\nwrapped: context: wrapped\ndrop holder wrapped\nwrapped: 0 left\nend, ballast 16\n",
		},
		{
			// Forwarding boxes and wrap's boxes as nodes of the
			// collector's graph (#2042): a cycle through a wrapped error
			// and a wrap of a wrap; a chain of three conversions, as? to
			// the concrete type and to an interface through every layer
			// after the collection; conversions kept in an Option and a
			// List; a layer's value given back out by a conversion; a
			// value lent through a layer to a call that collects; a plain
			// layer inside a node one; and a method that takes its
			// receiver through a node layer, served by one that takes it
			// and by one that borrows (a use after free before).
			file:    "ifacenodes.dx",
			dir:     "testdata",
			wantOut: "cause read: true\ndrop holder wrapped\nwrapped: 0 left\ntwice: outer: inner: bad\ndrop holder twice\nwrapped twice: 0 left\nchain held: chain\nas? through three layers: HEY chain\nas? Greeter through the layers: hello chain\ndrop holder chain\nchain: 0 left\ndrop holder containers\noption and list: 0 left\ngiven back: given back\ndrop holder given back\ngiven back: 0 left\nlent: held\ndrop holder held\nheld: 0 left\nas? through a plain layer: word\ndrop holder plain inside\nplain inside: 0 left\nclosed taken\nlooked at lent\ndrop holder taken through\ntaken through: 0 left\nend, ballast 16\n",
		},
		{
			// Forwarding chains of two and three layers whose middle
			// value only as? gives (#2042): Greeter holds Back only
			// through the finder's entry of the map, and both cycles are
			// collected; without that entry they leave 1 and 2 boxes.
			file:    "ifacefinder.dx",
			dir:     "testdata",
			wantOut: "found: hello two\ndrop holder two\nchain of two: 0 left\nfound: hello three\ndrop holder three\nchain of three: 0 left\nend, ballast 16\n",
		},
		{
			// A method that takes its receiver through a node layer,
			// served by an inner method that takes it and by one that
			// borrows (values' review of #2042): each W dropped once,
			// where the layer was once read after its end.
			file:    "ifacetake.dx",
			dir:     "testdata",
			wantOut: "drop W1 first, a heap string long enough\nclosed own first, a heap string long enough\ndrop W2 second, a heap string long enough\nclosed by borrow second, a heap string long enough\nend\n",
		},

		{
			// Cycles closed by a variable's last use moving a handle
			// into the object (#1992): into a field, a list, a map, a
			// value that holds it, through a returned struct, in one
			// branch of an if, by a pattern's binding and inside a local
			// array stored whole; and tuplecycles.dx's four tuple shapes
			// with the last handle moved in. The move carried the count,
			// nothing decremented, and the boxes were never offered: on
			// main, field, pushed, stored, in a value, branch true and
			// the four tuple shapes stay. Then the other builtins that
			// keep an own argument: extend, replace (which leaked under
			// LLVM, its argument's move not counted), upsert and
			// push_within.
			file:    "movedcycles.dx",
			dir:     "testdata",
			wantOut: "drop link field\nfield: 0 left\ndrop tree pushed\npushed: 0 left\ndrop tree stored\nstored: 0 left\ndrop cell in a value\nin a value: 0 left\ndrop cell returned\nreturned: 0 left\ndrop link branch true\nbranch true: 0 left\ndrop link branch false\nbranch false: 0 left\ndrop link pattern\npattern: 0 left\ndrop ring array a\ndrop ring array b\narray: 0 left\ndrop tuple shared first\ntuple, shared first: 0 left\ndrop tuple ref first\ntuple, ref first: 0 left\ndrop tuple through an option\ntuple through an option: 0 left\ndrop tuple generic\ntuple, generic: 0 left\ndrop tree extended\nextended: 0 left\ndrop link replaced\nreplaced: 0 left\ndrop tree upserted\nupserted: 0 left\ndrop tree within\nwithin: 0 left\ndrop grove ordered\nordered: 0 left\nend\n",
		},
		{
			// A moved handle is offered after its store, so that no
			// collection before it in the statement can keep the box
			// out of the buffer, and the collection the offer asks for
			// runs after the statement, which may still use the object
			// (#1992, values', asm's and the leader's review): at a
			// store and at a push the 65th box is collected with the
			// other 64, a loop closing its cycles only by moves stays
			// bounded, and collections before the store (an old
			// value's drop, a right side's, churn's one or several, a
			// callee's own poll) leak nothing.
			file:    "offerstore.dx",
			dir:     "testdata",
			wantOut: "at the threshold: 64 alive\npast it at a store: 0 alive\nat the threshold: 64 alive\npast it at a push: 0 alive\n20000 cycles closed by moves: at most 64 alive\nafter the loop: 0 alive\ndrop held old value\nan old value's drop past it: 1 alive\ndrop held right side\na right side's drop past it: 1 alive\ndrop held churned\na collection in the right side: 1 alive\ndrop held churned twice\ncollections in the right side: 1 alive\ndrop held closed inside\na callee's own offer and poll: 1 alive\ndrop held kept\n",
		},
		{
			// A cycle of tuple boxes alone (#1981): a shared tuple whose
			// struct holds the tuple again, either field order, one held
			// through an Option, and a generic struct (its origin the node,
			// asm's and values' review). The box graph had no node for the
			// tuple, so the boxes were no candidates and stayed alive.
			file:    "tuplecycles.dx",
			dir:     "testdata",
			wantOut: "the shared field first, 1\nthe ref field first, 2\nthrough an option, 3\na generic struct, 4\nalive before the collection: 4\ndrop first a\ndrop second b\ndrop third c\ndrop p\nalive after: 0\nend\n",
		},
		{
			// A cycle through an immutable ref T, closed by a shared
			// handle its T holds (#1978): a node and its holder, and a
			// function bound in its own environment, bench/lisp's shape;
			// and a tuple type behind both a ref and a shared, either field
			// declared first (asm's review). Without the collector looking
			// through the ref, they stayed alive.
			file:    "refcycles.dx",
			dir:     "testdata",
			wantOut: "node and holder\na function bound in its own environment\ndrop stem first\na tuple behind a ref and a shared\ndrop twig first\nthe same, the shared field first\ndrop loop l\na struct that reaches itself through a tuple\nalive before the collection: 9\ndrop node a\ndrop holder h\ndrop env global\ndrop binding f\ndrop leaf l\ndrop bud b\ndrop stem second\ndrop twig second\nalive after: 0\nend\n",
		},
		{
			file:    "trylent.dx",
			dir:     "testdata",
			wantOut: "opt_handle a opt, a heap string long enough\nres_handle ok a ok, a heap string long enough\nres_handle err b err, a heap string long enough\nafter err b err, a heap string long enough\ncall_get c first, a heap string long enough\ncall_opt d second, a heap string long enough\ncall_res ok e ok, a heap string long enough\nafter ok e ok, a heap string long enough\ncall_res err g err, a heap string long enough\nafter err g err, a heap string long enough\nopt_param 36\nres_param ok 35\nres_param err param err, a heap string long enough\nstill ok param ok, a heap string long enough err param err, a heap string long enough\nstill param opt, a heap string long enough\nopt_mut mut opt, a heap string long enough\nres_lift text param err, a heap string long enough\nres_box err failed, a heap string long enough\nstill err failed, a heap string long enough\nres_code err 42\nres_plain err 7 3\nres_plain ok 35\nstill plain ok, a heap string long enough\nopt_len 32\nend\ndrop d\ndrop c\ndrop b\ndrop a\n",
		},
		{
			file:    "blockborrow.dx",
			dir:     "testdata",
			wantOut: "read handle_field, a heap string long enough\ndrop replaced\nread handle_index first, a heap string long enough\ndrop handle_index, a heap string long enough\nread handle_call first, a heap string long enough\ndrop handle_call, a heap string long enough\nread handle_opt opt, a heap string long enough\ndrop handle_opt, a heap string long enough\nread handle_get second, a heap string long enough\ndrop handle_get, a heap string long enough\nread local first, a heap string long enough 0\nread as_argument, a heap string long enough\ndrop replaced\ninside 2\nread statements_before, a heap string long enough\ndrop replaced\nread made inside, a heap string long enough\nread block local, a heap string long enough\nread if_tail, a heap string long enough\nread made 1, a heap string long enough\ndrop replaced\nread returned, a heap string long enough\ndrop replaced\nread nested, a heap string long enough\ndrop replaced\nread block_in_if_arm, a heap string long enough\nread made 1, a heap string long enough\ndrop replaced\nread if_in_tail, a heap string long enough\nread if_in_tail first, a heap string long enough\ndrop replaced\nread assigned, a heap string long enough\ndrop replaced\nread in_struct, a heap string long enough\ndrop replaced\nread in_tuple, a heap string long enough\ndrop replaced\nread in_list, a heap string long enough in_list first, a heap string long enough\ndrop replaced\nread in_some, a heap string long enough\ndrop replaced\nread pushed, a heap string long enough pushed first, a heap string long enough\ndrop replaced\nend\n",
		},
		{
			file:    "branchfuncs.dx",
			dir:     "testdata",
			wantOut: "true 11 20 11\nfalse 20 11 20\n0 11\n1 20\n2 8\n15 tag 7\n",
		},
		{
			file:    "ownlies.dx",
			dir:     "testdata",
			wantOut: "tag 1, a heap string long enough | tag 1, a heap string long enough | replaced 2, a heap string long enough\n37 37 44\nend\n",
		},
		{
			// A value lent through a shared handle, taken apart by a
			// pattern (#2013): match, if let and while let over l.get(i),
			// a let ... or return, a tuple subject, a struct, an enum and
			// a Result field, each element dropped once, by its owner;
			// the tuple on a plain struct and a local list; and a tuple
			// subject whose list is cleared while its binding is bound,
			// which reads its own copy; and a call of the program's own as
			// the subject, its result lent or owned. Under
			// AddressSanitizer the LLVM backend freed the element twice
			// for a call's subject, and both freed it for the tuple.
			file:    "lentmatch.dx",
			dir:     "testdata",
			wantOut: "read match_get second, a heap string long enough\ndrop match_get\nread if_let_get first, a heap string long enough\ndrop if_let_get\nread while_let_get first, a heap string long enough\nread while_let_get second, a heap string long enough\ndrop while_let_get\nread let_or_get second, a heap string long enough\ndrop let_or_get\nread tuple_subject first, a heap string long enough\ndrop tuple_subject\nread struct_field pair a, a heap string long enough struct_field pair b, a heap string long enough\ndrop struct_field\nread enum_field payload a, a heap string long enough\ndrop enum_field\nread result_field result ok, a heap string long enough\ndrop result_field\nread 1 plain, a heap string long enough\nread 1 local, a heap string long enough\nread changed_inside first, a heap string long enough after the list was cleared\ndrop changed_inside\nread lent_opt second, a heap string long enough\ndrop lent_opt\nread lent_some first, a heap string long enough\ndrop lent_some\nread fresh owned_method, a heap string long enough\ndrop owned_method\nread 2 fresh, a heap string long enough\ndrop owned_fn\nend\n",
		},
		{
			// A shared T copied where it is taken, as a value is (#608
			// step 12, part 2): a let, a field, elements, a return, a
			// capture, an argument kept, a loop, a struct holding one;
			// each object dropped once.
			file:    "sharedcopy.dx",
			dir:     "testdata",
			wantOut: "a 15 b 15 h 15 xs 15 r 15 k 15\nkept 2 15 15\ntag a 15 tag a 15 tag a 15\nmoved 7\nend\ndrop lone\ndrop a\n",
		},
		{
			// shared T and shared x, read as ref mut T and ref mut x
			// (#608 step 12, part 1): one object through every handle,
			// dropped once.
			file:    "sharedword.dx",
			dir:     "testdata",
			wantOut: "a 3 b 3\na 11 held 11 listed 11\nlone 7\narr kept\nend\ndrop lone\ndrop a\n",
		},
		{
			// next() of a for over a ref mut T holds the object as a mut
			// call through a handle does: a change inside it through
			// another handle traps (#1372).
			file:      "refmutiterxl.dx",
			dir:       "testdata",
			wantOut:   "before\n",
			wantExit:  -1,
			wantPanic: "exclusivity violation",
		},
		{
			// The early-exit matrix (earlyexit_test.go): each shape, way
			// out and kind of operand; its drops are compared with the
			// LLVM backend's line for line in TestLLVMBackend.
			file:    "earlyexitmatrix.dx",
			dir:     "testdata",
			wantOut: earlyExitMatrixWant,
		},
		{
			// A value taken into a tuple, a struct, a variant, an array,
			// an own argument or an f-string, then an operand after it
			// that leaves early (?, or return, or continue, or break):
			// the value is dropped once on the way out (inOrderMoved).
			// The cgen-asan job's leak check fails the run if it is not,
			// or if it is dropped twice; the drops a Noisy prints say once.
			file:    "earlyexit.dx",
			dir:     "testdata",
			wantOut: "tuple: no\ntemp in tuple: no\nnested: no\nliteral: no\nvariant: no\narray: no\nlist: no\ndrop own argument 0\nown argument: no\ndrop tuple 0\nnoisy tuple: no\nborrowed argument: no\nformatted: no\nor return: or return\nor continue: 0\nor break: 0\ndrop block continue 0\ndrop block continue 1\nblock continue: 0\ndrop block break 0\nblock break: 0\ndrop block return\nblock return: -1\nboxed: no\ntuple: no\ntemp in tuple: no\nnested: no\nliteral: no\nvariant: no\narray: no\nlist: no\ndrop own argument 1\nown argument: no\ndrop tuple 1\nnoisy tuple: no\nborrowed argument: no\nformatted: no\nor return: or return\nor continue: 0\nor break: 0\ndrop block continue 0\ndrop block continue 1\nblock continue: 0\ndrop block break 0\nblock break: 0\ndrop block return\nblock return: -1\nboxed: no\ntuple: no\ntemp in tuple: no\nnested: no\nliteral: no\nvariant: no\narray: no\nlist: no\ndrop own argument 2\nown argument: no\ndrop tuple 2\nnoisy tuple: no\nborrowed argument: no\nformatted: no\nor return: or return\nor continue: 0\nor break: 0\ndrop block continue 0\ndrop block continue 1\nblock continue: 0\ndrop block break 0\nblock break: 0\ndrop block return\nblock return: -1\nboxed: no\n",
		},
		{
			// A shift by a constant count below the width is the helper's
			// expression in line, a count in a variable keeps the helper:
			// the same values for every integer kind at the counts 0, 1, 3
			// and the width less one, signed operands negative and at
			// their limits included (constShift).
			file:    "constshifts.dx",
			dir:     "testdata",
			wantOut: "i8 -127 - 1 << 0 = -128 -128, >> 0 = -128 -128\ni8 -127 - 1 << 1 = 0 0, >> 1 = -64 -64\ni8 -127 - 1 << 3 = 0 0, >> 3 = -16 -16\ni8 -127 - 1 << 7 = 0 0, >> 7 = -1 -1\ni8 -5 << 0 = -5 -5, >> 0 = -5 -5\ni8 -5 << 1 = -10 -10, >> 1 = -3 -3\ni8 -5 << 3 = -40 -40, >> 3 = -1 -1\ni8 -5 << 7 = -128 -128, >> 7 = -1 -1\ni8 -1 << 0 = -1 -1, >> 0 = -1 -1\ni8 -1 << 1 = -2 -2, >> 1 = -1 -1\ni8 -1 << 3 = -8 -8, >> 3 = -1 -1\ni8 -1 << 7 = -128 -128, >> 7 = -1 -1\ni8 5 << 0 = 5 5, >> 0 = 5 5\ni8 5 << 1 = 10 10, >> 1 = 2 2\ni8 5 << 3 = 40 40, >> 3 = 0 0\ni8 5 << 7 = -128 -128, >> 7 = 0 0\ni8 127 << 0 = 127 127, >> 0 = 127 127\ni8 127 << 1 = -2 -2, >> 1 = 63 63\ni8 127 << 3 = -8 -8, >> 3 = 15 15\ni8 127 << 7 = -128 -128, >> 7 = 0 0\ni16 -32767 - 1 << 0 = -32768 -32768, >> 0 = -32768 -32768\ni16 -32767 - 1 << 1 = 0 0, >> 1 = -16384 -16384\ni16 -32767 - 1 << 3 = 0 0, >> 3 = -4096 -4096\ni16 -32767 - 1 << 15 = 0 0, >> 15 = -1 -1\ni16 -5 << 0 = -5 -5, >> 0 = -5 -5\ni16 -5 << 1 = -10 -10, >> 1 = -3 -3\ni16 -5 << 3 = -40 -40, >> 3 = -1 -1\ni16 -5 << 15 = -32768 -32768, >> 15 = -1 -1\ni16 -1 << 0 = -1 -1, >> 0 = -1 -1\ni16 -1 << 1 = -2 -2, >> 1 = -1 -1\ni16 -1 << 3 = -8 -8, >> 3 = -1 -1\ni16 -1 << 15 = -32768 -32768, >> 15 = -1 -1\ni16 5 << 0 = 5 5, >> 0 = 5 5\ni16 5 << 1 = 10 10, >> 1 = 2 2\ni16 5 << 3 = 40 40, >> 3 = 0 0\ni16 5 << 15 = -32768 -32768, >> 15 = 0 0\ni16 32767 << 0 = 32767 32767, >> 0 = 32767 32767\ni16 32767 << 1 = -2 -2, >> 1 = 16383 16383\ni16 32767 << 3 = -8 -8, >> 3 = 4095 4095\ni16 32767 << 15 = -32768 -32768, >> 15 = 0 0\ni32 -2147483647 - 1 << 0 = -2147483648 -2147483648, >> 0 = -2147483648 -2147483648\ni32 -2147483647 - 1 << 1 = 0 0, >> 1 = -1073741824 -1073741824\ni32 -2147483647 - 1 << 3 = 0 0, >> 3 = -268435456 -268435456\ni32 -2147483647 - 1 << 31 = 0 0, >> 31 = -1 -1\ni32 -5 << 0 = -5 -5, >> 0 = -5 -5\ni32 -5 << 1 = -10 -10, >> 1 = -3 -3\ni32 -5 << 3 = -40 -40, >> 3 = -1 -1\ni32 -5 << 31 = -2147483648 -2147483648, >> 31 = -1 -1\ni32 -1 << 0 = -1 -1, >> 0 = -1 -1\ni32 -1 << 1 = -2 -2, >> 1 = -1 -1\ni32 -1 << 3 = -8 -8, >> 3 = -1 -1\ni32 -1 << 31 = -2147483648 -2147483648, >> 31 = -1 -1\ni32 5 << 0 = 5 5, >> 0 = 5 5\ni32 5 << 1 = 10 10, >> 1 = 2 2\ni32 5 << 3 = 40 40, >> 3 = 0 0\ni32 5 << 31 = -2147483648 -2147483648, >> 31 = 0 0\ni32 2147483647 << 0 = 2147483647 2147483647, >> 0 = 2147483647 2147483647\ni32 2147483647 << 1 = -2 -2, >> 1 = 1073741823 1073741823\ni32 2147483647 << 3 = -8 -8, >> 3 = 268435455 268435455\ni32 2147483647 << 31 = -2147483648 -2147483648, >> 31 = 0 0\ni64 -9223372036854775807 - 1 << 0 = -9223372036854775808 -9223372036854775808, >> 0 = -9223372036854775808 -9223372036854775808\ni64 -9223372036854775807 - 1 << 1 = 0 0, >> 1 = -4611686018427387904 -4611686018427387904\ni64 -9223372036854775807 - 1 << 3 = 0 0, >> 3 = -1152921504606846976 -1152921504606846976\ni64 -9223372036854775807 - 1 << 63 = 0 0, >> 63 = -1 -1\ni64 -5 << 0 = -5 -5, >> 0 = -5 -5\ni64 -5 << 1 = -10 -10, >> 1 = -3 -3\ni64 -5 << 3 = -40 -40, >> 3 = -1 -1\ni64 -5 << 63 = -9223372036854775808 -9223372036854775808, >> 63 = -1 -1\ni64 -1 << 0 = -1 -1, >> 0 = -1 -1\ni64 -1 << 1 = -2 -2, >> 1 = -1 -1\ni64 -1 << 3 = -8 -8, >> 3 = -1 -1\ni64 -1 << 63 = -9223372036854775808 -9223372036854775808, >> 63 = -1 -1\ni64 5 << 0 = 5 5, >> 0 = 5 5\ni64 5 << 1 = 10 10, >> 1 = 2 2\ni64 5 << 3 = 40 40, >> 3 = 0 0\ni64 5 << 63 = -9223372036854775808 -9223372036854775808, >> 63 = 0 0\ni64 9223372036854775807 << 0 = 9223372036854775807 9223372036854775807, >> 0 = 9223372036854775807 9223372036854775807\ni64 9223372036854775807 << 1 = -2 -2, >> 1 = 4611686018427387903 4611686018427387903\ni64 9223372036854775807 << 3 = -8 -8, >> 3 = 1152921504606846975 1152921504606846975\ni64 9223372036854775807 << 63 = -9223372036854775808 -9223372036854775808, >> 63 = 0 0\nint -9223372036854775807 - 1 << 0 = -9223372036854775808 -9223372036854775808, >> 0 = -9223372036854775808 -9223372036854775808\nint -9223372036854775807 - 1 << 1 = 0 0, >> 1 = -4611686018427387904 -4611686018427387904\nint -9223372036854775807 - 1 << 3 = 0 0, >> 3 = -1152921504606846976 -1152921504606846976\nint -9223372036854775807 - 1 << 63 = 0 0, >> 63 = -1 -1\nint -5 << 0 = -5 -5, >> 0 = -5 -5\nint -5 << 1 = -10 -10, >> 1 = -3 -3\nint -5 << 3 = -40 -40, >> 3 = -1 -1\nint -5 << 63 = -9223372036854775808 -9223372036854775808, >> 63 = -1 -1\nint -1 << 0 = -1 -1, >> 0 = -1 -1\nint -1 << 1 = -2 -2, >> 1 = -1 -1\nint -1 << 3 = -8 -8, >> 3 = -1 -1\nint -1 << 63 = -9223372036854775808 -9223372036854775808, >> 63 = -1 -1\nint 5 << 0 = 5 5, >> 0 = 5 5\nint 5 << 1 = 10 10, >> 1 = 2 2\nint 5 << 3 = 40 40, >> 3 = 0 0\nint 5 << 63 = -9223372036854775808 -9223372036854775808, >> 63 = 0 0\nint 9223372036854775807 << 0 = 9223372036854775807 9223372036854775807, >> 0 = 9223372036854775807 9223372036854775807\nint 9223372036854775807 << 1 = -2 -2, >> 1 = 4611686018427387903 4611686018427387903\nint 9223372036854775807 << 3 = -8 -8, >> 3 = 1152921504606846975 1152921504606846975\nint 9223372036854775807 << 63 = -9223372036854775808 -9223372036854775808, >> 63 = 0 0\nu8 0 << 0 = 0 0, >> 0 = 0 0\nu8 0 << 1 = 0 0, >> 1 = 0 0\nu8 0 << 3 = 0 0, >> 3 = 0 0\nu8 0 << 7 = 0 0, >> 7 = 0 0\nu8 1 << 0 = 1 1, >> 0 = 1 1\nu8 1 << 1 = 2 2, >> 1 = 0 0\nu8 1 << 3 = 8 8, >> 3 = 0 0\nu8 1 << 7 = 128 128, >> 7 = 0 0\nu8 5 << 0 = 5 5, >> 0 = 5 5\nu8 5 << 1 = 10 10, >> 1 = 2 2\nu8 5 << 3 = 40 40, >> 3 = 0 0\nu8 5 << 7 = 128 128, >> 7 = 0 0\nu8 255 << 0 = 255 255, >> 0 = 255 255\nu8 255 << 1 = 254 254, >> 1 = 127 127\nu8 255 << 3 = 248 248, >> 3 = 31 31\nu8 255 << 7 = 128 128, >> 7 = 1 1\nu16 0 << 0 = 0 0, >> 0 = 0 0\nu16 0 << 1 = 0 0, >> 1 = 0 0\nu16 0 << 3 = 0 0, >> 3 = 0 0\nu16 0 << 15 = 0 0, >> 15 = 0 0\nu16 1 << 0 = 1 1, >> 0 = 1 1\nu16 1 << 1 = 2 2, >> 1 = 0 0\nu16 1 << 3 = 8 8, >> 3 = 0 0\nu16 1 << 15 = 32768 32768, >> 15 = 0 0\nu16 5 << 0 = 5 5, >> 0 = 5 5\nu16 5 << 1 = 10 10, >> 1 = 2 2\nu16 5 << 3 = 40 40, >> 3 = 0 0\nu16 5 << 15 = 32768 32768, >> 15 = 0 0\nu16 65535 << 0 = 65535 65535, >> 0 = 65535 65535\nu16 65535 << 1 = 65534 65534, >> 1 = 32767 32767\nu16 65535 << 3 = 65528 65528, >> 3 = 8191 8191\nu16 65535 << 15 = 32768 32768, >> 15 = 1 1\nu32 0 << 0 = 0 0, >> 0 = 0 0\nu32 0 << 1 = 0 0, >> 1 = 0 0\nu32 0 << 3 = 0 0, >> 3 = 0 0\nu32 0 << 31 = 0 0, >> 31 = 0 0\nu32 1 << 0 = 1 1, >> 0 = 1 1\nu32 1 << 1 = 2 2, >> 1 = 0 0\nu32 1 << 3 = 8 8, >> 3 = 0 0\nu32 1 << 31 = 2147483648 2147483648, >> 31 = 0 0\nu32 5 << 0 = 5 5, >> 0 = 5 5\nu32 5 << 1 = 10 10, >> 1 = 2 2\nu32 5 << 3 = 40 40, >> 3 = 0 0\nu32 5 << 31 = 2147483648 2147483648, >> 31 = 0 0\nu32 4294967295 << 0 = 4294967295 4294967295, >> 0 = 4294967295 4294967295\nu32 4294967295 << 1 = 4294967294 4294967294, >> 1 = 2147483647 2147483647\nu32 4294967295 << 3 = 4294967288 4294967288, >> 3 = 536870911 536870911\nu32 4294967295 << 31 = 2147483648 2147483648, >> 31 = 1 1\nu64 0 << 0 = 0 0, >> 0 = 0 0\nu64 0 << 1 = 0 0, >> 1 = 0 0\nu64 0 << 3 = 0 0, >> 3 = 0 0\nu64 0 << 63 = 0 0, >> 63 = 0 0\nu64 1 << 0 = 1 1, >> 0 = 1 1\nu64 1 << 1 = 2 2, >> 1 = 0 0\nu64 1 << 3 = 8 8, >> 3 = 0 0\nu64 1 << 63 = 9223372036854775808 9223372036854775808, >> 63 = 0 0\nu64 5 << 0 = 5 5, >> 0 = 5 5\nu64 5 << 1 = 10 10, >> 1 = 2 2\nu64 5 << 3 = 40 40, >> 3 = 0 0\nu64 5 << 63 = 9223372036854775808 9223372036854775808, >> 63 = 0 0\nu64 18446744073709551615 << 0 = 18446744073709551615 18446744073709551615, >> 0 = 18446744073709551615 18446744073709551615\nu64 18446744073709551615 << 1 = 18446744073709551614 18446744073709551614, >> 1 = 9223372036854775807 9223372036854775807\nu64 18446744073709551615 << 3 = 18446744073709551608 18446744073709551608, >> 3 = 2305843009213693951 2305843009213693951\nu64 18446744073709551615 << 63 = 9223372036854775808 9223372036854775808, >> 63 = 1 1\n",
		},
		{
			// A wrapping conversion of a constant is not the constant
			// (#2490): i8.truncate(130), -126, keeps its index check.
			file:      "truncindex.dx",
			dir:       "testdata",
			wantOut:   "before 7\n",
			wantExit:  -1,
			wantPanic: "index out of range",
		},
		{
			// The same through a let.
			file:      "truncindexlet.dx",
			dir:       "testdata",
			wantOut:   "before 7 -126\n",
			wantExit:  -1,
			wantPanic: "index out of range",
		},
		{
			// A divisor truncated to zero keeps its check (#2490).
			file:      "truncdiv.dx",
			dir:       "testdata",
			wantOut:   "before\n",
			wantExit:  -1,
			wantPanic: "division by zero",
		},
		{
			// An operation the checker proved cannot trap is written
			// without its helper's check (provenArith, #2473): every
			// integer kind at its limits, every count masked below the
			// width, divisors tested first, against the helper's value
			// for the same operands.
			file:    "provenops.dx",
			dir:     "testdata",
			wantOut: "provenops: 15192 checks, 0 differ\n",
		},
		{
			// A constant count at the width keeps the check.
			file:      "constshift64.dx",
			dir:       "testdata",
			wantOut:   "before\n",
			wantExit:  -1,
			wantPanic: "shift count out of range",
		},
		{
			// Values a later statement reads, kept across statements whose
			// temps are in C blocks of their own: closures in a field, an
			// Option and a tuple, interface values, a borrow returned on a
			// named owner, slices and string views (stmtblock.go).
			file:    "stmtblocks.dx",
			dir:     "testdata",
			wantOut: "closures 204 3 7 4 after 2574\noption closure 302\nsmall 500 small 6 after 2574\nborrows 10 11 1102 1104 after 2574\nviews bcd xyz12 after 2574\nloop 6366 match ok\n",
		},
		{
			// A match, a ? and an `or` on a call read its result where it
			// is, and a copy of a field or an element is made from where
			// it lies, with the payload moved, read and ignored, values
			// that print when dropped, nested matches and ? that
			// propagates: as with the second copies they replace.
			file:    "matchcalls.dx",
			dir:     "testdata",
			wantOut: "make moved (call 1)\nmoved moved\ndrop moved\nmake borrowed (call 2)\nread in place borrowed\ndrop borrowed\nmake ignored (call 3)\ndrop ignored\nignored it\nmake  (call 4)\nnone for an empty name\ncheck 1\nmake inner of checked 1 (call 5)\ncheck -2\ninner of checked 1 then negative -2\ndrop inner of checked 1\ndrop checked 1\ncheck 3\nmake or (call 6)\ndrop or\ndrop checked 3\nchain 3 done\nchecked 3 and or\ncheck -1\nchain -1 done\nchain failed: negative -1\ncheck 7\nmake  (call 7)\ndrop fallback\ndrop checked 7\nchain 7 done\nchecked 7 and fallback\ncopies first [1, 2, 5] 7, no second, picked [3]\nholder now replaced\n7 calls\n",
		},
		{
			// A call matched in place that panics: no arm runs, and the
			// unwinder drops what the frame holds once.
			file:      "matchpanic.dx",
			dir:       "testdata",
			wantOut:   "got n1\ndrop n1\ngot n2\ndrop n2\ndrop held\n",
			wantExit:  -1,
			wantPanic: "boom at 3",
		},
		{
			// A return's value is made before the exit's cleanups, which
			// do not change it: a secret wiped at exit, a local an
			// onexit overwrites, a field of a dropped local, and a ?
			// (#1290). The secret read 0 0 0 0 when the return's
			// literal copied the local after its wipe.
			file:    "returnorder.dx",
			dir:     "testdata",
			wantOut: "key done\nkey 97 98 99 100\ncounted done, c is now -1\nok 42\ndrop noisy 3\nitem 3\ndrop noisy -2\nbad item -2\nkey done\ntotal done\nok 394\nkey done\ntotal failed\ntotal done\nshort 3 of 4\n",
		},
		{
			// What OpenSSL and libsodium compute for the same inputs,
			// not what this library printed.
			file:    "ciphers.dx",
			wantOut: "10f1e7e4d13b5915500fdd1fa32071c4c7d1f4c733c068030422aa9ac3d46c4ed2826446079faa0914c2d705d98b02a2b5129cd1de164eb9cbd083e8a2503c4e\n8ad5a08b905f81cc815040274ab29471a833b637e3fd0da508dbb8e2fdd1a646\n5c6db1aaab065ff91a8bd9bda0411b50\na ChaCha20 nonce is 12 bytes, or 24 for XChaCha20, not 5\nd31a8d34648e60db7b86afbc53ef7ec2a4aded51296e08fea9e2b5a736ee62d63dbea45e8ca9671282fafb69da92728b1a71de0a9e060b2905d6a5b67ecd3b3692ddbd7f2d778b8c9803aee328091b58fab324e4fad675945585808b4831d7bc3ff4def08e4b7a9de576d26586cec64b61161ae10b594f09e26a7e902ecbd0600691\nLadies and Gentlemen of the class of '99: If I could offer you only one tip for the future, sunscreen would be it.\nanother header: the message is not authentic\na short key: the key is 5 bytes, which is not a key length of this cipher\nhalf a tag: 8 bytes is shorter than an authentication tag\nxchacha20: bd6d179d3e83d43b9576579493c0e939572a85ae5133fb9f0d3e608ea09f91b6c3ea\n8ea2b7ca516745bfeafc49904b496089\nde61a9e446e5a0aa340dc613255c1778af321e2ed14552e11acf3001291be7fdea4c4e3d343fcca1\nb0d0fa793e8db27dc089cdc994a3ac943d6c1e6b08bc5b8951bcea93d337aeee32150a660bbff9e38e7f6169e181672f\nLadies and Gentlemen of the class of '99\nthe padding of the decrypted data is wrong\naes-128-gcm: 2d2482c3e8a1012032a37adef10ddead8235b9ed8e88ee5da85927fcbbedbfe07db6\naes-192-gcm: 54878f531b051c88fe0b0e98063211901fb60347997738de461b5a7c8926e01a9503\naes-256-gcm: dd3e55c0a30059a659d3eebcebb29f5afcd1f40ffff61e463c42fc2b091448267c88\na flipped bit: the message is not authentic\nChaCha20-Poly1305: key 32, nonce 12, +16: f9752621d42c4cb1a0660c46af03ed21f35354ecc5 hello\nXChaCha20-Poly1305: key 32, nonce 24, +16: 713fc4cf54b437e24669007cb90b4cb95da7c49efc hello\nAES-256-GCM: key 32, nonce 12, +16: a6c6b8af1960746a18818e94907ec3c2dccb1e8543 hello\nAES-128-GCM: key 16, nonce 12, +16: 26c8e7dc8156b4a822ac83babab3d033f6494c4a4b hello\n",
		},
		{
			// What Python's cryptography module (OpenSSL) computes for
			// the same keys and messages, and RFC 8032's definitions
			// for the two variants it lacks: scripts/pubkeygen/want_curves.py.
			file:    "curves.dx",
			wantOut: "8f40c5adb68f25624ae5b214ea767a6ec94d829d3d7b5e1ad1ba6f3e2138285f\na9aa635c38da1a3235a542c7d1056ff5e926adf97241bdfac62124258c18cd47\n718ecd8a13e586c2920093fc02d78f8d077dd37abddcf4d5aecb93d6965e0e56\nyes\nx25519: the peer's public key is a point of low order\nx25519: a key is 32 bytes, not 4\n-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VuAyEAj0DFrbaPJWJK5bIU6nZ6bslNgp09e14a0bpvPiE4KF8=\n-----END PUBLIC KEY-----\n\n29acbae141bccaf0b22e1a94d34d0bc7361e526d0bfe12c89794bc9322966dd7\n060f32ac0e8703a1ad23e54a83d5d9f6dfb347d1def7f9923256c9e367104c2612c41342b9cdab4a2134bee7353b8a457e7d6078b47c8a45d0717fdd19e48b0a\nyes\nyes\nno\nno\nno\n0351c073555469596be3801a566392d99ea11ea111f62d33ee06417cfcd7b9f1a1cc8759c901732535cef29078b9ec89350f701703a2f28f8e96b68407265d09\ned25519: the public half of the private key is not the public key of its seed\n2aa12e743d954268f13595bcac8dbcc42975098b1158fcd150bd7ee5d56a96dd0d5ea02c2af15f35c080358ac7f6d3ad435a5ef957027a1d0812c23256d0090d\nyes\nno\n3bc159b6e02643e17a551f5d90f4e66ed60534a0562c3e9abcd16bdc294bc05e7a860722f56b8d1259de92931e09f8ecd9641523fb8b43daf60ef1e50975d80d\n-----BEGIN PRIVATE KEY-----\nMC4CAQAwBQYDK2VwBCIEICAhIiMkJSYnKCkqKywtLi8wMTIzNDU2Nzg5Ojs8PT4/\n-----END PRIVATE KEY-----\n\nyes\nPUBLIC KEY: 302a300506032b657003210029acbae141bccaf0b22e1a94d34d0bc7361e526d0bfe12c89794bc9322966dd7\n",
		},
		{
			// What Python's cryptography module computes for the same
			// keys, the two certificates included, which it builds to
			// the same bytes: scripts/pubkeygen/want_pubkeys.py.
			file:      "pubkeys.dx",
			libcrypto: true,
			wantOut:   "0460fed4ba255a9d31c961eb74c6356d68c049b8923b61fa6ce669622e60f29fb67903fe1008b8bc99a41ae9e95628bc64f2f1b20c2d7e9f5177a3c294d4462299\n03e266ddfdc12668db30d4ca3e8f7749432c416044f2d2b8c10bf3d4012aeffa8a\n90223373f75e989ab8965d8cc88f01ceb4c622875861771da7bf1a0faccae374\nyes\n905b8f97a03235c5cb1752a7984727c2e978287ee1afbaafa89e5ca1d4c601702c1c5f5ed8f12ec243da8281f12932a8\nnot a point of P-256\n3059301306072a8648ce3d020106082a8648ce3d0301070342000460fed4ba255a9d31c961eb74c6356d68c049b8923b61fa6ce669622e60f29fb67903fe1008b8bc99a41ae9e95628bc64f2f1b20c2d7e9f5177a3c294d4462299\nyes yes 64\nno no\n3026020101022100ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff\nno\n2048 bits, e = 010001\n516eb86335443fcbc3975f1dcc1206eac8718d8023e61d8526f234d132be50739fa62ea0e61dc09a80f785e37be8c8874282ae925a28feca637949b699e0ee3fe336463189c1636c95b334fd5dcc590c84bd59a38cbe03037cf13b972ca21a6d7f3cd1e71f73999954b0c36fae34e8602336e8263b5336575ff5c4c509dad63f557b2115d0d1c6f9c1566a5690700b71a7941f5d417830960d9b9e5cd63c286cbf601b83f9db37e73b8fd5ac38c9cdb8aba200f3a09b876d4e87c6e65ddeffb03719fc29ecf4626822b33224c312eeaff30ce74657e262c28535f877198a5f731633e54c0b25be1df47540fe464312be040034df7a7095eac970677f5d57a4f0\nyes yes no\na session key\ndecryption failed\nrsa keys below 2048 bits are refused; 1024 asked\nsignatures are not made or checked with sha257: only sha256, sha384, sha512, sha512-256 and sha3-224, sha3-256, sha3-384, sha3-512 are\nthe key is an elliptic-curve key, not an RSA key\ncb529122d68e843bf548740a110b86cfeded24d2fb7d378c0adebf5824b3957b\n2d76dd4e2d8f3206bc714e2debb0c67ddb571fcdbbee8e6e51b871686e351d7d\n02 CN=www.example.test <- CN=Example Root, 2026-01-01T00:00:00Z to 2027-01-01T00:00:00Z, ED25519\nverified\nx509: name mismatch\nx509: expired\nx509: not yet valid\nx509: unknown issuer\n",
		},
		{
			file:    "exits.dx",
			wantOut: "none\nlonger\n2 102 99\n42\n-1\n",
		},
		{
			file:    "tools.dx",
			wantOut: "true 3 1h30m -x\nflag --jobs=many: bad value many\n/a/c/d ../b ../c/d ?\n/usr/lib libc.so true true false\n4 a.txt sub/b.log true true\n2 2\n3\n143 0 hi\n\n",
		},
		{
			file:    "numbers.dx",
			wantOut: "-2 3 5 3 1024 true true\n-2 3 7 10 6 12 1024 8 63 3\n1h30m 1.5 1.5 1.5s -1ns\n2023-11-14T22:13:20Z 2 318 1700000000\n2026-11-18T13:34:56.25+01:00 2026-11-18T12:34:56.25Z 2026-11-20T01:34:56.25+01:00 26390.4 2026-11-18\n60 false 28 1969-12-31T00:00:00Z\ntrue 4 36 52 true\n",
		},
		{
			file:    "zones.dx",
			wantOut: "1700000000 0 UTC false 2023-11-14T22:13:20+00:00 UTC true\n1700000000 20700 NPT false 2023-11-15T03:58:20+05:45 NPT true\n1774745999 3600 CET false 2026-03-29T01:59:59+01:00 CET true\n1774746000 7200 CEST true 2026-03-29T03:00:00+02:00 CEST true\n1792889999 7200 CEST true 2026-10-25T02:59:59+02:00 CEST true\n1792890000 3600 CET false 2026-10-25T02:00:00+01:00 CET true\n4118126400 7200 CEST true 2100-07-01T14:00:00+02:00 CEST true\n2026-03-29T03:30:00+02:00 2026-03-29T01:30:00+01:00\n2026-10-25T02:30:00+02:00 2026-10-25T02:30:00+01:00\ntime: bad zone name \"../etc/passwd\"\ntime: malformed zone: bad TZ string \"CET-1CEST,M3.5.0\"\n",
		},
		{
			file:    "textops.dx",
			wantOut: "97 233 128512 33 | 3 \u00e9ba \u00c9 true true\nhi body 2 2 007 2\n3 99 abc true\nbob@example: bob at example\nann@corp: ann at corp\nmail <x> and <x> today | 3 | false\na<1>b<22>\nregex: unterminated [ at offset 0\n",
		},
		{
			file:      "xlfield.dx",
			wantOut:   "1 3 11 11\n",
			wantExit:  -1,
			wantPanic: "exclusivity violation",
		},
		{
			file:    "assignorder.dx",
			wantOut: "grown 1001\n6 1001\n0 10 7 0 2\n",
		},
		{
			file:    "mapindex.dx",
			wantOut: "2 2 7 2\nbob 2\n30 1 1 1 3\n105 7 2\n42 1\n2 yan\n2 via handle\ndrop first\nrenamed\ndrop third\ndrop fourth\ndrop unused\nfifth! sixth? 2\ndrop sixth?\ndrop fifth!\ncleared 0\nend of drops\ndrop last\nfalse\ntrue 2 1 1\n1000 3000 3\n0 false 0\n1\nfalse\ntrue 20\n10 1 151 202\nnone none\na e 2 99\nedcbaxy\n3 c\n0\n",
		},
		{
			file:      "mapmissing.dx",
			wantOut:   "31 -1\n",
			wantExit:  -1,
			wantPanic: "key not found",
		},
		{
			file:    "orderedmap.dx",
			wantOut: "10 thirty none true v10 v80\n10 20 25 30 35 50 60 65 70 80 \n25:v25 30:thirty 35:v35 50:v50 60:v60 \nv50 v10 none 8\n20 25 30 35 60 65 70 80 \ntrue true true true\n",
		},
		{
			file:    "iterators.dx",
			wantOut: "5 16\n5 4\n3\n35\n1a\n2b\n10 7 true false\n6 4 99\n1 9 0\n6 11 30\n",
		},
		{
			file:    "corners.dx",
			wantOut: "a é true 2 4\n15 18 9\n3 2\n3 later 1\n340282366920938463463374607431768211455 -170141183460469231731687303715884105727 18446744073709551615 511 10 18446744073709551616 340282366920938463463374607431768211454 9223372036854775808 -170141183460469231731687303715884105726 55340232221128654848\n",
		},
		{
			file:      "onerror.dx",
			wantOut:   "inner defer\ndefer 0\nok 1\ninner errdefer\ninner defer\nerrdefer 1\ndefer 1\nerr explicit\ninner defer\nerrdefer 2\ndefer 2\nerr negative\ninner defer\ndefer 3\nok 3\ninner defer\nerrdefer 4\ndefer 4\nerr negative\nfind done\nfind done\nfind failed\n6 -1\n",
			wantExit:  -1,
			wantPanic: "boom",
		},
		{
			// @clones (docs/simd.md, step 9): the copy the CPU runs
			// gives the plain function's result.
			file:    "clones.dx",
			dir:     "testdata",
			wantOut: "1.64393 1117573250168466243 true 45\n",
		},
		{
			// Inline assembly (docs/asm.md): amd64 and arm64 hosts.
			file:    "inlineasm.dx",
			dir:     "testdata",
			wantOut: asmWant,
		},
		{
			file:    "chip8.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n####....#...####..####..#..#..####..####..####..####..####......\n#..#...##......#.....#..#..#..#.....#........#..#..#..#..#......\n#..#....#...####..####..####..####..####....#...####..####......\n#..#....#...#........#.....#.....#..#..#...#....#..#.....#......\n####...###..####..####.....#..####..####...#....####..####......\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n................................................................\n\nV0=02 V1=03 V2=04 V3=EA V4=02 V5=00 V6=00 V7=00 V8=00 V9=00 VA=FF VB=04 VC=0A VD=00 VE=00 VF=00 I=300 PC=22E SP=0 DT=0 ST=0\nhalted after 79 instructions: true\n",
		},
		{
			file:    "diff.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "== a change and an addition\n@@ -2,3 +2,3 @@\n two\n-three\n+3\n four\n@@ -12,1 +12,2 @@\n twelve\n+thirteen\ndiffer: true\n== the same text\ndiffer: false\n== everything removed\n@@ -1,2 +1,0 @@\n-a\n-b\ndiffer: true\n== everything added\n@@ -1,0 +1,2 @@\n+a\n+b\ndiffer: true\n== moved and repeated lines, context joins the hunks\n@@ -1,7 +1,7 @@\n-a\n b\n+a\n c\n d\n e\n-f\n+g\n g\ndiffer: true\n",
		},
		{
			file:    "sum.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "43 files\nba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad  abc\ne3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855  empty\n2f869ec6ab78d5d9f9d3a9d4a251b98e9f87daebb730d3124691e118ae812a62  sub/big\none worker agrees: true\nclean: true\nblake3 6437b3ac38465133ffb63b75273a8db548c558465d79db03fd359c6cd5bd9d85  abc\nblake3 af1349b9f5f9a1a6a0404dea36dcc9499bcb25c9adc112b7cc9a93cae41f3262  empty\nblake3 62e3881f3b93c485f1c7de0e8369c8816e90bdc590619884876555ac00185b37  sub/big\nsub/deep/f07: DIFFERS\nsub/deep/f31: MISSING\nafter a change and a removal: false\n",
		},
		{
			file:    "rewrap.dx",
			wantOut: "ok 3\nerror: main: outer: middle: bad\n",
		},
		{
			file:    "condmethods.dx",
			wantOut: "42 3 <21> 1.5 3\n1 1.5 49 1.5\n",
		},
		{
			file:    "fortemp.dx",
			wantOut: "true false 0\n3 is over 2\n3 0\n26 0\ndog\ncat with 9 lives\ndog\n",
		},
		{
			file:    "whiletemp.dx",
			wantOut: "read p0\ndrop p0\nread p1\ndrop p1\nread p2\ndrop p2\nrounds 2\n",
		},
		{
			file:    "errors.dx",
			dir:     "../../examples",
			wantOut: "  good: done\ngood: example.org:8080, 5 retries\n  defaults: done\ndefaults: localhost:80, 3 retries\n  bad port: giving up\n  bad port: done\nbad port: error: loading bad port: 80a is not a number\n  big port: giving up\n  big port: done\nbig port: error: loading big port: 99999 is above 65535\n  no port: giving up\n  no port: done\nno port: error: loading no port: port is required\n  typo: giving up\n  typo: done\ntypo: error: loading typo: unknown key prot\n  junk: giving up\n  junk: done\njunk: error: loading junk: line 2: expected key=value\nport= => a number: no digits\nhost=h / port=1 => ok, port 1\n= => unknown key \"\"\nhost => syntax on line 1\nanswer 42\nsum before the bad cell: 10\n  last: done\nlast: ::1:22, 3 retries\n",
		},
		{
			file:    "target.dx",
			dir:     "../../examples",
			args:    []string{"2026", "2027"},
			wantOut: "# TARGET, the euro's settlement calendar, written by examples/target.dx\ncalendar TARGET\nweekend sat sun\ncovers 2026-01-01 2027-12-31\n2026-01-01 New Year's Day\n2026-04-03 Good Friday\n2026-04-06 Easter Monday\n2026-05-01 Labour Day\n2026-12-25 Christmas Day\n2026-12-26 Christmas Holiday\n2027-01-01 New Year's Day\n2027-03-26 Good Friday\n2027-03-29 Easter Monday\n2027-05-01 Labour Day\n2027-12-25 Christmas Day\n2027-12-26 Christmas Holiday\n# 12 holidays from 2026-01-01 to 2027-12-31\n",
		},
		{
			file:    "shapes.dx",
			dir:     "../../examples",
			wantOut: "norm 5.0\nscaled norm 10.0\nas a tuple (6.0, 8.0)\nsquares: total 11.25\nlargest: square of area 6.25\ncircle of area 3.14\nrect of area 6.00\nsquare rect of area 4.00\nnothing of area 0.00\nfigures: total 13.14\nthe largest figure is angular\ntriangle of area 6.00\nsquare: 9.00\ncircle: 12.57\ntriangle: 6.00\nall: total 27.57\nof no squares: total 0.00, no largest\n",
		},
		{
			file:    "md.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "<h1>md, a <em>small</em> converter</h1>\n<p>A paragraph that runs over two lines, with <code>a &lt; b</code> in code, <strong>strong <em>and nested</em> text</strong> and a <a href=\"https://example.org/?a=1&amp;b=2\">link</a>.</p>\n<h2>Lists</h2>\n<ul>\n<li>one</li>\n<li>two with <strong>weight</strong></li>\n<li>three</li>\n</ul>\n<ol>\n<li>first</li>\n<li>second</li>\n</ol>\n<blockquote>quoted &amp; escaped, on two lines</blockquote>\n<pre><code class=\"language-dx\">fn main() { print(&quot;&lt;hi&gt;&quot;) }\n</code></pre>\n<hr>\n<p>*Escaped* stars stay, as does one * alone and a [broken link(. ####### seven hashes is a paragraph</p>\n\n",
		},
		{
			file:    "maze.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "+--+--+--+--+--+--+--+--+--+--+--+--+\n|() ()|      () ()|      () ()|() ()|\n+--+  +--+--+  +  +--+--+  +  +  +  +\n|   () ()|() ()|() () () ()|()|()|()|\n+  +--+  +  +--+--+--+--+--+  +  +  +\n|     |()|() ()|           |()|()|()|\n+  +--+  +--+  +  +--+--+--+  +  +  +\n|  |() ()|() ()|           |()|()|()|\n+  +  +--+  +--+  +--+--+  +  +  +  +\n|   () () ()|           |   () ()|()|\n+--+--+--+--+--+--+--+--+--+--+--+--+\n\n12x5 seed 7: 37 steps, breadth-first says 37, A* took 50 of 60 cells\n+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+\n|()|         () () () () ()|         () () () ()|() ()|() () () ()|        |        |     |\n+  +--+--+--+  +--+--+--+  +--+--+  +  +--+--+  +  +  +  +--+--+  +--+  +  +--+  +  +--+  +\n|() () () ()|()      |   () () ()|  |() ()|  |() ()|()|() ()|  |()|     |        |  |     |\n+--+--+--+  +  +--+  +--+--+--+  +--+--+  +  +--+--+  +--+  +  +  +  +--+--+--+--+  +  +  +\n|        |() ()   |        |   () ()|() ()|        |() () ()|() ()|  |           |        |\n+  +--+  +--+--+  +  +--+  +--+--+  +  +--+  +--+  +--+--+--+  +--+  +--+--+  +--+--+--+  +\n|  |           |  |     |     |() ()|() ()|  |  |() () () () ()|     |     |  |        |  |\n+  +--+--+--+  +  +--+--+  +  +  +--+  +  +  +  +  +--+--+--+--+  +  +  +  +  +  +--+  +  +\n|  |     |     |     |        |() ()|  |()|      () () () () ()|  |  |  |  |     |     |  |\n+  +  +  +  +--+--+  +  +--+--+--+  +--+  +--+  +--+--+--+--+  +  +--+  +  +--+  +  +--+  +\n|  |  |  |     |     |  |        |() ()|()|  |        |   () ()|        |     |  |        |\n+  +  +  +--+--+  +--+  +  +  +--+--+  +  +  +  +--+  +  +  +--+--+  +  +  +  +  +  +--+--+\n|  |  |        |  |     |  |        |() ()|     |  |     |() () ()|  |() ()   |  |  |     |\n+  +  +--+--+  +  +  +--+--+  +--+  +--+--+  +--+  +--+--+  +--+  +--+  +  +--+  +  +  +  +\n|  |  |     |     |  |     |     |        |     |     |        |() () ()|()   |  |     |  |\n+  +  +--+  +--+--+  +  +  +--+  +  +--+--+--+  +  +  +  +--+  +  +  +--+  +--+  +--+--+  +\n|  |     |              |  |     |           |     |  |  |     |     |   () () () () () ()|\n+  +--+  +--+--+--+--+--+  +  +--+--+--+--+  +--+--+  +--+  +--+--+--+  +--+--+--+  +--+  +\n|                          |              |                 |                       |   ()|\n+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+--+\n\n30x10 seed 2026: 82 steps, breadth-first says 82, A* took 181 of 300 cells\n+--+\n|()|\n+--+\n\n1x1 seed 1: 0 steps, breadth-first says 0, A* took 1 of 1 cells\n",
		},
		{
			file:    "bytelit.dx",
			wantOut: "lower space lower space zero other backslash \n2 120 120 true true true 66 1\ntrue false 233 97 122\n",
		},
		{
			// One body generic over a ring or a field, over the
			// built-in numbers, bigint.Int and a rational.
			file:    "rings.dx",
			wantOut: "123 5.25 99999999999999999999\n4 -0.25 -2 15\n0 1 1 2\n1 3\n-4 9/2\n",
		},
		{
			file:      "rings.dx",
			args:      []string{"trap"},
			wantOut:   "123 5.25 99999999999999999999\n4 -0.25 -2 15\n0 1 1 2\n1 3\n-4 9/2\n",
			wantExit:  -1,
			wantPanic: "integer overflow in *",
		},
		{
			// x ** y on integers, floats and a type with pow.
			file:    "powop.dx",
			wantOut: "1024 -27 -27 18 36 -8 -8\n243 true 1 true\ntrue true true 3\n2.25 1024\n1 4 true\nbase\nexponent\n32\n",
		},
		{
			file:      "powop.dx",
			args:      []string{"trap"},
			wantExit:  -1,
			wantPanic: "integer overflow in pow",
		},
		{
			// The named integer powers at every width's boundary, the
			// compiler's values against the run time's.
			file:    "powers.dx",
			wantOut: "i8 -128 -128 127 -128 0 64\ni16 -32768 -32768 32767 -32768 0 16384\ni32 -2147483648 -2147483648 2147483647 -2147483648 0 1073741824\ni64 -9223372036854775808 -9223372036854775808 9223372036854775807 -9223372036854775808 0 4611686018427387904\nint -9223372036854775808 -9223372036854775808 9223372036854775807 0\noffset -9223372036854775808 9223372036854775807 0\ni128 true true true true true\nu8 128 243 0 217 255 0\nu16 32768 0 65535 0 65025\nu32 2147483648 0 4294967295 0 4294836225\nu64 9223372036854775808 10000000000000000000 0 18446744073709551615 0\nuint 9223372036854775808 18446744073709551615 size 4611686018427387904 0\nu128 true 0 true true\n1 0 -1 1 12297829382473034411 -6148914691236517205 1 -128\ntrue true true -420491770248316829 12297829382473034411\n",
		},
		{
			file:      "powers.dx",
			args:      []string{"i8"},
			wantOut:   "i8\n",
			wantExit:  -1,
			wantPanic: "integer overflow in pow",
		},
		{
			file:      "powers.dx",
			args:      []string{"i16"},
			wantOut:   "i16\n",
			wantExit:  -1,
			wantPanic: "integer overflow in pow",
		},
		{
			file:      "powers.dx",
			args:      []string{"i32"},
			wantOut:   "i32\n",
			wantExit:  -1,
			wantPanic: "integer overflow in pow",
		},
		{
			file:      "powers.dx",
			args:      []string{"i64"},
			wantOut:   "i64\n",
			wantExit:  -1,
			wantPanic: "integer overflow in pow",
		},
		{
			file:      "powers.dx",
			args:      []string{"int"},
			wantOut:   "int\n",
			wantExit:  -1,
			wantPanic: "integer overflow in pow",
		},
		{
			file:      "powers.dx",
			args:      []string{"i128"},
			wantOut:   "i128\n",
			wantExit:  -1,
			wantPanic: "integer overflow in pow",
		},
		{
			file:      "powers.dx",
			args:      []string{"u8"},
			wantOut:   "u8\n",
			wantExit:  -1,
			wantPanic: "integer overflow in pow",
		},
		{
			file:      "powers.dx",
			args:      []string{"u16"},
			wantOut:   "u16\n",
			wantExit:  -1,
			wantPanic: "integer overflow in pow",
		},
		{
			file:      "powers.dx",
			args:      []string{"u32"},
			wantOut:   "u32\n",
			wantExit:  -1,
			wantPanic: "integer overflow in pow",
		},
		{
			file:      "powers.dx",
			args:      []string{"u64"},
			wantOut:   "u64\n",
			wantExit:  -1,
			wantPanic: "integer overflow in pow",
		},
		{
			file:      "powers.dx",
			args:      []string{"size"},
			wantOut:   "size\n",
			wantExit:  -1,
			wantPanic: "integer overflow in pow",
		},
		{
			file:      "powers.dx",
			args:      []string{"u128"},
			wantOut:   "u128\n",
			wantExit:  -1,
			wantPanic: "integer overflow in pow",
		},
		{
			file:    "intops.dx",
			wantOut: "4 254 36 56 -44\n1 2147483647 0 -9223372036854775808\n255 0 255 3\n-128 127 -128 127 -128 127 -12\n9223372036854775807 -9223372036854775808 0\nnone 42 none none -20\n7 7806831264735756412 9396908728118811419\ntrue true true\n0\n",
		},
		{
			file:    "ordinals.dx",
			wantOut: "1 3 2 1 2\ncount 4 2\n0 halt 0\n1 add 1\n2 sub 2\n3 jump 3\n7\nnone\nnone\nnone\njump\nnone\nhalt\nadd\nnone\nround trip jump\n",
		},
		{
			file:    "hashbound.dx",
			wantOut: "seven 1 2 1\n3 1 0\n2 0\n3 true false true\n",
		},
		{
			file:    "namedtypes.dx",
			wantOut: "1 2 3 one=1 one 3:three zero\n2 two 3 three\n10 26 1 2 8 true false\nhi! n3 true true 2\n5\n42 2\nfive=5\nsix=6\nempty\nseven=7 36 held! 8 5 2\nk! four=4\n8 eight\ntrue true 1 0\ntrue true\n",
		},
		{
			file:    "slicearg.dx",
			wantOut: "6 9 4 4 8 5\n6 255 15 made-fresh x1z\n3 2 2 2 609 115\ngrace 1 ada,grace,alan\n15 3\n",
		},
		{
			file:    "litjoin.dx",
			wantOut: "7 8 3 4 11 0 3 255\n1 2\ntrue false false true true false\ntrue false 7 six long s\n16 4 10\n",
		},
		{
			file:      "minlit.dx",
			wantOut:   "-2147483648 -128 -2147483648\n-9223372036854775808 -9223372036854775808 -32768 -5\n",
			wantExit:  -1,
			wantPanic: "integer overflow in -",
		},
		{
			file:    "tuplematch.dx",
			wantOut: "same | abc != abd | left failed | right failed: gone | held one two | mixed\n6 0\nmine and one\nstill mine\nend\ndrop mine\ndrop two\ndrop one\n",
		},
		{
			file:      "panicflags.dx",
			wantOut:   "65280\n",
			wantExit:  -1,
			wantPanic: "integer overflow in *",
		},
		{
			file:    "letborrow.dx",
			wantOut: "1\n1\n1\n",
		},
		{
			// What Python's integers, decimal module and unicodedata print
			// for the same computations.
			file: "bignum.dx",
			wantOut: "40! = 815915283247897734345611269596115894272000000000\n" +
				"2^127-1 = 170141183460469231731687303715884105727 prime true bits 127\n" +
				"3^(40!) mod (10^30+57) = 825719847485020843931675481188\n" +
				"floor -124999998873437499902 412808652 trunc -124999998873437499901 -574845669 euclid -124999998873437499902 412808652\n" +
				"gcd 1000 sqrt 903280290523322408635610 hex -18ee90ff6c373e0ee4e3f0ad2 and 62766\n" +
				"order true true 1\n" +
				"0.3 59.97 8.57\n" +
				"2.68 2.67 2.67500 -3 2.675E+0\n" +
				"decimal: division by zero; decimal: the result needs more than 38 digits; true\n" +
				"29 28 40 14 17 false\n" +
				"0041 006D 00E9 006C 0069 0065 0020 1F1EB 1F1F7 0020 D55C AE00 0020 FB01 006E\n" +
				"0041 006D 0065 0301 006C 0069 0065 0020 1F1EB 1F1F7 0020 1112 1161 11AB 1100 1173 11AF 0020 0066 0069 006E\n" +
				"strasse σασ true Sc Hangul\n",
		},
		{
			file:    "usercmp.dx",
			wantOut: "true false true true\n1.0 one\n2.0 two\n3.1\n",
		},
		{
			file:    "localmut.dx",
			wantOut: "2 1\n",
		},
		{
			file:    "listeq.dx",
			wantOut: "true\ntrue\n",
		},
		{
			file:    "fmtpad.dx",
			wantOut: "[    #7] [#7    ]\n",
		},
		{
			file:    "structpat.dx",
			wantOut: "drop ann\n3: ann arrives\n4: 7 leaves\nat the start | a departure at 5 | number 5\ndrop bob\ndone!\nnot nine\n",
		},
		{
			file:    "placeborrow.dx",
			wantOut: "kept 4 7 13 1\nkept 2 2\nslow 1\ndrop other1\npayload job1 other2\ndrop job1\nsibling other2\nelement item0 11\ndrop other2\nreborrow field1 1\njoined other3\ndrop job2\njoined field1\ndrop other3\ndrop field1\ntogether left4 right4\ndrop left4\npair job2 item1\ndrop other5\nfields right4 2\nloop item0\nloop item1\nloops 4 5\ncount 2115 log 5\ndrop job2\ndrop other6\ndrop right4\ndrop item0\ndrop item1\ndrop item2\ndrop item3\n",
		},
		{
			file:    "branchborrow.dx",
			wantOut: "a\ndrop fresh\nfresh\na\ndrop a\na 3 16\nend\n",
		},
		{
			file:    "ifborrow.dx",
			wantOut: "1\n1\n",
		},
		{
			file:    "letifborrow.dx",
			wantOut: "zero\none\nend\ndrop zero\ndrop one\n",
		},
		{
			file:    "fieldofcall.dx",
			wantOut: "num 7\n",
		},
		{
			file:    "orreturn.dx",
			wantOut: "x?\n",
		},
		{
			file:    "orblock.dx",
			wantOut: "[1]\nbad json\n42\nnot a number, and this message allocates: x\n-1\nskip x\n3\nstop at y\n3\n",
		},
		{
			file:    "itertemp.dx",
			wantOut: "li|r0|1\nfrob|r0\nhalt\n",
		},
		{
			file:    "iflettemp.dx",
			wantOut: "short\nlong\nother\nshort\nnone\n",
		},
		{
			file:    "yieldowned.dx",
			wantOut: "drop extra-1\ngot body-1\ngot negative -1\ntext-2\nno page\ntitle-3\nuntitled--3\nwhole 4 body-4\nthree-4\n2\nmade block-4\ndrop block-4\ndrop body-4\ndrop extra-4\ndrop negative -1\ndrop body-1\n",
		},
		{
			file:    "handleborrow.dx",
			wantOut: "in scope: noisy-1 item-1 0\nlabel: noisy-1\ndrop noisy-1\ndrop noisy-2\nnoisy-2 1 noisy-3\ndrop noisy-5\nnoisy-4 noisy-6 7 7\nnode-3\nsecond\nnoisy-8 1\nnoisy-9 1\n2\ndrop noisy-8\ndrop noisy-9\nend\ndrop noisy-4\ndrop noisy-6\ndrop noisy-3\n",
		},
		{
			file:    "sliceview.dx",
			wantOut: "42 35 2 5\n3 405\n2 99 99\n21 n21 3\n120\n2 4\nhello replaced\n",
		},
		{
			file:      "ordertraps.dx",
			wantOut:   "14\ncall\n31\nfirst\n62\n-5\ntrue\nboth trap\n",
			wantExit:  -1,
			wantPanic: "index out of range",
		},
		{
			file:    "evalorder.dx",
			wantOut: "binary\n  l\n  r\n3\n  a\n  b\n  c\n-1\n  l\n  r\ntrue\n  l\n  m\n  r\n<l><m><r>\n  l\n  r\nfalse\n12\n42\n166\nfalse\ntrue\n127\ncall arguments\n  a\n  b\n  c\n123\n6881\n  c\n  a\n  b\n123\n  recv\n  arg\n10\nliterals\n  a\n  b\n  c\n123\n71 81 81\n  a\n  b\n  c\n123\n81 91 91\n  c\n  a\n  b\n123\n91 101 101\n101 111\ninterpolation\n  a\n  b\n  c\n1 2 3\n111 121 121\nindex\n  i\n  j\n15\n4\n7\n11\n  row\n  col\n3\nconditions\nthen\n  a\n  b\neq\n  else\n2\n  c1\n151 161\n  a\n  b\n12\nranges and slices\n  lo\n  hi\n0\n1\n  from\n  to\n2\nassignment\n  value\n  target\n5\n2 6\n332\n20\n684\n  cv\n  ct\n7\nor and short circuit\n  a\n  c\nfalse true\n  k\n  fallback\n-1\na change before a read, and reads that are copies\ntrue\nrefilled-2 refilled-1 1\ntrue\ntrue\nfalse\nnested\n  a\n  b\n  c\n  d\n  e\n  f\n3760\n",
		},
		{
			file:    "mixedreach.dx",
			wantOut: "made-3-0\nmade-4-0\n3 p5 made-3-1 made-2-1\nmade-2-0\nmade-2-0\n2 p2 made-2-1 made-2-0\n",
		},
		{
			file:    "ifletelse.dx",
			wantOut: "made-3\nouter\nfirst made-1 outer-q-2\nsecond outer-p-0 made-2\nneither outer-p-0 outer-q-0\n4 108\nstatement-1\n",
		},
		{
			file:    "patconst.dx",
			wantOut: "halt jump op 9 3\ngreeted\njump x\nbound 5\nbig\n",
		},
		{
			file:    "shortcircuit.dx",
			wantOut: "kept string 0\nanother one 0\nkept string 1\nanother one 1\nkept string 2\nanother one 2\nkept string 3\nanother one 3\n",
		},
		{
			file:    "selectreturn.dx",
			wantOut: "true\n",
		},
		{
			file:    "stdmore.dx",
			wantOut: "1.5 -1.5 99 0\n600\nusage: demo [flags] [arguments]\nabout\nflags:\n  --desc, -d                largest first\n  --help, -h                this text\n\n",
		},
		{
			file:    "calc.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "> 1 + 2 * 3\n7\n> (1 + 2) * 3\n9\n> 2 ^ 3 ^ 2\n512\n> -2 ^ 2\n-4\n> 2 * -3\n-6\n> 10 - 4 - 3\n3\n> 7 % 3 + -7 % 3\n3\n> 1 / 3\n0.3333333333\n> x = 3 * (2 + 1)\nx = 9\n> y = x ^ 0.5 + 1e2\ny = 103\n> x < y\n1\n> x >= y == 0\n1\n> 1.5e3 / 4\n375\n> sqrt(2) * sqrt(2) == 2\n0\n> max(min(x, 4), abs(-2.5))\n4\n> f(a, b) = a * b + 1\nf(a, b) defined\n> f(x, 2)\n19\n> hyp(a, b) = sqrt(a ^ 2 + b ^ 2)\nhyp(a, b) defined\n> hyp(3, 4) + f(1, 1)\n7\n> zero() = 0\nzero() defined\n> zero() + 1\n1\n> x = x + 1\nx = 10\n> g(x) = x * 2\ng(x) defined\n> g(5) + x\n20\n> 1 +\n     ^\nerror at column 4: found the end of the line where a value was expected\n> 2 * (3 + 4\n            ^\nerror at column 11: found the end of the line where ) was expected\n> 3 $ 4\n    ^\nerror at column 3: unexpected character 0x24\n> 1.2.3 + 1\n  ^\nerror at column 1: found 1.2.3 where a number was expected\n> nope + 1\n  ^\nerror at column 1: nope has no value\n> nope(1)\n  ^\nerror at column 1: there is no function nope\n> f(1)\n  ^\nerror at column 1: f takes 2 arguments, not 1\n> sqrt(1, 2)\n  ^\nerror at column 1: sqrt takes 1 argument, not 2\n> 1 / (x - x)\n    ^\nerror at column 3: division by zero\n> 5 % 0\n    ^\nerror at column 3: division by zero\n> 1 2\n    ^\nerror at column 3: found 2 where an operator was expected\n> f(1,, 2)\n      ^\nerror at column 5: found , where a value was expected\n> ()\n   ^\nerror at column 2: found ) where a value was expected\n> loop(n) = loop(n + 1)\nloop(n) defined\n> loop(0)\n            ^\nerror at column 11: loop calls itself without end\n> x != 2\n    ^\nerror at column 3: unexpected character 0x21\n> f(a, = 3\n       ^\nerror at column 6: found = where a value was expected\n> f(a, 2) = a\n          ^\nerror at column 9: only a name or a function of names can stand before =\n> 3 = x\n    ^\nerror at column 3: only a name or a function of names can stand before =\n> x = 1 = 2\n        ^\nerror at column 7: found = where an operator was expected\n> x\n10\n",
		},
		{
			file:    "csv.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "$ csv\nname      role           age  city           note\n--------  -------------  ---  -------------  -----------------\nAda       engineer        36  London         wrote \"the\" notes\nGrace     admiral         85  Arlington, VA\nLinus     engineer        54  Portland       two\\nlines\nMargaret  engineer         9  Boston\n\u00c9mile     mathematician       Paris\nKen       engineer        81  Berkeley       unix\n(6 rows)\n$ csv --sort age\nname      role           age  city           note\n--------  -------------  ---  -------------  -----------------\n\u00c9mile     mathematician       Paris\nMargaret  engineer         9  Boston\nAda       engineer        36  London         wrote \"the\" notes\nLinus     engineer        54  Portland       two\\nlines\nKen       engineer        81  Berkeley       unix\nGrace     admiral         85  Arlington, VA\n(6 rows)\n$ csv --sort age --desc --select name,age\nname      age\n--------  ---\nGrace      85\nKen        81\nLinus      54\nAda        36\nMargaret    9\n\u00c9mile\n(6 rows)\n$ csv --sort name --select name,city\nname      city\n--------  -------------\nAda       London\nGrace     Arlington, VA\nKen       Berkeley\nLinus     Portland\nMargaret  Boston\n\u00c9mile     Paris\n(6 rows)\n$ csv --where role=engineer --sort city --select city,name\ncity      name\n--------  --------\nBerkeley  Ken\nBoston    Margaret\nLondon    Ada\nPortland  Linus\n(4 rows)\n$ csv --where age=9.0\nname      role      age  city    note\n--------  --------  ---  ------  ----\nMargaret  engineer    9  Boston\n(1 row)\n$ csv --count-by role\nrole           count\n-------------  -----\nengineer           4\nadmiral            1\nmathematician      1\n(3 rows)\n$ csv --count-by role --sort count --desc\nrole           count\n-------------  -----\nengineer           4\nadmiral            1\nmathematician      1\n(3 rows)\n$ csv --where city=Paris --select note,name\nnote  name\n----  -----\n      \u00c9mile\n(1 row)\n$ csv --where name=Nobody\nname  role  age  city  note\n----  ----  ---  ----  ----\n(0 rows)\n$ csv --select name,rank\ncsv: there is no column rank\n$ csv --where role\ncsv: --where wants col=value, not role\n$ csv --sort\ncsv: flag --sort needs a value\n$ csv --limit 3\ncsv: unknown flag --limit\n$ csv < [a,b\\n1,\"open\\n2,3\\n]\ncsv: line 2: a quoted field is never closed\n$ csv < [a,b\\n1,x\"y\\n]\ncsv: line 2: a quote inside a field that is not quoted\n$ csv < [a,b\\n\"x\"y,2\\n]\ncsv: line 2: text after a closing quote\n$ csv < [a,b\\n1,2\\n3\\n4,5\\n]\ncsv: record 3: the field count is 1, the header's is 2\n$ csv < []\ncsv: no header line\n$ csv < [a,b\\r\\n\"1\"\"\",\"\"\"2\"\\r\\n]\na   b\n--  --\n1\"  \"2\n(1 row)\n",
		},
		{
			// A language from a grammar: std/peg parses it, decode makes
			// its AST, and the grammar is compiled at build time.
			file:    "mini.dx",
			dir:     "../../examples",
			wantOut: "2\n3\n5\n7\n11\n13\n17\n19\n23\n29\nprimes: 10\n5 9 -4 2\ntrue false\nfew enough\n$ print 1 +;\npeg: 1:10: expected [ \\t\\n], '#', [0-9], 'true', 'false', '\\'', [a-z_], '-', '!' or '(', found \";\"\n$ let x = 1; let x = 2;\nmini: x is defined twice; assign it with x = ...;\n$ print y;\nmini: y is not defined; define it with let y = ...;\n$ print 1 + true;\nmini: + wants an int, not a bool\n$ let i = 0; while true { i = i + 1; }\nmini: the program ran out of steps\n$ print 1 / (2 - 2);\nmini: / by zero\n",
		},
		{
			file:    "tpl.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "Hello, Ada! Welcome to DEOX.\nYou are an admin (3 letters, first language en).\nOrder 7 (paid):\n  - 2 x tea for Ada\n  - 1 x cup for Ada\n  2 lines\nOrder 8:\n  nothing in it\nTotal: 41.5, raw: [\"en\",\"fr\"]\nA lone { and a } stay.\ntpl: line 2: {{ is never closed\ntpl: line 1: this if has no {% end %}\ntpl: line 2: {% end %} closes nothing\ntpl: line 1: {% else %} closes nothing\ntpl: line 2: {% else %} closes nothing\ntpl: line 1: cannot read the tag {% while x %}\ntpl: line 1: cannot read the tag {% for x of orders %}\ntpl: line 3: the data has no user.nme\ntpl: line 1: there is no filter shout\ntpl: line 1: user is not a list\ntpl: line 1: the data has no missing\ntpl: line 1: the data has no orders.5.id\ntpl: json: expected a string key at byte 8\n",
		},
		{
			file:    "chat.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "== alice\n  HELLO guest2\n  OK you are alice\n  JOIN lobby alice\n  OK joined lobby\n  JOIN lobby bob\n  PART lobby guest99 (too slow)\n  MSG lobby alice hello bob\n  OK\n  MSG lobby bob hi alice, how are you?\n  JOIN lobby carol\n  JOIN dev alice\n  OK joined dev\n  MSG dev alice only carol sees this\n  OK\n  NICK bob robert\n  NICK carol caz\n  PART lobby robert\n  MSG lobby caz bob left\n  BYE\n  (closed)\n== bob\n  HELLO guest1\n  OK you are bob\n  JOIN lobby bob\n  OK joined lobby\n  PART lobby guest99 (too slow)\n  MSG lobby alice hello bob\n  MSG lobby bob hi alice, how are you?\n  OK\n  JOIN lobby carol\n  ERR nick alice is taken\n  NICK bob robert\n  OK you are robert\n  NICK carol caz\n  PART lobby robert\n  OK left lobby\n  ERR not in lobby\n  BYE\n  (closed)\n== carol\n  HELLO guest3\n  OK you are carol\n  ERR not in lobby\n  JOIN lobby carol\n  OK joined lobby\n  JOIN dev carol\n  OK joined dev\n  JOIN dev alice\n  MSG dev alice only carol sees this\n  NICK bob robert\n  NICK carol caz\n  OK you are caz\n  ERR a nick is 1 to 16 letters, digits, - or _\n  PART lobby robert\n  ERR unknown command FROB\n  ERR SAY needs a room and some text\n  MSG lobby caz bob left\n  OK\n  PART dev alice\n  PART lobby alice\n  PART dev caz\n  OK left dev\n  (closed)\nslow member: 4 lines queued, then dropped: true\nafter shutdown: every task stopped\n",
		},
		{
			file:    "pipe.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "full run: complete, 2262 primes in 20000\n  ending in 1: 563\n  ending in 2: 1\n  ending in 3: 569\n  ending in 5: 1\n  ending in 7: 569\n  ending in 9: 559\n  stages: generated 20000, tested 20000, merged 20000, counted 20000; drained: true\n  one worker agrees: true\ncancelled run: cancelled\n  stopped early: true; drained: true\n  no stage ran ahead of the one before it: true\nrun past its deadline: deadline exceeded\n  stopped early: true; drained: true\nrun with a bad line: failed: not a number: \"25oo\"\n  stopped early: true; drained: true\n  the caller's context is untouched: true\n",
		},
		{
			file:    "fetch.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "URL                         RESULT                                           TRIES\nftp://files.invalid/readme  invalid: http: unsupported scheme ftp            1\nhttp://                     invalid: http: malformed request without a host  1\nhttp://site/fast/a          200 OK                                           1\nhttp://site/fast/b          200 OK                                           1\nhttp://site/fast/c          200 OK                                           1\nhttp://site/fast/d          200 OK                                           1\nhttp://site/flaky           200 OK                                           3\nhttp://site/missing         404 Not Found                                    1\nhttp://site/slow            timeout                                          3\n5 of 9 ok\nall ok: false\n3 at a time: never more than 3 in flight: true, /flaky was asked 3 times\n1 at a time: the same table: true, most in flight: 1\n/flaky with 2 tries: 503 Service Unavailable after 2\n",
		},
		{
			file:    "lru.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "three entries: 5 hits, 2 misses, 2 evictions, 3 entries\nno bound:      7 hits, 0 misses, 0 evictions, 5 entries\nnewest first:  a e c; a is 10, b is gone\nboxes alive: 3\nboxes alive after the cache is dropped: 0\ncollatz below 300: longest 127 steps, through 27 in 111; the memo holds 64 after 5561 evictions\nte*: tea team teapot ten tent\ni*:  i in inn\nx*:  0 words; all: 9 words in 14 nodes\ntent is 5, te is -1, tents is -1\nfilter: 200 of 200 members found, 24 of 2000 strangers mistaken for one\n",
		},
		{
			file:    "sim.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "09:01:19  customer 1 arrives, till 1 is free\n09:01:19  till 1 starts on customer 1: 25 items, 2m3s\n09:02:23  customer 2 arrives, till 2 is free\n09:02:23  till 2 starts on customer 2: 6 items, 1m1s\n09:02:48  customer 3 arrives, waits at till 1 behind 0\n09:03:22  customer 1 pays 181.39 at till 1 and leaves\n09:03:22  till 1 starts on customer 3: 8 items, 1m8s\n09:03:24  customer 2 pays 47.38 at till 2 and leaves\n09:04:06  customer 4 arrives, till 2 is free\n09:04:06  till 2 starts on customer 4: 19 items, 1m50s\n09:04:30  customer 3 pays 55.90 at till 1 and leaves\n09:05:00  customer 5 arrives, till 1 is free\n09:05:00  till 1 starts on customer 5: 18 items, 1m43s\n09:05:42  customer 6 arrives, waits at till 1 behind 0\n09:05:56  customer 4 pays 131.48 at till 2 and leaves\n09:06:43  customer 5 pays 107.71 at till 1 and leaves\n09:06:43  till 1 starts on customer 6: 4 items, 37s\n09:06:52  customer 7 arrives, till 2 is free\n09:06:52  till 2 starts on customer 7: 9 items, 1m16s\n09:06:57  customer 8 arrives, waits at till 1 behind 0\n09:07:20  customer 6 pays 27.54 at till 1 and leaves\n09:07:20  till 1 starts on customer 8: 1 items, 43s\n09:08:03  customer 8 pays 1.27 at till 1 and leaves\n09:08:08  customer 7 pays 49.81 at till 2 and leaves\n2 tills, 8 customers about 40s apart, seed 7\n  doors opened 2026-11-19T09:00:00Z, last customer left at 09:08:08 after 8m8s\n  till 1: served   5, busy  76%, longest line 1, took 373.81\n  till 2: served   3, busy  50%, longest line 0, took 228.67\n  takings 602.48\n  waited: 3 of 8; mean 14.8s, median 0ns, nine in ten under 1m1s, longest 1m1s\n  no wait       5 ########################################\n  up to 30s     1 ########\n  up to 1m      1 ########\n  up to 2m      1 ########\n  up to 5m      0 \n  up to 10m     0 \n  over 10m      0 \n\n4 tills, 500 customers about 25s apart, seed 2026\n  doors opened 2026-11-19T09:00:00Z, last customer left at 12:35:44 after 3h35m44s\n  till 1: served 135, busy  97%, longest line 3, took 16375.02\n  till 2: served 129, busy  91%, longest line 3, took 15048.52\n  till 3: served 122, busy  88%, longest line 3, took 15002.71\n  till 4: served 114, busy  81%, longest line 3, took 13745.72\n  takings 60171.97\n  waited: 310 of 500; mean 1m9s, median 36s, nine in ten under 3m27s, longest 5m45s\n  no wait     190 ########################################\n  up to 30s    56 ############\n  up to 1m     45 ##########\n  up to 2m     94 ####################\n  up to 5m    109 #######################\n  up to 10m     6 ##\n  over 10m      0 \n\n3 tills, 500 customers about 25s apart, seed 2026\n  doors opened 2026-11-19T09:00:00Z, last customer left at 13:19:50 after 4h19m50s\n  till 1: served 167, busy  97%, longest line 30, took 19341.05\n  till 2: served 169, busy  99%, longest line 29, took 20348.07\n  till 3: served 164, busy  98%, longest line 29, took 20586.05\n  takings 60275.17\n  waited: 494 of 500; mean 23m58s, median 23m7s, nine in ten under 40m26s, longest 48m12s\n  no wait       6 #\n  up to 30s     3 #\n  up to 1m      1 #\n  up to 2m      8 #\n  up to 5m     13 ##\n  up to 10m    31 ###\n  over 10m    438 ########################################\n",
		},
		{
			file:    "big.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "100! = 93326215443944152681699238856266700490715968264381621468592963895217599993229915608941463976156518286253697920827223758251185210916864000000000000000000000000\nfib(300) = 222232244629420445529739893461909967206666939096499764990979600\n2^512 = 13407807929942597099574024998205846127479365820592393377723561443721764030073546976801874298166903427690031858186486050853753882811946569946433649006084096\ne = 2.718281828459045235360287471352662497757247093699959574966967\npi = 3.141592653589793238462643383279502884197169399375105820974944\na = 123456789012345678901234567890123456789\na + b = 123456789999999999999999999999999999999\na * b = 121932631137021795226185032733744855963362292333223746380111126352690\na / 1000003 = 123456418643089749631985671933107 remainder 657468\n(a + b) - b == a: ok\nb - a is refused: ok\na - a == 0: ok\na * b == b * a: ok\n(a + b) * c == a * c + b * c: ok\n(a * c) / c == a: ok\nq * 1000003 + r == a: ok\nparse(format(a * b)) == a * b: ok\ncarry runs to the top: ok\nborrow runs to the top: ok\n30! == 2^26 * 3^14 * 5^7 * 7^4 * 11^2 * 13^2 * 17 * 19 * 23 * 29: ok\nfib(90) + fib(91) == fib(92): ok\nnot a number: ok\n",
		},
		{
			file:    "tar.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "archive: 13824 bytes, 27 blocks\n0755        0 src/\n0644      768 src/bytes.bin\n0777        0 src/dangling -> nowhere\n0600        0 src/empty\n0777        0 src/greeting -> hello.txt\n0644       11 src/hello.txt\n0755        0 src/long-directory-name/\n0755        0 src/long-directory-name/long-directory-name/\n0755        0 src/long-directory-name/long-directory-name/long-directory-name/\n0755        0 src/long-directory-name/long-directory-name/long-directory-name/long-directory-name/\n0755        0 src/long-directory-name/long-directory-name/long-directory-name/long-directory-name/long-directory-name/\n0755        0 src/long-directory-name/long-directory-name/long-directory-name/long-directory-name/long-directory-name/long-directory-name/\n0644        5 src/long-directory-name/long-directory-name/long-directory-name/long-directory-name/long-directory-name/long-directory-name/a-file-whose-full-name-needs-the-prefix-field\n0777        0 src/shortcut -> sub/deep\n0755        0 src/sub/\n0755        0 src/sub/deep/\n0644      512 src/sub/deep/block\n0750       19 src/sub/run.sh\n0777        0 src/sub/up -> ../empty\nextracted 19 members\nextracted tree matches: true\na time restored: true, to 2023: true\na link restored: greeting -> hello.txt, 11 bytes through it\na.tar.gz: gzip, smaller: true, extracted 19 members, tree matches: true\na.tgz: gzip, smaller: true, extracted 19 members, tree matches: true\na.tar.zst: zstd, smaller: true, extracted 19 members, tree matches: true\nrenamed.bin: 19 members listed\nflipped bit: rejected: tar: bad header at byte 512: the checksum does not match\ncut short: rejected: tar: the archive ends early, at byte 12700\nnot an archive: rejected: tar: bad header at byte 0: the checksum is not an octal number\na compressed archive cut short: rejected: tar: zstd: the data ends early, at byte 472, inside frame 1\n../escaped: extracted 0 members, refused 1: ../escaped: a .. element in the name\n/tmp/deox-tar-absolute: extracted 0 members, refused 1: /tmp/deox-tar-absolute: an absolute name\nok/../../escaped: extracted 0 members, refused 1: ok/../../escaped: a .. element in the name\ndoor -> ../beside: extracted 1 members, refused 1: door/deox-tar-through: the path leads through the symbolic link door\ndoor -> /tmp: extracted 1 members, refused 1: door/deox-tar-through: the path leads through the symbolic link door\nok/door -> ../../beside: extracted 1 members, refused 1: ok/door/deox-tar-through: the path leads through the symbolic link ok/door\ndoor -> ../beside, then door/: extracted 1 members, refused 1: door/: a symbolic link is in the place of the directory\ndoor -> ../beside/victim, then door: extracted 2 members; door is a file: true; victim intact\nanything escaped: false\n",
		},
		{
			file:    "asm.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "0000  01 00 00 00  li r0, 0\n0001  01 10 00 01  li r1, 1\n0002  01 20 00 64  li r2, 100\n0003  04 01 00 00  add r0, r1\n0004  02 10 00 01  addi r1, 1\n0005  08 21 00 00  cmp r2, r1\n0006  0c 00 00 03  jge 3\n0007  13 00 00 00  print r0\n0008  00 00 00 00  halt\n\nsum: 5050 [halted after 405 steps]\nfactorial: 3628800 1932053504 [halted after 227 steps]\nsieve: 2 3 5 7 11 13 17 19 23 29 31 37 41 43 47 53 59 61 67 71 73 79 83 89 97 [halted after 1328 steps]\nwrap: 4294967295 1 [halted after 7 steps]\nli r0, 1 / frob r0 / halt => assembly error: line 2: unknown instruction frob\nli r0, 1 /  / ; a comment / jmp nowhere => assembly error: line 4: undefined label nowhere\nli r8, 1 => assembly error: line 1: expected a register r0..r7, found r8\nli r0, 70000 => assembly error: line 1: immediate 70000 does not fit in 16 bits\na: halt / a: halt => assembly error: line 2: label a defined twice\nadd r0 => assembly error: line 1: add takes 2 operands\njmp 9 => assembly error: line 1: target 9 is outside the program\nli r0, 7 / li r1, 0 / print r0 / div r0, r1 / halt => 7 [vm error at 0003: division by zero]\nspin: addi r0, 1 / jmp spin =>  [vm error at 0000: step limit of 1000 reached]\nli r0, 1 / ret =>  [vm error at 0001: stack underflow]\ndown: call down =>  [vm error at 0000: stack overflow]\nli r0, 5 / li r1, 1024 / store r0, r1 / halt =>  [vm error at 0002: address 1024 is outside memory]\nli r0, 1 / print r0 => 1 [vm error at 0002: ran off the end of the program]\nvm error at 0001: invalid opcode ff\n0000  01 00 00 2a  li r0, 42\n0001  ff 00 00 00  ?? invalid opcode ff\n\nvm error at 0000: invalid register in 90\n0000  12 90 00 00  ?? invalid register in 90\n\n",
		},
		{
			file:    "gz.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "crc32 and adler32 of 123456789: cbf43926 091e01de\ngzip of hello: 1f8b08000000000002ffcb48cdc9c9070086a6103605000000\nzlib of hello: 789ccb48cdc9c90700062c0215\n\ninput              bytes  stored level 1 level 6 level 9    gzip  crc-32    exact\nempty                 0       5       2       2       2      20  00000000  true\none byte              1       6       3       3       3      21  d3d99e8b  true\nsame byte        100000  100010     115     115     115     133  1be2fa87  true\ntext             100006  100016   23386   18210   18071   18228  34aa7c30  true\nevery byte          256     261     261     261     261     279  29058c73  true\nnoise             50000   50005   50020   50020   50020   50038  0a7c3769  true\ntext and noise    43000   43005   13348    7892    7843    7910  4fec4888  true\npast the window  180006  180021  107291  100154  100008  100172  694ab563  true\n\nstreamed: 1000000 bytes -> 177101, name plain.txt, back the same: true\none shot at the same level: 176996 bytes\ntwo members: 1000020 bytes\nhalf a file: rejected: gzip: the file ends early, at byte 88550, inside member 1\n\na flipped bit in the data: rejected: gzip: the checksum does not match\na wrong checksum: rejected: gzip: the checksum does not match\na wrong length: rejected: gzip: the length does not match\ncut short: rejected: gzip: the file ends early, at byte 18208, inside member 1\ncut in the trailer: rejected: gzip: the file ends early, at byte 18225, inside member 1\nheader only: rejected: gzip: the file ends early, at byte 10, inside member 1\nwrong magic: rejected: gzip: not a gzip file\nanother method: rejected: gzip: an unknown compression method\na reserved block type: rejected: gzip: corrupt deflate stream: a block of the reserved type\njunk after the end: rejected: gzip: not a gzip file\nnothing: rejected: gzip: the file ends early, at byte 0, inside member 1\na bomb of 4892 bytes: rejected: gzip: the output passes the limit of 1000000 bytes\n",
		},
		{
			file:    "pack.dx",
			dir:     "../../examples",
			args:    []string{"selftest"},
			wantOut: "crc32 of 123456789: cbf43926\nempty               0 ->    272  crc 00000000  exact: true\none byte            1 ->    273  crc d3d99e8b  exact: true\nsame byte       10000 ->    331  crc 467ed497  exact: true\ntext             2200 ->    377  crc f4370429  exact: true\nevery byte        256 ->    530  crc 29058c73  exact: true\nnoise            4096 ->   4389  crc 8506bd36  exact: true\ntext and noise   7400 ->   3507  crc afd8de35  exact: true\na flipped bit in the stream: rejected: a literal run passes the end\na wrong checksum: rejected: the checksum does not match\ncut short: rejected: the bit stream ends early\nheader only: rejected: not a pack file\nwrong magic: rejected: not a pack file\ntoo many short codes: rejected: the code lengths describe no code\na longer original claimed: rejected: the length does not match\n",
		},
		{
			file: "rx.dx",
			dir:  "../../examples",
			args: []string{"selftest"},
			wantOut: "abc ~ xxabcxx: [2,5) \"abc\"\na.c ~ abc: [0,3) \"abc\"\na* ~ aaab: [0,3) \"aaa\"\na+b ~ caaab: [1,5) \"aaab\"\ncolou?r ~ the colour and the color: [4,10) \"colour\"\n^abc$ ~ abc: [0,3) \"abc\"\n^abc$ ~ abcd: no match\n" +
				"(a|b)+c ~ xababc: [1,6) \"ababc\" 1=\"b\"\n(\\d+)-(\\d+) ~ tel 123-4567 ok: [4,12) \"123-4567\" 1=\"123\" 2=\"4567\"\n[a-c]+ ~ zzabcabz: [2,7) \"abcab\"\n[^a-c]+ ~ abcxyzabc: [3,6) \"xyz\"\n\\w+@\\w+\\.com ~ mail bob@example.com now: [5,20) \"bob@example.com\"\n" +
				"(a*)(a*) ~ aaa: [0,3) \"aaa\" 1=\"aaa\" 2=\"\"\n(a|ab)(c|bcd)(d*) ~ abcd: [0,4) \"abcd\" 1=\"a\" 2=\"bcd\" 3=\"\"\nx(y)?z ~ xz: [0,2) \"xz\" 1=-\nx(y)?z ~ xyz: [0,3) \"xyz\" 1=\"y\"\n\\s+ ~ no  spaces: [2,4) \"  \"\na\\.b ~ a.b axb: [0,3) \"a.b\"\n(a+)+b ~ aaaaaaaaaaaaaaaaaaaaaaaaaaaaaac: no match\n ~ anything: [0,0) \"\"\n" +
				"(ab: regex: expected ) at offset 3\nab): regex: unmatched ) at offset 2\n[ab: regex: unterminated [ at offset 0\n*a: regex: unexpected operator at offset 0\na\\: regex: dangling backslash at offset 2\n",
		},
		{
			file: "mk.dx",
			dir:  "../../examples",
			args: []string{"selftest"},
			wantOut: "== run 1: everything\n  report | 10\n  report | SOME DATA\nblocked  after_flaky (needs flaky)\nok       count\nFAILED   flaky: exit 3: boom\nok       gen\nok       report\nok       upper\nran 4, up to date 0, failed 1, killed 0, blocked 1\n" +
				"== run 2: the same project\nblocked  after_flaky (needs flaky)\nsame     count\nFAILED   flaky: exit 3: boom\nsame     gen\nsame     report\nsame     upper\nran 0, up to date 4, failed 1, killed 0, blocked 1\n" +
				"== run 3: only report, after the seed changed\n  report | 12\n  report | OTHER DATA!\nok       count\nok       gen\nok       report\nok       upper\nran 4, up to date 0, failed 0, killed 0, blocked 0\n" +
				"== run 4: interrupted\n  quick | quick\nok       quick\nkilled   slow\nran 1, up to date 0, failed 0, killed 1, blocked 0\n",
		},
		{
			file:    "lisp.dx",
			dir:     "../../examples",
			wantOut: "3628800\n5\n(1 4 9 16)\n6765\nerror: car of an empty list\nerror: unbound symbol undefined\n",
		},
		{
			file:    "kv.dx",
			dir:     "../../examples",
			wantOut: "16 workers x 50 rounds: 2400 of 2400 answers right, counter 800, keys=801 ops=2402\nexpired key reads as (nil)\nmissing key reads as (nil), bad command reads as ERR unknown command FROB\n",
		},
		{
			file:    "callbacks.dx",
			dir:     "../../examples",
			wantOut: "1 3 5 7 9 true -1\nclicks 3\n",
		},
		{
			file:    "fnalias.dx",
			wantOut: "1 2 3 4 -1 1 -5\n",
		},
		{
			file:    "fnptreffects.dx",
			wantOut: "2 5 7\n",
		},
		{
			file:    "xlok.dx",
			wantOut: "hits 2\nfirst 10\nsecond 11\n",
		},
		{
			// A let of a value reached inside a temporary is a copy.
			file:    "tempelem.dx",
			wantOut: "2630 two\n",
		},
		{
			// A value read from a temporary handle or resource is a copy.
			file:    "tempowner.dx",
			wantOut: "closed 7\nguard 7 after the guard\n1860 plain-3 noisy-4 pushed 5\n",
		},
		{
			// A block's value read from a block local is a copy.
			file:    "blockvalue.dx",
			wantOut: "1433 first 7 part 1 made 9 16 6 4\n",
		},
		{
			// A borrowed value kept as an interface value is copied.
			file:    "boxcopy.dx",
			wantOut: "cat t1m cat t2m 560 cat changed 3\n",
		},
		{
			// A let a task of a scope captures becomes a copy.
			file:    "tasklet.dx",
			wantOut: "410\n",
		},
		{
			// A let a match binding borrows through becomes a copy.
			file:    "letvia.dx",
			wantOut: "5 15 ctx 1\n",
		},
		{
			// A mixed branch inside another, as a field, with a ?,
			// and an arm that reads into a temporary it made.
			file:    "nestedarms.dx",
			wantOut: "1966 1 -3**2 true (7 + 8)\na: x a[1]: y a.b: z\n123456789 | dict inflated 123456789 | failed | short tiny\n2 one 1 odd 3 99 made 4 item 5\nlocal 0 10 small 4 t2\nt4 10\n123456789 2 99\n",
		},
		{
			// A match one arm of which borrows a value and another
			// makes one is copied where it is taken.
			file:    "mixedarms.dx",
			wantOut: "4 2 2\n1247\nkept! new 7 kept! other 2 p0 n3\nkept! p0 2\n",
		},
		{
			// Cases that each hold several values of their own enum:
			// the compiler once took exponential time to size it.
			file:    "recwide.dx",
			wantOut: "2 5 25 chosen 25\n1 18 216\n",
		},
		{
			// A let of a value read through a handle is a copy.
			file:    "xllet.dx",
			wantOut: "first 2 first 0 a\nassigned 1 0\nchanged 50 51\n",
		},
		{
			file:    "xlcount.dx",
			wantOut: "noisy-1 item-1-a 1\nitem-1-a 2\nitem-1-b 3\nnoisy-1\nrestarted 13\nrenamed 14 2\nx\ny\nrestarted renamed 15\nindex asked 1\nnoisy-2\nnoisy-4 1\nnoisy-5\n",
		},
		{
			file:      "xlbadcall.dx",
			wantOut:   "kept\n",
			wantExit:  -1,
			wantPanic: "exclusivity violation",
		},
		{
			file:      "xlbadmatch.dx",
			wantOut:   "running\n",
			wantExit:  -1,
			wantPanic: "exclusivity violation",
		},
		{
			file:      "xlbad.dx",
			wantOut:   "hits\n",
			wantExit:  -1,
			wantPanic: "exclusivity violation",
		},
		{
			file:    "xlarg.dx",
			wantOut: "14\n14\nnoisy-4\n0 noisy-91\nnoisy-92 noisy-93\n11\nnoisy-92-1\nnoisy-3\ntrue\nnoisy-92/2\nnoisy-7 0\n2\nhead\ndeferred 15\n",
		},
		{
			file:      "xlbadarg.dx",
			wantOut:   "called\n",
			wantExit:  -1,
			wantPanic: "exclusivity violation",
		},
		{
			file:      "xlbadmut.dx",
			wantOut:   "called\n",
			wantExit:  -1,
			wantPanic: "exclusivity violation",
		},
		{
			file:    "xlassign.dx",
			wantOut: "renamed inner 2 first noisy-5 two\ninner set\n",
		},
		{
			file:      "xlbadassign.dx",
			wantOut:   "assigning\n",
			wantExit:  -1,
			wantPanic: "exclusivity violation",
		},
		{
			// 128-bit arithmetic against Python's integers (wide128.py).
			file:    "wide128.dx",
			wantOut: "u128 add 17a358cd250c080b eb8ca88a8b1990d8 5de74ad3d5e9e524 3885646637228594\nu128 sub 6307037b4af7108d c1076fb62cae6c49 6565133db07d0e31 44da4b34bf15f9f9\nu128 mul adf80e5948daea6f 98a7102f564354cb 68ef0d5bd099e2bf 56cb467633e3be1b\nu128 div a54f7c4eca0c67e2 e20cb137ddac1121\nu128 shift 6ab95827f4669609 d76c376afee66420\nu128 conv df00f5f67368da46\ni128 add a62343f69ed6e612 afbb3645db419335 1cc2cd47346fd604 20d484fde98f1d67\ni128 sub b927be824ebe1e42 a71a224b85e2b6fd 4913edff1a739b7c d4d4f154dd575247\ni128 mul 2b61c4a59f6b88a1 9c4c17d83107bbcf dd3f12deb78047fe 6e01bc782276ef99\ni128 div 30283043f139bf2d 2e972b9b1053c2bd\ni128 shift 5e19d1ad7b4ceb91 1d6384897a9f1533\ni128 neg 7e5453311def66ed\ni128 conv df00f5f67368da46\n",
		},
		{
			file:      "wide128.dx",
			args:      []string{"umul"},
			wantOut:   "umul\n",
			wantExit:  -1,
			wantPanic: "integer overflow in *",
		},
		{
			file:      "wide128.dx",
			args:      []string{"iadd"},
			wantOut:   "iadd\n",
			wantExit:  -1,
			wantPanic: "integer overflow in +",
		},
		{
			file:      "wide128.dx",
			args:      []string{"iminus"},
			wantOut:   "iminus\n",
			wantExit:  -1,
			wantPanic: "integer overflow in *",
		},
		{
			file:      "wide128.dx",
			args:      []string{"ineg"},
			wantOut:   "ineg\n",
			wantExit:  -1,
			wantPanic: "integer overflow in -",
		},
		{
			file:      "wide128.dx",
			args:      []string{"idiv"},
			wantOut:   "idiv\n",
			wantExit:  -1,
			wantPanic: "integer overflow in /",
		},
		{
			file:      "wide128.dx",
			args:      []string{"udiv0"},
			wantOut:   "udiv0\n",
			wantExit:  -1,
			wantPanic: "division by zero",
		},
		{
			file:      "wide128.dx",
			args:      []string{"ushl"},
			wantOut:   "ushl\n",
			wantExit:  -1,
			wantPanic: "shift count out of range",
		},
		{
			file:      "wide128.dx",
			args:      []string{"uconv"},
			wantOut:   "uconv\n",
			wantExit:  -1,
			wantPanic: "conversion to i128: value out of range",
		},
		{
			file:      "wide128.dx",
			args:      []string{"iconv"},
			wantOut:   "iconv\n",
			wantExit:  -1,
			wantPanic: "conversion to u128: value out of range",
		},
		{
			file:    "typename.dx",
			wantOut: "<7> 15 8 true\n",
		},
		{
			file:    "boolint.dx",
			wantOut: "1 0 1 0 1 1 1\nffffffffffffffff 0 7 9\n3 1 true 1\ntrue false\n",
		},
		{
			file:    "constparam.dx",
			wantOut: "0 4 5\n3 1 false 9 3 2 9\n6 3 true 18 6 5 216\n",
		},
		{
			file:    "stringgrow.dx",
			wantOut: "ab abcd abcd[4]2\none;two;!\n0 zabcd\n[][x][y] [][g] [p0]\n",
		},
		{
			file:    "carry.dx",
			wantOut: "0 0 0 1 1\n2 18282773015276577824 1 1 0\n4294967295 1 4294967295 1\n3 0 1 1 4294967295 1\n18446744073709551615 1\n",
		},
		{
			file:    "wideconst.dx",
			wantOut: "58 3364 18446744073709551557\n5\n340282366920938463463374607431768211455\n170141183460469231731687303715884105727\n",
		},
		{
			file:    "numericparam.dx",
			wantOut: "21 2 43\n0 0 0 0\n3 3\n6 15\n45\n<-3><-3><0.25><4.5><300K>\n",
		},
		{
			file:      "sparseshape.dx",
			wantOut:   "1 1\n",
			wantExit:  -1,
			wantPanic: "sparse: matmul of 2 by 3 and 2 by 3: A's columns are not B's rows",
		},
		{
			file:      "gradstale.dx",
			wantOut:   "[3 3]\n",
			wantExit:  -1,
			wantPanic: "mul of a Var of a node rewind(mark) dropped: make it again after the rewind",
		},
		{
			file:    "tensorkernels.dx",
			wantOut: tensorKernelsWant,
		},
		{
			file:    "matchtypeparam.dx",
			wantOut: "f32 1.5\na signed integer, 7\na signed integer, -2\nanother number, 3.25\nanother number, 9\n1.5 2.5 20 14\n8 0 0\ni64 pair summing to 42\nsome pair\n",
		},
		{
			file:      "tensorshape.dx",
			wantOut:   "[2, 2] 7.5\n[[  3   3]\n [7.5 7.5]]\n[[2 3 4]\n [5 6 7]]\n",
			wantExit:  -1,
			wantPanic: "+ of [2, 3] and [2]: the last axes are 3 and 2, and neither is 1; to apply it along the first axis, reshape the second to [2, 1]",
		},
		{
			file:    "unrollnest.dx",
			wantOut: "184393432\n65.699084\n",
		},
		{
			file:    "floatkey.dx",
			wantOut: "zero true true\n1 negative zero\n1 11\n1 true\n1 2\n3 false never found\n2\n",
		},
		{
			file:    "narrow.dx",
			wantOut: "100 -100 300 300 5 18446744073709551615 -2147483648 255 300 9223372036854775807\n",
		},
		{
			file:    "words.dx",
			wantOut: "7 3 3 2\n",
		},
		{
			file:    "convert.dx",
			wantOut: "44 44 255 1 65534 56\n255 0 -128 127 42\n2147483647 -2147483648 0 18446744073709551615 32767 -32768 2 0\n9223372036854775807 0 0 32767 18446744073709551615 18446744073709551615 0 9223372036854775807\n",
		},
		{
			file:    "stdio.dx",
			stdin:   "first\nsecond\nlast",
			wantOut: "1: first\n2: second\n3: last\nbye\n",
			wantErr: "done\n",
		},
		{
			file:      "narrowbad.dx",
			wantOut:   "before\n",
			wantExit:  -1,
			wantPanic: "conversion to u8: value out of range",
		},
		{
			file:    "matchown.dx",
			wantOut: "5 there 2 bytes pong\n",
		},
		{
			// A bare statement arm's call is made, its value dropped.
			file:    "armcall.dx",
			wantOut: "Some(5)\n3\n",
		},
		{
			// What an or's fallback built for a parameter that only
			// reads it is dropped on the fallback's path alone.
			file:    "orfallback.dx",
			wantOut: "1879\n3 11 4 13\nn7 nobody -7\n4 12\n3 9\n",
		},
		{
			file:    "letown.dx",
			wantOut: "5 0\ndrop unmatched\n0\ndrop held\nheld\nnone\ndrop else\nnot text\nafter if\nrun job 2\ndrop job\nrun job' 1\ndrop job'\nrun job'' 0\ndrop job''\nran\n3\ndrop loop\ndrop again\nend\n",
		},
		{
			// Package-level aggregates: static data and what is still
			// initialised at start-up, in declaration order.
			file:    "statics.dx",
			wantOut: "init first 43 (counts 10, cursor 5)\ninit squares 16 (counts 11, cursor 5)\ninit total 59 (counts 12, cursor 5)\n41 2 13 40 4294967295\n0-9 -1\n10-19 2\n32-126 -32\n4294967295-4294967295 0\n(1, 2)\n(-3, 4)\n(42, 80)\n1 3 97 255 2 3\n[alpha] 5\n[] 0\n[tab\there] 8\n[raw\\n] 5\norigin 0 0.5 -2\n0\n147\n-600\n0\ntrue é -9223372036854775808 18446744073709551615\n40 -7\n41 3 40 40 -40 40 128\n43 4 9 16 59 alpha\n42 80 43 7 8\n13 43 30 85 12 12\n",
		},
		{
			file:    "unmatched.dx",
			wantOut: "drop iflet\nafter if\ndrop match\nor arm\nafter match\ndrop matchown\nwild\nafter match own\ndrop whilelet\nend\n",
		},
		{
			file:    "refmatch.dx",
			wantOut: "6\n1\nfull of pear\nholding pear\nleaf 1 at depth 1\n",
		},
		{
			file:      "cbwait.dx",
			wantOut:   "sorting\n",
			wantExit:  -1,
			wantPanic: "a callback from C cannot wait",
		},
		{
			// The group's drop meets the callback's refusal again on the
			// way out: said once (#2334).
			file:      "cbgroup.dx",
			wantOut:   "sorting\n",
			wantExit:  -1,
			wantPanic: "a callback from C cannot wait",
		},
		{
			file:      "overflow.dx",
			wantOut:   "1000\n",
			wantExit:  -1,
			wantPanic: "stack overflow",
		},
		{
			file:    "floatstructs.dx",
			wantOut: "conj 1.5 2.25\nabs 5 imag 0.5\nswapped twice 1 2\ndim 0.25 0.5 0.125 1\nmix 1.5 2.5 3.5 -3.5\n",
		},
		{
			file:    "ffi.dx",
			dir:     "../../examples",
			wantOut: "1 5 3 2 hello true 0 true hello=42 2.5 1099511627776 26\n",
		},
		{
			file:    "http.dx",
			dir:     "../../examples",
			wantOut: "200 OK: hello from deox\n200 OK: ping\n404 Not Found: not found\n200 OK: 4\n200 OK: QUIET WORDS (text/plain; charset=utf-8)\n",
			workers: 1,
		},
		{
			file:    "basics.dx",
			wantOut: "1 and round and true and -241\nok\n",
		},
		{
			file:    "generics.dx",
			wantOut: "1\n2\n3\n5 4 b 42 2 9 5 2 0 0 8\n4\n",
		},
		{
			file:    "tasks.dx",
			wantOut: "2000\n4549500\n7\n",
		},
		{
			file:    "collections.dx",
			wantOut: "2 4 6 \n3 -1 2\n1000 v777\ntrue false true true 3 hi\n4\napple 3\n",
		},
		{
			file:    "cycles.dx",
			wantOut: "0\n1225 50\n7\nkept 9\n52\n",
		},
		{
			// #608 step 9c: values copied where they are taken.
			file:    "values.dx",
			wantOut: "3073 30 73\n2335\n2 2 3\nn n 2\n2 n n n\nhello 4 3\n3 2\n2\na changed 3\n3 4 n m\n1 0\nhello\npre-x 2 2\n3 2 a\n2 2\n4\n4 bb\n4\n2 4\n6\nself1\n",
		},
		{
			// #608 step 11, part 2b-i: a result that lies in its argument,
			// taken with no count, outlives a change to its source.
			file:    "liesresult.dx",
			wantOut: "first! t1 first! second changed\nother?\nloop0 gone\nloop1 gone\nloop2 gone\nb2 1\n",
		},
		{
			// #608 step 9a: lists and maps share their buffers by count.
			file:    "cowlists.dx",
			wantOut: "push a: 1 2 3\npush b: 1 2 3 4\nstore a: 1 2 3\nstore c: 10 7 3\npop a: 1 2 3\nsort a: 1 2 3\nsort e: 3 2 1\nslice a: 1 2 3\nslice f: 99 2 3\nmisc a: 1 2 3\nextend h: 1 2 3 1 2 3\nextend a: 1 2 3\ntable: 1 2 3\nt: 7 2 3\ntable2: 1 2 3\nx 2 changed 3\n2 1 6 2\nloop xs: 10 11 12 10 11 12\nloop copy: 1 2 3\nloop copy: 10 2 3 10\nloop copy: 10 11 3 10 11\nkept: 0 6\nys: 0 0\nclosure saved: 1 8\nzs: 1 1\nfresh: 0 1 9\nfresh: 1 1 9\nbase: 1 1\ngrid0: 10 1\nbefore0: 1\nbumped: 6 7 5\nwcopy: 1 2\nm: a=1 k0=0 k1=1 k2=2\nm2: a=1\na: x=1 y=2\nb: x=10 y=7 z=3\na2: x=1 y=2\na3: x=1 y=2\nd: w=7 x=42 y=2\na4: x=1 y=2\nbig 102\nsets 1 2\nnested 2 1\ncycles 10 11 21\ncycles 0\n",
		},
		{
			file:     "panics.dx",
			wantOut:  "in block\ndrop scoped\ndefer inner\ndrop inner\ndefer main\ndrop main\n",
			wantExit: -1, // any failure: the process aborts
		},
		{
			file:    "net.dx",
			wantOut: "ping\npong\ndone\n",
			workers: 1,
		},
		{
			file:    "ifacelend.dx",
			wantOut: "cat tim1\ncat tim1\nloud lou1\ncat tmp1\nloud tmp2\ndrop tmp2\ncat tim1+cat tim1\ncat tim1+loud lou1\nloud lou1+loud tmp3\ndrop tmp3\ncat tim1\nloud lou1\ncat tim1\ntim1\nlou1\nv,cat tim1,loud lou1,cat tmp4,loud tmp5\ndrop tmp5\nnone\ncat default\nloud lou1\ncat own1\ndrop own2\nloud own2\ncat let1\ncat let1\nloud var1\ndrop var1\ncat var2\nloud var3\nloud given1\nloud given2\ndrop given2\ncat picked1\nloud picked2\ndrop picked2\ncat pa1+loud pb1\nloud tup1\ncat arr0\nloud arr1\nloud slot1\nloud some1\ncat opt4\ntrue\ncat list0\nloud list1\nloud list2\nend\ndrop list1\ndrop list2\ndrop some1\ndrop slot1\ndrop arr1\ndrop tup1\ndrop pb1\ndrop given1\ndrop var3\ndrop lou1\n",
		},
		{
			file:    "ifacesites.dx",
			wantOut: "fan1 rates cat tim1\nfan1 rates loud lou1\nfan1 takes cat taken1\ndrop met1\nfan1 meets cat tim1 and loud met1\njudge1 rates cat tim1\njudge1 rates loud lou1\njudge1 rates loud tmp1\ndrop tmp1\njudge1 takes cat taken2\ndrop taken3\njudge1 takes loud taken3\ncat tim1\nclosure sees loud lou1\ncat tim1\nloud lou1\nloud tmp2\ndrop tmp2\ncat closure7\ncat stored1\ncat stored1\nloud id1\ncat tim1\nloud id1\ncat tim1\ncat tmp3\ncat tim1\ncat home1\nloud home2\ncat pet1\nloud pet2\ndrop pet2\ncat e1\ncat e0\ncat e1\ncat handle1\ncat handle2\nloud l1\nloud m1\ncat if1\nloud match2\ntim1\nlou1\nend\ndrop match2\ndrop m1\ndrop l1\ndrop home2\ndrop id1\ndrop lou1\n",
		},
		{
			file:    "ifacekinds.dx",
			wantOut: "12 m\n12 m\nnothing\nnothing\ndot\nline 3 l1\nline 3 l1\nwrap w1\nwrap w1\nlink head1\nlink head1\nlink boxed1\nshared s1 1\nshared s1 2\nshared s1 2\n7 7\n1 1\nbad input: empty0\nouter: bad input: inner0\nok 4\nbad input: lent1\nlent1\nend\n",
		},
		{
			file:    "ifaceborrow.dx",
			wantOut: "cat tim1\ncat tim1\nloud lou1\ncat tim1\n0 loud lou1 cat tim1\n1 loud lou1 cat tim1\n2 loud lou1 cat tim1\ncat tim1\nloud lou1\ncat tim1\ncat tim1\nend\ndrop lou1\n",
		},
		{
			file:      "ifacecopy.dx",
			wantOut:   "quiet owned1\ndrop lou1\n",
			wantExit:  -1,
			wantPanic: "copy of an interface value that borrows a value whose type cannot be copied",
		},
		{
			file:    "ifacescalar.dx",
			wantOut: "3 m 500 m 40 m 6 m\n40 m\n3 m\nloud lou1\n3 m\n500 m loud lou1 6 m\n500 m\n6 m\n3 m 7\n5\nmade3 made4!\nself1 loud self2\nend\ndrop self2\ndrop lou1\n",
		},
		{
			file:    "variantlit.dx",
			wantOut: "true false false\ntrue true\ntrue false\nfalse true\ntrue false false\ntrue true false\ntrue false true false\ntrue false false\ntrue false\n",
		},
		{
			// One worker is one proc, not one thread: the monitor would
			// hand the proc qsort released to a thread of its own, which
			// runs the spawned task inside the sort (#2176). Without a
			// thread to spare only a yield could run it there.
			file:    "cbyield.dx",
			wantOut: "inside the callbacks: 0\nafter the wait: 1\n1 2 7 8\n",
			workers: 1,
			env:     []string{"DEOX_MAX_THREADS=1"},
		},
		{
			// The other half: without the cap, a foreign call that lasts
			// gives its proc to another thread, which runs what is
			// queued. Whether it did is timing, so only the end is held.
			file:    "cbhandoff.dx",
			wantOut: "after the wait: 1\n1 2 7 8\n",
			workers: 1,
		},
		{
			file:    "vectors.dx",
			dir:     "../gpugen/testdata",
			vulkan:  true,
			wantOut: "histogram: true\n19 operations of 4 lanes over 300 pairs, 2 of 2 lanes over 200: 0 differ\n",
		},
		{
			file:    "floats.dx",
			dir:     "../gpugen/testdata",
			vulkan:  true,
			wantOut: "18 operations, 512 pairs: 0 differ\n",
		},
		{
			file:    "workgroups.dx",
			dir:     "../gpugen/testdata",
			vulkan:  true,
			wantOut: "reduce: 64 groups of 64, 0 differ\nmatmul: 64 by 64 in tiles of 16, 0 differ\ngpu: run's kernel runs in workgroups of 64, and 100 invocations are not a whole number of them: round n up to a multiple of 64, and have the invocations past the end do nothing but reach the barriers\n",
		},
		{
			file:    "integers.dx",
			dir:     "../gpugen/testdata",
			vulkan:  true,
			wantOut: "1: true\n63: true\n64: true\n65: true\n1000: true\n",
		},
		{
			file:    "kernels.dx",
			vulkan:  true,
			wantOut: "cpu\n 3 6 9 12 1\n1.5 1\n 100 100 100 100 100 100 100 100 100 100 = 1000\n4080 bytes\n",
		},
		{
			// GTK 4 through its header (docs/gui.md, step 5), under Xvfb
			// in CI.
			file:    "gtkwindow.dx",
			dir:     "testdata",
			gtk:     true,
			wantOut: "version 4\ntitle deox\nvisible true\nclosed\n",
		},
		{
			file:     "ownership.dx",
			files:    map[string]string{"a": "line one\n", "b": "bee\n", "c": "cee\n"},
			wantOut:  "5 5 5 5 x x\nline one\n\n",
			wantExit: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			slowProgram(t, tc.file)
			skipSections(t, tc.file)
			// Each program is checked, built and run on its own, in a
			// directory of its own: they run side by side.
			t.Parallel()
			if tc.libcrypto && !haveLibcrypto(t) {
				t.Skip("the program binds libcrypto and this machine has none to link")
			}
			if tc.gtk {
				if exec.Command("pkg-config", "--exists", "gtk4").Run() != nil {
					t.Skip("the program imports gtk/gtk.h, and pkg-config knows no gtk4 here")
				}
				if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
					t.Skip("the program opens a window, and there is no display (run it under xvfb-run)")
				}
			}
			if tc.vulkan && !haveLibrary(t, "vulkan") {
				t.Skip("the program imports gpu, which links the Vulkan loader, and this machine has none")
			}
			srcDir := tc.dir
			if srcDir == "" {
				srcDir = "../checker/testdata/ok"
			}
			src, err := os.ReadFile(filepath.Join(srcDir, tc.file))
			if err != nil {
				t.Fatal(err)
			}
			bin := compile(t, tc.file, src)
			dir := t.TempDir()
			for name, content := range tc.files {
				os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644)
			}
			cmd := exec.Command(bin, tc.args...)
			cmd.Dir = dir
			if tc.workers > 0 || len(tc.env) > 0 {
				cmd.Env = os.Environ()
				if tc.workers > 0 {
					cmd.Env = append(cmd.Env, "DEOX_WORKERS="+strconv.Itoa(tc.workers))
				}
				cmd.Env = append(cmd.Env, tc.env...)
			}
			if tc.stdin != "" {
				cmd.Stdin = strings.NewReader(tc.stdin)
			}
			var stdout, stderr strings.Builder
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			err = cmd.Run()
			exit := 0
			if ee, ok := err.(*exec.ExitError); ok {
				exit = ee.ExitCode()
			} else if err != nil {
				t.Fatalf("run: %v", err)
			}
			if tc.wantExit == -1 {
				if err == nil {
					t.Errorf("expected the process to abort\nstderr: %s", stderr.String())
				}
				want := tc.wantPanic
				if want == "" {
					want = "index out of range"
				}
				// Once: a cleanup on the way out that meets the same
				// refusal does not say it again (#2334).
				if n := strings.Count(stderr.String(), "panic: "+want); n != 1 {
					t.Errorf("stderr has the panic message %d times, want once: %s", n, stderr.String())
				}
			} else if exit != tc.wantExit {
				t.Errorf("exit %d, want %d\nstderr: %s", exit, tc.wantExit, stderr.String())
			}
			if tc.wantErr != "" && stderr.String() != tc.wantErr {
				t.Errorf("stderr:\n%s\nwant:\n%s", stderr.String(), tc.wantErr)
			}
			if !strings.HasPrefix(stdout.String(), tc.wantOut) {
				t.Errorf("stdout:\n%s\nwant prefix:\n%s", stdout.String(), tc.wantOut)
			}
			if tc.wantExit == 1 && !strings.Contains(stderr.String(), "reading x: open x: not found") {
				t.Errorf("stderr lacks the wrapped error: %s", stderr.String())
			}
		})
	}
}

// TestSeparateCompilation builds programs as one translation unit per
// package and links them, checking that external names, globals and
// initialisers agree across units.
func TestSeparateCompilation(t *testing.T) {
	t.Parallel()
	needCC(t)
	cases := []struct {
		name, path, want string
		dir              bool
	}{
		{"modules", "../checker/testdata/modules/app/cmd/app", "hello module 42\ns3cret\n8 " + runtime.GOOS + " two files\n", true},
		{"kv", "../../examples/kv.dx", "16 workers x 50 rounds: 2400 of 2400 answers right, counter 800, keys=801 ops=2402\n", false},
		{"lisp", "../../examples/lisp.dx", "3628800\n5\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var info *checker.Info
			var errs []*checker.Error
			if tc.dir {
				info, errs = checker.CheckDir(checker.Config{StdRoot: "../../std"}, tc.path)
			} else {
				src, err := os.ReadFile(tc.path)
				if err != nil {
					t.Fatal(err)
				}
				info, errs = checker.Check(checker.Config{StdRoot: "../../std"}, tc.path, src)
			}
			if len(errs) > 0 {
				t.Fatalf("check: %v", errs[0])
			}
			units, err := GeneratePackages(info, false)
			if err != nil {
				t.Fatalf("generate: %v", err)
			}
			if tc.name == "modules" {
				// util.double is @inline: each unit that calls it holds
				// its body, so that the C compiler can inline it there.
				holders := 0
				for _, u := range units {
					if strings.Contains(u.C, "DX_INLINE dx_int dxe_") && strings.Contains(u.C, "util_f_double_(dx_int p_x) {") {
						holders++
					}
				}
				if holders < 2 {
					t.Errorf("the body of the @inline util.double is in %d units, want it in each of the two that call it", holders)
				}
			}
			dir := t.TempDir()
			flags := []string{"-std=gnu11", "-O1", "-pthread", "-Wno-unused", "-Wno-parentheses-equality"}
			rtObj, include := sharedRuntime(t, "cc", flags)
			args := append(append([]string{}, flags...), "-o", filepath.Join(dir, "prog"), "-I", include, rtObj)
			for i, u := range units {
				f := filepath.Join(dir, fmt.Sprintf("u%d.c", i))
				if err := os.WriteFile(f, []byte(u.C), 0o644); err != nil {
					t.Fatal(err)
				}
				args = append(args, f)
			}
			for _, l := range Links(info) {
				args = append(args, "-l"+l)
			}
			if out, err := exec.Command(target.HostCCEnv(target.OnPath), args...).CombinedOutput(); err != nil {
				t.Fatalf("cc: %v\n%s", err, out)
			}
			out, err := exec.Command(filepath.Join(dir, "prog")).Output()
			if err != nil {
				t.Fatalf("run: %v\n%s", err, out)
			}
			if !strings.HasPrefix(string(out), tc.want) {
				t.Errorf("stdout:\n%s\nwant prefix:\n%s", out, tc.want)
			}
		})
	}
}

// llamaWant and llamaQ8Want are what examples/llama prints for
// llamaPrompt over the tiny model of llamaGGUF, in F32 and in Q8_0
// (TestLlama, docs/tensors.md step 7).
const llamaWant = "prompt: 293 116 257 273 264 265 264 32 262 258 277 264 44 286 32 275 39 115 32 52 50\n" +
	"tokens: 34 218 255 44 205 77 127 119 279 110 234 191 78 255 44 42\n" +
	`text: "\xda\xff,\xcdM\x7fw in\xea\xbfN\xff,*` + "\n"

const llamaQ8Want = "prompt: 293 116 257 273 264 265 264 32 262 258 277 264 44 286 32 275 39 115 32 52 50\n" +
	"tokens: 34 218 255 44 205 149 278 284 35 226 279 39 10 77 174 70\n" +
	`text: "\xda\xff,\xcd\x95ou h#\xe2 i'\nM\xaeF` + "\n"

// clangPath is the clang that compiles IR: $DEOX_CLANG, else clang.
func clangPath() string {
	if c := os.Getenv("DEOX_CLANG"); c != "" {
		return c
	}
	return "clang"
}

// macroFlags is the -D and -U of flags for the C compiler, each in one
// word or two (-D NAME), as PadsCallsIn reads them: a lone one at the
// end, with nothing to define, is left out.
func macroFlags(flags []string) []string {
	var out []string
	for i := 0; i < len(flags); i++ {
		f := flags[i]
		switch {
		case f == "-D" || f == "-U":
			if i+1 < len(flags) {
				out = append(out, f, flags[i+1])
				i++
			}
		case strings.HasPrefix(f, "-D") || strings.HasPrefix(f, "-U"):
			out = append(out, f)
		}
	}
	return out
}

// compileLLVM builds a program from its bridging C unit and its IR
// unit, linking the given libraries. As with compileC, the runtime is
// the one compiled for the run and the same texts are built once.
func compileLLVM(t *testing.T, c, ll string, libs ...string) string {
	t.Helper()
	return compileLLVMAt(t, "", nil, c, ll, libs...)
}

// compileLLVMAt is compileLLVM with the IR and its C both at an
// optimisation level of their own, "-O0" or "-O2", and the C with more
// flags (a link flag); "" and nil are compileLLVM's (-O2 for the IR,
// -O1 for the C).
func compileLLVMAt(t *testing.T, level string, extra []string, c, ll string, libs ...string) string {
	t.Helper()
	irLevel := "-O2"
	flags := []string{"-std=gnu11", "-O1", "-pthread", "-Wno-unused", "-Wno-parentheses-equality"}
	if level != "" {
		irLevel = level
		flags = append(flags, level)
	}
	flags = append(flags, extra...)
	// $DEOX_CFLAGS's macros, which choose what deox.h builds
	// (-DDX_PADS_CALLS: the C's pads then match the IR's PadsCalls), as
	// the driver passes them; not its other flags, a sanitizer's, which
	// the IR unit would not share.
	flags = append(flags, macroFlags(envCFlags())...)
	key := sharedKey("llvm", clangPath(), strings.Join(flags, " "), strings.Join(libs, " "), c, ll)
	return sharedBuild(t, key, func(dir, bin string) string {
		rtObj, include, fail := sharedRuntimeObject(target.HostCCEnv(target.OnPath), flags)
		if fail != "" {
			return fail
		}
		for fname, content := range map[string]string{"prog.c": c, "prog.ll": ll} {
			if err := os.WriteFile(filepath.Join(dir, fname), []byte(content), 0o644); err != nil {
				return err.Error()
			}
		}
		obj := filepath.Join(dir, "prog.ll.o")
		if out, err := exec.Command(clangPath(), irLevel, "-c", "-Wno-override-module", "-o", obj, filepath.Join(dir, "prog.ll")).CombinedOutput(); err != nil {
			return fmt.Sprintf("clang: %v\n%s\n--- generated IR ---\n%s", err, out, ll)
		}
		args := append(append([]string{}, flags...), AsmFlags(target.Host(), c)...)
		args = append(args, "-o", bin, filepath.Join(dir, "prog.c"), rtObj, obj, "-I", include, "-lm")
		// Where OpenSSL is when the system keeps none (macOS), as
		// compileC and the driver look for it.
		args = append(args, target.HostLibraryFlags(libs)...)
		// pkg-config's and frameworks' lines as compileC passes them.
		pkgCFlags, linkArgs, err := target.LinkFlags(libs)
		if err != nil {
			return err.Error()
		}
		args = append(args, pkgCFlags...)
		for _, a := range linkArgs {
			if a != "-lm" {
				args = append(args, a)
			}
		}
		if out, err := exec.Command(target.HostCCEnv(target.OnPath), args...).CombinedOutput(); err != nil {
			return fmt.Sprintf("cc: %v\n%s\n--- generated C ---\n%s", err, out, c)
		}
		return ""
	})
}

// TestLLVMBackend builds programs with both backends and checks they
// print the same and exit the same. A program the LLVM backend refuses
// is reported as such; "must" marks the ones it has to accept.
func TestLLVMBackend(t *testing.T) {
	needCC(t)
	if _, err := exec.LookPath(clangPath()); err != nil {
		t.Skip("no clang")
	}
	cases := []struct {
		file  string
		args  []string
		stdin string
		files map[string]string
		must  bool
		lines int // compare only the first lines (a timing line follows)
	}{
		{file: "../../examples/hello/hello.dx", must: true},
		{file: "../../bench/sieve/deox/sieve.dx", args: []string{"100000"}, must: true},
		{file: "../../bench/mandelbrot/deox/mandelbrot.dx", args: []string{"120"}, must: true},
		{file: "../../bench/nbody/deox/nbody.dx", args: []string{"2000"}, must: true},
		{file: "../../bench/crypto/deox/crypto.dx", args: []string{"check"}, must: true},
		{file: "../../bench/dot/deox/dot.dx", args: []string{"50"}, must: true},
		{file: "../../bench/dot/simd/dot.dx", args: []string{"50"}, must: true},
		{file: "../../examples/wordcount.dx", args: []string{"a", "b", "missing"}, files: map[string]string{"a": "one two three\n", "b": "four\n"}, must: true},
		{file: "../checker/testdata/ok/basics.dx", must: true},
		{file: "../checker/testdata/ok/opborrows.dx", must: true},
		{file: "../checker/testdata/ok/operators.dx", must: true},
		{file: "../checker/testdata/ok/recursive.dx", must: true},
		{file: "../checker/testdata/ok/derivedorder.dx", must: true},
		{file: "../checker/testdata/ok/derivedformat.dx", must: true},
		{file: "../checker/testdata/ok/ownerror.dx", must: true},
		{file: "../checker/testdata/ok/nonetest.dx", must: true},
		{file: "../checker/testdata/ok/slicemax.dx", must: true},
		{file: "../checker/testdata/ok/temporder.dx", must: true},
		{file: "../checker/testdata/ok/limits.dx", must: true},
		{file: "../checker/testdata/ok/assocfn.dx", must: true},
		{file: "../checker/testdata/ok/declwords.dx", must: true},
		{file: "../checker/testdata/ok/noinline.dx", must: true},
		{file: "../checker/testdata/ok/guards.dx", must: true},
		{file: "../checker/testdata/ok/ifacefromhandle.dx", must: true},
		// A named handle or channel type laid out and passed as the
		// handle (#2147), and the other named kinds.
		{file: "../checker/testdata/ok/namedkinds.dx", must: true},
		// A private type's bounds read from its fields (#608 step 14).
		{file: "../checker/testdata/ok/privatetypebounds.dx", must: true},
		// The operations a named type keeps, on both backends (#2150).
		{file: "../checker/testdata/ok/namedops.dx", must: true},
		{file: "testdata/ifacefromhandlexl.dx", must: true},
		{file: "testdata/ifacelookxl.dx", must: true},
		{file: "testdata/ifacewalkxl.dx", must: true},
		{file: "testdata/ifacehandlecycles.dx", must: true},
		{file: "../checker/testdata/ok/boundmuthandle.dx", must: true},
		{file: "../checker/testdata/ok/cowlists.dx", must: true},
		{file: "../checker/testdata/ok/liesresult.dx", must: true},
		{file: "../checker/testdata/ok/values.dx", must: true},
		{file: "../../docs/tutorial/code/10_handles.dx", must: true},
		{file: "../checker/testdata/ok/tartrunc.dx", must: true},
		{file: "../checker/testdata/ok/intoinner.dx", must: true},
		{file: "../checker/testdata/ok/infercalls.dx", must: true},
		{file: "../checker/testdata/ok/typeargtypes.dx", must: true},
		{file: "../checker/testdata/ok/namedinferalone.dx", must: true},
		{file: "../checker/testdata/ok/namedinfer.dx", must: true},
		{file: "../checker/testdata/ok/namedinferwant.dx", must: true},
		{file: "../checker/testdata/ok/secretinfer.dx", must: true},
		{file: "../checker/testdata/ok/plainjoin.dx", must: true},
		{file: "../checker/testdata/ok/derefindex.dx", must: true},
		{file: "../checker/testdata/ok/bracketkeys.dx", must: true},
		{file: "../checker/testdata/ok/matchmut.dx", must: true},
		{file: "../checker/testdata/ok/matchmutelem.dx", must: true},
		{file: "../checker/testdata/ok/params.dx", must: true},
		{file: "../checker/testdata/ok/clayout.dx", must: true},
		{file: "../checker/testdata/ok/bits.dx", must: true},
		{file: "../checker/testdata/ok/bitstrap.dx", args: []string{"unsigned"}, must: true},
		{file: "../checker/testdata/ok/bitstrap.dx", args: []string{"above"}, must: true},
		{file: "../checker/testdata/ok/bitstrap.dx", args: []string{"below"}, must: true},
		{file: "../checker/testdata/ok/bitstrap.dx", args: []string{"literal"}, must: true},
		{file: "../checker/testdata/ok/wire.dx", must: true},
		{file: "../checker/testdata/ok/mmio.dx", must: true},
		{file: "../checker/testdata/ok/units.dx", must: true},
		{file: "../checker/testdata/ok/rescale.dx", must: true},
		{file: "../checker/testdata/ok/rescale.dx", args: []string{"overflow"}, must: true},
		{file: "../checker/testdata/ok/unitparams.dx", must: true},
		{file: "../checker/testdata/ok/unittypes.dx", must: true},
		{file: "../checker/testdata/ok/unitc.dx", must: true},
		{file: "../checker/testdata/ok/simd.dx", must: true},
		{file: "testdata/inlineasm.dx", must: true},
		{file: "testdata/clones.dx", must: true},
		{file: "testdata/earlyexit.dx", must: true},
		{file: "testdata/ifaceconv.dx", must: true},
		{file: "testdata/ifaceloop.dx", must: true},
		{file: "testdata/refmutiter.dx", must: true},
		{file: "testdata/sharedword.dx", must: true},
		{file: "testdata/sharedcopy.dx", must: true},
		{file: "testdata/selfassign.dx", must: true},
		{file: "testdata/selfassignsecret.dx", must: true},
		{file: "testdata/sharedbind.dx", must: true},
		{file: "testdata/sharedbindxl.dx", must: true},
		{file: "testdata/sharedcycles.dx", must: true},
		{file: "testdata/refcycles.dx", must: true},
		{file: "testdata/lentmatch.dx", must: true},
		{file: "testdata/ownlies.dx", must: true},
		{file: "testdata/trylent.dx", must: true},
		{file: "testdata/blockborrow.dx", must: true},
		{file: "testdata/movedcycles.dx", must: true},
		{file: "testdata/listjobs.dx", must: true},
		{file: "testdata/cellmodes.dx", must: true},
		{file: "testdata/cellnodes.dx", must: true},
		{file: "testdata/ifacecycles.dx", must: true},
		{file: "testdata/ifacechains.dx", must: true},
		{file: "testdata/ifacereleases.dx", must: true},
		{file: "testdata/ifacenodes.dx", must: true},
		{file: "testdata/ifacefinder.dx", must: true},
		{file: "testdata/ifacetake.dx", must: true},
		{file: "testdata/offerstore.dx", must: true},
		{file: "testdata/tuplecycles.dx", must: true},
		{file: "testdata/refmutiterxl.dx", must: true},
		{file: "testdata/capturecopy.dx", must: true},
		{file: "testdata/letinplace.dx", must: true},
		{file: "testdata/listgetinplace.dx", must: true},
		{file: "testdata/boundmutxl.dx", must: true},
		{file: "testdata/backlinkdrop.dx", must: true},
		{file: "testdata/indexinplace.dx", must: true},
		{file: "testdata/downcast.dx", must: true},
		{file: "testdata/ifacedowncast.dx", must: true},
		{file: "testdata/earlyexitmatrix.dx", must: true},
		{file: "../checker/testdata/ok/half.dx", must: true},
		{file: "../checker/testdata/ok/float.dx", must: true},
		{file: "../checker/testdata/ok/sliceas.dx", must: true},
		{file: "../checker/testdata/ok/sliceasarm.dx", must: true},
		{file: "../checker/testdata/ok/optdefault.dx", must: true},
		{file: "../checker/testdata/ok/constoption.dx", must: true},
		{file: "../checker/testdata/ok/simdhalf.dx", must: true},
		{file: "../checker/testdata/ok/simdsecret.dx", must: true},
		{file: "../checker/testdata/ok/simdfirst.dx", must: true},
		{file: "../checker/testdata/ok/halfparse.dx", must: true},
		{file: "../checker/testdata/ok/halfconst.dx", must: true},
		{file: "../checker/testdata/ok/lenfold.dx", must: true},
		{file: "../checker/testdata/ok/boundswritten.dx", must: true},
		{file: "../checker/testdata/ok/constbeside.dx", must: true},
		{file: "../checker/testdata/ok/optniche.dx", must: true},
		{file: "../checker/testdata/ok/floatbits.dx", must: true},
		{file: "../checker/testdata/ok/evalorder2.dx", must: true},
		{file: "../checker/testdata/ok/mathsame.dx", must: true},
		{file: "../checker/testdata/ok/evalsame.dx", must: true},
		{file: "../checker/testdata/ok/evalheap.dx", must: true},
		{file: "../checker/testdata/ok/evalreflect.dx", must: true},
		{file: "../checker/testdata/ok/evalpeg.dx", must: true},
		{file: "../checker/testdata/ok/constlen.dx", must: true},
		{file: "../checker/testdata/ok/literalvalues.dx", must: true},
		{file: "../checker/testdata/ok/literaloperands.dx", must: true},
		{file: "../checker/testdata/ok/memops.dx", must: true},
		{file: "../checker/testdata/ok/layout.dx", must: true},
		{file: "../checker/testdata/ok/exittemps.dx", must: true},
		{file: "../checker/testdata/ok/zeroarr.dx", must: true},
		{file: "../checker/testdata/ok/neverend.dx", must: true},
		{file: "../checker/testdata/ok/listgetpop.dx", must: true},
		{file: "../checker/testdata/ok/closinfer.dx", must: true},
		{file: "../checker/testdata/ok/muttemp.dx", must: true},
		{file: "../checker/testdata/ok/labelnames.dx", must: true},
		{file: "../checker/testdata/ok/tempfield.dx", must: true},
		{file: "../checker/testdata/ok/lettemps.dx", must: true},
		{file: "../checker/testdata/ok/roundhelpers.dx", must: true},
		{file: "../checker/testdata/ok/boundsproof.dx", must: true},
		{file: "../checker/testdata/ok/byaddress.dx", must: true},
		{file: "../checker/testdata/ok/leafstack.dx", must: true},
		{file: "../checker/testdata/ok/swapreplace.dx", must: true},
		{file: "../checker/testdata/ok/names.dx", must: true},
		{file: "../checker/testdata/ok/backendsagree.dx", must: true},
		{file: "../checker/testdata/ok/shortforms.dx", must: true},
		{file: "../checker/testdata/ok/infermode.dx", must: true},
		{file: "../checker/testdata/ok/infermethod.dx", must: true},
		{file: "../checker/testdata/ok/inferfn.dx", must: true},
		{file: "../checker/testdata/ok/infercopy.dx", must: true},
		{file: "../checker/testdata/ok/recheck.dx", must: true},
		{file: "../checker/testdata/ok/recheckcmd.dx", must: true},
		{file: "../checker/testdata/ok/earlycheck.dx", must: true},
		{file: "../checker/testdata/ok/dropcall.dx", must: true},
		{file: "../checker/testdata/ok/inferhandle.dx", must: true},
		{file: "../checker/testdata/ok/tupletwice.dx", must: true},
		{file: "../checker/testdata/ok/undonevalue.dx", must: true},
		{file: "../checker/testdata/ok/adapterpanic.dx", args: []string{"value"}, must: true},
		{file: "../checker/testdata/ok/adapterpanic.dx", args: []string{"generic"}, must: true},
		{file: "../checker/testdata/ok/adapterrecv.dx", must: true},
		{file: "../checker/testdata/ok/adapterrecv.dx", args: []string{"value"}, must: true},
		{file: "../checker/testdata/ok/adapterrecv.dx", args: []string{"generic"}, must: true},
		{file: "../checker/testdata/ok/adapterfn.dx", must: true},
		{file: "../checker/testdata/ok/adapterfn.dx", args: []string{"named"}, must: true},
		{file: "../checker/testdata/ok/adapterfn.dx", args: []string{"bound"}, must: true},
		{file: "../checker/testdata/ok/handover.dx", must: true},
		{file: "../checker/testdata/ok/ioerrpath.dx", must: true},
		{file: "../checker/testdata/ok/assocbound.dx", must: true},
		{file: "../checker/testdata/ok/arrowstmt.dx", must: true},
		{file: "../checker/testdata/ok/looparrow.dx", must: true},
		{file: "../checker/testdata/ok/looparrowmain.dx", must: true},
		{file: "../checker/testdata/ok/matchtempnull.dx", must: true},
		{file: "../checker/testdata/ok/mutslice.dx", must: true},
		{file: "../checker/testdata/ok/arrayloop.dx", must: true},
		{file: "../checker/testdata/ok/trivarg.dx", must: true},
		{file: "../checker/testdata/ok/onexitborrow.dx", must: true},
		{file: "../checker/testdata/ok/onexitorder.dx", must: true},
		{file: "../checker/testdata/ok/closuremut.dx", must: true},
		{file: "../checker/testdata/ok/closurehandle.dx", must: true},
		{file: "../checker/testdata/ok/namedfneffects.dx", must: true},
		{file: "../checker/testdata/ok/closureinferorder.dx", must: true},
		{file: "../checker/testdata/ok/namedoption.dx", must: true},
		{file: "../checker/testdata/ok/namednum.dx", must: true},
		{file: "../checker/testdata/ok/sliceborrow.dx", must: true},
		{file: "../checker/testdata/ok/unitclosure.dx", must: true},
		{file: "../checker/testdata/ok/numlit.dx", must: true},
		{file: "../checker/testdata/ok/exactconst.dx", must: true},
		{file: "../checker/testdata/ok/openvariant.dx", must: true},
		{file: "../checker/testdata/ok/emptylit.dx", must: true},
		{file: "../checker/testdata/ok/tuplefield.dx", must: true},
		{file: "../checker/testdata/ok/contextual.dx", must: true},
		{file: "../checker/testdata/ok/collections.dx", must: true},
		{file: "../checker/testdata/ok/tasks.dx", must: true},
		{file: "../checker/testdata/ok/net.dx", must: true},
		{file: "../checker/testdata/ok/words.dx", must: true},
		{file: "../checker/testdata/ok/convert.dx", must: true},
		{file: "../checker/testdata/ok/narrow.dx", must: true},
		{file: "../checker/testdata/ok/stdio.dx", stdin: "first\nsecond\nlast", must: true},
		{file: "../checker/testdata/ok/ownership.dx", files: map[string]string{"a": "line one\n", "b": "bee\n", "c": "cee\n"}, must: true},
		{file: "../checker/testdata/ok/matchown.dx", must: true},
		{file: "../checker/testdata/ok/armcall.dx", must: true},
		{file: "../checker/testdata/ok/orfallback.dx", must: true},
		{file: "../checker/testdata/ok/letown.dx", must: true},
		{file: "../checker/testdata/ok/unmatched.dx", must: true},
		{file: "../checker/testdata/ok/xlok.dx", must: true},
		{file: "../checker/testdata/ok/recwide.dx", must: true},
		{file: "../checker/testdata/ok/xllet.dx", must: true},
		{file: "../checker/testdata/ok/mixedarms.dx", must: true},
		{file: "../checker/testdata/ok/nestedarms.dx", must: true},
		{file: "../checker/testdata/ok/letvia.dx", must: true},
		{file: "../checker/testdata/ok/boxcopy.dx", must: true},
		{file: "../checker/testdata/ok/tasklet.dx", must: true},
		{file: "../checker/testdata/ok/tempelem.dx", must: true},
		{file: "../checker/testdata/ok/tempowner.dx", must: true},
		{file: "../checker/testdata/ok/blockvalue.dx", must: true},
		{file: "../checker/testdata/ok/cycles.dx", must: true},
		{file: "../checker/testdata/ok/refmatch.dx", must: true},
		{file: "../checker/testdata/ok/cbwait.dx", must: true},
		{file: "../checker/testdata/ok/floatstructs.dx", must: true},
		{file: "../checker/testdata/ok/panics.dx", must: true},
		{file: "../checker/testdata/ok/paniconexit.dx", must: true},
		{file: "../checker/testdata/ok/onerror.dx", must: true},
		{file: "../checker/testdata/ok/corners.dx", must: true},
		{file: "../checker/testdata/ok/iterators.dx", must: true},
		{file: "../checker/testdata/ok/orderedmap.dx", must: true},
		{file: "../checker/testdata/ok/textops.dx", must: true},
		{file: "../checker/testdata/ok/numbers.dx", must: true},
		{file: "../checker/testdata/ok/zones.dx", must: true},
		{file: "../checker/testdata/ok/tools.dx", must: true},
		{file: "../checker/testdata/ok/exits.dx", must: true},
		{file: "../checker/testdata/ok/hashes.dx", must: true},
		{file: "../checker/testdata/ok/archives.dx", must: true},
		{file: "../checker/testdata/ok/blake3.dx", must: true},
		{file: "../checker/testdata/ok/packers.dx", must: true},
		{file: "../checker/testdata/ok/ciphers.dx", must: true},
		{file: "../checker/testdata/ok/curves.dx", must: true},
		{file: "../checker/testdata/ok/digests.dx", must: true},
		{file: "../checker/testdata/ok/passwords.dx", must: true},
		{file: "../checker/testdata/ok/handles.dx", must: true},
		{file: "../checker/testdata/ok/fnvalues.dx", must: true},
		{file: "../checker/testdata/ok/contexts.dx", must: true},
		{file: "../checker/testdata/ok/cancels.dx", must: true},
		{file: "../checker/testdata/ok/webstack.dx", must: true},
		{file: "../../examples/lisp.dx", must: true},
		{file: "../../examples/callbacks.dx", must: true},
		{file: "../checker/testdata/ok/fnalias.dx", must: true},
		{file: "../checker/testdata/ok/fnptreffects.dx", must: true},
		{file: "../../examples/ffi.dx", must: true},
		{file: "../../examples/kv.dx", lines: 2, must: true},
		{file: "../../examples/mk.dx", args: []string{"selftest"}, must: true},
		{file: "../checker/testdata/ok/generics.dx", must: true},
		{file: "../../examples/chip8.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/rx.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/http.dx", must: true},
		{file: "../checker/testdata/ok/letborrow.dx", must: true},
		{file: "../checker/testdata/ok/usercmp.dx", must: true},
		{file: "../checker/testdata/ok/localmut.dx", must: true},
		{file: "../checker/testdata/ok/listeq.dx", must: true},
		{file: "../checker/testdata/ok/fmtpad.dx", must: true},
		{file: "../checker/testdata/ok/structpat.dx", must: true},
		{file: "../checker/testdata/ok/placeborrow.dx", must: true},
		{file: "../checker/testdata/ok/printto.dx", must: true},
		{file: "../checker/testdata/ok/printmany.dx", must: true},
		{file: "../checker/testdata/ok/branchborrow.dx", must: true},
		{file: "../checker/testdata/ok/ifborrow.dx", must: true},
		{file: "../checker/testdata/ok/letifborrow.dx", must: true},
		{file: "../checker/testdata/ok/fieldofcall.dx", must: true},
		{file: "../checker/testdata/ok/orreturn.dx", must: true},
		{file: "../checker/testdata/ok/orblock.dx", must: true},
		{file: "../checker/testdata/ok/itertemp.dx", must: true},
		{file: "../checker/testdata/ok/iflettemp.dx", must: true},
		{file: "../checker/testdata/ok/ifletelse.dx", must: true},
		{file: "../checker/testdata/ok/xlcount.dx", must: true},
		{file: "../checker/testdata/ok/xlarg.dx", must: true},
		{file: "../checker/testdata/ok/xlassign.dx", must: true},
		{file: "../checker/testdata/ok/mixedreach.dx", must: true},
		{file: "../checker/testdata/ok/evalorder.dx", must: true},
		{file: "../checker/testdata/ok/sliceview.dx", must: true},
		{file: "../checker/testdata/ok/handleborrow.dx", must: true},
		{file: "../checker/testdata/ok/yieldowned.dx", must: true},
		{file: "../checker/testdata/ok/patconst.dx", must: true},
		{file: "../checker/testdata/ok/statics.dx", must: true},
		{file: "../checker/testdata/ok/shortcircuit.dx", must: true},
		{file: "../checker/testdata/ok/selectreturn.dx", must: true},
		{file: "../checker/testdata/ok/stdmore.dx", must: true},
		{file: "../../examples/calc.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/csv.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/tpl.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/mini.dx", must: true},
		{file: "../../examples/chat.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/pipe.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/fetch.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/lru.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/sim.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/orbit.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/ray.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/big.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/tar.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/asm.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/pack.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/gz.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/diff.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/sum.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/md.dx", args: []string{"selftest"}, must: true},
		{file: "../../examples/errors.dx", must: true},
		{file: "../../examples/shapes.dx", must: true},
		{file: "../checker/testdata/ok/rewrap.dx", must: true},
		{file: "../checker/testdata/ok/fortemp.dx", must: true},
		{file: "../checker/testdata/ok/whiletemp.dx", must: true},
		{file: "../checker/testdata/ok/condmethods.dx", must: true},
		{file: "../../examples/maze.dx", args: []string{"selftest"}, must: true},
		{file: "../checker/testdata/ok/bytelit.dx", must: true},
		{file: "../checker/testdata/ok/panicflags.dx", must: true},
		{file: "../checker/testdata/ok/tuplematch.dx", must: true},
		{file: "../checker/testdata/ok/intops.dx", must: true},
		{file: "../checker/testdata/ok/rings.dx", must: true},
		{file: "../checker/testdata/ok/rings.dx", args: []string{"trap"}, must: true},
		{file: "../checker/testdata/ok/powop.dx", must: true},
		{file: "../checker/testdata/ok/powop.dx", args: []string{"trap"}, must: true},
		{file: "../checker/testdata/ok/powers.dx", must: true},
		{file: "../checker/testdata/ok/powers.dx", args: []string{"i8"}, must: true},
		{file: "../checker/testdata/ok/powers.dx", args: []string{"i16"}, must: true},
		{file: "../checker/testdata/ok/powers.dx", args: []string{"i32"}, must: true},
		{file: "../checker/testdata/ok/powers.dx", args: []string{"i64"}, must: true},
		{file: "../checker/testdata/ok/powers.dx", args: []string{"int"}, must: true},
		{file: "../checker/testdata/ok/powers.dx", args: []string{"i128"}, must: true},
		{file: "../checker/testdata/ok/powers.dx", args: []string{"u8"}, must: true},
		{file: "../checker/testdata/ok/powers.dx", args: []string{"u16"}, must: true},
		{file: "../checker/testdata/ok/powers.dx", args: []string{"u32"}, must: true},
		{file: "../checker/testdata/ok/powers.dx", args: []string{"u64"}, must: true},
		{file: "../checker/testdata/ok/powers.dx", args: []string{"size"}, must: true},
		{file: "../checker/testdata/ok/powers.dx", args: []string{"u128"}, must: true},
		{file: "../checker/testdata/ok/floatkey.dx", must: true},
		{file: "../checker/testdata/ok/unrollnest.dx", must: true},
		{file: "../checker/testdata/ok/constparam.dx", must: true},
		{file: "../checker/testdata/ok/carry.dx", must: true},
		{file: "../checker/testdata/ok/stringgrow.dx", must: true},
		{file: "../checker/testdata/ok/wideconst.dx", must: true},
		{file: "../checker/testdata/ok/numericparam.dx", must: true},
		{file: "../checker/testdata/ok/matchtypeparam.dx", must: true},
		{file: "../checker/testdata/ok/tensorkernels.dx", must: true},
		{file: "../checker/testdata/ok/boolint.dx", must: true},
		{file: "../checker/testdata/ok/typename.dx", must: true},
		{file: "../checker/testdata/ok/wide128.dx", must: true},
		{file: "../checker/testdata/ok/wide128.dx", args: []string{"umul"}, must: true},
		{file: "../checker/testdata/ok/wide128.dx", args: []string{"iminus"}, must: true},
		{file: "../checker/testdata/ok/wide128.dx", args: []string{"idiv"}, must: true},
		{file: "../checker/testdata/ok/wide128.dx", args: []string{"ushl"}, must: true},
		{file: "../checker/testdata/ok/wide128.dx", args: []string{"uconv"}, must: true},
		{file: "../checker/testdata/ok/ordinals.dx", must: true},
		{file: "../checker/testdata/ok/hashbound.dx", must: true},
		{file: "../checker/testdata/ok/namedtypes.dx", must: true},
		{file: "../checker/testdata/ok/slicearg.dx", must: true},
		{file: "../checker/testdata/ok/litjoin.dx", must: true},
		{file: "../checker/testdata/ok/minlit.dx", must: true},
		{file: "../checker/testdata/ok/exhaustive.dx", must: true},
		{file: "../checker/testdata/ok/armvalue.dx", must: true},
		{file: "../checker/testdata/ok/arraylit.dx", must: true},
		{file: "../checker/testdata/ok/arraytypes.dx", must: true},
		{file: "../checker/testdata/ok/armassign.dx", must: true},
		{file: "../checker/testdata/ok/assignorder.dx", must: true},
		{file: "../checker/testdata/ok/xlfield.dx", must: true},
		{file: "../checker/testdata/ok/mapindex.dx", must: true},
		{file: "../checker/testdata/ok/mapmissing.dx", must: true},
		{file: "../checker/testdata/ok/loopheader.dx", must: true},
		{file: "../checker/testdata/ok/noreturn.dx", must: true},
		{file: "../checker/testdata/ok/selectsend.dx", must: true},
		{file: "../checker/testdata/ok/onceloop.dx", must: true},
		{file: "../checker/testdata/ok/bignum.dx", must: true},
		{file: "../checker/testdata/ok/variantlit.dx", must: true},
		{file: "../checker/testdata/ok/ifacescalar.dx", must: true},
		{file: "../checker/testdata/ok/ifacecopy.dx", must: true},
		{file: "../checker/testdata/ok/ifaceborrow.dx", must: true},
		{file: "../checker/testdata/ok/ifacekinds.dx", must: true},
		{file: "../checker/testdata/ok/ifacesites.dx", must: true},
		{file: "../checker/testdata/ok/ifacelend.dx", must: true},
		{file: "../checker/testdata/ok/selfconst.dx", must: true},
		{file: "../checker/testdata/ok/enumerate.dx", must: true},
		{file: "../checker/testdata/ok/barebranch.dx", must: true},
	}
	for _, tc := range cases {
		t.Run(filepath.Base(tc.file), func(t *testing.T) {
			slowProgram(t, tc.file)
			skipSections(t, tc.file)
			t.Parallel()
			src, err := os.ReadFile(tc.file)
			if err != nil {
				t.Fatal(err)
			}
			info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, tc.file, src)
			if len(errs) > 0 {
				t.Fatalf("check: %v", errs[0])
			}
			bc, ll, err := GenerateLLVM(info)
			if err != nil {
				if tc.must {
					t.Fatal(err)
				}
				t.Logf("not covered yet: %v", err)
				return
			}
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			cBin := compileC(t, c, Links(info)...)
			llBin := compileLLVM(t, bc, ll)
			dir := t.TempDir()
			for name, content := range tc.files {
				os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644)
			}
			run := func(bin string) (string, int) {
				cmd := exec.Command(bin, tc.args...)
				cmd.Dir = dir
				// One worker: the same interleaving under both backends. No
				// panic trace: which frames survive inlining is each
				// compiler's business, not something the backends agree on.
				cmd.Env = append(os.Environ(), "DEOX_WORKERS=1", "DEOX_BACKTRACE=0")
				if tc.stdin != "" {
					cmd.Stdin = strings.NewReader(tc.stdin)
				}
				var out strings.Builder
				cmd.Stdout = &out
				cmd.Stderr = &out
				err := cmd.Run()
				code := 0
				if ee, ok := err.(*exec.ExitError); ok {
					code = ee.ExitCode()
				} else if err != nil {
					t.Fatalf("run: %v", err)
				}
				return out.String(), code
			}
			want, wantCode := run(cBin)
			got, gotCode := run(llBin)
			if tc.lines > 0 {
				cut := func(s string) string {
					parts := strings.SplitAfterN(s, "\n", tc.lines+1)
					if len(parts) > tc.lines {
						parts = parts[:tc.lines]
					}
					return strings.Join(parts, "")
				}
				want, got = cut(want), cut(got)
			}
			if got != want || gotCode != wantCode {
				t.Errorf("outputs differ (exit %d vs %d)\nllvm:\n%s\nc:\n%s", gotCode, wantCode, got, want)
			}
		})
	}
}

// rescaleWant is what ok/rescale.dx prints under both backends: km to
// m, km/h to m/s, degrees to radians, millimetres to metres on an f32,
// and euros to cents on an i64, each by the exact factor.
const rescaleWant = "12500 13000\n25 25 90\n1 true\n0.0025 2.5e-06\n1200 3649 500\n12500 0.25 3\n"

// TestNopanicStack checks where the stack is checked around @nopanic
// functions (docs/effects.md, "Stacks"), in both backends: their bodies
// have no prologue check and register no frame, a @nopanic caller
// calls the body of a @nopanic callee directly, and every other caller
// checks the callee's bound first. huge's bound is larger than a task's
// stack: on a 256 KiB stack the caller's check panics before it runs.
func TestNopanicStack(t *testing.T) {
	needCC(t)
	t.Parallel()
	file := "testdata/nopanic.dx"
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, file, src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	// body is the text of the function whose definition opens with a
	// line containing head, to its closing brace.
	body := func(text, head string) string {
		lines := strings.Split(text, "\n")
		for i, l := range lines {
			if !strings.Contains(l, head) || !strings.HasSuffix(l, "{") {
				continue
			}
			for j := i + 1; j < len(lines); j++ {
				if lines[j] == "}" {
					return strings.Join(lines[i:j+1], "\n")
				}
			}
		}
		t.Fatalf("no definition with %q", head)
		return ""
	}
	want := "6.875\n2399940000\npanic: stack overflow\n"
	run := func(backend, bin string) {
		out, err := exec.Command(bin).CombinedOutput()
		if err == nil || !strings.HasPrefix(string(out), want) {
			t.Errorf("%s backend: got %q, %v; want %q and a failure", backend, out, err, want)
		}
	}

	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	// As compiled: huge's 320,000-byte frame and fold's are over the
	// split's threshold, and each body stays one (#2396).
	c = asBuilt(t, c, false)
	for _, name := range []string{"huge", "fold", "mix", "Biquad_m_run"} {
		b := body(c, "_"+name+"_np(")
		if strings.Contains(b, "DX_STACK_CHECK") || strings.Contains(b, "DX_PAD_PUSH") || strings.Contains(b, "DX_FRAME_NEED") {
			t.Errorf("C: the body of %s checks the stack or registers a frame:\n%s", name, b)
		}
		if e := body(c, "_"+name+"("); !strings.Contains(e, "DX_STACK_NEED(") {
			t.Errorf("C: the entry of %s does not check its bound:\n%s", name, e)
		}
	}
	if b := body(c, "_huge_np("); !strings.Contains(b, "_fold_np(") {
		t.Errorf("C: huge does not call fold's body directly:\n%s", b)
	}
	if b := body(c, "_mix_np("); !strings.Contains(b, "_Biquad_m_run_np(") || !strings.Contains(b, "_pick__f32_np(") {
		t.Errorf("C: mix does not call the bodies of run and of pick's instance directly:\n%s", b)
	}
	if b := body(c, "_pick__f32_np("); strings.Contains(b, "DX_STACK_CHECK") {
		t.Errorf("C: the instance of pick checks the stack:\n%s", b)
	}
	run("C", compileC(t, c, Links(info)...))

	if _, err := exec.LookPath(clangPath()); err != nil {
		t.Log("no clang: the LLVM backend is not run")
		return
	}
	bc, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatalf("the LLVM backend: %v", err)
	}
	ll = asBuilt(t, ll, true)
	for _, name := range []string{"huge", "fold", "mix", "Biquad_m_run"} {
		b := body(ll, "_"+name+"(")
		if !strings.HasPrefix(b, "define") || strings.Contains(b, "dx_stack_mask") || strings.Contains(b, "dx_pad_push") || strings.Contains(b, "fs.over") {
			t.Errorf("IR: %s checks the stack or registers a frame:\n%s", name, b)
		}
		// The C entry of the IR body, on one line, made for what the C
		// unit calls: huge, from the closure given to with_stack_get.
		entry := ""
		for _, l := range strings.Split(bc, "\n") {
			if strings.Contains(l, "_"+name+"(") && strings.HasSuffix(l, "}") {
				entry = l
			}
		}
		if (entry != "" || name == "huge") && !strings.Contains(entry, "DX_STACK_NEED(") {
			t.Errorf("IR: the C entry of %s does not check its bound: %q", name, entry)
		}
	}
	if b := body(ll, "_huge("); !strings.Contains(b, "_fold(") {
		t.Errorf("IR: huge does not call fold directly:\n%s", b)
	}
	// main calls mix directly in IR, and checks its bound before.
	if m := body(ll, "_main("); !strings.Contains(m, "@dx_stack_remaining()") {
		t.Errorf("IR: main does not check mix's bound before calling it:\n%s", m)
	}
	run("LLVM", compileLLVM(t, bc, ll))
}
