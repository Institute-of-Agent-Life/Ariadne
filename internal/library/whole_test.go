package library

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// members calls fn with the way to each member in a JSON text, at any depth.
func members(x any, at []any, fn func([]any)) {
	switch x := x.(type) {
	case map[string]any:
		for name, member := range x {
			way := append(slices.Clone(at), name)
			fn(way)
			members(member, way, fn)
		}
	case []any:
		for i, member := range x {
			members(member, append(slices.Clone(at), i), fn)
		}
	}
}

// Without any one of its members, or with null instead of it, a record is damage. The
// few that can be null are the ones that the researcher may leave open, and those
// that can be gone are only written if there is something to say.
func TestEveryMemberIsNeeded(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	a, b := l.claim["effect"], l.claim["survey"]
	rows := []AlignedRow{}
	for _, d := range dimensions {
		rows = append(rows, AlignedRow{d, []AlignedCell{{a, "甲", "same", []refs.Ref{l.passage["coef"]}}, {b, "乙", "unknown", nil}}})
	}
	_, err := l.SaveAlignment(study, me, AlignmentRequest{l.head("a", 0), Alignment{[]refs.Ref{a, b}, rows, []Conflict{{"仍相反", []refs.Ref{a, b}}}}})
	must(t, err)
	note := l.notice(t, true)
	_, err = l.SaveIdea(study, me, IdeaRequest{l.head("i", 0), Idea{Text: "想法", Anchor: note}})
	must(t, err)
	l.direct(t, 0, plan(note))
	_, err = l.AddEvidence(study, me, EvidenceRequest{l.head("d", 1), "o", Cite{a, Parts{Passages: []int{0}}}, "a", "看过原文"})
	must(t, err)
	search, _, _ := l.desk(t)
	out, err := search.Run(t.Context(), study, me, SearchRequest{"q", Query{"fixture", "psychology", "reply", nil}})
	must(t, err)
	_, err = l.SaveScreening(study, me, ScreeningRequest{l.head(out.Job, 0), []Screened{{0, "include", "同一人群"}}})
	must(t, err)
	s, _ := script()
	l.quote(t, "cell", Excerpt{Source: l.source["s5"], Loc: Loc{Page: 1, Table: &s.Literature.Cell.CellAt}, Quote: s.Literature.Cell.Text, Span: Span{0, 5}})
	l.amend(t, "s2", "coef")
	open := l.reviews(t)
	must(t, l.settle(t, open[0].Target, Revised, Parts{Passages: []int{}, Statistics: []int{}}, open[0].Seq))

	type record struct {
		raw  []byte
		read func([]byte) error
	}
	records := map[string]record{}
	add := func(name string, raw []byte, read func([]byte) error) { records[name] = record{raw, read} }
	must(t, l.Read(study, func(r *Reader) error {
		for _, kind := range []string{"source", "passage", "claim", "alignment", "start", "idea", "direction", "search", "screening"} {
			var list []refs.Object
			if kind == "search" || kind == "screening" { // they have the name of the job
				o, err := r.Latest(kind, out.Job)
				must(t, err)
				list = append(list, o)
			} else {
				list, err = r.every(kind)
				must(t, err)
			}
			if len(list) == 0 {
				t.Fatal("there is no", kind)
			}
			for _, o := range list {
				add(fmt.Sprint(kind, " ", o.Ref.ID, o.Ref.Version), o.Content, func(b []byte) error { return Whole(refs.Object{Ref: o.Ref, Content: b}) })
			}
		}
		log, err := r.Lines("status", "s2")
		must(t, err)
		add("status", log[0], func(b []byte) error { _, err := read[StatusLine](b); return err })
		log, err = r.Lines("review", refs.Sole)
		must(t, err)
		add("opened", log[0], func(b []byte) error { _, err := read[ReviewLine](b); return err })
		add("settled", log[len(log)-1], func(b []byte) error { _, err := read[ReviewLine](b); return err })
		return nil
	}))
	for _, id := range []string{"s2", "s5", "s7"} {
		file := l.file(t, l.source[id])
		name := filepath.Join(l.dir, "library", study.Dir(), textName(file))
		raw, err := os.ReadFile(name)
		must(t, err)
		add("text "+id, raw, func(b []byte) error {
			t, err := refs.Exact[Text](b)
			if err == nil && !t.whole(file.Kind) {
				err = refs.ErrDamaged
			}
			return err
		})
	}
	must(t, l.Journal.Read(study, refs.Everything(), func(v *refs.View) error {
		all, err := v.Decisions("", "")
		must(t, err)
		for _, d := range all {
			o, err := v.Resolve(d.Ref)
			must(t, err)
			add("decision of "+d.Kind, o.Content, func(b []byte) error {
				_, err := refs.ReadDecision(refs.Object{Ref: o.Ref, Content: b})
				return err
			})
		}
		return nil
	}))

	missed := map[string]bool{}
	for name, x := range records {
		must(t, x.read(x.raw))
		kind, _, _ := strings.Cut(name, " ")
		var whole any
		must(t, json.Unmarshal(x.raw, &whole))
		members(whole, nil, func(way []any) {
			for _, gone := range []bool{true, false} {
				var text any
				must(t, json.Unmarshal(x.raw, &text))
				at, last := text, way[len(way)-1].(string)
				said := []string{}
				for _, step := range way[:len(way)-1] {
					switch step := step.(type) {
					case string:
						at = at.(map[string]any)[step]
						said = append(said, step)
					case int:
						at = at.([]any)[step]
					}
				}
				holder := at.(map[string]any)
				what := "without "
				if gone {
					delete(holder, last)
				} else if what = "null as "; holder[last] == nil {
					continue // so it was written
				} else {
					holder[last] = nil
				}
				raw, err := json.Marshal(text)
				must(t, err)
				if x.read(raw) == nil {
					missed[kind+" "+what+strings.Join(append(said, last), ".")] = true
				}
			}
		})
	}
	got := []string{}
	for x := range missed {
		got = append(got, x)
	}
	slices.Sort(got)
	want := []string{
		// What the researcher may leave open is null.
		"direction null as explanations.predictions", "direction null as next_test.observations", "direction null as observations.evidence.parts.passages",
		// The text says otherwise, so Reader.Passage finds them.
		"passage null as corrected", "passage null as loc.table", "passage null as table_check",
		// Of a claim that has to be written again nothing is kept.
		"settled null as keep.passages", "settled null as keep.statistics",
		// Earlier writes left them like this.
		"source null as authors", "source null as relations",
	}
	// The value of a decision belongs to its matter, and is kept as it came.
	got = slices.DeleteFunc(got, func(x string) bool { return strings.HasPrefix(x, "decision ") && strings.Contains(x, " value") })
	if !slices.Equal(got, want) {
		t.Errorf("these are not missed:\n%s", strings.Join(got, "\n"))
	}
}

