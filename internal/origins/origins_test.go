package origins

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/access"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const (
	mayA  = "id,text\na1,合成一\na2,合成二\n"
	mayB  = "id,text\nb1,合成三\n"
	june  = "id,text\na1,合成一\na2,合成二改\n"
	extra = "id,text\na1,另一张表\n"
)

func held(study refs.Study, texts ...string) (out []refs.Ref) {
	for _, s := range texts {
		out = append(out, access.File(study, sum(s)))
	}
	return out
}

// A dataset rests on its batches and on both sides of its joins. An item of it rests
// on its own batch and on the one file that has its row.
func TestS01_R18_08_UnderDataset(t *testing.T) {
	t.Parallel()
	l := open(t)
	first, second, side := l.enter(t01, "2025-05-03", mayA, mayB), l.enter(t01, "2025-06-03", june), l.enter(t01, "2025-06-04", extra)
	alone := l.enter(t01, "2025-06-05", "id,text\nz,无关\n")
	plain := l.dataset(t01, nil, first, second)
	joined := l.dataset(t01, []refs.Ref{l.join(t01, second, side)}, second)
	row, right, stray := l.rows(first.batch)["合成三"], l.rows(side.batch)["另一张表"], l.rows(alone.batch)["无关"]
	for name, tc := range map[string]struct {
		access.Target
		want []refs.Ref
	}{
		"batches":        {access.Target{Dataset: &plain}, append(held(t01, mayA, mayB, june), first.batch, second.batch)},
		"a join":         {access.Target{Dataset: &joined}, append(held(t01, june, extra), second.batch, side.batch)},
		"a capture":      {access.Target{Capture: &row}, append(held(t01, mayB), first.batch)},
		"an item":        {access.Target{Dataset: &plain, Item: &row}, append(held(t01, mayB), first.batch)},
		"a row it joins": {access.Target{Dataset: &joined, Item: &right}, append(held(t01, extra), side.batch)},
	} {
		got, err := l.Under(tc.Target)
		must(t, err)
		same(t, name, got, tc.want)
	}
	_, err := l.Under(access.Target{Dataset: &plain, Item: &stray})
	is(t, "an item of another batch", err, refs.ErrNotFound)
	bad := plain
	bad.SHA256 = sum("other")
	_, err = l.Under(access.Target{Dataset: &bad})
	is(t, "another dataset", err, refs.ErrDigest)
	bad = plain
	bad.Study = other
	_, err = l.Under(access.Target{Dataset: &bad})
	is(t, "of another study", err, refs.ErrNotFound)
	_, err = l.Under(access.Target{Run: "r1"})
	is(t, "a run", err, refs.ErrKind)
}

