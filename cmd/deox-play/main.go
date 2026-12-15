// Command deox-play is the compile service behind the website's
// playground: the page posts a deox program, the service runs
// `deox web` on it and answers with the WebAssembly module the page
// then runs in the browser with the host that /api/host.js serves. It
// shells out to the deox binary rather than importing the compiler, so
// the compiler on PATH is the one the playground shows, and a crash in
// it is a 4xx and not a dead service.
//
// POST /api/test takes an exercise of the course (docs/course.md): a
// package's files as JSON, its starter and its tests, which the service
// builds with `deox web -test` into a module the page runs with
// /api/deox_test.js, each test in a fresh instance.
//
// From the repository's root, with a deox on PATH that can build for
// wasi/wasm32:
//
//	go run ./cmd/deox-play -htdocs htdocs
//
// serves the site's static files and the API from one process, which
// is enough to preview the playground. Without -htdocs only the API is
// served, for a site hosted elsewhere: every /api/ response allows any
// origin.
//
// The toolchain is `deox web`'s (internal/wasmbuild): clang with a
// WebAssembly target and wasm-ld, a wasi-libc sysroot named by
// $WASI_SYSROOT (or where wasmbuild looks for one), and binaryen's
// wasm-opt, wasm-as and wasm-merge for programs with tasks. The service
// inherits its environment and passes it on as is.
//
// It compiles untrusted source with clang on the machine. In production
// it should run as an unprivileged user in a container, with the
// timeout, the source size and the job count kept on, and the
// container's own limits on memory and processes.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/poolpOrg/deox"
	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/jsstrip"
)

// options is what main reads from the flags and newServer builds from,
// so a test can build a server around a fake compiler.
type options struct {
	Deox      string        // the compiler binary
	Htdocs    string        // static files to serve at /, none when empty
	Timeout   time.Duration // wall clock per compile
	MaxSource int64         // the largest source accepted, in bytes
	Jobs      int           // compiles at once
	Cache     int           // compiled programs kept in memory
	Revision  string        // the file that holds the commit the compiler was built from
	Log       *log.Logger   // one line per API request; log.Default when nil
	SlotWait  time.Duration // how long a build waits for a slot; slotWait when 0
	// Warm is a directory of page programs, one a subdirectory, that the
	// service builds into its cache in the background and keeps there,
	// so that the menu's first click on one is a hit; none when empty.
	// WarmAfter is how long the first pass waits for the service's first
	// build to end before it starts all the same, WarmEvery how often it
	// looks again for programs that changed; warmAfter and warmEvery
	// when 0.
	Warm                 string
	WarmAfter, WarmEvery time.Duration
	// StdJS is the standard library's JavaScript by its path under js/,
	// the only JavaScript a page program may come with; the compiler's
	// own copy (deox.StdJS) when nil.
	StdJS map[string][]byte
	// Commit is the commit this service was built from, and
	// CompilerCommit the one its compiler says it was: both stated by
	// /api/health when they are commits, so that a service and a
	// compiler of two builds show.
	Commit, CompilerCommit string
}

// commit is set by update-playground (-ldflags -X main.commit=...).
var commit string

// slotWait bounds how long a compile waits for one of the -jobs slots
// before it is refused: long enough to ride out a burst, short enough
// that the page's spinner means something.
const slotWait = 10 * time.Second

// The warm-up's waits (options.Warm): the first pass starts once the
// service's first build has ended, which after a deploy is the
// updater's check, so that it never holds the slot the check waits on,
// or after warmAfter all the same; and it looks again every warmEvery
// for a program whose files changed, as a commit that moves only
// examples/ changes them without a restart.
const (
	warmAfter = time.Minute
	warmEvery = 5 * time.Minute
)

