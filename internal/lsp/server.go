// Package lsp is the language server behind `deox lsp`: the Language
// Server Protocol over a pair of streams, answered from the same parser,
// checker and formatter the compiler uses.
//
// The protocol layer is written by hand, JSON-RPC 2.0 framed with
// Content-Length headers and the few LSP types the features need,
// because the repository depends on nothing outside the standard
// library.
//
// Documents are synchronised in full. Open buffers are an overlay over
// the file system (checker.Config.Overlay), so what is checked is what
// the editor shows, saved or not. Every request is answered from a
// check of the document's package made for the current state of the
// buffers; a check takes milliseconds, so nothing is kept between
// edits.
//
// Messages are read ahead of the handler, so that a $/cancelRequest is
// seen while the request it names still waits its turn: that request is
// then answered as cancelled without being run. A request already
// running is not interrupted; none runs for long.
package lsp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	platform "github.com/poolpOrg/deox/internal/target"
)

// Options configures a Server.
type Options struct {
	// StdRoot is the directory holding the standard library packages.
	StdRoot string
	// Debounce is how long the server waits after an edit before it
	// checks and publishes diagnostics; zero means 150ms.
	Debounce time.Duration
	// Log receives what the server has to say outside the protocol;
	// nil means os.Stderr.
	Log io.Writer
	// Target is the platform packages are checked for until the client
	// names another in its settings: it selects the platform-suffixed
	// files and decides the @build conditions. The zero value is the
	// host.
	Target platform.Target
}

// ErrNoShutdown is returned by Run when the client leaves without a
// shutdown request first; the protocol makes that exit status 1.
var ErrNoShutdown = errors.New("the client left without a shutdown request")

// errNotSource marks a message about a document that is not an .dx
// file. A client configured by language rather than by file name may
// send those; they are not tracked, and a request about one is answered
// with null, which every feature here allows.
var errNotSource = errors.New("not an .dx file")

// document is an open buffer.
type document struct {
	uri     string
	path    string
	text    []byte
	version int
}

// Server is one language server session.
type Server struct {
	opts Options
	conn *conn
	log  *log.Logger

	// mu guards everything below. The read loop holds it for the length
	// of a message, the diagnostics task for the length of a run.
	mu          sync.Mutex
	initialized bool
	shutdown    bool
	docs        map[string]*document
	snaps       map[view]*snapshot      // checks of the current buffers
	published   map[string][]Diagnostic // what the client currently shows, by path
	shelves     map[string]bool         // directories of one-file programs, likewise

	target platform.Target // what packages are checked for
	roots  []string        // the workspace folders, as directories

	kick chan struct{} // asks the diagnostics task for a run

	// cancelMu guards cancelled, which the reader fills ahead of the
	// handler: the ids of requests the client no longer wants.
	cancelMu  sync.Mutex
	cancelled map[string]bool

	hook func(*request) // called before a message is handled; tests make it panic
}

// New returns a server that has not started.
func New(opts Options) *Server {
	if opts.Debounce <= 0 {
		opts.Debounce = 150 * time.Millisecond
	}
	if opts.Log == nil {
		opts.Log = os.Stderr
	}
	return &Server{
		opts:      opts,
		log:       log.New(opts.Log, "deox lsp: ", 0),
		docs:      map[string]*document{},
		snaps:     map[view]*snapshot{},
		published: map[string][]Diagnostic{},
		shelves:   map[string]bool{},
		kick:      make(chan struct{}, 1),
		target:    opts.Target,
		cancelled: map[string]bool{},
	}
}

