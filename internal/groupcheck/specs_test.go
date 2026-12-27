package groupcheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust/testdata/app"
)

// attempt runs a manifest of the sample as it is, because its digest is what the
// table of specifications knows.
func attempt(t *testing.T, runs, manifest string) string {
	t.Helper()
	line, code, e := baseline.Run(files+manifest, runs)
	app.Must(t, e)
	if (code != 0) != strings.HasPrefix(manifest, "broken/") {
		t.Fatal(manifest, code, line)
	}
	return strings.Fields(line)[1]
}

func (l *lab) grid(request string, base int, specs []Spec) []Spec {
	l.t.Helper()
	out, _, e := l.SaveGrid(study, me, request, GridDraft{base, specs})
	app.Must(l.t, e)
	return out
}

func grid(t *testing.T) []Spec {
	t.Helper()
	var specs []Spec
	load(t, "specgrid.json", &specs)
	return specs
}

func find(t *testing.T, x *Specs, id string) SpecState {
	t.Helper()
	for _, g := range x.Groups {
		for _, s := range g.Specs {
			if s.ID == id {
				return s
			}
		}
	}
	t.Fatal("no specification", id)
	return SpecState{}
}

// spoil changes a file of an archived run.
func (l *lab) spoil(run, file string) {
	l.t.Helper()
	name := l.Runs + "/" + run + "/" + file
	b, e := os.ReadFile(name)
	app.Must(l.t, e)
	app.Must(l.t, os.WriteFile(name, append(b, ' '), 0600))
}

// Every attempt of the sample is made for real and compared with the checker.
func TestSpecs(t *testing.T) {
	t.Parallel()
	l := setup(t)
	l.grid("r1", 0, grid(t))
	var plan struct{ Manifests []string }
	load(t, "attempts.json", &plan)
	name := map[string]string{}
	for _, m := range plan.Manifests {
		if base := m[strings.LastIndex(m, "/")+1:]; strings.HasPrefix(base, "s") {
			name[attempt(t, l.Runs, m)] = m
		}
	}
	x, e := l.Specs(study)
	app.Must(t, e)
	var want struct {
		Specs struct {
			ByTerm map[string]map[string]struct {
				Status   string
				Attempts []struct {
					Manifest, Status string
					Estimate         float64
					CI               []float64
					N                int
					SampleSHA256     string `json:"sample_sha256"`
				}
			} `json:"by_term"`
			Counts map[string]int
		}
	}
	load(t, "expected.json", &want)
	if len(x.Groups) != 3 || len(x.Unreadable) != 0 {
		t.Fatal(len(x.Groups), x.Unreadable)
	}
	counts := map[string]int{}
	for _, g := range x.Groups {
		specs := want.Specs.ByTerm[g.Estimand.Term]
		if g.Estimand.Outcome != "y" || len(specs) != len(g.Specs) || len(specs) == 0 {
			t.Fatal(g.Estimand, len(g.Specs))
		}
		for _, s := range g.Specs {
			w := specs[s.ID]
			counts[s.State]++
			if s.State != w.Status || len(s.Attempts) != len(w.Attempts) || s.Uncertain {
				t.Fatal(s.ID, s.State, s.Attempts)
			}
			for i, a := range s.Attempts {
				v := w.Attempts[i]
				if name[a.Run] != v.Manifest || a.Outcome != v.Status || a.By != nil || a.AuthorizedBy != nil || (a.Result != nil) != (v.Status == "succeeded") {
					t.Error(s.ID, a, v)
				}
				if a.Result != nil {
					equal(t, s.ID, tree(t, []any{a.Result.Estimate, a.Result.CI}), tree(t, []any{v.Estimate, v.CI}))
					if a.Result.N != v.N || a.Result.SampleSHA256 != v.SampleSHA256 {
						t.Error(s.ID, a.Result)
					}
				}
			}
			if (s.Latest != nil) != (s.State == Succeeded) {
				t.Error(s.ID, s.Latest)
			}
		}
		if !slices.Contains(g.Varies, "terms") || !slices.Contains(g.Varies, "engine") {
			t.Error(g.Estimand, g.Varies)
		}
	}
	equal(t, "counts", tree(t, counts), tree(t, want.Specs.Counts))
	// The history of a question is in the order of time, whichever specification ran.
	order := []string{}
	for _, m := range plan.Manifests {
		for _, step := range x.Groups[0].Process {
			if name[step.Run] == m {
				order = append(order, step.Run)
			}
		}
	}
	steps := []string{}
	for _, step := range x.Groups[0].Process {
		steps = append(steps, step.Run)
	}
	if len(steps) == 0 || !slices.Equal(steps, order) {
		t.Error("order", steps, order)
	}
	// Nothing in the answer counts results by their direction.
	known := strings.Fields(`grid kind study id synthetic version sha256 groups estimand outcome term specs spec_id versions manifest manifest_sha256 supersedes reason
		state attempts run run_sha256 ended_at result settings terms fixed_effects weights sample inference se_type cluster engine products n sample_sha256 estimate se ci level
		by authorized_by decisions latest varies process unreadable`)
	var walk func(any)
	walk = func(x any) {
		switch x := x.(type) {
		case map[string]any:
			for k, v := range x {
				if !slices.Contains(known, k) {
					t.Error("unknown member", k)
				}
				walk(v)
			}
		case []any:
			for _, v := range x {
				walk(v)
			}
		}
	}
	walk(tree(t, x))
}

