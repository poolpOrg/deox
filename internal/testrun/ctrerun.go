package testrun

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// -ctrerun (#1896, box 3; docs/secrets.md): a timing test that passes
// with the |t| of zeros or of the fixed pattern at ctRerunLevel or more
// is run again, in a process of its own, for ctRerunFactor times the
// budget, and the class that crossed is read by the square-root rule: a
// constant difference makes t grow by √ctRerunFactor, noise does not.
// The thresholds are from the record of one machine, an AMD Ryzen AI
// Max+ 395 (#1892, window 22), not general constants.
const (
	ctRerunLevel  = 3.0  // the issue's figure; #1892's bounded read 3.7 at 10 s
	ctRerunFactor = 6.0  // 10 s against 60 s, as the record compares them
	ctRerunGrowth = 0.5  // half the predicted growth: the short run was chosen for being high
	ctRerunFloor  = 7.0  // above window 22's largest null at 60 s, 6.2
	ctRerunCut    = 0.01 // the classes' fractions cut further apart than this: the cut moved them
)

// The classes a rerun reads, and its verdicts.
const (
	ctZeros = 0
	ctFixed = 1

	ctGrew         = "grew"
	ctNoGrowth     = "did not grow"
	ctUnclearCut   = "unclear, the cut"
	ctUnclearFloor = "unclear, under the floor"
	ctRerunFailed  = "failed"
)

// ctRerunClass is the class a pass at tz and tf reruns, ctZeros or
// ctFixed: the one whose |t| reached level, the larger when both did;
// -1 when neither did.
func ctRerunClass(tz, tf, level float64) int {
	switch {
	case math.Abs(tz) >= level && math.Abs(tz) >= math.Abs(tf):
		return ctZeros
	case math.Abs(tf) >= level:
		return ctFixed
	}
	return -1
}

// ctRerunJudge is the verdict on a rerun: short and long are the class's
// signed t in the run that passed and in the rerun, shortCut and longCut
// each run's fraction cut per class (nil when the run printed none), and
// longFailed whether the rerun read past 10. g is long over √factor
// times short, 1 for a difference that held and grew as the rule says.
func ctRerunJudge(short, long float64, shortCut, longCut []float64, longFailed bool) (string, float64) {
	g := 0.0
	if short != 0 {
		g = long / (math.Sqrt(ctRerunFactor) * short)
	}
	switch {
	case longFailed:
		return ctRerunFailed, g
	case math.Max(cutSpread(shortCut), cutSpread(longCut)) > ctRerunCut:
		return ctUnclearCut, g
	case g < ctRerunGrowth:
		return ctNoGrowth, g
	case math.Abs(long) < ctRerunFloor:
		return ctUnclearFloor, g
	}
	return ctGrew, g
}

// cutSpread is how far apart the classes' fractions cut are, 0 when
// none are known.
func cutSpread(cut []float64) float64 {
	if len(cut) == 0 {
		return 0
	}
	lo, hi := cut[0], cut[0]
	for _, c := range cut {
		lo, hi = math.Min(lo, c), math.Max(hi, c)
	}
	return hi - lo
}

// ctReading is what a timing test's binary printed: its name, t, calls
// kept, the signed t of zeros and of the fixed pattern, and each class's
// fraction cut when it printed its classes (DEOX_CT_STATS).
type ctReading struct {
	name   string
	t      float64
	kept   int64
	tz, tf float64
	cut    []float64
}

func readCt(stdout string) (ctReading, error) {
	var r ctReading
	if _, err := fmt.Sscanf(stdout, "%s %g %d %g %g", &r.name, &r.t, &r.kept, &r.tz, &r.tf); err != nil {
		return r, err
	}
	for _, line := range strings.Split(stdout, "\n") {
		var name string
		var n, mean, sd, cut float64
		if k, _ := fmt.Sscanf(line, "class %s %g %g %g %g", &name, &n, &mean, &sd, &cut); k == 5 {
			r.cut = append(r.cut, cut)
		}
	}
	return r, nil
}

// ctRerun runs the test name again for factor times budget, with the
// classes' figures asked for, and judges the class that crossed in the
// short run. It returns the line to print under the test's, or, when
// the rerun read past 10 or failed to give a figure, failed and what
// to add to the test's FAIL line.
func ctRerun(bin, dir, name string, budget, timeout time.Duration, short ctReading, class int) (line string, failed bool) {
	long := time.Duration(float64(budget) * ctRerunFactor)
	ctx, cancel := context.WithTimeout(context.Background(), long+timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--ct", name, strconv.FormatFloat(long.Seconds(), 'f', -1, 64))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "DEOX_CT_STATS=1")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	runErr := cmd.Run()
	r, err := readCt(stdout.String())
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		return fmt.Sprintf("; rerun %s: timed out after %s", long, long+timeout), true
	case err != nil || r.name != name:
		return fmt.Sprintf("; rerun %s: no figure", long), true
	case runErr != nil:
		return fmt.Sprintf("; rerun %s: |t| = %.1f over %d calls: the time depends on the input%s", long, math.Abs(r.t), r.kept, ctSeparated(r.tz, r.tf)), true
	}
	which, s, l := "zeros", short.tz, r.tz
	if class == ctFixed {
		which, s, l = "fixed", short.tf, r.tf
	}
	verdict, g := ctRerunJudge(s, l, short.cut, r.cut, false)
	switch verdict {
	case ctUnclearCut:
		verdict = fmt.Sprintf("unclear, the cut took the classes %.3f apart", math.Max(cutSpread(short.cut), cutSpread(r.cut)))
	case ctUnclearFloor:
		verdict = fmt.Sprintf("unclear, under %.0f: nulls read up to 6.2 at 60 s on the machine of record", ctRerunFloor)
	}
	return fmt.Sprintf("rerun %s: %s |t| %.1f (was %.1f), %.2f of the √%.0f growth: %s", long, which, math.Abs(l), math.Abs(s), g, ctRerunFactor, verdict), false
}
