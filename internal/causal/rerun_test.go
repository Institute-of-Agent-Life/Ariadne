package causal

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// dispatcher stands for the real one. It keeps its proposals on disk, so that
// they outlive the process that made them.
type dispatcher struct {
	dir           string
	levers, model string
	err           error
}

func (d *dispatcher) ProposeIf(input json.RawMessage, request string, cond func() error) (refs.Receipt, error) {
	// Like the real one, it takes the id of the request from its caller alone.
	var x branch.Input
	if err := fs.Decode(input, &x); err != nil || x.RequestID != "" {
		return refs.Receipt{}, errors.Join(err, refs.ErrInvalid)
	}
	x.RequestID = request
	input, err := encode(x)
	if err != nil {
		return refs.Receipt{}, err
	}
	r := refs.Receipt{ID: "p-" + request, ContentSHA256: fs.Hash(input)}
	name := filepath.Join(d.dir, "proposal-"+request)
	if _, err := os.Stat(name); err == nil {
		return r, nil
	}
	if err := cond(); err != nil {
		return refs.Receipt{}, err
	}
	return r, os.WriteFile(name, input, 0o600)
}

func (d *dispatcher) Declarations(refs.Ref) (string, string, error) { return d.levers, d.model, d.err }

func (d *dispatcher) made(t testing.TB) (out []branch.Input) {
	t.Helper()
	names, err := filepath.Glob(d.dir + "/proposal-*")
	must(t, err)
	for _, name := range names {
		b, err := os.ReadFile(name)
		must(t, err)
		var x branch.Input
		must(t, fs.Decode(b, &x))
		out = append(out, x)
	}
	return out
}

func (l *lab) dispatch(t testing.TB) *dispatcher {
	t.Helper()
	run, err := stocked.kept.Open(stocked.run["full"])
	must(t, err)
	d := &dispatcher{dir: l.dir, levers: run.Estimate.LeversSHA256, model: run.Estimate.SHA256}
	l.Journal.Proposer, l.Journal.Baseline = d, d
	return d
}

// authorized stands for the runs after the researcher let a proposal run. The
// archived run with that specification plays the derived one, and declares the
// theory of its base as every derived run does.
type authorized struct {
	Runs
	run    refs.Ref
	origin Origin
}

func (a authorized) Open(ref refs.Ref) (*Run, error) {
	x, err := a.Runs.Open(ref)
	if err != nil || ref != a.run {
		return x, err
	}
	base, err := a.Runs.Open(stocked.run["full"])
	if err != nil {
		return nil, err
	}
	y := *x
	y.Derived, y.Theory = &a.origin, base.Theory
	return &y, nil
}

func (l *lab) authorize(p refs.Proposal, id string) refs.Ref {
	l.Runs = authorized{l.Runs, stocked.run[id], Origin{Proposal: *p.Proposal, Request: p.ChildRequestID}}
	return stocked.run[id]
}

func (l *lab) matched(t testing.TB, model refs.Ref, equation string, run refs.Ref) Matching {
	t.Helper()
	m, err := l.Match(study, model, equation, run)
	must(t, err)
	return m
}

func TestRerun(t *testing.T) {
	l := fixture(t)
	d := l.dispatch(t)
	two := l.full(t)
	p := l.preview(t, "story", 2, op(t, "remove_moderation", object{"moderation": "w-trust"}))
	x := p.After[0].Reruns[0]
	if x.State != Ready || len(x.Options) != 1 || !slices.Contains(x.Options[0].Argv.After, "reduced") || slices.Contains(x.Options[0].Argv.Before, "reduced") {
		t.Fatalf("%+v", x)
	}
	_, err := l.confirm("story", p, "another option")
	is(t, err, refs.ErrInvalid)
	_, err = l.confirm("story", p, x.Options[0].ID, x.Options[0].ID)
	is(t, err, refs.ErrInvalid)
	if err.Error() != invalid("rerun").Error() {
		t.Fatal(err)
	}
	done, err := l.confirm("story", p, x.Options[0].ID)
	must(t, err)
	if len(done.Proposals) != 1 || done.Proposals[0].State != refs.Proposed {
		t.Fatalf("%+v", done.Proposals)
	}
	made := d.made(t)
	if len(made) != 1 || made[0].Scope != "model" || made[0].Base.Run != stocked.run["full"].ID {
		t.Fatalf("%+v", made)
	}
	equal(t, made[0].Changes, []branch.Change{{Lever: "spec", Old: "full", New: "reduced"}})

	// The run belongs to the new model, and not to the old one.
	run, three := l.authorize(done.Proposals[0], "reduced"), done.Outputs[0].Ref
	now := l.matched(t, three, "resp", run)
	equal(t, []any{now.State, now.Theory}, []any{Match, "bound"})
	if old := l.matched(t, two.Ref, "resp", run); old.State != Mismatch || old.Structure != "different" {
		t.Fatalf("%+v", old)
	}

	locate := func(element, to string) Located {
		t.Helper()
		x, err := l.LocateBound(study, run, element, to)
		must(t, err)
		return x
	}
	if x := locate("w-urgency", "flow"); x.State != "located" || !slices.Contains(x.Location.Highlight, "fit") {
		t.Fatalf("%+v", x)
	}
	for element, want := range map[string]string{"w-trust": NotInBound, "speed-resp": NotEstimated, "resp-intent": NotEstimated} {
		if x := locate(element, "flow"); x.State != want || x.Reason == "" || x.Location != nil {
			t.Fatalf("%s: %+v", element, x)
		}
	}
	_, err = l.LocateBound(study, run, "nothing", "flow")
	is(t, err, refs.ErrNotFound)
	drawn, state, err := l.BoundTheory(study, run)
	must(t, err)
	has := func(id string) bool {
		return slices.ContainsFunc(drawn.Edges, func(e lineage.TheoryEdge) bool { return e.ID == id })
	}
	if state != "" || !has("w-urgency") || has("w-trust") {
		t.Fatalf("%s %+v", state, drawn)
	}
}

// real gives the lab the dispatcher of the program, over a copy of the archive.
func (l *lab) real(t *testing.T) (d *branch.Dispatcher, runs string) {
	t.Helper()
	runs = filepath.Join(t.TempDir(), "runs")
	must(t, os.CopyFS(runs, os.DirFS(stocked.runs)))
	d, err := branch.Open(runs, t.TempDir())
	must(t, err)
	t.Cleanup(d.Close)
	l.Journal.Proposer, l.Journal.Baseline = d, d
	trusted := refs.Archive{Runs: runs, Trust: d.Trusted}
	l.Journal.External, l.Runs = trusted, Archive{Archive: trusted, Request: d.Request}
	return d, runs
}