// A derived run belongs to the manifest that it ran with, and not to its base.
func TestSpecsDerived(t *testing.T) {
	t.Parallel()
	l := setup(t)
	specs := l.grid("r1", 0, grid(t))
	base := attempt(t, l.Runs, "s001.manifest.json")
	child := l.derive(base)
	raw, e := os.ReadFile(l.Runs + "/" + child.Run + "/manifest.json")
	app.Must(t, e)
	last := len(specs) - 1
	specs[last].Versions = []SpecVersion{{"derived", fs.Hash(raw), nil, "合成派生"}}
	l.grid("r2", 1, specs)
	choice, point := l.mainline(child.Run), 1
	back := l.decide("back", decision.Request{Kind: record.Withdraw, Withdraw: &decision.Withdraw{TargetDecision: choice.ID, FromPoint: &point}})
	x, e := l.Specs(study)
	app.Must(t, e)
	if s := find(t, x, "s001"); s.State != Succeeded || len(s.Attempts) != 1 || s.Attempts[0].Run != base || s.Attempts[0].By != nil || slices.ContainsFunc(s.Attempts[0].Decisions, func(d Decided) bool { return d.ID == choice.ID }) {
		t.Errorf("%+v", s)
	}
	s := find(t, x, specs[last].ID)
	if s.State != Succeeded || len(s.Attempts) != 1 || s.Attempts[0].Run != child.Run || s.Attempts[0].By == nil || *s.Attempts[0].By != "proposer" || s.Attempts[0].AuthorizedBy == nil || *s.Attempts[0].AuthorizedBy != "approver" {
		t.Fatalf("%+v", s)
	}
	if d := s.Attempts[0].Decisions; len(d) != 1 || d[0].ID != choice.ID || d[0].Kind != record.Mainline || d[0].WithdrawnBy != back.ID {
		t.Errorf("%+v", d)
	}
	app.Quarantine(t, l.Workspace, child.Run)
	x, e = l.Specs(study)
	app.Must(t, e)
	if s = find(t, x, specs[last].ID); s.State != Failed || s.Attempts[0].Outcome != Untrusted || s.Latest != nil {
		t.Errorf("%+v", s)
	}
	// Each of the two is known only as long as its own record is there.
	var m baseline.Manifest
	app.Must(t, json.Unmarshal(raw, &m))
	for _, x := range []struct {
		file         string
		by, approved bool
	}{{"proposals/" + m.Derivation.Proposal + "/proposal.json", false, true}, {"authorizations/" + m.Derivation.Authorization + "/authorization.json", true, false}} {
		b, e := os.ReadFile(l.Workspace + "/" + x.file)
		app.Must(t, e)
		app.Must(t, os.Remove(l.Workspace+"/"+x.file))
		all, e := l.Specs(study)
		app.Must(t, e)
		if a := find(t, all, specs[last].ID).Attempts[0]; (a.By != nil) != x.by || (a.AuthorizedBy != nil) != x.approved {
			t.Error("without", x.file, a.By, a.AuthorizedBy)
		}
		app.Must(t, os.WriteFile(l.Workspace+"/"+x.file, b, 0600))
	}
	// A record of something else says nothing about this run.
	for name, change := range map[string]func(*baseline.Derivation){
		"another proposal":      func(x *baseline.Derivation) { x.ContentSHA256 = strings.Repeat("0", 64) },
		"another authorization": func(x *baseline.Derivation) { x.Item = 1 },
		"no such item":          func(x *baseline.Derivation) { x.Item = -1 },
		"another base":          func(x *baseline.Derivation) { x.BaseRunSHA256 = strings.Repeat("0", 64) },
		"another preview":       func(x *baseline.Derivation) { x.Preview.Version++ },
		"changed preview":       func(x *baseline.Derivation) { x.Preview.SHA256 = strings.Repeat("0", 64) },
		"no preview":            func(x *baseline.Derivation) { x.Preview = baseline.PreviewBinding{} },
	} {
		x := *m.Derivation
		change(&x)
		if by, approved := l.behind(&x); (by == nil) != (name == "another proposal") || approved != nil {
			t.Error(name, by, approved)
		}
	}
}

