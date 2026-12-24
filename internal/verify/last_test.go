package verify

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// A standard judges what was locked. What came of other data, or of an analysis
// with another name, meets none, whatever it says.
func TestOnlyWhatWasLockedIsJudged(t *testing.T) {
	for _, other := range []string{"data", "name"} {
		l, a, _, c := three(t)
		in := l.inside(a).inputs(l.inside(a).Arms[0])
		if other == "data" {
			in.Snapshot = *l.inside(c).Data.Snapshot
		} else {
			in.Analysis = l.analysis("copy", "y", "fast")
		}
		l.wrong = &in
		l.begin(a, l.grant(a, "main"), "job")
		l.end("job", "2")
		l.pass(time.Hour)
		l.acknowledge(a)
		r, err := l.uncover(a)
		must(t, err)
		if o := r.Outcomes[0]; o.Criteria[0].Met != nil || o.Criteria[0].Order != Before || !slices.ContainsFunc(o.Deviations, func(d Deviation) bool { return d.Kind == "settings" }) {
			t.Error(other, text(t, o))
		}
		if y := l.revise(a, l.cites(a, 1, "k1"), false); y.Cites[0].Met != nil || y.Kind == CriteriaMet {
			t.Error(other, text(t, y))
		}
		_, err = l.Decide(study, me, DecideRequest{RequestID: l.id(), Kind: "criterion_confirmed", Protocol: "a", Version: 1, Criterion: &l.cites(a, 1, "k2")[0], Value: true, Reason: "yes"})
		if !errors.Is(err, ErrPhase) {
			t.Error(other, "confirmed:", err)
		}
	}
}

// Data that another package keeps closed stay so when a run was given them by
// mistake. The refusal is the one of any other set, and the same for every run.
func TestDataThatWereUsedMayBeSealed(t *testing.T) {
	said := map[string]bool{}
	for _, estimate := range []string{"2", ""} {
		l, a, _, c := three(t)
		used := *l.inside(c).Data.Snapshot
		l.wrong = ptr(l.inside(c).inputs(l.inside(c).Arms[0]))
		l.begin(a, l.grant(a, "main"), "job")
		l.end("job", estimate)
		l.sealed[used.ID] = "sealed_set"
		ask := func() (out []error) {
			for _, scope := range []string{ScopeContent, ScopeStatus} {
				_, err := l.PreviewPeek(study, me, slot(a, "main-1"), scope)
				out = append(out, err)
			}
			_, err := l.Reveal(study, me, RevealRequest{l.id(), "a", 1, ""})
			return append(out, err)
		}
		for _, err := range ask() {
			is(t, err, ErrNotYet)
		}
		l.pass(time.Hour)
		l.acknowledge(a)
		clear(l.sealed)
		p, err := l.PreviewPeek(study, me, slot(a, "main-1"), ScopeContent)
		must(t, err)
		for _, sealed := range []refs.Ref{used, *l.inside(a).Data.Snapshot} {
			clear(l.sealed)
			l.sealed[sealed.ID] = "sealed_set"
			_, err = l.Peek(study, me, PeekRequest{l.id(), slot(a, "main-1"), ScopeContent, p.SHA256})
			for _, err := range append(ask(), err) {
				if !errors.Is(err, ErrSealedSet) {
					t.Fatalf("%q: %v", estimate, err)
				}
				said[err.Error()] = true
			}
		}
		if e := l.fit(a); len(e.Affected) != 0 || len(e.Status) != 0 {
			t.Error("a refused look is on record", text(t, e))
		}
		clear(l.sealed)
		_, err = l.peek(slot(a, "main-1"), ScopeContent)
		must(t, err)
	}
	if len(said) != 1 {
		t.Error("the refusals differ", said)
	}
}

