package library

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func (l *lab) begin(t testing.TB, base int, q StartRequest) refs.Object {
	t.Helper()
	q.RequestID, q.BaseVersion = l.head("start", base).RequestID, base
	o, err := l.SaveStart(study, me, q)
	must(t, err)
	return o
}

func TestP10_R01_02_Start(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	s, err := script()
	must(t, err)
	text := s.Story.Starts.Question.Original
	root := l.begin(t, 0, StartRequest{Kind: "question", Original: text})
	l.begin(t, 1, StartRequest{Kind: "question", Original: text, Question: &Question{Subject: new("应聘者")}})

	again := open(t, l.dir)
	again.HasRuns = func(s refs.Study) (bool, error) { return s != study, nil }
	list, left, err := again.Starts()
	must(t, err)
	equal(t, list, []Listed{{study, root.Ref, text, false}})
	if len(left) != 0 {
		t.Fatal(left)
	}

	_, err = l.SaveStart(refs.Study{ID: "empty", Synthetic: true}, me, StartRequest{RequestID: "r"})
	is(t, err, refs.ErrInvalid)
	list, _, err = l.Starts()
	must(t, err)
	if len(list) != 1 {
		t.Fatal("an empty start made a study", list)
	}
}

// What is wrong with one study is said of that study. The others are listed, also
// the one with the same id that is of the other kind.
func TestStartsApart(t *testing.T) {
	t.Parallel()
	bad, twin, other := refs.Study{ID: "a", Synthetic: true}, refs.Study{ID: "a"}, refs.Study{ID: "b", Synthetic: true}
	write := func(text string) func(*testing.T, *lab, string) {
		return func(t *testing.T, _ *lab, file string) { must(t, os.WriteFile(file, []byte(text), 0600)) }
	}
	for name, spoil := range map[string]func(*testing.T, *lab, string){
		"cut off":      write(`{"kind":"question","orig`),
		"empty file":   write(""),
		"null":         write("null"),
		"no member":    write("{}"),
		"null members": write(`{"kind":null,"original":null,"question":null,"phenomenon":null,"literature":null,"data":null,"wordings":null}`),
		"no version":   func(t *testing.T, _ *lab, file string) { must(t, os.Remove(file)) },
		"no first one": func(t *testing.T, _ *lab, file string) {
			must(t, os.Rename(file, filepath.Join(filepath.Dir(file), "v2.json")))
		},
		"a folder": func(t *testing.T, _ *lab, file string) { must(t, os.Remove(file)); must(t, os.Mkdir(file, 0700)) },
		"unknown runs": func(t *testing.T, l *lab, _ string) {
			l.HasRuns = func(s refs.Study) (bool, error) {
				if s == bad {
					return false, errors.New("unreadable")
				}
				return true, nil
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := fresh(t)
			for i, s := range []refs.Study{bad, twin, other} {
				_, err := l.SaveStart(s, me, StartRequest{RequestID: fmt.Sprint(i), Kind: "question", Original: "合成问题"})
				must(t, err)
			}
			spoil(t, l, filepath.Join(l.dir, "starts", bad.Dir(), "v1.json"))
			list, left, err := l.Starts()
			must(t, err)
			if len(list) != 2 || !slices.ContainsFunc(list, func(x Listed) bool { return x.Study == twin }) || !slices.ContainsFunc(list, func(x Listed) bool { return x.Study == other }) {
				t.Errorf("%+v", list)
			}
			if len(left) != 1 || left[0].Study != bad || left[0].Err == nil {
				t.Errorf("%+v", left)
			}
		})
	}
	t.Run("no list of studies", func(t *testing.T) {
		l := fresh(t)
		must(t, os.WriteFile(filepath.Join(l.dir, "starts"), nil, 0600))
		if list, left, err := l.Starts(); err == nil {
			t.Fatal(list, left)
		}
	})
}