// An authorization that leaves something open authorizes no run that leaves it open too.
func TestSpecsOpenItem(t *testing.T) {
	t.Parallel()
	l := setup(t)
	child := l.derive(attempt(t, l.Runs, "s001.manifest.json"))
	raw, e := os.ReadFile(l.Runs + "/" + child.Run + "/manifest.json")
	app.Must(t, e)
	var m baseline.Manifest
	app.Must(t, json.Unmarshal(raw, &m))
	raw, e = os.ReadFile(l.Workspace + "/authorizations/" + m.Derivation.Authorization + "/authorization.json")
	app.Must(t, e)
	for field, blank := range map[string]func(*branch.Item, *baseline.Derivation){
		"nothing":     func(*branch.Item, *baseline.Derivation) {},
		"proposal":    func(i *branch.Item, x *baseline.Derivation) { i.Proposal, x.Proposal = "", "" },
		"content":     func(i *branch.Item, x *baseline.Derivation) { i.ContentSHA256, x.ContentSHA256 = "", "" },
		"base":        func(i *branch.Item, x *baseline.Derivation) { i.BaseRunSHA256, x.BaseRunSHA256 = "", "" },
		"version":     func(i *branch.Item, x *baseline.Derivation) { i.Version, x.Preview.Version = 0, 0 },
		"its preview": func(i *branch.Item, x *baseline.Derivation) { i.PreviewSHA256, x.Preview.SHA256 = "", "" },
	} {
		var a branch.Authorization
		app.Must(t, json.Unmarshal(raw, &a))
		x := *m.Derivation
		blank(&a.Items[0], &x)
		a.ID, a.Note = "", "without "+field
		b, e := json.Marshal(tree(t, a))
		app.Must(t, e)
		id := "auth-" + fs.Hash(b)[:32]
		a.ID, x.Authorization = id, id
		b, e = json.Marshal(a)
		app.Must(t, e)
		app.Must(t, os.Mkdir(l.Workspace+"/authorizations/"+id, 0700))
		app.Must(t, os.WriteFile(l.Workspace+"/authorizations/"+id+"/authorization.json", b, 0600))
		if _, e = l.Dispatcher.Authorization(id); e != nil {
			t.Fatal("the record is not a valid one", e)
		}
		if _, approved := l.behind(&x); (approved != nil) != (field == "nothing") {
			t.Error("without "+field, approved)
		}
	}
}