// Without the record of a snapshot nobody knows what it was made of, so nothing
// that it kept closed is open.
func TestLostSnapshotStaysClosed(t *testing.T) {
	for _, how := range []string{"of a protocol", "of nobody", "changed", "with its token"} {
		l := fresh(t)
		s := l.source("data", "u1 u2", 1)
		d := l.domain("units", s)
		snapshot := l.snap(s, &d)
		if how != "of nobody" {
			l.locked("p", 0, l.plain(snapshot, l.analysis("an", "y", "fast")))
		}
		name := l.file("snapshots/" + study.Dir() + "/" + snapshot.ID)
		b, err := l.root().ReadFile(name)
		must(t, err)
		must(t, l.root().Remove(name))
		if how == "changed" {
			must(t, l.root().WriteFile(name, []byte(strings.Replace(string(b), `"id":"data"`, `"id":"else"`, 1)), 0600))
		}
		if how == "with its token" {
			id, err := tokenID(snapshot)
			must(t, err)
			must(t, l.root().Remove(l.file("/_tokens/"+id)))
		}
		for _, by := range []refs.Actor{me, bot} {
			v, err := l.Visibility(study, by, s)
			if !errors.Is(err, refs.ErrDamaged) || v.Mode != Sealed {
				t.Error(how, v, err)
			}
		}
	}
}

// Nor does the last version of a draft leave an older one in its place.
func TestLostDraftIsNoticed(t *testing.T) {
	for _, versions := range []int{1, 2, 3} {
		l := fresh(t)
		d := l.protocol("p")
		for n := range versions {
			l.put("p", n, d)
		}
		must(t, l.root().Remove(fmt.Sprintf("protocols/%s/p/v%d.json", study.Dir(), versions)))
		_, err := l.Store.List(study)
		is(t, err, refs.ErrDamaged)
		_, err = l.Page(study, "p", versions)
		is(t, err, refs.ErrDamaged)
		_, err = l.Save(study, me, SaveRequest{design.Head{RequestID: l.id(), ID: "p", BaseVersion: versions - 1}, d})
		is(t, err, refs.ErrDamaged)
	}
}

// A seat may have any name, and is not the researcher by that.
func TestSeatNamedResearcher(t *testing.T) {
	l := fresh(t)
	x := l.finished("p", "2")
	run := refs.Ref{Study: study, Kind: "run", ID: "run-job-p"}
	_, err := l.peek(slot(x, "main-1"), ScopeContent)
	must(t, err)
	_, err = l.peek(Item{Snapshot: l.inside(x).Data.Snapshot.ID}, ScopeContent)
	must(t, err)
	for _, r := range []refs.Ref{run, l.inside(x).source(l)} {
		if v, err := l.Visibility(study, me, r); err != nil || v.Mode != Full {
			t.Error(r.Kind, v, err)
		}
		if v, err := l.Visibility(study, refs.Assistant("job-1", "researcher"), r); err != nil || v.Mode != Sealed {
			t.Error(r.Kind, "opened for a seat", v, err)
		}
	}
}

// sealedFiles is all that a sealed copy is made of.
func (l *lab) sealedFiles() map[string]string {
	out := map[string]string{}
	for _, top := range []string{"sealed", "sealed-index", "snapshots"} {
		for name, content := range l.files(top) {
			if !strings.HasSuffix(name, ".lock") {
				out[name] = content
			}
		}
	}
	return out
}

// A request whose answer was lost finds what it stored. It takes nothing away.
func TestSealWhoseAnswerIsLost(t *testing.T) {
	l := fresh(t)
	s := l.source("data", "u1 u2", 1)
	d := l.domain("units", s)
	q := SealRequest{RequestID: "seal", Source: s, Domain: &d}
	first, err := l.Seal(study, me, q)
	must(t, err)
	before := l.sealedFiles()
	forget := func() {
		t.Helper()
		for name, content := range l.files("intents") {
			if strings.Contains(content, `"request_id":"seal"`) {
				must(t, l.root().Remove(name))
			}
		}
	}
	forget()
	again, err := l.Seal(study, me, q)
	if err != nil {
		t.Error(err)
	}
	equal(t, l.sealedFiles(), before)
	equal(t, again, first)
	if l.opened != 1 {
		t.Error("the data were read again")
	}
	forget()
	_, err = l.Seal(study, me, SealRequest{RequestID: "seal", Source: s, Columns: []string{"y"}})
	is(t, err, ErrConflict)
	equal(t, l.sealedFiles(), before)
	forget()
	record := l.file("snapshots/" + study.Dir())
	must(t, l.root().Remove(record))
	_, err = l.Seal(study, me, q)
	is(t, err, refs.ErrDamaged)
	delete(before, record)
	equal(t, l.sealedFiles(), before)
}

