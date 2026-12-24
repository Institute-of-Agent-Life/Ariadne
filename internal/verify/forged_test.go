package verify

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func (l *lab) swap(name, old, new string) {
	l.t.Helper()
	b, err := l.root().ReadFile(name)
	must(l.t, err)
	changed := strings.Replace(string(b), old, new, 1)
	if changed == string(b) {
		l.t.Fatal(old, "is not in", changed)
	}
	must(l.t, l.root().WriteFile(name, []byte(changed), 0600))
}

// relines writes a log anew with each of its lines changed.
func relines[T any](l *lab, name string, change func(*T)) {
	l.t.Helper()
	b, err := l.root().ReadFile(name)
	must(l.t, err)
	var out bytes.Buffer
	for _, line := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
		var x T
		must(l.t, fs.Decode(line, &x))
		change(&x)
		line, err = refs.Canonical(x)
		must(l.t, err)
		out.Write(append(line, '\n'))
	}
	must(l.t, l.root().WriteFile(name, out.Bytes(), 0600))
}

// reforge makes the logs fit again after something that the events of version 1
// name was changed, so that only the content can tell.
func (l *lab) reforge(change func(*Event)) {
	l.t.Helper()
	folder := map[string]string{"protocol_lock": "/locks/", "authorization": "/authorizations/", "reveal": "/reveals/"}
	digests, prev := []string{}, ""
	relines(l, l.file("/p/events/"), func(e *Event) {
		if change(e); e.Bound != nil {
			_, name, _ := strings.Cut(e.Bound.ID, "/")
			b, err := l.root().ReadFile(l.file("/p" + folder[e.Bound.Kind] + name))
			must(l.t, err)
			e.Bound.SHA256 = fs.Hash(b)
		}
		e.Prev = prev
		sha, err := refs.Digest(e)
		must(l.t, err)
		digests, prev = append(digests, sha), sha
	})
	relines(l, l.file("order.jsonl"), func(x *Order) {
		if x.Protocol == "p" && x.Version == 1 {
			x.SHA256 = digests[x.Lines-1]
		}
	})
}

// Also where all digests fit, an event and what was stored with it have to say the
// same.
func TestForgedAttachments(t *testing.T) {
	keep := func(*Event) {}
	revoked := func(l *lab, _ string) {
		l.reforge(func(e *Event) { e.Op = strings.Replace(e.Op, "acknowledge", "revoke", 1); e.Arm = "main" })
	}
	for name, forge := range map[string]func(l *lab, grant string){
		"nothing":                  nil,
		"the order of the lock":    func(l *lab, _ string) { l.swap(l.file("/locks/"), `"order":`, `"order":9`); l.reforge(keep) },
		"the time of the lock":     func(l *lab, _ string) { l.swap(l.file("/locks/"), `T12:00`, `T11:00`); l.reforge(keep) },
		"the protocol of the lock": func(l *lab, _ string) { l.swap(l.file("/locks/"), `"id":"p"`, `"id":"q"`); l.reforge(keep) },
		"the arm of a grant":       func(l *lab, g string) { l.swap(l.file("/"+g), `"arm":"main"`, `"arm":"alt"`); l.reforge(keep) },
		"the name of a grant":      func(l *lab, g string) { l.swap(l.file("/"+g), g, "a-else"); l.reforge(keep) },
		"an event about nothing":   func(l *lab, _ string) { l.reforge(func(e *Event) { e.Bound = nil }) },
		"what was taken back":      revoked,
		"what was never given":     revoked,
	} {
		l := fresh(t)
		x := l.twoArms()
		g := ""
		if name != "what was never given" {
			g = l.grant(x, "main")
		}
		l.acknowledge(x)
		if l.reforge(keep); forge != nil {
			forge(l, g)
		}
		if _, err := l.Page(study, "p", 1); errors.Is(err, refs.ErrDamaged) != (forge != nil) {
			t.Error(name, err)
		}
	}
}

// The ledger says what a run gave, and a reveal that says something else is judged
// by nobody.
func TestForgedReveal(t *testing.T) {
	l := fresh(t)
	x := l.finished("p", "-2")
	_, err := l.uncover(x)
	must(t, err)
	q := RevisionRequest{Head: design.Head{RequestID: l.id()}, Protocol: "p", Version: 1, Cites: l.cites(x, 1, "k1"), Reason: "why"}
	l.swap(l.file("/reveals/"), `"estimate":-2`, `"estimate":2`)
	l.reforge(func(*Event) {})
	l.show("p", 1)
	q.RequestID = l.id()
	_, _, err = l.Revise(study, me, q)
	is(t, err, refs.ErrDamaged)
	k2 := l.cites(x, 1, "k2")[0]
	_, err = l.Decide(study, me, DecideRequest{RequestID: l.id(), Kind: "criterion_confirmed", Protocol: "p", Version: 1, Criterion: &k2, Value: true, Reason: "yes"})
	is(t, err, refs.ErrDamaged)
}

