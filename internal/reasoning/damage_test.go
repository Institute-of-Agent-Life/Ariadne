package reasoning

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	versionfs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust/testdata/app"
)

// A record that lost its last version, or was changed, is damaged. It is never
// taken for an earlier one, and the others can still be read.
func TestDamage(t *testing.T) {
	l := setup(t)
	h := l.register(l.hypothesis(l.predict("minus", "positive")))
	next := l.hypothesis(l.predict("settings", "positive"))
	next.ID, next.BaseVersion, next.Reason = h.ID, 1, "收窄"
	l.register(next)
	keep := l.register(l.hypothesis(l.predict("minus", "negative")))
	_, e := l.SetState(study, me, keep.ID, StateRequest{l.next("state"), 1, Deferred, "合成"})
	app.Must(t, e)
	dir := "reasoning/" + study.Dir() + "/"
	last := dir + "hypotheses/" + h.ID + "/v2.json"

	for name, edit := range map[string]func([]byte) []byte{
		"lost":    removed,
		"changed": func(b []byte) []byte { return bytes.Replace(b, []byte("合成假设"), []byte("合成猜测"), 1) },
	} {
		back := l.spoil(last, edit)
		_, e := l.Hypothesis(study, h.ID, 2)
		refused(t, e, refs.ErrDamaged)
		list, bad, e := l.Hypotheses(study)
		app.Must(t, e)
		if len(list) != 1 || list[0].ID != keep.ID || len(bad) != 1 || bad[0].ID != h.ID {
			t.Fatal(name, list, bad)
		}
		third := next
		third.RequestID, third.BaseVersion = l.next("hyp"), 1
		if _, e = l.Hypothesize(study, me, third); e == nil {
			t.Fatal(name, "wrote over the lost version")
		}
		back()
	}

	// The log of one hypothesis lost its only line.
	back := l.spoil(dir+"hypotheses/"+keep.ID+"/events.jsonl", shorter)
	_, e = l.Hypothesis(study, keep.ID, 1)
	refused(t, e, refs.ErrDamaged)
	_, e = l.Hypothesis(study, h.ID, 2)
	app.Must(t, e)
	back()

	// Without the end of the order nobody knows what else is gone.
	order := dir + "order.jsonl"
	for _, edit := range []func([]byte) []byte{removed, shorter, func(b []byte) []byte { return bytes.Replace(b, []byte(`"version":2`), []byte(`"version":3`), 1) }} {
		back := l.spoil(order, edit)
		_, _, e = l.Hypotheses(study)
		refused(t, e, refs.ErrDamaged)
		_, e = l.Find(study, other, l.finding())
		refused(t, e, refs.ErrDamaged)
		back()
	}
	if _, bad, e := l.Hypotheses(study); e != nil || len(bad) != 0 {
		t.Fatal(bad, e)
	}

	// Of a record that the order does not name, nobody knows where it belongs.
	extra := l.Workspace + "/" + dir + "hypotheses/h-nobody"
	app.Must(t, os.Mkdir(extra, 0700))
	app.Must(t, os.WriteFile(extra+"/v1.json", readFile(t, l.Workspace+"/"+last), 0600))
	_, _, e = l.Hypotheses(study)
	refused(t, e, refs.ErrDamaged)
	app.Must(t, os.RemoveAll(extra))
	for _, name := range []string{"order.jsonl", "events.jsonl"} {
		app.Must(t, os.Mkdir(extra, 0700))
		app.Must(t, os.WriteFile(extra+"/"+name, []byte("{}\n"), 0600))
		_, _, e = l.Hypotheses(study)
		refused(t, e, refs.ErrDamaged)
		app.Must(t, os.RemoveAll(extra))
	}

	// The whole folder is gone, which is not the same as an empty study.
	app.Must(t, os.RemoveAll(l.Workspace+"/"+dir))
	_, _, e = l.Hypotheses(study)
	refused(t, e, refs.ErrDamaged)
	if list, bad, e := l.Hypotheses(refs.Study{ID: study.ID}); e != nil || len(list)+len(bad) != 0 {
		t.Fatal(list, bad, e) // the real study of the same name never had any
	}
}