// What was put into place is taken away again when the change comes to nothing in
// the end.
func TestSealThatIsNotWritten(t *testing.T) {
	l := fresh(t)
	s := l.source("data", "u1 u2", 1)
	d := l.domain("units", s)
	taken := "snapshots/" + study.Dir() + "/snapshot-" + fs.Hash([]byte("seal"))[:16] + ".json"
	l.journal().Fault = func(at string) {
		if at == "prepared" {
			must(t, l.root().MkdirAll("snapshots/"+study.Dir(), 0700))
			must(t, l.root().WriteFile(taken, []byte("{}"), 0600))
		}
	}
	_, err := l.Seal(study, me, SealRequest{RequestID: "seal", Source: s, Domain: &d})
	is(t, err, refs.ErrDamaged)
	if c := l.copies(); len(c) != 0 || len(l.files("sealed-index")) != 0 {
		t.Error("left behind:", c)
	}
}

// Once the change is made, the copy stays, even if the rest has to wait.
func TestSealThatIsWrittenLater(t *testing.T) {
	l := fresh(t)
	s := l.source("data", "u1 u2", 1)
	l.snap(s, nil)
	dir := "snapshots/" + study.Dir()
	l.journal().Fault = func(at string) {
		if at == "committed" {
			must(t, l.root().Chmod(dir, 0500))
		}
	}
	q := SealRequest{RequestID: "seal", Source: s, Columns: []string{"unit", "y"}}
	if _, err := l.Seal(study, me, q); err == nil {
		t.Fatal("nothing went wrong")
	}
	must(t, l.root().Chmod(dir, 0700))
	l.journal().Fault = nil
	x, err := l.Seal(study, me, q)
	must(t, err)
	if c := l.copies(); len(c) != 2 || !slices.Contains(c, x.Snapshot.ID) || len(l.files("sealed-index")) != 2 {
		t.Error("the copy is gone:", c)
	}
}

// The use that a list has in full is taken from it only when it is the one that its
// own line names, and when the file is the one that it was going to replace.
func TestUseInTheListIsHeldToItsLine(t *testing.T) {
	for name, change := range map[string][2]string{
		"the result": {`"result":true`, `"result":false`},
		"the job":    {`"job":"job","protocol"`, `"job":"jab","protocol"`},
		"the arm":    {`"arm":"main"`, `"arm":"else"`},
		"the file":   {`"before":"`, `"before":"0`},
		"the last":   {`"last":{`, `"last":null,"lost":{`},
	} {
		l := fresh(t)
		x := l.locked("p", 0, l.protocol("p"))
		l.begin(x, l.grant(x, "main"), "job")
		f := l.jobs["job"]
		f.Process, f.Receipt = Absent, &Receipt{Run: "run-job", Result: true, CostMicros: 7}
		l.reports["run-job"] = Report{Run: "run-job", Analysis: f.Inputs.Analysis, Snapshot: f.Inputs.Snapshot, Results: map[string]Estimate{primary: {"2", "1", "0", "3", "4"}}}
		l.journal().Fault = func(at string) {
			if at == "listed" {
				panic(at)
			}
		}
		func() {
			defer func() { recover() }()
			_, _ = l.Reconcile(study, "job")
		}()
		l.Store = l.store(l.root())
		list := ledgerFile(study, "p")
		b, err := l.root().ReadFile(list)
		must(t, err)
		changed := strings.Replace(string(b), change[0], change[1], 1)
		if name == "the last" {
			i, j := strings.Index(changed, `,"lost":`), strings.Index(changed, `,"before":`)
			changed = changed[:i] + changed[j:]
		}
		if changed == string(b) {
			t.Fatal(name, changed)
		}
		must(t, l.root().WriteFile(list, []byte(changed), 0600))
		before := l.files("protocols")
		l.pass(time.Hour)
		_, page := l.Page(study, "p", 1)
		_, reveal := l.Reveal(study, me, RevealRequest{l.id(), "p", 1, ""})
		_, settle := l.Reconcile(study, "job")
		for what, err := range map[string]error{"page": page, "reveal": reveal, "reconcile": settle} {
			if !errors.Is(err, refs.ErrDamaged) {
				t.Errorf("%s, %s: %v", name, what, err)
			}
		}
		equal(t, l.files("protocols"), before)
	}
}

