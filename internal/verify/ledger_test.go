package verify

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestJudge(t *testing.T) {
	yes, r := Facts{Registered: true}, &Receipt{}
	with := func(started, process Mark, receipt *Receipt) Facts {
		f := yes
		f.Started, f.Process, f.Receipt = started, process, receipt
		return f
	}
	for _, c := range []struct {
		state string
		facts Facts
		want  Verdict
	}{
		{reserved, Facts{Started: Absent, Process: Absent}, Free},
		{reserved, Facts{Started: Unreadable, Process: Unreadable}, Unknown},
		{reserved, Facts{Started: Unreadable, Process: Absent}, Unknown},
		{reserved, Facts{Started: Absent, Process: Unreadable}, Unknown},
		{reserved, Facts{Started: Absent, Process: Present}, Hold},
		{reserved, with(Absent, Absent, nil), Free},
		{reserved, with(Absent, Present, nil), Hold},
		{reserved, with(Absent, Unreadable, nil), Unknown},
		{reserved, with(Present, Present, nil), Unknown},
		{reserved, with(Present, Absent, r), Unknown},
		{reserved, with(Unreadable, Absent, nil), Unknown},
		{consumed, with(Absent, Absent, nil), Free},
		{consumed, with(Absent, Present, nil), Hold},
		{consumed, with(Absent, Unreadable, nil), Unknown},
		{consumed, with(Present, Present, nil), Hold},
		{consumed, with(Present, Absent, nil), Settle},
		{consumed, with(Present, Unreadable, nil), Unknown},
		{consumed, with(Present, Absent, r), Settle},
		{consumed, with(Present, Present, r), Settle},
		{consumed, with(Present, Unreadable, r), Settle},
		{consumed, with(Unreadable, Absent, r), Unknown},
		{consumed, with("", "", nil), Unknown},
		{released, with(Present, Absent, r), Hold},
		{settled, with(Absent, Absent, nil), Hold},
	} {
		if got := judge(c.state, c.facts); got != c.want {
			t.Errorf("%s %+v: %s, want %s", c.state, c.facts, got, c.want)
		}
	}
}

func (l *lab) use(job string) (u Use) {
	l.t.Helper()
	must(l.t, l.read(study, func(o *op) error {
		x, err := o.find(func(u Use) bool { return u.Job == job })
		if x != nil {
			u = *x
		}
		return err
	}))
	return u
}

func TestAuthorizationIsExact(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	good := l.request(x, "main")
	for name, c := range map[string]struct {
		change func(*AuthorizeRequest)
		want   error
	}{
		"attempts": {func(q *AuthorizeRequest) { q.Caps.Attempts = 3 }, refs.ErrInvalid},
		"none":     {func(q *AuthorizeRequest) { q.Caps.Attempts = 0 }, refs.ErrInvalid},
		"cost":     {func(q *AuthorizeRequest) { q.Caps.CostMicros = 101 }, refs.ErrInvalid},
		"less":     {func(q *AuthorizeRequest) { q.Caps.CostMicros = -1 }, refs.ErrInvalid},
		"time":     {func(q *AuthorizeRequest) { q.Caps.Minutes = 12 }, refs.ErrInvalid},
		"no time":  {func(q *AuthorizeRequest) { q.Caps.Minutes = 0 }, refs.ErrInvalid},
		"other":    {func(q *AuthorizeRequest) { q.Caps.Minutes = 10 }, ErrChanged},
		"binding":  {func(q *AuthorizeRequest) { q.BindingSHA256 = "" }, ErrChanged},
		"state":    {func(q *AuthorizeRequest) { q.EligibilitySHA256 = "" }, ErrEligibility},
		"arm":      {func(q *AuthorizeRequest) { q.Arm = "alt" }, refs.ErrInvalid},
		"version":  {func(q *AuthorizeRequest) { q.Version = 2 }, refs.ErrNotFound},
	} {
		q := good
		q.RequestID = l.id()
		c.change(&q)
		if _, err := l.Authorize(study, me, q); !errors.Is(err, c.want) {
			t.Fatal(name, err)
		}
	}
	_, err := l.Authorize(study, bot, good)
	is(t, err, refs.ErrIdentity)
	a, err := l.Authorize(study, me, good)
	must(t, err)
	again, err := l.Authorize(study, me, good)
	must(t, err)
	equal(t, again, a)
	if l.show("p", 1).Arms[0].State != authorized {
		t.Fatal(text(t, l.show("p", 1)))
	}
	_, err = l.Authorize(study, me, l.request(x, "main"))
	is(t, err, ErrPhase)
	draft := l.put("q", 0, l.protocol("q"))
	_, err = l.Readiness(study, "q", 1, "main", nil)
	is(t, err, ErrPhase)
	good.RequestID, good.ID = l.id(), draft.ID
	_, err = l.Authorize(study, me, good)
	is(t, err, ErrPhase)
}

