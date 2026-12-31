package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestAbsPathFlags: each form of a path flag gets its relative value
// joined to the directory deox runs from, and nothing else changes
// (#2420): an absolute value, one the compiler reads against the
// sysroot ("=…", "$SYSROOT…"), "-" and every other flag stay as written.
// A file of -include or -imacros is resolved only where the directory
// holds it: elsewhere the compiler finds it along the -I chain.
func TestAbsPathFlags(t *testing.T) {
	wd := t.TempDir()
	for _, name := range []string{"rel.h", "m.h", "p.pch", "my.specs", "plug.so"} {
		if err := os.WriteFile(filepath.Join(wd, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []struct{ in, want string }{
		{"-I inc", "-I /w/inc"},
		{"-Iinc", "-I/w/inc"},
		{"-isystem sys", "-isystem /w/sys"},
		{"-isystemsys", "-isystem/w/sys"},
		{"-iquote q -idirafter a", "-iquote /w/q -idirafter /w/a"},
		{"-isysroot root", "-isysroot /w/root"},
		{"-include rel.h", "-include /w/rel.h"},
		{"-imacros m.h", "-imacros /w/m.h"},
		{"-I inc -include only.h", "-I /w/inc -include only.h"},
		{"-B bin -Bb2 --sysroot sr2", "-B /w/bin -B/w/b2 --sysroot /w/sr2"},
		{"-include-pch p.pch -include-pch gone.pch", "-include-pch /w/p.pch -include-pch gone.pch"},
		{"-specs=my.specs -specs=nosys.specs -fplugin=plug.so -fplugin=annobin", "-specs=/w/my.specs -specs=nosys.specs -fplugin=/w/plug.so -fplugin=annobin"},
		{"-iprefix pre/ -iwithprefix inc", "-iprefix pre/ -iwithprefix inc"},
		{"-fprofile-use=p.profdata", "-fprofile-use=/w/p.profdata"},
		{"-fprofile-instr-use=i -fprofile-sample-use=s", "-fprofile-instr-use=/w/i -fprofile-sample-use=/w/s"},
		{"-fsanitize-ignorelist=ig.txt -fsanitize-blacklist=b.txt", "-fsanitize-ignorelist=/w/ig.txt -fsanitize-blacklist=/w/b.txt"},
		{"--sysroot=sr", "--sysroot=/w/sr"},
		{"-I /abs -include /abs.h", "-I /abs -include /abs.h"},
		{"-I=inc -I$SYSROOT/inc -I-", "-I=inc -I$SYSROOT/inc -I-"},
		{"-fprofile-use -g -O2 -DX=inc -Wall", "-fprofile-use -g -O2 -DX=inc -Wall"},
		{"-include", "-include"},
		{"-I ../up", "-I /up"},
	} {
		got := strings.Join(absPathFlags(strings.Fields(r.in), wd), " ")
		if want := strings.ReplaceAll(strings.ReplaceAll(r.want, "/w/", wd+"/"), "/up", filepath.Dir(wd)+"/up"); got != want {
			r.want = want
			t.Errorf("%q: got %q, want %q", r.in, got, r.want)
		}
	}
	if in := []string{"-I", "inc"}; !slices.Equal(in, []string{"-I", "inc"}) || absPathFlags(in, wd)[1] != wd+"/inc" || in[1] != "inc" {
		t.Errorf("absPathFlags changed its input, or did not resolve it")
	}
}

// TestResponseFiles: a word @FILE of $DEOX_CFLAGS is FILE's words, as
// gcc's libiberty reads a response file, so that the cache's keys hold
// what it says (#2426): white space splits, a quote holds white space,
// a backslash takes the next character as it is, a file names another,
// and a file that cannot be read, or one past the depth a file naming
// itself reaches, leaves its word.
func TestResponseFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	inner := write("inner.rsp", "-DINNER=1\n")
	outer := write("outer.rsp", "-include \"/a b/x.h\"\t-DQ='two words' -DESC=a\\ b\n@"+inner+"\n\n")
	self := write("self.rsp", "-DSELF @"+filepath.Join(dir, "self.rsp"))
	for _, c := range []struct {
		in, want []string
	}{
		{[]string{"-O2", "@" + outer, "-g"}, []string{"-O2", "-include", "/a b/x.h", "-DQ=two words", "-DESC=a b", "-DINNER=1", "-g"}},
		{[]string{"@" + filepath.Join(dir, "missing.rsp")}, []string{"@" + filepath.Join(dir, "missing.rsp")}},
		{[]string{"@"}, []string{"@"}},
	} {
		if got := expandResponseFiles(c.in, 0); !slices.Equal(got, c.want) {
			t.Errorf("expandResponseFiles(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	got := expandResponseFiles([]string{"@" + self}, 0)
	if len(got) != responseDepth+1 || got[len(got)-1] != "@"+self || got[0] != "-DSELF" {
		t.Errorf("a response file naming itself: %d words %q, want %d -DSELF and its own word last", len(got), got, responseDepth)
	}
	t.Setenv("DEOX_CFLAGS", "@"+inner)
	if got := userCFlags(); !slices.Equal(got, []string{"-DINNER=1"}) {
		t.Errorf("userCFlags with DEOX_CFLAGS=@%s: %q", inner, got)
	}
}

// TestSearchDirsIncludeEnv: $CPATH's directories are searched after the
// -I's and $C_INCLUDE_PATH's after the -isystem's, an empty element
// being the compiler's own directory (#2426); either set keys objects by
// what their compiles read, with no path among the flags.
func TestSearchDirsIncludeEnv(t *testing.T) {
	sep := string(filepath.ListSeparator)
	t.Setenv("DEOX_CFLAGS", "-O2")
	t.Setenv("CPATH", "c1"+sep+sep+"c2")
	t.Setenv("C_INCLUDE_PATH", "s1")
	got := searchDirs([]string{"-isystem", "sys", "-I", "inc", "-idirafter", "late", "-iquote", "q"})
	if want := []string{"q", "inc", "c1", ".", "c2", "sys", "s1", "late"}; !slices.Equal(got, want) {
		t.Errorf("searchDirs = %q, want %q", got, want)
	}
	if !depKeyed() {
		t.Errorf("depKeyed is false with CPATH and C_INCLUDE_PATH set")
	}
	t.Setenv("CPATH", "")
	t.Setenv("C_INCLUDE_PATH", "")
	if depKeyed() {
		t.Errorf("depKeyed is true with DEOX_CFLAGS=-O2 and no include variable")
	}
	if got := cflagsSearchDirs([]string{"-I", "inc"}, nil, nil); !slices.Equal(got, []string{"inc"}) {
		t.Errorf("cflagsSearchDirs with no variable: %q", got)
	}
}
