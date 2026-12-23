package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Stage struct {
	PID   int    `json:"pid"`
	PGID  int    `json:"pgid"`
	Start string `json:"started_at"`
	Role  string `json:"role"`
}
type Group struct {
	PGID      int
	JobID     string
	store     *Store
	execution string
	mu        sync.Mutex
	stopping  bool
	deadline  time.Time
	stop      sync.Once
	done      chan struct{}
	escalated chan struct{}
}

func (g *Group) Env() []string {
	return ExecutionEnvironment(g.JobID, g.execution)
}

func ExecutionEnvironment(job, execution string) []string {
	return append(os.Environ(), "ARIADNE_JOB_ID="+job, "ARIADNE_EXECUTION_ID="+execution)
}

// Keep identity lookups independent of the supervised group and its
// deadline. A stalled helper must not hold the supervisor's pipes open.
func queryPS(limit time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ps", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 100 * time.Millisecond
	return cmd.Output()
}

// processStart waits long, because a run whose holder nobody can name is given up
// before it began, and a busy machine needs seconds to answer.
func processStart(pid int) string {
	b, e := queryPS(20*time.Second, "-o", "lstart=", "-p", strconv.Itoa(pid))
	if e != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Start and pause/stop use the same lock through the actual fork. Never
// sleep holding dispatch.lock: the resume command also needs that lock.
func (g *Group) Start(ctx context.Context, cmd *exec.Cmd) error {
	for {
		paused := false
		err := g.store.Locked(func() error {
			j, e := g.store.Get(g.JobID)
			if e != nil {
				return e
			}
			g.mu.Lock()
			defer g.mu.Unlock()
			if j.Exec != "started" || g.stopping {
				return context.Canceled
			}
			if e = g.store.StoppedLocked(j); e != nil {
				return errors.Join(context.Canceled, e)
			}
			// A takeover can have been cut off before it asked this work to stop.
			if e = g.store.TakenLocked(j); errors.Is(e, ErrTaken) || errors.Is(e, ErrHeld) {
				return errors.Join(context.Canceled, g.store.stopLocked(j, causeOf(e)))
			} else if e != nil {
				return e
			}
			if e = ctx.Err(); e != nil {
				return e
			}
			if j.Waiting == "paused" {
				paused = true
				return nil
			}
			cmd.Env = g.Env()
			if deadline, ok := ctx.Deadline(); ok {
				g.deadline = deadline
			}
			return cmd.Start()
		})
		if err != nil || !paused {
			return err
		}
		if err = g.store.stage("stage-wait"); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}
func (g *Group) Record(pid int, role string) error {
	start := now()
	if role == "hold" {
		start = processStart(pid)
		if start == "" {
			return ErrUnverified
		}
	}
	f, e := g.store.Root.OpenFile("jobs/"+g.JobID+"/stages.jsonl", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(append(raw(Stage{pid, g.PGID, start, role}), '\n'))
	if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
		return e
	}
	if role == "stage" {
		return g.store.stage("after-stage")
	}
	return nil
}

// The live supervisor is the leader of a private session (Setsid).
// Even after the holder exits, only its descendants can be members of
// that session. Recovery by another process never uses this shortcut.
func (g *Group) ownsGroup() bool {
	if !ownSession(os.Getpid()) {
		return verified(Stage{PGID: g.PGID}, g.JobID, g.execution)
	}
	for pid := range groupMembers(g.PGID) {
		if pg, e := syscall.Getpgid(pid); e == nil && pg == g.PGID && ownSession(pid) {
			return true
		}
	}
	return false
}

func (g *Group) Stop() {
	g.stop.Do(func() {
		g.mu.Lock()
		g.stopping = true
		g.mu.Unlock()
		timer := time.NewTimer(10 * time.Second)
		go func() {
			defer timer.Stop()
			select {
			case <-g.done:
				return
			case <-timer.C:
			}
			if !gone(g.PGID) && g.ownsGroup() {
				syscall.Kill(-g.PGID, syscall.SIGKILL)
			}
			close(g.escalated)
		}()
		if g.ownsGroup() {
			syscall.Kill(-g.PGID, syscall.SIGTERM)
			syscall.Kill(-g.PGID, syscall.SIGCONT)
		}
	})
}
func gone(pg int) bool { return pg > 1 && errors.Is(syscall.Kill(-pg, 0), syscall.ESRCH) }
func (s *Store) leader(j *Job) (Stage, error) {
	b, e := s.Root.ReadFile(j.dir() + "stages.jsonl")
	if e != nil {
		return Stage{}, e
	}
	line, _, ok := bytes.Cut(b, []byte{'\n'})
	var st Stage
	if !ok || json.Unmarshal(line, &st) != nil || st.Role != "hold" || st.PID <= 1 || st.PID != st.PGID || st.Start == "" {
		return Stage{}, ErrUnverified
	}
	return st, nil
}
func groupMembers(pg int) map[int]string {
	// To stop a run may not take long, whatever the system says.
	b, e := queryPS(2*time.Second, "-o", "pid=,stat=", "-g", strconv.Itoa(pg))
	if e != nil {
		return nil
	}
	out := map[int]string{}
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		if len(f) == 2 {
			pid, e := strconv.Atoi(f[0])
			if e == nil && pid > 1 {
				out[pid] = f[1]
			}
		}
	}
	return out
}
func (s *Store) verified(st Stage, j *Job) bool {
	var grant Grant
	if s.load(j.dir()+"grant.json", &grant) != nil || grant.State != "consumed" || !grant.matches(j) {
		return false
	}
	return verified(st, j.ID, sum([]byte(grant.Nonce)))
}
func verified(st Stage, id, execution string) bool {
	if st.PID > 1 && processStart(st.PID) == st.Start && hasJob(st.PID, id, execution) {
		return true
	}
	for pid := range groupMembers(st.PGID) {
		if hasJob(pid, id, execution) {
			return true
		}
	}
	return false
}
func (s *Store) takeover(j *Job) bool {
	st, e := s.leader(j)
	if errors.Is(e, os.ErrNotExist) {
		return true
	}
	if e != nil {
		return false
	}
	if gone(st.PGID) {
		return true
	}
	if !s.verified(st, j) {
		return false
	}
	syscall.Kill(-st.PGID, syscall.SIGKILL)
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		if gone(st.PGID) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}
func (s *Store) stopLocked(j *Job, c Cause) error {
	if j.StopRequested {
		return nil
	}
	j.because(c)
	if j.Exec == "registered" && j.Waiting != "" {
		return s.WithdrawLocked(j, "等待期間已停止")
	}
	j.StopRequested = true
	return s.save(j, "stop_requested")
}
func (s *Store) Control(id, op string) error {
	return s.change(id, func(j *Job) error {
		if j.Terminal() {
			return ErrConflict
		}
		if op == "stop" {
			// For work at a service each call is a decision of the researcher.
			// The end of a core stops only what runs on this Mac.
			if j.Yuki != nil {
				if e := s.decideStop("stop-"+token(), j.TaskID, j.ID); e != nil {
					return e
				}
			}
			return s.stopLocked(j, Cause{Kind: CauseStopped})
		}
		if j.Exec != "started" || !j.script() || j.StopRequested {
			return ErrConflict
		}
		st, e := s.leader(j)
		if e != nil || !s.verified(st, j) {
			return ErrUnverified
		}
		switch op {
		case "pause":
			if e = syscall.Kill(-st.PGID, syscall.SIGSTOP); e != nil {
				return e
			}
			for until := time.Now().Add(2 * time.Second); time.Now().Before(until); {
				members := groupMembers(st.PGID)
				all := len(members) > 0
				for _, v := range members {
					if !strings.HasPrefix(v, "T") {
						all = false
					}
				}
				if all {
					j.Waiting = "paused"
					return s.save(j, "paused")
				}
				time.Sleep(15 * time.Millisecond)
			}
			syscall.Kill(-st.PGID, syscall.SIGCONT)
			return ErrUnverified
		case "resume":
			if e = syscall.Kill(-st.PGID, syscall.SIGCONT); e != nil {
				return e
			}
			j.Waiting = ""
			return s.save(j, "resumed")
		default:
			return ErrConflict
		}
	})
}
func Hold() error { _, e := io.Copy(io.Discard, os.Stdin); return e }

// The holder is the only process launched before the stage log is durable.
func (s *Store) execute(j *Job, execution string, run func(*Job, *Group) (*Receipt, error)) (*Receipt, error) {
	rd, wr, e := os.Pipe()
	if e != nil {
		return nil, e
	}
	defer wr.Close()
	defer rd.Close()
	exe, e := os.Executable()
	if e != nil {
		return nil, e
	}
	g := &Group{store: s, execution: execution, JobID: j.ID, done: make(chan struct{}), escalated: make(chan struct{})}
	hold := exec.Command(exe, "supervise-hold")
	hold.Env = g.Env()
	hold.Stdin = rd
	hold.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if e = hold.Start(); e != nil {
		return nil, e
	}
	rd.Close()
	g.PGID = hold.Process.Pid
	waited := make(chan struct{})
	go func() { hold.Wait(); close(waited) }()
	if e = s.stage("before-holder"); e == nil {
		e = g.Record(g.PGID, "hold")
	}
	if e != nil {
		wr.Close()
		<-waited
		return nil, e
	}
	if e = s.stage("after-holder"); e != nil {
		return nil, e
	}
	monitor := make(chan struct{})
	go func() {
		defer close(monitor)
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-g.done:
				return
			case <-tick.C:
				// CommandContext ends at Wait. The last pipeline's deadline
				// also covers descendants with closed standard streams.
				g.mu.Lock()
				deadline := g.deadline
				g.mu.Unlock()
				current, err := s.Get(j.ID)
				if err == nil && current.StopRequested || !deadline.IsZero() && time.Now().After(deadline) {
					g.Stop()
					return
				}
			}
		}
	}()
	// A failed identity check must bound both Wait (a direct stage may
	// still be alive) and the subsequent wait for orphaned descendants.
	type result struct {
		receipt *Receipt
		err     error
	}
	finished := make(chan result, 1)
	go func(finished chan<- result) {
		r, err := run(j, g)
		wr.Close()
		<-waited
		finished <- result{r, err}
	}(finished)
	defer func() { close(g.done); <-monitor }()
	escalation := g.escalated
	var deadline, poll <-chan time.Time
	var final result
	for {
		select {
		case final = <-finished:
			finished = nil
		case <-escalation:
			escalation = nil
			deadline = time.After(3 * time.Second)
		case <-deadline:
			if !gone(g.PGID) {
				return nil, ErrUnverified
			}
		case <-poll:
		}
		if finished == nil {
			if gone(g.PGID) {
				return final.receipt, final.err
			}
			poll = time.After(15 * time.Millisecond)
		}
	}
}

