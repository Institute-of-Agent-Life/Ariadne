package serve

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/assist"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ideas"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/suggest"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/yuki"
)

// desk serves tasks, jobs, permissions and drafts. All of its routes need the
// token of the window. Nothing that a model can reach calls them.
type desk struct {
	*agent.Runner
	s         *jobs.Store
	branches  *branch.Dispatcher // for the stores of delegated tasks
	bench     *Bench
	picks     *store
	runs      string
	work      *os.Root
	engine    *engine
	ending    context.Context // ends the event streams
	asking    sync.WaitGroup  // for searches that an earlier core left
	news      news
	relinking sync.Mutex

	mu    sync.Mutex
	turns map[string]*sync.Mutex // one per request id and per discussion

	uploads sync.Mutex
}

func openDesk(ctx context.Context, a *api) (*desk, error) {
	runs, work := a.runs, a.store.work
	r, e := agent.Open(runs.Name(), work.Name())
	if e != nil {
		return nil, e
	}
	b, e := branch.Open(runs.Name(), work.Name())
	if e != nil {
		r.Close()
		return nil, e
	}
	bench, e := OpenBench(b, runs.Name(), work.Name())
	if e != nil {
		b.Close()
		r.Close()
		return nil, e
	}
	d := &desk{Runner: r, s: r.Jobs(), branches: b, bench: bench, picks: a.store, runs: runs.Name(), work: work, engine: newEngine(r), ending: ctx, turns: map[string]*sync.Mutex{}}
	d.engine.advance = d.advance
	d.Whole = func(task string) error { _, e := (&visit{desk: d}).talk(task); return e }
	return d, nil
}
func (d *desk) Close() {
	d.asking.Wait()
	d.bench.Close()
	d.branches.Close()
	d.Runner.Close()
}

// advance does the next thing for a task of either kind.
func (d *desk) advance(ctx context.Context, task string, seen []string) (agent.State, error) {
	if delegated(task) {
		return d.follow(task)
	}
	return d.Proceed(ctx, task, seen)
}

