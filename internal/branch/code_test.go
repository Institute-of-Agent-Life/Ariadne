package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// The base already counts one product month without merging. Its declaration
// therefore covers the rule that the changed scripts apply to another month.
const (
	edited   = "scripts/pipeline.py"
	target   = "01-2025-05"
	stranger = "02-2025-05"
)

type codeFixture struct {
	*fixture
	sel, mark string
}

func codeSetup(t *testing.T) *codeFixture {
	t.Helper()
	f := setup(t, "t01", "restore-one", nil)
	return &codeFixture{f, f.selection(t, f.member(t, target)), filepath.Join(t.TempDir(), "starts")}
}
func (f *fixture) member(t *testing.T, unit string) string {
	t.Helper()
	u, e := lineage.Open(filepath.Join(f.runs, f.base)).Unit(unit)
	must(t, e)
	return u.Members[0].Key
}
func (f *fixture) original(t *testing.T, file string) string {
	t.Helper()
	return string(read(t, filepath.Join(f.runs, f.base, "evidence/files", file)))
}

// script counts every record in the units that match the condition, and
// leaves one line outside the study for each start.
func (f *codeFixture) script(t *testing.T, condition string) string {
	t.Helper()
	old := f.original(t, edited)
	next := strings.Replace(old, "\nimport clean\n", fmt.Sprintf(`
import clean

formal = "--preview" not in sys.argv
with open(%q, "a") as mark:
    mark.write("run\n" if formal else "preview\n")
aggregate = clean.aggregate


def changed(unit, records, rule, *rest):
    key = unit["unit"]
    return aggregate(unit, records, "all" if %s else rule, *rest)


clean.aggregate = changed
`, f.mark, condition), 1)
	if next == old {
		t.Fatal("fixture mismatch")
	}
	return next
}
func (f *codeFixture) starts(t *testing.T, want ...string) {
	t.Helper()
	raw, e := os.ReadFile(f.mark)
	if e != nil && !os.IsNotExist(e) {
		t.Fatal(e)
	}
	if got := strings.Fields(string(raw)); !slices.Equal(got, want) {
		t.Fatalf("starts=%v want %v", got, want)
	}
}

// record writes files as the assistant does. The kind is what it claims.
func record(t *testing.T, work string, files []changedFile, data ...string) Code {
	t.Helper()
	id := "cc-" + canonical(map[string]any{"job": "job-fake", "files": files})[:32]
	raw := encode(map[string]any{"job": "job-fake", "files": files, "diff": "synthetic"})
	dir := filepath.Join(work, "code_changes")
	must(t, os.MkdirAll(filepath.Join(dir, id+".files"), 0700))
	for _, s := range data {
		must(t, os.WriteFile(filepath.Join(dir, id+".files", sum([]byte(s))), []byte(s), 0600))
	}
	must(t, os.WriteFile(filepath.Join(dir, id+".json"), raw, 0600))
	return Code{ID: id, SHA256: sum(raw)}
}
func (f *fixture) change(t *testing.T, edits map[string]string) Code {
	t.Helper()
	var files []changedFile
	for _, name := range slices.Sorted(maps.Keys(edits)) {
		x := changedFile{Path: name, Op: "add", After: sum([]byte(edits[name])), Kind: "code"}
		if old, e := os.ReadFile(filepath.Join(f.runs, f.base, "evidence/files", name)); e == nil {
			x.Op, x.Before = "modify", sum(old)
		}
		files = append(files, x)
	}
	return record(t, f.work, files, slices.Collect(maps.Values(edits))...)
}
func codeInput(f *codeFixture, code Code, scope string, keys ...string) Input {
	code.Impact = Impact{scope, keys}
	in := input(f.base, "code", f.sel, Change{})
	in.Changes = nil
	in.Code = &code
	in.RequestID = sum(encode(code))[:32]
	return in
}
func (f *fixture) object(t *testing.T, p *Proposal) policy.Object {
	t.Helper()
	o, e := f.policyObject(&jobs.Job{Binding: jobs.Binding{Kind: "run", Proposal: p.ID, ContentSHA256: p.ContentSHA256, CodeChange: p.codeID()}})
	must(t, e)
	return o
}
func grant(id, action string, o policy.Object) policy.Grant {
	return policy.Grant{ID: id, Fingerprint: policy.Local(), Action: action, Object: o, ExpiresAt: time.Now().Add(time.Hour)}
}
func (f *fixture) allow(t *testing.T, grants ...policy.Grant) {
	t.Helper()
	s := f.Jobs()
	p, e := policy.Current(s, refs.Study{ID: "t01", Synthetic: true})
	must(t, e)
	version := p.Version
	p.Study, p.Synthetic = "t01", jobs.Synthetic
	p.Grants = grants
	must(t, policy.Publish(s, p, true, version))
}
func (f *fixture) allowAll(t *testing.T, p *Proposal) {
	t.Helper()
	o := f.object(t, p)
	f.allow(t, grant("view", "preview", o), grant("execute", "run_derived", o))
}

func TestCodeOneGroup(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	archive := requestSnapshot(t, filepath.Join(f.runs, f.base))
	next := f.script(t, `key == "`+target+`"`)
	code := f.change(t, map[string]string{edited: next})
	p := f.propose(t, codeInput(f, code, "group", target))
	if string(encode(p.Changes)) != "[]" {
		t.Fatal(string(encode(p)))
	}
	f.allowAll(t, p)
	v, e := f.PreviewRequest("look", p.ID)
	must(t, e)
	if v.Status != "succeeded" || !v.InScope || len(v.Units) != 1 || v.Units[0].Unit != target || v.UnchangedCount != 47 || v.Counts["entered"] == 0 || len(v.NearMisses) == 0 {
		t.Fatalf("%s %s %v %v %d", v.Status, v.Error, v.Outside, v.Units, v.UnchangedCount)
	}
	// The lever with the same meaning is an independent result.
	lever := f.propose(t, input(f.base, "group", f.sel, Change{Lever: "restore", Base: []string{focus}, Add: []string{target}}))
	same, e := f.Preview(lever.ID)
	must(t, e)
	if !maps.Equal(v.Outputs, same.Outputs) || !reflect.DeepEqual(v.NearMisses, same.NearMisses) {
		t.Fatal(v.Outputs, same.Outputs)
	}
	a, e := f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: v.Version}}, 1)
	must(t, e)
	req := Request{Proposal: p.ID, Authorization: a.ID, RequestID: "formal", RequestedBy: "tester"}
	r := f.execute(t, req, 613)
	f.starts(t, "preview", "run")

	j, e := f.Jobs().Get(jobs.ID("formal"))
	must(t, e)
	b, e := f.Dispatcher.base(f.base)
	must(t, e)
	want := map[string]string{}
	for _, file := range b.manifest.Files {
		if file.Role == "script" {
			want[file.Path] = file.SHA256
		}
	}
	want[edited] = sum([]byte(next))
	if !maps.Equal(j.Receipt.Scripts, want) {
		t.Fatal(j.Receipt.Scripts)
	}
	run, e := baseline.OpenVerified(filepath.Join(f.runs, r.Run))
	must(t, e)
	defer run.Close()
	if x := run.Record.Derivation.CodeChange; x == nil || x.ID != code.ID || x.SHA256 != code.SHA256 {
		t.Fatal(x)
	}
	if !reflect.DeepEqual(run.Manifest.Steps, b.manifest.Steps) {
		t.Fatal("changed argv")
	}
	note := "modify " + edited
	for _, text := range []string{run.Manifest.Spec.Parameters, lineage.Open(filepath.Join(f.runs, r.Run)).Declaration.Branch.Purpose} {
		if !strings.Contains(text, code.ID) || !strings.Contains(text, note) {
			t.Fatal(text)
		}
	}
	for _, name := range []string{"look", "formal"} {
		var reg registration
		must(t, json.Unmarshal(read(t, filepath.Join(f.work, "requests", name+".json")), &reg))
		if reg.CodeChange != code.ID || reg.Executor != policy.Local() || len(reg.GrantIDs) != 1 || reg.PolicyVersion != 1 {
			t.Fatalf("%s %+v", name, reg)
		}
	}

	// A later policy does not turn either request into another one.
	f.allow(t)
	f.reopen(t)
	again, e := f.PreviewRequest("look", p.ID)
	must(t, e)
	if !reflect.DeepEqual(again, v) {
		t.Fatal("another preview")
	}
	got, e := f.Run(req)
	must(t, e)
	if *got != *r {
		t.Fatal(got)
	}
	f.starts(t, "preview", "run")
	if !reflect.DeepEqual(archive, requestSnapshot(t, filepath.Join(f.runs, f.base))) {
		t.Fatal("base archive changed")
	}
	if out, e := f.contrast(t, r.Run); e != nil {
		t.Fatal(string(out))
	}

	// Only an exception can be adopted. Only levers can be combined or swept.
	if _, e = f.Adopt(p.ID, r.Run, "tester"); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	batch := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"}))
	for _, ids := range [][]string{{p.ID, batch.ID}, {batch.ID, p.ID}, {p.ID, p.ID}} {
		in := input(f.base, "cell", "", Change{})
		in.Changes, in.Parents = nil, ids
		if _, e = f.Propose(in); !errors.Is(e, ErrScope) {
			t.Fatal(e)
		}
	}
	entry := SweepEntry{target, Item{Proposal: p.ID, Version: 1}}
	if _, e = f.sweepProposal(&Sweep{Expected: []string{target}}, b, entry); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}

	// Agreement with the preview is not enough. The run itself must also stay
	// within the impact.
	x, e := decodeRun(j)
	must(t, e)
	receipt, e := f.runReceipt(x.Binding, r.Run, p, b)
	must(t, e)
	if receipt.Outcome != "succeeded" {
		t.Fatal(receipt)
	}
	narrow := *p
	narrow.Code = &Code{ID: p.Code.ID, SHA256: p.Code.SHA256, Impact: Impact{"group", []string{stranger}}}
	receipt, e = f.runReceipt(x.Binding, r.Run, &narrow, b)
	must(t, e)
	if receipt.Outcome != "failed" || receipt.Reason != "preview_mismatch" || !slices.Contains(receipt.Keys, target) {
		t.Fatal(receipt)
	}
}