func TestStartKinds(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	s, _ := script()
	var q StartRequest
	q.Kind = "literature"
	for _, id := range s.Story.Starts.Literature.Sources {
		q.Literature = append(q.Literature, Reading{l.source[id]})
	}
	l.begin(t, 0, q)
	list, _, err := l.Starts()
	must(t, err)
	if list[0].Text != s.Story.Starts.Literature.Sources[0] {
		t.Fatal(list)
	}

	other := refs.Study{ID: "files", Synthetic: true}
	file := Named{"数据/a.csv", 3, fs.Hash([]byte("a"))}
	o, err := l.AddFiles(other, me, FilesRequest{"r1", 0, []Named{file}})
	must(t, err)
	if x := decode[Start](t, o); x.Kind != "data" || x.Data[0].Status != "not_parsed" {
		t.Fatalf("%+v", x)
	}
	file.SHA256 = fs.Hash([]byte("b"))
	o, err = l.AddFiles(other, me, FilesRequest{"r2", 1, []Named{file, {"b.csv", 1, file.SHA256}}})
	must(t, err)
	if x := decode[Start](t, o); len(x.Data) != 2 || x.Data[0].SHA256 != file.SHA256 {
		t.Fatalf("%+v", x)
	}
	for name, bad := range map[string]StartRequest{
		"no literature": {Kind: "literature"},
		"no data":       {Kind: "data"},
		"no words":      {Kind: "question", Original: " "},
		"no kind":       {Original: "甲"},
		"claim":         {Kind: "literature", Literature: []Reading{{l.claim["effect"]}}},
		"outside":       {Kind: "data", Data: []Named{{"../a", 1, file.SHA256}}},
		"digest":        {Kind: "data", Data: []Named{{"a", 1, "x"}}},
	} {
		bad.RequestID = "bad"
		if _, err := l.SaveStart(refs.Study{ID: "bad", Synthetic: true}, me, bad); err == nil {
			t.Error("accepted", name)
		}
	}
	_, err = l.SaveStart(refs.Study{ID: "bad", Synthetic: true}, me, StartRequest{RequestID: "bad", Kind: "literature", Literature: []Reading{{l.source["s1"]}}})
	is(t, err, refs.ErrStudy)
}

func TestP10_R04_01_Question(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	s, _ := script()
	q := s.Story.Starts.Question
	x := decode[Start](t, l.begin(t, 0, StartRequest{Kind: "question", Original: q.Original, Question: q.Question}))
	if x.Original != q.Original || *x.Question != (Question{}) {
		t.Fatalf("%+v", x)
	}
	part := &Question{TimeOrder: new("先回复后录用")}
	x = decode[Start](t, l.begin(t, 1, StartRequest{Kind: "question", Original: q.Original, Question: part}))
	if x.Original != q.Original || *x.Question.TimeOrder != *part.TimeOrder || x.Question.Subject != nil {
		t.Fatalf("%+v", x)
	}
	_, err := l.SaveStart(study, me, StartRequest{RequestID: "r", BaseVersion: 2, Kind: "question", Original: "改写过的问题"})
	refused(t, err, "original_changed")
}

// notice saves the observation of the script and completes it when asked to.
func (l *lab) notice(t testing.TB, complete bool) refs.Ref {
	t.Helper()
	s, _ := script()
	p := s.Story.Starts.Phenomenon
	o := l.begin(t, 0, StartRequest{Kind: "phenomenon", Original: p.Original, Phenomenon: &Observed{Falsifiers: p.Falsifiers}})
	if complete {
		d := s.Story.Direction
		o = l.begin(t, 1, StartRequest{Kind: "phenomenon", Original: p.Original, Phenomenon: &Observed{Scene: d.Scene, Falsifiers: d.Falsifiers}})
	}
	return o.Ref
}