func TestReadinessTellsBeforehand(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	r, err := l.Readiness(study, "p", x.Version, "main", &Caps{1, 5, 3})
	must(t, err)
	if r.Binding.Caps.Attempts != 1 || r.PublishedN != 4 || !slices.Equal(r.Inputs, []string{"input.csv"}) || len(r.Scripts) != 1 || r.Simulation.Verdict != "pass" ||
		len(r.Risks) != 1 || r.Binding.Snapshot.SHA256 != "" || r.Binding.Protocol.SHA256 != "" {
		t.Fatal(text(t, r))
	}
	l.doubt = true
	r, err = l.Readiness(study, "p", 1, "main", nil)
	must(t, err)
	codes := []string{}
	for _, n := range r.Risks {
		codes = append(codes, n.Code)
		if n.Text == "" {
			t.Fatal(n)
		}
	}
	if !r.Changed || !slices.Equal(codes, []string{"checked_when_sealed", "independence_unverified", "eligibility_changed"}) {
		t.Fatal(text(t, r))
	}
}

func TestEveryRefusalOfARun(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	_, err := l.run(x, "a-none", "job")
	is(t, err, ErrStale)
	g := l.grant(x, "main")
	_, err = l.Reserve(study, bot, "job", RunRequest{l.id(), "p", 1, g})
	is(t, err, refs.ErrIdentity)
	_, err = l.Reserve(study, me, "../job", RunRequest{l.id(), "p", 1, g})
	is(t, err, refs.ErrInvalid)
	l.doubt = true
	if _, err = l.run(x, g, "job"); err == nil {
		t.Fatal("a run without a clock")
	}
	l.doubt = false
	if u := l.use("job"); u.Job != "" {
		t.Fatal("a refused run left", text(t, u))
	}

	q := RunRequest{l.id(), "p", 1, g}
	first, err := l.Reserve(study, me, "job", q)
	must(t, err)
	l.jobs["job"] = l.begun(x, "main")
	l.pass(time.Minute)
	again, err := l.Reserve(study, me, "another", q)
	must(t, err)
	equal(t, again, first)
	if first.Slot != "main-1" || !first.PublishAt.Equal(start.Add(11*time.Minute)) {
		t.Fatal(first)
	}
	other := q
	other.Version = 2
	_, err = l.Reserve(study, me, "job", other)
	is(t, err, ErrConflict)
	_, err = l.run(x, g, "second")
	is(t, err, ErrNotYet)
	must(t, l.Consume(study, "job"))
	must(t, l.Revoke(study, me, RevokeRequest{l.id(), "p", 1, g, "changed my mind"}))
	again, err = l.Reserve(study, me, "job", q)
	must(t, err)
	equal(t, again, first)
	_, err = l.run(x, g, "third")
	is(t, err, ErrStale)
	refused(t, l.Check(study, "job"), "revoked")
	is(t, l.Consume(study, "nothing"), refs.ErrNotFound)
}

func TestRevoke(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	g := l.grant(x, "main")
	is(t, l.Revoke(study, bot, RevokeRequest{l.id(), "p", 1, g, "no"}), refs.ErrIdentity)
	is(t, l.Revoke(study, me, RevokeRequest{l.id(), "p", 1, g, ""}), refs.ErrInvalid)
	q := RevokeRequest{l.id(), "p", 1, g, "no"}
	must(t, l.Revoke(study, me, q))
	must(t, l.Revoke(study, me, q))
	is(t, l.Revoke(study, me, RevokeRequest{l.id(), "p", 1, g, "no"}), ErrStale)
	if s := l.show("p", 1).Arms[0]; s.State != ready || s.Authorization != nil {
		t.Fatal(text(t, s))
	}
	// Taken back between the reservation and the data, and after the time is up.
	g = l.grant(x, "main")
	_, err := l.run(x, g, "job")
	must(t, err)
	must(t, l.Revoke(study, me, RevokeRequest{l.id(), "p", 1, g, "no"}))
	refused(t, l.Consume(study, "job"), "revoked")
	l.jobs["job"].Process, l.jobs["job"].Stop = Absent, "revoked"
	v, err := l.Reconcile(study, "job")
	must(t, err)
	if u := l.use("job"); v != Free || u.State != released || u.Reason != "revoked" {
		t.Fatal(v, text(t, u))
	}
	g = l.grant(x, "main")
	_, err = l.run(x, g, "late")
	must(t, err)
	l.pass(11 * time.Minute)
	refused(t, l.Consume(study, "late"), "expired")
}