// A passage rests on the version of the source that it quotes, and on no other one.
func TestS01_R18_08_UnderPassage(t *testing.T) {
	t.Parallel()
	l := open(t)
	old := l.article("s1", 0, "合成原文甲。")
	now, side := l.article("s1", 1, "合成原文乙。"), l.article("s2", 0, "合成原文丙。")
	quoted := l.quote(old, "合成原文甲")
	for name, tc := range map[string]struct {
		access.Target
		want []refs.Ref
	}{
		"a source":            {access.Target{Source: &now}, append(held(t01, "合成原文乙。"), now)},
		"a passage":           {access.Target{Source: &old, Passage: &quoted}, append(held(t01, "合成原文甲。"), old)},
		"by the next version": {access.Target{Source: &now, Passage: &quoted}, append(held(t01, "合成原文甲。"), old)},
	} {
		got, err := l.Under(tc.Target)
		must(t, err)
		same(t, name, got, tc.want)
	}
	_, err := l.Under(access.Target{Source: &side, Passage: &quoted})
	is(t, "a passage of another source", err, refs.ErrNotFound)
	list, err := l.Contents(refs.Ref{Study: t01, Kind: "source", ID: "s1"})
	must(t, err)
	same(t, "all versions", list, digests("合成原文甲。", "合成原文乙。"))
	for _, ref := range []refs.Ref{{Study: t01, Kind: "source", ID: "s9"}, {Study: other, Kind: "source", ID: "s1"}, {Study: t01, Kind: "batch", ID: "s1"}} {
		_, err = l.Contents(ref)
		is(t, ref.ID, err, refs.ErrNotFound)
	}
	_, err = l.Contents(quoted)
	is(t, "a passage has no files", err, refs.ErrKind)
	_, err = l.Contents(refs.Ref{Study: t01, Kind: "source", ID: "../s1"})
	is(t, "no id", err, refs.ErrInvalid)
	bad := now
	bad.SHA256 = old.SHA256
	_, err = l.Contents(bad)
	is(t, "another digest", err, refs.ErrDigest)
	bad = now
	bad.Version = 0
	_, err = l.Contents(bad)
	is(t, "a digest of no version", err, refs.ErrInvalid)
	second := l.work("library/" + t01.Dir() + "/sources/s1/v2.json")
	text, err := os.ReadFile(second)
	must(t, err)
	must(t, os.Remove(second))
	_, err = l.Contents(now)
	is(t, "the version that is named is lost", err, refs.ErrDamaged)
	_, err = l.Contents(old)
	is(t, "a later one is lost", err, refs.ErrDamaged)
	past := l.work("intents/" + t01.Dir())
	must(t, os.Rename(past, past+"-away"))
	list, err = l.Contents(old)
	must(t, err)
	same(t, "from before the journal, where nobody can tell", list, digests("合成原文甲。"))
	must(t, os.Rename(past+"-away", past))
	must(t, os.WriteFile(second, text, 0600))
	must(t, os.Remove(l.work("library/"+t01.Dir()+"/sources/s1/v1.json")))
	if _, err = l.Contents(old); err == nil {
		t.Error("a version is lost")
	}
}

// What a batch had is known as long as its record is there, and that is never erased.
func TestS01_R18_08_ContentsOfBatch(t *testing.T) {
	t.Parallel()
	l := open(t)
	x := l.enter(t01, "2025-05-03", mayA, mayB)
	stored := func(kind string) string {
		b, err := os.ReadFile(l.work(kind + "/" + t01.Dir() + "/" + x.batch.ID + ".jsonl"))
		must(t, err)
		return string(b)
	}
	want := digests(mayA, mayB, stored("captures"), stored("records"))
	for _, name := range []string{"", "raw/" + t01.Dir() + "/files/" + sum(mayA), "captures/" + t01.Dir() + "/" + x.batch.ID + ".jsonl"} {
		if name != "" {
			must(t, os.Remove(l.work(name)))
		}
		got, err := l.Contents(x.batch)
		must(t, err)
		same(t, "without "+name, got, want)
	}
	bad := x.batch
	bad.SHA256 = sum("x")
	_, err := l.Contents(bad)
	is(t, "another batch", err, refs.ErrDigest)
	bad = x.batch
	bad.Version = 1
	_, err = l.Contents(bad)
	is(t, "a version of it", err, refs.ErrInvalid)
	id := l.run(usual...)
	_, err = l.Contents(refs.Ref{Study: t01, Kind: "run", ID: id, SHA256: sum("x")})
	is(t, "another run", err, refs.ErrDigest)
	plain, err := l.Contents(refs.Ref{Study: t01, Kind: "run", ID: id})
	must(t, err)
	exact, err := l.Contents(refs.Ref{Study: t01, Kind: "run", ID: id, SHA256: l.sealed(id)})
	must(t, err)
	if same(t, "by its digest", exact, plain); len(plain) == 0 {
		t.Error("it made nothing")
	}

	// A snapshot also shows which records are gone, and names them.
	l = open(t)
	x = l.enter(t01, "2025-06-03", "id,text,date\na1,合成一,2025-05-01\na2,合成二,2025-05-01\n")
	l.after = &x.batch
	x = l.enter(t01, "2025-07-03", "id,text,date\na1,合成一,2025-05-01\n")
	gone, err := os.ReadFile(l.work("raw/" + t01.Dir() + "/batches/" + x.batch.ID + "/deletions_inferred.jsonl"))
	must(t, err)
	got, err := l.Contents(x.batch)
	must(t, err)
	if len(gone) == 0 || !slices.Contains(got, sum(string(gone))) {
		t.Errorf("%q: %v", gone, got)
	}
	copied := l.run(append(slices.Clone(usual), part{"gone.jsonl", "input", string(gone)})...)
	is(t, "a run on a copy of it", l.over(x.batch).Check(&t01, access.Derived, access.Target{Run: copied}), access.ErrRevoked)
}

