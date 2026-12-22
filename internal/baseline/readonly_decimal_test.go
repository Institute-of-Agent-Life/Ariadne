package baseline_test

import (
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
)

func TestWithinTolerance(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		a, b, limit   string
		want, invalid bool
	}{
		{"0.6827833005914464", "0.68278330159144640", "1e-9", true, false},
		{"0.68278330159144639", "0.6827833005914464", "1e-9", true, false},
		{"0.6827833005914464", "0.68278330159144641", "1e-9", false, false},
		{"0.6827833005914464", "0.68278330059144641", "0", false, false},
		{"-1.25e-2", "-.01250", "0", true, false},
		{"x", "x", "0", false, true}, {"0", "NaN", "1", false, true}, {"1", "1", "-1", false, true}, {"1", "1", "", false, true},
	} {
		got, e := baseline.WithinTolerance(tc.a, tc.b, tc.limit)
		if got != tc.want || (e != nil) != tc.invalid {
			t.Errorf("%v: %t %v", tc, got, e)
		}
	}
}
