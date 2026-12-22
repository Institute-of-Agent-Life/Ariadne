package yuki

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptrace"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

// Runner delivers jobs of one channel. The store keeps every state.
type Runner struct {
	Store   *jobs.Store
	Client  *Client
	Catalog *egress.Catalog
	// Pause waits between two reads of a request. An error ends the wait and
	// leaves the job as it stands.
	Pause func(context.Context, time.Duration) error

	now     func() time.Time
	fault   func(string)
	handing sync.Mutex // one answer at a time between apply and the store
	mu      sync.Mutex
	live    map[string]int
	stored  map[string]answer
}

// New attaches the channel to a store that already has its policy hooks.
func New(s *jobs.Store, c *Client, catalog *egress.Catalog) *Runner {
	r := &Runner{Store: s, Client: c, Catalog: catalog, Pause: sleep, now: time.Now, live: map[string]int{}, stored: map[string]answer{}}
	validate, query := s.ValidateIdentity, s.Query
	// Policy cannot measure a remote executor. It accepts one only while the
	// caller holds an identity that the service has just confirmed.
	s.ValidateIdentity = func(fingerprint string) error {
		r.mu.Lock()
		held := r.live[fingerprint] > 0
		r.mu.Unlock()
		if held {
			return nil
		}
		if validate == nil {
			return policy.ErrDenied
		}
		return validate(fingerprint)
	}
	s.Query = func(j *jobs.Job) (string, *jobs.Receipt, error) {
		if a, ok := r.take(j.ID); ok {
			return r.conclude(j, a)
		}
		if query != nil && (j.Yuki == nil || j.Yuki.Origin != c.origin || j.Yuki.Entry != c.entry) {
			return query(j)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*c.timeout)
		defer cancel()
		return r.conclude(j, r.assess(ctx, j))
	}
	return r
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
func (r *Runner) point(name string) {
	if r.fault != nil {
		r.fault(name)
	}
}
func (r *Runner) hold(fingerprint string) func() {
	r.mu.Lock()
	r.live[fingerprint]++
	r.mu.Unlock()
	return func() { r.mu.Lock(); r.live[fingerprint]--; r.mu.Unlock() }
}
func (r *Runner) take(id string) (answer, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.stored[id]
	delete(r.stored, id)
	return a, ok
}

// Request names the work to hand over. Its text comes only from references.
type Request struct {
	ID, TaskID, Parent, StepKey, OriginStep, Continues string
	GrantIDs                                           []string
	Access                                             egress.Access
	References                                         []egress.Reference
	// Work supplements an existing Work. Empty starts a new message.
	Work         string
	InputVersion string
}

func egressID(job string) string {
	// Letters only: a hexadecimal id could contain a record key by chance.
	return "yuki-" + strings.Map(func(c rune) rune {
		if c <= '9' {
			return 'g' + c - '0'
		}
		return 'q' + c - 'a'
	}, strings.TrimPrefix(job, "job-"))
}

func (r *Runner) bind(q Request) (jobs.Binding, error) {
	y := &jobs.YukiBinding{Origin: r.Client.origin, Entry: r.Client.entry, Operation: "message"}
	b := jobs.Binding{Kind: "yuki", RequestID: q.ID, TaskID: q.TaskID, Parent: q.Parent, StepKey: q.StepKey, OriginStep: q.OriginStep, Continues: q.Continues,
		Executor: q.Access.Recipient, GrantIDs: q.GrantIDs, PolicyVersion: q.Access.PolicyVersion, Yuki: y}
	if q.Work != "" {
		if !identifier.MatchString(q.Work) {
			return b, jobs.ErrConflict
		}
		y.Operation, y.Target = "work_input", q.Work
	}
	if !identifier.MatchString(q.InputVersion) {
		return b, jobs.ErrConflict
	}
	raw, e := json.Marshal(AgentTarget{r.Client.device, r.Client.instance, q.InputVersion})
	if e != nil {
		return b, e
	}
	y.AgentTarget = raw
	// These fields leave with the text, or are stored next to it.
	if r.Client.holds(q) || r.Catalog.Log([]byte(strings.Join([]string{q.Work, r.Client.device, r.Client.instance, q.InputVersion}, "\n"))) == "" {
		return b, egress.ErrRestricted
	}
	return b, nil
}

// authorized runs under dispatch.lock. The grant must belong to the study and
// the channel whose content is sent.
func (r *Runner) authorized(b jobs.Binding, a egress.Access) error {
	if r.Store.ResourceObject == nil {
		return policy.ErrDenied
	}
	j := &jobs.Job{ID: jobs.ID(b.RequestID), Binding: b}
	raw, e := r.Store.ResourceObject(j)
	if e != nil {
		return e
	}
	var o policy.Object
	if e = json.Unmarshal(raw, &o); e != nil {
		return e
	}
	p, e := policy.Current(r.Store, o.Study)
	if e != nil {
		return e
	}
	q, e := p.Authorize(j, o, policy.Action(j, false))
	if e == nil && (q.Study != a.Study || q.Channel != a.Channel) {
		e = fmt.Errorf("%w: 授予與外發內容不屬於同一研究或通道", policy.ErrDenied)
	}
	return e
}

// permitted reads the latest policy before anything contacts the service.
func (r *Runner) permitted(b jobs.Binding, a egress.Access) error {
	return r.Store.Locked(func() error { return r.authorized(b, a) })
}

// access returns the terms under which the content of a job was staged.
func (r *Runner) access(j *jobs.Job) (egress.Access, error) {
	var rec egress.Record
	raw, e := r.Store.Root.ReadFile("egress/" + j.ContextID + ".json")
	if e != nil || json.Unmarshal(raw, &rec) != nil || rec.ID != j.ContextID {
		return rec.Access, egress.ErrRestricted
	}
	return rec.Access, nil
}

// Delegate submits a request once and follows it. The same request id returns
// the original job without sending anything.
func (r *Runner) Delegate(ctx context.Context, q Request) (*jobs.Job, error) {
	b, e := r.bind(q)
	if e != nil {
		return nil, e
	}
	id := jobs.ID(q.ID)
	old, e := r.Store.Get(id)
	if e == nil {
		if old.Yuki == nil {
			return nil, jobs.ErrConflict
		}
		b.Yuki.RequestPersonID, b.Yuki.Conversation = old.Yuki.RequestPersonID, old.Yuki.Conversation
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	} else {
		if e = r.permitted(b, q.Access); e != nil {
			return nil, e
		}
		x, e := r.Client.Connect(ctx)
		if e != nil {
			return nil, e
		}
		if x.Executor.Fingerprint() != b.Executor {
			return nil, fmt.Errorf("%w: Yuki 執行身份已改變", policy.ErrDenied)
		}
		defer r.hold(b.Executor)()
		b.Yuki.RequestPersonID, b.Yuki.Conversation = x.Me.RequestPersonID, x.Me.Conversation
	}
	rec, e := r.Catalog.Stage(r.Store, egressID(id), q.Access, q.References, r.Client.token)
	if e != nil {
		return nil, e
	}
	text, e := r.Store.Root.ReadFile("egress/" + rec.ID + "/content.json")
	if e != nil {
		return nil, e
	}
	if digest(text) != rec.SHA256 {
		return nil, egress.ErrRestricted
	}
	b.ContextID, b.ContextSHA256 = rec.ID, rec.SHA256
	raw, e := json.Marshal(payload{[]json.RawMessage{}, string(text)})
	if e != nil {
		return nil, e
	}
	if b.Yuki.Payload, e = canonical(raw); e != nil {
		return nil, e
	}
	if b.Yuki.PayloadHash, e = PayloadHash(b.Yuki.Operation, b.Yuki.Target, b.Yuki.Payload); e != nil {
		return nil, e
	}
	return r.recorded(id)(r.Store.ExecuteExternal(b, r.deliver(ctx)))
}

// recorded returns the stored job next to an error from its delivery.
func (r *Runner) recorded(id string) func(*jobs.Job, error) (*jobs.Job, error) {
	return func(j *jobs.Job, e error) (*jobs.Job, error) {
		if j == nil && e != nil && !errors.Is(e, jobs.ErrConflict) {
			if x, err := r.Store.Get(id); err == nil {
				j = x
			}
		}
		return j, e
	}
}

// current confirms the latest policy and the bound identity of a job.
func (r *Runner) current(ctx context.Context, id string) (*jobs.Job, error) {
	j, e := r.Store.Get(id)
	if e != nil {
		return nil, e
	}
	if j.Yuki == nil || j.Yuki.Origin != r.Client.origin || j.Yuki.Entry != r.Client.entry {
		return nil, jobs.ErrConflict
	}
	a, e := r.access(j)
	if e != nil {
		return nil, e
	}
	if e = r.permitted(j.Binding, a); e != nil {
		return nil, e
	}
	x, e := r.Client.Connect(ctx)
	if e != nil {
		return nil, e
	}
	if x.Executor.Fingerprint() != j.Executor {
		return nil, policy.ErrDenied
	}
	return j, nil
}

// waiting lets a parked job be delivered under its bound identity.
func (r *Runner) waiting(ctx context.Context, id string) (func(), error) {
	j, e := r.current(ctx, id)
	if e != nil {
		return nil, e
	}
	return r.hold(j.Executor), nil
}

// Continue delivers a job after the researcher confirmed its cost.
func (r *Runner) Continue(ctx context.Context, id string) (*jobs.Job, error) {
	release, e := r.waiting(ctx, id)
	if e != nil {
		return nil, e
	}
	defer release()
	return r.recorded(id)(r.Store.ContinueExternal(id, r.deliver(ctx)))
}

// Resume delivers a job after its risk was reviewed and approved.
func (r *Runner) Resume(ctx context.Context, id string, c policy.Checks, approved bool, reason string) (*jobs.Job, error) {
	release, e := r.waiting(ctx, id)
	if e != nil {
		return nil, e
	}
	defer release()
	return r.recorded(id)(policy.ResumeExternal(r.Store, id, c, approved, reason, r.deliver(ctx)))
}

// Start begins an exchange and returns once the transport has taken it. A
// caller that holds dispatch.lock thereby orders the exchange before any later
// withdrawal, without waiting for the network. The result waits for the end.
func Start[T any](ctx context.Context, exchange func(context.Context) (T, error)) func() (T, error) {
	var value T
	var err error
	taken, done := make(chan struct{}), make(chan struct{})
	mark := sync.OnceFunc(func() { close(taken) })
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GetConn: func(string) { mark() }})
	go func() {
		value, err = exchange(ctx)
		mark()
		close(done)
	}()
	<-taken
	return func() (T, error) { <-done; return value, err }
}