// derive runs the other way of cleaning, with a different person for each step.
func (l *lab) derive(base string) *branch.Result {
	l.t.Helper()
	d := l.Dispatcher
	p, e := d.Propose(branch.Input{RequestID: "r", Base: branch.Base{Run: base}, Scope: "batch", Changes: []branch.Change{{Lever: "dedupe", Old: "text", New: "all"}},
		Reason: "合成理由", Label: "合成", Purpose: "核对", CreatedBy: "proposer"})
	app.Must(l.t, e)
	v, e := d.Preview(p.ID)
	app.Must(l.t, e)
	a, e := d.Authorize("approver", "合成授权", []branch.Item{{Proposal: p.ID, Version: v.Version}}, 1)
	app.Must(l.t, e)
	r, e := d.Run(branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "r-run", RequestedBy: "requester"})
	app.Must(l.t, e)
	if r.Status != "succeeded" {
		l.t.Fatal(r)
	}
	return r
}

// A sweep is authorized as a whole, so only its record tells which runs that covers.
func TestSpecsSweep(t *testing.T) {
	t.Parallel()
	l := setup(t)
	src := t.TempDir()
	app.Must(t, os.CopyFS(src, os.DirFS(root+"/examples/p02-three-maps/t01")))
	var m map[string]any
	raw, e := os.ReadFile(src + "/base.manifest.json")
	app.Must(t, e)
	app.Must(t, json.Unmarshal(raw, &m))
	units, e := os.ReadFile(src + "/reference/base/sample.csv")
	app.Must(t, e)
	argv := m["steps"].([]any)[0].(map[string]any)["pipeline"].([]any)
	for _, unit := range strings.Fields(string(units))[3:] { // all but two of them
		argv[0] = append(argv[0].([]any), "--restore", unit)
	}
	raw, e = json.Marshal(m)
	app.Must(t, e)
	app.Must(t, os.WriteFile(src+"/base.manifest.json", raw, 0600))
	line, _, e := baseline.Run(src+"/base.manifest.json", l.Runs)
	app.Must(t, e)
	base := strings.Fields(line)[1]
	d := l.Dispatcher
	sweep := func(by string) (*branch.Sweep, *branch.Authorization) {
		s, e := d.CreateSweep(base, "restore", "unit")
		app.Must(t, e)
		a, e := d.Authorize(by, "", []branch.Item{{Sweep: s.ID}}, 1)
		app.Must(t, e)
		return s, a
	}
	s, a := sweep("approver")
	_, other := sweep("somebody else")
	sum, e := d.RunSweep(s.ID, a.ID, "go")
	app.Must(t, e)
	if len(sum.Rows) != 2 {
		t.Fatal(sum)
	}
	specs, runs := []Spec{}, []*baseline.Derivation{}
	for i, row := range sum.Rows {
		raw, e := os.ReadFile(l.Runs + "/" + row.Run + "/manifest.json")
		app.Must(t, e)
		var m baseline.Manifest
		app.Must(t, json.Unmarshal(raw, &m))
		specs = append(specs, Spec{fmt.Sprint("s", i), Estimand{"y", "x"}, []SpecVersion{{"m", fs.Hash(raw), nil, "合成"}}})
		runs = append(runs, m.Derivation)
	}
	name, synthetic, e := lineage.Owner(l.Runs + "/" + base)
	app.Must(t, e)
	of := refs.Study{ID: name, Synthetic: synthetic}
	_, _, e = l.SaveGrid(of, me, "grid", GridDraft{0, specs})
	app.Must(t, e)
	x, e := l.Specs(of)
	app.Must(t, e)
	for i := range specs {
		if at := find(t, x, fmt.Sprint("s", i)).Attempts; len(at) != 1 || at[0].By == nil || *at[0].By != "sweep" || at[0].AuthorizedBy == nil || *at[0].AuthorizedBy != "approver" {
			t.Errorf("%+v", at)
		}
	}
	nothing := func(x *baseline.Derivation) { x.SweepKey, x.Proposal, x.ContentSHA256 = "", "", "" }
	for name, change := range map[string]func(*baseline.Derivation){
		"another sweep":    func(x *baseline.Derivation) { x.Authorization = other.ID },
		"another key":      func(x *baseline.Derivation) { x.SweepKey = runs[1].SweepKey },
		"no key":           func(x *baseline.Derivation) { x.SweepKey = "" },
		"another proposal": func(x *baseline.Derivation) { x.Proposal = runs[1].Proposal },
		"another content":  func(x *baseline.Derivation) { x.ContentSHA256 = strings.Repeat("0", 64) },
		"another base":     func(x *baseline.Derivation) { x.BaseRunSHA256 = strings.Repeat("0", 64) },
		"another preview":  func(x *baseline.Derivation) { x.Preview.Version++ },
		"changed preview":  func(x *baseline.Derivation) { x.Preview.SHA256 = strings.Repeat("0", 64) },
		"nothing known":    nothing,
	} {
		x := *runs[0]
		change(&x)
		if by, approved := l.behind(&x); approved != nil || (by == nil) != (name == "another proposal" || name == "another content" || name == "nothing known") {
			t.Error(name, by, approved)
		}
	}
	item := a.Items[0]
	if x, ok := l.swept(item, runs[0].SweepKey); !ok || x.Proposal != runs[0].Proposal {
		t.Error("an entry of the sweep", x, ok)
	}
	item.SweepSHA256 = other.Items[0].SweepSHA256
	if x, ok := l.swept(item, runs[0].SweepKey); ok {
		t.Error("the sweep that was authorized is another one by now", x)
	}
	// Its record is changed, and then lost. Whoever proposed the run stays known.
	file := l.Workspace + "/sweeps/" + s.ID + "/sweep.json"
	raw, e = os.ReadFile(file)
	app.Must(t, e)
	app.Must(t, os.WriteFile(file, []byte(strings.Replace(string(raw), runs[1].SweepKey, runs[0].SweepKey, 1)), 0600))
	for range 2 {
		if by, approved := l.behind(runs[0]); by == nil || approved != nil {
			t.Error("without its record", by, approved)
		}
		blank := *runs[0]
		nothing(&blank)
		blank.BaseRunSHA256, blank.Preview = "", baseline.PreviewBinding{}
		if _, approved := l.behind(&blank); approved != nil {
			t.Error("without any record", *approved)
		}
		app.Must(t, os.RemoveAll(file))
	}
	// A proposal that was authorized by itself has no key.
	single := l.derive(attempt(t, l.Runs, "s001.manifest.json"))
	raw, e = os.ReadFile(l.Runs + "/" + single.Run + "/manifest.json")
	app.Must(t, e)
	var alone baseline.Manifest
	app.Must(t, json.Unmarshal(raw, &alone))
	alone.Derivation.SweepKey = "x"
	if by, approved := l.behind(alone.Derivation); by == nil || approved != nil {
		t.Error("a key without a sweep", by, approved)
	}
}