// Two requests that both want the last attempt: one gets it.
func TestLastAttempt(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	d.Caps.Attempts = 1
	x := l.locked("p", 0, d)
	g := l.grant(x, "main")
	type answer struct {
		Dispatched
		err error
	}
	out := make(chan answer, 2)
	l.jobs["one"], l.jobs["two"] = &Facts{Registered: true, Started: Absent, Process: Present}, &Facts{Registered: true, Started: Absent, Process: Present}
	for _, job := range []string{"one", "two"} {
		go func() {
			d, err := l.Reserve(study, me, job, RunRequest{"ask-" + job, "p", 1, g})
			out <- answer{d, err}
		}()
	}
	a, b := <-out, <-out
	if a.err != nil {
		a, b = b, a
	}
	must(t, a.err)
	is(t, b.err, ErrNotYet)
	if n := len(l.files(usesDir(study, "p"))); n != 1 {
		t.Fatal(n, "uses")
	}
}

func TestAttemptsAreCounted(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	g := l.grant(x, "main")
	// One that never started costs nothing.
	_, err := l.run(x, g, "never")
	must(t, err)
	l.jobs["never"].Process = Absent
	_, err = l.Reconcile(study, "never")
	must(t, err)
	if r := l.show("p", 1).Arms[0].Runs; r[0].Phase != notStarted || r[0].Note != "not_started" {
		t.Fatal(text(t, r))
	}
	for _, job := range []string{"one", "two"} {
		l.begin(x, g, job)
		l.jobs[job].Process = Absent // it broke off without a receipt
		v, err := l.Reconcile(study, job)
		must(t, err)
		u := l.use(job)
		if v != Settle || u.State != settled || u.Result || !u.Started || *u.CostActual != 100 || u.Reason != "interrupted" {
			t.Fatal(text(t, u))
		}
		_, err = l.run(x, g, "early")
		is(t, err, ErrNotYet)
		l.pass(12 * time.Minute)
		_, err = l.run(x, g, "early")
		is(t, err, ErrProtected)
		s, err := l.peek(slot(x, u.Slot), ScopeStatus)
		must(t, err)
		if s.Report != nil || s.Status.Result || s.Status.Reason != "interrupted" {
			t.Fatal(text(t, s))
		}
	}
	_, err = l.run(x, g, "three")
	is(t, err, ErrExhausted)
	if s := l.show("p", 1).Arms[0]; s.State != ready || s.Status == nil || s.Runs[2].Slot != "main-3" {
		t.Fatal(text(t, s))
	}
	// Another decision of the researcher is needed for more.
	_, err = l.run(x, l.grant(x, "main"), "four")
	must(t, err)
}

func TestKnownCosts(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	g := l.grant(x, "main")
	l.begin(x, g, "one")
	l.jobs["one"].Process, l.jobs["one"].CostMicros = Absent, ptr(int64(3))
	_, err := l.Reconcile(study, "one")
	must(t, err)
	if u := l.use("one"); *u.CostActual != 3 {
		t.Fatal(text(t, u))
	}
	before := l.files("protocols")
	for range 2 {
		if v, err := l.Reconcile(study, "one"); err != nil || v != Hold {
			t.Fatal(v, err)
		}
	}
	equal(t, l.files("protocols"), before)
}

// A reservation whose job was never registered comes back, and the same request
// may start over.
func TestReservationWithoutAJob(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	q := RunRequest{l.id(), "p", 1, l.grant(x, "main")}
	_, err := l.Reserve(study, me, "lost", q)
	must(t, err)
	d, err := l.Reserve(study, me, "found", q)
	must(t, err)
	if u := l.use("lost"); d.Slot != "main-2" || u.State != released || u.Reason != "not_registered" || u.RequestID != "" {
		t.Fatal(d, text(t, u))
	}
	if v, err := l.Reconcile(study, "found"); err != nil || v != Free {
		t.Fatal(v, err)
	}
}

