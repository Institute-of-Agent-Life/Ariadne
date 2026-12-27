package origins

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/access"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/measure"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// A run lists every file of its archive once. Only what the researcher wrote for it
// counts as theirs, and data that is registered as support does not.
func TestS01_R18_08_RunFiles(t *testing.T) {
	t.Parallel()
	l := open(t)
	id := l.run(append(slices.Clone(usual), part{"in.csv", "input", mayA}, part{"notes.json", "support", `["合成一"]`})...)
	must(t, os.WriteFile(filepath.Join(l.Runs, id, "comparison.json"), []byte("{}\n"), 0600))
	x := l.of(id)
	raw, err := os.ReadFile(filepath.Join(l.Runs, id, "run.json"))
	must(t, err)
	if x.ID != id || x.SHA256 != sum(string(raw)) || x.Study == nil || *x.Study != t01 || x.Base != "" || len(x.Measured) != 0 {
		t.Errorf("%+v", x)
	}
	listed := []string{"run.json"}
	for _, f := range slices.Concat(x.Inputs, x.Outputs) {
		listed = append(listed, f.Path)
		text, err := os.ReadFile(filepath.Join(l.Runs, id, f.Path))
		must(t, err)
		if f.SHA256 != sum(string(text)) || f.Of == nil {
			t.Errorf("%+v", f)
		}
	}
	there := []string{}
	must(t, filepath.WalkDir(filepath.Join(l.Runs, id), func(name string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !bytes.HasPrefix([]byte(d.Name()), []byte("._")) {
			rel, _ := filepath.Rel(filepath.Join(l.Runs, id), name)
			there = append(there, rel)
		}
		return err
	}))
	same(t, "files", listed, there)
	theirs, given := []string{}, []string{}
	for _, f := range x.Inputs {
		if given = append(given, f.Path); f.Script {
			theirs = append(theirs, f.Path)
		}
	}
	same(t, "written by the researcher", theirs, []string{"manifest.json", "evidence/files/calc.sh", "evidence/files/base.lineage.json", "evidence/files/levers.json"})
	same(t, "inputs", given, append(theirs, "evidence/files/in.csv", "evidence/files/notes.json", "evidence/reference/old.txt"))
	got, err := l.Contents(refs.Ref{Study: t01, Kind: "run", ID: id})
	must(t, err)
	for text, want := range map[string]bool{"made\n": true, "{}\n": true, "ready\n": false, mayA: false} {
		if slices.Contains(got, sum(text)) != want {
			t.Errorf("%q: %v", text, !want)
		}
	}
}

// Without one clear declaration no study is known, and then a run is compared with
// what is over in all of them.
func TestS01_R18_08_RunStudy(t *testing.T) {
	t.Parallel()
	l := open(t)
	script := usual[0]
	for name, files := range map[string][]part{
		"none":         {script},
		"two":          {script, usual[1], {"b.lineage.json", "support", declares}},
		"broken":       {script, {"base.lineage.json", "support", "{"}},
		"another form": {script, {"base.lineage.json", "support", `{"schema":"x","study":{"id":"t01"},"synthetic":true}`}},
		"neither":      {script, {"base.lineage.json", "support", `{"schema":"ariadne.lineage/v1","study":{"id":"t01"},"synthetic":"no"}`}},
		"told twice":   {script, {"base.lineage.json", "support", `{"schema":"ariadne.lineage/v1","study":{"id":"t01"},"study":{"id":"t02"},"synthetic":true}`}},
		"no name":      {script, {"base.lineage.json", "support", `{"schema":"ariadne.lineage/v1","study":{"id":"../t01"},"synthetic":true}`}},
		"as an input":  {script, {"base.lineage.json", "input", declares}},
	} {
		if x := l.of(l.run(files...)); x.Study != nil {
			t.Errorf("%s: %v", name, *x.Study)
		}
	}
	// A declaration of the real study in a synthetic run is not none, whatever a note
	// says beside it.
	id := l.run(script, part{"base.lineage.json", "support", strings.Replace(declares, "true", "false", 1)})
	_, err := l.Run(id)
	is(t, "not synthetic", err, access.ErrStudy)
	_, err = l.permits().Study(id)
	if is(t, "its study", err, access.ErrStudy); errors.Is(err, access.ErrUnknown) {
		t.Error("it is known what is wrong", err)
	}
	is(t, "a use", l.over(l.enter(t01, "2025-05-03", mayA).batch).Check(nil, access.Derived, access.Target{Run: id}), access.ErrStudy)
}

