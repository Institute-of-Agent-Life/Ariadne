package serve

import (
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	decided "github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
)

type madeDecision struct{ Decision decided.State }

// choose is a decision as the window sends it, before it was previewed.
func choose(id, kind string, body object) object {
	in := object{"request_id": id, "study": object{"id": "t01", "synthetic": true}, "kind": kind, "by": "tester", "reason": "合成理由", "evidence": []any{}}
	for name, v := range body {
		in[name] = v
	}
	return in
}

func (l *lab) preview(in object) (p decided.Preview) {
	l.Helper()
	l.ask("decisions/preview", in, &p)
	in["preview_sha256"] = p.SHA256
	return p
}
func (l *lab) decide(in object) decided.State {
	l.Helper()
	l.preview(in)
	var made madeDecision
	l.ask("decisions", in, &made)
	return made.Decision
}

type declined struct {
	Error       problem
	Preview     *decided.Preview
	Latest      json.RawMessage
	WithdrawnBy string `json:"withdrawn_by"`
	Decisions   []holding
}

// declines asks for something that is refused, and returns the whole answer.
func (l *lab) declines(status int, code, path string, in any) (x declined) {
	l.Helper()
	n, got := l.settled(path, in)
	must(l.T, json.Unmarshal(got, &x))
	if n != status || x.Error.Code != code || x.Error.Message == "" || strings.Contains(x.Error.Message, "/") {
		l.Fatalf("%s: %d %s", path, n, got)
	}
	return x
}

func mainlineOf(run string, base int) object {
	return object{"mainline": object{"run": run, "scope": "整支", "base_version": base}}
}

// mainlineObject names the mainline of the synthetic study in its history.
const mainlineObject = "mainline:t01@synthetic"
const line = "mainline?study=t01&synthetic=true"