// contrast runs the installed command, because its package imports this one.
func (f *fixture) contrast(t *testing.T, run string) ([]byte, error) {
	t.Helper()
	return exec.Command(commandBin(t, ""), "contrast", "-runs", f.runs, "-workspace", f.work, "-base", f.base, "-against", run).CombinedOutput()
}

func TestCodeNewScript(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	extra := "scripts/rules/extra.py"
	caller := strings.Replace(f.script(t, "extra.applies(key)"), "\nimport clean\n", "\nimport clean\nfrom rules import extra\n", 1)
	added := fmt.Sprintf(`import sys

with open(%q, "a") as mark:
    mark.write("added\n")


def applies(key):
    return key == %q
`, f.mark, target)
	p := f.propose(t, codeInput(f, f.change(t, map[string]string{edited: caller, extra: added}), "group", target))
	f.allowAll(t, p)
	req := f.authorize(t, p)
	f.starts(t, "added", "preview")
	f.execute(t, req, 613)
	f.starts(t, "added", "preview", "added", "run")
	j, e := f.Jobs().Get(jobs.ID(req.RequestID))
	must(t, e)
	if len(j.Receipt.Scripts) != 4 || j.Receipt.Scripts[extra] != sum([]byte(added)) || j.Receipt.Scripts[edited] != sum([]byte(caller)) {
		t.Fatal(j.Receipt.Scripts)
	}
}

func TestCodeDrift(t *testing.T) {
	for name, condition := range map[string]string{
		"outside": `key == "` + target + `" or formal and key == "` + stranger + `"`,
		"inside":  `key == "` + target + `" and not formal`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := codeSetup(t)
			p := f.propose(t, codeInput(f, f.change(t, map[string]string{edited: f.script(t, condition)}), "group", target))
			f.allowAll(t, p)
			v, e := f.Preview(p.ID)
			must(t, e)
			if !v.InScope {
				t.Fatal(v.Outside)
			}
			a, e := f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: v.Version}}, 3)
			must(t, e)
			req := Request{Proposal: p.ID, Authorization: a.ID, RequestID: "drift", RequestedBy: "tester"}
			opt := RunOptions{Deterministic: true, Random: "none"}
			r, e := f.RunWithOptions(req, opt)
			must(t, e)
			unit := map[string]string{"outside": stranger, "inside": target}[name]
			checkMismatch(t, f.fixture, r, unit)
			keys := strings.Split(r.Differences, ",")
			if other := map[string]string{"outside": target, "inside": stranger}[name]; slices.Contains(keys, other) || len(keys) < 2 {
				t.Fatal(keys)
			}
			j, e := f.Jobs().Get(jobs.ID("drift"))
			must(t, e)
			if j.Outcome != "failed" || j.Receipt.Reason != "preview_mismatch" || !slices.Equal(j.Receipt.Keys, keys) {
				t.Fatal(j.Outcome, j.Receipt)
			}
			if out, e := f.contrast(t, r.Run); e == nil || !bytes.Contains(out, []byte("隔离")) {
				t.Fatalf("compared %s", out)
			}
			if _, e = f.Adopt(p.ID, r.Run, "tester"); !errors.Is(e, ErrQuarantine) {
				t.Fatal(e)
			}
			run, e := baseline.OpenVerified(filepath.Join(f.runs, r.Run))
			must(t, e)
			defer run.Close()
			if e = f.CheckRunEvidence(r.Run, r.RunSHA256, run.Record.Status, run.Record.Derivation); !errors.Is(e, ErrQuarantine) {
				t.Fatal(e)
			}
			got, e := f.RunWithOptions(req, opt)
			must(t, e)
			if *got != *r {
				t.Fatal(got)
			}
			req.RequestID = "reuse"
			reuse := opt
			reuse.ReuseFrom = j.ID
			if _, e = f.RunWithOptions(req, reuse); !errors.Is(e, ErrConflict) {
				t.Fatal(e)
			}
			// Nothing is offered either, so the next request runs again.
			got, e = f.RunWithOptions(req, opt)
			must(t, e)
			if got.Run == r.Run || got.Reason != "preview_mismatch" {
				t.Fatal(got)
			}
			f.starts(t, "preview", "run", "run")
			f.refusesBase(t, r.Run)
			f.starts(t, "preview", "run", "run")
			// Its own result stays readable.
			state, e := f.ProposalStatus(p.ID)
			must(t, e)
			if runs := state.Authorizations[0].Runs; len(runs) != 2 || runs[0].Result.Reason != "preview_mismatch" {
				t.Fatal(runs)
			}
			// A run that finishes after its base was quarantined is still recorded.
			b, e := f.Dispatcher.base(f.base)
			must(t, e)
			save(t, filepath.Join(f.work, "quarantine", f.base+".json"), quarantine{f.base, b.RunSHA256, "preview_mismatch", []string{focus}})
			must(t, f.commitJob(j, j.Receipt))
		})
	}
}

// refusesBase tries every way to start new work from a run.
func (f *fixture) refusesBase(t *testing.T, run string) {
	t.Helper()
	before, e := list(f.Dispatcher.work, "proposals")
	must(t, e)
	_, levers := f.Levers(run)
	fresh := input(run, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"})
	fresh.RequestID = "refused"
	_, propose := f.Propose(fresh)
	_, sweep := f.CreateSweep(run, "restore", "unit")
	_, request := f.CreateSweepRequest("sweep-"+run, run, "restore", "unit")
	for name, e := range map[string]error{"levers": levers, "propose": propose, "sweep": sweep, "sweep request": request} {
		if !errors.Is(e, ErrQuarantine) || !errors.Is(e, ErrStale) {
			t.Errorf("%s: %v", name, e)
		}
	}
	after, e := list(f.Dispatcher.work, "proposals")
	must(t, e)
	if !slices.Equal(before, after) {
		t.Error("a proposal on a refused base", after)
	}
}

func TestCodeOutside(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	p := f.propose(t, codeInput(f, f.change(t, map[string]string{edited: f.script(t, `key in ("`+target+`", "`+stranger+`")`)}), "group", target))
	f.allowAll(t, p)
	v, e := f.Preview(p.ID)
	must(t, e)
	if v.Status != "succeeded" || v.InScope || !slices.Contains(v.Outside, stranger) || slices.Contains(v.Outside, target) {
		t.Fatal(v.Status, v.InScope, v.Outside)
	}
	if _, e = f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: v.Version}}, 1); !errors.Is(e, ErrStale) {
		t.Fatal(e)
	}
	_, e = f.Run(Request{Proposal: p.ID, RequestID: "none", RequestedBy: "tester"})
	denied(t, e)
	f.starts(t, "preview")
}

// A preview that proves nothing gives no ground for an authorization.
func TestCodeNoResult(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	for name, body := range map[string]string{
		"gap":   `print("缺少統計環境", file=sys.stderr); sys.exit(3)`,
		"exit":  `sys.exit(8)`,
		"empty": `sys.exit(0)`,
	} {
		t.Run(name, func(t *testing.T) {
			code := f.change(t, map[string]string{edited: "import sys\n" + body + "\n"})
			p := f.propose(t, codeInput(f, code, "group", target))
			f.allowAll(t, p)
			v, e := f.Preview(p.ID)
			must(t, e)
			if v.Status == "succeeded" || v.InScope || (v.Status == "gap") != (name == "gap") {
				t.Fatal(v.Status, v.InScope, v.Error)
			}
			_, e = f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: v.Version}}, 1)
			denied(t, e)
		})
		t.Run("formal "+name, func(t *testing.T) {
			next := strings.Replace(f.script(t, `key == "`+target+`"`), "    clean.clean(args)\n", "    if formal:\n        "+body+"\n    clean.clean(args)\n", 1)
			p := f.propose(t, codeInput(f, f.change(t, map[string]string{edited: next}), "group", target))
			f.allowAll(t, p)
			r, e := f.Run(f.authorize(t, p))
			must(t, e)
			if r.Status != "failed" || (r.Gap != "") != (name == "gap") {
				t.Fatal(r)
			}
			_, e = f.Adopt(p.ID, r.Run, "tester")
			denied(t, e)
		})
	}
}

