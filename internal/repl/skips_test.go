package repl

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

// skipRecorder is a skipper that records which of Skipf and Fatalf a
// decision called, and with what.
type skipRecorder struct {
	skipped, failed string
}

func (r *skipRecorder) Helper() {}

func (r *skipRecorder) Skipf(format string, args ...any) { r.skipped = fmt.Sprintf(format, args...) }

func (r *skipRecorder) Fatalf(format string, args ...any) { r.failed = fmt.Sprintf(format, args...) }

// TestHostErrorsFail: a session test skips only when its compiler is not
// installed, in the "no TOOL" form, and fails on any other error of its
// host (#2504). Each changed site is held with an error planted: the
// compiler missing, as HostCompiler says it, and one that is not; the
// sanitizer's probe failing, and the host failing once the probe built.
func TestHostErrorsFail(t *testing.T) {
	missing := &noCompiler{cc: "cc-not-here", err: &exec.Error{Name: "cc-not-here", Err: exec.ErrNotFound}}
	if _, err := exec.LookPath("cc-not-here"); err == nil {
		t.Fatal("cc-not-here is on PATH")
	}
	cases := []struct {
		name       string
		run        func(r *skipRecorder)
		skip, fail string
	}{
		{"compiler missing", func(r *skipRecorder) { hostUnavailable(r, missing) }, "no cc-not-here", ""},
		{"compiler missing, wrapped", func(r *skipRecorder) { hostUnavailable(r, fmt.Errorf("making the host: %w", missing)) }, "no cc-not-here", ""},
		{"any other error", func(r *skipRecorder) { hostUnavailable(r, errors.New("deox.h:12: error: unknown type name")) }, "", "the session's compiler: deox.h:12"},
		{"a command that ran and failed", func(r *skipRecorder) {
			hostUnavailable(r, &exec.ExitError{})
		}, "", "the session's compiler"},
		{"no sanitizer", func(r *skipRecorder) { asanUnavailable(r, errors.New("cannot find libasan"), nil) }, "no AddressSanitizer here", ""},
		{"the host broken, the sanitizer there", func(r *skipRecorder) {
			asanUnavailable(r, nil, errors.New("deox_core.h:40: error"))
		}, "", "the session's host with AddressSanitizer"},
		{"both there", func(r *skipRecorder) { asanUnavailable(r, nil, nil) }, "", ""},
	}
	for _, c := range cases {
		var r skipRecorder
		c.run(&r)
		switch {
		case c.skip != "" && !strings.HasPrefix(r.skipped, c.skip):
			t.Errorf("%s: skipped %q, failed %q; want a skip %q", c.name, r.skipped, r.failed, c.skip)
		case c.fail != "" && !strings.HasPrefix(r.failed, c.fail):
			t.Errorf("%s: skipped %q, failed %q; want a failure %q", c.name, r.skipped, r.failed, c.fail)
		case c.skip == "" && r.skipped != "":
			t.Errorf("%s: skipped %q, want no skip", c.name, r.skipped)
		case c.fail == "" && r.failed != "":
			t.Errorf("%s: failed %q, want no failure", c.name, r.failed)
		}
	}
	// HostCompiler's own error for a compiler not on PATH is the one
	// hostUnavailable skips on.
	t.Setenv("CC", "cc-not-here")
	_, err := HostCompiler(t.TempDir())
	var r skipRecorder
	hostUnavailable(&r, err)
	if r.skipped != "no cc-not-here" || r.failed != "" {
		t.Errorf("HostCompiler with CC not on PATH: skipped %q, failed %q; want a skip \"no cc-not-here\"", r.skipped, r.failed)
	}
	if err == nil || err.Error() != "inputs are run through a C compiler, and cc-not-here is not on PATH" {
		t.Errorf("HostCompiler's error is %v: a session says it", err)
	}
}
