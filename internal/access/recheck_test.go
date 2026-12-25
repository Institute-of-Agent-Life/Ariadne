package access

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	files "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var (
	other  = refs.Study{ID: "t02", Synthetic: true}
	theirs = refs.Ref{Study: other, Kind: kindBatch, ID: "b2"}
	third  = refs.Ref{Study: t01, Kind: kindRun, ID: "r3"}
)

// Nobody knows of what is already there where it came from.
func TestS01_R18_08_PlaceNotEmpty(t *testing.T) {
	t.Parallel()
	for _, at := range []Place{draft, draftIn} {
		s, w := lab(t)
		w.write(Place{at.Root, at.Path + "/content.json"}, "谁的")
		_, e := s.BeginLocked(LeaseRequest{Kind: "egress", Study: &t01, Needs: []Need{{Copy, capture(junes)}}, Temps: []Temp{{draft, "copy"}, {draftIn, "copy"}}})
		if is(t, at.Path, e, refs.ErrConflict); !w.there(at) || leasesLeft(w) != 0 || w.there(Place{inWork, "quarantine"}) {
			t.Error(at.Path, "was taken over")
		}
	}
}

// A holder whose registration is lost ends without touching what another one, who
// could not see it, writes in the same place.
func TestS01_R18_08_PlaceTakenMeanwhile(t *testing.T) {
	t.Parallel()
	begin := func() (*Lease, *Store, *world) {
		s, w := lab(t)
		l := lease(t, s, capture(mays))
		w.lose("work/" + l.name)
		return l, s, w
	}
	mine := Place{inRuns, draftIn.Path + "/out.txt"}
	l, s, w := begin()
	next, e := s.BeginLocked(LeaseRequest{Kind: "egress", Study: &t01, Needs: []Need{{Copy, capture(junes)}}, Temps: []Temp{{draft, "copy"}}})
	must(t, e)
	w.write(Place{inWork, draft.Path + "/content.json"}, "别人的")
	w.write(mine, "合成结果")
	must(t, l.Close())
	if !w.there(draft) || w.there(mine) || !w.there(Place{inRuns, ".quarantine/" + l.ID() + "/1/out.txt"}) {
		t.Error("there:", w.there(draft), w.there(mine))
	}
	must(t, next.PublishLocked(func() error { return s.Work.Rename(draft.Path, product.Path) }))
	must(t, next.Close())

	// Who else is there cannot be told.
	l, _, w = begin()
	w.write(mine, "合成结果")
	w.write(Place{inWork, "access/t01@synthetic/leases/lease-x.json"}, "{")
	if is(t, "a damaged registration", l.Close(), ErrUnknown); !w.there(mine) {
		t.Error("it was moved")
	}
}

// A registration that was altered still has its holder, whose content goes with it.
func TestS01_R18_08_CloseAltered(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	l := lease(t, s, capture(mays))
	w.write(Place{inWork, draft.Path + "/content.json"}, "合成副本")
	w.write(Place{inWork, l.name}, "{}")
	must(t, l.Close())
	if w.there(draft) || !w.there(Place{inWork, "quarantine/" + l.ID() + "/0/content.json"}) || leasesLeft(w) != 0 {
		t.Error("it did not end cleanly")
	}
}

// The researcher chose a place with its content. A file put there again with the same
// content is that choice, and one with another content is not.
func TestS01_R18_08_PutThereAgain(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{"合成五月\n": deleted, "新的内容\n": changed} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		p, n := planned(t, s, x.Seq), 0
		s.fault = func(at string) {
			if at == "wrote files.json" {
				if n++; n == 2 {
					must(t, errors.Join(os.Rename(w.name(mayFile), w.name(mayFile)+"-old"), os.WriteFile(w.name(mayFile), []byte(text), 0600)))
				}
			}
		}
		out, e := erase(s, "e1", p, mayFile)
		if must(t, e); out.state(mayFile) != want || w.there(mayFile) != (want == changed) {
			t.Errorf("%q: %s", text, out.state(mayFile))
		}
	}
}

// Two names of one file, on a disk that does not tell letter case apart, can have
// different holders.
func TestS01_R18_08_TwoSpellings(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	loud := Place{inWork, "raw/MAY.csv"}
	if !w.there(loud) {
		t.Skip("this disk tells letter case apart")
	}
	again := w.stored[markOf(may)][0]
	again.Place = loud
	w.stored[markOf(may)] = append(w.stored[markOf(may)], again)
	w.holders[mayFile] = []refs.Ref{may, june}
	p := planned(t, s, x.Seq)
	verdict(t, p, mayFile, Unsure)
	verdict(t, p, loud, Unsure)
	verdict(t, p, quoteFile, Erasable)
	_, e := erase(s, "e1", p, loud)
	if is(t, "chosen", e, ErrChoice); !w.there(mayFile) {
		t.Error("it is gone")
	}
}