// Run serves one client: it reads messages from in and writes only
// protocol frames to out, until the exit notification or the end of the
// input. It returns nil after a shutdown followed by exit.
func (s *Server) Run(in io.Reader, out io.Writer) error {
	s.conn = newConn(in, out)
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.diagnosticsTask(done)
	}()
	// The diagnostics task belongs to this call: it is stopped and
	// waited for before Run returns.
	defer func() {
		close(done)
		wg.Wait()
	}()
	// The reader belongs to this call too. It stops at the end of the
	// input, at a frame it cannot read, or when Run has returned and it
	// has a message nobody will take; a read already waiting on the
	// input when Run returns ends with the input.
	msgs := make(chan inbound, 16)
	go func() {
		defer close(msgs)
		for {
			body, err := s.conn.read()
			if err == nil {
				s.noteCancel(body)
			}
			select {
			case msgs <- inbound{body: body, err: err}:
			case <-done:
				return
			}
			if err != nil && !errors.Is(err, errOversized) {
				return
			}
		}
	}()
	null := json.RawMessage("null")
	for {
		m, open := <-msgs
		if !open {
			return io.ErrUnexpectedEOF
		}
		body, err := m.body, m.err
		var fe *frameError
		switch {
		case err == io.EOF:
			if s.isShutdown() {
				return nil
			}
			return ErrNoShutdown
		case errors.Is(err, errOversized):
			s.log.Printf("%v", err)
			s.replyError(null, codeInvalidRequest, err.Error())
			continue
		case errors.As(err, &fe):
			// The stream is out of step: say so and stop, rather than
			// guess where the next message starts.
			s.replyError(null, codeParseError, "malformed frame: "+err.Error())
			return fmt.Errorf("malformed frame: %w", err)
		case err != nil:
			return err
		}
		var req request
		if err := json.Unmarshal(body, &req); err != nil {
			s.log.Printf("a message is not JSON: %v", err)
			s.replyError(null, codeParseError, "the message is not valid JSON: "+err.Error())
			continue
		}
		if req.Method == "" {
			continue // a response; the server asks the client nothing
		}
		if req.Method == "exit" {
			if s.isShutdown() {
				return nil
			}
			return ErrNoShutdown
		}
		s.dispatch(&req)
	}
}

// inbound is one frame read from the client, or why none could be.
type inbound struct {
	body []byte
	err  error
}

// noteCancel records the id a $/cancelRequest names, as soon as the
// message is read.
func (s *Server) noteCancel(body []byte) {
	if !bytes.Contains(body, []byte("$/cancelRequest")) {
		return
	}
	var req struct {
		Method string `json:"method"`
		Params struct {
			ID json.RawMessage `json:"id"`
		} `json:"params"`
	}
	if json.Unmarshal(body, &req) != nil || req.Method != "$/cancelRequest" || len(req.Params.ID) == 0 {
		return
	}
	s.cancelMu.Lock()
	defer s.cancelMu.Unlock()
	s.cancelled[string(req.Params.ID)] = true
}

// takeCancelled reports whether the request was cancelled, and forgets
// that it was.
func (s *Server) takeCancelled(id json.RawMessage) bool {
	s.cancelMu.Lock()
	defer s.cancelMu.Unlock()
	if !s.cancelled[string(id)] {
		return false
	}
	delete(s.cancelled, string(id))
	return true
}

func (s *Server) isShutdown() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shutdown
}

func (s *Server) replyError(id json.RawMessage, code int, msg string) {
	if err := s.conn.write(errResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}}); err != nil {
		s.log.Printf("%v", err)
	}
}

func (s *Server) notify(method string, params any) {
	if err := s.conn.write(notification{JSONRPC: "2.0", Method: method, Params: params}); err != nil {
		s.log.Printf("%v", err)
	}
}

// dispatch answers one message. A panic in a handler is that request's
// failure, not the server's: it is logged and answered with an error.
func (s *Server) dispatch(req *request) {
	isRequest := len(req.ID) > 0
	defer func() {
		if r := recover(); r != nil {
			s.log.Printf("panic in %s: %v\n%s", req.Method, r, debug.Stack())
			if isRequest {
				s.replyError(req.ID, codeInternalError, fmt.Sprintf("internal error in %s: %v", req.Method, r))
			}
		}
	}()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hook != nil {
		s.hook(req)
	}
	if isRequest && s.takeCancelled(req.ID) {
		s.replyError(req.ID, codeRequestCancelled, req.Method+" was cancelled")
		return
	}
	result, err := s.handle(req, isRequest)
	if errors.Is(err, errNotSource) {
		result, err = nil, nil
	}
	if !isRequest {
		if err != nil {
			s.log.Printf("%s: %v", req.Method, err)
		}
		return
	}
	if err != nil {
		code := codeInternalError
		var re *rpcError
		if errors.As(err, &re) {
			code = re.Code
		}
		s.replyError(req.ID, code, err.Error())
		return
	}
	if err := s.conn.write(okResponse{JSONRPC: "2.0", ID: req.ID, Result: result}); err != nil {
		s.log.Printf("%v", err)
	}
}