// plan is the direction of the script: two explanations that expect opposite
// signs of one observation.
func plan(phenomenon refs.Ref) Plan {
	s, _ := script()
	d := s.Story.Direction
	p := Plan{Phenomenon: phenomenon, StopWhen: d.Stop_When, Searched: []RefOrText{{Text: "fixture"}}, NextTest: NextTest{What: d.Next_Test}}
	for i, text := range d.Explanations {
		p.Explanations = append(p.Explanations, Explanation{ID: string(rune('a' + i)), Text: text})
	}
	for text, expected := range d.Predictions {
		p.Observations = append(p.Observations, Watch{"o", text, "pending"})
		p.NextTest.Observations = []string{"o"}
		for i, sign := range expected {
			p.Explanations[i].Predictions = []Prediction{{"o", sign}}
		}
	}
	return p
}

func (l *lab) direct(t testing.TB, base int, p Plan) refs.Object {
	t.Helper()
	o, err := l.SaveDirection(study, me, DirectionRequest{l.head("d", base), p})
	must(t, err)
	return o
}

func (l *lab) outlook(t testing.TB, d Direction) (out Outlook) {
	t.Helper()
	must(t, l.Read(study, func(r *Reader) (err error) { out, err = r.Outlook(d); return err }))
	return out
}

func TestP10_R04_02_Observation(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	note := l.notice(t, false)
	_, err := l.SaveDirection(study, me, DirectionRequest{l.head("d", 0), plan(note)})
	refused(t, err, "phenomenon_incomplete")

	s, _ := script()
	original := s.Story.Starts.Phenomenon.Original
	// Without something that could contradict it, it is still a note.
	half := l.begin(t, 1, StartRequest{Kind: "phenomenon", Original: original, Phenomenon: &Observed{Scene: "选择页", Falsifiers: []string{" "}}})
	_, err = l.SaveDirection(study, me, DirectionRequest{l.head("d", 0), plan(half.Ref)})
	refused(t, err, "phenomenon_incomplete")

	whole := l.begin(t, 2, StartRequest{Kind: "phenomenon", Original: original, Phenomenon: &Observed{Scene: "选择页", Falsifiers: s.Story.Direction.Falsifiers}})
	if x := decode[Start](t, whole); x.Phenomenon.State != Complete || x.Phenomenon.Observation != original {
		t.Fatalf("%+v", x.Phenomenon)
	}
	l.direct(t, 0, plan(whole.Ref))
}

// What is asked is not what was seen, and files alone show nothing.
func TestObservationIsNeeded(t *testing.T) {
	t.Parallel()
	for name, q := range map[string]StartRequest{
		"question": {Kind: "question", Original: "回复会影响录用吗？"},
		"data":     {Kind: "data", Data: []Named{{"a.csv", 1, fs.Hash(nil)}}},
	} {
		l := fresh(t)
		seen := Observed{Scene: "选择页", Falsifiers: []string{"自行选择也抱怨"}}
		q.Phenomenon = &seen
		o := l.begin(t, 0, q)
		if x := decode[Start](t, o); x.Phenomenon.State != Note || x.Phenomenon.Observation != "" {
			t.Errorf("%s: %+v", name, x.Phenomenon)
		}
		_, err := l.SaveDirection(study, me, DirectionRequest{l.head("d", 0), plan(o.Ref)})
		refused(t, err, "phenomenon_incomplete")
		seen.Observation = "有人抱怨被代选"
		q.Phenomenon = &seen
		o = l.begin(t, 1, q)
		if x := decode[Start](t, o); x.Phenomenon.State != Complete || x.Original != q.Original {
			t.Errorf("%s: %+v", name, x)
		}
		l.direct(t, 0, plan(o.Ref))
	}
}

// What nobody wrote may change what the rest means, so the record is not shown as sound.
func TestWholeKnowsEveryMember(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	o := l.begin(t, 0, StartRequest{Kind: "question", Original: "回复会影响录用吗？"})
	must(t, Whole(o))
	o.Content = append(bytes.TrimSuffix(bytes.TrimSpace(o.Content), []byte("}")), `,"extra":1}`...)
	is(t, Whole(o), refs.ErrDamaged)
}

