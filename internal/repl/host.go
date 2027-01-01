package repl

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/target"
)

// Compiler builds the host of a session and the shared object of each
// input, into a directory of the build cache, each under the hash of
// what it is made of.
type Compiler struct {
	CC    []string // the C compiler and the arguments it starts with
	Flags []string // what every compile is given
	Dir   string   // where what is built is kept
	os    string
}

// HostCompiler is the Compiler for this machine, keeping what it builds
// under cache, or an error saying why a session cannot run its inputs
// here: Linux, macOS and the BSDs load shared objects, and Windows
// DLLs, each linked against the import library of the host.
func HostCompiler(cache string) (*Compiler, error) {
	t := target.Host()
	cc := os.Getenv("CC")
	if cc == "" {
		cc = target.HostCC(target.OnPath)
	}
	if _, err := exec.LookPath(cc); err != nil {
		return nil, &noCompiler{cc: cc, err: err}
	}
	// A session builds fast, and its failed checks say what they saw
	// and where, as deox run's do (deox_core.h, DX_SITES).
	flags := append(append([]string{"-std=gnu11", target.FastLevel, "-DDX_FAST"}, t.ThreadFlags()...), "-Wno-unused", "-Wno-parentheses-equality")
	if t.OS != "windows" {
		// A DLL's code is relocated when it is loaded.
		flags = append(flags, "-fPIC")
	}
	flags = append(flags, t.CFlags()...)
	return &Compiler{CC: []string{cc}, Flags: flags, Dir: filepath.Join(cache, "repl"), os: t.OS}, nil
}

// noCompiler is HostCompiler's error when the C compiler is not on
// PATH: its text is what a session says, and it unwraps to LookPath's,
// so that a test tells a compiler not installed, which it may skip on,
// from any other error, which it must fail on (#2504).
type noCompiler struct {
	cc  string
	err error
}

func (e *noCompiler) Error() string {
	return fmt.Sprintf("inputs are run through a C compiler, and %s is not on PATH", e.cc)
}

func (e *noCompiler) Unwrap() error { return e.err }

func (c *Compiler) key(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(append(append(append([]string{}, c.CC...), c.Flags...), parts...), "\x00")))
	return hex.EncodeToString(sum[:12])
}

// include is the directory of the runtime's header.
func (c *Compiler) include() (string, error) {
	h, _ := cgen.Runtime()
	dir := filepath.Join(c.Dir, "inc-"+c.key(h))
	if _, err := os.Stat(filepath.Join(dir, "deox.h")); err == nil {
		return dir, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, writeAtomic(filepath.Join(dir, "deox.h"), []byte(h))
}

// build runs the compiler on sources to make out, unless out is made.
func (c *Compiler) build(out string, args []string) error {
	if _, err := os.Stat(out); err == nil {
		return nil
	}
	tmp := tmpName(out)
	argv := append(append(append(append([]string{}, c.CC[1:]...), c.Flags...), "-o", tmp), args...)
	if msg, err := exec.Command(c.CC[0], argv...).CombinedOutput(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("%s: %v\n%s", c.CC[0], err, msg)
	}
	return os.Rename(tmp, out)
}

// Host builds the host executable: the runtime and the loop of
// runtime/deox_repl.c, its symbols exported to what it loads.
func (c *Compiler) Host() (string, error) {
	h, rt := cgen.Runtime()
	loop := cgen.REPLHost()
	// The link's flags in the key too: a host linked before they bound
	// every symbol at start-up is not reused (#1510).
	exe := filepath.Join(c.Dir, "host-"+c.key(h, rt, loop, strings.Join(target.Host().LDFlags(), " ")))
	if c.os == "windows" {
		exe += ".exe"
	}
	if _, err := os.Stat(exe); err == nil {
		return exe, nil
	}
	inc, err := c.include()
	if err != nil {
		return "", err
	}
	src, err := os.MkdirTemp(c.Dir, "host-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(src)
	for name, text := range map[string]string{"deox.c": rt, "deox_repl.c": loop} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(text), 0o644); err != nil {
			return "", err
		}
	}
	args := []string{"-I", inc, filepath.Join(src, "deox.c"), filepath.Join(src, "deox_repl.c"), "-lm"}
	switch c.os {
	case "darwin":
		args = append(args, target.Host().LDFlags()...)
	case "windows":
		return exe, c.windowsHost(exe, src, args)
	default:
		// Every symbol bound at start-up, so that no first call into
		// the C library leaves a secret's words in the resolver's frame
		// (target.LDFlags, #1510).
		args = append(args, "-rdynamic", "-ldl")
		args = append(args, target.Host().LDFlags()...)
	}
	if err := c.build(exe, args); err != nil {
		return "", fmt.Errorf("building the session's host: %w", err)
	}
	return exe, nil
}

