package testrun

import (
	"io"
	"time"

	"github.com/poolpOrg/deox/internal/checker"
)

// DEOX_TEST_BATCH (#2203): not yet; the tests in batch_test.go say what
// it does.

func testBatch() (on, reverse bool, err error) { return false, false, nil }

func batchRefusal(opts Options, info *checker.Info) string { return "" }

type batchResult struct {
	name     string
	output   []byte
	elapsed  time.Duration
	failed   bool
	timedOut bool
	died     string
}

func runBatch(argv []string, dir string, env []string, names []string, timeout time.Duration) []batchResult {
	return nil
}

func reportBatch(results []batchResult, timeout time.Duration, verbose bool, res *Result, out io.Writer) {}