// What nobody can read is still an attempt, and says nothing about how it went.
func TestSpecsUnreadable(t *testing.T) {
	t.Parallel()
	l := setup(t)
	l.grid("r1", 0, grid(t))
	good, bad, both := attempt(t, l.Runs, "s002.manifest.json"), attempt(t, l.Runs, "broken/s098.manifest.json"), attempt(t, l.Runs, "s003.manifest.json")
	again := attempt(t, l.Runs, "s003.manifest.json")
	for _, run := range []string{good, bad, both} {
		l.spoil(run, "run.json")
	}
	x, e := l.Specs(study)
	app.Must(t, e)
	shapes := []string{}
	for id, run := range map[string]string{"s002": good, "s098": bad} {
		s := find(t, x, id)
		if s.State != Unreadable || len(s.Attempts) != 1 || s.Attempts[0].Run != run || s.Attempts[0].EndedAt == nil || s.Latest != nil {
			t.Fatalf("%+v", s)
		}
		a := s.Attempts[0]
		a.Run, a.EndedAt = "", nil
		b, _ := json.Marshal(a)
		shapes = append(shapes, string(b))
	}
	if shapes[0] != shapes[1] || shapes[0] != `{"run":"","ended_at":null,"outcome":"unreadable","by":null,"authorized_by":null,"decisions":[]}` {
		t.Error("an unreadable run tells how it ended", shapes)
	}
	if s := find(t, x, "s003"); s.State != Succeeded || len(s.Attempts) != 2 || s.Attempts[0].Outcome != Unreadable || s.Attempts[1].Run != again {
		t.Errorf("%+v", s)
	}
	if s := find(t, x, "s050"); s.State != NotAttempted || s.Uncertain || len(x.Unreadable) != 0 {
		t.Errorf("%+v", s)
	}
	// Without its manifest nobody knows which specification a run was of.
	app.Must(t, os.Remove(l.Runs+"/"+good+"/manifest.json"))
	x, e = l.Specs(study)
	app.Must(t, e)
	if len(x.Unreadable) != 1 || x.Unreadable[0].Run != good {
		t.Error(x.Unreadable)
	}
	if s := find(t, x, "s002"); s.State != NotAttempted || !s.Uncertain {
		t.Errorf("%+v", s)
	}
	if s := find(t, x, "s003"); s.Uncertain {
		t.Errorf("%+v", s)
	}
	// Of one that is gone altogether the receipt still tells the time.
	app.Must(t, os.RemoveAll(l.Runs+"/"+good))
	x, e = l.Specs(study)
	app.Must(t, e)
	if len(x.Unreadable) != 1 || x.Unreadable[0].Run != good || x.Unreadable[0].EndedAt == nil {
		t.Error(x.Unreadable)
	}
}