// decode reads a message's params.
func decode(req *request, into any) error {
	if err := json.Unmarshal(req.Params, into); err != nil {
		return &rpcError{Code: codeInvalidParams, Message: fmt.Sprintf("the params of %s do not decode: %v", req.Method, err)}
	}
	return nil
}

func (s *Server) handle(req *request, isRequest bool) (any, error) {
	if req.Method == "initialize" {
		if s.initialized {
			return nil, &rpcError{Code: codeInvalidRequest, Message: "initialize was already sent"}
		}
		s.initialized = true
		s.initialize(req)
		return s.capabilities(), nil
	}
	if !s.initialized {
		if isRequest {
			return nil, &rpcError{Code: codeNotInitialized, Message: "the server is not initialized; send initialize first"}
		}
		return nil, nil
	}
	if s.shutdown && isRequest {
		return nil, &rpcError{Code: codeInvalidRequest, Message: "the server is shut down; send exit"}
	}
	switch req.Method {
	case "initialized":
		return nil, nil
	case "shutdown":
		s.shutdown = true
		return nil, nil
	case "textDocument/didOpen":
		var p didOpenParams
		if err := decode(req, &p); err != nil {
			return nil, err
		}
		path, err := pathOf(p.TextDocument.URI)
		if err != nil {
			return nil, err
		}
		if !strings.HasSuffix(path, ".dx") {
			return nil, errNotSource
		}
		s.docs[path] = &document{uri: p.TextDocument.URI, path: path, text: []byte(p.TextDocument.Text), version: p.TextDocument.Version}
		s.changed()
		return nil, nil
	case "textDocument/didChange":
		var p didChangeParams
		if err := decode(req, &p); err != nil {
			return nil, err
		}
		doc, err := s.doc(p.TextDocument.URI)
		if err != nil {
			return nil, err
		}
		if len(p.ContentChanges) == 0 {
			return nil, nil
		}
		last := p.ContentChanges[len(p.ContentChanges)-1]
		if last.Range != nil {
			return nil, fmt.Errorf("an incremental change to %s was ignored: the server asked for full documents", doc.path)
		}
		doc.text = []byte(last.Text)
		doc.version = p.TextDocument.Version
		s.changed()
		return nil, nil
	case "textDocument/didSave":
		// Other files may have been written with this one.
		s.changed()
		return nil, nil
	case "textDocument/didClose":
		var p docParams
		if err := decode(req, &p); err != nil {
			return nil, err
		}
		doc, err := s.doc(p.TextDocument.URI)
		if err != nil {
			return nil, err
		}
		delete(s.docs, doc.path)
		s.changed()
		return nil, nil
	case "textDocument/formatting":
		var p docParams
		if err := decode(req, &p); err != nil {
			return nil, err
		}
		doc, err := s.doc(p.TextDocument.URI)
		if err != nil {
			return nil, err
		}
		return formatting(doc), nil
	case "textDocument/documentSymbol":
		var p docParams
		if err := decode(req, &p); err != nil {
			return nil, err
		}
		doc, err := s.doc(p.TextDocument.URI)
		if err != nil {
			return nil, err
		}
		return documentSymbols(doc), nil
	case "textDocument/hover", "textDocument/definition", "textDocument/completion",
		"textDocument/typeDefinition", "textDocument/documentHighlight", "textDocument/signatureHelp",
		"textDocument/prepareRename":
		var p positionParams
		if err := decode(req, &p); err != nil {
			return nil, err
		}
		doc, err := s.doc(p.TextDocument.URI)
		if err != nil {
			return nil, err
		}
		switch req.Method {
		case "textDocument/hover":
			return s.hover(doc, p.Position), nil
		case "textDocument/definition":
			return s.definition(doc, p.Position), nil
		case "textDocument/typeDefinition":
			return s.typeDefinition(doc, p.Position), nil
		case "textDocument/documentHighlight":
			return s.documentHighlights(doc, p.Position), nil
		case "textDocument/signatureHelp":
			return s.signatureHelp(doc, p.Position), nil
		case "textDocument/prepareRename":
			return s.prepareRename(doc, p.Position)
		}
		return s.completion(doc, p.Position), nil
	case "textDocument/references":
		var p referenceParams
		if err := decode(req, &p); err != nil {
			return nil, err
		}
		doc, err := s.doc(p.TextDocument.URI)
		if err != nil {
			return nil, err
		}
		return s.references(doc, p.Position, p.Context.IncludeDeclaration), nil
	case "$/cancelRequest":
		// The reader has seen it already. If the id is still marked,
		// its request was answered before the mark: forget it.
		var p struct {
			ID json.RawMessage `json:"id"`
		}
		if err := decode(req, &p); err == nil {
			s.takeCancelled(p.ID)
		}
		return nil, nil
	case "workspace/didChangeConfiguration":
		var p struct {
			Settings json.RawMessage `json:"settings"`
		}
		if err := decode(req, &p); err != nil {
			return nil, err
		}
		s.configure(p.Settings)
		s.changed()
		return nil, nil
	case "workspace/didChangeWorkspaceFolders":
		var p struct {
			Event struct {
				Added   []workspaceFolder `json:"added"`
				Removed []workspaceFolder `json:"removed"`
			} `json:"event"`
		}
		if err := decode(req, &p); err != nil {
			return nil, err
		}
		s.changeRoots(p.Event.Added, p.Event.Removed)
		return nil, nil
	}
	if result, err, ok := s.handleMore(req); ok {
		return result, err
	}
	if isRequest {
		return nil, &rpcError{Code: codeMethodNotFound, Message: fmt.Sprintf("%s is not implemented by deox lsp", req.Method)}
	}
	return nil, nil // a notification the server has no use for
}