func main() {
	var o options
	addr := flag.String("addr", ":8484", "listen address")
	flag.StringVar(&o.Deox, "deox", "deox", "the deox compiler binary")
	flag.StringVar(&o.Htdocs, "htdocs", "", "serve this directory's static files at /")
	flag.DurationVar(&o.Timeout, "timeout", 30*time.Second, "wall clock per compile")
	flag.Int64Var(&o.MaxSource, "max-source", 65536, "largest source accepted, in bytes")
	flag.IntVar(&o.Jobs, "jobs", 2, "compiles at once")
	flag.IntVar(&o.Cache, "cache", 128, "compiled programs kept in memory")
	flag.StringVar(&o.Warm, "warm", "", "build each page program under this directory, one a subdirectory, into the cache in the background, and keep it there")
	flag.StringVar(&o.Revision, "revision", "", "the file that holds the commit the compiler was built from (REVISION beside the binary's directory)")
	flag.Parse()
	if o.Revision == "" {
		// deploy/update-playground.sh installs this binary in
		// /opt/deox/bin and writes /opt/deox/REVISION when a build of
		// main is in place.
		if exe, err := os.Executable(); err == nil {
			o.Revision = filepath.Join(filepath.Dir(filepath.Dir(exe)), "REVISION")
		}
	}
	o.Log = log.New(os.Stderr, "", log.LstdFlags)
	o.Commit = commit
	o.CompilerCommit = compilerCommit(o.Deox)
	// The write timeout covers a compile that waits for a slot and then
	// runs to its timeout; the header timeout is what keeps an idle
	// client from holding a connection open for nothing.
	srv := &http.Server{
		Addr:              *addr,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      o.Timeout + slotWait + 15*time.Second,
		IdleTimeout:       60 * time.Second,
	}
	// The listener first, so that the warm-up newServer starts in the
	// background never delays the service.
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		o.Log.Fatal(err)
	}
	srv.Handler = newServer(o)
	o.Log.Printf("deox-play: listening on %s, compiling with %s", *addr, o.Deox)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		o.Log.Fatal(err)
	}
}

// server is the API's state: the compile slots, the cache, and the
// options they were built from.
type server struct {
	opts  options
	slots chan struct{}
	cache *wasmCache
	log   *log.Logger
	// What the service has done since it started, for /api/health: the
	// builds it ran, those it stopped at the timeout, and the requests
	// it refused because every slot stayed taken. They say whether one
	// slot and 20 s are enough before either is changed.
	started                  time.Time
	builds, timeouts, busies atomic.Int64
	// The warm-up's page programs built and kept, and those it could
	// not read or build; firstBuild is closed when the first build ends.
	warmed, warmFailed atomic.Int64
	firstBuild         chan struct{}
	firstBuildOnce     sync.Once
	// js is what /api/js/VERSION/ serves (servedJS), and jsVersion the
	// version of that set, in its URLs.
	js        map[string][]byte
	jsVersion string
}

// newServer returns the handler for the API, and for the static files
// when options name a directory.
func newServer(o options) http.Handler {
	if o.Jobs < 1 {
		o.Jobs = 1
	}
	if o.Log == nil {
		o.Log = log.Default()
	}
	if o.SlotWait == 0 {
		o.SlotWait = slotWait
	}
	if o.StdJS == nil {
		o.StdJS = deox.StdJS()
	}
	js := servedJS(o.StdJS)
	if o.WarmAfter == 0 {
		o.WarmAfter = warmAfter
	}
	if o.WarmEvery == 0 {
		o.WarmEvery = warmEvery
	}
	s := &server{opts: o, slots: make(chan struct{}, o.Jobs), cache: newWasmCache(o.Cache), log: o.Log, started: time.Now(), js: js, jsVersion: jsVersion(js),
		firstBuild: make(chan struct{})}
	if o.Warm != "" {
		go s.warm()
	}
	mux := http.NewServeMux()
	mux.Handle("/api/compile", s.api(s.compile))
	mux.Handle("/api/js/", s.api(s.stdJS))
	mux.Handle("/api/fmt", s.api(s.format))
	mux.Handle("/api/test", s.api(s.test))
	// The host and the test runner at fixed paths, for a page from
	// before they were versioned (/api/js/VERSION/deox_host.js); not
	// kept, so that a page never pairs a module with an older host.
	mux.Handle("/api/host.js", s.api(s.hostJS))
	// deox_test.js imports ./deox_host.js: the host under that name too.
	mux.Handle("/api/deox_host.js", s.api(s.hostJS))
	mux.Handle("/api/deox_test.js", s.api(s.testsJS))
	mux.Handle("/api/health", s.api(s.health))
	mux.Handle("/api/revision", s.api(s.revision))
	mux.Handle("/api/", s.api(http.NotFound))
	if o.Htdocs != "" {
		mux.Handle("/", http.FileServer(http.Dir(o.Htdocs)))
	}
	return mux
}

// api wraps an API handler with what every route shares: the CORS
// headers, since the site may be served from another origin than the
// service, the preflight answer, and the log line.
func (s *server) api(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Expose-Headers", "X-Deox-JS, X-Deox-Version, X-Cache")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.Header().Set("Access-Control-Max-Age", "86400")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		start := time.Now()
		lw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		h(lw, r)
		line := fmt.Sprintf("%s %s %d %s", r.Method, r.URL.Path, lw.status, time.Since(start).Round(time.Millisecond))
		if c := w.Header().Get("X-Cache"); c != "" {
			line += " cache=" + c
		}
		s.log.Print(line)
	})
}