// Without authors and relations a source is stored with empty lists. One that an
// earlier write left with null is still read, and its request still gets it back.
func TestSourceWithoutAuthors(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	sha, err := l.AddFile(study, me, []byte("甲"))
	must(t, err)
	q := SourceRequest{l.head("s", 0), Article{Title: "甲", Edition: "other", File: File{sha, "text"}}}
	o, err := l.AddSource(study, me, q)
	must(t, err)
	if text := string(o.Content); !strings.Contains(text, `"authors":[]`) || !strings.Contains(text, `"relations":[]`) {
		t.Error(text)
	}
	stored, err := os.ReadFile(filepath.Join(l.dir, "library", study.Dir(), "sources", "s", "v1.json"))
	must(t, err)
	equal(t, string(stored), string(o.Content))

	q.Head = l.head("old", 0)
	old, err := l.put(study, me, q.Head, "source", q, func(*Reader) (any, error) {
		return Source{Schema: "ariadne.source/v1", Article: q.Article, Extraction: Extraction{"text", ""}}, nil
	})
	must(t, err)
	if text := string(old.Content); !strings.Contains(text, `"authors":null`) || !strings.Contains(text, `"relations":null`) {
		t.Fatal(text)
	}
	again, err := l.AddSource(study, me, q)
	must(t, err)
	equal(t, again, old)
	must(t, l.Read(study, func(r *Reader) error {
		_, err := r.Source(old.Ref)
		must(t, err)
		w, err := r.Works()
		equal(t, w.Articles, 2)
		return err
	}))
}
