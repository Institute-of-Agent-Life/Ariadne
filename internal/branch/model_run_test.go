package branch_test

import (
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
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

// offered is a change as a client makes it: the old value is what the levers of the base say.
func (s *study) offered(t *testing.T, base, id, next string) branch.Change {
	t.Helper()
	x, e := s.Levers(base)
	t04.Must(t, e)
	old, _ := x.Current[id].(string)
	return turn(id, old, next)
}

func asked(name, base string, changes ...branch.Change) branch.Input {
	return branch.Input{RequestID: name, Base: branch.Base{Run: base}, Scope: "model", Changes: changes, Label: "合成", Purpose: "核对", Reason: "合成", CreatedBy: "tester"}
}

func TestModelRun(t *testing.T) {
	t.Parallel()
	s := &study{Suite: t04.New(t)}
	s.Load(t, "A")
	a := s.Add(t, "drift", "A", func(t *testing.T, x t04.Source) {
		x.Script(t, `if app not in apps or not r["y"]`, `if not args.preview and args.sample == "common_lag" and key == "a02-2025-04" or app not in apps or not r["y"]`)
	})
	// Each of these goes wrong with one value of a lever, in every run or only after the preview.
	wrong := map[string]struct {
		base, key    string
		change       branch.Change
		script, then string
	}{
		"weight": {"", "a01-2025-02", turn("vcov", "cluster_app", "hc1"), `encode([dict(unit=r["unit"]) for r in frame])`,
			`encode([dict(unit=r["unit"], weight=2 if args.vcov == "hc1" and r["unit"] == "a01-2025-02" else 1) for r in frame])`},
		"mark": {"", "a01-2025-01", turn("sample", "original", "common_lag"), `        units[row["unit"]]["in_sample"] = 1`,
			`        units[row["unit"]]["in_sample"] = 1` + "\n" + `    if args.sample == "common_lag":` + "\n" + `        units["a01-2025-01"]["in_sample"] = 1`},
	}
	// These are wrong in the base too, or after the preview only.
	for name, c := range map[string][2]string{
		"kept, not marked":     {"a01-2025-02", `units["a01-2025-02"]["in_sample"] = 0`},
		"kept, without a unit": {"a01-2025-02", `del units["a01-2025-02"]`},
		"left out, marked":     {"a13-2025-02", `units["a13-2025-02"]["in_sample"] = 1`},
	} {
		x := wrong["mark"]
		x.key, x.change = c[0], turn("vcov", "cluster_app", "hc1")
		x.then = x.script + "\n" + `    if args.vcov:` + "\n        " + c[1]
		wrong[name] = x
	}
	for _, name := range slices.Sorted(maps.Keys(wrong)) {
		c := wrong[name]
		late := c
		late.then = strings.NewReplacer(`if args.vcov:`, `if not args.preview and args.vcov == "hc1":`, `if args.`, `if not args.preview and args.`).Replace(c.then)
		wrong[name+" of the run"] = late
	}
	for name, c := range wrong {
		c.base = s.Add(t, name, "A", func(t *testing.T, x t04.Source) { x.Script(t, c.script, c.then) })
		wrong[name] = c
	}
	joined := s.Add(t, "joined", "A", func(t *testing.T, x t04.Source) {
		argv := &x.M.Steps[0].Pipeline[0]
		var out []string
		for i := 0; i < len(*argv); i++ {
			if word := (*argv)[i]; strings.HasPrefix(word, "--") {
				i++
				out = append(out, word+"="+(*argv)[i])
			} else {
				out = append(out, word)
			}
		}
		*argv = out
	})
	noted := s.Add(t, "noted", "A", func(t *testing.T, x t04.Source) {
		x.Script(t, `parser.add_argument("--preview", action="store_true")`, `parser.add_argument("--preview", action="store_true"); parser.add_argument("--note")`)
		argv := &x.M.Steps[0].Pipeline[0]
		*argv = append(*argv, "--note", "x")
	})
	early := s.Add(t, "early", "A", older)
	blank := s.Add(t, "blank", "A", func(t *testing.T, x t04.Source) { x.Script(t, `in_sample=0`, `in_sample=""`) })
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
		changes [][2]string // each lever and its new value
		cell    string      // of the oracle, with the error of se
		se      string
		sample  []string
	}{
		"sample":      {[][2]string{{"sample", "common_lag"}}, "base-B", "cluster_app", common},
		"spec":        {[][2]string{{"spec", "new"}}, "base-D", "cluster_app", common},
		"spec-sample": {[][2]string{{"spec", "new"}, {"sample", "common_lag"}}, "base-C", "cluster_app", common},
		"vcov":        {[][2]string{{"vcov", "hc1"}}, "base-A", "hc1", original},
		"engine":      {[][2]string{{"engine", "python"}}, "base-A", "cluster_app", original},
		"products":    {[][2]string{{"products", "reselect"}}, "", "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			var changes []branch.Change
			for _, x := range c.changes {
				changes = append(changes, s.offered(t, base, x[0], x[1]))
			}
			v, run := s.model(t, name, base, changes...)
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
		_, run := s.model(t, "unsaid", unsaid, s.offered(t, unsaid, "vcov", "hc1"))
		_, e := estmodel.Open(s.Runs, run)
		t04.Must(t, e)
		table, e := contrast.Generate(s.Runs, s.Work, contrast.Request{Base: unsaid, Against: []string{run}})
		t04.Must(t, e)
		if r := table.Rows[1]; !slices.Equal(r.Reasons, []string{"模型不同", "vcov [cluster_app] → [hc1]，請改用誤差處理並列"}) {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("one word", func(t *testing.T) {
		_, run := s.model(t, "joined", joined, s.offered(t, joined, "vcov", "hc1"), s.offered(t, joined, "spec", "new"))
		m, e := estmodel.Open(s.Runs, run)
		t04.Must(t, e)
		want := s.Oracle.Cells["base-D"]
		t04.Near(t, t04.Float(t, m.Report.Inference.SE), want.SE["hc1"])
		if argv := command(t, s.Runs, run); !slices.Contains(argv, "--vcov=hc1") || !slices.Contains(argv, "--spec=new") || slices.Contains(argv, "--spec") {
			t.Fatal(argv)
		}
	})
	t.Run("no mark for the others", func(t *testing.T) {
		v, run := s.model(t, "blank", blank, s.offered(t, blank, "sample", "common_lag"))
		if m, e := estmodel.Open(s.Runs, run); e != nil || !slices.Equal(m.Keys, common) || len(v.Sample.Removed) == 0 {
			t.Fatal(e, v.Sample)
		}
	})
	// The cleaning goes on where the check of the numbers would refuse a model.
	t.Run("unknown flag", func(t *testing.T) {
		_, e := s.Propose(asked("noted", noted, s.offered(t, noted, "vcov", "hc1")))
		if !errors.Is(e, branch.ErrInvalid) || !strings.Contains(e.Error(), "--note") {
			t.Fatal(e)
		}
		_, e = estmodel.Open(s.Runs, s.restored(t, "noted", noted, "n0008"))
		if e == nil || !strings.Contains(e.Error(), "--note") {
			t.Fatal(e)
		}
	})
	t.Run("old value", func(t *testing.T) {
		_, e := s.Propose(asked("old-value", runs["sample"], turn("sample", "original", "common_lag")))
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
		p, e := s.Propose(asked("outside", loose, turn("vcov", "cluster_app", "iid")))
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

	for name, c := range wrong {
		t.Run(name, func(t *testing.T) {
			p, e := s.Propose(asked(t04.SHA([]byte(name)), c.base, c.change))
			t04.Must(t, e)
			v, e := s.Preview(p.ID)
			t04.Must(t, e)
			if late := strings.HasSuffix(name, "of the run"); v.InScope != late || slices.Contains(v.Outside, c.key) == late {
				t.Fatalf("%+v", v)
			}
			a, e := s.Authorize("tester", "", []branch.Item{{Proposal: p.ID, Version: 1}}, 1)
			if !v.InScope {
				if e == nil {
					t.Fatal("authorized")
				}
				return
			}
			t04.Must(t, e)
			x, e := s.Dispatcher.Run(branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "run-" + p.RequestID, RequestedBy: "tester"})
			t04.Must(t, e)
			if x.Status != "failed" || x.Reason != "preview_mismatch" || !strings.Contains(x.Differences, c.key) || !errors.Is(s.CheckQuarantine(x.Run), branch.ErrQuarantine) {
				t.Fatalf("%+v", x)
			}
		})
	}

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
	// A run from before the levers of the model were recorded says nothing about them.
	t.Run("not recorded", func(t *testing.T) {
		for _, pair := range [][2]string{{early, base}, {base, early}, {early, runs["vcov"]}} {
			table, e := contrast.Generate(s.Runs, s.Work, contrast.Request{Base: pair[0], Against: []string{pair[1]}})
			t04.Must(t, e)
			if r := table.Rows[1]; !slices.Equal(r.Reasons, []string{"共同祖先不同", "較早的運行沒有記下模型槓桿", "估計命令不同"}) || len(r.Differences.Model) != 0 || r.Delta != nil {
				t.Errorf("%+v", r)
			}
		}
		// It is still compared with what the cleaning made of it.
		table, e := contrast.Generate(s.Runs, s.Work, contrast.Request{Base: early, Against: []string{s.restored(t, "early", early, "n0008")}})
		t04.Must(t, e)
		if r := table.Rows[1]; len(r.Reasons) != 0 || r.Delta == nil {
			t.Fatalf("%+v", r)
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
		// Two differences at once are no difference that can be subtracted.
		mixed, e := contrast.Generate(s.Runs, s.Work, contrast.Request{Base: base, Ref: clean, Against: []string{clean, runs["vcov"]}})
		t04.Must(t, e)
		if r := mixed.Rows[2]; !slices.Contains(r.Reasons, "模型不同") || !slices.Contains(r.Reasons, "vcov [cluster_app] → [hc1]，請改用誤差處理並列") || r.Delta != nil || len(r.Differences.Definition) == 0 {
			t.Fatalf("%+v", r)
		}
		if again, e := contrast.Verify(s.Runs, s.Work, t04.JSON(t, table)); e != nil || len(again) != 0 {
			t.Fatal(again, e)
		}
	})
}

func levers(edit func([]any) []any) t04.Edit {
	return func(t *testing.T, x t04.Source) {
		file := filepath.Join(x.Dir, "levers.json")
		var v map[string]any
		t04.Must(t, json.Unmarshal(t04.Read(t, file), &v))
		v["levers"] = edit(v["levers"].([]any))
		t04.Write(t, file, t04.JSON(t, v))
	}
}

func without(ids ...string) t04.Edit {
	return levers(func(all []any) []any {
		return slices.DeleteFunc(all, func(x any) bool { return slices.Contains(ids, x.(map[string]any)["id"].(string)) })
	})
}

// older has the levers of a study before those of its model were recorded.
var older = without("spec", "sample", "vcov", "engine", "products")

// Levers that do not cover the declared model are none, neither for the model nor for
// the cleaning. The check of the numbers says so too. A study that has none for its model
// is as it was.
func TestModelCovered(t *testing.T) {
	t.Parallel()
	s := &study{Suite: t04.New(t)}
	s.Load(t, "A")
	var e error
	s.Dispatcher, e = branch.Open(s.Runs, s.Work)
	t04.Must(t, e)
	t.Cleanup(s.Close)
	for name, c := range map[string]struct {
		from string
		edit t04.Edit
		bad  string // for the check of the numbers
	}{
		"no sample":            {"A", without("sample"), "levers.--sample"},
		"hidden fixed effects": {"variants/fe-smuggle/B", without("sample"), "flags.--sample.common_lag.fixed_effects"},
		"twice": {"A", levers(func(all []any) []any {
			all[1].(map[string]any)["id"] = "sample"
			return all
		}), "levers.sample"},
		"model as an input": {"A", func(t *testing.T, x t04.Source) {
			for i := range x.M.Files {
				if x.M.Files[i].Path == "model.json" {
					x.M.Files[i].Role = "input"
				}
			}
		}, "model.json"},
		"spelling": {"A", func(t *testing.T, x t04.Source) {
			x.Replace(t, "levers.json", `"default": "old"`, `"default": "old", "Default": "old"`)
		}, "levers.json"},
		"no stage":      {"A", func(t *testing.T, x t04.Source) { x.Replace(t, "levers.json", `"stage": 0,`, "") }, "levers.stage"},
		"stage is null": {"A", func(t *testing.T, x t04.Source) { x.Replace(t, "levers.json", `"stage": 0,`, `"stage": null,`) }, "levers.stage"},
		"value without a name": {"A", func(t *testing.T, x t04.Source) {
			x.Replace(t, "levers.json", `"new": {`, `"": {`)
		}, "levers.spec"},
		"none for the model": {"A", older, ""},
	} {
		run := s.Add(t, name, c.from, c.edit)
		t.Run(name, func(t *testing.T) {
			id := t04.SHA([]byte(name))
			_, e := s.Propose(asked("model-"+id, run, turn("vcov", "cluster_app", "hc1")))
			if e == nil {
				t.Error("a model")
			}
			state, e := s.Levers(run)
			clean := asked("clean-"+id, run, branch.Change{Lever: "restore_record", Add: []string{"n0008"}})
			clean.Scope, clean.Selection = "record", s.selected(t, run, "n0008")
			_, refused := s.Propose(clean)
			_, numbers := estmodel.Open(s.Runs, run)
			if c.bad == "" {
				t04.Must(t, errors.Join(e, refused, numbers))
				if len(state.Current) != 1 {
					t.Fatal(state.Current)
				}
				s.restored(t, "old", run, "n0008")
				return
			}
			if !errors.Is(e, branch.ErrInvalid) || !errors.Is(refused, branch.ErrInvalid) || numbers == nil || !strings.Contains(numbers.Error(), c.bad) {
				t.Fatal(e, refused, numbers)
			}
			if why := map[string]string{"spelling": "缺少有效槓桿聲明", "no stage": "估計步驟不符"}[name]; why != "" {
				table, bad := contrast.Generate(s.Runs, s.Work, contrast.Request{Base: s.IDs["A"], Against: []string{run}})
				t04.Must(t, bad)
				if !slices.Contains(table.Rows[1].Reasons, why) {
					t.Fatal(table.Rows[1].Reasons)
				}
			}
		})
	}
}

// A preview that ended without its tables shows nothing that a model could be held to.
func TestModelGap(t *testing.T) {
	t.Parallel()
	s := &study{Suite: t04.New(t)}
	gap := func(t *testing.T, x t04.Source) {
		x.Replace(t, "levers.json", `"gap_exit": 3`, `"gap_exit": 2`)
		x.Replace(t, "levers.json", `"--preview"`, `"--misspelled-preview"`)
	}
	bases := map[string]string{"gap": s.Add(t, "gap", "A", gap), "nothing marked": s.Add(t, "nothing marked", "A", func(t *testing.T, x t04.Source) {
		gap(t, x)
		x.Script(t, `units[row["unit"]]["in_sample"] = 1`, `units[row["unit"]]["in_sample"] = 0`)
	})}
	var e error
	s.Dispatcher, e = branch.Open(s.Runs, s.Work)
	t04.Must(t, e)
	t.Cleanup(s.Close)
	previewed := func(t *testing.T, in branch.Input) (*branch.Preview, error) {
		t.Helper()
		p, e := s.Propose(in)
		t04.Must(t, e)
		v, e := s.Preview(p.ID)
		t04.Must(t, e)
		if v.Status != "gap" {
			t.Fatalf("%+v", v)
		}
		_, e = s.Authorize("tester", "", []branch.Item{{Proposal: p.ID, Version: 1}}, 1)
		return v, e
	}
	// bound is what a table says of a run that was made with a preview.
	bound := func(t *testing.T, v *branch.Preview) error {
		t.Helper()
		p, e := s.Proposal(v.Proposal)
		t04.Must(t, e)
		return contrast.BindPreview(s.Dispatcher, "run", p.ID, &baseline.Derivation{Mode: "run", Proposal: p.ID, ContentSHA256: p.ContentSHA256, BaseRun: p.Base.Run, BaseRunSHA256: p.Base.RunSHA256,
			Changes: p.Changes, Preview: baseline.PreviewBinding{Version: v.Version, SHA256: t04.SHA(t04.JSON(t, v))}})
	}
	for name, base := range bases {
		t.Run(name, func(t *testing.T) {
			v, e := previewed(t, asked("model", base, turn("spec", "old", "new")))
			if v.InScope || !errors.Is(e, branch.ErrStale) {
				t.Error(v.InScope, e)
			}
			// It does not help that a preview says it, as those of an earlier version do.
			v.InScope = true
			raw, dir := t04.JSON(t, v), filepath.Join(s.Work, "proposals", v.Proposal, "previews", "1")
			t04.Write(t, filepath.Join(dir, "preview.json"), raw)
			t04.Write(t, filepath.Join(dir, "complete"), []byte(t04.SHA(raw)))
			_, e = s.ReadPreview(v.Proposal, 1)
			t04.Must(t, e)
			if _, e = s.Authorize("tester", "", []branch.Item{{Proposal: v.Proposal, Version: 1}}, 1); !errors.Is(e, branch.ErrStale) {
				t.Error(e)
			}
			if e = bound(t, v); e == nil || !strings.Contains(e.Error(), "預覽無效") {
				t.Error(e)
			}
			// The cleaning is allowed to find out that something is missing.
			in := asked("clean", base, branch.Change{Lever: "restore_record", Add: []string{"n0008"}})
			in.Scope, in.Selection = "record", s.selected(t, base, "n0008")
			if v, e = previewed(t, in); e != nil || !v.InScope {
				t.Error(v.InScope, e)
			}
			t04.Must(t, bound(t, v))
		})
	}
}

// Until its job has ended, a run of a model can still turn out not to be what the preview
// showed. A table then says so and gives no number of it.
func TestModelUnverified(t *testing.T) {
	t.Parallel()
	const waiting = "派生運行尚未核驗，不給估計"
	s := &study{Suite: t04.New(t)}
	s.Load(t, "A", "B")
	s.Add(t, "drift", "A", func(t *testing.T, x t04.Source) {
		x.Script(t, `if app not in apps or not r["y"]`, `if not args.preview and args.sample == "common_lag" and key == "a02-2025-04" or app not in apps or not r["y"]`)
	})
	var e error
	s.Dispatcher, e = branch.Open(s.Runs, s.Work)
	t04.Must(t, e)
	t.Cleanup(s.Close)
	other := s.IDs["B"]
	// shows compares a run with a base. It gives its numbers unless there is a reason not to.
	shows := func(t *testing.T, work, base, run, why string) {
		t.Helper()
		table, e := contrast.Generate(s.Runs, work, contrast.Request{Base: base, Against: []string{run}, Trace: "n0008"})
		t04.Must(t, e)
		r := table.Rows[1]
		given := []bool{r.Estimate != nil, r.SE != nil, r.Interval != nil, r.Estimate15 != ""}
		for _, x := range r.Trace {
			if x.Node != "unit" && x.Node != "sample" { // the record has none
				given = append(given, x.After != "")
			}
		}
		if len(given) != 7 || slices.Contains(given, why != "") {
			t.Errorf("%v %+v", given, r)
		}
		for _, x := range []string{waiting, branch.ErrQuarantine.Error()} {
			if slices.Contains(r.Reasons, x) != (x == why) {
				t.Error(r.Reasons)
			}
		}
		if base != other && !slices.Contains(r.Reasons, "sample [original] → [common_lag]，請改用分步比較") {
			t.Error(r.Reasons)
		}
		if diff, e := contrast.Verify(s.Runs, work, t04.JSON(t, table)); e != nil || len(diff) != 0 {
			t.Error(diff, e)
		}
	}
	for _, name := range []string{"A", "drift", "cleaning"} {
		for _, stage := range []string{"published", "receipt"} {
			t.Run(name+" "+stage, func(t *testing.T) {
				id, base := name+"-"+stage, s.IDs[name]
				in := branch.Input{Base: branch.Base{Run: base}, Scope: "model", Changes: []branch.Change{turn("sample", "original", "common_lag")}}
				if name == "cleaning" {
					base = s.IDs["A"]
					in = branch.Input{Base: branch.Base{Run: base}, Scope: "record", Changes: []branch.Change{{Lever: "restore_record", Add: []string{"n0008"}}}, Selection: s.selected(t, base, "n0008")}
				}
				p, _ := s.proposed(t, id, in)
				a, e := s.Authorize("tester", "合成", []branch.Item{{Proposal: p.ID, Version: 1}}, 1)
				t04.Must(t, e)
				req, run := branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "run-" + id, RequestedBy: "tester"}, ""
				s.Configure = func(store *jobs.Store) {
					store.Fault = func(point string) error {
						if point != stage {
							return nil
						}
						run = s.published(t, req.RequestID)
						if name == "cleaning" {
							shows(t, s.Work, other, run, "")
							return errors.New("interrupted")
						}
						why := waiting
						if name == "drift" && stage == "receipt" {
							why = branch.ErrQuarantine.Error() // which comes before the receipt
						}
						shows(t, s.Work, base, run, why)
						shows(t, s.Work, other, run, why)
						// Another workspace knows nothing of the proposal. This one does, even if it cannot read it.
						shows(t, t.TempDir(), other, run, "")
						file := filepath.Join(s.Work, "proposals", p.ID, "proposal.json")
						raw := t04.Read(t, file)
						t04.Write(t, file, raw[1:])
						shows(t, s.Work, other, run, why)
						t04.Write(t, file, raw)
						return errors.New("interrupted")
					}
				}
				s.Dispatcher.Run(req)
				s.Configure = nil
				if run == "" {
					t.Fatal("not reached")
				}
				t04.Must(t, s.Jobs().Recover())
				x, e := s.Dispatcher.Run(req)
				t04.Must(t, e)
				why := ""
				if name == "drift" {
					why = branch.ErrQuarantine.Error()
				}
				if x.Run != run || (x.Reason == "preview_mismatch") != (why != "") {
					t.Fatalf("%+v", x)
				}
				if name != "cleaning" {
					shows(t, s.Work, base, run, why)
				}
				shows(t, s.Work, other, run, why)
			})
		}
	}
}

// published finds the run that a request made.
func (s *study) published(t *testing.T, request string) string {
	t.Helper()
	dirs, e := filepath.Glob(filepath.Join(s.Runs, "*", "run.json"))
	t04.Must(t, e)
	for _, file := range dirs {
		run := filepath.Base(filepath.Dir(file))
		if strings.HasPrefix(run, ".") {
			continue
		}
		v, e := estmodel.Archive(s.Runs, run)
		t04.Must(t, e)
		x := v.Record.Derivation
		v.Close()
		if x != nil && x.RequestID == request {
			return run
		}
	}
	t.Fatal("not published")
	return ""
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
