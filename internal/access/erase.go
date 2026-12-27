package access

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Archive tells what has to be written down before a run is erased, because it
// cannot be read afterwards.
type Archive interface {
	Pin(run string) (Pin, error)
}

// Pin is what the accounts of the dispatcher and the runs that were derived need
// to know of a run.
type Pin struct {
	SHA256     string               `json:"run_sha256"`
	Status     string               `json:"status"`
	Derivation *baseline.Derivation `json:"derivation"`
	Uses       json.RawMessage      `json:"authorization_uses"`
	Bindings   json.RawMessage      `json:"bindings"`
	Results    json.RawMessage      `json:"results"`
	GapExit    int                  `json:"gap_exit"`
	Commands   string               `json:"commands_sha256"`
	Ancestors  []Ancestor           `json:"ancestors"` // its base first
	Preview    *Preview             `json:"preview"`
	Inventory  []baseline.Entry     `json:"inventory"`
}

// whole says whether everything that only the archive knew is there, and is about
// this run and its base. Lists can be empty, but not missing.
func (p Pin) whole(made Run) bool {
	for _, raw := range []json.RawMessage{p.Uses, p.Bindings, p.Results} {
		if len(raw) == 0 || string(raw) == "null" {
			return false
		}
	}
	if !digest(p.SHA256) || p.SHA256 != made.SHA256 || !digest(p.Commands) || p.Status == "" || len(p.Inventory) == 0 || p.Ancestors == nil {
		return false
	}
	if made.Base == "" {
		return p.Derivation == nil && len(p.Ancestors) == 0
	}
	return p.Derivation != nil && len(p.Ancestors) > 0 && p.Ancestors[0] == Ancestor{p.Derivation.BaseRun, p.Derivation.BaseRunSHA256} && p.Ancestors[0].Run == made.Base
}

// alike compares all of two records. Every intent about a run has what the first
// one read.
func alike(p, q any) bool {
	a, e := json.Marshal(p)
	b, err := json.Marshal(q)
	return e == nil && err == nil && bytes.Equal(a, b)
}

// filled gives a run lists that can be empty but not missing, so that a stored
// one without them is known to be damaged.
func (x Run) filled() Run {
	list := func(from []Input) []Input {
		out := append([]Input{}, from...)
		for i := range out {
			out[i].Of = append([]refs.Ref{}, out[i].Of...)
		}
		return out
	}
	x.Measured, x.Inputs, x.Outputs = append([]refs.Study{}, x.Measured...), list(x.Inputs), list(x.Outputs)
	return x
}

func (x Run) whole() bool {
	bare := func(in Input) bool { return in.Of == nil || !digest(in.SHA256) }
	return x.Measured != nil && x.Inputs != nil && x.Outputs != nil && !slices.ContainsFunc(x.Inputs, bare) && !slices.ContainsFunc(x.Outputs, bare)
}

type Ancestor struct {
	Run    string `json:"run"`
	SHA256 string `json:"run_sha256"`
}

type Preview struct {
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
}

// BasePin is what a run has to know of one that it was derived from, directly or
// not, and of which files are erased.
type BasePin struct {
	Run      string `json:"run"`
	Base     string `json:"base_run"`
	SHA256   string `json:"base_run_sha256"`
	GapExit  int    `json:"gap_exit"`
	Commands string `json:"commands_sha256"`
}

// bases are those of one run, one for each.
type bases struct {
	Run    string    `json:"run"`
	Erased []BasePin `json:"erased"`
	seal
}

// seal is the digest of all the rest of a record, so that the record alone tells
// that it was altered.
type seal struct {
	Sum string `json:"record_sha256"`
}

func (x *seal) sum() *string { return &x.Sum }

type sealed interface{ sum() *string }

func rest(x sealed) string {
	was := *x.sum()
	*x.sum() = ""
	out := fs.Digest(x)
	*x.sum() = was
	return out
}

func (s *Store) keep(name string, x sealed) error {
	*x.sum() = rest(x)
	return s.save(s.Work, name, x)
}

func (s *Store) kept(name string, x sealed) error {
	e := load(s.Work, name, x)
	if e == nil && *x.sum() != rest(x) {
		e = refs.ErrDamaged
	}
	return e
}

const (
	deleting    = "deleting"
	deleted     = "deleted"
	alreadyGone = "already_gone"
	nowShared   = "now_shared"
)

// Request is what a request to erase is known by. Two studies can use one id.
type Request struct {
	Study refs.Study `json:"study"`
	ID    string     `json:"request_id"`
}

// Planned is a file that the researcher chose.
type Planned struct {
	Request Request `json:"request"`
	ID      string  `json:"id"`
	Place
	SHA256 string `json:"sha256"`
}

