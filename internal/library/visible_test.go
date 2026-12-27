package library

import (
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestVisible(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	const coef, other = "Delay coefficient 0.42.", "Response scale: expected reply."
	article := l.source["s2"]
	listed := []Allowed{{article, "passages", []refs.Ref{l.passage["coef"]}}}
	see := func(grant []Allowed, channel string) (out []Visible, err error) {
		err = l.Read(study, func(r *Reader) (err error) { out, err = r.Visible(grant, channel); return err })
		return out, err
	}
	open := func(full bool, base int) refs.Ref {
		s := decode[Source](t, l.latest(t, "source", "s6"))
		o, err := l.AddSource(study, me, SourceRequest{l.head("s6", base), Article{Title: "s6", Edition: "other", File: s.File, AllowFullEgress: full}})
		must(t, err)
		return o.Ref
	}
	free := open(true, 1)

	// The lower of the two levels decides.
	for _, c := range []struct{ level, channel, want string }{
		{"metadata", "full", "metadata"}, {"passages", "summary", "metadata"}, {"passages", "excerpt", "passages"},
		{"passages", "full", "passages"}, {"full", "excerpt", "passages"}, {"full", "full", "full"}, {"full", "none", ""},
	} {
		got, err := see([]Allowed{{free, c.level, nil}}, c.channel)
		must(t, err)
		if c.want == "" {
			if len(got) != 0 {
				t.Error("a closed channel carries", got)
			}
			continue
		}
		if got[0].Level != c.want || (len(got[0].Text) > 0) != (c.want == "full") {
			t.Errorf("%+v gave %+v", c, got)
		}
	}
	copies, err := see(listed, "excerpt")
	must(t, err)
	if len(copies[0].Passages) != 1 || copies[0].Passages[0].Quote != coef || len(copies[0].Text) != 0 {
		t.Fatalf("%+v", copies)
	}
	if copies, err := see(listed, "summary"); err != nil || len(copies[0].Passages) != 0 {
		t.Fatal(copies, err)
	}

	for name, grant := range map[string][]Allowed{
		"full":     {{article, "full", nil}},
		"level":    {{article, "all", nil}},
		"passage":  {{l.source["s1"], "passages", []refs.Ref{l.passage["coef"]}}},
		"revoked":  {{open(true, 2), "full", nil}},
		"revoked2": {{open(false, 3), "full", nil}},
	} {
		if _, err := see(grant, "full"); err == nil {
			t.Error("gave", name)
		}
	}
	if _, err := see(listed, "public"); err == nil {
		t.Error("unknown channel")
	}

	// A message may only repeat what is listed.
	carry := func(message string, copies []Visible) error {
		return l.Read(study, func(r *Reader) error { return r.Withheld(message, copies) })
	}
	must(t, carry("请比较："+coef+" 与你的看法", copies))
	must(t, carry("Response time is a scale we expected to reply to.", copies))
	for name, message := range map[string]string{
		"paragraph": "另见 " + other,
		"folded":    "另见 response SCALE\n expected   reply",
		"chinese":   "受访者说：我從來不在意回覆速度",
		"cut":       "同頁同時測量，固定先問溫",
	} {
		err := carry(message, copies)
		if err == nil || !strings.Contains(err.Error(), "withheld_text") {
			t.Error("carried", name, err)
		}
	}
	// Tables and earlier readings of a picture are text of the library too.
	l.write(t, "tabled", 0, []byte("<table><tr><th>项目<th>受访者原话摘录<tr><th>第一位受访者<td>等待时总觉得被忽视</table>"), "html", "other")
	for base, typed := range []string{"图上先读成这句长话", "图上后来读成另一句"} {
		_, err := l.AddPassage(study, me, PassageRequest{l.head("typed", base), Excerpt{Source: l.source["s7"], Loc: Loc{Page: 1}, Quote: "图", Span: Span{0, 1}, Corrected: &Corrected{typed}}})
		must(t, err)
	}
	for _, message := range []string{"等待时总觉得被忽视", "见受访者原话摘录", "如第一位受访者", "图上先读成这句长话", "图上后来读成另一句"} {
		if err := carry("另见 "+message, copies); err == nil {
			t.Error("carried", message)
		}
	}
	whole, err := see([]Allowed{{free, "full", nil}}, "full")
	if err == nil {
		t.Fatal("the later version took the permission back", whole)
	}

	// A grant that was given before a correction is refused as a whole.
	l.correct(t, 0)
	_, err = see(listed, "excerpt")
	refused(t, err, "passage_affected")
	_, err = l.SetStatus(study, me, StatusRequest{"all", "s2", new(l.source["s2"]), Retracted, "理由", Affected{All: true}})
	must(t, err)
	_, err = see([]Allowed{{article, "metadata", nil}}, "excerpt")
	refused(t, err, "source_retracted")
}
