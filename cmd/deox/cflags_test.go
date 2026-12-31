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
