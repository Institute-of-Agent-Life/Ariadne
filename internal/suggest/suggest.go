// Package suggest keeps what assistants propose apart from what a study rests
// on. A proposal changes nothing by itself. The researcher sees exactly what
// adopting it would write, and only that is written.
package suggest

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var (
	ErrNotSupported = errors.New("目前不能采纳这种候选")
	ErrAssistant    = errors.New("候选只能由助手提交")
)

// Tools names the kinds of suggestion that each tool of an assistant may make.
var Tools = map[string][]string{
	"extract_claims":      {"claim"},
	"find_counterexample": {"claim"},
	"suggest_model":       {"model", "experiment"},
	"suggest_direction":   {"direction", "alternative_wording"},
}

// Check is what the core found when a suggestion arrived. The words of the
// assistant about its own work are not one.
type Check struct {
	Item string `json:"item"`
	Code string `json:"code"`
}

// Suggestion never changes. Decisions about it are stored beside it.
type Suggestion struct {
	Kind       string          `json:"kind"`
	Content    json.RawMessage `json:"content"`
	Job        string          `json:"job"`
	ProposedBy refs.Actor      `json:"proposed_by"`
	Checks     []Check         `json:"checks"`
}

// Content is a suggestion on its way to becoming formal objects, which all name
// where they come from.
type Content struct {
	library.Origin
	Body json.RawMessage
}

// Selection is the part of a suggestion that the researcher adopts.
type Selection struct {
	Claims []int    `json:"claims"`
	Ops    []int    `json:"ops"`
	Fields []string `json:"fields"`
}

// Adopter turns one kind of suggestion into the objects that adopting it would
// write. It writes nothing. Two calls on the same state give the same bytes, so
// an output holds no time and no decision. The resolver is a *refs.View with
// both locks of the study.
type Adopter interface {
	Kind() string
	Preview(r refs.Resolver, c Content, target *refs.Ref, s Selection) ([]refs.Output, error)
}

// Checker is an adopter that can also judge a suggestion when it arrives.
type Checker interface {
	Check(v *refs.View, body json.RawMessage) ([]Check, error)
}

// Explainer is an adopter that has more to show than its outputs. What it says
// is part of the digest that the researcher confirms.
type Explainer interface {
	Explain(r refs.Resolver, c Content, target *refs.Ref, s Selection) (Details, error)
}

type Omitted struct {
	Item   string `json:"item"`
	Reason string `json:"reason"`
}

type Details struct {
	Omitted []Omitted         `json:"omitted"`
	Ops     []json.RawMessage `json:"ops"`
	// Impact is what changing an existing model touches.
	Impact json.RawMessage `json:"impact"`
}

type Store struct {
	Journal *refs.Journal
	// Library gives the state of what an output rests on.
	Library  *library.Store
	Adopters map[string]Adopter
	// Aliases maps other names of a construct to its id.
	Aliases func(*refs.View) (map[string]string, error)
}

// New registers the adopters of the library. The package that keeps the models
// adds its own.
func New(l *library.Store, more ...Adopter) *Store {
	s := &Store{Journal: l.Journal, Library: l, Adopters: map[string]Adopter{}}
	for _, a := range append([]Adopter{Claims{l}, Directions{l}, Wordings{}}, more...) {
		s.Adopters[a.Kind()] = a
	}
	return s
}

var locks = []refs.Lock{refs.Library, refs.Models}

// set are the members that only the core writes, whatever an assistant says.
var set = []string{"decision", "decided_by", "proposed_by", "origin", "supersedes", "status", "check", "checks", "table_check",
	"pass", "sufficient", "set_at", "set_seq", "seen", "timing", "favors"}

// reserved also covers members that an assistant may have, but not fill in.
func reserved(kind string) func(string, any) bool {
	return func(name string, value any) bool {
		switch name {
		case "discriminant", "order_evidence", "state", "verdict":
			return value == "pass" || value == "fail" || value == "sufficient" || value == "insufficient"
		case "n":
			return kind == "experiment" && value != nil
		case "kind":
			return value == "research_decision" || value == "decision" // of a reference
		case "corrected":
			return value != nil
		case "column_confirmed":
			return value != false
		}
		return slices.Contains(set, name)
	}
}

type Submission struct {
	RequestID string          `json:"request_id"`
	Tool      string          `json:"tool"`
	Kind      string          `json:"kind"`
	Content   json.RawMessage `json:"content"`
}

