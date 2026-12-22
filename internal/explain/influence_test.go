package explain

import (
	"errors"
	"fmt"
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
	if _, err := v.dfbeta(rows, *x.Change); err != nil {
		t.Fatal(err)
	}
	_, err := v.dfbeta(rows, *x.Change*(1+1e-6))
	refused(t, err, "dfbeta_disagrees")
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
