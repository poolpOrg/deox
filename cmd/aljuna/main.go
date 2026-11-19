// Command aljuna is the aljunalang compiler driver.
//
// Usage:
//
//	aljuna tokens FILE   print the token stream
//	aljuna parse FILE    print the syntax tree
//	aljuna check PATH    type-check the package at PATH (a file or a directory)
//	aljuna emit PATH     print the generated C
//	aljuna build PATH    compile the package at PATH to an executable (-o NAME; -g for a debugger)
//	aljuna test DIR      build the test binary of the package at DIR and run its @test functions
//	aljuna fmt PATH...   rewrite the .aj files at PATH (files or directories) in the canonical style; -l lists instead
//	aljuna get DIR       fetch the git dependencies of the module above DIR and write aljuna.lock
//	aljuna doc PATH      print the documentation of the package at PATH, or of one NAME in it; -html -o DIR writes a site
//	aljuna lsp           serve the Language Server Protocol on standard input and output
//
// A directory is a package: every selected .aj file in it. A file is a
// one-file package. Either resolves imports through the module whose
// aljuna.mod is found walking up from it (SPEC §8).
// The standard library is embedded in the binary and unpacked into the
// cache directory on first use; $ALJUNA_STD overrides it.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	aljunalang "github.com/poolpOrg/aljunalang"
	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/cgen"
	"github.com/poolpOrg/aljunalang/internal/checker"
	"github.com/poolpOrg/aljunalang/internal/doc"
	"github.com/poolpOrg/aljunalang/internal/format"
	"github.com/poolpOrg/aljunalang/internal/lexer"
	"github.com/poolpOrg/aljunalang/internal/lsp"
	"github.com/poolpOrg/aljunalang/internal/modget"
	"github.com/poolpOrg/aljunalang/internal/parser"
	"github.com/poolpOrg/aljunalang/internal/testrun"
	"github.com/poolpOrg/aljunalang/internal/token"
)

func usage() {
	fmt.Fprintln(os.Stderr, "usage: aljuna (tokens|parse|check|emit|build [-g] [-o OUT]|test [-v] [-bench]|get) [-backend=c|llvm] PATH\n       aljuna fmt [-l] PATH...\n       aljuna mod (tidy|verify) [DIR]\n       aljuna doc [-all] PATH [NAME]\n       aljuna doc [-all] -html -o DIR PATH..\n       aljuna lsp")
	os.Exit(2)
}

// check type-checks the package at name and exits on errors.
func check(name string, src []byte) *checker.Info {
	var info *checker.Info
	var errs []*checker.Error
	if src == nil {
		info, errs = checker.CheckDir(checker.Config{StdRoot: stdRoot()}, name)
	} else {
		info, errs = checker.Check(checker.Config{StdRoot: stdRoot()}, name, src)
	}
	for _, e := range errs {
		fmt.Fprintln(os.Stderr, e)
	}
	if len(errs) > 0 {
		fmt.Fprintf(os.Stderr, "%d error(s)\n", len(errs))
		os.Exit(1)
	}
	return info
}

// generate checks the package at name and returns the whole program as
// one C translation unit, for `aljuna emit`, and the libraries to link.
func generate(name string, src []byte) (string, []string) {
	info := check(name, src)
	c, err := cgen.Generate(info)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return c, cgen.Links(info)
}

// backend is the code generator: "c" (one C unit per package) or
// "llvm" (user functions as LLVM IR over a bridging C unit, SPEC §10).
var backend = "c"

// debugFlags are what a debug build (-g) compiles with. -O0 rather than
// -Og: at -Og the compiler still keeps locals in registers it reuses and
// merges statements, so a debugger answers "optimized out" and skips
// lines; at -O0 every local has a home and every statement its own code.
// Frame pointers are what the panic trace walks, and AJ_FRAME_POINTERS
// tells the runtime it may.
var debugFlags = []string{"-g", "-O0", "-fno-omit-frame-pointer", "-DAJ_FRAME_POINTERS"}

