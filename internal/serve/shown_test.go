package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline/baselinetest"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

var ofP10 = refs.Study{ID: "p10-literature", Synthetic: true}

// ruled is a study in which a rule for one arrow can be written.
type ruled struct {
	*window
	runs, id string
	run      object
}

// put makes the run of the study appear, as the core would at the end of one.
func (r *ruled) put(from string) {
	must(r.T, os.CopyFS(r.runs, os.DirFS(from)))
	raw, e := os.ReadFile(filepath.Join(r.runs, r.id, "run.json"))
	must(r.T, e)
	r.run = object{"study": ofP10, "kind": "run", "id": r.id, "version": 0, "sha256": hashed(raw)}
}

func (r *ruled) send(path string, body object) object {
	r.Helper()
	r.n++
	return r.ask("POST", path, with(body, object{"study": ofP10, "request_id": fmt.Sprint("r-", r.n)}), 200, "")
}

// rule writes the draft and says how its rule stands to the results.
func (r *ruled) rule() string {
	r.Helper()
	nodes, measures := []object{}, []any{}
	for _, name := range []string{"speed", "resp"} {
		c := r.send("dictionary/constructs", object{"id": name, "name": name})["ref"]
		nodes = append(nodes, object{"id": name, "construct": c})
		m := r.send("dictionary/measures", object{"construct": c, "kind": "column", "column": object{"run": r.run, "file": "data/panel.csv", "column": name, "variable": ""}})["ref"]
		measures = append(measures, m)
	}
	model := r.send("models", object{"id": "m", "nodes": nodes, "edges": []object{{"id": "speed-resp", "from": "speed", "to": "resp", "expected": "+"}}})["ref"]
	r.send("experiments", object{"id": "x", "model": model, "edges": []string{"speed-resp"}, "measures": measures, "judgment_rule": object{"text": "快速组更高才算成立", "test": ""}})
	return r.timing()
}

func (r *ruled) timing() string {
	r.Helper()
	return list(r.T, r.get("experiments?study=p10-literature&synthetic=true"), "experiments")[0].(object)["timing"].(string)
}

