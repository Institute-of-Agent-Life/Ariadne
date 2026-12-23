package verify

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Log is a log of another package that says who saw what. Its lines are only
// ever added.
type Log interface {
	// Name is the path of the log in the workspace. It never changes.
	Name(refs.Study) string
	// Read gives every whole line, from the first on. It has to fail when it
	// cannot, since a line that is left out would pass for something nobody saw.
	Read(refs.Study) ([]Record, error)
}

// Record is one line. Seq is the number that the log gives it, or zero in a log
// without numbers. View is nil when the line shows nothing to anybody.
type Record struct {
	Seq     int
	SHA256  string
	At      time.Time
	Trusted bool
	View    *View
}

// View says who saw what. The identity is that of the person or seat, whatever
// name, window or channel it used.
type View struct {
	Identity string     `json:"identity"`
	What     string     `json:"what"`
	Via      string     `json:"via"`
	SeenAt   *time.Time `json:"seen_at"`
	Content  Content    `json:"content"`
}

// Named is a comparison as a result shows it.
type Named struct {
	Outcome string `json:"outcome"`
	Term    string `json:"term"`
}

// Slot is one use of the data by one version of a protocol.
type Slot struct {
	Protocol string `json:"protocol"`
	Version  int    `json:"version"`
	Slot     string `json:"slot"`
}

type Judged struct {
	Round refs.Ref `json:"round"`
	Seat  string   `json:"seat"`
}

// Content is what a view showed. The units are those of a snapshot, or the keys
// that are listed.
type Content struct {
	Everything  bool      `json:"everything"` // all variables of the units
	Outcomes    []string  `json:"outcomes"`   // also those that a direction was derived from
	Comparisons []Named   `json:"comparisons"`
	Snapshot    *refs.Ref `json:"snapshot"`
	Source      *refs.Ref `json:"source"`
	Domain      *refs.Ref `json:"domain"`
	Keys        []string  `json:"keys"`
	Complete    bool      `json:"complete"` // no other units were seen
	Use         string    `json:"use"`
	Runs        []string  `json:"runs"`
	Judgments   []Judged  `json:"judgments"`
	// Status is a use of which only the end was seen, and no estimate.
	Status *Slot `json:"status"`
	// Unknown says that nobody can tell what was shown.
	Unknown bool `json:"unknown"`
}

// Exposure is one view on record. Event names the line that it comes from. It
// is never changed or taken away. A later one can only add to it.
type Exposure struct {
	Seq int `json:"seq"`
	View
	Event   string      `json:"event"`
	Moment              // when it was recorded
	NotedBy *refs.Actor `json:"noted_by"`
	Note    string      `json:"note"`
}

