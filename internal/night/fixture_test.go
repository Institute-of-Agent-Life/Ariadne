package night

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const recorded = "../../examples/p08-night"

// The scripts name runs and digests by alias. Each alias stands for one fixed
// value here, in the scripts and in the expected answers alike.
var aliases = strings.NewReplacer(
	`"$base"`, `"run-base"`, `"$other"`, `"run-other"`, `"$base_sha"`, `"`+hash("base")+`"`, `"$other_sha"`, `"`+hash("other")+`"`,
	`"$base_output"`, `"`+hash("base output")+`"`, `"$other_output"`, `"`+hash("other output")+`"`,
	`"$s1"`, `"s1"`, `"$s2"`, `"s2"`, `"$s1_sha"`, `"`+hash("s1")+`"`, `"$s2_sha"`, `"`+hash("s2")+`"`,
)

func hash(s string) string { return fs.Hash([]byte(s)) }

func load(t *testing.T, name string) []byte {
	t.Helper()
	b, e := os.ReadFile(filepath.Join(recorded, name))
	if e != nil {
		t.Fatal(e)
	}
	return []byte(aliases.Replace(string(b)))
}

func script[T any](t *testing.T, name string) (v T) {
	t.Helper()
	if e := json.Unmarshal(load(t, name+".json"), &v); e != nil {
		t.Fatal(name, e)
	}
	return v
}

func planOf(t *testing.T, name string) Plan {
	t.Helper()
	p, e := DecodePlan(load(t, "plans/"+name+".json"))
	if e != nil {
		t.Fatal(name, e)
	}
	return p
}

// answer returns one part of the expected answers.
func answer(t *testing.T, path ...string) any {
	t.Helper()
	v := script[any](t, "expected")
	for _, k := range path {
		m, ok := v.(map[string]any)
		if _, known := m[k]; !ok || !known {
			t.Fatalf("no expected answer %v", path)
		}
		v = m[k]
	}
	return v
}

type object = map[string]any

// compare holds a projection of the result against the expected answer, member
// by member.
func compare(t *testing.T, got any, path ...string) {
	t.Helper()
	b, e := json.Marshal(got)
	if e != nil {
		t.Fatal(e)
	}
	var v any
	if e = json.Unmarshal(b, &v); e != nil {
		t.Fatal(e)
	}
	for _, d := range differences(strings.Join(path, "."), v, answer(t, path...)) {
		t.Error(d)
	}
}

func differences(at string, got, want any) (out []string) {
	a, ok1 := got.(map[string]any)
	b, ok2 := want.(map[string]any)
	if !ok1 || !ok2 {
		if !reflect.DeepEqual(got, want) {
			return []string{fmt.Sprintf("%s = %v, want %v", at, text(got), text(want))}
		}
		return nil
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			out = append(out, at+"."+k+" is not expected")
		}
	}
	for k, w := range b {
		if g, ok := a[k]; ok {
			out = append(out, differences(at+"."+k, g, w)...)
		} else {
			out = append(out, at+"."+k+" is missing")
		}
	}
	slices.Sort(out)
	return out
}