// capabilities is the answer to initialize: what is implemented, no more.
func (s *Server) capabilities() any {
	return map[string]any{
		"capabilities": map[string]any{
			"positionEncoding": "utf-16",
			"textDocumentSync": map[string]any{
				"openClose": true,
				"change":    1, // full documents
				"save":      map[string]any{"includeText": false},
			},
			"hoverProvider":                   true,
			"definitionProvider":              true,
			"typeDefinitionProvider":          true,
			"referencesProvider":              true,
			"documentHighlightProvider":       true,
			"documentSymbolProvider":          true,
			"workspaceSymbolProvider":         true,
			"documentFormattingProvider":      true,
			"documentRangeFormattingProvider": true,
			"renameProvider":                  map[string]any{"prepareProvider": true},
			"foldingRangeProvider":            true,
			"inlayHintProvider":               true,
			"codeActionProvider":              map[string]any{"codeActionKinds": []string{"quickfix", "source.organizeImports"}},
			"signatureHelpProvider":           map[string]any{"triggerCharacters": []string{"(", ","}},
			"completionProvider":              map[string]any{"triggerCharacters": []string{".", "@", "\"", "/"}},
			"semanticTokensProvider": map[string]any{
				"legend": map[string]any{"tokenTypes": semanticTypes, "tokenModifiers": semanticModifiers},
				"full":   true,
				"range":  true,
			},
			"workspace": map[string]any{
				"workspaceFolders": map[string]any{"supported": true, "changeNotifications": true},
			},
		},
		"serverInfo": map[string]any{"name": "deox"},
	}
}

