package refs

import (
	"encoding/json"
	"errors"
	"iter"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// View reads one study while its locks are held. It is valid only inside the
// function that received it, and it also shows what a write has planned so far.
type View struct {
	Study   Study
	journal *Journal
	locks   []Lock
	beside  []Study
	planned []Stored
	past    *history // read once, by Observe or when it is first asked for
}

// Beside shows the library of another study that the operation named before it
// took its locks, or of its own.
func (v *View) Beside(s Study) (*View, error) {
	if s == v.Study {
		return v, nil
	}
	if !slices.Contains(v.beside, s) {
		return nil, errUnlocked
	}
	return &View{Study: s, journal: v.journal, locks: []Lock{Library}}, nil
}

// Published leaves out what a write has planned so far.
func (v *View) Published() *View {
	next := *v
	next.planned = nil
	return &next
}

func missing(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	return err
}

func (v *View) holds(l Lock) bool { return slices.Contains(v.locks, l) }

// readable refuses an unlocked read, which could meet half a write.
func (v *View) readable(kind, id string) (place, error) {
	p, ok := placeOf(kind)
	switch {
	case !ok:
		return p, ErrKind
	case p.lock != "" && !v.holds(p.lock):
		return p, errUnlocked
	case p.sole && id != Sole && p.shape != lines, !p.named(id):
		return p, ErrNotFound
	}
	return p, nil
}

var errUnlocked = errors.New("读取时没有持有该种类的锁")

// decided says whether the held locks guard the decisions about a kind. Without
// a kind it is about all decisions.
func (v *View) decided(kind string) bool {
	if p, ok := kinds[kind]; ok {
		return v.holds(p.lock)
	}
	return !slices.ContainsFunc(levels, func(l Lock) bool { return !v.holds(l) })
}

// Resolve checks that the stored version is the one that was referred to.
// Kinds of other packages go to Journal.External.
func (v *View) Resolve(r Ref) (Object, error) {
	if r.Study != v.Study {
		return Object{}, ErrStudy
	}
	if _, ok := placeOf(r.Kind); !ok {
		if v.journal.External == nil {
			return Object{}, ErrKind
		}
		return v.journal.External.Resolve(r)
	}
	o, err := v.Version(r.Kind, r.ID, r.Version)
	if err != nil {
		return Object{}, err
	}
	if o.Ref != r {
		return Object{}, ErrDigest
	}
	return o, nil
}

// Version reads one version, or the only one of a kind that never changes.
func (v *View) Version(kind, id string, version int) (Object, error) {
	p, err := v.readable(kind, id)
	if err != nil {
		return Object{}, err
	}
	if p.shape == lines {
		return v.line(p, kind, id, version)
	}
	for _, s := range v.planned {
		if s.Kind == kind && s.ID == id && s.Version == version {
			return s.object(v.Study), nil
		}
	}
	if version < 0 || (p.shape == versioned) != (version > 0) {
		return Object{}, ErrNotFound
	}
	b, err := read(v.journal.Root, p.file(v.Study, id, version))
	if err != nil {
		return Object{}, missing(err)
	}
	o := Object{p.ref(v.Study, kind, id, version, fs.Hash(b)), b}
	if kind == decisionKind {
		// Its change may be half done, and only its own lock would finish it.
		if d, err := ReadDecision(o); err != nil {
			return Object{}, err
		} else if !v.decided(d.Target.Kind) {
			return Object{}, errUnlocked
		}
	}
	return o, nil
}

func (v *View) line(p place, kind, id string, seq int) (Object, error) {
	if p.sole {
		n, err := strconv.Atoi(id)
		if err != nil || seq != 0 {
			return Object{}, ErrNotFound
		}
		id, seq = Sole, n
	}
	all, err := v.Lines(kind, id)
	if err != nil {
		return Object{}, err
	}
	if seq < 1 || seq > len(all) {
		return Object{}, ErrNotFound
	}
	return Object{p.ref(v.Study, kind, id, seq, fs.Hash(all[seq-1])), all[seq-1]}, nil
}

// Latest reads the newest version.
func (v *View) Latest(kind, id string) (Object, error) {
	p, err := v.readable(kind, id)
	if err != nil {
		return Object{}, err
	}
	n := 0
	if p.shape == versioned {
		if n, err = latest(v.journal.Root, p.dir(v.Study, id)); err != nil {
			return Object{}, err
		}
		for _, s := range v.planned {
			if s.Kind == kind && s.ID == id {
				n = s.Version
			}
		}
		if n == 0 {
			return Object{}, ErrNotFound
		}
	}
	return v.Version(kind, id, n)
}

// Stored returns the last version of each object of a kind that the intents of
// the study say was stored, so that a reader can tell what is missing or was
// changed. It is nil if there is no published intent to compare with, as in a
// workspace that came without them. An intent writes only to its own study, so
// those of others do not count. If some intents are damaged, it returns what the
// others say together with ErrDamaged.
// Once content can be erased on purpose, the record of that has to tell what was
// erased from what is lost. Until then all that is not there is lost.
func (v *View) Stored(kind string) (map[string]Ref, error) {
	past, err := v.history(kind)
	if past == nil || past.stored == nil {
		return nil, err
	}
	out := map[string]Ref{}
	maps.Copy(out, past.stored[kind])
	return out, err
}

// Versions returns every version of one object that the intents say was stored, in
// order. It is nil and fails in the same cases as Stored. With ErrDamaged, a version
// that is not in the list may have been stored all the same.
func (v *View) Versions(kind, id string) ([]Ref, error) {
	past, err := v.history(kind)
	if past == nil || past.stored == nil {
		return nil, err
	}
	out := []Ref{}
	for _, r := range past.all {
		if r.Kind == kind && r.ID == id {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b Ref) int { return a.Version - b.Version })
	return out, err
}

// history reads the intents once. It returns ErrDamaged together with what the
// others say if some of them are damaged.
func (v *View) history(kind string) (*history, error) {
	p, ok := placeOf(kind)
	if !ok || p.shape == lines {
		return nil, ErrKind
	}
	if p.lock != "" && !v.holds(p.lock) {
		return nil, errUnlocked
	}
	if v.past == nil {
		past, err := v.journal.history(v.Study)
		if err != nil {
			return nil, err
		}
		v.past = past
	}
	if v.past.damaged {
		return v.past, ErrDamaged
	}
	return v.past, nil
}

// IDs lists the stored objects of a kind in order.
func (v *View) IDs(kind string) ([]string, error) {
	p, ok := placeOf(kind)
	if !ok {
		return nil, ErrKind
	}
	if p.lock != "" && !v.holds(p.lock) {
		return nil, errUnlocked
	}
	if p.shape == lines {
		return nil, ErrKind // a log has lines and no objects
	}
	if kind == decisionKind && !v.decided("") {
		return nil, errUnlocked
	}
	r := v.journal.Root
	if p.owned {
		return p.members(r, v.Study)
	}
	if p.sole {
		n, err := latest(r, p.dir(v.Study, Sole))
		if n == 0 || err != nil {
			return nil, err
		}
		return []string{Sole}, nil
	}
	names, err := list(r, p.parent(v.Study))
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, name := range names {
		ok := false
		if p.group == "" && shared(p.top, name) {
			continue
		}
		if p.shape == single {
			name, ok = strings.CutSuffix(name, ".json")
		} else {
			n, err := latest(r, p.dir(v.Study, name))
			if err != nil {
				return nil, err
			}
			ok = n > 0
		}
		if ok {
			out = append(out, name)
		}
	}
	return out, nil
}

// shared says whether a folder beside the owners holds a kind of its own. A
// figure card may have the name of a group, and is no paper with such a group.
func shared(top, folder string) bool {
	for _, p := range kinds {
		if p.top == top && !p.owned && p.group == folder {
			return true
		}
	}
	return false
}

// members lists the objects of a kind in every paper.
func (p place) members(r *os.Root, s Study) ([]string, error) {
	out := []string{}
	add := func(id string) error {
		n, err := latest(r, p.dir(s, id))
		if n > 0 {
			out = append(out, id)
		}
		return err
	}
	owners, err := list(r, path.Join(p.top, s.Dir()))
	if err != nil {
		return nil, err
	}
	for _, owner := range owners {
		if shared(p.top, owner) {
			continue
		}
		names, err := list(r, path.Join(p.top, s.Dir(), owner, p.group))
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if p.shape == single {
				out = append(out, owner+"/"+strings.TrimSuffix(name, ".json"))
				continue
			}
			sent, err := list(r, path.Join(p.top, s.Dir(), owner, p.group, name, "incoming"))
			if err = errors.Join(err, add(owner+"/"+name)); err != nil {
				return nil, err
			}
			for _, x := range sent {
				if err = add(owner + "/" + name + "@" + x); err != nil {
					return nil, err
				}
			}
		}
	}
	return out, nil
}

