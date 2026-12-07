package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// A W3C WebDriver client, as much of it as TestWebBrowser needs: a
// session, a navigation, a script run in the page, the session's end.
// WebKitGTK's WebKitWebDriver and Safari's safaridriver both speak it,
// over HTTP on a port of their own (#467), where Chromium is driven
// over its DevTools pipe (drive in browser_test.go).

// webDriver is a session in a running driver.
type webDriver struct {
	base    string // http://127.0.0.1:port
	session string
	proc    *driverProc
	from    int // where the driver's output stood when the session opened
}

// driverProc is a driver's process, shared by every session of the
// test binary's run: started on first use, given one session at a time
// (busy), and stopped when the run ends (stopWebDrivers, from
// TestMain). A driver started anew for each test was started six
// times in a row in the Safari job, and on main's first run of it
// (2026-12-07) the fifth safaridriver, started right after the fourth
// was stopped, never answered: Safari lets go of its automation
// slowly. One process for the run does what a person would, opening
// and closing sessions in it; and safaridriver allows one session at a
// time, which sequential tests give and busy holds them to.
type driverProc struct {
	path   string
	base   string
	cmd    *exec.Cmd
	out    *bytes.Buffer
	xvfb   *exec.Cmd
	exited chan error // gets the process's end, and keeps it
	busy   sync.Mutex
}

var (
	driversMu sync.Mutex
	drivers   = map[string]*driverProc{}
	// driverAnswerWithin is how long a driver just started has to answer.
	driverAnswerWithin = 20 * time.Second
)

// stopWebDrivers stops every driver the run started, and their Xvfbs.
func stopWebDrivers() {
	driversMu.Lock()
	defer driversMu.Unlock()
	for path, p := range drivers {
		p.kill()
		delete(drivers, path)
	}
}

// kill stops the driver's process and its Xvfb.
func (p *driverProc) kill() {
	if p.cmd != nil && p.cmd.Process != nil {
		p.cmd.Process.Kill()
		<-p.exited
		p.exited <- nil
	}
	if p.xvfb != nil && p.xvfb.Process != nil {
		p.xvfb.Process.Kill()
		p.xvfb.Wait()
	}
}

// alive reports whether the driver is still running and answering.
func (p *driverProc) alive() bool {
	select {
	case err := <-p.exited:
		p.exited <- err
		return false
	default:
	}
	c := &http.Client{Timeout: 5 * time.Second}
	resp, err := c.Get(p.base + "/status")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}

// retire stops a driver that failed, so that the next session starts
// one afresh rather than meeting it.
func (p *driverProc) retire() {
	driversMu.Lock()
	defer driversMu.Unlock()
	if drivers[p.path] == p {
		delete(drivers, p.path)
	}
	p.kill()
}