// fatal reports err and exits.
func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// build compiles the generated C with the system compiler. A debug build
// carries #line directives and debug information (SPEC §10).
func build(name, out string, src []byte, debug bool) {
	if debug && backend == "llvm" {
		fmt.Fprintln(os.Stderr, "-g is not supported by the LLVM backend: its IR carries no debug metadata; build with the C backend (drop -backend=llvm) to debug")
		os.Exit(2)
	}
	info := check(name, src)
	var units []cgen.Unit
	ll := ""
	if debug {
		var err error
		units, err = cgen.GenerateDebug(info)
		if err != nil {
			fatal(err)
		}
	} else if backend == "llvm" {
		c, ir, err := cgen.GenerateLLVM(info)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		units = []cgen.Unit{{Pkg: info.Packages[len(info.Packages)-1], C: c}}
		ll = ir
	} else {
		var err error
		units, err = cgen.GeneratePackages(info, false)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	libs := cgen.Links(info)
	dir, err := os.MkdirTemp("", "aljuna-build-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer os.RemoveAll(dir)
	h, rt := cgen.Runtime()
	for fname, content := range map[string]string{"aj.h": h, "aj.c": rt} {
		if err := os.WriteFile(filepath.Join(dir, fname), []byte(content), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if out == "" {
		abs, _ := filepath.Abs(name)
		out = strings.TrimSuffix(filepath.Base(abs), ".aj")
	}
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	cflags := []string{"-std=gnu11", "-O2", "-pthread", "-Wno-unused", "-Wno-parentheses-equality"}
	if debug {
		// The flags are part of every object's cache key below, so a debug
		// object is never linked into a release build or the reverse.
		cflags = append([]string{"-std=gnu11"}, append(debugFlags, cflags[2:]...)...)
	}
	if flags := os.Getenv("ALJUNA_CFLAGS"); flags != "" {
		cflags = append(strings.Fields(flags), cflags...)
	}
	cache := cacheDir()
	os.MkdirAll(filepath.Join(cache, "obj"), 0o755)
	if debug {
		// The debug information names the generated C and the runtime
		// sources by path, so they are kept, in a directory of the cache
		// named by their content, instead of going with the build.
		d, err := debugDir(cache, h, rt, units)
		if err != nil {
			fatal(err)
		}
		dir = d
	}
	// Separate compilation: each package's unit is compiled on its own
	// and cached by the hash of its text, the compiler, the flags and
	// the runtime header, so a change recompiles only the units it
	// reached; the rest are linked as they were.
	objects := []string{runtimeObject(cc, cflags, dir, h, rt)}
	for i, u := range units {
		sum := sha256.Sum256([]byte(cc + "\x00" + strings.Join(cflags, " ") + "\x00" + h + "\x00" + u.C))
		obj := filepath.Join(cache, "obj", hex.EncodeToString(sum[:16])+".o")
		if _, err := os.Stat(obj); err != nil {
			src := filepath.Join(dir, fmt.Sprintf("u%d.c", i))
			if debug {
				// Written by debugDir, and named as its #line directives
				// name it, relative to the directory compiled in.
				src = u.File
			} else if err := os.WriteFile(src, []byte(u.C), 0o644); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			tmp := obj + fmt.Sprintf(".%d", os.Getpid())
			args := append(append([]string{}, cflags...), "-c", "-I", dir, "-o", tmp, src)
			cmd := exec.Command(cc, args...)
			if debug {
				cmd.Dir = dir
			}
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				keep := filepath.Join(os.TempDir(), "aljuna-last-build.c")
				os.WriteFile(keep, []byte(u.C), 0o644)
				fmt.Fprintf(os.Stderr, "C compilation of package %s failed; generated code kept at %s\n", u.Pkg.Path, keep)
				os.Exit(1)
			}
			os.Rename(tmp, obj)
		}
		objects = append(objects, obj)
	}
	if ll != "" {
		// The IR unit, compiled by clang; cached like the C units.
		clang := os.Getenv("ALJUNA_CLANG")
		if clang == "" {
			clang = "clang"
		}
		sum := sha256.Sum256([]byte(clang + "\x00" + ll))
		obj := filepath.Join(cache, "obj", hex.EncodeToString(sum[:16])+".o")
		if _, err := os.Stat(obj); err != nil {
			src := filepath.Join(dir, "u.ll")
			if err := os.WriteFile(src, []byte(ll), 0o644); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			tmp := obj + fmt.Sprintf(".%d", os.Getpid())
			cmd := exec.Command(clang, "-O2", "-c", "-Wno-override-module", "-o", tmp, src)
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				keep := filepath.Join(os.TempDir(), "aljuna-last-build.ll")
				os.WriteFile(keep, []byte(ll), 0o644)
				fmt.Fprintf(os.Stderr, "compiling the IR failed; generated code kept at %s\n", keep)
				os.Exit(1)
			}
			os.Rename(tmp, obj)
		}
		objects = append(objects, obj)
	}
	// The executable itself is cached by its objects and libraries.
	sum := sha256.Sum256([]byte(cc + "\x00" + strings.Join(objects, " ") + "\x00" + strings.Join(libs, " ")))
	cached := filepath.Join(cache, "bin", hex.EncodeToString(sum[:16]))
	os.MkdirAll(filepath.Join(cache, "bin"), 0o755)
	if data, err := os.ReadFile(cached); err == nil && os.WriteFile(out, data, 0o755) == nil {
		return
	}
	args := append(append([]string{}, cflags...), "-o", out)
	args = append(args, objects...)
	for _, l := range libs {
		args = append(args, "-l"+l)
	}
	// After the objects: a linker that reads its arguments once keeps
	// from a library only what it has already seen a need for.
	args = append(args, "-lm")
	cmd := exec.Command(cc, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "linking failed")
		os.Exit(1)
	}
	if data, err := os.ReadFile(out); err == nil {
		tmp := fmt.Sprintf("%s.%d", cached, os.Getpid())
		if os.WriteFile(tmp, data, 0o755) == nil {
			os.Rename(tmp, cached)
		}
	}
}

// debugDir writes the sources of a debug build where they stay: the
// runtime and each unit under the name its line directives use, in a
// directory of the cache named by the hash of them all. Objects cached
// from an earlier build point into that build's directory, which is
// still there with the same text.
func debugDir(cache, h, rt string, units []cgen.Unit) (string, error) {
	sum := sha256.New()
	files := map[string]string{"aj.h": h, "aj.c": rt}
	for _, u := range units {
		if _, dup := files[u.File]; dup {
			return "", fmt.Errorf("two packages generate %s; a debug build cannot tell them apart", u.File)
		}
		files[u.File] = u.C
	}
	for _, name := range []string{"aj.h", "aj.c"} {
		fmt.Fprintf(sum, "%s\x00%d\x00%s", name, len(files[name]), files[name])
	}
	for _, u := range units {
		fmt.Fprintf(sum, "%s\x00%d\x00%s", u.File, len(u.C), u.C)
	}
	dir, err := filepath.Abs(filepath.Join(cache, "debug", hex.EncodeToString(sum.Sum(nil)[:16])))
	if err != nil {
		return "", fmt.Errorf("debug sources: %w", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("debug sources: %w", err)
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if old, err := os.ReadFile(path); err == nil && string(old) == content {
			continue
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return "", fmt.Errorf("debug sources: %w", err)
		}
	}
	return dir, nil
}

// runtimeObject returns a compiled runtime, aj.o, from the user's cache,
// compiling it once per runtime text, compiler and flags. The runtime is
// the larger half of every build and never changes between two builds
// with the same toolchain. The cache dir is $ALJUNA_CACHE, else
// $XDG_CACHE_HOME/aljuna, else ~/.cache/aljuna; with none writable the
// runtime is compiled in the build directory.
func runtimeObject(cc string, cflags []string, dir, h, rt string) string {
	sum := sha256.Sum256([]byte(cc + "\x00" + strings.Join(cflags, " ") + "\x00" + h + "\x00" + rt))
	key := hex.EncodeToString(sum[:16])
	cache := cacheDir()
	obj := filepath.Join(dir, "aj.o")
	cached := ""
	if cache != "" {
		if err := os.MkdirAll(filepath.Join(cache, "rt"), 0o755); err == nil {
			cached = filepath.Join(cache, "rt", key+".o")
			if _, err := os.Stat(cached); err == nil {
				return cached
			}
		}
	}
	args := append(append([]string{}, cflags...), "-c", "-o", obj, filepath.Join(dir, "aj.c"))
	cmd := exec.Command(cc, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "compiling the runtime failed")
		os.Exit(1)
	}
	if cached != "" {
		// Rename into place so a concurrent build never sees a partial file.
		tmp := cached + fmt.Sprintf(".%d", os.Getpid())
		if data, err := os.ReadFile(obj); err == nil && os.WriteFile(tmp, data, 0o644) == nil && os.Rename(tmp, cached) == nil {
			return cached
		}
	}
	return obj
}

// formatPaths rewrites every .aj file under the given paths in the
// canonical style (internal/format). With -l it only lists the files
// that would change, and exits 1 when there are any.
func formatPaths(args []string) int {
	list := false
	if len(args) > 0 && args[0] == "-l" {
		list = true
		args = args[1:]
	}
	if len(args) == 0 {
		usage()
	}
	var files []string
	for _, a := range args {
		st, err := os.Stat(a)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if !st.IsDir() {
			files = append(files, a)
			continue
		}
		filepath.Walk(a, func(path string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() && strings.HasSuffix(path, ".aj") {
				files = append(files, path)
			}
			return nil
		})
	}
	status := 0
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			status = 1
			continue
		}
		out, err := format.Source(path, src)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			status = 1
			continue
		}
		if string(out) == string(src) {
			continue
		}
		if list {
			fmt.Println(path)
			status = 1
			continue
		}
		if err := os.WriteFile(path, out, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			status = 1
		}
	}
	return status
}

