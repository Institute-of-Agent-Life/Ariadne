package library

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// change writes a record again with some members of another value.
func (l *lab) change(t testing.TB, file string, members map[string]any) {
	t.Helper()
	name := filepath.Join(l.dir, file)
	b, err := os.ReadFile(name)
	must(t, err)
	var x map[string]any
	must(t, json.Unmarshal(b, &x))
	maps.Copy(x, members)
	b, err = json.Marshal(x)
	must(t, err)
	must(t, os.WriteFile(name, b, 0o600))
}

// A claim that was changed after it was saved can still look like one that was saved.
// Neither its numbers nor the decision behind it count then.
func TestClaimIsTheOneThatWasSaved(t *testing.T) {
	t.Parallel()
	of := fixture(t)
	survey := decode[Claim](t, of.latest(t, "claim", "survey"))
	other := decode[Claim](t, of.latest(t, "claim", "effect"))
	number := func(set func(*CheckedStatistic)) map[string]any {
		x := survey.Statistics[0]
		if x.Interval == nil || x.IntervalSpan == nil {
			t.Fatal("there is no interval to change")
		}
		set(&x)
		return map[string]any{"statistics": []CheckedStatistic{x}}
	}
	missing := *survey.Decision
	missing.ID += "0"
	changes := map[string]map[string]any{
		"the value":              number(func(x *CheckedStatistic) { x.Value = "0.99" }),
		"the unit":               number(func(x *CheckedStatistic) { x.Unit = "another" }),
		"where the value is":     number(func(x *CheckedStatistic) { x.ValueSpan = Span{0, 1} }),
		"where the interval is":  number(func(x *CheckedStatistic) { x.IntervalSpan = &Span{0, 1} }),
		"what the comparison is": number(func(x *CheckedStatistic) { x.Check = ValueMismatch }),
		"the words":              {"text": "别的主张"},
		"a passage as decision":  {"decision": of.passage["survey"]},
		"the decision of others": {"decision": other.Decision},
		"a missing decision":     {"decision": missing},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			l := fixture(t)
			l.draft(t, "draft", 0, survey.Statement, l.stat())
			if _, isNumber := change["statistics"]; isNumber || name == "the words" {
				l.change(t, "library/"+study.Dir()+"/claims/draft/v1.json", change)
				_, err := l.AdoptClaim(study, me, AdoptRequest{l.head("draft", 1), "理由"})
				is(t, err, refs.ErrDamaged)
			}
			ref := l.claim["survey"]
			l.change(t, "library/"+study.Dir()+"/claims/survey/v2.json", change)
			must(t, l.Read(study, func(r *Reader) error {
				_, err := r.Latest("claim", "survey")
				is(t, err, refs.ErrDamaged)
				_, err = r.Version("claim", "survey", 2)
				is(t, err, refs.ErrDamaged)
				_, err = r.Claim(ref)
				is(t, err, refs.ErrDamaged)
				_, err = r.Admissible(ref, "support", Parts{[]int{0}, []int{0}})
				is(t, err, refs.ErrDamaged)
				// Neither does a reference that fits what is there now.
				now, err := r.View.Latest("claim", "survey")
				must(t, err)
				_, err = r.Admissible(now.Ref, "support", Parts{[]int{0}, []int{0}})
				is(t, err, refs.ErrDamaged)
				_, err = r.Claim(l.claim["effect"])
				must(t, err)
				return nil
			}))
			_, err := l.SetMeasurable(study, me, MeasurableRequest{l.head("survey", 2), nil, "no"})
			is(t, err, refs.ErrDamaged)
			_, err = l.AddClaim(study, me, ClaimRequest{l.head("survey", 2), survey.Statement, nil})
			is(t, err, refs.ErrDamaged)
		})
	}
}

// What was saved as it is stays readable: a draft whose number is not in the quote,
// a claim that somebody adopted, and a later version of it.
func TestSavedClaimsAreRead(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	wrong := l.stat()
	wrong.Value = "0.99"
	l.draft(t, "wrong", 0, statement("association", l.cite("support", "survey")...), wrong)
	scale := "量表"
	_, err := l.SetMeasurable(study, me, MeasurableRequest{l.head("survey", 2), &scale, "no"})
	must(t, err)
	must(t, l.Read(study, func(r *Reader) error {
		for id, want := range map[string]string{"wrong": Draft, "effect": Adopted, "survey": Adopted} {
			o, err := r.Latest("claim", id)
			must(t, err)
			c, err := r.Claim(o.Ref)
			must(t, err)
			if c.Status != want || id == "wrong" && c.Statistics[0].Check != ValueMismatch {
				t.Errorf("%s: %+v", id, c)
			}
		}
		if r.Unsure() {
			t.Error("the journal tells of all this")
		}
		return nil
	}))
	_, err = l.AdoptClaim(study, me, AdoptRequest{l.head("wrong", 1), "理由"})
	refused(t, err, ValueMismatch)
}