// What cannot be believed is an error, and never a run that rests on nothing.
func TestS01_R18_08_RunDamaged(t *testing.T) {
	t.Parallel()
	l := open(t)
	id := l.run(usual...)
	_, err := l.Run("../" + id)
	is(t, "no id", err, refs.ErrInvalid)
	_, err = l.Run("none")
	is(t, "no run", err, os.ErrNotExist)
	for name, change := range map[string]func([]byte) []byte{
		id + "/run.json":                         func(b []byte) []byte { return append(b, '\n') },
		id + "/manifest.json":                    func(b []byte) []byte { return append(b, '\n') },
		id + "/evidence/files/base.lineage.json": func(b []byte) []byte { return append(b, '\n') },
		"RECEIPTS.jsonl":                         func([]byte) []byte { return nil },
	} {
		file := filepath.Join(l.Runs, name)
		old, err := os.ReadFile(file)
		must(t, err)
		must(t, os.Remove(file))
		must(t, os.WriteFile(file, change(old), 0600))
		if _, err = l.Run(id); err == nil {
			t.Errorf("%s was changed", name)
		}
		must(t, os.WriteFile(file, old, 0600))
	}
	l.of(id)
	l.rewrite(id, func(r *baseline.Record) { r.ManifestSHA256 = sum("x") })
	if _, err = l.Run(id); err == nil {
		t.Error("it names another manifest")
	}
}