// statusWriter remembers the status a handler wrote, for the log line.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// readSource reads a request's body as a program, refusing one past the
// size limit before anything is spent on it. It answers the request
// itself when it fails and says so.
func (s *server) readSource(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return nil, false
	}
	src, err := io.ReadAll(io.LimitReader(r.Body, s.opts.MaxSource+1))
	if err != nil {
		http.Error(w, "reading the request: "+err.Error(), http.StatusBadRequest)
		return nil, false
	}
	if int64(len(src)) > s.opts.MaxSource {
		http.Error(w, fmt.Sprintf("the program is larger than %d bytes", s.opts.MaxSource), http.StatusRequestEntityTooLarge)
		return nil, false
	}
	return src, true
}

// compile is POST /api/compile: the body's program, built by `deox web`
// in a temporary directory, as the module it produced. The body is one
// program as text, or, when its content type is JSON, a package of
// several files as /api/test takes them, {"files": {"name.dx": "..."}},
// for a page program (docs/playground-pages.md, step 2). The module
// comes with X-Deox-JS, the standard library's JavaScript it imports,
// which /api/js/ serves.
func (s *server) compile(w http.ResponseWriter, r *http.Request) {
	body, ok := s.readSource(w, r)
	if !ok {
		return
	}
	if !isJSON(r) {
		// A kind ahead of the bytes, as for the other keys, so that no
		// body of one kind can take the cache entry of another.
		key := sha256.Sum256(append([]byte("main\x00"), body...))
		s.module(w, r, key, "", func(ctx context.Context) (built, []byte, error) { return s.build(ctx, body) })
		return
	}
	files, msg := readFiles(body)
	if msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	s.module(w, r, filesKey("page", files), pageTimeoutNote, func(ctx context.Context) (built, []byte, error) { return s.buildPackage(ctx, files) })
}

// isJSON says whether a request's body is JSON by its content type.
func isJSON(r *http.Request) bool {
	t := r.Header.Get("Content-Type")
	if i := strings.IndexByte(t, ';'); i >= 0 {
		t = t[:i]
	}
	return strings.TrimSpace(strings.ToLower(t)) == "application/json"
}

// readFiles reads a JSON body of a package's files, as an exercise's:
// 1 to maxFiles files, each a plain name. It returns why it refused
// them, or "".
func readFiles(body []byte) (map[string]string, string) {
	var ex exercise
	if err := json.Unmarshal(body, &ex); err != nil {
		return nil, "the request is not JSON of the form {\"files\": {\"name.dx\": \"source\"}}: " + err.Error()
	}
	if len(ex.Files) == 0 || len(ex.Files) > maxFiles {
		return nil, fmt.Sprintf("a program has 1 to %d files, and this one has %d", maxFiles, len(ex.Files))
	}
	for name := range ex.Files {
		if !fileName.MatchString(name) {
			return nil, fmt.Sprintf("%q is not a file name a program has: lower case letters, digits and _, then .dx", name)
		}
	}
	return ex.Files, ""
}

// filesKey is the cache key of a package's files: the kind, then every
// name and every file in the names' order, each ended by a byte no
// name or source has where it ends, with the file's length.
func filesKey(kind string, files map[string]string) [sha256.Size]byte {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	h := sha256.New()
	io.WriteString(h, kind+"\x00")
	for _, name := range names {
		fmt.Fprintf(h, "%s\x00%d\x00%s", name, len(files[name]), files[name])
	}
	var key [sha256.Size]byte
	copy(key[:], h.Sum(nil))
	return key
}

// built is what a page build gives back: the module, and the paths
// under js/ of the standard library's JavaScript it imports.
type built struct {
	wasm []byte
	js   []string
}

// pageJS reads the js/ a build wrote and holds it to the standard
// library's: each file must be one of its files, byte for byte, at its
// path. A program's own JavaScript is refused for now (docs/
// playground-pages.md, question 4): the refusal is the error, as the
// compiler's output, so the reader sees it as a failed build.
func (s *server) pageJS(dir string) ([]string, error) {
	var paths []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && p == dir {
				return fs.SkipAll
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if std, ok := s.opts.StdJS[rel]; !ok || !bytes.Equal(std, data) {
			return &ownJS{path: rel}
		}
		paths = append(paths, rel)
		return nil
	})
	sort.Strings(paths)
	return paths, err
}

// ownJS is a build whose js/ holds a file that is not the standard
// library's.
type ownJS struct{ path string }

func (e *ownJS) Error() string {
	return fmt.Sprintf("the playground runs the standard library's JavaScript only, and js/%s is the program's own\n", e.path)
}