func (s *Store) Supervise(id, nonce string, ready func(), run func(*Job, *Group) (*Receipt, error)) error {
	if !safe.MatchString(id) || nonce == "" {
		return ErrConflict
	}
	if e := s.stage("before-lock"); e != nil {
		return e
	}
	l, e := s.lock("jobs/"+id+"/run.lock", true)
	if e != nil {
		return e
	}
	defer l.Close()
	ready()
	if e = s.stage("run-lock"); e != nil {
		return e
	}
	var j *Job
	e = s.Locked(func() error {
		var err error
		j, err = s.Get(id)
		if err != nil {
			return err
		}
		var grant Grant
		if !j.script() || j.Exec != "intent" || s.load(j.dir()+"grant.json", &grant) != nil || grant.Nonce != nonce || grant.State != "issued" || !grant.matches(j) {
			return ErrConflict
		}
		if err = s.StoppedLocked(j); err == nil {
			err = s.review(j)
		}
		if err == nil && s.Validate != nil {
			err = s.Validate(j)
		}
		if err != nil {
			j.because(causeOf(err))
			return errors.Join(err, s.abandon(j))
		}
		if err = s.stage("validated"); err != nil {
			return err
		}
		grant.State = "consumed"
		if err = s.write(j.dir()+"grant.json", grant, false); err != nil {
			return err
		}
		if err = s.stage("consumed"); err != nil {
			return err
		}
		if err = s.write(j.dir()+"started", map[string]any{"pid": os.Getpid(), "at": now()}, true); err != nil {
			return err
		}
		if s.Started != nil && j.Kind == "run" {
			if err = s.Started(j); err != nil {
				return err
			}
		}
		if err = s.stage("started-marker"); err != nil {
			return err
		}
		j.Exec = "started"
		j.Began = now()
		j.Evidence["command"] = "present"
		return s.save(j, "started")
	})
	if e != nil {
		return e
	}
	r, e := s.execute(j, sum([]byte(nonce)), run)
	if errors.Is(e, ErrUnverified) {
		// Do not let archive-only recovery turn an unconfirmed stop into
		// success. Keep the slot occupied until the researcher resolves it.
		return errors.Join(e, s.change(id, s.lost))
	}
	if e != nil {
		return e
	}
	r.JobID = id
	r.Ended = now()
	if e = s.write(j.dir()+"receipt.json", r, false); e != nil {
		return e
	}
	if e = s.stage("receipt"); e != nil {
		return e
	}
	return s.change(id, func(current *Job) error {
		if current.Exec != "started" {
			return ErrConflict
		}
		return s.finish(current, r)
	})
}

// A holder may predate the first pipeline stage. Torn records cannot
// establish that no stage was launched.
func (s *Store) noPipelineStages(j *Job) bool {
	data, err := s.Root.ReadFile(j.dir() + "stages.jsonl")
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	for len(data) > 0 {
		line, rest, ok := bytes.Cut(data, []byte{'\n'})
		var stage Stage
		if !ok || json.Unmarshal(line, &stage) != nil || stage.Role != "hold" {
			return false
		}
		data = rest
	}
	return true
}
