package access

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	files "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var (
	t01    = refs.Study{ID: "t01", Synthetic: true}
	actual = refs.Study{ID: "t01"}
	day    = time.Date(2030, 5, 1, 9, 0, 0, 0, time.UTC)

	errAsked = errors.New("合成五月 cannot be read")
)

func must(t testing.TB, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(reason(e))
	}
}

// reason adds what a refusal does not tell.
func reason(e error) string {
	var x *unsure
	if errors.As(e, &x) {
		return e.Error() + " (" + reason(x.why) + ")"
	}
	return e.Error()
}

func is(t testing.TB, what string, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Errorf("%s: %v, want %v", what, got, want)
	}
}

func named(kind, id string) refs.Ref {
	return refs.Ref{Study: t01, Kind: kind, ID: id, Version: 1, SHA256: files.Hash([]byte(kind + id))}
}

var (
	may     = named("batch", "may")
	june    = named("batch", "june")
	mays    = named("capture", "may:0:1")
	junes   = named("capture", "june:0:1")
	dataset = named("dataset", "both")
	first   = refs.Ref{Study: t01, Kind: "run", ID: "r1"}
	second  = refs.Ref{Study: t01, Kind: "run", ID: "r2"}
	excerpt = named("quote", "q1")
)

// world stands for all packages that keep something. It is wired as the source
// of the runs, and the others have nothing.
type world struct {
	t   testing.TB
	dir string
	now time.Time

	under    map[string][]refs.Ref
	runs     map[string]Run
	contents map[mark][]string
	made     map[string][]refs.Ref
	mixed    bool // a run has files of two studies
	captures []refs.Ref
	uses     map[mark][]Dependent
	stored   map[mark][]Stored
	holders  map[Place][]refs.Ref
	twins    []Stored
	cited    map[string][]Reliance
	outside  []string
	typed    map[refs.Study][]Place
	jobs     []Flight
	fails    string // the method that cannot answer
	held     bool
}

func (w *world) fail(name string) error {
	if w.fails == name {
		return errAsked
	}
	return nil
}

func (w *world) Under(t Target) ([]refs.Ref, error) {
	for _, r := range []*refs.Ref{t.Item, t.Dataset, t.Capture, t.Passage, t.Source} {
		if r != nil {
			return w.under[r.ID], w.fail("Under")
		}
	}
	return nil, errAsked
}

// Run needs the record on disk, as the archive does.
func (w *world) Run(id string) (Run, error) {
	if !files.ID(id) {
		w.t.Error("asked for a run", id)
	}
	x, ok := w.runs[id]
	if !ok || !w.there(Place{inRuns, id + "/run.json"}) {
		return Run{}, errAsked
	}
	return x, w.fail("Run")
}

// Trace knows what was made of a batch by its content.
func (w *world) Trace(x Run) (Run, error) {
	for i, in := range x.Inputs {
		x.Inputs[i].Of = append(in.Of, w.made[in.SHA256]...)
	}
	if w.mixed {
		return x, ErrStudy
	}
	return x, w.fail("Trace")
}

func (w *world) Contents(r refs.Ref) ([]string, error) {
	return w.contents[markOf(r)], w.fail("Contents")
}
func (w *world) Round() Origins                        { return w }
func (w *world) Captures(refs.Ref) ([]refs.Ref, error) { return w.captures, w.fail("Captures") }
func (w *world) Uses(r refs.Ref) ([]Dependent, error)  { return w.uses[markOf(r)], w.fail("Uses") }
func (w *world) Files(r refs.Ref) ([]Stored, error)    { return w.stored[markOf(r)], w.fail("Files") }
func (w *world) Holders(p Place) ([]refs.Ref, error) {
	if !w.held {
		w.t.Error("asked without the locks")
	}
	return w.holders[p], w.fail("Holders")
}
func (w *world) Same(list []string) ([]Stored, error) {
	return slices.DeleteFunc(slices.Clone(w.twins), func(f Stored) bool { return !slices.Contains(list, f.SHA256) }), w.fail("Same")
}
func (w *world) Cited(r refs.Ref) ([]Reliance, error) { return w.cited[r.ID], w.fail("Cited") }
func (w *world) Outside(refs.Ref) ([]string, error)   { return w.outside, w.fail("Outside") }
func (w *world) Untraced(study refs.Study) ([]Place, error) {
	return w.typed[study], w.fail("Untraced")
}
func (w *world) InFlight() ([]Flight, error) { return w.jobs, w.fail("InFlight") }

