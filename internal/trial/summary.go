package trial

import (
	"sort"
	"strings"
)

var required = map[Task]map[Code][]Kind{
	Handover: {Months: {Sequence}, Steps: {Sequence}, Mismatch: {Audit}},
	Rescue:   {Restored: {Run}, Previewed: {Preview}, Executed: {Run}, Withdrawn: {Withdraw}},
	NextDay:  {OldVersion: {Withdraw, View}, Night: {Changes}, Independent: {SessionKind}},
	Retell:   {Question: {SessionKind}, Basis: {SessionKind}, NextStep: {SessionKind}, Refusal: {DecisionKind}},
	Demo:     {Tree: {Run}, Replacement: {Run}, Comparison: {Run}, Original: {Withdraw}, Recount: {SessionKind}},
}

type Metrics struct {
	Checks      map[Code]Status `json:"checks"`
	Status      Status          `json:"status"`
	Failed      map[Code]Reason `json:"failed"`
	Excluded    Reason          `json:"excluded,omitempty"`
	Human       int             `json:"human_minutes"`
	Waiting     int             `json:"waiting_minutes"`
	Elapsed     float64         `json:"elapsed_minutes"`
	ErrorsFound int             `json:"errors_found"`
}
type Pair struct {
	Pair  string `json:"pair"`
	Old   string `json:"old"`
	New   string `json:"new"`
	Delta int    `json:"delta_minutes"`
}
type Summary struct {
	Sessions         map[string]Metrics `json:"sessions"`
	Pairs            []Pair             `json:"pairs"`
	OrderBalanced    bool               `json:"order_balanced"`
	PositionBalanced bool               `json:"position_balanced"`
}

func (s Session) latest() *End {
	if s.End == nil {
		return nil
	}
	x := *s.End
	for _, c := range s.Corrections {
		if c.End != nil {
			x = *c.End
		}
		if c.Segments != nil {
			x.Segments = c.Segments
		}
	}
	return &x
}

func adoption(start Start, x *End) Reason {
	if x == nil || !validTime(x.AdoptedAt) || strings.TrimSpace(x.ConfirmedBy) == "" || !validTime(x.GoalSetAt) || !validTime(start.StartedAt) || !validTime(x.EndedAt) {
		return Incomplete
	}
	a, b, c, d := instant(start.StartedAt), instant(x.GoalSetAt), instant(x.AdoptedAt), instant(x.EndedAt)
	if b.Before(a) || c.Before(b) || d.Before(c) {
		return Reversed
	}
	return ""
}

func metrics(s Session) Metrics {
	x := s.latest()
	m := Metrics{Checks: map[Code]Status{}, Status: Started, Failed: map[Code]Reason{}, Excluded: adoption(s.Start, x)}
	if x == nil {
		return m
	}
	m.Status = Passed
	if m.Excluded == "" {
		m.Elapsed = instant(x.AdoptedAt).Sub(instant(x.GoalSetAt)).Minutes()
		m.ErrorsFound = x.ErrorsFound
		for _, seg := range x.Segments {
			switch seg.Kind {
			case "waiting":
				m.Waiting += seg.Minutes
			case "checking", "hands_on", "help", "wrong_edit", "rework":
				m.Human += seg.Minutes
			}
		}
	} else {
		m.Status = NotAdopted
	}
	for k := range required[s.Start.Task] {
		ch := x.Checks[k]
		reason, verified := s.Verified[k]
		switch {
		case m.Excluded != "":
			reason = m.Excluded
		case k == Independent && (x.HelpRequests != 0 || x.ExternalReminders != 0):
			reason = Reminder
		case len(ch.Evidence) == 0:
			reason = EvidenceMissing
		case verified && reason != "":
			// Preserve the specific replay failure even if the observer also marked it false.
		case ch.Passed == nil || !*ch.Passed || strings.TrimSpace(ch.ConfirmedBy) == "":
			reason = Unconfirmed
		case !verified:
			reason = ReplayUnavailable
		}
		m.Checks[k] = Passed
		if reason != "" {
			m.Checks[k] = Failed
			if reason == ReplayUnavailable {
				m.Checks[k] = Unverified
			}
			m.Failed[k] = reason
		}
	}
	if m.Status == Passed && (len(m.Failed) != 0 || len(required[s.Start.Task]) == 0) {
		m.Status = Failed
	}
	return m
}

// Summarize uses only the supplied snapshot. Missing replay results never
// count as successful checks, even when a participant reported success.
func Summarize(sessions []Session) Summary {
	out := Summary{Sessions: map[string]Metrics{}, Pairs: []Pair{}}
	type key struct {
		p    Participant
		t    Task
		name string
	}
	groups := map[key][]Session{}
	for _, s := range sessions {
		out.Sessions[s.ID] = metrics(s)
		k := key{s.Start.Participant, s.Start.Task, s.Start.Pair}
		groups[k] = append(groups[k], s)
	}
	for k, g := range groups {
		reason := Unpaired
		if len(g) == 2 && k.name != "" {
			a, b := g[0], g[1]
			if a.Start.Tool == "new" {
				a, b = b, a
			}
			old, newer := out.Sessions[a.ID], out.Sessions[b.ID]
			if old.Excluded == "" && newer.Excluded == "" && a.Start.Tool == "old" && b.Start.Tool == "new" && a.Start.Difficulty == b.Start.Difficulty && a.Start.Equiv != b.Start.Equiv {
				out.Pairs = append(out.Pairs, Pair{k.name, a.ID, b.ID, newer.Human - old.Human})
				continue
			}
			reason = Ineligible
		}
		for _, s := range g {
			m := out.Sessions[s.ID]
			if m.Excluded == "" {
				m.Excluded = reason
				out.Sessions[s.ID] = m
			}
		}
	}
	sort.Slice(out.Pairs, func(i, j int) bool { return out.Pairs[i].Old < out.Pairs[j].Old })
	starts := map[string]Start{}
	for _, s := range sessions {
		starts[s.ID] = s.Start
	}
	for _, a := range out.Pairs {
		for _, b := range out.Pairs {
			x, y, u, v := starts[a.Old], starts[a.New], starts[b.Old], starts[b.New]
			if x.Participant == u.Participant || x.Task != u.Task {
				continue
			}
			out.OrderBalanced = out.OrderBalanced || x.Order < y.Order && u.Order > v.Order
			out.PositionBalanced = out.PositionBalanced || x.ErrorPosition != "" && x.ErrorPosition != y.ErrorPosition && x.ErrorPosition == v.ErrorPosition && y.ErrorPosition == u.ErrorPosition
		}
	}
	return out
}