// repeat looks at the proposal of a change, allows it and runs it.
func repeat(t *testing.T, d *branch.Dispatcher, asked refs.Proposal) refs.Ref {
	t.Helper()
	if asked.State != refs.Proposed {
		t.Fatalf("%+v", asked)
	}
	made, err := d.Proposal(asked.Proposal.ID)
	must(t, err)
	base, err := d.Levers(made.Base.Run)
	must(t, err)
	equal(t, made.Changes, []branch.Change{{Lever: "spec", Old: base.Current["spec"].(string), New: "reduced"}})
	v, err := d.Preview(made.ID)
	must(t, err)
	if v.Status != "succeeded" || !v.InScope {
		t.Fatalf("%+v", v)
	}
	allowed, err := d.Authorize("tester", "合成", []branch.Item{{Proposal: made.ID, Version: v.Version}}, 1)
	must(t, err)
	x, err := d.Run(branch.Request{Proposal: made.ID, Authorization: allowed.ID, RequestID: "run-reduced", RequestedBy: "tester"})
	must(t, err)
	if x.Status != "succeeded" {
		t.Fatalf("%+v", x)
	}
	return refs.Ref{Study: study, Kind: "run", ID: x.Run, SHA256: x.RunSHA256}
}

// With the real dispatcher, the published change becomes a proposal that can be
// looked at, allowed and run, and its run is that of the new model.
func TestRerunByTheDispatcher(t *testing.T) {
	l := fixture(t)
	two := l.full(t)
	d, _ := l.real(t)
	p := l.preview(t, "story", 2, op(t, "remove_moderation", object{"moderation": "w-trust"}))
	done, err := l.confirm("story", p, p.After[0].Reruns[0].Options[0].ID)
	must(t, err)
	run := repeat(t, d, done.Proposals[0])
	if now := l.matched(t, done.Outputs[0].Ref, "resp", run); now.State != Match {
		t.Fatalf("%+v", now)
	}
	if old := l.matched(t, two.Ref, "resp", run); old.State != Mismatch {
		t.Fatalf("%+v", old)
	}
}

// deaf is a dispatcher whose first answer gets lost.
type deaf struct {
	*branch.Dispatcher
	lost bool
}

func (d *deaf) ProposeIf(input json.RawMessage, request string, cond func() error) (refs.Receipt, error) {
	r, err := d.Dispatcher.ProposeIf(input, request, cond)
	if err == nil && !d.lost {
		d.lost = true
		return refs.Receipt{}, errors.New("lost")
	}
	return r, err
}

// variant archives the first run of the study with other files or another command.
func variant(t *testing.T, runs, file, old, next string, argv func([]string) []string) refs.Ref {
	t.Helper()
	dir := t.TempDir()
	must(t, os.CopyFS(dir, os.DirFS("../../examples/p10-literature")))
	manifest := filepath.Join(dir, "full.manifest.json")
	read := func(name string) []byte {
		raw, err := os.ReadFile(name)
		must(t, err)
		return raw
	}
	raw := read(filepath.Join(dir, file))
	if !bytes.Contains(raw, []byte(old)) {
		t.Fatal(old)
	}
	raw = bytes.Replace(raw, []byte(old), []byte(next), 1)
	must(t, os.WriteFile(filepath.Join(dir, file), raw, 0o600))
	var m baseline.Manifest
	must(t, json.Unmarshal(read(manifest), &m))
	for i, f := range m.Files {
		if f.Path == file {
			m.Files[i].SHA256 = fs.Hash(raw)
		}
	}
	m.Steps[0].Pipeline[0] = argv(m.Steps[0].Pipeline[0])
	save := func() {
		whole, err := encode(m)
		must(t, err)
		must(t, os.WriteFile(manifest, whole, 0o600))
	}
	save()
	digest, err := baseline.Digest(manifest)
	must(t, err)
	m.Confirmation.Digest = digest
	save()
	said, exit, err := baseline.Run(manifest, runs)
	if err != nil || exit != 0 {
		t.Fatal(said, exit, err)
	}
	v, err := baseline.OpenVerified(filepath.Join(runs, strings.Fields(said)[1]))
	must(t, err)
	defer v.Close()
	return refs.Ref{Study: study, Kind: "run", ID: v.Record.RunID, SHA256: v.RunSHA256()}
}

// Levers with a field in two spellings say nothing for certain.
func TestRerunSpelling(t *testing.T) {
	l := fixture(t)
	_, runs := l.real(t)
	same := func(argv []string) []string { return argv }
	good := variant(t, runs, "levers.json", `"gap_exit": 3`, `"gap_exit": 4`, same)
	x, err := l.Runs.Open(good)
	must(t, err)
	x.Close()
	for _, both := range []string{`"default": "full", "Default": "reduced"`, `"Default": "reduced", "default": "full"`} {
		_, err := l.Runs.Open(variant(t, runs, "levers.json", `"default": "full"`, both, same))
		is(t, err, refs.ErrDamaged)
	}
}

// A run that no longer qualifies is the base of nothing, as the dispatcher would say.
func TestRerunIneligible(t *testing.T) {
	l := fixture(t)
	l.full(t)
	l.edit(t, "full", "full", func(r *Run) {
		line := *r.Lineage
		line.Eligibility.Lineage.OK = false
		r.Lineage = &line
	})
	p := l.preview(t, "story", 2, op(t, "remove_moderation", object{"moderation": "w-trust"}))
	if x := p.After[0].Reruns[0]; x.State != NotExecutable || !slices.Equal(x.Reasons, []string{"base_run_ineligible"}) || len(x.Options) != 0 {
		t.Fatalf("%+v", x)
	}
}

// definition is a lever of the cleaning that the script takes for that of the model.
const definition = `"levers": [{"id": "definition", "label": "口径", "kind": "option", "flag": "--spe", "default": "standard",
	"values": {"standard": {"argv": "standard"}, "reduced": {"argv": "reduced"}}},`

// Its change would turn the model, and a table would call the difference one of the cleaning.
func TestCleaningTurnsTheModel(t *testing.T) {
	l := fixture(t)
	d, runs := l.real(t)
	base := variant(t, runs, "levers.json", `"levers": [`, definition, func(argv []string) []string { return argv })
	if _, err := d.Levers(base.ID); !errors.Is(err, branch.ErrInvalid) || !strings.Contains(err.Error(), "levers.definition.flag") {
		t.Error(err)
	}
	for _, x := range []branch.Input{
		{Scope: "definition", Changes: []branch.Change{{Lever: "definition", Old: "standard", New: "reduced"}}},
		{Scope: "model", Changes: []branch.Change{{Lever: "spec", Old: "full", New: "reduced"}}},
	} {
		x.RequestID, x.Base, x.Label, x.Purpose, x.Reason, x.CreatedBy = "direct-"+x.Scope, branch.Base{Run: base.ID}, "合成", "核对", "合成", "tester"
		if _, err := d.Propose(x); !errors.Is(err, branch.ErrInvalid) {
			t.Error(x.Scope, err)
		}
	}
	if _, err := estmodel.Open(runs, base.ID); err == nil || !strings.Contains(err.Error(), "levers.definition.flag") {
		t.Error(err)
	}
}