type Event struct {
	Seq     int     `json:"seq"`
	Request Request `json:"request"`
	Item    string  `json:"item"`
	Place
	SHA256 string    `json:"sha256"`
	State  string    `json:"state"`
	At     time.Time `json:"at"`
}

// ledger is what happened to chosen files. Each run has one for all time, and
// each request has one for the files that belong to no run.
type ledger struct {
	Planned []Planned `json:"planned"`
	Events  []Event   `json:"events"`
}

type loose struct {
	ledger
	seal
}

// Erasure is what is left of a run of which files were erased.
type Erasure struct {
	Run string `json:"run"`
	Pin
	Made Run `json:"made_from"`
	// Beside are the files that the archive has without listing them.
	Beside []baseline.Entry `json:"beside"`
	ledger
	seal
}

// beside is what is added to a run after its inventory was made.
var beside = []string{"comparison.json", "acceptance.json"}

// files is all that the folder of the run had. It is false if no folder can have
// had it, such as one path with two contents.
func (x *Erasure) files() (map[Place]string, bool) {
	out := map[Place]string{{inRuns, x.Run + "/run.json"}: x.Pin.SHA256}
	seen := map[string]bool{"run.json": true}
	for _, f := range slices.Concat(x.Inventory, x.Beside) {
		at, name := Place{inRuns, x.Run + "/" + f.Path}, strings.ToLower(f.Path) // the disk may not tell them apart
		if seen[name] || !iofs.ValidPath(at.Path) || !digest(f.SHA256) {
			return nil, false
		}
		out[at], seen[name] = f.SHA256, true
	}
	return out, x.Beside != nil
}

// besideAsBefore says whether what lies beside the inventory is as it was recorded, but
// for what was erased since, and whether nothing was added.
func (s *Store) besideAsBefore(x *Erasure) (bool, error) {
	files, whole := x.files()
	if !whole {
		return false, refs.ErrDamaged
	}
	if list, e := s.unlisted(x.Run, files); errors.Is(e, refs.ErrDamaged) || len(list) > 0 {
		return false, nil
	} else if e != nil {
		return false, e
	}
	for _, f := range x.Beside {
		at, erased := Place{inRuns, x.Run + "/" + f.Path}, false
		for _, v := range x.Events {
			if v.Place == at {
				erased = v.State == deleted || v.State == alreadyGone
			}
		}
		state, _, e := s.examine(at, f.SHA256)
		if e != nil {
			return false, e
		}
		if erased != (state == gone) || state == changed {
			return false, nil
		}
	}
	return true, nil
}

// unlisted finds the files of a run that are none of these.
func (s *Store) unlisted(run string, known map[Place]string) ([]baseline.Entry, error) {
	list, e := s.under(inRuns, run, func(r *os.Root, name string) bool {
		return known[Place{inRuns, name}] != "" || litter(r, name, known)
	})
	out := []baseline.Entry{}
	for _, f := range list {
		out = append(out, baseline.Entry{Path: inside(f.Place), SHA256: f.SHA256})
	}
	return out, e
}

// litter is what the system itself writes beside a file or into a folder. The
// archive does not count it either.
func litter(r *os.Root, name string, known map[Place]string) bool {
	dir, base := path.Split(name)
	start := "\x00\x00\x00\x01Bud1"
	if about, ok := strings.CutPrefix(base, "._"); ok {
		_, e := r.Lstat(dir + about)
		if e != nil && known[Place{inRuns, dir + about}] == "" {
			return false
		}
		start = "\x00\x05\x16\x07"
	} else if base != ".DS_Store" {
		return false
	}
	f, e := r.Open(name)
	if e != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, len(start))
	_, e = io.ReadFull(f, head)
	return e == nil && string(head) == start
}

type intent struct {
	Request
	Seq    int        `json:"seq"`
	Plan   string     `json:"plan_sha256"`
	Items  []Item     `json:"items"`
	Runs   []Erasure  `json:"runs"`
	Bases  []BasePin  `json:"bases"`
	By     refs.Actor `json:"by"`
	At     time.Time  `json:"at"`
	SHA256 string     `json:"intent_sha256"` // of all the rest
}

func (it intent) digest() string {
	it.SHA256 = ""
	return fs.Digest(it)
}

func (it *intent) folder() string { return requestDir(it.Study, it.ID) }

// The digest keeps two requests apart that differ only in letter case.
func requestDir(study refs.Study, request string) string {
	return home(study, "erasures/e-"+fs.Hash([]byte(request))[:40])
}

type EraseRequest struct {
	RequestID string   `json:"request_id"`
	Seq       int      `json:"seq"`
	Plan      string   `json:"plan_sha256"`
	Items     []string `json:"items"`
}