// Lines reads the log of an object. The number of a line is its place, and a line
// that says otherwise is damage.
func (v *View) Lines(kind, id string) ([]json.RawMessage, error) {
	out, err := v.Legible(kind, id)
	if err == nil && slices.ContainsFunc(out, func(line json.RawMessage) bool { return line == nil }) {
		return nil, ErrDamaged
	}
	return out, err
}

// Legible reads a log to show it. A damaged line is nil and the others are still
// there. So is half a line at the end: whoever holds the lock has finished every
// change that was cut short, so nothing will complete it. Whoever decides something
// by a log needs all of it.
func (v *View) Legible(kind, id string) ([]json.RawMessage, error) {
	p, err := v.readable(kind, id)
	if err != nil {
		return nil, err
	}
	if p.shape != lines {
		return nil, ErrKind
	}
	if p.sole && id != Sole {
		return nil, ErrNotFound // every id would name the same file
	}
	stored, half, err := readLines(v.journal.Root, p.file(v.Study, id, 0))
	if err != nil {
		return nil, err
	}
	out := []json.RawMessage{}
	for _, line := range stored {
		out = append(out, line)
	}
	for _, s := range v.planned {
		if s.Kind == kind && s.ID == id {
			out = append(out, s.Content)
		}
	}
	for i, line := range out {
		if !p.numbered(line, i+1) {
			out[i] = nil
		}
	}
	if half {
		out = append(out, nil)
	}
	return out, nil
}

