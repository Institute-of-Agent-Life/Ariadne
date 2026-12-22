package rawdata

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Labels of a part of a text.
const (
	Template = "template" // the same words from several accounts
	Personal = "personal"
	Retell   = "retell" // the same words, but told by somebody to whom it happened
)

// Relabel is the judgment of the researcher about one passage of a template.
type Relabel struct {
	Capture refs.Ref     `json:"capture"`
	Span    library.Span `json:"span"`
	Reason  string       `json:"reason"`
}

type TemplatesRequest struct {
	library.Head
	Dataset  refs.Ref  `json:"dataset"`
	Accounts int       `json:"accounts"` // how many accounts make a template, three when zero
	Retells  []Relabel `json:"retells"`
}

// Part is a stretch of one capture.
type Part struct {
	Span     library.Span `json:"span"`
	Label    string       `json:"label"`
	Template string       `json:"template"`
	Reason   string       `json:"reason"`
}

// Use is one place where a template was collected, with whose it is and when.
type Use struct {
	Capture    refs.Ref     `json:"capture"`
	Record     string       `json:"record"`
	Account    string       `json:"account"`
	Span       library.Span `json:"span"`
	EventAt    *time.Time   `json:"event_at"`
	CapturedAt time.Time    `json:"captured_at"`
}

// Repeated is a template with every capture of it. Counting contents once does
// not shorten this list, which is what shows how it spread.
type Repeated struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Accounts int    `json:"accounts"`
	Uses     []Use  `json:"uses"`
}

// Parted is a capture whose text has a template in it.
type Parted struct {
	Capture refs.Ref `json:"capture"`
	Parts   []Part   `json:"parts"`
}

type Templates struct {
	Schema    string     `json:"schema"`
	Dataset   refs.Ref   `json:"dataset"`
	Accounts  int        `json:"accounts"`
	Templates []Repeated `json:"templates"`
	Captures  []Parted   `json:"captures"`
	Retells   []Relabel  `json:"retells"`
}

// told is a capture with its sentences.
type told struct {
	use  Use
	text []rune
	list []Sentence
}

// longestRun is how many sentences a template has at most.
const longestRun = 30

// between is the original text from one sentence to another, marks included.
func (t *told) between(i, j int) (string, library.Span) {
	span := library.Span{t.list[i].Span[0], t.list[j].Span[1]}
	return string(t.text[span[0]:span[1]]), span
}

// SaveTemplates looks for passages that several accounts have word for word.
// All captures count, whatever the items of the dataset are.
func (s *Store) SaveTemplates(study refs.Study, by refs.Actor, q TemplatesRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "template", q, func(r *Reader) (any, error) {
		if q.Accounts == 0 {
			q.Accounts = 3
		}
		if q.Accounts < 2 {
			return nil, invalid("accounts")
		}
		out := Templates{Schema: "ariadne.templates/v1", Dataset: q.Dataset, Accounts: q.Accounts, Retells: append([]Relabel{}, q.Retells...)}
		all, err := r.told(q.Dataset)
		if err != nil {
			return nil, err
		}
		out.find(all)
		return out, out.retell()
	})
}

// told reads the captures that the dataset could see.
func (r *Reader) told(ref refs.Ref) ([]*told, error) {
	d, err := r.Dataset(ref)
	if err != nil {
		return nil, err
	}
	list, err := r.sources(d.Batches, d.Schemas)
	if err != nil {
		return nil, err
	}
	out := []*told{}
	for _, s := range list {
		if s.fields.Roles.Account == "" || s.fields.Roles.Text == "" {
			return nil, refuse("account_column_missing:" + s.ref.ID)
		}
		err = r.Captures(s.ref, func(at refs.Ref, c Capture) error {
			if c.AvailableAt.After(d.AsOf) || c.ArrivedAt.After(d.AsOf) {
				return nil
			}
			text, account := c.Values[s.fields.Roles.Text], s.read.cell(&c, s.fields.Roles.Account)
			x := &told{Use{Capture: at, Record: c.Record, EventAt: s.read.cell(&c, s.fields.Roles.EventAt).At, CapturedAt: c.CapturedAt}, []rune(text), sentences(text)}
			if account.Missing == "" && !keyless(account.Raw) {
				x.use.Account = account.Raw
			}
			out = append(out, x)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// find marks the longest passages that enough accounts share. A passage without
// an account cannot help to make a template, but it can be one.
func (o *Templates) find(all []*told) {
	by := map[string]map[string]bool{}
	count := func(text, account string) {
		if by[text] == nil {
			by[text] = map[string]bool{}
		}
		if account != "" {
			by[text][account] = true
		}
	}
	for _, t := range all {
		for i := range t.list {
			count(t.list[i].Text, t.use.Account)
		}
	}
	often := func(text string) bool { return len(by[text]) >= o.Accounts }
	runs := func(t *told, each func(i, j int)) {
		for i := range t.list {
			for j := i; j < len(t.list) && j < i+longestRun && often(t.list[j].Text); j++ {
				if j > i {
					each(i, j)
				}
			}
		}
	}
	// Only a run of sentences that are each repeated can be repeated itself.
	for _, t := range all {
		runs(t, func(i, j int) { text, _ := t.between(i, j); count("\x00"+text, t.use.Account) })
	}
	found := map[string]*Repeated{}
	o.Captures = []Parted{}
	for _, t := range all {
		parts := []Part{}
		for i := 0; i < len(t.list); i++ {
			if !often(t.list[i].Text) {
				parts = append(parts, Part{Span: t.list[i].Span, Label: Personal})
				continue
			}
			last, key := i, t.list[i].Text
			for j := i + 1; j < len(t.list) && j < i+longestRun; j++ {
				if text, _ := t.between(i, j); often("\x00" + text) {
					last, key = j, "\x00"+text
				}
			}
			text, span := t.between(i, last)
			x := found[text]
			if x == nil {
				x = &Repeated{ID: "t-" + fs.Hash([]byte(text))[:16], Text: text, Accounts: len(by[key]), Uses: []Use{}}
				found[text] = x
			}
			use := t.use
			use.Span = span
			x.Uses, i = append(x.Uses, use), last
			parts = append(parts, Part{Span: span, Label: Template, Template: x.ID})
		}
		if slices.ContainsFunc(parts, func(p Part) bool { return p.Label == Template }) {
			o.Captures = append(o.Captures, Parted{t.use.Capture, parts})
		}
	}
	o.Templates = []Repeated{}
	for _, x := range found {
		o.Templates = append(o.Templates, *x)
	}
	slices.SortFunc(o.Templates, func(a, b Repeated) int { return cmp.Or(len(b.Uses)-len(a.Uses), strings.Compare(a.ID, b.ID)) })
}

// retell applies the judgments of the researcher. The passage stays in the list
// of uses.
func (o *Templates) retell() error {
	for _, x := range o.Retells {
		if blank(x.Reason) {
			return invalid("retells")
		}
		i := slices.IndexFunc(o.Captures, func(p Parted) bool { return p.Capture == x.Capture })
		if i < 0 {
			return invalid("retells")
		}
		k := slices.IndexFunc(o.Captures[i].Parts, func(p Part) bool { return p.Label == Template && p.Span == x.Span })
		if k < 0 {
			return invalid("retells")
		}
		o.Captures[i].Parts[k].Label, o.Captures[i].Parts[k].Reason = Retell, x.Reason
	}
	return nil
}
