package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// A library build (-buildmode=c-archive, docs/mobile.md) writes a
// static archive of the program's objects and the runtime's, and a
// header of what it exports, instead of linking a program.

// libraryRefusal says why a build cannot be a library, and exits.
func libraryRefusal(exits bool) {
	if exits {
		fmt.Fprintln(os.Stderr, "deox build -buildmode=c-archive: -cover and -profile write their files when a program exits, and a library is not a program; build without them")
	} else {
		fmt.Fprintf(os.Stderr, "deox build -buildmode=c-archive -target %s: a library is built on the hosted runtime, and a %s build already writes what a host links; drop -buildmode\n", tgt, tgt)
	}
	os.Exit(2)
}

// libraryProgram checks that the package at name can be a library: it
// has no main, which nothing would run, and exports something C can
// call.
func libraryProgram(name string, info *checker.Info) error {
	exports := 0
	for _, p := range info.Packages {
		for _, d := range info.Decls[p] {
			if p.IsMain && d.Func != nil && d.Func.Recv == nil && d.Func.Name() == "main" {
				return fmt.Errorf("deox build -buildmode=c-archive: %s has a main function, and a library has none; remove it, or build an executable without -buildmode", name)
			}
			var attrs []*ast.Attr
			switch x := d.Decl.(type) {
			case *ast.FuncDecl:
				attrs = x.Attrs
			case *ast.ValueDecl:
				attrs = x.Attrs
			}
			for _, a := range attrs {
				if a.Name == "export" {
					exports++
				}
			}
		}
	}
	if exports == 0 {
		return fmt.Errorf("deox build -buildmode=c-archive: %s exports nothing, so C could call nothing in the library; add @export(\"name\") to the functions C calls", name)
	}
	return nil
}

// writeLibrary archives the objects into out and writes the header
// beside it, named as out is with .h: libgreet.h for libgreet.a.
func writeLibrary(tc toolchain, info *checker.Info, out string, objects, libs []string) error {
	base := strings.TrimSuffix(filepath.Base(out), filepath.Ext(out))
	_, linkArgs, err := target.LinkFlags(libs)
	if err != nil {
		return err
	}
	links := []string{}
	for _, a := range linkArgs {
		if a != "-lm" {
			links = append(links, a)
		}
	}
	links = append(links, "-lm")
	if len(tc.target.ThreadFlags()) > 0 {
		links = append(links, "-lpthread")
	}
	hdr, err := cgen.LibraryHeader(info, headerGuard(base), links)
	if err != nil {
		return fmt.Errorf("deox build -buildmode=c-archive: %v", err)
	}
	// ar adds to an archive that is there: the archive is written whole
	// beside it and renamed over it.
	tmp := fmt.Sprintf("%s.%d.tmp.a", out, os.Getpid())
	os.Remove(tmp)
	ar := archiver(tc)
	args := append(append(append([]string{}, ar[1:]...), "rcs", tmp), objects...)
	if msg, err := exec.Command(ar[0], args...).CombinedOutput(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("archiving the library with %s: %v\n%s", ar[0], err, msg)
	}
	if err := os.Rename(tmp, out); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.WriteFile(filepath.Join(filepath.Dir(out), base+".h"), []byte(hdr), 0o644)
}

// archiver is the program that writes the target's archives: $AR, else
// zig's for a zig build, llvm-ar for another target when it is
// installed (it writes every format), else the system's ar.
func archiver(tc toolchain) []string {
	if ar := os.Getenv("AR"); ar != "" {
		return []string{ar}
	}
	if tc.kind == "zig" {
		return []string{"zig", "ar"}
	}
	if tc.cross && hostEnv().has("llvm-ar") {
		return []string{"llvm-ar"}
	}
	return []string{"ar"}
}

// headerGuard is the include guard of a header named base.h.
func headerGuard(base string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(base) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 || (b.String()[0] >= '0' && b.String()[0] <= '9') {
		return "DX_" + b.String() + "_H"
	}
	return b.String() + "_H"
}