// What was added to a run later counts as well, and an acceptance has to be the one
// that its receipt names.
func TestS01_R18_08_RunBeside(t *testing.T) {
	t.Parallel()
	l := open(t)
	id := l.run(usual...)
	name := filepath.Join(l.Runs, id, "acceptance.json")
	must(t, os.WriteFile(name, []byte("{}\n"), 0600))
	line, err := json.Marshal(map[string]string{"type": "accepted", "run_id": id, "acceptance_sha256": sum("{}\n")})
	must(t, err)
	f, err := os.OpenFile(filepath.Join(l.Runs, "RECEIPTS.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	must(t, err)
	_, err = f.Write(append(line, '\n'))
	must(t, errors.Join(err, f.Close()))
	if !slices.ContainsFunc(l.of(id).Outputs, func(f access.Input) bool { return f.Path == "acceptance.json" && f.SHA256 == sum("{}\n") }) {
		t.Error("not listed")
	}
	must(t, os.WriteFile(name, []byte("[]\n"), 0600))
	if _, err = l.Run(id); err == nil {
		t.Error("another acceptance")
	}
	must(t, os.Remove(name))
	if _, err = l.Run(id); err == nil {
		t.Error("the acceptance is lost")
	}
}

func TestS01_R18_08_RunSimulated(t *testing.T) {
	t.Parallel()
	l := open(t)
	id := l.run(usual...)
	l.rewrite(id, func(r *baseline.Record) { r.Simulated = &baseline.Simulation{Scenario: "合成", Rep: 1} })
	_, err := l.Run(id)
	is(t, "a simulation", err, baseline.ErrSimulated)
}

// No file can be listed with two contents, because only one of them would count.
func TestS01_R18_08_RunInventory(t *testing.T) {
	t.Parallel()
	l := open(t)
	id := l.run(append(slices.Clone(usual), part{"in.csv", "input", mayA})...)
	l.rewrite(id, func(r *baseline.Record) {
		r.Inventory = append(r.Inventory, baseline.Entry{Path: "evidence/files/in.csv", SHA256: sum(mayB)})
	})
	if x, err := l.Run(id); err == nil {
		t.Error(x.Inputs)
	}
}

// The record of a run says the same after files of it were erased.
func TestS01_R18_08_RunErased(t *testing.T) {
	t.Parallel()
	l := open(t)
	id := l.run(append(slices.Clone(usual), part{"in.csv", "input", mayA})...)
	must(t, os.WriteFile(filepath.Join(l.Runs, id, "comparison.json"), []byte("{}\n"), 0600))
	ref := refs.Ref{Study: t01, Kind: "run", ID: id}
	made := l.of(id)
	before, err := l.Contents(ref)
	must(t, err)
	must(t, os.Remove(filepath.Join(l.Runs, id, "evidence/files/in.csv")))
	same(t, "one input is gone", l.of(id).Inputs, made.Inputs)
	// Nobody erased it. The record is whole, and tells what the run rests on.
	l.Erased = func(string) (access.Finding, error) { return access.Finding{State: access.Damaged}, nil }
	same(t, "one input is lost", l.of(id).Inputs, made.Inputs)
	l.Erased = nil
	must(t, os.Remove(filepath.Join(l.Runs, id, "comparison.json")))
	must(t, os.Remove(filepath.Join(l.Runs, id, "run.json")))
	if _, err = l.Contents(ref); err == nil {
		t.Error("nobody knows that it was erased")
	}
	found := access.Finding{State: access.Gap, Erasure: &access.Erasure{Run: id, Made: made}}
	l.Erased = func(string) (access.Finding, error) { return found, nil }
	after, err := l.Contents(ref)
	must(t, err)
	same(t, "outputs", after, before)
	same(t, "inputs", l.of(id).Inputs, made.Inputs)
	l.Erased = func(string) (access.Finding, error) { return found, errors.New("合成失败") }
	if _, err = l.Run(id); err == nil {
		t.Error("the record of the erasure cannot be read")
	}
	found.State = access.Damaged
	l.Erased = func(string) (access.Finding, error) { return found, nil }
	if _, err = l.Run(id); err == nil {
		t.Error("something else is wrong with it")
	}
}

func measurement(study refs.Study) refs.Ref {
	return refs.Ref{Study: study, Kind: "measurement", ID: "m1", Version: 1, SHA256: sum("m1")}
}

// told answers for measurements that nobody has made. Each gave out one table.
type told struct {
	Measures
	sets func(refs.Ref) ([]refs.Ref, error)
	gave map[refs.Ref]string
}

func (x told) Tables(study refs.Study) ([]measure.Table, error) {
	out, err := x.Measures.Tables(study)
	for of, text := range x.gave {
		if of.Study == study {
			out = append(out, measure.Table{SHA256: sum(text), Of: of, As: measure.CSV})
		}
	}
	return out, err
}

func (x told) Datasets(of refs.Ref) ([]refs.Ref, error) { return x.sets(of) }

func beside(ref refs.Ref, table string) string {
	b, err := json.Marshal(sidecar{ref.Study, ref, sum(table)})
	if err != nil {
		panic(err)
	}
	return string(b)
}

// A table that was measured rests on the batches that it was measured from. Its name
// and its place say nothing.
func TestS01_R18_08_RunMeasured(t *testing.T) {
	t.Parallel()
	l := open(t)
	d := l.dataset(t01, nil, l.enter(t01, "2025-05-03", mayA, mayB))
	want, err := l.Under(access.Target{Dataset: &d})
	must(t, err)
	table, ref := "unit,value\nu1,1\n", measurement(t01)
	with := func(more ...part) string { return l.run(append(slices.Clone(usual), more...)...) }
	id := with(part{"data/any.csv", "input", table}, part{"data/Measurement.json", "input", beside(ref, table)}, part{"data/rest.csv", "input", "unit\nu2\n"})
	l.Measures = nil
	_, err = l.Run(id)
	is(t, "nobody can follow it", err, refs.ErrKind)
	_, err = l.Run(with(part{"data/rest.csv", "input", "unit\nu2\n"}))
	is(t, "nobody can tell whether it is a table", err, refs.ErrKind)
	asked, gave := map[refs.Ref]bool{}, map[refs.Ref]string{ref: table, measurement(other): table}
	l.Measures = told{l.m, func(r refs.Ref) ([]refs.Ref, error) { asked[r] = true; return []refs.Ref{d}, nil }, gave}
	x := l.of(id)
	if len(asked) != 1 || !asked[ref] {
		t.Error("asked", asked)
	}
	same(t, "study", x.Measured, []refs.Study{t01})
	same(t, "the table", input(x, "data/any.csv").Of, append(held(t01, table), want...))
	same(t, "what is beside it", input(x, "data/Measurement.json").Of, append(held(t01, beside(ref, table)), want...))
	same(t, "another table", input(x, "data/rest.csv").Of, nil)
	if x = l.of(with(part{"measurement.json", "input", beside(measurement(other), table)})); !slices.Equal(x.Measured, []refs.Study{other}) {
		t.Errorf("of another study: %v", x.Measured)
	}
	mixed := beside(ref, table)
	mixed = mixed[:len(`{"study":{"id":"t0`)] + "2" + mixed[len(`{"study":{"id":"t01`):]
	for name, text := range map[string]string{"broken": "{", "more": `{"x":1}`, "of two studies": mixed} {
		if _, err = l.Run(with(part{"measurement.json", "input", text})); err == nil {
			t.Errorf("%s: %s", name, text)
		}
	}
	l.Measures = told{l.m, func(refs.Ref) ([]refs.Ref, error) { return nil, nil }, gave}
	_, err = l.Run(id)
	is(t, "made from nothing", err, refs.ErrNotFound)
	l.Measures = told{l.m, func(refs.Ref) ([]refs.Ref, error) { return nil, refs.ErrDamaged }, gave}
	_, err = l.Run(id)
	is(t, "lost", err, refs.ErrDamaged)
}

// propose stores the proposal of a derived run, which is where the origin of what was
// replaced is on record.
func (l *lab) propose(base, request string, replace ...branch.Replace) *branch.Proposal {
	l.t.Helper()
	p := &branch.Proposal{Schema: "ariadne.proposal/v1", ID: "prop-" + sum(base + "\n" + request)[:32]}
	p.RequestID, p.Scope, p.Replace = request, "inputs", replace
	p.Base.Run, p.Base.RunSHA256 = base, l.sealed(base)
	p.Changes = []branch.Change{{Lever: "inputs", Old: "a", New: "b"}}
	if slices.ContainsFunc(replace, func(r branch.Replace) bool { return r.Role == "script" }) {
		p.Code = &branch.Code{ID: "cc-1", SHA256: sum("cc-1"), Impact: branch.Impact{Scope: "inputs", Keys: []string{}}}
	}
	l.store(p)
	return p
}

// store writes a proposal under the digest of its content.
func (l *lab) store(p *branch.Proposal) {
	l.t.Helper()
	p.ContentSHA256 = ""
	raw, err := json.Marshal(p)
	must(l.t, err)
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var free any
	must(l.t, d.Decode(&free))
	raw, err = json.Marshal(free)
	must(l.t, err)
	p.ContentSHA256 = sum(string(raw))
	raw, err = json.Marshal(p)
	must(l.t, err)
	must(l.t, os.MkdirAll(l.work("proposals/"+p.ID), 0700))
	must(l.t, os.WriteFile(l.work("proposals/"+p.ID+"/proposal.json"), raw, 0600))
}

// sealed is the digest of the record of a run.
func (l *lab) sealed(id string) string {
	l.t.Helper()
	raw, err := os.ReadFile(filepath.Join(l.Runs, id, "run.json"))
	must(l.t, err)
	return sum(string(raw))
}

func derivation(p *branch.Proposal) *baseline.Derivation {
	d := &baseline.Derivation{Proposal: p.ID, ContentSHA256: p.ContentSHA256, BaseRun: p.Base.Run, BaseRunSHA256: p.Base.RunSHA256}
	for _, r := range p.Replace {
		d.Replace = append(d.Replace, baseline.Replacement{Path: r.Path, Role: r.Role, OldSHA256: r.Old, SHA256: r.SHA256})
	}
	return d
}

// An output of a run can take the place of an input of another one. Only the proposal
// says which run that was.
func TestS01_R18_08_RunReplaced(t *testing.T) {
	t.Parallel()
	l := open(t)
	base := l.run(append(slices.Clone(usual), part{"in.csv", "input", mayA})...)
	tool := l.run(usual...)
	from := refs.Ref{Study: t01, Kind: "run", ID: tool, SHA256: l.sealed(tool)}
	next := l.run(append(slices.Clone(usual), part{"in.csv", "input", "made\n"}, part{"rest.csv", "input", "id\n"})...)
	change := branch.Replace{Path: "in.csv", Role: "input", Old: sum(mayA), SHA256: sum("made\n"), Source: branch.Source{Output: &branch.Archived{Run: from, Path: "made.txt"}}}
	p := l.propose(base, "one", change)
	l.derive(next, derivation(p))
	x := l.of(next)
	if x.Base != base {
		t.Error(x.Base)
	}
	same(t, "replaced", input(x, "in.csv").Of, []refs.Ref{from})
	same(t, "not replaced", input(x, "rest.csv").Of, nil)

	lost, old := change, *change.Source.Output
	lost.Path = "lost.csv"
	old.Run.SHA256 = sum("x")
	for name, tc := range map[string]struct {
		change func(*branch.Replace)
		says   string
	}{
		"other bytes in the archive": {func(r *branch.Replace) { r.SHA256 = sum("x") }, "in.csv"},
		"another role": {func(r *branch.Replace) {
			r.Role, r.Source = "script", branch.Source{Script: &branch.ScriptSource{Upload: r.SHA256}}
		}, "in.csv"},
		"another run as the source": {func(r *branch.Replace) { r.Source.Output = &old }, "来源运行 " + tool},
	} {
		r := change
		tc.change(&r)
		l.derive(next, derivation(l.propose(base, name, r)))
		if _, err := l.Run(next); err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The proposal and the record agree on a base that is not the one in the archive.
	other := l.propose(base, "other", change)
	d := derivation(other)
	d.BaseRunSHA256 = sum("x")
	l.derive(next, d)
	_, err := l.Run(next)
	if is(t, "another base in the record", err, refs.ErrDigest); err == nil || !strings.Contains(err.Error(), "基准运行 "+base) {
		t.Error(err)
	}
	mistaken := l.propose(base, "mistaken", change)
	mistaken.Base.RunSHA256 = sum("x")
	l.store(mistaken)
	another := l.propose(base, "two", change)
	for name, d := range map[string]*baseline.Derivation{
		"another content": func() *baseline.Derivation { d := derivation(p); d.ContentSHA256 = sum("x"); return d }(),
		"another base": func() *baseline.Derivation {
			d := derivation(p)
			d.BaseRun = tool
			d.BaseRunSHA256 = l.sealed(tool)
			return d
		}(),
		"another base in the proposal": func() *baseline.Derivation {
			d := derivation(mistaken)
			d.BaseRunSHA256 = l.sealed(base)
			return d
		}(),
		"another file": func() *baseline.Derivation { d := derivation(p); d.Replace[0].Path = "rest.csv"; return d }(),
		"other bytes":  func() *baseline.Derivation { d := derivation(p); d.Replace[0].SHA256 = sum("x"); return d }(),
		"one more":     func() *baseline.Derivation { d := derivation(p); d.Replace = append(d.Replace, d.Replace[0]); return d }(),
		"no such file": derivation(l.propose(base, "three", lost)),
		"another old":  func() *baseline.Derivation { d := derivation(p); d.Replace[0].OldSHA256 = sum("x"); return d }(),
		"no proposal":  func() *baseline.Derivation { d := derivation(p); d.Proposal = "prop-0"; return d }(),
		"no id":        func() *baseline.Derivation { d := derivation(p); d.Proposal = "../x"; return d }(),
		"no base":      func() *baseline.Derivation { d := derivation(p); d.BaseRun = ""; return d }(),
	} {
		l.derive(next, d)
		if _, err := l.Run(next); err == nil {
			t.Error(name)
		}
	}
	unnamed := l.run(usual[0], part{"in.csv", "input", "made\n"})
	l.derive(unnamed, derivation(p))
	_, err = l.Run(unnamed)
	is(t, "of no study", err, refs.ErrDamaged)
	l.derive(next, derivation(another))
	l.of(next)
	must(t, os.WriteFile(l.work("proposals/"+another.ID+"/proposal.json"), []byte("{}"), 0600))
	if _, err := l.Run(next); err == nil {
		t.Error("the proposal is damaged")
	}
	d = derivation(p)
	d.Replace = nil // no input was replaced, so the proposal says nothing about them
	l.derive(next, d)
	same(t, "nothing replaced", input(l.of(next), "in.csv").Of, nil)
	for _, base := range []string{"", "../x"} {
		d.BaseRun = base
		l.derive(next, d)
		_, err = l.Run(next)
		is(t, "derived from "+base, err, refs.ErrDamaged)
	}
}

// The table of a measurement can take the place of an input as well. The proposal says
// of which one it is, and that has to be so. A script of another run is the work of the researcher, and is not followed.
func TestS01_R18_08_RunReplacedByTable(t *testing.T) {
	t.Parallel()
	l := open(t)
	may := l.enter(t01, "2025-05-03", mayA)
	x := l.exported(l.dataset(t01, nil, may))
	y := l.exported(l.dataset(t01, nil, l.enter(t01, "2025-06-03", june)))
	table := string(x.CSV)
	tool := l.run(usual...)
	base := l.run(append(slices.Clone(usual), part{"in.csv", "input", "id\n"})...)
	next := l.run(append(slices.Clone(usual), part{"in.csv", "input", table})...)
	script := refs.Ref{Study: t01, Kind: "run", ID: tool, SHA256: l.sealed(tool)}
	by := func(request string, of refs.Ref, file string) {
		l.derive(next, derivation(l.propose(base, request, branch.Replace{Path: "in.csv", Role: "input", Old: sum("id\n"), SHA256: sum(table), Source: branch.Source{Measurement: &of, File: file}})))
	}
	refused := func(what string, want error) {
		t.Helper()
		_, err := l.Run(next)
		if is(t, what, err, want); err == nil || !strings.Contains(err.Error(), "替换的 in.csv") {
			t.Error(what, err)
		}
	}
	by("another", y.Measurement, "csv")
	refused("of another measurement", refs.ErrDamaged)
	by("note", x.Measurement, "sidecar")
	refused("another file of it", refs.ErrDamaged)
	by("table", x.Measurement, "csv")
	l.Measures = nil
	refused("nobody can tell", refs.ErrKind)
	l.Measures = l.m
	same(t, "a table", input(l.of(next), "in.csv").Of, append(held(t01, mayA, table), may.batch))
	copied := l.run(part{"calc.sh", "script", program}, usual[1], usual[2])
	l.derive(copied, derivation(l.propose(base, "script", branch.Replace{Path: "calc.sh", Role: "script", Old: sum("x"), SHA256: sum(program), Source: branch.Source{Script: &branch.ScriptSource{Run: &script, Path: "calc.sh"}}})))
	a := l.over(may.batch)
	is(t, "on a table", a.Check(&t01, access.Derived, access.Target{Run: next}), access.ErrRevoked)
	is(t, "its base", a.Check(&t01, access.Derived, access.Target{Run: base}), nil)
	_, err := a.RevokeLocked(t01, me, access.RevokeRequest{RequestID: l.id(), Subject: access.Subject{Kind: "run", Ref: &script}})
	must(t, err)
	is(t, "the run of the script", a.Check(&t01, access.Derived, access.Target{Run: tool}), access.ErrRevoked)
	is(t, "with its script", a.Check(&t01, access.Derived, access.Target{Run: copied}), nil)
	must(t, os.RemoveAll(l.work("measure-exports/"+t01.Dir())))
	must(t, os.RemoveAll(l.work("measure-log-ends/"+t01.Dir()+"/measure_export")))
	refused("nothing is left of what was given out", refs.ErrDamaged)
	is(t, "and then", a.Check(&t01, access.Derived, access.Target{Run: next}), access.ErrUnknown)
}
