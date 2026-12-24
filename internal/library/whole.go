package library

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Whole refuses content that lacks something every object of its kind is saved
// with. Shown as it is, a damaged one would pass for one that says nothing. A
// member that is added to a type later has to be marked as omitempty.
func Whole(o refs.Object) error {
	sound, known := map[string]func(json.RawMessage) bool{
		"source": as(func(x Source) bool { return x.stated() == nil }),
		"passage": as(func(x Passage) bool {
			return x.Source.Kind == "source" && one(x.Check, OK, QuoteMismatch)
		}),
		"claim": as(func(x Claim) bool {
			return x.check() == nil && x.Constructs != nil && !slices.ContainsFunc(x.Constructs, func(c RefOrText) bool { return !c.names("construct") }) && x.Passages != nil && x.Statistics != nil && one(x.Status, Draft, Adopted)
		}),
		"alignment": as(func(x Alignment) bool {
			return len(x.Claims) > 1 && len(x.Rows) == len(dimensions)
		}),
		"start": as(Start.whole),
		"idea": as(func(x Idea) bool {
			return !blank(x.Text) && !blank(x.Anchor.Kind) && !blank(x.Anchor.ID) && one(x.Kind, "unspecified", "note", "ask", "propose", "run")
		}),
		"direction": as(Direction.whole),
		"search": as(func(x Record) bool {
			return !blank(x.Query.Query) && x.Results != nil && !slices.ContainsFunc(x.Results, func(l Listing) bool { return l.Label() == "" })
		}),
		"screening": as(func(list []Screened) bool {
			return list != nil && !slices.ContainsFunc(list, func(x Screened) bool { return !one(x.Decision, "include", "exclude") })
		}),
	}[o.Ref.Kind]
	if !known {
		sound = func(raw json.RawMessage) bool {
			var x map[string]json.RawMessage
			return json.Unmarshal(raw, &x) == nil && x != nil
		}
	}
	if !sound(o.Content) {
		return refs.ErrDamaged
	}
	return nil
}

func as[T any](sound func(T) bool) func(json.RawMessage) bool {
	return func(raw json.RawMessage) bool {
		var x T
		return has(raw, reflect.TypeFor[T]()) && json.Unmarshal(raw, &x) == nil && sound(x)
	}
}

// has says whether every member that t is written with is there.
func has(raw json.RawMessage, t reflect.Type) bool {
	null := bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
	switch {
	case t == reflect.TypeFor[RefOrText]():
		var text string
		return !null && (json.Unmarshal(raw, &text) == nil || has(raw, reflect.TypeFor[refs.Ref]()))
	case reflect.PointerTo(t).Implements(reflect.TypeFor[json.Unmarshaler]()):
		return !null // it reads itself, and most of those take null for nothing said
	}
	switch t.Kind() {
	case reflect.Pointer:
		return null || has(raw, t.Elem())
	case reflect.Map:
		return true
	case reflect.Slice:
		var list []json.RawMessage
		return json.Unmarshal(raw, &list) == nil && !slices.ContainsFunc(list, func(x json.RawMessage) bool { return !has(x, t.Elem()) })
	case reflect.Struct:
		var members map[string]json.RawMessage
		if null || json.Unmarshal(raw, &members) != nil {
			return false
		}
		for _, f := range reflect.VisibleFields(t) {
			name, how, _ := strings.Cut(f.Tag.Get("json"), ",")
			if f.Anonymous || how == "omitempty" {
				continue
			}
			if member, ok := members[name]; !ok || !has(member, f.Type) {
				return false
			}
		}
		return true
	}
	return !null
}

// Corrections reads the log of a source. A line that lacks something may be a
// withdrawal, so it does not pass for less than that.
func (r *Reader) Corrections(id string) ([]json.RawMessage, error) {
	log, err := r.Lines("status", id)
	if err == nil && slices.ContainsFunc(log, func(line json.RawMessage) bool {
		return !as(func(x StatusLine) bool { return one(x.Status, Active, Amended, Retracted) })(line)
	}) {
		err = refs.ErrDamaged
	}
	return log, err
}

func (x Start) whole() bool {
	p := x.Phenomenon
	if x.Wordings == nil || p != nil && (p.Falsifiers == nil || !one(p.State, Note, Complete)) {
		return false
	}
	switch x.Kind {
	case "question":
		return !blank(x.Original)
	case "phenomenon":
		return !blank(x.Original) && p != nil
	case "literature":
		return len(x.Literature) > 0
	}
	return x.Kind == "data" && len(x.Data) > 0
}

func (d Direction) whole() bool {
	p := Plan{Explanations: d.Explanations, Observations: []Watch{}, NextTest: d.NextTest, StopWhen: d.StopWhen}
	for _, o := range d.Observations {
		p.Observations = append(p.Observations, o.Watch)
		if o.Evidence == nil || slices.ContainsFunc(o.Evidence, func(e Evidence) bool { return e.Favors != Neither && d.explanation(e.Favors) == "" }) {
			return false
		}
	}
	cited := slices.ContainsFunc(d.Explanations, func(e Explanation) bool { return len(e.Support)+len(e.Against) > 0 })
	return d.Phenomenon.Kind == "start" && d.Observations != nil && p.check() == nil && (cited || len(d.Searched) > 0) &&
		!slices.ContainsFunc(d.Searched, func(x RefOrText) bool { return !x.names("search") })
}
