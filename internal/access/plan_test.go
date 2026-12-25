package access

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	files "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func TestS01_R18_08_Plan(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	w.outside = []string{"交接包 2030-04-01"}
	w.cited["r1"] = []Reliance{{"mainline", first}, {"manuscript", named("claim", "c1")}}
	x := withdraw(t, s, "q1", may, Keep{})
	p := planned(t, s, x.Seq)
	for _, at := range []Place{mayFile, quoteFile, inputFile, tableFile, recordFile, listFile, childFile} {
		verdict(t, p, at, Erasable)
	}
	verdict(t, p, mixedFile, Mixed)
	if i := verdict(t, p, bothFile, Shared); len(i.Holders) != 2 {
		t.Error("who still needs it:", i.Holders)
	}
	if i := verdict(t, p, scriptFile, Retained); i.Reason != "研究者的脚本" {
		t.Error(i.Reason)
	}
	// It has nothing of the batch, so it is no choice, and the run says so.
	if i := p.at(otherFile); i.ID != "" {
		t.Error("listed:", i)
	}
	if len(p.Affected) != 2 || p.Affected[0].Run != first || len(p.Affected[0].Others) != 1 || p.Affected[0].Others[0].Path != "evidence/june.csv" ||
		len(p.Affected[0].Cited) != 2 || p.Affected[1].Run != second {
		t.Errorf("runs: %+v", p.Affected)
	}
	if !slices.Equal(p.Outside, w.outside) || len(p.Missing) != 0 || len(p.InFlight) != 0 || p.Basis.Seq != x.Seq {
		t.Errorf("%v %v %v %+v", p.Outside, p.Missing, p.InFlight, p.Basis)
	}
	if again := planned(t, w.open(), x.Seq); again.SHA256 != p.SHA256 {
		t.Error("the digest is not stable")
	}
	for _, seq := range []int{0, 9} {
		_, e := s.PlanLocked(t01, seq)
		is(t, "no such end", e, refs.ErrNotFound)
	}
}

// Whoever needs a file must have lost the permission too, and nobody may ask to
// keep it.
func TestS01_R18_08_EveryHolderIsOver(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		second *Keep
		both   string
		mixed  string
	}{
		"june is permitted": {nil, Shared, Mixed}, "june too": {&Keep{}, Erasable, Erasable}, "june keeps it": {&Keep{Original: true}, Retained, Retained},
	} {
		s, _ := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		before := planned(t, s, x.Seq)
		if c.second == nil {
			verdict(t, before, bothFile, c.both)
			verdict(t, before, mixedFile, c.mixed)
			continue
		}
		y := withdraw(t, s, "q2", june, *c.second)
		p := planned(t, s, x.Seq)
		i := verdict(t, p, bothFile, c.both)
		verdict(t, p, mixedFile, c.mixed)
		found := false
		for _, h := range i.Holders {
			for _, end := range h.Ends {
				found = found || end.Seq == y.Seq && *end.Subject.Ref == june
			}
		}
		if !found {
			t.Error(name, "does not tell which other withdrawal it rests on:", i.Holders)
		}
		_, e := s.RestoreLocked(t01, refs.Researcher(), RestoreRequest{"q3", y.Seq})
		must(t, e)
		_, e = s.EraseLocked(t01, refs.Researcher(), EraseRequest{"e1", x.Seq, p.SHA256, []string{i.ID}})
		is(t, name+", then restored", e, ErrStale)
	}
}