// A text that was collected twice can be used by either capture. One of which the
// batch was erased does not stand in the way of the other.
func TestS01_R18_08_Captures(t *testing.T) {
	t.Parallel()
	l := open(t)
	first, second := l.enter(t01, "2025-05-03", mayA), l.enter(t01, "2025-06-03", june)
	l.enter(other, "2025-06-03", june)
	one, two := l.texts(first.batch)["合成一"], l.texts(second.batch)["合成二改"]
	a, b := l.rows(first.batch), l.rows(second.batch)
	check := func(what string, version refs.Ref, want ...refs.Ref) {
		t.Helper()
		got, err := l.Captures(version)
		must(t, err)
		same(t, what, got, want)
	}
	check("shown twice", one, a["合成一"], b["合成一"])
	check("shown once", two, b["合成二改"])
	l.enter(t01, "2025-07-03", "id,text,first\nz9,合成九,"+one.ID+"\n")
	check("another record only mentions it", one, a["合成一"], b["合成一"])
	next := one
	next.Version++
	check("no such version", next)
	next = one
	next.Study = refs.Study{ID: "t03"}
	check("no such study", next)
	_, err := l.Captures(a["合成一"])
	is(t, "a capture", err, refs.ErrKind)
	next.Study.ID = "../t01"
	_, err = l.Captures(next)
	is(t, "no study", err, refs.ErrInvalid)

	next = one
	next.SHA256 = two.SHA256
	_, err = l.Captures(next)
	is(t, "another digest", err, refs.ErrDigest)

	name := l.work("captures/" + t01.Dir() + "/" + second.batch.ID + ".jsonl")
	text, err := os.ReadFile(name)
	must(t, err)
	must(t, os.Remove(name))
	check("one was erased", one, a["合成一"])
	check("the only one was erased", two)
	access := l.over(l.enter(other, "2025-08-03", june).batch)
	_, err = access.CheckVersion(&t01, "original", two)
	is(t, "nothing shows it", err, refs.ErrNotFound)
	got, err := access.CheckVersion(&t01, "original", one)
	must(t, err)
	same(t, "the other one", []refs.Ref{got}, []refs.Ref{a["合成一"]})
	must(t, os.WriteFile(name, append(text, "{}\n"...), 0600))
	_, err = l.Captures(one)
	is(t, "one is damaged", err, refs.ErrDamaged)
}

// The caller can hold every lock of the study.
func TestS01_R18_08_TakesNoLock(t *testing.T) {
	t.Parallel()
	l := open(t)
	x := l.enter(t01, "2025-05-03", mayA)
	d, row, version, source := l.dataset(t01, nil, x), l.rows(x.batch)["合成一"], l.texts(x.batch)["合成一"], l.article("s1", 0, "合成原文甲。")
	table := string(l.exported(d).CSV)
	run := l.on(part{"t.csv", "input", table})
	must(t, l.Raw.Journal.Read(t01, refs.Everything(), func(*refs.View) error {
		for _, target := range []access.Target{{Dataset: &d}, {Capture: &row}, {Source: &source}} {
			_, err := l.Under(target)
			must(t, err)
		}
		_, err := l.Captures(version)
		must(t, err)
		_, err = l.Contents(x.batch)
		must(t, err)
		same(t, "its table", input(l.of(run), "t.csv").Of, append(held(t01, mayA, table), x.batch))
		_, err = l.Trace(start(run, l))
		must(t, err)
		_, err = l.Contents(refs.Ref{Study: t01, Kind: "run", ID: run})
		return err
	}))
}