// doc finds an open document.
func (s *Server) doc(uri string) (*document, error) {
	path, err := pathOf(uri)
	if err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	if !strings.HasSuffix(path, ".dx") {
		return nil, errNotSource
	}
	d := s.docs[path]
	if d == nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: fmt.Sprintf("%s is not open; send textDocument/didOpen for it first", uri)}
	}
	return d, nil
}

// changed records that the buffers or the files under them changed:
// earlier checks are stale and diagnostics are due.
func (s *Server) changed() {
	s.snaps = map[view]*snapshot{}
	s.shelves = map[string]bool{}
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// diagnosticsTask publishes diagnostics once the buffers have been quiet
// for the debounce delay. It runs until done is closed.
func (s *Server) diagnosticsTask(done <-chan struct{}) {
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for {
		select {
		case <-done:
			return
		case <-s.kick:
			timer.Reset(s.opts.Debounce)
		case <-timer.C:
			s.publishDiagnostics()
		}
	}
}

// publishDiagnostics checks the package of every open document and
// sends what changed: new lists, and empty ones for files whose errors
// are gone.
func (s *Server) publishDiagnostics() {
	defer func() {
		if r := recover(); r != nil {
			s.log.Printf("panic while computing diagnostics: %v\n%s", r, debug.Stack())
		}
	}()
	s.mu.Lock()
	defer s.mu.Unlock()
	all := map[string][]Diagnostic{}
	for path := range s.docs {
		all[path] = nil // an open document always has a list, if an empty one
	}
	views := map[view][]string{} // the open documents of each view
	for path, d := range s.docs {
		v := s.viewOf(d)
		views[v] = append(views[v], path)
	}
	for v, paths := range views {
		sort.Strings(paths)
		for path, ds := range s.snapshot(v).diagnostics(paths[0]) {
			all[path] = append(all[path], ds...)
		}
	}
	var paths []string
	for path := range all {
		paths = append(paths, path)
	}
	for path := range s.published {
		if _, ok := all[path]; !ok {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		ds, live := all[path]
		ds = sortDiagnostics(ds)
		old, sent := s.published[path]
		if sent && sameDiagnostics(old, ds) && live {
			continue
		}
		params := PublishDiagnosticsParams{URI: uriOf(path), Diagnostics: ds}
		if d := s.docs[path]; d != nil {
			params.URI = d.uri
			version := d.version
			params.Version = &version
		}
		if params.Diagnostics == nil {
			params.Diagnostics = []Diagnostic{}
		}
		if !(sent && sameDiagnostics(old, ds)) {
			s.notify("textDocument/publishDiagnostics", params)
		}
		if live {
			s.published[path] = ds
		} else {
			delete(s.published, path)
		}
	}
}

// sortDiagnostics orders a list by position and drops repeats, which
// two views of one file produce.
func sortDiagnostics(ds []Diagnostic) []Diagnostic {
	sort.SliceStable(ds, func(i, j int) bool {
		a, b := ds[i].Range.Start, ds[j].Range.Start
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Character != b.Character {
			return a.Character < b.Character
		}
		return ds[i].Message < ds[j].Message
	})
	var out []Diagnostic
	for _, d := range ds {
		if len(out) > 0 && out[len(out)-1] == d {
			continue
		}
		out = append(out, d)
	}
	return out
}

func sameDiagnostics(a, b []Diagnostic) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// stdRootFor is the standard library a package in dir is checked
// against: the tree it sits in when it is itself a standard package
// under development, as `deox test` does, else the configured one.
func (s *Server) stdRootFor(dir string) string {
	if root, ok := stdTreeOf(dir); ok {
		return root
	}
	return s.opts.StdRoot
}

// stdTreeOf returns the standard library source tree dir is inside: the
// nearest ancestor that holds prelude/prelude.dx, as crypto/sha256 is two
// levels below it.
func stdTreeOf(dir string) (string, bool) {
	for d := filepath.Dir(dir); ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "prelude", "prelude.dx")); err == nil {
			return d, true
		}
		if filepath.Dir(d) == d {
			return "", false
		}
	}
}