// driverFor is the run's driver at path, started now when there is
// none or the one there stopped answering. A driver that needs a
// display gets one, an Xvfb of its own where there is none. The start
// is tried twice: a driver that exits, or does not answer in 20 s, is
// stopped and started again on another port a few seconds later, and
// the test fails with both attempts' output only when the second does
// not answer either.
func driverFor(t *testing.T, path string, portArgs func(int) []string, display bool) *driverProc {
	driversMu.Lock()
	defer driversMu.Unlock()
	if p := drivers[path]; p != nil {
		if p.alive() {
			return p
		}
		t.Logf("%s stopped answering; starting it again", path)
		p.kill()
		delete(drivers, path)
	}
	p := &driverProc{path: path, out: &bytes.Buffer{}}
	env := os.Environ()
	if display && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		var name string
		p.xvfb, name = startXvfb(t)
		env = append(env, "DISPLAY="+name)
	}
	var failed []string
	for attempt := 1; ; attempt++ {
		port := freePort(t)
		p.base = fmt.Sprintf("http://127.0.0.1:%d", port)
		p.out.Reset()
		p.cmd = exec.Command(path, portArgs(port)...)
		p.cmd.Stderr = p.out
		p.cmd.Stdout = p.out
		p.cmd.Env = env
		if err := p.cmd.Start(); err != nil {
			p.cmd = nil
			p.kill()
			t.Fatal(err)
		}
		p.exited = make(chan error, 1)
		go func(c *exec.Cmd, ch chan error) { ch <- c.Wait() }(p.cmd, p.exited)
		why := ""
		for deadline := time.Now().Add(driverAnswerWithin); ; time.Sleep(100 * time.Millisecond) {
			resp, err := http.Get(p.base + "/status")
			if err == nil {
				resp.Body.Close()
				break
			}
			select {
			case werr := <-p.exited:
				p.exited <- werr
				why = fmt.Sprintf("it exited (%v) without answering", werr)
			default:
				if time.Now().After(deadline) {
					why = fmt.Sprintf("it did not answer in %v: %v", driverAnswerWithin, err)
				}
			}
			if why != "" {
				break
			}
		}
		if why == "" {
			drivers[path] = p
			return p
		}
		p.cmd.Process.Kill()
		<-p.exited
		p.exited <- nil
		failed = append(failed, fmt.Sprintf("attempt %d, port %d: %s\n%s", attempt, port, why, p.out))
		if attempt == 2 {
			p.cmd = nil
			p.kill()
			t.Fatalf("%s did not start:\n%s", path, strings.Join(failed, "\n"))
		}
		t.Logf("%s, attempt %d: %s; starting it again", path, attempt, why)
		time.Sleep(3 * time.Second)
	}
}

// logged is what the driver wrote since this session opened.
func (d *webDriver) logged() string {
	b := d.proc.out.Bytes()
	if d.from > len(b) {
		return string(b)
	}
	return string(b[d.from:])
}

// freePort is a port nothing listens on, as the kernel picks one.
func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// startXvfb starts a virtual X server where the test has no display,
// on the number it picks (-displayfd), and returns it as ":n".
// WebKitGTK's MiniBrowser has no headless mode.
func startXvfb(t *testing.T) (*exec.Cmd, string) {
	xvfb, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Skip("no display and no Xvfb, for WebKitGTK")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(xvfb, "-displayfd", "3", "-screen", "0", "1280x1024x24", "-nolisten", "tcp")
	cmd.ExtraFiles = []*os.File{w} // its fd 3
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	line, err := bufio.NewReader(r).ReadString('\n')
	r.Close()
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		t.Fatalf("Xvfb gave no display: %v", err)
	}
	return cmd, ":" + strings.TrimSpace(line)
}

// startWebDriver opens a session with caps as its capabilities in the
// run's driver at path (driverFor), which takes the arguments portArgs
// gives for its port. The session is the driver's alone until stop.
func startWebDriver(t *testing.T, path string, portArgs func(int) []string, caps map[string]any, display bool) *webDriver {
	if why := gaveUp(path); why != "" {
		t.Fatal(why)
	}
	p := driverFor(t, path, portArgs, display)
	p.busy.Lock()
	d := &webDriver{base: p.base, proc: p, from: p.out.Len()}
	var created struct {
		SessionID string `json:"sessionId"`
	}
	// The first session on a machine launches the browser and its
	// automation, which on a fresh macOS runner has taken longer than
	// the 30 s every other command gets: it has 90 s. A launch that
	// timed out, in the client or in the driver (safaridriver's "session
	// not created: The session timed out while connecting to a Safari
	// instance", after 31 s on main's run of 2026-12-07), is tried
	// again: once more in the same driver, then in a driver started
	// afresh, each time with the reason logged. A third that fails
	// fails the test, as does any other error at once.
	open := func() error {
		return d.callWithin(sessionTimeout, "POST", "/session", map[string]any{"capabilities": map[string]any{"alwaysMatch": caps}}, &created)
	}
	var err error
	for try := 1; ; try++ {
		err = open()
		if !retryLaunch(try, err) {
			break
		}
		if try == 1 {
			t.Logf("%s: the session did not open (%v); trying again in the same driver", path, err)
			time.Sleep(sessionRetryPause)
			continue
		}
		t.Logf("%s: the session did not open again (%v); starting the driver afresh", path, err)
		p.busy.Unlock()
		p.retire()
		p = driverFor(t, path, portArgs, display)
		p.busy.Lock()
		d.base, d.proc, d.from = p.base, p, p.out.Len()
	}
	if err != nil {
		if slowLaunch(err) {
			giveUp(path)
		}
		// A driver that cannot open a session is not given the next test.
		logged := d.logged()
		d.stop()
		p.retire()
		t.Fatalf("%s: no session: %v\n%s", path, err, logged)
	}
	d.session = created.SessionID
	return d
}