func TestS01_R18_08_OwnRecordsAnyCase(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	list := w.stored[markOf(may)]
	for _, at := range []Place{{inWork, "Access/t01@synthetic/log.jsonl"}, {inWork, "ERASURES/r1.json"}, {inRuns, strings.ToUpper(Marker)}} {
		w.stored[markOf(may)] = append(slices.Clone(list), Stored{Place: at, SHA256: files.Hash(nil), Kind: Copy, Of: may, Holds: []refs.Ref{may}})
		if _, e := s.PlanLocked(t01, x.Seq); e == nil {
			t.Error("offered:", at)
		}
	}
	_, e := s.BeginLocked(LeaseRequest{Kind: "egress", Needs: []Need{{Copy, capture(junes)}}, Temps: []Temp{{Place{inWork, "Leases/.tmp-x"}, "copy"}}})
	is(t, "a place to write", e, refs.ErrInvalid)

	// So is what tells where the content beside it came from, but not that content.
	s, w = lab(t)
	l := lease(t, s, capture(mays))
	w.write(Place{inWork, draft.Path + "/lease.json"}, "合成副本")
	must(t, l.Close())
	x = withdraw(t, s, "q1", may, Keep{})
	list = w.stored[markOf(may)]
	record, content := Place{inWork, "quarantine/" + l.ID() + "/lease.json"}, Place{inWork, "quarantine/" + l.ID() + "/0/lease.json"}
	loud := "/" + strings.ToUpper(l.ID()) + "/Lease.json"
	for _, at := range []Place{record, {inWork, "Quarantine" + loud}, {inWork, "quarantine/" + l.ID() + "/.TMP-lease.json"}, {inRuns, ".Quarantine" + loud}} {
		f := Stored{Place: at, SHA256: files.Hash([]byte(w.text(record))), Kind: Copy, Of: may, Holds: []refs.Ref{may}}
		w.stored[markOf(may)], w.holders[at] = append(slices.Clone(list), f), []refs.Ref{may}
		if p, e := s.PlanLocked(t01, x.Seq); e == nil {
			t.Error("offered:", at, p.at(at).Verdict)
		}
	}
	w.stored[markOf(may)] = list
	verdict(t, planned(t, s, x.Seq), content, Erasable)
}

// needing only knows that it needs a file. It has nothing to say of the plan.
type needing struct {
	silent
	file Place
	by   refs.Ref
}

func (n needing) Holders(p Place) (out []refs.Ref, _ error) {
	if p == n.file {
		out = append(out, n.by)
	}
	return out, nil
}

func TestS01_R18_08_OnlyAHolder(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	set := named("coding_set", "c1")
	s.Sources["coding"] = needing{file: mayFile, by: set}
	p := planned(t, s, x.Seq)
	if i := verdict(t, p, mayFile, Shared); !slices.ContainsFunc(i.Holders, func(h Holder) bool { return h.Ref == set }) {
		t.Error("does not tell who:", i.Holders)
	}
	_, e := erase(s, "e1", p, mayFile)
	if is(t, "chosen", e, ErrChoice); !w.there(mayFile) {
		t.Error("it is gone")
	}
}

// Whoever withdrew the content itself has a say wherever it is stored.
func TestS01_R18_08_ContentWithdrawnElsewhere(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		study          refs.Study
		keep           Keep
		original, made string
	}{
		"kept there":         {other, Keep{Original: true}, Retained, Erasable},
		"kept here":          {t01, Keep{Original: true}, Retained, Erasable},
		"derived stays":      {other, Keep{Derived: true}, Erasable, Retained},
		"nothing stays":      {other, Keep{}, Erasable, Erasable},
		"only cited, theirs": {other, Keep{Citation: true}, Erasable, Erasable},
	} {
		s, _ := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		for i, text := range []string{"合成五月\n", "0.5\n"} {
			withdraw(t, s, "f"+string(rune('1'+i)), File(c.study, files.Hash([]byte(text))), c.keep)
		}
		p := planned(t, s, x.Seq)
		if i := verdict(t, p, mayFile, c.original); c.original == Retained && (len(i.KeptBy) != 1 || i.KeptBy[0].Study != c.study) {
			t.Error(name, i.KeptBy)
		}
		verdict(t, p, tableFile, c.made)
		if t.Failed() {
			t.Fatal(name)
		}
	}
}

// A script is known by its content, whatever the work said it would write.
func TestS01_R18_08_ScriptPutAside(t *testing.T) {
	t.Parallel()
	for _, holds := range []string{"copy", "fragment", "derived", "run"} {
		s, w := lab(t)
		l, e := s.BeginLocked(LeaseRequest{Kind: "assist", Study: &t01, Needs: []Need{{Copy, Target{Run: "r1"}}}, Temps: []Temp{{draft, holds}}})
		must(t, e)
		w.write(Place{inWork, draft.Path + "/fit.py"}, "print(1)\n")
		w.write(Place{inWork, draft.Path + "/note"}, "合成便笺")
		must(t, l.Close())
		x := withdraw(t, s, "q1", first, Keep{})
		p := planned(t, s, x.Seq)
		if i := verdict(t, p, Place{inWork, "quarantine/" + l.ID() + "/0/fit.py"}, Retained); i.Reason != "研究者的脚本" {
			t.Error(holds, i.Reason)
		}
		verdict(t, p, Place{inWork, "quarantine/" + l.ID() + "/0/note"}, Erasable)
	}
}