// send repeats the policy and disclosure checks and starts the submission in
// the same step under dispatch.lock. A withdrawal is either seen here or comes
// after the start. An error means that nothing was sent.
func (r *Runner) send(ctx context.Context, j *jobs.Job) (func() (receipt, error), error) {
	var p payload
	if json.Unmarshal(j.Yuki.Payload, &p) != nil || digest([]byte(p.Text)) != j.ContextSHA256 {
		return nil, egress.ErrRestricted
	}
	r.point("submit")
	var answer func() (receipt, error)
	e := r.Store.Locked(func() error {
		now, e := r.Store.Get(j.ID)
		if e != nil {
			return e
		}
		if now.Exec != "intent" || now.StopRequested || r.Store.CheckGrant == nil {
			return policy.ErrDenied
		}
		rec, e := r.Catalog.Standing(r.Store, now.ContextID, now.ContextSHA256)
		if e != nil {
			return e
		}
		if rec.Recipient != now.Executor {
			return egress.ErrRestricted
		}
		if e = errors.Join(r.authorized(now.Binding, rec.Access), r.Store.CheckGrant(now)); e != nil {
			return e
		}
		answer = Start(ctx, func(ctx context.Context) (receipt, error) { return r.Client.submit(ctx, RequestID(j.ID), j.Yuki) })
		return nil
	})
	if answer != nil {
		return answer, nil
	}
	return nil, e
}

