package coding

import (
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Excerpts is the object of a grant to read items of a dataset without a run.
// Without a set none of the items may belong to a closed one.
type Excerpts struct {
	Study   refs.Study `json:"study"`
	Run     *refs.Ref  `json:"run"`
	Dataset refs.Ref   `json:"dataset"`
	Set     *refs.Ref  `json:"set"`
	Items   []string   `json:"items"`
	Fields  []string   `json:"fields"`
}

var fields = []string{"text", "event_at", "app_version", "language", "product", "source"}

// ParseExcerpts reads the object of a read_excerpt grant. A missing member is as
// wrong as an unknown one: nobody should have to guess what was granted.
func ParseExcerpts(raw []byte) (Excerpts, error) {
	var x Excerpts
	var got, want map[string]json.RawMessage
	if fs.Decode(raw, &x) != nil || json.Unmarshal(raw, &got) != nil || json.Unmarshal(body(x), &want) != nil ||
		!slices.Equal(slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want))) {
		return Excerpts{}, invalid("object")
	}
	if x.check() != nil {
		return Excerpts{}, invalid("object")
	}
	return x, nil
}

// check finds what is wrong with the object of a grant by itself, whoever made
// it.
func (x *Excerpts) check() error {
	set := x.Dataset
	if x.Set != nil {
		set = *x.Set
	}
	strange := func(f string) bool { return !slices.Contains(fields, f) }
	switch {
	case x.Dataset.Kind != "dataset" || x.Set != nil && set.Kind != "coding_set":
		return refs.ErrKind
	case x.Dataset.Study != x.Study || set.Study != x.Study:
		return refs.ErrStudy
	case x.Dataset.Version != 0 || x.Set != nil && set.Version < 1:
		return refs.ErrNotFound
	case x.Study.ID == "" || x.Run != nil || len(x.Items) == 0 || twice(x.Items) || len(x.Fields) == 0 || twice(x.Fields) || slices.ContainsFunc(x.Fields, strange):
		return invalid("object")
	}
	return nil
}

// granted finds what a grant is about, as things are now. Why an item may not be
// read would tell something about a closed set, so all reasons have one name.
func (r *Reader) granted(g Excerpts) (place, error) {
	if err := g.check(); err != nil {
		return place{}, err
	}
	p, err := r.place(g.Dataset, g.Set)
	if err != nil {
		return p, err
	}
	no := refuse("items_not_allowed")
	for _, item := range g.Items {
		if _, err := p.item(item); err != nil {
			return p, no
		}
	}
	if g.Set != nil {
		return p, nil
	}
	u, err := r.used("")
	if err != nil || !slices.ContainsFunc(u.sets, func(d *drawn) bool { return d.dark() }) {
		return p, err
	}
	closed := map[int]bool{}
	groups, err := r.groups(u.origins, p.frame)
	if err != nil {
		return p, err
	}
	for _, o := range u.origins {
		if o.dark() {
			closed[groups.of(o.record)] = true
		}
	}
	for _, item := range g.Items {
		if closed[groups.of(p.frame.at[item].Record)] {
			return p, no
		}
	}
	return p, nil
}

// Released is all that may be sent to an assistant for a grant.
type Released struct {
	Dataset    refs.Ref        `json:"dataset"`
	Set        *refs.Ref       `json:"set"`
	Definition refs.Ref        `json:"definition"`
	Meaning    Meaning         `json:"meaning"`
	Examples   []Example       `json:"examples"` // of the granted items only
	Items      []ReleasedItems `json:"items"`
}

type ReleasedItems struct {
	Item       string     `json:"item"`
	Text       *string    `json:"text,omitempty"`
	Missing    string     `json:"missing,omitempty"` // why there is no text
	EventAt    *time.Time `json:"event_at,omitempty"`
	AppVersion string     `json:"app_version,omitempty"`
	Language   string     `json:"language,omitempty"`
	Product    string     `json:"product,omitempty"`
	Source     string     `json:"source,omitempty"`
}

// Release copies the granted fields of the granted items, for a channel that may
// get original text. Whoever sends it calls it again right before each sending,
// under the lock that a withdrawal takes.
func (r *Reader) Release(g Excerpts, definition refs.Ref, level string) (Released, error) {
	if !one(level, "excerpt", "full") {
		return Released{}, refuse("channel_level")
	}
	p, err := r.granted(g)
	if err != nil {
		return Released{}, err
	}
	d, err := r.Definition(definition)
	if err != nil {
		return Released{}, err
	}
	out := Released{g.Dataset, g.Set, definition, d.Meaning, []Example{}, []ReleasedItems{}}
	asked := func(f string) bool { return slices.Contains(g.Fields, f) }
	records := map[string]bool{}
	for _, item := range g.Items {
		x := p.frame.at[item]
		y := ReleasedItems{Item: item}
		if asked("text") {
			if y.Missing = string(x.Missing); x.Missing == "" {
				y.Text = &x.Text
				records[x.Record] = true
			}
		}
		if asked("event_at") {
			y.EventAt = x.EventAt
		}
		if asked("app_version") {
			y.AppVersion = x.AppVersion
		}
		if asked("language") {
			y.Language = x.Language
		}
		if asked("product") {
			y.Product = x.Product
		}
		if asked("source") {
			y.Source = x.Source
		}
		out.Items = append(out.Items, y)
	}
	for _, e := range d.Examples {
		if e.Dataset == g.Dataset && slices.Contains(g.Items, e.Item) && records[e.Record] {
			out.Examples = append(out.Examples, e)
		}
	}
	return out, nil
}
