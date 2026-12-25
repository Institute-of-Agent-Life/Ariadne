package access

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	files "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func capture(r refs.Ref) Target { return Target{Capture: &r} }

var logFile = Place{inWork, "access/t01@synthetic/log.jsonl"}

// putLog writes a log with the end that fits it, so that only what the lines say
// can be wrong.
func (w *world) putLog(text string) {
	whole := strings.TrimSuffix(text, "\n") + "\n"
	mark, e := json.Marshal(end{Lines: strings.Count(whole, "\n"), SHA256: files.Hash([]byte(whole)), Erasures: []decided{}})
	must(w.t, e)
	w.write(logFile, text)
	w.write(Place{inWork, endFile(t01)}, string(mark))
}

func TestS01_R18_08_Revoke(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	must(t, s.Check(&t01, Original, capture(mays)))
	withdraw(t, s, "q1", may, Keep{})
	is(t, "after it returned", s.Check(&t01, Original, capture(mays)), ErrRevoked)
	is(t, "another process", w.open().Check(&t01, Original, capture(mays)), ErrRevoked)
	must(t, s.Check(&t01, Original, capture(junes)))

	// The real study of the same id has permissions of its own.
	other := may
	other.Study = actual
	w.under["actual"] = []refs.Ref{other}
	row := refs.Ref{Study: actual, Kind: "capture", ID: "actual"}
	must(t, s.Check(&actual, Original, capture(row)))
	withdraw(t, s, "q1", other, Keep{})
	is(t, "the real one", s.Check(&actual, Original, capture(row)), ErrRevoked)
	lines, e := s.LogLocked(actual)
	if must(t, e); len(lines) != 1 {
		t.Error("both studies share a log", lines)
	}
}

func TestS01_R18_08_OnlyResearcher(t *testing.T) {
	t.Parallel()
	s, _ := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	for _, by := range []refs.Actor{{}, refs.Assistant("job-1", "seat")} {
		_, e := s.RevokeLocked(t01, by, RevokeRequest{RequestID: "a", Subject: about(june)})
		is(t, "revoke", e, refs.ErrIdentity)
		_, e = s.LicenseLocked(t01, by, LicenseRequest{RequestID: "b", Subject: about(may), Basis: "x"})
		is(t, "license", e, refs.ErrIdentity)
		_, e = s.RestoreLocked(t01, by, RestoreRequest{"c", x.Seq})
		is(t, "restore", e, refs.ErrIdentity)
		_, e = s.EraseLocked(t01, by, EraseRequest{"d", x.Seq, "p", []string{"i"}})
		is(t, "erase", e, refs.ErrIdentity)
	}
	if lines, _ := s.LogLocked(t01); len(lines) != 1 {
		t.Error(lines)
	}
}

func TestS01_R18_08_Restore(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	a, b := withdraw(t, s, "q1", may, Keep{}), withdraw(t, s, "q2", may, Keep{})
	settle := func(request string, seq int) error {
		_, e := s.RestoreLocked(t01, refs.Researcher(), RestoreRequest{request, seq})
		return e
	}
	must(t, settle("q3", a.Seq))
	is(t, "one of two is settled", s.Check(&t01, Original, capture(mays)), ErrRevoked)
	is(t, "settled twice", settle("q4", a.Seq), ErrSettled)
	is(t, "no such line", settle("q5", 99), refs.ErrNotFound)
	must(t, settle("q6", b.Seq))
	must(t, s.Check(&t01, Original, capture(mays)))

	until := day.Add(time.Hour)
	granted := permit(t, s, "q7", may, &until, Keep{})
	is(t, "a license is no revocation", settle("q8", granted.Seq), ErrSettled)
	w.now = until
	lines, e := s.LogLocked(t01)
	must(t, e)
	over := lines[len(lines)-1]
	if over.Type != expired || over.License != granted.Seq || over.By != nil {
		t.Fatalf("%+v", over)
	}
	is(t, "an expiry", settle("q9", over.Seq), ErrExpired)
	if again, _ := s.LogLocked(t01); len(again) != len(lines) {
		t.Error("the expiry is written twice")
	}
	// Only a new license helps, and it does not settle a revocation.
	next := until.Add(time.Hour)
	permit(t, s, "q10", may, &next, Keep{})
	must(t, s.Check(&t01, Original, capture(mays)))
	c := withdraw(t, s, "q11", may, Keep{})
	permit(t, s, "q12", may, nil, Keep{})
	is(t, "a license after a revocation", s.Check(&t01, Original, capture(mays)), ErrRevoked)
	must(t, settle("q13", c.Seq))
	must(t, s.Check(&t01, Original, capture(mays)))
}

