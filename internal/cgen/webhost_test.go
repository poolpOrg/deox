package cgen

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/jsstrip"
)

// TestWebHostFor holds the two hosts deox web writes to what each page
// needs (#1463): a page built with -jspi gets the -jspi run loop, and
// any other gets neither it nor any name of JSPI's, but a refusal of a
// -jspi module. That both run is cmd/deox's: TestWeb runs the host of
// a page built without -jspi under node, and TestWebJSPI the other.
func TestWebHostFor(t *testing.T) {
	open, close := 0, 0
	for _, line := range strings.Split(WebHost(), "\n") {
		switch strings.TrimSpace(line) {
		case "// jspi {":
			open++
		case "// jspi }":
			close++
		}
	}
	if open == 0 || open != close {
		t.Fatalf("deox_host.js has %d \"// jspi {\" and %d \"// jspi }\": the -jspi parts are not marked in pairs", open, close)
	}
	with, without := WebHostFor(true), WebHostFor(false)
	// What deox web writes: the parts chosen first, then the comments
	// stripped (jsstrip), so the marks are read before they go.
	shipped, shippedWith := jsstrip.Strip(without), jsstrip.Strip(with)
	for _, name := range []string{"Suspending", "promising", "dx_jspi_", "jspiPark"} {
		if strings.Contains(shipped, name) {
			t.Errorf("the stripped host of a page built without -jspi has %q", name)
		}
	}
	if !strings.Contains(shippedWith, "new WebAssembly.Suspending(jspiPark)") || !strings.Contains(shipped, "rebuild the page with deox web -jspi") {
		t.Errorf("stripping lost a part of the hosts")
	}
	// The host of a page with both modules: the JSPI run loop and the
	// pick (runPicked), and not the check that refuses a -jspi module.
	both := jsstrip.Strip(WebHostBoth())
	for _, name := range []string{"new WebAssembly.Suspending(jspiPark)", "runPicked", "hasJSPI"} {
		if !strings.Contains(both, name) {
			t.Errorf("the host of a page with both modules lacks %q", name)
		}
	}
	if strings.Contains(both, "rebuild the page with deox web -jspi") {
		t.Errorf("the host of a page with both modules refuses a -jspi module")
	}
	if strings.Contains(shipped, "runPicked") {
		t.Errorf("the host of a page built with -asyncify alone has runPicked")
	}
	for _, host := range []string{with, without} {
		for _, line := range strings.Split(host, "\n") {
			if t := strings.TrimSpace(line); t == "// jspi {" || t == "// jspi }" || t == "// jspi } else {" {
				goto marked
			}
		}
		continue
	marked:
		t.Errorf("a host deox web writes keeps a marking line")
	}
	for _, want := range []string{"new WebAssembly.Suspending(jspiPark)", "WebAssembly.promising(ex.dx_jspi_run)", "ex.dx_jspi_pick()"} {
		if !strings.Contains(with, want) {
			t.Errorf("the -jspi host has no %q", want)
		}
	}
	if strings.Contains(with, "its host without") {
		t.Errorf("the -jspi host refuses a -jspi module")
	}
	for _, name := range []string{"Suspending", "promising", "dx_jspi_", "jspiPark"} {
		if strings.Contains(without, name) {
			t.Errorf("the host of a page built without -jspi has %q", name)
		}
	}
	if !strings.Contains(without, "if (jspi) throw new Error(") || !strings.Contains(without, "rebuild the page with deox web -jspi, or the module without -jspi") {
		t.Errorf("the host of a page built without -jspi does not refuse a -jspi module")
	}
}

