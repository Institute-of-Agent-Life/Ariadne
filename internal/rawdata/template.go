package rawdata

import (
	"cmp"
	"errors"
	"io"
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
	Template   string       `json:"template"`
	Capture    refs.Ref     `json:"capture"`
	Record     string       `json:"record"`
	Account    string       `json:"account"`
	Span       library.Span `json:"span"`
	EventAt    *time.Time   `json:"event_at"`
	CapturedAt time.Time    `json:"captured_at"`
}

// Repeated is a template. Uses counts every capture of it, because that shows
// how it spread, whatever counts a content once.
type Repeated struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Accounts int    `json:"accounts"`
	Uses     int    `json:"uses"`
}

// Parted is a capture whose text has a template in it.
type Parted struct {
	Capture refs.Ref `json:"capture"`
	Parts   []Part   `json:"parts"`
}

// Templates says what was looked for and how much was found. What was found is in
// files beside it, since it can be about every capture.
type Templates struct {
	Schema          string    `json:"schema"`
	Dataset         refs.Ref  `json:"dataset"`
	Accounts        int       `json:"accounts"`
	Retells         []Relabel `json:"retells"`
	N               int       `json:"n"`
	Uses            int       `json:"uses"`
	Captures        int       `json:"captures"`
	TemplatesSHA256 string    `json:"templates_sha256"`
	UsesSHA256      string    `json:"uses_sha256"`
	CapturesSHA256  string    `json:"captures_sha256"`
}

// found is what a search for templates comes to. The uses are in the order of
// the templates, and then of the captures.
type found struct {
	templates []Repeated
	uses      []Use
	captures  []Parted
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
		at, err := r.beside("template", q.Head)
		if err != nil {
			return nil, err
		}
		all, err := r.told(q.Dataset)
		if err != nil {
			return nil, err
		}
		x := find(all, q.Accounts)
		if err = x.retell(q.Retells); err != nil {
			return nil, err
		}
		out.N, out.Uses, out.Captures = len(x.templates), len(x.uses), len(x.captures)
		var err2, err3 error
		out.TemplatesSHA256, err = saved(r.disk, at+".templates", x.templates)
		out.UsesSHA256, err2 = saved(r.disk, at+".uses", x.uses)
		out.CapturesSHA256, err3 = saved(r.disk, at+".captures", x.captures)
		if err = errors.Join(err, err2, err3); err != nil {
			return nil, err
		}
		s.point("found")
		return out, r.disk.settle(at)
	})
}

func saved[T any](d shelf, name string, list []T) (string, error) {
	return d.create(name, func(w io.Writer) error {
		lines := &log{w: w}
		for _, x := range list {
			if _, err := lines.add(x); err != nil {
				return err
			}
		}
		return nil
	})
}

// Templates reads a stored search. Its lists are read by the methods below.
func (r *Reader) Templates(ref refs.Ref) (Templates, error) {
	return load[Templates](r, "template", ref)
}

// Repeated goes through the templates, those that were used most first.
func (r *Reader) Repeated(ref refs.Ref, each func(Repeated) error) error {
	t, err := r.Templates(ref)
	if err != nil {
		return err
	}
	return decoded(r.disk, r.disk.version("template", ref.ID, ref.Version)+".templates", t.TemplatesSHA256, func(x Repeated, _ []byte) error { return each(x) })
}

// Uses goes through the places of all templates, one template after the other.
func (r *Reader) Uses(ref refs.Ref, each func(Use) error) error {
	t, err := r.Templates(ref)
	if err != nil {
		return err
	}
	return decoded(r.disk, r.disk.version("template", ref.ID, ref.Version)+".uses", t.UsesSHA256, func(x Use, _ []byte) error { return each(x) })
}

// Parted goes through the captures that have a template in them.
func (r *Reader) Parted(ref refs.Ref, each func(Parted) error) error {
	t, err := r.Templates(ref)
	if err != nil {
		return err
	}
	return decoded(r.disk, r.disk.version("template", ref.ID, ref.Version)+".captures", t.CapturesSHA256, func(x Parted, _ []byte) error { return each(x) })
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
			if s.silent(&c) != "" { // nobody wrote it, so nobody repeated it
				return nil
			}
			text, account := c.Values[s.fields.Roles.Text], s.read.cell(&c, s.fields.Roles.Account)
			x := &told{Use{Capture: at, Record: c.Record, EventAt: s.read.cell(&c, s.fields.Roles.EventAt).At, CapturedAt: c.CapturedAt}, []rune(text), sentences(text)}
			if account.tells() {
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
func find(all []*told, accounts int) *found {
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
	often := func(text string) bool { return len(by[text]) >= accounts }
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
	out, at := &found{}, map[string]int{}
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
			k, ok := at[text]
			if !ok {
				k = len(out.templates)
				at[text] = k
				out.templates = append(out.templates, Repeated{ID: "t-" + fs.Hash([]byte(text))[:16], Text: text, Accounts: len(by[key])})
			}
			x := &out.templates[k]
			x.Uses++
			use := t.use
			use.Template, use.Span = x.ID, span
			out.uses, i = append(out.uses, use), last
			parts = append(parts, Part{Span: span, Label: Template, Template: x.ID})
		}
		if slices.ContainsFunc(parts, func(p Part) bool { return p.Label == Template }) {
			out.captures = append(out.captures, Parted{t.use.Capture, parts})
		}
	}
	slices.SortFunc(out.templates, func(a, b Repeated) int { return cmp.Or(b.Uses-a.Uses, strings.Compare(a.ID, b.ID)) })
	rank := map[string]int{}
	for i, x := range out.templates {
		rank[x.ID] = i
	}
	slices.SortStableFunc(out.uses, func(a, b Use) int { return rank[a.Template] - rank[b.Template] })
	return out
}

// retell applies the judgments of the researcher. The passage stays in the list
// of uses.
func (o *found) retell(list []Relabel) error {
	for _, x := range list {
		if blank(x.Reason) {
			return invalid("retells")
		}
		i := slices.IndexFunc(o.captures, func(p Parted) bool { return p.Capture == x.Capture })
		if i < 0 {
			return invalid("retells")
		}
		k := slices.IndexFunc(o.captures[i].Parts, func(p Part) bool { return p.Label == Template && p.Span == x.Span })
		if k < 0 {
			return invalid("retells")
		}
		o.captures[i].Parts[k].Label, o.captures[i].Parts[k].Reason = Retell, x.Reason
	}
	return nil
}