// A command can say the same in other words, and then the same change is offered. What
// no proposal could start from is not offered at all.
func TestRerunOfAnyCommand(t *testing.T) {
	full := []string{"--spec", "full"}
	batch := func(flag string) string {
		return `"batch": {"flag": "` + flag + `", "file": "data/panel.csv", "units": ["z99-2025-01"]}, "preview": {`
	}
	for name, c := range map[string]struct {
		file, old, next string
		argv            []string
		after           []string // nil if there is no option
	}{
		"one word": {"estimate.py", "required=True", "required=True", []string{"--spec=full"}, []string{"--spec=reduced"}},
		"left out": {"estimate.py", "required=True", `default="full"`, nil, []string{"--spec", "reduced"}},
		"unknown flag": {"estimate.py", `parser.add_argument("--preview"`, `parser.add_argument("--note"); parser.add_argument("--preview"`,
			[]string{"--spec", "full", "--note", "x"}, nil},
		"flag without a lever": {"model.json", `"flags": {`, `"flags": {"--sample": {"original": {"sample": "original"}},`, full, nil},
		"no such stage":        {"levers.json", `"stage": 0`, `"stage": 7`, full, nil},
		"engine like another":  {"model.json", `"engines": {`, `"engines": {"other": {"probe": "python_version", "argv": ["other"], "version": "", "files": []},`, full, nil},
		// The script takes these for --spec, so a preview would show the old model.
		"preview cut off":           {"levers.json", `"--preview"`, `"--preview", "--spe", "full"`, full, nil},
		"preview cut off, one word": {"levers.json", `"--preview"`, `"--preview", "--spe=full"`, full, nil},
		"batch cut off":             {"levers.json", `"preview": {`, batch("--spe"), full, nil},
		"batch cut off, one word":   {"levers.json", `"preview": {`, batch("--spe=full"), full, nil},
		"batch with a value":        {"levers.json", `"preview": {`, batch("--spec=full"), full, nil},
		"cleaning cut off":          {"levers.json", `"levers": [`, definition, full, nil},
		// Levers of a model that leave something open are none.
		"no stage":             {"levers.json", `"stage": 0,`, ``, full, nil},
		"stage is null":        {"levers.json", `"stage": 0,`, `"stage": null,`, full, nil},
		"value without a name": {"levers.json", `"reduced": {`, `"": {`, full, nil},
	} {
		t.Run(name, func(t *testing.T) {
			l := fixture(t)
			l.full(t)
			d, runs := l.real(t)
			at := 0
			base := variant(t, runs, c.file, c.old, c.next, func(argv []string) []string {
				at = slices.Index(argv, "--spec")
				return append(argv[:at:at], c.argv...)
			})
			_, err := l.AddLink(study, me, LinkRequest{RequestID: l.request(), Model: "story", BaseVersion: 2, Kind: "run", Elements: []string{"speed-resp"}, Ref: base, Equation: "resp"})
			must(t, err)

			p := l.preview(t, "story", 2, op(t, "remove_moderation", object{"moderation": "w-trust"}))
			i := slices.IndexFunc(p.After[0].Reruns, func(x Rerun) bool { return x.Run == base })
			if i < 0 {
				t.Fatalf("%+v", p.After[0].Reruns)
			}
			x := p.After[0].Reruns[i]
			if c.after == nil {
				if x.State != NotExecutable || !slices.Equal(x.Reasons, []string{"model_lever_missing"}) || len(x.Options) != 0 {
					t.Fatalf("%+v", x)
				}
				_, _, err = d.Declarations(base)
				if no := (*refs.Refusal)(nil); !errors.As(err, &no) || no.Reason != "model_lever_missing" {
					t.Fatal(err)
				}
				_, err = d.Propose(branch.Input{RequestID: "direct", Base: branch.Base{Run: base.ID}, Scope: "model", Changes: []branch.Change{{Lever: "spec", Old: "full", New: "reduced"}},
					Label: "合成", Purpose: "核对", Reason: "合成", CreatedBy: "tester"})
				is(t, err, branch.ErrInvalid)
				return
			}
			if x.State != Ready || len(x.Options) != 1 || x.Options[0].Lever != (LeverValue{"spec", "--spec", "full", "reduced"}) || !slices.Equal(x.Options[0].Argv.After[at:], c.after) {
				t.Fatalf("%+v", x)
			}
			// The answer to the first request is lost, and the second one gets the same proposal.
			l.Journal.Proposer = &deaf{Dispatcher: d}
			q := ChangeRequest{RequestID: l.request(), BaseVersion: 2, Op: p.Op, SHA256: p.SHA256, Rerun: []string{x.Options[0].ID}}
			done, _ := l.Change(study, me, "story", q)
			if len(done.Proposals) == 1 && done.Proposals[0].State != refs.Pending {
				t.Fatalf("%+v", done.Proposals)
			}
			must(t, l.Journal.Settle(study))
			done, err = l.Change(study, me, "story", q)
			must(t, err)
			if all, err := d.Proposals(); err != nil || len(all) != 1 || all[0].ID != done.Proposals[0].Proposal.ID {
				t.Fatal(all, err)
			}
			run, err := l.Runs.Open(repeat(t, d, done.Proposals[0]))
			must(t, err)
			defer run.Close()
			if now := run.archive.Manifest.Steps[0].Pipeline[0]; !slices.Equal(now, x.Options[0].Argv.After) {
				t.Fatal(now)
			}
		})
	}
}

func TestRerunLater(t *testing.T) {
	for name, c := range map[string]struct {
		edit   func(*dispatcher)
		reason string
	}{
		"levers":     {func(d *dispatcher) { d.levers = "new" }, "levers_changed"},
		"model":      {func(d *dispatcher) { d.model = "new" }, "model_changed"},
		"quarantine": {func(d *dispatcher) { d.err = &refs.Refusal{Reason: "base_run_quarantined"} }, "base_run_quarantined"},
	} {
		t.Run(name, func(t *testing.T) {
			l := fixture(t)
			d := l.dispatch(t)
			l.full(t)
			p := l.preview(t, "story", 2, op(t, "remove_moderation", object{"moderation": "w-trust"}))
			c.edit(d)
			done, err := l.confirm("story", p, p.After[0].Reruns[0].Options[0].ID)
			must(t, err)
			if x := done.Proposals[0]; x.State != refs.Failed || x.Reason != c.reason || len(d.made(t)) != 0 {
				t.Fatalf("%+v", x)
			}
			must(t, l.read(study, func(r *reader) error {
				o, err := r.Latest("model", "story")
				if o.Ref.Version != 3 {
					t.Fatal("the model went away with the proposal")
				}
				return err
			}))
		})
	}
}

