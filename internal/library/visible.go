package library

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// How much of a source may leave the machine, least first.
var levels = []string{"none", "metadata", "passages", "full"}

// channelLevels maps the disclosure level of a channel to the most that it may
// carry of a source.
var channelLevels = map[string]string{"none": "none", "summary": "metadata", "excerpt": "passages", "full": "full"}

// Listing of one source in a grant to read.
type Allowed struct {
	Source   refs.Ref   `json:"source"`
	Level    string     `json:"level"`
	Passages []refs.Ref `json:"passages"`
}

type VisiblePassage struct {
	Ref   refs.Ref `json:"ref"`
	Loc   Loc      `json:"loc"`
	Quote string   `json:"quote"`
}

// Visible is the copy of a source that a channel may carry.
type Visible struct {
	Source   refs.Ref         `json:"source"`
	Level    string           `json:"level"`
	Title    string           `json:"title"`
	Authors  []string         `json:"authors"`
	Year     *int             `json:"year"`
	Venue    string           `json:"venue"`
	DOI      string           `json:"doi"`
	Passages []VisiblePassage `json:"passages"`
	Text     []string         `json:"text"`
}

// Visible builds the copies for a grant, at the lower of its level and that of
// the channel. It reads the present state, so a grant given before a correction
// is refused and not trimmed.
func (r *Reader) Visible(grant []Allowed, channel string) ([]Visible, error) {
	most := slices.Index(levels, channelLevels[channel])
	if most < 0 {
		return nil, invalid("channel")
	}
	out := []Visible{}
	for _, a := range grant {
		level := slices.Index(levels, a.Level)
		if level < 1 {
			return nil, invalid("sources.level")
		}
		s, err := r.Source(a.Source)
		if err != nil {
			return nil, err
		}
		if err = r.releasable(a, s); err != nil {
			return nil, err
		}
		if level = min(level, most); level == 0 {
			continue
		}
		v := Visible{Source: a.Source, Level: levels[level], Title: s.Title, Authors: s.Authors, Year: s.Year, Venue: s.Venue, DOI: s.DOI,
			Passages: []VisiblePassage{}, Text: []string{}}
		if v.Level != "metadata" {
			for _, ref := range a.Passages {
				p, err := r.Passage(ref)
				if err != nil {
					return nil, err
				}
				v.Passages = append(v.Passages, VisiblePassage{ref, p.Loc, p.Quote})
			}
		}
		if v.Level == "full" {
			t, err := r.store.Reading(r.Study, s.File)
			if err != nil {
				return nil, err
			}
			v.Text = t.all()
		}
		out = append(out, v)
	}
	return out, nil
}

func (r *Reader) releasable(a Allowed, s Source) error {
	last, err := r.Latest("source", a.Source.ID)
	if err != nil {
		return err
	}
	now, err := refs.Read[Source](last)
	if err != nil {
		return err
	}
	if a.Level == "full" && !(s.AllowFullEgress && now.AllowFullEgress) {
		return refuse("full_not_allowed")
	}
	if state, err := r.standing(a.Source); err != nil {
		return err
	} else if state == Retracted {
		return refuse("source_" + state)
	}
	for _, ref := range a.Passages {
		p, err := r.Passage(ref)
		if err != nil {
			return err
		}
		if p.Source != a.Source {
			return invalid("sources.passages")
		}
		if reason, err := r.usable(ref); err != nil {
			return err
		} else if reason != "" {
			return refuse(reason)
		}
	}
	return nil
}

// all lists every paragraph and cell of a text.
func (t *Text) all() []string {
	out := []string{}
	for _, p := range t.places() {
		out = append(out, p.Text)
	}
	for _, c := range t.Cells {
		out = append(out, c.Text)
	}
	return out
}

// tabled lists each text that stands in a table once, headers too. It has no
// paragraph.
func (t *Text) tabled() (out []At) {
	seen := map[string]bool{}
	for _, c := range t.Cells {
		for _, text := range []string{c.RowHeader, c.ColHeader, c.Text} {
			if !seen[text] {
				seen[text], out = true, append(out, At{Page: 1, Text: text})
			}
		}
	}
	return out
}