func TestResolve(t *testing.T) {
	l := setup(t)
	h := l.register(l.hypothesis(l.predict("minus", "positive")))
	r := refs.Ref{Study: study, Kind: "hypothesis", ID: h.ID, Version: 1, SHA256: h.SHA256}
	x, e := l.Resolve(r)
	app.Must(t, e)
	if got, e := refs.Read[Hypothesis](x); e != nil || got.Statement != h.Statement || x.Ref != r {
		t.Fatal(got, e)
	}
	for name, edit := range map[string]struct {
		change func(*refs.Ref)
		want   error
	}{
		"kind":    {func(r *refs.Ref) { r.Kind = "finding" }, refs.ErrNotFound},
		"unknown": {func(r *refs.Ref) { r.Kind = "evidence" }, refs.ErrKind},
		"study":   {func(r *refs.Ref) { r.Study.Synthetic = false }, refs.ErrNotFound},
		"version": {func(r *refs.Ref) { r.Version = 2 }, refs.ErrNotFound},
		"zero":    {func(r *refs.Ref) { r.Version = 0 }, refs.ErrNotFound},
		"digest":  {func(r *refs.Ref) { r.SHA256 = l.run("minus").RunSHA256 }, refs.ErrDigest},
		"path":    {func(r *refs.Ref) { r.ID = "../" + r.ID }, refs.ErrNotFound},
	} {
		bad := r
		edit.change(&bad)
		if _, e := l.Resolve(bad); !errors.Is(e, edit.want) {
			t.Errorf("%s: %v", name, e)
		}
	}
	// A change that stopped halfway is not there yet for a reader without the lock.
	for _, at := range []string{"first-output", "outputs"} {
		q := l.hypothesis(l.predict("minus", "negative"))
		l.crash(at, func() error { _, e := l.Hypothesize(study, me, q); return e })
		id := newID("h", q.RequestID, study)
		b := readFile(t, l.Workspace+"/reasoning/"+study.Dir()+"/hypotheses/"+id+"/v1.json")
		r := refs.Ref{Study: study, Kind: "hypothesis", ID: id, Version: 1, SHA256: versionfs.Hash(b)}
		_, e = l.Resolve(r)
		refused(t, e, refs.ErrNotFound)
		_, e = l.Hypothesize(study, me, q)
		app.Must(t, e)
		_, e = l.Resolve(r)
		app.Must(t, e)
	}
}

// Two studies of one name keep apart, down to the folder.
func TestStudies(t *testing.T) {
	l := setup(t)
	l.register(l.hypothesis(l.predict("minus", "positive")))
	real := refs.Study{ID: study.ID}
	before := l.files("reasoning/" + study.Dir())
	_, e := l.Hypothesize(real, me, l.hypothesis(l.predict("minus", "positive")))
	app.Must(t, e)
	equal(t, l.files("reasoning/"+study.Dir()), before)
	for _, s := range []refs.Study{study, real} {
		if list, _, e := l.Hypotheses(s); e != nil || len(list) != 1 {
			t.Fatal(len(list), e)
		}
	}
}