func TestP10_Q5777_Seen(t *testing.T) {
	made := t.TempDir()
	line, code, e := baseline.Run("../../examples/p10-literature/full.manifest.json", made)
	must(t, e)
	if code != 0 {
		t.Fatal(line)
	}
	id := strings.Fields(line)[1]
	open := func(t *testing.T) *ruled {
		runs := t.TempDir()
		return &ruled{window: newWindow(t, runs), runs: runs, id: id}
	}
	begin := object{"kind": "question", "original": "回覆会影响录用吗？"}

	for name, path := range map[string]string{"tree": "tree", "coefficient": "runs/" + id + "/coefficient"} {
		t.Run(name, func(t *testing.T) {
			w := open(t)
			w.send("starts", begin)
			w.put(made)
			w.get(path)
			w.get(path)
			if got := w.rule(); got != "after" {
				t.Fatal(got)
			}
			log, e := (&session.Store{Workspace: w.work, Study: ofP10}).Events()
			must(t, e)
			if len(log) != 2 || log[0].Type != session.CoverageStarted || log[0].Shown.Older || log[1].Surface != name || log[1].Shown.Run != id {
				t.Fatalf("%+v", log)
			}
		})
	}
	t.Run("rule first", func(t *testing.T) {
		w := open(t)
		w.send("starts", begin)
		w.put(made)
		if got := w.rule(); got != "before" {
			t.Fatal(got)
		}
		w.get("tree")
		if got := w.timing(); got != "before" {
			t.Fatal("a later look changed the rule:", got)
		}
	})
	// Whoever had the run before the log began may have seen it.
	t.Run("older run", func(t *testing.T) {
		w := open(t)
		w.put(made)
		w.send("starts", begin)
		if got := w.rule(); got != "unknown" {
			t.Fatal(got)
		}
	})
	t.Run("doubtful run", func(t *testing.T) {
		w := open(t)
		must(t, os.MkdirAll(filepath.Join(w.runs, "broken"), 0700))
		w.send("starts", begin)
		w.put(made)
		if got := w.rule(); got != "unknown" {
			t.Fatal(got)
		}
	})
	t.Run("lost line", func(t *testing.T) {
		w := open(t)
		w.send("starts", begin)
		w.put(made)
		log, e := os.OpenFile(filepath.Join(w.work, "sessions", ofP10.Dir(), "activity.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
		must(t, e)
		_, e = log.WriteString(`{"seq":2,"type":"result_sh`)
		must(t, e)
		must(t, log.Close())
		if got := w.rule(); got != "unknown" {
			t.Fatal(got)
		}
	})
	// A delivery to an assistant has what it has, whatever its task was based on.
	estimate := func(w *ruled) figures {
		c, e := lineage.Open(filepath.Join(w.runs, id)).Coefficient()
		must(w.T, e)
		return figures{c.Estimate, c.SE, c.N}
	}
	for name, c := range map[string]struct {
		content func(figures) string
		want    string
	}{
		"a report": {func(f figures) string {
			return fmt.Sprintf(`["说明",{"coefficient":%s,"n":%d,"se":%s,"units":[]}]`, f.estimate, f.n, f.se)
		}, "after"},
		"inside a list": {func(f figures) string {
			return fmt.Sprintf(`["说明",[{"text":"","result":{"coefficient":%s,"n":%d,"se":%s}}]]`, f.estimate, f.n, f.se)
		}, "after"},
		"an answer":        {func(f figures) string { return fmt.Sprintf(`["说明",{"text":"系数约为 %s。"}]`, rounded(f)) }, "after"},
		"three digits":     {func(f figures) string { return fmt.Sprintf(`["说明",{"text":"系数为 %s。"}]`, digits(f, 'f', 3)) }, "after"},
		"powers of ten":    {func(f figures) string { return fmt.Sprintf(`["说明",{"text":"系数为 %s。"}]`, digits(f, 'e', 2)) }, "after"},
		"two digits":       {func(f figures) string { return fmt.Sprintf(`["说明",{"text":"系数为 %s。"}]`, digits(f, 'e', 1)) }, "before"},
		"no estimate":      {func(figures) string { return `["只有说明",{"units":["01"],"n":34}]` }, "before"},
		"another estimate": {func(figures) string { return `["说明",{"text":"系数约为 0.7771。"}]` }, "before"},
	} {
		t.Run("delivery with "+name, func(t *testing.T) {
			w := open(t)
			w.send("starts", begin)
			w.put(made)
			delivered(t, w.work, "e-1", ofP10.ID, c.content(estimate(w)))
			got := w.get("egress/e-1")
			if got["content"] != c.content(estimate(w)) {
				t.Fatal(got)
			}
			w.get("egress/e-1")
			if got := w.rule(); got != c.want {
				t.Fatal(got)
			}
		})
	}
	t.Run("delivery that is not shown", func(t *testing.T) {
		w := open(t)
		w.send("starts", begin)
		w.put(made)
		delivered(t, w.work, "e-1", ofP10.ID, `[{"coefficient":0.5,"n":9,"se":0.1}]`)
		if got := w.ask("GET", "egress/e-1", nil, 503, "unrecorded"); strings.Contains(string(raw(t, got)), "coefficient") {
			t.Fatal(got)
		}
		if got := w.rule(); got != "before" {
			t.Fatal(got)
		}
	})

	// A line is missing. What is left cannot show that a rule came first, but it can
	// show that it did not.
	for name, c := range map[string]struct{ kind, want string }{"nothing seen": {"gap", "unknown"}, "seen": {"shown", "after"}} {
		t.Run("missing line, "+name, func(t *testing.T) {
			w := open(t)
			w.send("starts", begin)
			w.put(made)
			w.get("tree")
			file := filepath.Join(w.work, "sessions", ofP10.Dir(), "activity.jsonl")
			whole, e := os.ReadFile(file)
			must(t, e)
			lines := strings.SplitAfter(string(whole), "\n")
			if len(lines) != 3 {
				t.Fatal(lines)
			}
			third := strings.Replace(lines[1], `"seq":2`, `"seq":3`, 1)
			if c.kind == "gap" {
				third = strings.Replace(lines[0], `"seq":1`, `"seq":3`, 1)
				third = strings.Replace(third, `"request_id":"`, `"request_id":"x`, 1)
			}
			must(t, os.WriteFile(file, []byte(lines[0]+third), 0600))
			w.a.desk.bench.Shown = OpenShownLog(w.runs, w.work)
			w.a.desk.bench.Models.Activity = w.a.desk.bench.Shown
			if got := w.rule(); got != c.want {
				t.Error(got)
			}
			seen := list(t, w.get("experiments?study=p10-literature&synthetic=true"), "experiments")[0].(object)["experiment"].(object)["judgment_rule"].(object)["seen"].(object)
			if seen["state"] != "gap" || seen["to_seq"] != 3.0 || (len(list(t, seen, "runs")) == 1) != (c.kind == "shown") {
				t.Error(seen)
			}
			// The log itself is no less strict: no estimate is shown that it cannot take.
			w.ask("GET", "tree", nil, 503, "unrecorded")
			if _, e := (&session.Store{Workspace: w.work, Study: ofP10}).Events(); !errors.Is(e, session.ErrDamaged) {
				t.Error(e)
			}
			if after, e := os.ReadFile(file); e != nil || string(after) != lines[0]+third {
				t.Error("somebody wrote to a damaged log", e)
			}
		})
	}
}

// rounded is how anybody would write an estimate in a sentence.
func rounded(f figures) string { return digits(f, 'f', 4) }

func digits(f figures, form byte, n int) string {
	x, _ := strconv.ParseFloat(f.estimate, 64)
	return strconv.FormatFloat(x, form, n, 64)
}

// surfaces are the places where results of a study were shown.
func (w *window) surfaces(study refs.Study) []string {
	w.Helper()
	log, e := (&session.Store{Workspace: w.work, Study: study}).Events()
	must(w.T, e)
	out := []string{}
	for _, x := range log {
		if x.Type == session.ResultShown {
			out = append(out, x.Surface)
		}
	}
	return out
}

// A digest has digits that mean nothing.
func TestDigestsAreNoResults(t *testing.T) {
	_, words, e := estimates([]byte(`{"sha256":"`+strings.Repeat("0", 58)+`1235e0","text":"1235","at":"2026-10-01T12:01:00.1235Z"}`), false)
	must(t, e)
	if got := strings.Join(words, " "); strings.Contains(got, "1235e0") || strings.Contains(got, "T12") || !strings.Contains(got, "1235") {
		t.Fatal(got)
	}
}

// Both ways to write a number are rounded alike, to the digits that are there.
func TestNumbersInText(t *testing.T) {
	small, large, minus := figures{estimate: "0.31969696969697"}, figures{estimate: "1234.5678"}, figures{estimate: "-4.5e-4"}
	for text, want := range map[string]*figures{
		"0.320": &small, "0.3197": &small, "3.20e-01": &small, "3.20E-1": &small, ".320": &small, "32.0e-2": &small, "320e-3": &small, "0.0320e1": &small, "31.970e-2": &small,
		"3.20×10^-1": &small, "3.20 × 10⁻¹": &small, "3.20 x 10^{-1}": &small, `3.20\times 10^{-1}`: &small, "0.31969696969697": &small, "(0.320)": &small, `3.20\cdot10^{-1}`: &small, "3.20·10⁻¹": &small, "32.0%": &small, "31.97％": &small, `约 32.0\%`: &small, "β=-0.320，": &small, "v0.320": &small,
		"0.319": nil, "0.321": nil, "3.19e-01": nil, "3.21e-01": nil, "3.20e-02": nil, "3.20e01": nil, "3.20": nil, "0.32": nil, "3.2e-01": nil, "32%": nil, "32.0": nil, "3.20%": nil, "32e-2": nil, "000.32": nil, "0.3190": nil,
		"1.23e3": &large, "1.235e+03": &large, "1235": &large, "1234.6": &large, "1234.57": &large, "共 1235": &large, "1,235": &large, "1,234.6": &large, "123,457%": &large, "1,234.6e0": &large, "系数是-1235": &large, "1235。": &large,
		"1234": nil, "1,2351": nil, "12,35": nil, "12e2": nil, "run-1235": nil, "a1235f": nil, "1235-01": nil, "1235e999999999": nil,
		"-0.000450": &minus, "0.000450": &minus, "-4.50e-4": &minus, "-4.50e-04": &minus, "0.00045": nil,
		"": nil, "e-1": nil, ".": nil,
	} {
		for _, f := range []*figures{&small, &large, &minus} {
			if got := f.saidIn(numbers(text)); got != (f == want) {
				t.Errorf("%q says %s: %v", text, f.estimate, got)
			}
		}
	}
}

func delivered(t *testing.T, work, id, study, content string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Join(work, "egress", id), 0700))
	saveJSON(t, filepath.Join(work, "egress", id+".json"), object{"id": id, "study": study})
	must(t, os.WriteFile(filepath.Join(work, "egress", id, "content.json"), []byte(content), 0600))
}