// module answers a request for a module: from the cache by key, else
// from build, run in one of the slots and under the timeout. A build
// the compiler refused is a 422 with what it said.
func (s *server) module(w http.ResponseWriter, r *http.Request, key [sha256.Size]byte, timeoutNote string, build func(context.Context) (built, []byte, error)) {
	if b, ok := s.cache.get(key); ok {
		w.Header().Set("X-Cache", "hit")
		s.writeModule(w, b)
		return
	}
	w.Header().Set("X-Cache", "miss")
	// The slots bound how many clangs run at once; a request that cannot
	// get one soon is told so rather than queued without end.
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-time.After(s.opts.SlotWait):
		s.busies.Add(1)
		http.Error(w, "the service is busy, try again in a moment", http.StatusTooManyRequests)
		return
	case <-r.Context().Done():
		return
	}
	s.builds.Add(1)
	b, out, err := build(r.Context())
	s.firstBuildOnce.Do(func() { close(s.firstBuild) })
	var own *ownJS
	switch {
	case errors.As(err, &own):
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusUnprocessableEntity)
		io.WriteString(w, own.Error())
	case errors.Is(err, context.DeadlineExceeded):
		s.timeouts.Add(1)
		http.Error(w, fmt.Sprintf("the compile took longer than %s and was stopped%s", s.opts.Timeout, timeoutNote), http.StatusGatewayTimeout)
	case err != nil:
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusUnprocessableEntity)
			w.Write(out)
			return
		}
		s.log.Printf("compile: %v", err)
		http.Error(w, "the compiler could not be run", http.StatusInternalServerError)
	default:
		s.cache.put(key, b)
		s.writeModule(w, b)
	}
}

// pageTimeoutNote ends the timeout's message for a page program, whose
// build is the longest the service runs (docs/playground-pages.md,
// step 1): what is usual, and what to do.
const pageTimeoutNote = "; a page program builds here in about 11 s, longer while the service builds another: try again in a moment"

// writeModule answers with a module, and in X-Deox-JS the standard
// library's JavaScript it imports, when it imports any: comma-separated
// entries PATH@VERSION, where PATH is what the module imports and
// VERSION the version of the whole set of the standard library's
// JavaScript (jsVersion), so the page fetches /api/js/VERSION/PATH and a
// browser that kept an older file never pairs it with a newer module.
// One version for the set, not a hash a file, since the files import
// each other by relative paths (ui's imports ../dom/dom_wasi.js), which
// stay in one versioned directory. X-Deox-Version is that version for
// every module, which also names the host (deox_host.js) and the test
// runner (deox_test.js) at /api/js/VERSION/: a page loads the host that
// goes with the module it was just given.
func (s *server) writeModule(w http.ResponseWriter, b built) {
	w.Header().Set("X-Deox-Version", s.jsVersion)
	if len(b.js) > 0 {
		entries := make([]string, len(b.js))
		for i, p := range b.js {
			entries[i] = p + "@" + s.jsVersion
		}
		w.Header().Set("X-Deox-JS", strings.Join(entries, ","))
	}
	w.Header().Set("Content-Type", "application/wasm")
	w.Write(b.wasm)
}

// build runs `deox web` on the source in a fresh directory, with the
// program named main.dx and the working directory set to it, so the
// compiler's diagnostics name main.dx and not a temporary path. It
// returns the module, or the compiler's output with its error.
func (s *server) build(ctx context.Context, src []byte) (built, []byte, error) {
	tmp, err := os.MkdirTemp("", "deox-play-")
	if err != nil {
		return built{}, nil, err
	}
	defer os.RemoveAll(tmp)
	if err := os.WriteFile(filepath.Join(tmp, "main.dx"), src, 0o644); err != nil {
		return built{}, nil, err
	}
	return s.buildIn(ctx, tmp, "main.dx", nil)
}

// buildPackage runs `deox web` on a package of several files, in a
// fresh directory, with the directory cut from what the compiler says,
// as buildTests does.
func (s *server) buildPackage(ctx context.Context, files map[string]string) (built, []byte, error) {
	tmp, err := os.MkdirTemp("", "deox-play-page-")
	if err != nil {
		return built{}, nil, err
	}
	defer os.RemoveAll(tmp)
	if err := os.Mkdir(filepath.Join(tmp, "page"), 0o755); err != nil {
		return built{}, nil, err
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(tmp, "page", name), []byte(text), 0o644); err != nil {
			return built{}, nil, err
		}
	}
	dirs := []string{filepath.Join(tmp, "page")}
	if real, rerr := filepath.EvalSymlinks(dirs[0]); rerr == nil && real != dirs[0] {
		dirs = append(dirs, real)
	}
	return s.buildIn(ctx, tmp, "page", append(dirs, "page"))
}