// Submit stores what an assistant proposes, with what the core finds in it.
func (s *Store) Submit(study refs.Study, by refs.Actor, q Submission) (refs.Object, error) {
	if by.IsResearcher() {
		return refs.Object{}, ErrAssistant
	}
	if !slices.Contains(Tools[q.Tool], q.Kind) {
		return refs.Object{}, ErrNotSupported
	}
	if err := refs.Reserved(q.Content, reserved(q.Kind)); err != nil {
		return refs.Object{}, err
	}
	job, _ := by.Seat()
	r, err := s.Journal.Write(refs.Request{Study: study, ID: q.RequestID, Op: "suggestion", Body: q, By: by, Locks: locks}, func(tx *refs.Tx) error {
		x := Suggestion{Kind: q.Kind, Content: q.Content, Job: job, ProposedBy: by, Checks: []Check{}}
		if q.Kind == "model" {
			reason, err := s.clue(&tx.View, q.Content)
			if err != nil {
				return err
			}
			if reason != "" {
				x.Checks = append(x.Checks, Check{"recommendation", reason})
			}
		}
		if c, ok := s.Adopters[q.Kind].(Checker); ok {
			list, err := c.Check(&tx.View, q.Content)
			if err != nil {
				return err
			}
			x.Checks = append(x.Checks, list...)
		}
		_, err := tx.Put("suggestion", "s-"+fs.Hash([]byte(q.RequestID))[:16], 0, x)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return r.Outputs[0], nil
}

// Judged is the verdict on one basis of the outputs.
type Judged struct {
	Ref   refs.Ref `json:"ref"`
	State string   `json:"state"`
}

type Planned struct {
	Kind    string          `json:"kind"`
	ID      string          `json:"id"`
	Version int             `json:"version"`
	Content json.RawMessage `json:"content"`
}

// Preview is what adopting a selection would write. The digest covers all of
// it, the suggestion, the target, the state of everything it rests on and the
// decision that adopting it would replace.
type Preview struct {
	Suggestion refs.Ref  `json:"suggestion"`
	Target     *refs.Ref `json:"target"`
	Selection  Selection `json:"selection"`
	Outputs    []Planned `json:"outputs"`
	Details
	Admissible []Judged `json:"admissible"`
	// Decision is what the researcher decided about the suggestion so far.
	Decision *refs.Ref `json:"decision"`
	SHA256   string    `json:"preview_sha256"`
}

// Choice names a suggestion, what it is applied to and which part of it.
type Choice struct {
	ID        string    `json:"id"`
	Target    *refs.Ref `json:"target"`
	Selection Selection `json:"selection"`
}

// Changed refuses an adoption because something is no longer what the
// researcher confirmed. It carries what there would be to confirm now.
type Changed struct {
	Now Preview `json:"now"`
}

func (*Changed) Error() string { return "预览之后内容或依据已有变化，请重新核对" }

func (s *Store) Preview(study refs.Study, q Choice) (p Preview, err error) {
	err = s.Journal.Read(study, locks, func(v *refs.View) error {
		p, _, err = s.preview(v, q)
		return err
	})
	return p, err
}

func (s *Store) preview(v *refs.View, q Choice) (Preview, []refs.Output, error) {
	p := Preview{Target: q.Target, Selection: q.Selection, Outputs: []Planned{}, Admissible: []Judged{}}
	o, err := v.Latest("suggestion", q.ID)
	if err != nil {
		return p, nil, err
	}
	x, err := refs.Read[Suggestion](o)
	if err != nil {
		return p, nil, err
	}
	a := s.Adopters[x.Kind]
	if a == nil {
		return p, nil, ErrNotSupported
	}
	if x.Kind == "model" {
		if reason, err := s.clue(v, x.Content); err != nil {
			return p, nil, err
		} else if reason != "" {
			return p, nil, &library.Refused{Reasons: []string{reason}}
		}
	}
	if q.Target != nil {
		last, err := v.Latest(q.Target.Kind, q.Target.ID)
		if err != nil {
			return p, nil, err
		}
		if last.Ref != *q.Target {
			return p, nil, &refs.Stale{Latest: last}
		}
	}
	p.Suggestion = o.Ref
	if d, err := v.Standing("suggestion_adopt", o.Ref, nil); err != nil {
		return p, nil, err
	} else if d != nil {
		p.Decision = &d.Ref
	}
	by := refs.Researcher()
	c := Content{library.Origin{Origin: &o.Ref, DecidedBy: &by}, x.Content}
	outputs, err := a.Preview(v, c, q.Target, q.Selection)
	if err != nil {
		return p, nil, err
	}
	if e, ok := a.(Explainer); ok {
		if p.Details, err = e.Explain(v, c, q.Target, q.Selection); err != nil {
			return p, nil, err
		}
	}
	if p.Omitted == nil {
		p.Omitted = []Omitted{}
	}
	// This also refuses an output that could not be written.
	next, err := v.With(outputs...)
	if err != nil {
		return p, nil, err
	}
	basis := []refs.Ref{}
	for _, out := range outputs {
		ref, err := out.Ref(v.Study)
		if err != nil {
			return p, nil, err
		}
		p.Outputs = append(p.Outputs, Planned{out.Kind, out.ID, ref.Version, out.Content})
		for _, r := range embedded(out.Content) {
			if !slices.Contains(basis, r) && slices.Contains([]string{"source", "passage", "claim"}, r.Kind) {
				basis = append(basis, r)
			}
		}
	}
	states, err := s.Library.At(next).States(v.Study, basis)
	if err != nil {
		return p, nil, err
	}
	for _, r := range basis {
		p.Admissible = append(p.Admissible, Judged{r, states[r]})
	}
	p.SHA256, err = refs.Digest(p)
	return p, outputs, err
}

// embedded finds the references inside a stored object.
func embedded(raw []byte) []refs.Ref {
	var out []refs.Ref
	var r refs.Ref
	if fs.Decode(raw, &r) == nil && r.Kind != "" && r.SHA256 != "" {
		return []refs.Ref{r}
	}
	var object map[string]json.RawMessage
	var list []json.RawMessage
	if json.Unmarshal(raw, &object) == nil {
		names := []string{}
		for name := range object {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			list = append(list, object[name])
		}
	} else if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) || json.Unmarshal(raw, &list) != nil {
		return nil
	}
	for _, x := range list {
		out = append(out, embedded(x)...)
	}
	return out
}

type AdoptRequest struct {
	RequestID string `json:"request_id"`
	Choice
	SuggestionSHA256 string `json:"suggestion_sha256"`
	PreviewSHA256    string `json:"preview_sha256"`
	Reason           string `json:"reason"`
}

// decision is what a decision about a suggestion keeps as its value.
type decision struct {
	Target        *refs.Ref  `json:"target"`
	Selection     Selection  `json:"selection"`
	PreviewSHA256 string     `json:"preview_sha256"`
	Outputs       []refs.Ref `json:"outputs"`
}

// Adopt writes what the researcher confirmed, all of it or nothing. It comes
// with a decision, which nobody but the researcher can make.
func (s *Store) Adopt(study refs.Study, by refs.Actor, q AdoptRequest) (refs.Result, error) {
	return s.Journal.Write(refs.Request{Study: study, ID: q.RequestID, Op: "suggestion_adopt", Body: q, By: by, Locks: locks}, func(tx *refs.Tx) error {
		p, outputs, err := s.preview(&tx.View, q.Choice)
		if err != nil {
			return err
		}
		if p.Suggestion.SHA256 != q.SuggestionSHA256 {
			return refs.ErrDigest
		}
		if p.SHA256 != q.PreviewSHA256 {
			return &Changed{p}
		}
		value := decision{q.Target, q.Selection, p.SHA256, []refs.Ref{}}
		for _, o := range outputs {
			stored, err := tx.Add(o)
			if err != nil {
				return err
			}
			value.Outputs = append(value.Outputs, stored.Ref)
		}
		return decide(tx, "suggestion_adopt", p.Suggestion, value, q.Reason)
	})
}

func decide(tx *refs.Tx, kind string, suggestion refs.Ref, value any, reason string) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	d := refs.Decision{Kind: kind, Target: suggestion, Value: b, Reason: reason}
	old, err := tx.Standing(kind, suggestion, nil)
	if err != nil {
		return err
	}
	if old != nil {
		d.Supersedes = &old.Ref.ID
	}
	_, err = tx.Decide(d, nil)
	return err
}

