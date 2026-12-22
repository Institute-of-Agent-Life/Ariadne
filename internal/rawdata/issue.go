package rawdata

import (
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// States of a problem in one version of a text.
const (
	Resolved     = "resolved"
	Persisting   = "persisting"
	New          = "new"
	NotMentioned = "not_mentioned"
	Uncertain    = "uncertain"
)

// Quote is a place in one version of a text, in code points.
type Quote struct {
	Record refs.Ref     `json:"record"`
	Span   library.Span `json:"span"`
	Quote  string       `json:"quote"`
}

// Said is what one version of a text says about a problem. Quote is nil only
// when it does not mention it. Antecedent is where a sentence without a subject
// has it from.
type Said struct {
	Record     refs.Ref `json:"record"`
	State      string   `json:"state"`
	Quote      *Quote   `json:"quote"`
	Antecedent *Quote   `json:"antecedent"`
}

type IssueState struct {
	At time.Time `json:"at"` // when the version was first collected
	Said
	By refs.Actor `json:"by"`
}

// Issue follows one problem over the versions of a text. Two problems in one
// sentence are two issues.
type Issue struct {
	Schema string       `json:"schema"`
	Topic  string       `json:"topic"`
	States []IssueState `json:"states"`
}

type IssueRequest struct {
	library.Head
	Topic  string `json:"topic"`
	States []Said `json:"states"`
}

// textOf reads the version that a reference names.
func (r *Reader) textOf(ref refs.Ref) (Text, error) { return load[Text](r, "record", ref) }

func (r *Reader) quoted(q Quote) error {
	t, err := r.textOf(q.Record)
	if err != nil {
		return err
	}
	runes := []rune(t.Text)
	if q.Span[0] < 0 || q.Span[0] >= q.Span[1] || q.Span[1] > len(runes) || string(runes[q.Span[0]:q.Span[1]]) != q.Quote || blank(q.Quote) {
		return refuse("quote_mismatch")
	}
	return nil
}

// Excerpt is a quote with the text around it.
type Excerpt struct {
	Quote
	Before string `json:"before"`
	After  string `json:"after"`
}

const around = 40

// Excerpt reads a span of a text and what is beside it.
func (r *Reader) Excerpt(ref refs.Ref, span library.Span) (Excerpt, error) {
	t, err := r.textOf(ref)
	if err != nil {
		return Excerpt{}, err
	}
	runes := []rune(t.Text)
	if span[0] < 0 || span[0] >= span[1] || span[1] > len(runes) {
		return Excerpt{}, invalid("span")
	}
	return Excerpt{Quote{ref, span, string(runes[span[0]:span[1]])},
		string(runes[max(0, span[0]-around):span[0]]), string(runes[span[1]:min(len(runes), span[1]+around)])}, nil
}

// SaveIssue stores the states of a problem. Whatever is said of one rests on
// words of that version. That a sentence is gone says only that it is not
// mentioned.
func (s *Store) SaveIssue(study refs.Study, by refs.Actor, q IssueRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "issue", q, func(r *Reader) (any, error) {
		if blank(q.Topic) || len(q.States) == 0 {
			return nil, invalid("topic")
		}
		out := Issue{Schema: "ariadne.issue/v1", Topic: q.Topic, States: []IssueState{}}
		for i, x := range q.States {
			if !one(x.State, Resolved, Persisting, New, NotMentioned, Uncertain) ||
				slices.ContainsFunc(q.States[:i], func(y Said) bool { return y.Record == x.Record }) {
				return nil, invalid("states")
			}
			if (x.Quote == nil) != (x.State == NotMentioned) {
				return nil, refuse("quote_missing")
			}
			for _, quote := range []*Quote{x.Quote, x.Antecedent} {
				if quote == nil {
					continue
				}
				if err := r.quoted(*quote); err != nil {
					return nil, err
				}
			}
			if x.Quote != nil && x.Quote.Record != x.Record {
				return nil, invalid("states.quote")
			}
			t, err := r.textOf(x.Record)
			if err != nil {
				return nil, err
			}
			first, err := load[Capture](r, "capture", t.First)
			if err != nil {
				return nil, err
			}
			out.States = append(out.States, IssueState{first.CapturedAt, x, by})
		}
		return out, nil
	})
}

// Default is what the core can say about a problem in the next version of a
// text without reading it. It never says that something is resolved.
func (r *Reader) Default(old Said, next refs.Ref) (Said, error) {
	out := Said{Record: next, State: NotMentioned}
	if old.Quote == nil {
		return out, nil
	}
	a, err := r.textOf(old.Record)
	if err != nil {
		return out, err
	}
	b, err := r.textOf(next)
	if err != nil {
		return out, err
	}
	if a.Record != b.Record {
		return out, invalid("record")
	}
	pairs, err := Align(a.Text, b.Text)
	if err != nil {
		return out, err
	}
	for _, p := range pairs {
		if p.Old == nil || p.Old.Span[1] <= old.Quote.Span[0] || old.Quote.Span[1] <= p.Old.Span[0] {
			continue
		}
		at := p.New
		switch p.Kind {
		case Equal:
			out.State = Persisting
		case Rewritten:
			out.State = Uncertain
		case Unclear:
			out.State, at = Uncertain, &p.Candidates[0]
		default:
			continue
		}
		out.Quote = &Quote{next, at.Span, at.Text}
		return out, nil
	}
	return out, nil
}