// buildIn runs `deox web -o out PATH` in dir under the timeout, cuts
// each of strip from the compiler's output, and reads back the module
// and the JavaScript it imports.
func (s *server) buildIn(ctx context.Context, dir, path string, strip []string) (built, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, s.opts.Timeout)
	defer cancel()
	// One module, Asyncify's, which every browser runs: the playground
	// serves app.wasm alone and builds once (deox web's -asyncify).
	cmd := s.command(ctx, "web", "-asyncify", "-o", "out", path)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	for _, d := range strip {
		out = bytes.ReplaceAll(out, []byte(d+string(filepath.Separator)), nil)
	}
	if ctx.Err() != nil {
		return built{}, out, ctx.Err()
	}
	if err != nil {
		return built{}, out, err
	}
	wasm, err := os.ReadFile(filepath.Join(dir, "out", "app.wasm"))
	if err != nil {
		return built{}, out, fmt.Errorf("the compiler succeeded without a module: %w", err)
	}
	js, err := s.pageJS(filepath.Join(dir, "out", "js"))
	if err != nil {
		return built{}, out, err
	}
	return built{wasm: wasm, js: js}, out, nil
}

// exercise is the body of POST /api/test: a package's files by name.
type exercise struct {
	Files map[string]string `json:"files"`
}