// What was stored with an event is what it was, down to its time.
func TestAttachmentsAreHeldToTheirEvents(t *testing.T) {
	damaged := func(l *lab, what string, do func() error) {
		t.Helper()
		if _, err := l.Page(study, "p", 1); !errors.Is(err, refs.ErrDamaged) {
			t.Error(what, "page:", err)
		}
		if err := do(); !errors.Is(err, refs.ErrDamaged) {
			t.Error(what, err)
		}
	}
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	q := l.request(x, "main")
	l.swap(l.file("/locks/"), `"at":"2026-01-02T12`, `"at":"2026-01-02T11`)
	damaged(l, "lock", func() error { _, err := l.Authorize(study, me, q); return err })

	for _, renamed := range []bool{false, true} {
		l = fresh(t)
		x = l.locked("p", 0, l.protocol("p"))
		old := l.grant(x, "main")
		must(t, l.Revoke(study, me, RevokeRequest{l.id(), "p", 1, old, "no"}))
		l.pass(time.Minute)
		g := l.grant(x, "main")
		b, err := l.root().ReadFile(l.file("authorizations/" + old))
		must(t, err)
		if renamed {
			b = []byte(strings.Replace(string(b), old, g, 1))
		}
		must(t, l.root().WriteFile(l.file("authorizations/"+g), b, 0600))
		damaged(l, "authorization", func() error { _, err := l.run(x, g, "job"); return err })
	}

	l = fresh(t)
	x = l.finished("p", "-2")
	_, err := l.uncover(x)
	must(t, err)
	cites := l.cites(x, 1, "k1")
	l.swap(l.file("/reveals/"), `"estimate":-2`, `"estimate":2`)
	damaged(l, "reveal", func() error {
		_, _, err := l.Revise(study, me, RevisionRequest{Head: design.Head{RequestID: l.id()}, Protocol: "p", Version: 1, Cites: cites, Reason: "why"})
		return err
	})
}

// A log in which nobody has seen anything yet is on record all the same, once, and
// is missed when nobody gives it any more.
func TestEmptyLogIsOnRecord(t *testing.T) {
	l := fresh(t)
	soon(t, "the first question of all", func() {
		_, err := l.Reserve(study, me, "job", RunRequest{l.id(), "p", 1, "none"})
		is(t, err, refs.ErrNotFound)
	})
	x := l.locked("p", 0, l.protocol("p"))
	g := l.grant(x, "main")
	l.told(Content{Outcomes: []string{"age"}}, &start)
	reads := 0
	for name, content := range l.files("protocols/" + study.Dir() + "/_study") {
		if strings.HasSuffix(name, "order.jsonl") {
			reads = strings.Count(content, `"op":"read"`)
		}
	}
	if reads != 2 {
		t.Error(reads, "lines about two logs without any line")
	}
	views := l.logs["views"].Name(study)
	l.Logs = l.Logs[1:]
	if e := l.fit(x); e.Independence != Unverified || !slices.Contains(e.Reasons, Reason{"log." + views, ""}) {
		t.Error(text(t, e))
	}
	_, err := l.run(x, g, "job")
	is(t, err, ErrEligibility)
}

// A judgment that somebody saw while its round was closed speaks about the result
// as well, so it decides what came first.
func TestEarlyJudgmentsCountInTheOrder(t *testing.T) {
	for name, c := range map[string]struct {
		noted string
		at    *time.Time
		want  string
	}{
		"before the lock":           {"late", ptr(start.Add(-time.Hour)), After},
		"at no known time":          {"late", nil, Unverified},
		"after it was opened":       {"late", ptr(start.Add(6 * time.Minute)), Before},
		"noted early, but not when": {"early", nil, Unverified},
	} {
		l := fresh(t)
		d := l.protocol("p")
		round := l.give("round", "blind", "blind")
		l.rounds["blind"] = &Round{Seats: []string{"first"}}
		d.Reveal = Rule{When: allJudged, Absent: wait, Required: []Required{{round, []string{"first"}}}}
		if c.noted == "early" {
			l.told(Content{Judgments: []Judged{{round, "first"}}}, c.at)
		}
		x := l.locked("p", 0, d)
		l.pass(5 * time.Minute)
		l.rounds["blind"].Opened, l.rounds["blind"].Submitted = ptr(l.time), []string{"first"}
		l.pass(5 * time.Minute)
		if c.noted == "late" {
			l.told(Content{Judgments: []Judged{{round, "first"}}}, c.at)
		}
		got := []string{l.stands("p", 1)}
		l.begin(x, l.grant(x, "main"), "job")
		l.end("job", "2")
		l.pass(time.Hour)
		l.acknowledge(x)
		r, err := l.uncover(x)
		must(t, err)
		got = append(got, r.Outcomes[0].Criteria[0].Order, l.revise(x, l.cites(x, 1, "k1"), false).Cites[0].Order)
		if !slices.Equal(got, []string{c.want, c.want, c.want}) {
			t.Errorf("%s: %v, want %s", name, got, c.want)
		}
	}
}