// plan checks an output against what is stored and gives it its place.
func (v *View) plan(o Output) (Stored, error) {
	p, ok := kinds[o.Kind]
	if !ok || p.shape == lines {
		return Stored{}, ErrKind
	}
	if !p.named(o.ID) || p.sole && o.ID != Sole {
		return Stored{}, ErrInvalid
	}
	if slices.ContainsFunc(v.planned, func(s Stored) bool { return s.Kind == o.Kind && s.ID == o.ID }) {
		return Stored{}, ErrInvalid
	}
	old, err := v.Latest(o.Kind, o.ID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Stored{}, err
	}
	if err == nil && (p.shape == single || old.Ref.Version != o.BaseVersion) {
		return Stored{}, &Stale{old}
	}
	if err != nil && o.BaseVersion != 0 {
		return Stored{}, ErrNotFound
	}
	r, err := o.Ref(v.Study)
	if err != nil {
		return Stored{}, err
	}
	content, err := json.Marshal(o.Content)
	if err != nil {
		return Stored{}, ErrInvalid
	}
	return Stored{p.file(v.Study, o.ID, r.Version), o.Kind, o.ID, r.Version, content, r.SHA256}, nil
}

// With is the view as it would be with more outputs. Nothing is written, so a
// preview can check an output that refers to another one.
func (v *View) With(list ...Output) (*View, error) {
	next := *v
	next.planned = slices.Clone(v.planned)
	for _, o := range list {
		s, err := next.plan(o)
		if err != nil {
			return nil, err
		}
		next.planned = append(next.planned, s)
	}
	return &next, nil
}

// Decision records what the researcher decided about an object. It never
// changes: a withdrawal or a new judgment is another decision that supersedes it.
type Decision struct {
	Kind       string          `json:"kind"`
	Target     Ref             `json:"target"`
	Value      json.RawMessage `json:"value"`
	Basis      []Ref           `json:"basis"`
	Reason     string          `json:"reason"`
	Supersedes *string         `json:"supersedes"`
	By         Actor           `json:"by"`
	At         time.Time       `json:"at"`
}

