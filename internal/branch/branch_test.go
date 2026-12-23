package branch

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func read(t *testing.T, p string) []byte { t.Helper(); b, e := os.ReadFile(p); must(t, e); return b }
func save(t *testing.T, p string, v any) {
	t.Helper()
	b, e := json.Marshal(v)
	must(t, e)
	must(t, os.MkdirAll(filepath.Dir(p), 0700))
	must(t, os.WriteFile(p, b, 0600))
}
func sum(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

type fixture struct {
	*Dispatcher
	runs, work, base string
}

// Share only the pristine P01 archive. Each test gets an independent
// writable copy and workspace, including for the corruption cases.
var originals sync.Map

type original struct {
	sync.Mutex
	id    string
	files fstest.MapFS
}

func setup(t *testing.T, study, name string, edit func(string)) *fixture {
	t.Helper()
	for _, bin := range []string{"/usr/bin/python3", "Rscript"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Fatalf("required %s: %v", bin, err)
		}
	}
	tmp := t.TempDir()
	f := &fixture{runs: filepath.Join(tmp, "runs"), work: filepath.Join(tmp, "work")}
	var err error
	if edit == nil {
		value, _ := originals.LoadOrStore(study+"/"+name, new(original))
		o := value.(*original)
		o.Lock()
		defer o.Unlock()
		if o.files == nil {
			f.generate(t, tmp, study, name, nil)
			files := fstest.MapFS{}
			must(t, filepath.WalkDir(f.runs, func(p string, de os.DirEntry, e error) error {
				if e != nil || p == f.runs {
					return e
				}
				rel, err := filepath.Rel(f.runs, p)
				if err != nil {
					return err
				}
				item := &fstest.MapFile{Mode: de.Type() | 0600}
				if !de.IsDir() {
					item.Data = read(t, p)
				}
				files[rel] = item
				return nil
			}))
			o.files, o.id = files, f.base
		} else {
			must(t, os.CopyFS(f.runs, o.files))
			f.base = o.id
		}
	} else {
		f.generate(t, tmp, study, name, edit)
	}
	must(t, os.Mkdir(f.work, 0700))
	f.Dispatcher, err = Open(f.runs, f.work)
	must(t, err)
	t.Cleanup(f.Close)
	return f
}
func (f *fixture) generate(t *testing.T, tmp, study, name string, edit func(string)) {
	t.Helper()
	src := filepath.Join(tmp, "src")
	must(t, os.CopyFS(src, os.DirFS("../../examples/p02-three-maps")))
	if edit != nil {
		edit(src)
	}
	line, code, err := baseline.Run(filepath.Join(src, study, name+".manifest.json"), f.runs)
	must(t, err)
	if code != 0 {
		t.Fatalf("base %s exit %d", line, code)
	}
	f.base = strings.Fields(line)[1]
	must(t, os.RemoveAll(src))
}
func (f *fixture) selection(t *testing.T, keys ...string) string {
	r := lineage.Open(filepath.Join(f.runs, f.base))
	var items []any
	for _, key := range keys {
		v, e := r.Record(key)
		must(t, e)
		items = append(items, map[string]any{"run": f.base, "record": key, "start": 0, "end": 1, "text": string([]rune(*v.Text)[:1]), "record_sha256": sum([]byte(*v.Text)), "unit": v.Unit, "state": "ok", "path_up": v.PathUp, "stop": v.Stop, "source": v.Source, "rule_version": v.Membership.RuleVersion, "label_version": v.Membership.LabelVersion})
	}
	req := sum([]byte(strings.Join(keys, ",")))[:32]
	id := "sel-" + sum([]byte(f.base + "\n" + req))[:32]
	save(t, filepath.Join(f.work, "selections", id, "selection.json"), map[string]any{"schema": "ariadne.selection/v1", "id": id, "context": lineage.Context{Study: r.Declaration.Study.ID, Branch: r.Declaration.Branch.ID, Run: f.base, Map: "tree", Object: lineage.Object{Kind: "coefficient", ID: "x"}, Sample: []string{}}, "request_id": req, "items": items, "synthetic": true, "question": r.Declaration.Study.Question, "note": "合成", "status": "ok", "created_at": time.Now().UTC()})
	return id
}

