// Package budget accounts for commitments in the dispatch critical section.
// Amounts are integral units of the researcher's price table.
package budget

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

var ErrLimit = errors.New("超过额度上限")

type Limits struct {
	Cost      int64 `json:"cost,omitempty"`
	Seconds   int64 `json:"seconds,omitempty"`
	Processes int   `json:"processes,omitempty"`
	Count     int   `json:"count,omitempty"`
}

type Config struct {
	Schema   string            `json:"schema"`
	Version  int               `json:"version"`
	Studies  map[string]Limits `json:"studies"`
	Channels map[string]Limits `json:"channels"`
	Prices   map[string]int64  `json:"prices"`
}

type Request struct {
	Study   string `json:"study"`
	Channel string `json:"channel"`
	Grant   string `json:"grant"`
	Limits  Limits `json:"limits"`
	Price   string `json:"price"`
	Local   bool   `json:"local"`
	Seconds int64  `json:"seconds"`
}

type Summary struct {
	Consumed, Committed, Queued, Unknown, Seconds int64
	Processes, Count                              int
	Limits                                        Limits
}

func read(s *jobs.Store, name string, v any) error {
	b, e := s.Root.ReadFile("budget/" + name + ".json")
	if e != nil {
		return e
	}
	return json.Unmarshal(b, v)
}

// Current repairs the derived shortcut under the same lock as publishers.
func Current(s *jobs.Store) (c Config, err error) {
	err = s.Locked(func() error { var e error; c, e = currentLocked(s); return e })
	return
}

// Version reads one publication, which never changes.
func Version(s *jobs.Store, n int) (Config, error) {
	var c Config
	name := fmt.Sprintf("v%d", n)
	if e := read(s, name, &c); errors.Is(e, os.ErrNotExist) {
		return c, e
	} else if e != nil || c.Schema != "ariadne.budget/v1" || c.Version != n {
		return Config{}, fmt.Errorf("budget/%s.json: %w", name, jobs.ErrUnverified)
	}
	return c, nil
}

// Confirmed is the cost that the researcher accepted for a job, if there is one.
func Confirmed(s *jobs.Store, id string) (n int64, ok bool, e error) {
	if e = read(s, "confirmed/"+id, &n); errors.Is(e, os.ErrNotExist) {
		return 0, false, nil
	}
	return n, e == nil, e
}

func currentLocked(s *jobs.Store) (Config, error) {
	var c Config
	entries, e := fs.ReadDir(s.Root.FS(), "budget")
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return c, e
	}
	highest := 0
	for _, f := range entries {
		n := f.Name()
		if !strings.HasPrefix(n, "v") || !strings.HasSuffix(n, ".json") {
			continue
		}
		i, e := strconv.Atoi(strings.TrimSuffix(n[1:], ".json"))
		if e != nil || i < 1 || n != fmt.Sprintf("v%d.json", i) {
			return c, fmt.Errorf("budget/%s: %w", n, jobs.ErrUnverified)
		}
		highest = max(highest, i)
	}
	for i := 1; i <= highest; i++ {
		if c, e = Version(s, i); e != nil {
			return Config{}, e
		}
	}
	if highest > 0 {
		raw, err := s.Root.ReadFile("budget/prices.json")
		want, _ := json.Marshal(c)
		if err != nil || !bytes.Equal(raw, want) {
			return c, s.SaveLocked("budget/prices.json", c)
		}
	}
	return c, nil
}

func Publish(s *jobs.Store, c Config, confirmed bool, base int) error {
	if !confirmed {
		return jobs.ErrConflict
	}
	return s.Locked(func() error {
		old, e := currentLocked(s)
		if e != nil {
			return e
		}
		if old.Version != base {
			return jobs.ErrConflict
		}
		c.Version = old.Version + 1
		c.Schema = "ariadne.budget/v1"
		for _, v := range c.Prices {
			if v < 0 {
				return ErrLimit
			}
		}
		for _, m := range []map[string]Limits{c.Studies, c.Channels} {
			for _, l := range m {
				if l.Cost < 0 || l.Seconds < 0 || l.Processes < 0 || l.Count < 0 {
					return ErrLimit
				}
			}
		}
		name := fmt.Sprintf("budget/v%d.json", c.Version)
		if _, e = s.Root.Lstat(name); !errors.Is(e, os.ErrNotExist) {
			return jobs.ErrConflict
		}
		if e = s.SaveLocked(name, c); e != nil {
			return e
		}
		if e = s.Boundary("price-version"); e != nil {
			return e
		}
		return s.SaveLocked("budget/prices.json", c)
	})
}

