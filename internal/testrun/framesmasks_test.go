package testrun

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// What runMasks hands its runner, through the environment Run gives
// each test's process: the masks, as a JSON list, and each run's limit.
const (
	masksEnv     = "DEOX_FRAMES_MASKS"
	maskLimitEnv = "DEOX_FRAMES_MASK_LIMIT"
)

// TestMain is the package's tests, or runMasks's runner: this test
// binary run again as Options.Exec, with the masks in its environment.
func TestMain(m *testing.M) {
	if os.Getenv(masksEnv) != "" {
		os.Exit(maskRunner(os.Args[1:]))
	}
	os.Exit(m.Run())
}

// maskRunner runs argv, a test binary and its arguments, once per mask
// of $DEOX_FRAMES_MASKS, each with DEOX_CPU set to the mask and within
// $DEOX_FRAMES_MASK_LIMIT, the rest of its environment its own less
// those two. Each run's output is between a MASKRUN line and a MASKEND
// line, which names the mask and says "ok" or how the run ended, a
// corpus's with the input it failed on (Run keeps a fuzz process's last
// "input" line alone, which would be the last mask's). It is
// 1 when a run did not end well, 2 when it was given nothing to run.
func maskRunner(argv []string) int {
	var masks []string
	limit, err := time.ParseDuration(os.Getenv(maskLimitEnv))
	if err == nil {
		err = json.Unmarshal([]byte(os.Getenv(masksEnv)), &masks)
	}
	if err != nil || len(argv) == 0 || len(masks) == 0 {
		fmt.Printf("\nMASKEND \"\" the mask runner: %v, %d masks, nothing to run %v\n", err, len(masks), argv)
		return 2
	}
	name := "the tests"
	for i := range argv[:len(argv)-1] {
		if argv[i] == "--run" || argv[i] == "--run-fuzz" {
			name = argv[i+1]
		}
	}
	var env []string
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); k != masksEnv && k != maskLimitEnv && k != "DEOX_CPU" {
			env = append(env, kv)
		}
	}
	status := 0
	for _, m := range masks {
		fmt.Printf("MASKRUN %s\n", strconv.Quote(m))
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Env = append(env[:len(env):len(env)], "DEOX_CPU="+m)
		w := &inputLine{w: os.Stdout}
		cmd.Stdout, cmd.Stderr = w, w
		cmd.WaitDelay = time.Second
		err := cmd.Run()
		cancel()
		w.end()
		how := "ok"
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			how = fmt.Sprintf("%s: timed out after %s", name, limit)
		case err != nil:
			how = fmt.Sprintf("%s: %v", name, err)
		}
		if how != "ok" {
			status = 1
			if w.last != "" {
				how += "; " + w.last
			}
		}
		// After a newline of its own: the run's last line may have had
		// none, and Run drops the empty line this leaves.
		fmt.Printf("\nMASKEND %s %s\n", strconv.Quote(m), how)
	}
	return status
}

// inputLine passes what a run writes on to w and keeps the last line
// that names a fuzz input, "input FILE", as the corpus engine writes it
// before each input.
type inputLine struct {
	w    io.Writer
	part []byte
	last string
}

func (l *inputLine) Write(p []byte) (int, error) {
	l.part = append(l.part, p...)
	for {
		i := bytes.IndexByte(l.part, '\n')
		if i < 0 {
			break
		}
		l.line(string(l.part[:i]))
		l.part = l.part[i+1:]
	}
	return l.w.Write(p)
}

// end takes a last line with no newline.
func (l *inputLine) end() {
	l.line(string(l.part))
	l.part = nil
}

func (l *inputLine) line(s string) {
	if strings.HasPrefix(s, "input ") {
		l.last = s
	}
}

// maskRun is what the runs under one DEOX_CPU mask wrote, and how those
// that did not end well ended.
type maskRun struct {
	out    string   // each run's lines, one run after another
	runs   int      // one per test the options select
	failed []string // "TEST: how it ended", in the order they ran
}