// What is stored as complete, but is not, is damaged and gives no direction.
func TestCompleteHasEverything(t *testing.T) {
	t.Parallel()
	words, against := "有人抱怨被代选", []string{"自行选择也抱怨"}
	for name, c := range map[string]struct {
		seen  Observed
		state string
		sound bool // as a stored start
		ok    bool // for a direction
	}{
		"whole":              {Observed{"选择页", words, against}, Complete, true, true},
		"no scene":           {Observed{" ", words, against}, Complete, false, false},
		"no observation":     {Observed{"选择页", "", against}, Complete, false, false},
		"no falsifiers":      {Observed{"选择页", words, []string{}}, Complete, false, false},
		"a blank falsifier":  {Observed{"选择页", words, []string{" "}}, Complete, false, false},
		"a note may lack it": {Observed{"", words, []string{}}, Note, true, false},
	} {
		l := fresh(t)
		x := Start{Kind: "phenomenon", Original: words, Phenomenon: &Phenomenon{c.seen, c.state}, Wordings: []Wording{}}
		o, err := l.put(study, me, l.head(refs.Sole, 0), "start", x, func(*Reader) (any, error) { return x, nil })
		must(t, err)
		if err := Whole(o); (err == nil) != c.sound {
			t.Errorf("%s: %v", name, err)
		}
		if _, err = l.SaveDirection(study, me, DirectionRequest{l.head("d", 0), plan(o.Ref)}); c.ok {
			must(t, err)
		} else if c.sound {
			refused(t, err, "phenomenon_incomplete")
		} else {
			is(t, err, refs.ErrDamaged)
		}
	}
}

func TestP10_R03_04_Idea(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	note := l.notice(t, true)
	first, err := l.Journal.Resolve(note)
	must(t, err)
	l.begin(t, 2, StartRequest{Kind: "phenomenon", Original: decode[Start](t, first).Original})
	words := "是不是价格导致的？"
	o, err := l.SaveIdea(study, me, IdeaRequest{l.head("i", 0), Idea{Text: words, Anchor: note}})
	must(t, err)
	if x := decode[Idea](t, o); x != (Idea{words, note, "", "unspecified"}) {
		t.Fatalf("%+v", x)
	}
	// Choosing a kind later keeps the words and the version they are about.
	_, err = l.SaveIdea(study, me, IdeaRequest{l.head("i", 1), Idea{Text: words, Anchor: note, Kind: "ask"}})
	must(t, err)
	_, err = l.SaveIdea(study, me, IdeaRequest{l.head("i", 2), Idea{Text: "价格导致的", Anchor: note, Kind: "propose"}})
	refused(t, err, "original_changed")
	_, err = l.SaveIdea(study, me, IdeaRequest{l.head("i", 2), Idea{Text: words, Anchor: note, Kind: "start"}})
	is(t, err, refs.ErrInvalid)

	// Nothing else came of it.
	must(t, l.Journal.Read(study, []refs.Lock{refs.Library, refs.Models}, func(v *refs.View) error {
		for _, kind := range []string{"model", "construct", "direction", "claim", "experiment"} {
			if ids, err := v.IDs(kind); err != nil || len(ids) > 0 {
				t.Error(kind, ids, err)
			}
		}
		return nil
	}))
}

