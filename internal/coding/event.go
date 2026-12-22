package coding

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Types of events. The first four and what a rule applies change the state of an
// item under one definition.
const (
	JudgedEvent     = "judged"
	ReturnedEvent   = "returned" // back to undetermined
	LockedEvent     = "locked"
	UnlockedEvent   = "unlocked"
	AppliedEvent    = "rule_applied"
	SeenEvent       = "seen"
	ModeEvent       = "mode"
	CodeEvent       = "reason_code"
	OpenedEvent     = "opened"
	BurnedEvent     = "burned"
	ConstraintEvent = "constraint"
	ResolvedEvent   = "resolve_group"
)

// Act is one thing that happened. Prev is the number of the event that changed
// the state of the item before.
type Act struct {
	Item string          `json:"item"`
	Type string          `json:"type"`
	Prev int             `json:"prev"`
	Body json.RawMessage `json:"body"`
}

type heading struct {
	Seq       int        `json:"seq"`
	Set       *refs.Ref  `json:"set"`
	RequestID string     `json:"request_id"`
	At        time.Time  `json:"at"`
	By        refs.Actor `json:"by"`
}

// A line has one act or a batch of them. It is written as a whole or not at all.
type (
	single struct {
		heading
		Act
	}
	batch struct {
		heading
		Type   string `json:"type"`
		Events []Act  `json:"events"`
	}
)

// Event is an act with what its line says about it.
type Event struct {
	ID string `json:"id"` // <dataset>#<number of the line>, and .<place> in a batch
	heading
	Act
}

func body(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // of the types below, which always have a text
	}
	return b
}

func parse(dataset string, line []byte) ([]Event, error) {
	var kind struct{ Type string }
	if json.Unmarshal(line, &kind) != nil {
		return nil, refs.ErrDamaged
	}
	if kind.Type != "batch" {
		var x single
		err := fs.Decode(line, &x)
		return []Event{{fmt.Sprintf("%s#%d", dataset, x.Seq), x.heading, x.Act}}, err
	}
	var x batch
	if err := fs.Decode(line, &x); err != nil {
		return nil, err
	}
	out := []Event{}
	for i, a := range x.Events {
		out = append(out, Event{fmt.Sprintf("%s#%d.%d", dataset, x.Seq, i), x.heading, a})
	}
	return out, nil
}

// Key names a state: an item is judged anew under each version of a definition.
type Key struct {
	Item       string   `json:"item"`
	Definition refs.Ref `json:"definition"`
}

// Statuses of an item under a definition.
const (
	Labelled = "labelled"
	Returned = "returned"
	// Undetermined is the third one.
)

// State is what the last event about an item came to. Rule says that no
// researcher has judged it.
type State struct {
	Key
	Seq        int       `json:"seq"`
	Event      string    `json:"event"`
	Status     string    `json:"status"`
	Labels     Labels    `json:"labels"`
	Reason     string    `json:"reason"`
	ReasonCode string    `json:"reason_code"`
	Rule       *refs.Ref `json:"rule"`
	Locked     *Lock     `json:"locked"`
}

// Lock keeps the reason why nobody may change a judgment.
type Lock struct {
	Reason string     `json:"reason"`
	By     refs.Actor `json:"by"`
	Event  string     `json:"event"`
}

// judged says that the researcher has judged the item and not returned it.
func (x *State) judged() bool {
	return x != nil && x.Rule == nil && one(x.Status, Labelled, Undetermined)
}

// Log is everything that was done with a dataset, in its order.
type Log struct {
	Dataset refs.Ref `json:"dataset"`
	Events  []Event  `json:"events"`
	Last    int      `json:"last_seq"`
	// Torn are the halves of lines that were found at the end and set aside.
	Torn   []string `json:"torn"`
	states map[Key]*State
	opened map[string][]refs.Ref // the suggestions about an item that were opened
	read   map[string][]refs.Ref // the same by record
}

func folder(study refs.Study, dataset string) string {
	return path.Join("coding", study.Dir(), "datasets", dataset)
}

// Log reads the events of a dataset.
func (r *Reader) Log(dataset refs.Ref) (*Log, error) { return r.log(dataset) }

func (r *Reader) log(dataset refs.Ref) (*Log, error) {
	if dataset.Kind != "dataset" {
		return nil, refs.ErrKind
	}
	lines, err := r.Lines("coding_log", dataset.ID)
	if err != nil {
		return nil, err
	}
	if l := r.logs[dataset.ID]; l != nil && l.Last == len(lines) {
		return l, nil // the lock keeps others from adding to it
	}
	l := &Log{Dataset: dataset, Events: []Event{}, Torn: []string{}, states: map[Key]*State{},
		opened: map[string][]refs.Ref{}, read: map[string][]refs.Ref{}}
	for i, line := range lines {
		list, err := parse(dataset.ID, line)
		if err != nil {
			return nil, err
		}
		for _, e := range list {
			if e.Seq != i+1 {
				return nil, refs.ErrDamaged
			}
			if err = l.fold(e); err != nil {
				return nil, err
			}
			l.Events = append(l.Events, e)
		}
	}
	l.Last = len(lines)
	names, err := fs.Names(r.store.Journal.Root, folder(r.Study, dataset.ID)+"/torn")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	slices.Sort(names)
	l.Torn = append(l.Torn, names...)
	r.logs[dataset.ID] = l
	return l, nil
}

