package explain

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type groupChecks struct {
	c   *GroupCheck
	err error
}

func (g groupChecks) Without(string, string) (*GroupCheck, error) { return g.c, g.err }

// A group check is cited only when it left out the same rows of the same run.
func TestGroupCheckIsCitedOnlyWhenItIsTheSame(t *testing.T) {
	v := verified(t, "base")
	own := get[*Influence](t)(v.Influence("a7", DeleteRefit, nil))
	keys := []string{}
	for _, k := range v.frame.model.keys {
		if strings.HasPrefix(k, "a7-") {
			keys = append(keys, k)
		}
	}
	slices.Reverse(keys)
	same := GroupCheck{Run: "check", BaseRunSHA256: v.frame.RunSHA256, Removed: keys, Estimate: *own.EstimateAfter}
	x := get[*Influence](t)(v.Influence("a7", DeleteRefit, groupChecks{c: &same}))
	if x.Cited != "check" || !strings.HasPrefix(x.Label, "本机重算，未另立运行") {
		t.Fatalf("%+v", x)
	}
	for name, change := range map[string]func(*GroupCheck){
		"other base": func(c *GroupCheck) { c.BaseRunSHA256 = "0" },
		"fewer rows": func(c *GroupCheck) { c.Removed = keys[1:] },
		"more rows":  func(c *GroupCheck) { c.Removed = append(slices.Clone(keys), "a0-2025-01") },
	} {
		c := same
		change(&c)
		if x = get[*Influence](t)(v.Influence("a7", DeleteRefit, groupChecks{c: &c})); x.Cited != "" || x.Change == nil {
			t.Fatalf("%s %+v", name, x)
		}
	}
	c := same
	c.Estimate *= 1.01
	_, err := v.Influence("a7", DeleteRefit, groupChecks{c: &c})
	refused(t, err, "group_check_differs", "check")
	broken := errors.New("broken")
	if _, err = v.Influence("a7", DeleteRefit, groupChecks{err: broken}); err != broken {
		t.Fatal(err)
	}
}

// The deletion formula is shown only if a new fit confirms it.
func TestDeletionThatDisagreesIsRefused(t *testing.T) {
	v := panel(5).verify(t)
	x := get[*Influence](t)(v.Influence("a0", DeleteRefit, nil))
	rows := []string{}
	for i, p := range v.frame.products {
		if p == "a0" {
			rows = append(rows, v.frame.model.keys[i])
		}
	}
	if y, err := v.change(rows, DFBeta); err != nil || math.Abs(*y / *x.Change - 1) > 1e-8 {
		t.Fatal(y, err)
	}
	// The formula uses the rows that leave, and the new fit does not.
	at := v.fit.position("x")
	v.fit.rowsOf[at] = scaled(v.fit.rowsOf[at], 1+1e-6)
	_, err := v.change(rows, DFBeta)
	refused(t, err, "dfbeta_disagrees")
}

// A change that both ways of deletion have only as rounding is not given.
func TestChangeWithoutDigits(t *testing.T) {
	for power, known := range map[float64]bool{0x1p-52: false, 0x1p-20: true} {
		d := 901 * power
		m := plain("iid", []float64{-1, -1, 1, 1}, []float64{-1 + d, -1 - d, 1, 1})
		m.labels["app"] = []string{"a", "b", "c", "d"}
		f := m.frame(t)
		v := &Verification{State: Verified, frame: f, fit: get[*solution](t)(f.model.solve()), Correction: "none", Estimate: new(float64)}
		for _, method := range []string{DeleteRefit, DFBeta} {
			x := get[*Influence](t)(v.Influence("a", method, nil))
			if x.EstimateAfter == nil || (x.Change != nil) != known || (x.Reason == "") != known || known && math.Abs(*x.Change/(d/2)-1) > 1e-8 {
				t.Fatal(power, method, text(x))
			}
		}
	}
}

// A group check has to agree in the size that the coefficient has, not in the
// size of one.
func TestGroupCheckInSmallUnits(t *testing.T) {
	v := panel(5).with("x", func(x float64) float64 { return x * 1e12 }).verify(t)
	own := get[*Influence](t)(v.Influence("a0", DeleteRefit, nil))
	keys := []string{}
	for i, p := range v.frame.products {
		if p == "a0" {
			keys = append(keys, v.frame.model.keys[i])
		}
	}
	c := &GroupCheck{Run: "other", BaseRunSHA256: "sha", Removed: keys, Estimate: *own.EstimateAfter}
	if x := get[*Influence](t)(v.Influence("a0", DeleteRefit, groupChecks{c: c})); x.Cited != "other" {
		t.Fatal(text(x))
	}
	c.Estimate = -c.Estimate
	_, err := v.Influence("a0", DeleteRefit, groupChecks{c: c})
	refused(t, err, "group_check_differs", "other")
}

// The formula needs the square of the rows that leave. Its cost is known before
// anything is made.
func TestDeletionThatIsTooLarge(t *testing.T) {
	m := plain("iid", nil, nil)
	for i := range 10_000 {
		m.columns["x"], m.columns["y"] = append(m.columns["x"], float64(i*7919%10007)), append(m.columns["y"], float64(i*104729%9973))
		m.labels["app"] = append(m.labels["app"], map[bool]string{true: "most", false: "rest"}[i < 9000])
	}
	for i := range 20 {
		m.labels["app"][9000+i] = "few"
	}
	v := m.verify(t)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	x := get[*Influence](t)(v.Influence("most", DFBeta, nil))
	runtime.ReadMemStats(&after)
	if x.State != tooLarge || x.Alternative != DeleteRefit || x.EstimateAfter != nil || x.Change != nil || x.NAfter != 1000 {
		t.Fatal(text(x))
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 4<<20 {
		t.Fatal(used)
	}
	if x = get[*Influence](t)(v.Influence("few", DFBeta, nil)); x.State != "estimated" || x.Change == nil {
		t.Fatal(text(x))
	}
	if x = get[*Influence](t)(v.Influence("most", DeleteRefit, nil)); x.State != "estimated" || x.Change == nil {
		t.Fatal(text(x))
	}
}

func TestRefitWithoutStandardError(t *testing.T) {
	m := panel(5)
	keys := []string{}
	for i, p := range m.labels["app"] {
		if p != "a0" {
			keys = append(keys, fmt.Sprintf("k%06d", i))
		}
	}
	// One product has every month once, so its months explain everything.
	x := get[*Fit](t)(Refit(m.verify(t), keys))
	if x.State != "not_estimable" || x.Estimate != nil || x.SE != nil || !slices.Equal(x.Lost, []string{"x", "z"}) {
		t.Fatalf("%+v", x)
	}
	m.effects = []string{"app"}
	v := m.verify(t)
	x = get[*Fit](t)(Refit(v, keys))
	if x.State != "estimated" || x.Estimate == nil || x.SE != nil || x.NoSE != "insufficient_clusters" {
		t.Fatalf("%+v", x)
	}
	_, err := Refit(v, v.frame.model.keys)
	refused(t, err, "empty_sample")
}