func TestP10_R03_06_Direction(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	phenomenon := l.notice(t, true)
	p := plan(phenomenon)
	d := decode[Direction](t, l.direct(t, 0, p))
	equal(t, d.Explanations, p.Explanations)
	if d.StopWhen != p.StopWhen || len(d.Observations[0].Evidence) != 0 {
		t.Fatalf("%+v", d)
	}
	for name, c := range map[string]struct {
		change func(*Plan)
		err    error
	}{
		"no stop":            {func(p *Plan) { p.StopWhen = "" }, refs.ErrInvalid},
		"no explanation":     {func(p *Plan) { p.Explanations = nil }, refs.ErrInvalid},
		"same id":            {func(p *Plan) { p.Explanations[1].ID = "a" }, refs.ErrInvalid},
		"unknown prediction": {func(p *Plan) { p.Explanations[0].Predictions[0].Observation = "x" }, refs.ErrInvalid},
		"unknown sign":       {func(p *Plan) { p.Explanations[0].Predictions[0].Expected = "up" }, refs.ErrInvalid},
		"unknown test":       {func(p *Plan) { p.NextTest.Observations = []string{"x"} }, refs.ErrInvalid},
		"other study":        {func(p *Plan) { p.Phenomenon.Study.ID = "x" }, refs.ErrStudy},
	} {
		bad := plan(phenomenon)
		c.change(&bad)
		if _, err := l.SaveDirection(study, me, DirectionRequest{l.head("bad", 0), bad}); err == nil {
			t.Error("accepted", name)
		} else {
			is(t, err, c.err)
		}
	}
	p = plan(phenomenon)
	p.Searched = nil
	_, err := l.SaveDirection(study, me, DirectionRequest{l.head("bad", 0), p})
	refused(t, err, "searched_missing")
}

func TestP10_R18_02_Empty(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.HasRuns = func(refs.Study) (bool, error) { return false, nil }
	if list, left, err := l.Starts(); err != nil || len(list)+len(left) != 0 {
		t.Fatal(list, left, err)
	}
	d := decode[Direction](t, l.direct(t, 0, plan(l.notice(t, true))))
	if out := l.outlook(t, d); !out.Competing || !out.Undecided {
		t.Fatalf("%+v", out)
	}
	if list, left, err := l.Starts(); err != nil || len(list) != 1 || len(left) != 0 || list[0].HasRuns {
		t.Fatal(list, left, err)
	}
}