// sessionTimeout is how long the driver has to open a session.
const sessionTimeout = 90 * time.Second

// sessionTries is how many times a session whose launch timed out is
// asked for (startWebDriver), and sessionRetryPause how long the
// second waits for the first's browser.
const sessionTries = 3

var sessionRetryPause = 5 * time.Second

// retryLaunch reports whether a session's try that ended in err is
// followed by another: only a launch that timed out, and only up to
// sessionTries.
func retryLaunch(try int, err error) bool {
	return err != nil && try < sessionTries && slowLaunch(err)
}

// gaveUpOn holds the drivers whose browser timed out on every try of a
// session in this run. A later test in one fails at once, launching
// nothing: a launch a test, 90 s each after the first test's three,
// would pass the Safari job's 15 minutes before its log says which
// test failed.
var gaveUpOn sync.Map

func giveUp(path string) { gaveUpOn.Store(path, true) }

// gaveUp is why a session is not asked of the driver at path, or "".
func gaveUp(path string) string {
	if _, ok := gaveUpOn.Load(path); !ok {
		return ""
	}
	return path + ": an earlier test's tries to open a session all timed out launching the browser; not launched again in this run"
}

// slowLaunch reports whether err is a session's launch timing out: the
// client's own timeout, or a driver that says it timed out connecting
// to its browser. Any other refusal is not tried again.
func slowLaunch(err error) bool {
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() {
		return true
	}
	s := err.Error()
	return strings.Contains(s, "session not created") && strings.Contains(s, "timed out")
}

// call sends a command and decodes its value into out, or returns the
// driver's error. The driver has 30 s to answer.
func (d *webDriver) call(method, path string, body any, out any) error {
	return d.callWithin(30*time.Second, method, path, body, out)
}

