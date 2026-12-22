package yuki

import (
	"context"
	"errors"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// Cancel asks the service to stop the Works that this request created. The job
// keeps its stop request until a later reading shows that all of them stopped.
// request names the decision of the researcher. A Work whose revision moved in
// the meantime is asked again only by another decision.
func (r *Runner) Cancel(ctx context.Context, id, request string) ([]Cancellation, error) {
	j, e := r.Store.Get(id)
	if e != nil {
		return nil, e
	}
	if j.Yuki == nil {
		return nil, jobs.ErrConflict
	}
	if e = r.Store.Stop(request, j.TaskID, id); e != nil {
		return nil, e
	}
	if j, e = r.Store.Get(id); e != nil || j.Exec != "started" {
		// Whoever follows the submission cancels its Works once it is accepted.
		return nil, e
	}
	a := r.assess(ctx, j)
	if a.err != nil {
		return nil, a.err
	}
	if e = r.apply(j, a, 0); e != nil || a.state != "running" {
		return nil, e
	}
	return r.stop(ctx, j, a.seen)
}

// stop sends one command per Work and decision, whether Cancel or a follower
// comes first. A job that stops for another reason goes on at the service.
func (r *Runner) stop(ctx context.Context, j *jobs.Job, seen Observation) ([]Cancellation, error) {
	var out []Cancellation
	for _, w := range seen.Works {
		if !w.Active || seen.Adopted != nil && seen.Adopted.ID == w.ID || w.ID == j.Yuki.Target {
			continue
		}
		r.point("cancel")
		if e := r.Client.ready(); e != nil {
			return out, e
		}
		c, mine, e := r.claim(j, w)
		if e != nil {
			return out, e
		}
		if !mine {
			continue
		}
		e = r.Client.cancel(ctx, w.ID, c.RequestID, w.Revision)
		var why error
		switch {
		case e == nil:
			c.State = "accepted"
		case errors.Is(e, ErrHeld):
			c.State, why = "held", e
		case refused(e, "version_conflict"), refused(e, "precondition_failed"):
			c.State = e.(*Refusal).Code
			if now, _, e := r.Client.work(ctx, w.ID); e == nil {
				now = r.shown(now)
				c.Latest = &now
			}
		default:
			c.State = "unconfirmed"
		}
		if e = r.Store.Locked(func() error { return r.Store.Emit(cancelled, j.TaskID, "", c) }); e != nil {
			return out, e
		}
		if why != nil {
			return out, why
		}
		out = append(out, c)
	}
	return out, nil
}

// claim journals the command before it is sent, so that two followers of one
// job do not both send it. It carries out the latest decision, whichever one
// made its caller look. Another reader may have closed the job or seen a newer
// revision since. Then the command is not sent.
func (r *Runner) claim(j *jobs.Job, w Work) (c Cancellation, mine bool, e error) {
	e = r.Store.Locked(func() error {
		now, e := r.Store.Get(j.ID)
		if e != nil {
			return e
		}
		said, e := r.Store.Stops(j.TaskID, j.ID)
		if e != nil || len(said) == 0 {
			return e
		}
		state, e := Read(r.Store, j.ID)
		if e != nil {
			return e
		}
		if o := state.Observation; now.Exec != "started" || !now.StopRequested || o == nil || o.Adopted != nil && o.Adopted.ID == w.ID || !slices.ContainsFunc(o.Works, func(x Work) bool { return x.Active && x.ID == w.ID && x.Revision == w.Revision }) {
			return nil
		}
		decision := said[len(said)-1]
		c = Cancellation{JobID: j.ID, WorkID: w.ID, Revision: w.Revision, RequestID: CancelID(j.ID, w.ID, w.Revision, decision), Decision: decision, State: "sent", SentAt: r.now().UTC()}
		for _, old := range state.Cancels {
			if old.State == "held" {
				continue
			}
			under := old.State == "sent" && c.SentAt.Sub(old.SentAt) <= r.Client.timeout
			if old.WorkID == w.ID && (old.Decision == decision || under || old.Revision == w.Revision && old.State == "accepted") {
				return nil
			}
		}
		mine = true
		return r.Store.Emit(cancelled, j.TaskID, "", c)
	})
	return c, mine, e
}