func TestP10_R04_12_Prediction(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	s, _ := script()
	want := s.Expected.Story.Direction
	phenomenon := l.notice(t, true)
	p := plan(phenomenon)
	p.Observations[0].Measurable = "yes"
	o := l.direct(t, 0, p)
	d := decode[Direction](t, o)
	out := l.outlook(t, d)
	if (out.Theory["o"] == Distinguishes) != want.Distinguishes || out.Undecided != want.Both || len(out.Supported) != len(want.Supported) || len(out.NextTest) != 0 {
		t.Fatalf("%+v", out)
	}

	judge := func(base int, ref refs.Ref, favors string) (Direction, error) {
		o, err := l.AddEvidence(study, me, EvidenceRequest{l.head("d", base), "o", Cite{ref, Parts{[]int{0}, nil}}, favors, "读过原文"})
		if err != nil {
			return Direction{}, err
		}
		return decode[Direction](t, o), nil
	}
	// A draft is no evidence, and neither is a passage alone.
	draft := l.draft(t, "draft", 0, statement("descriptive", l.cite("support", "other")...))
	_, err := judge(1, draft.Ref, "a")
	refused(t, err, "not_adopted")
	_, err = judge(1, l.passage["other"], "a")
	is(t, err, refs.ErrKind)
	_, err = judge(1, l.claim["mixed"], "z")
	is(t, err, refs.ErrInvalid)

	d, err = judge(1, l.claim["effect"], Neither)
	must(t, err)
	if out = l.outlook(t, d); !out.Undecided {
		t.Fatal("a finding that favors neither decided", out)
	}
	d, err = judge(2, l.claim["survey"], "a")
	must(t, err)
	if out = l.outlook(t, d); out.Undecided || strings.Join(out.Supported, "") != "a" {
		t.Fatalf("%+v", out)
	}
	d, err = judge(3, l.claim["mixed"], "b")
	must(t, err)
	if out = l.outlook(t, d); strings.Join(out.Supported, "") != "ab" {
		t.Fatalf("both findings count %+v", out)
	}
	// A later judgment of the same finding replaces the earlier one.
	d, err = judge(4, l.claim["survey"], "b")
	must(t, err)
	if out = l.outlook(t, d); len(d.Observations[0].Evidence) != 3 || strings.Join(out.Supported, "") != "b" {
		t.Fatalf("%+v", out)
	}
	_, err = judge(4, l.claim["survey"], "a")
	if stale, ok := err.(*refs.Stale); !ok || stale.Latest.Ref.Version != 5 {
		t.Fatal(err)
	}

	// A new version keeps the evidence of an observation, but not under other words.
	d = decode[Direction](t, l.direct(t, 5, p))
	if len(d.Observations[0].Evidence) != 3 {
		t.Fatal("evidence was lost")
	}
	p.Explanations[1].Text = "另一种解释"
	d = decode[Direction](t, l.direct(t, 6, p))
	if len(d.Observations[0].Evidence) != 0 {
		t.Fatalf("evidence moved to another explanation %+v", d.Observations[0].Evidence)
	}
	_, err = judge(7, l.claim["survey"], "a")
	must(t, err)
	p.Observations[0].Text = "另一个观测"
	d = decode[Direction](t, l.direct(t, 8, p))
	if len(d.Observations[0].Evidence) != 0 {
		t.Fatal("evidence moved to another observation")
	}

	// What an explanation cites is judged like any other evidence.
	q := plan(phenomenon)
	q.Explanations[0].Support = []Cite{{Ref: l.passage["other"]}, {l.claim["mixed"], Parts{[]int{0}, nil}}}
	q.Explanations[1].Against = []Cite{{draft.Ref, Parts{[]int{0}, nil}}}
	o, err = l.SaveDirection(study, me, DirectionRequest{l.head("d-cites", 0), q})
	must(t, err)
	equal(t, l.outlook(t, decode[Direction](t, o)).Unusable, []Unusable{{"b", draft.Ref, []string{"not_adopted"}}})
	l.correct(t, 0)
	equal(t, l.outlook(t, decode[Direction](t, o)).Unusable, []Unusable{{"a", l.claim["mixed"], []string{"review_open", "passage_affected"}}, {"b", draft.Ref, []string{"not_adopted"}}})
	q.Explanations[0].Support[0].Ref = l.source["s2"]
	_, err = l.SaveDirection(study, me, DirectionRequest{l.head("d-cites", 1), q})
	is(t, err, refs.ErrInvalid)

	// What does not differ, or is not known, cannot tell them apart.
	for sign, theory := range map[string]string{"+": Shared, "?": Unknown} {
		q := plan(phenomenon)
		q.Explanations[1].Predictions[0].Expected = sign
		o, err := l.SaveDirection(study, me, DirectionRequest{l.head("d-"+theory, 0), q})
		must(t, err)
		out := l.outlook(t, decode[Direction](t, o))
		if out.Theory["o"] != theory || strings.Join(out.NextTest, ",") != "cannot_distinguish,measure_first" {
			t.Errorf("%s %+v", sign, out)
		}
	}
}

