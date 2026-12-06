package cgen

import (
	"debug/elf"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestTLSLinkedOnlyWhenImported checks the promise std/crypto/tls is in the
// standard library under: its `link "ssl"` reaches a program that
// imports tls or https and no other, so the library and plain-HTTP
// programs build and run on a machine without OpenSSL.
func TestTLSLinkedOnlyWhenImported(t *testing.T) {
	needCC(t)
	plain := []byte(`import "net/http"
import "net"
import "task"

fn hello(req: http.Request) -> http.Response {
    return http.response(200, "hello")
}

fn serve(l: own net.Listener) {
    discard http.serve_fn(l, hello)
}

fn main() -> Result[(), http.Error] {
    let l = net.listen("127.0.0.1:0")?
    let base = "http://" + l.addr()
    let server = task.group()
    let mut slot = Some(l)
    server.start(fn() {
        if let Some(l) = slot.take() { serve(l) }
    })
    println(http.get(base + "/")?.body)
    match http.get("https://localhost/") {
        Ok(_)  => println("spoke https")
        Err(e) => println(e.message())
    }
    return Ok(())
}
`)
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "plain.dx", plain)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	if libs := Links(info); slices.Contains(libs, "ssl") || slices.Contains(libs, "crypto") {
		t.Errorf("a program that imports http alone links %v", libs)
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if strings.Contains(c, "SSL_") {
		t.Errorf("the C of a program that imports http alone mentions OpenSSL")
	}
	bin := compileC(t, c, Links(info)...)
	if runtime.GOOS == "linux" {
		f, err := elf.Open(bin)
		if err != nil {
			t.Fatalf("reading the executable: %v", err)
		}
		needed, err := f.ImportedLibraries()
		f.Close()
		if err != nil {
			t.Fatalf("reading the executable's libraries: %v", err)
		}
		for _, lib := range needed {
			if strings.Contains(lib, "ssl") || strings.Contains(lib, "crypto") {
				t.Errorf("the executable needs %s at run time", lib)
			}
		}
	}
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	if want := "hello\nhttp: unsupported scheme https: the https package fetches it\n"; string(out) != want {
		t.Errorf("output %q, want %q", out, want)
	}

	// The other direction, checked without linking, so that it holds on
	// a machine without the library too.
	secure := []byte(`import "net/https"

fn main() {
    match https.get("https://localhost/") {
        Ok(resp) => println(resp.body)
        Err(e)   => println(e.message())
    }
}
`)
	info, errs = checker.Check(checker.Config{StdRoot: "../../std"}, "secure.dx", secure)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	if libs := Links(info); !slices.Contains(libs, "ssl") || !slices.Contains(libs, "crypto") {
		t.Errorf("a program that imports https links %v, without ssl and crypto", libs)
	}
}