const focus = "08-2025-05"

func input(base, scope, sel string, c Change) Input {
	p := Input{RequestID: sum([]byte(base + scope + sel + c.Lever))[:32], Base: Base{Run: base}, Scope: scope, Changes: []Change{c}, Reason: "保留原话", Label: "合成", Purpose: "核对", CreatedBy: "test"}
	if sel != "" {
		p.Selection = &Reference{ID: sel}
	}
	return p
}
func (f *fixture) propose(t *testing.T, in Input) *Proposal {
	t.Helper()
	p, e := f.Propose(in)
	must(t, e)
	return p
}
func (f *fixture) authorize(t *testing.T, p *Proposal) Request {
	t.Helper()
	v, e := f.Preview(p.ID)
	must(t, e)
	if !v.InScope {
		t.Fatalf("preview: %+v", v)
	}
	a, e := f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: v.Version}}, 1)
	must(t, e)
	return Request{Proposal: p.ID, Authorization: a.ID, RequestID: p.RequestID, RequestedBy: "tester"}
}
func (f *fixture) execute(t *testing.T, req Request, count int) *Result {
	t.Helper()
	res, e := f.Run(req)
	must(t, e)
	if res.Status != "succeeded" {
		t.Fatalf("derived: %+v", res)
	}
	return checkCount(t, f, res, count)
}
func checkCount(t *testing.T, f *fixture, res *Result, count int) *Result {
	dir := filepath.Join(f.runs, res.Run)
	r := lineage.Open(dir)
	c, e := r.Coefficient()
	must(t, e)
	n := 0
	for _, u := range c.Units {
		if u.Kept != nil {
			n += *u.Kept
		}
	}
	if count > 0 && n != count {
		t.Fatalf("kept=%d want %d", n, count)
	}
	return res
}
func denied(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected refusal")
	}
}
func TestScopeAndIdentity(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	sel := f.selection(t, "c00650", "c00638")
	group := Change{Lever: "restore", Add: []string{focus}}
	global := Change{Lever: "dedupe", Old: "text", New: "all"}
	for name, changes := range map[string][]Change{"global": {group, global}, "wrongUnit": {{Lever: "restore", Add: []string{"01-2025-05"}}}, "empty": {{Lever: "restore"}}, "wrongBase": {{Lever: "restore", Base: []string{focus}, Add: []string{focus}}}, "unselected": {{Lever: "restore_record", Add: []string{"c00651"}}}} {
		t.Run(name, func(t *testing.T) {
			in := input(f.base, "group", sel, group)
			in.Changes = changes
			if name == "unselected" {
				in.Scope = "record"
			}
			_, e := f.Propose(in)
			denied(t, e)
		})
	}
	in := input(f.base, "group", sel, group)
	answers := map[string]Answer{}
	for _, q := range []string{"duplicate_capture", "same_account", "same_event", "same_phenomenon", "original_speaker", "text_source"} {
		answers[q] = Answer{Value: "undetermined", Basis: "缺原始凭证"}
	}
	j := JudgmentInput{Selection: sel, Answers: answers, MissingEvidence: []string{"独立记录"}}
	v, e := f.Judge(j)
	must(t, e)
	if len(v.MatchingFields) == 0 || len(v.ConflictingFields) == 0 {
		t.Fatal("missing facts")
	}
	in.Judgment = &Reference{ID: v.ID, Version: 1}
	other := in
	other.Selection = &Reference{ID: f.selection(t, "c00650")}
	_, e = f.Propose(other)
	denied(t, e)
	p := f.propose(t, in)
	again := f.propose(t, in)
	if again.ID != p.ID || again.CreatedAt != p.CreatedAt {
		t.Fatal("not idempotent")
	}
	in.Reason += "改"
	_, e = f.Propose(in)
	denied(t, e)
	_, e = f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: 1}}, 1)
	denied(t, e)
	_, e = f.Run(Request{Proposal: p.ID, RequestID: "no-auth"})
	denied(t, e)
	req := f.authorize(t, p)
	j.Supersedes = 1
	j.MissingEvidence = []string{"新证据"}
	v2, e := f.Judge(j)
	must(t, e)
	if v2.Version != 2 {
		t.Fatal(v2)
	}
	res := f.execute(t, req, 0)
	_, e = f.Adopt(p.ID, res.Run, "tester")
	must(t, e)
	req.RequestID = "other"
	_, e = f.Run(req)
	denied(t, e)
	if len(bytes.Split(bytes.TrimSpace(read(t, filepath.Join(f.work, "refusals.jsonl"))), []byte("\n"))) < 8 {
		t.Fatal("refusals missing")
	}
}
func TestRestoreAndGates(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	sel := f.selection(t, "c00650")
	p := f.propose(t, input(f.base, "record", sel, Change{Lever: "restore_record", Add: []string{"c00650"}}))
	req := f.authorize(t, p)
	for _, sub := range []string{"source/" + p.ContentSHA256, "previews/1"} {
		m := filepath.Join(f.work, "proposals", p.ID, sub, "manifest.json")
		blocked := filepath.Join(t.TempDir(), "blocked")
		_, code, e := baseline.Run(m, blocked)
		if e == nil || code != 2 {
			t.Fatal("gate", m)
		}
		if _, e = os.Stat(blocked); !os.IsNotExist(e) {
			t.Fatal("created runs")
		}
	}
	res := f.execute(t, req, 577)
	dir := filepath.Join(f.runs, res.Run)
	r := lineage.Open(dir)
	u, e := r.Unit(focus)
	must(t, e)
	if u.Status != "verified" || u.Numerator.Value != "2" || u.Denominator.Value != "13" || !slices.Contains(u.Denominator.Members, "c00638") {
		t.Fatal(u)
	}
	v, e := r.Record("c00650")
	must(t, e)
	if v.Stop != nil || !*v.Participates {
		t.Fatal(v)
	}
	before := read(t, filepath.Join(f.runs, "RECEIPTS.jsonl"))
	_, e = baseline.Compare(dir, io.Discard)
	denied(t, e)
	denied(t, baseline.Accept(dir, "test", "test", io.Discard))
	if !bytes.Equal(before, read(t, filepath.Join(f.runs, "RECEIPTS.jsonl"))) {
		t.Fatal("receipt changed")
	}
	for _, file := range []string{"comparison.json", "acceptance.json"} {
		if _, e = os.Stat(filepath.Join(dir, file)); !os.IsNotExist(e) {
			t.Fatal(file)
		}
	}
	a, e := f.Adopt(p.ID, res.Run, "tester")
	must(t, e)
	if a.Status != "adopted" || a.Batch != "pass" {
		t.Fatal(a)
	}
	class := f.propose(t, input(f.base, "class", sel, Change{Lever: "restore", Add: []string{"08-2025-03", "08-2025-04", focus, "08-2025-06"}}))
	c := f.authorize(t, class)
	c.RequestID = req.RequestID
	_, e = f.Run(c)
	denied(t, e)
	c.RequestID = "class"
	f.execute(t, c, 624)
	product := f.propose(t, input(f.base, "product", sel, Change{Lever: "exclude_product", Add: []string{"08"}}))
	prev, e := f.Preview(product.ID)
	must(t, e)
	if len(prev.Sample.Removed) != 4 || !prev.InScope {
		t.Fatal(prev.Sample)
	}
}
func TestExistingRestore(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "restore-one", nil)
	r := lineage.Open(filepath.Join(f.runs, f.base))
	u, e := r.Unit("01-2025-05")
	must(t, e)
	in := input(f.base, "group", f.selection(t, u.Members[0].Key), Change{Lever: "restore", Base: []string{focus}, Add: []string{u.Unit}, Remove: []string{focus}})
	_, e = f.Propose(in)
	denied(t, e)
	in.Changes[0].Remove = nil
	f.execute(t, f.authorize(t, f.propose(t, in)), 613)
}