// A judgment answers one question. When the explanations predict something else
// under the same words, the researcher has to judge again.
func TestJudgmentScope(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	first := l.notice(t, true)
	base := func() Plan {
		p := plan(first)
		p.Observations[0].Measurable = "yes"
		return p
	}
	swapped := base()
	a, b := &swapped.Explanations[0], &swapped.Explanations[1]
	a.Predictions, b.Predictions = b.Predictions, a.Predictions
	judge := func(t *testing.T, id string, base int) Direction {
		t.Helper()
		o, err := l.AddEvidence(study, me, EvidenceRequest{l.head(id, base), "o", Cite{l.claim["survey"], Parts{[]int{0}, nil}}, "a", "读过原文"})
		must(t, err)
		return decode[Direction](t, o)
	}
	begun := func(base int, scene string) refs.Ref {
		s, _ := script()
		return l.begin(t, base, StartRequest{Kind: "phenomenon", Original: s.Story.Starts.Phenomenon.Original, Phenomenon: &Observed{Scene: scene, Falsifiers: s.Story.Direction.Falsifiers}}).Ref
	}
	s, _ := script()
	reworded := begun(2, s.Story.Direction.Scene)
	elsewhere := begun(3, "另一个页面")
	for name, c := range map[string]struct {
		change func(*Plan)
		kept   bool
	}{
		"predictions swapped": {func(p *Plan) { *p = swapped }, false},
		"prediction":          {func(p *Plan) { p.Explanations[1].Predictions[0].Expected = "0" }, false},
		"mechanism":           {func(p *Plan) { p.Explanations[1].Mechanism = "另一种机制" }, false},
		"explanation":         {func(p *Plan) { p.Explanations[1].Text = "另一种解释" }, false},
		"one more":            {func(p *Plan) { p.Explanations = append(p.Explanations, Explanation{ID: "c", Text: "第三种解释"}) }, false},
		"observation":         {func(p *Plan) { p.Observations[0].Text = "另一个观测" }, false},
		"phenomenon":          {func(p *Plan) { p.Phenomenon = elsewhere }, false},
		"same phenomenon":     {func(p *Plan) { p.Phenomenon = reworded }, true},
		"stop":                {func(p *Plan) { p.StopWhen = "另一个停止条件" }, true},
		"measurable":          {func(p *Plan) { p.Observations[0].Measurable = "pending" }, true},
		"order":               {func(p *Plan) { slices.Reverse(p.Explanations) }, true},
		"cites":               {func(p *Plan) { p.Explanations[0].Support = []Cite{{Ref: l.passage["other"]}} }, true},
		"gaps":                {func(p *Plan) { p.Gaps = []string{"量表"} }, true},
	} {
		t.Run(name, func(t *testing.T) {
			id := "scope-" + fs.Hash([]byte(name))[:8]
			save := func(base int, p Plan) Direction {
				o, err := l.SaveDirection(study, me, DirectionRequest{l.head(id, base), p})
				must(t, err)
				return decode[Direction](t, o)
			}
			save(0, base())
			if out := l.outlook(t, judge(t, id, 1)); out.Undecided {
				t.Fatalf("%+v", out)
			}
			p := base()
			c.change(&p)
			d := save(2, p)
			out := l.outlook(t, d)
			if kept := len(d.Observations[0].Evidence) == 1; kept != c.kept || out.Undecided == c.kept {
				t.Fatalf("kept %v, want %v: %+v", kept, c.kept, out)
			}
			var all []refs.Decided
			must(t, l.Read(study, func(r *Reader) (err error) { all, err = r.Decisions("direction", id); return err }))
			if len(all) != 1 {
				t.Fatal("the earlier judgment is gone", len(all))
			}
			if name == "predictions swapped" {
				if out := l.outlook(t, judge(t, id, 3)); out.Undecided {
					t.Fatalf("judged again %+v", out)
				}
			}
		})
	}
}

// runs stands for the resolver of archived runs.
type runs struct{ err error }

func (r *runs) Resolve(ref refs.Ref) (refs.Object, error) { return refs.Object{Ref: ref}, r.err }

func TestRunEvidence(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	archive := &runs{}
	l.Journal.External = archive
	l.direct(t, 0, plan(l.notice(t, true)))
	run := refs.Ref{Study: study, Kind: "run", ID: "r1", SHA256: fs.Hash(nil)}
	o, err := l.AddEvidence(study, me, EvidenceRequest{l.head("d", 1), "o", Cite{Ref: run}, "a", "看过结果"})
	must(t, err)
	d := decode[Direction](t, o)
	if out := l.outlook(t, d); out.Undecided || !reflect.DeepEqual(out.Evidence, []Standing{{"o", run, true, nil}}) {
		t.Fatalf("%+v", out)
	}
	// A run that is quarantined later decides nothing any more. The judgment
	// about it stays.
	archive.err = refs.ErrDigest
	if out := l.outlook(t, d); !out.Undecided || !reflect.DeepEqual(out.Evidence, []Standing{{"o", run, false, []string{"run_unavailable"}}}) {
		t.Fatalf("%+v", out)
	}
	if len(d.Observations[0].Evidence) != 1 {
		t.Fatalf("%+v", d.Observations)
	}
	// So it is with an observation that tells nothing apart.
	for i := range d.Explanations {
		d.Explanations[i].Predictions = nil
	}
	if out := l.outlook(t, d); out.Theory["o"] != Unknown || len(out.Evidence) != 1 || out.Evidence[0].OK {
		t.Fatalf("%+v", out)
	}
	run.ID = "r2"
	_, err = l.AddEvidence(study, me, EvidenceRequest{l.head("d", 2), "o", Cite{Ref: run}, "a", "看过结果"})
	refused(t, err, "run_unavailable")
}