// windowsHost links the host for Windows, with the import library of
// what it exports, implib(exe), which each input's DLL links against: a
// DLL leaves no symbol undefined. The library names the module it is of
// by the name it was linked under, so both are made under their own
// names in src, and the library is renamed into place before the
// executable, whose being there says both are.
func (c *Compiler) windowsHost(exe, src string, args []string) error {
	out := filepath.Join(src, filepath.Base(exe))
	lib := filepath.Join(src, filepath.Base(implib(exe)))
	args = append(args, target.Host().LDFlags()...)
	args = append(args, "-Wl,--export-all-symbols", "-Wl,--out-implib,"+lib)
	argv := append(append(append(append([]string{}, c.CC[1:]...), c.Flags...), "-o", out), args...)
	if msg, err := exec.Command(c.CC[0], argv...).CombinedOutput(); err != nil {
		return fmt.Errorf("building the session's host: %s: %v\n%s", c.CC[0], err, msg)
	}
	if err := os.Rename(lib, implib(exe)); err != nil {
		return err
	}
	return os.Rename(out, exe)
}

// implib is the import library of the Windows host at exe.
func implib(exe string) string { return exe + ".a" }

// Input builds the shared object of an input's C unit, linked against
// libs, whose symbols of the runtime the host gives it when it loads.
func (c *Compiler) Input(unit string, libs []string) (string, error) {
	h, _ := cgen.Runtime()
	ext, parts := ".so", append([]string{h, unit}, libs...)
	var host string
	if c.os == "windows" {
		var err error
		if host, err = c.Host(); err != nil {
			return "", err
		}
		ext, parts = ".dll", append(parts, host)
	}
	so := filepath.Join(c.Dir, "in-"+c.key(parts...)+ext)
	if _, err := os.Stat(so); err == nil {
		return so, nil
	}
	inc, err := c.include()
	if err != nil {
		return "", err
	}
	src := tmpName(strings.TrimSuffix(so, ext)) + ".c"
	if err := os.WriteFile(src, []byte(unit), 0o644); err != nil {
		return "", err
	}
	defer os.Remove(src)
	pkgCFlags, linkArgs, err := target.LinkFlags(libs)
	if err != nil {
		return "", err
	}
	args := append([]string{"-I", inc}, pkgCFlags...)
	args = append(args, src)
	switch c.os {
	case "darwin":
		args = append(args, "-bundle", "-undefined", "dynamic_lookup")
	case "windows":
		// What the unit calls of the runtime is the host's, through its
		// import library; dx_repl_enter is what the host looks up.
		args = append(args, "-shared", implib(host), "-Wl,--export-all-symbols")
	default:
		// libm is the input's own: the host, linked --as-needed, need
		// not load it.
		args = append(args, "-shared", "-lm")
	}
	args = append(args, linkArgs...)
	if c.os == "windows" {
		args = append(args, target.Host().LDFlags()...)
	}
	if err := c.build(so, args); err != nil {
		return "", fmt.Errorf("building the input: %w", err)
	}
	return so, nil
}

// tmpName is where path is made before it is renamed into place: other
// sessions, and other processes, may be making the same.
func tmpName(path string) string {
	return fmt.Sprintf("%s.%d.%d.tmp", path, os.Getpid(), tmpN.Add(1))
}

var tmpN atomic.Int64