// track times the contact with the service. The caller of deliver owns the
// job, so only it may take a refused submission as final.
type track struct {
	sent, contact  time.Time
	owner, refused bool
}

// deliver runs while the store holds the job for this process.
func (r *Runner) deliver(ctx context.Context) func(*jobs.Job) error {
	return func(j *jobs.Job) error {
		answered, e := r.send(ctx, j)
		if e != nil {
			// Nothing was sent, so the service need not be asked.
			return errors.Join(e, r.apply(j, answer{state: "not_found", seen: r.blank(j, "not_sent")}, 0))
		}
		t := &track{sent: r.now(), contact: r.now(), owner: true}
		got, e := answered()
		r.point("submitted")
		if e == nil && got.conversation != j.Yuki.Conversation {
			return r.apply(j, answer{state: "unverified", seen: r.blank(j, "conversation_mismatch")}, 0)
		}
		if errors.Is(e, jobs.ErrUnverified) {
			return r.apply(j, answer{state: "unverified", seen: r.blank(j, "receipt_invalid")}, 0)
		}
		if e == nil {
			if e = r.accept(j.ID); e != nil {
				return e
			}
			r.point("accepted")
		} else if code := status(e); code >= 400 && code < 500 && code != 408 {
			t.refused = true
		}
		return r.follow(ctx, j.ID, t)
	}
}