var (
	plainID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	// The stores take a longer id for a study, so the routes about one do too.
	studyID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$`)
)

// What the researcher has to state for decisions that cannot be taken back.
const (
	confirmPolicy = "我確認這份策略"
	confirmBudget = "我確認這份額度與價格"
	confirmCost   = "我接受這次費用"
	confirmRisk   = "我批准繼續這項工作"
)

// describe keeps paths and text from outside out of a message.
func describe(e error) string {
	if x := explain(e); x != nil {
		return x.text
	}
	var unsaid *jobs.UnsaidError
	if errors.As(e, &unsaid) {
		return unsaid.Error() // which record it is matters more than what it blocks
	}
	for _, known := range []error{errUnrecorded, errWhoseStudy, errNotSent, errClosing, errNotShown, errChanged, errSameStep, errPending, jobs.ErrStopped, jobs.ErrTaken, jobs.ErrRisk, jobs.ErrBudget, budget.ErrLimit, budget.ErrUnsaid, model.ErrSettings, agent.ErrInvalid, agent.ErrAccess, branch.ErrStale, yuki.ErrOffline, yuki.ErrChannel, assist.ErrSetting, assist.ErrSandbox, assist.ErrCopy, jobs.ErrUnverified, policy.ErrDenied, egress.ErrRestricted, jobs.ErrConflict, refs.ErrNotFound, refs.ErrDigest, refs.ErrStudy, refs.ErrKind, refs.ErrInvalid, refs.ErrConflict, refs.ErrDecision, refs.ErrIdentity, library.ErrFile, library.ErrTooLarge, suggest.ErrNotSupported, suggest.ErrAssistant} {
		if errors.Is(e, known) {
			return known.Error()
		}
	}
	return "無法讀取或保存工作紀錄"
}

func status(e error) (int, string) {
	if x := explain(e); x != nil {
		return x.status, x.code
	}
	if code := detailed(e); code != "" {
		return 409, code
	}
	for _, x := range []struct {
		error
		status int
		code   string
	}{
		{errUnrecorded, 503, "unrecorded"}, {errNotSent, 503, "cancelled"}, {lineage.ErrIneligible, 409, "ineligible"},
		{lineage.ErrBadRequest, 400, "bad_request"}, {agent.ErrInvalid, 400, "bad_request"}, {agent.ErrAccess, 409, "access"}, {branch.ErrInvalid, 400, "bad_request"}, {branch.ErrStale, 409, "stale"}, {model.ErrSettings, 400, "bad_request"}, {yuki.ErrChannel, 400, "settings"}, {assist.ErrSetting, 400, "settings"},
		{yuki.ErrOffline, 503, "offline"}, {assist.ErrSandbox, 409, "sandbox"}, {assist.ErrCopy, 409, "stale"},
		{lineage.ErrNotFound, 404, "not_found"}, {os.ErrNotExist, 404, "not_found"},
		{jobs.ErrTaken, 409, "taken_over"}, {jobs.ErrRisk, 409, "risk"}, {jobs.ErrBudget, 409, "budget"}, {budget.ErrLimit, 409, "limit"},
		{jobs.ErrUnverified, 409, "unverified"}, // what can pass later is no refusal
		{policy.ErrDenied, 403, "unauthorized"}, {egress.ErrRestricted, 403, "restricted"}, {jobs.ErrConflict, 409, "conflict"},
		{refs.ErrNotFound, 404, "not_found"}, {refs.ErrInvalid, 400, "bad_request"}, {refs.ErrIdentity, 403, "unauthorized"}, {refs.ErrConflict, 409, "conflict"},
		{refs.ErrDigest, 409, "digest"}, {refs.ErrStudy, 409, "study"}, {refs.ErrKind, 409, "unsupported"}, {refs.ErrDecision, 409, "stale"},
		{library.ErrFile, 400, "file"}, {library.ErrTooLarge, 413, "payload_too_large"}, {suggest.ErrNotSupported, 409, "unsupported"}, {suggest.ErrAssistant, 403, "unauthorized"},
	} {
		if errors.Is(e, x.error) {
			return x.status, x.code
		}
	}
	return 500, "internal"
}

func refuse(w http.ResponseWriter, e error) {
	if x := explain(e); x != nil {
		x.send(w)
		return
	}
	status, code := status(e)
	text := describe(e)
	switch code {
	case "bad_request":
		text = "請求內容無效"
	case "not_found":
		text = "找不到請求的對象"
	case "internal":
		if errors.Is(e, refs.ErrDamaged) {
			text = damagedText
		}
	}
	if said, more := detail(e); said != "" {
		more["error"] = problem{Code: code, Message: said}
		reply(w, status, more)
		return
	}
	reject(w, status, code, text, nil)
}

// wait lets one request of a name pass at a time, until it calls release. It comes
// before dispatch.lock: nobody who has that lock waits here.
func (d *desk) wait(name string) (release func()) {
	d.mu.Lock()
	turn := d.turns[name]
	if turn == nil {
		turn = &sync.Mutex{}
		d.turns[name] = turn
	}
	d.mu.Unlock()
	turn.Lock()
	return turn.Unlock
}

// done keeps the answer to a write. A repeated request does nothing again, even
// if other requests came in between, and gets the same answer unless its route
// says how work stands.
type done struct {
	SHA256 string `json:"request_sha256"`
	What   string `json:"what"`
	At     string `json:"at"`
	// Failed says that the request was refused and had no effect. It may be
	// sent again, also in a corrected form.
	Failed bool `json:"failed,omitempty"`
	// Stuck is the turn that a request to go on with a task may try again. One
	// that got stuck after the request needs a new decision.
	Stuck string `json:"stuck_turn,omitempty"`
	// Answer is absent until the request was carried out.
	Answer json.RawMessage `json:"answer,omitempty"`
}

// once runs a request. If an earlier attempt was cut off, nobody knows whether
// it had an effect. Then found looks for that effect first and returns the
// answer that belongs to it, or nil if there is none. The same request is one with the
// same bytes. Any other is refused, which does nothing twice.
func (d *desk) once(id, what string, body []byte, found, run func() (any, error)) (any, error) {
	if !plainID.MatchString(id) {
		return nil, lineage.ErrBadRequest
	}
	defer d.wait(id)()
	sum := sha256.Sum256(append([]byte(what+"\n"), body...))
	digest := hex.EncodeToString(sum[:])
	name := "core-requests/" + id + ".json"
	var old done
	data, e := d.work.ReadFile(name)
	if e == nil {
		if json.Unmarshal(data, &old) != nil || old.SHA256 == "" {
			return nil, jobs.ErrUnverified
		}
		if old.SHA256 != digest && !(old.Failed && old.What == what) {
			return nil, jobs.ErrConflict
		}
		if old.Answer != nil {
			return old.Answer, nil
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	var v any
	cut := old.SHA256 != "" && !old.Failed
	if cut && found != nil {
		// What an interrupted write left half done is completed first.
		if e = d.s.Locked(func() error { return nil }); e != nil {
			return nil, e
		}
		if v, e = found(); e != nil {
			return nil, e
		}
	}
	if v == nil {
		if !cut {
			old = done{SHA256: digest, What: what, Stuck: d.stuck(what), At: time.Now().UTC().Format(time.RFC3339Nano)}
			if e = d.keep(name, old); e != nil {
				return nil, e
			}
		}
		if v, e = run(); e != nil {
			// After any other error the effect is as unknown as after a crash, and
			// a refusal now says nothing about an earlier attempt.
			if n, code := status(e); n < 500 && code != "unverified" && code != "damaged" && !cut {
				old.Failed = true
				e = errors.Join(e, d.keep(name, old))
			}
			return nil, e
		}
	}
	if old.Answer, e = json.Marshal(v); e != nil {
		return nil, e
	}
	if e = d.s.Boundary("core-answer"); e != nil {
		return nil, e
	}
	return old.Answer, d.keep(name, old)
}

// stuck is asked before the request does anything. If the turns cannot be read,
// none is tried again, and the task itself will say what is wrong.
func (d *desk) stuck(what string) string {
	parts := strings.Split(what, "/")
	if len(parts) != 5 || parts[2] != "tasks" || !strings.HasPrefix(parts[3], "agent-") || parts[4] != "resume" && parts[4] != "inputs" {
		return ""
	}
	turn, _ := d.Stuck(parts[3])
	return turn
}

func (c *visit) request(id string) (x done, e error) {
	data, e := c.work.ReadFile("core-requests/" + id + ".json")
	if e != nil || json.Unmarshal(data, &x) != nil {
		e = errors.Join(e, jobs.ErrUnverified)
	}
	return x, e
}

// overruled reports a later pause or resume of what the request was about, or
// of one of the others, such as "jobs/<id>".
func (c *visit) overruled(request string, others ...string) (bool, error) {
	mine, e := c.request(request)
	if e != nil {
		return false, e
	}
	names, e := c.dir("core-requests")
	if e != nil {
		return false, e
	}
	since, e := time.Parse(time.RFC3339Nano, mine.At)
	if e != nil {
		return false, jobs.ErrUnverified
	}
	for _, name := range names {
		x, e := c.request(strings.TrimSuffix(name, ".json"))
		if e != nil {
			return false, e
		}
		at, e := time.Parse(time.RFC3339Nano, x.At)
		if e != nil {
			return false, jobs.ErrUnverified
		}
		of, op := path.Dir(x.What), path.Base(x.What)
		same := of == path.Dir(mine.What) || slices.Contains(others, strings.TrimPrefix(of, "POST /v1/"))
		if at.After(since) && !x.Failed && same && (op == "pause" || op == "resume") {
			return true, nil
		}
	}
	return false, nil
}

func (d *desk) keep(name string, v any) error {
	return d.s.Locked(func() error { return d.s.SaveLocked(name, v) })
}

type route struct {
	method, path string
	run          func(*visit) (any, error)
}

// answer is the only way out of a route. What it says about one study is searched
// for results here. The other routes do that themselves, for each study in their
// answer, or have nothing that anybody wrote.
func (x route) answer(c *visit) (any, error) {
	if e := Named(c.body); e != nil {
		return nil, e
	}
	if e := c.agrees(); e != nil {
		return nil, e
	}
	v, e := x.run(c)
	e = because(c.work, e) // a reason can quote a result too
	if study, one := c.about(); one || errors.As(e, new(*told)) {
		return c.bench.Shown.Said("task", study, v, e)
	}
	return v, e
}

// about finds the study of a request. That of a task is what is known of the task,
// whatever the request adds to it.
func (c *visit) about() (study About, one bool) {
	if c.ofTask() {
		return c.studyOf(c.id), true
	}
	if c.topic.ID != "" {
		return c.topic, true
	}
	study, _ = oneStudy(c.said())
	return study, study.ID != "" || c.r.URL.Query().Has("study")
}

func (c *visit) ofTask() bool {
	return strings.HasPrefix(c.path, "tasks/") || strings.HasPrefix(c.path, "discussions/")
}

// agrees refuses a request that names another study than the one it is about. The
// study of an object that has no task is compared by the route that reads it.
func (c *visit) agrees() error {
	_, e := oneStudy(c.said())
	return e
}

// asksFor refuses a request whose address names another study than that of the object
// that was read.
func (c *visit) asksFor(s record.Study) error {
	_, e := oneStudy(append(c.addressed(), Whole(refs.Study(s))))
	return e
}

func (c *visit) said() []About {
	out := append(c.addressed(), studyIn(c.body))
	if c.ofTask() {
		out = append(out, c.studyOf(c.id)) // its route says if the task is lost
	} else if rest, ok := strings.CutPrefix(c.path, "session/"); ok {
		id, _, _ := strings.Cut(rest, "/")
		out = append(out, About{ID: id})
	}
	return out
}

// addressed is what the address says.
func (c *visit) addressed() (out []About) {
	q := c.r.URL.Query()
	for _, id := range q["study"] {
		out = append(out, About{ID: id})
	}
	for _, kind := range q["synthetic"] {
		var x About
		_ = json.Unmarshal([]byte(kind), &x.Kind) // anything else does not say it
		out = append(out, x)
	}
	return out
}

// oneStudy puts together what is said of one study. Each part can leave something out.
func oneStudy(said []About) (one About, e error) {
	for _, x := range said {
		if one.ID != "" && x.ID != "" && x.ID != one.ID || one.Kind != jobs.Unsaid && x.Kind != jobs.Unsaid && x.Kind != one.Kind {
			return About{}, tell(400, "bad_request", "请求里写了两个不同的研究，没有执行。请只写明一个研究", nil)
		}
		one = About{cmp.Or(one.ID, x.ID), cmp.Or(one.Kind, x.Kind)}
	}
	return one, nil
}

// studyIn reads the study that a document names, as a whole or by its id, with the
// kind beside it.
func studyIn(raw []byte) (study About) {
	var x, whole struct {
		ID    string          `json:"id"`
		Study json.RawMessage `json:"study"`
		Kind  json.RawMessage `json:"synthetic"`
	}
	if json.Unmarshal(raw, &x) != nil {
		return About{}
	}
	if json.Unmarshal(x.Study, &study.ID) != nil {
		if json.Unmarshal(x.Study, &whole) != nil {
			return About{}
		}
		study.ID, x.Kind = whole.ID, whole.Kind
	}
	_ = json.Unmarshal(x.Kind, &study.Kind)
	return study
}

func (d *desk) studyOf(task string) About { return TaskStudy(d.work, d.runs, task) }

// TaskStudy names the study of a task, or none if nobody can tell.
func TaskStudy(work *os.Root, runs, task string) About {
	raw, e := work.ReadFile("tasks/" + task + "/task.json")
	if errors.Is(e, os.ErrNotExist) && plainID.MatchString(task) {
		// The log has a task before there is a file of it.
		rows, _ := (&jobs.Store{Root: work}).Read(&jobs.Cursor{})
		for _, ev := range rows {
			if ev.Type == "task" && ev.TaskID == task {
				raw = ev.Data
			}
		}
	}
	a := studyIn(raw)
	t := lineage.Identify(work, runs, jobs.Task{ID: task, Study: a.ID, Synthetic: a.Kind})
	return About{t.Study, t.Synthetic}
}

type visit struct {
	*desk
	r     *http.Request
	path  string // after the version, without any escapes
	id    string // the part of the path that names one object
	body  []byte
	topic About // what the answer is about, if the request does not say it
}

// write runs f once for the request id in the body. Without found, f itself has
// to be safe to run again.
func write[T any](f func(*visit, string, T) (any, error)) func(*visit) (any, error) {
	return writeOnce(f, nil)
}
func writeOnce[T any](f, found func(*visit, string, T) (any, error)) func(*visit) (any, error) {
	return writeNow(f, found, nil)
}

// writeNow is for an answer that says how work stands. What was kept goes out of
// date, so a request that was answered before is told what now finds. Nil from
// there leaves the old answer.
func writeNow[T any](f, found, now func(*visit, string, T) (any, error)) func(*visit) (any, error) {
	return func(c *visit) (any, error) {
		var in struct {
			writeID
			Body T `json:"body"`
		}
		if !input(c.body, &in) || in.RequestID == "" {
			return nil, lineage.ErrBadRequest
		}
		kept := true
		var before func() (any, error)
		if found != nil {
			before = func() (any, error) { kept = false; return found(c, in.RequestID, in.Body) }
		}
		v, e := c.once(in.RequestID, c.r.Method+" /v1/"+c.path, c.body, before, func() (any, error) { kept = false; return f(c, in.RequestID, in.Body) })
		if e != nil || !kept || now == nil {
			return v, e
		}
		if x, e := now(c, in.RequestID, in.Body); e != nil || x != nil {
			return x, e
		}
		return v, nil
	}
}

func taskNow[T any](c *visit, _ string, _ T) (any, error) { return c.task(c.id) }

func jobNow[T any](c *visit, _ string, _ T) (any, error) {
	v, e := c.job(c.id)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil // a registration that conflicted has no job
	}
	return v, e
}

type nothing struct{}

var routes = slices.Concat(sceneRoutes, decisionRoutes, discussionRoutes, newsRoutes, libraryRoutes, modelRoutes, []route{
	{"GET", "tasks", (*visit).tasks},
	{"POST", "tasks", (*visit).newTask},
	{"GET", "tasks/*", func(c *visit) (any, error) { return c.task(c.id) }},
	{"POST", "delegations", (*visit).delegate},
	{"POST", "channels/*/ideas", write((*visit).pullIdeas)},
	{"POST", "tasks/*/inputs", write((*visit).addInput)},
	{"POST", "tasks/*/pause", writeOnce((*visit).pauseTask, (*visit).pausedTask)},
	{"POST", "tasks/*/resume", writeOnce((*visit).resumeTask, (*visit).pausedTask)},
	{"POST", "tasks/*/stop", writeNow((*visit).stopTask, nil, taskNow)},
	{"POST", "tasks/*/takeover", writeNow((*visit).takeOver, nil, (*visit).takeOver)},
	{"POST", "tasks/*/handback", writeNow((*visit).handBack, nil, (*visit).handBack)},
	{"GET", "jobs", (*visit).jobs},
	{"GET", "jobs/*", func(c *visit) (any, error) { return c.job(c.id) }},
	{"POST", "jobs/*/stop", writeNow((*visit).stopJob, nil, jobNow)},
	{"POST", "jobs/*/pause", writeNow((*visit).pauseJob, (*visit).pausedJob, jobNow)},
	{"POST", "jobs/*/resume", writeNow((*visit).resumeJob, (*visit).resumedJob, jobNow)},
	{"POST", "jobs/*/review", writeNow((*visit).review, nil, (*visit).review)},
	{"POST", "jobs/*/resolve", writeNow((*visit).resolveJob, (*visit).resolvedJob, jobNow)},
	{"GET", "policy/*", (*visit).policy},
	{"POST", "policy/*", writeOnce((*visit).setPolicy, (*visit).policySet)},
	{"GET", "grant-objects/*", (*visit).object},
	{"GET", "budget", (*visit).budget},
	{"POST", "budget", writeOnce((*visit).setBudget, (*visit).budgetSet)},
	{"POST", "budget/confirm", writeNow((*visit).confirmBudget, (*visit).budgetConfirmed, func(c *visit, _ string, in costRequest) (any, error) { return c.job(in.Job) })},
	{"GET", "channels", (*visit).channels},
	{"POST", "channels/*/probe", write((*visit).probe)},
	{"POST", "channels/*/capability", write((*visit).capability)},
	{"GET", "code-changes/*", (*visit).codeChange},
	{"GET", "code-grants/*", (*visit).codeGrant},
	{"GET", "drafts", (*visit).drafts},
	{"GET", "drafts/*", (*visit).draft},
	{"POST", "drafts", write((*visit).saveDraft)},
	{"GET", "egress/*", (*visit).sent},
	{"GET", "acceptance", (*visit).acceptance},
})

// match returns what stands in place of the last star.
func match(pattern string, path []string) (string, bool) {
	parts, id, may := strings.Split(pattern, "/"), "", plainID
	if slices.Contains([]string{"starts", "policy", "session"}, parts[0]) {
		may = studyID
	}
	if len(parts) != len(path) {
		return "", false
	}
	for i, p := range parts {
		if p == "*" {
			if id = path[i]; !may.MatchString(id) {
				return "", false
			}
		} else if p != path[i] {
			return "", false
		}
	}
	return id, true
}

// serve answers a route of the desk, and reports false for any other.
func (d *desk) serve(w http.ResponseWriter, r *http.Request, path []string, body []byte) bool {
	if r.Method == "GET" && path[0] == "events" && (len(path) == 1 || len(path) == 2 && path[1] == "stream") {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		defer context.AfterFunc(d.ending, cancel)()
		d.s.Handler(d.eventsShown).ServeHTTP(w, r.WithContext(ctx))
		return true
	}
	for _, x := range routes {
		id, ok := match(x.path, path)
		if !ok || x.method != r.Method {
			continue
		}
		v, e := x.answer(&visit{desk: d, r: r, path: strings.Join(path, "/"), id: id, body: body})
		var c *jobs.DraftConflict
		switch {
		case errors.As(e, &c):
			reply(w, 409, map[string]any{"error": problem{Code: "draft_conflict", Message: c.Error()}, "start": c.Start, "theirs": c.Theirs, "yours": c.Yours, "fields": c.Fields})
		case e != nil:
			refuse(w, e)
		default:
			reply(w, 200, v)
		}
		return true
	}
	return false
}

// eventsShown writes down the results that a part of the log quotes, for the study of
// the task that each event is about.
func (d *desk) eventsShown(rows []jobs.Event) error {
	of, studies := map[About][]jobs.Event{}, map[string]About{}
	for _, ev := range rows {
		study, known := studies[ev.TaskID]
		if !known {
			study = d.studyOf(ev.TaskID)
			studies[ev.TaskID] = study
		}
		of[study] = append(of[study], ev)
	}
	for study, list := range of {
		if e := d.bench.Shown.NoteReply("task", study, list); e != nil {
			return e
		}
	}
	return nil
}

// fields names the columns of a study.
type fields struct {
	Key       string   `json:"key"`
	Account   string   `json:"account"`
	Text      string   `json:"text"`
	Label     string   `json:"label"`
	Relations []string `json:"relations"`
}

type taskRequest struct {
	RequestID string       `json:"request_id"`
	Channel   string       `json:"channel"`
	Study     string       `json:"study"`
	Base      string       `json:"base_run"`
	Fields    fields       `json:"fields"`
	Selection string       `json:"selection"`
	Goal      string       `json:"goal"`
	By        string       `json:"by"`
	Limits    agent.Limits `json:"limits"`
	Copy      string       `json:"copy_sha256"`
	From      string       `json:"continues_from"`
	Hints     bool         `json:"hints"`    // the model may point the researcher to something
	Executor  string       `json:"executor"` // as the researcher saw it behind the channel
}

// newTask shows the visible copy first. Only its digest creates the task. The
// task and its handoff use the request id themselves.
func (c *visit) newTask() (any, error) {
	var in taskRequest
	if !input(c.body, &in) || !plainID.MatchString(in.RequestID) {
		return nil, lineage.ErrBadRequest
	}
	if in.Copy == "" && in.From == "" {
		return c.createTask(in)
	}
	return c.once(in.RequestID, "POST /v1/"+c.path, c.body, nil, func() (any, error) { return c.createTask(in) })
}

func (c *visit) createTask(in taskRequest) (any, error) {
	s, e := c.settings(in.Channel)
	if e != nil {
		return nil, e
	}
	q := agent.Request{RequestID: in.RequestID, Settings: s, Study: in.Study, Base: in.Base, Fields: egress.Fields(in.Fields), Selection: in.Selection, Goal: in.Goal, By: in.By, Limits: in.Limits, Copy: in.Copy, Executor: in.Executor, Hints: in.Hints}
	var id string
	switch {
	case in.From != "":
		id, e = c.Continue(in.From, q)
	case in.Copy == "":
		shown, e := c.Preview(q)
		if e != nil {
			return nil, e
		}
		return map[string]any{"created": false, "visible_copy": shown}, nil
	default:
		id, e = c.Create(q)
	}
	if e != nil {
		return nil, e
	}
	if c.engine.state(id).State == "idle" {
		turns, e := c.Turns(id)
		if e != nil {
			return nil, e
		}
		if len(turns) == 0 {
			c.engine.drive(id, "")
		}
	}
	return map[string]any{"created": true, "task_id": id}, nil
}

type taskView struct {
	Task     jobs.Task      `json:"task"`
	Agent    *agent.View    `json:"agent"`
	Errand   *errandView    `json:"delegation"`
	State    agent.State    `json:"state"`
	Paused   bool           `json:"paused"`
	Takeover *jobs.Takeover `json:"takeover"`
	Jobs     []jobView      `json:"jobs"`
	// Background says that the policy lets the task go on without a window.
	Background bool `json:"background"`
}

func (c *visit) task(id string) (*taskView, error) {
	v, e := c.taskOf(id)
	if e == nil {
		e = c.told(v)
	}
	if e != nil {
		return nil, e
	}
	return v, nil
}

// told writes down the results that the tasks quote, before they are shown.
func (c *visit) told(tasks ...*taskView) error {
	of := map[About][]*taskView{}
	for _, v := range tasks {
		study := About{v.Task.Study, v.Task.Synthetic}
		of[study] = append(of[study], v)
	}
	for study, list := range of {
		if e := c.bench.Shown.NoteReply("task", study, list); e != nil {
			return e
		}
	}
	return nil
}

// progress reads how a task of a model stands, from its own files only.
func (c *visit) progress(id string) (agent.View, agent.State, error) {
	// The state is read first: a task that ends meanwhile then looks as if it still
	// ran, and not as if it had ended with an unfinished turn.
	state := c.engine.state(id)
	if state.State == "idle" {
		state = c.Rest(id)
	}
	x, e := c.Show(id)
	if e != nil {
		return x, state, e
	}
	return x, c.onHold(id, state), nil
}

func (c *visit) taskOf(id string) (*taskView, error) {
	data, e := c.work.ReadFile("tasks/" + id + "/task.json")
	if e != nil {
		return nil, e
	}
	v := &taskView{Jobs: []jobView{}}
	if json.Unmarshal(data, &v.Task) != nil || v.Task.ID != id {
		return nil, jobs.ErrUnverified
	}
	v.Task = lineage.Identify(c.work, c.runs, v.Task)
	if strings.HasPrefix(id, "agent-") {
		x, state, e := c.progress(id)
		if e != nil {
			return nil, e
		}
		v.Agent, v.State, v.Paused = &x, state, c.Paused(id)
		v.Background = c.unattended(&jobs.Job{Binding: jobs.Binding{Kind: "model_turn", TaskID: id, Executor: x.Spec.Executor}})
	}
	if delegated(id) {
		if v.Errand, v.State, e = c.errandView(id); e != nil {
			return nil, e
		}
		if v.Errand != nil {
			v.Background = c.unattended(&jobs.Job{Binding: jobs.Binding{Kind: v.Errand.Provider, TaskID: id, Executor: v.Errand.Access.Recipient}})
		}
	}
	if v.Agent == nil {
		v.State = c.onHold(id, v.State)
	}
	if v.Takeover, e = c.held(id); e != nil {
		return nil, e
	}
	list, e := c.s.Jobs(id)
	if e != nil {
		return nil, e
	}
	for _, j := range list {
		v.Jobs = append(v.Jobs, c.view(j))
	}
	return v, nil
}

func (c *visit) held(task string) (*jobs.Takeover, error) {
	list, e := c.s.Takeovers()
	if i := slices.IndexFunc(list, func(t jobs.Takeover) bool { return t.TaskID == task }); e == nil && i >= 0 {
		return &list[i], nil
	}
	return nil, e
}

func (c *visit) tasks() (any, error) {
	out := []*taskView{}
	dirs, e := c.dir("tasks")
	if e != nil {
		return nil, e
	}
	for _, id := range dirs {
		v, e := c.taskOf(id)
		if errors.Is(e, os.ErrNotExist) {
			continue // interrupted before it was registered
		}
		if e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	if e = c.told(out...); e != nil {
		return nil, e
	}
	return map[string]any{"tasks": out}, nil
}

func (c *visit) dir(name string) ([]string, error) {
	names, e := entriesOf(c.work, name)
	return slices.DeleteFunc(names, func(s string) bool { return !plainID.MatchString(strings.TrimSuffix(s, ".json")) }), e
}

func (c *visit) addInput(request string, in struct {
	Text string `json:"text"`
}) (any, error) {
	if talk, e := c.Discusses(c.id); e != nil {
		return nil, e
	} else if talk {
		return nil, tell(409, "discussion", "这是一段讨论，请从讨论里发言", nil)
	}
	x, e := c.AddInput(c.id, request, in.Text)
	if e == nil {
		e = c.goOn(request)
	}
	return x, e
}

// goOn moves the task of a request, also when the request comes again.
func (c *visit) goOn(request string) error {
	mine, e := c.request(request)
	if e == nil {
		c.engine.drive(c.id, mine.Stuck)
	}
	return e
}

type held struct {
	Job    string `json:"job_id"`
	Reason string `json:"reason"`
}

// pauseTask holds the local processes too and names the work that goes on.
func (c *visit) pauseTask(request string, _ nothing) (any, error) {
	if !delegated(c.id) {
		if e := c.Pause(c.id); e != nil {
			return nil, e
		}
	}
	list, e := c.s.Jobs(c.id)
	if e != nil {
		return nil, e
	}
	paused, running := []string{}, []held{}
	for _, j := range list {
		if j.Terminal() || j.Exec == "registered" || j.Waiting == "paused" {
			continue
		}
		if !j.Pausable() {
			running = append(running, held{j.ID, "已送出的外部工作無法暫停，會等它結束"})
		} else if late, e := c.overruled(request, "jobs/"+j.ID); e != nil {
			return nil, e
		} else if late {
			running = append(running, held{j.ID, "之後另有決定，保持不變"})
		} else if e = c.s.Control(j.ID, "pause"); e != nil {
			running = append(running, held{j.ID, describe(e)})
		} else {
			paused = append(paused, j.ID)
		}
	}
	return map[string]any{"task_id": c.id, "paused": paused, "running": running}, nil
}

// The next functions look for the effect of a request that was cut off before
// its answer was kept. Without one the request runs again.

// pausedTask lets a later pause or resume stand.
func (c *visit) pausedTask(request string, _ nothing) (any, error) {
	late, e := c.overruled(request)
	if e != nil || !late {
		return nil, e
	}
	return map[string]any{"task_id": c.id, "paused": []string{}, "running": []held{}, "overruled": true}, nil
}

func (c *visit) pausedJob(request string, _ nothing) (any, error) {
	var task []string
	if j, e := c.s.Get(c.id); e == nil && j.Exec == "started" {
		task = append(task, "tasks/"+j.TaskID) // its pause holds this process too
	}
	late, e := c.overruled(request, task...)
	if e != nil || !late {
		return nil, e
	}
	return c.job(c.id)
}

// resumedJob takes an approval for done only once the job went on with it.
func (c *visit) resumedJob(request string, in approval) (any, error) {
	j, e := c.s.Get(c.id)
	if e != nil {
		return nil, e
	}
	if r, e := policy.RiskState(c.s, c.id); e == nil && r.Approved && in.Confirm == confirmRisk && in.Reason != "" && r.Approval == in.Reason && (in.Dissent || !r.DissentSeen) && j.Waiting != "paused" {
		return c.job(c.id)
	}
	return c.pausedJob(request, nothing{})
}

func (c *visit) resolvedJob(_ string, in jobs.Resolution) (any, error) {
	j, e := c.s.Get(c.id)
	if errors.Is(e, os.ErrNotExist) {
		x, e := c.s.Conflict(c.id)
		if e != nil || x.Resolution == nil || !same(*x.Resolution, in) {
			return nil, nil
		}
		return map[string]any{"conflict": x}, nil
	}
	// A cost that was accepted but not yet charged is charged by running again.
	if e != nil || j.Resolution == nil || !same(*j.Resolution, in) || in.Usage != nil && j.CostState != "settled" {
		return nil, e
	}
	return c.job(c.id)
}

// policySet and budgetSet look at the version that the request would have made.
// A later one may have replaced it since.
func (c *visit) policySet(_ string, in policyRequest) (any, error) {
	if in.Confirm != confirmPolicy {
		return nil, nil
	}
	study, e := in.owner(c.id)
	if e != nil {
		return nil, e
	}
	made, e := policy.Next(c.s, study, in.Base)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	} else if e != nil {
		return nil, e
	}
	want := in.Policy
	want.Schema, want.Version, want.AlwaysAsk = made.Schema, made.Version, made.AlwaysAsk
	want.Listed, want.Repaired, want.Since, want.Stopped = made.Listed, made.Repaired, made.Since, made.Stopped
	if in.AfterLoss != (made.Repaired != nil) || !same(made, want) {
		return nil, nil
	}
	return made, nil
}

func (c *visit) budgetSet(_ string, in budgetRequest) (any, error) {
	if in.Confirm != confirmBudget {
		return nil, nil
	}
	// The first look completes what an interrupted publication left. A loss is no answer here.
	if _, e := budget.Current(c.s); e != nil && !errors.Is(e, jobs.ErrUnverified) {
		return nil, e
	}
	made, e := budget.Version(c.s, in.Base+1)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	} else if e != nil {
		return nil, e
	}
	want := in.Config
	want.Schema, want.Version, want.Listed, want.Repaired = made.Schema, made.Version, made.Listed, made.Repaired
	if in.AfterLoss != (made.Repaired != nil) || !same(made, want) {
		return nil, nil
	}
	return made, nil
}

func (c *visit) budgetConfirmed(_ string, in costRequest) (any, error) {
	if !plainID.MatchString(in.Job) {
		return nil, lineage.ErrBadRequest
	}
	if in.Confirm != confirmCost || in.Amount < 0 {
		return nil, nil // it cannot have been accepted
	}
	j, e := c.s.Get(in.Job)
	if e != nil {
		return nil, e
	}
	// Confirming the same amount again does no harm and lets the job go on.
	if n, ok, e := budget.Confirmed(c.s, in.Job); e != nil || !ok || n != in.Amount || j.Waiting != "" {
		return nil, e
	}
	return c.job(in.Job)
}

func same(a, b any) bool {
	x, e := json.Marshal(a)
	y, bad := json.Marshal(b)
	return e == nil && bad == nil && bytes.Equal(x, y)
}

func (c *visit) resumeTask(request string, _ nothing) (any, error) {
	if t, e := c.held(c.id); e != nil {
		return nil, e
	} else if t != nil {
		return nil, jobs.ErrTaken
	}
	if st, e := c.Held(c.id); e != nil {
		return nil, e
	} else if st.State != "" {
		return nil, &jobs.Held{Decisions: []string{st.Decision}}
	}
	if !delegated(c.id) {
		if e := c.Unpause(c.id); e != nil {
			return nil, e
		}
	}
	list, e := c.s.Jobs(c.id)
	if e != nil {
		return nil, e
	}
	for _, j := range list {
		if j.Waiting == "paused" && j.Pausable() {
			if late, e := c.overruled(request, "jobs/"+j.ID); e != nil {
				return nil, e
			} else if late {
				continue
			}
			if e = c.s.Control(j.ID, "resume"); e != nil {
				return nil, e
			}
		}
	}
	return map[string]any{"task_id": c.id}, c.goOn(request)
}

func (c *visit) stopTask(request string, _ nothing) (any, error) {
	if !delegated(c.id) {
		if e := c.Stop(c.id); e != nil {
			return nil, e
		}
		return c.task(c.id)
	}
	id, e := c.jobIn(c.id)
	if e != nil {
		return nil, e
	}
	j, e := c.s.Get(id)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	if e == nil && j.Exec == "unverified" {
		return nil, jobs.ErrUnverified // nobody knows whether there is anything to stop
	}
	if e != nil || !j.Terminal() {
		if e = c.halt(request, c.id, id); e != nil {
			return nil, e
		}
	}
	return c.task(c.id)
}

func (c *visit) takeOver(request string, in struct {
	By string `json:"by"`
}) (any, error) {
	t, e := c.s.TakeOver(request, c.id, in.By, policy.Local())
	if e != nil {
		return nil, e
	}
	stopping, cost := []*jobs.Job{}, int64(0)
	for _, id := range t.Jobs {
		j, e := c.s.Get(id)
		if e != nil {
			return nil, e
		}
		stopping = append(stopping, j)
		if j.Kind == "yuki" {
			c.next(j, "") // the service goes on, and its end still counts
		}
	}
	list, e := c.s.Jobs(c.id)
	if e != nil {
		return nil, e
	}
	for _, j := range list {
		cost += j.Cost
	}
	drafts, e := c.draftsOf(c.id)
	if e != nil {
		return nil, e
	}
	views, e := c.views(stopping)
	return map[string]any{"takeover": t, "jobs": views, "cost": cost, "drafts": drafts}, e
}

func (c *visit) handBack(request string, in struct {
	Takeover   string   `json:"takeover_id"`
	By         string   `json:"by"`
	Changes    []string `json:"changes"`
	Exceptions []string `json:"exceptions"`
	Open       []string `json:"open"`
	Next       []string `json:"next"`
}) (any, error) {
	b, e := c.s.HandBack(c.id, jobs.Handback{TakeoverID: in.Takeover, RequestID: request, By: in.By, Changes: in.Changes, Exceptions: in.Exceptions, Open: in.Open, Next: in.Next})
	if e != nil {
		return nil, e
	}
	v, e := c.taskOf(c.id)
	if e != nil {
		return nil, e
	}
	study, e := v.Task.Owner()
	var left budget.Standing
	if e == nil {
		left, e = budget.Stands(c.s, study, "")
	}
	if errors.Is(e, jobs.ErrUnverified) { // it is handed back all the same
		return map[string]any{"handback": b, "budget": nil, "unverified": e.Error()}, nil
	}
	return map[string]any{"handback": b, "budget": left}, e
}

type jobView struct {
	*jobs.Job
	Pausable bool `json:"pausable"`
	// Background says that the policy lets this work go on without a window.
	Background bool         `json:"background"`
	Risk       *policy.Risk `json:"risk"`
	// Verdict is what the independent reviewer said about the risk.
	Verdict *policy.ReviewResult `json:"verdict"`
}

func (c *visit) view(j *jobs.Job) jobView {
	v := jobView{Job: j, Pausable: j.Pausable(), Background: !j.Terminal() && c.unattended(j)}
	if r, e := policy.RiskState(c.s, j.ID); e == nil {
		v.Risk, v.Verdict = &r, policy.Verdict(c.s, r)
	}
	return v
}

// unattended asks the latest policy whether this very work, on its own base and
// selection, may go on without a window. It is false if that cannot be read.
func (c *visit) unattended(j *jobs.Job) bool {
	var o policy.Object
	if delegated(j.TaskID) {
		x, t, e := c.errand(j.TaskID)
		if e != nil {
			return false
		}
		study, e := lineage.Identify(c.work, c.runs, t).Owner()
		if e != nil {
			return false
		}
		o = x.object(t, study)
	} else if c.s.ResourceObject == nil {
		return false
	} else if raw, e := c.s.ResourceObject(j); e != nil || json.Unmarshal(raw, &o) != nil {
		return false
	}
	study, e := o.Owner("工作 " + j.ID)
	if e != nil {
		return false
	}
	p, e := policy.Current(c.s, study)
	if e != nil {
		return false
	}
	latest := *j
	latest.PolicyVersion, latest.GrantIDs = p.Version, p.Given(j.Executor, "background")
	_, e = p.Authorize(&latest, o, "background")
	return e == nil
}

func (c *visit) jobs() (any, error) {
	list, e := c.s.Jobs(c.r.URL.Query().Get("task"))
	if e != nil {
		return nil, e
	}
	out, e := c.views(list)
	if e != nil {
		return nil, e
	}
	return map[string]any{"jobs": out}, nil
}

// views also has what a reviewer said, and why somebody decided what, so the
// results in that are written down.
func (c *visit) views(list []*jobs.Job) ([]jobView, error) {
	out, of := []jobView{}, map[string][]jobView{}
	for _, j := range list {
		v := c.view(j)
		out = append(out, v)
		of[j.TaskID] = append(of[j.TaskID], v)
	}
	for task, list := range of {
		if e := c.bench.Shown.NoteReply("task", c.studyOf(task), list); e != nil {
			return nil, e
		}
	}
	return out, nil
}

func (c *visit) job(id string) (any, error) {
	j, e := c.s.Get(id)
	if errors.Is(e, os.ErrNotExist) {
		x, e := c.s.Conflict(id)
		return map[string]any{"conflict": x}, e
	}
	if e != nil {
		return nil, e
	}
	v, e := c.views([]*jobs.Job{j})
	if e != nil {
		return nil, e
	}
	return v[0], nil
}

func (c *visit) pauseJob(_ string, _ nothing) (any, error) {
	if e := c.s.Control(c.id, "pause"); e != nil {
		return nil, e
	}
	return c.job(c.id)
}

func (c *visit) stopJob(request string, _ nothing) (any, error) {
	j, e := c.s.Get(c.id)
	switch {
	case e != nil:
	case delegated(j.TaskID):
		e = c.halt(request, j.TaskID, j.ID)
	case j.Yuki != nil:
		e = c.s.Stop(request, j.TaskID, j.ID)
	default:
		e = c.s.Control(j.ID, "stop")
	}
	if e != nil {
		return nil, e
	}
	return c.job(c.id)
}

type approval struct {
	Confirm string `json:"confirm"`
	Reason  string `json:"reason"`
	Dissent bool   `json:"dissent_seen"`
}

// resumeJob continues held processes, or work that a risk stopped once the
// researcher approves it with a reason.
func (c *visit) resumeJob(_ string, in approval) (any, error) {
	j, e := c.s.Get(c.id)
	if e != nil {
		return nil, e
	}
	if j.Exec == "started" {
		e = c.s.Control(j.ID, "resume")
	} else if j.Waiting != "paused" {
		e = jobs.ErrConflict
	} else if in.Confirm != confirmRisk || strings.TrimSpace(in.Reason) == "" {
		e = policy.ErrDenied
	} else {
		checks := policy.Checks{
			DissentSeen: in.Dissent,
			Identify:    func(fp string) (policy.Executor, error) { return policy.Remeasure(c.s, fp, nil) },
			Snapshot:    policy.Snapshot(c.s),
		}
		if q, ok, bad := c.reviewer(j); ok {
			if e = bad; e == nil {
				e = c.ContinueReview(c.engine.ctx, j.ID, q, checks, in.Reason)
			}
		} else if delegated(j.TaskID) {
			e = c.approve(j, checks, in.Reason)
		} else {
			_, e = c.Approve(c.engine.ctx, j.ID, checks, true, in.Reason)
		}
	}
	if e != nil {
		return nil, e
	}
	c.next(j, "")
	return c.job(j.ID)
}

// next lets the task of a job go on after a decision.
func (c *visit) next(j *jobs.Job, seen string) {
	if strings.HasPrefix(j.TaskID, "agent-") || delegated(j.TaskID) {
		c.engine.drive(j.TaskID, seen)
	}
}

func (c *visit) resolveJob(_ string, in jobs.Resolution) (any, error) {
	j, e := c.s.Get(c.id)
	if e == nil && delegated(j.TaskID) && j.Kind != jobs.LibrarySearch {
		e = c.settle(j, in)
	} else if e == nil || errors.Is(e, os.ErrNotExist) {
		e = ResolveJob(c.work, c.s, c.id, in)
	}
	if e != nil {
		return nil, e
	}
	return c.job(c.id)
}

// object describes a run, and a selection if one is given, the way a grant has
// to name them. It gives no permission.
func (c *visit) object() (any, error) {
	q := c.r.URL.Query()
	o := policy.Object{Study: q.Get("study"), Selection: q.Get("selection"), Scopes: []string{}, Scripts: []string{}}
	run := c.runOf(c.id, o.Study)
	if run == nil {
		return nil, lineage.ErrNotFound
	}
	o.Synthetic = jobs.KindOf(run.Declaration.Synthetic)
	var e error
	if o.SelectionSHA256, e = c.picked(o.Selection, run); e != nil {
		return nil, e
	}
	v, e := baseline.OpenVerified(filepath.Join(c.runs, c.id))
	if e != nil {
		return nil, e
	}
	defer v.Close()
	o.BaseRunSHA256 = v.RunSHA256()
	for _, f := range v.Manifest.Files {
		if f.Role == "script" {
			o.Scripts = append(o.Scripts, f.SHA256)
		}
	}
	return o, nil
}

type policyRequest struct {
	Base    int           `json:"base_version"`
	Confirm string        `json:"confirm"`
	Policy  policy.Policy `json:"policy"`
	// AfterLoss goes on where versions are gone. A window from before that, or one
	// that shows an older version, does not say it.
	AfterLoss bool `json:"after_loss,omitempty"`
}

// asked reads which study a request is about. A real one and a synthetic one can
// have the same id, so a request that does not say which is refused.
func (c *visit) asked(id string) (refs.Study, error) {
	kind := c.r.URL.Query()["synthetic"]
	if !studyID.MatchString(id) || len(kind) != 1 || kind[0] != "true" && kind[0] != "false" {
		return refs.Study{}, lineage.ErrBadRequest
	}
	return refs.Study{ID: id, Synthetic: kind[0] == "true"}, nil
}

func (c *visit) policy() (any, error) {
	study, e := c.asked(c.id)
	if e != nil {
		return nil, e
	}
	p, e := policy.Current(c.s, study)
	gone, bad := policy.Lost(c.s, study)
	if e != nil && gone != nil {
		return nil, gone
	}
	return struct {
		policy.Policy
		Loss *jobs.Loss `json:"loss,omitempty"` // that the next publication has to go on after
	}{p, gone}, cmp.Or(e, bad)
}

// owner is the study of a policy that was sent to a route.
func (in policyRequest) owner(id string) (refs.Study, error) {
	if in.Policy.Study != id || in.Policy.Synthetic == jobs.Unsaid {
		return refs.Study{}, lineage.ErrBadRequest
	}
	return refs.Study{ID: id, Synthetic: in.Policy.Synthetic == jobs.Synthetic}, nil
}

func (c *visit) setPolicy(_ string, in policyRequest) (any, error) {
	study, e := in.owner(c.id)
	if e != nil {
		return nil, e
	}
	publish := policy.Publish
	if in.AfterLoss {
		publish = policy.Republish
	}
	if e := publish(c.s, in.Policy, in.Confirm == confirmPolicy, in.Base); e != nil {
		return nil, e
	}
	if e := c.s.Boundary("core-published"); e != nil {
		return nil, e
	}
	return policy.Next(c.s, study, in.Base) // the current one may be newer
}

func (c *visit) budget() (any, error) {
	q := c.r.URL.Query()
	study, e := c.asked(q.Get("study"))
	if e != nil {
		return nil, e
	}
	now, e := budget.Current(c.s)
	if gone := (*jobs.Loss)(nil); errors.As(e, &gone) {
		return nil, &lostLimits{gone, study.Dir()}
	} else if e != nil {
		return nil, e
	}
	studies, channels := now.Misplaced()
	// The name is what the limits of the study are listed under.
	out := map[string]any{"config": now, "name": study.Dir(), "loss": now.Doubt(), "misplaced": map[string]any{"studies": studies, "channels": channels}}
	used, e := budget.Stands(c.s, study, q.Get("channel"))
	if errors.Is(e, jobs.ErrUnverified) { // the limits can be published again all the same
		out["status"], out["unverified"] = nil, e.Error()
		return out, nil
	}
	out["status"] = used
	return out, e
}

// lostLimits also says under which name the study gets its limits back.
type lostLimits struct {
	*jobs.Loss
	name string
}

func (l *lostLimits) Unwrap() error { return l.Loss }

type budgetRequest struct {
	Base    int           `json:"base_version"`
	Confirm string        `json:"confirm"`
	Config  budget.Config `json:"config"`
	// AfterLoss is as for a policy.
	AfterLoss bool `json:"after_loss,omitempty"`
}

func (c *visit) setBudget(_ string, in budgetRequest) (any, error) {
	if in.Confirm != confirmBudget {
		return nil, policy.ErrDenied
	}
	publish := budget.Publish
	if in.AfterLoss {
		publish = budget.Republish
	}
	if e := publish(c.s, in.Config, true, in.Base); e != nil {
		return nil, e
	}
	if e := c.s.Boundary("core-published"); e != nil {
		return nil, e
	}
	return budget.Version(c.s, in.Base+1)
}

type costRequest struct {
	Job     string `json:"job_id"`
	Amount  int64  `json:"amount"`
	Confirm string `json:"confirm"`
}

// confirmBudget accepts the cost of one job whose price is not known.
func (c *visit) confirmBudget(_ string, in costRequest) (any, error) {
	if !plainID.MatchString(in.Job) {
		return nil, lineage.ErrBadRequest
	}
	j, e := c.s.Get(in.Job)
	if e != nil {
		return nil, e
	}
	if in.Confirm != confirmCost {
		return nil, policy.ErrDenied
	}
	if e = budget.Confirm(c.s, j.ID, in.Amount, true); e != nil {
		return nil, e
	}
	if j.Waiting == "budget_confirm" && (j.Kind == "run" || j.Kind == "preview") {
		if _, e = c.s.Continue(j.ID); e != nil {
			return nil, e
		}
	}
	if q, ok, e := c.reviewer(j); ok && j.Waiting == "budget_confirm" {
		if e == nil {
			e = c.ContinueReview(c.engine.ctx, j.ID, q, policy.Checks{}, "")
		}
		if e != nil {
			return nil, e
		}
	}
	c.next(j, j.ID)
	return c.job(j.ID)
}

// review asks another model about a step that a risk stopped. The same request
// again finds the review that it led to, also when that failed.
func (c *visit) review(request string, in struct {
	Channel  string `json:"channel"`
	Executor string `json:"executor"`
}) (any, error) {
	j, e := c.s.Get(c.id)
	if e != nil {
		return nil, e
	}
	if asked, e := c.Reviewed(request, j.ID); e != nil {
		return nil, e
	} else if asked {
		return c.job(j.ID)
	}
	if j.Waiting != "paused" || j.Exec != "registered" {
		return nil, jobs.ErrConflict
	}
	q, e := c.reviewing(j, in.Channel)
	if e != nil {
		return nil, e
	}
	q.Executor = in.Executor
	if e = c.Review(c.engine.ctx, request, j.ID, q); e != nil {
		return nil, e
	}
	return c.job(j.ID)
}

// reviewing says what a reviewer of this job would see it with.
func (c *visit) reviewing(j *jobs.Job, channel string) (q agent.Reviewer, e error) {
	if q.Settings, e = c.settings(channel); e != nil {
		return q, e
	}
	if delegated(j.TaskID) {
		x, _, e := c.errand(j.TaskID)
		q.Base, q.Fields = x.Base, egress.Fields(x.Fields)
		return q, e
	}
	x, e := c.Show(j.TaskID)
	q.Base, q.Fields = x.Spec.Base, x.Spec.Fields
	return q, e
}

// reviewer returns the channel of a job that is itself a review.
func (c *visit) reviewer(j *jobs.Job) (q agent.Reviewer, ok bool, e error) {
	r, e := policy.RiskState(c.s, j.ContextID)
	if e != nil || r.Review.RequestID != j.RequestID {
		return q, false, nil
	}
	t, e := c.s.TaskOf(j.TaskID)
	if e != nil {
		return q, true, e
	}
	of, e := c.s.Get(r.Job)
	if e != nil {
		return q, true, e
	}
	q, e = c.reviewing(of, t.Channel)
	return q, true, e
}

const settingsDir = "channel-settings"

// settings reads a channel. The file names where the credential is and never
// holds it.
func (c *visit) settings(id string) (model.Settings, error) {
	var s model.Settings
	if !plainID.MatchString(id) {
		return s, lineage.ErrBadRequest
	}
	name := settingsDir + "/" + id + ".json"
	info, e := c.work.Lstat(name)
	if e != nil {
		return s, e
	}
	if !info.Mode().IsRegular() {
		return s, model.ErrSettings
	}
	s, e = model.Load(filepath.Join(c.work.Name(), name))
	if e == nil && s.ID != id {
		e = model.ErrSettings
	}
	return s, e
}

type channelView struct {
	ID       string        `json:"id"`
	Provider string        `json:"provider"`
	Endpoint string        `json:"endpoint"`
	Model    policy.Model  `json:"model"`
	Access   *agent.Access `json:"access"`
	Problem  string        `json:"problem"`
}

func (c *visit) channels() (any, error) {
	names, e := c.dir(settingsDir)
	if e != nil {
		return nil, e
	}
	var study refs.Study
	if q := c.r.URL.Query(); q.Has("study") {
		if study, e = c.asked(q.Get("study")); e != nil {
			return nil, e
		}
	}
	out := []channelView{}
	for _, name := range names {
		id, ok := strings.CutSuffix(name, ".json")
		if !ok {
			continue
		}
		v, action := channelView{ID: id}, "model_call"
		t, e := c.tool(id)
		if e == nil {
			v.Provider, v.Endpoint, v.Model = t.Provider, t.Endpoint, t.Model
			action = t.action()
			v.Access, e = c.evidence(t)
		} else if errors.Is(e, errNoTool) {
			var s model.Settings
			if s, e = c.settings(id); e == nil {
				v.Provider, v.Endpoint, v.Model = s.Provider, s.Endpoint, s.Model
				v.Access, e = c.Evidence(s)
			}
		}
		if e == nil && v.Access != nil && study.ID != "" {
			*v.Access, e = v.Access.For(c.s, study, action)
		}
		if e != nil {
			v.Problem = describe(e)
		}
		out = append(out, v)
	}
	return map[string]any{"channels": out}, nil
}

func (c *visit) probe(_ string, in struct {
	Study     string         `json:"study"`
	Synthetic jobs.StudyKind `json:"synthetic"`
}) (any, error) {
	if !studyID.MatchString(in.Study) || in.Synthetic == jobs.Unsaid {
		return nil, lineage.ErrBadRequest
	}
	study := refs.Study{ID: in.Study, Synthetic: in.Synthetic == jobs.Synthetic}
	if t, e := c.tool(c.id); !errors.Is(e, errNoTool) {
		if e != nil {
			return nil, e
		}
		return c.probeTool(t, study)
	}
	s, e := c.settings(c.id)
	if e != nil {
		return nil, e
	}
	return c.Probe(c.engine.ctx, s, study)
}

func (c *visit) capability(request string, in struct {
	Study     string `json:"study"`
	Base      string `json:"base_run"`
	Fields    fields `json:"fields"`
	Selection string `json:"selection"`
	By        string `json:"by"`
	Proposal  string `json:"proposal"`
	Sample    string `json:"sample"`
	Executor  string `json:"executor"`
}) (any, error) {
	s, e := c.settings(c.id)
	if e != nil {
		return nil, e
	}
	return c.Capability(c.engine.ctx, agent.Request{RequestID: request, Settings: s, Study: in.Study, Base: in.Base, Fields: egress.Fields(in.Fields), Selection: in.Selection, By: in.By, Proposal: in.Proposal, Sample: in.Sample, Executor: in.Executor})
}

// document returns a stored record as it is, once it is proven to be the one
// that was asked for.
func (c *visit) document(name, key, id string) (json.RawMessage, error) {
	data, e := c.work.ReadFile(name)
	if e != nil {
		return nil, e
	}
	var fields map[string]any
	if !jobs.UniqueJSON(data) || json.Unmarshal(data, &fields) != nil || fields[key] != id {
		return nil, jobs.ErrUnverified
	}
	return data, nil
}

// codeChange gives the digest too, because a proposal names the exact bytes.
func (c *visit) codeChange() (any, error) {
	raw, e := branch.ReadChange(c.work, c.id)
	if e != nil {
		return nil, e
	}
	return c.bench.Shown.Said("task", About{}, map[string]any{"id": c.id, "sha256": digest(string(raw)), "change": raw}, nil)
}

// codeGrant says what a permission has to name before this machine may run the
// changed scripts of a proposal. It permits nothing.
func (c *visit) codeGrant() (any, error) {
	p, e := c.branches.Proposal(c.id)
	if e != nil {
		return nil, e
	}
	if p.Code == nil {
		return nil, lineage.ErrNotFound
	}
	object, e := c.branches.Jobs().ResourceObject(&jobs.Job{Binding: jobs.Binding{Kind: "run", Executor: policy.Local(), Proposal: p.ID, ContentSHA256: p.ContentSHA256, CodeChange: p.Code.ID}})
	if e != nil {
		return nil, e
	}
	return map[string]any{"executor_fingerprint": policy.Local(), "object": object}, nil
}

// sent shows a delivery: what was checked and exactly what was let out.
func (c *visit) sent() (any, error) {
	if strings.HasPrefix(c.id, "search-") {
		record, e := c.document(outgoingFile(c.id), "id", c.id)
		return c.bench.Shown.Said("task", studyIn(record), map[string]any{"record": record, "content": nil}, e)
	}
	record, e := c.document("egress/"+c.id+".json", "id", c.id)
	if e != nil {
		return nil, e
	}
	content, e := c.work.ReadFile("egress/" + c.id + "/content.json")
	if errors.Is(e, os.ErrNotExist) {
		return map[string]any{"record": record, "content": nil}, nil
	}
	if e != nil {
		return nil, e
	}
	if e = c.bench.Shown.noteDelivery(studyIn(record), content); e != nil {
		return nil, e
	}
	return map[string]any{"record": record, "content": string(content)}, nil
}

type draftView struct {
	jobs.Draft
	// Changed compares with the version at the takeover, or else the first one.
	Changed []string `json:"changed"`
	Invalid []string `json:"invalid_jobs"`
}

func (c *visit) compare(all []jobs.Draft) (draftView, error) {
	v := draftView{Draft: all[len(all)-1], Invalid: []string{}}
	start := all[0]
	t, e := c.held(v.TaskID)
	if e != nil {
		return v, e
	}
	if t != nil {
		for _, d := range all {
			if d.Takeover != t.ID {
				start = d
			}
		}
	}
	v.Changed = jobs.Changed(start.Content, v.Content)
	if !jobs.Invalidates(v.Changed) {
		return v, nil
	}
	list, e := c.s.Jobs(v.TaskID)
	for _, j := range list {
		if j.Kind == "preview" || j.Kind == "run" {
			v.Invalid = append(v.Invalid, j.ID)
		}
	}
	return v, e
}

func (c *visit) draftsOf(task string) ([]draftView, error) {
	list, e := c.s.Drafts()
	if e != nil {
		return nil, e
	}
	out := []draftView{}
	for _, d := range list {
		if task != "" && d.TaskID != task {
			continue
		}
		all, e := c.s.Draft(d.ID)
		if e != nil {
			return nil, e
		}
		v, e := c.compare(all)
		if e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, nil
}

// Drafts and the takeover that they belong to are read together.
func (c *visit) drafts() (any, error) {
	var out []draftView
	e := c.s.Locked(func() (e error) { out, e = c.draftsOf(c.r.URL.Query().Get("task")); return e })
	if e != nil {
		return nil, e
	}
	for _, x := range out {
		if e = c.bench.Shown.NoteReply("task", c.studyOf(x.TaskID), x); e != nil {
			return nil, e
		}
	}
	return map[string]any{"drafts": out}, nil
}

func (c *visit) draft() (any, error) {
	var all []jobs.Draft
	var v draftView
	e := c.s.Locked(func() (e error) {
		if all, e = c.s.Draft(c.id); e == nil {
			v, e = c.compare(all)
		}
		return e
	})
	return c.bench.Shown.Said("task", c.studyOf(v.TaskID), map[string]any{"latest": v, "versions": all}, e)
}

// saveDraft leaves it to the store whether the edit belongs to a takeover.
func (c *visit) saveDraft(request string, in struct {
	ID      string                     `json:"draft_id"`
	Task    string                     `json:"task_id"`
	Base    int                        `json:"base_version"`
	By      string                     `json:"by"`
	Content map[string]json.RawMessage `json:"content"`
}) (any, error) {
	d, e := c.s.SaveDraft(jobs.Draft{ID: in.ID, RequestID: request, TaskID: in.Task, By: in.By, Base: in.Base, Content: in.Content})
	return c.bench.Shown.Said("task", c.studyOf(in.Task), d, e)
}

func (c *visit) ideas() (any, error) {
	if c.r.URL.Query().Has("study") {
		return c.objects("idea")
	}
	drafts, e := ideas.Drafts(c.s)
	if e != nil {
		return nil, e
	}
	for _, x := range drafts {
		if e = c.bench.Shown.NoteReply("task", About{x.Target.Study, x.Target.Synthetic}, x); e != nil {
			return nil, e
		}
	}
	queries, e := ideas.Queries(c.s)
	return map[string]any{"drafts": drafts, "queries": queries}, e
}

// verdict keeps synthetic checks apart from checks with the real channel.
type verdict struct {
	Status   string   `json:"status"`
	Evidence []string `json:"evidence"`
	Missing  []string `json:"missing"`
}
type acceptance struct {
	Schema    string  `json:"schema"`
	Path      string  `json:"path"`
	Synthetic verdict `json:"synthetic"`
	Real      verdict `json:"real"`
}

// sound asks a result for its evidence and an open check for what it needs.
func (v verdict) sound() bool {
	need := v.Evidence
	switch v.Status {
	case "pass", "fail":
	case "pending":
		need = v.Missing
	default:
		return false
	}
	return len(need) > 0 && !slices.ContainsFunc(slices.Concat(v.Evidence, v.Missing), func(s string) bool { return strings.TrimSpace(s) == "" })
}

func (c *visit) acceptance() (any, error) {
	out := []acceptance{}
	for _, path := range []string{"direct", "assist", "yuki", "t11-real"} {
		a := acceptance{Schema: "ariadne.acceptance/v1", Path: path, Synthetic: verdict{Status: "pending"}, Real: verdict{Status: "pending"}}
		data, e := c.work.ReadFile("acceptance/" + path + ".json")
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return nil, e
		}
		if e == nil {
			// Once a path has a record, the synthetic part has a result.
			var x acceptance
			if !jobs.UniqueJSON(data) || json.Unmarshal(data, &x) != nil || x.Schema != a.Schema || x.Path != path || x.Synthetic.Status == "pending" || !x.Synthetic.sound() || !x.Real.sound() {
				return nil, jobs.ErrUnverified
			}
			a = x
		}
		out = append(out, a)
	}
	return map[string]any{"acceptance": out}, nil
}
