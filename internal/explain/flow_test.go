package explain

import (
	"bytes"
	"encoding/csv"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func path(t testing.TB, model string, edits ...edit) (*Path, error) {
	t.Helper()
	runs, id := archive(t, model, edits...)
	return (&Store{Runs: runs, Gate: &open{}}).Flow(synthetic, id)
}

func TestFlow(t *testing.T) {
	w := oracle(t).Flow
	for _, name := range []string{"base", "paths"} {
		p := get[*Path](t)(path(t, name))
		excluded := []string{}
		for _, e := range p.Excluded {
			excluded = append(excluded, e.Key)
		}
		if p.State != Verified || p.Notice != "" || !slices.Equal(excluded, w.Excluded) || !slices.Equal(p.EmptyUnit, w.EmptyUnit) {
			t.Fatalf("%s %+v", name, p)
		}
		levels := []string{}
		for _, c := range p.Counts {
			levels = append(levels, c.Level)
		}
		if !slices.Equal(levels, []string{RecordLevel, UnitLevel, SampleLevel}) {
			t.Fatal(levels)
		}
		// Reasons overlap, so they add up to more than the units that left.
		last := p.Counts[2]
		if last.Initial != 72 || last.Kept != 64 || last.Exits != 8 {
			t.Fatalf("%+v", last)
		}
		if name == "base" {
			got := map[string]int{}
			for _, o := range last.Overlap {
				got[strings.Join(o.Reasons, "|")] = o.Count
			}
			for reasons, n := range w.Overlap {
				if got[strings.Join(sorted(strings.Split(reasons, "|")), "|")] != n {
					t.Fatal(got, w.Overlap)
				}
			}
			if len(got) != len(w.Overlap) || last.Reasons != 10 || last.Note == "" {
				t.Fatalf("%+v", last)
			}
		}
		if len(p.Units) != 72 || p.Units[0].Unit.Kind != "unit" || p.Units[0].Unit.ID == "" {
			t.Fatalf("%+v", p.Units[0])
		}
	}
	// Two ways to the same final list keep their own steps.
	a, b := get[*Path](t)(path(t, "base")), get[*Path](t)(path(t, "paths"))
	if len(a.Steps) != 3 || len(b.Steps) != 4 || b.Steps[2].Out != oracle(t).Models["paths"].Intermediate {
		t.Fatalf("%+v", b.Steps)
	}
}

func TestNoStepsAreInvented(t *testing.T) {
	p := get[*Path](t)(path(t, "legacy"))
	if p.State != oracle(t).Models["legacy"].Flow || p.Notice != "没有逐步证据，不能重建中间步骤" || len(p.Steps) != 0 || len(p.Counts) != 0 || len(p.Units) != 72 || len(p.Excluded) != 2 {
		t.Fatalf("%+v", p)
	}
}

func TestFlowDifferencesAreRefused(t *testing.T) {
	for _, name := range []string{"broken_map", "swapped"} {
		w := oracle(t).Models[name]
		_, err := path(t, name)
		refused(t, err, "flow_inconsistent")
		if fields := err.(*Error).Fields; !slices.Equal(fields[2:], w.Keys) {
			t.Fatal(name, fields)
		}
	}
	// after changes the script behind an anchor.
	after := func(name, anchor, code string) edit {
		return edit{name: name, files: map[string]func(string) string{"estimate.py": func(s string) string { return strings.Replace(s, anchor, anchor+code, 1) }}}
	}
	instead := func(name, old, next string) edit {
		return edit{name: name, files: map[string]func(string) string{"estimate.py": func(s string) string { return strings.Replace(s, old, next, 1) }}}
	}
	pairs := `        pairs = [dict(unit=r["unit"],sample=r["unit"]) for r in frame]` + "\n"
	rec := `        rec = [dict(record=m["record"],unit=m["unit"],weight=m["weight"]) for m in members]` + "\n"
	for _, c := range []struct {
		edit
		code   string
		fields []string
	}{
		{after("expanded", pairs, "        pairs.append(dict(unit=pairs[0]['unit'],sample=pairs[0]['sample']+'x'))\n"), "expansion_unsupported", []string{"a0-2025-01"}},
		{after("unmapped", pairs, "        pairs.pop()\n"), "flow_inconsistent", []string{"unit_to_sample", "a7-2025-08"}},
		{after("weight", rec, "        rec[0]['weight']=2\n"), "flow_inconsistent", []string{"record_to_unit", "r1"}},
		{after("record-lost", rec, "        rec.pop(0)\n"), "flow_inconsistent", []string{"record_to_unit", "r1"}},
		{instead("weights", `before=1,after=m["weight"]`, `before=1,after=1`), "flow_inconsistent", []string{"record", "weight", "r65"}},
		{instead("no-reason", `exclusions.append(dict(key=u,reason="|".join(reasons)))`, `exclusions.append(dict(key=u,reason="" if u=="a8-2025-02" else "|".join(reasons)))`), "flow_inconsistent", []string{"eligible", "a8-2025-02"}},
		{instead("no-hit", `"out/weights.csv")`, `"out/weights.csv") if False else step("record","dedupe",[r["record"] for r in raw],[m["record"] for m in members if m["kept"]],hits[1:],"out/weights.csv")`), "flow_inconsistent", []string{"dedupe", "r65"}},
		{instead("other-reason", `hits.append(dict(key=key,reason=reason))`, `hits.append(dict(key=key,reason="other"))`), "flow_inconsistent", []string{"reason", "r65"}},
		{instead("start", `[r["record"] for r in raw],`, `[r["record"] for r in raw][1:],`), "flow_inconsistent", []string{"dedupe", "r1"}},
		{instead("end", `step("sample","eligible",keys,[r["unit"] for r in frame],exclusions)`, `step("sample","eligible",keys,[r["unit"] for r in frame][1:],exclusions+[dict(key=frame[0]["unit"],reason="other")])`), "flow_inconsistent", []string{"retained", "a0-2025-01"}},
		{instead("unlisted", `step("unit","panel",list(dict.fromkeys(r["unit"] for r in raw)),keys,[])`, `step("unit","panel",list(dict.fromkeys(r["unit"] for r in raw))[1:],keys,[])`), "flow_inconsistent", []string{"unit", "panel"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := path(t, "base", c.edit)
			refused(t, err, c.code, c.fields...)
		})
	}
}

// chain breaks between two steps of one level.
func TestStepsMustFollowEachOther(t *testing.T) {
	_, err := path(t, "paths", edit{name: "chain", files: map[string]func(string) string{"estimate.py": func(s string) string {
		return strings.Replace(s, "            keys = mid\n", "", 1)
	}}})
	refused(t, err, "flow_inconsistent", "sample", "eligible", "a8-2025-01")
	// The second step is right in itself, but does not start where the first ended.
	_, err = path(t, "paths", edit{name: "restart", files: map[string]func(string) string{"estimate.py": func(s string) string {
		s = strings.Replace(s, "            keys = mid\n", "", 1)
		return strings.Replace(s, "            exclusions = [e for e in exclusions if e not in first]\n", "", 1)
	}}})
	refused(t, err, "flow_inconsistent", "sample", "eligible", "a8-2025-01")
}

// A key that comes in needs a reason like one that leaves.
func TestAddedKeys(t *testing.T) {
	away := func(name, why, end string) edit {
		return edit{name: name, files: map[string]func(string) string{"estimate.py": func(s string) string {
			const step = `        step("unit","panel",list(dict.fromkeys(r["unit"] for r in raw)),keys,[])` + "\n"
			return strings.Replace(s, step, `        first = list(dict.fromkeys(r["unit"] for r in raw))
        step("unit","away",first,first[1:],[dict(key=first[0],reason="held")])
        step("unit","back",first[1:],`+end+`,[])
        table("back-added",[dict(key=`+why+`,reason="released")])
        steps[-1]["added"] = "out/back-added.csv"
`, 1)
		}}, m: func(m *baseline.Manifest) {
			outputs := slices.DeleteFunc(m.Steps[0].Outputs, func(o string) bool { return strings.Contains(o, "/panel-") })
			for _, o := range []string{"away-in", "away-out", "away-hits", "back-in", "back-out", "back-hits", "back-added"} {
				outputs = append(outputs, "out/"+o+".csv")
			}
			m.Steps[0].Outputs = outputs
		}}
	}
	p := get[*Path](t)(path(t, "base", away("back", "first[0]", "keys")))
	if s := p.Steps[2]; s.ID != "back" || len(s.Added) != 1 || s.Added[0].Reasons[0] != "released" || p.Counts[1].Exits != 0 {
		t.Fatalf("%+v", p.Steps)
	}
	_, err := path(t, "base", away("unexplained", "first[1]", "keys"))
	refused(t, err, "flow_inconsistent", "unit", "back", "a0-2025-01")
}

type rosters struct {
	list []Roster
	err  error
	asks []string
}

func (r *rosters) Steps(_ refs.Study, m refs.Ref, sha string) ([]Roster, error) {
	r.asks = append(r.asks, m.ID+" "+sha)
	return r.list, r.err
}

// The records of a run can come from an earlier selection. What it kept is
// linked only when it leads to exactly these records.
func TestUpstreamRosters(t *testing.T) {
	const records = "8545d5082629654ca3a6cecbcc9a5def65f16c66f608d698493b675c44812ee1"
	runs, id := withMeasurement(t, `{"study":{"id":"s01","synthetic":true},"measurement":{"kind":"measurement","id":"m1","version":1,"sha256":""},"csv_sha256":"`+records+`"}`)
	base := get[*Path](t)(path(t, "base"))
	kept := recordKeys(t)
	if len(base.Excluded) == 0 || len(kept) == 0 {
		t.Fatal("empty example")
	}
	good := []Roster{{ID: "pick", Rule: "r", In: append([]string{"r0"}, kept...), Out: kept, Exited: []Exit{{"r0", []string{"out_of_scope"}}}}}
	for _, c := range []struct {
		name  string
		r     Rosters
		state string
	}{
		{"linked", &rosters{list: good}, "linked"},
		{"no source", nil, "gap"},
		{"not kept", &rosters{err: errors.New("gone")}, "gap"},
		{"other records", &rosters{list: []Roster{{ID: "pick", In: kept, Out: kept[1:], Exited: []Exit{{kept[0], []string{"x"}}}}}}, "gap"},
		{"no reason", &rosters{list: []Roster{{ID: "pick", In: append([]string{"r0"}, kept...), Out: kept}}}, "gap"},
	} {
		s := &Store{Runs: runs, Gate: &open{}, Rosters: c.r}
		p := get[*Path](t)(s.Flow(synthetic, id))
		if p.Upstream == nil || p.Upstream.State != c.state || (c.state == "gap") != (p.Upstream.Gap != "" && len(p.Upstream.Steps) == 0) {
			t.Fatalf("%s %+v", c.name, p.Upstream)
		}
	}
	if base.Upstream != nil {
		t.Fatal("a run without a measurement has an upstream")
	}
	runs, id = withMeasurement(t, `{"study":{"id":"other","synthetic":true},"measurement":{"kind":"measurement","id":"m1","version":1,"sha256":""},"csv_sha256":"`+records+`"}`)
	_, err := (&Store{Runs: runs, Gate: &open{}}).Flow(synthetic, id)
	refused(t, err, "study_mismatch")
	runs, id = withMeasurement(t, `{"study":{"id":"s01","synthetic":true},"measurement":{"kind":"measurement","id":"m1","version":1,"sha256":""},"csv_sha256":"00"}`)
	p := get[*Path](t)((&Store{Runs: runs, Gate: &open{}, Rosters: &rosters{list: good}}).Flow(synthetic, id))
	if p.Upstream.State != "gap" {
		t.Fatalf("%+v", p.Upstream)
	}
}

func TestEveryReadingEntryAsksTheGate(t *testing.T) {
	runs, id := archive(t, "base")
	for name, read := range map[string]func(*Store) error{
		"frame": func(s *Store) error { _, err := s.OpenFrame(synthetic, id); return err },
		"flow":  func(s *Store) error { _, err := s.Flow(synthetic, id); return err },
	} {
		refused(t, read(&Store{Runs: runs}), "no_gate")
		no := errors.New("withdrawn")
		if err := read(&Store{Runs: runs, Gate: closed{no}}); err != no {
			t.Fatal(name, err)
		}
		g := &open{}
		must(t, read(&Store{Runs: runs, Gate: g}))
		if len(g.asked) != 1 || !strings.HasPrefix(g.asked[0], id+" ") {
			t.Fatal(name, g.asked)
		}
	}
	s := &Store{Runs: runs, Gate: &open{}}
	for _, study := range []refs.Study{{ID: "s02", Synthetic: true}, {ID: "s01"}} {
		_, err := s.OpenFrame(study, id)
		refused(t, err, "study_mismatch")
	}
}

// withMeasurement runs the base model with a note on where its records are from.
func withMeasurement(t *testing.T, note string) (string, string) {
	t.Helper()
	return archive(t, "base", edit{name: note, add: map[string]string{"measurement.json": note}})
}

func recordKeys(t *testing.T) []string {
	t.Helper()
	rows := get[[][]string](t)(csv.NewReader(bytes.NewReader(get[[]byte](t)(os.ReadFile(examples + "models/base/records.csv")))).ReadAll())
	at, out := slices.Index(rows[0], "record"), []string{}
	for _, r := range rows[1:] {
		out = append(out, r[at])
	}
	return out
}

type closed struct{ err error }

func (c closed) Archive(refs.Study, string, string) error { return c.err }