func TestCodeGrants(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	p := f.propose(t, codeInput(f, f.change(t, map[string]string{edited: f.script(t, `key == "`+target+`"`)}), "group", target))
	o := f.object(t, p)
	lever := f.propose(t, input(f.base, "group", f.sel, Change{Lever: "restore", Base: []string{focus}, Add: []string{target}}))
	old := f.object(t, lever)
	old.Scopes = o.Scopes
	if slices.Equal(old.Scripts, o.Scripts) || o.ChangeSHA256 != p.Code.SHA256 {
		t.Fatal(o)
	}
	edit := func(o policy.Object, fn func(*policy.Object)) policy.Object { fn(&o); return o }
	both := func(a, b policy.Object) []policy.Grant {
		return []policy.Grant{grant("view", "preview", a), grant("execute", "run_derived", b)}
	}
	unmarked := edit(o, func(o *policy.Object) { o.ChangeSHA256 = "" })
	expired := both(o, o)
	for i := range expired {
		expired[i].ExpiresAt = time.Now().Add(-time.Hour)
	}
	refused := func(t *testing.T, name string, starts []string, send func(string) error) {
		t.Helper()
		if e := send(name); !errors.Is(e, policy.ErrDenied) {
			t.Fatal(e)
		}
		if !bytes.Contains(read(t, f.work+"/refusals.jsonl"), []byte(`"request_id":"`+name+`"`)) {
			t.Fatal("no refusal")
		}
		if _, e := f.Jobs().Get(jobs.ID(name)); !os.IsNotExist(e) {
			t.Fatal("registered", e)
		}
		noDebit(t, f.fixture, name)
		f.starts(t, starts...)
	}
	view := func(name string) error { _, e := f.PreviewRequest(name, p.ID); return e }
	for name, grants := range map[string][]policy.Grant{
		"none": nil, "expired": expired, "run only": both(o, o)[1:],
		"unmarked":     both(unmarked, o),
		"other change": both(edit(o, func(o *policy.Object) { o.ChangeSHA256 = sum(nil) }), o),
		"old scripts":  both(edit(old, func(x *policy.Object) { x.ChangeSHA256 = o.ChangeSHA256 }), o),
		"lever scope":  both(edit(o, func(o *policy.Object) { o.Scopes = []string{"group"} }), o),
	} {
		t.Run("preview "+name, func(t *testing.T) {
			f.allow(t, grants...)
			refused(t, "preview-"+strings.ReplaceAll(name, " ", "-"), nil, view)
			if _, e := f.Preview(p.ID); !errors.Is(e, policy.ErrDenied) {
				t.Fatal(e)
			}
			f.starts(t)
			if names, e := list(f.Dispatcher.work, p.dir()+"/previews"); e != nil || len(names) != 0 {
				t.Fatal(names, e)
			}
		})
	}
	f.allow(t, both(o, o)...)
	v, e := f.PreviewRequest("view", p.ID)
	must(t, e)
	a, e := f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: v.Version}}, 2)
	must(t, e)
	req := Request{Proposal: p.ID, Authorization: a.ID, RequestedBy: "tester"}
	run := func(name string) error { req.RequestID = name; _, e := f.Run(req); return e }
	for name, grants := range map[string][]policy.Grant{
		"revoked": nil, "expired": expired, "preview only": both(o, o)[:1], "old scripts": both(o, old),
	} {
		t.Run("run "+name, func(t *testing.T) {
			f.allow(t, grants...)
			refused(t, "run-"+strings.ReplaceAll(name, " ", "-"), []string{"preview"}, run)
		})
	}
	f.allow(t, both(o, o)...)
	t.Run("old authorization", func(t *testing.T) {
		other := req
		other.Authorization = f.authorize(t, lever).Authorization
		other.RequestID = "old-authorization"
		if _, e := f.Run(other); !errors.Is(e, ErrUnauthorized) {
			t.Fatal(e)
		}
		f.starts(t, "preview")
	})
	// The grant can disappear between the registration and the start.
	for _, kind := range []string{"preview", "run"} {
		t.Run("revoked "+kind, func(t *testing.T) {
			f.allow(t, both(o, o)...)
			f.interrupt = func(stage string) error {
				if stage == "run-lock" {
					d, e := Open(f.runs, f.work)
					must(t, e)
					defer d.Close()
					(&fixture{Dispatcher: d}).allow(t)
				}
				return nil
			}
			name := "late-" + kind
			if kind == "preview" {
				denied(t, view(name))
			} else {
				run(name)
			}
			f.interrupt = nil
			f.reopen(t)
			f.starts(t, "preview")
			j, e := f.Jobs().Get(jobs.ID(name))
			must(t, e)
			if j.Exec != "abandoned" || !j.StopRequested {
				t.Fatal(j.Exec, j.Outcome)
			}
			noDebit(t, f.fixture, name)
		})
	}
	// A used-up grant gives way to another. Without one the limit is reported.
	t.Run("limit", func(t *testing.T) {
		grants := both(o, o)
		grants[1].Limits.Count = 1
		f.allow(t, grants...)
		must(t, run("counted"))
		if e := run("over"); !errors.Is(e, budget.ErrLimit) {
			t.Fatal(e)
		}
		f.allow(t, append(grants, grant("more", "run_derived", o))...)
		must(t, run("second"))
		j, e := f.Jobs().Get(jobs.ID("second"))
		must(t, e)
		if !slices.Equal(j.GrantIDs, []string{"more"}) {
			t.Fatal(j.GrantIDs)
		}
		f.starts(t, "preview", "run", "run")
	})
	// A job cannot pass for a lever by leaving out the change, or claim one
	// that its proposal does not have.
	t.Run("forged", func(t *testing.T) {
		f.allow(t, both(o, o)...)
		s := f.Jobs()
		for _, tc := range []struct {
			p      *Proposal
			change string
		}{{p, ""}, {p, lever.ID}, {lever, p.Code.ID}} {
			j := &jobs.Job{ID: jobs.ID("forged"), Exec: "registered", Version: 1, Runs: f.runs, Binding: jobBinding("forged", "preview", tc.p.ID, tc.p.ContentSHA256, nil)}
			j.CodeChange, j.GrantIDs, j.PolicyVersion = tc.change, []string{"view"}, 1
			if tc.p == p {
				denied(t, s.Check(j))
			}
			if _, e := f.Dispatcher.execute(j, nil); !errors.Is(e, ErrStale) {
				t.Fatal(tc.change, e)
			}
		}
	})
	// A lever needs no grant, and records none.
	t.Run("lever", func(t *testing.T) {
		f.allow(t)
		f.execute(t, f.authorize(t, lever), 613)
		j, e := f.Jobs().Get(jobs.ID(lever.RequestID))
		must(t, e)
		if len(j.GrantIDs) != 0 || j.PolicyVersion != 0 || j.CodeChange != "" {
			t.Fatal(j.Binding)
		}
	})
}

func TestCodeAgent(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	p := f.propose(t, codeInput(f, f.change(t, map[string]string{edited: f.script(t, `key == "`+target+`"`)}), "group", target))
	o := f.object(t, p)
	a := Agent{Executor: confirmedAgent(t, f.Jobs(), policy.Executor{Kind: "cli", Model: policy.Model{Vendor: "synthetic", Name: "fixture", Version: "1"}}).Fingerprint(), GrantIDs: []string{"view", "execute"}, PolicyVersion: 1}
	pol := policy.Policy{Study: "t01", Synthetic: jobs.Synthetic, Channels: map[string]policy.Channel{"test": {Fingerprint: a.Executor, Autonomy: "trial", Egress: "summary"}}, Grants: []policy.Grant{grant("view", "preview", o), grant("execute", "run_derived", o)}}
	// The researcher's grants do not extend to an agent.
	must(t, policy.Publish(f.Jobs(), pol, true, 0))
	if _, e := f.AgentPreview(a, "borrowed", p.ID); !errors.Is(e, policy.ErrDenied) {
		t.Fatal(e)
	}
	agentEvidence(t, f.fixture, "borrowed", a, true)
	for i := range pol.Grants {
		pol.Grants[i].Fingerprint = a.Executor
	}
	must(t, policy.Publish(f.Jobs(), pol, true, 1))
	a.PolicyVersion = 2
	_, e := f.Preview(p.ID)
	if !errors.Is(e, policy.ErrDenied) {
		t.Fatal(e)
	}
	v, e := f.AgentPreview(a, "agent-view", p.ID)
	must(t, e)
	auth, e := f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: v.Version}}, 1)
	must(t, e)
	r, e := f.AgentRun(a, Request{Proposal: p.ID, Authorization: auth.ID, RequestID: "agent-formal", RequestedBy: "tester"})
	must(t, e)
	checkCount(t, f.fixture, r, 613)
	for _, name := range []string{"agent-view", "agent-formal"} {
		if j := agentEvidence(t, f.fixture, name, a, false); j.CodeChange != p.Code.ID {
			t.Fatal(j.Binding)
		}
	}
	// The same request number belongs to the agent.
	f.allowAll(t, p)
	if _, e = f.PreviewRequest("agent-view", p.ID); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	f.starts(t, "preview", "run")
}