// The researcher looks at a decision, confirms it, asks again after a lost answer,
// and takes it back.
func TestDecisionRoutes(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	type lines struct {
		Current  *decided.Mainline
		Versions []decided.Mainline
	}
	var now lines
	l.ask(line, nil, &now)
	if now.Current == nil || now.Current.Run != l.base || now.Versions == nil || len(now.Versions) != 0 {
		t.Fatalf("%+v", now)
	}
	first := choose("m1", "mainline", mainlineOf(l.other, now.Current.Version))
	p := l.preview(first)
	if p.Content.Mainline == nil || len(p.SHA256) != 64 {
		t.Fatalf("%+v", p)
	}
	if list, _ := os.ReadDir(l.work + "/decisions"); len(list) != 0 {
		t.Fatal("a preview decided something")
	}
	// Something changes between the preview and the confirmation.
	l.ask("notes", object{"request_id": "n1", "study": object{"id": "t01", "synthetic": true}, "branch": "all", "node": "n1", "base_version": 0, "text": "定义"}, nil)
	x := l.declines(409, "preview_stale", "decisions", first)
	if x.Preview == nil || x.Preview.SHA256 == p.SHA256 {
		t.Fatalf("%+v", x)
	}
	first["preview_sha256"] = x.Preview.SHA256
	var made, again madeDecision
	l.ask("decisions", first, &made)
	l.restart()
	l.ask("decisions", first, &again)
	if !reflect.DeepEqual(made, again) || made.Decision.Entry != record.EntryDecision || made.Decision.Seen == nil {
		t.Fatalf("%+v %+v", made, again)
	}
	other := choose("m1", "mainline", mainlineOf(l.base, 2))
	other["preview_sha256"] = first["preview_sha256"]
	if x = l.declines(409, "conflict", "decisions", other); !strings.Contains(x.Error.Message, "新的请求编号") {
		t.Fatalf("%+v", x)
	}
	// Another window starts from the mainline that was there before.
	late := choose("m2", "mainline", mainlineOf(l.other, 0))
	if x = l.declines(409, "moved", "decisions/preview", late); unpack[decided.Mainline](t, x.Latest).Version != 2 {
		t.Fatalf("%+v", x)
	}
	l.ask(line, nil, &now)
	if now.Current.Run != l.other || len(now.Versions) != 2 || now.Current.Notes["n1"] != 1 {
		t.Fatalf("%+v", now)
	}

	back := choose("w1", "withdraw", object{"withdraw": object{"target_decision": made.Decision.ID, "from_point": 1}})
	end := l.decide(back)
	l.ask(line, nil, &now)
	if now.Current.Run != l.base || now.Current.Version != 3 {
		t.Fatalf("%+v", now)
	}
	// The first request still gets its decision, and is told what became of it.
	if l.ask("decisions", first, &again); again.Decision.ID != made.Decision.ID || again.Decision.WithdrawnBy != end.ID {
		t.Fatalf("%+v", again)
	}
	back["request_id"] = "w2"
	if x = l.declines(409, "withdrawn", "decisions/preview", back); x.WithdrawnBy != end.ID {
		t.Fatalf("%+v", x)
	}
	l.declines(409, "final", "decisions/preview", choose("w3", "withdraw", object{"withdraw": object{"target_decision": end.ID, "from_point": nil}}))
	l.declines(404, "not_found", "decisions/preview", choose("w4", "withdraw", object{"withdraw": object{"target_decision": "dec-none", "from_point": nil}}))

	var list struct{ Decisions []decided.State }
	l.ask("decisions?study=t01&synthetic=true", nil, &list)
	if len(list.Decisions) != 2 || list.Decisions[0].WithdrawnBy != end.ID {
		t.Fatalf("%+v", list)
	}
	var told struct{ Entries []decided.Entry }
	l.ask("history?object="+mainlineObject, nil, &told)
	if len(told.Entries) != 2 || told.Entries[0].Reason != "合成理由" || told.Entries[0].DecidedBy != "tester" || told.Entries[0].Status != "withdrawn" {
		t.Fatalf("%+v", told)
	}
	l.declines(400, "bad_request", "history?object=nothing:t01", nil)
	l.declines(404, "not_found", "history?object=run:none", nil)

	// What is not a decision, or does not say of which study.
	for name, change := range map[string]func(object){
		"which study": func(in object) { in["study"] = object{"id": "t01"} },
		"nobody":      func(in object) { in["by"] = " " },
		"no reason":   func(in object) { in["reason"] = "" },
		"unknown":     func(in object) { in["entry"] = "cli" },
		"no digest":   func(in object) { delete(in, "preview_sha256") },
	} {
		in := choose("bad", "mainline", mainlineOf(l.other, 3))
		in["preview_sha256"] = strings.Repeat("0", 64)
		if change(in); name != "" {
			l.declines(400, "bad_request", "decisions", in)
		}
	}
	for _, path := range []string{"decisions?study=t01", "mainline?study=t01", "decisions?synthetic=true"} {
		l.declines(400, "bad_request", path, nil)
	}
	if l.ask("decisions?study=t01&synthetic=false", nil, &list); len(list.Decisions) != 0 {
		t.Fatalf("%+v", list)
	}
}

// A passage goes into the version of the note that was shown, or nowhere.
func TestAdoptTextRoute(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	save := func(id, branch, text string, base int) {
		l.ask("notes", object{"request_id": id, "study": object{"id": "t01", "synthetic": true}, "branch": branch, "node": "n1", "base_version": base, "text": text}, nil)
	}
	save("a", "all", "支线定义", 0)
	save("b", "base", "主线", 0)
	in := choose("t1", "adopt_text", object{"text": object{"source_note": object{"branch": "all", "node": "n1"}, "source_version": 1, "source_start": 0, "source_end": 2, "target_note": object{"branch": "base", "node": "n1"}, "target_base_version": 1, "target_start": 2, "target_end": 2, "op": "insert"}})
	if p := l.preview(in); p.Passage == nil {
		t.Fatalf("%+v", p)
	}
	save("c", "base", "主线改过", 1)
	x := l.declines(409, "conflict", "decisions", in)
	if latest := unpack[notes.Version](t, x.Latest); latest.Version != 2 || !strings.Contains(x.Error.Message, "重新选择位置") {
		t.Fatalf("%+v", x)
	}
	in["text"].(object)["target_base_version"] = 2
	made := l.decide(in)
	var got struct{ Note notes.Version }
	l.ask("notes?study=t01&synthetic=true&branch=base&node=n1", nil, &got)
	if got.Note.Text != "主线支线改过" || got.Note.DecisionRequestID != made.RequestID {
		t.Fatalf("%+v", got)
	}
}