// An input that is on record as a file of another study was withdrawn there or not
// at all.
func TestS01_R18_08_FileOfAnotherStudy(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	sha, export := files.Hash([]byte("别处的\n")), files.Hash([]byte("它的导出"))
	w.contents[markOf(theirs)] = []string{sha}
	runs := map[string]Run{}
	for name, in := range map[string]Input{"the file": {Path: "a", SHA256: sha, Of: []refs.Ref{File(other, sha)}}, "an export of it": {Path: "a", SHA256: export, Of: []refs.Ref{File(other, sha)}}} {
		runs[name] = Run{Study: &t01, Inputs: []Input{in}}
		runs[name+", no study"] = Run{Inputs: []Input{in}}
		must(t, s.CheckRun(nil, Original, runs[name]))
	}
	x := withdraw(t, s, "q1", theirs, Keep{})
	for name, run := range runs {
		is(t, name, s.CheckRun(nil, Original, run), ErrRevoked)
	}
	// Without such a record the content of another study is no concern of this one.
	bare := Run{Study: &t01, Inputs: []Input{{Path: "a", SHA256: sha}}}
	must(t, s.CheckRun(nil, Original, bare))
	mixed := Run{Study: &t01, Inputs: []Input{{Path: "a", SHA256: sha}, {Path: "b", SHA256: export, Of: []refs.Ref{File(other, export)}}}}
	must(t, s.CheckRun(nil, Original, mixed))
	_, e := s.RestoreLocked(other, refs.Researcher(), RestoreRequest{"q2", x.Seq})
	must(t, e)
	must(t, s.CheckRun(nil, Original, runs["the file"]))
}

func TestS01_R18_08_ContentsDigests(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	withdraw(t, s, "q1", may, Keep{})
	run := Run{Study: &t01, Inputs: []Input{{Path: "a", SHA256: files.Hash([]byte("a"))}}}
	must(t, s.CheckRun(&t01, Original, run))
	good := w.contents[markOf(may)]
	for _, bad := range []string{"", "x", strings.ToUpper(good[0])} {
		w.contents[markOf(may)] = append(slices.Clone(good), bad)
		is(t, bad, s.CheckRun(&t01, Original, run), ErrUnknown)
	}
}

// A run can rest on an erased one without being derived from it.
func TestS01_R18_08_RestsOnErased(t *testing.T) {
	t.Parallel()
	start := func() (*Store, *world) {
		s, w := lab(t)
		in := []Input{{Path: "a", SHA256: files.Hash([]byte("0.5\n")), Of: []refs.Ref{first}}}
		w.runs["r3"] = Run{ID: "r3", SHA256: w.write(Place{inRuns, "r3/run.json"}, "r3"), Study: &t01, Inputs: in}
		w.under["tables"] = []refs.Ref{first}
		x := withdraw(t, s, "q1", may, Keep{})
		_, e := erase(s, "e1", planned(t, s, x.Seq), inputFile)
		must(t, e)
		_, e = s.RestoreLocked(t01, refs.Researcher(), RestoreRequest{"q2", x.Seq})
		must(t, e)
		return s, w
	}
	s, w := start()
	set := named("dataset", "tables")
	acts := map[string]func(Use) error{
		"the run":       func(u Use) error { return s.Check(&t01, u, Target{Run: "r3"}) },
		"one like it":   func(u Use) error { return s.CheckRun(&t01, u, Run{Study: &t01, Inputs: w.runs["r3"].Inputs}) },
		"derived of it": func(u Use) error { return s.CheckRun(&t01, u, Run{Study: &t01, Base: "r3"}) },
		"a dataset":     func(u Use) error { return s.Check(&t01, u, Target{Dataset: &set}) },
	}
	for name, act := range acts {
		must(t, act(Original))
		is(t, name, act(Rerun), ErrErased)
	}
	w.write(tableFile, "改过")
	for name, act := range acts {
		is(t, name+", damaged", act(Rerun), ErrUnknown)
	}
	// What is about to start has no files that could be missing.
	s, w = lab(t)
	must(t, s.CheckRun(&t01, Rerun, Run{ID: "r9", Study: &t01, Base: "r2"}))
}

