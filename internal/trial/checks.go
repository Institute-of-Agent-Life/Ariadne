package trial

import (
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

func answered(m map[string]any, k string) bool {
	v, _ := m[k].(string)
	return strings.TrimSpace(v) != ""
}

func assess(k Code, x *End, proofs map[Kind]*proof) Reason {
	switch k {
	case Months, Steps:
		var seq specdiff.SequenceTable
		if json.Unmarshal(proofs[Sequence].data, &seq) != nil || len(seq.Steps) != 2 || seq.Steps[0].From != "A" || seq.Steps[0].To != "B" || seq.Steps[1].To != "C" {
			return ReplayMismatch
		}
		if k == Steps {
			if !answered(x.Answers, "explanation") {
				return AnswerMismatch
			}
			break
		}
		var got []string
		if json.Unmarshal(storage.JSON(x.Answers["exited_months"]), &got) != nil {
			return AnswerMismatch
		}
		var want []string
		for _, v := range seq.Steps[0].Exits.Items {
			want = append(want, v.Month)
		}
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(slices.Compact(want), slices.Compact(got)) {
			return AnswerMismatch
		}
	case Mismatch:
		var a audit.Result
		json.Unmarshal(proofs[Audit].data, &a)
		for _, ch := range a.Checks {
			if ch.Status == audit.Mismatch && len(ch.Items) > 0 {
				return ""
			}
		}
		return AnswerMismatch
	case Restored:
		p := proofs[Run]
		if !p.kept {
			return NotKept
		}
		if key, ok := x.Answers["record"]; ok && key != p.record {
			return NotKept
		}
	case OldVersion:
		w, v := proofs[Withdraw], proofs[View]
		if w.back.ID == "" {
			return WrongKind // no view can show what it points to
		}
		if v.run != w.back || instant(v.at).Before(instant(w.at)) || instant(v.at).After(instant(x.AdoptedAt)) {
			return WrongVersion
		}
	case Independent:
		if x.HelpRequests != 0 || x.ExternalReminders != 0 {
			return Reminder
		}
	case Question, Basis, NextStep:
		if !answered(x.Retell, string(k)) {
			return AnswerMismatch
		}
	case Refusal:
		if proofs[DecisionKind].decision.Hold == nil {
			return AnswerMismatch
		}
	case Recount:
		for _, k := range []string{"number_source", "change", "unknown"} {
			if !answered(x.Retell, k) {
				return AnswerMismatch
			}
		}
	case Replacement:
		if proofs[Run].proposal == "" {
			return NotKept
		}
	}
	return ""
}

func (d *db) checks(s *Session) {
	x := s.latest()
	if x == nil {
		return
	}
	s.Verified, s.broken = map[Code]Reason{}, map[Code]bool{}
	evidence := map[Code]map[Kind]*proof{}
	cache := map[Ref]*proof{}
	for code, kinds := range required[s.Start.Task] {
		set := map[Kind]*proof{}
		evidence[code] = set
		reason := Reason("")
		for _, ref := range x.Checks[code].Evidence {
			if !slices.Contains(kinds, ref.Kind) || set[ref.Kind] != nil {
				reason = WrongKind
				break
			}
			p := cache[ref]
			if p == nil {
				var e error
				p, e = d.verify(s.ID, s.Start, x, ref)
				if e != nil {
					var bad *Error
					reason = ReplayUnavailable
					if errors.As(e, &bad) {
						reason = bad.Code
					}
					s.broken[code] = true
					break
				}
				cache[ref] = p
			}
			set[ref.Kind] = p
		}
		if reason == "" {
			if len(set) != len(kinds) {
				reason = EvidenceMissing
			} else {
				reason = assess(code, x, set)
			}
		}
		s.Verified[code] = reason
	}
	link := func(a, b Code, k Kind) {
		u, v := evidence[a][k], evidence[b][k]
		if u != nil && v != nil && u.binding.Target.SHA256 != v.binding.Target.SHA256 {
			s.Verified[b] = ReplayMismatch
		}
	}
	switch s.Start.Task {
	case Handover:
		link(Months, Steps, Sequence)
	case Rescue:
		if r, a := evidence[Restored][Run], s.Start.Assignment; r != nil && s.Verified[Restored] == "" {
			if a == nil {
				s.Verified[Restored] = EvidenceMissing
			} else if *a != (Assignment{r.base, r.record}) {
				s.Verified[Restored] = NotKept
			}
		}
		link(Restored, Executed, Run)
		r, v := evidence[Executed][Run], evidence[Previewed][Preview]
		if r != nil && v != nil && (r.proposal != v.proposal || r.preview != v.preview) {
			s.Verified[Previewed] = ReplayMismatch
		}
	case Demo:
		link(Replacement, Comparison, Run)
	}
	for _, pair := range [][2]Code{{Executed, Withdrawn}, {Replacement, Original}} {
		r, w := evidence[pair[0]][Run], evidence[pair[1]][Withdraw]
		switch {
		case w == nil:
		case r != nil && r.run != w.run, pair[1] == Original && !w.restored:
			s.Verified[pair[1]] = ReplayMismatch
		case pair[1] == Original && w.lost:
			s.Verified[pair[1]] = ReplayUnavailable
		}
	}
}

func (d *db) session(id string, cut int) (Session, error) {
	s := Session{ID: id}
	if !storage.NewID(id) {
		return s, reject(Invalid, "id")
	}
	dir := "sessions/" + id
	if _, e := d.read(dir+"/start.json", &s.Start); e != nil {
		return s, reject(EvidenceMissing, "start")
	}
	b, e := d.read(dir+"/end.json", &s.End)
	if errors.Is(e, fs.ErrNotExist) && cut < 0 {
		return s, nil
	}
	if e != nil || s.End == nil {
		return s, reject(EvidenceMissing, "end")
	}
	s.EndSHA256 = estmodel.SHA(b)
	if cut < 0 {
		cut, e = d.versions(dir + "/corrections")
		if e != nil {
			return s, e
		}
	}
	for i := 1; i <= cut; i++ {
		var v Correction
		if _, e := d.read(version(dir+"/corrections", i), &v); e != nil {
			return s, reject(WrongVersion, "correction")
		}
		s.Corrections = append(s.Corrections, v)
	}
	d.checks(&s)
	return s, nil
}

func (s Store) Sessions() ([]Session, error) {
	d, e := s.open()
	if e != nil {
		return nil, e
	}
	defer d.root.Close()
	starts, _, e := d.starts()
	if e != nil {
		return nil, safe(e)
	}
	out := make([]Session, len(starts))
	for id, a := range starts {
		x, e := d.session(id, -1)
		if e != nil {
			return nil, safe(e)
		}
		out[a.Seq-1] = x
	}
	return out, nil
}

func (s Store) Summary() (Summary, error) {
	x, e := s.Sessions()
	if e != nil {
		return Summary{}, e
	}
	return Summarize(x), nil
}

func (s Store) VerifyEvidence(id string, end End, ref Ref) error {
	d, e := s.open()
	if e != nil {
		return e
	}
	defer d.root.Close()
	var a Start
	if !storage.NewID(id) {
		return reject(Invalid, "id")
	}
	if _, e = d.read("sessions/"+id+"/start.json", &a); e != nil {
		return reject(EvidenceMissing, "start")
	}
	_, e = d.verify(id, a, &end, ref)
	return safe(e)
}