func TestS01_R18_08_Request(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	a := withdraw(t, s, "q1", may, Keep{Citation: true})
	w.now = w.now.Add(time.Hour)
	if b := withdraw(t, s, "q1", may, Keep{Citation: true}); b.Seq != a.Seq || !b.At.Equal(a.At) {
		t.Errorf("%+v", b)
	}
	_, e := s.RevokeLocked(t01, refs.Researcher(), RevokeRequest{RequestID: "q1", Subject: about(june)})
	is(t, "other content", e, refs.ErrConflict)
	wrong := june
	wrong.Study = actual
	for name, x := range map[string]Subject{
		"none": {}, "kind": about(dataset), "another study": about(wrong), "digest": {Kind: "file", SHA256: "ABC"},
		"both": {Kind: "batch", Ref: &june, SHA256: may.SHA256}, "mixed": {Kind: "run", Ref: &june},
	} {
		_, e = s.RevokeLocked(t01, refs.Researcher(), RevokeRequest{RequestID: "q2", Subject: x})
		is(t, name, e, refs.ErrInvalid)
	}
	_, e = s.LicenseLocked(t01, refs.Researcher(), LicenseRequest{RequestID: "q3", Subject: about(may), Basis: " "})
	is(t, "no basis", e, refs.ErrInvalid)
}

func TestS01_R18_08_Expiry(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	until := day.Add(time.Hour)
	permit(t, s, "q1", may, &until, Keep{Derived: true})
	log := w.text(logFile)
	w.now = until.Add(-time.Nanosecond)
	must(t, s.Check(&t01, Original, capture(mays)))
	w.now = until
	is(t, "at the date", s.Check(&t01, Original, capture(mays)), ErrRevoked)
	must(t, s.Check(&t01, Derived, capture(mays)))
	if w.text(logFile) != log {
		t.Error("the check wrote to the log")
	}
	// It was seen to be over, and stays so when the clock goes back.
	w.now = day
	is(t, "clock set back", s.Check(&t01, Original, capture(mays)), ErrRevoked)
	is(t, "another process", w.open().Check(&t01, Original, capture(mays)), ErrRevoked)

	// Also if the clock was already written in the same second.
	s, w = lab(t)
	until = day.Add(time.Hour + 500*time.Millisecond)
	permit(t, s, "q1", may, &until, Keep{})
	w.now = until.Add(-time.Nanosecond)
	must(t, s.Check(&t01, Original, capture(mays)))
	w.now = until
	is(t, "within a second", s.Check(&t01, Original, capture(mays)), ErrRevoked)
	w.now = day
	is(t, "within a second, clock set back", s.Check(&t01, Original, capture(mays)), ErrRevoked)
}

// A clock that cannot be kept could let a license come back.
func TestS01_R18_08_ClockUnwritable(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	until := day.Add(time.Hour)
	permit(t, s, "q1", may, &until, Keep{})
	dir := filepath.Dir(w.name(logFile))
	w.now = until.Add(-2 * time.Minute)
	must(t, os.Chmod(dir, 0500))
	is(t, "cannot be written", s.Check(&t01, Original, capture(mays)), ErrUnknown)
	must(t, os.Chmod(dir, 0700))
	must(t, s.Check(&t01, Original, capture(mays)))
	must(t, os.WriteFile(dir+"/clock.json", []byte("{"), 0600))
	is(t, "cannot be read", s.Check(&t01, Original, capture(mays)), ErrUnknown)
	w.lose("work/access/t01@synthetic/clock.json")
	is(t, "is lost", s.Check(&t01, Original, capture(mays)), refs.ErrDamaged)
}

func TestS01_R18_08_DamagedLog(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	withdraw(t, s, "q1", may, Keep{})
	withdraw(t, s, "q2", may, Keep{})
	text := w.text(logFile)
	lines := strings.SplitAfter(text, "\n")
	self, e := json.Marshal(refs.Researcher())
	must(t, e)
	other, e := json.Marshal(refs.Assistant("j", "s"))
	must(t, e)
	for what, bad := range map[string]string{
		"cut": text[:len(text)-9], "without its end": strings.TrimSuffix(text, "\n"), "empty": "",
		"a line lost": lines[1], "out of order": lines[1] + lines[0], "unknown member": strings.Replace(text, `"seq":2`, `"seq":2,"x":1`, 1),
		"another writer": strings.Replace(text, string(self), string(other), 1), "another kind": strings.Replace(text, `"type":"revoke"`, `"type":"note"`, 1),
	} {
		if bad == text {
			t.Fatal(what, "changes nothing")
		}
		w.putLog(bad)
		is(t, what, s.Check(&t01, Original, capture(junes)), ErrUnknown)
		_, e := s.RevokeLocked(t01, refs.Researcher(), RevokeRequest{RequestID: "q3", Subject: about(june)})
		is(t, what+", write", e, ErrUnknown)
	}
	w.putLog(text)
	must(t, s.Check(&t01, Original, capture(junes)))
	must(t, os.Chmod(w.name(logFile), 0000))
	is(t, "not readable", s.Check(&t01, Original, capture(junes)), ErrUnknown)
}