// The withdrawal says what stays. The license counts only if its date is what
// ended it, and of several withdrawals the one that keeps wins.
func TestS01_R18_08_WhatStays(t *testing.T) {
	t.Parallel()
	all, until := Keep{Original: true, Derived: true, Citation: true}, day.Add(time.Hour)
	for name, c := range map[string]struct {
		licensed *Keep
		revoked  []Keep
		original string
		derived  string
	}{
		"withdrawn against the license":  {&all, []Keep{{}}, Erasable, Erasable},
		"withdrawn, derived stays":       {nil, []Keep{{Derived: true}}, Erasable, Retained},
		"withdrawn, original stays":      {nil, []Keep{{Original: true}}, Retained, Erasable},
		"withdrawn, citation stays":      {nil, []Keep{{Citation: true}}, Erasable, Erasable},
		"withdrawn twice, once to keep":  {nil, []Keep{{}, {Original: true, Derived: true}}, Retained, Retained},
		"expired, everything stays":      {&all, nil, Retained, Retained},
		"expired, nothing stays":         {&Keep{}, nil, Erasable, Erasable},
		"withdrawn, although it expired": {&all, []Keep{{}}, Erasable, Erasable},
	} {
		s, w := lab(t)
		if c.licensed != nil {
			permit(t, s, "q0", may, &until, *c.licensed)
			if len(c.revoked) == 0 || strings.Contains(name, "although") {
				w.now = until
			}
		}
		seq := 0
		for i, k := range c.revoked {
			if x := withdraw(t, s, "q"+string(rune('1'+i)), may, k); seq == 0 {
				seq = x.Seq
			}
		}
		if seq == 0 {
			lines, e := s.LogLocked(t01)
			must(t, e)
			seq = len(lines)
		}
		p := planned(t, s, seq)
		i := p.at(mayFile)
		if d := p.at(tableFile); i.Verdict != c.original || d.Verdict != c.derived || p.at(recordFile).Verdict != c.derived {
			t.Errorf("%s: %s %s", name, i.Verdict, d.Verdict)
		}
		if c.original == Retained && len(i.KeptBy) == 0 {
			t.Error(name, "does not tell who keeps it")
		}
		if c.licensed != nil && (p.Basis.License == nil || p.Basis.License.Keep != *c.licensed) {
			t.Error(name, "does not tell what the license said")
		}
	}
}

// What a file with the same content is about is not on record.
func TestS01_R18_08_SameContent(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	stray := Place{inWork, "raw/stray.csv"}
	w.twins = []Stored{{Place: stray, SHA256: w.write(stray, "合成五月\n"), Kind: Copy, Of: june, Holds: []refs.Ref{june}}, {Place: mayFile, SHA256: files.Hash([]byte("合成五月\n")), Kind: Original, Of: may}}
	x := withdraw(t, s, "q1", may, Keep{})
	p := planned(t, s, x.Seq)
	i := verdict(t, p, stray, SameContent)
	verdict(t, p, mayFile, Erasable)
	_, e := s.EraseLocked(t01, refs.Researcher(), EraseRequest{"e1", x.Seq, p.SHA256, []string{i.ID}})
	is(t, "chosen", e, ErrChoice)
	if !w.there(stray) {
		t.Error("it is gone")
	}
	is(t, "a run on it", s.CheckRun(&t01, Original, Run{Study: &t01, Inputs: []Input{{Path: "a.csv", SHA256: i.SHA256}}}), ErrRevoked)

	// An input that nobody says is of the batch is known by its content only.
	list := w.stored[markOf(first)]
	list[0].Holds = nil
	verdict(t, planned(t, s, x.Seq), inputFile, SameContent)
}

func TestS01_R18_08_NothingIsSure(t *testing.T) {
	t.Parallel()
	refuse := func(name string, s *Store, w *world, seq int, want string) {
		t.Helper()
		p, e := s.PlanLocked(t01, seq)
		must(t, e)
		i := verdict(t, p, mayFile, want)
		_, e = s.EraseLocked(t01, refs.Researcher(), EraseRequest{"e1", seq, p.SHA256, []string{i.ID}})
		if is(t, name, e, ErrChoice); !w.there(mayFile) {
			t.Error(name, "it is gone")
		}
	}
	for _, name := range Needed {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		s.Sources[name] = nil
		if name != "runs" {
			refuse(name, s, w, x.Seq, Unsure)
		}
	}
	for _, method := range []string{"Uses", "Files", "Holders", "Same", "Cited", "Outside", "Untraced"} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		s.Sources["journal"], w.fails = failing{w}, method
		s.Sources["runs"] = healthy{w}
		refuse(method, s, w, x.Seq, Unsure)
	}
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	other := w.stored[markOf(may)][0]
	other.Kind = Copy
	w.stored[markOf(first)] = append(w.stored[markOf(first)], other)
	refuse("two sources disagree", s, w, x.Seq, Unsure)
	s, w = lab(t)
	x = withdraw(t, s, "q1", may, Keep{})
	w.write(mayFile, "改过\n")
	refuse("changed", s, w, x.Seq, Unsure)
	s, w = lab(t)
	x = withdraw(t, s, "q1", may, Keep{})
	w.stored[markOf(may)][0].Holds = nil
	w.stored[markOf(may)][0].SHA256 = w.write(mayFile, "别的\n")
	w.stored[markOf(may)][0].Kind = Copy
	refuse("no origin", s, w, x.Seq, Unsure)
}