// Pin reads the run as it is on disk.
func (w *world) Pin(run string) (Pin, error) {
	x := Pin{SHA256: w.runs[run].SHA256, Status: "succeeded", GapExit: 7, Commands: files.Hash([]byte("commands " + run)),
		Uses: json.RawMessage(`[1]`), Bindings: json.RawMessage(`[{"proposal":"p"}]`), Results: json.RawMessage(`[]`), Ancestors: []Ancestor{}}
	for base := w.runs[run].Base; base != ""; base = w.runs[base].Base {
		x.Ancestors = append(x.Ancestors, Ancestor{base, w.runs[base].SHA256})
	}
	if len(x.Ancestors) > 0 {
		x.Derivation = &baseline.Derivation{BaseRun: x.Ancestors[0].Run, BaseRunSHA256: x.Ancestors[0].SHA256}
	}
	top := filepath.Join(w.dir, inRuns, run)
	e := filepath.WalkDir(top, func(name string, d fs.DirEntry, e error) error {
		if e != nil || d.IsDir() || d.Name() == "run.json" || d.Name() == "comparison.json" {
			return e
		}
		raw, e := os.ReadFile(name)
		rel, _ := filepath.Rel(top, name)
		x.Inventory = append(x.Inventory, baseline.Entry{Path: rel, SHA256: files.Hash(raw)})
		return e
	})
	return x, errors.Join(e, w.fail("Pin"))
}

type silent struct{}

func (silent) Uses(refs.Ref) ([]Dependent, error) { return nil, nil }
func (silent) Files(refs.Ref) ([]Stored, error)   { return nil, nil }
func (silent) Holders(Place) ([]refs.Ref, error)  { return nil, nil }
func (silent) Same([]string) ([]Stored, error)    { return nil, nil }
func (silent) Cited(refs.Ref) ([]Reliance, error) { return nil, nil }
func (silent) Outside(refs.Ref) ([]string, error) { return nil, nil }

func (silent) Untraced(refs.Study) ([]Place, error) { return nil, nil }

func (w *world) name(p Place) string { return filepath.Join(w.dir, p.Root, p.Path) }

func (w *world) write(p Place, text string) string {
	w.t.Helper()
	must(w.t, os.MkdirAll(filepath.Dir(w.name(p)), 0700))
	must(w.t, os.WriteFile(w.name(p), []byte(text), 0600))
	return files.Hash([]byte(text))
}

func (w *world) there(p Place) bool {
	_, e := os.Lstat(w.name(p))
	return e == nil
}

func (w *world) text(p Place) string {
	b, _ := os.ReadFile(w.name(p))
	return string(b)
}

// keep stores a file of an object. The others need it too.
func (w *world) keep(p Place, text string, kind Use, of refs.Ref, holds []refs.Ref, others ...refs.Ref) Stored {
	w.t.Helper()
	f := Stored{Place: p, SHA256: w.write(p, text), Kind: kind, Of: of, Holds: holds}
	w.stored[markOf(of)] = append(w.stored[markOf(of)], f)
	w.holders[p] = append([]refs.Ref{of}, others...)
	return f
}

func (w *world) rests(on, r refs.Ref, kind Use) {
	w.uses[markOf(on)] = append(w.uses[markOf(on)], Dependent{kind, r})
}

var (
	mayFile    = Place{inWork, "raw/may.csv"}
	bothFile   = Place{inWork, "raw/both.csv"}
	mixedFile  = Place{inWork, "datasets/both/items.jsonl"}
	quoteFile  = Place{inWork, "quotes/q1.json"}
	inputFile  = Place{inRuns, "r1/evidence/may.csv"}
	otherFile  = Place{inRuns, "r1/evidence/june.csv"}
	scriptFile = Place{inRuns, "r1/evidence/fit.py"}
	tableFile  = Place{inRuns, "r1/out/table.txt"}
	recordFile = Place{inRuns, "r1/run.json"}
	listFile   = Place{inRuns, "r1/manifest.json"}
	childFile  = Place{inRuns, "r2/out/table.txt"}
)

// lab has two batches. Both came with one file that is the same, and a dataset
// has rows of both. Run r1 used both, r2 was derived from it, and an excerpt
// shows a line of r1.
func lab(t testing.TB) (*Store, *world) {
	t.Helper()
	s, w := blank(t)
	_, e := s.LicenseLocked(refs.Study{ID: "t09", Synthetic: true}, refs.Researcher(), LicenseRequest{RequestID: "q0", Subject: Subject{Kind: kindFile, SHA256: files.Hash([]byte("无关的合成内容\n"))}, Basis: "合成许可"})
	must(t, e)
	return s, w
}

