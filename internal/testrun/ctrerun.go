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
	ctRerunCut    = 0.01 // a class's fraction cut further than this from another's, or from its own in the other run: the cut moved the means
)

// The classes a rerun reads, and its verdicts.
const (
	ctZeros = 0
	ctFixed = 1

	ctGrew         = "grew"
	ctNoGrowth     = "did not grow"
	ctUnclearCut   = "unclear, the cut"
	ctUnclearFloor = "unclear, under the floor"
	ctUnclearFlip  = "unclear, the sign flipped"
	ctRerunFailed  = "failed"
)

// ctRerunClasses are the classes a pass at tz and tf reruns, of ctZeros
// and ctFixed: each whose |t| reached level, both when both did, each
// judged on its own (#2220); none when neither did.
func ctRerunClasses(tz, tf, level float64) []int {
	var classes []int
	if math.Abs(tz) >= level {
		classes = append(classes, ctZeros)
	}
	if math.Abs(tf) >= level {
		classes = append(classes, ctFixed)
	}
	return classes
}

// ctRerunJudge is the verdict on a rerun: short and long are the class's
// signed t in the run that passed and in the rerun, shortCut and longCut
// each run's fraction cut per class (nil when the run printed none), and
// longFailed whether the rerun read past 10. g is long over √factor
// times short, 1 for a difference that held and grew as the rule says.
// The cut-off is set once per process, from its first calls, so it can
// land elsewhere in the rerun and take every class alike (window 29):
// the guard compares each class's fraction between the runs as well as
// the classes within each run, and unknown fractions are unclear too.
// A sign that flipped is no growth while |long| is under the floor, as
// noise reads; at the floor or past it the rerun read a difference past
// every null on record, the other way, which the square-root rule says
// nothing of: unclear, neither confirmed nor dismissed (#2220).
func ctRerunJudge(short, long float64, shortCut, longCut []float64, longFailed bool) (string, float64) {
	g := 0.0
	if short != 0 {
		g = long / (math.Sqrt(ctRerunFactor) * short)
	}
	switch {
	case longFailed:
		return ctRerunFailed, g
	case cutReason(shortCut, longCut) != "":
		return ctUnclearCut, g
	case math.Signbit(long) != math.Signbit(short) && math.Abs(long) >= ctRerunFloor:
		return ctUnclearFlip, g
	case g < ctRerunGrowth:
		return ctNoGrowth, g
	case math.Abs(long) < ctRerunFloor:
		return ctUnclearFloor, g
	}
	return ctGrew, g
}

// cutReason says why the two runs' cuts make a rerun unclear, or is
// empty when they don't: a fraction unknown, the classes more than
// ctRerunCut apart in either run, or a class's fraction moved more than
// that between the runs.
func cutReason(shortCut, longCut []float64) string {
	if len(shortCut) != 3 || len(longCut) != 3 {
		return "the fractions cut are unknown"
	}
	if d := math.Max(cutSpread(shortCut), cutSpread(longCut)); d > ctRerunCut {
		return fmt.Sprintf("the cut took the classes %.3f apart", d)
	}
	moved := 0.0
	for i := range shortCut {
		moved = math.Max(moved, math.Abs(longCut[i]-shortCut[i]))
	}
	if moved > ctRerunCut {
		return fmt.Sprintf("the cut moved %.3f between the runs", moved)
	}
	return ""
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
// classes' figures asked for, and judges each class that crossed in the
// short run, from the one rerun. It returns the lines to print under
// the test's, a class's each, or, when the rerun read past 10, timed
// out or gave no figure, in fail what to add to the test's FAIL line,
// and in notes what the rerun printed on its standard error and how it
// died.
func ctRerun(bin, dir, name string, budget, timeout time.Duration, short ctReading, classes []int) (lines []string, fail string, notes []string) {
	long := time.Duration(float64(budget) * ctRerunFactor)
	ctx, cancel := context.WithTimeout(context.Background(), long+timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--ct", name, strconv.FormatFloat(long.Seconds(), 'f', -1, 64))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "DEOX_CT_STATS=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	r, err := readCt(stdout.String())
	if runErr != nil {
		for _, l := range strings.Split(strings.TrimRight(stderr.String(), "\n"), "\n") {
			if l != "" {
				notes = append(notes, "rerun: "+l)
			}
		}
		if d := diedOf(runErr, stderr.Bytes()); d != "" && ctx.Err() != context.DeadlineExceeded {
			notes = append(notes, "rerun: "+d)
		}
	}
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		return nil, fmt.Sprintf("; rerun %s: timed out after %s", long, long+timeout), notes
	case err != nil || r.name != name:
		return nil, fmt.Sprintf("; rerun %s: no figure", long), notes
	case runErr != nil:
		// Past 10 in either class, whatever its sign.
		return nil, fmt.Sprintf("; rerun %s: |t| = %.1f over %d calls: the time depends on the input%s", long, math.Abs(r.t), r.kept, ctSeparated(r.tz, r.tf)), notes
	}
	for _, class := range classes {
		which, s, l := "zeros", short.tz, r.tz
		if class == ctFixed {
			which, s, l = "fixed", short.tf, r.tf
		}
		verdict, g := ctRerunJudge(s, l, short.cut, r.cut, false)
		switch verdict {
		case ctUnclearCut:
			verdict = "unclear, " + cutReason(short.cut, r.cut)
		case ctUnclearFloor:
			verdict = fmt.Sprintf("unclear, under %.0f: nulls read up to 6.2 at 60 s on the machine of record", ctRerunFloor)
		case ctUnclearFlip:
			verdict += ": a difference past the nulls on record, the other way"
		}
		lines = append(lines, fmt.Sprintf("rerun %s: %s |t| %.1f (was %.1f), %.2f of the √%.0f growth: %s", long, which, math.Abs(l), math.Abs(s), g, ctRerunFactor, verdict))
	}
	return lines, "", nil
}
