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
	"strings"
	"testing"
	"time"
)

// A W3C WebDriver client, as much of it as TestWebBrowser needs: a
// session, a navigation, a script run in the page, the session's end.
// WebKitGTK's WebKitWebDriver and Safari's safaridriver both speak it,
// over HTTP on a port of their own (#467), where Chromium is driven
// over its DevTools pipe (drive in browser_test.go).

// webDriver is a running driver and a session in it.
type webDriver struct {
	base    string // http://127.0.0.1:port
	session string
	cmd     *exec.Cmd
	stderr  *bytes.Buffer
	xvfb    *exec.Cmd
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

// startWebDriver starts the driver at path on a free port, with the
// arguments that give it the port, waits for it to answer /status,
// and opens a session with caps as its capabilities. A driver that
// needs a display gets one, an Xvfb of its own where there is none.
func startWebDriver(t *testing.T, path string, portArgs func(int) []string, caps map[string]any, display bool) *webDriver {
	d := &webDriver{stderr: &bytes.Buffer{}}
	port := freePort(t)
	d.base = fmt.Sprintf("http://127.0.0.1:%d", port)
	d.cmd = exec.Command(path, portArgs(port)...)
	d.cmd.Stderr = d.stderr
	d.cmd.Stdout = d.stderr
	d.cmd.Env = os.Environ()
	if display && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		var name string
		d.xvfb, name = startXvfb(t)
		d.cmd.Env = append(d.cmd.Env, "DISPLAY="+name)
	}
	if err := d.cmd.Start(); err != nil {
		d.stop()
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		resp, err := http.Get(d.base + "/status")
		if err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			d.stop()
			t.Fatalf("%s did not answer on port %d: %v\n%s", path, port, err, d.stderr)
		}
	}
	var created struct {
		SessionID string `json:"sessionId"`
	}
	// The first session on a machine launches the browser and its
	// automation, which on a fresh macOS runner has taken longer than
	// the 30 s every other command gets: it has 90 s, and one more try
	// when the driver did not answer in time.
	open := func() error {
		return d.callWithin(sessionTimeout, "POST", "/session", map[string]any{"capabilities": map[string]any{"alwaysMatch": caps}}, &created)
	}
	err := open()
	var timeout interface{ Timeout() bool }
	if err != nil && errors.As(err, &timeout) && timeout.Timeout() {
		t.Logf("%s: the first session did not open in %v, trying once more: %v", path, sessionTimeout, err)
		err = open()
	}
	if err != nil {
		d.stop()
		t.Fatalf("%s: no session: %v\n%s", path, err, d.stderr)
	}
	d.session = created.SessionID
	return d
}

// sessionTimeout is how long the driver has to open a session.
const sessionTimeout = 90 * time.Second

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

// stop ends the session, the driver and its Xvfb.
func (d *webDriver) stop() {
	if d.session != "" {
		d.call("DELETE", "/session/"+d.session, nil, nil)
		d.session = ""
	}
	if d.cmd != nil && d.cmd.Process != nil {
		d.cmd.Process.Kill()
		d.cmd.Wait()
	}
	if d.xvfb != nil && d.xvfb.Process != nil {
		d.xvfb.Process.Kill()
		d.xvfb.Wait()
	}
}

// driveWebDriver loads url in a session of d and waits up to a minute
// for the page's status to say how its program ended, as drive does
// over DevTools, and returns the page's DOM then and the driver's own
// output.
func driveWebDriver(t *testing.T, d *webDriver, url string) (string, string) {
	if err := d.navigate(url); err != nil {
		t.Fatalf("navigate: %v\n%s", err, d.stderr)
	}
	const html = "document.documentElement.outerHTML"
	dom := ""
	for deadline := time.Now().Add(time.Minute); dom == "" && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		dom, _ = d.script(`const s = document.getElementById("status"); return s && !s.textContent.startsWith("running") ? ` + html + ` : "";`)
	}
	if dom == "" {
		dom, _ = d.script("return " + html + ";")
	}
	return dom, "the driver logged:\n" + d.stderr.String()
}