func (l *lab) proposal(id string) (p branch.Proposal) {
	l.Helper()
	code, got := l.call("proposals", branch.Input{RequestID: id, Base: branch.Base{Run: l.base}, Scope: "batch", Changes: []branch.Change{{Lever: "dedupe", Old: "text", New: "all"}}, Reason: "逐条", Label: "合成", Purpose: "核对", CreatedBy: "tester"})
	if code/100 != 2 {
		l.Fatal(code, string(got))
	}
	must(l.T, json.Unmarshal(got, &p))
	return p
}

func holdOn(p branch.Proposal, scope, id string) object {
	return object{"hold": object{"proposal": p.ID, "reopen_condition": "有新的合成证据", "impact": object{"scope": scope, "id": id}}}
}

// Work in a direction that was deferred stops with the reason. After the
// withdrawal nothing starts by itself, and a refused request stays refused.
func TestDeferredWork(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	p := l.proposal("p1")
	in := l.want("sent-late", "helper", "核對產品月的規則。")
	shown := l.shown(in)
	hold := l.decide(choose("h1", "defer", holdOn(p, "task", shown.Task)))
	check := func(x declined) {
		t.Helper()
		if len(x.Decisions) != 1 || x.Decisions[0].ID != hold.ID || x.Decisions[0].Reason != "合成理由" || x.Decisions[0].ReopenCondition != "有新的合成证据" || !strings.Contains(x.Error.Message, "合成理由") || !strings.Contains(x.Error.Message, "先撤回") {
			t.Fatalf("%+v", x)
		}
	}
	check(l.declines(409, "held", "delegations", in))
	check(l.declines(409, "held", "tasks/"+shown.Task+"/resume", stopping("go-1")))
	if v := l.look(shown.Task); v.State.State != "held" || v.State.Decision != hold.ID || !strings.Contains(v.State.Detail, "合成理由") || len(v.Jobs) != 1 || v.Jobs[0].Cause == nil || v.Jobs[0].Cause.Kind != jobs.CauseHeld {
		t.Fatal(string(encoded(v)))
	}
	l.restart()
	if v := l.look(shown.Task); v.State.State != "held" {
		t.Fatal(string(encoded(v)))
	}
	// So is a preview of a proposal that was rejected, for the researcher too.
	no := l.decide(choose("h2", "reject", holdOn(p, "proposal", p.ID)))
	if x := l.declines(409, "held", "proposals/"+p.ID+"/previews", object{"request_id": "v1"}); len(x.Decisions) != 1 || x.Decisions[0].ID != no.ID || !strings.Contains(x.Error.Message, "已否决") {
		t.Fatalf("%+v", x)
	}

	back := func(id, target string) {
		l.decide(choose(id, "withdraw", object{"withdraw": object{"target_decision": target, "from_point": nil}}))
	}
	back("b1", hold.ID)
	back("b2", no.ID)
	if v := l.look(shown.Task); v.State.State != "blocked" || !strings.Contains(v.State.Detail, "重新提出") || l.launches() != 0 {
		t.Fatal(string(encoded(v)), l.launches())
	}
	for _, x := range []declined{l.declines(409, "held", "delegations", in), l.declines(409, "held", "proposals/"+p.ID+"/previews", object{"request_id": "v1"})} {
		if x.Decisions[0].WithdrawnBy == "" || !strings.Contains(x.Error.Message, "已经撤回") || !strings.Contains(x.Error.Message, "新的请求编号") {
			t.Fatalf("%+v", x)
		}
	}
	next := l.want("sent-again", "helper", "核對產品月的規則。")
	l.shown(next)
	l.ask("delegations", next, nil)
	l.until("the launch", func() bool { return l.launches() == 1 })
	if code, got := l.call("proposals/"+p.ID+"/previews", object{"request_id": "v2"}); code/100 != 2 {
		t.Fatal(code, string(got))
	}
}