func TestDispatchLooksAgain(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	x := l.locked("p", 0, d)
	g := l.grant(x, "main")
	file := sealedDir(study, d.Data.Snapshot.ID) + "/files/input.csv"
	i, err := l.root().Stat(file)
	must(t, err)
	must(t, l.root().Chtimes(file, start, start))
	_, err = l.run(x, g, "job")
	refused(t, err, "snapshot_changed")
	must(t, l.root().Chtimes(file, i.ModTime(), i.ModTime()))
	_, err = l.run(x, g, "job")
	must(t, err)
	must(t, l.root().Chtimes(file, start, start))
	refused(t, l.Consume(study, "job"), "snapshot_changed")
	must(t, l.root().Chtimes(file, i.ModTime(), i.ModTime()))
	l.doubt = true
	is(t, l.Consume(study, "job"), ErrClock)
	l.doubt = false
	must(t, l.Consume(study, "job"))
	must(t, l.Consume(study, "job"))
}

// A view before the last check stops the run. One after it is a view during the
// run, and the run goes on.
func TestViewAroundTheLastCheck(t *testing.T) {
	for _, first := range []bool{true, false} {
		l := fresh(t)
		x := l.locked("p", 0, l.protocol("p"))
		_, err := l.run(x, l.grant(x, "main"), "job")
		must(t, err)
		domain := l.stored("unit_domain", "p-units", 1)
		seen := Content{Outcomes: []string{"y"}, Domain: &domain, Keys: []string{"u1"}, Complete: true}
		if first {
			l.saw(seen)
			is(t, l.Consume(study, "job"), ErrEligibility)
			continue
		}
		must(t, l.Consume(study, "job"))
		l.saw(seen)
		must(t, l.Check(study, "job"))
		l.jobs["job"].Started = Present
		l.pass(time.Minute)
		l.end("job", "2")
		l.pass(time.Hour)
		if p := l.show("p", 1); !p.Changed || p.Eligibility.Independence != Seen {
			t.Fatal(text(t, p))
		}
		_, err = l.uncover(x)
		is(t, err, ErrEligibility)
		l.acknowledge(x)
		r, err := l.uncover(x)
		must(t, err)
		if !slices.Contains(r.Outcomes[0].Deviations, Deviation{"seen_during_run", "1"}) || r.Eligibility.Independence != Seen {
			t.Fatal(text(t, r))
		}
	}
}

// Nothing outside of the tables happens, and what is refused leaves no trace.
func TestOnlyTheseMoves(t *testing.T) {
	ops := map[string]func(l *lab, x Saved) error{
		"lock":      func(l *lab, x Saved) error { _, err := l.lockIt(x); return err },
		"authorize": func(l *lab, x Saved) error { return l.ask(x) },
		"dispatch": func(l *lab, x Saved) error {
			g := l.show(x.ID, 1).Arms[0].Authorization
			if g == nil {
				return ErrStale
			}
			_, id, _ := strings.Cut(g.ID, "/")
			_, err := l.run(x, id, "next")
			return err
		},
		"abandon": func(l *lab, x Saved) error {
			return l.Abandon(study, me, AbandonRequest{l.id(), x.ID, 1, "main", "no"})
		},
		"reveal": func(l *lab, x Saved) error { _, err := l.uncover(x); return err },
		"close":  func(l *lab, x Saved) error { return l.Close(study, me, CloseRequest{l.id(), x.ID, 1, "no"}) },
		"acknowledge": func(l *lab, x Saved) error {
			return l.Acknowledge(study, me, AcknowledgeRequest{l.id(), x.ID, 1, l.show(x.ID, 1).Eligibility.SHA256, "ok"})
		},
	}
	for _, c := range []struct {
		name string
		make func(l *lab) Saved
		may  []string
	}{
		{"draft", func(l *lab) Saved { return l.put("p", 0, l.protocol("p")) }, []string{"lock"}},
		{"locked", func(l *lab) Saved { return l.locked("p", 0, l.protocol("p")) }, []string{"authorize", "abandon", "acknowledge"}},
		{"authorized", func(l *lab) Saved { x := l.locked("p", 0, l.protocol("p")); l.grant(x, "main"); return x }, []string{"dispatch", "abandon", "acknowledge"}},
		{"running", func(l *lab) Saved {
			x := l.locked("p", 0, l.protocol("p"))
			l.begin(x, l.grant(x, "main"), "job")
			return x
		}, []string{"acknowledge"}},
		{"with a result", func(l *lab) Saved { return l.finished("p", "2") }, []string{"acknowledge", "reveal"}},
		{"without one", func(l *lab) Saved { return l.finished("p", "") }, []string{"acknowledge", "reveal"}},
		{"known to have one", func(l *lab) Saved {
			x := l.finished("p", "2")
			_, err := l.peek(slot(x, "main-1"), ScopeStatus)
			must(l.t, err)
			return x
		}, []string{"acknowledge", "reveal"}},
		{"known to have none", func(l *lab) Saved {
			x := l.finished("p", "")
			_, err := l.peek(slot(x, "main-1"), ScopeStatus)
			must(l.t, err)
			return x
		}, []string{"dispatch", "abandon", "acknowledge", "reveal"}},
		{"revealed", func(l *lab) Saved { x := l.finished("p", "2"); _, err := l.uncover(x); must(l.t, err); return x }, []string{"close"}},
		{"closed", func(l *lab) Saved {
			x := l.locked("p", 0, l.protocol("p"))
			must(l.t, l.Abandon(study, me, AbandonRequest{l.id(), "p", 1, "main", "no"}))
			must(l.t, l.Close(study, me, CloseRequest{l.id(), "p", 1, "no"}))
			return x
		}, nil},
	} {
		for name, do := range ops {
			l := fresh(t)
			x := c.make(l)
			before := l.files("protocols")
			err := do(l, x)
			if ok := slices.Contains(c.may, name); ok != (err == nil) {
				t.Errorf("%s: %s gave %v", c.name, name, err)
			}
			if err != nil {
				equal(t, l.files("protocols"), before)
			}
		}
	}
}