// The researcher can decide about a view that has no source but itself, and it is
// the same one before it is on record and when more is known of it.
func TestNotedViewCanBeDecided(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	domain := l.stored("unit_domain", "p-units", 1)
	seen := Content{Outcomes: []string{"y"}, Domain: &domain, Keys: []string{"u1"}, Complete: true, Runs: []string{"run-job"}}
	views := func() (out []refs.Ref) {
		all, err := l.Seen(study)
		must(t, err)
		for _, b := range all {
			if b.Source.Kind == "exposure" {
				out = append(out, b.Source)
			}
		}
		return out
	}
	l.saw(seen)
	pending := views()
	seen.Runs = nil
	l.told(seen, &start)
	x := l.put("p", 0, d)
	list := l.inside(x).PilotOverlap
	if len(list) != 2 || len(pending) != 1 || list[0].Source != pending[0] {
		t.Fatal(text(t, list), text(t, pending))
	}
	_, err := l.lockIt(x)
	refused(t, err, "overlap_undecided")
	for _, o := range list {
		if _, err := l.journal().Resolve(o.Source); err != nil {
			t.Error(o.Source.ID, "leads nowhere:", err)
		}
		_, err = l.Design.AcceptOverlap(study, me, design.AcceptRequest{RequestID: l.id(), Source: o.Source, Domain: o.Domain, Reason: "known"})
		must(t, err)
	}
	r, err := l.lockIt(x)
	must(t, err)
	if r.Eligibility.Independence != Seen {
		t.Error(text(t, r))
	}
	before := views()
	l.begin(x, l.grant(x, "main"), "job")
	l.end("job", "2")
	if after := views(); !slices.Equal(after, before) {
		t.Error("another view:", text(t, after), text(t, before))
	}
}

// Between the list of what a look costs and the look itself, a run of an affected
// protocol was sent. The researcher has to see that first.
func TestAgreementEndsWithADispatch(t *testing.T) {
	l, a, b, _ := three(t)
	g := l.grant(b, "main")
	item := Item{Snapshot: l.inside(a).Data.Snapshot.ID}
	look := func() Preview {
		p, err := l.PreviewPeek(study, me, item, ScopeContent)
		must(t, err)
		return p
	}
	stale := func(what string, p Preview) {
		t.Helper()
		if _, err := l.Peek(study, me, PeekRequest{l.id(), item, ScopeContent, p.SHA256}); !errors.Is(err, ErrChanged) {
			t.Fatal(what, err)
		}
		if e := l.fit(a); len(e.Affected) != 0 {
			t.Fatal(what, text(t, e))
		}
	}
	p := look()
	l.begin(b, g, "job")
	stale("sent", p)
	p = look()
	l.end("job", "2") // nobody is told
	equal(t, look(), p)
	l.pass(time.Hour)
	stale("published", p)
	_, err := l.Peek(study, me, PeekRequest{l.id(), item, ScopeContent, look().SHA256})
	must(t, err)
}

// The preview says that a look shows how a run ended, and does not say how.
func TestPreviewNamesTheStatus(t *testing.T) {
	said := []string{}
	for _, estimate := range []string{"2", ""} {
		l, a, _, _ := three(t)
		l.begin(a, l.grant(a, "main"), "job")
		l.end("job", estimate)
		l.pass(time.Hour)
		all := []Preview{}
		for _, scope := range []string{ScopeStatus, ScopeContent} {
			p, err := l.PreviewPeek(study, me, slot(a, "main-1"), scope)
			must(t, err)
			i := slices.IndexFunc(p.Impacts, func(i Impact) bool { return i.Protocol == "a" })
			if i < 0 || !slices.Contains(p.Impacts[i].Kinds, "execution_status") || !slices.Equal(p.Impacts[i].Arms, []string{"main"}) {
				t.Error(scope, text(t, p))
			}
			all = append(all, p)
		}
		said = append(said, text(t, all))
		_, err := l.peek(slot(a, "main-1"), ScopeStatus)
		must(t, err)
		p, err := l.PreviewPeek(study, me, slot(a, "main-1"), ScopeStatus)
		must(t, err)
		if len(p.Impacts) != 0 {
			t.Error("known already:", text(t, p))
		}
	}
	if said[0] != said[1] {
		t.Error(said[0], said[1])
	}
}