// runMasks runs the tests of dir that opts selects as the frames tests
// want them (#2436): the package built once, as opts says, and each
// test and each fuzz function's corpus run under each DEOX_CPU mask of
// masks, opts.Timeout the limit of each run. The runtime reads the mask when the program starts
// (dx_cpu_probe) and no part of a build reads it, so this binary is
// the one each mask's own build made. A test fails in res when it
// failed under any mask; runs says which, mask by mask, with each
// mask's output. out is all Run wrote.
func runMasks(t *testing.T, opts Options, dir string, masks []string) (runs map[string]*maskRun, res *Result, out string, err error) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		return nil, nil, "", err
	}
	list, err := json.Marshal(masks)
	if err != nil {
		return nil, nil, "", err
	}
	limit := opts.Timeout
	if limit == 0 {
		limit = time.Minute
	}
	t.Setenv(masksEnv, string(list))
	t.Setenv(maskLimitEnv, limit.String())
	// Each test a process of its own, which the runner runs per mask:
	// testBatch's default. Set only when the environment asks for a
	// batch, so that otherwise each program's environment is what it was
	// with a build per mask, DEOX_CPU apart (main lane's review).
	if v := os.Getenv("DEOX_TEST_BATCH"); v != "" && v != "0" {
		t.Setenv("DEOX_TEST_BATCH", "0")
	}
	// The fuzz functions' corpora too: a kernel the mask selects is
	// theirs as well (aesgcm's ghash_paths_agree asks clmul_hw).
	opts.Exec, opts.ExecFuzz = []string{self}, true
	opts.Verbose = true
	opts.Timeout = time.Duration(len(masks))*(limit+5*time.Second) + 30*time.Second
	var b strings.Builder
	res, err = Run(opts, dir, &b)
	out = b.String()
	if err != nil {
		return nil, res, out, err
	}
	runs = map[string]*maskRun{}
	var lines *strings.Builder
	var at *maskRun
	for _, line := range strings.Split(out, "\n") {
		// Run sets each line of a test's output in by five spaces.
		line = strings.TrimPrefix(line, "     ")
		switch {
		case strings.HasPrefix(line, "MASKRUN "):
			m, err := strconv.Unquote(strings.TrimPrefix(line, "MASKRUN "))
			if err != nil {
				return nil, res, out, fmt.Errorf("the mask runner wrote %q", line)
			}
			if runs[m] == nil {
				runs[m] = &maskRun{}
			}
			at, lines = runs[m], &strings.Builder{}
		case strings.HasPrefix(line, "MASKEND "):
			rest := strings.TrimPrefix(line, "MASKEND ")
			q, err := strconv.QuotedPrefix(rest)
			m, uerr := strconv.Unquote(q)
			if err != nil || uerr != nil || at == nil || runs[m] != at {
				return nil, res, out, fmt.Errorf("the mask runner wrote %q", line)
			}
			at.out += lines.String()
			at.runs++
			if how := strings.TrimPrefix(rest[len(q):], " "); how != "ok" {
				at.failed = append(at.failed, how)
			}
			at, lines = nil, nil
		case at != nil:
			lines.WriteString(line + "\n")
		}
	}
	if at != nil {
		return nil, res, out, fmt.Errorf("a run under DEOX_CPU=%q did not end its output:\n%s", maskOf(runs, at), out)
	}
	return runs, res, out, nil
}

// maskOf is the mask whose runs r is.
func maskOf(runs map[string]*maskRun, r *maskRun) string {
	for m, x := range runs {
		if x == r {
			return m
		}
	}
	return "?"
}