// Nothing but a listed option makes a proposal, whichever way it is missing.
func TestNoRerun(t *testing.T) {
	l := fixture(t)
	d := l.dispatch(t)
	l.full(t)
	good := l.preview(t, "story", 2, op(t, "remove_moderation", object{"moderation": "w-trust"})).After[0].Reruns[0].Options[0].ID
	for state, x := range map[string]Op{
		TargetRemoved: op(t, "remove_moderation", object{"moderation": "w-urgency"}),
		SpecGap:       op(t, "add_joint", object{"moderations": []string{"w-urgency", "w-trust"}}),
		NoChange:      op(t, "redefine", object{"element": "speed-resp", "fields": object{"rationale": "x"}}),
		NotExecutable: op(t, "add_edge", object{"edge": Edge{ID: "intent-speed", From: "intent", To: "speed"}}),
	} {
		p := l.preview(t, "story", 2, x)
		r := p.After[0].Reruns[0]
		if r.State != state || len(r.Options) != 0 {
			t.Errorf("%s: %+v", state, r)
		}
		_, err := l.confirm("story", p, good)
		is(t, err, refs.ErrInvalid)
	}
	if len(d.made(t)) != 0 {
		t.Fatal("a proposal without an option")
	}
}

func TestP10_R05_15_Match(t *testing.T) {
	l := fixture(t)
	s, err := script()
	must(t, err)
	model := l.full(t).Ref
	reduced := l.change(t, "story", 2, op(t, "remove_moderation", object{"moderation": "w-trust"}))[0].Ref
	for id, want := range s.Expected.Match {
		m := map[string]refs.Ref{"full": model, "missing": model, "reduced": reduced}[id]
		got := l.matched(t, m, "resp", stocked.run[id])
		equal(t, []any{got.State, got.Terms.Missing, got.Terms.Extra}, []any{want.State, sorted(want.Missing), sorted(want.Extra)})
	}
	if x := l.matched(t, model, "resp", stocked.run["reduced"]); x.State != Mismatch || x.Structure != "different" {
		t.Fatalf("%+v", x)
	}
	if x := l.matched(t, model, "intent", stocked.run["full"]); x.State != Mismatch || x.OutcomeSame != No {
		t.Fatalf("another outcome: %+v", x)
	}

	// A column of the same name in another file is another variable.
	l.gauge(t, "elsewhere", 0, MeasureRequest{Construct: l.construct["trust"], Kind: "column", Column: column("outputs/out/frame.csv", "trust")})
	other := l.change(t, "story", 3, op(t, "batch", object{"ops": []Op{
		op(t, "redefine", object{"element": "trust", "fields": object{"measure": l.measure["elsewhere"]}}),
		op(t, "add_moderation", object{"node": "trust", "edge": "speed-resp"}),
	}}))[0].Ref
	x := l.matched(t, other, "resp", stocked.run["full"])
	if x.State != Mismatch || x.Structure != "same" || !slices.ContainsFunc(x.Measures, func(c Compared) bool { return c.Factor == "trust" && c.Same == No }) {
		t.Fatalf("%+v", x)
	}
	link := func(version int, run string) (Link, error) {
		return l.AddLink(study, me, LinkRequest{RequestID: l.request(), Model: "story", BaseVersion: version, Kind: "run", Elements: []string{"speed-resp"}, Ref: stocked.run[run], Equation: "resp"})
	}
	_, err = link(4, "full")
	refused(t, err, Mismatch)
	_, err = link(3, "reduced")
	if y := (*refs.Stale)(nil); !asStale(err, &y) {
		t.Fatal(err)
	}
	l.change(t, "story", 4, op(t, "restore", object{"version": 2}))
	part, err := link(5, "missing")
	must(t, err)
	equal(t, part.Match.State, Partial)
	is(t, func() error {
		_, err := l.AddLink(study, bot, LinkRequest{RequestID: l.request(), Model: "story", BaseVersion: 5, Kind: "run", Elements: []string{"speed-resp"}, Ref: stocked.run["full"], Equation: "resp"})
		return err
	}(), refs.ErrIdentity)
	_, err = l.AddLink(study, me, LinkRequest{RequestID: l.request(), Model: "story", BaseVersion: 5, Kind: "run", Elements: []string{"nothing"}, Ref: stocked.run["full"], Equation: "resp"})
	is(t, err, refs.ErrInvalid)
}

// simple stores a model of one arrow, with more on request.
func (l *lab) simple(t testing.TB, id string, nodes []string, ops ...Op) refs.Ref {
	t.Helper()
	q := ModelRequest{RequestID: l.request(), ID: id, Edges: []Edge{{ID: nodes[0] + "-" + nodes[1], From: nodes[0], To: nodes[1]}}}
	for i, n := range nodes {
		time := map[bool]int{true: 1}[i == 1]
		q.Nodes = append(q.Nodes, Node{ID: n, Construct: l.construct[id+"-"+n], Measure: new(l.measure[id+"-"+n]), Time: &time})
	}
	o, err := l.CreateModel(study, me, q)
	must(t, err)
	if len(ops) > 0 {
		o = l.change(t, id, 1, op(t, "batch", object{"ops": ops}))[0]
	}
	return o.Ref
}

func (l *lab) measured(t testing.TB, model, node, run string, c ColumnRequest) {
	t.Helper()
	id := model + "-" + node
	l.define(t, id, 0, Meaning{Name: id, Definition: &Definition{Text: id}})
	c.Run = stocked.run[run]
	l.gauge(t, id, 0, MeasureRequest{Construct: l.construct[id], Kind: "column", Column: &c})
}