// ReadDecision refuses a decision that the core cannot have written: nobody could
// say what was decided, about what, or by whom. Its value may be null.
func ReadDecision(o Object) (Decision, error) {
	d, err := Exact[Decision](o.Content)
	if err != nil {
		return d, err
	}
	other := func(r Ref) bool { return !r.Whole() || r.Study != o.Ref.Study }
	if matters[d.Kind] == "" || other(d.Target) || d.Basis == nil || slices.ContainsFunc(d.Basis, other) ||
		d.Supersedes != nil && *d.Supersedes == "" || !d.By.researcher || d.At.IsZero() {
		return Decision{}, ErrDamaged
	}
	return d, nil
}

// Decided is a stored decision with its reference.
type Decided struct {
	Ref Ref `json:"ref"`
	Decision
}

// Last asks for the version that nothing follows.
const Last = -1

// Held compares what was read of something, or that there was nothing, with the list
// of all that a package has stored. A folder does not tell that a file of it is gone,
// is an older one, or is there without anybody having stored it.
func Held(list iter.Seq[Ref], kind, id string, version int, o Object, err error) (Object, error) {
	if err != nil && !errors.Is(err, ErrNotFound) {
		return o, err
	}
	var want Ref
	for x := range list {
		if x.Kind == kind && x.ID == id && (version == Last || x.Version == version) {
			want = x
		}
	}
	if o.Ref != want {
		return Object{}, ErrDamaged
	}
	return o, err
}

// Decisions of one matter form a chain, in which each supersedes the one before.
var matters = map[string]string{
	"claim_adopt": "claim_adopt", "suggestion_adopt": "suggestion", "suggestion_reject": "suggestion",
	"sample_n": "sample_n", "discriminant": "discriminant", "order_evidence": "order_evidence",
	"focal": "focal", "review": "review",
	"unit_domain_confirmed": "unit_domain_confirmed", "overlap_accepted": "overlap_accepted", "recruit": "recruit", "pay": "pay",
	"criterion_confirmed": "criterion_confirmed", "mechanism_interpretation": "mechanism_interpretation", "revision_adopted": "revision_adopted",
}

// Decisions lists the decisions about an object, whichever version they name.
// An empty kind and id list all of the study, which needs every lock.
func (v *View) Decisions(kind, id string) ([]Decided, error) {
	if !v.decided(kind) {
		return nil, errUnlocked
	}
	names, err := list(v.journal.Root, decisions.parent(v.Study))
	if err != nil {
		return nil, err
	}
	out := []Decided{}
	add := func(o Object) error {
		d, err := ReadDecision(o)
		if err == nil && (kind == "" || d.Target.Kind == kind && d.Target.ID == id) {
			out = append(out, Decided{o.Ref, d})
		}
		return err
	}
	for _, name := range names {
		o, err := v.Version(decisionKind, strings.TrimSuffix(name, ".json"), 0)
		if errors.Is(err, errUnlocked) {
			continue
		}
		if err == nil {
			err = add(o)
		}
		if err != nil {
			return nil, err
		}
	}
	for _, s := range v.planned {
		if s.Kind == decisionKind {
			if err = add(s.object(v.Study)); err != nil {
				return nil, err
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Decided) int { return a.At.Compare(b.At) })
	return out, nil
}

// Standing returns the decision of a matter that nothing supersedes yet. When
// one object has several matters of a kind, same picks by the stored value.
func (v *View) Standing(kind string, target Ref, same func(json.RawMessage) bool) (*Decided, error) {
	all, err := v.Decisions(target.Kind, target.ID)
	if err != nil {
		return nil, err
	}
	past := map[string]bool{}
	for _, d := range all {
		if d.Supersedes != nil {
			past[*d.Supersedes] = true
		}
	}
	for _, d := range all {
		if matters[d.Kind] == matters[kind] && !past[d.Ref.ID] && (same == nil || same(d.Value)) {
			return &d, nil
		}
	}
	return nil, nil
}