type Outcome struct {
	ID string `json:"id"`
	Place
	State string `json:"state"`
}

type Erased struct {
	Request Request   `json:"request"`
	Items   []Outcome `json:"items"`
	// Bases are for the runs that were derived after the decision.
	Bases []BasePin `json:"bases"`
}

// ready says that every record that an erasure goes by was written. From then on one
// that is not there was lost.
type ready struct {
	Request Request  `json:"request"`
	Intent  string   `json:"intent_sha256"`
	Runs    []string `json:"runs"`
	seal
}

// InFlightError refuses to erase while work can still publish a copy.
type InFlightError struct {
	Flights []Flight `json:"in_flight"`
}

func (*InFlightError) Error() string { return "还有在途的工作或登记，不能删除" }

// EraseLocked erases the files that the researcher chose from a plan. The same
// request goes on where it was interrupted and ends with the same result.
func (s *Store) EraseLocked(study refs.Study, by refs.Actor, q EraseRequest) (*Erased, error) {
	if !by.IsResearcher() {
		return nil, refs.ErrIdentity
	}
	if !fs.ID(study.ID) || !fs.ID(q.RequestID) || len(q.Items) == 0 {
		return nil, refs.ErrInvalid
	}
	if e := s.wired(s.Runs != nil, s.Origins != nil, s.Hold != nil, s.Jobs != nil, s.Archive != nil); e != nil {
		return nil, e
	}
	var out *Erased
	e := s.Hold(func() error {
		past, e := s.history()
		if e != nil {
			return e
		}
		var it *intent
		if i := slices.IndexFunc(past.intents, func(it *intent) bool { return it.Request == Request{study, q.RequestID} }); i >= 0 {
			if it = past.intents[i]; it.Seq != q.Seq || it.Plan != q.Plan || !slices.Equal(chosen(it), sorted(q.Items)) {
				return refs.ErrConflict
			}
		} else if e = s.resume(past); e != nil {
			return e
		} else if it, e = s.decide(study, by, q); e != nil {
			return e
		}
		out, e = s.carry(it)
		return e
	})
	return out, e
}

// ResumeLocked carries on every erasure that was interrupted. The core calls it
// when it starts.
func (s *Store) ResumeLocked() error {
	if e := s.wired(s.Runs != nil, s.Origins != nil, s.Hold != nil, s.Jobs != nil); e != nil {
		return e
	}
	return s.Hold(func() error {
		past, e := s.history()
		if e != nil {
			return e
		}
		return s.resume(past)
	})
}

func (s *Store) resume(past *history) error {
	for _, it := range past.intents {
		if _, e := s.carry(it); e != nil {
			return e
		}
	}
	return nil
}

// history is every erasure of every study. All of it has to hold together before
// anything is offered for erasure or erased: a record that is damaged can be about
// any file.
type history struct {
	intents []*intent
	erased  map[Place]bool
	removed Removed
}

func (s *Store) history() (*history, error) {
	studies, e := s.studies()
	if e != nil {
		return nil, e
	}
	out := &history{erased: map[Place]bool{}, removed: Removed{}}
	for _, study := range studies {
		mark, e := s.end(study)
		if e != nil {
			return nil, e
		}
		list, e := s.intents(study, mark)
		if e != nil {
			return nil, e
		}
		for _, it := range list {
			books, e := s.accounts(it)
			if e == nil {
				_, e = s.result(it, books)
			}
			if e != nil {
				return nil, e
			}
			for _, a := range books {
				for _, v := range a.Events {
					out.erased[v.Place] = out.erased[v.Place] || v.State == deleted
					if v.State == deleted || v.State == alreadyGone {
						out.removed[v.Place] = append(out.removed[v.Place], v.SHA256)
					}
				}
			}
		}
		out.intents = append(out.intents, list...)
	}
	return out, nil
}

// intents reads the erasures that were decided in a study. All that the end counts
// are there and as they were. One more can have been interrupted before the end
// was written, and so before anything was done.
func (s *Store) intents(study refs.Study, mark end) ([]*intent, error) {
	dirs, e := s.requests(study)
	if e != nil {
		return nil, e
	}
	var out []*intent
	counted := 0
	for _, dir := range dirs {
		it, e := s.intent(dir)
		if e != nil {
			return nil, e
		}
		if slices.Contains(mark.Erasures, decided{dir, it.SHA256}) {
			counted++
		} else if begun, e := s.begun(it); e != nil {
			return nil, e
		} else if begun {
			return nil, fmt.Errorf("%w：删除意图", refs.ErrDamaged)
		}
		out = append(out, it)
	}
	if counted != len(mark.Erasures) || len(out) > counted+1 {
		return nil, fmt.Errorf("%w：删除记录", refs.ErrDamaged)
	}
	return out, nil
}