type RejectRequest struct {
	RequestID        string `json:"request_id"`
	ID               string `json:"id"`
	SuggestionSHA256 string `json:"suggestion_sha256"`
	Reason           string `json:"reason"`
}

// Reject records why the researcher does not want a suggestion. It stays
// readable, and may still be adopted later.
func (s *Store) Reject(study refs.Study, by refs.Actor, q RejectRequest) (refs.Result, error) {
	if strings.TrimSpace(q.Reason) == "" {
		return refs.Result{}, refs.ErrInvalid
	}
	return s.Journal.Write(refs.Request{Study: study, ID: q.RequestID, Op: "suggestion_reject", Body: q, By: by, Locks: locks}, func(tx *refs.Tx) error {
		o, err := tx.Latest("suggestion", q.ID)
		if err != nil {
			return err
		}
		if o.Ref.SHA256 != q.SuggestionSHA256 {
			return refs.ErrDigest
		}
		if old, err := tx.Standing("suggestion_reject", o.Ref, nil); err != nil {
			return err
		} else if old != nil && old.Kind == "suggestion_adopt" {
			return &library.Refused{Reasons: []string{"already_adopted"}}
		}
		return decide(tx, "suggestion_reject", o.Ref, nil, q.Reason)
	})
}

// Listed is a suggestion with the decision that stands, if there is one.
type Listed struct {
	Ref refs.Ref `json:"ref"`
	Suggestion
	Decision *refs.Decided `json:"decision"`
}

func (s *Store) List(study refs.Study) (out []Listed, err error) {
	err = s.Journal.Read(study, locks, func(v *refs.View) error {
		out, err = list(v)
		return err
	})
	return out, err
}

func list(v *refs.View) ([]Listed, error) {
	ids, err := v.IDs("suggestion")
	if err != nil {
		return nil, err
	}
	out := []Listed{}
	for _, id := range ids {
		o, err := v.Latest("suggestion", id)
		if err != nil {
			return nil, err
		}
		x, err := refs.Read[Suggestion](o)
		if err != nil {
			return nil, err
		}
		d, err := v.Standing("suggestion_adopt", o.Ref, nil)
		if err != nil {
			return nil, err
		}
		out = append(out, Listed{o.Ref, x, d})
	}
	return out, nil
}
