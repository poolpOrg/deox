package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// benchScript runs the keyed benchmark's operations in the page it is
// evaluated in, whichever framework drew it: the pages share their
// buttons' ids and their table's shape. Each operation starts from the
// state it needs, is timed from the click to the frame after the
// document shows its result, and is repeated; what comes back is every
// time, in milliseconds, by operation, or -1 where the document never
// showed the result.
const benchScript = `(async () => {
  const frame = () => new Promise((r) => requestAnimationFrame(() => r()));
  const trs = () => document.querySelectorAll("#tbody > tr");
  const cell = (tr, n) => tr.children[n];
  const until = async (ok) => {
    for (const t0 = performance.now(); performance.now() - t0 < 20000; ) {
      if (ok()) return true;
      await frame();
    }
    return false;
  };
  const click = (el) => el.click();
  const button = (id) => document.getElementById(id);
  const settle = async (ok, what) => { if (!(await until(ok))) throw new Error("the page never reached " + what + ": " + trs().length + " rows"); await frame(); };
  const timed = async (act, ok) => {
    const t0 = performance.now();
    act();
    const good = await until(ok);
    await frame();
    return good ? performance.now() - t0 : -1;
  };
  const cleared = async () => { click(button("clear")); await settle(() => trs().length === 0, "an empty table"); };
  const thousand = async () => { await cleared(); click(button("run")); await settle(() => trs().length === 1000, "a thousand rows"); };
  const firstId = () => trs().length ? cell(trs()[0], 0).textContent : "";
  const ops = {
    "create 1,000 rows": async () => { await cleared(); return timed(() => click(button("run")), () => trs().length === 1000); },
    "replace 1,000 rows": async () => { await thousand(); const was = firstId(); return timed(() => click(button("run")), () => trs().length === 1000 && firstId() !== was); },
    "update every 10th row": async () => { await thousand(); return timed(() => click(button("update")), () => cell(trs()[0], 1).textContent.endsWith(" !!!") && cell(trs()[990], 1).textContent.endsWith(" !!!")); },
    "select a row": async () => { await thousand(); const tr = trs()[1]; return timed(() => click(cell(tr, 1).querySelector("a")), () => tr.className === "danger"); },
    "swap two rows": async () => { await thousand(); const was = cell(trs()[1], 0).textContent; return timed(() => click(button("swaprows")), () => cell(trs()[998], 0).textContent === was); },
    "remove a row": async () => { await thousand(); const tr = trs()[5]; return timed(() => click(cell(tr, 2).querySelector("a")), () => trs().length === 999); },
    "create 10,000 rows": async () => { await cleared(); return timed(() => click(button("runlots")), () => trs().length === 10000); },
    "append 1,000 rows": async () => { await thousand(); return timed(() => click(button("add")), () => trs().length === 2000); },
    "clear 1,000 rows": async () => { await thousand(); return timed(() => click(button("clear")), () => trs().length === 0); },
  };
  await until(() => button("run") !== null);
  const out = {};
  for (const [name, op] of Object.entries(ops)) {
    out[name] = [];
    for (let i = 0; i < REPEATS; i++) out[name].push(await op());
  }
  return JSON.stringify(out);
})()`

// benchOps are the operations, in the order they are reported.
var benchOps = []string{
	"create 1,000 rows", "replace 1,000 rows", "update every 10th row", "select a row", "swap two rows",
	"remove a row", "create 10,000 rows", "append 1,000 rows", "clear 1,000 rows",
}