// Of two decisions that held a request back, the reason is that of the one that
// still does, and that is the one to withdraw.
func TestTwoDecisionsInTheWay(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	p := l.proposal("p1")
	in := l.want("late", "helper", "核對產品月的規則。")
	shown := l.shown(in)
	for id, kind := range map[string]string{"h1": "defer", "h2": "reject"} {
		one := choose(id, kind, holdOn(p, "task", shown.Task))
		one["reason"] = "理由" + id
		l.decide(one)
	}
	both := l.declines(409, "held", "delegations", in).Decisions
	if len(both) != 2 {
		t.Fatalf("%+v", both)
	}
	l.decide(choose("b1", "withdraw", object{"withdraw": object{"target_decision": both[0].ID, "from_point": nil}}))
	x := l.declines(409, "held", "delegations", in)
	if len(x.Decisions) != 2 || x.Decisions[0].WithdrawnBy == "" || x.Decisions[1].WithdrawnBy != "" || !strings.Contains(x.Error.Message, both[1].Reason) || strings.Contains(x.Error.Message, both[0].Reason) || !strings.Contains(x.Error.Message, "先撤回") {
		t.Fatalf("%+v", x)
	}
	if v := l.look(shown.Task); v.State.Decision != both[1].ID || !strings.Contains(v.State.Detail, both[1].Reason) {
		t.Fatal(string(encoded(v)))
	}
}

// What was already sent to a service is asked to stop there too.
func TestDeferredAtService(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	cancelled := make(chan struct{}, 8)
	l.yuki.cancel = func(w http.ResponseWriter) bool {
		cancelled <- struct{}{}
		return false
	}
	p := l.proposal("p1")
	in := l.want("away", "yuki", "核對產品月的規則。")
	made := l.shown(in)
	l.yuki.set("running", 2, true)
	l.ask("delegations", in, nil)
	// What the evidence is still doing belongs to what the researcher confirms.
	look := choose("h0", "reject", holdOn(p, "proposal", p.ID))
	look["evidence"] = []object{{"kind": "task", "id": made.Task}}
	var seen struct {
		Versions struct {
			Working []record.Ref `json:"evidence_work"`
		}
	}
	if l.ask("decisions/preview", look, &seen); len(seen.Versions.Working) != 1 || seen.Versions.Working[0].ID != made.Job && seen.Versions.Working[0].ID != jobs.ID("away") || seen.Versions.Working[0].State == "" {
		t.Fatalf("%+v", seen)
	}
	hold := l.decide(choose("h1", "defer", holdOn(p, "task", made.Task)))
	if len(hold.Outputs) != 1 || hold.Outputs[0].Kind != "job" {
		t.Fatalf("%+v", hold.Outputs)
	}
	l.until("the cancellation", func() bool { return len(cancelled) > 0 })
	l.until("its end", func() bool { v := l.look(made.Task); return v.Jobs[0].Terminal() })
	if v := l.look(made.Task); v.Jobs[0].Cause == nil || v.Jobs[0].Cause.Decisions[0] != hold.ID || l.yuki.posts() != 1 {
		t.Fatal(string(encoded(v)))
	}
}

// Decisions that cannot be read may cover anything. Nothing new starts, and the
// researcher is told why.
func TestDamagedDecision(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	made := l.decide(choose("m1", "mainline", mainlineOf(l.other, 0)))
	in := l.want("later", "helper", "核對產品月的規則。")
	shown := l.shown(in)
	file := l.work + "/decisions/" + made.ID + ".json"
	whole := contents(t, file)
	must(t, os.WriteFile(file, []byte(strings.Replace(string(whole), "合成理由", "别的理由", 1)), 0600))
	for path, body := range map[string]any{"decisions?study=t01&synthetic=true": nil, line: nil, "delegations": in, "decisions/preview": choose("m2", "mainline", mainlineOf(l.base, 2))} {
		if x := l.declines(409, "damaged", path, body); !strings.Contains(x.Error.Message, "备份") {
			t.Fatalf("%+v", x)
		}
	}
	if v := l.look(shown.Task); v.State.State != "blocked" || !strings.Contains(v.State.Detail, "备份") || l.launches() != 0 {
		t.Fatal(string(encoded(v)))
	}
	must(t, os.WriteFile(file, whole, 0600))
	l.ask("decisions?study=t01&synthetic=true", nil, nil)
}
