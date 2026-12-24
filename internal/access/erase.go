package access

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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
	Ancestors  []Ancestor           `json:"ancestors"`
	Preview    *Preview             `json:"preview"`
	Inventory  []baseline.Entry     `json:"inventory"`
}

// whole says whether everything that only the archive knew is there. Lists can be
// empty, but not missing.
func (p Pin) whole(made Run) bool {
	for _, raw := range []json.RawMessage{p.Uses, p.Bindings, p.Results} {
		if len(raw) == 0 || string(raw) == "null" {
			return false
		}
	}
	return digest(p.SHA256) && p.SHA256 == made.SHA256 && p.Status != "" && len(p.Inventory) > 0 && p.Ancestors != nil &&
		(p.Derivation != nil) == (made.Base != "")
}

// same compares all of it. Every intent about a run has what the first one read.
func (p Pin) same(q Pin) bool {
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

// BasePin is what a run that stays has to know of its base, which is erased.
type BasePin struct {
	Run      string `json:"run"`
	Base     string `json:"base_run"`
	SHA256   string `json:"base_run_sha256"`
	GapExit  int    `json:"gap_exit"`
	Commands string `json:"commands_sha256"`
}

const (
	deleting    = "deleting"
	deleted     = "deleted"
	alreadyGone = "already_gone"
	nowShared   = "now_shared"
)

// Planned is a file that the researcher chose.
type Planned struct {
	Request string `json:"request_id"`
	ID      string `json:"id"`
	Place
	SHA256 string `json:"sha256"`
}

type Event struct {
	Seq     int    `json:"seq"`
	Request string `json:"request_id"`
	Item    string `json:"item"`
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

// Erasure is what is left of a run of which files were erased.
type Erasure struct {
	Run string `json:"run"`
	Pin
	Made Run `json:"made_from"`
	ledger
}

type intent struct {
	RequestID string     `json:"request_id"`
	Study     refs.Study `json:"study"`
	Seq       int        `json:"seq"`
	Plan      string     `json:"plan_sha256"`
	Items     []Item     `json:"items"`
	Runs      []Erasure  `json:"runs"`
	Bases     []BasePin  `json:"bases"`
	By        refs.Actor `json:"by"`
	At        time.Time  `json:"at"`
}

func (it *intent) folder() string { return requestDir(it.Study, it.RequestID) }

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
	RequestID string    `json:"request_id"`
	Items     []Outcome `json:"items"`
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
	if s.Hold == nil || s.Origins == nil {
		return nil, ErrUnwired
	}
	var out *Erased
	e := s.Hold(func() error {
		it, e := s.intent(requestDir(study, q.RequestID))
		if errors.Is(e, os.ErrNotExist) {
			if e = s.resume(); e == nil {
				it, e = s.decide(study, by, q)
			}
		} else if e == nil && (it.Seq != q.Seq || it.Plan != q.Plan || !slices.Equal(chosen(it), sorted(q.Items))) {
			e = refs.ErrConflict
		}
		if e == nil {
			out, e = s.carry(it)
		}
		return e
	})
	return out, e
}

// ResumeLocked carries on every erasure that was interrupted. The core calls it
// when it starts.
func (s *Store) ResumeLocked() error {
	if s.Hold == nil || s.Origins == nil {
		return ErrUnwired
	}
	return s.Hold(s.resume)
}

func (s *Store) resume() error {
	studies, e := s.studies()
	if e != nil {
		return e
	}
	for _, study := range studies {
		mark, e := s.end(study)
		if e != nil {
			return e
		}
		list, e := s.requests(study)
		if e != nil {
			return e
		}
		if len(list) < mark.Erasures {
			return fmt.Errorf("%w：删除记录", refs.ErrDamaged)
		}
		for _, dir := range list {
			it, e := s.intent(dir)
			if e == nil {
				_, e = s.carry(it)
			}
			if e != nil {
				return e
			}
		}
	}
	return nil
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
	if it.folder() != dir || !it.By.IsResearcher() || len(it.Items) == 0 || it.Runs == nil || it.Bases == nil || slices.ContainsFunc(it.Items, bad) {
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
	p, e := s.plan(study, q.Seq)
	if e != nil {
		return nil, e
	}
	if len(p.InFlight) > 0 {
		return nil, &InFlightError{p.InFlight}
	}
	if p.SHA256 != q.Plan {
		return nil, ErrStale
	}
	it := &intent{RequestID: q.RequestID, Study: study, Seq: q.Seq, Plan: q.Plan, Items: []Item{}, Runs: []Erasure{}, Bases: []BasePin{}, By: by, At: s.clock()}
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
	if e = s.save(s.Work, it.folder()+"/intent.json", it); e == nil {
		_, e = s.current(study) // counts it
	}
	return it, e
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
	if len(ids) > 0 && s.Archive == nil {
		return ErrUnwired
	}
	for _, id := range ids {
		made, e := s.run(id)
		if e != nil {
			return e
		}
		x := Erasure{Run: id, Made: made.filled(), ledger: ledger{Planned: []Planned{}, Events: []Event{}}}
		if old, e := s.erasure(id); e != nil {
			return e
		} else if old != nil {
			x.Pin = old.Pin
		} else if x.Pin, e = s.Archive.Pin(id); e != nil {
			return unknown("运行封存", e)
		}
		if !x.Pin.whole(made) || !x.Made.whole() {
			return unknown("运行封存", refs.ErrDamaged)
		}
		it.Runs = append(it.Runs, x)
	}
	for _, r := range p.Affected {
		x, e := s.run(r.Run.ID)
		if e != nil {
			return e
		}
		i := slices.Index(ids, x.Base)
		if i < 0 {
			continue
		}
		base := it.Runs[i].Pin
		it.Bases = append(it.Bases, BasePin{x.ID, x.Base, base.SHA256, base.GapExit, base.Commands})
	}
	return nil
}

// carry takes an intent to its end from wherever it was interrupted. Its result
// is kept, so that the same request never gets another one.
func (s *Store) carry(it *intent) (*Erased, error) {
	books, e := s.accounts(it)
	if e != nil {
		return nil, e
	}
	var was Erased
	if e = load(s.Work, it.folder()+"/done.json", &was); e == nil {
		if !slices.Equal(was.Items, outcomes(it, books)) || was.RequestID != it.RequestID {
			e = refs.ErrDamaged
		}
		return &was, e
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	if e = s.prepare(it, books); e != nil {
		return nil, e
	}
	var left []Item
	for _, x := range it.Items {
		b := books[runOf(x.Place)]
		state := b.state(it.RequestID, x.ID)
		if state == deleting {
			if state, e = s.interrupted(b, it, x); e != nil {
				return nil, e
			}
		}
		if state == "" || state == deleting {
			left = append(left, x)
		}
	}
	if len(left) > 0 {
		now, e := s.still(it)
		if e != nil {
			return nil, e
		}
		for _, x := range left {
			if e = s.erase(books[runOf(x.Place)], it, x, now[x.Place]); e != nil {
				return nil, e
			}
		}
	}
	out := &Erased{it.RequestID, outcomes(it, books)}
	return out, s.save(s.Work, it.folder()+"/done.json", out)
}

func outcomes(it *intent, books map[string]*account) []Outcome {
	out := []Outcome{}
	for _, x := range it.Items {
		out = append(out, Outcome{x.ID, x.Place, books[runOf(x.Place)].state(it.RequestID, x.ID)})
	}
	return out
}

// account is a ledger with the file that it is kept in.
type account struct {
	name string
	in   any // the whole file
	*ledger
}

func (a *account) state(request, item string) string {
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
	rest := &ledger{Planned: []Planned{}, Events: []Event{}}
	name := it.folder() + "/files.json"
	if e := load(s.Work, name, rest); e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	if !rest.whole("") {
		return nil, refs.ErrDamaged
	}
	out := map[string]*account{"": {name, rest, rest}}
	for _, x := range it.Runs {
		old, e := s.erasure(x.Run)
		if e != nil {
			return nil, e
		}
		if old == nil {
			old = &x
		} else if !old.Pin.same(x.Pin) {
			return nil, refs.ErrDamaged
		}
		out[x.Run] = &account{erasureName(x.Run), old, &old.ledger}
	}
	if slices.ContainsFunc(it.Items, func(x Item) bool { return out[runOf(x.Place)] == nil }) {
		return nil, refs.ErrDamaged
	}
	return out, nil
}

// prepare writes the records that everything else goes by. All of them are there
// before the first file is erased.
func (s *Store) prepare(it *intent, out map[string]*account) error {
	fresh := map[string]bool{}
	for _, x := range it.Items {
		a := out[runOf(x.Place)]
		if !slices.ContainsFunc(a.Planned, func(p Planned) bool { return p.Request == it.RequestID && p.ID == x.ID }) {
			a.Planned = append(a.Planned, Planned{it.RequestID, x.ID, x.Place, x.SHA256})
			fresh[runOf(x.Place)] = true
		}
	}
	for _, id := range slices.Sorted(maps.Keys(fresh)) {
		if e := s.save(s.Work, out[id].name, out[id].in); e != nil {
			return e
		}
	}
	for _, x := range it.Bases {
		// The first one was written while the base could still be read.
		if old, e := s.Base(x.Run); e != nil {
			return e
		} else if old == nil {
			if e = s.save(s.Work, baseName(x.Run), x); e != nil {
				return e
			}
		}
	}
	return nil
}

func (s *Store) log(a *account, it *intent, x Item, state string) error {
	a.Events = append(a.Events, Event{len(a.Events) + 1, it.RequestID, x.ID, x.Place, x.SHA256, state, s.clock()})
	return s.save(s.Work, a.name, a.in)
}

// interrupted finds out how far the erasure of a file got.
func (s *Store) interrupted(a *account, it *intent, x Item) (string, error) {
	state, _, e := s.examine(x.Place, x.SHA256)
	if e != nil {
		return "", e
	}
	switch state {
	case gone:
		return deleted, s.log(a, it, x, deleted)
	case changed:
		return changed, s.log(a, it, x, changed)
	}
	return deleting, nil
}

// still lists the files that can be erased now. The permission can have been
// restored since, and somebody else can need a file.
func (s *Store) still(it *intent) (map[Place]bool, error) {
	p, e := s.plan(it.Study, it.Seq)
	if errors.Is(e, refs.ErrNotFound) {
		return nil, nil // it was restored
	} else if e != nil {
		return nil, e
	}
	if len(p.InFlight) > 0 {
		return nil, &InFlightError{p.InFlight}
	}
	if len(p.Missing) > 0 {
		return nil, unknown(strings.Join(p.Missing, "、"), ErrUnwired)
	}
	out := map[Place]bool{}
	for _, x := range p.Items {
		out[x.Place] = x.Verdict == Erasable
	}
	return out, nil
}

func (s *Store) erase(a *account, it *intent, x Item, allowed bool) error {
	r, e := s.root(x.Place)
	if e != nil || own(x.Place) {
		return refs.ErrInvalid
	}
	state, _, e := s.examine(x.Place, x.SHA256)
	switch {
	case e != nil:
		return e
	case state == gone:
		return s.log(a, it, x, alreadyGone)
	case state == changed:
		return s.log(a, it, x, changed)
	case !allowed:
		return s.log(a, it, x, nowShared)
	}
	if e = s.log(a, it, x, deleting); e != nil {
		return e
	}
	if e = fs.Remove(r, x.Path); e != nil {
		return e
	}
	s.step("removed")
	return s.log(a, it, x, deleted)
}

func erasureName(run string) string { return "erasures/" + run + ".json" }
func baseName(run string) string    { return "erasures/refs/" + run + ".json" }

// erasure reads the record of a run, or nothing if no file of it was ever chosen.
func (s *Store) erasure(run string) (*Erasure, error) {
	if !fs.ID(run) || s.Work == nil {
		return nil, refs.ErrInvalid
	}
	var x Erasure
	e := load(s.Work, erasureName(run), &x)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if x.Run != run || x.Made.ID != run || !x.Made.whole() || !x.Pin.whole(x.Made) || !x.ledger.whole(run) {
		return nil, refs.ErrDamaged
	}
	return &x, nil
}

// whole says whether every event is there and about a file of the run.
func (l *ledger) whole(run string) bool {
	if l.Planned == nil || l.Events == nil {
		return false
	}
	for i, v := range l.Events {
		planned := slices.ContainsFunc(l.Planned, func(p Planned) bool {
			return p.Request == v.Request && p.ID == v.Item && p.Place == v.Place && p.SHA256 == v.SHA256
		})
		if v.Seq != i+1 || !planned || runOf(v.Place) != run || v.At.IsZero() {
			return false
		}
	}
	return true
}

// Erased says whether the files that a run lacks were erased by the researcher.
// It is nil for a run that lacks none, and for one that lacks a file for any
// other reason: that is plain damage.
func (s *Store) Erased(run string) (*Erasure, error) {
	x, e := s.erasure(run)
	if x == nil || e != nil {
		return nil, e
	}
	if s.Runs == nil {
		return nil, ErrUnwired
	}
	// Files that the inventory leaves out, such as the comparison, count too.
	files := append(slices.Clone(x.Inventory), baseline.Entry{Path: "run.json", SHA256: x.Pin.SHA256})
	for _, v := range x.Events {
		files = append(files, baseline.Entry{Path: inside(v.Place), SHA256: v.SHA256})
	}
	lacks := false
	for _, f := range files {
		p := Place{inRuns, run + "/" + f.Path}
		there, e := s.present(p, f.SHA256)
		if errors.Is(e, refs.ErrDamaged) {
			return nil, nil
		} else if e != nil {
			return nil, e
		}
		if !there && !x.confirmed(p, f.SHA256) {
			return nil, nil
		}
		lacks = lacks || !there
	}
	if !lacks {
		return nil, nil
	}
	return x, nil
}

// present compares only the record of the run, which has to be the one that was
// erased. Whether the other files are as they were is for the archive to say.
func (s *Store) present(p Place, sha string) (bool, error) {
	if inside(p) == "run.json" {
		state, _, e := s.examine(p, sha)
		if state == changed {
			e = refs.ErrDamaged
		}
		return state == same, e
	}
	r, e := s.root(p)
	if e != nil {
		return false, e
	}
	if _, e = lstat(r, p.Path); errors.Is(e, os.ErrNotExist) {
		return false, nil
	}
	return e == nil, e
}

func (l *ledger) confirmed(p Place, sha string) bool {
	return slices.ContainsFunc(l.Events, func(v Event) bool {
		return v.Place == p && v.SHA256 == sha && (v.State == deleted || v.State == alreadyGone)
	})
}

// Base is what a run knows of its erased base, or nil.
func (s *Store) Base(run string) (*BasePin, error) {
	if !fs.ID(run) || s.Work == nil {
		return nil, refs.ErrInvalid
	}
	var x BasePin
	e := load(s.Work, baseName(run), &x)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e == nil && x.Run != run {
		e = refs.ErrDamaged
	}
	if e != nil {
		return nil, fmt.Errorf("%w：%s", e, "基准资料")
	}
	return &x, nil
}

// wasErased says whether a file is gone because of an earlier request.
func (s *Store) wasErased(p Place) bool {
	if id := runOf(p); id != "" {
		x, e := s.erasure(id)
		return e == nil && x != nil && slices.ContainsFunc(x.Events, func(v Event) bool { return v.Place == p && v.State == deleted })
	}
	dirs, _ := fs.Studies(s.Work, "access")
	for _, dir := range dirs {
		list, _ := names(s.Work, path.Join("access", dir, "erasures"))
		for _, name := range list {
			var x ledger
			if load(s.Work, path.Join("access", dir, "erasures", name, "files.json"), &x) == nil &&
				slices.ContainsFunc(x.Events, func(v Event) bool { return v.Place == p && v.State == deleted }) {
				return true
			}
		}
	}
	return false
}