func writeAtomic(path string, data []byte) error {
	tmp := tmpName(path)
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// host is the process that holds a session's values and runs its inputs
// (runtime/deox_repl.c), with the pipes it reads its commands from and
// writes its replies to.
type host struct {
	cmd *exec.Cmd
	w   *os.File
	r   *bufio.Reader
	rf  *os.File

	// streams are the program's standard output and error when the
	// session captures them (deox repl -json), nil otherwise.
	streams []*stream
}

// Output is what the program wrote on one of its streams, "stdout" or
// "stderr", during an input.
type Output struct {
	Stream string
	Text   string
}

// outputMark is what a capturing host writes on its standard output and
// error after each input, once it has flushed them, and before its
// reply: what came before it is the input's.
const outputMark = "\x1edeox-repl\x1e"

// stream is one of the program's streams, read as it is written, and
// handed over an input at a time.
type stream struct {
	name string
	ch   chan chunk
	done bool
}

type chunk struct {
	text string
	eof  bool
}

func readStream(f *os.File, ch chan<- chunk) {
	var buf []byte
	tmp := make([]byte, 32<<10)
	for {
		n, err := f.Read(tmp)
		buf = append(buf, tmp[:n]...)
		for {
			i := strings.Index(string(buf), outputMark)
			if i < 0 {
				break
			}
			ch <- chunk{text: string(buf[:i])}
			buf = buf[i+len(outputMark):]
		}
		if err != nil {
			ch <- chunk{text: string(buf), eof: true}
			f.Close()
			return
		}
	}
}

// output is what the program wrote since the last input: up to the
// mark on each stream, or to its end when the host ended.
func (h *host) output() []Output {
	var out []Output
	for _, st := range h.streams {
		if st.done {
			continue
		}
		c := <-st.ch
		st.done = c.eof
		if c.text != "" {
			out = append(out, Output{Stream: st.name, Text: c.text})
		}
	}
	return out
}

// rest is what the program wrote until its streams ended.
func (h *host) rest() []Output {
	var out []Output
	for _, st := range h.streams {
		for !st.done {
			c := <-st.ch
			st.done = c.eof
			if c.text != "" {
				out = append(out, Output{Stream: st.name, Text: c.text})
			}
		}
	}
	return out
}

// startHost starts the host at exe, its standard output and error those
// given, or, when capture, pipes the session reads (host.output), with
// no standard input: the driver's is the protocol's.
func startHost(exe string, stdout, stderr *os.File, capture bool) (*host, error) {
	var streams []*stream
	stdin := os.Stdin
	if capture {
		var err error
		if stdin, err = os.Open(os.DevNull); err != nil {
			return nil, err
		}
		defer stdin.Close()
		ends := []**os.File{&stdout, &stderr}
		for i, name := range []string{"stdout", "stderr"} {
			r, w, err := os.Pipe()
			if err != nil {
				return nil, err
			}
			defer w.Close()
			*ends[i] = w
			st := &stream{name: name, ch: make(chan chunk, 16)}
			streams = append(streams, st)
			go readStream(r, st.ch)
		}
	}
	cr, cw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	rr, rw, err := os.Pipe()
	if err != nil {
		cr.Close()
		cw.Close()
		return nil, err
	}
	cmd := exec.Command(exe)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	if capture {
		cmd.Env = append(os.Environ(), "DEOX_REPL_MARK=1")
	}
	err = passPipes(cmd, cr, rw)
	if err == nil {
		err = cmd.Start()
	}
	cr.Close()
	rw.Close()
	if err != nil {
		cw.Close()
		rr.Close()
		return nil, fmt.Errorf("starting the session's host: %w", err)
	}
	return &host{cmd: cmd, w: cw, r: bufio.NewReader(rr), rf: rr, streams: streams}, nil
}

// outcome is what running an input came to.
type outcome int

const (
	ran    outcome = iota // the input ran
	failed                // it returned an error, which the host printed
	ended                 // the host ended: a panic, or a signal
)

// shownValue is what an input showed of a value: its text, and the
// map of its mime_bundle method, a MIME type to its data, when its
// type has one.
type shownValue struct {
	text string
	data map[string]string
}

// run loads and runs the shared object at so, and returns what it
// showed.
func (h *host) run(so string) ([]shownValue, outcome, error) {
	if _, err := fmt.Fprintf(h.w, "run %s\n", so); err != nil {
		return nil, ended, nil
	}
	var shown []shownValue
	payload := func(line, word string) ([]byte, error) {
		n, err := strconv.Atoi(strings.TrimPrefix(line, word))
		if err != nil || n < 0 || n > 64<<20 {
			return nil, fmt.Errorf("the host's reply %q", line)
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(h.r, buf); err != nil {
			return nil, nil
		}
		return buf, nil
	}
	for {
		line, err := h.r.ReadString('\n')
		if err != nil {
			return shown, ended, nil
		}
		line = strings.TrimSuffix(line, "\n")
		switch {
		case line == "ok":
			return shown, ran, nil
		case line == "err":
			return shown, failed, nil
		case strings.HasPrefix(line, "load "):
			return shown, failed, fmt.Errorf("loading the input: %s", strings.TrimPrefix(line, "load "))
		case strings.HasPrefix(line, "show "):
			buf, err := payload(line, "show ")
			if buf == nil {
				return shown, ended, err
			}
			shown = append(shown, shownValue{text: string(buf)})
		case strings.HasPrefix(line, "display "):
			buf, err := payload(line, "display ")
			if buf == nil {
				return shown, ended, err
			}
			data, ok := displayFields(buf)
			if !ok || len(shown) == 0 {
				return shown, ended, fmt.Errorf("the host's reply %q", line)
			}
			shown[len(shown)-1].data = data
		default:
			return shown, ended, fmt.Errorf("the host's reply %q", line)
		}
	}
}

// displayFields reads what dx_repl_display sent: fields, each its
// length, a newline and its bytes, a key and its value in turn.
func displayFields(b []byte) (map[string]string, bool) {
	m := map[string]string{}
	var fields []string
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			return nil, false
		}
		n, err := strconv.Atoi(string(b[:i]))
		if err != nil || n < 0 || n > len(b)-i-1 {
			return nil, false
		}
		fields = append(fields, string(b[i+1:i+1+n]))
		b = b[i+1+n:]
	}
	if len(fields)%2 != 0 {
		return nil, false
	}
	for i := 0; i < len(fields); i += 2 {
		m[fields[i]] = fields[i+1]
	}
	return m, true
}

// quit ends the session: every input returns, the last first, dropping
// its values, and the host exits.
func (h *host) quit() ([]Output, error) {
	fmt.Fprintln(h.w, "quit")
	h.w.Close()
	out := h.rest()
	err := h.cmd.Wait()
	h.rf.Close()
	return out, err
}

// interrupt sends the host an interrupt, which ends it.
func (h *host) interrupt() {
	if h.cmd.Process != nil {
		interruptProcess(h.cmd.Process)
	}
}