// evalInPage opens url in a headless chrome over DevTools, evaluates
// script there, a promise of a string, and returns the string and what
// the page logged. The frames are not held to the screen's rate, so a
// time is not rounded up to one.
func evalInPage(t *testing.T, chrome, profile, url, script string) (string, string) {
	toChrome, in, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	out, fromChrome, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(chrome, "--headless", "--disable-gpu", "--no-sandbox", "--no-first-run",
		"--disable-frame-rate-limit", "--disable-gpu-vsync",
		"--user-data-dir="+profile, "--remote-debugging-pipe", "about:blank")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.ExtraFiles = []*os.File{toChrome, fromChrome} // its fds 3 and 4
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	toChrome.Close()
	fromChrome.Close()
	defer func() {
		in.Close()
		cmd.Process.Kill()
		cmd.Wait()
		out.Close()
	}()
	var logged strings.Builder
	r := bufio.NewReaderSize(out, 1<<20)
	id := 0
	call := func(session, method string, params any) json.RawMessage {
		id++
		msg := map[string]any{"id": id, "method": method, "params": params}
		if session != "" {
			msg["sessionId"] = session
		}
		b, _ := json.Marshal(msg)
		if _, err := in.Write(append(b, 0)); err != nil {
			t.Fatalf("%s: %v\n%s", method, err, stderr.String())
		}
		for {
			line, err := r.ReadBytes(0)
			if err != nil {
				t.Fatalf("%s: %v\n%s\n%s", method, err, logged.String(), stderr.String())
			}
			var m struct {
				ID     int
				Method string
				Params struct {
					Type             string
					Args             []struct{ Value any }
					ExceptionDetails struct {
						Text      string
						Exception struct{ Description string }
					}
				}
				Result json.RawMessage
				Error  *struct{ Message string }
			}
			if err := json.Unmarshal(line[:len(line)-1], &m); err != nil {
				t.Fatalf("%s: %v", method, err)
			}
			switch m.Method {
			case "Runtime.consoleAPICalled":
				fmt.Fprintf(&logged, "console.%s:", m.Params.Type)
				for _, a := range m.Params.Args {
					fmt.Fprintf(&logged, " %v", a.Value)
				}
				logged.WriteString("\n")
			case "Runtime.exceptionThrown":
				e := m.Params.ExceptionDetails
				fmt.Fprintf(&logged, "thrown: %s %s\n", e.Text, e.Exception.Description)
			}
			if m.ID != id {
				continue
			}
			if m.Error != nil {
				t.Fatalf("%s: %s\n%s", method, m.Error.Message, logged.String())
			}
			return m.Result
		}
	}
	var target struct{ TargetID string }
	json.Unmarshal(call("", "Target.createTarget", map[string]any{"url": "about:blank"}), &target)
	var attached struct{ SessionID string }
	json.Unmarshal(call("", "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}), &attached)
	s := attached.SessionID
	call(s, "Runtime.enable", map[string]any{})
	call(s, "Page.enable", map[string]any{})
	call(s, "Page.navigate", map[string]any{"url": url})
	// The page is there once its address is, and its script then waits
	// for the buttons itself.
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		var v struct{ Result struct{ Value any } }
		json.Unmarshal(call(s, "Runtime.evaluate", map[string]any{"expression": `location.href !== "about:blank" && document.readyState === "complete"`, "returnByValue": true}), &v)
		if ok, _ := v.Result.Value.(bool); ok {
			break
		}
	}
	var v struct {
		Result           struct{ Value any }
		ExceptionDetails *struct {
			Text      string
			Exception struct{ Description string }
		}
	}
	json.Unmarshal(call(s, "Runtime.evaluate", map[string]any{"expression": script, "awaitPromise": true, "returnByValue": true}), &v)
	if v.ExceptionDetails != nil {
		t.Fatalf("the page's script failed: %s %s\n%s", v.ExceptionDetails.Text, v.ExceptionDetails.Exception.Description, logged.String())
	}
	text, _ := v.Result.Value.(string)
	return text, logged.String()
}

// benchPage runs benchScript in the page at url and returns each
// operation's times.
func benchPage(t *testing.T, chrome, profile, url string, repeats int) map[string][]float64 {
	text, logged := evalInPage(t, chrome, profile, url, strings.ReplaceAll(benchScript, "REPEATS", fmt.Sprint(repeats)))
	times := map[string][]float64{}
	if err := json.Unmarshal([]byte(text), &times); err != nil {
		t.Fatalf("the benchmark returned %q: %v\n%s", text, err, logged)
	}
	return times
}

func median(xs []float64) float64 {
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	if len(s) == 0 {
		return -1
	}
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

// siteSize is what a browser downloads of a site: the bytes of its
// files, and the bytes once each is gzipped, as a server sends them.
func siteSize(t *testing.T, dir string) (int, int) {
	raw, packed := 0, 0
	err := filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		var z bytes.Buffer
		w, _ := gzip.NewWriterLevel(&z, gzip.BestCompression)
		w.Write(b)
		w.Close()
		raw += len(b)
		packed += z.Len()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw, packed
}

// TestUIBench runs the keyed benchmark's nine operations on
// testdata/uibench, the page written with std/ui, in a headless
// Chromium (docs/components.md, step 7): every operation must reach its
// result, which is the test, and the time each took is logged, which
// is the measurement. It fails on no number.
//
// The same operations are then run on testdata/uibench-preact, the
// same page written with Preact, whose two files are kept with their
// licence in its third_party directory, and the two are logged side by
// side with each page's size. DEOX_UI_BENCH_REPEATS is how many times
// each operation runs (3 without it), and DEOX_UI_BENCH_OUT a file the
// figures are written to, as Markdown.
func TestUIBench(t *testing.T) {
	chrome := browser(t)
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	repeats := 3
	if r := os.Getenv("DEOX_UI_BENCH_REPEATS"); r != "" {
		fmt.Sscan(r, &repeats)
	}
	dir := t.TempDir()
	src, err := filepath.Abs("testdata/uibench")
	if err != nil {
		t.Fatal(err)
	}
	site := filepath.Join(dir, "deox")
	if o, errs, code := cli(t, t.TempDir(), dir, "", "web", "-o", site, src); code != 0 {
		t.Fatalf("deox web: exit %d\n%s%s", code, o, errs)
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(site)))
	defer srv.Close()
	ours := benchPage(t, chrome, filepath.Join(dir, "profile-deox"), srv.URL+"/", repeats)
	for _, op := range benchOps {
		if len(ours[op]) != repeats {
			t.Errorf("%s ran %d times, not %d", op, len(ours[op]), repeats)
		}
		for _, ms := range ours[op] {
			if ms < 0 {
				t.Errorf("%s: the page never showed its result", op)
			}
		}
	}
	// The same page written with Preact, whose two files are kept
	// beside it (testdata/uibench-preact/third_party/preact).
	theirSite := filepath.Join(dir, "preact")
	page, _ := filepath.Abs("testdata/uibench-preact")
	if err := os.MkdirAll(theirSite, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, from := range map[string]string{
		"index.html":    "index.html",
		"main.js":       "main.js",
		"preact.min.js": "third_party/preact/preact.min.js",
		"hooks.umd.js":  "third_party/preact/hooks.umd.js",
	} {
		b, err := os.ReadFile(filepath.Join(page, from))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(theirSite, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	psrv := httptest.NewServer(http.FileServer(http.Dir(theirSite)))
	defer psrv.Close()
	theirs := benchPage(t, chrome, filepath.Join(dir, "profile-preact"), psrv.URL+"/", repeats)
	for _, op := range benchOps {
		if len(theirs[op]) != repeats {
			t.Errorf("Preact, %s ran %d times, not %d", op, len(theirs[op]), repeats)
		}
		for _, ms := range theirs[op] {
			if ms < 0 {
				t.Errorf("Preact, %s: the page never showed its result", op)
			}
		}
	}
	var table strings.Builder
	table.WriteString("| Operation | std/ui, ms | Preact, ms | ratio |\n|---|---:|---:|---:|\n")
	for _, op := range benchOps {
		a, b := median(ours[op]), median(theirs[op])
		fmt.Fprintf(&table, "| %s | %.1f | %.1f | %.1f |\n", op, a, b, a/b)
	}
	raw, packed := siteSize(t, site)
	fmt.Fprintf(&table, "\nThe std/ui page: %d bytes, %d gzipped.\n", raw, packed)
	raw, packed = siteSize(t, theirSite)
	fmt.Fprintf(&table, "The Preact page: %d bytes, %d gzipped.\n", raw, packed)
	fmt.Fprintf(&table, "The median of %d runs of each operation, from the click to the frame after the document shows its result.\n", repeats)
	t.Logf("\n%s", table.String())
	if out := os.Getenv("DEOX_UI_BENCH_OUT"); out != "" {
		if err := os.WriteFile(out, []byte(table.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestUIHydrateBench times 10,000 rows taken over from the HTML a server
// rendered against the same rows built (testdata/uihydratebench,
// docs/hydration.md, step 3): each from the call, ui.hydrate's or
// ui.run's, to the first animation frame after the render, in a headless
// Chromium, the median of DEOX_UI_BENCH_REPEATS runs (3 without it), the
// modes taken in turn. Parsing the server's HTML is not counted: the
// page fills its mount before the clock starts, as a page that arrived
// with it would hold it. Every run must report a time, which is the
// test; the times are logged.
func TestUIHydrateBench(t *testing.T) {
	chrome := browser(t)
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	repeats := 3
	if r := os.Getenv("DEOX_UI_BENCH_REPEATS"); r != "" {
		fmt.Sscan(r, &repeats)
	}
	dir := t.TempDir()
	src, err := filepath.Abs("testdata/uihydratebench")
	if err != nil {
		t.Fatal(err)
	}
	site := filepath.Join(dir, "site")
	if o, errs, code := cli(t, t.TempDir(), dir, "", "web", "-o", site, src); code != 0 {
		t.Fatalf("deox web: exit %d\n%s%s", code, o, errs)
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(site)))
	defer srv.Close()
	report := regexp.MustCompile(`<p id="report">([^<]*)</p>`)
	times := map[string][]float64{}
	for i := 0; i < repeats; i++ {
		for _, mode := range []string{"run", "hydrate"} {
			dom, logged := drive(t, chrome, filepath.Join(dir, fmt.Sprintf("profile-%s-%d", mode, i)), srv.URL+"/?arg="+mode)
			m := report.FindStringSubmatch(dom)
			var ms float64
			if m == nil || !strings.HasPrefix(m[1], mode+" ") {
				t.Fatalf("%s: the page reported %q\n%s", mode, m, logged)
			}
			if _, err := fmt.Sscan(strings.TrimPrefix(m[1], mode+" "), &ms); err != nil {
				t.Fatalf("%s: the page reported %q", mode, m[1])
			}
			times[mode] = append(times[mode], ms)
		}
	}
	run, hyd := median(times["run"]), median(times["hydrate"])
	t.Logf("10,000 rows to their first frame, the median of %d runs: built (ui.run) %.1f ms, taken over (ui.hydrate) %.1f ms, %.2f times", repeats, run, hyd, hyd/run)
}
