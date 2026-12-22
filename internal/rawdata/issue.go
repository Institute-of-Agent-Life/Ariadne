package rawdata

import (
	"cmp"
	"slices"
	"strings"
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

// said reads a version that somebody judges. Where the newest schema of its batch
// reads a missing text, it says nothing, not even that a problem is gone.
func (r *Reader) said(ref refs.Ref) (Text, Missing, error) {
	t, err := r.textOf(ref)
	if err != nil {
		return t, "", err
	}
	batch, _, _ := strings.Cut(t.First.ID, ":")
	_, s, err := r.latestFields(batch)
	if err != nil {
		return t, "", err
	}
	read, err := s.compile(columnNames(s))
	if err != nil {
		return t, "", err
	}
	c, err := r.Capture(t.First)
	if err != nil {
		return t, "", err
	}
	return t, source{fields: s, read: read}.silent(&c), nil
}

func (r *Reader) quoted(q Quote) error {
	t, missing, err := r.said(q.Record)
	if err == nil && missing != "" {
		err = refuse("text_missing")
	}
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

// Excerpt reads a span of a text and what is beside it. A missing text has no words
// to quote.
func (r *Reader) Excerpt(ref refs.Ref, span library.Span) (Excerpt, error) {
	t, missing, err := r.said(ref)
	if err == nil && missing != "" {
		err = refuse("text_missing")
	}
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

// SaveIssue stores the states of a problem in one record. Whatever is said of one
// rests on words of that version. That a sentence is gone says only that it is not
// mentioned.
func (s *Store) SaveIssue(study refs.Study, by refs.Actor, q IssueRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "issue", q, func(r *Reader) (any, error) {
		if blank(q.Topic) || len(q.States) == 0 {
			return nil, invalid("topic")
		}
		out, record := Issue{Schema: "ariadne.issue/v1", Topic: q.Topic, States: []IssueState{}}, ""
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
			t, missing, err := r.said(x.Record)
			if err != nil {
				return nil, err
			}
			if missing != "" {
				return nil, refuse("text_missing")
			}
			if record == "" {
				record = t.Record
			}
			if t.Record != record {
				return nil, invalid("states.record")
			}
			first, err := r.Capture(t.First)
			if err != nil {
				return nil, err
			}
			out.States = append(out.States, IssueState{first.CapturedAt, x, by})
		}
		return out, nil
	})
}

// Suggestion is a state that the researcher has yet to confirm. Candidates are
// the places between which nobody else can choose, and Missing says why one of the
// two versions has no text.
type Suggestion struct {
	Said
	Candidates []Quote `json:"candidates"`
	Missing    Missing `json:"missing"`
}

// Default is what the core can say about a problem in the next version of a
// text without reading it. It never says that something is resolved.
func (r *Reader) Default(old Said, next refs.Ref) (Suggestion, error) {
	out := Suggestion{Said{Record: next, State: NotMentioned}, []Quote{}, ""}
	if old.Quote != nil && old.Quote.Record != old.Record {
		return out, invalid("quote")
	}
	a, before, err := r.said(old.Record)
	if err != nil {
		return out, err
	}
	b, missing, err := r.said(next)
	if err != nil {
		return out, err
	}
	if a.Record != b.Record {
		return out, invalid("record")
	}
	if out.Missing = cmp.Or(missing, before); out.Missing != "" {
		out.State = Uncertain
		return out, nil
	}
	if old.Quote == nil {
		return out, nil
	}
	pairs, err := Align(a.Text, b.Text)
	if err != nil {
		return out, err
	}
	sentences, places := 0, []Quote{}
	kind := Deleted
	for _, p := range pairs {
		if p.Old == nil || p.Old.Span[1] <= old.Quote.Span[0] || old.Quote.Span[1] <= p.Old.Span[0] {
			continue
		}
		sentences, kind = sentences+1, p.Kind
		if p.New != nil {
			places = append(places, Quote{next, p.New.Span, p.New.Text})
		}
		for _, c := range p.Candidates {
			places = append(places, Quote{next, c.Span, c.Text})
		}
	}
	switch {
	case len(places) == 0:
		return out, nil
	case len(places) > 1:
		out.State, out.Candidates = Uncertain, places
		return out, nil
	}
	if out.State, out.Quote = Uncertain, &places[0]; sentences == 1 && kind == Equal {
		out.State = Persisting
	}
	return out, nil
}