type State string

const (
	Reserved State = "reserved"
	Settled  State = "settled"
	Released State = "released"
)

type Commitment struct {
	Schema string `json:"schema"`
	JobID  string `json:"job_id"`
	Request
	Amount  int64     `json:"amount"`
	Start   time.Time `json:"start"`
	State   State     `json:"state"`
	Settled struct {
		Seconds int64            `json:"seconds"`
		Usage   map[string]int64 `json:"usage"`
	} `json:"settled"`
}
type Metering struct {
	Schema string   `json:"schema"`
	Legacy []string `json:"legacy"`
}
type reservation struct {
	Request
	Amount int64            `json:"amount"`
	Start  time.Time        `json:"start"`
	Usage  map[string]int64 `json:"usage,omitempty"`
}

func file(id string) string { return "budget/reservations/" + id + ".json" }
func existing(s *jobs.Store, id string) (reservation, error) {
	var v reservation
	e := read(s, "reservations/"+id, &v)
	return v, e
}

// Confirm accepts a cost. For most work that is the most it may cost, and it can
// only be raised. For a search it is the price that the database asks now.
func Confirm(s *jobs.Store, id string, n int64, yes bool) error {
	if !yes {
		return jobs.ErrConflict
	}
	return s.Locked(func() error {
		j, e := s.Get(id)
		if e != nil || j.Waiting != "budget_confirm" && j.Waiting != "paused" {
			return jobs.ErrConflict
		}
		asked, exact := j.Asked()
		if exact && n != asked || !exact && n <= 0 {
			return jobs.ErrConflict
		}
		old, accepted, e := Confirmed(s, id)
		if e != nil || accepted && old > n && !exact {
			return jobs.ErrConflict
		}
		if accepted && old == n {
			return nil
		}
		var r Request
		if e = read(s, "queue/"+id, &r); e != nil {
			return e
		}
		c, e := currentLocked(s)
		if e != nil {
			return e
		}
		held, e := lookup(s, id)
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
		if held.JobID != "" && (held.State != Reserved || held.Request != r || n < held.Amount && !exact) {
			return jobs.ErrConflict
		}
		if err := fits(s, c, id, r, n); err != nil {
			return err
		}
		if err := s.SaveLocked(fmt.Sprintf("budget/confirmations/%s/%d.json", id, n), n); err != nil {
			return err
		}
		if held.JobID != "" && n != held.Amount {
			held.Amount = n
			if e = persist(s, held); e != nil {
				return e
			}
		}
		return s.SaveLocked("budget/confirmed/"+id+".json", n)
	})
}

func add(total *int64, n int64) error {
	if n < 0 || math.MaxInt64-*total < n {
		return ErrLimit
	}
	*total += n
	return nil
}

// LocalProcess reports kinds of work that run a process on this machine.
func LocalProcess(kind string) bool { return kind == "preview" || kind == "run" || kind == "assist" }

// An ended job holds its amount until its usage is known, but no process.
func (a *Summary) include(v reservation, unknown, ended bool) error {
	a.Count++
	if add(&a.Seconds, v.Seconds) != nil {
		return ErrLimit
	}
	// A late usage does not show that the process is gone, only its end does.
	if v.Local && !ended {
		a.Processes++
	}
	if len(v.Usage) == 0 {
		if unknown && add(&a.Unknown, v.Amount) != nil {
			return ErrLimit
		}
		return add(&a.Committed, v.Amount)
	}
	for _, n := range v.Usage {
		if add(&a.Consumed, n) != nil {
			return ErrLimit
		}
	}
	return nil
}

func (a Summary) exceeded(l Limits) string {
	total := a.Consumed
	switch {
	case add(&total, a.Committed) != nil || add(&total, a.Queued) != nil || l.Cost > 0 && total > l.Cost:
		return "費用"
	case l.Seconds > 0 && a.Seconds > l.Seconds:
		return "牆鐘時間"
	case l.Processes > 0 && a.Processes > l.Processes:
		return "並行本機進程"
	case l.Count > 0 && a.Count > l.Count:
		return "次數"
	}
	return ""
}

