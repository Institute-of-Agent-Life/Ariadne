package layout

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const oneScreen = "a1cf85abb22dab74"

func suggestion(id string, study Study) Suggestion {
	v := Suggestion{RequestID: "show-" + id, Study: study, Env: oneScreen, SuggestionID: id, Scenario: "compare_tables/difficulty",
		LayoutID: `{"container":"bottom","display":0}`, Reason: "两张表不能同时看全", Targets: []Visible{{"all/N", true}, {"text/N", true}}}
	v.Round = Round{Study: study, Node: Node{Branch: "b"}, DecisionSeq: 4}
	v.Round.Node.Object.Kind, v.Round.Node.Object.ID = "flow_node", "f-clean"
	return v
}
func answer(id, response string) Answer {
	return Answer{RequestID: response + "-" + id, Study: jia, Env: oneScreen, SuggestionID: id, Response: response}
}
func feedback(t *testing.T, s *Store) Feedback {
	t.Helper()
	f, err := s.Feedback(jia)
	must(t, err)
	return f
}

// R01.70 and R01.80
func TestOneAnswer(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	shown, err := s.Suggest(suggestion("s1", jia))
	must(t, err)
	if again, err := s.Suggest(suggestion("s1", jia)); err != nil || !reflect.DeepEqual(shown, again) {
		t.Fatal("retry", again, err)
	}
	for _, spoil := range []func(*Suggestion){
		func(v *Suggestion) { v.Reason = "合成理由" },
		func(v *Suggestion) { v.Targets[1].Visible = false },
		func(v *Suggestion) { v.Env = "94f08b3107308cd0" },
	} {
		v := suggestion("s1", jia)
		spoil(&v)
		_, err = s.Suggest(v)
		if !reflect.DeepEqual(collision(t, err), shown) {
			t.Fatal("same id, other content", err)
		}
	}
	// A new request id does not make another content the same.
	for _, spoil := range []func(*Suggestion){
		func(v *Suggestion) {},
		func(v *Suggestion) { v.Env = "94f08b3107308cd0" },
		func(v *Suggestion) { v.Targets = nil },
	} {
		v := suggestion("s1", jia)
		v.RequestID = "another"
		same := jsonOf(v)
		spoil(&v)
		before := disk(t, s.Workspace)
		got, err := s.Suggest(v)
		if same == jsonOf(v) {
			must(t, err)
		} else {
			got = collision(t, err).(Entry)
		}
		if !reflect.DeepEqual(got, shown) {
			t.Fatal("stored suggestion", got)
		}
		unchanged(t, s.Workspace, before)
	}
	ignored := answer("s1", "ignored")
	ignored.Cause = "desktop_restarted"
	first, err := s.Answer(ignored)
	must(t, err)
	before := disk(t, s.Workspace)
	_, err = s.Answer(answer("s1", "closed"))
	if got := collision(t, err).(Entry); !reflect.DeepEqual(got, first) || got.Response != "ignored" {
		t.Fatalf("stored answer %+v", got)
	}
	ignored.RequestID = "sent-again"
	if again, err := s.Answer(ignored); err != nil || !reflect.DeepEqual(first, again) {
		t.Fatal("same answer again", again, err)
	}
	reused := suggestion("s2", jia)
	reused.RequestID = ignored.RequestID + "-1"
	_, err = s.Suggest(reused)
	must(t, err)
	reused.SuggestionID = "s3"
	_, err = s.Suggest(reused)
	if collision(t, err).(Entry).SuggestionID != "s2" {
		t.Fatal("reused request id")
	}
	if len(before) == 0 || len(feedback(t, s).Entries) != 3 {
		t.Fatal("a refused answer was stored")
	}
	log := events(t, s, jia)
	if len(log) != 3 || log[0].Type != "suggested" || log[1].Type != "feedback" || log[1].Actor != "system" || log[1].At != first.At ||
		string(log[0].Data) != `{"suggestion_id":"s1","container":"bottom","targets":[{"id":"all/N","visible":true},{"id":"text/N","visible":true}]}` ||
		string(log[1].Data) != `{"suggestion_id":"s1","response":"ignored"}` {
		t.Fatalf("events %+v", log)
	}
}