func TestMatchOtherStudies(t *testing.T) {
	l := fixture(t)
	units := "outputs/out/product_month.csv"
	l.measured(t, "app", "x", "app", ColumnRequest{File: units, Column: "x", Variable: "x"})
	l.measured(t, "app", "y", "app", ColumnRequest{File: "data/panel.csv", Column: "y"})
	app := l.simple(t, "app", []string{"x", "y"})
	if x := l.matched(t, app, "y", stocked.run["app"]); x.State != Match {
		t.Fatalf("%+v", x)
	}
	r, err := l.Read(study, app)
	must(t, err)
	if e := r.Equations[0].Estimable; e.State != Yes || *e.N == 0 {
		t.Fatalf("with fixed effects: %+v", e)
	}
	// The script centres the moderator itself, so nothing can be verified.
	l.measured(t, "t01", "x", "derived", ColumnRequest{File: units, Column: "x"})
	l.measured(t, "t01", "y", "derived", ColumnRequest{File: "data/units.csv", Column: "y"})
	l.measured(t, "t01", "a", "derived", ColumnRequest{File: "data/units.csv", Column: "a"})
	c := ColumnRequest{File: "data/units.csv", Column: "n"}
	must(t, json.Unmarshal([]byte(`{"name":"nc","rule":"center"}`), &c.Derived))
	l.measured(t, "t01", "n", "derived", c)
	t01 := l.simple(t, "t01", []string{"x", "y", "n", "a"},
		op(t, "add_moderation", object{"node": "n", "edge": "x-y"}), op(t, "add_control", object{"node": "a", "outcomes": []string{"y"}, "reason": "x"}))
	if x := l.matched(t, t01, "y", stocked.run["derived"]); x.State != Unverifiable || x.Structure != "same" {
		t.Fatalf("%+v", x)
	}
	// Measures of two runs have no run in common.
	l.construct["mixed-x"], l.measure["mixed-x"] = l.construct["app-x"], l.measure["app-x"]
	l.construct["mixed-y"], l.measure["mixed-y"] = l.construct["resp"], l.measure["resp"]
	r, err = l.Read(study, l.simple(t, "mixed", []string{"x", "y"}))
	must(t, err)
	if e := r.Equations[0].Estimable; e.State != Unknown || !slices.Contains(e.Reasons, "no_common_run") {
		t.Fatalf("%+v", e)
	}
}

// Two variables read from one column are one term of a run.
func TestDuplicateColumn(t *testing.T) {
	l := fixture(t)
	l.full(t)
	twin := l.node("trust")
	twin.ID = "twin"
	p := l.preview(t, "story", 2, op(t, "add_moderation", object{"node": twin, "edge": "speed-resp"}))
	if x := p.After[0].Reruns[0]; x.State != NotExecutable || !slices.Equal(x.Reasons, []string{"collinear", "duplicate_term"}) {
		t.Fatalf("%+v", x)
	}
	done, err := l.confirm("story", p)
	must(t, err)
	_, err = l.Match(study, done.Outputs[0].Ref, "resp", stocked.run["full"])
	refused(t, err, "duplicate_term")
}

func TestCrash(t *testing.T) {
	if dir := os.Getenv("CAUSAL_DIR"); dir != "" {
		child(t, dir)
		return
	}
	l := fixture(t)
	two := l.full(t)
	p := l.preview(t, "story", 2, op(t, "remove_moderation", object{"moderation": "w-trust"}))
	reduce := ChangeRequest{RequestID: "crashed", BaseVersion: 2, Op: p.Op, SHA256: p.SHA256, Rerun: []string{p.After[0].Reruns[0].Options[0].ID}}
	p = l.preview(t, "story", 2, op(t, "fork_order", object{"edge": "resp-intent", "mediators": []any{l.node("warmth"), l.node("ability")}, "keep_direct": false}))
	split := ChangeRequest{RequestID: "crashed", BaseVersion: 2, Op: p.Op, SHA256: p.SHA256}
	from := l.dir

	for _, at := range []string{"prepared", "committed", "published", "answered", "bound"} {
		t.Run(at, func(t *testing.T) {
			l := l.copied(t, from)
			d := l.dispatch(t)
			l.kill(t, reduce, at)
			latest := func() (o refs.Object) {
				must(t, l.read(study, func(r *reader) (err error) { o, err = r.Latest("model", "story"); return err }))
				return o
			}
			if want := map[bool]int{true: 2, false: 3}[at == "prepared"]; latest().Ref.Version != want {
				t.Fatal(latest().Ref)
			}
			if at == "answered" {
				// The proposal exists already, and its binding does not yet.
				made := d.made(t)[0]
				l.authorize(refs.Proposal{ChildRequestID: made.RequestID, Proposal: &refs.Receipt{ID: "p-" + made.RequestID, ContentSHA256: "any"}}, "reduced")
				equal(t, l.matched(t, latest().Ref, "resp", stocked.run["reduced"]).State, refs.BindingPending)
			}
			must(t, l.Journal.Recover())
			for range 2 {
				done, err := l.Change(study, me, "story", reduce)
				must(t, err)
				if len(done.Outputs) != 1 || done.Outputs[0].Ref.Version != 3 || done.Proposals[0].State != refs.Proposed {
					t.Fatalf("%+v", done)
				}
				l.Runs = stocked.kept
				run := l.authorize(done.Proposals[0], "reduced")
				if x := l.matched(t, done.Outputs[0].Ref, "resp", run); x.State != Match {
					t.Fatalf("%+v", x)
				}
				if x := l.matched(t, two.Ref, "resp", run); x.State != Mismatch {
					t.Fatalf("%+v", x)
				}
			}
			if n := len(d.made(t)); n != 1 {
				t.Fatal("proposals", n)
			}
		})
	}
	t.Run("fork", func(t *testing.T) {
		l := l.copied(t, from)
		l.kill(t, split, "first-output")
		must(t, l.read(study, func(r *reader) error {
			ids, err := r.IDs("model")
			must(t, err)
			forks, err := r.IDs("fork")
			if len(ids) != 4 || len(forks) != 1 {
				t.Fatal("half of a fork", ids, forks)
			}
			return err
		}))
	})
}

func (l *lab) copied(t testing.TB, from string) *lab {
	t.Helper()
	next := &lab{dir: t.TempDir(), claim: l.claim, passage: l.passage, calls: l.calls, construct: maps.Clone(l.construct), measure: maps.Clone(l.measure)}
	must(t, os.CopyFS(next.dir, os.DirFS(from)))
	next.Store = open(t, next.dir)
	return next
}

type crash struct {
	Runs string
	Run  map[string]refs.Ref
	At   string
	Q    ChangeRequest
}

// child makes one change and stops at a point, until it is killed.
func child(t *testing.T, dir string) {
	var c crash
	must(t, json.NewDecoder(os.Stdin).Decode(&c))
	stocked.runs, stocked.run = c.Runs, c.Run
	l := &lab{Store: open(t, dir), dir: dir}
	l.dispatch(t)
	l.Journal.Fault = func(at string) {
		if at == c.At {
			json.NewEncoder(os.Stdout).Encode(at)
			io.Copy(io.Discard, os.Stdin)
			os.Exit(3)
		}
	}
	_, err := l.Change(study, me, "story", c.Q)
	t.Fatal("not stopped", err)
}

