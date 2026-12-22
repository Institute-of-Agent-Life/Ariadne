package serve

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// engine carries tasks in the background, each at most once at a time. After
// a restart a task goes on only when the researcher asks for it.
type engine struct {
	runner  *agent.Runner
	advance func(context.Context, string) (agent.State, error)
	ctx     context.Context
	cancel  context.CancelFunc
	// remote ends as soon as the core does. What was sent to a service can be
	// asked for again later, so nothing has to be waited for.
	remote context.Context
	cut    context.CancelFunc

	mu      sync.Mutex
	closing bool
	tasks   map[string]*progress
	group   sync.WaitGroup
}

var errClosing = fmt.Errorf("核心正在結束，沒有執行這個請求：%w", jobs.ErrConflict)

type progress struct {
	running, again bool
	last           agent.State
}

func newEngine(r *agent.Runner) *engine {
	e := &engine{runner: r, advance: r.Advance, tasks: map[string]*progress{}}
	e.ctx, e.cancel = context.WithCancel(context.Background())
	e.remote, e.cut = context.WithCancel(e.ctx)
	r.Halt = func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.closing
	}
	return e
}

// drive starts a task, or has a running one look again when it is done: what
// changed in between may be what it waits for.
func (e *engine) drive(task string) { e.start(task, nil) }

// start is drive with another first step. It reports false when the task is
// busy or the core is ending. Then that step does not run.
func (e *engine) start(task string, first func(context.Context) (agent.State, error)) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.tasks[task]
	if p == nil {
		p = &progress{}
		e.tasks[task] = p
	}
	if p.running {
		p.again = true
		return false
	}
	if e.closing {
		return false
	}
	p.running = true
	e.group.Go(func() {
		for {
			var st agent.State
			var err error
			if first != nil {
				st, err = first(e.ctx)
				first = nil
			} else {
				st, err = e.advance(e.ctx, task)
			}
			if err != nil {
				st = agent.State{State: "error", Detail: describe(err)}
			}
			e.mu.Lock()
			p.last = st
			if !p.again || e.closing {
				p.running = false
				e.mu.Unlock()
				return
			}
			p.again = false
			e.mu.Unlock()
		}
	})
	return true
}

// during runs a request. One that changes something may send a turn itself, so
// it gets the same grace as a task when the core ends, and none starts later.
func (e *engine) during(writes bool, f func() (any, error)) (any, error) {
	if writes {
		e.mu.Lock()
		if e.closing {
			e.mu.Unlock()
			return nil, errClosing
		}
		e.group.Add(1)
		e.mu.Unlock()
		defer e.group.Done()
	}
	return f()
}

// state is what the last advance of this core found. A task that this core has
// not touched is idle.
func (e *engine) state(task string) agent.State {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.tasks[task]
	if p == nil {
		return agent.State{State: "idle"}
	}
	if p.running {
		return agent.State{State: "running"}
	}
	return p.last
}

// halt lets nothing new start. A turn that is on its way goes on.
func (e *engine) halt() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closing = true
	e.cut()
}

// close gives turns that are on their way until grace ends. One that is cut off
// is kept as unverified and never sent again. A local process belongs to its own
// supervisor, which goes on without the core, so waiting for it can be given up.
func (e *engine) close(grace context.Context) {
	e.halt()
	done := make(chan struct{})
	go func() { e.group.Wait(); close(done) }()
	select {
	case <-done:
	case <-grace.Done():
	}
	e.cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}