func TestCodeRefusedChanges(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	next := f.script(t, "True")
	body := "print(1)\n"
	before := func(file string) string { return sum([]byte(f.original(t, file))) }
	modify := changedFile{edited, "modify", before(edited), sum([]byte(next)), "code"}
	add := func(name string) changedFile { return changedFile{name, "add", "", sum([]byte(body)), "code"} }
	for name, files := range map[string][]changedFile{
		"before":           {{edited, "modify", sum(nil), modify.After, "code"}},
		"unchanged":        {{edited, "modify", modify.Before, modify.Before, "code"}},
		"claimed as data":  {{edited, "modify", modify.Before, modify.After, "data"}},
		"delete":           {{edited, "delete", modify.Before, modify.After, "code"}},
		"data":             {{"data/comments.csv", "modify", before("data/comments.csv"), modify.After, "code"}},
		"support":          {{"levers.json", "modify", before("levers.json"), modify.After, "code"}},
		"not registered":   {{"scripts/other.py", "modify", sum(nil), modify.After, "code"}},
		"unknown op":       {{edited, "rename", modify.Before, modify.After, "code"}},
		"add over script":  {add("scripts/clean.py")},
		"add with before":  {{"scripts/new.py", "add", sum(nil), sum([]byte(body)), "code"}},
		"case":             {add("scripts/Clean.py")},
		"case of another":  {add("scripts/New.py"), add("scripts/new.py")},
		"file in file":     {add("scripts/clean.py/new.py")},
		"file as dir":      {add("scripts/new.py"), add("scripts/new.py/more.py")},
		"absolute":         {add("/scripts/new.py")},
		"parent":           {add("scripts/../../new.py")},
		"parent inside":    {add("scripts/../scripts/new.py")},
		"backslash":        {add(`scripts/a\new.py`)},
		"metadata":         {add("scripts/._new.py")},
		"elsewhere":        {add("data/new.py")},
		"root":             {add("new.py")},
		"prefix":           {add("scripts2/new.py")},
		"extension":        {add("scripts/new.sh")},
		"extension case":   {add("scripts/new.PY")},
		"no extension":     {add("scripts/py")},
		"csv":              {add("scripts/new.csv")},
		"one bad of two":   {modify, add("scripts/z.txt")},
		"order":            {add("scripts/z.py"), add("scripts/a.py")},
		"repeated":         {add("scripts/a.py"), add("scripts/a.py")},
		"nothing":          {},
		"digest traversal": {{edited, "modify", modify.Before, "../" + f.base, "code"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, e := f.Propose(codeInput(f, record(t, f.work, files, next, body, f.original(t, edited)), "batch"))
			if !errors.Is(e, ErrScope) && !errors.Is(e, ErrInvalid) {
				t.Fatal(e)
			}
		})
	}
	code := record(t, f.work, []changedFile{modify, add("scripts/sub/new.do")}, next, body)
	file := filepath.Join(f.work, "code_changes", code.ID+".json")
	raw := string(read(t, file))
	for name, text := range map[string]string{
		"id":            strings.Replace(raw, `"job":"job-fake"`, `"job":"job-other"`, 1),
		"unknown field": strings.Replace(raw, `{"diff"`, `{"x":1,"diff"`, 1),
		"file field":    strings.Replace(raw, `"kind":"code"`, `"kind":"code","x":1`, 1),
		"field case":    strings.Replace(raw, `"kind"`, `"Kind"`, 1),
		"twice":         strings.Replace(raw, `"diff":`, `"diff":"","diff":`, 1),
		"no diff":       strings.Replace(raw, `"diff":"synthetic",`, "", 1),
		"no before":     strings.Replace(raw, `"before_sha256":"",`, "", 1),
		"tail":          raw + "{}",
		"cut":           raw[:len(raw)-1],
	} {
		t.Run(name, func(t *testing.T) {
			if text == raw {
				t.Fatal("fixture mismatch")
			}
			must(t, os.WriteFile(file, []byte(text), 0600))
			defer func() { must(t, os.WriteFile(file, []byte(raw), 0600)) }()
			changed := code
			_, e := f.Propose(codeInput(f, changed, "batch"))
			if !errors.Is(e, ErrStale) {
				t.Fatal("digest", e)
			}
			changed.SHA256 = sum([]byte(text))
			_, e = f.Propose(codeInput(f, changed, "batch"))
			if !errors.Is(e, ErrStale) && !errors.Is(e, ErrInvalid) {
				t.Fatal("content", e)
			}
		})
	}
	content := filepath.Join(f.work, "code_changes", code.ID+".files", modify.After)
	for name, damage := range map[string]func(*testing.T){
		"altered": func(t *testing.T) { must(t, os.WriteFile(content, []byte(next+"#"), 0600)) },
		"missing": func(t *testing.T) {},
		"symlink": func(t *testing.T) {
			other := filepath.Join(f.work, "same-bytes")
			must(t, os.WriteFile(other, []byte(next), 0600))
			must(t, os.Symlink(other, content))
		},
		"directory link": func(t *testing.T) {
			dir := filepath.Dir(content)
			must(t, os.WriteFile(content, []byte(next), 0600))
			must(t, os.Rename(dir, dir+"-moved"))
			must(t, os.Symlink(dir+"-moved", dir))
			t.Cleanup(func() { must(t, os.Remove(dir)); must(t, os.Rename(dir+"-moved", dir)) })
		},
	} {
		t.Run("content "+name, func(t *testing.T) {
			must(t, os.RemoveAll(content))
			damage(t)
			_, e := f.Propose(codeInput(f, code, "batch"))
			denied(t, e)
		})
	}
	names, e := list(f.Dispatcher.work, "proposals")
	must(t, e)
	if len(names) != 0 {
		t.Fatal(names)
	}
	must(t, os.RemoveAll(content))
	must(t, os.WriteFile(content, []byte(next), 0600))
	f.propose(t, codeInput(f, code, "batch"))
}

// The example keeps its scripts apart from its outputs. Another study may not.
func TestCodeReservedNames(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	b, e := f.Dispatcher.base(f.base)
	must(t, e)
	check := func(name string) error {
		return b.admits(&scriptChange{Files: []changedFile{{Path: name, Op: "add", After: sum(nil), Kind: "code"}}})
	}
	must(t, check("scripts/made.py"))
	if e := check("made.py"); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	stdout, sample, image := "log.py", "ref/sample.py", "ref/image.py"
	b.manifest.Files = append(b.manifest.Files, baseline.Source{Path: "main.py", Role: "script", SHA256: sum(nil)})
	b.manifest.Steps[0].Outputs = append(b.manifest.Steps[0].Outputs, "Made.py")
	b.manifest.Steps[0].Stdout = &stdout
	b.manifest.Reference.Files = map[string]string{"out/table.csv": "ref/table.py"}
	b.manifest.Reference.SampleFile, b.manifest.Reference.Image = &sample, &image
	level := b.decl.Levels["unit"]
	level.File = "outputs/declared.py"
	b.decl.Levels["unit"] = level
	b.decl.Flow.Nodes[0].File = "evidence/files/node.py"
	must(t, check("other.py"))
	must(t, check("lib/other.R"))
	for _, name := range []string{"made.py", "log.py", "ref/table.py", "ref/sample.py", "ref/image.py", "declared.py", "node.py", "main.py", "MAIN.py", "manifest.json/a.py", "Manifest.JSON/a.py", "run-1.json/a.py", "RUN-1.JSON/a.py", "ref.py/../made.py"} {
		if e := check(name); !errors.Is(e, ErrScope) {
			t.Error(name, e)
		}
	}
}

// A change is pinned when it is proposed. Every later step reads it again.
func TestCodeReplaced(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	next := f.script(t, `key == "`+target+`"`)
	code := f.change(t, map[string]string{edited: next})
	p := f.propose(t, codeInput(f, code, "group", target))
	f.allowAll(t, p)
	dir := filepath.Join(f.work, "code_changes")
	attack := func(t *testing.T, send func() error) {
		t.Helper()
		started, _ := os.ReadFile(f.mark)
		// The id does not cover the text that the researcher read.
		for file, text := range map[string]string{
			code.ID + ".json":                       strings.Replace(string(read(t, filepath.Join(dir, code.ID+".json"))), "synthetic", "another", 1),
			code.ID + ".files/" + sum([]byte(next)): next + "# later\n",
		} {
			path := filepath.Join(dir, file)
			raw := read(t, path)
			must(t, os.WriteFile(path, []byte(text), 0600))
			if e := send(); !errors.Is(e, ErrStale) {
				t.Error(file, e)
			}
			must(t, os.WriteFile(path, raw, 0600))
		}
		if after, _ := os.ReadFile(f.mark); !bytes.Equal(started, after) {
			t.Error("started a replaced script")
		}
	}
	attack(t, func() error { _, e := f.PreviewRequest("replaced", p.ID); return e })
	attack(t, func() error { _, e := f.Preview(p.ID); return e })
	req := f.authorize(t, p)
	attack(t, func() error { _, e := f.Run(req); return e })
	attack(t, func() error {
		_, e := f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: 1}}, 1)
		return e
	})
	f.execute(t, req, 613)
	f.starts(t, "preview", "run")

	// A lost change stops its own proposal and no other.
	must(t, os.Remove(filepath.Join(dir, code.ID+".json")))
	f.reopen(t)
	_, e := f.Preview(p.ID)
	denied(t, e)
	lever := f.propose(t, input(f.base, "group", f.sel, Change{Lever: "restore", Base: []string{focus}, Add: []string{target}}))
	f.execute(t, f.authorize(t, lever), 613)
}