// eachLog reads the logs of all datasets of the study.
func (r *Reader) eachLog(each func(*Log) error) error {
	ids, err := r.IDs("dataset")
	if err != nil {
		return err
	}
	for _, id := range ids {
		o, err := r.Latest("dataset", id)
		if err != nil {
			return err
		}
		l, err := r.log(o.Ref)
		if err == nil {
			err = each(l)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// seen says whether a proposal was opened, in whichever set and at any time.
func (l *Log) seen(suggestion refs.Ref, item string) bool {
	return slices.Contains(l.opened[item], suggestion)
}

// seen lists the suggestions that were opened about each record of the study.
func (r *Reader) seen() (map[string][]refs.Ref, error) {
	out := map[string][]refs.Ref{}
	err := r.eachLog(func(l *Log) error {
		for record, list := range l.read {
			for _, x := range list {
				if !slices.Contains(out[record], x) {
					out[record] = append(out[record], x)
				}
			}
		}
		return nil
	})
	return out, err
}

// State is what an item is under a definition, or nothing.
func (l *Log) State(item string, definition refs.Ref) *State { return l.states[Key{item, definition}] }

// Bodies of the events that change a state.
type (
	Judgment struct {
		Definition         refs.Ref   `json:"definition"`
		Labels             Labels     `json:"labels"`
		Reason             string     `json:"reason"`
		UndeterminedReason string     `json:"undetermined_reason"`
		ReasonCode         string     `json:"reason_code"`
		Evidence           []Evidence `json:"evidence"`
		// Seen are the suggestions about the same record that had been read
		// before. The core takes them from the logs.
		Seen []refs.Ref `json:"seen"`
	}
	Change struct {
		Definition refs.Ref `json:"definition"`
		Reason     string   `json:"reason"`
	}
	Applied struct {
		Definition refs.Ref     `json:"definition"`
		Ruleset    refs.Ref     `json:"ruleset"`
		Claims     []LabelClaim `json:"claims"`
	}
	Seen struct {
		Suggestion refs.Ref `json:"suggestion"`
		Definition refs.Ref `json:"definition"`
		Record     string   `json:"record"`
	}
)

// Labels are all labels that apply to an item. None is an empty list, and nil
// says that the researcher could not tell.
type Labels []LabelClaim

func (l Labels) MarshalJSON() ([]byte, error) {
	if l == nil {
		return json.Marshal(Undetermined)
	}
	return json.Marshal([]LabelClaim(l))
}

func (l *Labels) UnmarshalJSON(b []byte) error {
	if string(b) == `"`+Undetermined+`"` {
		*l = nil
		return nil
	}
	list := []LabelClaim{}
	if fs.Decode(b, &list) != nil || list == nil {
		return refs.ErrInvalid
	}
	*l = list
	return nil
}

// IDs lists the labels in order.
func (l Labels) IDs() []string {
	out := []string{}
	for _, c := range l {
		out = append(out, c.Label)
	}
	slices.Sort(out)
	return out
}

// fold applies one event to the states.
func (l *Log) fold(e Event) error {
	next := State{Seq: e.Seq, Event: e.ID}
	switch e.Type {
	case JudgedEvent:
		var x Judgment
		if err := fs.Decode(e.Body, &x); err != nil {
			return err
		}
		next.Key, next.Status, next.Labels, next.Reason, next.ReasonCode = Key{e.Item, x.Definition}, Labelled, x.Labels, x.Reason, x.ReasonCode
		if x.Labels == nil {
			next.Status, next.Reason = Undetermined, x.UndeterminedReason
		}
	case AppliedEvent:
		var x Applied
		if err := fs.Decode(e.Body, &x); err != nil {
			return err
		}
		next.Key, next.Status, next.Labels, next.Rule = Key{e.Item, x.Definition}, Labelled, x.Claims, &x.Ruleset
	case ReturnedEvent, LockedEvent, UnlockedEvent:
		var x Change
		if err := fs.Decode(e.Body, &x); err != nil {
			return err
		}
		old := l.states[Key{e.Item, x.Definition}]
		if old == nil {
			return refs.ErrDamaged
		}
		if e.Type == ReturnedEvent {
			next.Key, next.Status, next.Reason = old.Key, Returned, x.Reason
			break
		}
		next = *old
		next.Seq, next.Event, next.Locked = e.Seq, e.ID, nil
		if e.Type == LockedEvent {
			next.Locked = &Lock{x.Reason, e.By, e.ID}
		}
	case SeenEvent:
		var x Seen
		if err := fs.Decode(e.Body, &x); err != nil {
			return err
		}
		l.opened[e.Item] = append(l.opened[e.Item], x.Suggestion)
		l.read[x.Record] = append(l.read[x.Record], x.Suggestion)
		return nil
	default:
		return nil
	}
	if old := l.states[next.Key]; old != nil && old.Seq != e.Prev || old == nil && e.Prev != 0 {
		return refs.ErrDamaged
	}
	l.states[next.Key] = &next
	return nil
}

// append adds one line to the log of a dataset.
func (r *Reader) append(tx *refs.Tx, dataset refs.Ref, set *refs.Ref, acts ...Act) error {
	if err := r.untear(dataset); err != nil {
		return err
	}
	l, err := r.log(dataset)
	if err != nil {
		return err
	}
	at := tx.At()
	if n := len(l.Events); n > 0 && l.Events[n-1].At.After(at) {
		at = l.Events[n-1].At // the clock of the machine was set back
	}
	_, err = tx.Append("coding_log", dataset.ID, func(seq int) any {
		h := heading{seq, set, r.request, at, tx.By()}
		if len(acts) == 1 {
			return single{h, acts[0]}
		}
		return batch{h, "batch", acts}
	})
	return err
}

// untear sets aside what follows the last complete line. The journal completes
// its own lines before anybody gets the lock, so this is nobody's judgment.
func (r *Reader) untear(dataset refs.Ref) error {
	root, dir := r.store.Journal.Root, folder(r.Study, dataset.ID)
	f, err := root.OpenFile(dir+"/events.jsonl", os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	last := []byte{'\n'}
	if _, err = f.ReadAt(last, max(0, info.Size()-1)); err != nil && err != io.EOF || last[0] == '\n' {
		return err
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	end := bytes.LastIndexByte(b, '\n') + 1
	if err = root.MkdirAll(dir+"/torn", 0700); err != nil {
		return err
	}
	name := fmt.Sprintf("%s/torn/%d-%s", dir, end, fs.Hash(b[end:])[:16])
	if err = root.WriteFile(name, b[end:], 0600); err != nil {
		return err
	}
	if err = errors.Join(syncFile(root, name), fs.Sync(root, dir+"/torn"), fs.Sync(root, dir)); err != nil {
		return err
	}
	return errors.Join(f.Truncate(int64(end)), f.Sync())
}

func syncFile(root *os.Root, name string) error {
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

var _ refs.Resolver = (*Store)(nil)

// Resolve finds a judgment_event for the External of the journal. The digest is
// that of the whole line, which never changes and is only there once its write
// was decided, so it needs no lock and takes none.
func (s *Store) Resolve(ref refs.Ref) (refs.Object, error) {
	if ref.Kind != "judgment_event" {
		return refs.Object{}, refs.ErrKind
	}
	dataset, place, _ := strings.Cut(ref.ID, "#")
	number, _, _ := strings.Cut(place, ".")
	seq, _ := strconv.Atoi(number)
	if !fs.ID(dataset) || !fs.ID(ref.Study.ID) || ref.Version != 0 {
		return refs.Object{}, refs.ErrNotFound
	}
	b, err := s.Journal.Root.ReadFile(folder(ref.Study, dataset) + "/events.jsonl")
	if errors.Is(err, os.ErrNotExist) {
		return refs.Object{}, refs.ErrNotFound
	}
	if err != nil {
		return refs.Object{}, err
	}
	lines := bytes.Split(b, []byte{'\n'}) // the last one is empty or torn
	if seq < 1 || seq >= len(lines) {
		return refs.Object{}, refs.ErrNotFound
	}
	list, err := parse(dataset, lines[seq-1])
	if err != nil {
		return refs.Object{}, err
	}
	if !slices.ContainsFunc(list, func(e Event) bool { return e.ID == ref.ID }) {
		return refs.Object{}, refs.ErrNotFound
	}
	if fs.Hash(lines[seq-1]) != ref.SHA256 {
		return refs.Object{}, refs.ErrDigest
	}
	return refs.Object{Ref: ref, Content: lines[seq-1]}, nil
}

// Event names an event of a log so that others can refer to it.
func (r *Reader) Event(id string) (refs.Ref, error) {
	dataset, place, _ := strings.Cut(id, "#")
	number, _, _ := strings.Cut(place, ".")
	seq, _ := strconv.Atoi(number)
	lines, err := r.Lines("coding_log", dataset)
	if err != nil {
		return refs.Ref{}, err
	}
	if seq < 1 || seq > len(lines) {
		return refs.Ref{}, refs.ErrNotFound
	}
	return refs.Ref{Study: r.Study, Kind: "judgment_event", ID: id, SHA256: fs.Hash(lines[seq-1])}, nil
}

// events reads what a reference to an event names, with its dataset.
func (r *Reader) events(ref refs.Ref) (*Frame, []Event, error) {
	if ref.Study != r.Study {
		return nil, nil, refs.ErrStudy
	}
	o, err := r.store.Resolve(ref)
	if err != nil {
		return nil, nil, err
	}
	id, _, _ := strings.Cut(ref.ID, "#")
	dataset, err := r.Version("dataset", id, 0)
	if err != nil {
		return nil, nil, err
	}
	f, err := r.Frame(dataset.Ref)
	if err != nil {
		return nil, nil, err
	}
	list, err := parse(id, o.Content)
	return f, slices.DeleteFunc(list, func(e Event) bool { return e.ID != ref.ID }), err
}