// An error comes with nothing else, and is the same however the run went.
func TestErrorsComeAlone(t *testing.T) {
	said := []string{}
	for _, estimate := range []string{"2", ""} {
		l := fresh(t)
		x := l.locked("p", 0, l.protocol("p"))
		l.begin(x, l.grant(x, "main"), "job")
		l.end("job", estimate)
		id, err := tokenID(l.stored("protocol", "p", 1))
		must(t, err)
		must(t, l.root().Remove(l.file("/_tokens/"+id)))
		all := []any{}
		for range 2 {
			for name, ask := range map[string]func() (any, any, error){
				"page": func() (any, any, error) { x, err := l.Page(study, "p", 1); return x, Page{}, err },
				"list": func() (any, any, error) { x, err := l.Store.List(study); return x, []Page(nil), err },
				"readiness": func() (any, any, error) {
					x, err := l.Readiness(study, "p", 1, "main", nil)
					return x, Readiness{}, err
				},
				"compare": func() (any, any, error) {
					x, err := l.Compare(study, []Target{{"p", 1}, {"p", 1}})
					return x, Comparison{}, err
				},
			} {
				got, none, err := ask()
				if err == nil || text(t, got) != text(t, none) {
					t.Error(name, err, text(t, got))
				}
			}
			_, err := l.Page(study, "p", 1)
			all = append(all, err.Error())
			_, err = l.PreviewPeek(study, me, slot(x, "main-1"), ScopeStatus)
			all = append(all, fmt.Sprint(err))
			l.pass(time.Hour)
		}
		said = append(said, text(t, all))
	}
	if said[0] != said[1] {
		t.Error(said)
	}
}

// Nothing tells the runs of a protocol from others, and two that differ only in
// their digest look the same.
func TestRunsHaveNoDigest(t *testing.T) {
	said := []string{}
	for _, content := range []string{"one", "two"} {
		l := fresh(t)
		d := l.protocol("p")
		d.Origin.Exploration = []refs.Ref{l.give("run", "explored", content)}
		x := l.locked("p", 0, d)
		r, err := l.Readiness(study, "p", 1, "main", nil)
		must(t, err)
		l.saw(Content{Outcomes: []string{"y"}, Source: &d.Origin.Exploration[0]})
		said = append(said, text(t, []any{x, r, l.show("p", 1)}))
	}
	if said[0] != said[1] {
		t.Error(said[0], said[1])
	}
}

// Whoever revises may name any evidence. The answer has no digest of a run.
func TestEvidenceHasNoDigest(t *testing.T) {
	l := fresh(t)
	x := l.finished("p", "2")
	_, err := l.uncover(x)
	must(t, err)
	run := l.give("run", "other", "other")
	_, r, err := l.Revise(study, me, RevisionRequest{Head: design.Head{RequestID: l.id()}, Protocol: "p", Version: 1, Cites: l.cites(x, 1, "k1"), Evidence: []refs.Ref{run}, Reason: "why"})
	must(t, err)
	if s := text(t, r); strings.Contains(s, run.SHA256) || !strings.Contains(s, `"id": "other"`) {
		t.Error(s)
	}
	if r.Revision.Evidence != nil {
		t.Error("the stored ones are still there:", r.Revision.Evidence)
	}
}

// A token that says nothing is lost.
func TestTokenThatSaysNothing(t *testing.T) {
	for _, token := range []string{"none", "", `"token":"",`, `"token":"abc",`, `"token":"` + strings.Repeat("G", 32) + `",`} {
		l := fresh(t)
		l.locked("p", 0, l.protocol("p"))
		id, err := tokenID(l.stored("protocol", "p", 1))
		must(t, err)
		name := l.file("/_tokens/" + id)
		b, err := l.root().ReadFile(name)
		must(t, err)
		i := strings.Index(string(b), `"ref"`)
		if must(t, l.root().Remove(name)); token != "none" {
			must(t, l.root().WriteFile(name, []byte("{"+token+string(b)[i:]), 0600))
		}
		if _, err = l.Page(study, "p", 1); !errors.Is(err, refs.ErrDamaged) {
			t.Errorf("%s: %v", token, err)
		}
	}
}

