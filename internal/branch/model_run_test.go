package branch_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

type study struct {
	*t04.Suite
	*branch.Dispatcher
}

func (s *study) proposed(t *testing.T, name string, in branch.Input) (*branch.Proposal, *branch.Preview) {
	t.Helper()
	in.RequestID, in.Label, in.Purpose, in.Reason, in.CreatedBy = "proposal-"+name, "合成", "核对", "合成测试", "tester"
	p, e := s.Propose(in)
	t04.Must(t, e)
	v, e := s.Preview(p.ID)
	t04.Must(t, e)
	if v.Status != "succeeded" || !v.InScope {
		t.Fatal(name, v.Status, v.Error, v.Outside)
	}
	return p, v
}

func (s *study) run(t *testing.T, name string, p *branch.Proposal) *branch.Result {
	t.Helper()
	a, e := s.Authorize("tester", "合成", []branch.Item{{Proposal: p.ID, Version: 1}}, 1)
	t04.Must(t, e)
	x, e := s.Dispatcher.Run(branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "run-" + name, RequestedBy: "tester"})
	t04.Must(t, e)
	return x
}

func (s *study) model(t *testing.T, name, base string, changes ...branch.Change) (*branch.Preview, string) {
	t.Helper()
	p, v := s.proposed(t, name, branch.Input{Base: branch.Base{Run: base}, Scope: "model", Changes: changes})
	x := s.run(t, name, p)
	if x.Status != "succeeded" {
		t.Fatalf("%+v", x)
	}
	return v, x.Run
}

func (s *study) restored(t *testing.T, name, base, key string) string {
	t.Helper()
	p, _ := s.proposed(t, name, branch.Input{Base: branch.Base{Run: base}, Scope: "record", Changes: []branch.Change{{Lever: "restore_record", Add: []string{key}}}, Selection: s.selected(t, base, key)})
	x := s.run(t, name, p)
	if x.Status != "succeeded" {
		t.Fatalf("%+v", x)
	}
	return x.Run
}

func (s *study) selected(t *testing.T, base, key string) *branch.Reference {
	t.Helper()
	r := lineage.Open(filepath.Join(s.Runs, base))
	rec, e := r.Record(key)
	t04.Must(t, e)
	req := t04.SHA([]byte(base + key))[:32]
	id := "sel-" + t04.SHA([]byte(base + "\n" + req))[:32]
	item := map[string]any{"run": base, "record": key, "unit": rec.Unit, "start": 0, "end": 1, "text": string([]rune(*rec.Text)[:1]), "record_sha256": t04.SHA([]byte(*rec.Text))}
	sel := map[string]any{"schema": "ariadne.selection/v1", "synthetic": true, "id": id, "request_id": req, "context": map[string]string{"run": base, "study": "t04", "branch": r.Declaration.Branch.ID}, "items": []any{item}}
	t04.Write(t, filepath.Join(s.Work, "selections", id, "selection.json"), t04.JSON(t, sel))
	return &branch.Reference{ID: id}
}

func turn(id, old, next string) branch.Change { return branch.Change{Lever: id, Old: old, New: next} }