func TestIdentity(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	start := StartRequest{RequestID: "r", Kind: "question", Original: "甲"}
	for name, write := range map[string]func() error{
		"file":       func() error { _, err := l.AddFile(study, bot, []byte("a")); return err },
		"source":     func() error { _, err := l.AddSource(study, bot, SourceRequest{}); return err },
		"passage":    func() error { _, err := l.AddPassage(study, bot, PassageRequest{}); return err },
		"claim":      func() error { _, err := l.AddClaim(study, bot, ClaimRequest{}); return err },
		"adopt":      func() error { _, err := l.AdoptClaim(study, bot, AdoptRequest{}); return err },
		"measurable": func() error { _, err := l.SetMeasurable(study, bot, MeasurableRequest{}); return err },
		"status": func() error {
			_, err := l.SetStatus(study, bot, StatusRequest{RequestID: "r", Status: Retracted, Reason: "甲"})
			return err
		},
		"review": func() error {
			_, err := l.Settle(study, bot, ReviewRequest{RequestID: "r", State: Kept, Reason: "甲"})
			return err
		},
		"start":     func() error { _, err := l.SaveStart(study, bot, start); return err },
		"files":     func() error { _, err := l.AddFiles(study, bot, FilesRequest{}); return err },
		"idea":      func() error { _, err := l.SaveIdea(study, bot, IdeaRequest{Idea: Idea{Text: "甲"}}); return err },
		"direction": func() error { _, err := l.SaveDirection(study, bot, DirectionRequest{}); return err },
		"evidence":  func() error { _, err := l.AddEvidence(study, bot, EvidenceRequest{}); return err },
		"alignment": func() error { _, err := l.SaveAlignment(study, bot, AlignmentRequest{}); return err },
		"screening": func() error { _, err := l.SaveScreening(study, bot, ScreeningRequest{}); return err },
	} {
		if err := write(); err != refs.ErrIdentity {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Nobody but the core refers to a decision, of either kind, even without a
	// request that came from outside.
	l.Journal.External = &runs{}
	for _, kind := range []string{"decision", "research_decision"} {
		_, err := l.SaveIdea(study, me, IdeaRequest{Head: l.head("idea", 0), Idea: Idea{Text: "甲", Anchor: refs.Ref{Study: study, Kind: kind, ID: "d", Version: 1}, Kind: "note"}})
		var fields *refs.FieldError
		if !errors.As(err, &fields) || !slices.Equal(fields.Fields, []string{"anchor.kind"}) {
			t.Error(kind, err)
		}
	}
	must(t, l.Read(study, func(r *Reader) error {
		ids, err := r.IDs("idea")
		if len(ids) != 0 {
			t.Error("a refused idea was stored:", ids)
		}
		return err
	}))
	// A request cannot say who it is from, at any depth.
	for body, field := range map[string]string{
		`{"request_id":"r","kind":"question","original":"甲","proposed_by":"researcher"}`:                     "proposed_by",
		`{"request_id":"r","kind":"question","original":"甲","question":{"decided_by":{"job":"a"}}}`:          "decided_by",
		`{"request_id":"r","kind":"question","original":"甲","wordings":[{"text":"乙"}]}`:                      "",
		`{"request_id":"r","kind":"phenomenon","original":"甲","phenomenon":{"scene":"","state":"complete"}}`: "",
	} {
		var q StartRequest
		err := refs.Parse([]byte(body), &q)
		is(t, err, refs.ErrInvalid)
		if !strings.Contains(err.Error(), field) {
			t.Error(err)
		}
	}
}