// The more cautious source counts, whichever is asked first.
func TestS01_R18_08_TwoSources(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	verdict(t, planned(t, s, x.Seq), mayFile, Erasable)
	list := w.stored[markOf(may)]
	again := list[0]
	again.Holds = []refs.Ref{june}
	w.stored[markOf(may)] = append(slices.Clone(list), again)
	verdict(t, planned(t, s, x.Seq), mayFile, Mixed)
	again.Holds, again.Of = []refs.Ref{may}, june
	w.stored[markOf(may)] = append(slices.Clone(list), again)
	verdict(t, planned(t, s, x.Seq), mayFile, Shared)
	again.Of, again.Script = may, true
	w.stored[markOf(may)] = append(slices.Clone(list), again)
	verdict(t, planned(t, s, x.Seq), mayFile, Retained)
}

// healthy answers for the runs while failing cannot.
type healthy struct{ *world }

func (h healthy) with(fn func()) {
	was := h.fails
	h.fails = ""
	fn()
	h.fails = was
}
func (h healthy) Uses(r refs.Ref) (out []Dependent, e error) {
	h.with(func() { out, e = h.world.Uses(r) })
	return
}
func (h healthy) Files(r refs.Ref) (out []Stored, e error) {
	h.with(func() { out, e = h.world.Files(r) })
	return
}
func (h healthy) Holders(p Place) (out []refs.Ref, e error) {
	h.with(func() { out, e = h.world.Holders(p) })
	return
}
func (h healthy) Same(l []string) (out []Stored, e error) {
	h.with(func() { out, e = h.world.Same(l) })
	return
}
func (h healthy) Cited(r refs.Ref) (out []Reliance, e error) {
	h.with(func() { out, e = h.world.Cited(r) })
	return
}
func (h healthy) Outside(r refs.Ref) (out []string, e error) {
	h.with(func() { out, e = h.world.Outside(r) })
	return
}

type failing struct{ w *world }

func (f failing) Uses(refs.Ref) ([]Dependent, error) { return nil, f.w.fail("Uses") }
func (f failing) Files(refs.Ref) ([]Stored, error)   { return nil, f.w.fail("Files") }
func (f failing) Holders(Place) ([]refs.Ref, error)  { return nil, f.w.fail("Holders") }
func (f failing) Same([]string) ([]Stored, error)    { return nil, f.w.fail("Same") }
func (f failing) Cited(refs.Ref) ([]Reliance, error) { return nil, f.w.fail("Cited") }
func (f failing) Outside(refs.Ref) ([]string, error) { return nil, f.w.fail("Outside") }

func (f failing) Untraced(refs.Study) ([]Place, error) { return nil, f.w.fail("Untraced") }

// A source must not be able to offer what this package goes by.
func TestS01_R18_08_OwnRecords(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	list := w.stored[markOf(may)]
	for _, at := range []Place{logFile, {inWork, "erasures/r1.json"}, {inRuns, Marker}, {inWork, "../runs/r1/run.json"}} {
		w.stored[markOf(may)] = append(slices.Clone(list), Stored{Place: at, SHA256: files.Hash(nil), Kind: Copy, Of: may, Holds: []refs.Ref{may}})
		if _, e := s.PlanLocked(t01, x.Seq); e == nil {
			t.Error("offered:", at)
		}
	}
}