// Order is the one sequence of a study in which views and standards stand. A
// line about a log says how far it was read.
type Order struct {
	Seq      int    `json:"seq"`
	Op       string `json:"op"`
	Protocol string `json:"protocol,omitempty"`
	Version  int    `json:"version,omitempty"`
	Exposure int    `json:"exposure,omitempty"`
	Log      string `json:"log,omitempty"`
	Lines    int    `json:"lines,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
	Moment
}

const (
	seenOp = "exposure"
	readOp = "read"
)

// history is all that is known of who saw what. Lines are those of the order
// that are not on record yet, with their exposures.
type history struct {
	exposures []Exposure
	order     []Order
	lines     []Order
	gaps      []string
}

func (o *op) history() (*history, error) {
	if o.past != nil {
		return o.past, nil
	}
	h := &history{}
	if err := entries(o, "exposure", &h.exposures); err != nil {
		return nil, err
	}
	if err := entries(o, "order", &h.order); err != nil {
		return nil, err
	}
	marks := map[string]Order{}
	for _, x := range h.order {
		if x.Op == readOp {
			marks[x.Log] = x
		}
	}
	if len(o.store.Logs) == 0 {
		h.gaps = append(h.gaps, "not_wired")
	}
	for _, l := range o.store.Logs {
		name := l.Name(o.Study)
		list, err := l.Read(o.Study)
		mark := marks[name]
		delete(marks, name)
		if err != nil || !numbered(list) || len(list) < mark.Lines || chain(list[:mark.Lines]) != mark.SHA256 && mark.Lines > 0 {
			h.gaps = append(h.gaps, name)
			continue
		}
		for i, r := range list[mark.Lines:] {
			if r.View == nil {
				continue
			}
			event := fmt.Sprintf("%s#%d", name, r.Seq)
			if r.Seq == 0 {
				event = fmt.Sprintf("%s#%d@%s", name, mark.Lines+i+1, r.SHA256)
			}
			h.add(Exposure{View: *r.View, Event: event, Moment: Moment{r.At.UTC(), r.At.UTC(), r.Trusted}}, o.now)
		}
		if len(list) > mark.Lines {
			h.next(Order{Op: readOp, Log: name, Lines: len(list), SHA256: chain(list), Moment: o.now})
		}
	}
	// A log that was read before and that nobody gives any more.
	for name := range marks {
		h.gaps = append(h.gaps, name)
	}
	slices.Sort(h.gaps)
	o.past = h
	return h, nil
}

func entries[T any](o *op, kind string, out *[]T) error {
	list, err := o.Lines(kind, refs.Sole)
	if err != nil {
		return err
	}
	for _, line := range list {
		x, err := refs.Read[T](refs.Object{Content: line})
		if err != nil {
			return err
		}
		*out = append(*out, x)
	}
	return nil
}

func (h *history) next(x Order) {
	x.Seq = len(h.order) + 1
	h.order, h.lines = append(h.order, x), append(h.lines, x)
}

// add gives an exposure its number and its place in the order.
func (h *history) add(e Exposure, now Moment) {
	e.Seq = len(h.exposures) + 1
	if e.Event == "" {
		e.Event = fmt.Sprintf("exposures.jsonl#%d", e.Seq)
	}
	h.exposures = append(h.exposures, e)
	h.next(Order{Op: seenOp, Exposure: e.Seq, Moment: now})
}

// numbered reports whether a log either numbers all its lines or none.
func numbered(list []Record) bool {
	for i, r := range list {
		if r.Seq != 0 && r.Seq != i+1 || (r.Seq == 0) != (list[0].Seq == 0) {
			return false
		}
	}
	return true
}

func chain(list []Record) string {
	all := []string{}
	for _, r := range list {
		all = append(all, r.SHA256)
	}
	return fs.Hash([]byte(strings.Join(all, "\n")))
}

// sync puts on record what the logs have shown since the last time.
func (o *op) sync() error {
	h, err := o.history()
	if err != nil {
		return err
	}
	lines := h.lines
	h.lines = nil
	for _, x := range lines {
		if x.Op == seenOp {
			if _, err = o.tx.Append("exposure", refs.Sole, func(int) any { return h.exposures[x.Exposure-1] }); err != nil {
				return err
			}
		}
		if _, err = o.tx.Append("order", refs.Sole, func(int) any { return x }); err != nil {
			return err
		}
	}
	return nil
}

// expose records a view that this package gives.
func (o *op) expose(e Exposure) error {
	h, err := o.history()
	if err != nil {
		return err
	}
	e.Moment = o.now
	h.add(e, o.now)
	return o.sync()
}

func (o *op) ordered(what, id string, version int) error {
	h, err := o.history()
	if err != nil {
		return err
	}
	h.next(Order{Op: what, Protocol: id, Version: version, Moment: o.now})
	return o.sync()
}

type NoteRequest struct {
	RequestID string `json:"request_id"`
	// Identity is who saw it. Without one it is the researcher.
	Identity string     `json:"identity"`
	What     string     `json:"what"`
	Content  Content    `json:"content"`
	SeenAt   *time.Time `json:"seen_at"`
	Note     string     `json:"note"`
}

// Note records what somebody saw outside of the workspace. It counts like
// anything else that was seen, and cannot be taken back.
func (s *Store) Note(study refs.Study, by refs.Actor, q NoteRequest) (int, error) {
	r, err := s.write(study, by, q.RequestID, "note", q, func(o *op) error {
		c := q.Content
		if blank(q.What) || blank(q.Note) || q.SeenAt != nil && q.SeenAt.After(o.now.At) {
			return invalid("what, note, seen_at")
		}
		for _, r := range []*refs.Ref{c.Snapshot, c.Source, c.Domain} {
			if r == nil {
				continue
			}
			if _, err := o.Resolve(*r); err != nil {
				return err
			}
		}
		who := q.Identity
		if blank(who) {
			who = identity(by)
		}
		// Whoever says nothing about the content has seen something all the same.
		c.Unknown = c.Unknown || !c.tells() && len(c.Runs) == 0 && len(c.Judgments) == 0
		c.Status = nil
		return o.expose(Exposure{View: View{who, q.What, "note", q.SeenAt, c}, NotedBy: &by, Note: q.Note})
	})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, x := range r.Outputs {
		if e, err := refs.Read[Exposure](x); x.Ref.Kind == "exposure" && err == nil {
			n = e.Seq
		}
	}
	return n, nil
}

// tells reports whether a view showed anything about an outcome.
func (c Content) tells() bool {
	return c.Everything || len(c.Outcomes) > 0 || len(c.Comparisons) > 0
}

// about reports whether a view showed the outcome of a comparison, its term, or
// something that was derived from them.
func (c Content) about(x design.Comparison) bool {
	return c.Everything || slices.Contains(c.Outcomes, x.Outcome) ||
		slices.ContainsFunc(c.Comparisons, func(n Named) bool { return n.Outcome == x.Outcome || n.Term == x.Contrast.Term })
}

func (c Content) shows(x design.Comparison) bool {
	return slices.Contains(c.Comparisons, Named{x.Outcome, x.Contrast.Term})
}

// batch gives the units of a view. Those of a snapshot are in its index.
func (o *op) batch(e Exposure) (design.Batch, error) {
	c := e.Content
	b := design.Batch{Domain: c.Domain, Keys: c.Keys, Complete: c.Complete && !c.Unknown, Use: c.Use}
	if b.Use == "" {
		b.Use = "explore"
	}
	if c.Source != nil {
		b.Source = *c.Source
	} else {
		sha, err := refs.Digest(e)
		if err != nil {
			return b, err
		}
		b.Source = refs.Ref{Study: o.Study, Kind: "exposure", ID: fmt.Sprint(e.Seq), SHA256: sha}
	}
	if c.Snapshot == nil {
		return b, nil
	}
	i, x, err := o.index(*c.Snapshot)
	b.Source, b.Domain, b.Complete = x.Source, x.Domain, false
	if i != nil {
		b.Keys, b.Complete = i.Keys, i.Complete
	}
	return b, err
}

// Seen lists the units that somebody has seen an outcome of, for the pilots and
// the pages of a design. What cannot be read makes the list incomplete, which
// keeps a sample from being called new.
func (s *Store) Seen(study refs.Study) ([]design.Batch, error) {
	out := []design.Batch{}
	err := s.read(study, func(o *op) error {
		h, err := o.history()
		if err != nil {
			return err
		}
		for _, e := range h.exposures {
			if !e.Content.tells() && !e.Content.Unknown {
				continue
			}
			b, err := o.batch(e)
			if err != nil {
				return err
			}
			out = append(out, b)
		}
		for i := range h.gaps {
			out = append(out, design.Batch{Source: refs.Ref{Study: study, Kind: "exposure", ID: fmt.Sprintf("gap-%d", i+1)}, Use: "explore"})
		}
		return nil
	})
	return out, err
}