func TestCodeImpact(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	r := lineage.Open(filepath.Join(f.runs, f.base))
	u, e := r.Unit(target)
	must(t, e)
	x, y := u.Members[0].Key, u.Members[1].Key
	pair := f.selection(t, x, y)
	mixed := f.selection(t, x, f.member(t, stranger))
	code := f.change(t, map[string]string{edited: f.script(t, "True")})
	class := []string{"01-2025-03", "01-2025-04", target, "01-2025-06"}
	b, e := f.Dispatcher.base(f.base)
	must(t, e)
	for _, k := range class {
		if b.data["sample"][k] == nil {
			t.Fatal(k)
		}
	}
	for i, tc := range []struct {
		scope, sel string
		keys       []string
		ok         bool
	}{
		{"record", pair, []string{y, x}, true},
		{"record", pair, []string{x}, true},
		{"record", pair, nil, false},
		{"record", pair, []string{x, x}, false},
		{"record", pair, []string{u.Members[2].Key}, false},
		{"record", mixed, []string{x}, false},
		{"record", "", []string{x}, false},
		{"group", pair, []string{target}, true},
		{"group", pair, []string{stranger}, false},
		{"group", pair, []string{target, stranger}, false},
		{"group", pair, nil, false},
		{"group", mixed, []string{target}, false},
		{"group", "", []string{target}, false},
		{"class", pair, class, true},
		{"class", pair, class[:3], false},
		{"class", pair, append([]string{stranger}, class...), false},
		{"class", "", class, false},
		{"product", pair, []string{"01"}, true},
		{"product", pair, []string{"02"}, false},
		{"product", pair, []string{"01", "02"}, false},
		{"product", "", []string{"01"}, false},
		{"batch", "", nil, true},
		{"batch", mixed, []string{}, true},
		{"batch", pair, []string{target}, false},
		{"definition", "", nil, true},
		{"definition", "", []string{"a"}, false},
		{"cell", pair, nil, false},
		{"sweep", pair, []string{target}, false},
		{"code", pair, nil, false},
		{"", pair, nil, false},
	} {
		t.Run(fmt.Sprintf("%02d %s", i, tc.scope), func(t *testing.T) {
			in := codeInput(f, code, tc.scope, tc.keys...)
			in.RequestID = fmt.Sprint("impact-", i)
			in.Selection = nil
			if tc.sel != "" {
				in.Selection = &Reference{ID: tc.sel}
			}
			p, e := f.Propose(in)
			if tc.ok != (e == nil) || e != nil && !errors.Is(e, ErrScope) {
				t.Fatal(e)
			}
			if tc.ok && !slices.IsSorted(p.Code.Impact.Keys) {
				t.Fatal(p.Code.Impact)
			}
		})
	}
	// What each scope covers, for a record, its unit and the neighbours.
	unit := func(k string) string { return b.member(k, "unit") }
	near, far := class[0], f.member(t, stranger)
	for _, tc := range []struct {
		impact Impact
		want   string
	}{
		{Impact{"record", []string{x}}, "x U"},
		{Impact{"group", []string{target}}, "x y U"},
		{Impact{"class", class}, "x y U near"},
		{Impact{"product", []string{"01"}}, "x y U near"},
		{Impact{"batch", []string{}}, "x y far U near F"},
		{Impact{"definition", []string{}}, "x y far U near F"},
		{Impact{"sweep", []string{target}}, ""},
	} {
		p := &Proposal{Input: Input{Scope: "code", Code: &Code{Impact: tc.impact}}}
		var got []string
		for _, c := range []struct{ name, key, unit string }{{"x", x, unit(x)}, {"y", y, unit(y)}, {"far", far, unit(far)}, {"U", "", target}, {"near", "", near}, {"F", "", stranger}} {
			if p.allows(b, c.key, c.unit) {
				got = append(got, c.name)
			}
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%s allows %v want %s", tc.impact.Scope, got, tc.want)
		}
	}
}

func TestCodeFields(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	code := f.change(t, map[string]string{edited: f.script(t, "True")})
	good := codeInput(f, code, "group", target)
	lever := Change{Lever: "restore", Base: []string{focus}, Add: []string{target}}
	other := f.propose(t, input(f.base, "group", f.sel, lever))
	for name, edit := range map[string]func(*Input){
		"no code":     func(in *Input) { in.Code = nil },
		"changes":     func(in *Input) { in.Changes = []Change{lever} },
		"parents":     func(in *Input) { in.Parents = []string{other.ID, other.ID} },
		"group":       func(in *Input) { in.Scope = "group" },
		"group lever": func(in *Input) { in.Scope, in.Changes = "group", []Change{lever} },
		"cell":        func(in *Input) { in.Scope, in.Parents = "cell", []string{other.ID, other.ID} },
		"sweep":       func(in *Input) { in.Scope = "sweep" },
	} {
		t.Run(name, func(t *testing.T) {
			in := good
			edit(&in)
			if _, e := f.Propose(in); !errors.Is(e, ErrScope) {
				t.Fatal(e)
			}
		})
	}
	p := f.propose(t, good)
	good.Changes = []Change{}
	if again := f.propose(t, good); again.CreatedAt != p.CreatedAt {
		t.Fatal("another proposal")
	}
	moved := *good.Code
	moved.Impact = Impact{Scope: "batch"}
	good.Code = &moved
	if _, e := f.Propose(good); !errors.Is(e, ErrConflict) {
		t.Fatal("impact outside the digest", e)
	}
}

// The sample was written before proposals could carry code.
func TestCodeOldProposal(t *testing.T) {
	t.Parallel()
	raw := read(t, "testdata/p04/proposal/proposal.json")
	var p Proposal
	must(t, json.Unmarshal(raw, &p))
	if !bytes.Equal(encode(p), raw) || p.digest() != p.ContentSHA256 {
		t.Fatal(string(encode(p)))
	}
	work, runs := t.TempDir(), t.TempDir()
	must(t, os.MkdirAll(filepath.Join(work, p.dir()), 0700))
	must(t, os.WriteFile(filepath.Join(work, p.dir(), "proposal.json"), raw, 0600))
	d, e := Open(runs, work)
	must(t, e)
	defer d.Close()
	got, e := d.Proposal(p.ID)
	must(t, e)
	if got.ContentSHA256 != "97837d7e7de3081c2746d66fed269271ff13da914db74113d7c634db1d7f71cd" {
		t.Fatal(got)
	}
}

func TestCodeInterrupted(t *testing.T) {
	// Up to "issued" nothing has executed. A retry must find every later
	// execution and never repeat it.
	for _, tc := range []struct {
		kind, stage, outcome string
		starts               int
	}{
		{"preview", "source-writing", "succeeded", 1},
		{"preview", "registered", "abandoned", 0},
		{"preview", "issued", "abandoned", 0},
		{"preview", "http-manifest", "unverified", 0},
		{"preview", "http-preview-json", "unverified", 1},
		{"preview", "http-marker-renamed", "succeeded", 1},
		{"preview", "receipt", "succeeded", 1},
		{"run", "source-writing", "succeeded", 1},
		{"run", "registered", "abandoned", 0},
		{"run", "issued", "abandoned", 0},
		{"run", "started", "unverified", 0},
		{"run", "published", "succeeded", 1},
		{"run", "receipt", "succeeded", 1},
	} {
		t.Run(tc.kind+" "+tc.stage, func(t *testing.T) {
			t.Parallel()
			f := codeSetup(t)
			p := f.propose(t, codeInput(f, f.change(t, map[string]string{edited: f.script(t, `key == "`+target+`"`)}), "group", target))
			f.allowAll(t, p)
			var before []string
			send := func() error { _, e := f.PreviewRequest("again", p.ID); return e }
			if tc.kind == "run" {
				req := f.authorize(t, p)
				req.RequestID = "again"
				before = []string{"preview"}
				send = func() error { _, e := f.Run(req); return e }
			}
			want := slices.Clone(before)
			if tc.starts > 0 {
				want = append(want, tc.kind)
			}
			f.interrupt = stopAt(tc.stage)
			if e := send(); !errors.Is(e, errStopped) {
				t.Fatal("not interrupted", e)
			}
			f.reopen(t)
			must(t, f.Jobs().Recover())
			// The registered identity survives another version of the policy.
			f.allowAll(t, p)
			results := make(chan error, 2)
			for range 2 {
				go func() { results <- send() }()
			}
			for range 2 {
				e := <-results
				if (tc.outcome == "succeeded") != (e == nil) && tc.kind == "preview" {
					t.Fatal(e)
				}
			}
			f.starts(t, want...)
			j, e := f.Jobs().Get(jobs.ID("again"))
			must(t, e)
			state := j.Outcome
			if j.Exec == "unverified" {
				state = j.Exec
			}
			if state != tc.outcome || j.CodeChange != p.Code.ID || len(j.GrantIDs) != 1 {
				t.Fatal(j.Exec, j.Outcome, j.Binding)
			}
		})
	}
}

