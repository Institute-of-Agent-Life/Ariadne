package verify

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// file finds the one file of the workspace with this in its name.
func (l *lab) file(part string) string {
	l.t.Helper()
	found := []string{}
	for name := range l.files(".") {
		if strings.Contains(name, part) && !strings.Contains(name, "intents") && !strings.HasSuffix(name, ".lock") {
			found = append(found, name)
		}
	}
	if len(found) != 1 {
		l.t.Fatal(part, found)
	}
	return found[0]
}

// A log that loses a line, or is lost, is damage. It makes nothing new again and
// opens nothing.
func TestLostLinesAreNoticed(t *testing.T) {
	for _, file := range []string{"exposures.jsonl", "order.jsonl", "/events/", "/locks/", "/reveals/"} {
		for _, how := range []string{"gone", "cut"} {
			if how == "cut" && (file == "/locks/" || file == "/reveals/") {
				continue
			}
			l := fresh(t)
			x := l.finished("p", "2")
			_, err := l.peek(slot(x, "main-1"), ScopeContent)
			must(t, err)
			l.acknowledge(x)
			cites := l.cites(x, 1, "k1")
			if file == "/reveals/" {
				_, err = l.uncover(x)
				must(t, err)
			}
			sha, name := l.fit(x).SHA256, l.file(file)
			b, err := l.root().ReadFile(name)
			must(t, err)
			if how == "gone" {
				must(t, l.root().Remove(name))
			} else {
				lines := strings.SplitAfter(string(b), "\n")
				must(t, l.root().WriteFile(name, []byte(strings.Join(lines[:len(lines)-2], "")), 0600))
			}
			_, err = l.Page(study, "p", 1)
			is(t, err, refs.ErrDamaged)
			v, err := l.Visibility(study, bot, refs.Ref{Study: study, Kind: "run", ID: "run-job-p"})
			if is(t, err, refs.ErrDamaged); v.Mode != Sealed {
				t.Fatal(file, how, v)
			}
			_, err = l.Reveal(study, me, RevealRequest{l.id(), "p", 1, sha})
			is(t, err, refs.ErrDamaged)
			_, _, err = l.Revise(study, me, RevisionRequest{Head: design.Head{RequestID: l.id()}, Protocol: "p", Version: 1, Cites: cites, Reason: "why"})
			is(t, err, refs.ErrDamaged)
		}
	}
}

// Nor can the last line of one log go or change without the other one.
func TestLastLineIsHeld(t *testing.T) {
	for name, c := range map[string]struct{ file, old, new string }{
		"the place of a view":     {"order.jsonl", "", ""},
		"what a view was":         {"exposures.jsonl", `"what":"`, `"what":"no `},
		"what the researcher did": {"/events/", `"reason":"`, `"reason":"no `},
	} {
		l := fresh(t)
		x := l.finished("p", "2")
		if c.file == "/events/" {
			l.acknowledge(x)
		} else {
			l.told(Content{Outcomes: []string{"y"}}, &start)
		}
		b, err := l.root().ReadFile(l.file(c.file))
		must(t, err)
		lines := strings.SplitAfter(string(b), "\n")
		last := len(lines) - 2
		if lines[last] = strings.Replace(lines[last], c.old, c.new, 1); c.old == "" {
			lines[last] = ""
		}
		changed := strings.Join(lines, "")
		if changed == string(b) {
			t.Fatal(changed)
		}
		must(t, l.root().WriteFile(l.file(c.file), []byte(changed), 0600))
		if _, err = l.Page(study, "p", 1); !errors.Is(err, refs.ErrDamaged) {
			t.Error(name, err)
		}
	}
}

// A locked version does not become a draft, or nothing at all, because a file of
// it is lost.
func TestLostVersionIsNoticed(t *testing.T) {
	for _, file := range []string{"/protocols/", "/locks/"} {
		l := fresh(t)
		d := l.protocol("p")
		l.locked("p", 0, d)
		name := ""
		for x := range l.files(".") {
			if strings.HasPrefix(x, "protocols/") && strings.HasSuffix(x, "/p/v1.json") {
				name = x
			}
		}
		if file == "/locks/" {
			name = l.file(file)
		}
		must(t, l.root().Remove(name))
		_, err := l.Store.List(study)
		is(t, err, refs.ErrDamaged)
		_, err = l.Save(study, me, SaveRequest{Head: design.Head{RequestID: l.id(), ID: "p", BaseVersion: 1}, Draft: d})
		is(t, err, refs.ErrDamaged)
	}
}