// accept records the first evidence of acceptance. Another reader may have
// recorded it already.
func (r *Runner) accept(id string) error {
	e := r.Store.Accept(id, RequestID(id))
	if errors.Is(e, jobs.ErrConflict) {
		if j, err := r.Store.Get(id); err == nil && (j.Exec == "started" || j.Terminal()) {
			return nil
		}
	}
	return e
}

// apply hands an answer to the store, which alone moves the job.
func (r *Runner) apply(j *jobs.Job, a answer, silence time.Duration) error {
	r.handing.Lock()
	defer r.handing.Unlock()
	r.mu.Lock()
	r.stored[j.ID] = a
	r.mu.Unlock()
	defer r.take(j.ID)
	e := r.Store.Observe(j.ID, silence)
	if errors.Is(e, jobs.ErrConflict) {
		if x, err := r.Store.Get(j.ID); err == nil && x.Terminal() {
			return nil
		}
	}
	return e
}

// Follow reads the original request until it ends. It also reconnects a job
// that an earlier process left behind, and never submits.
func (r *Runner) Follow(ctx context.Context, id string) (*jobs.Job, error) {
	j, e := r.Store.Get(id)
	if e != nil {
		return nil, e
	}
	if j.Yuki == nil || j.Unstarted() {
		return nil, jobs.ErrConflict
	}
	if e = r.follow(ctx, id, &track{sent: r.now(), contact: r.now()}); e != nil {
		return r.recorded(id)(nil, e)
	}
	return r.Store.Get(id)
}

func (r *Runner) follow(ctx context.Context, id string, t *track) error {
	for wait := time.Second; ; wait = min(2*wait, 30*time.Second) {
		done, e := r.step(ctx, id, t)
		if done || e != nil {
			return e
		}
		if e = r.Pause(ctx, wait); e != nil {
			return e
		}
	}
}

func (r *Runner) step(ctx context.Context, id string, t *track) (bool, error) {
	j, e := r.Store.Get(id)
	if e != nil || j.Terminal() {
		return true, e
	}
	a := r.assess(ctx, j)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if a.err == nil {
		t.contact = r.now()
	}
	if j.Exec == "intent" {
		switch {
		case a.state == "running" || a.state == "ended":
			if e = r.accept(id); e != nil {
				return false, e
			}
		case a.state == "not_found" && !t.owner:
			// The submitting process may still be alive. The store settles
			// this only after it has taken over the job.
			if e = r.Store.Locked(r.Store.RecoverLocked); e != nil {
				return false, e
			}
			j, e = r.Store.Get(id)
			return e == nil && j.Terminal(), e
		case a.state == "not_found" && !t.refused && r.now().Sub(t.sent) <= time.Minute:
			// The service may not have recorded a submission that lost its answer.
			return false, nil
		}
	}
	if e = r.apply(j, a, r.now().Sub(t.contact)); e != nil {
		return false, e
	}
	if j, e = r.Store.Get(id); e != nil || j.Terminal() {
		return true, e
	}
	if j.StopRequested && a.state == "running" {
		_, e = r.stop(ctx, j, a.seen, false)
	}
	return false, e
}