// Every record tells by itself that it was altered.
func TestS01_R18_08_AlteredRecords(t *testing.T) {
	t.Parallel()
	run, base := Place{inWork, erasureName("r1")}, Place{inWork, baseName("r2")}
	rest := Place{inWork, requestDir(t01, "e1") + "/files.json"}
	for name, c := range map[string]struct {
		at       Place
		old, new string
		ask      func(s *Store) error
	}{
		"a run, exit":  {run, `"gap_exit":7`, `"gap_exit":0`, func(s *Store) error { _, e := s.Erased("r1"); return e }},
		"a run, uses":  {run, `"authorization_uses":[1]`, `"authorization_uses":[]`, func(s *Store) error { _, e := s.Erased("r1"); return e }},
		"a run, input": {run, `"script":true`, `"script":false`, func(s *Store) error { _, e := s.Erased("r1"); return e }},
		"a base":       {base, `"gap_exit":7`, `"gap_exit":0`, func(s *Store) error { _, e := s.Bases("r2"); return e }},
		"a file":       {rest, `"at":"2030-05-01`, `"at":"2030-05-02`, func(s *Store) error { _, e := s.PlanLocked(t01, 1); return e }},
	} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		_, e := erase(s, "e1", planned(t, s, x.Seq), inputFile, quoteFile)
		must(t, e)
		must(t, c.ask(s))
		text := w.text(c.at)
		if !strings.Contains(text, c.old) {
			t.Fatal(name, text)
		}
		w.write(c.at, strings.Replace(text, c.old, c.new, 1))
		is(t, name, c.ask(s), refs.ErrDamaged)
	}
}

// What the archive says of its files is compared before anything is decided.
func TestS01_R18_08_InventoryWrong(t *testing.T) {
	t.Parallel()
	at := func(x *Pin, name string) *baseline.Entry {
		return &x.Inventory[slices.IndexFunc(x.Inventory, func(f baseline.Entry) bool { return f.Path == name })]
	}
	stray := Place{inRuns, "r1/out/stray.txt"}
	for name, change := range map[string]func(w *world, x *Pin){
		"one path twice": func(_ *world, x *Pin) { x.Inventory = append(x.Inventory, *at(x, "out/table.txt")) },
		"one file by two names": func(_ *world, x *Pin) {
			x.Inventory = append(x.Inventory, baseline.Entry{Path: "evidence/MAY.csv", SHA256: at(x, "evidence/may.csv").SHA256})
		},
		"its own record by another name": func(_ *world, x *Pin) {
			x.Inventory = append(x.Inventory, baseline.Entry{Path: "RUN.json", SHA256: x.SHA256})
		},
		"another content": func(_ *world, x *Pin) { at(x, "evidence/may.csv").SHA256 = files.Hash([]byte("x")) },
		"no digest":       func(_ *world, x *Pin) { at(x, "out/table.txt").SHA256 = "x" },
		"its own record": func(_ *world, x *Pin) {
			x.Inventory = append(x.Inventory, baseline.Entry{Path: "run.json", SHA256: x.SHA256})
		},
		"not a path": func(_ *world, x *Pin) {
			x.Inventory = append(x.Inventory, baseline.Entry{Path: "../r2/out/table.txt", SHA256: files.Hash([]byte("0.6\n"))})
		},
		"left out": func(_ *world, x *Pin) {
			x.Inventory = slices.DeleteFunc(x.Inventory, func(f baseline.Entry) bool { return f.Path == "evidence/may.csv" })
		},
		"a file that nobody knows": func(w *world, _ *Pin) { w.write(stray, "谁的") },
		"a link":                   func(w *world, _ *Pin) { must(w.t, os.Symlink(w.name(mayFile), w.name(stray))) },
	} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		s.Archive = altered{w, func(x *Pin) { change(w, x) }}
		_, e := erase(s, "e1", planned(t, s, x.Seq), inputFile)
		if is(t, name, e, ErrUnknown); !w.there(inputFile) || w.there(Place{inWork, requestDir(t01, "e1")}) {
			t.Error(name, "went on")
		}
	}
}

// What lies beside the files of the inventory counts too, and nothing is added
// after an erasure.
func TestS01_R18_08_BesideInventory(t *testing.T) {
	t.Parallel()
	compared, twin := Place{inRuns, "r1/comparison.json"}, Place{inRuns, "r1/evidence/._may.csv"}
	state := func(name string, s *Store, want string) {
		t.Helper()
		if x, e := s.Erased("r1"); e != nil || x.State != want {
			t.Errorf("%s: %s %v, want %s", name, x.State, e, want)
		}
	}
	for name, c := range map[string]struct {
		change func(w *world)
		want   string
	}{
		"nothing":            {func(*world) {}, Gap},
		"lost":               {func(w *world) { must(w.t, os.Remove(w.name(compared))) }, Damaged},
		"altered":            {func(w *world) { w.write(compared, "改过") }, Damaged},
		"accepted since":     {func(w *world) { w.write(Place{inRuns, "r1/acceptance.json"}, "{}") }, Damaged},
		"a new file":         {func(w *world) { w.write(Place{inRuns, "r1/out/new.txt"}, "新") }, Damaged},
		"only its name":      {func(w *world) { w.write(Place{inRuns, "r1/out/._table.txt"}, "新的") }, Damaged},
		"of no file":         {func(w *world) { w.write(Place{inRuns, "r1/out/._new.txt"}, "\x00\x05\x16\x07x") }, Damaged},
		"of a folder":        {func(w *world) { w.write(Place{inRuns, "r1/.DS_Store"}, "\x00\x00\x00\x01Bud1x") }, Gap},
		"a link":             {func(w *world) { must(w.t, os.Symlink(w.name(mayFile), w.name(Place{inRuns, "r1/out/new.txt"}))) }, Damaged},
		"of the file system": {func(w *world) { w.write(Place{inRuns, "r1/out/._table.txt"}, "\x00\x05\x16\x07x") }, Gap},
	} {
		s, w := lab(t)
		w.write(compared, `{"reproduced":true}`)
		w.write(twin, "\x00\x05\x16\x07x")
		s.Archive = altered{w, func(x *Pin) {
			x.Inventory = slices.DeleteFunc(x.Inventory, func(f baseline.Entry) bool { return strings.HasPrefix(filepath.Base(f.Path), "._") })
		}}
		x := withdraw(t, s, "q1", may, Keep{})
		_, e := erase(s, "e1", planned(t, s, x.Seq), inputFile)
		must(t, e)
		c.change(w)
		state(name, s, c.want)
		if name == "accepted since" {
			_, e = erase(s, "e2", planned(t, s, x.Seq), tableFile)
			if is(t, "erase more of it", e, ErrUnknown); !w.there(tableFile) {
				t.Error("it is gone")
			}
		}
	}

	// It can be erased as well.
	s, w := lab(t)
	w.keep(compared, `{"reproduced":true}`, Derived, first, nil)
	x := withdraw(t, s, "q1", may, Keep{})
	_, e := erase(s, "e1", planned(t, s, x.Seq), compared)
	must(t, e)
	state("the comparison", s, Gap)
	_, e = erase(s, "e2", planned(t, s, x.Seq), inputFile)
	must(t, e)
	state("one more", s, Gap)
	w.write(compared, `{"reproduced":true}`)
	state("it is back", s, Damaged)
}