// begun says whether any record of carrying out an intent is there.
func (s *Store) begun(it *intent) (bool, error) {
	in, e := names(s.Work, it.folder())
	if e != nil || slices.Contains(in, "files.json") || slices.Contains(in, "ready.json") || slices.Contains(in, "done.json") {
		return true, e
	}
	for _, x := range it.Runs {
		old, e := s.erasure(x.Run)
		if e != nil {
			return false, e
		}
		if old != nil && slices.ContainsFunc(old.Planned, func(p Planned) bool { return p.Request == it.Request }) {
			return true, nil
		}
	}
	return false, nil
}

// requests lists the folders of the erasures that were decided. One without an
// intent was interrupted before that, unless something else is there.
func (s *Store) requests(study refs.Study) ([]string, error) {
	parent := home(study, "erasures")
	list, e := names(s.Work, parent)
	if e != nil {
		return nil, e
	}
	var out []string
	for _, name := range sorted(list) {
		dir := path.Join(parent, name)
		in, e := names(s.Work, dir)
		if e != nil {
			return nil, e
		}
		if slices.Contains(in, "intent.json") {
			out = append(out, dir)
		} else if slices.ContainsFunc(in, func(n string) bool { return n != ".tmp-intent.json" }) {
			return nil, fmt.Errorf("%w：删除意图", refs.ErrDamaged)
		}
	}
	return out, nil
}

func (s *Store) intent(dir string) (*intent, error) {
	var it intent
	if e := load(s.Work, dir+"/intent.json", &it); e != nil {
		return nil, e
	}
	bad := func(x Item) bool {
		return x.ID != itemID(x.Place) || x.Verdict != Erasable || !digest(x.SHA256) || own(x.Place)
	}
	if it.SHA256 != it.digest() || it.folder() != dir || !it.By.IsResearcher() || len(it.Items) == 0 || it.Runs == nil || it.Bases == nil || slices.ContainsFunc(it.Items, bad) {
		return nil, refs.ErrDamaged
	}
	return &it, nil
}

func sorted(list []string) []string {
	return slices.Compact(slices.Sorted(slices.Values(list)))
}

func chosen(it *intent) []string {
	out := []string{}
	for _, x := range it.Items {
		out = append(out, x.ID)
	}
	return sorted(out)
}

// decide compares the plan with the one that the researcher saw, and writes down
// everything that is needed to finish. Nothing is erased before that.
func (s *Store) decide(study refs.Study, by refs.Actor, q EraseRequest) (*intent, error) {
	p, _, e := s.plan(study, q.Seq)
	if e != nil {
		return nil, e
	}
	if len(p.InFlight) > 0 {
		return nil, &InFlightError{p.InFlight}
	}
	if p.SHA256 != q.Plan {
		return nil, ErrStale
	}
	it := &intent{Request: Request{study, q.RequestID}, Seq: q.Seq, Plan: q.Plan, Items: []Item{}, Runs: []Erasure{}, Bases: []BasePin{}, By: by, At: s.clock()}
	for _, id := range sorted(q.Items) {
		i := slices.IndexFunc(p.Items, func(x Item) bool { return x.ID == id })
		if i < 0 || p.Items[i].Verdict != Erasable {
			return nil, ErrChoice
		}
		it.Items = append(it.Items, p.Items[i])
	}
	slices.SortStableFunc(it.Items, func(a, b Item) int { return last(a.Place) - last(b.Place) })
	if e = s.pin(it, p); e != nil {
		return nil, e
	}
	it.SHA256 = it.digest()
	if e = s.save(s.Work, it.folder()+"/intent.json", it); e != nil {
		return nil, e
	}
	return s.intent(it.folder())
}

// last puts the record of a run after its other files, so that a run of which
// something is missing can be recognized as long as possible.
func last(p Place) int {
	if p.Root == inRuns {
		return slices.Index([]string{"manifest.json", "run.json"}, inside(p)) + 1
	}
	return 0
}

// runOf is the archived run that a file belongs to, if any.
func runOf(p Place) string {
	id, _, ok := strings.Cut(p.Path, "/")
	if p.Root != inRuns || !ok || !fs.ID(id) {
		return ""
	}
	return id
}

func inside(p Place) string { _, rest, _ := strings.Cut(p.Path, "/"); return rest }

