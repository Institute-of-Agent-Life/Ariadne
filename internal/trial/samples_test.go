package trial

import (
	"fmt"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

type fields = map[string]any

// P05 records are synthesized to the frozen contract. P01-P04 run,
// proposal, preview, receipt and event bytes all come from the real fixture.
func samples(t *testing.T, f *study.Fixture, a *audit.Result, q specdiff.SequenceRequest) {
	s := testStore(t)
	s.Runs = f.Runs
	t04.Copy(t, s.Workspace, f.Work)
	first(t, s)
	now := time.Now().UTC()
	s.Clock = fixed(stamp(now))
	before, after := stamp(now.Add(-2*time.Hour)), stamp(now.Add(2*time.Hour))
	_, e := SaveTable(s.Workspace, "seq", Sequence, q, f.Sequence, s.Clock)
	t04.Must(t, e)
	_, e = SaveTable(s.Workspace, "audit", Audit, fields{"run": a.Run}, t04.JSON(t, a), s.Clock)
	t04.Must(t, e)
	db, e := s.open()
	t04.Must(t, e)
	defer db.root.Close()
	var activity []byte
	for i, tc := range []struct {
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
		start.StartedAt = before
		end.GoalSetAt = before
		end.EndedAt = after
		if end.AdoptedAt != "" {
			end.AdoptedAt = after
		}
		_, e = s.Start("start-"+id, id, start)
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
						to = target(t, s, "workspace/comparisons/seq.json", 1)
					case Audit:
						to = target(t, s, "workspace/comparisons/audit.json", 1)
					case Run:
						to = target(t, s, "runs/"+f.Derived+"/run.json", 1)
					case Preview:
						to = target(t, s, "workspace/proposals/"+f.Proposal+"/previews/1/preview.json", 1)
					case SessionKind:
						to = target(t, s, "workspace/"+s.dir()+"/sessions/"+id+"/start.json", 1)
					case Withdraw, DecisionKind:
						at := now
						if start.Task == NextDay {
							at = instant(before).AddDate(0, 0, -1)
						}
						old := "old-" + id
						value := fields{"schema": "ariadne.decision/v1", "study": s.Study, "proposed_by": "observer", "executed_by": "observer", "decided_by": "observer", "inputs": []string{f.Derived}, "reason": "synthetic", "evidence": []string{}, "seen": []string{}, "preview_sha256": "synthetic", "entry": "tree", "outputs": []string{}, "kind": "adopt", "at": stamp(at.Add(-time.Minute))}
						if k == Withdraw {
							t04.Write(t, s.Workspace+"/decisions/"+old+".json", t04.JSON(t, value))
							value["kind"] = "withdraw"
							value["target_decision"] = old
							value["from_point"] = objectRef{"proposal", f.Proposal, 1}
							value["carried"] = []string{}
							value["not_carried"] = []string{}
						} else {
							value["kind"] = "reject"
							value["target"] = objectRef{"proposal", f.Proposal, 1}
							value["claim_sha256"] = "synthetic"
							value["impact"] = "test"
							value["reopen_condition"] = "test"
						}
						value["at"] = stamp(at)
						name := "decisions/" + id + ".json"
						t04.Write(t, s.Workspace+"/"+name, t04.JSON(t, value))
						to = target(t, s, "workspace/"+name, 1)
					case View:
						var sample struct {
							Version int `json:"viewed_version"`
						}
						study.Load(t, "evidence/"+ref.ID, &sample)
						place := fields{"branch": "base", "run": f.IDs["A"], "run_sha256": t04.SHA(t04.Read(t, s.Runs+"/"+f.IDs["A"]+"/run.json")), "map": "tree", "context": fields{}, "object": objectRef{"proposal", f.Proposal, sample.Version}}
						pos := fields{"place": place, "viewport": fields{}, "filters": fields{}, "breakpoint": nil, "version": 0, "discussion": nil}
						row := fields{"seq": i + 1, "at": stamp(now.Add(time.Minute)), "actor": "researcher", "type": "view", "request_id": id, "pos": pos}
						name := "sessions/" + s.Study.Key() + "/activity.jsonl"
						publish := func() *Target {
							b := t04.JSON(t, row)
							t04.Write(t, s.Workspace+"/"+name, append(append([]byte{}, activity...), append(b, '\n')...))
							return &Target{"workspace/" + name, t04.SHA(b), sample.Version}
						}
						if id == "next-ok" {
							for h := range 3 {
								switch h {
								case 0:
									delete(row, "pos")
									row["place"] = place
								case 1:
									delete(row, "request_id")
								case 2:
									pos["breakpoint"] = "bad"
								}
								bad := bind(t, s, id, fmt.Sprintf("wrong-view-%d", h), View, publish())
								expect(t, s.VerifyEvidence(id, end, *bad), Invalid, "view")
								delete(row, "place")
								row["pos"] = pos
								row["request_id"] = id
								pos["breakpoint"] = nil
							}
						}
						to = publish()
						activity = append(activity, append(t04.JSON(t, row), '\n')...)
					case Changes:
					default:
						t.Fatal("unknown synthetic evidence", k)
					}
					refs[k] = bind(t, s, id, id+"-"+string(k), k, to)
				}
				ch.Evidence[j] = *refs[k]
			}
			end.Checks[code] = ch
		}
		_, e = s.End("end-"+id, id, end)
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
					copy.AdoptedAt = stamp(instant(before).Add(-time.Minute))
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
			_, e = s.Decision("no-retest", "missing", dec)
			expect(t, e, RetestMissing, "retest")
			if m.Failed[Independent] != Reminder {
				t.Fatal(m)
			}
		}
		if id == "next-ok" {
			var ev Evidence
			t04.Must(t, s.Read("evidence/"+refs[View].ID+".json", &ev))
			ev.Target.Version++
			bad, e := s.Evidence("bad-version", "bad-version", ev)
			t04.Must(t, e)
			expect(t, s.VerifyEvidence(id, end, *bad), WrongVersion, "view")
			t04.Must(t, s.VerifyEvidence(id, end, *refs[View]))
		}
		t.Logf("%s %s %s", id, m.Status, t04.JSON(t, m.Failed))
	}
}