// What is asked for by its id alone has to be as it was stored, if anything says how.
func TestS01_R18_08_ChangedRecord(t *testing.T) {
	t.Parallel()
	l := open(t)
	x := l.enter(t01, "2025-05-03", mayA)
	row, copied := l.rows(x.batch)["合成一"], l.run(usual[0], part{"b.csv", "input", mayA})
	source := l.article("s1", 0, "合成原文甲。")
	l.article("s1", 1, "合成原文乙。")
	a := l.permits()
	_, err := a.RevokeLocked(t01, me, access.RevokeRequest{RequestID: l.id(), Subject: access.Subject{Kind: "file", SHA256: sum(mayA)}})
	must(t, err)
	is(t, "a row", a.Check(&t01, access.Derived, access.Target{Capture: &row}), access.ErrRevoked)
	change := func(name, text string) (back func()) {
		t.Helper()
		raw, err := os.ReadFile(l.work(name))
		must(t, err)
		was, digit := sum(text), "0"
		if was[0] == '0' {
			digit = "1"
		}
		now := strings.Replace(string(raw), was, digit+was[1:], -1)
		if now == string(raw) {
			t.Fatal(name, "does not name the file")
		}
		must(t, os.WriteFile(l.work(name), []byte(now), 0600))
		return func() { must(t, os.WriteFile(l.work(name), raw, 0600)) }
	}
	name := "raw/" + t01.Dir() + "/batches/" + x.batch.ID + ".json"
	back, plain := change(name, mayA), refs.Ref{Study: t01, Kind: "batch", ID: x.batch.ID}
	is(t, "a row of a changed batch", a.Check(&t01, access.Derived, access.Target{Capture: &row}), access.ErrUnknown)
	_, err = l.Contents(plain)
	is(t, "a changed batch", err, refs.ErrDamaged)
	past := l.work("intents/" + t01.Dir())
	must(t, os.Rename(past, past+"-away"))
	_, err = l.Contents(plain)
	must(t, err) // it is from before the journal, so nothing says how it was
	must(t, os.Rename(past+"-away", past))
	back()
	_, err = l.Contents(plain)
	must(t, err)

	_, err = a.RevokeLocked(t01, me, access.RevokeRequest{RequestID: l.id(), Subject: access.Subject{Kind: "source", Ref: &source}})
	must(t, err)
	all := refs.Ref{Study: t01, Kind: "source", ID: "s1"}
	for n, text := range []string{"合成原文甲。", "合成原文乙。"} {
		back = change(fmt.Sprintf("library/%s/sources/s1/v%d.json", t01.Dir(), n+1), text)
		_, err = l.Contents(all)
		is(t, "a changed source", err, refs.ErrDamaged)
		if n == 1 {
			_, err = l.Contents(source)
			is(t, "whichever version is named", err, refs.ErrDamaged)
			is(t, "and what hangs on it", a.Check(nil, access.Derived, access.Target{Run: copied}), access.ErrUnknown)
		}
		back()
	}
	_, err = l.Contents(all)
	must(t, err)

	extra := l.work("library/" + t01.Dir() + "/sources/s1/v3.json")
	raw, err := os.ReadFile(l.work("library/" + t01.Dir() + "/sources/s1/v2.json"))
	must(t, err)
	must(t, os.WriteFile(extra, raw, 0600))
	_, err = l.Contents(all)
	is(t, "a version that was never stored", err, refs.ErrDamaged)
	must(t, os.Remove(extra))

	// A round that has read the journal before sees what is stored later.
	round := l.round()
	_, err = round.Contents(all)
	must(t, err)
	l.article("s1", 2, "合成原文丙。")
	list, err := round.Contents(all)
	must(t, err)
	same(t, "a later version", list, digests("合成原文甲。", "合成原文乙。", "合成原文丙。"))

	// Another line of the journal is damaged, so nobody knows whether it was about this.
	names, err := filepath.Glob(past + "/*.json")
	must(t, err)
	for _, name := range names {
		raw, err := os.ReadFile(name)
		must(t, err)
		if strings.Contains(string(raw), `"`+x.batch.ID+`"`) && strings.Contains(string(raw), x.batch.SHA256) {
			must(t, os.WriteFile(name, []byte("{}"), 0600))
		}
	}
	_, err = l.Contents(plain)
	is(t, "the record of it is damaged", err, refs.ErrDamaged)
	_, err = l.Contents(all)
	must(t, err)
}

