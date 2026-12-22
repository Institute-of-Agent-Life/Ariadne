package layout

import (
	"encoding/json"
	"os"
	"slices"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

type Node struct {
	Branch string `json:"branch"`
	Object struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	} `json:"object"`
}

// Round is the stretch of work in which a refused layout does not come back.
// DecisionSeq is the session row of the last decision, zero for none.
type Round struct {
	Study       Study `json:"study"`
	Node        Node  `json:"node"`
	DecisionSeq int64 `json:"decision_seq"`
}

// Suggestion is what the researcher saw.
type Suggestion struct {
	RequestID    string `json:"request_id"`
	Study        Study  `json:"study"`
	Env          string `json:"env"`
	SuggestionID string `json:"suggestion_id"`
	Round        Round  `json:"round_id"`
	Scenario     string `json:"scenario"`
	// LayoutID is the text {"container":…,"display":…}.
	LayoutID string    `json:"layout_id"`
	Reason   string    `json:"reason"`
	Targets  []Visible `json:"targets,omitzero"`
}

// Answer ends a suggestion.
type Answer struct {
	RequestID    string `json:"request_id"`
	Study        Study  `json:"study"`
	Env          string `json:"env"`
	SuggestionID string `json:"suggestion_id"`
	Response     string `json:"response"`
	// Cause is set when a window ignored the suggestion on its own, such as
	// after a restart.
	Cause string `json:"cause,omitempty"`
}

// Remark is what the researcher adds later about an ended suggestion.
type Remark struct {
	RequestID    string `json:"request_id"`
	Study        Study  `json:"study"`
	SuggestionID string `json:"suggestion_id"`
	Text         string `json:"text"`
}

// Entry is one row of the feedback journal.
type Entry struct {
	Type         string `json:"type"`
	SuggestionID string `json:"suggestion_id"`
	RequestID    string `json:"request_id"`
	At           string `json:"at"`
	Round        *Round `json:"round_id,omitempty"`
	Scenario     string `json:"scenario,omitempty"`
	LayoutID     string `json:"layout_id,omitempty"`
	Reason       string `json:"reason,omitempty"`
	Response     string `json:"response,omitempty"`
	Cause        string `json:"cause,omitempty"`
	Text         string `json:"text,omitempty"`
}

type layoutID struct {
	Container string `json:"container"`
	Display   int    `json:"display"`
}

func (s Suggestion) container() (string, bool) {
	id, err := Parse[layoutID]([]byte(s.LayoutID))
	raw, _ := json.Marshal(id)
	return id.Container, err == nil && string(raw) == s.LayoutID && slices.Contains(containers, id.Container) && id.Display >= 0 && id.Display < maxDisplays
}

// record keeps one shown row and one response for each suggestion. A repeat
// of the same content returns the stored row with its own request id. The id
// of the repeat wrote nothing and stays free.
func (s *Store) record(study Study, env string, e Entry, kind string, data any) (Entry, error) {
	if !fs.ID(e.SuggestionID) || kind != "" && !fs.ID(env) {
		return Entry{}, ErrInvalid
	}
	err := s.write(study.folder(), e.RequestID, func(rm *room, known any) error {
		has := func(kind string) any {
			if i := slices.IndexFunc(rm.feedback, func(x Entry) bool { return x.Type == kind && x.SuggestionID == e.SuggestionID }); i >= 0 {
				return rm.feedback[i]
			}
			return nil
		}
		// A suggestion that has its row answers with that row, whatever else
		// the request id stands for.
		stored := known
		if own := has(e.Type); own != nil && e.Type != "reason" {
			stored = own
		}
		if stored != nil {
			old, _ := stored.(Entry)
			other := known != nil && e.RequestID != old.RequestID
			e.RequestID, e.At = old.RequestID, old.At
			// The screens and the compared cells are only in the event.
			ev := rm.event(old.RequestID)
			moved := ev != nil && fs.Digest(event(ev.Seq, ev.At, ev.RequestID, kind, env, "system", data)) != fs.Digest(*ev)
			if other || moved || fs.Digest(e) != fs.Digest(old) {
				return &Conflict{stored}
			}
			return nil
		}
		if e.Type == "response" && has("shown") == nil || e.Type == "reason" && has("response") == nil {
			return os.ErrNotExist
		}
		e.At = now()
		var p pending
		if err := rm.add(&p, feedbackLog, len(rm.feedback)+1, e); err != nil {
			return err
		}
		if kind != "" {
			n := len(rm.events) + 1
			if err := rm.add(&p, eventLog, n, event(int64(n), e.At, e.RequestID, kind, env, "system", data)); err != nil {
				return err
			}
		}
		return rm.commit(p)
	})
	if err != nil {
		return Entry{}, err
	}
	return e, nil
}

func (s *Store) Suggest(v Suggestion) (Entry, error) {
	container, ok := v.container()
	r := v.Round
	if !ok || !validScenario(v.Scenario) || !text(v.Reason, 500) || r.Study != v.Study || !fs.ID(r.Node.Branch) ||
		!text(r.Node.Object.Kind, 200) || !text(r.Node.Object.ID, 200) || r.DecisionSeq < 0 {
		return Entry{}, ErrInvalid
	}
	return s.record(v.Study, v.Env, Entry{Type: "shown", SuggestionID: v.SuggestionID, RequestID: v.RequestID,
		Round: &r, Scenario: v.Scenario, LayoutID: v.LayoutID, Reason: v.Reason}, "suggested", suggested{v.SuggestionID, container, v.Targets})
}

func (s *Store) Answer(v Answer) (Entry, error) {
	if !slices.Contains([]string{"accepted", "ignored", "closed", "rejected"}, v.Response) || v.Cause != "" && (v.Response != "ignored" || !fs.ID(v.Cause)) {
		return Entry{}, ErrInvalid
	}
	return s.record(v.Study, v.Env, Entry{Type: "response", SuggestionID: v.SuggestionID, RequestID: v.RequestID,
		Response: v.Response, Cause: v.Cause}, "feedback", answered{v.SuggestionID, v.Response})
}

func (s *Store) Remark(v Remark) (Entry, error) {
	if !text(v.Text, 2000) {
		return Entry{}, ErrInvalid
	}
	return s.record(v.Study, "", Entry{Type: "reason", SuggestionID: v.SuggestionID, RequestID: v.RequestID, Text: v.Text}, "", nil)
}

// Feedback is the whole history. Rejections counts, for each scenario, the
// explicit refusals since the last accepted suggestion. Closing or ignoring a
// suggestion says nothing about the layout and is not counted.
type Feedback struct {
	Entries    []Entry        `json:"entries"`
	Rejections map[string]int `json:"rejections"`
}

func (s *Store) Feedback(study Study) (Feedback, error) {
	return look(s, study.folder(), func(rm *room) (Feedback, error) {
		out := Feedback{[]Entry{}, map[string]int{}}
		out.Entries = append(out.Entries, rm.feedback...)
		scenario := map[string]string{}
		for _, e := range rm.feedback {
			switch {
			case e.Type == "shown":
				scenario[e.SuggestionID] = e.Scenario
			case e.Response == "rejected":
				out.Rejections[scenario[e.SuggestionID]]++
			case e.Response == "accepted":
				delete(out.Rejections, scenario[e.SuggestionID])
			}
		}
		return out, nil
	})
}
