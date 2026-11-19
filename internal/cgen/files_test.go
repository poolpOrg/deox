package cgen

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/poolpOrg/aljunalang/internal/checker"
)

const filesWant = "14 4 456 6 120 5 7 true 1 5 true\n" +
	"File exists true false false\n" +
	"false true\n" +
	"2 true true true true\n" +
	"data:file hard:file pipe:fifo soft:link sub:dir \n" +
	"true temp 600 true 700\n" +
	"two 640 600 7\n"

// filesTools compiles testdata/files.aj under each backend there is.
func filesTools(t *testing.T) map[string]string {
	t.Helper()
	needCC(t)
	src, err := os.ReadFile("testdata/files.aj")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "files.aj", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	tools := map[string]string{"C": compileC(t, c)}
	if _, err := exec.LookPath(clangPath()); err != nil {
		t.Log("no clang: the LLVM backend is not run")
		return tools
	}
	bc, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatalf("the LLVM backend: %v", err)
	}
	tools["LLVM"] = compileLLVM(t, bc, ll)
	return tools
}

// wholeFile reports whether data is one of the two contents the
// rewriter alternates between, complete.
func wholeFile(data []byte) bool {
	switch len(data) {
	case 300000:
		return bytes.Count(data, []byte{'a'}) == len(data)
	case 700001:
		return bytes.Count(data, []byte{'b'}) == len(data)
	}
	return false
}

// TestFiles: the file builtins of std/os under both backends
// (positioned reads and writes, seek, truncate, sync, stat of an open
// file, locks, owners, hard links, named pipes, read_dir with kinds,
// temporary names, write_file_atomic), and what write_file_atomic is
// for: while one process replaces a file over and over, another that
// reads it never finds it missing, empty or partial, and when the
// writer is killed at an arbitrary moment the file is one of the two
// contents, whole.
func TestFiles(t *testing.T) {
	tools := filesTools(t)
	for backend, bin := range tools {
		dir := t.TempDir()
		out, err := exec.Command(bin, "tour", dir).CombinedOutput()
		if err != nil || string(out) != filesWant {
			t.Errorf("%s backend: got %q, %v, want %q", backend, out, err, filesWant)
		}
	}
	bin := tools["C"]
	dir := t.TempDir()
	path := filepath.Join(dir, "state")
	if err := os.WriteFile(path, bytes.Repeat([]byte{'a'}, 300000), 0o644); err != nil {
		t.Fatal(err)
	}
	// A reader beside a writer.
	w := exec.Command(bin, "rewrite", path)
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	seen := map[int]int{}
	deadline := time.Now().Add(20 * time.Second)
	for reads := 0; reads < 400 || len(seen) < 2; reads++ {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("read %d: the file is not there: %v", reads, err)
			break
		}
		if !wholeFile(data) {
			t.Errorf("read %d: a file of %d bytes that is neither content whole", reads, len(data))
			break
		}
		seen[len(data)]++
		if time.Now().After(deadline) {
			t.Errorf("after %d reads the writer has shown %d of its two contents", reads, len(seen))
			break
		}
	}
	w.Process.Kill()
	w.Wait()
	// A writer killed at any moment.
	for i := 0; i < 25; i++ {
		w := exec.Command(bin, "rewrite", path)
		if err := w.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Duration(3+i*2) * time.Millisecond)
		w.Process.Signal(syscall.SIGKILL)
		w.Wait()
		data, err := os.ReadFile(path)
		if err != nil || !wholeFile(data) {
			t.Fatalf("kill %d: the file is %d bytes, %v: not one of the two contents whole", i, len(data), err)
		}
		// What a kill may leave behind is a temporary file beside
		// the path, never under its name.
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.Name() != "state" && !strings.HasPrefix(e.Name(), ".state.") {
				t.Errorf("kill %d: left %s behind", i, e.Name())
			}
			if e.Name() != "state" {
				os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
}