// TestWebHostOnly holds the marks deox web cuts a page's host by: each
// entry of deox_host.js's wasi object follows its "// wasi NAME" line,
// so that WebHostOnly keeps a function whole or not at all. An entry
// without its mark would stay in every page, and one under another's
// mark would go with it. That a page's host keeps what its modules
// import is cmd/deox's: TestWebJSComments reads the hosts deox web
// writes, and TestWeb runs them under node.
func TestWebHostOnly(t *testing.T) {
	var entries []string
	in := false
	for _, line := range strings.Split(WebHost(), "\n") {
		switch {
		case line == "  const wasi = {":
			in = true
		case in && line == "  };":
			in = false
		case in && strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     "):
			rest := strings.TrimPrefix(line, "    ")
			if i := strings.IndexAny(rest, "(:"); i > 0 && strings.Trim(rest[:i], "abcdefghijklmnopqrstuvwxyz_") == "" {
				entries = append(entries, rest[:i])
			}
		}
	}
	names := HostWASINames()
	if len(entries) < 30 || strings.Join(entries, " ") != strings.Join(names, " ") {
		t.Fatalf("deox_host.js's wasi object has the entries\n%v\nand the marks\n%v\nwant a \"// wasi NAME\" line before each entry, and \"// wasi }\" after the last", entries, names)
	}
	for _, host := range []string{WebHostBoth(), WebHostFor(false), WebHostFor(true)} {
		all := WebHostOnly(host, names)
		var unmarked []string
		for _, line := range strings.SplitAfter(host, "\n") {
			if !strings.HasPrefix(strings.TrimSpace(line), "// wasi ") {
				unmarked = append(unmarked, line)
			}
		}
		if all != strings.Join(unmarked, "") {
			t.Errorf("WebHostOnly with every name is not the host without its marks")
		}
		none := WebHostOnly(host, nil)
		for _, name := range names {
			if strings.Contains(none, "    "+name+"(") || strings.Contains(none, "    "+name+":") {
				t.Errorf("WebHostOnly with no names keeps %s", name)
			}
		}
		if !strings.Contains(none, "const wasi = {") || !strings.Contains(none, "wasi[imp.name]") {
			t.Errorf("WebHostOnly with no names lost the wasi object or its use")
		}
		some, kept := WebHostCut(host, []string{"fd_write", "proc_exit", "sock_accept"})
		if strings.Join(kept, " ") != "proc_exit fd_write" {
			t.Errorf("WebHostCut kept the marks %v, want [proc_exit fd_write]", kept)
		}
		if !strings.Contains(some, "    fd_write(") || !strings.Contains(some, "    proc_exit(") || strings.Contains(some, "    path_open(") {
			t.Errorf("WebHostOnly with fd_write and proc_exit kept the wrong functions")
		}
	}
	if node, err := exec.LookPath("node"); err == nil {
		dir := t.TempDir()
		for i, host := range []string{WebHostOnly(WebHostBoth(), nil), WebHostOnly(WebHostFor(false), []string{"fd_write"})} {
			file := filepath.Join(dir, fmt.Sprintf("host%d.mjs", i))
			if err := os.WriteFile(file, []byte(jsstrip.Strip(host)), 0o644); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(node, "--check", file).CombinedOutput(); err != nil {
				t.Errorf("a cut host does not parse: %v\n%s", err, out)
			}
		}
	}
}

// TestWebHostOnlyENOSYS: a module that imports a WASI function the host
// has none of (sock_accept, one of the eight) runs the same with a
// page's cut host as with the whole one: the call is ENOSYS (52), which
// the module passes to proc_exit. The module is written here byte by
// byte, since no deox program on a page imports one of the eight.
func TestWebHostOnlyENOSYS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	for _, name := range HostWASINames() {
		if name == "sock_accept" {
			t.Fatal("deox_host.js defines sock_accept: pick another of the WASI functions it has none of")
		}
	}
	str := func(s string) []byte { return append([]byte{byte(len(s))}, s...) }
	section := func(id byte, content ...[]byte) []byte {
		var b []byte
		for _, c := range content {
			b = append(b, c...)
		}
		return append([]byte{id, byte(len(b))}, b...)
	}
	const wasi = "wasi_snapshot_preview1"
	var module []byte
	module = append(module, "\x00asm\x01\x00\x00\x00"...)
	module = append(module, section(1, []byte{3,
		0x60, 3, 0x7f, 0x7f, 0x7f, 1, 0x7f, // (i32, i32, i32) -> i32: sock_accept
		0x60, 1, 0x7f, 0, // (i32): proc_exit
		0x60, 0, 0, // (): _start
	})...)
	module = append(module, section(2, []byte{2}, str(wasi), str("sock_accept"), []byte{0, 0}, str(wasi), str("proc_exit"), []byte{0, 1})...)
	module = append(module, section(3, []byte{1, 2})...)
	module = append(module, section(5, []byte{1, 0, 1})...)
	module = append(module, section(7, []byte{2}, str("memory"), []byte{2, 0}, str("_start"), []byte{0, 2})...)
	body := []byte{0, 0x41, 0, 0x41, 0, 0x41, 0, 0x10, 0, 0x10, 1, 0x0b} // proc_exit(sock_accept(0, 0, 0))
	module = append(module, section(10, []byte{1, byte(len(body))}, body)...)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.wasm"), module, 0o644); err != nil {
		t.Fatal(err)
	}
	const script = `import { run } from "./deox_host.js";
import { readFileSync } from "node:fs";
const r = await run(readFileSync(new URL("./app.wasm", import.meta.url)));
console.log(r.code);
`
	if err := os.WriteFile(filepath.Join(dir, "main.mjs"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, host string }{
		{"the whole host", jsstrip.Strip(WebHostFor(false))},
		{"the cut host", jsstrip.Strip(WebHostOnly(WebHostFor(false), []string{"proc_exit"}))},
	} {
		if err := os.WriteFile(filepath.Join(dir, "deox_host.js"), []byte(c.host), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(node, filepath.Join(dir, "main.mjs")).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != "52" {
			t.Errorf("%s: the module's sock_accept, then proc_exit, gave %q (%v), want 52, ENOSYS", c.name, out, err)
		}
	}
}