// stdRoot locates the standard library: $ALJUNA_STD when set, for work
// on the library itself, else the copy embedded in this binary, unpacked
// once per version into the cache directory.
func stdRoot() string {
	if s := os.Getenv("ALJUNA_STD"); s != "" {
		return s
	}
	root, err := aljunalang.StdRoot(cacheDir())
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot unpack the standard library: %v\n", err)
		os.Exit(1)
	}
	return root
}

// stdRootFor is stdRoot, except for a package inside a standard library
// source tree, which tests against that tree: its sibling packages must
// be the same packages, not the embedded copies.
func stdRootFor(dir string) string {
	if os.Getenv("ALJUNA_STD") == "" {
		// The parent of the directory itself, however it was named:
		// "std/io/" and "." have no useful parent as written.
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
		parent := filepath.Dir(dir)
		if _, err := os.Stat(filepath.Join(parent, "prelude", "prelude.aj")); err == nil {
			return parent
		}
	}
	return stdRoot()
}

// cacheDir is $ALJUNA_CACHE, else $XDG_CACHE_HOME/aljuna, else
// ~/.cache/aljuna; a temporary directory when none of those exists.
func cacheDir() string {
	if c := os.Getenv("ALJUNA_CACHE"); c != "" {
		return c
	}
	if x := os.Getenv("XDG_CACHE_HOME"); x != "" {
		return filepath.Join(x, "aljuna")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".cache", "aljuna")
	}
	return filepath.Join(os.TempDir(), "aljuna-cache")
}