// A run that could not start says which program is missing.
func TestMissingProgram(t *testing.T) {
	f := setup(t, "v86", "merge", nil)
	req := f.authorize(t, f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "merge", New: "keep"})))
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin") // without the folder that holds R
	r, e := f.Run(req)
	must(t, e)
	if r.Status != "refused" || r.Refusal != "missing_program Rscript" {
		t.Fatal(r)
	}
	states, e := f.ProposalStatuses()
	must(t, e)
	kept := states[0].Authorizations[0].Runs[0].Result
	if *kept != *r {
		t.Fatal("read back", kept)
	}
	// A result that was stored without the reason still counts.
	slot := filepath.Join(f.work, states[0].Authorizations[0].Runs[0].use())
	must(t, os.WriteFile(slot, bytes.Replace(read(t, slot), []byte(`,"refusal":"`+r.Refusal+`"`), nil, 1), 0o600))
	states, e = f.ProposalStatuses()
	must(t, e)
	if len(states[0].Authorizations[0].Runs) != 1 {
		t.Fatal(states)
	}
}

func TestDefinitionAndGap(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	a := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "merge", New: "keep"}))
	b := f.propose(t, input(f.base, "definition", "", Change{Lever: "definition", Old: "a", New: "b"}))
	res := f.execute(t, f.authorize(t, b), 0)
	r := lineage.Open(filepath.Join(f.runs, res.Run))
	u, e := r.Unit("01-2025-03")
	must(t, e)
	if u.Numerator.Value != "1" || u.Denominator.Value != "7" || u.Status != "verified" {
		t.Fatal(u)
	}
	v, e := r.Record("c00002")
	must(t, e)
	if v.Membership.LabelState != "undetermined" || *v.Participates {
		t.Fatal(v)
	}
	in := input(f.base, "cell", "", Change{})
	in.Changes = nil
	in.Parents = []string{a.ID, b.ID}
	p := f.propose(t, in)
	req := f.authorize(t, p)
	gap, e := f.Run(req)
	must(t, e)
	if gap.Status != "failed" || !strings.Contains(gap.Gap, "c00002") {
		t.Fatal(gap)
	}
	run, e := baseline.OpenVerified(filepath.Join(f.runs, gap.Run))
	must(t, e)
	defer run.Close()
	st := run.Record.Steps[0].Stages[0]
	stderr, e := run.Evidence(st.Stderr)
	must(t, e)
	if *st.ExitCode != 3 || !bytes.Contains(stderr, []byte(gap.Gap)) {
		t.Fatal(st, string(stderr))
	}
	ledger := filepath.Join(f.runs, "RECEIPTS.jsonl")
	before := read(t, ledger)
	file := filepath.Join(f.work, Binding{Authorization: req.Authorization, RequestID: req.RequestID}.use())
	raw := read(t, file)
	for _, field := range []string{"status", "run", "run_sha256"} {
		t.Run(field, func(t *testing.T) {
			var use Reservation
			must(t, json.Unmarshal(raw, &use))
			switch field {
			case "status":
				use.Result.Status = "succeeded"
			case "run":
				use.Result.Run = f.base
			case "run_sha256":
				use.Result.RunSHA256 = strings.Repeat("0", 64)
			}
			save(t, file, use)
			got, err := f.Run(req)
			if err == nil && *got != *gap {
				t.Errorf("trusted altered %s, status=%s", field, got.Status)
			}
			if !bytes.Equal(before, read(t, ledger)) {
				t.Error("reran gap")
			}
			must(t, os.WriteFile(file, raw, 0600))
		})
	}
	again, e := f.Run(req)
	must(t, e)
	if *again != *gap {
		t.Fatal(again)
	}
}
func TestLockProcess(t *testing.T) {
	if w := os.Getenv("BRANCH_LOCK_FIXTURE"); w != "" {
		d, e := Open(filepath.Join(w, "runs"), filepath.Join(w, "work"))
		must(t, e)
		lock, e := d.lock()
		must(t, e)
		defer lock.Close()
		must(t, os.WriteFile(filepath.Join(w, "ready"), nil, 0600))
		time.Sleep(time.Minute)
		return
	}
	tmp := t.TempDir()
	for _, p := range []string{"runs", "work"} {
		must(t, os.Mkdir(filepath.Join(tmp, p), 0700))
	}
	bin, e := os.Executable()
	must(t, e)
	cmd := exec.Command(bin, "-test.run=^TestLockProcess$")
	cmd.Env = append(os.Environ(), "BRANCH_LOCK_FIXTURE="+tmp)
	must(t, cmd.Start())
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	for i := 0; ; i++ {
		if _, e := os.Stat(filepath.Join(tmp, "ready")); e == nil {
			break
		}
		if i > 500 {
			t.Fatal("lock timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
	must(t, cmd.Process.Kill())
	_ = cmd.Wait()
	d, e := Open(filepath.Join(tmp, "runs"), filepath.Join(tmp, "work"))
	must(t, e)
	defer d.Close()
	done := make(chan error, 1)
	go func() {
		l, e := d.lock()
		if e == nil {
			l.Close()
		}
		done <- e
	}()
	select {
	case e := <-done:
		must(t, e)
	case <-time.After(5 * time.Second):
		t.Fatal("lock not released")
	}
}
func TestConcurrentCLI(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	req := f.authorize(t, f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "merge", New: "keep"})))
	// Keep only the executable and Go build temporaries beside the test
	// binary on an executable volume. Both CLI processes use the original fixture.
	exe, e := os.Executable()
	must(t, e)
	dir, e := os.MkdirTemp(filepath.Dir(exe), "cli-")
	must(t, e)
	t.Cleanup(func() { must(t, os.RemoveAll(dir)) })
	bin := filepath.Join(dir, "ariadne")
	cmd := exec.Command("go", "build", "-o", bin, "../../cmd/ariadne")
	cmd.Env = append(os.Environ(), "GOTMPDIR="+dir)
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
	codes := make(chan int, 2)
	for _, id := range []string{"one", "two"} {
		go func() {
			cmd := exec.CommandContext(t.Context(), bin, "branch", "run", "-runs", f.runs, "-workspace", f.work, "-proposal", req.Proposal, "-authorization", req.Authorization, "-request-id", id, "-by", "test")
			b, e := cmd.CombinedOutput()
			var x *exec.ExitError
			if e != nil && !errors.As(e, &x) {
				t.Error(e, string(b))
				codes <- 99
				return
			}
			codes <- cmd.ProcessState.ExitCode()
		}()
	}
	got := []int{<-codes, <-codes}
	slices.Sort(got)
	if !slices.Equal(got, []int{0, 2}) {
		t.Fatal(got)
	}
	if bytes.Count(read(t, filepath.Join(f.runs, "RECEIPTS.jsonl")), []byte(`"type":"run"`)) != 2 || !bytes.Contains(read(t, filepath.Join(f.work, "refusals.jsonl")), []byte(ErrUnauthorized.Error())) {
		t.Fatal("expected a single derived run and a quota refusal")
	}
}
func TestFullSweep(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	s, e := f.CreateSweep(f.base, "restore", "unit")
	must(t, e)
	if len(s.Entries) != 48 {
		t.Fatal(len(s.Entries))
	}
	_, e = f.RunSweep(s.ID, "", "missing")
	denied(t, e)
	_, e = f.Authorize("tester", "", []Item{{Sweep: s.ID}}, 2)
	denied(t, e)
	_, e = f.Authorize("tester", "", []Item{s.Entries[0].Item}, 1)
	denied(t, e)
	none, e := f.Summary(s.ID, "")
	must(t, e)
	if none.Status != "not_run" || len(none.Unrun) != 48 {
		t.Fatal(none.Status)
	}
	a, e := f.Authorize("tester", "", []Item{{Sweep: s.ID}}, 1)
	must(t, e)
	independent := f.authorize(t, f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"})))
	f.interrupt = func(stage string) error {
		if stage == "registered" {
			var side Binding
			data, err := os.ReadFile(filepath.Join(f.work, "sweeps", s.ID, "requests", "scan.json"))
			if err != nil || json.Unmarshal(data, &side) != nil || side != s.binding(a.ID, "scan") {
				t.Error("missing or wrong transport binding at first key")
			}
		}
		if stage == "published" {
			return errors.New("stop after first key")
		}
		return nil
	}
	_, e = f.RunSweep(s.ID, a.ID, "scan")
	denied(t, e)
	f.interrupt = nil
	ledger := filepath.Join(f.runs, "RECEIPTS.jsonl")
	t.Run("missingScanRegistration", func(t *testing.T) {
		p := filepath.Join(f.work, "requests", "scan.json")
		original := read(t, p)
		must(t, os.Remove(p))
		before := read(t, ledger)
		independent.RequestID = "scan"
		_, err := f.Run(independent)
		if !errors.Is(err, ErrConflict) || !bytes.Equal(before, read(t, ledger)) {
			t.Errorf("scan rebound before summary: %v", err)
		}
		if !bytes.Equal(read(t, p), original) {
			t.Error("scan binding not restored")
		}
	})
	partial, e := f.Summary(s.ID, a.ID)
	must(t, e)
	if partial.Status != "partial" || len(partial.Rows) != 1 || len(partial.Unrun) != 47 {
		t.Fatal(partial.Status)
	}
	// The next key's request is registered but not reserved. A new
	// transport must still be able to finish this key exactly once.
	f.interrupt = stopAt("registered")
	_, e = f.RunSweep(s.ID, a.ID, "pending")
	if !errors.Is(e, errStopped) {
		t.Fatalf("expected interrupted key registration: %v", e)
	}
	f.interrupt = nil
	f.reopen(t)
	f.interrupt = stopAt("summary-writing")
	_, e = f.RunSweep(s.ID, a.ID, "resume")
	if !errors.Is(e, errStopped) {
		t.Errorf("summary interrupted: got %v", e)
	}
	dir := filepath.Join(f.work, "sweeps", s.ID)
	if _, err := os.Stat(filepath.Join(dir, "summary-3.json")); !os.IsNotExist(err) {
		t.Error("interrupted summary visible")
	}
	if data, err := os.ReadFile(filepath.Join(dir, ".tmp-summary-3.json")); err != nil || len(data) == 0 || json.Valid(data) {
		t.Error("expected a torn temporary summary")
	}
	f.interrupt = nil
	f.reopen(t)
	before := read(t, ledger)
	summary, e := f.RunSweep(s.ID, a.ID, "resume")
	must(t, e)
	if summary.Status != "complete" || len(summary.Rows) != 48 {
		t.Fatal(summary.Status, len(summary.Rows))
	}
	changed := 0
	seen := map[string]bool{}
	for _, r := range summary.Rows {
		if r.Changed {
			changed++
		}
		if seen[r.Run] || r.Reversed || r.Status != "succeeded" {
			t.Fatal(r)
		}
		seen[r.Run] = true
	}
	if changed != 42 {
		t.Fatal(changed)
	}
	replayed, e := f.RunSweep(s.ID, a.ID, "resume")
	must(t, e)
	if replayed.SummarySHA256 != summary.SummarySHA256 || replayed.Version != summary.Version {
		t.Fatal("retry created another summary", replayed.Version)
	}
	if !bytes.Equal(before, read(t, ledger)) {
		t.Fatal("repeated sweep")
	}
	uses, e := list(f.Dispatcher.work, Binding{Authorization: a.ID}.uses())
	must(t, e)
	if len(uses) != 48 || len(a.Items) != 1 || summary.Version != 3 || bytes.Count(before, []byte(`"type":"run"`)) != 49 {
		t.Error(len(uses), len(a.Items), summary.Version)
	}
	for _, entry := range s.Entries {
		if entry.Version != 1 || !slices.Contains(uses, entry.Key+".json") {
			t.Fatal(entry)
		}
	}
	t.Run("staleEvidence", func(t *testing.T) {
		file := filepath.Join(f.runs, summary.Rows[0].Run, "outputs/out/product_month.csv")
		original := read(t, file)
		must(t, os.WriteFile(file, append(original, '!'), 0600))
		stale, err := f.RunSweep(s.ID, a.ID, "resume")
		must(t, os.WriteFile(file, original, 0600))
		if err == nil && stale.Status == "complete" {
			t.Error("tampered sweep replayed as complete")
		}
		if !bytes.Equal(before, read(t, ledger)) {
			t.Error("replayed a key")
		}
	})
	t.Run("originalID", func(t *testing.T) {
		independent.RequestID = "scan"
		if _, err := f.Run(independent); !errors.Is(err, ErrConflict) || !bytes.Equal(before, read(t, ledger)) {
			t.Errorf("scan rebound after resume: %v", err)
		}
	})
	t.Run("resumeID", func(t *testing.T) {
		req := f.authorize(t, f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"})))
		req.RequestID = "resume"
		_, err := f.Run(req)
		if !errors.Is(err, ErrConflict) || !bytes.Equal(before, read(t, ledger)) {
			t.Errorf("resume ID rebound: %v", err)
		}
	})
	t.Run("missingResumeRegistration", func(t *testing.T) {
		path := filepath.Join(f.work, "requests", "resume.json")
		original := read(t, path)
		must(t, os.Remove(path))
		req := f.authorize(t, f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"})))
		req.RequestID = "resume"
		_, err := f.Run(req)
		if !errors.Is(err, ErrConflict) || !bytes.Equal(before, read(t, ledger)) {
			t.Errorf("missing sweep registration allowed reuse: %v", err)
		}
		if err == nil {
			return
		}
		if !bytes.Equal(original, read(t, path)) {
			t.Error("sweep registration not restored")
		}
	})
	t.Run("truncatedSummary", func(t *testing.T) {
		name := filepath.Join(f.work, "sweeps", s.ID, "summary-4.json")
		must(t, os.WriteFile(name, []byte("{"), 0600))
		prev := read(t, filepath.Join(filepath.Dir(name), "summary-3.json"))
		fresh, err := f.RunSweep(s.ID, a.ID, "other")
		if err != nil || fresh.Version != 5 || fresh.Status != "complete" {
			t.Fatalf("incomplete version blocked recovery: %v", err)
		}
		if !bytes.Equal(before, read(t, ledger)) {
			t.Error("truncated summary caused a rerun")
		}
		for version, want := range map[int][]string{3: {"scan", "pending", "resume"}, 5: {"scan", "pending", "resume", "other"}} {
			var disk map[string]json.RawMessage
			must(t, json.Unmarshal(read(t, filepath.Join(dir, fmt.Sprintf("summary-%d.json", version))), &disk))
			var ids []string
			if json.Unmarshal(disk["request_ids"], &ids) != nil || !slices.Equal(ids, want) {
				t.Errorf("summary-%d request_ids=%v want %v", version, ids, want)
			}
		}
		replay, err := f.RunSweep(s.ID, a.ID, "resume")
		must(t, err)
		if replay.Version != 3 || replay.SummarySHA256 != summary.SummarySHA256 {
			t.Error("changed old summary")
		}
		after, err := list(f.Dispatcher.work, Binding{Authorization: a.ID}.uses())
		must(t, err)
		if !slices.Equal(after, uses) || len(after) != 48 || !bytes.Equal(before, read(t, ledger)) || bytes.Count(before, []byte(`"type":"run"`)) != 49 {
			t.Error("replay changed quota or run count")
		}
		if !bytes.Equal(prev, read(t, filepath.Join(filepath.Dir(name), "summary-3.json"))) {
			t.Fatal("overwrote summary")
		}
	})
}