// Withheld refuses a message that carries text of the library beyond the
// copies. It says where that text is from, so the researcher can list it.
func (r *Reader) Withheld(message string, copies []Visible) error {
	sent := windows(message)
	may := map[string]bool{}
	full := map[File]bool{}
	for _, v := range copies {
		s, err := r.Source(v.Source)
		if err != nil {
			return err
		}
		full[s.File] = full[s.File] || v.Level == "full"
		permitted := append([]string{v.Title, v.Venue, v.DOI}, v.Authors...)
		for _, p := range v.Passages {
			permitted = append(permitted, p.Quote)
		}
		for _, text := range permitted {
			for w := range windows(text) {
				may[w] = true
			}
			may[plain(text)] = true
		}
	}
	seen := map[File]bool{}
	sources, err := r.every("source")
	if err != nil {
		return err
	}
	whole := " " + plain(message) + " "
	for _, o := range sources {
		s, err := refs.Read[Source](o)
		if err != nil {
			return err
		}
		if full[s.File] || seen[s.File] {
			continue
		}
		seen[s.File] = true
		t, err := r.store.Reading(r.Study, s.File)
		if err != nil {
			return err
		}
		for _, at := range append(t.places(), t.tabled()...) {
			if carries(whole, sent, may, at.Text) {
				return refuse(fmt.Sprintf("withheld_text:%s:%d:%d", o.Ref.ID, at.Page, at.Paragraph))
			}
		}
	}
	return r.withheldScans(copies, func(text string) bool { return carries(whole, sent, may, text) })
}

// withheldScans covers what the researcher typed from pages without a text.
func (r *Reader) withheldScans(copies []Visible, carried func(string) bool) error {
	all, err := r.every("passage")
	if err != nil {
		return err
	}
	for _, o := range all {
		p, err := refs.Read[Passage](o)
		if err != nil {
			return err
		}
		listed := slices.ContainsFunc(copies, func(v Visible) bool { return v.Source == p.Source && v.Level == "full" })
		if p.Corrected != nil && !listed && carried(p.Corrected.Text) {
			return refuse(fmt.Sprintf("withheld_text:%s:%d", p.Source.ID, p.Loc.Page))
		}
	}
	return nil
}

// plain folds case, width and white space, and drops punctuation.
func plain(s string) string {
	fields := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.Is(unicode.Cf, r)
	})
	return strings.Map(func(r rune) rune {
		if r >= 0xff01 && r <= 0xff5e {
			return r - 0xfee0
		}
		return r
	}, strings.Join(fields, " "))
}

// A window is the shortest text from its start that is long enough to be
// recognised as a quote: eight Chinese characters, or about six English words.
const window = 32

func weight(r rune) int {
	if unicode.Is(unicode.Han, r) {
		return 4
	}
	return 1
}

// windows lists every window of a text. Equal texts have equal windows, however
// they are cut out of a longer one.
func windows(s string) map[string]bool {
	text := []rune(strings.ReplaceAll(plain(s), " ", ""))
	out := map[string]bool{}
	end, sum := 0, 0
	for i := range text {
		for end < len(text) && sum < window {
			sum += weight(text[end])
			end++
		}
		if sum < window {
			break
		}
		out[string(text[i:end])] = true
		sum -= weight(text[i])
	}
	return out
}

// carries reports whether a message holds text of a paragraph that it may not.
// A paragraph too short for a window has to appear whole, and one short word
// such as a heading is nobody's text.
func carries(message string, sent, may map[string]bool, paragraph string) bool {
	list := windows(paragraph)
	for w := range list {
		if sent[w] && !may[w] {
			return true
		}
	}
	text := plain(paragraph)
	total := 0
	for _, r := range text {
		total += weight(r)
	}
	if len(list) > 0 || may[text] || total < window/2 {
		return false
	}
	return strings.Contains(message, " "+text+" ") || strings.ContainsFunc(text, func(r rune) bool { return weight(r) > 1 }) && strings.Contains(message, text)
}