// Uses that are lost do not come back as attempts.
func TestLostUsesAreNoAttempts(t *testing.T) {
	for name, lose := range map[string]func(l *lab, grant string){
		"the last use": func(l *lab, g string) { must(t, l.root().Remove(usesDir(study, "p")+"/"+g+"/1.json")) },
		"one grant":    func(l *lab, g string) { must(t, l.root().Rename(usesDir(study, "p")+"/"+g, "away")) },
		"all uses":     func(l *lab, g string) { must(t, l.root().Rename(usesDir(study, "p"), "away")) },
		"the list":     func(l *lab, g string) { must(t, l.root().Remove(ledgerFile(study, "p"))) },
		"a line of the list": func(l *lab, g string) {
			var x ledger
			must(t, l.read(study, func(o *op) (err error) { x, err = o.ledger("p"); return err }))
			x.Uses = []entry{}
			must(t, l.replace(ledgerFile(study, "p"), x))
			must(t, l.root().Remove(usesDir(study, "p")+"/"+g+"/1.json"))
		},
		"a use too many": func(l *lab, g string) {
			b, err := l.root().ReadFile(usesDir(study, "p") + "/" + g + "/1.json")
			must(t, err)
			must(t, l.root().WriteFile(usesDir(study, "p")+"/"+g+"/2.json", []byte(strings.Replace(string(b), `"n":1`, `"n":2`, 1)), 0600))
		},
	} {
		l := fresh(t)
		d := l.protocol("p")
		d.Caps.Attempts = 1
		x := l.locked("p", 0, d)
		g := l.grant(x, "main")
		q := RunRequest{l.id(), "p", 1, g}
		_, err := l.Reserve(study, me, "job", q)
		must(t, err)
		l.jobs["job"] = l.begun(x, "main")
		must(t, l.Consume(study, "job"))
		l.jobs["job"].Started = Present
		l.end("job", "2")
		l.pass(time.Hour)
		lose(l, g)
		_, err = l.run(x, g, "again")
		if is(t, err, refs.ErrDamaged); l.jobs["again"] != nil {
			t.Fatal(name)
		}
		_, err = l.Reserve(study, me, "job", q)
		is(t, err, refs.ErrDamaged)
		_, err = l.Page(study, "p", 1)
		is(t, err, refs.ErrDamaged)
	}
}

func TestLostFolderOfUses(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	g := l.grant(x, "main")
	must(t, l.root().Remove(usesDir(study, "p")))
	_, err := l.run(x, g, "job")
	is(t, err, refs.ErrDamaged)
}

// The list is written before the use. When the use is missing, its job decides
// whether it was one.
func TestListIsAheadOfAUse(t *testing.T) {
	for registered, want := range map[bool]string{false: "main-2", true: "main-1"} {
		l := fresh(t)
		x := l.locked("p", 0, l.protocol("p"))
		q := RunRequest{l.id(), "p", 1, l.grant(x, "main")}
		l.journal().Fault = func(at string) {
			if at == "listed" {
				panic(at)
			}
		}
		func() {
			defer func() { recover() }()
			_, _ = l.Reserve(study, me, "job", q)
		}()
		l.Store = l.store(l.root())
		if n := len(l.files(usesDir(study, "p"))); n != 0 {
			t.Fatal(n, "uses")
		}
		if registered {
			l.jobs["job"] = l.begun(x, "main")
		}
		d, err := l.Reserve(study, me, "job", q)
		must(t, err)
		if d.Slot != want {
			t.Error(registered, d.Slot)
		}
		_, err = l.run(x, q.Authorization, "other")
		if registered {
			is(t, err, ErrNotYet)
		}
	}
}

// A crash between the reservation and the registration leaves the same request
// with the same job. It starts over, and what was revoked since is revoked.
func TestUncommittedReservationStartsOver(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	g := l.grant(x, "main")
	q := RunRequest{l.id(), "p", 1, g}
	job := jobs.ID(q.RequestID)
	_, err := l.Reserve(study, me, job, q)
	must(t, err)
	must(t, l.Revoke(study, me, RevokeRequest{l.id(), "p", 1, g, "no"}))
	_, err = l.Reserve(study, me, job, q)
	is(t, err, ErrStale)

	// Nothing is given back as long as somebody may be using it.
	for _, f := range []*Facts{{Started: Unreadable, Process: Absent}, {Started: Absent, Process: Present}, nil} {
		l := fresh(t)
		x := l.locked("p", 0, l.protocol("p"))
		q := RunRequest{l.id(), "p", 1, l.grant(x, "main")}
		_, err := l.Reserve(study, me, "one", q)
		must(t, err)
		l.jobs["one"] = f
		for _, job := range []string{"one", "two"} {
			_, err = l.Reserve(study, me, job, q)
			is(t, err, ErrReconciling)
		}
		if u := l.use("one"); u.State != reserved {
			t.Errorf("%+v was given back", f)
		}
	}
}