// The version before does not stand for one that is lost, and what is lost is still
// named. An older version is read by the reference that names it in full.
func TestLostVersion(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	first := l.claim["survey"]
	must(t, l.Read(study, func(r *Reader) error {
		o, err := r.Version("claim", "survey", 1)
		first = o.Ref
		return err
	}))
	dir := filepath.Join(l.dir, "library", study.Dir(), "claims")
	must(t, os.Remove(filepath.Join(dir, "survey", "v2.json")))
	must(t, os.RemoveAll(filepath.Join(dir, "effect")))
	must(t, l.Read(study, func(r *Reader) error {
		for _, id := range []string{"survey", "effect"} {
			_, err := r.Latest("claim", id)
			is(t, err, refs.ErrDamaged)
			_, err = r.Resolve(l.claim[id])
			is(t, err, refs.ErrDamaged)
		}
		ids, err := r.IDs("claim")
		must(t, err)
		if !slices.Contains(ids, "effect") || !slices.IsSorted(ids) || len(slices.Compact(slices.Clone(ids))) != len(ids) {
			t.Error(ids)
		}
		_, err = r.Claim(first)
		must(t, err)
		_, err = r.Latest("claim", "nobody")
		is(t, err, refs.ErrNotFound)
		return nil
	}))
	_, err := l.SetMeasurable(study, me, MeasurableRequest{l.head("survey", 1), nil, "no"})
	is(t, err, refs.ErrDamaged)
}

// Where the journal is damaged, what it still says counts, and the reader tells that
// it could not compare the rest. A study that came without one is read as it is.
func TestJournalThatDoesNotTell(t *testing.T) {
	t.Parallel()
	read := func(l *lab) (unsure bool, failed []string) {
		must(t, l.Read(study, func(r *Reader) error {
			ids, err := r.IDs("claim")
			must(t, err)
			for _, id := range ids {
				if _, err := r.Latest("claim", id); errors.Is(err, refs.ErrDamaged) {
					failed = append(failed, id)
				} else {
					must(t, err)
				}
			}
			unsure = r.Unsure()
			return nil
		}))
		return unsure, failed
	}
	l := fixture(t)
	if unsure, failed := read(l); unsure || len(failed) != 0 {
		t.Fatal(unsure, failed)
	}
	intents := filepath.Join(l.dir, "intents", study.Dir())
	l.draft(t, "last", 0, statement("association", l.cite("support", "survey")...))
	files, err := filepath.Glob(filepath.Join(intents, "i-*.json"))
	must(t, err)
	hit := false
	for _, name := range files {
		b, err := os.ReadFile(name)
		must(t, err)
		var x struct{ Outputs []struct{ ID string } }
		must(t, json.Unmarshal(b, &x))
		if len(x.Outputs) == 1 && x.Outputs[0].ID == "last" {
			must(t, os.WriteFile(name, []byte("{"), 0o600))
			hit = true
		}
	}
	if !hit {
		t.Fatal("no intent was damaged")
	}
	l.change(t, "library/"+study.Dir()+"/claims/survey/v2.json", map[string]any{"text": "别的主张"})
	if unsure, failed := read(l); !unsure || !slices.Equal(failed, []string{"survey"}) {
		t.Error(unsure, failed)
	}
	// It is not known either what a list lacks then.
	must(t, os.RemoveAll(filepath.Join(l.dir, "library", study.Dir(), "claims", "last")))
	must(t, l.Read(study, func(r *Reader) error {
		ids, err := r.IDs("claim")
		if slices.Contains(ids, "last") || !r.Unsure() {
			t.Error(ids)
		}
		return err
	}))
	must(t, os.RemoveAll(intents))
	if unsure, failed := read(l); unsure || len(failed) != 0 {
		t.Error(unsure, failed)
	}
}