// Whoever writes about a record that lost its end is refused. The order stays as
// it was, so the others can still be read and written.
func TestDamagedWrite(t *testing.T) {
	l := setup(t)
	keep, d, r, pre := l.rejected()
	h := l.register(l.hypothesis(l.predict("minus", "negative")))
	state := func(id string) error {
		_, e := l.SetState(study, me, id, StateRequest{l.next("state"), 1, Deferred, "合成"})
		return e
	}
	app.Must(t, state(h.ID))
	grounds := func(base int) error {
		_, e := l.WriteReasons(study, me, d.ID, ReasonsRequest{RequestID: l.next("why"), BaseVersion: base, Reasons: r.Reasons.Reasons, Considered: []string{pre.ID}})
		return e
	}
	app.Must(t, grounds(1))
	fix := func(base int) error {
		_, e := l.CorrectEvidence(study, me, pre.ID, CorrectRequest{l.next("fix"), base, Work{"study-A", "published"}, "改正", "合成"})
		return e
	}
	app.Must(t, fix(1))
	dir := "reasoning/" + study.Dir() + "/"
	for name, x := range map[string]struct {
		file  string
		edit  func([]byte) []byte
		write func() error
	}{
		"state": {"hypotheses/" + h.ID + "/events.jsonl", shorter, func() error { return state(h.ID) }},
		"check": {"hypotheses/" + h.ID + "/events.jsonl", shorter, func() error {
			_, e := l.AddCheck(study, me, h.ID, CheckRequest{l.next("check"), 1, Check{"measurement", "合成", []string{}}})
			return e
		}},
		"changed line": {"hypotheses/" + h.ID + "/events.jsonl", func(b []byte) []byte { return bytes.Replace(b, []byte("deferred"), []byte("active"), 1) }, func() error { return state(h.ID) }},
		"grounds":      {"rejections/" + d.ID + "/v2.json", removed, func() error { return grounds(1) }},
		"material":     {"evidence/" + pre.ID + "/v2.json", removed, func() error { return fix(1) }},
	} {
		back := l.spoil(dir+x.file, x.edit)
		order := readFile(t, l.Workspace+"/"+dir+"order.jsonl")
		refused(t, x.write(), refs.ErrDamaged)
		if !bytes.Equal(order, readFile(t, l.Workspace+"/"+dir+"order.jsonl")) {
			t.Error(name, "was written")
		}
		if _, e := l.Hypothesis(study, keep.ID, 1); e != nil {
			t.Error(name, e)
		}
		if e := state(keep.ID); e != nil {
			t.Error(name, e)
		}
		back()
	}
}

// The records of one study in the place of another, or an older state of the whole
// folder, agree with themselves and are damage all the same.
func TestExchangedStudies(t *testing.T) {
	l := setup(t)
	real := refs.Study{ID: study.ID}
	h := l.register(l.hypothesis(l.predict("minus", "positive")))
	theirs, e := l.Hypothesize(real, me, l.hypothesis(l.predict("minus", "negative")))
	app.Must(t, e)
	top := "/reasoning/"
	at := func(s refs.Study) string { return l.Workspace + top + s.Dir() }
	old := t.TempDir()
	app.Must(t, os.CopyFS(old+"/before", os.DirFS(at(study))))
	unseen := func(s refs.Study, id, sha string) {
		t.Helper()
		_, _, e := l.Hypotheses(s)
		refused(t, e, refs.ErrDamaged)
		_, e = l.Hypothesis(s, id, 1)
		refused(t, e, refs.ErrDamaged)
		_, e = l.Find(s, me, l.finding())
		refused(t, e, refs.ErrDamaged)
		_, e = l.Resolve(refs.Ref{Study: s, Kind: "hypothesis", ID: id, Version: 1, SHA256: sha})
		refused(t, e, refs.ErrDamaged)
	}
	swap := func() {
		t.Helper()
		app.Must(t, os.Rename(at(study), old+"/x"))
		app.Must(t, os.Rename(at(real), at(study)))
		app.Must(t, os.Rename(old+"/x", at(real)))
	}
	swap()
	unseen(study, theirs.ID, theirs.SHA256)
	unseen(real, h.ID, h.SHA256)
	top = "/reasoning-ends/"
	swap()
	unseen(study, theirs.ID, theirs.SHA256)
	unseen(real, h.ID, h.SHA256)
	swap()
	top = "/reasoning/"
	swap()
	l.arrive("minus")
	l.wants(l.evaluate(h), ExAnte, Contradicts, Contradicts)

	app.Must(t, os.Rename(at(study), old+"/now"))
	app.Must(t, os.Rename(old+"/before", at(study)))
	unseen(study, h.ID, h.SHA256)
	app.Must(t, os.RemoveAll(at(study)))
	app.Must(t, os.Rename(old+"/now", at(study)))
	if v, e := l.Hypothesis(study, h.ID, 1); e != nil || !v.Contradicted {
		t.Fatal(v, e)
	}
}