func TestJobWithoutInputs(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	_, err := l.run(x, l.grant(x, "main"), "job")
	must(t, err)
	in := *l.jobs["job"].Inputs
	l.jobs["job"].Inputs = nil
	refused(t, l.Consume(study, "job"), "inputs")
	gone := in
	gone.Snapshot.ID = "nowhere"
	l.jobs["job"].Inputs = &gone
	is(t, l.Consume(study, "job"), refs.ErrNotFound)
	if u := l.use("job"); u.State != reserved {
		t.Fatal(text(t, u))
	}
	l.jobs["job"].Inputs = &in
	must(t, l.Consume(study, "job"))
}

// torn is a disk that fails once and then says that the file is over.
type torn struct {
	text string
	n    int
}

func (r *torn) Read(p []byte) (int, error) {
	r.n++
	switch r.n {
	case 1:
		return copy(p, r.text), nil
	case 2:
		return 0, io.ErrUnexpectedEOF
	}
	return 0, io.EOF
}

type unclosed struct{ io.Reader }

func (unclosed) Close() error { return io.ErrClosedPipe }

type given []Material

func (g given) Open(refs.Ref) ([]Material, error) { return g, nil }

func TestTornCopyIsNotSealed(t *testing.T) {
	l := fresh(t)
	s := l.source("data", "u1 u2", 1)
	d := l.domain("units", s)
	for _, attachment := range []bool{false, true} {
		for want, from := range map[error]func() io.ReadCloser{
			io.ErrUnexpectedEOF: func() io.ReadCloser { return io.NopCloser(&torn{text: "unit,y\nu1,1\n"}) },
			io.ErrClosedPipe:    func() io.ReadCloser { return unclosed{strings.NewReader("unit,y\nu1,1\n")} },
		} {
			l.Sources = given{{Path: "input.csv", Attachment: attachment, Open: func() (io.ReadCloser, error) { return from(), nil }}}
			_, err := l.Seal(study, me, SealRequest{RequestID: l.id(), Source: s, Domain: &d})
			is(t, err, want)
		}
	}
	if c := l.copies(); len(c) != 0 {
		t.Fatal(c)
	}
}

// Every table has to name its units, and the index is what the snapshot says.
func TestIndexIsWhole(t *testing.T) {
	l := fresh(t)
	s := l.source("data", "u1 u2", 1)
	d := l.domain("units", s)
	fit := func(snapshot refs.Ref) string {
		return l.show(l.put("", 0, l.plain(snapshot, l.analysis("a"+l.id(), "y", "fast"))).ID, 1).Eligibility.Independence
	}
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"two tables":              {map[string]string{"input.csv": table("u1 u2", 1), "more.csv": table("u3", 1)}, New},
		"a table and a text":      {map[string]string{"input.csv": table("u1 u2", 1), "readme.txt": "y,z\n1,2\n"}, New},
		"a table without the key": {map[string]string{"input.csv": table("u1 u2", 1), "more.csv": "y,z\n1,2\n"}, Unverified},
		"an empty table":          {map[string]string{"input.csv": table("u1 u2", 1), "more.csv": ""}, Unverified},
		"two columns of one name": {map[string]string{"input.csv": "unit,unit,y\nu1,u9,1\n"}, Unverified},
	} {
		l.data["data"] = c.files
		if got := fit(l.snap(s, &d)); got != c.want {
			t.Error(name, got)
		}
	}
	l.data["data"] = map[string]string{"input.csv": "unit,y\nu1,1\n ,2\n"}
	snapshot := l.snap(s, &d)
	name := indexFile(study, snapshot.ID)
	b, err := l.root().ReadFile(name)
	must(t, err)
	changed := strings.Replace(string(b), `"complete":false`, `"complete":true`, 1)
	if changed == string(b) {
		t.Fatal(changed)
	}
	must(t, l.root().WriteFile(name, []byte(changed), 0600))
	if got := fit(snapshot); got != Unverified {
		t.Error("a changed index:", got)
	}
}

func TestNoIndexStays(t *testing.T) {
	l := fresh(t)
	s := l.source("data", "u1 u2", 1)
	d := l.domain("units", s)
	l.Rand = strings.NewReader("")
	_, err := l.Seal(study, me, SealRequest{RequestID: l.id(), Source: s, Domain: &d})
	is(t, err, io.EOF)
	if n := l.files("sealed-index"); len(n) != 0 || len(l.copies()) != 0 {
		t.Error(n, l.copies())
	}
}