// A run that was derived after the decision needs its base just the same.
func TestS01_R18_08_DerivedMeanwhile(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		step string
		n    int
	}{{"wrote intent.json", 1}, {"wrote r2.json", 1}, {"removed", 1}} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		interrupt(t, s, c.step, c.n, func() { erase(s, "e1", planned(t, s, x.Seq), inputFile, tableFile) })
		intent := Place{inWork, requestDir(t01, "e1") + "/intent.json"}
		before := w.text(intent)
		w.runs["r3"] = Run{ID: "r3", SHA256: w.write(Place{inRuns, "r3/run.json"}, "r3"), Study: &t01, Base: "r2"}
		w.rests(second, third, Derived)
		next := w.open()
		next.fault = func(at string) {
			if at == "unlinked" && !w.there(Place{inWork, baseName("r3")}) {
				t.Error(c.step, "a file went first")
			}
		}
		must(t, next.ResumeLocked())
		old, e := next.Erased("r1")
		must(t, e)
		base, e := next.Bases("r3")
		if must(t, e); !slices.Equal(base, []BasePin{{"r3", "r1", old.Pin.SHA256, 7, old.Commands}}) {
			t.Errorf("%s: %+v", c.step, base)
		}
		if w.text(intent) != before || w.there(inputFile) || w.there(tableFile) {
			t.Error(c.step, "it is another decision, or was not carried out")
		}
		must(t, w.open().ResumeLocked())
	}
}

// An interrupted erasure does not go on, and nothing is written, as long as the log
// or the clock of any study is damaged.
func TestS01_R18_08_ResumeReadsAll(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"log.jsonl", "clock.json"} {
		s, w := lab(t)
		until := day.Add(time.Hour)
		permit(t, s, "q0", june, &until, Keep{})
		x := withdraw(t, s, "q1", may, Keep{})
		withdraw(t, s, "q1", theirs, Keep{})
		p := planned(t, s, x.Seq)
		interrupt(t, s, "wrote intent.json", 1, func() { erase(s, "e1", p, mayFile) })
		at := Place{inWork, home(other, name)}
		text := w.text(at)
		w.write(at, "{")
		w.now = until
		before := w.listing()
		is(t, name+", resume", w.open().ResumeLocked(), ErrUnknown)
		_, e := erase(w.open(), "e1", p, mayFile)
		is(t, name+", again", e, ErrUnknown)
		_, e = erase(w.open(), "e2", p, mayFile)
		is(t, name+", another", e, ErrUnknown)
		if w.listing() != before {
			t.Error(name, "something was written")
		}
		w.write(at, text)
		if must(t, w.open().ResumeLocked()); w.there(mayFile) {
			t.Error(name, "it did not go on")
		}
	}
}