// A change that is decided and only half there counts as nothing yet.
func TestS01_R18_08_HalfPublished(t *testing.T) {
	t.Parallel()
	l := open(t)
	x := l.enter(t01, "2025-05-03", mayA)
	version := l.texts(x.batch)["合成一"]
	d := l.dataset(t01, nil, x)
	next := rawdata.DatasetRequest{RequestID: "half", Selection: rawdata.Selection{Batches: []refs.Ref{x.batch}, Schemas: []refs.Ref{x.fields}, AsOf: day("2035-01-01"), CountBasis: rawdata.Latest, Deleted: "include"}}
	var ref refs.Ref
	func() {
		defer func() { recover(); l.Raw.Journal.Fault = nil }()
		l.Raw.Journal.Fault = func(at string) {
			if at == "outputs" {
				panic(at)
			}
		}
		o, err := l.Raw.CreateDataset(t01, me, next)
		must(t, err)
		ref = o.Ref
	}()
	list, err := filepath.Glob(l.work("datasets/" + t01.Dir() + "/*.json"))
	must(t, err)
	if len(list) != 2 || ref.ID != "" {
		t.Fatalf("not cut short: %v %v", list, ref)
	}
	for _, name := range list {
		if raw, err := os.ReadFile(name); err == nil && sum(string(raw)) != d.SHA256 {
			ref = refs.Ref{Study: t01, Kind: "dataset", ID: filepath.Base(name[:len(name)-len(".json")]), SHA256: sum(string(raw))}
		}
	}
	_, err = l.Under(access.Target{Dataset: &ref})
	is(t, "half published", err, refs.ErrNotFound)
	_, err = l.Under(access.Target{Dataset: &d})
	must(t, err)
	got, err := l.Captures(version)
	must(t, err)
	same(t, "the batch before it", got, []refs.Ref{l.rows(x.batch)["合成一"]})

	// The same text again, in a batch that is not there as a whole.
	l = open(t)
	x = l.enter(t01, "2025-05-03", mayA)
	version = l.texts(x.batch)["合成一"]
	want := []refs.Ref{l.rows(x.batch)["合成一"]}
	func() {
		defer func() { recover(); l.Raw.Journal.Fault = nil }()
		left := 2 // the import, and then the batch
		l.Raw.Journal.Fault = func(at string) {
			if at == "outputs" {
				if left--; left == 0 {
					panic(at)
				}
			}
		}
		l.enter(t01, "2025-06-03", june)
	}()
	list, err = filepath.Glob(l.work("raw/" + t01.Dir() + "/batches/*.json"))
	if must(t, err); len(list) != 2 {
		t.Fatal("not cut short:", list)
	}
	got, err = l.Captures(version)
	must(t, err)
	same(t, "half a batch", got, want)

	// The next version of a source.
	first := l.article("s1", 0, "合成原文甲。")
	sha, err := l.lib.AddFile(t01, me, []byte("合成原文乙。"))
	must(t, err)
	func() {
		defer func() { recover(); l.Raw.Journal.Fault = nil }()
		l.Raw.Journal.Fault = func(at string) {
			if at == "outputs" {
				panic(at)
			}
		}
		_, err := l.lib.AddSource(t01, me, library.SourceRequest{Head: library.Head{RequestID: "half", ID: "s1", BaseVersion: 1}, Article: library.Article{Title: "s1", Edition: "published", File: library.File{SHA256: sha, Kind: "text"}}})
		must(t, err)
	}()
	if _, err = os.Stat(l.work("library/" + t01.Dir() + "/sources/s1/v2.json")); err != nil {
		t.Fatal("not cut short:", err)
	}
	for _, ref := range []refs.Ref{first, {Study: t01, Kind: "source", ID: "s1"}} {
		files, err := l.Contents(ref)
		must(t, err)
		same(t, "half a version", files, digests("合成原文甲。"))
	}
	_, err = l.Contents(refs.Ref{Study: t01, Kind: "source", ID: "s1", Version: 2})
	is(t, "the half itself", err, refs.ErrDamaged)
}
