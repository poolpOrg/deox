package testrun

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestConnectionTaskFrames reads a reused task stack after the QUIC
// handshake/protection core has finished. The native control must find
// planted bytes on that same stack before a clean result counts.
func TestConnectionTaskFrames(t *testing.T) {
	if testing.Short() {
		t.Skip("builds crypto frame probes on both backends and CPU paths")
	}
	if (runtime.GOOS != "linux" && runtime.GOOS != "darwin") || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("the read below a call is of Linux or macOS on amd64 or arm64")
	}
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CC", hostCC())
	t.Setenv("DEOX_TCC", "")
	t.Setenv("DEOX_WORKERS", "1")
	t.Setenv("DEOX_CONNECTION_FRAMES", "1")
	row := regexp.MustCompile(`(?m)^\s*FRAMES (quic task .+): keys (\d+) reach (-?\d+) deepest (\d+)$`)
	// Each run's mask is runMasks's; this is the build's, which does not
	// read it, and any run outside the masks'.
	t.Setenv("DEOX_CPU", "")
	masks := []string{"", "none"}
	for _, backend := range []string{"c", "llvm"} {
		for _, mode := range []string{"fast", "release"} {
			// Built once and run under each mask, a subtest each, of the
			// name it had when each mask built it again (#2436).
			t.Run(fmt.Sprintf("%s/%s", backend, mode), func(t *testing.T) {
				runs, res, out, err := runMasks(t, Options{StdRoot: std, Timeout: time.Minute, Mode: mode, Backend: backend, Run: regexp.MustCompile(`^the_stack_below_a_connection_task_is_scanned$`)}, filepath.Join(std, "net/quic"), masks)
				if err != nil || res.Passed+res.Failed == 0 {
					t.Fatalf("%v, no test ran:\n%s", err, out)
				}
				if n := outsideMasks(runs, res); n != 0 {
					t.Errorf("%d failed outside the masks' runs:\n%s", n, out)
				}
				for _, mask := range masks {
					t.Run("DEOX_CPU="+mask, func(t *testing.T) {
						r := runs[mask]
						if r == nil || r.runs == 0 {
							t.Fatalf("did not run:\n%s", out)
						}
						if len(r.failed) != 0 {
							t.Fatalf("%s:\n%s", strings.Join(r.failed, "; "), r.out)
						}
						if !strings.Contains(r.out, "TASK CONTROL reused true pieces 4") {
							t.Fatalf("missing pooled-stack control:\n%s", r.out)
						}
						rows := row.FindAllStringSubmatch(r.out, -1)
						if len(rows) != 3 {
							t.Fatalf("%d rows, want 3:\n%s", len(rows), r.out)
						}
						for _, w := range rows {
							t.Logf("%s: keys %s reach %s deepest %s", w[1], w[2], w[3], w[4])
							// The read must cover where the handshake's own
							// calls began on the reused stack (#2395).
							if reach, _ := strconv.Atoi(w[3]); reach < 0 || reach > 32768 {
								t.Errorf("%s: the read does not cover the handshake's calls: reach %s", w[1], w[3])
							}
							if w[2] != "0" {
								t.Errorf("%s: found %s secret pieces on the reused task stack", w[1], w[2])
							}
						}
					})
				}
			})
		}
	}
}
