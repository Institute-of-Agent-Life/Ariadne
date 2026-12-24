package trial

import (
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

// Every record that a session cites here comes from the real flow.
func samples(t *testing.T, f *study.Fixture, a *audit.Result, q specdiff.SequenceRequest) {
	b := newBench(t, f)
	_, e := SaveTable(b.Workspace, "seq", Sequence, q, f.Sequence, b.Clock)
	t04.Must(t, e)
	_, e = SaveTable(b.Workspace, "audit", Audit, fields{"run": a.Run}, t04.JSON(t, a), b.Clock)
	t04.Must(t, e)
	db, e := b.open()
	t04.Must(t, e)
	defer db.root.Close()
	for _, tc := range []struct {
		id     string
		code   Code
		reason Reason
	}{
		{"old40", "", ""}, {"miss-june", Months, AnswerMismatch}, {"unfinished", Months, Incomplete},
		{"rescue", "", ""}, {"retell-only", Restored, EvidenceMissing}, {"next-ok", "", ""}, {"next-wrong", OldVersion, WrongVersion}, {"next-reminder", Independent, Reminder},
		{"retell", "", ""}, {"no-reason", Refusal, EvidenceMissing}, {"demo", "", ""}, {"demo-partial", Recount, EvidenceMissing},
	} {
		id := tc.id
		var start Start
		var end End
		study.Load(t, "sessions/"+id+"/start", &start)
		study.Load(t, "sessions/"+id+"/end", &end)
		b.during(start.Task)
		start.StartedAt = b.before
		if start.Task == Rescue {
			start.Assignment = &Assignment{b.run, "n0008"}
		}
		end.GoalSetAt = b.before
		end.EndedAt = b.after
		if end.AdoptedAt != "" {
			end.AdoptedAt = b.after
		}
		_, e = b.Start("start-"+id, id, start)
		t04.Must(t, e)
		refs := map[Kind]*Ref{}
		for code, ch := range end.Checks {
			for j, ref := range ch.Evidence {
				k := ref.Kind
				if k == "reject" {
					k = DecisionKind
				}
				if refs[k] == nil {
					var to *Target
					switch k {
					case Sequence:
						to = target(t, b.Store, "workspace/comparisons/seq.json", 1)
					case Audit:
						to = target(t, b.Store, "workspace/comparisons/audit.json", 1)
					case View:
						var sample struct {
							Version int `json:"viewed_version"`
						}
						study.Load(t, "evidence/"+ref.ID, &sample)
						// The withdrawal names the first version and not the other.
						to = b.look(t, map[int]string{1: b.derived, 2: b.run}[sample.Version])
					default:
						to = b.target(t, id, k)
					}
					refs[k] = bind(t, b.Store, id, id+"-"+string(k), k, to)
				}
				ch.Evidence[j] = *refs[k]
			}
			end.Checks[code] = ch
		}
		_, e = b.End("end-"+id, id, end)
		if e != nil {
			t.Fatalf("%s: %v", id, e)
		}
		record, e := db.session(id, -1)
		t04.Must(t, e)
		m := metrics(record)
		if tc.reason == "" && m.Status != Passed || tc.reason != "" && (m.Status == Passed || m.Failed[tc.code] != tc.reason) {
			t.Fatalf("%s expected %s at %s, got %+v", id, tc.reason, tc.code, m)
		}
		if id == "old40" {
			for _, change := range []string{"missing", "inverted", "unconfirmed"} {
				copy := end
				switch change {
				case "missing":
					copy.AdoptedAt = ""
				case "inverted":
					copy.AdoptedAt = stamp(instant(b.before).Add(-time.Minute))
				case "unconfirmed":
					copy.ConfirmedBy = ""
				}
				record.End = &copy
				result := metrics(record)
				if result.Status != NotAdopted || result.Human != 0 || len(result.Failed) != 3 {
					t.Fatal(change, result)
				}
			}
		}
		if id == "next-reminder" {
			var dec Decision
			study.Load(t, "decisions/incomplete", &dec)
			dec.Criteria = record.Start.CriteriaLock
			dec.PerCriterion[0].Sessions = []SessionRef{{id, record.EndSHA256, nil}}
			_, e = b.Decision("no-retest", "missing", dec)
			expect(t, e, RetestMissing, "retest")
			if m.Failed[Independent] != Reminder {
				t.Fatal(m)
			}
		}
		t.Logf("%s %s %s", id, m.Status, t04.JSON(t, m.Failed))
	}
}