// callWithin is call with the time the driver has to answer.
func (d *webDriver) callWithin(within time.Duration, method, path string, body any, out any) error {
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, d.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: within}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var reply struct {
		Value json.RawMessage `json:"value"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
		return fmt.Errorf("%s %s: %d: %v", method, path, resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK {
		var e struct{ Error, Message string }
		json.Unmarshal(reply.Value, &e)
		return fmt.Errorf("%s %s: %s: %s", method, path, e.Error, e.Message)
	}
	if out != nil {
		return json.Unmarshal(reply.Value, out)
	}
	return nil
}

// navigate loads url in the session's window.
func (d *webDriver) navigate(url string) error {
	return d.call("POST", "/session/"+d.session+"/url", map[string]any{"url": url}, nil)
}

// script runs a function body in the page and returns what it returns,
// a string here.
func (d *webDriver) script(body string) (string, error) {
	var v any
	if err := d.call("POST", "/session/"+d.session+"/execute/sync", map[string]any{"script": body, "args": []any{}}, &v); err != nil {
		return "", err
	}
	s, _ := v.(string)
	return s, nil
}

// stop ends the session and gives the driver to the next test; the
// driver itself runs until stopWebDrivers.
func (d *webDriver) stop() {
	if d.proc == nil {
		return
	}
	if d.session != "" {
		if err := d.call("DELETE", "/session/"+d.session, nil, nil); err != nil {
			// A session that does not close leaves a driver the next test
			// cannot use: it gets a new one.
			d.proc.retire()
		}
		d.session = ""
	}
	d.proc.busy.Unlock()
	d.proc = nil
}

// driveWebDriver loads url in a session of d and waits up to a minute
// for the page's status to say how its program ended, as drive does
// over DevTools, and returns the page's DOM then and the driver's own
// output.
func driveWebDriver(t *testing.T, d *webDriver, url string) (string, string) {
	if err := d.navigate(url); err != nil {
		t.Fatalf("navigate: %v\n%s", err, d.logged())
	}
	const html = "document.documentElement.outerHTML"
	dom := ""
	for deadline := time.Now().Add(time.Minute); dom == "" && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		dom, _ = d.script(`const s = document.getElementById("status"); return s && !s.textContent.startsWith("running") ? ` + html + ` : "";`)
	}
	if dom == "" {
		dom, _ = d.script("return " + html + ";")
	}
	return dom, "the driver logged:\n" + d.logged()
}

// fakeWebDriver is the test binary standing in for a browser's driver,
// in TestWebDriverShared, when $DEOX_FAKE_WEBDRIVER names a file: it
// writes "start" there, then serves on --port N or --port=N what
// startWebDriver and stop ask, holding to safaridriver's rule of one
// session at a time. When the file DEOX_FAKE_WEBDRIVER_SILENT names is
// not there yet, it makes it and never answers, as the safaridriver of
// main's Safari job did once. With DEOX_FAKE_WEBDRIVER_REFUSE set to
// N:FILE it refuses the first N sessions asked of any of its processes
// (counted in FILE) as safaridriver refused one when Safari was slow
// to launch.
func fakeWebDriver(log string) {
	f, _ := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	f.WriteString("start\n")
	f.Close()
	if silent := os.Getenv("DEOX_FAKE_WEBDRIVER_SILENT"); silent != "" {
		if _, err := os.Stat(silent); err != nil {
			os.WriteFile(silent, nil, 0o644)
			select {}
		}
	}
	port := ""
	for i, a := range os.Args {
		if a == "--port" && i+1 < len(os.Args) {
			port = os.Args[i+1]
		} else if strings.HasPrefix(a, "--port=") {
			port = strings.TrimPrefix(a, "--port=")
		}
	}
	var mu sync.Mutex
	open, n := "", 0
	reply := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]any{"value": v})
	}
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/status":
			reply(w, 200, map[string]any{"ready": open == ""})
		case r.Method == "POST" && r.URL.Path == "/session":
			if refuse := os.Getenv("DEOX_FAKE_WEBDRIVER_REFUSE"); refuse != "" {
				var limit int
				var file string
				if i := strings.Index(refuse, ":"); i > 0 {
					fmt.Sscan(refuse[:i], &limit)
					file = refuse[i+1:]
				}
				b, _ := os.ReadFile(file)
				if strings.Count(string(b), "refused\n") < limit {
					f, _ := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
					f.WriteString("refused\n")
					f.Close()
					reply(w, 500, map[string]any{"error": "session not created", "message": "The session timed out while connecting to a Safari instance."})
					return
				}
			}
			if open != "" {
				reply(w, 500, map[string]any{"error": "session not created", "message": "only one session at a time"})
				return
			}
			n++
			open = fmt.Sprintf("s%d", n)
			reply(w, 200, map[string]any{"sessionId": open})
		case r.Method == "DELETE" && r.URL.Path == "/session/"+open:
			open = ""
			reply(w, 200, nil)
		default:
			reply(w, 404, map[string]any{"error": "unknown command", "message": r.Method + " " + r.URL.Path})
		}
	})
	http.ListenAndServe("127.0.0.1:"+port, nil)
	os.Exit(1)
}

// TestWebDriverShared holds the run's drivers to what the browser tests
// need of them, with the test binary as the driver (fakeWebDriver):
// sessions one after the other in one process, started once; a driver
// that died is started again for the next session; and a driver that
// is silent when started is started a second time. The fake allows one
// session at a time, as safaridriver does, so a session stop left open
// would fail the next one.
func TestWebDriverShared(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "starts")
	t.Setenv("DEOX_FAKE_WEBDRIVER", log)
	ports := func(port int) []string { return []string{"--port", fmt.Sprint(port)} }
	starts := func() int {
		b, _ := os.ReadFile(log)
		return strings.Count(string(b), "start")
	}
	stopWebDrivers()
	defer stopWebDrivers()
	for i := 0; i < 3; i++ {
		wd := startWebDriver(t, self, ports, map[string]any{}, false)
		wd.stop()
	}
	if n := starts(); n != 1 {
		t.Errorf("three sessions in a row started the driver %d times, want once", n)
	}
	// The driver dies between two tests: the next session starts one.
	driversMu.Lock()
	p := drivers[self]
	driversMu.Unlock()
	p.cmd.Process.Kill()
	<-p.exited
	p.exited <- nil
	wd := startWebDriver(t, self, ports, map[string]any{}, false)
	wd.stop()
	if n := starts(); n != 2 {
		t.Errorf("a session after the driver died: %d starts, want 2", n)
	}
	// A driver silent when it is started is started once more.
	stopWebDrivers()
	t.Setenv("DEOX_FAKE_WEBDRIVER_SILENT", filepath.Join(dir, "silent"))
	was := driverAnswerWithin
	driverAnswerWithin = 2 * time.Second
	defer func() { driverAnswerWithin = was }()
	wd = startWebDriver(t, self, ports, map[string]any{}, false)
	wd.stop()
	if n := starts(); n != 4 {
		t.Errorf("a driver silent at its first start: %d starts in all, want 4", n)
	}
	// A browser slow to launch: the driver refuses a session as
	// safaridriver did on main (timed out while connecting). Once, and
	// the next try in the same driver opens it; twice, and the third
	// opens it in a driver started afresh.
	stopWebDrivers()
	os.Unsetenv("DEOX_FAKE_WEBDRIVER_SILENT")
	pause := sessionRetryPause
	sessionRetryPause = 10 * time.Millisecond
	defer func() { sessionRetryPause = pause }()
	for _, c := range []struct{ refusals, starts int }{{1, 5}, {2, 7}} {
		refused := filepath.Join(dir, fmt.Sprintf("refused%d", c.refusals))
		t.Setenv("DEOX_FAKE_WEBDRIVER_REFUSE", fmt.Sprintf("%d:%s", c.refusals, refused))
		wd = startWebDriver(t, self, ports, map[string]any{}, false)
		if wd.session == "" {
			t.Errorf("%d refusals: no session", c.refusals)
		}
		wd.stop()
		if n := starts(); n != c.starts {
			t.Errorf("%d refusals of a slow launch: %d starts in all, want %d", c.refusals, n, c.starts)
		}
		b, _ := os.ReadFile(refused)
		if n := strings.Count(string(b), "refused\n"); n != c.refusals {
			t.Errorf("the driver refused %d sessions, want %d", n, c.refusals)
		}
		stopWebDrivers()
	}
	if !slowLaunch(errors.New("POST /session: session not created: The session timed out while connecting to a Safari instance.")) {
		t.Error("safaridriver's timeout is not taken for a slow launch")
	}
	if slowLaunch(errors.New("POST /session: session not created: only one session at a time")) {
		t.Error("a refusal that is not a timeout is taken for a slow launch")
	}
	// A slow launch is tried sessionTries times; once a test's tries
	// all timed out, a later test in that driver fails before launching
	// anything, so that a browser that never launches costs the job one
	// test's tries.
	slow := errors.New("POST /session: session not created: The session timed out while connecting to a Safari instance.")
	if !retryLaunch(1, slow) || !retryLaunch(2, slow) || retryLaunch(sessionTries, slow) {
		t.Errorf("a slow launch is not tried %d times", sessionTries)
	}
	const other = "/no/such/driver"
	if gaveUp(other) != "" {
		t.Error("a driver gave up before any session failed")
	}
	giveUp(other)
	defer gaveUpOn.Delete(other)
	if gaveUp(other) == "" {
		t.Error("a driver whose earlier tries all timed out is launched again")
	}
}