// TestRunMasks holds runMasks: one build, each test and the fuzz
// function's corpus run under each mask, each mask's output and ends
// kept apart, a run that fails or hangs under one mask that mask's
// alone, and a hang ended by the mask's own limit while the other
// masks still run (#2436).
func TestRunMasks(t *testing.T) {
	// No -short skip: one build and twelve short runs, about 3 s, the
	// quick tier's check of the runner the frames tests use.
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	t.Setenv("CC", hostCC())
	t.Setenv("DEOX_TCC", "")
	dir := batchFixture(t, map[string]string{
		"masks_test.dx": `import "os"

fn mask() -> string {
    if let Some(m) = os.env("DEOX_CPU") {
        return m
    }
    return "unset"
}

@test fn prints_its_mask() {
    println(f"MASK [{mask()}]")
}

@test fn fails_under_none() {
    assert(mask() != "none", "under none")
}

@test fn hangs_under_aes() {
    if mask() == "-aes" {
        loop {}
    }
}

@fuzz fn fuzz_fails_under_none(data: string) {
    assert(!(mask() == "none" && data == "bad"), "bad under none")
}
`,
		// The input that fails is not the corpus's last, and its mask
		// not the last mask: its "input" line is the one to keep
		// (rename's review).
		"testdata/fuzz/fuzz_fails_under_none/a_good": "good",
		"testdata/fuzz/fuzz_fails_under_none/b_bad":  "bad",
		"testdata/fuzz/fuzz_fails_under_none/c_good": "good",
	})
	masks := []string{"", "none", "-aes"}
	runs, res, out, err := runMasks(t, Options{StdRoot: "../../std", Timeout: 3 * time.Second}, dir, masks)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if res.Passed != 1 || res.Failed != 3 {
		t.Errorf("%d passed, %d failed, want 1 and 3 (a test or a corpus fails when it fails under any mask):\n%s", res.Passed, res.Failed, out)
	}
	if n := outsideMasks(runs, res); n != 0 {
		t.Errorf("%d failed outside the masks' runs, want none:\n%s", n, out)
	}
	if len(runs) != len(masks) {
		t.Fatalf("%d masks ran, want %d:\n%s", len(runs), len(masks), out)
	}
	want := map[string][]string{
		"":     nil,
		"none": {"fails_under_none", "fuzz_fails_under_none"},
		"-aes": {"hangs_under_aes"},
	}
	for _, m := range masks {
		r := runs[m]
		if r == nil {
			t.Errorf("DEOX_CPU=%q did not run:\n%s", m, out)
			continue
		}
		if r.runs != 4 {
			t.Errorf("DEOX_CPU=%q: %d runs, want one per test and one for the corpus, 4", m, r.runs)
		}
		if !strings.Contains(r.out, "MASK ["+m+"]") {
			t.Errorf("DEOX_CPU=%q: its runs' output does not show the mask:\n%s", m, r.out)
		}
		for _, other := range masks {
			if other != m && strings.Contains(r.out, "MASK ["+other+"]") {
				t.Errorf("DEOX_CPU=%q: holds DEOX_CPU=%q's output:\n%s", m, other, r.out)
			}
		}
		if len(r.failed) != len(want[m]) {
			t.Errorf("DEOX_CPU=%q: failed %q, want %q", m, r.failed, want[m])
			continue
		}
		for i, name := range want[m] {
			if !strings.HasPrefix(r.failed[i], name+": ") {
				t.Errorf("DEOX_CPU=%q: failed %q, want %s first", m, r.failed[i], name)
			}
		}
	}
	// The corpus's failure names the input it failed on, which Run,
	// keeping a fuzz process's last input line alone, would take from
	// the last mask's runs.
	if f := runs["none"]; f != nil && len(f.failed) == 2 && !strings.HasSuffix(f.failed[1], "; input testdata/fuzz/fuzz_fails_under_none/b_bad") {
		t.Errorf("the corpus's failure under none: %q, want it to end with the input that failed, b_bad", f.failed[1])
	}
	if f := runs["-aes"]; f != nil && len(f.failed) == 1 && !strings.Contains(f.failed[0], "timed out after 3s") {
		t.Errorf("the hang under -aes: %q, want its mask's limit, 3s", f.failed[0])
	}
}

// outsideMasks is how many of res's failures are not a test's or a
// corpus's under a mask of runs: a failure of the runner itself.
func outsideMasks(runs map[string]*maskRun, res *Result) int {
	failed := map[string]bool{}
	for _, r := range runs {
		for _, f := range r.failed {
			name, _, _ := strings.Cut(f, ": ")
			failed[name] = true
		}
	}
	return res.Failed - len(failed)
}