// If nobody can write down that an estimate was shown, it is not shown.
func TestNothingShownUnrecorded(t *testing.T) {
	runs, id := fixture(t)
	for name, spoil := range map[string]func(string){
		"damaged log":   func(dir string) { must(t, os.WriteFile(filepath.Join(dir, "activity.jsonl"), []byte("{}\n"), 0600)) },
		"no log at all": func(dir string) { must(t, os.Mkdir(filepath.Join(dir, "activity.jsonl"), 0700)) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWindow(t, runs)
			log := filepath.Join(w.work, "sessions", v86.Dir())
			must(t, os.MkdirAll(log, 0700))
			spoil(log)
			estimate := unpack[map[string]any](t, call(setup(t, runs, t.TempDir()), "GET", "/v1/runs/"+id+"/coefficient", nil).Body.Bytes())["estimate"].(string)
			table := raw(t, object{"base": id, "against": []string{id}, "ref": "", "focus": "", "sweep": "", "grid": []string{}, "trace": ""})
			for _, x := range [][2]string{{"GET", "tree"}, {"GET", "runs/" + id + "/coefficient"}, {"POST", "contrast"}} {
				var body []byte
				if x[0] == "POST" {
					body = table
				}
				got := call(w.a, x[0], "/v1/"+x[1], body)
				if got.Code != 503 || strings.Contains(got.Body.String(), estimate) || !strings.Contains(got.Body.String(), errUnrecorded.Error()) {
					t.Errorf("%s: %d %.300s", x[1], got.Code, got.Body.String())
				}
			}
			c, e := lineage.Open(filepath.Join(runs, id)).Coefficient()
			must(t, e)
			delivered(t, w.work, "e-1", "v86", fmt.Sprintf(`[{"coefficient":%s,"n":%d,"se":%s}]`, c.Estimate, c.N, c.SE))
			delivered(t, w.work, "e-2", "v86", `["说明"]`)
			if got := w.ask("GET", "egress/e-1", nil, 503, "unrecorded"); strings.Contains(string(raw(t, got)), c.Estimate) {
				t.Error(got)
			}
			// What has no estimate is still there.
			w.get("egress/e-2")
			w.get("runs/" + id + "/maps")
			w.get("starts")
		})
	}
	w := newWindow(t, runs)
	w.get("tree")
	if got := call(w.a, "POST", "/v1/contrast", raw(t, object{"base": id, "against": []string{id}, "ref": "", "focus": "", "sweep": "", "grid": []string{}, "trace": ""})); got.Code != 200 {
		t.Fatal(got.Code, got.Body.String())
	}
	log, e := (&session.Store{Workspace: w.work, Study: v86}).Events()
	must(t, e)
	surfaces := []string{}
	for _, x := range log {
		surfaces = append(surfaces, x.Surface)
	}
	if !slices.Equal(surfaces, []string{"", "tree", "contrast"}) || !log[0].Shown.Older {
		t.Fatal(surfaces)
	}
	// A run that nobody proposed for a model has the map that it declared.
	if got := w.get("runs/" + id + "/maps"); got["bound_theory"] != nil {
		t.Fatal(got)
	}
	at := contextFor(id)
	w.ask("POST", "locate", object{"context": at, "to": "flow", "theory": "declared"}, 200, "")
	w.ask("POST", "locate", object{"context": at, "to": "flow", "theory": "bound"}, 404, "not_found")
	w.ask("POST", "locate", object{"context": at, "to": "flow", "theory": "drawn"}, 400, "bad_request")
}