// pin collects what cannot be read once the files are gone.
func (s *Store) pin(it *intent, p *Plan) error {
	var ids []string
	for _, x := range it.Items {
		if id := runOf(x.Place); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		made, e := s.run(id)
		if e != nil {
			return e
		}
		chain, e := s.chain(made)
		if e != nil {
			return e
		}
		x := Erasure{Run: id, Made: made.filled(), Beside: []baseline.Entry{}, ledger: ledger{Planned: []Planned{}, Events: []Event{}}}
		old, e := s.erasure(id)
		if e != nil {
			return e
		} else if old != nil {
			if !alike(old.Made, x.Made) {
				return unknown("运行封存", refs.ErrDamaged)
			}
			x.Pin, x.Beside, x.Events = old.Pin, old.Beside, old.Events
		} else if x.Pin, e = s.Archive.Pin(id); e != nil {
			return unknown("运行封存", e)
		}
		line := []Ancestor{}
		for _, r := range chain[1:] {
			line = append(line, Ancestor{r.ID, r.SHA256})
		}
		if !x.Pin.whole(made) || !x.Made.whole() || !slices.Equal(x.Ancestors, line) {
			return unknown("运行封存", refs.ErrDamaged)
		}
		if e = s.complement(&x, old == nil, it.Items); e != nil {
			return unknown("运行封存", e)
		}
		x.Events = []Event{} // those are in the record of the run
		it.Runs = append(it.Runs, x)
	}
	more, e := s.basesOf(p.Affected, it.Runs)
	it.Bases = append(it.Bases, more...)
	return e
}

// complement adds what lies beside the inventory of a run the first time, and
// compares the chosen files with what is on record. Nobody could tell later what a
// file was that is not known now.
func (s *Store) complement(x *Erasure, first bool, items []Item) error {
	files, whole := x.files()
	if !whole {
		return refs.ErrDamaged
	}
	list, e := s.unlisted(x.Run, files)
	if e != nil {
		return e
	}
	for _, f := range list {
		if !first || !slices.Contains(beside, f.Path) {
			return refs.ErrDamaged
		}
		x.Beside = append(x.Beside, f)
		files[Place{inRuns, x.Run + "/" + f.Path}] = f.SHA256
	}
	if slices.ContainsFunc(items, func(i Item) bool { return runOf(i.Place) == x.Run && files[i.Place] != i.SHA256 }) {
		return refs.ErrDamaged
	}
	if first {
		return nil
	}
	intact, e := s.besideAsBefore(x)
	if e == nil && !intact {
		e = refs.ErrDamaged
	}
	return e
}

// basesOf is what the affected runs have to know of these.
func (s *Store) basesOf(affected []Loss, runs []Erasure) ([]BasePin, error) {
	var out []BasePin
	for _, r := range affected {
		x, e := s.run(r.Run.ID)
		if e != nil {
			return nil, e
		}
		chain, e := s.chain(x)
		if e != nil {
			return nil, e
		}
		known, e := s.Bases(x.ID)
		if e != nil {
			return nil, e
		}
		for _, r := range chain[1:] {
			i := slices.IndexFunc(runs, func(x Erasure) bool { return x.Run == r.ID })
			if i < 0 {
				continue
			}
			base := runs[i].Pin
			b := BasePin{x.ID, r.ID, base.SHA256, base.GapExit, base.Commands}
			if old := baseOf(known, r.ID); old != nil && *old != b {
				return nil, fmt.Errorf("%w：基准资料", refs.ErrDamaged)
			}
			out = append(out, b)
		}
	}
	return out, nil
}

func baseOf(list []BasePin, base string) *BasePin {
	i := slices.IndexFunc(list, func(b BasePin) bool { return b.Base == base })
	if i < 0 {
		return nil
	}
	return &list[i]
}

// carry takes an intent to its end from wherever it was interrupted. Its result
// is kept, so that the same request never gets another one.
func (s *Store) carry(it *intent) (*Erased, error) {
	books, e := s.accounts(it)
	if e != nil {
		return nil, e
	}
	if was, e := s.result(it, books); was != nil || e != nil {
		return was, e
	}
	if e = s.readable(); e != nil {
		return nil, e
	}
	if _, e = s.current(it.Study); e != nil { // counts it
		return nil, e
	}
	if e = s.prepare(it, books); e != nil {
		return nil, e
	}
	var left []Item
	for _, x := range it.Items {
		b := books[runOf(x.Place)]
		state := b.state(it.Request, x.ID)
		if state == deleting {
			if state, e = s.interrupted(b, it, x); e != nil {
				return nil, e
			}
		}
		if state == "" || state == deleting {
			left = append(left, x)
		}
	}
	now, e := s.still(it)
	if e != nil {
		return nil, e
	}
	// A run can have been derived since the decision, also when all files are gone.
	more, e := s.basesOf(now.affected, it.Runs)
	if e == nil {
		e = s.remember(more)
	}
	if e != nil {
		return nil, e
	}
	altered := map[string]bool{}
	for _, x := range it.Runs {
		old, e := s.erasure(x.Run)
		if e != nil {
			return nil, e
		}
		intact, e := s.besideAsBefore(old)
		if e != nil {
			return nil, e
		}
		altered[x.Run] = !intact
	}
	for _, x := range left {
		if a := books[runOf(x.Place)]; altered[runOf(x.Place)] {
			// Something else was made of the run meanwhile, so its files are needed.
			e = s.log(a, it, x, nowShared)
		} else {
			e = s.erase(a, it, x, now)
		}
		if e != nil {
			return nil, e
		}
	}
	more = slices.DeleteFunc(more, func(b BasePin) bool { return slices.Contains(it.Bases, b) })
	out := &Erased{it.Request, outcomes(it, books), append([]BasePin{}, more...)}
	return out, s.save(s.Work, it.folder()+"/done.json", out)
}