// kill makes a change in another process and ends that process at a point.
func (l *lab) kill(t testing.TB, q ChangeRequest, at string) {
	t.Helper()
	bin, err := os.Executable()
	must(t, err)
	c := exec.Command(bin, "-test.run=^TestCrash$")
	c.Env = append(os.Environ(), "CAUSAL_DIR="+l.dir)
	c.Stderr = os.Stderr
	in, err := c.StdinPipe()
	must(t, err)
	defer in.Close()
	out, err := c.StdoutPipe()
	must(t, err)
	must(t, c.Start())
	must(t, json.NewEncoder(in).Encode(crash{stocked.runs, stocked.run, at, q}))
	var got string
	if err = json.NewDecoder(out).Decode(&got); err != nil || got != at {
		c.Process.Kill()
		t.Fatal("did not reach", at, got, errors.Join(err, c.Wait()))
	}
	must(t, c.Process.Signal(syscall.SIGKILL))
	if c.Wait() == nil || c.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatal("not killed")
	}
}

// What a script makes itself cannot be checked, even when the run says what it
// estimated.
func TestDerivedFactor(t *testing.T) {
	fixture(t)
	run, err := stocked.kept.Open(stocked.run["full"])
	must(t, err)
	f := run.declared("speed")
	equal(t, run.same(f), Yes)
	f.Source = &Source{Kind: "derived", From: "speed", Rule: "center"}
	equal(t, run.same(f), Unknown)
}

// The same product can come from either variable moderating the other. Whether an
// arrow is also a step of a mediation is a matter of other equations.
func TestMatchPlace(t *testing.T) {
	l := fixture(t)
	l.full(t)
	run := stocked.run["full"]
	apart := l.change(t, "story", 2, op(t, "remove_edge", object{"edge": "resp-intent"}))[0].Ref
	if x := l.matched(t, apart, "resp", run); x.State != Match || x.Structure != "same" {
		t.Fatalf("the regression is the same one: %+v", x)
	}

	// Both variables have an arrow, and one of them moderates the other.
	l.change(t, "story", 3, op(t, "batch", object{"ops": []Op{
		op(t, "remove_moderation", object{"moderation": "w-trust"}),
		op(t, "add_edge", object{"edge": Edge{ID: "urgency-resp", From: "urgency", To: "resp"}}),
	}}))
	one := l.stored(t, "story")
	two := l.change(t, "story", 4, op(t, "batch", object{"ops": []Op{
		op(t, "remove_moderation", object{"moderation": "w-urgency"}),
		op(t, "add_moderation", object{"node": "speed", "edge": "urgency-resp"}),
	}}))[0].Ref
	l.edit(t, "reduced", "reduced", func(r *Run) {
		must(t, l.read(study, func(x *reader) error {
			m, err := load[Model](x, "model", one)
			must(t, err)
			b, err := x.book(m)
			r.Theory = b.theory(m, r)
			return err
		}))
	})
	if x := l.matched(t, one, "resp", stocked.run["reduced"]); x.State != Match {
		t.Fatalf("%+v", x)
	}
	if x := l.matched(t, two, "resp", stocked.run["reduced"]); x.State != Mismatch || x.Structure != "different" || len(x.Terms.Missing)+len(x.Terms.Extra) != 0 {
		t.Fatalf("%+v", x)
	}
}

// A name in a declared theory has to belong to one variable. Where it does not,
// nobody can say that the structures are the same.
func TestMatchSource(t *testing.T) {
	l := fixture(t)
	model := l.full(t).Ref
	declare := func(edit func(*lineage.Theory)) Matching {
		t.Helper()
		l.edit(t, "full", "full", func(r *Run) {
			r.Theory.Nodes, r.Theory.Edges = slices.Clone(r.Theory.Nodes), slices.Clone(r.Theory.Edges)
			edit(&r.Theory)
		})
		return l.matched(t, model, "resp", stocked.run["full"])
	}
	at := func(x *lineage.Theory, id string) *lineage.TheoryEdge {
		return &x.Edges[slices.IndexFunc(x.Edges, func(e lineage.TheoryEdge) bool { return e.ID == id })]
	}
	if x := declare(func(*lineage.Theory) {}); x.State != Match {
		t.Fatalf("%+v", x)
	}
	for name, edit := range map[string]func(*lineage.Theory){
		"another moderator": func(x *lineage.Theory) { at(x, "w-urgency").From = "trust" },
		"an idle variable":  func(x *lineage.Theory) { at(x, "w-urgency").From = "intent" },
		"exchanged":         func(x *lineage.Theory) { at(x, "w-urgency").From, at(x, "w-trust").From = "trust", "urgency" },
		"another source":    func(x *lineage.Theory) { at(x, "speed-resp").From = "ability" },
		"source and idle":   func(x *lineage.Theory) { at(x, "speed-resp").From = "intent" },
		"a used variable":   func(x *lineage.Theory) { at(x, "w-urgency").From = "warmth" },
	} {
		if x := declare(edit); x.State != Unverifiable || x.Structure != Unknown || len(x.Terms.Missing)+len(x.Terms.Extra) != 0 {
			t.Errorf("%s: %s %s", name, x.State, x.Structure)
		}
	}
	// The declaration may call its variables what it likes.
	rename := func(x *lineage.Theory) {
		for i := range x.Nodes {
			x.Nodes[i].ID = "n-" + x.Nodes[i].ID
		}
		for i, e := range x.Edges {
			if x.Edges[i].From = "n-" + e.From; e.Kind != "moderation" {
				x.Edges[i].To = "n-" + e.To
			}
		}
	}
	if x := declare(rename); x.State != Match {
		t.Fatalf("%+v", x)
	}
	// Two of them have the name of the moderator now.
	if x := declare(func(x *lineage.Theory) {
		rename(x)
		at(x, "w-urgency").From = "n-intent"
		x.Edges = append(x.Edges, lineage.TheoryEdge{ID: "w-more", From: "n-urgency", To: "resp-warmth", Kind: "moderation", Term: "resp:urgency"})
	}); x.State != Unverifiable {
		t.Fatalf("%+v", x)
	}
	// The equation is that of the outcome, and not another one with this term.
	if x := declare(func(x *lineage.Theory) {
		x.Edges = append(x.Edges, lineage.TheoryEdge{ID: "more", From: "speed", To: "ability", Kind: "effect", Term: "speed"},
			lineage.TheoryEdge{ID: "w-more", From: "urgency", To: "more", Kind: "moderation", Term: "speed:urgency"},
			lineage.TheoryEdge{ID: "w-most", From: "trust", To: "more", Kind: "moderation", Term: "speed:trust"},
			lineage.TheoryEdge{ID: "extra", From: "warmth", To: "resp", Kind: "control", Term: "warmth"})
		x.Edges = slices.DeleteFunc(x.Edges, func(e lineage.TheoryEdge) bool { return e.ID == "resp-ability" })
	}); x.State != Mismatch || x.Structure != "different" {
		t.Fatalf("%+v", x)
	}
}