// A synthetic study and a real one of the same name have nothing in common: each has
// a log of its own.
func TestShownStudiesApart(t *testing.T) {
	runs, id := fixture(t)
	l := OpenShownLog(runs, t.TempDir())
	x, e := l.Archived(id)
	must(t, e)
	must(t, l.Note("tree", x))
	must(t, l.Note("tree", x))
	real := refs.Study{ID: x.Study.ID}
	must(t, l.Cover(real))
	for study, want := range map[refs.Study]string{x.Study: "[coverage_started result_shown]", real: "[coverage_started]"} {
		log, whole, e := l.Events(study)
		must(t, e)
		kinds := []string{}
		for _, one := range log {
			kinds = append(kinds, one.Kind)
			if one.Kind == session.CoverageStarted && one.Older != study.Synthetic {
				t.Error("the runs of the other study count:", study)
			}
		}
		if !whole || fmt.Sprint(kinds) != want {
			t.Errorf("%+v: %v", study, kinds)
		}
	}
	for _, bad := range []string{"./" + id, "none", ""} {
		if _, e := l.Archived(bad); !errors.Is(e, lineage.ErrNotFound) {
			t.Error(bad, e)
		}
	}
}

// A real study and a synthetic one with its id can have the same result. What quotes
// it for one of them was not seen for the other. Where an earlier record does not say
// which one it is about, it may have been for either, so both have it.
func TestShownForOneOfTwins(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	twin, _ := baselinetest.Twin(t, l.runs)
	c, e := lineage.Open(l.runs + "/" + l.base).Coefficient()
	must(t, e)
	quote := "效应是 " + c.Estimate
	files := func(work string, kind string) {
		must(t, os.MkdirAll(work+"/tasks/x", 0700))
		must(t, os.WriteFile(work+"/tasks/x/task.json", []byte(`{"id":"x",`+kind+`"study":"t01"}`), 0600))
		must(t, os.MkdirAll(work+"/egress/e", 0700))
		must(t, os.WriteFile(work+"/egress/e.json", []byte(`{"id":"e",`+kind+`"study":"t01"}`), 0600))
		must(t, os.WriteFile(work+"/egress/e/content.json", []byte(fmt.Sprintf(`[{"coefficient":%s,"n":%d,"se":%s}]`, c.Estimate, c.N, c.SE)), 0600))
		must(t, os.MkdirAll(work+"/ideas", 0700))
		must(t, os.WriteFile(work+"/ideas/idea-1.json", []byte(`{"id":"idea-1","text":"`+quote+`","target":{`+kind+`"study":"t01"}}`), 0600))
		must(t, os.MkdirAll(work+"/search-egress", 0700))
		must(t, os.WriteFile(work+"/search-egress/search-1.json", []byte(`{"id":"search-1",`+kind+`"study":"t01","query":"`+quote+`"}`), 0600))
	}
	says := func(*visit) (any, error) { return quote, nil }
	answer := func(c *visit, path, query, body string) (any, error) {
		c.path, c.id, c.body = path, "x", []byte(body)
		c.r = httptest.NewRequest("GET", "/v1/"+path+query, nil)
		return route{run: says}.answer(c)
	}
	for kind, x := range map[jobs.StudyKind]struct{ field, whole string }{
		jobs.Synthetic: {`"synthetic":true,`, `{"id":"t01","synthetic":true}`}, jobs.Real: {`"synthetic":false,`, `{"id":"t01","synthetic":false}`}, jobs.Unsaid: {},
	} {
		surfaces := map[string]func(*visit) (any, error){
			"a task": func(c *visit) (any, error) { return answer(c, "tasks/x/stop", "", "") },
			"tasks": func(c *visit) (any, error) {
				return nil, c.told(&taskView{Task: jobs.Task{ID: "x", Study: "t01", Synthetic: kind, Goal: quote}})
			},
			"jobs": func(c *visit) (any, error) {
				return c.views([]*jobs.Job{{Binding: jobs.Binding{TaskID: "x"}, Note: quote}})
			},
			"ideas": func(c *visit) (any, error) {
				c.r = httptest.NewRequest("GET", "/v1/ideas", nil)
				return c.ideas()
			},
			"a delivery": func(c *visit) (any, error) { c.id = "e"; return c.sent() },
			"a search":   func(c *visit) (any, error) { c.id = "search-1"; return c.sent() },
		}
		if kind != jobs.Unsaid { // nobody lets such a request in
			surfaces["a query"] = func(c *visit) (any, error) {
				return answer(c, "x", fmt.Sprint("?study=t01&synthetic=", kind == jobs.Synthetic), "")
			}
			surfaces["a request"] = func(c *visit) (any, error) { return answer(c, "x", "", `{"study":`+x.whole+`}`) }
			surfaces["a request with the id"] = func(c *visit) (any, error) { return answer(c, "x", "", `{`+x.field+`"study":"t01"}`) }
			surfaces["an adoption"] = func(c *visit) (any, error) {
				return nil, c.bench.Shown.Quoted("", &branch.Adoption{Study: "t01", Synthetic: kind == jobs.Synthetic, Reason: quote})
			}
			surfaces["a proposal"] = func(c *visit) (any, error) {
				p := branch.Proposal{Reason: quote}
				if p.Base.Run = twin; kind == jobs.Synthetic {
					p.Base.Run = l.base
				}
				return nil, c.bench.Shown.Quoted("", &p)
			}
		}
		for name, look := range surfaces {
			work := t.TempDir()
			files(work, x.field)
			root, e := os.OpenRoot(work)
			must(t, e)
			v := &visit{desk: &desk{bench: &Bench{Shown: OpenShownLog(l.runs, work)}, s: &jobs.Store{Root: root}, work: root}}
			if _, e = look(v); e != nil {
				t.Fatal(name, x.field, e)
			}
			root.Close()
			for study, run := range map[refs.Study]string{{ID: "t01", Synthetic: true}: l.base, {ID: "t01"}: twin} {
				log, e := (&session.Store{Workspace: work, Study: study}).Events()
				must(t, e)
				seen := slices.ContainsFunc(log, func(x session.Event) bool { return x.Type == session.ResultShown && x.Shown.Run == run })
				if want := kind == jobs.Unsaid || kind == jobs.KindOf(study.Synthetic); seen != want {
					t.Errorf("%s (%s) for %s: seen %v", name, x.field, study.Dir(), seen)
				}
			}
		}
	}
}

