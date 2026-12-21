package jobs

import (
	"bytes"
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
	PGID  int
	JobID string
	store *Store
	stop  sync.Once
	done  chan struct{}
}

func (g *Group) Env() []string { return append(os.Environ(), "ARIADNE_JOB_ID="+g.JobID) }
func processStart(pid int) string {
	cmd := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	b, e := cmd.Output()
	if e != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
func (g *Group) Record(pid int, role string) error {
	start := processStart(pid)
	if start == "" && role == "hold" {
		return ErrUnverified
	}
	if start == "" {
		start = now()
	}
	f, e := g.store.Root.OpenFile("jobs/"+g.JobID+"/stages.jsonl", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(append(raw(Stage{pid, g.PGID, start, role}), '\n'))
	return errors.Join(e, f.Sync(), f.Close())
}
func (g *Group) Stop() {
	g.stop.Do(func() {
		syscall.Kill(-g.PGID, syscall.SIGTERM)
		syscall.Kill(-g.PGID, syscall.SIGCONT)
		go func() {
			select {
			case <-g.done:
				return
			case <-time.After(10 * time.Second):
			}
			if !gone(g.PGID) && verified(Stage{PGID: g.PGID}, g.JobID) {
				syscall.Kill(-g.PGID, syscall.SIGKILL)
			}
		}()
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
	b, e := exec.Command("ps", "-o", "pid=,stat=", "-g", strconv.Itoa(pg)).Output()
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
func verified(st Stage, id string) bool {
	if st.PID > 1 && processStart(st.PID) == st.Start && hasJob(st.PID, id) {
		return true
	}
	for pid := range groupMembers(st.PGID) {
		if hasJob(pid, id) {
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
	if !verified(st, j.ID) {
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
func (s *Store) Control(id, op string) error {
	return s.change(id, func(j *Job) error {
		if j.Terminal() {
			return ErrConflict
		}
		if op == "stop" {
			j.StopRequested = true
			return s.save(j, "stop_requested")
		}
		if j.Exec != "started" || !j.script() || j.StopRequested {
			return ErrConflict
		}
		st, e := s.leader(j)
		if e != nil || !verified(st, id) {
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
func (s *Store) execute(j *Job, run func(*Job, *Group) (*Receipt, error)) (*Receipt, error) {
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
	g := &Group{store: s, JobID: j.ID, done: make(chan struct{})}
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
				current, err := s.Get(j.ID)
				if err == nil && current.StopRequested {
					g.Stop()
					return
				}
			}
		}
	}()
	receipt, e := run(j, g)
	wr.Close()
	<-waited
	for !gone(g.PGID) {
		time.Sleep(15 * time.Millisecond)
	}
	close(g.done)
	<-monitor
	return receipt, e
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
		if !j.script() || j.Exec != "intent" || s.load(j.dir()+"grant.json", &grant) != nil || grant.Nonce != nonce || grant.State != "issued" || grant.Digest != sum(raw(j.Binding)) {
			return ErrConflict
		}
		if err = s.review(j); err == nil && s.Validate != nil {
			err = s.Validate(j)
		}
		if err != nil {
			return errors.Join(err, s.abandon(j))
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
		if err = s.stage("started-marker"); err != nil {
			return err
		}
		j.Exec = "started"
		j.Evidence["command"] = "present"
		return s.save(j, "started")
	})
	if e != nil {
		return e
	}
	r, e := s.execute(j, run)
	if e != nil {
		return e
	}
	r.JobID = id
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