func TestCodeReuse(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	opt := RunOptions{Deterministic: true, Random: "none"}
	next := f.script(t, `key == "`+target+`"`)
	changed := f.propose(t, codeInput(f, f.change(t, map[string]string{edited: next}), "group", target))
	other := f.propose(t, codeInput(f, f.change(t, map[string]string{edited: next + "# no effect\n"}), "group", target))
	lever := f.propose(t, input(f.base, "group", f.sel, Change{Lever: "restore", Base: []string{focus}, Add: []string{target}}))
	grants := []policy.Grant{}
	for i, p := range []*Proposal{changed, other} {
		o := f.object(t, p)
		grants = append(grants, grant(fmt.Sprint("view", i), "preview", o), grant(fmt.Sprint("execute", i), "run_derived", o))
	}
	f.allow(t, grants...)
	send := func(p *Proposal, name, from string) (*Result, error) {
		t.Helper()
		a, e := f.Authorize("tester", name, []Item{{Proposal: p.ID, Version: 1}}, 3)
		must(t, e)
		x := opt
		x.ReuseFrom = from
		return f.RunWithOptions(Request{Proposal: p.ID, Authorization: a.ID, RequestID: name, RequestedBy: "tester"}, x)
	}
	all := []*Proposal{changed, other, lever}
	origins := map[string]*Result{}
	for i, p := range all {
		v, e := f.Preview(p.ID)
		must(t, e)
		if !v.InScope {
			t.Fatal(v.Outside)
		}
		// No earlier run is offered, although all three give the same tables.
		r, e := send(p, fmt.Sprint("first-", i), "")
		must(t, e)
		checkCount(t, f.fixture, r, 613)
		origins[p.ID] = r
	}
	for i, p := range all {
		for j, q := range all {
			r, e := send(p, fmt.Sprintf("again-%d-%d", i, j), jobs.ID(fmt.Sprint("first-", j)))
			if i != j {
				if !errors.Is(e, ErrConflict) {
					t.Fatal(i, j, r, e)
				}
				continue
			}
			must(t, e)
			if r.Run != origins[q.ID].Run || r.ReuseFrom == "" {
				t.Fatal(r)
			}
		}
	}
	f.starts(t, "preview", "run", "preview", "run")

	// The conditions alone separate the scripts. The change id does too, even
	// for conditions that agree.
	b, e := f.Dispatcher.base(f.base)
	must(t, e)
	digests := map[string]bool{}
	for _, p := range all {
		p, _, e := f.checked(p.ID)
		must(t, e)
		c, e := f.conditions(p, b, opt)
		must(t, e)
		digests[c.Scripts] = true
	}
	if len(digests) != 3 {
		t.Fatal(digests)
	}
	first, e := f.Jobs().Get(jobs.ID("first-0"))
	must(t, e)
	x, e := decodeRun(first)
	must(t, e)
	for id, want := range map[string]error{changed.Code.ID: jobs.ErrDuplicate, other.Code.ID: nil, "": nil} {
		bind := x.Binding
		bind.RequestID, bind.CodeChange = "probe", id
		j := bind.job(nil)
		j.Conditions = first.Conditions
		if _, e = f.Jobs().Duplicate(j); !errors.Is(e, want) {
			t.Fatal(id, e)
		}
	}
}

// The sample file of the example has no column but its key, so the changed
// script adds one. That changes the row of every unit and the set of none.
func TestCodeSampleRows(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	next := strings.Replace(f.script(t, `key == "`+target+`"`), "    clean.clean(args)\n", `    clean.clean(args)
    import atexit

    def flag():
        with open("out/sample.csv") as file:
            rows = file.read().split()
        with open("out/sample.csv", "w") as file:
            file.write("".join(row + (",1" if i else ",flag") + "\n" for i, row in enumerate(rows)))

    atexit.register(flag)
`, 1)
	code := f.change(t, map[string]string{edited: next})
	narrow := f.propose(t, codeInput(f, code, "group", target))
	wide := f.propose(t, codeInput(f, code, "batch"))
	f.allowAll(t, narrow)
	b, e := f.Dispatcher.base(f.base)
	must(t, e)
	others := slices.DeleteFunc(sorted(b.data["sample"]), func(k string) bool { return k == target })

	v, e := f.Preview(narrow.ID)
	must(t, e)
	if v.Status != "succeeded" || v.InScope || len(others) != 47 || !slices.Equal(v.Outside, others) || len(v.Sample.Added)+len(v.Sample.Removed) != 0 {
		t.Fatal(v.Status, v.Error, v.InScope, v.Outside, v.Sample)
	}
	if _, e = f.Authorize("tester", "", []Item{{Proposal: narrow.ID, Version: v.Version}}, 1); !errors.Is(e, ErrStale) {
		t.Fatal(e)
	}
	f.starts(t, "preview")

	// The run and its preview agree here, so only the scope can object.
	req := f.authorize(t, wide)
	r := f.execute(t, req, 613)
	j, e := f.Jobs().Get(jobs.ID(req.RequestID))
	must(t, e)
	x, e := decodeRun(j)
	must(t, e)
	p := *wide
	p.Code = narrow.Code
	receipt, e := f.runReceipt(x.Binding, r.Run, &p, b)
	must(t, e)
	if receipt.Outcome != "failed" || receipt.Reason != "preview_mismatch" || !slices.Equal(receipt.Keys, others) {
		t.Fatal(receipt)
	}
	if e = f.CheckQuarantine(r.Run); !errors.Is(e, ErrQuarantine) {
		t.Fatal(e)
	}

	// Rows with a column to differ in.
	lever := f.propose(t, input(f.base, "group", f.sel, Change{Lever: "restore", Base: []string{focus}, Add: []string{target}}))
	for k := range b.data["sample"] {
		b.data["sample"][k]["flag"] = "0"
	}
	for _, tc := range []struct {
		p       *Proposal
		edit    func(table)
		outside []string
	}{
		{narrow, func(s table) {}, nil},
		{narrow, func(s table) { s[target]["flag"] = "1" }, nil},
		{narrow, func(s table) { s[stranger]["flag"] = "1" }, []string{stranger}},
		{narrow, func(s table) { delete(s[stranger], "flag") }, []string{stranger}},
		{narrow, func(s table) { delete(s, stranger) }, []string{stranger}},
		{narrow, func(s table) { s["99-2025-05"] = row{"unit": "99-2025-05"} }, []string{"99-2025-05"}},
		{wide, func(s table) { s[stranger]["flag"] = "1" }, nil},
		{lever, func(s table) { s[stranger]["flag"] = "1" }, nil},
	} {
		sample := table{}
		for k, x := range b.data["sample"] {
			sample[k] = maps.Clone(x)
		}
		tc.edit(sample)
		v := &Preview{Counts: map[string]int{}}
		b.diff(tc.p, v, tables{"membership": b.data["membership"], "unit": b.data["unit"], "sample": sample})
		if !slices.Equal(v.Outside, tc.outside) || v.InScope != (tc.outside == nil) || len(v.Sample.Added)+len(v.Sample.Removed) != max(len(sample), 48)-min(len(sample), 48) {
			t.Error(tc.p.Scope, tc.outside, v.Outside, v.InScope, v.Sample)
		}
	}
}