// The log holds the events of all tasks. What one of them quotes was seen for the study
// of its own task, however the log is read.
func TestEventsShownForOneOfTwins(t *testing.T) {
	t.Parallel()
	runs := t.TempDir()
	archive, e := labArchive()
	must(t, e)
	must(t, os.CopyFS(runs, os.DirFS(archive[0])))
	base := archive[1]
	twin, _ := baselinetest.Twin(t, runs)
	c, e := lineage.Open(filepath.Join(runs, base)).Coefficient()
	must(t, e)
	v, e := baseline.OpenVerified(filepath.Join(runs, twin))
	must(t, e)
	sha := v.RunSHA256()
	v.Close()
	const practice, real = "t01@synthetic", "t01@real"
	task := func(id string, kind jobs.StudyKind, says string) jobs.Task {
		return jobs.Task{ID: id, Study: "t01", Synthetic: kind, Goal: says}
	}
	quote := "效应是 " + c.Estimate
	for name, x := range map[string]struct {
		tasks []jobs.Task
		based string // the digest that the first task keeps of its base run
		want  []string
		late  bool // the log has the tasks, and there are no files of them yet
	}{
		"one":                          {[]jobs.Task{task("a", jobs.Synthetic, quote)}, "", []string{practice}, false},
		"the other quotes no result":   {[]jobs.Task{task("a", jobs.Real, quote), task("b", jobs.Synthetic, "核對"), task("c", jobs.Unsaid, "核對")}, "", []string{real}, false},
		"both":                         {[]jobs.Task{task("a", jobs.Real, quote), task("b", jobs.Synthetic, quote)}, "", []string{real, practice}, false},
		"nobody knows whose":           {[]jobs.Task{task("a", jobs.Unsaid, quote), task("b", jobs.Synthetic, "核對")}, "", []string{real, practice}, false},
		"its base run tells":           {[]jobs.Task{task("a", jobs.Unsaid, quote)}, sha, []string{real}, false},
		"no file yet":                  {[]jobs.Task{task("a", jobs.Real, quote), task("b", jobs.Synthetic, "核對")}, "", []string{real}, true},
		"its base run is not the same": {[]jobs.Task{task("a", jobs.Unsaid, quote)}, strings.Repeat("0", 64), []string{real, practice}, false},
	} {
		for _, path := range [][]string{{"events"}, {"events", "stream"}} {
			work := t.TempDir()
			root, e := os.OpenRoot(work)
			must(t, e)
			d := &desk{bench: &Bench{Shown: OpenShownLog(runs, work)}, s: &jobs.Store{Root: root}, work: root, runs: runs, ending: t.Context()}
			for _, of := range x.tasks {
				// As they were stored before the kind was recorded.
				must(t, d.s.Locked(func() error {
					e := d.s.Emit("task", of.ID, "", of)
					if !x.late {
						e = errors.Join(e, d.s.SaveLocked("tasks/"+of.ID+"/task.json", of))
					}
					return e
				}))
			}
			if x.late { // another event of it is all that a reader who goes on gets
				must(t, d.s.Locked(func() error { return d.s.Emit("note", "a", "", quote) }))
			}
			if x.based != "" {
				raw, _ := json.Marshal(map[string]string{"task_id": "a", "base_run": twin, "base_run_sha256": x.based})
				must(t, os.WriteFile(work+"/tasks/a/agent.json", raw, 0600))
			}
			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			w := httptest.NewRecorder()
			after := "0"
			if x.late {
				after = fmt.Sprint(len(x.tasks))
			}
			if !d.serve(w, httptest.NewRequest("GET", "/v1/"+strings.Join(path, "/")+"?after="+after, nil).WithContext(ctx), path, nil) || strings.Count(w.Body.String(), c.Estimate) == 0 {
				t.Fatal(name, path, w.Code, w.Body)
			}
			cancel()
			root.Close()
			for study, run := range map[refs.Study]string{{ID: "t01", Synthetic: true}: base, {ID: "t01"}: twin} {
				log, e := (&session.Store{Workspace: work, Study: study}).Events()
				must(t, e)
				seen := slices.ContainsFunc(log, func(x session.Event) bool { return x.Type == session.ResultShown && x.Shown.Run == run })
				if seen != slices.Contains(x.want, study.Dir()) {
					t.Errorf("%s, %v: seen for %s: %v", name, path, study.Dir(), seen)
				}
			}
		}
	}
}