// Totals include the study, its channel, and all uses of the selected grant.
// Callers hold dispatch.lock, including across the subsequent publication.
func totals(s *jobs.Store, r Request, except string, display bool) ([3]Summary, error) {
	var out [3]Summary
	e := scan(s, r.Study, except, func(c Commitment, j *jobs.Job) error {
		v := projection(c)
		if v.Study != r.Study {
			return nil
		}
		ended := len(v.Usage) > 0
		if j != nil {
			ended = j.Exec == "exited" || j.Exec == "abandoned"
		}
		unknown := display && j != nil && (j.CostState == "unknown" || j.Exec == "unverified")
		for i, ok := range []bool{true, v.Channel == r.Channel, v.Grant == r.Grant} {
			if ok {
				if err := out[i].include(v, unknown, ended); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if e != nil {
		return out, e
	}
	// A confirmed job waiting for Continue already has a queue estimate.
	pending, e := s.Active()
	if e != nil {
		return out, e
	}
	for _, j := range pending {
		if j.ID == except || j.Waiting != "budget_confirm" && j.Waiting != "paused" {
			continue
		}
		if _, e := s.Root.Stat(authority(j.ID)); e == nil {
			continue
		}
		var q Request
		n, accepted, e := Confirmed(s, j.ID)
		if e != nil {
			return out, e
		}
		if !accepted {
			continue
		}
		if e = read(s, "queue/"+j.ID, &q); e != nil {
			return out, e
		}
		if q.Study != r.Study {
			continue
		}
		for i, ok := range []bool{true, q.Channel == r.Channel, q.Grant == r.Grant} {
			if !ok {
				continue
			}
			out[i].Count++
			if q.Local {
				out[i].Processes++
			}
			if add(&out[i].Queued, n) != nil || add(&out[i].Seconds, q.Seconds) != nil {
				return out, ErrLimit
			}
		}
	}
	return out, nil
}

func Check(s *jobs.Store, j *jobs.Job, r Request) (int64, error) {
	c, e := currentLocked(s)
	if e != nil {
		return 0, e
	}
	var cost int64
	confirmed, accepted, e := Confirmed(s, j.ID)
	if e != nil {
		return 0, e
	}
	price, known := c.Prices[r.Price]
	asked, exact := j.Asked()
	if exact {
		// A table that says something else was not agreed to for this price.
		known, price = known && price == asked, asked
	}
	// other says that the price is not the one that was agreed to.
	other := func(agreed int64) bool { return price > agreed || exact && price != agreed }
	if j.Exec == "intent" || j.Exec == "started" {
		v, err := lookup(s, j.ID)
		if err != nil || v.State != Reserved || v.Study != r.Study || v.Channel != r.Channel || v.Grant != r.Grant || v.Local != r.Local || v.Price != r.Price {
			return 0, fmt.Errorf("%s: %w", authority(j.ID), jobs.ErrUnverified)
		}
		if err = project(s, v); err != nil {
			return 0, err
		}
		cost = v.Amount
		r.Seconds = v.Seconds
		if r.Price != "" && (!known && !accepted || other(cost)) {
			return 0, Queue(s, j, r)
		}
	} else if r.Price != "" {
		_, qerr := s.Root.Stat("budget/queue/" + j.ID + ".json")
		if !known && !accepted || accepted && other(confirmed) || qerr == nil && !accepted {
			return 0, Queue(s, j, r)
		}
		cost = max(price, confirmed)
	}
	return cost, fits(s, c, j.ID, r, cost)
}

func fits(s *jobs.Store, c Config, id string, r Request, cost int64) error {
	a, e := totals(s, r, id, false)
	if e != nil {
		return e
	}
	for i, l := range []Limits{c.Studies[r.Study], c.Channels[r.Study+"/"+r.Channel], r.Limits} {
		if err := a[i].include(reservation{Request: r, Amount: cost}, false, false); err != nil {
			return err
		}
		if what := a[i].exceeded(l); what != "" {
			return fmt.Errorf("%w（%s的%s）", ErrLimit, [...]string{"研究", "通道", "授予"}[i], what)
		}
	}
	return nil
}

func Queue(s *jobs.Store, j *jobs.Job, r Request) error {
	if err := s.SaveLocked("budget/queue/"+j.ID+".json", r); err != nil {
		return err
	}
	return jobs.ErrBudget
}
func Reserve(s *jobs.Store, j *jobs.Job, r Request) error {
	cost, e := Check(s, j, r)
	if e != nil {
		return e
	}
	v, e := lookup(s, j.ID)
	if errors.Is(e, os.ErrNotExist) {
		v = Commitment{Schema: "ariadne.commitment/v1", JobID: j.ID, Request: r, Start: time.Now().UTC(), Amount: cost, State: Reserved}
	} else if e != nil {
		return e
	} else if v.State != Reserved || v.Request != r {
		return jobs.ErrConflict
	}
	v.Amount = max(v.Amount, cost)
	return persist(s, v)
}
func Release(s *jobs.Store, j *jobs.Job) error {
	v, e := lookup(s, j.ID)
	if errors.Is(e, os.ErrNotExist) {
		if !expected(j) {
			return nil
		}
		// Work registered before metering has at most the old reservation.
		m, err := meter(s, "")
		if err != nil {
			return err
		}
		if slices.Contains(m.Legacy, j.ID) {
			if v, err = legacy(s, j.ID, j, taskOf(s, j).Study); err != nil {
				return err
			}
			if v.Schema == "" && (j.Kind == "run" || j.Kind == "preview") && len(j.GrantIDs) == 0 {
				return nil
			}
		}
		if v.Schema == "" {
			return fmt.Errorf("%s: %w", authority(j.ID), jobs.ErrUnverified)
		}
	} else if e != nil {
		return e
	}
	if v.State == Settled {
		return jobs.ErrConflict
	}
	v.State = Released
	return persist(s, v)
}

// Usage can arrive long after the work stopped. Charge only the recorded run.
// Without a recorded end, the reserved wall time bounds what it can have used.
func elapsed(j *jobs.Job, v Commitment) int64 {
	start := v.Start
	if t, e := time.Parse(time.RFC3339Nano, j.Began); e == nil && t.After(start) {
		start = t
	}
	seconds := func(d time.Duration) int64 { return max(0, int64(math.Ceil(d.Seconds()))) }
	end, e := time.Parse(time.RFC3339Nano, j.Ended)
	if e == nil {
		return seconds(end.Sub(start))
	}
	n := seconds(time.Since(start))
	if v.Seconds > 0 {
		n = min(n, v.Seconds)
	}
	return n
}
func Charge(s *jobs.Store, j *jobs.Job, key string, n int64) error {
	if j.Exec != "exited" && j.Exec != "unverified" || key == "" || n < 0 {
		return jobs.ErrConflict
	}
	v, e := lookup(s, j.ID)
	if e != nil {
		if errors.Is(e, os.ErrNotExist) {
			m, err := meter(s, "")
			if err == nil && slices.Contains(m.Legacy, j.ID) && key == "local" {
				return nil
			}
		}
		return e
	}
	if v.State == Released {
		return jobs.ErrConflict
	}
	if prev, ok := v.Settled.Usage[key]; ok {
		if prev != n {
			return jobs.ErrConflict
		}
		return project(s, v)
	}
	if v.State == Settled && j.OneCharge() {
		return jobs.ErrConflict
	}
	if v.State == Reserved {
		v.State = Settled
		v.Settled.Usage = map[string]int64{}
		v.Settled.Seconds = elapsed(j, v)
	}
	v.Settled.Usage[key] = n
	return persist(s, v)
}

func Status(s *jobs.Store, study, channel string) (result Summary, err error) {
	err = s.Locked(func() error {
		c, e := currentLocked(s)
		if e != nil {
			return e
		}
		a, e := totals(s, Request{Study: study, Channel: channel}, "", true)
		if e != nil {
			return e
		}
		result = a[0]
		result.Limits = c.Studies[study]
		if channel != "" {
			result = a[1]
			result.Limits = c.Channels[study+"/"+channel]
		}
		return nil
	})
	return
}
