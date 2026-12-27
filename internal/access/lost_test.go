package access

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	files "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// copied is the same world with files of its own.
func (w *world) copied(t testing.TB) *world {
	t.Helper()
	next := *w
	next.t, next.dir = t, t.TempDir()
	must(t, os.CopyFS(next.dir, os.DirFS(w.dir)))
	return &next
}

// lossLab has something of every record: a license that ran out, withdrawals,
// an erasure that ended and one that was interrupted, and content put aside.
func lossLab(t *testing.T) (*world, string) {
	t.Helper()
	s, w := lab(t)
	until := day.Add(time.Hour)
	permit(t, s, "q0", june, &until, Keep{Citation: true})
	l := lease(t, s, capture(mays))
	w.write(Place{inWork, draft.Path + "/content.json"}, "合成副本")
	w.write(Place{inRuns, draftIn.Path + "/out.txt"}, "合成结果")
	x := withdraw(t, s, "q1", may, Keep{})
	must(t, l.Close())
	w.now = until
	is(t, "the license ran out", s.Check(&t01, Original, capture(junes)), ErrRevoked)
	p := planned(t, s, x.Seq)
	_, e := erase(s, "e1", p, inputFile, quoteFile)
	must(t, e)
	p = planned(t, s, x.Seq)
	interrupt(t, s, "wrote files.json", 2, func() { erase(s, "e2", p, mayFile) })
	w.now = day // set back
	return w, l.ID()
}

// look tells everything that the package says, and how much of it is a refusal
// for want of an answer.
func (w *world) look(t testing.TB) (string, int) {
	var out bytes.Buffer
	unsure := 0
	tell := func(what string, v any, e error) {
		if e != nil {
			v = nil
			if !isRevoked(e) {
				unsure++
			}
		}
		raw, err := json.Marshal(v)
		must(t, err)
		fmt.Fprintf(&out, "%s %s %v\n", what, raw, e)
	}
	s := w.open()
	for name, target := range map[string]Target{"may": capture(mays), "june": capture(junes)} {
		tell(name, nil, s.Check(&t01, Original, target))
		tell(name+" cited", nil, s.Check(&t01, Citation, target))
	}
	tell("resume", nil, s.ResumeLocked())
	for _, run := range []string{"r1", "r2"} {
		x, e := s.Erased(run)
		tell("erased "+run, x, e)
		b, e := s.Bases(run)
		tell("base "+run, b, e)
	}
	lines, e := s.LogLocked(t01)
	tell("log", lines, e)
	p, e := s.PlanLocked(t01, 2)
	tell("plan", p, e)
	return sortedLines(out.String()), unsure
}

func isRevoked(e error) bool { _, ok := e.(*Revoked); return ok }

func sortedLines(s string) string {
	list := strings.Split(s, "\n")
	slices.Sort(list)
	return strings.Join(list, "\n")
}

// Whatever is lost of the records, a last line, a file or a folder, the answers
// stay as they were or are refusals. They are never as if nothing had been
// withdrawn.
func TestS01_R18_08_NothingLostUnnoticed(t *testing.T) {
	t.Parallel()
	w, id := lossLab(t)
	whole, unsure := w.copied(t).look(t)
	if unsure != 0 {
		t.Fatal(whole)
	}
	check := func(what string, take func(w *world) error) {
		next := w.copied(t)
		must(t, take(next))
		if now, unsure := next.look(t); now != whole && unsure == 0 {
			t.Errorf("%s is lost, and nobody is told:\n%s\n--- was\n%s", what, now, whole)
		}
	}
	seen := 0
	for _, top := range []string{"work/access", "work/" + endDir, "work/erasures", "work/quarantine", "runs/.quarantine"} {
		must(t, filepath.WalkDir(filepath.Join(w.dir, top), func(name string, d fs.DirEntry, e error) error {
			must(t, e)
			rel, _ := filepath.Rel(w.dir, name)
			if strings.HasPrefix(rel, "runs/.quarantine/"+id+"/") || strings.HasPrefix(rel, "work/quarantine/"+id+"/0") {
				return nil // content, which may be lost
			}
			if rel == "runs/.quarantine" || rel == "runs/.quarantine/"+id {
				return nil
			}
			seen++
			check(rel, func(w *world) error { return os.RemoveAll(filepath.Join(w.dir, rel)) })
			if !strings.HasSuffix(rel, ".jsonl") {
				return nil
			}
			raw, e := os.ReadFile(name)
			must(t, e)
			lines := bytes.SplitAfter(bytes.TrimSuffix(raw, []byte("\n")), []byte("\n"))
			for i := range lines {
				check(fmt.Sprintf("%s from line %d", rel, i+1), func(w *world) error {
					return os.WriteFile(filepath.Join(w.dir, rel), bytes.Join(lines[:i], nil), 0600)
				})
			}
			return nil
		}))
	}
	if seen < 15 {
		t.Error("only", seen, "records")
	}
}