// A corrected experiment needs what was received under its new version, and an
// assignment that was made for its analysis.
func TestCorrectionOfAnExperiment(t *testing.T) {
	for _, back := range []bool{true, false} {
		l := fresh(t)
		d, received := l.designed("p")
		o, err := l.journal().Resolve(*d.Arms[0].Analysis)
		must(t, err)
		a, err := refs.Read[design.Analysis](o)
		must(t, err)
		a.Missing = "impute"
		wrong := l.keep("analysis", "wrong", 0, a)
		a.Missing = "worst_case"
		right := l.keep("analysis", "right", 0, a)
		if back {
			right = *d.Arms[0].Analysis
		}
		d.Received = &received
		x := l.locked("p", 0, d)
		l.wrong = &Inputs{wrong, *d.Data.Snapshot}
		l.begin(x, l.grant(x, "main"), "job")
		l.end("job", "2")
		l.pass(time.Hour)
		l.acknowledge(x)
		_, err = l.uncover(x)
		must(t, err)
		y, err := l.Correct(study, me, CorrectRequest{l.id(), "p", 1, "main-1", "wrong analysis", "correction", right, ptr(l.passed(right))})
		must(t, err)
		if p := l.inside(y); p.Received != nil || (p.Launch != nil) != back {
			t.Fatal(back, text(t, p.Launch), text(t, p.Received))
		}

		// The draft may be filled in, and stays the correction of that run.
		next := l.inside(y).Draft
		next.StopRule = "no more"
		for _, bad := range []func(*Draft){func(d *Draft) { d.Arms = []Arm{{"main", &wrong, ptr(l.passed(wrong))}} }, func(d *Draft) { d.Origin.Branch = "explore" }} {
			q := next
			bad(&q)
			if _, err = l.Save(study, me, SaveRequest{design.Head{RequestID: l.id(), ID: "p", BaseVersion: 2}, q}); err == nil {
				t.Error("the draft went back to what it corrects")
			}
		}
		y = l.put("p", 2, next)
		if p := l.inside(y); p.Corrects == nil || p.Corrects.Run != "run-job" || p.Corrects.Protocol.Version != 1 || p.Amends == nil || p.Amends.Version != 1 {
			t.Fatal(text(t, p))
		}
		l.accept(l.inside(x).source(l), l.stored("unit_domain", "p-units", 1))
		_, err = l.lockIt(y)
		must(t, err)
		launch := d.Launch
		if !back {
			o, err := l.journal().Resolve(*d.Launch)
			must(t, err)
			made, err := refs.Read[design.Launch](o)
			must(t, err)
			made.Analysis = &right
			launch = ptr(l.keep("launch", "again", 0, made))
			must(t, l.Bind(study, me, BindRequest{l.id(), "p", 3, launch, nil}))
		}
		got := l.keep("received", "again", 0, design.Received{Launch: *launch, ProtocolVersion: 3})
		must(t, l.Bind(study, me, BindRequest{l.id(), "p", 3, nil, &got}))
		l.grant(y, "main")
		// A later version that corrects nothing says so.
		l.put("p", 3, next)
		if p := l.inside(Saved{ID: "p", Version: 4}); p.Corrects != nil || p.Amends.Version != 3 {
			t.Error(text(t, p))
		}
	}
}

// A line of the order that says something else is damage and not a line that nobody
// needs, and a draft is held to what was stored too.
func TestOrderSaysWhatHappened(t *testing.T) {
	for _, c := range [][3]string{
		{"order.jsonl", `"op":"read"`, `"op":"note"`},
		{"order.jsonl", `"op":"lock"`, `"op":"look"`},
		{"order.jsonl", `"at":"2026-01-02T12:00:00Z","clock_trusted":true,"lines":1`, `"at":"2026-01-02T11:00:00Z","clock_trusted":true,"lines":1`},
		{"/p/v2.json", `"one attempt"`, `"two attempts"`},
	} {
		l := fresh(t)
		d := l.protocol("p")
		l.locked("p", 0, d)
		l.put("p", 1, d)
		l.show("p", 1)
		l.swap(l.file(c[0]), c[1], c[2])
		version := 1
		if c[0] == "/p/v2.json" {
			version = 2
		}
		if _, err := l.Page(study, "p", version); !errors.Is(err, refs.ErrDamaged) {
			t.Error(c[1], err)
		}
	}
}