// What a protocol refers to is looked up again whenever it matters.
func TestReferencesAreReadAgain(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	x := l.put("p", 0, d)
	h, content := *d.Hypothesis, l.objects[*d.Hypothesis]
	lose := func(do func() error) {
		t.Helper()
		delete(l.objects, h)
		is(t, do(), refs.ErrNotFound)
		l.objects[h] = content
	}
	lose(func() error { _, err := l.lockIt(x); return err })
	_, err := l.lockIt(x)
	must(t, err)
	q := l.request(x, "main")
	lose(func() error { _, err := l.Authorize(study, me, q); return err })
	g := l.grant(x, "main")
	lose(func() error { _, err := l.run(x, g, "job"); return err })
	_, err = l.run(x, g, "job")
	must(t, err)
	lose(func() error { return l.Consume(study, "job") })
	must(t, l.Consume(study, "job"))
}

// A note that leads nowhere is refused before it is written. A line of another
// log is there already, so nobody knows what it showed.
func TestNoteLeadsSomewhere(t *testing.T) {
	l := fresh(t)
	x := l.put("p", 0, l.protocol("p"))
	source := l.stored("dataset", "p-data", 0)
	for _, c := range []Content{{Outcomes: []string{"y"}, Snapshot: &source}, {Outcomes: []string{"y"}, Domain: &source}, {Judgments: []Judged{{source, "first"}}}} {
		_, err := l.Note(study, me, NoteRequest{RequestID: l.id(), What: "x", Note: "x", Content: c})
		is(t, err, refs.ErrInvalid)
	}
	if e := l.fit(x); e.Independence != New {
		t.Fatal(text(t, e))
	}
	l.saw(Content{Snapshot: &source})
	if e := l.fit(x); e.Independence != Unverified {
		t.Fatal(text(t, e))
	}
}

// A stored criterion says what its protocol says, or nobody goes by it.
func TestSwappedCriterion(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	first := l.locked("p", 0, d)
	l.revealed(first, "job", "2")
	l.accept(l.inside(first).source(l), l.stored("unit_domain", "p-units", 1))
	d.RevisionCriteria = slices.Clone(d.RevisionCriteria)
	d.RevisionCriteria[0].Test = &Test{"estimate", "<", "5"}
	x := l.locked("p", 1, d)
	l.begin(x, l.grant(x, "main"), "again")
	l.end("again", "2")
	l.pass(time.Hour)
	sha, cites := l.fit(x).SHA256, l.cites(first, 1, "k1")
	b, err := l.root().ReadFile(l.file("main.k1.v1"))
	must(t, err)
	must(t, l.root().WriteFile(l.file("main.k1.v2"), b, 0600))
	_, err = l.Page(study, "p", 2)
	is(t, err, refs.ErrDamaged)
	_, err = l.Reveal(study, me, RevealRequest{l.id(), "p", 2, sha})
	is(t, err, refs.ErrDamaged)
	cites[0].Version = 2
	_, _, err = l.Revise(study, me, RevisionRequest{Head: design.Head{RequestID: l.id()}, Protocol: "p", Version: 1, Cites: cites, Reason: "why"})
	is(t, err, refs.ErrDamaged)
}

// dispatcher takes the dispatch lock for a proposal.
type dispatcher struct{ held chan struct{} }

func (d dispatcher) ProposeIf(json.RawMessage, string, func() error) (refs.Receipt, error) {
	d.held <- struct{}{}
	defer func() { <-d.held }()
	return refs.Receipt{}, errors.New("later")
}

// soon runs something that must not wait for a lock which its caller holds.
func soon(t testing.TB, what string, do func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { do(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal(what, "waits for a lock that is held already")
	}
}

// Whoever dispatches or revokes holds the dispatch lock, and a proposal that is
// still pending would take it once more.
func TestNoProposalUnderTheDispatchLock(t *testing.T) {
	for _, what := range []string{"sync", "revoke"} {
		l := fresh(t)
		x := l.locked("p", 0, l.protocol("p"))
		g := l.grant(x, "main")
		_, err := l.journal().Write(refs.Request{Study: study, ID: l.id(), Op: "ask", By: me, Locks: every, Empty: true}, func(tx *refs.Tx) error {
			return tx.Propose(refs.Proposal{Input: json.RawMessage(`{}`), Binding: refs.Binding{Model: "warm", Content: json.RawMessage(`{}`)}})
		})
		must(t, err)
		d := dispatcher{make(chan struct{}, 1)}
		l.journal().Proposer = d
		d.held <- struct{}{}
		if what == "sync" {
			l.saw(Content{Outcomes: []string{"age"}})
			soon(t, what, func() { _, err = l.Reserve(study, me, "job", RunRequest{l.id(), "p", 1, g}) })
		} else {
			soon(t, what, func() { err = l.Revoke(study, me, RevokeRequest{l.id(), "p", 1, g, "no"}) })
		}
		must(t, err)
	}
}
