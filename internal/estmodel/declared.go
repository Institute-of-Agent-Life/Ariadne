package estmodel

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
)

// How a run states its target coefficient.
const (
	Estimated    = "estimated"
	NotEstimable = "not_estimable" // the report says so, and nothing was extracted
	Missing      = "missing"       // the report or the extracted value is not there
	Failed       = "failed"        // whatever was written, the run did not succeed
)

// Declared is a model whose target may have no estimate. It serves diagnosis
// only. Unless State is Estimated, the report in Model carries no estimate, and
// Reported says that it gave one all the same.
type Declared struct {
	Model         Model
	State, Reason string
	Reported      bool
	design        json.RawMessage
}

// OpenDeclared checks a run as Check does, except that its target may be
// without an estimate and that the run may have failed with its evidence intact.
// How well the report and the extracted value agree is left to the caller, who
// has to compare them. The design is read here only: a member of that name has
// no meaning to Check.
func OpenDeclared(v *baseline.VerifiedRun) (*Declared, error) {
	d, e := check(v, true)
	if e != nil {
		return nil, e
	}
	raw, e := File(v, "support", "model.json")
	if e != nil {
		return nil, e
	}
	var x struct {
		Design json.RawMessage `json:"design"`
	}
	if _, e = contrast.DecodeUnique(raw, &x); e != nil {
		return nil, mismatch("model.json.design")
	}
	d.design = x.Design
	if v.Record.Status != "succeeded" {
		d.State = Failed
	}
	return d, nil
}

func produced(v *baseline.VerifiedRun, name string) bool {
	return slices.ContainsFunc(v.Record.Outputs, func(o baseline.Output) bool { return o.Path == name && o.Error == "" })
}

// state reads what the report says about its target. A report that calls it not
// estimable must not give a number as well, nor may one have been extracted.
func (d *Declared) state(tree any, v *baseline.VerifiedRun) error {
	report, _ := tree.(map[string]any)
	inf, _ := report["inference"].(map[string]any)
	numbers := inf["estimate"] != nil || inf["se"] != nil || inf["ci"] != nil
	d.Reported = numbers
	if state, stated := inf["state"]; stated {
		reason, _ := inf["reason"].(string)
		if state != NotEstimable || strings.TrimSpace(reason) == "" || numbers || v.Estimate.Reason == "" || v.SE.Reason == "" {
			return mismatch("report.inference.state")
		}
		d.State, d.Reason = NotEstimable, reason
		return nil
	}
	switch {
	case v.Record.Status != "succeeded":
		d.State = Failed
	case !numbers || v.Estimate.Reason != "" || v.SE.Reason != "":
		d.State = Missing
	}
	return nil
}

// Factor is a column raised to a power of one or two.
type Factor struct {
	Column string `json:"column"`
	Power  int    `json:"power"`
}

// Term is a product of factors.
type Term struct {
	Name    string   `json:"name"`
	Factors []Factor `json:"factors"`
}

func (t Term) Kind() string {
	switch {
	case len(t.Factors) > 1:
		return "interaction"
	case t.Factors[0].Power == 2:
		return "square"
	}
	return "linear"
}

// Design says what each term of the model means. The researcher declares it
// before the run. Candidates are other products that could look the same.
type Design struct {
	Intercept  *bool  `json:"intercept"`
	Terms      []Term `json:"terms"`
	Correction string `json:"correction"`
	Candidates []Term `json:"candidates,omitempty"`
}

// Legible refuses names that a reader could not tell apart: empty ones, and
// ones with outer spaces or characters that do not show.
func Legible(s string) bool {
	hidden := func(r rune) bool {
		return r != ' ' && (unicode.IsSpace(r) || !unicode.IsGraphic(r)) || r == unicode.ReplacementChar
	}
	return s != "" && s == strings.TrimSpace(s) && !strings.ContainsFunc(s, hidden)
}

// ParseDesign returns nil when nothing is declared.
func (d *Declared) ParseDesign() (*Design, error) {
	if len(d.design) == 0 || string(d.design) == "null" {
		return nil, nil
	}
	var x Design
	if _, e := contrast.DecodeUnique(d.design, &x); e != nil || x.Intercept == nil {
		return nil, mismatch("model.json.design")
	}
	if !slices.Contains([]string{"none", "hc1", "cluster_g", "cluster_g_nk"}, x.Correction) {
		return nil, mismatch("model.json.design.correction")
	}
	if !wellFormed(x.Terms) || len(x.Terms) == 0 {
		return nil, mismatch("model.json.design.terms")
	}
	if !wellFormed(x.Candidates) {
		return nil, mismatch("model.json.design.candidates")
	}
	return &x, nil
}

// wellFormed says that each term has a name and a product of its own to go by.
func wellFormed(terms []Term) bool {
	seen := map[string]bool{}
	for _, t := range terms {
		if !Legible(t.Name) || seen[t.Name] || len(t.Factors) == 0 {
			return false
		}
		seen[t.Name] = true
		used := map[string]bool{}
		for _, f := range t.Factors {
			if !Legible(f.Column) || used[f.Column] || f.Power < 1 || f.Power > 2 {
				return false
			}
			used[f.Column] = true
		}
	}
	return true
}