// There is more of one record than the order names. That one is damaged, and the
// others can still be read and written.
func TestDamagedBesides(t *testing.T) {
	l := setup(t)
	keep, _, r, _ := l.rejected()
	h := l.register(l.hypothesis(l.predict("minus", "negative")))
	state := func(id string) error {
		_, e := l.SetState(study, me, id, StateRequest{l.next("state"), 1, Deferred, "合成"})
		return e
	}
	app.Must(t, state(h.ID))
	check := func() error {
		_, e := l.AddCheck(study, me, h.ID, CheckRequest{l.next("check"), 1, Check{"measurement", "合成", []string{}}})
		return e
	}
	narrow := func() error {
		q := l.hypothesis(l.predict("settings", "negative"))
		q.ID, q.BaseVersion, q.Reason = h.ID, 1, "收窄"
		_, e := l.Hypothesize(study, me, q)
		return e
	}
	d2 := l.reject("hypothesis", h.ID, 1, h.SHA256)
	l.grounds(d2)
	grounds := func() error {
		_, e := l.WriteReasons(study, me, d2.ID, ReasonsRequest{RequestID: l.next("why"), BaseVersion: 1, Reasons: r.Reasons.Reasons, Considered: []string{}})
		return e
	}
	spare := l.material("spare", "study-S", "preprint")
	fix := func() error {
		_, e := l.CorrectEvidence(study, me, spare.ID, CorrectRequest{l.next("fix"), 1, Work{"study-S", "published"}, "改正", "合成"})
		return e
	}
	dir := l.Workspace + "/reasoning/" + study.Dir() + "/"
	for name, x := range map[string]struct {
		file, from string
		writes     []func() error
	}{
		"line":     {"hypotheses/" + h.ID + "/events.jsonl", "", []func() error{func() error { return state(h.ID) }, check}},
		"version":  {"hypotheses/" + h.ID + "/v2.json", "hypotheses/" + h.ID + "/v1.json", []func() error{func() error { return state(h.ID) }, check, narrow}},
		"grounds":  {"rejections/" + d2.ID + "/v2.json", "rejections/" + d2.ID + "/v1.json", []func() error{grounds}},
		"material": {"evidence/" + spare.ID + "/v2.json", "evidence/" + spare.ID + "/v1.json", []func() error{fix}},
		"log":      {"evidence/" + spare.ID + "/events.jsonl", "evidence/" + spare.ID + "/v1.json", []func() error{fix}},
		"order":    {"evidence/" + spare.ID + "/order.jsonl", "evidence/" + spare.ID + "/v1.json", []func() error{fix}},
	} {
		old, _ := os.ReadFile(dir + x.file)
		more := append([]byte{}, old...)
		if x.from != "" {
			more = readFile(t, dir+x.from)
		} else {
			more = append(more, bytes.Replace(old, []byte(`"seq":1`), []byte(`"seq":2`), 1)...)
		}
		app.Must(t, os.WriteFile(dir+x.file, more, 0600))
		order := readFile(t, dir+"order.jsonl")
		for i, write := range x.writes {
			if e := write(); !errors.Is(e, refs.ErrDamaged) {
				t.Error(name, i, e)
			}
		}
		if !bytes.Equal(order, readFile(t, dir+"order.jsonl")) {
			t.Error(name, "was written")
		}
		if x.file[:4] == "hypo" {
			list, bad, e := l.Hypotheses(study)
			if e != nil || len(list) != 1 || list[0].ID != keep.ID || len(bad) != 1 || bad[0].ID != h.ID {
				t.Error(name, list, bad, e)
			}
		}
		if e := state(keep.ID); e != nil {
			t.Error(name, e)
		}
		if _, bad, e := l.Materials(study); e != nil || (len(bad) == 1 && bad[0].ID == spare.ID) != (x.file[:4] == "evid") {
			t.Error(name, bad, e)
		}
		y, e := l.Reopen(study, other, l.ask(r, answer("short", l.material(name, "study-"+name, "dataset").ID)))
		if e != nil {
			t.Error(name, e)
		} else if _, e = l.WithdrawRequest(study, other, y.ID, CloseRequest{l.next("back"), "合成"}); e != nil {
			t.Error(name, e)
		}
		if x.from != "" {
			app.Must(t, os.Remove(dir+x.file))
		} else {
			app.Must(t, os.WriteFile(dir+x.file, old, 0600))
		}
	}
	app.Must(t, state(h.ID))
	app.Must(t, grounds())
	app.Must(t, fix())

	// A confirmed request got a line that nobody wrote.
	x := l.reopen(r, answer("short", l.material("last", "study-L", "dataset").ID))
	_, e := l.confirm(x.ID, []string{"short"})
	app.Must(t, e)
	app.Must(t, os.MkdirAll(dir+"reopens/"+x.ID, 0700))
	app.Must(t, os.WriteFile(dir+"reopens/"+x.ID+"/events.jsonl", []byte("{}\n"), 0600))
	_, e = l.Reopening(study, x.ID)
	refused(t, e, refs.ErrDamaged)
	app.Must(t, state(h.ID))
}