// Nothing stands between the old log and the new one.
func TestS01_R18_08_RevokeInterrupted(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	withdraw(t, s, "q1", june, Keep{})
	w.write(Place{inWork, "access/t01@synthetic/.tmp-log.jsonl"}, `{"seq":1,"ty`)
	must(t, s.Check(&t01, Original, capture(mays)))
	withdraw(t, s, "q2", may, Keep{})
	is(t, "after it", s.Check(&t01, Original, capture(mays)), ErrRevoked)
}

// A permission for a run that is kept in the wrong study would be found by nobody.
func TestS01_R18_08_RunOfAnotherStudy(t *testing.T) {
	t.Parallel()
	other := refs.Study{ID: "t02", Synthetic: true}
	for name, c := range map[string]struct {
		change func(w *world, s *Store)
		study  refs.Study
		want   error
	}{
		"its own": {func(*world, *Store) {}, t01, nil}, "another": {func(*world, *Store) {}, other, ErrStudy},
		"of its base": {func(w *world, _ *Store) {
			x := w.runs["r1"]
			x.Study, x.Base = nil, "r2"
			y := w.runs["r2"]
			y.Base = ""
			w.runs["r1"], w.runs["r2"] = x, y
		}, other, ErrStudy},
		"nobody can tell":  {func(w *world, _ *Store) { w.fails = "Run" }, t01, ErrUnknown},
		"nobody is asked":  {func(_ *world, s *Store) { s.Origins = nil }, t01, ErrUnwired},
		"from before that": {func(w *world, _ *Store) { x := w.runs["r1"]; x.Study = nil; w.runs["r1"] = x }, other, nil},
	} {
		for _, act := range []string{"revoke", "license"} {
			s, w := lab(t)
			c.change(w, s)
			r := first
			r.Study = c.study
			var e error
			if act == "revoke" {
				_, e = s.RevokeLocked(c.study, refs.Researcher(), RevokeRequest{RequestID: "a", Subject: about(r)})
			} else {
				_, e = s.LicenseLocked(c.study, refs.Researcher(), LicenseRequest{RequestID: "a", Subject: about(r), Basis: "x"})
			}
			if is(t, name+", "+act, e, c.want); c.want != nil && w.there(Place{inWork, "access/" + c.study.Dir()}) {
				t.Error(name, act, "is on record")
			}
			if c.want == nil {
				is(t, name, s.Check(nil, Original, Target{Run: "r1"}), map[string]error{"revoke": ErrRevoked, "license": nil}[act])
			}
		}
	}
	// It was given while the run could be read, and is sent again.
	s, w := lab(t)
	x := withdraw(t, s, "q1", first, Keep{})
	w.fails = "Run"
	if y := withdraw(t, s, "q1", first, Keep{}); y.Seq != x.Seq {
		t.Error(y)
	}
}

// How far the clock was seen is kept for every second, so it cannot be set back
// between two checks without a license coming back.
func TestS01_R18_08_EverySecond(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	until := day.Add(time.Hour)
	must(t, s.Check(&t01, Original, capture(mays)))
	if w.there(Place{inWork, "access/" + t01.Dir()}) {
		t.Error("a study without a log has a clock")
	}
	permit(t, s, "q1", may, &until, Keep{})
	at := Place{inWork, "access/t01@synthetic/clock.json"}
	for _, later := range []time.Duration{0, time.Second, 90 * time.Second} {
		w.now = day.Add(later)
		must(t, s.Check(&t01, Original, capture(mays)))
		if x, e := s.seen(t01); e != nil || !x.Equal(w.now) {
			t.Error(later, x, e)
		}
	}
	text := w.text(at)
	w.now = w.now.Add(999 * time.Millisecond)
	if must(t, s.Check(&t01, Original, capture(mays))); w.text(at) != text {
		t.Error("written twice in a second")
	}
	w.now = w.now.Add(time.Second)
	must(t, os.Chmod(filepath.Dir(w.name(logFile)), 0500))
	is(t, "cannot be written", s.Check(&t01, Original, capture(mays)), ErrUnknown)
	must(t, os.Chmod(filepath.Dir(w.name(logFile)), 0700))
}

// The name under which a file is written first can lead to something else.
func TestS01_R18_08_TempIsNew(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	withdraw(t, s, "q1", june, Keep{})
	precious := filepath.Join(w.dir, "work", "precious")
	must(t, os.WriteFile(precious, []byte("研究资料"), 0600))
	tmp := filepath.Join(filepath.Dir(w.name(logFile)), ".tmp-log.jsonl")
	for i, link := range []func(string, string) error{os.Link, os.Symlink} {
		must(t, link(precious, tmp))
		withdraw(t, s, "l"+string(rune('0'+i)), may, Keep{})
		if raw, _ := os.ReadFile(precious); string(raw) != "研究资料" {
			t.Errorf("%.20s", raw)
		}
	}
}
