package verify

import (
	"errors"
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

// View says who saw what.
type View struct {
	Identity Identity   `json:"identity"`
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
	// Status is the use whose end was seen. Without anything else no estimate was.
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
	Shown   *Shown      `json:"shown"`
	line    string      // the digest of the line that it comes from
}

// Shown is what the core let somebody see, and only the core writes it. It is all
// that opens anything for them later: to have seen something elsewhere counts
// against a protocol, and gives no right to it.
type Shown struct {
	Status       *Status `json:"status"`
	ReportSHA256 string  `json:"report_sha256"`
}

// when gives the time to go by for a view, which is the earlier one of when it
// was seen and when that came on record. Sure is false when nobody can rely on
// it: the clock was in doubt, or somebody noted a view without saying when.
func (e Exposure) when() (at time.Time, sure bool) {
	at = e.At
	if e.SeenAt != nil && e.SeenAt.Before(at) {
		at = *e.SeenAt
	}
	return at, e.Trusted && (e.NotedBy == nil || e.SeenAt != nil)
}

// Order is the one sequence of a study in which views and what the researcher did
// stand. A line about a log says how far it was read. One about a view or about
// an event of a protocol has its number and its digest, so that neither this log
// nor the other one can lose a line unnoticed. One about a revision or a decision
// names what was stored.
type Order struct {
	Seq      int    `json:"seq"`
	Op       string `json:"op"`
	Protocol string `json:"protocol,omitempty"`
	Version  int    `json:"version,omitempty"`
	Exposure int    `json:"exposure,omitempty"`
	Log      string `json:"log,omitempty"`
	Lines    int    `json:"lines,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
	// Stored is the revision or the decision. A decision has its matter, and the id of
	// the one that it takes the place of.
	Stored     *refs.Ref `json:"stored,omitempty"`
	Matter     *matter   `json:"matter,omitempty"`
	Supersedes *string   `json:"supersedes,omitempty"`
	Moment
}

const (
	seenOp   = "exposure"
	readOp   = "read"
	reviseOp = "revise"
	decideOp = "decide"
)

// history is all that is known of who saw what. Lines are those of the order
// that are not on record yet, with their exposures.
type history struct {
	exposures []Exposure
	reached   [][]Exposure // what each of them showed
	order     []Order
	lines     []Order
	gaps      []string
}

func (o *op) history() (*history, error) {
	if o.past != nil {
		return o.past, nil
	}
	names := []string{}
	for _, l := range o.store.Logs {
		name := l.Name(o.Study)
		if slices.Contains(names, name) {
			return nil, invalid("logs." + name) // only one of them would ever be on record
		}
		names = append(names, name)
	}
	h := &history{}
	seen, err := entries(o, "exposure", refs.Sole, &h.exposures)
	if err != nil {
		return nil, err
	}
	if _, err = entries(o, "order", refs.Sole, &h.order); err != nil {
		return nil, err
	}
	marks, n := map[string]Order{}, 0
	for _, x := range h.order {
		switch x.Op {
		case readOp:
			marks[x.Log] = x
		case seenOp:
			if n++; x.Exposure != n || n > len(seen) || seen[n-1] != x.SHA256 {
				return nil, refs.ErrDamaged
			}
		case reviseOp, decideOp:
			if x.Stored == nil || (x.Matter == nil) != (x.Op == reviseOp) {
				return nil, refs.ErrDamaged
			}
		default:
			if x.Protocol == "" {
				return nil, refs.ErrDamaged // it was one of the others
			}
		}
	}
	if n != len(seen) {
		return nil, refs.ErrDamaged
	}
	last := map[string]int{}
	for _, x := range h.order {
		last[x.Protocol] = max(last[x.Protocol], x.Version)
	}
	delete(last, "")
	for id, version := range last {
		if _, err = o.Version("protocol", id, version); err != nil {
			return nil, errors.Join(refs.ErrDamaged, err)
		}
	}
	if len(o.store.Logs) == 0 {
		h.gaps = append(h.gaps, "not_wired")
	}
	for n, l := range o.store.Logs {
		name := names[n]
		list, err := l.Read(o.Study)
		mark, before := marks[name]
		delete(marks, name)
		if err != nil || !numbered(list) || len(list) < mark.Lines || before && chain(list[:mark.Lines]) != mark.SHA256 {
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
		// An empty log is on record too, or nobody would miss it later.
		if len(list) > mark.Lines || !before {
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

// entries reads a log with the digest of each of its lines.
func entries[T any](o *op, kind, id string, out *[]T) (digests []string, err error) {
	list, err := o.Lines(kind, id)
	if err != nil {
		return nil, err
	}
	for _, line := range list {
		x, err := refs.Read[T](refs.Object{Content: line})
		if err != nil {
			return nil, err
		}
		*out, digests = append(*out, x), append(digests, fs.Hash(line))
	}
	return digests, nil
}

func (h *history) next(x Order) {
	x.Seq = len(h.order) + 1
	h.order, h.lines = append(h.order, x), append(h.lines, x)
}

// news names what is not on record yet, without the places that it would get.
func (h *history) news() []string {
	out := []string{}
	for _, x := range h.lines {
		if x.Op == seenOp {
			out = append(out, h.exposures[x.Exposure-1].Event)
		} else {
			out = append(out, fmt.Sprintf("%s %d %s", x.Log, x.Lines, x.SHA256))
		}
	}
	return out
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
			e := h.exposures[x.Exposure-1]
			if x.SHA256, err = refs.Digest(e); err != nil {
				return err
			}
			if _, err = o.tx.Append("exposure", refs.Sole, func(int) any { return e }); err != nil {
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

type NoteRequest struct {
	RequestID string `json:"request_id"`
	// Identity is who saw it. Without one it is the researcher.
	Identity Identity   `json:"identity"`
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
		if err := o.resolves(c.links()); err != nil {
			return err
		}
		who := q.Identity
		if who == (Identity{}) {
			who = IdentityOf(by)
		}
		// Whoever says nothing about the content has seen something all the same.
		c.Unknown = c.Unknown || !c.tells() && len(c.Runs) == 0 && len(c.Judgments) == 0
		return o.expose(Exposure{View: View{who, q.What, "note", q.SeenAt, c}, NotedBy: &by, Note: q.Note})
	})
	if err != nil {
		return 0, err
	}
	e, err := exposed(r)
	if err != nil {
		return 0, err
	}
	return e.Seq, nil
}

// exposed finds the view that a request recorded. What the logs had to add comes
// before it.
func exposed(r refs.Result) (out Exposure, err error) {
	err = refs.ErrDamaged
	for _, x := range r.Outputs {
		if x.Ref.Kind == "exposure" {
			if out, err = refs.Read[Exposure](x); err != nil {
				return Exposure{}, err
			}
		}
	}
	return out, err
}

// links are the references that decide which units a view was about.
func (c Content) links() []link {
	out := []link{{c.Snapshot, "snapshot", "content.snapshot"}, {c.Domain, "unit_domain", "content.domain"}}
	if c.Source != nil {
		out = append(out, link{c.Source, c.Source.Kind, "content.source"})
	}
	for i := range c.Judgments {
		out = append(out, link{&c.Judgments[i].Round, "round", "content.judgments"})
	}
	return out
}

// dead reports whether an error says that a reference leads nowhere, and not that
// it could not be followed now.
func dead(err error) bool {
	return slices.ContainsFunc([]error{refs.ErrNotFound, refs.ErrDigest, refs.ErrKind, refs.ErrStudy, refs.ErrInvalid}, func(e error) bool { return errors.Is(err, e) })
}

// gone is for what was there when it was stored: where that leads nowhere now, it is
// damage.
func gone(err error) error {
	if dead(err) {
		return errors.Join(refs.ErrDamaged, err)
	}
	return err
}

// told finds the use whose run has this name, once the core has shown what that run
// gave. Until then nobody knows the name: the ledger has it from the receipt, so to
// know it would tell that there is one, and since when.
func (o *op) told(run string) (*Use, error) {
	u, err := o.find(func(u Use) bool { return u.Run != "" && u.Run == run })
	if err != nil || u == nil {
		return nil, err
	}
	x, err := o.state(u.Protocol, u.Version)
	if err != nil {
		return nil, err
	}
	h, err := o.history()
	if err != nil {
		return nil, err
	}
	if x.reveal == nil && !slices.ContainsFunc(h.exposures, func(e Exposure) bool {
		return e.Shown != nil && slices.Contains(e.Content.Runs, run) // a status names none
	}) {
		return nil, nil
	}
	return u, nil
}

// reach gives all that a view showed. A run that it names stands for the data and
// the comparisons that this run really used, once that was shown. Where it cannot be
// told, nobody can say what was seen.
func (o *op) reach(e Exposure) ([]Exposure, error) {
	sha, err := refs.Digest(e)
	if err != nil {
		return nil, err
	}
	e.line = sha
	own, out := e, []Exposure{}
	own.Content.Runs = nil
	for _, run := range e.Content.Runs {
		u, err := o.told(run)
		if err != nil {
			return nil, err
		}
		if u == nil {
			own.Content.Unknown = own.Content.Unknown || !own.Content.tells()
			continue
		}
		x := e
		if x.Content, err = o.shownBy(*u); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	// A log of another package may name what is not there. Its line is on record
	// all the same.
	err = o.resolves([]link{{own.Content.Snapshot, "snapshot", ""}, {own.Content.Domain, "unit_domain", ""}})
	if dead(err) {
		own.Content.Snapshot, own.Content.Domain, own.Content.Unknown, err = nil, nil, true, nil
	}
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(out, func(x Exposure) bool { return same(x.Content, own.Content) }) {
		return out, nil
	}
	return append(out, own), nil
}

// shownBy is what the report of a use shows: each of its comparisons on the units
// that it used, which are those of its protocol as long as nobody knows better.
func (o *op) shownBy(u Use) (Content, error) {
	c := Content{Use: "confirm", Status: &Slot{u.Protocol, u.Version, u.Slot}}
	p, _, err := o.protocol(u.Protocol, u.Version)
	if err != nil {
		return Content{}, err
	}
	p = p.with(u.Arm, u.Used)
	a := p.arm(u.Arm)
	if a == nil {
		return Content{}, refs.ErrDamaged
	}
	x, err := o.analysis(*a.Analysis)
	if err == nil {
		_, err = o.snapshot(*p.Data.Snapshot)
	}
	if dead(err) {
		c.Unknown = true
		return c, nil
	}
	if err != nil {
		return Content{}, err
	}
	c.Snapshot, c.Comparisons = p.Data.Snapshot, []Named{{x.Primary.Outcome, x.Primary.Contrast.Term}}
	for _, k := range x.Comparisons {
		c.Comparisons = append(c.Comparisons, Named{k.Outcome, k.Contrast.Term})
	}
	return c, nil
}

// with is a protocol as it would be with what a run really used for one arm.
func (p Protocol) with(arm string, used *Inputs) Protocol {
	if used == nil {
		return p
	}
	p.Arms = slices.Clone(p.Arms)
	if a := p.arm(arm); a != nil {
		a.Analysis = &used.Analysis
	}
	p.Data.Snapshot = &used.Snapshot
	return p
}

func (p Protocol) inputs(a Arm) Inputs { return Inputs{*a.Analysis, *p.Data.Snapshot} }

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

// batch gives the units of a view. Those of a snapshot are in its index, and a
// result shows none of them by name.
func (o *op) batch(e Exposure) (design.Batch, error) {
	c := e.Content
	b := design.Batch{Domain: c.Domain, Keys: c.Keys, Complete: c.Complete && !c.Unknown, Use: c.Use, Unnamed: c.Snapshot != nil && !c.Everything}
	if b.Use == "" {
		b.Use = "explore"
	}
	// A view without a source goes by its own line, so that the researcher can
	// decide about it. What a run is known to have used changes nothing about that.
	b.Source = refs.Ref{Study: o.Study, Kind: "exposure", ID: fmt.Sprint(e.Seq), SHA256: e.line}
	if c.Source != nil {
		b.Source = *c.Source
	}
	if c.Snapshot == nil {
		return b, nil
	}
	i, x, err := o.index(*c.Snapshot)
	if err != nil {
		return design.Batch{}, err
	}
	b.Source, b.Domain, b.Complete = x.Source, x.Domain, false
	if i != nil {
		b.Keys, b.Complete = i.Keys, i.Complete
	}
	return b, nil
}

// Seen lists the units that somebody has seen an outcome of, for the pilots and
// the pages of a design. What cannot be read makes the list incomplete, which
// keeps a sample from being called new.
func (s *Store) Seen(study refs.Study) ([]design.Batch, error) {
	return answer(s, study, func(o *op) ([]design.Batch, error) {
		out := []design.Batch{}
		h, err := o.history()
		if err != nil {
			return nil, err
		}
		list, err := o.views(nil)
		if err != nil {
			return nil, err
		}
		for _, e := range list {
			if !e.Content.tells() && !e.Content.Unknown {
				continue
			}
			b, err := o.batch(e)
			if err != nil {
				return nil, err
			}
			out = append(out, b)
		}
		for i := range h.gaps {
			out = append(out, design.Batch{Source: refs.Ref{Study: study, Kind: "exposure", ID: fmt.Sprintf("gap-%d", i+1)}, Use: "explore"})
		}
		return out, nil
	})
}