// Every withdrawal that a file rests on is part of the plan, also one that only its
// content says.
func TestS01_R18_08_GroundsInPlan(t *testing.T) {
	t.Parallel()
	sha := files.Hash([]byte("合成五月\n"))
	for name, of := range map[string]refs.Ref{"rows of june": june, "the content, here": File(t01, sha), "the content, there": File(other, sha)} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		y := withdraw(t, s, "g1", of, Keep{})
		w.stored[markOf(may)][0].Holds = []refs.Ref{may, june}
		if of != june {
			w.stored[markOf(may)][0].Holds = []refs.Ref{may}
		}
		p := planned(t, s, x.Seq)
		if i := verdict(t, p, mayFile, Erasable); len(i.Ends) != 2 || !slices.ContainsFunc(i.Ends, func(e End) bool { return e.Seq == y.Seq && e.Study == of.Study && markOf(e.ref()) == markOf(of) }) {
			t.Error(name, "does not tell what it rests on:", i.Ends)
		}
		// The same is withdrawn, but on another ground.
		_, e := s.RestoreLocked(of.Study, refs.Researcher(), RestoreRequest{"g2", y.Seq})
		must(t, e)
		withdraw(t, s, "g3", of, Keep{})
		again := planned(t, s, x.Seq)
		verdict(t, again, mayFile, Erasable)
		_, e = erase(s, "e1", p, mayFile)
		if is(t, name, e, ErrStale); !w.there(mayFile) {
			t.Error(name, "it is gone")
		}
	}
}

// The record of a run says what the decision says, also if its digest is right.
func TestS01_R18_08_RecordAndDecision(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(x *Erasure){
		"beside": func(x *Erasure) { x.Beside = []baseline.Entry{} }, "status": func(x *Erasure) { x.Status = "failed" },
		"a script": func(x *Erasure) { x.Made.Inputs[2].Script = false }, "study": func(x *Erasure) { x.Made.Study = nil },
	} {
		s, w := lab(t)
		w.write(Place{inRuns, "r1/comparison.json"}, "{}")
		x := withdraw(t, s, "q1", may, Keep{})
		_, e := erase(s, "e1", planned(t, s, x.Seq), inputFile)
		must(t, e)
		planned(t, s, x.Seq)
		old, e := s.erasure("r1")
		must(t, e)
		change(old)
		must(t, s.keep(erasureName("r1"), old))
		_, e = s.PlanLocked(t01, x.Seq)
		is(t, name, e, refs.ErrDamaged)
	}
}

// A file that a run names as an origin counts in the study of that run, whoever asks.
// Another batch with the same content does not.
func TestS01_R18_08_UsedInAnotherStudy(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	origin, export := files.Hash([]byte("合成五月\n")), files.Hash([]byte("它的导出"))
	in := Input{Path: "a", SHA256: export, Of: w.under[mays.ID]}
	put := func(id string, study *refs.Study, list ...Input) Run {
		w.runs[id] = Run{ID: id, SHA256: w.write(Place{inRuns, id + "/run.json"}, id), Study: study, Inputs: list}
		return w.runs[id]
	}
	of := func(id string) Input {
		return Input{Path: "b", SHA256: files.Hash([]byte(id)), Of: []refs.Ref{{Study: t01, Kind: kindRun, ID: id}}}
	}
	mine := put("mine", &t01, in)
	abroad, unnamed, both := put("theirs", &other, in), put("unnamed", nil, in), put("both", &other, of("mine"), in)
	all := func(ask func(name string, study *refs.Study, x Run)) {
		for _, x := range []Run{abroad, both} {
			ask(x.ID, nil, x)
			ask(x.ID+", asked there", &other, x)
		}
		ask("unnamed", nil, unnamed)
	}
	w.contents[markOf(theirs)] = []string{origin}
	withdraw(t, s, "q1", theirs, Keep{})
	all(func(name string, study *refs.Study, x Run) {
		must(t, s.CheckRun(study, Original, x))
		must(t, s.Check(study, Original, Target{Run: x.ID}))
	})
	withdraw(t, s, "q2", File(other, origin), Keep{})
	all(func(name string, study *refs.Study, x Run) {
		is(t, name, s.CheckRun(study, Original, x), ErrRevoked)
		is(t, name+", archived", s.Check(study, Original, Target{Run: x.ID}), ErrRevoked)
	})
	must(t, s.Check(nil, Original, Target{Run: mine.ID}))
	// What another study makes of its output is for that study.
	is(t, "made of it there", s.CheckRun(&other, Original, Run{Study: &other, Inputs: []Input{of(mine.ID)}}), ErrRevoked)
}