// A file is judged once, by all that any source says of it in any answer.
func TestS01_R18_08_AllThatIsSaid(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(f *Stored)
		want   string
	}{
		"the same":     {func(*Stored) {}, Erasable},
		"a script":     {func(f *Stored) { f.Script = true }, Retained},
		"also of june": {func(f *Stored) { f.Of, f.Holds = june, []refs.Ref{june} }, Shared},
		"rows of june": {func(f *Stored) { f.Holds = []refs.Ref{june} }, Mixed},
		"another kind": {func(f *Stored) { f.Kind = Copy }, Unsure},
	} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		twin := w.stored[markOf(may)][0]
		c.change(&twin)
		w.twins = []Stored{twin}
		if i := verdict(t, planned(t, s, x.Seq), mayFile, c.want); t.Failed() {
			t.Fatal(name, i)
		}
	}
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	stray := Place{inWork, "raw/stray.py"}
	w.twins = []Stored{{Place: stray, SHA256: w.write(stray, "合成五月\n"), Kind: Copy, Of: june, Script: true}}
	verdict(t, planned(t, s, x.Seq), stray, Retained)
}

// Rows of another withdrawal in the file stay if that one says so.
func TestS01_R18_08_KeptByContent(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	y := withdraw(t, s, "q2", june, Keep{Original: true})
	w.stored[markOf(may)][0].Holds = []refs.Ref{may, june}
	i := verdict(t, planned(t, s, x.Seq), mayFile, Retained)
	if len(i.KeptBy) != 1 || i.KeptBy[0].Seq != y.Seq {
		t.Error(i.KeptBy)
	}
}

// The list tells why each file is in it.
func TestS01_R18_08_Via(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	p := planned(t, s, x.Seq)
	for at, want := range map[Place][]refs.Ref{mayFile: {may}, mixedFile: {may, dataset}, tableFile: {may, first}, quoteFile: {may, first, excerpt}, childFile: {may, first, second}} {
		got := p.at(at).Via
		if len(got) != 1 || !slices.EqualFunc(got[0], want, func(a, b refs.Ref) bool { return a.Kind == b.Kind && a.ID == b.ID }) {
			t.Error(at.Path, got)
		}
	}
	// It rests on something else now, although the files are the same.
	w.uses[markOf(may)] = append(w.uses[markOf(may)], Dependent{Fragment, excerpt})
	if again := planned(t, s, x.Seq); len(again.at(quoteFile).Via[0]) != 2 || again.SHA256 == p.SHA256 {
		t.Error("the plan is the same", again.at(quoteFile).Via)
	}
}

// Another license is another ground, also with the same date or the same words.
func TestS01_R18_08_LicenseInPlan(t *testing.T) {
	t.Parallel()
	until, later := day.Add(time.Hour), day.Add(2*time.Hour)
	for name, c := range map[string]struct {
		until *time.Time
		basis string
	}{"another date": {&later, "合成许可"}, "no date": {nil, "合成许可"}, "another basis": {&until, "另一份"}, "the same again": {&until, "合成许可"}} {
		s, w := lab(t)
		permit(t, s, "q0", may, &until, Keep{})
		x := withdraw(t, s, "q1", may, Keep{})
		p := planned(t, s, x.Seq)
		if l := p.Basis.License; l == nil || l.Seq != 1 || !l.ExpiresAt.Equal(until) || l.BasisSHA256 != files.Hash([]byte("合成许可")) {
			t.Errorf("%+v", l)
		}
		_, e := s.LicenseLocked(t01, refs.Researcher(), LicenseRequest{RequestID: "q2", Subject: about(may), ExpiresAt: c.until, Basis: c.basis})
		must(t, e)
		_, e = erase(s, "e1", p, mayFile)
		if is(t, name, e, ErrStale); !w.there(mayFile) {
			t.Error(name, "it is gone")
		}
	}
}

// The content that was withdrawn is listed, wherever it is on record to come from.
func TestS01_R18_08_ContentItself(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	file := File(t01, files.Hash([]byte("合成五月\n")))
	w.rests(file, first, Derived)
	x := withdraw(t, s, "q1", file, Keep{})
	p := planned(t, s, x.Seq)
	verdict(t, p, inputFile, Mixed)
	if i := p.at(otherFile); i.ID != "" {
		t.Error("nothing of it was withdrawn:", i)
	}
}