// A run that reports another coefficient than its specification asks for is no success.
func TestSpecsMismatch(t *testing.T) {
	t.Parallel()
	l := setup(t)
	specs := grid(t)
	i := slices.IndexFunc(specs, func(s Spec) bool { return s.ID == "s002" })
	specs[i].Estimand.Term = "lag_x"
	l.grid("r1", 0, specs)
	attempt(t, l.Runs, "s002.manifest.json")
	x, e := l.Specs(study)
	app.Must(t, e)
	if s := find(t, x, "s002"); s.State != Failed || s.Attempts[0].Outcome != Mismatch || s.Attempts[0].Result != nil || s.Latest != nil {
		t.Errorf("%+v", s)
	}
}

// A run that ran out of time is a failed attempt. One whose manifest has no steps
// only copied a number, so its specification still waits for an attempt.
func TestSpecsWithoutResult(t *testing.T) {
	t.Parallel()
	l := setup(t)
	specs := grid(t)
	late, _ := ran(t, l.Runs, app.Case{Manifest: "s002", Failed: true,
		Files: edits{"scripts/pipeline.py": func(b []byte) []byte { return append([]byte("import time; time.sleep(60)\n"), b...) }},
		Edit:  func(m map[string]any) { m["steps"].([]any)[0].(map[string]any)["timeout_seconds"] = 1 }})
	// No steps can be written in two ways.
	copy := func(manifest string, steps any) string {
		run, _ := ran(t, l.Runs, app.Case{Manifest: manifest, Edit: func(m map[string]any) {
			m["steps"], m["reference"] = steps, map[string]any{"kind": "transcribed", "values": map[string]any{"estimate": "1"}}
			m["extract"], m["tolerance"] = nil, nil
		}})
		return run
	}
	copied, null := copy("s003", []any{}), copy("s004", nil)
	// The folder of this one cannot be cleared away, and so the run failed at its end.
	stuck, _ := ran(t, l.Runs, app.Case{Manifest: "s005", Failed: true, Edit: func(m map[string]any) {
		m["steps"], m["reference"] = []any{}, map[string]any{"kind": "transcribed", "values": map[string]any{"estimate": "1"}}
		m["extract"], m["tolerance"] = nil, nil
		m["env_probes"] = []any{map[string]any{"name": "stuck", "argv": []string{"/bin/sh", "-c", "mkdir d; : >d/f; chmod 500 d"}, "timeout_seconds": 10}}
	}})
	left, e := filepath.Glob(l.Runs + "/.*/d")
	app.Must(t, e)
	for _, dir := range left {
		app.Must(t, os.Chmod(dir, 0700))
	}
	if len(left) != 1 {
		t.Fatal("the run did not fail for this", left)
	}
	idle := map[string]string{"s003": copied, "s004": null, "s005": stuck}
	for id, run := range map[string]string{"s002": late, "s003": copied, "s004": null, "s005": stuck} {
		raw, e := os.ReadFile(l.Runs + "/" + run + "/manifest.json")
		app.Must(t, e)
		i := slices.IndexFunc(specs, func(s Spec) bool { return s.ID == id })
		specs[i].Versions = []SpecVersion{{"case", fs.Hash(raw), nil, "合成清单"}}
	}
	l.grid("r1", 0, specs)
	x, e := l.Specs(study)
	app.Must(t, e)
	if s := find(t, x, "s002"); s.State != Failed || len(s.Attempts) != 1 || s.Attempts[0].Run != late || s.Attempts[0].Outcome != Failed || s.Attempts[0].Result != nil {
		t.Errorf("out of time: %+v", s)
	}
	for id := range idle {
		if s := find(t, x, id); s.State != NotAttempted || len(s.Attempts) != 0 || s.Uncertain {
			t.Errorf("without steps: %+v", s)
		}
	}
	// The table knows their manifests, and so what they were stays certain when their
	// records can no longer be read.
	l.spoil(late, "run.json")
	l.spoil(copied, "run.json")
	l.spoil(null, "run.json")
	l.spoil(stuck, "run.json")
	x, e = l.Specs(study)
	app.Must(t, e)
	if s := find(t, x, "s002"); s.State != Unreadable || len(s.Attempts) != 1 || s.Attempts[0].Run != late {
		t.Errorf("out of time and unreadable: %+v", s)
	}
	for id := range idle {
		if s := find(t, x, id); s.State != NotAttempted || len(s.Attempts) != 0 || s.Uncertain || len(x.Unreadable) != 0 {
			t.Errorf("without steps and unreadable: %+v %v", s, x.Unreadable)
		}
	}
	for _, g := range x.Groups {
		if slices.ContainsFunc(g.Process, func(s Step) bool { return s.Run == copied || s.Run == null || s.Run == stuck }) {
			t.Error("a run without steps is part of the history")
		}
	}
	// Whoever runs a manifest refuses one that does not mention its steps, so such a
	// file says nothing certain here either.
	raw, e := os.ReadFile(l.Runs + "/" + copied + "/manifest.json")
	app.Must(t, e)
	var m map[string]any
	app.Must(t, json.Unmarshal(raw, &m))
	delete(m, "steps")
	raw, e = json.Marshal(m)
	app.Must(t, e)
	runs := t.TempDir()
	app.Must(t, os.Mkdir(runs+"/odd", 0700))
	app.Must(t, os.WriteFile(runs+"/odd/manifest.json", raw, 0600))
	if _, e = baseline.Digest(runs + "/odd/manifest.json"); e == nil || !strings.Contains(e.Error(), "steps: missing field") {
		t.Error("a manifest without its steps can be run", e)
	}
	if _, without := unreadable(runs, trust.Found{ID: "odd"}, map[string]string{fs.Hash(raw): "s003"}); without {
		t.Error("steps that nobody mentions were counted as none")
	}
	// Any other manifest could have said something else.
	l.spoil(copied, "manifest.json")
	x, e = l.Specs(study)
	app.Must(t, e)
	if s := find(t, x, "s003"); s.State != NotAttempted || !s.Uncertain || len(x.Unreadable) != 1 || x.Unreadable[0].Run != copied {
		t.Errorf("without steps and changed: %+v %v", s, x.Unreadable)
	}
}