// prepared says whether the records of an intent were all written.
func (s *Store) prepared(it *intent) (bool, error) {
	var x ready
	e := s.kept(it.folder()+"/ready.json", &x)
	if errors.Is(e, os.ErrNotExist) {
		return false, nil
	}
	if e == nil && (x.Request != it.Request || x.Intent != it.SHA256 || !slices.Equal(x.Runs, it.runs())) {
		e = refs.ErrDamaged
	}
	return e == nil, e
}

func (it *intent) runs() []string {
	out := []string{}
	for _, x := range it.Runs {
		out = append(out, x.Run)
	}
	return out
}

// touched says whether an erasure whose records were written concerns a run.
func (s *Store) touched(run string) (bool, error) {
	studies, e := s.studies()
	if e != nil {
		return false, e
	}
	for _, study := range studies {
		dirs, e := s.requests(study)
		if e != nil {
			return false, e
		}
		for _, dir := range dirs {
			it, e := s.intent(dir)
			if e != nil {
				return false, e
			}
			if was, e := s.prepared(it); e != nil || was && slices.Contains(it.runs(), run) {
				return true, e
			}
		}
	}
	return false, nil
}

// result is that of an erasure that ended, or nil. It has to agree with what the
// ledgers say about each file.
func (s *Store) result(it *intent, books map[string]*account) (*Erased, error) {
	var was Erased
	e := load(s.Work, it.folder()+"/done.json", &was)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e == nil && (was.Request != it.Request || was.Bases == nil || !slices.Equal(was.Items, outcomes(it, books))) {
		e = refs.ErrDamaged
	}
	if e == nil {
		e = s.remembered(was.Bases)
	}
	if e != nil {
		return nil, e
	}
	return &was, nil
}

func outcomes(it *intent, books map[string]*account) []Outcome {
	out := []Outcome{}
	for _, x := range it.Items {
		out = append(out, Outcome{x.ID, x.Place, books[runOf(x.Place)].state(it.Request, x.ID)})
	}
	return out
}

// account is a ledger with the file that it is kept in.
type account struct {
	name string
	in   sealed // the whole file
	*ledger
}

func (a *account) state(request Request, item string) string {
	for _, x := range slices.Backward(a.Events) {
		if x.Request == request && x.Item == item {
			return x.State
		}
	}
	return ""
}

// accounts reads the records that the files of an intent belong to, or begins
// them.
func (s *Store) accounts(it *intent) (map[string]*account, error) {
	was, e := s.prepared(it)
	if e != nil {
		return nil, e
	}
	files := &loose{ledger: ledger{Planned: []Planned{}, Events: []Event{}}}
	name := it.folder() + "/files.json"
	if e := s.kept(name, files); e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	if !files.whole("") {
		return nil, refs.ErrDamaged
	}
	out := map[string]*account{"": {name, files, &files.ledger}}
	for _, x := range it.Runs {
		old, e := s.erasure(x.Run)
		if e != nil {
			return nil, e
		}
		if old == nil {
			old = &x // its events are missed below if there were any
		} else if !alike(old.Pin, x.Pin) || !alike(old.Made, x.Made) || !slices.Equal(old.Beside, x.Beside) {
			return nil, refs.ErrDamaged
		}
		out[x.Run] = &account{erasureName(x.Run), old, &old.ledger}
	}
	acted := was
	for _, x := range it.Items {
		a := out[runOf(x.Place)]
		if a == nil {
			return nil, refs.ErrDamaged
		}
		acted = acted || a.state(it.Request, x.ID) != ""
	}
	if !acted {
		return out, nil
	}
	// All that was prepared is still there.
	for _, x := range it.Items {
		if !out[runOf(x.Place)].chose(it.Request, x) {
			return nil, refs.ErrDamaged
		}
	}
	return out, s.remembered(it.Bases)
}