// object is a JSON object that keeps the order of its members.
type object []member

type member struct {
	name string
	v    any
}

func (o object) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	for i, m := range o {
		raw, e := json.Marshal(m.v)
		if e != nil {
			return nil, e
		}
		fmt.Fprintf(&out, "%c%q:%s", "{,"[min(i, 1)], m.name, raw)
	}
	if len(o) == 0 {
		out.WriteByte('{')
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

func parsed(t testing.TB, raw string) any {
	t.Helper()
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	var next func() any
	next = func() any {
		at, e := d.Token()
		must(t, e)
		switch at {
		case json.Delim('{'):
			out := object{}
			for d.More() {
				name, e := d.Token()
				must(t, e)
				out = append(out, member{name.(string), next()})
			}
			d.Token()
			return out
		case json.Delim('['):
			out := []any{}
			for d.More() {
				out = append(out, next())
			}
			d.Token()
			return out
		}
		return at
	}
	v := next()
	if again, e := json.Marshal(v); e != nil || string(again) != strings.TrimSpace(raw) {
		t.Fatalf("%s was read as %s", raw, again)
	}
	return v
}

// resealed gives a record the digest that it would have had like this.
func resealed(t testing.TB, v any) any {
	t.Helper()
	x, _ := v.(object)
	i := slices.IndexFunc(x, func(m member) bool { return m.name == "record_sha256" })
	if i < 0 {
		return v
	}
	x = slices.Clone(x)
	x[i].v = ""
	raw, e := json.Marshal(x)
	must(t, e)
	x[i].v = files.Hash(raw)
	return x
}

// without gives the value with each of its members taken away or null in turn.
func without(v any, path string, yield func(what string, v any)) {
	switch x := v.(type) {
	case object:
		for i, m := range x {
			name := path + "/" + m.name
			yield("no "+name, slices.Delete(slices.Clone(x), i, i+1))
			put := func(what string, v any) {
				next := slices.Clone(x)
				next[i].v = v
				yield(what, next)
			}
			if m.v != nil {
				put("null "+name, nil)
			}
			without(m.v, name, put)
		}
	case []any:
		for i := range min(len(x), 2) {
			without(x[i], fmt.Sprintf("%s/%d", path, i), func(what string, v any) {
				next := slices.Clone(x)
				next[i] = v
				yield(what, next)
			})
		}
	}
}

// A member that is not there never means that nothing has to stay, that there is
// no date or that nothing was read.
func TestS01_R18_08_MissingMembers(t *testing.T) {
	t.Parallel()
	w, _ := lossLab(t)
	whole, _ := w.copied(t).look(t)
	seen := 0
	for _, top := range []string{"work/access", "work/" + endDir, "work/erasures", "work/quarantine"} {
		must(t, filepath.WalkDir(filepath.Join(w.dir, top), func(name string, d fs.DirEntry, e error) error {
			must(t, e)
			if d.IsDir() || filepath.Ext(name) != ".json" || strings.HasSuffix(filepath.Dir(name), "/0") {
				return nil
			}
			raw, e := os.ReadFile(name)
			must(t, e)
			rel, _ := filepath.Rel(w.dir, name)
			without(parsed(t, string(raw)), rel, func(what string, v any) {
				seen++
				for _, v := range []any{v, resealed(t, v)} { // its digest alone would tell, and the rest must too
					bad, e := json.Marshal(v)
					must(t, e)
					next := w.copied(t)
					must(t, os.WriteFile(filepath.Join(next.dir, rel), bad, 0600))
					if now, unsure := next.look(t); now != whole && unsure == 0 {
						t.Errorf("%s: nobody is told", what)
					}
					must(t, os.RemoveAll(next.dir)) // there are thousands, and kept until the end they fill the disk
				}
			})
			return nil
		}))
	}
	if seen < 100 {
		t.Error("only", seen, "members")
	}

	// One line alone has no end to compare it with.
	until := day.Add(time.Hour)
	for _, first := range []func(*Store) Entry{
		func(s *Store) Entry { return withdraw(t, s, "q1", may, Keep{Original: true}) },
		func(s *Store) Entry { return permit(t, s, "q1", may, &until, Keep{}) },
	} {
		s, w := lab(t)
		first(s)
		must(t, s.Work.RemoveAll(endDir))
		text := w.text(logFile)
		without(parsed(t, text), "line", func(what string, v any) {
			if what == "null line/expires_at" {
				return // no date
			}
			bad, e := json.Marshal(v)
			must(t, e)
			w.write(logFile, string(bad)+"\n")
			is(t, what, s.Check(&t01, Original, capture(junes)), ErrUnknown)
		})
		w.write(logFile, text)
		must(t, s.Check(&t01, Original, capture(junes)))
	}
}

// What is behind after an interruption is no loss.
func TestS01_R18_08_WriteInterrupted(t *testing.T) {
	t.Parallel()
	until := day.Add(time.Hour)
	for _, step := range []string{"wrote clock.json", "wrote log.jsonl", "wrote end.json"} {
		s, w := lab(t)
		interrupt(t, s, step, 1, func() { permit(t, s, "q1", may, &until, Keep{}) })
		w.now = until
		s = w.open()
		interrupt(t, s, "wrote log.jsonl", 1, func() { permit(t, s, "q1", may, &until, Keep{}); s.LogLocked(t01) })
		s = w.open()
		if x := permit(t, s, "q1", may, &until, Keep{}); x.Seq != 1 {
			t.Error(step, x.Seq)
		}
		lines, e := s.LogLocked(t01)
		if must(t, e); len(lines) != 2 || lines[1].Type != expired {
			t.Errorf("%s: %+v", step, lines)
		}
		is(t, step, s.Check(&t01, Original, capture(mays)), ErrRevoked)
	}
}

// The trouble of one study does not reach the others, except where nobody can
// tell which study is meant.
func TestS01_R18_08_OneStudyDamaged(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	other := refs.Study{ID: "t02", Synthetic: true}
	batch := refs.Ref{Study: other, Kind: "batch", ID: "b", Version: 1}
	row := refs.Ref{Study: other, Kind: "capture", ID: "other"}
	w.under["other"] = []refs.Ref{batch}
	withdraw(t, s, "q1", june, Keep{})
	w.write(logFile, "{")
	is(t, "its own", s.Check(&t01, Original, capture(mays)), ErrUnknown)
	w.write(Place{inRuns, "r5/run.json"}, "r5")
	w.runs["r5"] = Run{ID: "r5"}
	is(t, "a run of no study", s.Check(&other, Original, Target{Run: "r5"}), ErrUnknown)
	must(t, s.Check(&other, Original, capture(row)))
	withdraw(t, s, "q1", batch, Keep{})
	is(t, "the other", s.Check(&other, Original, capture(row)), ErrRevoked)
}