// blank is a lab in which no permission was ever recorded, not even in a study that
// has nothing to do with it. Nothing is looked at there.
func blank(t testing.TB) (*Store, *world) {
	t.Helper()
	w := &world{t: t, dir: t.TempDir(), now: day, under: map[string][]refs.Ref{}, runs: map[string]Run{}, contents: map[mark][]string{},
		uses: map[mark][]Dependent{}, stored: map[mark][]Stored{}, holders: map[Place][]refs.Ref{}, cited: map[string][]Reliance{}}
	for _, name := range []string{inWork, inRuns} {
		must(t, os.Mkdir(filepath.Join(w.dir, name), 0700))
	}
	mine := w.keep(mayFile, "合成五月\n", Original, may, []refs.Ref{may})
	both := w.keep(bothFile, "两批共有\n", Original, may, []refs.Ref{may, june}, june)
	w.stored[markOf(june)] = append(w.stored[markOf(june)], both)
	w.keep(mixedFile, "五月一行\n六月一行\n", Copy, dataset, []refs.Ref{may, june})
	w.keep(quoteFile, `{"q":"合成摘录"}`, Fragment, excerpt, []refs.Ref{may})
	w.keep(inputFile, "合成五月\n", Copy, first, []refs.Ref{may})
	other := w.keep(otherFile, "合成六月\n", Copy, first, []refs.Ref{june})
	script := w.keep(scriptFile, "print(1)\n", Copy, first, nil)
	scripts := w.stored[markOf(first)]
	scripts[len(scripts)-1].Script = true
	table := w.keep(tableFile, "0.5\n", Derived, first, nil)
	w.keep(listFile, "{}\n", Derived, first, nil)
	made := w.keep(recordFile, `{"run":"r1"}`, Derived, first, nil)
	next := w.keep(childFile, "0.6\n", Derived, second, nil)
	child := w.write(Place{inRuns, "r2/run.json"}, `{"run":"r2"}`)

	w.runs["r1"] = Run{ID: "r1", SHA256: made.SHA256, Study: &t01, Inputs: []Input{
		{Path: "evidence/may.csv", SHA256: mine.SHA256, Of: []refs.Ref{may}},
		{Path: "evidence/june.csv", SHA256: other.SHA256, Of: []refs.Ref{june}},
		{Path: "evidence/fit.py", SHA256: script.SHA256, Script: true},
	}, Outputs: []Input{{Path: "out/table.txt", SHA256: table.SHA256}, {Path: "out/log.txt", SHA256: empty}}}
	w.runs["r2"] = Run{ID: "r2", SHA256: child, Study: &t01, Base: "r1", Outputs: []Input{{Path: "out/table.txt", SHA256: next.SHA256}}}
	w.contents[markOf(may)] = []string{mine.SHA256, both.SHA256}
	w.contents[markOf(june)] = []string{both.SHA256}
	w.contents[markOf(first)] = []string{table.SHA256, empty}
	w.under[mays.ID] = []refs.Ref{may, File(t01, mine.SHA256)}
	w.under[junes.ID] = []refs.Ref{june, File(t01, both.SHA256)}
	w.under[dataset.ID] = []refs.Ref{may, june, File(t01, mine.SHA256), File(t01, both.SHA256)}
	w.captures = []refs.Ref{mays, junes}
	w.rests(may, dataset, Copy)
	w.rests(june, dataset, Copy)
	w.rests(may, first, Derived)
	w.rests(june, first, Derived)
	w.rests(first, second, Derived)
	w.rests(first, excerpt, Fragment)
	return w.open(), w
}

// open wires a store as a new process would.
func (w *world) open() *Store {
	work, e := os.OpenRoot(filepath.Join(w.dir, inWork))
	must(w.t, e)
	runs, e := os.OpenRoot(filepath.Join(w.dir, inRuns))
	must(w.t, e)
	w.t.Cleanup(func() { work.Close(); runs.Close() })
	s := &Store{Work: work, Runs: runs, Now: func() time.Time { return w.now }, Origins: w, Jobs: w, Archive: w, Sources: map[string]Source{},
		Hold: func(fn func() error) error { w.held = true; defer func() { w.held = false }(); return fn() }}
	for _, name := range Needed {
		s.Sources[name] = silent{}
	}
	s.Sources["runs"] = w
	return s
}

func about(r refs.Ref) Subject {
	if r.Kind == kindFile {
		return Subject{Kind: kindFile, SHA256: r.SHA256}
	}
	return Subject{Kind: r.Kind, Ref: &r}
}

func withdraw(t testing.TB, s *Store, request string, r refs.Ref, keep Keep) Entry {
	t.Helper()
	x, e := s.RevokeLocked(r.Study, refs.Researcher(), RevokeRequest{RequestID: request, Subject: about(r), Keep: keep})
	must(t, e)
	return x
}

func permit(t testing.TB, s *Store, request string, r refs.Ref, until *time.Time, keep Keep) Entry {
	t.Helper()
	x, e := s.LicenseLocked(r.Study, refs.Researcher(), LicenseRequest{RequestID: request, Subject: about(r), Keep: keep, ExpiresAt: until, Basis: "合成许可"})
	must(t, e)
	return x
}

func planned(t testing.TB, s *Store, seq int) *Plan {
	t.Helper()
	p, e := s.PlanLocked(t01, seq)
	must(t, e)
	return p
}

func (p *Plan) at(place Place) Item {
	for _, x := range p.Items {
		if x.Place == place {
			return x
		}
	}
	return Item{}
}

func verdict(t testing.TB, p *Plan, place Place, want string) Item {
	t.Helper()
	x := p.at(place)
	if x.Verdict != want {
		t.Errorf("%s: %q (%s), want %q", place.Path, x.Verdict, x.Reason, want)
	}
	return x
}