// remembered refuses if what runs have to know of their bases is not there any more.
func (s *Store) remembered(list []BasePin) error {
	for _, b := range list {
		known, e := s.Bases(b.Run)
		if e != nil {
			return e
		}
		if old := baseOf(known, b.Base); old == nil || *old != b {
			return fmt.Errorf("%w：基准资料", refs.ErrDamaged)
		}
	}
	return nil
}

func (a *account) chose(request Request, x Item) bool {
	return slices.Contains(a.Planned, Planned{request, x.ID, x.Place, x.SHA256})
}

// prepare writes the records that everything else goes by. All of them are there
// before the first file is erased.
func (s *Store) prepare(it *intent, out map[string]*account) error {
	fresh := map[string]bool{}
	for _, x := range it.Items {
		a := out[runOf(x.Place)]
		if !a.chose(it.Request, x) {
			a.Planned = append(a.Planned, Planned{it.Request, x.ID, x.Place, x.SHA256})
			fresh[runOf(x.Place)] = true
		}
	}
	for _, id := range slices.Sorted(maps.Keys(fresh)) {
		if e := s.keep(out[id].name, out[id].in); e != nil {
			return e
		}
	}
	if e := s.remember(it.Bases); e != nil {
		return e
	}
	if was, e := s.prepared(it); was || e != nil {
		return e
	}
	return s.keep(it.folder()+"/ready.json", &ready{Request: it.Request, Intent: it.SHA256, Runs: it.runs()})
}

// remember writes down what runs have to know of their bases, if it is not there.
func (s *Store) remember(list []BasePin) error {
	for _, x := range list {
		known, e := s.Bases(x.Run)
		if e != nil {
			return e
		}
		if old := baseOf(known, x.Base); old == nil {
			e = s.keep(baseName(x.Run), &bases{Run: x.Run, Erased: append(known, x)})
		} else if *old != x {
			e = fmt.Errorf("%w：基准资料", refs.ErrDamaged)
		}
		if e != nil {
			return e
		}
	}
	return nil
}

func (s *Store) log(a *account, it *intent, x Item, state string) error {
	a.Events = append(a.Events, Event{len(a.Events) + 1, it.Request, x.ID, x.Place, x.SHA256, state, s.clock()})
	return s.keep(a.name, a.in)
}

// interrupted finds out how far the erasure of a file got.
func (s *Store) interrupted(a *account, it *intent, x Item) (string, error) {
	state, _, e := s.examine(x.Place, x.SHA256)
	if e != nil {
		return "", e
	}
	switch state {
	case gone:
		if e = s.settle(x.Place); e != nil {
			return "", e
		}
		return deleted, s.log(a, it, x, deleted)
	case changed:
		return changed, s.log(a, it, x, changed)
	}
	return deleting, nil
}

// still tells of each file whether it can be erased now. None can if the permission
// was given again since, which only the log says. The answer holds for all files that
// are erased next under the same locks, also if a date passes in that short time.
func (s *Store) still(it *intent) (*planner, error) {
	b, e := s.open(it.Study)
	if e != nil {
		return nil, e
	}
	if lifted, e := b.lifted(it.Seq); lifted || e != nil {
		return &planner{}, e
	}
	p, now, e := s.plan(it.Study, it.Seq)
	if e != nil {
		return nil, e
	}
	if len(p.InFlight) > 0 {
		return nil, &InFlightError{p.InFlight}
	}
	if len(p.Missing) > 0 {
		return nil, unknown(strings.Join(p.Missing, "、"), ErrUnwired)
	}
	return now, nil
}

func (s *Store) erase(a *account, it *intent, x Item, now *planner) error {
	if own(x.Place) {
		return refs.ErrInvalid
	}
	state, _, e := s.examine(x.Place, x.SHA256)
	if e != nil {
		return e
	}
	switch state {
	case gone:
		return s.log(a, it, x, alreadyGone)
	case changed:
		return s.log(a, it, x, changed)
	}
	if allowed, e := now.allows(x.Place); e != nil {
		return e
	} else if !allowed {
		return s.log(a, it, x, nowShared)
	}
	if e = s.log(a, it, x, deleting); e != nil {
		return e
	}
	if state, e = s.unlink(x.Place, x.SHA256); e != nil {
		return e
	}
	s.step("removed")
	return s.log(a, it, x, state)
}

// Removed is every file that the researcher erased, with the contents that it had.
type Removed map[Place][]string

// Has says whether a file that is not there was erased. One that came back after
// that, and was lost, cannot be told apart.
func (r Removed) Has(at Place, sha256 string) bool { return slices.Contains(r[at], sha256) }