// The request id and the one answer of a suggestion are two questions.
func TestLateAnswers(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	for _, id := range []string{"s1", "s2", "s3"} {
		_, err := s.Suggest(suggestion(id, jia))
		must(t, err)
	}
	first, err := s.Answer(answer("s1", "ignored"))
	must(t, err)
	second, err := s.Answer(answer("s2", "rejected"))
	must(t, err)
	before := disk(t, s.Workspace)
	for _, x := range []struct {
		id, response, request string
		want                  Entry
	}{
		{"s1", "closed", second.RequestID, first},
		{"s1", "ignored", second.RequestID, first}, // The id belongs to another answer.
		{"s2", "accepted", first.RequestID, second},
		{"s1", "closed", "new", first},
		{"s1", "closed", "show-s2", first},
		{"s3", "closed", first.RequestID, first}, // It has no answer yet.
	} {
		a := answer(x.id, x.response)
		a.RequestID = x.request
		_, err = s.Answer(a)
		if got := collision(t, err); !reflect.DeepEqual(got, x.want) {
			t.Errorf("%s %s as %s shows %+v", x.id, x.response, x.request, got)
		}
	}
	// A repeat under a new id returns the first row and writes nothing. So the
	// new id is not in use, also after a restart.
	again := answer("s1", "ignored")
	again.RequestID = "again"
	if got, err := s.Answer(again); err != nil || !reflect.DeepEqual(got, first) {
		t.Fatal("repeat", got, err)
	}
	unchanged(t, s.Workspace, before)
	s = &Store{Workspace: s.Workspace}
	again.Response = "closed"
	_, err = s.Answer(again)
	if !reflect.DeepEqual(collision(t, err), first) {
		t.Fatal("other answer under the new id", err)
	}
	unchanged(t, s.Workspace, before)
	if l, err := s.Set(set("again", &jia, 0, Settings{Preview: "icon"})); err != nil || l.Version != 1 {
		t.Fatal("the id of a repeat is free", l, err)
	}
	// From now on it stands for the setting, and the answer is still told.
	again.Response = "ignored"
	_, err = s.Answer(again)
	if !reflect.DeepEqual(collision(t, err), first) {
		t.Fatal("answer under the id of a setting", err)
	}
}

// R01.78 and R01.79: only an explicit refusal says something about a layout.
func TestRejections(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	const scenario = "compare_tables/difficulty"
	for i, x := range []struct {
		response string
		want     int
	}{{"closed", 0}, {"ignored", 0}, {"rejected", 1}, {"closed", 1}, {"rejected", 2}, {"ignored", 2}, {"accepted", 0}, {"rejected", 1}} {
		id := string(rune('a' + i))
		_, err := s.Suggest(suggestion(id, jia))
		must(t, err)
		_, err = s.Answer(answer(id, x.response))
		must(t, err)
		if x.response == "closed" {
			_, err = s.Remark(Remark{"why-" + id, jia, id, "合成原因四"})
			must(t, err)
		}
		if f := feedback(t, s); f.Rejections[scenario] != x.want || len(f.Rejections) > 1 {
			t.Fatalf("after %d %s: %v", i, x.response, f.Rejections)
		}
	}
	other := suggestion("z", jia)
	other.Scenario = "browse/after_node_switch"
	_, err := s.Suggest(other)
	must(t, err)
	_, err = s.Answer(answer("z", "rejected"))
	must(t, err)
	if f := feedback(t, s); f.Rejections[scenario] != 1 || f.Rejections[other.Scenario] != 1 {
		t.Fatal("scenarios are mixed", f.Rejections)
	}
}

func TestRemarks(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	_, err := s.Suggest(suggestion("s1", jia))
	must(t, err)
	remark := Remark{"why", jia, "s1", "合成原因一"}
	if _, err = s.Remark(remark); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("remark before the answer", err)
	}
	_, err = s.Answer(answer("s1", "closed"))
	must(t, err)
	first, err := s.Remark(remark)
	must(t, err)
	if again, err := s.Remark(remark); err != nil || !reflect.DeepEqual(first, again) {
		t.Fatal("retry", again, err)
	}
	_, err = s.Remark(Remark{"why-2", jia, "s1", "合成原因二"})
	must(t, err)
	_, err = s.Remark(Remark{"why", jia, "s1", "合成原因三"})
	collision(t, err)

	// A new store reads back everything, as after a restart.
	list := feedback(t, &Store{Workspace: s.Workspace}).Entries
	var kinds []string
	for _, e := range list {
		kinds = append(kinds, e.Type)
		if e.SuggestionID != "s1" {
			t.Fatal("not tied to the suggestion", e)
		}
	}
	if strings.Join(kinds, " ") != "shown response reason reason" || list[1].Response != "closed" || list[1].Reason != "" || list[2].Text != remark.Text || list[0].Round.DecisionSeq != 4 {
		t.Fatalf("history %+v", list)
	}
	if len(events(t, s, jia)) != 2 {
		t.Fatal("a remark is not a layout event")
	}
}