// fileName is what a file of an exercise may be called: a plain name,
// so that no file is written outside the package's directory.
var fileName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}\.dx$`)

// maxFiles bounds the files of one exercise.
const maxFiles = 8

// test is POST /api/test: the body's package, its starter and its
// tests, built by `deox web -test` into the module of its tests.
func (s *server) test(w http.ResponseWriter, r *http.Request) {
	body, ok := s.readSource(w, r)
	if !ok {
		return
	}
	var ex exercise
	if err := json.Unmarshal(body, &ex); err != nil {
		http.Error(w, "the request is not JSON of the form {\"files\": {\"name.dx\": \"source\"}}: "+err.Error(), http.StatusBadRequest)
		return
	}
	if len(ex.Files) == 0 || len(ex.Files) > maxFiles {
		http.Error(w, fmt.Sprintf("an exercise has 1 to %d files, and this one has %d", maxFiles, len(ex.Files)), http.StatusBadRequest)
		return
	}
	names := make([]string, 0, len(ex.Files))
	tests := 0
	for name := range ex.Files {
		if !fileName.MatchString(name) {
			http.Error(w, fmt.Sprintf("%q is not a file name an exercise has: lower case letters, digits and _, then .dx", name), http.StatusBadRequest)
			return
		}
		if strings.HasSuffix(name, "_test.dx") {
			tests++
		}
		names = append(names, name)
	}
	if tests == 0 {
		http.Error(w, "an exercise has a _test.dx file, and this one has none", http.StatusBadRequest)
		return
	}
	s.module(w, r, filesKey("test", ex.Files), "", func(ctx context.Context) (built, []byte, error) {
		wasm, out, err := s.buildTests(ctx, ex.Files)
		return built{wasm: wasm}, out, err
	})
}

// buildTests runs `deox web -test` on the files in a fresh package
// directory. The compiler names a package's files by their whole path,
// so the directory is cut from what it says: a diagnostic names
// greet.dx and not a temporary path. It returns the module of the
// tests, or the compiler's output with its error.
func (s *server) buildTests(ctx context.Context, files map[string]string) (wasm, out []byte, err error) {
	tmp, err := os.MkdirTemp("", "deox-play-test-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(tmp)
	if err := os.Mkdir(filepath.Join(tmp, "ex"), 0o755); err != nil {
		return nil, nil, err
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(tmp, "ex", name), []byte(text), 0o644); err != nil {
			return nil, nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, s.opts.Timeout)
	defer cancel()
	cmd := s.command(ctx, "web", "-test", "-o", "out", "ex")
	cmd.Dir = tmp
	out, err = cmd.CombinedOutput()
	dirs := []string{filepath.Join(tmp, "ex")}
	if real, rerr := filepath.EvalSymlinks(dirs[0]); rerr == nil && real != dirs[0] {
		dirs = append(dirs, real)
	}
	for _, d := range append(dirs, "ex") {
		out = bytes.ReplaceAll(out, []byte(d+string(filepath.Separator)), nil)
	}
	if ctx.Err() != nil {
		return nil, out, ctx.Err()
	}
	if err != nil {
		return nil, out, err
	}
	wasm, err = os.ReadFile(filepath.Join(tmp, "out", "tests.wasm"))
	if err != nil {
		return nil, out, fmt.Errorf("the compiler succeeded without a module: %w", err)
	}
	return wasm, out, nil
}

// command is the compiler as a command whose whole process group dies
// when the context does: clang, and the binaryen tools after it, are
// the compiler's children, and killing only the parent would leave
// them running against the timeout the parent was given.
func (s *server) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, s.opts.Deox, args...)
	setProcessGroup(cmd)
	// After the kill, the pipes are given a moment to drain and then
	// closed, so a grandchild that survived cannot hold Wait forever.
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// format is POST /api/fmt: the body's program through `deox fmt -`.
func (s *server) format(w http.ResponseWriter, r *http.Request) {
	src, ok := s.readSource(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.Timeout)
	defer cancel()
	cmd := s.command(ctx, "fmt", "-")
	cmd.Stdin = bytes.NewReader(src)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		http.Error(w, "formatting took too long and was stopped", http.StatusGatewayTimeout)
	case err != nil:
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			s.log.Printf("fmt: %v", err)
			http.Error(w, "the formatter could not be run", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusUnprocessableEntity)
		io.Copy(w, io.MultiReader(&stdout, &stderr))
	default:
		io.Copy(w, &stdout)
	}
}

// warm builds each page program under opts.Warm into the cache and
// pins it there, one at a time, through the slots, the sandbox and the
// timeout a visitor's build has, keyed as the page's JSON body of the
// same files is; then looks again every WarmEvery. It never stops the
// service: what it cannot read or build is logged and counted in
// warm_failed, and tried again on the next pass.
func (s *server) warm() {
	select {
	case <-s.firstBuild:
	case <-time.After(s.opts.WarmAfter):
	}
	for {
		s.warmPass()
		time.Sleep(s.opts.WarmEvery)
	}
}

func (s *server) warmPass() {
	entries, err := os.ReadDir(s.opts.Warm)
	if err != nil {
		s.log.Printf("warm: %v", err)
		s.warmFailed.Add(1)
		return
	}
	for _, e := range entries {
		// A directory, not a link to one: nothing outside opts.Warm.
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		files, err := s.warmFiles(filepath.Join(s.opts.Warm, name))
		if err != nil {
			s.log.Printf("warm %s: %v", name, err)
			s.warmFailed.Add(1)
			continue
		}
		key := filesKey("page", files)
		if b, ok := s.cache.get(key); ok {
			s.cache.pin(name, key, b)
			continue
		}
		s.slots <- struct{}{}
		start := time.Now()
		b, out, err := s.buildPackage(context.Background(), files)
		<-s.slots
		if err != nil {
			first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
			s.log.Printf("warm %s: %v %s", name, err, first)
			s.warmFailed.Add(1)
			continue
		}
		s.cache.pin(name, key, b)
		s.warmed.Add(1)
		s.log.Printf("warm %s: %d bytes in %s", name, len(b.wasm), time.Since(start).Round(time.Millisecond))
	}
}

// warmFiles reads a page program of the warm-up as the page sends it:
// its .dx files but the tests, by name, each a regular file, held to
// what a visitor's package is held to.
func (s *server) warmFiles(dir string) (map[string]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := map[string]string{}
	total := int64(0)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".dx") || strings.HasSuffix(name, "_test.dx") {
			continue
		}
		if !e.Type().IsRegular() || !fileName.MatchString(name) {
			return nil, fmt.Errorf("%s is not a plain file of a program", name)
		}
		data, err := readPlain(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		total += int64(len(data))
		files[name] = string(data)
	}
	if len(files) == 0 || len(files) > maxFiles {
		return nil, fmt.Errorf("%d files, where a program has 1 to %d", len(files), maxFiles)
	}
	if total > s.opts.MaxSource {
		return nil, fmt.Errorf("%d bytes, over the %d a program may have", total, s.opts.MaxSource)
	}
	return files, nil
}

// readPlain reads path when it is a regular file and not a link, and
// what was opened is the file that was looked at: a link put in its
// place between the two is refused, without O_NOFOLLOW, which not every
// system the service builds for has.
func readPlain(path string) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a plain file", filepath.Base(path))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(before, opened) {
		return nil, fmt.Errorf("%s changed while it was read", filepath.Base(path))
	}
	return io.ReadAll(io.LimitReader(f, 1<<20))
}

// stdJS is GET /api/js/VERSION/PATH: a file of servedJS, the standard
// library's JavaScript, the host or the test runner, at the version of
// the set this service serves, cached for good.
func (s *server) stdJS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// /api/js/VERSION/PATH: the path is a key of the standard library's
	// files and nothing else, so no file is opened and no path can reach
	// one; and the version must be this set's, so a URL names one
	// content for good and is cached as such.
	version, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/js/"), "/")
	data, ok := s.js[path]
	if !ok || version != s.jsVersion {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Write(data)
}

// servedJS is what /api/js/VERSION/ serves: the standard library's
// JavaScript by its path under js/, and beside it, one level up, the
// host and the test runner, which imports ./deox_host.js. One version
// names them all, so a module, its host and its standard files are
// always of one build.
func servedJS(std map[string][]byte) map[string][]byte {
	js := make(map[string][]byte, len(std)+2)
	for p, data := range std {
		js[p] = data
	}
	// Without their comments, as deox web writes them (jsstrip), and the
	// host without the -jspi run loop, which the playground does not offer.
	js["deox_host.js"] = []byte(jsstrip.Strip(cgen.WebHostFor(false)))
	js["deox_test.js"] = []byte(jsstrip.Strip(cgen.WebTests()))
	return js
}

// jsVersion names the set of the standard library's JavaScript in its
// URLs: the first 16 hex digits of the SHA-256 of every path and file,
// in the paths' order, each with its length.
func jsVersion(files map[string][]byte) string {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		fmt.Fprintf(h, "%s\x00%d\x00", p, len(files[p]))
		h.Write(files[p])
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// hostJS is GET /api/host.js: the JavaScript host a page needs to run a
// module, at the path a page from before /api/js/VERSION/deox_host.js
// asks for. It changes with the compiler, so a client asks again each
// time (no-cache), where the versioned copy is kept for good.
func (s *server) hostJS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(s.js["deox_host.js"])
}

// testsJS is GET /api/deox_test.js: what runs a module of tests in the
// page (runtime/deox_test.js), which imports the host beside it.
func (s *server) testsJS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(s.js["deox_test.js"])
}

// health is GET /api/health, for whatever watches the service: "ok",
// then, for a service the updater installed, a line "free_mib N", what
// is free on the disk that holds its REVISION (the server's one disk,
// where the build cache that has filled it twice lives), and a line
// "deploy COMMIT", the commit deploy/setup.sh ran from when it
// installed the updater, the sandbox and the units, as it wrote it in
// DEPLOY beside REVISION. htdocs/live.py reads both: a disk running
// out stops the site's pull and the playground's rebuild, and an
// updater older than main's is not fixed by anything but setup.sh.
func (s *server) health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	var b strings.Builder
	b.WriteString("ok\n")
	if s.opts.Revision != "" {
		dir := filepath.Dir(s.opts.Revision)
		if mib, ok := freeMiB(dir); ok {
			fmt.Fprintf(&b, "free_mib %d\n", mib)
		}
		if deploy := readCommit(filepath.Join(dir, "DEPLOY")); deploy != "" {
			fmt.Fprintf(&b, "deploy %s\n", deploy)
		}
		if revisionName.MatchString(s.opts.Commit) {
			fmt.Fprintf(&b, "commit %s\n", s.opts.Commit)
		}
		if revisionName.MatchString(s.opts.CompilerCommit) {
			fmt.Fprintf(&b, "compiler_commit %s\n", s.opts.CompilerCommit)
		}
		// Since the service started: the builds, those stopped at the
		// timeout, and the requests refused busy.
		fmt.Fprintf(&b, "builds %d\ntimeouts %d\nbusy %d\nsince %d\n", s.builds.Load(), s.timeouts.Load(), s.busies.Load(), s.started.Unix())
		// The warm-up's page programs built and kept, and those it
		// could not read or build (options.Warm).
		if s.opts.Warm != "" {
			fmt.Fprintf(&b, "warmed %d\nwarm_failed %d\n", s.warmed.Load(), s.warmFailed.Load())
		}
		// What the updater's self-update says of itself: a commit whose
		// files failed their checks and were not installed, and a pin
		// that stops it.
		if failed := readCommit(filepath.Join(dir, "SELFUPDATE_FAILED")); failed != "" {
			fmt.Fprintf(&b, "deploy_failed %s\n", failed)
		}
		// The commit setup.sh last ran from, which the self-update
		// leaves alone: what only setup.sh installs (nginx's sites and
		// the rest) is what deploy/ held there.
		if setup := readCommit(filepath.Join(dir, "SETUP")); setup != "" {
			fmt.Fprintf(&b, "setup %s\n", setup)
		}
		if _, err := os.Stat(filepath.Join(dir, "PIN")); err == nil {
			b.WriteString("deploy_pinned\n")
		}
		// What was free a day ago, from the updater's hourly log, so that
		// live.py, which keeps nothing between runs, sees the trend.
		if mib, ok := freeDayAgo(filepath.Join(dir, "DISKLOG"), time.Now()); ok {
			fmt.Fprintf(&b, "free_mib_day_ago %d\n", mib)
		}
		// The weekly count of what else holds the disk.
		if report, err := os.ReadFile(filepath.Join(dir, "DISKREPORT")); err == nil {
			if line := strings.TrimSpace(string(report)); diskReport.MatchString(line) {
				fmt.Fprintf(&b, "disk_report %s\n", line)
			}
		}
	}
	io.WriteString(w, b.String())
}

// diskReport is the weekly count's one line (update-playground weekly).
var diskReport = regexp.MustCompile(`^old_kernels [0-9]+ var_log_mib [0-9]+$`)

// freeDayAgo is what the updater's log of the disk, a line "time MiB"
// an hour, says was free a day before now: the newest line at least 23
// hours old, and not one older than 25, so that a log with a gap says
// nothing rather than a figure from another day.
func freeDayAgo(path string, now time.Time) (int64, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	var mib int64
	found := false
	for _, line := range strings.Split(string(data), "\n") {
		var t, free int64
		if n, _ := fmt.Sscanf(line, "%d %d", &t, &free); n != 2 {
			continue
		}
		age := now.Unix() - t
		if age >= 23*3600 && age <= 25*3600 {
			mib, found = free, true
		}
	}
	return mib, found
}

// compilerCommit is the commit the compiler says it was built from, in
// `deox version`'s "commit:" line, or "" when it cannot say.
func compilerCommit(deox string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, deox, "version").Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		if c, ok := strings.CutPrefix(line, "commit: "); ok && revisionName.MatchString(c) {
			return c
		}
	}
	return ""
}

// revisionName is what a file of the updater holds: a commit's hash.
var revisionName = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// readCommit is the commit a file of the updater holds, or "" when
// there is no such file or it holds something else.
func readCommit(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if rev := strings.TrimSpace(string(b)); revisionName.MatchString(rev) {
		return rev
	}
	return ""
}

// revision is GET /api/revision: the commit of main the compiler here
// was built from, as the updater wrote it (deploy/update-playground.sh)
// once that build compiled a hello world, and, when the updater's last
// build failed and the binaries before it were put back, the commit
// that failed. The file is read at each request: the updater writes it
// after it has restarted the service. It is what tells a playground
// that is behind main from one that is not (htdocs/live.py); a service
// nobody deployed that way has no such file, and says so.
func (s *server) revision(w http.ResponseWriter, r *http.Request) {
	var rev, failed string
	if s.opts.Revision != "" {
		rev = readCommit(s.opts.Revision)
		failed = readCommit(filepath.Join(filepath.Dir(s.opts.Revision), "FAILED"))
	}
	if rev == "" && failed == "" {
		http.Error(w, "no revision is recorded for this service", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(struct {
		Revision string `json:"revision,omitempty"`
		Failed   string `json:"failed,omitempty"`
	}{rev, failed})
}

// wasmCache keeps the modules of the last programs compiled, by the
// hash of their source, so an example run again as the page left it
// costs no clang. The order slice says which entry is the oldest, and
// goes when the cache is full.
type wasmCache struct {
	mu    sync.Mutex
	max   int
	m     map[[sha256.Size]byte]built
	order [][sha256.Size]byte
	// pins is the warm-up's entries, by page program, which put never
	// evicts.
	pins map[string][sha256.Size]byte
}

func newWasmCache(max int) *wasmCache {
	return &wasmCache{max: max, m: make(map[[sha256.Size]byte]built)}
}

func (c *wasmCache) get(key [sha256.Size]byte) (built, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.m[key]
	return b, ok
}

// pin keeps b under key for good, out of the order put evicts by, as
// what the page program name builds to now; what name built to before
// is dropped.
func (c *wasmCache) pin(name string, key [sha256.Size]byte, b built) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pins == nil {
		c.pins = make(map[string][sha256.Size]byte)
	}
	if old, ok := c.pins[name]; ok && old != key {
		delete(c.m, old)
	}
	for i, k := range c.order {
		if k == key {
			c.order = append(c.order[:i:i], c.order[i+1:]...)
			break
		}
	}
	c.m[key] = b
	c.pins[name] = key
}

func (c *wasmCache) put(key [sha256.Size]byte, wasm built) {
	if c.max <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.m[key]; ok {
		return
	}
	for len(c.order) >= c.max {
		delete(c.m, c.order[0])
		c.order = c.order[1:]
	}
	c.m[key] = wasm
	c.order = append(c.order, key)
}