// modCommand is `aljuna mod tidy [DIR]` and `aljuna mod verify [DIR]`.
func modCommand(args []string) int {
	dir := "."
	if len(args) == 2 {
		dir = args[1]
	}
	if len(args) < 1 || len(args) > 2 {
		usage()
	}
	var err error
	switch args[0] {
	case "tidy":
		err = modget.Tidy(dir, os.Stdout)
	case "verify":
		err = modget.Verify(dir, os.Stdout)
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// serveLSP runs the language server on standard input and output until
// the client says exit. Standard output carries protocol frames and
// nothing else; everything the server has to say goes to standard error.
func serveLSP() int {
	err := lsp.New(lsp.Options{StdRoot: stdRoot(), Log: os.Stderr}).Run(os.Stdin, os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "aljuna lsp:", err)
		return 1
	}
	return 0
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "lsp" {
		os.Exit(serveLSP())
	}
	if len(os.Args) < 3 {
		usage()
	}
	cmd := os.Args[1]
	rest := os.Args[2:]
	if cmd == "fmt" {
		os.Exit(formatPaths(rest))
	}
	if cmd == "mod" {
		os.Exit(modCommand(rest))
	}
	if cmd == "doc" {
		os.Exit(doc.Main(rest, stdRoot, os.Stdout, os.Stderr))
	}
	out := ""
	debug := false
	// -backend anywhere before PATH; -g and -o OUT for build, in any order.
	for len(rest) > 0 {
		if strings.HasPrefix(rest[0], "-backend=") {
			backend = strings.TrimPrefix(rest[0], "-backend=")
			rest = rest[1:]
		} else if cmd == "build" && rest[0] == "-g" {
			debug = true
			rest = rest[1:]
		} else if cmd == "build" && len(rest) >= 3 && rest[0] == "-o" && out == "" {
			out = rest[1]
			rest = rest[2:]
		} else {
			break
		}
	}
	if backend != "c" && backend != "llvm" {
		fmt.Fprintf(os.Stderr, "unknown backend %q; use c or llvm\n", backend)
		os.Exit(2)
	}
	verbose, bench := false, false
	for cmd == "test" && len(rest) >= 2 && (rest[0] == "-v" || rest[0] == "-bench") {
		if rest[0] == "-v" {
			verbose = true
		} else {
			bench = true
		}
		rest = rest[1:]
	}
	if len(rest) != 1 {
		usage()
	}
	name := rest[0]
	st, err := os.Stat(name)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var src []byte // nil for a directory
	if !st.IsDir() {
		src, err = os.ReadFile(name)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	} else if cmd == "tokens" || cmd == "parse" {
		fmt.Fprintln(os.Stderr, cmd, "takes a file")
		os.Exit(2)
	}
	if cmd == "get" {
		if err := modget.Get(name, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if cmd == "test" {
		if !st.IsDir() {
			fmt.Fprintln(os.Stderr, "test takes a package directory")
			os.Exit(2)
		}
		res, err := testrun.Run(testrun.Options{StdRoot: stdRootFor(name), CC: os.Getenv("CC"), Verbose: verbose, Bench: bench}, name, os.Stdout)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if res.Failed > 0 {
			os.Exit(1)
		}
		return
	}
	switch cmd {
	case "tokens":
		toks, errs := lexer.All(src)
		for _, t := range toks {
			fmt.Printf("%s\t%s\n", t.Pos, t)
			if t.Kind == token.EOF {
				break
			}
		}
		for _, e := range errs {
			fmt.Fprintf(os.Stderr, "%s:%v\n", name, e)
		}
		if len(errs) > 0 {
			os.Exit(1)
		}
	case "parse":
		f, err := parser.ParseFile(name, src)
		if f != nil {
			ast.Fprint(os.Stdout, f)
		}
		if err != nil {
			for _, e := range err.(parser.ErrorList) {
				fmt.Fprintln(os.Stderr, e)
			}
			os.Exit(1)
		}
	case "check":
		var errs []*checker.Error
		if src == nil {
			_, errs = checker.CheckDir(checker.Config{StdRoot: stdRoot()}, name)
		} else {
			_, errs = checker.Check(checker.Config{StdRoot: stdRoot()}, name, src)
		}
		for _, e := range errs {
			fmt.Fprintln(os.Stderr, e)
		}
		if len(errs) > 0 {
			fmt.Fprintf(os.Stderr, "%d error(s)\n", len(errs))
			os.Exit(1)
		}
		fmt.Println("ok")
	case "emit":
		if backend == "llvm" {
			info := check(name, src)
			c, ir, err := cgen.GenerateLLVM(info)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Print(ir)
			fmt.Print("\n; ---- the bridging C unit ----\n")
			for _, line := range strings.Split(c, "\n") {
				fmt.Println("; " + line)
			}
			return
		}
		c, _ := generate(name, src)
		fmt.Print(c)
	case "build":
		build(name, out, src, debug)
	default:
		usage()
	}
}