func TestRefusesBadFeedback(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	for name, spoil := range map[string]func(*Suggestion){
		"scenario":      func(v *Suggestion) { v.Scenario = "typing/after_pause" },
		"layout id":     func(v *Suggestion) { v.LayoutID = `{"display":0,"container":"bottom"}` },
		"container":     func(v *Suggestion) { v.LayoutID = `{"container":"tab","display":0}` },
		"screen":        func(v *Suggestion) { v.LayoutID = `{"container":"bottom","display":16}` },
		"reason":        func(v *Suggestion) { v.Reason = " " },
		"other study":   func(v *Suggestion) { v.Round.Study = real },
		"branch":        func(v *Suggestion) { v.Round.Node.Branch = "" },
		"suggestion id": func(v *Suggestion) { v.SuggestionID = "" },
		"env":           func(v *Suggestion) { v.Env = "" },
	} {
		v := suggestion("s1", jia)
		spoil(&v)
		if _, err := s.Suggest(v); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, a := range []Answer{answer("s1", "later"), {"r", jia, oneScreen, "s1", "closed", "desktop_restarted"}} {
		_, err := s.Answer(a)
		refused(t, err)
	}
	if _, err := s.Answer(answer("unknown", "closed")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("answer without a suggestion", err)
	}
	if len(feedback(t, s).Entries) != 0 {
		t.Fatal("stored a refused row")
	}
}

// One request id stands for one thing in a study, whatever comes second.
func TestRequestIDsOfAStudy(t *testing.T) {
	t.Parallel()
	one := arranged(screens(t, "single"), "float")
	shown, done, note := suggestion("s2", jia), answer("s1", "closed"), Remark{"r", jia, "s0", "合成原因五"}
	shown.RequestID, done.RequestID = "r", "r"
	kinds := map[string]func(*Store) (any, error){
		"layout": func(s *Store) (any, error) { return s.Use(write("r", jia, 0, one)) },
		"report": func(s *Store) (any, error) {
			return s.Report(Report{"r", jia, "fit", oneScreen, json.RawMessage(`{"container":"float","activity":"type"}`)})
		},
		"preset": func(s *Store) (any, error) {
			return s.SavePreset(SavePreset{"r", jia, "lab", 0, []Layout{{Schema, jia, one, "used", now(), "old", 0}}})
		},
		"settings":   func(s *Store) (any, error) { return s.Set(set("r", &jia, 0, Settings{Preview: "immediate"})) },
		"suggestion": func(s *Store) (any, error) { return s.Suggest(shown) },
		"answer":     func(s *Store) (any, error) { return s.Answer(done) },
		"remark":     func(s *Store) (any, error) { return s.Remark(note) },
	}
	for first, do := range kinds {
		s := fresh(t)
		for _, id := range []string{"s0", "s1"} {
			_, err := s.Suggest(suggestion(id, jia))
			must(t, err)
		}
		_, err := s.Answer(answer("s0", "closed"))
		must(t, err)
		if first == "preset" { // Its layouts carry the time, so keep them.
			save := SavePreset{"r", jia, "lab", 0, []Layout{{Schema, jia, one, "used", now(), "old", 0}}}
			do = func(s *Store) (any, error) { return s.SavePreset(save) }
		}
		stored, err := do(s)
		must(t, err)
		before := disk(t, s.Workspace)
		for second, other := range kinds {
			if second == first {
				continue
			}
			_, err = other(s)
			collision(t, err)
			unchanged(t, s.Workspace, before)
		}
		again, err := do(s)
		must(t, err)
		if !reflect.DeepEqual(stored, again) {
			t.Errorf("%s: the first request changed: %+v", first, again)
		}
	}
}

// The event of a preset has a derived id, which is in use as well.
func TestRequestIDsAcrossJournals(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	a := arranged(screens(t, "single"), "float")
	l := use(t, s, write("r1", jia, 0, a)).Layout
	v := suggestion("s1", jia)
	v.RequestID = "r1"
	_, err := s.Suggest(v)
	if collision(t, err).(Event).Type != "applied" {
		t.Fatal("conflict", err)
	}
	save(t, s, "p", "lab", 0, *l)
	v.RequestID = "preset-" + fs.Hash([]byte("r2"))[:32]
	_, err = s.Suggest(v)
	must(t, err)
	_, err = s.Use(Write{"r2", jia, 1, "preset:lab", a})
	collision(t, err)
	if len(events(t, s, jia)) != 2 {
		t.Fatal("events")
	}
	use(t, s, Write{"r3", jia, 1, "preset:lab", a})
	_, err = s.Report(Report{"preset-" + fs.Hash([]byte("r3"))[:32], jia, "fit", oneScreen, json.RawMessage(`{"container":"float","activity":"type"}`)})
	if collision(t, err).(Event).Type != "preset_applied" {
		t.Fatal("derived id", err)
	}
}