func (l *lab) stored(t testing.TB, model string) (ref refs.Ref) {
	t.Helper()
	must(t, l.read(study, func(r *reader) error {
		o, err := r.Latest("model", model)
		ref = o.Ref
		return err
	}))
	return ref
}

// Fixed effects are compared with what a run was asked for, and never with its
// own. A model by itself asks for none.
func TestMatchFixedEffects(t *testing.T) {
	l := fixture(t)
	l.dispatch(t)
	l.full(t)
	effects := func(id, like string, list ...string) {
		l.edit(t, id, like, func(r *Run) {
			e := *r.Estimate
			e.Declaration.Base.FixedEffects, e.Settings.FixedEffects, e.Formula.FixedEffects, r.Estimate = list, list, list, &e
		})
	}
	effects("full", "full", "month")
	x := l.matched(t, l.stored(t, "story"), "resp", stocked.run["full"])
	equal(t, []any{x.State, x.FixedEffectsSame, x.Mapping.FixedEffects}, []any{Match, Unspecified, []string{}})

	p := l.preview(t, "story", 2, op(t, "remove_moderation", object{"moderation": "w-trust"}))
	o := p.After[0].Reruns[0].Options[0]
	equal(t, o.Mapping.FixedEffects, []string{"month"})
	done, err := l.confirm("story", p, o.ID)
	must(t, err)
	model := done.Outputs[0].Ref
	runs := l.Runs
	for _, c := range []struct {
		effects     []string
		state, same string
	}{{[]string{"month"}, Match, Yes}, {nil, Partial, No}, {[]string{"month", "person"}, Partial, No}} {
		l.Runs = runs
		effects("reduced", "reduced", c.effects...)
		run := l.authorize(done.Proposals[0], "reduced")
		x := l.matched(t, model, "resp", run)
		equal(t, []any{x.State, x.Structure, x.Theory, x.FixedEffectsSame, x.Terms.Missing, x.Terms.Extra}, []any{c.state, "same", "bound", c.same, []string{}, []string{}})
	}
}

// A variable comes from the very file that the declaration names. Another file of
// the run is another source, also with the same columns and the same scale.
func TestMatchTable(t *testing.T) {
	const units, other = "outputs/out/product_month.csv", "outputs/out/before.csv"
	start := func(t *testing.T) (*lab, refs.Ref) {
		l := fixture(t)
		l.measured(t, "app", "x", "app", ColumnRequest{File: units, Column: "x", Variable: "x"})
		l.measured(t, "app", "y", "app", ColumnRequest{File: "data/panel.csv", Column: "y"})
		return l, l.simple(t, "app", []string{"x", "y"})
	}
	// The run has both tables, and its units come from one of them.
	both := func(l *lab, from string) {
		l.edit(t, "app", "app", func(r *Run) {
			archive, record, declared, line := *r.archive, r.archive.Record, *r.Lineage.Declaration, *r.Lineage
			record.Outputs = slices.Clone(record.Outputs)
			was := record.Outputs[slices.IndexFunc(record.Outputs, func(o baseline.Output) bool { return "outputs/"+o.Path == units })]
			was.Path, was.SHA256 = strings.TrimPrefix(other, "outputs/"), stocked.run["app"].SHA256
			record.Outputs, archive.Record = append(record.Outputs, was), record
			x, err := r.table(units)
			must(t, err)
			copied := *x
			copied.file, copied.sha256 = other, was.SHA256
			r.tables = maps.Clone(r.tables)
			r.tables[other] = &copied
			declared.Levels = maps.Clone(declared.Levels)
			unit := declared.Levels["unit"]
			unit.File = from
			declared.Levels["unit"], line.Declaration = unit, &declared
			r.archive, r.Lineage = &archive, &line
		})
	}
	for from, want := range map[string]string{units: Match, other: Mismatch} {
		l, model := start(t)
		both(l, from)
		same := want == Match
		x := l.matched(t, model, "y", stocked.run["app"])
		if x.State != want || (x.Measures[0].Same == Yes) != same {
			t.Errorf("%s: %+v", from, x)
		}
		a := &activity{}
		l.Activity = a
		a.add(CoverageStarted, "")
		a.add(ResultShown, "app")
		// Nobody has linked the run yet. Only the measure can tell.
		q := l.design(model)
		q.Edges, q.Measures = []string{"x-y"}, []refs.Ref{l.measure["app-x"]}
		if d := l.save(t, q); d.Timing != map[bool]string{true: "after", false: "before"}[same] {
			t.Errorf("%s: %s", from, d.Timing)
		}
		_, err := l.AddLink(study, me, LinkRequest{RequestID: l.request(), Model: "app", BaseVersion: 1, Kind: "run", Elements: []string{"x-y"}, Ref: stocked.run["app"], Equation: "y"})
		if same {
			must(t, err)
		} else {
			refused(t, err, Mismatch)
		}
		must(t, l.read(study, func(r *reader) error {
			m, err := load[Model](r, "model", model)
			must(t, err)
			b, err := r.book(m)
			must(t, err)
			run, err := r.run(stocked.run["app"])
			must(t, err)
			all := equations(m, b)
			if focal := m.focal("y", all, []*Run{run}); (focal != nil) != same {
				t.Errorf("%s: focal %v", from, focal)
			}
			again, err := run.rerun(all, Check(m))
			must(t, err)
			if want := map[bool]string{true: NoChange, false: TargetRemoved}[same]; again.State != want || len(again.Options) != 0 {
				t.Errorf("%s: %s", from, again.State)
			}
			return nil
		}))
	}
}