func (l *lab) ask(x Saved) error {
	r, err := l.Readiness(study, x.ID, x.Version, "main", nil)
	if err != nil {
		return err
	}
	_, err = l.Authorize(study, me, AuthorizeRequest{l.id(), x.ID, x.Version, "main", r.Binding.Caps, r.BindingSHA256, r.Eligibility.SHA256})
	return err
}

func TestOneOfTwoArms(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	b := l.analysis("alt", "y", "fast")
	d.Arms = append(d.Arms, Arm{"alt", &b, ptr(l.passed(b))})
	x := l.locked("p", 0, d)
	is(t, l.Close(study, me, CloseRequest{l.id(), "p", 1, "no"}), ErrPhase)
	is(t, l.Abandon(study, me, AbandonRequest{l.id(), "p", 1, "alt", ""}), refs.ErrInvalid)
	is(t, l.Abandon(study, bot, AbandonRequest{l.id(), "p", 1, "alt", "no"}), refs.ErrIdentity)
	l.begin(x, l.grant(x, "main"), "job")
	l.end("job", "2")
	l.pass(time.Hour)
	_, err := l.uncover(x)
	var u *Unmet
	if !errors.As(err, &u) || !slices.Equal(u.Reasons, []string{"not_dispatched.alt"}) {
		t.Fatal(err)
	}
	must(t, l.Abandon(study, me, AbandonRequest{l.id(), "p", 1, "alt", "too costly"}))
	r, err := l.uncover(x)
	must(t, err)
	if r.Outcomes[0].State != done || r.Outcomes[1].State != abandoned || r.Outcomes[1].Reason != "too costly" || r.Outcomes[1].Report != nil {
		t.Fatal(text(t, r))
	}
}

// crash runs an operation until a point and ends there, and again from the start
// with new stores, until nothing stops it any more. The end has to be the same
// as without any stop.
func crash(t *testing.T, make func(*lab) func(*Store) error) {
	t.Helper()
	whole := fresh(t)
	do := make(whole)
	points := 0
	whole.journal().Fault = func(string) { points++ }
	must(t, do(whole.Store))
	want := whole.settledFiles()
	if points < 3 {
		t.Fatal("no points")
	}
	for n := 1; n <= points; n++ {
		l := fresh(t)
		do := make(l)
		at, stopped := 0, ""
		l.journal().Fault = func(name string) {
			if at++; at == n {
				stopped = name
				panic(name)
			}
		}
		func() {
			defer func() {
				if x := recover(); x != nil && x != stopped {
					panic(x)
				}
			}()
			do(l.Store)
		}()
		l.Store = l.store(l.root())
		if err := do(l.Store); err != nil {
			t.Fatalf("after %d %s: %v", n, stopped, err)
		}
		got := l.settledFiles()
		for name := range want {
			if got[name] != want[name] {
				t.Fatalf("after %d %s: %s\n%s\n%s", n, stopped, name, got[name], want[name])
			}
		}
		if len(got) != len(want) {
			t.Fatalf("after %d %s: %d files and not %d", n, stopped, len(got), len(want))
		}
	}
}