// A use belongs to the arm and to the version that it was authorized for, and is in
// the list once.
func TestForgedUse(t *testing.T) {
	for name, forge := range map[string]func(*ledger, *Use){
		"nothing":     func(*ledger, *Use) {},
		"another arm": func(_ *ledger, u *Use) { u.Arm, u.Slot = "alt", "alt-1" },
		"no arm":      func(_ *ledger, u *Use) { u.Arm, u.Slot = "else", "else-1" },
		"twice":       func(x *ledger, u *Use) { x.Uses = append(x.Uses, x.Uses[0]) },
		"no last one": func(x *ledger, u *Use) { x.Last = nil },
		"another job": func(x *ledger, u *Use) { x.Uses[0].Job = "jab" },
		"the content": func(*ledger, *Use) {},
		"the file":    func(*ledger, *Use) {},
		"elsewhere":   func(x *ledger, u *Use) { x.Last.Protocol, x.Before = "q", "" },
	} {
		l := fresh(t)
		x := l.twoArms()
		l.begin(x, l.grant(x, "main"), "job")
		var list ledger
		must(t, l.read(study, func(o *op) (err error) { list, err = o.ledger("p"); return err }))
		u := *list.Last
		file := u.file(study)
		list.Last = &u
		forge(&list, &u)
		b, err := json.Marshal(u)
		must(t, err)
		for i := range list.Uses {
			list.Uses[i].SHA256 = fs.Hash(b)
		}
		if must(t, l.replace(file, u)); name == "the file" {
			must(t, l.replace(file, Use{}))
		}
		if name == "the content" {
			other := u
			other.Reason, list.Last = "else", &other
		}
		must(t, l.replace(ledgerFile(study, "p"), list))
		_, page := l.Page(study, "p", 1)
		// The list has to notice by itself, for its use may be written into the file.
		alone := l.read(study, func(o *op) error { _, err := o.ledger("p"); return err })
		if want := name != "nothing"; errors.Is(page, refs.ErrDamaged) != want || errors.Is(alone, refs.ErrDamaged) != (want && !strings.HasSuffix(name, "arm")) {
			t.Error(name, page, alone)
		}
	}
}

// An agreement covers how far the other arms have come too, and their time.
func TestAgreementEndsWhenAnotherArmIsPublished(t *testing.T) {
	l := fresh(t)
	x := l.twoArms()
	l.begin(x, l.grant(x, "main"), "main")
	l.end("main", "2")
	l.pass(11 * time.Minute)
	p, err := l.PreviewPeek(study, me, slot(x, "main-1"), ScopeStatus)
	must(t, err)
	if len(p.Positions) != 1 || p.Positions[0].Phase != ended || len(p.Positions[0].Runs) != 1 {
		t.Fatal(text(t, p))
	}
	l.begin(x, l.grant(x, "alt"), "alt")
	next, err := l.PreviewPeek(study, me, slot(x, "main-1"), ScopeStatus)
	must(t, err)
	if q := next.Positions[0]; q.Phase != Running || !slices.EqualFunc(q.Runs, []string{ended, Running}, func(r Run, phase string) bool { return r.Phase == phase }) {
		t.Fatal(text(t, next))
	}
	_, err = l.Peek(study, me, PeekRequest{l.id(), slot(x, "main-1"), ScopeStatus, p.SHA256})
	is(t, err, ErrChanged)
}

// An identity is one of three things, and nothing else is read as one.
func TestIdentities(t *testing.T) {
	for _, i := range []Identity{{}, IdentityOf(me), SeatIdentity("first"), IdentityOf(refs.Assistant("job-1", "researcher"))} {
		b, err := json.Marshal(i)
		must(t, err)
		var back Identity
		if must(t, json.Unmarshal(b, &back)); back != i {
			t.Error(back, i)
		}
	}
	if IdentityOf(refs.Assistant("job-1", "researcher")) == IdentityOf(me) || IdentityOf(refs.Assistant("job-1", "first")) != SeatIdentity("first") {
		t.Error("one name for two")
	}
	for _, bad := range []string{`"first"`, `"seat:"`, `"seat: "`, `"Researcher"`, `1`} {
		var i Identity
		if err := json.Unmarshal([]byte(bad), &i); err == nil {
			t.Error(bad, "is read as", i)
		}
	}
	l := fresh(t)
	raw, err := json.Marshal(map[string]any{"request_id": l.id(), "identity": "first", "what": "talk", "content": Content{}, "seen_at": nil, "note": "told"})
	must(t, err)
	var q NoteRequest
	is(t, refs.Parse(raw, &q), refs.ErrInvalid)
}