func text(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func at(s string) time.Time {
	t, e := time.Parse(time.RFC3339, s)
	if e != nil {
		panic(e)
	}
	return t
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// minutes gives a time as minutes from the start of the window.
func minutes(p Plan, t time.Time) any {
	d := t.Sub(p.Window.Start)
	if d%time.Minute != 0 {
		return d.String()
	}
	return int(d / time.Minute)
}

func offsets(p Plan, m map[string]time.Time) object {
	out := object{}
	for k, v := range m {
		out[k] = minutes(p, v)
	}
	return out
}

// output is the verified output of the synthetic runs.
type output map[string]string

func (o output) Field(u Unit, f Field) (json.RawMessage, error) {
	v, ok := o[strings.Join(append([]string{u.Run + u.Job, f.Path}, append(f.Keys, f.Field)...), "/")]
	if !ok {
		return nil, os.ErrNotExist
	}
	return json.RawMessage(v), nil
}

func (o output) File(u Unit, path string) (string, error) {
	switch u.Run {
	case "run-base":
		return hash("base output"), nil
	case "run-other":
		return hash("other output"), nil
	}
	if u.Kind == "preview" {
		return hash("preview output"), nil
	}
	return "", io.ErrUnexpectedEOF
}

func outputs(t *testing.T) output {
	t.Helper()
	o := output{}
	study := script[struct {
		Study map[string]struct{ Estimate, SE json.Number }
	}](t, "expected").Study
	for run, v := range study {
		o[run+"/out/model.json/inference/estimate"] = v.Estimate.String()
		o[run+"/out/model.json/inference/se"] = v.SE.String()
	}
	return o
}

// code is the short name of a unit in the expected answers.
func code(u Unit) string {
	switch {
	case u.Selection != nil:
		return strings.TrimPrefix(u.Selection.ID, "s")
	case u.Run == "run-other":
		return "x"
	}
	return "b"
}

func codes(claims []Claim) []string {
	out := []string{}
	for _, c := range claims {
		out = append(out, code(c.Unit))
	}
	return out
}

func resultOf(p Plan, r Result) object {
	evaluations, reads := object{}, []string{}
	for _, j := range r.Reads {
		row := object{"precision": j.Precision}
		for k, v := range j.Checks {
			switch v {
			case True:
				row[k] = true
			case False:
				row[k] = false
			default:
				row[k] = v
			}
		}
		evaluations[code(j.Unit)] = row
		reads = append(reads, code(j.Unit))
	}
	guesses := append([]string{}, r.Speculation...)
	for _, g := range r.Guesses {
		guesses = append(guesses, g.Why+":"+code(g.Claim.Unit))
	}
	delivery := []object{}
	for _, d := range r.Delivery {
		delivery = append(delivery, object{"run": d.Unit.Run, "path": d.Path, "sha256": d.SHA256})
	}
	intervals := [][]string{}
	for _, v := range r.Intervals {
		intervals = append(intervals, []string{stamp(v.From), stamp(v.To)})
	}
	return object{
		"status": r.Status, "reads": reads, "evaluations": evaluations, "hits": codes(r.Hits), "unreported_hits": codes(r.Unreported),
		"false_claims": codes(r.FalseClaims), "reasons": r.Reasons, "flags": r.Flags, "speculation": guesses, "calls": r.Calls,
		"successful": r.Succeeded, "failed": r.Failed, "delivery": delivery, "cost": object{"settled": r.Cost.Settled, "unknown": r.Cost.Unknown},
		"dispatched": r.Dispatched(), "batch": r.Batch, "coverage": float64(r.Covered) / float64(r.Scope), "prepared": r.Prepared,
		"intervals": intervals, "attempt_hits": r.Attempts,
	}
}

func forecastOf(p Plan, f Forecast) object {
	latest, reason := object{}, object{}
	for id, l := range f.Latest {
		row := object{"hard": nil, "all": minutes(p, l.All), "decision": minutes(p, l.All)}
		if l.Hard != nil {
			row["hard"] = minutes(p, *l.Hard)
		}
		latest[id] = row
	}
	for id, v := range f.Priority {
		value := any(id)
		switch v.Rule {
		case 1:
			value = minutes(p, *v.Latest.Hard)
		case 2:
			value = v.Weight.Must
		case 3:
			value = v.Weight.ShakeCore
		case 4:
			value = v.Weight.Value
		case 5:
			value = minutes(p, v.Latest.All)
		}
		reason[id] = object{"rule": v.Rule, "value": value}
	}
	return object{
		"latest": latest, "order": f.Order, "reason": reason, "start": offsets(p, f.Start), "finish": offsets(p, f.Finish),
		"dependents": f.Dependents, "reserved": f.Reserved, "stops": f.Stops, "deferred": f.Deferred, "spent": f.Spent,
	}
}

func forecast(t *testing.T, p Plan) Forecast {
	t.Helper()
	f, e := Predict(p, Estimates(p, nil), Fresh(p), Ledger{}, p.Window.Start)
	if e != nil {
		t.Fatal(e)
	}
	return f
}

var study = refs.Study{ID: "p07-app", Synthetic: true}

// proposed compares two plans of which the first has just begun.
func proposed(a, b Plan, est map[string]Estimate, now time.Time) (Conflict, error) {
	jobs := map[string][]string{}
	for _, i := range a.Items {
		jobs[i.ID] = []string{}
	}
	return Compare([]Past{{a, Fresh(a), jobs}}, b, est, facts(nil), Scene{Phase: "active", Now: now}, Ledger{})
}

// assess is Assess, for every scenario of these tests. All that it gives has to be
// believed, also after it was stored.
func assess(t *testing.T, p Plan, work map[string]Activity, ev Evidence, s Scene) (map[string]Result, error) {
	t.Helper()
	out, e := Assess(p, work, ev, s)
	stored := map[string]Result{}
	if b, e := json.Marshal(out); e != nil || json.Unmarshal(b, &stored) != nil {
		t.Fatal(e)
	}
	for id, r := range out {
		i, _ := p.item(id)
		if r.Status != unreadable && (p.result(i, out).Status != r.Status || p.result(i, stored).Status != r.Status) {
			t.Errorf("not believed: %s", text(r))
		}
	}
	return out, e
}

// made is an item that came to this state after its whole scope was read.
func made(p Plan, id, status string) Result {
	i, _ := p.item(id)
	r := Result{Batch: p.Batch(), Item: id, Status: status, Scope: len(i.Scope.Units), Covered: len(i.Scope.Units)}
	for _, u := range i.Scope.Units {
		j := Judgment{Unit: u, Checks: map[string]string{}, Precision: Enough}
		for _, c := range i.Checks {
			j.Checks[c.ID] = verdict(status == "evidence")
		}
		if status == "insufficient" {
			j.Precision = Insufficient
		}
		r.Reads = append(r.Reads, j)
	}
	r.Hits = i.found(r.Reads)
	return r
}

// rounds feeds each decision into the next one, as the core does.
type rounds struct {
	p         Plan
	work      map[string]Activity
	ev        Evidence
	gaps      []Interval
	exhausted []string
	stops     []Stop
	limit     int
	cut       bool // the workspace is gone
	dark      bool // and so is the network
	phase     string
	now       time.Time
}

func begin(p Plan, work map[string]Activity) *rounds {
	r := &rounds{p: p, work: map[string]Activity{}, ev: facts(nil), limit: 1, phase: "active"}
	for _, i := range p.Items {
		r.work[i.ID] = work[i.ID]
	}
	return r
}

func (r *rounds) at(t *testing.T, now time.Time) (map[string]Result, Decision, string) {
	t.Helper()
	results, e := assess(t, r.p, r.work, r.ev, Scene{Phase: r.phase, Now: now, Interruptions: r.gaps, Stops: r.stops, Exhausted: r.exhausted})
	if e != nil {
		t.Fatal(e)
	}
	s := scene(r.p, 0)
	s.Clock.At, s.Clock.Wall, s.Results, s.Stops, s.Exhausted = now, now, results, r.stops, r.exhausted
	s.Phase, s.Host.Limit, s.Host.Workspace = r.phase, r.limit, !r.cut
	if r.dark {
		s.Host.Network = false
		for id := range s.Needs {
			s.Needs[id] = Needs{Network: true}
		}
	}
	d, said := decide(t, r.p, s)
	r.stops = append(slices.Clone(r.stops), d.Record...)
	return results, d, said
}

// records lists what was stored about stops so far.
func (r *rounds) records() string {
	var out []string
	for _, x := range r.stops {
		out = append(out, x.Scope+" "+x.Target+" "+x.Reason)
	}
	return strings.Join(out, ", ")
}

func (r *rounds) minute() int { return int(r.now.Sub(start) / time.Minute) }
