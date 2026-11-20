package testrun

import (
	"testing"
	"time"
)

// The limit on one test grows with what the C flags do to its speed.
func TestDefaultTimeout(t *testing.T) {
	for _, tc := range []struct {
		flags []string
		want  time.Duration
	}{
		{nil, time.Minute},
		{[]string{"-O3", "-march=native"}, time.Minute},
		{[]string{"-fsanitize=address,undefined"}, 10 * time.Minute},
		{[]string{"-g", "-fsanitize=thread"}, 10 * time.Minute},
		{[]string{"-O0"}, 10 * time.Minute},
	} {
		if got := defaultTimeout(tc.flags); got != tc.want {
			t.Errorf("defaultTimeout(%v) = %s, want %s", tc.flags, got, tc.want)
		}
	}
}