// Who reads without the lock goes as far as the end of the order says, and takes no
// earlier end for it.
func TestResolveEnd(t *testing.T) {
	l := setup(t)
	first := l.register(l.hypothesis(l.predict("minus", "positive")))
	second := l.register(l.hypothesis(l.predict("minus", "negative")))
	at := "reasoning-ends/" + study.Dir() + "/v"
	lines := func(n string) func([]byte) []byte {
		return func(b []byte) []byte { return bytes.Replace(b, []byte(`"lines":2`), []byte(`"lines":`+n), 1) }
	}
	for name, x := range map[string]struct {
		edit   func([]byte) []byte
		first  error
		second error
	}{
		"as it is": {func(b []byte) []byte { return b }, nil, nil},
		"lost":     {removed, nil, refs.ErrNotFound},
		"older":    {func([]byte) []byte { return readFile(t, l.Workspace+"/"+at+"1.json") }, refs.ErrDamaged, refs.ErrDamaged},
		"none":     {lines("0"), refs.ErrDamaged, refs.ErrDamaged},
		"negative": {lines("-1"), refs.ErrDamaged, refs.ErrDamaged},
		"fewer":    {lines("1"), refs.ErrDamaged, refs.ErrDamaged},
		"more":     {lines("3"), refs.ErrDamaged, refs.ErrDamaged},
		"no end":   {func([]byte) []byte { return []byte("{}") }, refs.ErrDamaged, refs.ErrDamaged},
		"another": {func(b []byte) []byte {
			b[bytes.Index(b, []byte(`"sha256":"`))+len(`"sha256":"`)] ^= 1
			return b
		}, refs.ErrDamaged, refs.ErrDamaged},
	} {
		back := l.spoil(at+"2.json", x.edit)
		for i, h := range []HypothesisView{first, second} {
			func() {
				defer func() {
					if p := recover(); p != nil {
						t.Error(name, i, "panic", p)
					}
				}()
				_, e := l.Resolve(refs.Ref{Study: study, Kind: "hypothesis", ID: h.ID, Version: 1, SHA256: h.SHA256})
				if want := []error{x.first, x.second}[i]; !errors.Is(e, want) {
					t.Errorf("%s %d: got %v, want %v", name, i, e, want)
				}
			}()
		}
		if _, _, e := l.Hypotheses(study); (e != nil) != (name != "as it is") {
			t.Error(name, e)
		}
		back()
	}
}
