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

// A library build (-buildmode=c-archive or c-shared, docs/mobile.md)
// writes a static archive of the program's objects and the runtime's,
// or a shared library linked from them, and a header of what it
// exports, instead of linking a program.

// libSuffix is the extension of the library libMode writes for tgt.
func libSuffix() string {
	switch {
	case !shared:
		return ".a"
	case tgt.IsOS("darwin"):
		return ".dylib"
	}
	return ".so"
}

// libraryRefusal exits saying why this build cannot be a library, if
// it cannot. exits is whether it asks for -cover or -profile.
func libraryRefusal(exits bool) {
	switch {
	case exits:
		fmt.Fprintf(os.Stderr, "deox build -buildmode=%s: -cover and -profile write their files when a program exits, and a library is not a program; build without them\n", libMode)
	case tgt.FreeRuntime():
		fmt.Fprintf(os.Stderr, "deox build -buildmode=%s -target %s: a library is built on the hosted runtime, and a %s build already writes what a host links; drop -buildmode\n", libMode, tgt, tgt)
	case shared && tgt.Resolve().OS == "windows":
		fmt.Fprintf(os.Stderr, "deox build -buildmode=c-shared -target %s: a DLL is not built yet; build a static library with -buildmode=c-archive\n", tgt)
	default:
		return
	}
	quit(2)
}

// libraryProgram checks that the package at name can be a library: it
// has no main, which nothing would run, and exports something C can
// call.
func libraryProgram(name string, info *checker.Info) error {
	exports := 0
	for _, p := range info.Packages {
		for _, d := range info.Decls[p] {
			if p.IsMain && d.Func != nil && d.Func.Recv == nil && d.Func.Name() == "main" {
				return fmt.Errorf("deox build -buildmode=%s: %s has a main function, and a library has none; remove it, or build an executable without -buildmode", libMode, name)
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
		return fmt.Errorf("deox build -buildmode=%s: %s exports nothing, so C could call nothing in the library; add @export(\"name\") to the functions C calls", libMode, name)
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
	hdr, err := cgen.LibraryHeader(info, libMode, headerGuard(base), links)
	if err != nil {
		return fmt.Errorf("deox build -buildmode=%s: %v", libMode, err)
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
	return writeOutput(filepath.Join(filepath.Dir(out), base+".h"), []byte(hdr), 0o644)
}

// writeOutput writes data to name whole, under a name of its own
// beside it that is renamed into place, as the archive and the linked
// libraries are: a reader of name sees the file before or after, never
// one cut short, and a failure leaves name as it was (#2415). A name
// that is a symbolic link stays one: the file it names is replaced.
func writeOutput(name string, data []byte, mode os.FileMode) error {
	if st, err := os.Lstat(name); err == nil && st.Mode()&os.ModeSymlink != 0 {
		if dest, err := filepath.EvalSymlinks(name); err == nil {
			name = dest
		}
	}
	tmp := fmt.Sprintf("%s.%d.tmp", name, os.Getpid())
	if err := os.WriteFile(tmp, data, mode); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, name); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// writeShared links the objects into the shared library out and writes
// the header beside it. link is the compiler and its flags, libFlags
// and libs the library paths and names the program links, ldFlags the
// link's own (hardening and the dropping of unused sections), of which
// -pie is a program's alone.
//
// The library makes visible its exports and nothing of the runtime's:
// two libraries in one process each keep their own runtime, which on
// ELF would otherwise be the one loaded first, and a host's own dx_
// symbol is not taken for the library's. An extern "c" function the
// library does not define is the host's, found when the library is
// loaded, on macOS as on ELF; on iOS it is linked with the library.
func writeShared(tc toolchain, info *checker.Info, out string, link, objects, libFlags, libs, ldFlags []string) error {
	base := strings.TrimSuffix(filepath.Base(out), filepath.Ext(out))
	hdr, err := cgen.LibraryHeader(info, libMode, headerGuard(base), nil)
	if err != nil {
		return fmt.Errorf("deox build -buildmode=c-shared: %v", err)
	}
	lk := newMachLink(tc, out, "", false)
	tmp := lk.tmp
	if tmp == "" {
		if tmp, err = os.MkdirTemp(filepath.Dir(out), ".deox-link-"); err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		lk.out = filepath.Join(tmp, filepath.Base(out))
		lk.dest, lk.tmp = out, tmp
	}
	exports := cgen.LibraryExports(info)
	var list string
	args := append([]string{}, link...)
	if tc.target.IsOS("darwin") {
		for _, e := range exports {
			list += "_" + e + "\n"
		}
		args = append(args, "-dynamiclib", "-Wl,-install_name,@rpath/"+filepath.Base(out), "-Wl,-exported_symbols_list,"+filepath.Join(tmp, "exports"))
		if !tc.target.IsOS("ios") {
			// Deprecated on iOS, where what the library calls is linked
			// with it.
			args = append(args, "-Wl,-undefined,dynamic_lookup")
		}
	} else {
		list = "{\n\tglobal:\n"
		for _, e := range exports {
			list += "\t\t" + e + ";\n"
		}
		list += "\tlocal: *;\n};\n"
		// -z nodelete: once opened, the library stays mapped, whatever
		// dlclose says (#2272). Its runtime's workers and timer, started
		// by the first call, never stop (docs/mobile.md, "Stopping"), and
		// a host that closed it, as a plug-in host does on a rescan, died
		// of them running in unmapped text. ld64 has no such flag; on
		// macOS a dylib stayed mapped after dlclose all the same
		// (TestCSharedUnload, on the apple workflow).
		args = append(args, "-shared", "-Wl,-soname,"+filepath.Base(out), "-Wl,--version-script,"+filepath.Join(tmp, "exports"), "-Wl,-z,nodelete")
	}
	if err := os.WriteFile(filepath.Join(tmp, "exports"), []byte(list), 0o644); err != nil {
		return err
	}
	args = append(append(append(args, "-o", lk.out), objects...), libFlags...)
	_, linkArgs, err := target.LinkFlags(libs)
	if err != nil {
		return err
	}
	for _, a := range linkArgs {
		if a != "-lm" {
			args = append(args, a)
		}
	}
	args = append(append(args, "-lm"), linkerFlags(tc, tc.target.LDFlags())...)
	for _, f := range ldFlags {
		if f != "-pie" {
			args = append(args, f)
		}
	}
	linkErr := tc.run("link", "", args)
	if err := lk.finish(linkErr == nil); err != nil {
		return err
	}
	if linkErr != nil {
		return fmt.Errorf("linking the shared library failed")
	}
	return writeOutput(filepath.Join(filepath.Dir(out), base+".h"), []byte(hdr), 0o644)
}

// archiver is the program that writes the target's archives: $AR, else
// zig's for a zig build, the NDK's llvm-ar for an NDK one, the SDK's
// for an iOS one, llvm-ar for
// another target when it is installed (it writes every format), else
// the system's ar.
func archiver(tc toolchain) []string {
	if ar := os.Getenv("AR"); ar != "" {
		return []string{ar}
	}
	if tc.kind == "zig" {
		return []string{"zig", "ar"}
	}
	if tc.kind == "xcode" {
		return []string{"xcrun", "--sdk", iosSDK(tc.target), "ar"}
	}
	if tc.kind == "ndk" {
		return []string{filepath.Join(filepath.Dir(tc.cc[0]), "llvm-ar")}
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
