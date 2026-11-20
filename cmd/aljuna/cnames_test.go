package main

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/target"
)

// TestStreamNamedFields builds a program whose structs have fields
// named stdin, stdout and stderr, and uses std/process, which has two:
// the names are macros in every C library but glibc, so this is run
// against musl as well where musl-gcc is installed, which also makes it
// the test of a cross build through $CC that is run.
func TestStreamNamedFields(t *testing.T) {
	t.Parallel()
	const want = "in out err\n6 0\n"
	cache := sharedCache(t)
	type build struct {
		name  string
		env   []string
		flags []string
	}
	builds := []build{{name: "native"}}
	if h := target.Host(); h.OS == "linux" && !isMusl(t) {
		if _, err := exec.LookPath("musl-gcc"); err == nil {
			builds = append(builds, build{name: "musl", env: []string{"CC=musl-gcc"}, flags: []string{"-target", "linux-musl/" + h.Arch}})
		} else {
			t.Log("musl-gcc is not installed: the musl build is not tested")
		}
	}
	for _, b := range builds {
		for _, backend := range []string{"c", "llvm"} {
			if backend == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					continue
				}
			}
			bin := filepath.Join(t.TempDir(), "cnames")
			args := append([]string{"build", "-backend=" + backend}, b.flags...)
			args = append(args, "-o", bin, "testdata/cnames.aj")
			if out, err := aljuna(t, cache, b.env, args...); err != nil {
				t.Errorf("%s, %s backend: %v\n%s", b.name, backend, err, out)
				continue
			}
			got, err := exec.Command(bin).CombinedOutput()
			if err != nil || string(got) != want {
				t.Errorf("%s, %s backend: %v\ngot  %q\nwant %q", b.name, backend, err, got, want)
			}
		}
	}
}
