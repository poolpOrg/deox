package repl

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// secretSession is the table of #2261: a Secret[T] held every way an
// input can hold one, each shown, then the session listed, ended by a
// panic and replayed. The secret is 197, which no input writes (seed
// makes it), so that a grep of everything the session says finds its
// digits only where a secret was shown (SPEC §4.6: a secret is never
// formatted).
var secretSession = []string{
	"fn seed() -> u8 => 90 + 107",
	"struct W { v: Secret[u8] }",
	"fn boom() { panic(\"boom\") }",
	"let k: Secret[u8] = seed()",
	"k",
	"let ks = [Secret[u8]][seed(), seed()]",
	"let t = (k, 5)",
	"let o = Some(k)",
	"let w = W{ v: k }",
	"let m = [string, Secret[u8]]{\"a\": k}",
	"let r: Result[Secret[u8], string] = Ok(k)",
	"let a: [2]Secret[u8] = [k, k]",
	"let f = fn() -> Secret[u8] { return k }",
	"f()",
	":list",
	"boom()",
	":replay",
}

// secretShown is what the session shows of each holder: its type, and
// … where a secret is.
var secretShown = []string{
	"k: Secret[u8] = …",
	"Secret[u8] = …",
	"ks: List[Secret[u8]] = […, …]",
	"t: (Secret[u8], int) = (…, 5)",
	"o: Secret[u8]? = Some(…)",
	"w: W = W{v: …}",
	"r: Result[Secret[u8], string] = Ok(…)",
	"a: [2]Secret[u8] = […, …]",
}

// TestSessionShowsNoSecret runs secretSession with the fast path on and
// off: what it prints and its errors hold no secret's digits, and each
// holder is shown with … where the secret is, before the restart and
// after the replay.
func TestSessionShowsNoSecret(t *testing.T) {
	for _, fast := range []bool{false, true} {
		name := "compiled"
		if fast {
			name = "fast"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out, errs, _ := runSessionFast(t, strings.Join(secretSession, "\n")+"\n:quit\n", fast)
			checkNoSecret(t, out+errs)
			for _, w := range secretShown {
				if n := strings.Count(out, w+"\n"); n < 2 {
					t.Errorf("%q shown %d times, want before the restart and after the replay:\n%s", w, n, out)
				}
			}
		})
	}
}

// TestJSONShowsNoSecret is secretSession under -json: no reply holds a
// secret's digits, and each holder is shown with … where the secret is.
func TestJSONShowsNoSecret(t *testing.T) {
	t.Parallel()
	s := newSession(t)
	sink, err := os.Create(filepath.Join(t.TempDir(), "sink"))
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()
	s.Start(compiler(t), sink, sink)
	s.Capture()
	var in strings.Builder
	for _, l := range secretSession {
		key := "input"
		if strings.HasPrefix(l, ":") {
			key = "command"
		}
		b, _ := json.Marshal(map[string]string{key: l})
		in.WriteString(string(b) + "\n")
	}
	var out strings.Builder
	RunJSON(s, strings.NewReader(in.String()), &out, nil)
	sink.Close()
	written, _ := os.ReadFile(sink.Name())
	checkNoSecret(t, out.String()+string(written))
	for _, w := range secretShown {
		b, _ := json.Marshal(w)
		if !strings.Contains(out.String(), `"shown":`+string(b)) {
			t.Errorf("no reply shows %s:\n%s", b, out.String())
		}
	}
}

// checkNoSecret fails when text holds the secret's digits.
func checkNoSecret(t *testing.T, text string) {
	t.Helper()
	if strings.Contains(text, "197") {
		t.Errorf("the session said the secret's value:\n%s", text)
	}
}