// What a run was derived from was read with it, so its scripts and inputs are known
// too. If one of two inputs with one content has no origin, nobody knows whose it is.
func TestS01_R18_08_BasePutAside(t *testing.T) {
	t.Parallel()
	aside := func(s *Store, w *world, q LeaseRequest, holds string) func(string) Place {
		q.Kind, q.Study, q.Temps = "assist", &t01, []Temp{{draft, holds}}
		l, e := s.BeginLocked(q)
		must(t, e)
		for name, text := range map[string]string{"fit.py": "print(1)\n", "may.csv": "合成五月\n", "export.csv": "它的导出"} {
			w.write(Place{inWork, draft.Path + "/" + name}, text)
		}
		must(t, l.Close())
		return func(name string) Place { return Place{inWork, "quarantine/" + l.ID() + "/0/" + name} }
	}
	for name, q := range map[string]LeaseRequest{
		"it was read":       {Needs: []Need{{Copy, Target{Run: "r2"}}}},
		"it was to be made": {Run: &Run{ID: "r9", Study: &t01, Base: "r2"}},
	} {
		s, w := lab(t)
		at := aside(s, w, q, "run")
		p := planned(t, s, withdraw(t, s, "q1", may, Keep{Original: true}).Seq)
		if i := verdict(t, p, at("fit.py"), Retained); i.Reason != "研究者的脚本" {
			t.Error(name, i.Reason)
		}
		if i := verdict(t, p, at("may.csv"), Retained); i.Kind != Copy {
			t.Error(name, i.Kind)
		}
	}
	for _, holds := range []string{"copy", "fragment", "derived"} {
		s, w := lab(t)
		at := aside(s, w, LeaseRequest{Needs: []Need{{Copy, Target{Run: "r2"}}}}, holds)
		verdict(t, planned(t, s, withdraw(t, s, "q1", may, Keep{}).Seq), at("fit.py"), Retained)
	}
	known := Input{Path: "e", SHA256: files.Hash([]byte("它的导出")), Of: []refs.Ref{may}}
	bare, script := known, known
	bare.Of, script.Script = nil, true
	file := known
	file.Of = []refs.Ref{File(t01, known.SHA256)}
	for name, c := range map[string]struct {
		derived, base []Input
		want          string
	}{
		"both known": {[]Input{known}, []Input{known}, Erasable}, "one known": {nil, []Input{known}, Erasable},
		"the base not": {[]Input{known}, []Input{bare}, Unsure}, "the base only": {[]Input{bare}, []Input{known}, Unsure},
		"a script here": {[]Input{script}, []Input{known}, Retained}, "a script there": {[]Input{known}, []Input{script}, Retained},
		"a file alone": {[]Input{known}, []Input{file}, Unsure}, "one of three": {[]Input{known, bare}, []Input{known}, Unsure},
	} {
		s, w := lab(t)
		for id, list := range map[string][]Input{"r1": c.base, "r2": c.derived} {
			x := w.runs[id]
			x.Inputs = append(slices.Clone(x.Inputs), list...)
			w.runs[id] = x
		}
		at := aside(s, w, LeaseRequest{Needs: []Need{{Copy, Target{Run: "r2"}}}}, "run")
		if verdict(t, planned(t, s, withdraw(t, s, "q1", may, Keep{}).Seq), at("export.csv"), c.want); t.Failed() {
			t.Fatal(name)
		}
	}
}

// If somebody accepts or compares a run between the decision and the erasure, the
// rest of its files stays, and the erasure still comes to its end.
func TestS01_R18_08_BesideMeanwhile(t *testing.T) {
	t.Parallel()
	compared, accepted := Place{inRuns, "r1/comparison.json"}, Place{inRuns, "r1/acceptance.json"}
	for name, c := range map[string]struct {
		step   string
		change func(w *world)
		gone   int
	}{
		"accepted, nothing done": {"wrote intent.json", func(w *world) { w.write(accepted, "{}") }, 0},
		"accepted, one erased":   {"removed", func(w *world) { w.write(accepted, "{}") }, 1},
		"compared again":         {"removed", func(w *world) { w.write(compared, "改过") }, 1},
		"comparison lost":        {"wrote intent.json", func(w *world) { must(w.t, os.Remove(w.name(compared))) }, 0},
		"nothing":                {"removed", func(*world) {}, 2},
	} {
		s, w := lab(t)
		w.write(compared, "{}")
		x := withdraw(t, s, "q1", may, Keep{})
		p := planned(t, s, x.Seq)
		interrupt(t, s, c.step, 1, func() { erase(s, "e1", p, inputFile, tableFile, quoteFile) })
		c.change(w)
		must(t, w.open().ResumeLocked())
		out, e := erase(w.open(), "e1", p, inputFile, tableFile, quoteFile)
		must(t, e)
		states := []string{out.state(inputFile), out.state(tableFile)}
		slices.Sort(states)
		want := []string{deleted, deleted, nowShared, nowShared}[2-c.gone : 4-c.gone]
		left := 0
		for _, at := range []Place{inputFile, tableFile} {
			if w.there(at) {
				left++
			}
		}
		if !slices.Equal(states, want) || left != 2-c.gone || out.state(quoteFile) != deleted {
			t.Errorf("%s: %+v, %d left", name, out.Items, left)
		}
	}

	// Once more is chosen of a run, what lay beside it still has to be the same.
	for name, change := range map[string]func(w *world){
		"compared again": func(w *world) { w.write(compared, "改过") }, "lost": func(w *world) { must(w.t, os.Remove(w.name(compared))) },
	} {
		s, w := lab(t)
		w.write(compared, "{}")
		x := withdraw(t, s, "q1", may, Keep{})
		_, e := erase(s, "e1", planned(t, s, x.Seq), inputFile)
		must(t, e)
		change(w)
		_, e = erase(s, "e2", planned(t, s, x.Seq), tableFile)
		if is(t, name, e, ErrUnknown); !w.there(tableFile) || w.there(Place{inWork, requestDir(t01, "e2")}) {
			t.Error(name, "went on")
		}
	}
}