var random, digests = regexp.MustCompile(`"(token|mtime)":"[^"]*"`), regexp.MustCompile(`[0-9a-f]{64}`)

// settledFiles is all that lasts, without what is drawn or measured anew. A digest
// that covers such a thing is new each time, so each stands for its place.
func (l *lab) settledFiles() map[string]string {
	out, places := map[string]string{}, map[string]string{}
	place := func(sha string) string {
		if places[sha] == "" {
			places[sha] = fmt.Sprint("digest ", len(places)+1)
		}
		return places[sha]
	}
	for _, top := range []string{"protocols", "snapshots", "sealed", "sealed-index", "decisions"} {
		if _, err := l.root().Stat(top); errors.Is(err, os.ErrNotExist) {
			continue
		}
		files := l.files(top)
		for _, name := range slices.Sorted(maps.Keys(files)) {
			if !strings.HasSuffix(name, ".lock") {
				out[name] = digests.ReplaceAllStringFunc(random.ReplaceAllString(files[name], `"$1":""`), place)
			}
		}
	}
	return out
}

func TestCrashes(t *testing.T) {
	seen := Content{Outcomes: []string{"age"}, Complete: true}
	for name, make := range map[string]func(*lab) func(*Store) error{
		"seal": func(l *lab) func(*Store) error {
			s := l.source("data", "u1 u2", 1)
			d := l.domain("units", s)
			return func(x *Store) error {
				_, err := x.Seal(study, me, SealRequest{RequestID: "do", Source: s, Domain: &d})
				return err
			}
		},
		"save": func(l *lab) func(*Store) error {
			d := l.protocol("p")
			return func(x *Store) error {
				_, err := x.Save(study, me, SaveRequest{design.Head{RequestID: "do", ID: "p"}, d})
				return err
			}
		},
		"lock": func(l *lab) func(*Store) error {
			d := l.protocol("p")
			l.locked("p", 0, d)
			y := l.put("p", 1, d)
			l.saw(seen)
			return func(x *Store) error {
				_, err := x.Lock(study, me, LockRequest{"do", "p", 2, y.ProtocolSHA256})
				return err
			}
		},
		"authorize": func(l *lab) func(*Store) error {
			q := l.request(l.locked("p", 0, l.protocol("p")), "main")
			return func(x *Store) error { _, err := x.Authorize(study, me, q); return err }
		},
		"run": func(l *lab) func(*Store) error {
			x := l.locked("p", 0, l.protocol("p"))
			q := RunRequest{"do", "p", 1, l.grant(x, "main")}
			l.saw(seen)
			l.jobs["job"] = l.begun(x, "main")
			in := l.jobs["job"].Inputs
			l.reports["run"] = Report{Run: "run", Analysis: in.Analysis, Snapshot: in.Snapshot}
			return func(x *Store) error {
				if _, err := x.Reserve(study, me, "job", q); err != nil {
					return err
				}
				if err := x.Consume(study, "job"); err != nil && !errors.Is(err, ErrPhase) {
					return err
				}
				l.jobs["job"] = &Facts{Registered: true, Inputs: in, Started: Present, Process: Absent, Receipt: &Receipt{"run", true, 5}}
				_, err := x.Reconcile(study, "job")
				return err
			}
		},
		"peek": func(l *lab) func(*Store) error {
			x := l.finished("p", "2")
			p, err := l.PreviewPeek(study, me, slot(x, "main-1"), ScopeContent)
			must(l.t, err)
			return func(s *Store) error {
				_, err := s.Peek(study, me, PeekRequest{"do", slot(x, "main-1"), ScopeContent, p.SHA256})
				return err
			}
		},
		"reveal": func(l *lab) func(*Store) error {
			x := l.finished("p", "2")
			q := RevealRequest{"do", "p", 1, l.show(x.ID, 1).Eligibility.SHA256}
			return func(s *Store) error { _, err := s.Reveal(study, me, q); return err }
		},
	} {
		t.Run(name, func(t *testing.T) { crash(t, make) })
	}
}
