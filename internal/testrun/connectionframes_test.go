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
	for _, mask := range []string{"", "none"} {
		for _, backend := range []string{"c", "llvm"} {
			for _, mode := range []string{"fast", "release"} {
				t.Run(fmt.Sprintf("%s/%s/DEOX_CPU=%s", backend, mode, mask), func(t *testing.T) {
					t.Setenv("DEOX_CPU", mask)
					var out strings.Builder
					res, err := Run(Options{StdRoot: std, Timeout: time.Minute, Verbose: true, Mode: mode, Backend: backend, Run: regexp.MustCompile(`^the_stack_below_a_connection_task_is_scanned$`)}, filepath.Join(std, "net/quic"), &out)
					if err != nil || res.Failed != 0 || res.Passed == 0 {
						t.Fatalf("%v, %d passed, %d failed:\n%s", err, res.Passed, res.Failed, out.String())
					}
					if !strings.Contains(out.String(), "TASK CONTROL reused true pieces 4") {
						t.Fatalf("missing pooled-stack control:\n%s", out.String())
					}
					rows := row.FindAllStringSubmatch(out.String(), -1)
					if len(rows) != 3 {
						t.Fatalf("%d rows, want 3:\n%s", len(rows), out.String())
					}
					for _, r := range rows {
						t.Logf("%s: keys %s reach %s deepest %s", r[1], r[2], r[3], r[4])
						// The read must cover where the handshake's own
						// calls began on the reused stack (#2395).
						if reach, _ := strconv.Atoi(r[3]); reach < 0 || reach > 32768 {
							t.Errorf("%s: the read does not cover the handshake's calls: reach %s", r[1], r[3])
						}
						if r[2] != "0" {
							t.Errorf("%s: found %s secret pieces on the reused task stack", r[1], r[2])
						}
					}
				})
			}
		}
	}
}