// Once all records of an erasure were written, one that is not there was lost. It is
// not begun again, and no run counts as whole for the lack of it.
func TestS01_R18_08_LostSinceReady(t *testing.T) {
	t.Parallel()
	for at, record := range map[Place]string{inputFile: erasureName("r1"), mayFile: requestDir(t01, "e1") + "/files.json"} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		interrupt(t, s, "wrote intent.json", 1, func() { erase(s, "e1", planned(t, s, x.Seq), at) })
		before := w.holders[at]
		w.holders[at] = append(slices.Clone(before), june)
		next := w.open()
		interrupt(t, next, "wrote "+filepath.Base(record), 2, func() { next.ResumeLocked() })
		if !strings.Contains(w.text(Place{inWork, record}), nowShared) {
			t.Fatal("it was not skipped")
		}
		w.holders[at] = before
		w.lose("work/" + record)
		if is(t, record, w.open().ResumeLocked(), refs.ErrDamaged); !w.there(at) {
			t.Error("it is gone:", at)
		}
	}

	s, w := lab(t)
	w.runs["r3"] = Run{ID: "r3", SHA256: w.write(Place{inRuns, "r3/run.json"}, "r3"), Study: &t01, Inputs: []Input{{Path: "a", SHA256: files.Hash([]byte("0.5\n")), Of: []refs.Ref{first}}}}
	x := withdraw(t, s, "q1", may, Keep{})
	_, e := erase(s, "e1", planned(t, s, x.Seq), inputFile)
	must(t, e)
	_, e = s.RestoreLocked(t01, refs.Researcher(), RestoreRequest{"q2", x.Seq})
	must(t, e)
	record := Place{inWork, erasureName("r1")}
	text := w.text(record)
	rerun := func(what string, want error) {
		t.Helper()
		for _, id := range []string{"r1", "r3"} {
			is(t, id+", "+what, s.Check(&t01, Rerun, Target{Run: id}), want)
		}
	}
	rerun("erased", ErrErased)
	w.lose("work/" + record.Path)
	rerun("its record is lost", ErrUnknown)
	if x, e := s.Erased("r2"); e != nil || x.State != Untouched {
		t.Error("a run that it does not concern:", x.State, e)
	}
	for _, name := range []string{"ready.json", "intent.json"} {
		at := Place{inWork, requestDir(t01, "e1") + "/" + name}
		whole := w.text(at)
		w.write(at, strings.Replace(whole, "r1", "r7", 1))
		rerun(name+" is altered", ErrUnknown)
		w.write(at, whole)
	}
	w.write(record, text)
	rerun("it is back", ErrErased)

	// The mark of another erasure says nothing of this one.
	s, w = lab(t)
	x = withdraw(t, s, "q1", may, Keep{})
	for request, at := range map[string]Place{"e1": mayFile, "e2": quoteFile} {
		_, e = erase(s, request, planned(t, s, x.Seq), at)
		must(t, e)
	}
	planned(t, s, x.Seq)
	w.write(Place{inWork, requestDir(t01, "e1") + "/ready.json"}, w.text(Place{inWork, requestDir(t01, "e2") + "/ready.json"}))
	_, e = s.PlanLocked(t01, x.Seq)
	is(t, "the mark of another one", e, refs.ErrDamaged)
}

// The run that was derived meanwhile needs its base also if only the last line was
// missing. What was written for it cannot get lost unnoticed.
func TestS01_R18_08_DerivedAtTheEnd(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	p := planned(t, s, x.Seq)
	interrupt(t, s, "removed", 1, func() { erase(s, "e1", p, inputFile) })
	w.runs["r3"] = Run{ID: "r3", SHA256: w.write(Place{inRuns, "r3/run.json"}, "r3"), Study: &t01, Base: "r2"}
	w.rests(second, third, Derived)
	s = w.open()
	must(t, s.ResumeLocked())
	old, e := s.Erased("r1")
	must(t, e)
	base, e := s.Bases("r3")
	want := []BasePin{{"r3", "r1", old.Pin.SHA256, 7, old.Commands}}
	if must(t, e); !slices.Equal(base, want) {
		t.Errorf("%+v", base)
	}
	out, e := erase(s, "e1", p, inputFile)
	if must(t, e); out.state(inputFile) != deleted || !slices.Equal(out.Bases, want) {
		t.Errorf("%+v", out)
	}
	p = planned(t, s, x.Seq)
	done := Place{inWork, requestDir(t01, "e1") + "/done.json"}
	whole := w.text(done)
	w.write(done, whole[:strings.Index(whole, `"bases":`)]+`"bases":null}`)
	_, e = s.PlanLocked(t01, x.Seq)
	is(t, "it does not say for whom", e, refs.ErrDamaged)
	w.write(done, whole)
	w.lose("work/" + baseName("r3"))
	_, e = s.PlanLocked(t01, x.Seq)
	is(t, "the next plan", e, refs.ErrDamaged)
	_, e = erase(s, "e2", p, tableFile)
	if is(t, "the next erasure", e, refs.ErrDamaged); !w.there(tableFile) {
		t.Error("it is gone")
	}
}