// Removed is for those who miss files that belong to no run. For a run ask Erased.
// The caller holds dispatch.lock or a lock of Hold, or can come across an erasure
// that is half written down.
func (s *Store) Removed() (Removed, error) {
	if e := s.wired(s.Runs != nil); e != nil {
		return nil, e
	}
	past, e := s.history()
	if e != nil {
		return nil, e
	}
	return past.removed, nil
}

func erasureName(run string) string { return "erasures/" + run + ".json" }
func baseName(run string) string    { return "erasures/refs/" + run + ".json" }

// erasure reads the record of a run, or nothing if no file of it was ever chosen.
func (s *Store) erasure(run string) (*Erasure, error) {
	if !fs.ID(run) {
		return nil, refs.ErrInvalid
	}
	var x Erasure
	e := s.kept(erasureName(run), &x)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if _, whole := x.files(); !whole || x.Run != run || x.Made.ID != run || !x.Made.whole() || !x.Pin.whole(x.Made) || !x.ledger.whole(run) {
		return nil, refs.ErrDamaged
	}
	return &x, nil
}

// whole says whether every event is there, about a file of the run that was chosen,
// and one that can follow the event before it.
func (l *ledger) whole(run string) bool {
	if l.Planned == nil || l.Events == nil {
		return false
	}
	type item struct {
		Request
		id string
	}
	state := map[item]string{}
	for i, v := range l.Events {
		planned := slices.Contains(l.Planned, Planned{v.Request, v.Item, v.Place, v.SHA256})
		if v.Seq != i+1 || !planned || runOf(v.Place) != run || v.At.IsZero() {
			return false
		}
		// An interrupted one is begun again, and by then the file can be needed.
		next := []string{deleting, alreadyGone, changed, nowShared}
		was := state[item{v.Request, v.Item}]
		if was == deleting {
			next = append(next, deleted)
		}
		if was != "" && was != deleting || !slices.Contains(next, v.State) {
			return false
		}
		state[item{v.Request, v.Item}] = v.State
	}
	return true
}

// What is on record here about the files of an archived run.
const (
	// Untouched means that none was erased. Whether they are as they were is for
	// the archive to say.
	Untouched = "untouched"
	// Gap means that the researcher erased all files that are missing, and that the
	// others are as they were.
	Gap = "erased"
	// Damaged means that something is wrong that no erasure explains.
	Damaged = "damaged"
)

type Finding struct {
	State    string `json:"state"`
	*Erasure `json:"erasure"`
}

// Erased says whether the files that a run lacks were erased by the researcher. If
// it cannot tell it returns an error, and the run counts as damaged.
func (s *Store) Erased(run string) (Finding, error) {
	bad := Finding{State: Damaged}
	if e := s.wired(s.Runs != nil); e != nil {
		return bad, e
	}
	x, e := s.erasure(run)
	if e != nil {
		return bad, e
	}
	if x == nil {
		was, e := s.touched(run)
		if e != nil {
			return bad, e
		} else if !was {
			return Finding{State: Untouched}, nil
		}
		// It can have been written since, and never after the intent says so.
		if x, e = s.erasure(run); x == nil || e != nil {
			return bad, e
		}
	}
	files, _ := x.files()
	last := map[Place]string{}
	for _, v := range x.Events {
		if files[v.Place] != v.SHA256 {
			return bad, nil
		}
		last[v.Place] = v.State
	}
	lacks := false
	for p, sha := range files {
		state, _, e := s.examine(p, sha)
		if e != nil {
			return bad, e
		}
		erased := last[p] == deleted || last[p] == alreadyGone
		if state != gone && erased || state != same && !erased {
			return bad, nil
		}
		lacks = lacks || erased
	}
	if !lacks {
		return Finding{State: Untouched}, nil
	}
	// Nothing is added to a run of which files were erased.
	if list, e := s.unlisted(run, files); errors.Is(e, refs.ErrDamaged) || len(list) > 0 {
		return bad, nil
	} else if e != nil {
		return bad, e
	}
	return Finding{Gap, x}, nil
}

// Bases lists what a run has to know of those that it was derived from and that
// were erased.
func (s *Store) Bases(run string) ([]BasePin, error) {
	if e := s.wired(); e != nil {
		return nil, e
	}
	if !fs.ID(run) {
		return nil, refs.ErrInvalid
	}
	var x bases
	e := s.kept(baseName(run), &x)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	seen := map[string]bool{}
	for _, b := range x.Erased {
		if b.Run != run || !fs.ID(b.Base) || !digest(b.SHA256) || !digest(b.Commands) || seen[b.Base] {
			e = refs.ErrDamaged
		}
		seen[b.Base] = true
	}
	if e == nil && (x.Run != run || len(x.Erased) == 0) {
		e = refs.ErrDamaged
	}
	if e != nil {
		return nil, fmt.Errorf("%w：基准资料", e)
	}
	return x.Erased, nil
}