func TestModelRun(t *testing.T) {
	t.Parallel()
	s := &study{Suite: t04.New(t)}
	s.Load(t, "A")
	a := s.Add(t, "drift", "A", func(t *testing.T, x t04.Source) {
		x.Script(t, `if app not in apps or not r["y"]`, `if not args.preview and args.sample == "common_lag" and key == "a02-2025-04" or app not in apps or not r["y"]`)
	})
	loose := s.Add(t, "loose", "A", func(t *testing.T, x t04.Source) {
		x.Script(t, `kept = rep == key or key in restored`, `kept = rep == key or key in restored or args.vcov == "iid" and key == "n0008"`)
	})
	unsaid := s.Add(t, "unsaid", "A", func(t *testing.T, x t04.Source) {
		x.Script(t, `required=flag!="--joint"`, `required=flag not in ("--joint", "--vcov"), default="cluster_app" if flag == "--vcov" else None`)
		argv := &x.M.Steps[0].Pipeline[0]
		at := slices.Index(*argv, "--vcov")
		*argv = slices.Delete(*argv, at, at+2)
	})
	var e error
	s.Dispatcher, e = branch.Open(s.Runs, s.Work)
	t04.Must(t, e)
	t.Cleanup(s.Close)
	base := s.IDs["A"]
	original, common := s.Oracle.Samples["base"]["A"].Keys, s.Oracle.Samples["base"]["B"].Keys

	runs := map[string]string{}
	for name, c := range map[string]struct {
		changes []branch.Change
		cell    string // of the oracle, with the error of se
		se      string
		sample  []string
	}{
		"sample":      {[]branch.Change{turn("sample", "original", "common_lag")}, "base-B", "cluster_app", common},
		"spec":        {[]branch.Change{turn("spec", "old", "new")}, "base-D", "cluster_app", common},
		"spec-sample": {[]branch.Change{turn("spec", "old", "new"), turn("sample", "original", "common_lag")}, "base-C", "cluster_app", common},
		"vcov":        {[]branch.Change{turn("vcov", "cluster_app", "hc1")}, "base-A", "hc1", original},
		"engine":      {[]branch.Change{turn("engine", "r", "python")}, "base-A", "cluster_app", original},
		"products":    {[]branch.Change{turn("products", "original", "reselect")}, "", "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			v, run := s.model(t, name, base, c.changes...)
			runs[name] = run
			m, e := estmodel.Open(s.Runs, run)
			t04.Must(t, e)
			x, e := audit.Run(s.Runs, run)
			t04.Must(t, e)
			if !x.OK() {
				t.Fatal(x.Checks)
			}
			reached := slices.ContainsFunc(v.Downstream, func(d branch.Downstream) bool { return d.ID == "f-sample" })
			if len(v.Records) != 0 || !slices.Equal(v.Sample.Added, missing(m.Keys, original)) || !slices.Equal(v.Sample.Removed, missing(original, m.Keys)) || reached == slices.Equal(m.Keys, original) {
				t.Fatalf("%+v", v)
			}
			if c.cell == "" {
				if slices.Equal(m.Keys, original) {
					t.Fatal("the same products")
				}
				return
			}
			want := s.Oracle.Cells[c.cell]
			if m.Report.N != want.N || !slices.Equal(m.Keys, c.sample) {
				t.Fatal(m.Report.N, m.Keys)
			}
			t04.Near(t, t04.Float(t, m.Report.Inference.Estimate), want.Estimate)
			t04.Near(t, t04.Float(t, m.Report.Inference.SE), want.SE[c.se])
		})
	}

	t.Run("back", func(t *testing.T) {
		_, run := s.model(t, "back", runs["sample"], turn("sample", "common_lag", "original"))
		if a, b := command(t, s.Runs, base), command(t, s.Runs, run); !slices.Equal(a, b) {
			t.Fatal(b)
		}
		table, e := contrast.Generate(s.Runs, s.Work, contrast.Request{Base: runs["sample"], Against: []string{run}})
		t04.Must(t, e)
		if r := table.Rows[1]; !slices.Equal(r.Reasons, []string{"模型不同", "sample [common_lag] → [original]，請改用分步比較"}) {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("default left out", func(t *testing.T) {
		_, run := s.model(t, "unsaid", unsaid, turn("vcov", "cluster_app", "hc1"))
		_, e := estmodel.Open(s.Runs, run)
		t04.Must(t, e)
		table, e := contrast.Generate(s.Runs, s.Work, contrast.Request{Base: unsaid, Against: []string{run}})
		t04.Must(t, e)
		if r := table.Rows[1]; !slices.Equal(r.Reasons, []string{"模型不同", "vcov [cluster_app] → [hc1]，請改用誤差處理並列"}) {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("old value", func(t *testing.T) {
		_, e := s.Propose(branch.Input{RequestID: "old-value", Base: branch.Base{Run: runs["sample"]}, Scope: "model", Changes: []branch.Change{turn("sample", "original", "common_lag")}, Label: "合成", Purpose: "核对", Reason: "合成", CreatedBy: "tester"})
		if e == nil {
			t.Fatal("the base has another value")
		}
	})
	t.Run("drift", func(t *testing.T) {
		p, _ := s.proposed(t, "drift", branch.Input{Base: branch.Base{Run: a}, Scope: "model", Changes: []branch.Change{turn("sample", "original", "common_lag")}})
		x := s.run(t, "drift", p)
		if x.Status != "failed" || x.Reason != "preview_mismatch" || !strings.Contains(x.Differences, "a02-2025-04") {
			t.Fatalf("%+v", x)
		}
		if s.CheckQuarantine(x.Run) == nil {
			t.Fatal("not in quarantine")
		}
	})
	t.Run("outside", func(t *testing.T) {
		p, e := s.Propose(branch.Input{RequestID: "outside", Base: branch.Base{Run: loose}, Scope: "model", Changes: []branch.Change{turn("vcov", "cluster_app", "iid")}, Label: "合成", Purpose: "核对", Reason: "合成", CreatedBy: "tester"})
		t04.Must(t, e)
		v, e := s.Preview(p.ID)
		t04.Must(t, e)
		if v.InScope || !slices.Contains(v.Outside, "n0008") {
			t.Fatalf("%+v", v)
		}
		if _, e = s.Authorize("tester", "", []branch.Item{{Proposal: p.ID, Version: 1}}, 1); e == nil {
			t.Fatal("authorized")
		}
	})

	// Only exceptions of the cleaning are adopted, swept and crossed.
	t.Run("nowhere else", func(t *testing.T) {
		v, e := estmodel.Archive(s.Runs, runs["vcov"])
		t04.Must(t, e)
		defer v.Close()
		if _, e = s.Adopt(v.Record.Derivation.Proposal, runs["vcov"], "tester"); !errors.Is(e, branch.ErrScope) {
			t.Fatal(e)
		}
		if _, e = s.CreateSweep(base, "vcov", "unit"); !errors.Is(e, branch.ErrScope) {
			t.Fatal(e)
		}
		for name, q := range map[string]contrast.Request{
			"grid": {Base: base, Against: []string{runs["vcov"], runs["spec"], runs["sample"]}, Grid: []string{runs["vcov"], runs["spec"], runs["sample"]}},
			"ref":  {Base: base, Against: []string{runs["vcov"]}, Ref: runs["vcov"]},
		} {
			if _, e = contrast.Generate(s.Runs, s.Work, q); e == nil || !strings.Contains(e.Error(), "vcov [cluster_app] → [hc1]，請改用誤差處理並列") {
				t.Error(name, e)
			}
		}
	})
	// Levers of the cleaning and of the model are in one declaration.
	t.Run("both", func(t *testing.T) {
		clean := s.restored(t, "clean", base, "n0008")
		after := s.restored(t, "after", runs["vcov"], "n0008")
		_, before := s.model(t, "before", clean, turn("vcov", "cluster_app", "hc1"))
		if a, b := command(t, s.Runs, after), command(t, s.Runs, before); len(a) != len(b) {
			t.Fatal(a, b)
		}
		for _, run := range []string{clean, after, before} {
			_, e := estmodel.Open(s.Runs, run)
			t04.Must(t, e)
		}
		// A change of the cleaning is compared as before, on either model.
		compared := func(base string, against ...string) *contrast.Table {
			t.Helper()
			table, e := contrast.Generate(s.Runs, s.Work, contrast.Request{Base: base, Against: against})
			t04.Must(t, e)
			return table
		}
		table := compared(base, clean, runs["vcov"], runs["spec"], runs["products"], runs["engine"], runs["spec-sample"])
		for _, r := range []contrast.Row{table.Rows[1], compared(runs["vcov"], after).Rows[1]} {
			if len(r.Reasons) != 0 || r.Delta == nil || len(r.Differences.Model) != 0 {
				t.Fatalf("%+v", r)
			}
		}
		if r := compared(clean, before).Rows[1]; !slices.Equal(r.Reasons, []string{"模型不同", "vcov [cluster_app] → [hc1]，請改用誤差處理並列"}) {
			t.Fatalf("%+v", r)
		}
		for i, want := range []string{
			"vcov [cluster_app] → [hc1]，請改用誤差處理並列", "spec [old] → [new]，請改用分步比較",
			"products [original] → [reselect]，請改用名單進出", "engine [r] → [python]，請改用雙引擎比較", "sample [original] → [common_lag]，spec [old] → [new]，請改用分步比較",
		} {
			r := table.Rows[i+2]
			if !slices.Equal(r.Reasons, []string{"模型不同", want}) || r.Delta != nil || len(r.Differences.Model) == 0 {
				t.Errorf("%+v", r)
			}
		}
		if again, e := contrast.Verify(s.Runs, s.Work, t04.JSON(t, table)); e != nil || len(again) != 0 {
			t.Fatal(again, e)
		}
	})
}

// missing are the keys of all that some does not have, in their order.
func missing(all, some []string) []string {
	return slices.DeleteFunc(slices.Clone(all), func(k string) bool { return slices.Contains(some, k) })
}

func command(t *testing.T, runs, run string) []string {
	t.Helper()
	v, e := estmodel.Archive(runs, run)
	t04.Must(t, e)
	defer v.Close()
	return v.Manifest.Steps[0].Pipeline[0]
}