// What succeeded once has succeeded, whatever came of later attempts.
func TestSpecStates(t *testing.T) {
	x := Spec{ID: "s", Estimand: Estimand{"y", "x"}}
	for want, outcomes := range map[string][][]string{
		Succeeded:    {{Succeeded}, {Succeeded, Failed}, {Succeeded, Unreadable}, {Failed, Unreadable, Succeeded}},
		Unreadable:   {{Unreadable}, {Unreadable, Failed}, {Failed, Unreadable}},
		Failed:       {{Failed}, {Untrusted}, {Unverified, Failed}},
		NotAttempted: {{}},
	} {
		for _, list := range outcomes {
			attempts := []Attempt{}
			for _, o := range list {
				attempts = append(attempts, Attempt{Outcome: o, report: x.Estimand})
			}
			if got := x.state(attempts, false); got.State != want || len(got.Attempts) != len(list) {
				t.Error(list, got.State, want)
			}
		}
	}
}

func TestSaveGrid(t *testing.T) {
	t.Parallel()
	l := setup(t)
	if _, e := l.Specs(study); !errors.Is(e, refs.ErrNotFound) {
		t.Error("no table yet", e)
	}
	specs := l.grid("r1", 0, grid(t))
	if len(specs) != 100 {
		t.Fatal(len(specs))
	}
	if _, e := l.Specs(refs.Study{ID: study.ID}); !errors.Is(e, refs.ErrNotFound) {
		t.Error("the table of the synthetic study was shown for the real one", e)
	}
	at := func(id string) int { return slices.IndexFunc(specs, func(s Spec) bool { return s.ID == id }) }
	old, two, empty := at("s005"), at("s006"), at("s100")
	text := func(s string) *string { return &s }
	digest := strings.Repeat("a", 64)
	for name, change := range map[string]func([]Spec) []Spec{
		"digest in two": func(x []Spec) []Spec { x[two].Versions[0].ManifestSHA256 = x[old].Versions[0].ManifestSHA256; return x },
		"digest twice": func(x []Spec) []Spec {
			v := x[two].Versions[0]
			v.Supersedes = &v.ManifestSHA256
			x[two].Versions = append(x[two].Versions, v)
			return x
		},
		"id twice":  func(x []Spec) []Spec { return append(x, Spec{"s005", x[old].Estimand, []SpecVersion{}}) },
		"no digest": func(x []Spec) []Spec { x[empty].Versions = []SpecVersion{{"m", "x", nil, "合成"}}; return x },
		"no reason": func(x []Spec) []Spec { x[empty].Versions = []SpecVersion{{"m", digest, nil, " "}}; return x },
		"supersedes nobody": func(x []Spec) []Spec {
			x[empty].Versions = []SpecVersion{{"m", digest, text(digest), "合成"}}
			return x
		},
		"supersedes silently": func(x []Spec) []Spec {
			x[two].Versions = append(x[two].Versions, SpecVersion{"m", digest, nil, "合成"})
			return x
		},
		"no term":       func(x []Spec) []Spec { x[empty].Estimand.Term = ""; return x },
		"versions null": func(x []Spec) []Spec { x[empty].Versions = nil; return x },
		"empty":         func([]Spec) []Spec { return nil },
		// What was registered once stays, or a failure could leave the count.
		"a specification left": func(x []Spec) []Spec { return slices.Delete(x, old, old+1) },
		"a version left": func(x []Spec) []Spec {
			x[old].Versions = x[old].Versions[1:]
			x[old].Versions[0].Supersedes = nil
			return x
		},
		"another question": func(x []Spec) []Spec { x[old].Estimand.Term = "x"; return x },
	} {
		next := []Spec{}
		for _, s := range specs {
			if s.Versions != nil {
				s.Versions = append([]SpecVersion{}, s.Versions...)
			}
			next = append(next, s)
		}
		if _, _, e := l.SaveGrid(study, me, "bad", GridDraft{1, change(next)}); !errors.Is(e, refs.ErrInvalid) {
			t.Error(name, e)
		}
	}
	var stale *refs.Stale
	if _, _, e := l.SaveGrid(study, me, "late", GridDraft{0, specs}); !errors.As(e, &stale) {
		t.Error("an old version was the base", e)
	}
	if _, _, e := l.SaveGrid(study, refs.Assistant("job", "a"), "r3", GridDraft{1, specs}); !errors.Is(e, refs.ErrIdentity) {
		t.Error(e)
	}
}