// A derived run is a base like any other once its own evidence is complete.
func TestCodeBase(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	p := f.propose(t, codeInput(f, f.change(t, map[string]string{edited: f.script(t, `key == "`+target+`"`)}), "group", target))
	f.allowAll(t, p)
	req := f.authorize(t, p)

	// The archive exists before the comparison with the preview does.
	f.interrupt = stopAt("published")
	_, e := f.Run(req)
	if !errors.Is(e, errStopped) {
		t.Fatal(e)
	}
	f.reopen(t)
	archives, e := filepath.Glob(filepath.Join(f.runs, "*", "run.json"))
	must(t, e)
	run := ""
	for _, file := range archives {
		if name := filepath.Base(filepath.Dir(file)); name != f.base {
			run = name
		}
	}
	if _, e = f.Levers(run); !errors.Is(e, ErrStale) {
		t.Fatal("unsettled base", run, e)
	}
	// Any trace that this workspace made the run counts, not only the approval.
	hidden := func(names ...string) {
		t.Helper()
		for i, name := range names {
			must(t, os.Rename(filepath.Join(f.work, name), filepath.Join(f.work, fmt.Sprint("hidden-", i))))
		}
		if _, e := f.Levers(run); !errors.Is(e, ErrStale) {
			t.Error("unsettled base without", names, e)
		}
		for i, name := range names {
			must(t, os.Rename(filepath.Join(f.work, fmt.Sprint("hidden-", i)), filepath.Join(f.work, name)))
		}
	}
	approval, registration := "authorizations/"+req.Authorization, "requests/"+req.RequestID+".json"
	hidden(approval)
	hidden(approval, registration)
	projection := "jobs/" + jobs.ID(req.RequestID) + "/job.json"
	hidden(approval, registration, projection)
	// The events were written first. A projection that says less, or something
	// else, does not speak against them.
	was := read(t, filepath.Join(f.work, projection))
	for _, edit := range []func(map[string]any){
		func(j map[string]any) { delete(j, "kind") },
		func(j map[string]any) { j["args"].(map[string]any)["content_sha256"] = strings.Repeat("0", 64) },
	} {
		var j map[string]any
		must(t, json.Unmarshal(was, &j))
		edit(j)
		save(t, filepath.Join(f.work, projection), j)
		hidden(approval, registration)
	}
	must(t, os.WriteFile(filepath.Join(f.work, projection), was, 0600))
	must(t, f.Jobs().Recover())
	j, e := f.Jobs().Get(jobs.ID(req.RequestID))
	must(t, e)
	if j.Outcome != "succeeded" || j.Receipt.Run != run {
		t.Fatal(j.Outcome, j.Receipt)
	}
	state, e := f.Levers(run)
	must(t, e)
	if state.Base.Run != run {
		t.Fatal(state.Base)
	}
	in := input(run, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"})
	child := f.propose(t, in)
	next := f.authorize(t, child)
	next.RequestID = "child"
	made := f.execute(t, next, 0)
	if _, e = f.Levers(made.Run); e != nil {
		t.Fatal(e)
	}

	// Another workspace on the same archive has no record of the run.
	d, e := Open(f.runs, t.TempDir())
	must(t, e)
	defer d.Close()
	if _, e = d.Levers(run); e != nil {
		t.Fatal("foreign base", e)
	}
	if _, e = d.Propose(in); e != nil {
		t.Fatal("foreign base", e)
	}

	// Lost evidence is not a clean record.
	receipt := filepath.Join(f.work, "jobs", j.ID, "receipt.json")
	raw := read(t, receipt)
	must(t, os.Remove(receipt))
	if _, e = f.Levers(run); !errors.Is(e, ErrStale) {
		t.Fatal(e)
	}
	hidden(approval)
	must(t, os.WriteFile(receipt, raw, 0600))

	// A later quarantine stops new work on the run and on its descendants.
	// What was already recorded stays readable.
	mark := filepath.Join(f.work, "quarantine", run+".json")
	save(t, mark, quarantine{run, j.Receipt.RunSHA256, "preview_mismatch", []string{stranger}})
	f.starts(t, "preview", "run", "preview", "run")
	f.refusesBase(t, run)
	f.refusesBase(t, made.Run)
	if again, e := f.Run(next); e != nil || *again != *made {
		t.Fatal("finished request", again, e)
	}
	if again, e := f.Propose(in); e != nil || again.ContentSHA256 != child.ContentSHA256 {
		t.Fatal("recorded proposal", e)
	}
	if _, e = f.Authorize("tester", "again", []Item{{Proposal: child.ID, Version: 1}}, 1); !errors.Is(e, ErrQuarantine) {
		t.Fatal(e)
	}
	next.RequestID = "late"
	if _, e = f.Run(next); !errors.Is(e, ErrQuarantine) {
		t.Fatal(e)
	}
	f.starts(t, "preview", "run", "preview", "run")
	slots, e := filepath.Glob(filepath.Join(f.work, "authorizations", next.Authorization, "uses/0/*"))
	must(t, e)
	var slot Reservation
	must(t, json.Unmarshal(read(t, slots[0]), &slot))
	slot.Result = nil
	must(t, os.WriteFile(slots[0], encode(slot), 0600))
	if _, e = f.Preview(child.ID); !errors.Is(e, ErrQuarantine) {
		t.Fatal(e)
	}
	if must(t, json.Unmarshal(read(t, slots[0]), &slot)); len(slots) != 1 || slot.Result == nil || *slot.Result != *made {
		t.Fatal("result not restored", slot)
	}
	status, e := f.ProposalStatus(child.ID)
	must(t, e)
	if len(status.Authorizations) != 1 || len(status.Authorizations[0].Runs) != 1 || *status.Authorizations[0].Runs[0].Result != *made {
		t.Fatal(status)
	}
	if _, e = f.ReadPreview(child.ID, 1); e != nil {
		t.Fatal(e)
	}
}

// The scripts of a job ended before its parent was quarantined. The job is
// settled by its own archive and preview, and nothing starts again.
func TestQuarantinedWhileRunning(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	p := f.propose(t, codeInput(f, f.change(t, map[string]string{edited: f.script(t, `key == "`+target+`"`)}), "group", target))
	f.allowAll(t, p)
	parent := f.execute(t, f.authorize(t, p), 613)
	child := f.propose(t, input(parent.Run, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"}))
	req := f.authorize(t, child)
	opt := RunOptions{Deterministic: true, Random: "none"}
	f.interrupt = stopAt("published")
	if _, e := f.RunWithOptions(req, opt); !errors.Is(e, errStopped) {
		t.Fatal(e)
	}
	save(t, filepath.Join(f.work, "quarantine", parent.Run+".json"), quarantine{parent.Run, parent.RunSHA256, "preview_mismatch", []string{stranger}})
	f.reopen(t)
	must(t, f.Jobs().Recover())
	j, e := f.Jobs().Get(jobs.ID(req.RequestID))
	must(t, e)
	if j.Outcome != "succeeded" || j.Receipt == nil || j.Receipt.Run == "" {
		t.Fatal(j.Exec, j.Outcome, j.Receipt)
	}
	r, e := f.RunWithOptions(req, opt)
	must(t, e)
	if r.Status != "succeeded" || r.Run != j.Receipt.Run {
		t.Fatal(r)
	}
	f.starts(t, "preview", "run", "preview", "run")
	if _, e = f.Levers(r.Run); !errors.Is(e, ErrQuarantine) {
		t.Fatal(e)
	}
}

// The base is quarantined after the job was registered, before its scripts
// start. The process that would start them gives everything back.
func TestQuarantinedBeforeStart(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	p := f.propose(t, codeInput(f, f.change(t, map[string]string{edited: f.script(t, `key == "`+target+`"`)}), "group", target))
	f.allowAll(t, p)
	file := filepath.Join(f.work, "quarantine", f.base+".json")
	block := func(stage string) {
		f.interrupt = func(at string) error {
			if at == stage {
				save(t, file, quarantine{f.base, p.Base.RunSHA256, "preview_mismatch", []string{stranger}})
			}
			return nil
		}
	}
	undone := func(request string) {
		t.Helper()
		f.reopen(t)
		must(t, f.Jobs().Recover())
		j, e := f.Jobs().Get(jobs.ID(request))
		must(t, e)
		if _, e = os.Lstat(filepath.Join(f.work, "jobs", j.ID, "started")); j.Exec != "abandoned" || !errors.Is(e, os.ErrNotExist) {
			t.Fatal(j.Exec, e)
		}
		if held := string(read(t, filepath.Join(f.work, "jobs", j.ID, "grant.json"))); !strings.Contains(held, `"revoked"`) {
			t.Fatal(held)
		}
		must(t, os.Remove(file))
	}
	block("intent")
	if v, e := f.PreviewRequest("look", p.ID); e == nil {
		t.Fatal(v)
	}
	undone("look")
	req := f.authorize(t, p)
	block("reserved-durable")
	if r, e := f.Run(req); e == nil && r.Status == "succeeded" {
		t.Fatal(r)
	}
	undone(req.RequestID)
	// The authorization allows one run, and that one is still free.
	req.RequestID = "second"
	r, e := f.Run(req)
	must(t, e)
	if r.Status != "succeeded" {
		t.Fatal(r)
	}
	f.starts(t, "preview", "run")
}

// A finished reuse is repeated as well. A new one is refused.
func TestQuarantinedReuse(t *testing.T) {
	t.Parallel()
	f := smallSweep(t)
	opt := RunOptions{Deterministic: true, Random: "none"}
	p := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"}))
	v, e := f.Preview(p.ID)
	must(t, e)
	a, e := f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: v.Version}}, 3)
	must(t, e)
	req := Request{Proposal: p.ID, Authorization: a.ID, RequestID: "first", RequestedBy: "tester"}
	_, e = f.RunWithOptions(req, opt)
	must(t, e)
	req.RequestID, opt.ReuseFrom = "again", jobs.ID("first")
	reused, e := f.RunWithOptions(req, opt)
	must(t, e)
	if reused.ReuseFrom == "" {
		t.Fatal(reused)
	}
	save(t, filepath.Join(f.work, "quarantine", f.base+".json"), quarantine{f.base, p.Base.RunSHA256, "preview_mismatch", []string{focus}})
	if r, e := f.RunWithOptions(req, opt); e != nil || *r != *reused {
		t.Fatal(r, e)
	}
	req.RequestID = "other"
	if _, e = f.RunWithOptions(req, opt); !errors.Is(e, ErrQuarantine) {
		t.Fatal(e)
	}
	if _, e = f.Jobs().Get(jobs.ID("other")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
}

// A plan made before its base was quarantined can still be shown, and what it
// finished can be repeated. It starts nothing more.
func TestQuarantinedSweepBase(t *testing.T) {
	t.Parallel()
	f := smallSweep(t)
	s, e := f.CreateSweepRequest("plan", f.base, "restore", "unit")
	must(t, e)
	a, e := f.Authorize("tester", "", []Item{{Sweep: s.ID}}, 1)
	must(t, e)
	done, e := f.RunSweep(s.ID, a.ID, "done")
	must(t, e)
	half, e := f.Authorize("tester", "again", []Item{{Sweep: s.ID}}, 1)
	must(t, e)
	f.interrupt = stopAt("published")
	if _, e = f.RunSweep(s.ID, half.ID, "half"); !errors.Is(e, errStopped) {
		t.Fatal(e)
	}
	f.reopen(t)
	save(t, filepath.Join(f.work, "quarantine", f.base+".json"), quarantine{f.base, s.Base.RunSHA256, "preview_mismatch", []string{focus}})
	started := func() int {
		names, e := filepath.Glob(filepath.Join(f.work, "jobs", "*", "started"))
		must(t, e)
		return len(names)
	}
	before := started()
	// A lost slot of a finished key comes back, and holds nobody up.
	slots, e := filepath.Glob(filepath.Join(f.work, "authorizations", a.ID, "uses/0/*"))
	must(t, e)
	was := read(t, slots[0])
	must(t, os.Remove(slots[0]))
	f.reopen(t)
	must(t, f.Jobs().Recover())
	if _, e = f.Preview("prop-none"); errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if now, e := os.ReadFile(slots[0]); e != nil || !bytes.Equal(now, was) {
		t.Fatal("slot", string(now), e)
	}
	if same, e := f.CreateSweepRequest("plan", f.base, "restore", "unit"); e != nil || same.SweepSHA256 != s.SweepSHA256 {
		t.Fatal(e)
	}
	if same, e := f.RunSweep(s.ID, a.ID, "done"); e != nil || same.SummarySHA256 != done.SummarySHA256 || same.Version != done.Version {
		t.Fatal(same, e)
	}
	summaries := func() int {
		names, e := filepath.Glob(filepath.Join(f.work, "sweeps", s.ID, "summary-*.json"))
		must(t, e)
		return len(names)
	}
	count := summaries()
	if _, e = f.Summary(s.ID, a.ID); !errors.Is(e, ErrQuarantine) || summaries() != count {
		t.Fatal("summary", e, summaries())
	}
	for _, x := range [][2]string{{a.ID, "late"}, {half.ID, "half"}} {
		if _, e = f.RunSweep(s.ID, x[0], x[1]); !errors.Is(e, ErrQuarantine) {
			t.Fatal(x[1], e)
		}
	}
	if _, e = os.Lstat(filepath.Join(f.work, "requests/late.json")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("registered", e)
	}
	if n := started(); n != before {
		t.Fatal("started", n-before)
	}
	if _, e = f.CreateSweepRequest("another", f.base, "restore", "unit"); !errors.Is(e, ErrQuarantine) {
		t.Fatal(e)
	}
	if _, e = f.Authorize("tester", "", []Item{{Sweep: s.ID}}, 1); !errors.Is(e, ErrQuarantine) {
		t.Fatal(e)
	}
	got, e := f.LatestSweep(s.ID)
	must(t, e)
	if got.Sweep.SweepSHA256 != s.SweepSHA256 {
		t.Fatal(got)
	}
	_, e = f.ProposalStatuses()
	must(t, e)
}

// The rule comes from a file outside the study, which no condition records.
func TestCodeReuseOtherPreview(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	hidden := filepath.Join(t.TempDir(), "rule")
	rule := func(s string) { must(t, os.WriteFile(hidden, []byte(s), 0600)) }
	p := f.propose(t, codeInput(f, f.change(t, map[string]string{edited: f.script(t, fmt.Sprintf(`key == %q and open(%q).read() == "all"`, target, hidden))}), "group", target))
	f.allowAll(t, p)
	opt := RunOptions{Deterministic: true, Random: "none"}
	auths := map[string]Request{}
	look := func(name string) *Preview {
		t.Helper()
		v, e := f.Preview(p.ID)
		must(t, e)
		if !v.InScope {
			t.Fatal(v.Outside)
		}
		a, e := f.Authorize("tester", name, []Item{{Proposal: p.ID, Version: v.Version}}, 3)
		must(t, e)
		auths[name] = Request{Proposal: p.ID, Authorization: a.ID, RequestedBy: "tester"}
		return v
	}
	send := func(auth, name, from string) (*Result, error) {
		req := auths[auth]
		req.RequestID = name
		x := opt
		if from != "" {
			x.ReuseFrom = jobs.ID(from)
		}
		return f.RunWithOptions(req, x)
	}
	rule("all")
	all := look("all")
	first, e := send("all", "first", "")
	must(t, e)
	checkCount(t, f.fixture, first, 613)

	rule("text")
	text := look("text")
	if maps.Equal(all.Outputs, text.Outputs) {
		t.Fatal("fixture mismatch")
	}
	if r, e := send("text", "claimed", "first"); !errors.Is(e, ErrConflict) {
		t.Fatal("reused another result", r, e)
	}
	// Nothing is offered either, so this one runs.
	second, e := send("text", "second", "")
	must(t, e)
	if second.Run == first.Run || second.Status != "succeeded" {
		t.Fatal(second)
	}
	f.starts(t, "preview", "run", "preview", "run")

	// Each authorization is offered the run that its own preview shows.
	rule("all")
	same := look("same")
	if same.Version == all.Version || !maps.Equal(all.Outputs, same.Outputs) {
		t.Fatal(same.Version, same.Outputs)
	}
	for auth, want := range map[string]*Result{"all": first, "text": second, "same": first} {
		r, e := send(auth, "offer-"+auth, "")
		if !errors.Is(e, jobs.ErrDuplicate) || r.Run != want.Run {
			t.Fatal(auth, r, e)
		}
	}
	reused, e := send("same", "reused", "first")
	must(t, e)
	if reused.Run != first.Run || reused.ReuseFrom != jobs.ID("first") {
		t.Fatal(reused)
	}
	again, e := send("same", "reused", "first")
	must(t, e)
	if *again != *reused {
		t.Fatal(again)
	}

	// A reuse recorded without this check is refused when it is read.
	j, e := f.Jobs().Get(jobs.ID("reused"))
	must(t, e)
	x, e := decodeRun(j)
	must(t, e)
	x.Authorization = auths["text"].Authorization
	x.Preview = baseline.PreviewBinding{Version: text.Version, SHA256: hash(encode(text))}
	j.Args = encode(x)
	must(t, os.WriteFile(filepath.Join(f.work, "requests/reused.json"), encode(j.Binding), 0600))
	must(t, os.WriteFile(filepath.Join(f.work, "jobs", j.ID, "job.json"), encode(j), 0600))
	if r, e := f.Jobs().Get(j.ID); !errors.Is(e, ErrStale) {
		t.Fatal("read another result", r, e)
	}
	if r, e := send("text", "reused", "first"); e == nil {
		t.Fatal("replayed another result", r)
	}
	_, e = f.ProposalStatuses()
	must(t, e)

	// The runs themselves are as good as before.
	for auth, r := range map[string]*Result{"all": first, "text": second} {
		must(t, f.CheckQuarantine(r.Run))
		got, e := send(auth, map[string]string{"all": "first", "text": "second"}[auth], "")
		must(t, e)
		if *got != *r {
			t.Fatal(got)
		}
	}
	f.starts(t, "preview", "run", "preview", "run", "preview")
}

// The change can be replaced after it was checked and before it is granted.
func TestCodeGrantBytes(t *testing.T) {
	t.Parallel()
	f := codeSetup(t)
	code := f.change(t, map[string]string{edited: f.script(t, `key == "`+target+`"`)})
	in := codeInput(f, code, "group", target)
	proposed := f.propose(t, in)
	want := f.object(t, proposed)
	file := filepath.Join(f.work, "code_changes", code.ID+".json")
	raw := read(t, file)
	other := f.change(t, map[string]string{edited: f.script(t, "True"), "scripts/more.py": "print(1)\n"})
	for name, text := range map[string][]byte{
		"diff":  bytes.Replace(raw, []byte("synthetic"), []byte("another"), 1),
		"files": read(t, filepath.Join(f.work, "code_changes", other.ID+".json")),
		"none":  nil,
	} {
		t.Run(name, func(t *testing.T) {
			defer func() { must(t, os.WriteFile(file, raw, 0600)) }()
			f.allow(t, grant("view", "preview", want))
			p, b, e := f.checked(proposed.ID)
			must(t, e)
			must(t, os.Remove(file))
			if text != nil {
				must(t, os.WriteFile(file, text, 0600))
			}
			for _, by := range []string{policy.Local(), sum([]byte("agent"))} {
				j := &jobs.Job{Binding: jobBinding("late", "preview", p.ID, p.ContentSHA256, nil)}
				j.Executor, j.CodeChange = by, p.Code.ID
				o, e := f.objectFor(j, p, b)
				if e != nil || !reflect.DeepEqual(o, want) {
					t.Error("another object", o, e)
				}
				// Nothing is granted for bytes that were not checked.
				unchecked := *p
				unchecked.change = nil
				if _, e = f.objectFor(j, &unchecked, b); !errors.Is(e, ErrStale) {
					t.Error(e)
				}
				if _, e = f.policyObject(j); !errors.Is(e, ErrStale) {
					t.Error("resolved a replaced change", e)
				}
			}
			ids, _, e := f.codeGrant("late", "preview", p, b)
			if e != nil || ids != "view" {
				t.Error(ids, e)
			}
			if text == nil {
				return
			}
			// A grant for the replacement does not cover the checked change.
			swapped, e := policy.ChangedObject(want, scriptsOf(b), text)
			must(t, e)
			f.allow(t, grant("view", "preview", swapped))
			if ids, _, e = f.codeGrant("late", "preview", p, b); !errors.Is(e, policy.ErrDenied) {
				t.Error("granted a replaced change", ids, e)
			}
		})
	}
	f.starts(t)
}
func scriptsOf(b *baseData) map[string]string {
	out := map[string]string{}
	for _, f := range b.manifest.Files {
		if f.Role == "script" {
			out[f.Path] = f.SHA256
		}
	}
	return out
}