// Each kind of source is compared with its file, however that is written.
func TestReads(t *testing.T) {
	rows := [][]string{{"1", "p", "2020-01", "5"}}
	r := panel([]string{"x"}, rows)
	r.archive.Manifest.Files = append(r.archive.Manifest.Files, baseline.Source{Path: "data/other.csv", SHA256: "other", Role: "input"})
	r.Lineage = &lineage.Run{Declaration: &lineage.Declaration{Levels: map[string]lineage.Level{}}}
	from := func(file, written string) {
		r.Lineage.Declaration.Levels["unit"], r.Estimate.sources["panel"] = lineage.Level{File: written}, file
	}
	must(t, json.Unmarshal([]byte(`{"plain":{"source":"panel","column":"x"},"unit":{"unit":"x","scale":0.5},"lag":{"lag":{"source":"panel","value":"x","step":1}}}`), &r.Estimate.Declaration.Variables))
	at := map[string]*ColumnAt{}
	const here, there = "data/panel.csv", "data/other.csv"
	from(here, "evidence/files/"+here)
	for name := range r.Estimate.Declaration.Variables {
		at[name] = r.declared(name).column
		equal(t, []any{at[name].File, at[name].SHA256}, []any{here, "panel"})
		if len(r.drawn(here, "x")) != 3 {
			t.Fatal(r.drawn(here, "x"))
		}
	}
	for name, c := range at {
		from(here, "evidence/files/"+here)
		equal(t, []string{r.reads(name, c), r.nameOf(*c)}, []string{Yes, name})
		other := *c
		other.Name = "called otherwise"
		equal(t, []string{r.reads(other.Name, &other), r.nameOf(other)}, []string{No, name})
		derived := *c
		derived.Source.Kind = "derived"
		equal(t, r.reads(name, &derived), Unknown)
		scaled, stepped := *c, *c
		scaled.Source.Scale++
		stepped.Source.Step++
		equal(t, []string{r.reads(name, &scaled), r.reads(name, &stepped)}, []string{No, No})
		// The run still has the file, and does not read it any more.
		from(there, "evidence/files/"+there)
		if !r.holds(c) {
			t.Fatal(name)
		}
		equal(t, r.reads(name, c), No)
		other.Name = "called otherwise"
		equal(t, r.nameOf(other), other.Name)
	}
	r.Estimate = nil
	equal(t, r.reads("plain", at["plain"]), Unknown)
}

// Which equation a run estimated is a matter of the run. A model that looks like
// one of several does not decide it.
func TestMatchOutcome(t *testing.T) {
	l := fixture(t)
	model := l.full(t).Ref
	edge := func(id, from, to, kind, term string) lineage.TheoryEdge {
		return lineage.TheoryEdge{ID: id, From: from, To: to, Kind: kind, Term: term}
	}
	declare := func(more []lineage.TheoryEdge, outcome string, turned bool, bound ...string) Matching {
		t.Helper()
		l.edit(t, "full", "full", func(r *Run) {
			x := lineage.Theory{}
			for _, id := range []string{"speed", "urgency", "trust", "y1", "y2"} {
				x.Nodes = append(x.Nodes, lineage.TheoryNode{ID: id, Label: id, Kind: "construct"})
			}
			for _, y := range []string{"y1", "y2"} {
				x.Edges = append(x.Edges, edge("e-"+y, "speed", y, "effect", "speed"),
					edge("u-"+y, "urgency", "e-"+y, "moderation", "speed:urgency"), edge("t-"+y, "trust", "e-"+y, "moderation", "speed:trust"))
			}
			x.Edges = append(x.Edges, more...)
			if outcome != "" {
				x.Nodes = append(x.Nodes, lineage.TheoryNode{ID: "after", Label: "after", Kind: "construct"})
				x.Edges = append(x.Edges, edge("out", outcome, "after", "effect", "resp"))
			}
			if turned {
				slices.Reverse(x.Nodes)
				slices.Reverse(x.Edges)
			}
			line, d := *r.Lineage, *r.Lineage.Declaration
			d.Theory, d.Binds = x, nil
			for _, id := range bound {
				flow, relation, _ := strings.Cut(id, " ")
				d.Binds = append(d.Binds, lineage.Bind{Theory: flow, Flow: "fit", Relation: relation})
			}
			line.Declaration, r.Theory, r.Lineage = &d, x, &line
		})
		return l.matched(t, model, "resp", stocked.run["full"])
	}
	extra := []lineage.TheoryEdge{edge("more", "warmth", "y1", "control", "warmth")}
	// Both have a name of their own, and it is not that of the outcome.
	others := []lineage.TheoryEdge{edge("out-1", "y1", "trust", "effect", "warmth"), edge("out-2", "y2", "trust", "effect", "ability")}
	for name, c := range map[string]struct {
		more    []lineage.TheoryEdge
		outcome string
		bound   []string
		want    []string
	}{
		"nobody says":                {extra, "", nil, []string{Unverifiable, Unknown}},
		"both look alike":            {nil, "", nil, []string{Match, "same"}},
		"bound to the first":         {extra, "", []string{"u-y1 estimated_by"}, []string{Mismatch, "different"}},
		"bound to the second":        {extra, "", []string{"u-y2 estimated_by"}, []string{Match, "same"}},
		"bound to both":              {extra, "", []string{"u-y1 estimated_by", "u-y2 estimated_by"}, []string{Unverifiable, Unknown}},
		"another term is bound":      {extra, "", []string{"t-y2 estimated_by"}, []string{Unverifiable, Unknown}},
		"another relation":           {extra, "", []string{"u-y2 measured_by"}, []string{Unverifiable, Unknown}},
		"named the first":            {extra, "y1", nil, []string{Mismatch, "different"}},
		"named the second":           {extra, "y2", nil, []string{Match, "same"}},
		"named and bound":            {extra, "y2", []string{"u-y2 estimated_by"}, []string{Match, "same"}},
		"bound, and named otherwise": {others, "", []string{"u-y2 estimated_by"}, []string{Unverifiable, Unknown}},
		"named, bound to other":      {extra, "y2", []string{"u-y1 estimated_by"}, []string{Unverifiable, Unknown}},
	} {
		for _, turned := range []bool{false, true} {
			if x := declare(c.more, c.outcome, turned, c.bound...); !slices.Equal([]string{x.State, x.Structure}, c.want) {
				t.Errorf("%s, %v: %s %s", name, turned, x.State, x.Structure)
			}
		}
	}
}

// The core wrote the theory of a derived run itself, and knows every source in
// it, also where the name of a column is that of another variable.
func TestMatchBoundNames(t *testing.T) {
	l := fixture(t)
	l.dispatch(t)
	l.full(t)
	pressure, urgency := l.node("urgency"), l.node("inside")
	pressure.ID, urgency.ID = "pressure", "urgency"
	l.change(t, "story", 2, op(t, "batch", object{"ops": []Op{
		op(t, "remove_node", object{"node": "urgency"}), op(t, "add_node", object{"node": urgency}),
		op(t, "add_moderation", object{"node": pressure, "edge": "speed-resp"}),
	}}))
	p := l.preview(t, "story", 3, op(t, "remove_moderation", object{"moderation": "w-trust"}))
	done, err := l.confirm("story", p, p.After[0].Reruns[0].Options[0].ID)
	must(t, err)
	x := l.matched(t, done.Outputs[0].Ref, "resp", l.authorize(done.Proposals[0], "reduced"))
	equal(t, []string{x.State, x.Structure, x.Theory}, []string{Match, "same", "bound"})
}
